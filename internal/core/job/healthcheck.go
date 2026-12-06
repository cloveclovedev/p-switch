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
// has no run of its own.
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
// since the start of its previous run, or of the last 24 hours when it has no
// run. It sends a failure ping when it finds a failed run, or a job that
// missed its last set time. The text of the ping names each such job, its
// time, and the reason. Otherwise it sends a success ping. A failed ping is a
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

// findProblems returns one line for each failed run since the previous run of
// the job, and for each other job of settings that missed its last set time
// before now. The failed runs come first, in the order of their start.
func findProblems(ctx context.Context, store *Store, settings config.Worker, now time.Time) ([]string, error) {
	lastStarts, err := store.LastStarts(ctx)
	if err != nil {
		return nil, err
	}
	since, ok := lastStarts[DailyHealthcheckName]
	if !ok {
		since = now.Add(-healthcheckLookback)
	}
	failures, err := store.Failures(ctx, since)
	if err != nil {
		return nil, err
	}
	var problems []string
	for _, f := range failures {
		problems = append(problems, fmt.Sprintf("failed: %s at %s: %s",
			f.JobName, f.StartedAt.In(settings.Location).Format(time.RFC3339), f.Reason))
	}
	for _, name := range slices.Sorted(maps.Keys(settings.Jobs)) {
		if name == DailyHealthcheckName {
			continue
		}
		if setTime, ok := missed(settings.Jobs[name].TimesOfDay, settings.Location, now, lastStarts[name]); ok {
			problems = append(problems, fmt.Sprintf("missed: %s at %s: no run since the set time",
				name, setTime.Format(time.RFC3339)))
		}
	}
	return problems, nil
}
