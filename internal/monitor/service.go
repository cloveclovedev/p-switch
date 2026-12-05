package monitor

import "context"

// Service reads the run records for the page.
type Service struct {
	store *Store
}

// NewService returns a service that reads from store.
func NewService(store *Store) *Service {
	return &Service{store: store}
}

// LastRuns returns the run with the latest start of each job, in the order of
// the job name.
func (s *Service) LastRuns(ctx context.Context) ([]Run, error) {
	return s.store.LastRuns(ctx)
}
