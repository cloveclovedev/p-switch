package job

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/mkuri/p-switch/internal/core/config"
)

// DailyHealthcheckName is the name of the job that reports the runs of the
// other jobs to Healthchecks.io. It is also the slug of its check.
const DailyHealthcheckName = "daily-healthcheck"

// healthcheckLookback is how far back the job reads the run records when it
// has no successful run of its own.
const healthcheckLookback = 24 * time.Hour

// Pinger sends the pings of a check of Healthchecks.io by its slug.
type Pinger interface {
	// Success sends a success ping.
	Success(ctx context.Context, slug string) error
	// Fail sends a failure ping with body as its text.
	Fail(ctx context.Context, slug, body string) error
}

// DailyHealthcheck returns the job that pings one check of Healthchecks.io
// with the result of every job of settings. It reads the run records in store
// since the start of its last successful run, or of the last 24 hours when it
// has no successful run. It sends a failure ping when it finds a failed run, or a job that
// missed its last set time. The text of the ping names each such job and its
// time. For a failed run, it adds failure_reason_external when the run has
// one, and never failure_reason, which can hold an amount. Otherwise it sends a success ping. A failed ping is a
// failure of the job. With a nil pinger, the job sends no ping and succeeds.
func DailyHealthcheck(store *Store, settings config.Worker, pinger Pinger) Job {
	return Job{Name: DailyHealthcheckName, Run: func(ctx context.Context) error {
		if pinger == nil {
			return nil
		}
		problems, err := findProblems(ctx, store, settings, time.Now())
		if err != nil {
			return err
		}
		if len(problems) == 0 {
			return pinger.Success(ctx, DailyHealthcheckName)
		}
		return pinger.Fail(ctx, DailyHealthcheckName, strings.Join(problems, "\n")+"\n")
	}}
}

// reasonLines replaces each line break of an external reason, so that each
// problem stays on one line of the body.
var reasonLines = strings.NewReplacer("\r\n", "; ", "\n", "; ", "\r", "; ")

// findProblems returns one line for each failed run since the last successful
// run of the job, and for each other job of settings that missed its last set time
// at or before the set time of the job that is due at now. A set time after
// that one can pass during another run, and its job then waits for its turn
// after this job, so it is not missed. The failed runs come first, in the
// order of their start.
func findProblems(ctx context.Context, store *Store, settings config.Worker, now time.Time) ([]string, error) {
	lastStarts, err := store.LastStarts(ctx)
	if err != nil {
		return nil, err
	}
	// A failed run of the job may have sent no ping, so the failures since
	// its last successful run are not in any ping yet.
	since, ok, err := store.LastSuccessStart(ctx, DailyHealthcheckName)
	if err != nil {
		return nil, err
	}
	if !ok {
		since = now.Add(-healthcheckLookback)
	}
	failures, err := store.Failures(ctx, since)
	if err != nil {
		return nil, err
	}
	var problems []string
	for _, f := range failures {
		line := fmt.Sprintf("failed: %s at %s", f.JobName, f.StartedAt.In(settings.Location).Format(time.RFC3339))
		if f.ReasonExternal != "" {
			line += ": " + reasonLines.Replace(f.ReasonExternal)
		}
		problems = append(problems, line)
	}
	due := previous(settings.Jobs[DailyHealthcheckName].TimesOfDay, settings.Location, now)
	if due.IsZero() {
		// The job runs without its own times only in a test.
		due = now
	}
	for _, name := range slices.Sorted(maps.Keys(settings.Jobs)) {
		if name == DailyHealthcheckName {
			continue
		}
		if setTime, ok := missed(settings.Jobs[name].TimesOfDay, settings.Location, due, lastStarts[name]); ok {
			problems = append(problems, fmt.Sprintf("missed: %s at %s: no run since the set time",
				name, setTime.Format(time.RFC3339)))
		}
	}
	return problems, nil
}
