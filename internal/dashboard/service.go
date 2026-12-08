package dashboard

import (
	"context"

	"github.com/mkuri/p-switch/internal/asset"
	"github.com/mkuri/p-switch/internal/core/japantime"
)

// Service finds the warnings of the dashboard.
type Service struct {
	accounts *asset.Service
	days     Days
}

// NewService returns a service that reads the newest holding record of each
// account from accounts, and finds the old ones with days.
func NewService(accounts *asset.Service, days Days) *Service {
	return &Service{accounts: accounts, days: days}
}

// OldHoldingRecords returns a warning for each account that is in use and
// whose newest holding record is old today in Japan time, in the order of
// the account id. It sends one query for any number of accounts. An account
// without a holding record gets no warning.
func (s *Service) OldHoldingRecords(ctx context.Context) ([]OldHoldingRecord, error) {
	records, err := s.accounts.NewestRecords(ctx)
	if err != nil {
		return nil, err
	}
	return oldHoldingRecords(japantime.Today(), s.days, records), nil
}
