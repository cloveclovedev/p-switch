package asset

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

// Store reads and writes the accounts and the asset definitions in
// PostgreSQL.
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
var errNestedTx = errors.New("asset: transaction in a transaction")

// InTx runs fn with a store in one transaction. It commits when fn returns
// nil, and rolls back otherwise. It returns errNestedTx on the store that it
// gives to fn, so that no write commits apart from that transaction. A
// deadlock or a serialization failure wraps errConflict.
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

// List returns every account in the order of registration.
func (s *Store) List(ctx context.Context) ([]Account, error) {
	rows, err := s.q.QueryContext(ctx, `SELECT id, name, update_method, in_use FROM accounts ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("list the accounts: %w", err)
	}
	defer rows.Close()
	var accounts []Account
	for rows.Next() {
		var a Account
		if err := rows.Scan(&a.ID, &a.Name, &a.UpdateMethod, &a.InUse); err != nil {
			return nil, fmt.Errorf("list the accounts: %w", err)
		}
		accounts = append(accounts, a)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list the accounts: %w", err)
	}
	return accounts, nil
}

// Get returns the account with id, or ErrNotFound.
func (s *Store) Get(ctx context.Context, id int64) (Account, error) {
	return s.get(ctx, id, "")
}

// LockAccount is Get, and also locks the row FOR SHARE until the end of the
// transaction, so that no other transaction changes or deletes it.
func (s *Store) LockAccount(ctx context.Context, id int64) (Account, error) {
	return s.get(ctx, id, " FOR SHARE")
}

func (s *Store) get(ctx context.Context, id int64, lock string) (Account, error) {
	a := Account{ID: id}
	err := s.q.QueryRowContext(ctx, `SELECT name, update_method, in_use FROM accounts WHERE id = $1`+lock, id).
		Scan(&a.Name, &a.UpdateMethod, &a.InUse)
	if errors.Is(err, sql.ErrNoRows) {
		return Account{}, ErrNotFound
	}
	if err != nil {
		return Account{}, fmt.Errorf("get the account %d: %w", id, err)
	}
	return a, nil
}

// Create saves a new account and returns its id. It returns errNameTaken when
// another account has the display name.
func (s *Store) Create(ctx context.Context, a Account) (int64, error) {
	var id int64
	err := s.q.QueryRowContext(ctx,
		`INSERT INTO accounts (name, update_method) VALUES ($1, $2) RETURNING id`,
		a.Name, a.UpdateMethod).Scan(&id)
	if err != nil {
		return 0, writeError("create an account", err)
	}
	return id, nil
}

// Update saves a over the account with the same id. It returns ErrNotFound
// when no account has the id, and errNameTaken when another account has the
// display name.
func (s *Store) Update(ctx context.Context, a Account) error {
	res, err := s.q.ExecContext(ctx,
		`UPDATE accounts SET name = $2, update_method = $3 WHERE id = $1`,
		a.ID, a.Name, a.UpdateMethod)
	if err != nil {
		return writeError(fmt.Sprintf("update the account %d", a.ID), err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("update the account %d: %w", a.ID, err)
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// SetInUse marks the account with id as in use or as not in use. It returns
// ErrNotFound when no account has the id.
func (s *Store) SetInUse(ctx context.Context, id int64, inUse bool) error {
	res, err := s.q.ExecContext(ctx, `UPDATE accounts SET in_use = $2 WHERE id = $1`, id, inUse)
	return oneRow(fmt.Sprintf("mark the account %d", id), res, err)
}

// Delete removes the account with id. It returns ErrNotFound when no account
// has the id, and ErrHasRecords when holding records refer to it.
func (s *Store) Delete(ctx context.Context, id int64) error {
	res, err := s.q.ExecContext(ctx, `DELETE FROM accounts WHERE id = $1`, id)
	if foreignKeyViolation(err, "holding_records_account_id_fkey") {
		return ErrHasRecords
	}
	return oneRow(fmt.Sprintf("delete the account %d", id), res, err)
}

// HasRecords reports whether holding records refer to the account with id.
func (s *Store) HasRecords(ctx context.Context, id int64) (bool, error) {
	var has bool
	err := s.q.QueryRowContext(ctx, `SELECT EXISTS (SELECT FROM holding_records WHERE account_id = $1)`, id).Scan(&has)
	if err != nil {
		return false, fmt.Errorf("find the holding records of the account %d: %w", id, err)
	}
	return has, nil
}

// foreignKeyViolation reports whether err is the violation of the foreign key
// constraint.
func foreignKeyViolation(err error, constraint string) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23503" && pgErr.ConstraintName == constraint
}

// oneRow returns ErrNotFound when the statement changed no row.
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

// writeError turns the unique violation of the display name into errNameTaken.
func writeError(action string, err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == "accounts_name_key" {
		return errNameTaken
	}
	return fmt.Errorf("%s: %w", action, err)
}

// assetColumns are the columns that scanAsset reads, in its order.
const assetColumns = `id, name, code, kind, price_method, coalesce(price_currency, ''), coalesce(price_source, ''),
	estimate_base_id, estimate_coefficient, estimate_coefficient_changed_on, price_unit_size`

// scanAsset reads the columns of assetColumns.
func scanAsset(row interface{ Scan(dest ...any) error }) (AssetDefinition, error) {
	var (
		d           AssetDefinition
		base        sql.NullInt64
		coefficient decimal.NullDecimal
		changedOn   sql.NullTime
	)
	err := row.Scan(&d.ID, &d.Name, &d.Code, &d.Kind, &d.PriceMethod, &d.Currency, &d.Source, &base, &coefficient, &changedOn,
		&d.PriceUnitSize)
	if err != nil {
		return AssetDefinition{}, err
	}
	d.BaseID = base.Int64
	if coefficient.Valid {
		d.Coefficient = coefficient.Decimal
	}
	if changedOn.Valid {
		d.CoefficientChangedOn = changedOn.Time
	}
	return d, nil
}

// estimateArgs returns the values of the base, the coefficient, and the date
// of d, which are NULL when d is not an estimate.
func estimateArgs(d AssetDefinition) (base, coefficient, changedOn any) {
	if d.PriceMethod != PriceEstimate {
		return nil, nil, nil
	}
	return d.BaseID, d.Coefficient, d.CoefficientChangedOn.Format(time.DateOnly)
}

// ListAssets returns every asset definition in the order of registration.
func (s *Store) ListAssets(ctx context.Context) ([]AssetDefinition, error) {
	return s.listAssets(ctx, "list the asset definitions", ``)
}

// ListEstimates returns the asset definitions that estimate their price from
// the asset definition with id, in the order of registration.
func (s *Store) ListEstimates(ctx context.Context, id int64) ([]AssetDefinition, error) {
	return s.listAssets(ctx, fmt.Sprintf("list the estimates of the asset definition %d", id),
		` WHERE estimate_base_id = $1`, id)
}

// listAssets returns the asset definitions that match where, in the order of
// registration. action names the read in an error.
func (s *Store) listAssets(ctx context.Context, action, where string, args ...any) ([]AssetDefinition, error) {
	rows, err := s.q.QueryContext(ctx, `SELECT `+assetColumns+` FROM asset_definitions`+where+` ORDER BY id`, args...)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", action, err)
	}
	defer rows.Close()
	var defs []AssetDefinition
	for rows.Next() {
		d, err := scanAsset(rows)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", action, err)
		}
		defs = append(defs, d)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("%s: %w", action, err)
	}
	return defs, nil
}

// GetAsset returns the asset definition with id, or ErrNotFound.
func (s *Store) GetAsset(ctx context.Context, id int64) (AssetDefinition, error) {
	return s.getAsset(ctx, id, "")
}

// LockAsset is GetAsset, and also locks the row until the end of the
// transaction, so that no other transaction changes it. In a transaction, the
// lock is FOR UPDATE when update is true, and FOR SHARE otherwise.
func (s *Store) LockAsset(ctx context.Context, id int64, update bool) (AssetDefinition, error) {
	if update {
		return s.getAsset(ctx, id, " FOR UPDATE")
	}
	return s.getAsset(ctx, id, " FOR SHARE")
}

func (s *Store) getAsset(ctx context.Context, id int64, lock string) (AssetDefinition, error) {
	d, err := scanAsset(s.q.QueryRowContext(ctx, `SELECT `+assetColumns+` FROM asset_definitions WHERE id = $1`+lock, id))
	if errors.Is(err, sql.ErrNoRows) {
		return AssetDefinition{}, ErrNotFound
	}
	if err != nil {
		return AssetDefinition{}, fmt.Errorf("get the asset definition %d: %w", id, err)
	}
	return d, nil
}

// IsBase reports whether another asset definition estimates its price from
// the asset definition with id.
func (s *Store) IsBase(ctx context.Context, id int64) (bool, error) {
	var used bool
	err := s.q.QueryRowContext(ctx, `SELECT EXISTS (SELECT FROM asset_definitions WHERE estimate_base_id = $1)`, id).Scan(&used)
	if err != nil {
		return false, fmt.Errorf("find the estimates of the asset definition %d: %w", id, err)
	}
	return used, nil
}

// CreateAsset saves a new asset definition and returns its id. An empty
// currency or source is NULL, and so are the items of an estimate when d is
// not one. It returns errCodeTaken when another asset definition has the
// code, errCodeNotNormal when PostgreSQL refuses the code as not normalized,
// and errConstraint when PostgreSQL refuses d for another constraint.
func (s *Store) CreateAsset(ctx context.Context, d AssetDefinition) (int64, error) {
	base, coefficient, changedOn := estimateArgs(d)
	var id int64
	err := s.q.QueryRowContext(ctx,
		`INSERT INTO asset_definitions (name, code, kind, price_method, price_currency, price_source,
			estimate_base_id, estimate_coefficient, estimate_coefficient_changed_on, is_estimate, price_unit_size)
		VALUES ($1, $2, $3, $4, nullif($5, ''), nullif($6, ''), $7, $8, $9, $4 = 'estimate', $10) RETURNING id`,
		d.Name, d.Code, d.Kind, d.PriceMethod, d.Currency, d.Source, base, coefficient, changedOn, d.PriceUnitSize).Scan(&id)
	if err != nil {
		return 0, assetWriteError("create an asset definition", err)
	}
	return id, nil
}

// UpdateAsset saves d over the asset definition with the same id, so the id
// stays. It writes NULL as CreateAsset does. It returns ErrNotFound when no
// asset definition has the id, and the errors of CreateAsset.
func (s *Store) UpdateAsset(ctx context.Context, d AssetDefinition) error {
	base, coefficient, changedOn := estimateArgs(d)
	res, err := s.q.ExecContext(ctx,
		`UPDATE asset_definitions SET name = $2, code = $3, kind = $4, price_method = $5,
		price_currency = nullif($6, ''), price_source = nullif($7, ''),
		estimate_base_id = $8, estimate_coefficient = $9, estimate_coefficient_changed_on = $10,
		is_estimate = $5 = 'estimate', price_unit_size = $11 WHERE id = $1`,
		d.ID, d.Name, d.Code, d.Kind, d.PriceMethod, d.Currency, d.Source, base, coefficient, changedOn, d.PriceUnitSize)
	if err != nil {
		return assetWriteError(fmt.Sprintf("update the asset definition %d", d.ID), err)
	}
	return oneRow(fmt.Sprintf("update the asset definition %d", d.ID), res, nil)
}

// AssetHasRecords reports whether holding records refer to the asset
// definition with id.
func (s *Store) AssetHasRecords(ctx context.Context, id int64) (bool, error) {
	var has bool
	err := s.q.QueryRowContext(ctx, `SELECT EXISTS (SELECT FROM holding_records WHERE asset_definition_id = $1)`, id).Scan(&has)
	if err != nil {
		return false, fmt.Errorf("find the holding records of the asset definition %d: %w", id, err)
	}
	return has, nil
}

// AssetHasPrices reports whether a price is of the asset definition with id
// or was estimated from it.
func (s *Store) AssetHasPrices(ctx context.Context, id int64) (bool, error) {
	var has bool
	err := s.q.QueryRowContext(ctx,
		`SELECT EXISTS (SELECT FROM prices WHERE asset_definition_id = $1 OR estimate_base_id = $1)`, id).Scan(&has)
	if err != nil {
		return false, fmt.Errorf("find the prices of the asset definition %d: %w", id, err)
	}
	return has, nil
}

// DeleteAsset removes the asset definition with id. It returns ErrNotFound
// when no asset definition has the id, ErrIsBase when another asset
// definition estimates its price from it, ErrHasRecords when holding records
// refer to it, and ErrHasPrices when prices refer to it.
func (s *Store) DeleteAsset(ctx context.Context, id int64) error {
	res, err := s.q.ExecContext(ctx, `DELETE FROM asset_definitions WHERE id = $1`, id)
	switch {
	case foreignKeyViolation(err, "asset_definitions_estimate_base_fkey"):
		return ErrIsBase
	case foreignKeyViolation(err, "holding_records_asset_definition_id_fkey"):
		return ErrHasRecords
	case foreignKeyViolation(err, "prices_asset_definition_id_fkey"),
		foreignKeyViolation(err, "prices_estimate_base_id_fkey"):
		return ErrHasPrices
	}
	return oneRow(fmt.Sprintf("delete the asset definition %d", id), res, err)
}

// assetWriteError turns the unique violation of the code into errCodeTaken,
// the violation of the normalized code into errCodeNotNormal, and every other
// broken constraint into errConstraint.
func assetWriteError(action string, err error) error {
	var pgErr *pgconn.PgError
	switch {
	case errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == "asset_definitions_code_key":
		return errCodeTaken
	case errors.As(err, &pgErr) && pgErr.Code == "23514" && pgErr.ConstraintName == "asset_definitions_code_normalized":
		return errCodeNotNormal
	case errors.As(err, &pgErr) && strings.HasPrefix(pgErr.Code, "23"):
		// Class 23 is the violation of an integrity constraint.
		return fmt.Errorf("%s: %w: %w", action, errConstraint, err)
	}
	return fmt.Errorf("%s: %w", action, err)
}

// ListManual returns the accounts that are in use and whose update method is
// manual entry, in the order of registration.
func (s *Store) ListManual(ctx context.Context) ([]Account, error) {
	rows, err := s.q.QueryContext(ctx,
		`SELECT id, name, update_method, in_use FROM accounts WHERE in_use AND update_method = 'manual' ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("list the accounts of manual entry: %w", err)
	}
	defer rows.Close()
	var accounts []Account
	for rows.Next() {
		var a Account
		if err := rows.Scan(&a.ID, &a.Name, &a.UpdateMethod, &a.InUse); err != nil {
			return nil, fmt.Errorf("list the accounts of manual entry: %w", err)
		}
		accounts = append(accounts, a)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list the accounts of manual entry: %w", err)
	}
	return accounts, nil
}

