// Package job runs the jobs of worker at the times of day of the settings.
package job

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"time"

	"github.com/mkuri/p-switch/internal/core/config"
)

// Job is one job of worker.
type Job struct {
	// Name is the name of the job in the settings.
	Name string
	// Run does the work of the job. An error means that the run failed.
	Run func(context.Context) error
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

// Run runs each job at its set times, one job at a time, until ctx ends. It
// waits for the earliest set time with a timer, and waits again when the timer
// fires early. A set time that passes during a run starts the job once, right
// after the run. A job with no times never runs. A failed job does not stop Run. When ctx ends during a run,
// Run returns after the job returns.
func (s Schedule) Run(ctx context.Context) {
	start := time.Now()
	next := make([]time.Time, len(s.Jobs))
	for i, j := range s.Jobs {
		next[i] = Next(j.Times, s.Location, start)
	}
	for {
		i := earliest(next)
		if !waitUntil(ctx, i, next) {
			return
		}
		now := time.Now()
		run(ctx, s.Jobs[i].Job)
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

// waitUntil waits until next[i]. With no job (i < 0), it waits until ctx ends.
// It reports false when ctx ends first.
func waitUntil(ctx context.Context, i int, next []time.Time) bool {
	if i < 0 {
		<-ctx.Done()
		return false
	}
	for {
		if ctx.Err() != nil {
			return false
		}
		wait := time.Until(next[i])
		if wait <= 0 {
			return true
		}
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

// run runs j once and logs the start and the end.
func run(ctx context.Context, j Job) {
	slog.Info("job started", "job", j.Name)
	if err := j.Run(ctx); err != nil {
		slog.Error("job failed", "job", j.Name, "error", err)
		return
	}
	slog.Info("job ended", "job", j.Name)
}
