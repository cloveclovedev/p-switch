package job

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// recordLimit limits the write of one run record, so that a database that
// does not answer keeps the next job waiting for at most this time.
const recordLimit = 10 * time.Second

// stopRecordLimit limits the write of a run record that starts after the
// context of the run ended, to help worker stop within stop_grace_period of
// compose.yaml.
const stopRecordLimit = 5 * time.Second

// readLimit limits the read of the run records when worker starts.
const readLimit = 10 * time.Second

// emptyReason is the reason of a failure whose error has only white space as
// its text. job_runs refuses an empty reason.
const emptyReason = "error with no text"

// result returns the result of r for job_runs, and the reason of a failure.
// The reason is NULL for a success.
func (r Run) result() (result string, reason sql.NullString) {
	if r.Err == nil {
		return "success", sql.NullString{}
	}
	text := validText(r.Err.Error())
	// strings.TrimSpace removes the characters of unicode.White_Space, the
	// same list as the constraint job_runs_failure_reason_not_empty.
	if strings.TrimSpace(text) == "" {
		text = emptyReason
	}
	return "failure", sql.NullString{String: text, Valid: true}
}

// externalReasoner is an error that gives the reason of its failure that may
// leave the home server. That reason holds no amount, no quantity, and no
// account number.
type externalReasoner interface {
	FailureReasonExternal() string
}

// externalReason returns the reason of the failure of r that may leave the
// home server, for the column failure_reason_external. It is the text of
// FailureReasonExternal of the first error in the tree of r.Err that has the
// method. It is NULL for a success, for an error without the method, and
// for a text of only white space, which job_runs refuses.
func (r Run) externalReason() sql.NullString {
	var e externalReasoner
	if r.Err == nil || !errors.As(r.Err, &e) {
		return sql.NullString{}
	}
	text := validText(e.FailureReasonExternal())
	// The same list of white space as the constraint
	// job_runs_failure_reason_external_not_empty.
	if strings.TrimSpace(text) == "" {
		return sql.NullString{}
	}
	return sql.NullString{String: text, Valid: true}
}

// validText returns s for a PostgreSQL text. PostgreSQL text refuses a NUL
// byte and invalid UTF-8, so both become U+FFFD.
func validText(s string) string {
	return strings.ToValidUTF8(strings.ReplaceAll(s, "\x00", "\uFFFD"), "\uFFFD")
}

// Store writes the run records in PostgreSQL.
type Store struct {
	db *sql.DB
}

// NewStore returns a store on db.
func NewStore(db *sql.DB) *Store {
	return &Store{db: db}
}

// Record adds r to job_runs as one row.
func (s *Store) Record(ctx context.Context, r Run) error {
	ctx, cancel := context.WithTimeout(ctx, recordLimit)
	defer cancel()
	result, reason := r.result()
	_, err := s.db.ExecContext(ctx, `INSERT INTO job_runs
		(job_name, started_at, ended_at, result, failure_reason, failure_reason_external)
		VALUES ($1, $2, $3, $4, $5, $6)`,
		r.JobName, r.StartedAt, r.EndedAt, result, reason, r.externalReason())
	if err != nil {
		return fmt.Errorf("record the run of job %q: %w", r.JobName, err)
	}
	return nil
}

// LastStarts returns the latest started_at of each job in job_runs, by the
// name of the job. A job with no row is not in the map.
func (s *Store) LastStarts(ctx context.Context) (map[string]time.Time, error) {
	ctx, cancel := context.WithTimeout(ctx, readLimit)
	defer cancel()
	rows, err := s.db.QueryContext(ctx, `SELECT job_name, max(started_at) FROM job_runs GROUP BY job_name`)
	if err != nil {
		return nil, fmt.Errorf("read the last runs of the jobs: %w", err)
	}
	defer rows.Close()
	lastStarts := make(map[string]time.Time)
	for rows.Next() {
		var name string
		var startedAt time.Time
		if err := rows.Scan(&name, &startedAt); err != nil {
			return nil, fmt.Errorf("read the last runs of the jobs: %w", err)
		}
		lastStarts[name] = startedAt
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read the last runs of the jobs: %w", err)
	}
	return lastStarts, nil
}

// LastSuccessStart returns the latest started_at of the successful runs of
// the job name in job_runs. ok is false when the job has no successful run.
func (s *Store) LastSuccessStart(ctx context.Context, name string) (startedAt time.Time, ok bool, err error) {
	ctx, cancel := context.WithTimeout(ctx, readLimit)
	defer cancel()
	var last sql.NullTime
	if err := s.db.QueryRowContext(ctx, `SELECT max(started_at) FROM job_runs
		WHERE job_name = $1 AND result = 'success'`, name).Scan(&last); err != nil {
		return time.Time{}, false, fmt.Errorf("read the last successful run of job %q: %w", name, err)
	}
	return last.Time, last.Valid, nil
}

// Failure is a failed run in job_runs. It holds only the items that may
// leave the home server, so it has no failure_reason.
type Failure struct {
	JobName   string
	StartedAt time.Time
	// ReasonExternal is failure_reason_external, and empty when the run has
	// none.
	ReasonExternal string
}

// Failures returns the failed runs in job_runs that started after since, in
// the order of their start.
func (s *Store) Failures(ctx context.Context, since time.Time) ([]Failure, error) {
	ctx, cancel := context.WithTimeout(ctx, readLimit)
	defer cancel()
	rows, err := s.db.QueryContext(ctx, `SELECT job_name, started_at,
		coalesce(failure_reason_external, '') FROM job_runs
		WHERE result = 'failure' AND started_at > $1 ORDER BY started_at, id`, since)
	if err != nil {
		return nil, fmt.Errorf("read the failed runs: %w", err)
	}
	defer rows.Close()
	var failures []Failure
	for rows.Next() {
		var f Failure
		if err := rows.Scan(&f.JobName, &f.StartedAt, &f.ReasonExternal); err != nil {
			return nil, fmt.Errorf("read the failed runs: %w", err)
		}
		failures = append(failures, f)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read the failed runs: %w", err)
	}
	return failures, nil
}