// heldOnDay selects the holding record that gives the quantity held of each
// account and asset definition on the day $1: the newest holding record on
// or before that day. Its columns are account_id, asset_definition_id,
// held_on, and quantity.
const heldOnDay = `SELECT DISTINCT ON (account_id, asset_definition_id)
	account_id, asset_definition_id, held_on, quantity
	FROM holding_records WHERE held_on <= $1
	ORDER BY account_id, asset_definition_id, held_on DESC`

// Holdings returns the quantity held of each asset of the account with id on
// the day on, in the order of registration of the asset definitions. An asset
// without a holding record on or before that day is not in the list.
func (s *Store) Holdings(ctx context.Context, id int64, on time.Time) ([]Holding, error) {
	action := fmt.Sprintf("list the holdings of the account %d", id)
	rows, err := s.q.QueryContext(ctx, `SELECT d.id, d.name, d.code, h.quantity
		FROM (`+heldOnDay+`) h
		JOIN asset_definitions d ON d.id = h.asset_definition_id
		WHERE h.account_id = $2
		ORDER BY d.id`, on.Format(time.DateOnly), id)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", action, err)
	}
	defer rows.Close()
	var holdings []Holding
	for rows.Next() {
		var h Holding
		if err := rows.Scan(&h.AssetID, &h.Name, &h.Code, &h.Quantity); err != nil {
			return nil, fmt.Errorf("%s: %w", action, err)
		}
		holdings = append(holdings, h)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("%s: %w", action, err)
	}
	return holdings, nil
}

