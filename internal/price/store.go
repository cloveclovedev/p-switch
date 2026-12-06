package price

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/shopspring/decimal"
)

// Store reads the asset definitions and their prices in PostgreSQL.
type Store struct {
	db *sql.DB
}

// NewStore returns a store on db.
func NewStore(db *sql.DB) *Store {
	return &Store{db: db}
}

// Assets returns every asset definition except the price method fixed, in
// the order of registration.
func (s *Store) Assets(ctx context.Context) ([]Asset, error) {
	const action = "list the asset definitions with prices"
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, code, price_method
		FROM asset_definitions WHERE price_method <> 'fixed' ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", action, err)
	}
	defer rows.Close()
	var assets []Asset
	for rows.Next() {
		var a Asset
		if err := rows.Scan(&a.ID, &a.Name, &a.Code, &a.PriceMethod); err != nil {
			return nil, fmt.Errorf("%s: %w", action, err)
		}
		assets = append(assets, a)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("%s: %w", action, err)
	}
	return assets, nil
}

// Asset returns the asset definition with id. It returns ErrNotFound when no
// asset definition has the id, or when the asset has the price method fixed.
func (s *Store) Asset(ctx context.Context, id int64) (Asset, error) {
	a := Asset{ID: id}
	err := s.db.QueryRowContext(ctx, `SELECT name, code, price_method
		FROM asset_definitions WHERE id = $1 AND price_method <> 'fixed'`, id).
		Scan(&a.Name, &a.Code, &a.PriceMethod)
	if errors.Is(err, sql.ErrNoRows) {
		return Asset{}, ErrNotFound
	}
	if err != nil {
		return Asset{}, fmt.Errorf("read the asset definition %d: %w", id, err)
	}
	return a, nil
}

// Prices returns every price of the asset definition with id, the newest
// date first, with the name and the code of the base asset of an estimated
// price.
func (s *Store) Prices(ctx context.Context, id int64) ([]Price, error) {
	action := fmt.Sprintf("list the prices of the asset definition %d", id)
	rows, err := s.db.QueryContext(ctx, `SELECT p.priced_on, p.value, p.currency,
		p.record_method, coalesce(p.source, ''), coalesce(b.name, ''), coalesce(b.code, ''),
		p.estimate_coefficient, p.recorded_at
		FROM prices p LEFT JOIN asset_definitions b ON b.id = p.estimate_base_id
		WHERE p.asset_definition_id = $1 ORDER BY p.priced_on DESC`, id)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", action, err)
	}
	defer rows.Close()
	var prices []Price
	for rows.Next() {
		var p Price
		var coefficient decimal.NullDecimal
		if err := rows.Scan(&p.PricedOn, &p.Value, &p.Currency, &p.Method, &p.Source,
			&p.BaseName, &p.BaseCode, &coefficient, &p.RecordedAt); err != nil {
			return nil, fmt.Errorf("%s: %w", action, err)
		}
		p.Coefficient = coefficient.Decimal
		prices = append(prices, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("%s: %w", action, err)
	}
	return prices, nil
}
