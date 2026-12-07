package job

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mkuri/p-switch/internal/core/config"
	"github.com/mkuri/p-switch/internal/core/database"
	"github.com/mkuri/p-switch/internal/core/database/databasetest"
)

// recordedRun is a row of job_runs.
type recordedRun struct {
	jobName            string
	startedAt, endedAt time.Time
	result             string
	failureReason      sql.NullString
}

func recordedRuns(t *testing.T, db *sql.DB) []recordedRun {
	t.Helper()
	rows, err := db.QueryContext(t.Context(), `SELECT job_name, started_at, ended_at,
		result, failure_reason FROM job_runs ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var runs []recordedRun
	for rows.Next() {
		var r recordedRun
		if err := rows.Scan(&r.jobName, &r.startedAt, &r.endedAt, &r.result, &r.failureReason); err != nil {
			t.Fatal(err)
		}
		runs = append(runs, r)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return runs
}

func TestRun_RecordsEachRun(t *testing.T) {
	db, err := database.Open(databasetest.StartMigrated(t, rand.Text()), 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	store := NewStore(db)

	for _, tt := range []struct {
		name       string
		err        error
		wantResult string
		wantReason sql.NullString
	}{
		{"succeeds", nil, "success", sql.NullString{}},
		{"fails", errors.New("made-up failure"), "failure", sql.NullString{String: "made-up failure", Valid: true}},
		{"fails-with-blank-error", errors.New(" \n"), "failure", sql.NullString{String: emptyReason, Valid: true}},
		{"fails-with-binary-error", errors.New("bad\x00response\xff"), "failure", sql.NullString{String: "bad\uFFFDresponse\uFFFD", Valid: true}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			before := recordedRuns(t, db)
			var jobStart, jobReturn time.Time
			var rowsDuringRun []recordedRun
			run(t.Context(), store, Job{Name: tt.name, Run: func(context.Context) error {
				jobStart = time.Now()
				rowsDuringRun = recordedRuns(t, db)
				// The clock of the host may give the same value twice in a row.
				time.Sleep(time.Millisecond)
				jobReturn = time.Now()
				return tt.err
			}})
			if len(rowsDuringRun) != len(before) {
				t.Errorf("%d rows while the job ran, want %d, no row of the run", len(rowsDuringRun), len(before))
			}
			runs := recordedRuns(t, db)
			if len(runs) != len(before)+1 {
				t.Fatalf("%d rows after the run, want %d", len(runs), len(before)+1)
			}
			got := runs[len(runs)-1]
			if got.jobName != tt.name || got.result != tt.wantResult || got.failureReason != tt.wantReason {
				t.Errorf("row = %q, %q, %v, want %q, %q, %v",
					got.jobName, got.result, got.failureReason, tt.name, tt.wantResult, tt.wantReason)
			}
			if got.startedAt.After(jobStart) {
				t.Errorf("started_at = %v, after the start of the job at %v", got.startedAt, jobStart)
			}
			// ended_at follows the monotonic clock from started_at, so it may
			// differ from time.Now() by some microseconds. The run in the row
			// covers the job when it lasts as long as the job, in the
			// microseconds that PostgreSQL keeps.
			if run, job := got.endedAt.Sub(got.startedAt), jobReturn.Sub(jobStart); run < job-time.Microsecond {
				t.Errorf("ended_at = %v, %v after started_at, shorter than the job of %v", got.endedAt, run, job)
			}
		})
	}
}

func TestRun_AfterTheStop(t *testing.T) {
	db, err := database.Open(databasetest.StartMigrated(t, rand.Text()), 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	store := NewStore(db)

	for _, tt := range []struct {
		name     string
		err      error
		wantRows int
	}{
		{"returns-nil", nil, 1},
		{"returns-error", errors.New("made-up stop"), 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			run(ctx, store, Job{Name: tt.name, Run: func(ctx context.Context) error {
				// The termination signal comes during the run.
				cancel()
				<-ctx.Done()
				return tt.err
			}})
			var got []recordedRun
			for _, r := range recordedRuns(t, db) {
				if r.jobName == tt.name {
					got = append(got, r)
				}
			}
			if len(got) != tt.wantRows {
				t.Fatalf("rows of the job: %v, want %d", got, tt.wantRows)
			}
			if tt.wantRows == 1 && got[0].result != "success" {
				t.Errorf("result = %q, want success", got[0].result)
			}
		})
	}
}

func TestRun_CatchesUpFromTheRecords(t *testing.T) {
	db, err := database.Open(databasetest.StartMigrated(t, rand.Text()), 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	store := NewStore(db)

	// The set time is about two hours ago, so the last set time is then, and
	// the next one is about 22 hours later, after the end of the test.
	setTime := time.Now().UTC().Add(-2 * time.Hour)
	tod := config.TimeOfDay{Hour: setTime.Hour(), Minute: setTime.Minute()}
	old := time.Now().Add(-48 * time.Hour)
	if _, err := db.ExecContext(t.Context(), `INSERT INTO job_runs
		(job_name, started_at, ended_at, result, failure_reason)
		VALUES ('prices', $1, $1, 'failure', 'made-up failure'), ('other', $2, $2, 'success', NULL)`,
		old, time.Now()); err != nil {
		t.Fatal(err)
	}

	// startOnce runs worker once with the records, and returns the number of
	// starts of the job prices. When the job starts, startOnce waits for the
	// row of the run before it stops worker. When the job does not start within wait,
	// startOnce stops worker. When wantRun is false, a read of the records
	// that lasts longer than wait ends with context.Canceled, and startOnce
	// accepts that error.
	startOnce := func(t *testing.T, wait time.Duration, wantRun bool) int {
		t.Helper()
		var mu sync.Mutex
		starts := 0
		started := make(chan struct{}, 1)
		s := Schedule{Location: time.UTC, Jobs: []Scheduled{{Job{Name: "prices", Run: func(context.Context) error {
			mu.Lock()
			starts++
			mu.Unlock()
			started <- struct{}{}
			return nil
		}}, []config.TimeOfDay{tod}}}}
		before := len(recordedRuns(t, db))
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() { done <- s.Run(ctx, store) }()
		select {
		case <-started:
			// The job returns and then the row is written, within recordLimit.
			deadline := time.Now().Add(2 * recordLimit)
			for len(recordedRuns(t, db)) == before && time.Now().Before(deadline) {
				time.Sleep(10 * time.Millisecond)
			}
		case err := <-done:
			t.Fatalf("Run = %v before the job started, want it to keep running", err)
		case <-time.After(wait):
		}
		cancel()
		if err := <-done; err != nil && (wantRun || !errors.Is(err, context.Canceled)) {
			t.Fatalf("Run = %v, want nil", err)
		}
		mu.Lock()
		defer mu.Unlock()
		return starts
	}

	// The first start runs the job, so a long wait does not slow the test.
	if got := startOnce(t, 30*time.Second, true); got != 1 {
		t.Errorf("first start: %d runs of the job, want 1", got)
	}
	runs := recordedRuns(t, db)
	if last := runs[len(runs)-1]; len(runs) != 3 || last.jobName != "prices" || last.result != "success" {
		t.Errorf("rows after the first start: %v, want one more row of prices", runs)
	}
	// The job would start right after the read of the records.
	if got := startOnce(t, time.Second, false); got != 0 {
		t.Errorf("second start: %d runs of the job, want 0", got)
	}
	if got := len(recordedRuns(t, db)); got != 3 {
		t.Errorf("%d rows after the second start, want 3", got)
	}
}

func TestStore_LastStarts(t *testing.T) {
	db, err := database.Open(databasetest.StartMigrated(t, rand.Text()), 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	store := NewStore(db)

	got, err := store.LastStarts(t.Context())
	if err != nil || len(got) != 0 {
		t.Fatalf("LastStarts = %v, %v, want an empty map with no rows", got, err)
	}
	// worker stops cleanly when the error of the read is context.Canceled.
	t.Run("cancelled before the read", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if _, err := store.LastStarts(ctx); !errors.Is(err, context.Canceled) {
			t.Errorf("LastStarts = %v, want context.Canceled", err)
		}
	})
	t.Run("cancelled during the read", func(t *testing.T) {
		// A lock in another transaction keeps the read waiting in PostgreSQL.
		tx, err := db.BeginTx(t.Context(), nil)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		if _, err := tx.ExecContext(t.Context(), `LOCK TABLE job_runs IN ACCESS EXCLUSIVE MODE`); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		done := make(chan error, 1)
		go func() {
			_, err := store.LastStarts(ctx)
			done <- err
		}()
		// Cancel only after the query waits for the lock.
		for deadline := time.Now().Add(readLimit); ; time.Sleep(10 * time.Millisecond) {
			var waiting bool
			if err := db.QueryRowContext(t.Context(), `SELECT EXISTS (SELECT 1 FROM pg_stat_activity
				WHERE pid <> pg_backend_pid() AND wait_event_type = 'Lock'
				AND query LIKE '%FROM job_runs GROUP BY job_name%')`).Scan(&waiting); err != nil {
				t.Fatal(err)
			}
			if waiting {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("the read did not wait for the lock")
			}
		}
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Errorf("LastStarts = %v, want context.Canceled", err)
		}
	})
	first := time.Date(2026, 1, 10, 6, 0, 0, 0, time.UTC)
	later := time.Date(2026, 1, 10, 18, 0, 0, 0, time.UTC)
	// The later run of prices is the failed one, and it is saved first.
	if _, err := db.ExecContext(t.Context(), `INSERT INTO job_runs
		(job_name, started_at, ended_at, result, failure_reason) VALUES
		('prices', $2, $2, 'failure', 'made-up failure'),
		('prices', $1, $1, 'success', NULL),
		('backup', $1, $1, 'success', NULL)`, first, later); err != nil {
		t.Fatal(err)
	}
	got, err = store.LastStarts(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || !got["prices"].Equal(later) || !got["backup"].Equal(first) {
		t.Errorf("LastStarts = %v, want prices at %v and backup at %v", got, later, first)
	}
}

func TestStore_LastSuccessStart(t *testing.T) {
	db, err := database.Open(databasetest.StartMigrated(t, rand.Text()), 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	store := NewStore(db)

	if got, ok, err := store.LastSuccessStart(t.Context(), "prices"); err != nil || ok {
		t.Fatalf("LastSuccessStart = %v, %v, %v, want no run with no rows", got, ok, err)
	}
	first := time.Date(2026, 1, 10, 6, 0, 0, 0, time.UTC)
	second := time.Date(2026, 1, 10, 12, 0, 0, 0, time.UTC)
	later := time.Date(2026, 1, 10, 18, 0, 0, 0, time.UTC)
	// The later run of prices is the failed one, and backup succeeded later.
	if _, err := db.ExecContext(t.Context(), `INSERT INTO job_runs
		(job_name, started_at, ended_at, result, failure_reason) VALUES
		('prices', $3, $3, 'failure', 'made-up failure'),
		('prices', $2, $2, 'success', NULL),
		('prices', $1, $1, 'success', NULL),
		('backup', $3, $3, 'success', NULL),
		('report', $3, $3, 'failure', 'made-up failure')`, first, second, later); err != nil {
		t.Fatal(err)
	}
	if got, ok, err := store.LastSuccessStart(t.Context(), "prices"); err != nil || !ok || !got.Equal(second) {
		t.Errorf("LastSuccessStart = %v, %v, %v, want %v", got, ok, err, second)
	}
	if got, ok, err := store.LastSuccessStart(t.Context(), "report"); err != nil || ok {
		t.Errorf("LastSuccessStart = %v, %v, %v, want no run with only a failed run", got, ok, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := store.LastSuccessStart(ctx, "prices"); !errors.Is(err, context.Canceled) {
		t.Errorf("LastSuccessStart = %v, want context.Canceled", err)
	}
}

func TestRunResult(t *testing.T) {
	for _, tt := range []struct {
		name       string
		err        error
		wantResult string
		wantReason sql.NullString
	}{
		{"success", nil, "success", sql.NullString{}},
		{"failure", errors.New("made-up failure"), "failure", sql.NullString{String: "made-up failure", Valid: true}},
		{"failure in spaces", errors.New(" made-up failure\n"), "failure", sql.NullString{String: " made-up failure\n", Valid: true}},
		{"empty error", errors.New(""), "failure", sql.NullString{String: emptyReason, Valid: true}},
		{"error of white space", errors.New("\t　\n"), "failure", sql.NullString{String: emptyReason, Valid: true}},
		{"NUL byte", errors.New("bad\x00response"), "failure", sql.NullString{String: "bad\uFFFDresponse", Valid: true}},
		{"invalid UTF-8", errors.New("bad response \xff\xfe"), "failure", sql.NullString{String: "bad response \uFFFD", Valid: true}},
		{"only a NUL byte", errors.New("\x00"), "failure", sql.NullString{String: "\uFFFD", Valid: true}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			result, reason := Run{JobName: "example", Err: tt.err}.result()
			if result != tt.wantResult || reason != tt.wantReason {
				t.Errorf("result = %q, %v, want %q, %v", result, reason, tt.wantResult, tt.wantReason)
			}
		})
	}
}

func TestRunExternalReason(t *testing.T) {
	for _, tt := range []struct {
		name string
		err  error
		want sql.NullString
	}{
		{"success", nil, sql.NullString{}},
		{"error without an external reason", errors.New("made-up failure of " + madeUpAmount), sql.NullString{}},
		{"external reason", withAmount("made-up kind"), sql.NullString{String: "made-up kind", Valid: true}},
		{"wrapped external reason", fmt.Errorf("made-up wrap: %w", withAmount("made-up kind")), sql.NullString{String: "made-up kind", Valid: true}},
		{"joined external reason", errors.Join(errors.New("made-up other"), withAmount("made-up kind")), sql.NullString{String: "made-up kind", Valid: true}},
		{"external reason of white space", externalError{text: "made-up failure", external: "\t　\n"}, sql.NullString{}},
		{"NUL byte", externalError{text: "made-up failure", external: "made-up\x00kind\xff"}, sql.NullString{String: "made-up�kind�", Valid: true}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := (Run{JobName: "example", Err: tt.err}).externalReason(); got != tt.want {
				t.Errorf("externalReason = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestStore_RecordKeepsTheFullReasonAndSendsTheExternalOne(t *testing.T) {
	db, err := database.Open(databasetest.StartMigrated(t, rand.Text()), 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	store := NewStore(db)
	startedAt := time.Date(2026, 1, 10, 6, 0, 0, 0, time.UTC)

	for _, tt := range []struct {
		name         string
		err          error
		wantExternal sql.NullString
	}{
		{"external", withAmount("made-up kind"), sql.NullString{String: "made-up kind", Valid: true}},
		{"no-external", errors.New("made-up failure: " + madeUpAmount), sql.NullString{}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := Run{JobName: tt.name, StartedAt: startedAt, EndedAt: startedAt, Err: tt.err}
			if err := store.Record(t.Context(), r); err != nil {
				t.Fatal(err)
			}
			var reason string
			var external sql.NullString
			if err := db.QueryRowContext(t.Context(), `SELECT failure_reason, failure_reason_external
				FROM job_runs WHERE job_name = $1`, tt.name).Scan(&reason, &external); err != nil {
				t.Fatal(err)
			}
			if reason != tt.err.Error() || !strings.Contains(reason, madeUpAmount) {
				t.Errorf("failure_reason = %q, want the full text %q", reason, tt.err.Error())
			}
			if external != tt.wantExternal {
				t.Errorf("failure_reason_external = %v, want %v", external, tt.wantExternal)
			}
			failures, err := store.Failures(t.Context(), startedAt.Add(-time.Second))
			if err != nil {
				t.Fatal(err)
			}
			i := slices.IndexFunc(failures, func(f Failure) bool { return f.JobName == tt.name })
			if i < 0 || failures[i].ReasonExternal != tt.wantExternal.String {
				t.Errorf("Failures = %+v, want %s with the external reason %q", failures, tt.name, tt.wantExternal.String)
			}
		})
	}
}