// HoldingsOn returns the quantity held of each asset of every account on the
// day on, with one query, in the order of the account id and then the asset
// definition id. An account and an asset without a holding record on or
// before that day are not in the list.
func (s *Store) HoldingsOn(ctx context.Context, on time.Time) ([]DayHolding, error) {
	action := "list the holdings of " + on.Format(time.DateOnly)
	rows, err := s.q.QueryContext(ctx, `SELECT a.id, a.name, d.id, d.name, d.code, d.kind, h.quantity, h.held_on
		FROM (`+heldOnDay+`) h
		JOIN accounts a ON a.id = h.account_id
		JOIN asset_definitions d ON d.id = h.asset_definition_id
		ORDER BY a.id, d.id`, on.Format(time.DateOnly))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", action, err)
	}
	defer rows.Close()
	var holdings []DayHolding
	for rows.Next() {
		var h DayHolding
		if err := rows.Scan(&h.AccountID, &h.AccountName, &h.AssetID, &h.AssetName, &h.AssetCode,
			&h.Kind, &h.Quantity, &h.HeldOn); err != nil {
			return nil, fmt.Errorf("%s: %w", action, err)
		}
		holdings = append(holdings, h)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("%s: %w", action, err)
	}
	return holdings, nil
}

// HoldingRecordsFor returns, with one query, the holding records that give
// the quantity held of every account and asset on each day from from to to:
// for each account and asset, the newest holding record on or before from,
// and every holding record after from up to to. The order is the account id,
// then the asset definition id, then the date of the holding record.
func (s *Store) HoldingRecordsFor(ctx context.Context, from, to time.Time) ([]DayHolding, error) {
	action := "list the holding records from " + from.Format(time.DateOnly) + " to " + to.Format(time.DateOnly)
	rows, err := s.q.QueryContext(ctx, `SELECT a.id, a.name, d.id, d.name, d.code, d.kind, h.quantity, h.held_on
		FROM ((`+heldOnDay+`)
			UNION ALL
			(SELECT account_id, asset_definition_id, held_on, quantity
			FROM holding_records WHERE held_on > $1 AND held_on <= $2)) h
		JOIN accounts a ON a.id = h.account_id
		JOIN asset_definitions d ON d.id = h.asset_definition_id
		ORDER BY a.id, d.id, h.held_on`, from.Format(time.DateOnly), to.Format(time.DateOnly))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", action, err)
	}
	defer rows.Close()
	var records []DayHolding
	for rows.Next() {
		var h DayHolding
		if err := rows.Scan(&h.AccountID, &h.AccountName, &h.AssetID, &h.AssetName, &h.AssetCode,
			&h.Kind, &h.Quantity, &h.HeldOn); err != nil {
			return nil, fmt.Errorf("%s: %w", action, err)
		}
		records = append(records, h)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("%s: %w", action, err)
	}
	return records, nil
}

