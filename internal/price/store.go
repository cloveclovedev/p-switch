package price

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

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

// AssetOn returns the price method and the price currency of the asset
// definition with id, with its price of the newest date on or before on. It
// returns ErrNotFound when no asset definition has the id.
func (s *Store) AssetOn(ctx context.Context, id int64, on time.Time) (assetOn, error) {
	var a assetOn
	var value decimal.NullDecimal
	var currency sql.NullString
	err := s.db.QueryRowContext(ctx, `SELECT d.price_method, coalesce(d.price_currency, ''), p.value, p.currency
		FROM asset_definitions d
		LEFT JOIN LATERAL (SELECT value, currency FROM prices
			WHERE asset_definition_id = d.id AND priced_on <= $2
			ORDER BY priced_on DESC LIMIT 1) p ON true
		WHERE d.id = $1`, id, on.Format(time.DateOnly)).
		Scan(&a.Method, &a.Currency, &value, &currency)
	if errors.Is(err, sql.ErrNoRows) {
		return assetOn{}, ErrNotFound
	}
	if err != nil {
		return assetOn{}, fmt.Errorf("read the price of the asset definition %d on %s: %w", id, on.Format(time.DateOnly), err)
	}
	if value.Valid {
		a.Newest = &Quote{Value: value.Decimal, Currency: currency.String}
	}
	return a, nil
}

// RateOn returns the price in yen of one unit of currency with the newest
// date on or before on. The result is not valid when no such rate exists.
func (s *Store) RateOn(ctx context.Context, currency string, on time.Time) (decimal.NullDecimal, error) {
	var rate decimal.NullDecimal
	err := s.db.QueryRowContext(ctx, `SELECT value FROM prices
		WHERE target_currency = $1 AND priced_on <= $2
		ORDER BY priced_on DESC LIMIT 1`, currency, on.Format(time.DateOnly)).Scan(&rate)
	if errors.Is(err, sql.ErrNoRows) {
		return decimal.NullDecimal{}, nil
	}
	if err != nil {
		return decimal.NullDecimal{}, fmt.Errorf("read the rate of %s on %s: %w", currency, on.Format(time.DateOnly), err)
	}
	return rate, nil
}
