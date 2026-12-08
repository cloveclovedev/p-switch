package valuation

import (
	"context"
	"time"

	"github.com/mkuri/p-switch/internal/asset"
	"github.com/mkuri/p-switch/internal/price"
)

// Service computes the valuation of a day.
type Service struct {
	holdings *asset.Service
	prices   *price.Service
}

// NewService returns a service that reads the quantities from holdings and
// the prices in yen from prices.
func NewService(holdings *asset.Service, prices *price.Service) *Service {
	return &Service{holdings: holdings, prices: prices}
}

// japan is Japan Standard Time, which has no daylight saving time.
var japan = time.FixedZone("JST", 9*60*60)

// japanDay returns the day of t in Japan time, at midnight in UTC.
func japanDay(t time.Time) time.Time {
	y, m, d := t.In(japan).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// On returns the valuation of the day of on in Japan time. A time at
// midnight in UTC is its own day. It reads the newest holding record on or
// before the day of each account and asset, the accounts that are not in use
// included, and the price in yen on the day of each asset. The number of
// queries is the same for any number of accounts and assets. The queries do
// not share one transaction, so a save between them can show in some reads
// only. The next call reads the saved state.
func (s *Service) On(ctx context.Context, on time.Time) (Valuation, error) {
	day := japanDay(on)
	holdings, err := s.holdings.HoldingsOn(ctx, day)
	if err != nil {
		return Valuation{}, err
	}
	prices, err := s.prices.PricesInYen(ctx, day)
	if err != nil {
		return Valuation{}, err
	}
	return valueOn(day, holdings, prices), nil
}

// Today returns the valuation of today in Japan time, as On does.
func (s *Service) Today(ctx context.Context) (Valuation, error) {
	return s.On(ctx, time.Now())
}