// NewestRecords returns, with one query, each account that has a holding
// record, with the date of its newest holding record, in the order of the
// account id. The accounts that are not in use are in the list.
func (s *Store) NewestRecords(ctx context.Context) ([]NewestRecord, error) {
	const action = "list the newest holding record of each account"
	rows, err := s.q.QueryContext(ctx, `SELECT a.id, a.name, a.update_method, a.in_use, max(h.held_on)
		FROM accounts a JOIN holding_records h ON h.account_id = a.id
		GROUP BY a.id
		ORDER BY a.id`)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", action, err)
	}
	defer rows.Close()
	var records []NewestRecord
	for rows.Next() {
		var r NewestRecord
		if err := rows.Scan(&r.Account.ID, &r.Account.Name, &r.Account.UpdateMethod, &r.Account.InUse, &r.HeldOn); err != nil {
			return nil, fmt.Errorf("%s: %w", action, err)
		}
		records = append(records, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("%s: %w", action, err)
	}
	return records, nil
}

// OldestHeldOn returns the date of the oldest holding record, with one
// query. It reports false when no holding record exists.
func (s *Store) OldestHeldOn(ctx context.Context) (time.Time, bool, error) {
	var oldest sql.NullTime
	if err := s.q.QueryRowContext(ctx, `SELECT min(held_on) FROM holding_records`).Scan(&oldest); err != nil {
		return time.Time{}, false, fmt.Errorf("find the oldest holding record: %w", err)
	}
	return oldest.Time, oldest.Valid, nil
}

