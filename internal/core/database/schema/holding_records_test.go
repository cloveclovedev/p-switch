package schema_test

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

// holdingRow is a row of holding_records. A nil field is NULL.
type holdingRow struct {
	accountID, assetID any
	heldOn, quantity   any
	method, recordedAt any
}

const insertHolding = `INSERT INTO holding_records (account_id, asset_definition_id,
	held_on, quantity, record_method, recorded_at)
	VALUES ($1, $2, $3, $4, $5, $6) RETURNING id`

func insertHoldingRow(ctx context.Context, db *sql.DB, r holdingRow) (int64, error) {
	var id int64
	err := db.QueryRowContext(ctx, insertHolding, r.accountID, r.assetID,
		r.heldOn, r.quantity, r.method, r.recordedAt).Scan(&id)
	return id, err
}

// insertAccount inserts an account of manual entry, and returns its id.
func insertAccount(t *testing.T, ctx context.Context, db *sql.DB, name string) int64 {
	t.Helper()
	var id int64
	if err := db.QueryRowContext(ctx, `INSERT INTO accounts (name, update_method)
		VALUES ($1, 'manual') RETURNING id`, name).Scan(&id); err != nil {
		t.Fatalf("insert of the account %q = %v, want nil", name, err)
	}
	return id
}

// validHolding returns a valid row of manual entry for the account and the
// asset definition.
func validHolding(accountID, assetID int64) holdingRow {
	return holdingRow{
		accountID:  accountID,
		assetID:    assetID,
		heldOn:     "2026-01-15",
		quantity:   "12.5",
		method:     "manual",
		recordedAt: time.Date(2026, 1, 15, 3, 0, 0, 0, time.UTC),
	}
}

func TestHoldingRecords_AcceptsValidRows(t *testing.T) {
	db, ctx := openMigrated(t)
	accountID := insertAccount(t, ctx, db, "Example Bank")
	assetID := insertValidAssets(t, ctx, db)["manual"]

	for _, tt := range []struct {
		name, heldOn, quantity, method string
	}{
		{"automatic", "2026-01-15", "12.5", "automatic"},
		{"manual", "2026-01-16", "12.5", "manual"},
		{"import", "2026-01-17", "12.5", "import"},
		{"zero quantity", "2026-01-18", "0", "manual"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := validHolding(accountID, assetID)
			r.heldOn, r.quantity, r.method = tt.heldOn, tt.quantity, tt.method
			if _, err := insertHoldingRow(ctx, db, r); err != nil {
				t.Errorf("insert = %v, want nil", err)
			}
		})
	}
}

func TestHoldingRecords_RefusesWrongRows(t *testing.T) {
	db, ctx := openMigrated(t)
	accountID := insertAccount(t, ctx, db, "Example Bank")
	assetID := insertValidAssets(t, ctx, db)["manual"]
	if _, err := insertHoldingRow(ctx, db, validHolding(accountID, assetID)); err != nil {
		t.Fatalf("insert of the valid row = %v, want nil", err)
	}

	for _, tt := range []struct {
		name             string
		change           func(r *holdingRow)
		code, constraint string
	}{
		{"same account, asset, and date", func(r *holdingRow) { r.quantity = "13" }, "23505", "holding_records_account_id_asset_definition_id_held_on_key"},
		{"negative quantity", func(r *holdingRow) { r.heldOn = "2026-01-16"; r.quantity = "-0.1" }, "23514", "holding_records_quantity_not_negative"},
		{"negative infinity", func(r *holdingRow) { r.heldOn = "2026-01-16"; r.quantity = "-Infinity" }, "23514", "holding_records_quantity_not_negative"},
		{"infinity", func(r *holdingRow) { r.heldOn = "2026-01-16"; r.quantity = "Infinity" }, "23514", "holding_records_quantity_finite"},
		{"NaN", func(r *holdingRow) { r.heldOn = "2026-01-16"; r.quantity = "NaN" }, "23514", "holding_records_quantity_finite"},
		{"other record method", func(r *holdingRow) { r.heldOn = "2026-01-16"; r.method = "estimate" }, "23514", "holding_records_record_method_check"},
		{"account that does not exist", func(r *holdingRow) { r.accountID = int64(1 << 40) }, "23503", "holding_records_account_id_fkey"},
		{"asset that does not exist", func(r *holdingRow) { r.assetID = int64(1 << 40) }, "23503", "holding_records_asset_definition_id_fkey"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := validHolding(accountID, assetID)
			tt.change(&r)
			_, err := insertHoldingRow(ctx, db, r)
			wantPgError(t, err, tt.code, tt.constraint)
		})
	}

	for _, tt := range []struct {
		column string
		change func(r *holdingRow)
	}{
		{"account_id", func(r *holdingRow) { r.accountID = nil }},
		{"asset_definition_id", func(r *holdingRow) { r.assetID = nil }},
		{"held_on", func(r *holdingRow) { r.heldOn = nil }},
		{"quantity", func(r *holdingRow) { r.quantity = nil }},
		{"record_method", func(r *holdingRow) { r.method = nil }},
		{"recorded_at", func(r *holdingRow) { r.recordedAt = nil }},
	} {
		t.Run("NULL "+tt.column, func(t *testing.T) {
			r := validHolding(accountID, assetID)
			r.heldOn = "2026-01-16"
			tt.change(&r)
			_, err := insertHoldingRow(ctx, db, r)
			var pgErr *pgconn.PgError
			if !errors.As(err, &pgErr) || pgErr.Code != "23502" || pgErr.ColumnName != tt.column {
				t.Errorf("insert = %v, want the error 23502 of the column %s", err, tt.column)
			}
		})
	}
}

