package schema_test

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"io/fs"
	"regexp"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/mkuri/p-switch/internal/core/database"
	"github.com/mkuri/p-switch/internal/core/database/databasetest"
	"github.com/mkuri/p-switch/internal/core/database/schema"
)

// jobRunRow is a row of job_runs. A nil field is NULL.
type jobRunRow struct {
	jobName, startedAt, endedAt any
	result, failureReason       any
	failureReasonExternal       any
}

const insertJobRun = `INSERT INTO job_runs (job_name, started_at, ended_at,
	result, failure_reason, failure_reason_external) VALUES ($1, $2, $3, $4, $5, $6)`

func insertJobRunRow(ctx context.Context, db *sql.DB, r jobRunRow) error {
	_, err := db.ExecContext(ctx, insertJobRun, r.jobName, r.startedAt,
		r.endedAt, r.result, r.failureReason, r.failureReasonExternal)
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
		{"failure with an external reason", func(r *jobRunRow) {
			r.result, r.failureReason, r.failureReasonExternal = "failure", "example error", "example_job: timeout"
		}},
		{"failure with an external reason in spaces", func(r *jobRunRow) {
			r.result, r.failureReason, r.failureReasonExternal = "failure", "example error", " example_job: timeout\n"
		}},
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
		{"success with an external reason", func(r *jobRunRow) { r.failureReasonExternal = "example_job: timeout" }, "job_runs_failure_reason_external_failure_only"},
		{"failure with an empty external reason", func(r *jobRunRow) {
			r.result, r.failureReason, r.failureReasonExternal = "failure", "example error", ""
		}, "job_runs_failure_reason_external_not_empty"},
		{"failure with an external reason of spaces", func(r *jobRunRow) {
			r.result, r.failureReason, r.failureReasonExternal = "failure", "example error", "   "
		}, "job_runs_failure_reason_external_not_empty"},
		{"failure with an external reason of a newline", func(r *jobRunRow) {
			r.result, r.failureReason, r.failureReasonExternal = "failure", "example error", "\n"
		}, "job_runs_failure_reason_external_not_empty"},
		{"failure with an external reason of an ideographic space", func(r *jobRunRow) {
			r.result, r.failureReason, r.failureReasonExternal = "failure", "example error", "\u3000"
		}, "job_runs_failure_reason_external_not_empty"},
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

// TestJobRuns_TrimTheWhiteSpaceOfAccounts keeps the lists of white space of the
// failure reason and the external reason equal to the list of
// accounts_name_trimmed, which TestAccounts_RefusesWhiteSpaceThatGoTrims keeps
// equal to Go.
func TestJobRuns_TrimTheWhiteSpaceOfAccounts(t *testing.T) {
	db, ctx := openMigrated(t)

	btrimList := regexp.MustCompile(`btrim\(\w+, '([^']*)'::text\)`)
	list := func(constraint string) string {
		t.Helper()
		var expr string
		if err := db.QueryRowContext(ctx, `SELECT pg_get_expr(conbin, conrelid) FROM pg_constraint
			WHERE conname = $1`, constraint).Scan(&expr); err != nil {
			t.Fatalf("expression of %s: %v", constraint, err)
		}
		m := btrimList.FindAllStringSubmatch(expr, -1)
		if len(m) != 1 {
			t.Fatalf("expression of %s = %q, want one btrim with a list", constraint, expr)
		}
		return m[0][1]
	}
	want := list("accounts_name_trimmed")
	for _, constraint := range []string{"job_runs_failure_reason_not_empty", "job_runs_failure_reason_external_not_empty"} {
		if got := list(constraint); got != want {
			t.Errorf("list of %s = %+q, want the list of accounts_name_trimmed %+q", constraint, got, want)
		}
	}
}

// TestJobRuns_KeepTheRowsOfThePreviousVersion applies the migration of the
// external reason to a database that already holds runs. The rows stay, and the
// statements of the previous version still work.
func TestJobRuns_KeepTheRowsOfThePreviousVersion(t *testing.T) {
	const externalMigration = "migrations/20261207054754_job_runs_failure_reason_external.sql"
	cfg := databasetest.Start(t, rand.Text())
	files, err := fs.Glob(schema.Migrations, "migrations/*.sql")
	if err != nil {
		t.Fatal(err)
	}
	run := func(file string) {
		t.Helper()
		sql, err := fs.ReadFile(schema.Migrations, file)
		if err != nil {
			t.Fatal(err)
		}
		databasetest.Exec(t, cfg, string(sql))
	}
	found := false
	for _, file := range files { // fs.Glob sorts the names.
		if file == externalMigration {
			found = true
			break
		}
		run(file)
	}
	if !found {
		t.Fatalf("no migration %s", externalMigration)
	}
	databasetest.Exec(t, cfg, `INSERT INTO job_runs (job_name, started_at, ended_at, result,
		failure_reason) VALUES
		('example_job', '2026-01-15 03:00:00Z', '2026-01-15 03:00:05Z', 'success', NULL),
		('example_job', '2026-01-16 03:00:00Z', '2026-01-16 03:00:05Z', 'failure', 'example error')`)
	run(externalMigration)

	db, err := database.Open(cfg, timeout)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	ctx, cancel := context.WithTimeout(t.Context(), timeout)
	t.Cleanup(cancel)

	// The insert of the previous worker, without the column failure_reason_external.
	for _, r := range []jobRunRow{
		validJobRun(),
		{jobName: "example_job", startedAt: "2026-01-17 03:00:00Z", endedAt: "2026-01-17 03:00:05Z",
			result: "failure", failureReason: "example error"},
	} {
		if _, err := db.ExecContext(ctx, `INSERT INTO job_runs (job_name, started_at, ended_at,
			result, failure_reason) VALUES ($1, $2, $3, $4, $5)`,
			r.jobName, r.startedAt, r.endedAt, r.result, r.failureReason); err != nil {
			t.Errorf("insert of the previous version = %v, want nil", err)
		}
	}
	var rows, withExternal int
	if err := db.QueryRowContext(ctx, `SELECT count(*), count(failure_reason_external) FROM job_runs`).
		Scan(&rows, &withExternal); err != nil {
		t.Fatal(err)
	}
	if rows != 4 || withExternal != 0 {
		t.Errorf("rows = %d with %d external reasons, want 4 with 0", rows, withExternal)
	}
}