// errNotManual means that the holding record of the account, the asset, and
// the date has automatic retrieval or import, which manual entry keeps.
var errNotManual = errors.New("asset: holding record not of manual entry")

// errAssetGone means that the asset definition of a holding record is gone.
var errAssetGone = errors.New("asset: asset definition gone")

// SaveManual saves r as a holding record of manual entry, with the time of
// saving. It replaces the quantity and the time of saving of a holding record
// of manual entry with the same account, asset, and date. It returns
// errNotManual when that holding record has automatic retrieval or import,
// errAssetGone when no asset definition has the id, and errConstraint when
// PostgreSQL refuses r for another constraint.
func (s *Store) SaveManual(ctx context.Context, r HoldingRecord) error {
	action := fmt.Sprintf("save a holding record of the account %d", r.AccountID)
	var id int64
	err := s.q.QueryRowContext(ctx,
		`INSERT INTO holding_records (account_id, asset_definition_id, held_on, quantity, record_method, recorded_at)
		VALUES ($1, $2, $3, $4, 'manual', now())
		ON CONFLICT (account_id, asset_definition_id, held_on) DO UPDATE
		SET quantity = excluded.quantity, recorded_at = excluded.recorded_at
		WHERE holding_records.record_method = 'manual'
		RETURNING id`,
		r.AccountID, r.AssetID, r.HeldOn.Format(time.DateOnly), r.Quantity).Scan(&id)
	var pgErr *pgconn.PgError
	switch {
	case errors.Is(err, sql.ErrNoRows):
		// The WHERE of the update kept the holding record.
		return errNotManual
	case foreignKeyViolation(err, "holding_records_asset_definition_id_fkey"):
		return errAssetGone
	case errors.As(err, &pgErr) && (strings.HasPrefix(pgErr.Code, "23") || strings.HasPrefix(pgErr.Code, "22")):
		// Class 23 is the violation of an integrity constraint, and class 22
		// a value that the column cannot hold.
		return fmt.Errorf("%s: %w: %w", action, errConstraint, err)
	case err != nil:
		return fmt.Errorf("%s: %w", action, err)
	}
	return nil
}

