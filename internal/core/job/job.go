// Package job runs the jobs of worker at the times of day of the settings.
package job

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"runtime/debug"
	"slices"
	"time"

	"github.com/mkuri/p-switch/internal/core/config"
)

// maxWait is the longest wait of one timer. A timer runs on the monotonic
// clock, which stops while the host sleeps and does not follow a step of the
// wall clock. Each wake compares the wall clock with the set time again, so a
// job starts at most maxWait late after such a change.
const maxWait = time.Minute

// Job is one job of worker.
type Job struct {
	// Name is the name of the job in the settings.
	Name string
	// Run does the work of the job. An error means that the run failed.
	// When ctx ends, Run stops its work and returns. An error after the end
	// of ctx means that the run stopped.
	Run func(context.Context) error
}

// Run is one finished run of a job.
type Run struct {
	JobName   string
	StartedAt time.Time
	EndedAt   time.Time
	// Err is the error of a failed run, and nil for a successful run.
	Err error
}

// Scheduled is a job with its times of day.
type Scheduled struct {
	Job   Job
	Times []config.TimeOfDay
}

// Schedule holds the jobs that worker runs, and the time zone of their times.
type Schedule struct {
	Location *time.Location
	// Jobs is in the order of the list of jobs. Jobs with the same set time run
	// in this order.
	Jobs []Scheduled
}

// Plan matches the list of jobs with the settings. It fails when the settings
// name a job that is not in the list. It logs each job of the list that has no
// times in the settings, and leaves that job out.
func Plan(jobs []Job, settings config.Worker) (Schedule, error) {
	for _, name := range slices.Sorted(maps.Keys(settings.Jobs)) {
		if !slices.ContainsFunc(jobs, func(j Job) bool { return j.Name == name }) {
			return Schedule{}, fmt.Errorf("worker.jobs: unknown job %q", name)
		}
	}
	s := Schedule{Location: settings.Location}
	for _, j := range jobs {
		settingsJob, ok := settings.Jobs[j.Name]
		if !ok {
			slog.Info("job has no times in the settings, so it does not run", "job", j.Name)
			continue
		}
		s.Jobs = append(s.Jobs, Scheduled{Job: j, Times: settingsJob.TimesOfDay})
	}
	return s, nil
}

// Next returns the first set time after the moment after. times are times of
// day in loc. For a time of day that a change of daylight saving time skips or
// repeats, time.Date picks the moment. For an empty times, Next returns the
// zero time.
func Next(times []config.TimeOfDay, loc *time.Location, after time.Time) time.Time {
	local := after.In(loc)
	var next time.Time
	// Two days ahead cover a set time on the next day, also when a day of loc
	// is shorter than 24 hours.
	for day := 0; day <= 2; day++ {
		for _, t := range times {
			at := time.Date(local.Year(), local.Month(), local.Day()+day, t.Hour, t.Minute, 0, 0, loc)
			if at.After(after) && (next.IsZero() || at.Before(next)) {
				next = at
			}
		}
		if !next.IsZero() {
			return next
		}
	}
	return next
}

// previous returns the last set time at or before the moment at. It is the
// mirror of Next. For an empty times, previous returns the zero time.
func previous(times []config.TimeOfDay, loc *time.Location, at time.Time) time.Time {
	local := at.In(loc)
	var prev time.Time
	// Two days back cover a set time on the day before, also when a day of loc
	// is shorter than 24 hours.
	for day := 0; day >= -2; day-- {
		for _, t := range times {
			setTime := time.Date(local.Year(), local.Month(), local.Day()+day, t.Hour, t.Minute, 0, 0, loc)
			if !setTime.After(at) && (prev.IsZero() || setTime.After(prev)) {
				prev = setTime
			}
		}
		if !prev.IsZero() {
			return prev
		}
	}
	return prev
}

// missed returns the last set time at or before now, and reports whether the
// job missed it. lastStart is the start of the last run of the job, and the
// zero time for a job with no run. The job missed the set time when no run
// started at or after it. A failed run counts as a run. A job with no times
// never misses a set time.
func missed(times []config.TimeOfDay, loc *time.Location, now, lastStart time.Time) (time.Time, bool) {
	setTime := previous(times, loc, now)
	if setTime.IsZero() {
		return time.Time{}, false
	}
	return setTime, lastStart.Before(setTime)
}

// Run reads the start of the last run of each job from store, and then runs
// the jobs as loop does. It returns an error, and runs no job, when it cannot
// read the run records. Otherwise it returns nil when ctx ends.
func (s Schedule) Run(ctx context.Context, store *Store) error {
	lastStarts, err := store.LastStarts(ctx)
	if err != nil {
		return err
	}
	s.loop(ctx, store, lastStarts)
	return nil
}

