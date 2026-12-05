package job

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"testing"
	"time"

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
			// PostgreSQL keeps microseconds.
			if got.endedAt.Before(jobReturn.Truncate(time.Microsecond)) {
				t.Errorf("ended_at = %v, before the job returned at %v", got.endedAt, jobReturn)
			}
		})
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
	} {
		t.Run(tt.name, func(t *testing.T) {
			result, reason := Run{JobName: "example", Err: tt.err}.result()
			if result != tt.wantResult || reason != tt.wantReason {
				t.Errorf("result = %q, %v, want %q, %v", result, reason, tt.wantResult, tt.wantReason)
			}
		})
	}
}