// recordColumns are the columns that scanRecord reads, in its order, of the
// holding record h, its account a, and its asset definition d.
const recordColumns = `h.id, h.account_id, a.name, h.asset_definition_id, d.name, d.code,
	h.held_on, h.quantity, h.record_method, h.recorded_at`

// recordJoin joins the holding records h to their accounts a and their asset
// definitions d.
const recordJoin = ` FROM holding_records h JOIN accounts a ON a.id = h.account_id
	JOIN asset_definitions d ON d.id = h.asset_definition_id`

// scanRecord reads the columns of recordColumns.
func scanRecord(row interface{ Scan(dest ...any) error }) (StoredRecord, error) {
	var r StoredRecord
	err := row.Scan(&r.ID, &r.AccountID, &r.AccountName, &r.AssetID, &r.AssetName, &r.AssetCode,
		&r.HeldOn, &r.Quantity, &r.Method, &r.RecordedAt)
	return r, err
}

// Records returns every holding record of the account with id, the newest
// date first. Records on one date are in the order of registration of the
// asset definitions.
func (s *Store) Records(ctx context.Context, id int64) ([]StoredRecord, error) {
	action := fmt.Sprintf("list the holding records of the account %d", id)
	rows, err := s.q.QueryContext(ctx, `SELECT `+recordColumns+recordJoin+`
		WHERE h.account_id = $1 ORDER BY h.held_on DESC, h.asset_definition_id, h.id`, id)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", action, err)
	}
	defer rows.Close()
	var records []StoredRecord
	for rows.Next() {
		r, err := scanRecord(rows)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", action, err)
		}
		records = append(records, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("%s: %w", action, err)
	}
	return records, nil
}

