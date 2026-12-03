package asset

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5/pgconn"
)

// Store reads and writes the accounts in PostgreSQL.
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
