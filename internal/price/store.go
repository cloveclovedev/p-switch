package price

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/shopspring/decimal"
)

// Store reads the asset definitions and their prices in PostgreSQL, and
// saves the prices.
type Store struct {
	db *sql.DB
	// q is db, or the transaction of InTx.
	q querier
}

// querier runs statements on a database or in a transaction.
type querier interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// NewStore returns a store on db.
func NewStore(db *sql.DB) *Store {
	return &Store{db: db, q: db}
}

// errNestedTx means that InTx ran on the store of a transaction.
var errNestedTx = errors.New("price: transaction in a transaction")

// InTx runs fn with a store in one transaction. It commits when fn returns
// nil, and rolls back otherwise. It returns errNestedTx on the store that it
// gives to fn. A deadlock or a serialization failure wraps errConflict.
func (s *Store) InTx(ctx context.Context, fn func(*Store) error) error {
	if s.db == nil {
		return errNestedTx
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin a transaction: %w", err)
	}
	defer tx.Rollback()
	// The store of the transaction has no db, so a nested InTx fails.
	if err := fn(&Store{q: tx}); err != nil {
		return conflictError(err)
	}
	if err := tx.Commit(); err != nil {
		return conflictError(fmt.Errorf("commit a transaction: %w", err))
	}
	return nil
}

// conflictError wraps errConflict around a deadlock and a serialization
// failure of PostgreSQL.
func conflictError(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && (pgErr.Code == "40P01" || pgErr.Code == "40001") {
		return fmt.Errorf("%w: %w", errConflict, err)
	}
	return err
}

