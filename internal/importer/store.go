package importer

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/mkuri/p-switch/internal/asset"
)

// Store reads the accounts and the asset definitions in PostgreSQL, and
// saves the imported holding records and prices.
type Store struct {
	db *sql.DB
	// q is db, or the transaction of InTx.
	q querier
}

// querier runs statements on a database or in a transaction.
type querier interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// NewStore returns a store on db.
func NewStore(db *sql.DB) *Store {
	return &Store{db: db, q: db}
}

// errNestedTx means that InTx ran on the store of a transaction.
var errNestedTx = errors.New("importer: transaction in a transaction")

// InTx runs fn with a store in one transaction. It commits when fn returns
// nil, and rolls back otherwise. It returns errNestedTx on the store that it
// gives to fn.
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
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit a transaction: %w", err)
	}
	return nil
}

// importLockKey is the key of the advisory lock of an import. No other code
// of p-switch takes an advisory lock.
const importLockKey = 4250

// LockImport makes the other imports wait until the end of the transaction.
func (s *Store) LockImport(ctx context.Context) error {
	if _, err := s.q.ExecContext(ctx, `SELECT pg_advisory_xact_lock($1)`, importLockKey); err != nil {
		return fmt.Errorf("lock the import: %w", err)
	}
	return nil
}

// LockAccounts returns every account with its id and its display name, in
// the order of registration. It locks the accounts against a change until
// the end of the transaction.
func (s *Store) LockAccounts(ctx context.Context) ([]asset.Account, error) {
	const action = "list the accounts"
	rows, err := s.q.QueryContext(ctx, `SELECT id, name FROM accounts ORDER BY id FOR SHARE`)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", action, err)
	}
	defer rows.Close()
	var accounts []asset.Account
	for rows.Next() {
		var a asset.Account
		if err := rows.Scan(&a.ID, &a.Name); err != nil {
			return nil, fmt.Errorf("%s: %w", action, err)
		}
		accounts = append(accounts, a)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("%s: %w", action, err)
	}
	return accounts, nil
}

// LockDefinitions returns every asset definition with its id, its code, and
// its price unit size, in the order of registration. It locks the asset
// definitions against a change until the end of the transaction.
func (s *Store) LockDefinitions(ctx context.Context) ([]asset.AssetDefinition, error) {
	const action = "list the asset definitions"
	rows, err := s.q.QueryContext(ctx, `SELECT id, code, price_unit_size FROM asset_definitions ORDER BY id FOR SHARE`)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", action, err)
	}
	defer rows.Close()
	var definitions []asset.AssetDefinition
	for rows.Next() {
		var d asset.AssetDefinition
		if err := rows.Scan(&d.ID, &d.Code, &d.PriceUnitSize); err != nil {
			return nil, fmt.Errorf("%s: %w", action, err)
		}
		definitions = append(definitions, d)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("%s: %w", action, err)
	}
	return definitions, nil
}

// DeleteImported removes every holding record and every price with the
// record method import, rates included.
func (s *Store) DeleteImported(ctx context.Context) error {
	if _, err := s.q.ExecContext(ctx, `DELETE FROM holding_records WHERE record_method = 'import'`); err != nil {
		return fmt.Errorf("remove the imported holding records: %w", err)
	}
	if _, err := s.q.ExecContext(ctx, `DELETE FROM prices WHERE record_method = 'import'`); err != nil {
		return fmt.Errorf("remove the imported prices: %w", err)
	}
	return nil
}

// holdingKey is the key of a holding record. on is the date in the form
// 2006-01-02.
type holdingKey struct {
	accountID int64
	assetID   int64
	on        string
}

// savedPriceKey is the key of a saved price of an asset: the asset definition and the date in the
// form 2006-01-02.
type savedPriceKey struct {
	assetID int64
	on      string
}

// existing holds the record method of each saved holding record, price,
// and rate of the US dollar, by its key. A rate has the date in the form
// 2006-01-02 as its key.
type existing struct {
	Holdings map[holdingKey]string
	Prices   map[savedPriceKey]string
	Rates    map[string]string
}