func TestHoldingRecords_RefuseTheDeleteOfTheirAccountAndAsset(t *testing.T) {
	db, ctx := openMigrated(t)
	accountID := insertAccount(t, ctx, db, "Example Bank")
	assetID := insertValidAssets(t, ctx, db)["manual"]
	if _, err := insertHoldingRow(ctx, db, validHolding(accountID, assetID)); err != nil {
		t.Fatal(err)
	}

	_, err := db.ExecContext(ctx, `DELETE FROM accounts WHERE id = $1`, accountID)
	wantPgError(t, err, "23503", "holding_records_account_id_fkey")
	_, err = db.ExecContext(ctx, `DELETE FROM asset_definitions WHERE id = $1`, assetID)
	wantPgError(t, err, "23503", "holding_records_asset_definition_id_fkey")

	if _, err := db.ExecContext(ctx, `DELETE FROM holding_records`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `DELETE FROM accounts WHERE id = $1`, accountID); err != nil {
		t.Errorf("delete of the account without holding records = %v, want nil", err)
	}
	if _, err := db.ExecContext(ctx, `DELETE FROM asset_definitions WHERE id = $1`, assetID); err != nil {
		t.Errorf("delete of the asset definition without holding records = %v, want nil", err)
	}
}

func TestHoldingRecords_KeepTheQuantityAndTheAsset(t *testing.T) {
	db, ctx := openMigrated(t)
	accountID := insertAccount(t, ctx, db, "Example Bank")
	assetID := insertValidAssets(t, ctx, db)["manual"]

	const quantity = "1.23456789012345678901"
	r := validHolding(accountID, assetID)
	r.quantity = quantity
	id, err := insertHoldingRow(ctx, db, r)
	if err != nil {
		t.Fatal(err)
	}
	var got string
	if err := db.QueryRowContext(ctx, `SELECT quantity FROM holding_records
		WHERE id = $1`, id).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if got != quantity {
		t.Errorf("quantity = %s, want %s", got, quantity)
	}

	if _, err := db.ExecContext(ctx, `UPDATE asset_definitions SET code = 'EXB9'
		WHERE id = $1`, assetID); err != nil {
		t.Fatal(err)
	}
	var recordID int64
	if err := db.QueryRowContext(ctx, `SELECT h.id FROM holding_records h
		JOIN asset_definitions a ON a.id = h.asset_definition_id
		WHERE a.code = 'EXB9'`).Scan(&recordID); err != nil {
		t.Fatalf("holding record of the code EXB9: %v", err)
	}
	if recordID != id {
		t.Errorf("holding record of the code EXB9 = %d, want %d", recordID, id)
	}
}
