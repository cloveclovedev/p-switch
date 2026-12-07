package job

import (
	"context"
	"crypto/rand"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mkuri/p-switch/internal/core/config"
	"github.com/mkuri/p-switch/internal/core/database"
	"github.com/mkuri/p-switch/internal/core/database/databasetest"
)

// ping is a ping that fakePinger received.
type ping struct {
	slug string
	fail bool
	body string
}

// fakePinger records each ping, and answers with err.
type fakePinger struct {
	pings []ping
	err   error
}

func (p *fakePinger) Success(_ context.Context, slug string) error {
	p.pings = append(p.pings, ping{slug: slug})
	return p.err
}

func (p *fakePinger) Fail(_ context.Context, slug, body string) error {
	p.pings = append(p.pings, ping{slug: slug, fail: true, body: body})
	return p.err
}

func TestDailyHealthcheck(t *testing.T) {
	db, err := database.Open(databasetest.StartMigrated(t, rand.Text()), 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	store := NewStore(db)
	now := time.Now()
	// The set time of made-up-job passed about one hour ago, so a run in the
	// last hour covers it. The set time of the job is now, so it is due.
	settings := config.Worker{Location: time.UTC, Jobs: map[string]config.Job{
		"made-up-job":        {TimesOfDay: []config.TimeOfDay{timeOfDay(now.Add(-time.Hour))}},
		DailyHealthcheckName: {TimesOfDay: []config.TimeOfDay{timeOfDay(now)}},
	}}
	record := func(t *testing.T, name string, startedAt time.Time, err error) {
		t.Helper()
		r := Run{JobName: name, StartedAt: startedAt, EndedAt: startedAt.Add(time.Second), Err: err}
		if err := store.Record(t.Context(), r); err != nil {
			t.Fatal(err)
		}
	}
	reset := func(t *testing.T) {
		t.Helper()
		if _, err := db.ExecContext(t.Context(), `DELETE FROM job_runs`); err != nil {
			t.Fatal(err)
		}
	}
	runJobWith := func(t *testing.T, settings config.Worker, pinger Pinger) error {
		t.Helper()
		return DailyHealthcheck(store, settings, pinger).Run(t.Context())
	}
	runJob := func(t *testing.T, pinger Pinger) error {
		t.Helper()
		return runJobWith(t, settings, pinger)
	}

	t.Run("only successes", func(t *testing.T) {
		reset(t)
		record(t, DailyHealthcheckName, now.Add(-24*time.Hour), nil)
		// A failure before the previous run of the job was in its last ping.
		record(t, "made-up-job", now.Add(-25*time.Hour), withAmount("made-up old failure"))
		record(t, "made-up-job", now.Add(-30*time.Minute), nil)
		var p fakePinger
		if err := runJob(t, &p); err != nil {
			t.Fatalf("Run = %v, want nil", err)
		}
		if want := []ping{{slug: DailyHealthcheckName}}; !slices.Equal(p.pings, want) {
			t.Errorf("pings = %+v, want %+v", p.pings, want)
		}
	})

	t.Run("a failure", func(t *testing.T) {
		reset(t)
		// With no run of the job, it reads the last 24 hours.
		// A reason with a line break stays on the line of its job.
		record(t, "made-up-job", now.Add(-30*time.Minute), withAmount("made-up failure\nmade-up cause"))
		var p fakePinger
		if err := runJob(t, &p); err != nil {
			t.Fatalf("Run = %v, want nil", err)
		}
		if len(p.pings) != 1 || !p.pings[0].fail || p.pings[0].slug != DailyHealthcheckName {
			t.Fatalf("pings = %+v, want one failure ping to %s", p.pings, DailyHealthcheckName)
		}
		body := p.pings[0].body
		if !strings.Contains(body, "made-up-job") || !strings.Contains(body, "made-up failure; made-up cause") {
			t.Errorf("body = %q, want the job name and the reason", body)
		}
		if n := strings.Count(body, "\n"); n != 1 {
			t.Errorf("body = %q has %d lines, want one line for the one failure", body, n)
		}
		if strings.Contains(body, madeUpAmount) {
			t.Errorf("body = %q holds the amount of failure_reason", body)
		}
	})

	t.Run("a failure without an external reason", func(t *testing.T) {
		reset(t)
		startedAt := now.Add(-30 * time.Minute)
		record(t, "made-up-job", startedAt, errors.New("made-up failure of "+madeUpAmount))
		var p fakePinger
		if err := runJob(t, &p); err != nil {
			t.Fatalf("Run = %v, want nil", err)
		}
		if len(p.pings) != 1 || !p.pings[0].fail {
			t.Fatalf("pings = %+v, want one failure ping", p.pings)
		}
		want := "failed: made-up-job at " + startedAt.UTC().Format(time.RFC3339) + "\n"
		if got := p.pings[0].body; got != want {
			t.Errorf("body = %q, want %q, the job and the time only", got, want)
		}
	})

	// failureLines returns the lines of the body of the one failure ping in
	// pings.
	failureLines := func(t *testing.T, pings []ping) []string {
		t.Helper()
		if len(pings) != 1 || !pings[0].fail || pings[0].slug != DailyHealthcheckName {
			t.Fatalf("pings = %+v, want one failure ping to %s", pings, DailyHealthcheckName)
		}
		return strings.Split(strings.TrimSuffix(pings[0].body, "\n"), "\n")
	}
	// hasLine reports whether one of lines names the job and the reason.
	hasLine := func(lines []string, name, reason string) bool {
		return slices.ContainsFunc(lines, func(l string) bool {
			return strings.HasPrefix(l, "failed: "+name+" at ") && strings.HasSuffix(l, ": "+reason)
		})
	}

	t.Run("a failed ping of the previous run", func(t *testing.T) {
		reset(t)
		record(t, DailyHealthcheckName, now.Add(-24*time.Hour), nil)
		record(t, "made-up-job", now.Add(-3*time.Hour), withAmount("made-up failure"))
		// The previous run of the job sent no ping, so the failure of
		// made-up-job is not in any ping yet.
		record(t, DailyHealthcheckName, now.Add(-2*time.Hour), withAmount("made-up ping error"))
		record(t, "made-up-job", now.Add(-30*time.Minute), nil)
		var p fakePinger
		if err := runJob(t, &p); err != nil {
			t.Fatalf("Run = %v, want nil", err)
		}
		lines := failureLines(t, p.pings)
		if len(lines) != 2 || !hasLine(lines, "made-up-job", "made-up failure") ||
			!hasLine(lines, DailyHealthcheckName, "made-up ping error") {
			t.Errorf("body lines = %q, want the failure of made-up-job and of %s", lines, DailyHealthcheckName)
		}
	})

	t.Run("a failure before the last successful run", func(t *testing.T) {
		reset(t)
		record(t, "made-up-job", now.Add(-3*time.Hour), withAmount("made-up old failure"))
		// The successful run of the job sent the failure of made-up-job.
		record(t, DailyHealthcheckName, now.Add(-2*time.Hour), nil)
		record(t, DailyHealthcheckName, now.Add(-90*time.Minute), withAmount("made-up ping error"))
		record(t, "made-up-job", now.Add(-30*time.Minute), nil)
		var p fakePinger
		if err := runJob(t, &p); err != nil {
			t.Fatalf("Run = %v, want nil", err)
		}
		lines := failureLines(t, p.pings)
		if len(lines) != 1 || !hasLine(lines, DailyHealthcheckName, "made-up ping error") {
			t.Errorf("body lines = %q, want only the failure of %s", lines, DailyHealthcheckName)
		}
	})

	t.Run("no successful run of the job", func(t *testing.T) {
		reset(t)
		// With no successful run of the job, it reads the last 24 hours.
		record(t, "made-up-job", now.Add(-25*time.Hour), withAmount("made-up old failure"))
		record(t, "made-up-job", now.Add(-23*time.Hour), withAmount("made-up failure"))
		record(t, DailyHealthcheckName, now.Add(-2*time.Hour), withAmount("made-up ping error"))
		record(t, "made-up-job", now.Add(-30*time.Minute), nil)
		var p fakePinger
		if err := runJob(t, &p); err != nil {
			t.Fatalf("Run = %v, want nil", err)
		}
		lines := failureLines(t, p.pings)
		if len(lines) != 2 || !hasLine(lines, "made-up-job", "made-up failure") ||
			!hasLine(lines, DailyHealthcheckName, "made-up ping error") {
			t.Errorf("body lines = %q, want the failures of the last 24 hours only", lines)
		}
	})

	t.Run("a missed set time", func(t *testing.T) {
		reset(t)
		// The last run of made-up-job started before its last set time.
		record(t, "made-up-job", now.Add(-2*time.Hour), nil)
		var p fakePinger
		if err := runJob(t, &p); err != nil {
			t.Fatalf("Run = %v, want nil", err)
		}
		if len(p.pings) != 1 || !p.pings[0].fail {
			t.Fatalf("pings = %+v, want one failure ping", p.pings)
		}
		if body := p.pings[0].body; !strings.Contains(body, "missed: made-up-job") {
			t.Errorf("body = %q, want made-up-job as missed", body)
		}
	})

	t.Run("a set time after the set time of the job", func(t *testing.T) {
		reset(t)
		// The set time of made-up-job passed after the set time of the job,
		// for example during a long run of another job. made-up-job waits for
		// its turn after the job, so it did not miss it.
		later := config.Worker{Location: time.UTC, Jobs: map[string]config.Job{
			"made-up-job":        {TimesOfDay: []config.TimeOfDay{timeOfDay(now.Add(-time.Hour))}},
			DailyHealthcheckName: {TimesOfDay: []config.TimeOfDay{timeOfDay(now.Add(-2 * time.Hour))}},
		}}
		record(t, "made-up-job", now.Add(-3*time.Hour), nil)
		var p fakePinger
		if err := runJobWith(t, later, &p); err != nil {
			t.Fatalf("Run = %v, want nil", err)
		}
		if want := []ping{{slug: DailyHealthcheckName}}; !slices.Equal(p.pings, want) {
			t.Errorf("pings = %+v, want %+v", p.pings, want)
		}
	})

	t.Run("failed ping", func(t *testing.T) {
		reset(t)
		record(t, "made-up-job", now.Add(-30*time.Minute), nil)
		p := fakePinger{err: errors.New("made-up ping error")}
		if err := runJob(t, &p); !errors.Is(err, p.err) {
			t.Errorf("Run = %v, want %v", err, p.err)
		}
	})

	t.Run("no pinger", func(t *testing.T) {
		reset(t)
		record(t, "made-up-job", now.Add(-30*time.Minute), withAmount("made-up failure"))
		if err := runJob(t, nil); err != nil {
			t.Errorf("Run = %v, want nil", err)
		}
	})
}

// madeUpAmount is a made-up amount in the text of the errors of the tests.
const madeUpAmount = "12345.67 JPY"

// externalError is an error of a job with a reason that may leave the home
// server.
type externalError struct {
	text, external string
}

func (e externalError) Error() string { return e.text }

func (e externalError) FailureReasonExternal() string { return e.external }

// withAmount returns an error whose text holds reason and madeUpAmount, and
// whose external reason is reason only.
func withAmount(reason string) error {
	return externalError{text: reason + ": " + madeUpAmount, external: reason}
}

// timeOfDay returns the time of day of t in UTC.
func timeOfDay(t time.Time) config.TimeOfDay {
	t = t.UTC()
	return config.TimeOfDay{Hour: t.Hour(), Minute: t.Minute()}
}