// existingRows returns the record method of every saved holding record,
// price of an asset, and rate of the US dollar.
func (s *Store) existingRows(ctx context.Context) (existing, error) {
	e := existing{Holdings: map[holdingKey]string{}, Prices: map[savedPriceKey]string{}, Rates: map[string]string{}}
	const holdingsAction = "list the saved holding records"
	rows, err := s.q.QueryContext(ctx, `SELECT account_id, asset_definition_id, held_on, record_method FROM holding_records`)
	if err != nil {
		return existing{}, fmt.Errorf("%s: %w", holdingsAction, err)
	}
	defer rows.Close()
	for rows.Next() {
		var k holdingKey
		var on time.Time
		var method string
		if err := rows.Scan(&k.accountID, &k.assetID, &on, &method); err != nil {
			return existing{}, fmt.Errorf("%s: %w", holdingsAction, err)
		}
		k.on = on.Format(time.DateOnly)
		e.Holdings[k] = method
	}
	if err := rows.Err(); err != nil {
		return existing{}, fmt.Errorf("%s: %w", holdingsAction, err)
	}

	const pricesAction = "list the saved prices"
	prices, err := s.q.QueryContext(ctx, `SELECT coalesce(asset_definition_id, 0), coalesce(target_currency, ''), priced_on, record_method
		FROM prices WHERE asset_definition_id IS NOT NULL OR target_currency = 'USD'`)
	if err != nil {
		return existing{}, fmt.Errorf("%s: %w", pricesAction, err)
	}
	defer prices.Close()
	for prices.Next() {
		var assetID int64
		var currency, method string
		var on time.Time
		if err := prices.Scan(&assetID, &currency, &on, &method); err != nil {
			return existing{}, fmt.Errorf("%s: %w", pricesAction, err)
		}
		if currency != "" {
			e.Rates[on.Format(time.DateOnly)] = method
			continue
		}
		e.Prices[savedPriceKey{assetID: assetID, on: on.Format(time.DateOnly)}] = method
	}
	if err := prices.Err(); err != nil {
		return existing{}, fmt.Errorf("%s: %w", pricesAction, err)
	}
	return e, nil
}

// InsertHoldings saves rows as holding records with the record method
// import, with one statement, and returns the number of saved rows.
func (s *Store) InsertHoldings(ctx context.Context, rows []HoldingRow) (int, error) {
	if len(rows) == 0 {
		return 0, nil
	}
	accounts := make([]int64, len(rows))
	assets := make([]int64, len(rows))
	dates := make([]string, len(rows))
	quantities := make([]string, len(rows))
	for i, r := range rows {
		accounts[i], assets[i], dates[i], quantities[i] = r.AccountID, r.AssetID, r.On.Format(time.DateOnly), r.Quantity.String()
	}
	res, err := s.q.ExecContext(ctx, `INSERT INTO holding_records
		(account_id, asset_definition_id, held_on, quantity, record_method, recorded_at)
		SELECT a, d, o, q, 'import', now()
		FROM unnest($1::bigint[], $2::bigint[], $3::date[], $4::numeric[]) AS r(a, d, o, q)`,
		accounts, assets, dates, quantities)
	return affected("save the imported holding records", res, err)
}

// InsertPrices saves rows as prices in yen with the record method import,
// no source, and no coefficient, with one statement, and returns the number
// of saved rows.
func (s *Store) InsertPrices(ctx context.Context, rows []PriceRow) (int, error) {
	if len(rows) == 0 {
		return 0, nil
	}
	assets := make([]int64, len(rows))
	dates := make([]string, len(rows))
	values := make([]string, len(rows))
	bases := make([]int64, len(rows))
	for i, r := range rows {
		assets[i], dates[i], values[i], bases[i] = r.AssetID, r.On.Format(time.DateOnly), r.Price.String(), r.BaseID
	}
	res, err := s.q.ExecContext(ctx, `INSERT INTO prices
		(asset_definition_id, priced_on, value, currency, record_method, estimate_base_id, recorded_at)
		SELECT d, o, v, 'JPY', 'import', nullif(b, 0), now()
		FROM unnest($1::bigint[], $2::date[], $3::numeric[], $4::bigint[]) AS r(d, o, v, b)`,
		assets, dates, values, bases)
	return affected("save the imported prices", res, err)
}

// InsertRates saves rows as rates of the US dollar in yen with the record
// method import and no source, with one statement, and returns the number
// of saved rows.
func (s *Store) InsertRates(ctx context.Context, rows []RateRow) (int, error) {
	if len(rows) == 0 {
		return 0, nil
	}
	dates := make([]string, len(rows))
	values := make([]string, len(rows))
	for i, r := range rows {
		dates[i], values[i] = r.On.Format(time.DateOnly), r.Rate.String()
	}
	res, err := s.q.ExecContext(ctx, `INSERT INTO prices
		(target_currency, priced_on, value, currency, record_method, recorded_at)
		SELECT 'USD', o, v, 'JPY', 'import', now()
		FROM unnest($1::date[], $2::numeric[]) AS r(o, v)`,
		dates, values)
	return affected("save the imported rates", res, err)
}

// affected returns the number of rows that a statement wrote, or the error
// of the statement.
func affected(action string, res sql.Result, err error) (int, error) {
	if err != nil {
		return 0, fmt.Errorf("%s: %w", action, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("%s: %w", action, err)
	}
	return int(n), nil
}