// Assets returns every asset definition except the price method fixed, in
// the order of registration.
func (s *Store) Assets(ctx context.Context) ([]Asset, error) {
	const action = "list the asset definitions with prices"
	rows, err := s.q.QueryContext(ctx, `SELECT id, name, code, price_method, coalesce(price_currency, 'JPY')
		FROM asset_definitions WHERE price_method <> 'fixed' ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", action, err)
	}
	defer rows.Close()
	var assets []Asset
	for rows.Next() {
		var a Asset
		if err := rows.Scan(&a.ID, &a.Name, &a.Code, &a.PriceMethod, &a.Currency); err != nil {
			return nil, fmt.Errorf("%s: %w", action, err)
		}
		assets = append(assets, a)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("%s: %w", action, err)
	}
	return assets, nil
}

// NewestPrices returns every asset definition except the price method fixed,
// in the order of registration, with the base asset of an asset with the
// price method estimate, and the date of its saved price of the newest date
// on or before on. It reads them with one query, whatever the number of
// assets, and reads one price row for each asset through the index of the
// asset and the date.
func (s *Store) NewestPrices(ctx context.Context, on time.Time) ([]assetNewest, error) {
	action := fmt.Sprintf("list the date of the newest price of each asset definition on %s", on.Format(time.DateOnly))
	rows, err := s.q.QueryContext(ctx, `SELECT d.id, d.name, d.code, coalesce(d.estimate_base_id, 0), p.priced_on
		FROM asset_definitions d
		LEFT JOIN LATERAL (SELECT priced_on FROM prices
			WHERE asset_definition_id = d.id AND priced_on <= $1
			ORDER BY priced_on DESC LIMIT 1) p ON true
		WHERE d.price_method <> 'fixed'
		ORDER BY d.id`, on.Format(time.DateOnly))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", action, err)
	}
	defer rows.Close()
	var assets []assetNewest
	for rows.Next() {
		var a assetNewest
		var pricedOn sql.Null[time.Time]
		if err := rows.Scan(&a.ID, &a.Name, &a.Code, &a.BaseID, &pricedOn); err != nil {
			return nil, fmt.Errorf("%s: %w", action, err)
		}
		a.PricedOn = pricedOn.V
		assets = append(assets, a)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("%s: %w", action, err)
	}
	return assets, nil
}

// Coefficients returns every asset definition with the price method
// estimate, in the order of registration, with the date of the last change of
// its coefficient. It reads them with one query, whatever the number of
// assets.
func (s *Store) Coefficients(ctx context.Context) ([]Coefficient, error) {
	const action = "list the date of the coefficient of each estimated asset definition"
	rows, err := s.q.QueryContext(ctx, `SELECT id, name, code, estimate_coefficient_changed_on
		FROM asset_definitions WHERE price_method = 'estimate' ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", action, err)
	}
	defer rows.Close()
	var coefficients []Coefficient
	for rows.Next() {
		var c Coefficient
		if err := rows.Scan(&c.AssetID, &c.Name, &c.Code, &c.ChangedOn); err != nil {
			return nil, fmt.Errorf("%s: %w", action, err)
		}
		coefficients = append(coefficients, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("%s: %w", action, err)
	}
	return coefficients, nil
}

// Asset returns the asset definition with id. It returns ErrNotFound when no
// asset definition has the id, or when the asset has the price method fixed.
func (s *Store) Asset(ctx context.Context, id int64) (Asset, error) {
	return s.asset(ctx, id, "")
}

// LockAsset is Asset, and locks the asset definition against a change until
// the end of the transaction.
func (s *Store) LockAsset(ctx context.Context, id int64) (Asset, error) {
	return s.asset(ctx, id, " FOR SHARE")
}

// asset reads the asset definition with id, with the locking clause lock.
func (s *Store) asset(ctx context.Context, id int64, lock string) (Asset, error) {
	a := Asset{ID: id}
	err := s.q.QueryRowContext(ctx, `SELECT name, code, price_method, coalesce(price_currency, 'JPY')
		FROM asset_definitions WHERE id = $1 AND price_method <> 'fixed'`+lock, id).
		Scan(&a.Name, &a.Code, &a.PriceMethod, &a.Currency)
	if errors.Is(err, sql.ErrNoRows) {
		return Asset{}, ErrNotFound
	}
	if err != nil {
		return Asset{}, fmt.Errorf("read the asset definition %d: %w", id, err)
	}
	return a, nil
}

// LockEstimates returns every asset definition with the price method
// estimate, with its base asset and its coefficient, in the order of
// registration. It locks the asset definitions against a change until the end
// of the transaction.
func (s *Store) LockEstimates(ctx context.Context) ([]estimate, error) {
	const action = "list the asset definitions with the price method estimate"
	rows, err := s.q.QueryContext(ctx, `SELECT id, estimate_base_id, estimate_coefficient
		FROM asset_definitions WHERE price_method = 'estimate' ORDER BY id FOR SHARE`)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", action, err)
	}
	defer rows.Close()
	var estimates []estimate
	for rows.Next() {
		var e estimate
		if err := rows.Scan(&e.AssetID, &e.BaseID, &e.Coefficient); err != nil {
			return nil, fmt.Errorf("%s: %w", action, err)
		}
		estimates = append(estimates, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("%s: %w", action, err)
	}
	return estimates, nil
}

// SourcedAssets returns every asset definition with the price method source,
// with its code, its price currency, and its price source, in the order of
// registration.
func (s *Store) SourcedAssets(ctx context.Context) ([]sourced, error) {
	return s.sourcedAssets(ctx, "")
}

// LockSourcedAssets is SourcedAssets, and locks the asset definitions
// against a change until the end of the transaction.
func (s *Store) LockSourcedAssets(ctx context.Context) ([]sourced, error) {
	return s.sourcedAssets(ctx, " FOR SHARE")
}

// sourcedAssets reads the asset definitions with the price method source,
// with the locking clause lock.
func (s *Store) sourcedAssets(ctx context.Context, lock string) ([]sourced, error) {
	const action = "list the asset definitions with the price method source"
	rows, err := s.q.QueryContext(ctx, `SELECT id, code, price_currency, price_source
		FROM asset_definitions WHERE price_method = 'source' ORDER BY id`+lock)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", action, err)
	}
	defer rows.Close()
	var assets []sourced
	for rows.Next() {
		var a sourced
		if err := rows.Scan(&a.AssetID, &a.Code, &a.Currency, &a.Source); err != nil {
			return nil, fmt.Errorf("%s: %w", action, err)
		}
		assets = append(assets, a)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("%s: %w", action, err)
	}
	return assets, nil
}

// RateCurrencies returns every price currency other than JPY that an asset
// definition of any price method has, once each, in the order of the
// currency codes.
func (s *Store) RateCurrencies(ctx context.Context) ([]string, error) {
	return s.rateCurrencies(ctx, "")
}

