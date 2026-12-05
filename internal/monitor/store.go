package monitor

import (
	"context"
	"database/sql"
	"fmt"
)

// Store reads the run records in PostgreSQL.
type Store struct {
	db *sql.DB
}

// NewStore returns a store on db.
func NewStore(db *sql.DB) *Store {
	return &Store{db: db}
}

// LastRuns returns the run with the latest start of each job in job_runs, in
// the order of the job name. Of two runs with the same start, the one saved
// last wins.
func (s *Store) LastRuns(ctx context.Context) ([]Run, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT ON (job_name)
		job_name, started_at, ended_at, result, coalesce(failure_reason, '')
		FROM job_runs ORDER BY job_name, started_at DESC, id DESC`)
	if err != nil {
		return nil, fmt.Errorf("list the last run of each job: %w", err)
	}
	defer rows.Close()
	var runs []Run
	for rows.Next() {
		var r Run
		if err := rows.Scan(&r.JobName, &r.StartedAt, &r.EndedAt, &r.Result, &r.FailureReason); err != nil {
			return nil, fmt.Errorf("list the last run of each job: %w", err)
		}
		runs = append(runs, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list the last run of each job: %w", err)
	}
	return runs, nil
}
