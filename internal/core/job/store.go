package job

import (
	"context"
	"database/sql"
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
	// PostgreSQL text refuses a NUL byte and invalid UTF-8, so both become
	// U+FFFD.
	text := strings.ToValidUTF8(strings.ReplaceAll(r.Err.Error(), "\x00", "\uFFFD"), "\uFFFD")
	// strings.TrimSpace removes the characters of unicode.White_Space, the
	// same list as the constraint job_runs_failure_reason_not_empty.
	if strings.TrimSpace(text) == "" {
		text = emptyReason
	}
	return "failure", sql.NullString{String: text, Valid: true}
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
		(job_name, started_at, ended_at, result, failure_reason)
		VALUES ($1, $2, $3, $4, $5)`,
		r.JobName, r.StartedAt, r.EndedAt, result, reason)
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

// Failure is a failed run in job_runs.
type Failure struct {
	JobName   string
	StartedAt time.Time
	Reason    string
}

// Failures returns the failed runs in job_runs that started after since, in
// the order of their start.
func (s *Store) Failures(ctx context.Context, since time.Time) ([]Failure, error) {
	ctx, cancel := context.WithTimeout(ctx, readLimit)
	defer cancel()
	rows, err := s.db.QueryContext(ctx, `SELECT job_name, started_at, failure_reason FROM job_runs
		WHERE result = 'failure' AND started_at > $1 ORDER BY started_at, id`, since)
	if err != nil {
		return nil, fmt.Errorf("read the failed runs: %w", err)
	}
	defer rows.Close()
	var failures []Failure
	for rows.Next() {
		var f Failure
		if err := rows.Scan(&f.JobName, &f.StartedAt, &f.Reason); err != nil {
			return nil, fmt.Errorf("read the failed runs: %w", err)
		}
		failures = append(failures, f)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read the failed runs: %w", err)
	}
	return failures, nil
}
