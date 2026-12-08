package valuation

import (
	"context"
	"fmt"
	"time"

	"github.com/mkuri/p-switch/internal/asset"
	"github.com/mkuri/p-switch/internal/core/japantime"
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

// On returns the valuation of the day of on in Japan time. A time at
// midnight in UTC is its own day. It reads the newest holding record on or
// before the day of each account and asset, the accounts that are not in use
// included, and the price in yen on the day of each asset. The number of
// queries is the same for any number of accounts and assets. The queries do
// not share one transaction, so a save between them can show in some reads
// only. The next call reads the saved state.
func (s *Service) On(ctx context.Context, on time.Time) (Valuation, error) {
	day := japantime.Day(on)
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

// Today returns the valuation of today in Japan time, as On does, with the
// changes of its total from the day before and from a month before, and the
// allocation of today by asset, by account, and by asset kind. It
// computes each earlier day as On does, so it sends three times the queries
// of On, for any number of accounts and assets. The three days do not share
// one transaction, so a save between them can show in some days only, and a
// change can compare two saved states. The next call reads the saved state.
func (s *Service) Today(ctx context.Context) (TodayValuation, error) {
	today, err := s.On(ctx, time.Now())
	if err != nil {
		return TodayValuation{}, err
	}
	dayBefore, monthBefore := earlierDays(today.On)
	before, err := s.On(ctx, dayBefore)
	if err != nil {
		return TodayValuation{}, err
	}
	monthAgo, err := s.On(ctx, monthBefore)
	if err != nil {
		return TodayValuation{}, err
	}
	return TodayValuation{
		Valuation:       today,
		FromDayBefore:   changeFrom(before, today),
		FromMonthBefore: changeFrom(monthAgo, today),
		Allocation:      allocate(today),
	}, nil
}

// Trend returns the total of each day of the period that ends today in Japan
// time, with its breakdown by asset kind, the oldest day first. Each day has
// the valuation that On gives for that day. The period starts as firstDay
// gives it, and never before the date of the oldest holding record. No
// holding record gives no day. Every period has one entry for each day, with
// no grouping by week or by month. It reads the database with four queries,
// whatever the length of the period and the number of accounts and assets:
// the oldest holding record, the holdings of the period, and the two queries
// of the prices in yen of the period. The queries do not share one
// transaction, as in On. The oldest holding record bounds the length of the
// whole period: the dates of the holding records are trusted, so the result
// holds every day from the oldest record to today in memory. It returns an
// error for an unknown period, before any query.
func (s *Service) Trend(ctx context.Context, period Period) ([]DayTotal, error) {
	return s.TrendUntil(ctx, period, japantime.Today())
}

// TrendUntil returns the trend of the period that ends on the day of last in
// Japan time, as Trend does for today. A time at midnight in UTC is its own
// day, so the day of a valuation gives a trend that ends on that day.
func (s *Service) TrendUntil(ctx context.Context, period Period, last time.Time) ([]DayTotal, error) {
	if !period.valid() {
		return nil, fmt.Errorf("valuation: unknown period %d", period)
	}
	today := japantime.Day(last)
	oldest, ok, err := s.holdings.OldestHeldOn(ctx)
	if err != nil {
		return nil, err
	}
	first, _ := firstDay(period, today, oldest)
	if !ok || first.After(today) {
		return nil, nil
	}
	holdings, err := s.holdings.HoldingsBetween(ctx, first, today)
	if err != nil {
		return nil, err
	}
	prices, err := s.prices.PricesInYenBetween(ctx, first, today)
	if err != nil {
		return nil, err
	}
	if len(holdings) != len(prices) {
		return nil, fmt.Errorf("valuation: %d days of holdings and %d days of prices from %s",
			len(holdings), len(prices), first.Format(time.DateOnly))
	}
	days := make([]DayTotal, len(holdings))
	for i, h := range holdings {
		days[i], err = dayTotal(valueOn(h.On, h.Holdings, prices[i].Prices))
		if err != nil {
			return nil, err
		}
	}
	return days, nil
}
