package price

import (
	"context"
	"time"

	"github.com/shopspring/decimal"
)

// Service reads the prices.
type Service struct {
	store *Store
}

// NewService returns a service that reads from store.
func NewService(store *Store) *Service {
	return &Service{store: store}
}

// Assets returns every asset definition except the price method fixed, in
// the order of registration.
func (s *Service) Assets(ctx context.Context) ([]Asset, error) {
	return s.store.Assets(ctx)
}

// AssetPrices returns the asset definition with id and every price of it,
// the newest date first. It returns ErrNotFound when no asset definition has
// the id, or when the asset has the price method fixed.
func (s *Service) AssetPrices(ctx context.Context, id int64) (AssetPrices, error) {
	a, err := s.store.Asset(ctx, id)
	if err != nil {
		return AssetPrices{}, err
	}
	prices, err := s.store.Prices(ctx, id)
	if err != nil {
		return AssetPrices{}, err
	}
	return AssetPrices{Asset: a, Prices: prices}, nil
}

// PriceInYen returns the price in yen of the asset definition with id on the
// day on, and whether one exists. on is a date: its calendar day in its own
// location is the day. The price is the newest price on or before the day. A
// price in another currency is multiplied by the newest rate on or before the
// day. No price, or no rate for a price in another currency, gives no price in
// yen and no error. It returns ErrNotFound when no asset definition has the
// id.
func (s *Service) PriceInYen(ctx context.Context, id int64, on time.Time) (decimal.Decimal, bool, error) {
	a, err := s.store.AssetOn(ctx, id, on)
	if err != nil {
		return decimal.Decimal{}, false, err
	}
	price, ok := a.Price()
	if !ok {
		return decimal.Decimal{}, false, nil
	}
	var rate decimal.NullDecimal
	if price.Currency != yen {
		if rate, err = s.store.RateOn(ctx, price.Currency, on); err != nil {
			return decimal.Decimal{}, false, err
		}
	}
	yenPrice, ok := InYen(price, rate)
	return yenPrice, ok, nil
}