// LockRateCurrencies is RateCurrencies, and locks the asset definitions with
// such a currency against a change until the end of the transaction.
func (s *Store) LockRateCurrencies(ctx context.Context) ([]string, error) {
	return s.rateCurrencies(ctx, " FOR SHARE")
}

// rateCurrencies reads the price currencies other than JPY, with the locking
// clause lock.
func (s *Store) rateCurrencies(ctx context.Context, lock string) ([]string, error) {
	const action = "list the price currencies other than JPY"
	// A locking clause does not go with DISTINCT, so the loop drops the
	// repeated currencies of the sorted rows.
	rows, err := s.q.QueryContext(ctx, `SELECT price_currency FROM asset_definitions
		WHERE price_currency <> 'JPY' ORDER BY price_currency`+lock)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", action, err)
	}
	defer rows.Close()
	var currencies []string
	for rows.Next() {
		var c string
		if err := rows.Scan(&c); err != nil {
			return nil, fmt.Errorf("%s: %w", action, err)
		}
		if n := len(currencies); n == 0 || currencies[n-1] != c {
			currencies = append(currencies, c)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("%s: %w", action, err)
	}
	return currencies, nil
}

// Prices returns every price of the asset definition with id, the newest
// date first, with the name and the code of the base asset of an estimated
// price.
func (s *Store) Prices(ctx context.Context, id int64) ([]Price, error) {
	action := fmt.Sprintf("list the prices of the asset definition %d", id)
	rows, err := s.q.QueryContext(ctx, `SELECT p.id, p.priced_on, p.value, p.currency,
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
		if err := rows.Scan(&p.ID, &p.PricedOn, &p.Value, &p.Currency, &p.Method, &p.Source,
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

// assetOnColumns are the columns of an asset definition d and of its price
// p that scanAssetOn reads. assetsOnSQL and AssetsBetween select them.
const assetOnColumns = `d.id, d.price_method, coalesce(d.price_currency, ''), d.price_unit_size,
	p.value, p.currency, p.priced_on, p.estimate_base_id IS NOT NULL`

// assetsOnSQL reads each asset definition with its price of the newest date
// on or before the day $1. AssetOn and AssetsOn add the rest of the
// statement, and scanAssetOn reads a row.
const assetsOnSQL = `SELECT ` + assetOnColumns + `
	FROM asset_definitions d
	LEFT JOIN LATERAL (SELECT value, currency, priced_on, estimate_base_id FROM prices
		WHERE asset_definition_id = d.id AND priced_on <= $1
		ORDER BY priced_on DESC LIMIT 1) p ON true`

// scanAssetOn reads a row of assetsOnSQL with scan.
func scanAssetOn(scan func(dest ...any) error) (assetOn, error) {
	var a assetOn
	var value decimal.NullDecimal
	var currency sql.NullString
	var pricedOn sql.NullTime
	if err := scan(&a.ID, &a.Method, &a.Currency, &a.UnitSize, &value, &currency, &pricedOn, &a.Estimated); err != nil {
		return assetOn{}, err
	}
	if value.Valid {
		a.Newest = &Dated{Quote: Quote{Value: value.Decimal, Currency: currency.String}, On: pricedOn.Time}
	}
	return a, nil
}

// AssetOn returns the id, the price method, the price currency, and the
// price unit size of the asset definition with id, with its price of the
// newest date on or before on, the date of that price, and whether that price
// is estimated. It returns ErrNotFound when no asset definition has the id.
func (s *Store) AssetOn(ctx context.Context, id int64, on time.Time) (assetOn, error) {
	a, err := scanAssetOn(s.q.QueryRowContext(ctx, assetsOnSQL+` WHERE d.id = $2`, on.Format(time.DateOnly), id).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return assetOn{}, ErrNotFound
	}
	if err != nil {
		return assetOn{}, fmt.Errorf("read the price of the asset definition %d on %s: %w", id, on.Format(time.DateOnly), err)
	}
	return a, nil
}

// AssetsOn returns every asset definition as AssetOn returns one, in the
// order of registration, with one query.
func (s *Store) AssetsOn(ctx context.Context, on time.Time) ([]assetOn, error) {
	action := fmt.Sprintf("list the prices of the asset definitions on %s", on.Format(time.DateOnly))
	rows, err := s.q.QueryContext(ctx, assetsOnSQL+` ORDER BY d.id`, on.Format(time.DateOnly))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", action, err)
	}
	defer rows.Close()
	var assets []assetOn
	for rows.Next() {
		a, err := scanAssetOn(rows.Scan)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", action, err)
		}
		assets = append(assets, a)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("%s: %w", action, err)
	}
	return assets, nil
}

// AssetsBetween returns every asset definition, in the order of
// registration, with its saved prices that the days from to to need: the
// price of the newest date on or before from, and every price after from up
// to to. It reads them with one query, whatever the number of days and of
// assets.
func (s *Store) AssetsBetween(ctx context.Context, from, to time.Time) ([]assetPeriod, error) {
	action := fmt.Sprintf("list the prices of the asset definitions from %s to %s",
		from.Format(time.DateOnly), to.Format(time.DateOnly))
	rows, err := s.q.QueryContext(ctx, `SELECT `+assetOnColumns+`
		FROM asset_definitions d
		LEFT JOIN LATERAL (
			(SELECT value, currency, priced_on, estimate_base_id FROM prices
				WHERE asset_definition_id = d.id AND priced_on <= $1
				ORDER BY priced_on DESC LIMIT 1)
			UNION ALL
			(SELECT value, currency, priced_on, estimate_base_id FROM prices
				WHERE asset_definition_id = d.id AND priced_on > $1 AND priced_on <= $2)
		) p ON true
		ORDER BY d.id, p.priced_on`, from.Format(time.DateOnly), to.Format(time.DateOnly))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", action, err)
	}
	defer rows.Close()
	var assets []assetPeriod
	for rows.Next() {
		a, err := scanAssetOn(rows.Scan)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", action, err)
		}
		if n := len(assets); n == 0 || assets[n-1].asset.ID != a.ID {
			asset := a
			asset.Newest, asset.Estimated = nil, false
			assets = append(assets, assetPeriod{asset: asset})
		}
		if a.Newest != nil {
			last := &assets[len(assets)-1]
			last.prices = append(last.prices, periodPrice{Dated: *a.Newest, Estimated: a.Estimated})
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("%s: %w", action, err)
	}
	return assets, nil
}

// RatesBetween returns the rates that the days from to to need, by the
// currency: the rate of the newest date on or before from, and every rate
// after from up to to, the oldest first. A currency without such a rate has
// no entry. It reads them with one query, whatever the number of days and of
// currencies.
func (s *Store) RatesBetween(ctx context.Context, from, to time.Time) (map[string][]Dated, error) {
	action := fmt.Sprintf("list the rates from %s to %s", from.Format(time.DateOnly), to.Format(time.DateOnly))
	rows, err := s.q.QueryContext(ctx, `SELECT * FROM (`+newestRates("")+`) r
		UNION ALL
		SELECT target_currency, value, currency, priced_on FROM prices
			WHERE target_currency IS NOT NULL AND priced_on > $1 AND priced_on <= $2
		ORDER BY 1, 4`, from.Format(time.DateOnly), to.Format(time.DateOnly))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", action, err)
	}
	defer rows.Close()
	rates := map[string][]Dated{}
	for rows.Next() {
		var c string
		var d Dated
		if err := rows.Scan(&c, &d.Value, &d.Currency, &d.On); err != nil {
			return nil, fmt.Errorf("%s: %w", action, err)
		}
		rates[c] = append(rates[c], d)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("%s: %w", action, err)
	}
	return rates, nil
}

// RateOn returns the price in yen of one unit of currency with the newest
// date on or before on. The result is not valid when no such rate exists.
func (s *Store) RateOn(ctx context.Context, currency string, on time.Time) (decimal.NullDecimal, error) {
	rate, err := s.NewestRate(ctx, currency, on)
	if err != nil || rate == nil {
		return decimal.NullDecimal{}, err
	}
	return decimal.NewNullDecimal(rate.Value), nil
}

// RatesOn returns the price in yen of one unit of each currency with a
// rate, as RateOn returns it, by the currency, with one query. A currency
// without a rate on or before on has no entry. The query reads every rate on
// or before on to keep the newest of each currency.
func (s *Store) RatesOn(ctx context.Context, on time.Time) (map[string]decimal.Decimal, error) {
	action := fmt.Sprintf("list the rates on %s", on.Format(time.DateOnly))
	rows, err := s.q.QueryContext(ctx, newestRates(""), on.Format(time.DateOnly))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", action, err)
	}
	defer rows.Close()
	rates := map[string]decimal.Decimal{}
	for rows.Next() {
		var c string
		var d Dated
		if err := rows.Scan(&c, &d.Value, &d.Currency, &d.On); err != nil {
			return nil, fmt.Errorf("%s: %w", action, err)
		}
		rates[c] = d.Value
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("%s: %w", action, err)
	}
	return rates, nil
}

// newestRates returns the statement that reads the rate of the newest date
// on or before the day $1 of each currency, with the condition filter added
// to its WHERE.
func newestRates(filter string) string {
	return `SELECT DISTINCT ON (target_currency) target_currency, value, currency, priced_on FROM prices
		WHERE target_currency IS NOT NULL AND priced_on <= $1` + filter + `
		ORDER BY target_currency, priced_on DESC`
}

// Save saves p with the time of saving now. A price of the same asset on the
// same date gets every item of p and the new time of saving, with one
// exception: an automatic p leaves a manual price unchanged. It reports
// whether it wrote p, which is false only for that exception. It returns
// ErrNotFound when the asset definition is gone, and wraps errConstraint
// when PostgreSQL refuses p.
func (s *Store) Save(ctx context.Context, p NewPrice) (bool, error) {
	action := fmt.Sprintf("save a price of the asset definition %d", p.AssetID)
	var source, baseID, coefficient any
	if p.Source != "" {
		source = p.Source
	}
	if p.BaseID != 0 {
		baseID, coefficient = p.BaseID, p.Coefficient
	}
	res, err := s.q.ExecContext(ctx,
		`INSERT INTO prices (asset_definition_id, priced_on, value, currency, record_method,
		source, estimate_base_id, estimate_coefficient, recorded_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, now())
		ON CONFLICT (asset_definition_id, priced_on) DO UPDATE
		SET value = excluded.value, currency = excluded.currency, record_method = excluded.record_method,
		source = excluded.source, estimate_base_id = excluded.estimate_base_id,
		estimate_coefficient = excluded.estimate_coefficient, recorded_at = excluded.recorded_at
		WHERE excluded.record_method <> 'automatic' OR prices.record_method <> 'manual'`,
		p.AssetID, p.PricedOn.Format(time.DateOnly), p.Value, p.Currency, p.Method, source, baseID, coefficient)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23503" && pgErr.ConstraintName == "prices_asset_definition_id_fkey" {
		return false, ErrNotFound
	}
	// The WHERE of the update keeps a manual price and changes no row.
	return wroteRow(action, res, err)
}

// wroteRow returns whether an upsert of one price wrote its row, or the
// error of the upsert. It wraps errConstraint when PostgreSQL refused the
// row.
func wroteRow(action string, res sql.Result, err error) (bool, error) {
	var pgErr *pgconn.PgError
	switch {
	case errors.As(err, &pgErr) && (strings.HasPrefix(pgErr.Code, "23") || strings.HasPrefix(pgErr.Code, "22")):
		// Class 23 is the violation of an integrity constraint, and class 22
		// a value that the column cannot hold.
		return false, fmt.Errorf("%s: %w: %w", action, errConstraint, err)
	case err != nil:
		return false, fmt.Errorf("%s: %w", action, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("%s: %w", action, err)
	}
	return n == 1, nil
}

// SaveRate saves r in yen, with the record method automatic and the time of
// saving now. A rate of the same currency on the same date gets the value,
// the source, and the new time of saving, as Save does for a price, and a
// manual rate stays unchanged. It reports whether it wrote r, which is false
// only for a manual rate. It wraps errConstraint when PostgreSQL refuses r.
func (s *Store) SaveRate(ctx context.Context, r NewRate) (bool, error) {
	action := fmt.Sprintf("save a rate of %s", r.Currency)
	res, err := s.q.ExecContext(ctx,
		`INSERT INTO prices (target_currency, priced_on, value, currency, record_method, source, recorded_at)
		VALUES ($1, $2, $3, 'JPY', 'automatic', $4, now())
		ON CONFLICT (target_currency, priced_on) DO UPDATE
		SET value = excluded.value, record_method = excluded.record_method,
		source = excluded.source, recorded_at = excluded.recorded_at
		WHERE prices.record_method <> 'manual'`,
		r.Currency, r.PricedOn.Format(time.DateOnly), r.Value, r.Source)
	return wroteRow(action, res, err)
}

// GetPrice returns the price of an asset with id, with its asset definition.
// It returns ErrNotFound when no price of an asset has the id, also for the id
// of a rate of a currency and of a price of an asset with the price method
// fixed.
func (s *Store) GetPrice(ctx context.Context, id int64) (AssetPrice, error) {
	return s.getPrice(ctx, id, "")
}

// LockPrice is GetPrice, and also locks the price FOR UPDATE until the end of
// the transaction, so that no other transaction changes or deletes it.
func (s *Store) LockPrice(ctx context.Context, id int64) (AssetPrice, error) {
	return s.getPrice(ctx, id, " FOR UPDATE OF p")
}

// getPrice reads the price of an asset with id, with the locking clause lock.
func (s *Store) getPrice(ctx context.Context, id int64, lock string) (AssetPrice, error) {
	ap := AssetPrice{Price: Price{ID: id}}
	// The join leaves out a rate of a currency, which has no asset definition.
	// The price pages treat an asset with the price method fixed as unknown.
	err := s.q.QueryRowContext(ctx, `SELECT a.id, a.name, a.code, a.price_method, coalesce(a.price_currency, 'JPY'),
		p.priced_on, p.value, p.currency, p.record_method, coalesce(p.source, ''), p.recorded_at
		FROM prices p JOIN asset_definitions a ON a.id = p.asset_definition_id WHERE p.id = $1 AND a.price_method <> 'fixed'`+lock, id).
		Scan(&ap.Asset.ID, &ap.Asset.Name, &ap.Asset.Code, &ap.Asset.PriceMethod, &ap.Asset.Currency,
			&ap.Price.PricedOn, &ap.Price.Value, &ap.Price.Currency, &ap.Price.Method, &ap.Price.Source, &ap.Price.RecordedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return AssetPrice{}, ErrNotFound
	}
	if err != nil {
		return AssetPrice{}, fmt.Errorf("read the price %d: %w", id, err)
	}
	return ap, nil
}

// UpdateValue saves the value v and the time of saving now over the price
// with id. The asset, the date, and the currency stay. It returns ErrNotFound
// when no price has the id, and wraps errConstraint when PostgreSQL refuses v.
func (s *Store) UpdateValue(ctx context.Context, id int64, v decimal.Decimal) error {
	action := fmt.Sprintf("update the price %d", id)
	res, err := s.q.ExecContext(ctx, `UPDATE prices SET value = $2, recorded_at = now() WHERE id = $1`, id, v)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && (strings.HasPrefix(pgErr.Code, "23") || strings.HasPrefix(pgErr.Code, "22")) {
		// Class 23 is the violation of an integrity constraint, and class 22
		// a value that the column cannot hold.
		return fmt.Errorf("%s: %w: %w", action, errConstraint, err)
	}
	return oneRow(action, res, err)
}

// DeletePrice removes the price with id. It returns ErrNotFound when no price
// has the id.
func (s *Store) DeletePrice(ctx context.Context, id int64) error {
	res, err := s.q.ExecContext(ctx, `DELETE FROM prices WHERE id = $1`, id)
	return oneRow(fmt.Sprintf("delete the price %d", id), res, err)
}

// oneRow returns the error of a statement that changes the row of one id, or
// ErrNotFound when the statement changed no row.
func oneRow(action string, res sql.Result, err error) error {
	if err != nil {
		return fmt.Errorf("%s: %w", action, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("%s: %w", action, err)
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// PriceID returns the id of the price of the asset definition asset on the
// day on. It returns ErrNotFound when no such price exists.
func (s *Store) PriceID(ctx context.Context, asset int64, on time.Time) (int64, error) {
	var id int64
	err := s.q.QueryRowContext(ctx, `SELECT id FROM prices WHERE asset_definition_id = $1 AND priced_on = $2`,
		asset, on.Format(time.DateOnly)).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	if err != nil {
		return 0, fmt.Errorf("read the price of the asset definition %d on %s: %w", asset, on.Format(time.DateOnly), err)
	}
	return id, nil
}

// Estimate returns the price of manual entry with id of an asset with the
// price method estimate, with the base asset and the coefficient of the
// definition. It returns ErrNotFound when no such price has the id.
func (s *Store) Estimate(ctx context.Context, id int64) (Estimate, error) {
	return s.readEstimate(ctx, id, "")
}

// LockEstimate is Estimate, and also locks the asset definition FOR UPDATE
// until the end of the transaction.
func (s *Store) LockEstimate(ctx context.Context, id int64) (Estimate, error) {
	return s.readEstimate(ctx, id, " FOR UPDATE OF a")
}

// readEstimate reads the estimate of the price with id, with the locking clause
// lock.
func (s *Store) readEstimate(ctx context.Context, id int64, lock string) (Estimate, error) {
	e := Estimate{AssetPrice: AssetPrice{Price: Price{ID: id}}}
	err := s.q.QueryRowContext(ctx, `SELECT a.id, a.name, a.code, a.price_method, coalesce(a.price_currency, 'JPY'),
		p.priced_on, p.value, p.currency, p.record_method, coalesce(p.source, ''), p.recorded_at,
		b.id, b.name, b.code, b.price_method, coalesce(b.price_currency, 'JPY'), b.price_unit_size,
		a.estimate_coefficient, a.estimate_coefficient_changed_on
		FROM prices p JOIN asset_definitions a ON a.id = p.asset_definition_id
		JOIN asset_definitions b ON b.id = a.estimate_base_id
		WHERE p.id = $1 AND p.record_method = 'manual' AND a.price_method = 'estimate'`+lock, id).
		Scan(&e.Asset.ID, &e.Asset.Name, &e.Asset.Code, &e.Asset.PriceMethod, &e.Asset.Currency,
			&e.Price.PricedOn, &e.Price.Value, &e.Price.Currency, &e.Price.Method, &e.Price.Source, &e.Price.RecordedAt,
			&e.BaseID, &e.BaseName, &e.BaseCode, &e.BaseMethod, &e.BaseCurrency, &e.BaseUnitSize,
			&e.Coefficient, &e.ChangedOn)
	if errors.Is(err, sql.ErrNoRows) {
		return Estimate{}, ErrNotFound
	}
	if err != nil {
		return Estimate{}, fmt.Errorf("read the estimate of the price %d: %w", id, err)
	}
	return e, nil
}

// NewestPrice returns the price of the asset definition id with the newest
// date on or before on, and nil when no such price exists.
func (s *Store) NewestPrice(ctx context.Context, id int64, on time.Time) (*Dated, error) {
	var d Dated
	err := s.q.QueryRowContext(ctx, `SELECT value, currency, priced_on FROM prices
		WHERE asset_definition_id = $1 AND priced_on <= $2
		ORDER BY priced_on DESC LIMIT 1`, id, on.Format(time.DateOnly)).Scan(&d.Value, &d.Currency, &d.On)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read the price of the asset definition %d on %s: %w", id, on.Format(time.DateOnly), err)
	}
	return &d, nil
}

// NewestRate returns the price in yen of one unit of currency with the newest
// date on or before on, and nil when no such rate exists.
func (s *Store) NewestRate(ctx context.Context, currency string, on time.Time) (*Dated, error) {
	var d Dated
	var c string
	err := s.q.QueryRowContext(ctx, newestRates(` AND target_currency = $2`)+` LIMIT 1`, on.Format(time.DateOnly), currency).
		Scan(&c, &d.Value, &d.Currency, &d.On)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read the rate of %s on %s: %w", currency, on.Format(time.DateOnly), err)
	}
	return &d, nil
}

// UpdateCoefficient saves the coefficient c and the date of the change on
// over the asset definition with id. It changes no price. It returns
// ErrNotFound when no asset definition has the id, and wraps errConstraint
// when PostgreSQL refuses c.
func (s *Store) UpdateCoefficient(ctx context.Context, id int64, c decimal.Decimal, on time.Time) error {
	action := fmt.Sprintf("update the coefficient of the asset definition %d", id)
	res, err := s.q.ExecContext(ctx, `UPDATE asset_definitions
		SET estimate_coefficient = $2, estimate_coefficient_changed_on = $3 WHERE id = $1`, id, c, on.Format(time.DateOnly))
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && (strings.HasPrefix(pgErr.Code, "23") || strings.HasPrefix(pgErr.Code, "22")) {
		// Class 23 is the violation of an integrity constraint, and class 22
		// a value that the column cannot hold.
		return fmt.Errorf("%s: %w: %w", action, errConstraint, err)
	}
	return oneRow(action, res, err)
}
