package dashboard

import (
	"context"
	"time"

	"github.com/mkuri/p-switch/internal/asset"
	"github.com/mkuri/p-switch/internal/price"
)

// Service finds the warnings of the dashboard.
type Service struct {
	accounts *asset.Service
	prices   *price.Service
	days     Days
}

// NewService returns a service that reads the newest holding record of each
// account from accounts, and the newest saved price of each asset and the
// date of each coefficient from prices, and finds the old ones with days.
func NewService(accounts *asset.Service, prices *price.Service, days Days) *Service {
	return &Service{accounts: accounts, prices: prices, days: days}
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

// OldPrices returns a warning for each asset whose newest saved price is old
// on today, in the order of registration. today is a day as
// OldHoldingRecords takes it. held reports whether an account holds the asset
// with the id on today. An asset that no account holds gets a warning only
// when it is the base asset of an estimated asset that an account holds. An
// asset with the price method fixed, and an asset without a saved price, get
// no warning. It sends one query for any number of assets.
func (s *Service) OldPrices(ctx context.Context, today time.Time, held func(id int64) bool) ([]OldPrice, error) {
	prices, err := s.prices.NewestPrices(ctx, today)
	if err != nil {
		return nil, err
	}
	return oldPrices(today, s.days.Price, prices, held), nil
}

// OldCoefficients returns a warning for each asset with the price method
// estimate whose coefficient was last changed too long before today, in the
// order of registration. today is a day as OldHoldingRecords takes it. held
// reports whether an account holds the asset with the id on today. An asset
// that no account holds gets no warning. It sends one query for any number of
// assets.
func (s *Service) OldCoefficients(ctx context.Context, today time.Time, held func(id int64) bool) ([]OldCoefficient, error) {
	coefficients, err := s.prices.Coefficients(ctx)
	if err != nil {
		return nil, err
	}
	return oldCoefficients(today, s.days.Coefficient, coefficients, held), nil
}
