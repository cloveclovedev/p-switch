package schema_test

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

// jobRunRow is a row of job_runs. A nil field is NULL.
type jobRunRow struct {
	jobName, startedAt, endedAt any
	result, failureReason       any
}

const insertJobRun = `INSERT INTO job_runs (job_name, started_at, ended_at,
	result, failure_reason) VALUES ($1, $2, $3, $4, $5)`

func insertJobRunRow(ctx context.Context, db *sql.DB, r jobRunRow) error {
	_, err := db.ExecContext(ctx, insertJobRun, r.jobName, r.startedAt,
		r.endedAt, r.result, r.failureReason)
	return err
}

// validJobRun returns a valid row of a successful run.
func validJobRun() jobRunRow {
	return jobRunRow{
		jobName:   "example_job",
		startedAt: time.Date(2026, 1, 15, 3, 0, 0, 0, time.UTC),
		endedAt:   time.Date(2026, 1, 15, 3, 0, 5, 0, time.UTC),
		result:    "success",
	}
}

func TestJobRuns_AcceptsValidRows(t *testing.T) {
	db, ctx := openMigrated(t)

	for _, tt := range []struct {
		name   string
		change func(r *jobRunRow)
	}{
		{"success", func(r *jobRunRow) {}},
		{"failure with a reason", func(r *jobRunRow) { r.result, r.failureReason = "failure", "example error" }},
		{"failure with a reason in spaces", func(r *jobRunRow) { r.result, r.failureReason = "failure", " example error\n" }},
		{"same start and end", func(r *jobRunRow) { r.endedAt = r.startedAt }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := validJobRun()
			tt.change(&r)
			if err := insertJobRunRow(ctx, db, r); err != nil {
				t.Errorf("insert = %v, want nil", err)
			}
		})
	}
}

func TestJobRuns_RefusesWrongRows(t *testing.T) {
	db, ctx := openMigrated(t)

	for _, tt := range []struct {
		name       string
		change     func(r *jobRunRow)
		constraint string
	}{
		{"empty job name", func(r *jobRunRow) { r.jobName = "" }, "job_runs_job_name_not_empty"},
		{"other result", func(r *jobRunRow) { r.result = "canceled" }, "job_runs_result_check"},
		{"end before start", func(r *jobRunRow) {
			r.endedAt = r.startedAt.(time.Time).Add(-time.Microsecond)
		}, "job_runs_ended_at_not_before_started_at"},
		{"success with a reason", func(r *jobRunRow) { r.failureReason = "example error" }, "job_runs_failure_reason_items"},
		{"failure without a reason", func(r *jobRunRow) { r.result = "failure" }, "job_runs_failure_reason_items"},
		{"failure with an empty reason", func(r *jobRunRow) { r.result, r.failureReason = "failure", "" }, "job_runs_failure_reason_not_empty"},
		{"failure with a reason of spaces", func(r *jobRunRow) { r.result, r.failureReason = "failure", "   " }, "job_runs_failure_reason_not_empty"},
		{"failure with a reason of a newline", func(r *jobRunRow) { r.result, r.failureReason = "failure", "\n" }, "job_runs_failure_reason_not_empty"},
		{"failure with a reason of an ideographic space", func(r *jobRunRow) { r.result, r.failureReason = "failure", "\u3000" }, "job_runs_failure_reason_not_empty"},
		{"start at minus infinity", func(r *jobRunRow) { r.startedAt = "-infinity" }, "job_runs_times_finite"},
		{"end at infinity", func(r *jobRunRow) { r.endedAt = "infinity" }, "job_runs_times_finite"},
		{"start and end at infinity", func(r *jobRunRow) { r.startedAt, r.endedAt = "infinity", "infinity" }, "job_runs_times_finite"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := validJobRun()
			tt.change(&r)
			wantPgError(t, insertJobRunRow(ctx, db, r), "23514", tt.constraint)
		})
	}

	for _, tt := range []struct {
		column string
		change func(r *jobRunRow)
	}{
		{"job_name", func(r *jobRunRow) { r.jobName = nil }},
		{"started_at", func(r *jobRunRow) { r.startedAt = nil }},
		{"ended_at", func(r *jobRunRow) { r.endedAt = nil }},
		{"result", func(r *jobRunRow) { r.result = nil }},
	} {
		t.Run("NULL "+tt.column, func(t *testing.T) {
			r := validJobRun()
			tt.change(&r)
			err := insertJobRunRow(ctx, db, r)
			var pgErr *pgconn.PgError
			if !errors.As(err, &pgErr) || pgErr.Code != "23502" || pgErr.ColumnName != tt.column {
				t.Errorf("insert = %v, want the error 23502 of the column %s", err, tt.column)
			}
		})
	}

	var n int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM job_runs`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Errorf("rows of job_runs = %d, want 0", n)
	}
}
