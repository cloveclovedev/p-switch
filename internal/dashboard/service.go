package dashboard

import (
	"context"
	"time"

	"github.com/mkuri/p-switch/internal/asset"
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
// whose newest holding record is old on today, in the order of the account
// id. today is a day in Japan time, at midnight in UTC, such as
// japantime.Today gives. It sends one query for any number of accounts. An
// account without a holding record gets no warning.
func (s *Service) OldHoldingRecords(ctx context.Context, today time.Time) ([]OldHoldingRecord, error) {
	records, err := s.accounts.NewestRecords(ctx)
	if err != nil {
		return nil, err
	}
	return oldHoldingRecords(today, s.days, records), nil
}
