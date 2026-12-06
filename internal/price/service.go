package price

import "context"

// Service reads the prices for the pages.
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