// loop runs each job at its set times, one job at a time, until ctx ends.
// lastStarts holds the start of the last run of each job by its name. First,
// loop runs once each job that missed a set time while worker was stopped,
// in the order of the list. Then it waits for the earliest set time with
// timers of at most maxWait, and compares the clock with the set time after
// each wake. A set time that passes during a run starts the job once, right
// after the run. A job with no times never runs. A failed job, or a job that
// panics, does not stop loop. Each run that ends adds one row to store. A
// failed write of the row does not stop loop either. When ctx ends during a
// run, loop returns after the job returns, and starts no other job.
func (s Schedule) loop(ctx context.Context, store *Store, lastStarts map[string]time.Time) {
	start := time.Now()
	next := make([]time.Time, len(s.Jobs))
	for i, j := range s.Jobs {
		if setTime, ok := missed(j.Times, s.Location, start, lastStarts[j.Job.Name]); ok {
			slog.Info("job missed a set time, so it runs now", "job", j.Job.Name, "set_time", setTime)
			// The start has passed, so the job runs without a wait. Jobs with
			// the same start run in the order of the list.
			next[i] = start
			continue
		}
		next[i] = Next(j.Times, s.Location, start)
	}
	for {
		i := earliest(next)
		if i < 0 {
			<-ctx.Done()
			return
		}
		if !waitUntil(ctx, s.Jobs[i].Job.Name, next[i]) {
			return
		}
		now := time.Now()
		run(ctx, store, s.Jobs[i].Job)
		// The set times up to now are covered by this run. The set times that
		// passed during the run start the job once more.
		next[i] = Next(s.Jobs[i].Times, s.Location, now)
	}
}

// earliest returns the index of the earliest time of next, the first one of
// equal times. It leaves out the zero time of a job with no times. It returns
// -1 when no time is left.
func earliest(next []time.Time) int {
	found := -1
	for i, t := range next {
		if t.IsZero() {
			continue
		}
		if found < 0 || t.Before(next[found]) {
			found = i
		}
	}
	return found
}

// waitUntil waits until the set time at of the job name. It reports false when
// ctx ends first.
func waitUntil(ctx context.Context, name string, at time.Time) bool {
	for {
		if ctx.Err() != nil {
			return false
		}
		wait := time.Until(at)
		if wait <= 0 {
			return true
		}
		wait = min(wait, maxWait)
		slog.Debug("waiting for the set time", "job", name, "set_time", at, "wait", wait)
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return false
		case <-timer.C:
			// The loop compares the clock with the set time again.
		}
	}
}

// run runs j once, logs the start and the end, and then adds the run to
// store. A panic of j is a failure of the run, and the log holds its stack.
// An error that j returns after ctx ended makes a stopped run: run logs the
// stop and adds no row, so the job runs again at the next start. run logs a
// failed write of the run and returns.
func run(ctx context.Context, store *Store, j Job) {
	startedAt := time.Now()
	slog.Info("job started", "job", j.Name)
	stack, err := call(ctx, j)
	// time.Since uses the monotonic clock, so the end stays after the start
	// also when the wall clock goes back during the run.
	endedAt := startedAt.Add(time.Since(startedAt))
	switch {
	case stack != nil:
		slog.Error("job failed", "job", j.Name, "error", err, "stack", string(stack))
	case err != nil && ctx.Err() != nil:
		slog.Info("job stopped, so its run is not recorded", "job", j.Name, "error", err)
		return
	case err != nil:
		slog.Error("job failed", "job", j.Name, "error", err)
	default:
		slog.Info("job ended", "job", j.Name)
	}
	recordCtx, cancel := recordContext(ctx)
	defer cancel()
	r := Run{JobName: j.Name, StartedAt: startedAt, EndedAt: endedAt, Err: err}
	if err := store.Record(recordCtx, r); err != nil {
		slog.Error("job run not recorded", "job", j.Name, "error", err)
	}
}

// recordContext returns the context for the write of a finished run. The end
// of ctx does not end it, so that a termination signal loses no row of a run
// that ended, when the write ends within its limit. After ctx ended, the write
// has at most stopRecordLimit.
func recordContext(ctx context.Context) (context.Context, context.CancelFunc) {
	detached := context.WithoutCancel(ctx)
	if ctx.Err() != nil {
		return context.WithTimeout(detached, stopRecordLimit)
	}
	return context.WithCancel(detached)
}

// call calls j.Run and recovers a panic of it. After a panic, it returns the
// stack, and the panic as an error that wraps a panic value of type error.
func call(ctx context.Context, j Job) (stack []byte, err error) {
	defer func() {
		r := recover()
		if r == nil {
			return
		}
		stack = debug.Stack()
		// A panic with an error keeps that error for errors.Is and errors.As.
		if e, ok := r.(error); ok {
			err = fmt.Errorf("panic: %w", e)
		} else {
			err = fmt.Errorf("panic: %v", r)
		}
	}()
	return nil, j.Run(ctx)
}
