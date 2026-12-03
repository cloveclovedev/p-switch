package asset

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5/pgconn"
)

// Store reads and writes the accounts and the asset definitions in
// PostgreSQL.
type Store struct {
	db *sql.DB
}

// NewStore returns a store on db.
func NewStore(db *sql.DB) *Store {
	return &Store{db: db}
}

// List returns every account in the order of registration.
func (s *Store) List(ctx context.Context) ([]Account, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, update_method, in_use FROM accounts ORDER BY id`)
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
	a := Account{ID: id}
	err := s.db.QueryRowContext(ctx, `SELECT name, update_method, in_use FROM accounts WHERE id = $1`, id).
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
	err := s.db.QueryRowContext(ctx,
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
	res, err := s.db.ExecContext(ctx,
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
	res, err := s.db.ExecContext(ctx, `UPDATE accounts SET in_use = $2 WHERE id = $1`, id, inUse)
	return oneRow(fmt.Sprintf("mark the account %d", id), res, err)
}

// Delete removes the account with id. It returns ErrNotFound when no account
// has the id.
func (s *Store) Delete(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM accounts WHERE id = $1`, id)
	return oneRow(fmt.Sprintf("delete the account %d", id), res, err)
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

// ListAssets returns every asset definition in the order of registration.
func (s *Store) ListAssets(ctx context.Context) ([]AssetDefinition, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, code, kind, price_method,
		coalesce(price_currency, ''), coalesce(price_source, '') FROM asset_definitions ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("list the asset definitions: %w", err)
	}
	defer rows.Close()
	var defs []AssetDefinition
	for rows.Next() {
		var d AssetDefinition
		if err := rows.Scan(&d.ID, &d.Name, &d.Code, &d.Kind, &d.PriceMethod, &d.Currency, &d.Source); err != nil {
			return nil, fmt.Errorf("list the asset definitions: %w", err)
		}
		defs = append(defs, d)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list the asset definitions: %w", err)
	}
	return defs, nil
}

// GetAsset returns the asset definition with id, or ErrNotFound.
func (s *Store) GetAsset(ctx context.Context, id int64) (AssetDefinition, error) {
	d := AssetDefinition{ID: id}
	err := s.db.QueryRowContext(ctx, `SELECT name, code, kind, price_method,
		coalesce(price_currency, ''), coalesce(price_source, '') FROM asset_definitions WHERE id = $1`, id).
		Scan(&d.Name, &d.Code, &d.Kind, &d.PriceMethod, &d.Currency, &d.Source)
	if errors.Is(err, sql.ErrNoRows) {
		return AssetDefinition{}, ErrNotFound
	}
	if err != nil {
		return AssetDefinition{}, fmt.Errorf("get the asset definition %d: %w", id, err)
	}
	return d, nil
}

// CreateAsset saves a new asset definition and returns its id. An empty
// currency or source is NULL. It returns errCodeTaken when another asset
// definition has the code, and errCodeNotNormal when PostgreSQL refuses the
// code as not normalized.
func (s *Store) CreateAsset(ctx context.Context, d AssetDefinition) (int64, error) {
	var id int64
	err := s.db.QueryRowContext(ctx,
		`INSERT INTO asset_definitions (name, code, kind, price_method, price_currency, price_source, is_estimate)
		VALUES ($1, $2, $3, $4, nullif($5, ''), nullif($6, ''), false) RETURNING id`,
		d.Name, d.Code, d.Kind, d.PriceMethod, d.Currency, d.Source).Scan(&id)
	if err != nil {
		return 0, assetWriteError("create an asset definition", err)
	}
	return id, nil
}

// UpdateAsset saves d over the asset definition with the same id, so the id
// stays. An empty currency or source is NULL. It returns ErrNotFound when no
// asset definition has the id, errCodeTaken when another asset definition has
// the code, and errCodeNotNormal when PostgreSQL refuses the code as not
// normalized.
func (s *Store) UpdateAsset(ctx context.Context, d AssetDefinition) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE asset_definitions SET name = $2, code = $3, kind = $4, price_method = $5,
		price_currency = nullif($6, ''), price_source = nullif($7, '') WHERE id = $1`,
		d.ID, d.Name, d.Code, d.Kind, d.PriceMethod, d.Currency, d.Source)
	if err != nil {
		return assetWriteError(fmt.Sprintf("update the asset definition %d", d.ID), err)
	}
	return oneRow(fmt.Sprintf("update the asset definition %d", d.ID), res, nil)
}

// DeleteAsset removes the asset definition with id. It returns ErrNotFound
// when no asset definition has the id.
func (s *Store) DeleteAsset(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM asset_definitions WHERE id = $1`, id)
	return oneRow(fmt.Sprintf("delete the asset definition %d", id), res, err)
}

// assetWriteError turns the unique violation of the code into errCodeTaken,
// and the violation of the normalized code into errCodeNotNormal.
func assetWriteError(action string, err error) error {
	var pgErr *pgconn.PgError
	switch {
	case errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == "asset_definitions_code_key":
		return errCodeTaken
	case errors.As(err, &pgErr) && pgErr.Code == "23514" && pgErr.ConstraintName == "asset_definitions_code_normalized":
		return errCodeNotNormal
	}
	return fmt.Errorf("%s: %w", action, err)
}