// GetRecord returns the holding record with id, or ErrNotFound.
func (s *Store) GetRecord(ctx context.Context, id int64) (StoredRecord, error) {
	return s.getRecord(ctx, id, "")
}

// LockRecord is GetRecord, and also locks the holding record FOR UPDATE until
// the end of the transaction, so that no other transaction changes or deletes
// it.
func (s *Store) LockRecord(ctx context.Context, id int64) (StoredRecord, error) {
	return s.getRecord(ctx, id, " FOR UPDATE OF h")
}

func (s *Store) getRecord(ctx context.Context, id int64, lock string) (StoredRecord, error) {
	r, err := scanRecord(s.q.QueryRowContext(ctx, `SELECT `+recordColumns+recordJoin+` WHERE h.id = $1`+lock, id))
	if errors.Is(err, sql.ErrNoRows) {
		return StoredRecord{}, ErrNotFound
	}
	if err != nil {
		return StoredRecord{}, fmt.Errorf("get the holding record %d: %w", id, err)
	}
	return r, nil
}

// UpdateQuantity saves the quantity q and the time of saving over the holding
// record with id. It returns ErrNotFound when no holding record has the id,
// and errConstraint when PostgreSQL refuses q.
func (s *Store) UpdateQuantity(ctx context.Context, id int64, q decimal.Decimal) error {
	action := fmt.Sprintf("update the holding record %d", id)
	res, err := s.q.ExecContext(ctx,
		`UPDATE holding_records SET quantity = $2, recorded_at = now() WHERE id = $1`, id, q)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && (strings.HasPrefix(pgErr.Code, "23") || strings.HasPrefix(pgErr.Code, "22")) {
		// Class 23 is the violation of an integrity constraint, and class 22
		// a value that the column cannot hold.
		return fmt.Errorf("%s: %w: %w", action, errConstraint, err)
	}
	return oneRow(action, res, err)
}

// DeleteRecord removes the holding record with id. It returns ErrNotFound
// when no holding record has the id.
func (s *Store) DeleteRecord(ctx context.Context, id int64) error {
	res, err := s.q.ExecContext(ctx, `DELETE FROM holding_records WHERE id = $1`, id)
	return oneRow(fmt.Sprintf("delete the holding record %d", id), res, err)
}
