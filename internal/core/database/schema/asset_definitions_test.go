package schema_test

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"io/fs"
	"regexp"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/mkuri/p-switch/internal/core/database"
	"github.com/mkuri/p-switch/internal/core/database/databasetest"
	"github.com/mkuri/p-switch/internal/core/database/schema"
)

// assetRow is a row of asset_definitions. A nil field is NULL.
type assetRow struct {
	name, code, kind, method string
	currency, source         any
	baseID, coefficient      any
	changedOn                any
	isEstimate               bool
}

const insertAsset = `INSERT INTO asset_definitions (name, code, kind, price_method,
	price_currency, price_source, estimate_base_id, estimate_coefficient,
	estimate_coefficient_changed_on, is_estimate)
	VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10) RETURNING id`

func insertAssetRow(ctx context.Context, db *sql.DB, r assetRow) (int64, error) {
	var id int64
	err := db.QueryRowContext(ctx, insertAsset, r.name, r.code, r.kind, r.method,
		r.currency, r.source, r.baseID, r.coefficient, r.changedOn, r.isEstimate).Scan(&id)
	return id, err
}

// wantPgError fails the test unless err is the error code of constraint.
func wantPgError(t *testing.T, err error, code, constraint string) {
	t.Helper()
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != code || pgErr.ConstraintName != constraint {
		t.Errorf("error = %v, want the error %s of %s", err, code, constraint)
	}
}

func openMigrated(t *testing.T) (*sql.DB, context.Context) {
	t.Helper()
	cfg := databasetest.StartMigrated(t, rand.Text())
	db, err := database.Open(cfg, timeout)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	ctx, cancel := context.WithTimeout(t.Context(), timeout)
	t.Cleanup(cancel)
	return db, ctx
}

// validAssets returns a valid row of each price method. The row of the
// method estimate uses the row of the method source as its base.
func validAssets(baseID any) map[string]assetRow {
	return map[string]assetRow{
		"exchange": {name: "Example Coin", code: "EXC", kind: "crypto", method: "exchange"},
		"source": {name: "Example Stock", code: "1234", kind: "stock", method: "source",
			currency: "JPY", source: "yahoo_finance"},
		"estimate": {name: "Example Fund", code: "0000000A", kind: "mixed", method: "estimate",
			baseID: baseID, coefficient: "0.5", changedOn: "2026-01-15", isEstimate: true},
		"fixed":  {name: "Japanese Yen", code: "JPY", kind: "cash", method: "fixed", currency: "JPY"},
		"manual": {name: "Example Bond", code: "EXB1", kind: "bond", method: "manual", currency: "USD"},
	}
}

// insertValidAssets inserts the valid row of each method, and returns their
// ids by method.
func insertValidAssets(t *testing.T, ctx context.Context, db *sql.DB) map[string]int64 {
	t.Helper()
	ids := map[string]int64{}
	sourceID, err := insertAssetRow(ctx, db, validAssets(nil)["source"])
	if err != nil {
		t.Fatalf("insert of the method source = %v, want nil", err)
	}
	ids["source"] = sourceID
	for _, method := range []string{"exchange", "estimate", "fixed", "manual"} {
		id, err := insertAssetRow(ctx, db, validAssets(sourceID)[method])
		if err != nil {
			t.Fatalf("insert of the method %s = %v, want nil", method, err)
		}
		ids[method] = id
	}
	return ids
}

func TestAssetDefinitions_RefusesWrongRows(t *testing.T) {
	db, ctx := openMigrated(t)
	ids := insertValidAssets(t, ctx, db)
	valid := validAssets(ids["source"])

	for _, tt := range []struct {
		name, method     string
		change           func(r *assetRow)
		code, constraint string
	}{
		{"same code", "manual", func(r *assetRow) { r.code = "EXC" }, "23505", "asset_definitions_code_key"},
		{"empty name", "manual", func(r *assetRow) { r.name = "" }, "23514", "asset_definitions_name_not_empty"},
		{"leading space in name", "manual", func(r *assetRow) { r.name = " Example Note" }, "23514", "asset_definitions_name_trimmed"},
		{"trailing ideographic space in name", "manual", func(r *assetRow) { r.name = "Example Note　" }, "23514", "asset_definitions_name_trimmed"},
		{"empty code", "manual", func(r *assetRow) { r.code = "" }, "23514", "asset_definitions_code_not_empty"},
		{"leading space in code", "manual", func(r *assetRow) { r.code = " EXB2" }, "23514", "asset_definitions_code_normalized"},
		{"trailing ideographic space in code", "manual", func(r *assetRow) { r.code = "EXB2　" }, "23514", "asset_definitions_code_normalized"},
		{"lower case code", "manual", func(r *assetRow) { r.code = "exb2" }, "23514", "asset_definitions_code_normalized"},
		{"other kind", "manual", func(r *assetRow) { r.kind = "real_estate" }, "23514", "asset_definitions_kind_check"},
		{"other price method", "exchange", func(r *assetRow) { r.code = "EXC2"; r.method = "broker" }, "23514", "asset_definitions_price_method_check"},
		{"other currency", "manual", func(r *assetRow) { r.code = "EXB2"; r.currency = "EUR" }, "23514", "asset_definitions_price_currency_check"},
		{"other source", "source", func(r *assetRow) { r.code = "5678"; r.source = "other_source" }, "23514", "asset_definitions_price_source_check"},

		{"source without currency", "source", func(r *assetRow) { r.code = "5678"; r.currency = nil }, "23514", "asset_definitions_price_currency_items"},
		{"source without source", "source", func(r *assetRow) { r.code = "5678"; r.source = nil }, "23514", "asset_definitions_price_source_items"},
		{"source with coefficient", "source", func(r *assetRow) { r.code = "5678"; r.coefficient = "0.5" }, "23514", "asset_definitions_estimate_items"},
		{"estimate without base", "estimate", func(r *assetRow) { r.code = "0000000B"; r.baseID = nil }, "23514", "asset_definitions_estimate_items"},
		{"estimate without coefficient", "estimate", func(r *assetRow) { r.code = "0000000B"; r.coefficient = nil }, "23514", "asset_definitions_estimate_items"},
		{"estimate without date", "estimate", func(r *assetRow) { r.code = "0000000B"; r.changedOn = nil }, "23514", "asset_definitions_estimate_items"},
		{"estimate with currency", "estimate", func(r *assetRow) { r.code = "0000000B"; r.currency = "JPY" }, "23514", "asset_definitions_price_currency_items"},
		{"estimate with source", "estimate", func(r *assetRow) { r.code = "0000000B"; r.source = "mufg_fund_api" }, "23514", "asset_definitions_price_source_items"},
		{"exchange with currency", "exchange", func(r *assetRow) { r.code = "EXC2"; r.currency = "USD" }, "23514", "asset_definitions_price_currency_items"},
		{"exchange with date", "exchange", func(r *assetRow) { r.code = "EXC2"; r.changedOn = "2026-01-15" }, "23514", "asset_definitions_estimate_items"},
		{"fixed without currency", "fixed", func(r *assetRow) { r.code = "USD"; r.currency = nil }, "23514", "asset_definitions_price_currency_items"},
		{"manual without currency", "manual", func(r *assetRow) { r.code = "EXB2"; r.currency = nil }, "23514", "asset_definitions_price_currency_items"},
		{"manual with source", "manual", func(r *assetRow) { r.code = "EXB2"; r.source = "yahoo_finance" }, "23514", "asset_definitions_price_source_items"},
		{"manual with base", "manual", func(r *assetRow) { r.code = "EXB2"; r.baseID = ids["exchange"] }, "23514", "asset_definitions_estimate_items"},

		{"fixed that is not cash", "fixed", func(r *assetRow) { r.code = "USD"; r.kind = "other" }, "23514", "asset_definitions_cash_fixed"},
		{"cash that is not fixed", "manual", func(r *assetRow) { r.code = "USD"; r.kind = "cash" }, "23514", "asset_definitions_cash_fixed"},
		{"cash with other code", "fixed", func(r *assetRow) { r.code = "USD" }, "23514", "asset_definitions_cash_code"},

		{"zero coefficient", "estimate", func(r *assetRow) { r.code = "0000000B"; r.coefficient = "0" }, "23514", "asset_definitions_estimate_coefficient_positive"},
		{"negative coefficient", "estimate", func(r *assetRow) { r.code = "0000000B"; r.coefficient = "-0.5" }, "23514", "asset_definitions_estimate_coefficient_positive"},
		{"estimate that is not marked", "estimate", func(r *assetRow) { r.code = "0000000B"; r.isEstimate = false }, "23514", "asset_definitions_is_estimate_check"},
		{"other method that is marked", "exchange", func(r *assetRow) { r.code = "EXC2"; r.isEstimate = true }, "23514", "asset_definitions_is_estimate_check"},
		{"base that is an estimate", "estimate", func(r *assetRow) { r.code = "0000000B"; r.baseID = ids["estimate"] }, "23503", "asset_definitions_estimate_base_fkey"},
		{"base that does not exist", "estimate", func(r *assetRow) { r.code = "0000000B"; r.baseID = int64(1 << 40) }, "23503", "asset_definitions_estimate_base_fkey"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := valid[tt.method]
			tt.change(&r)
			_, err := insertAssetRow(ctx, db, r)
			wantPgError(t, err, tt.code, tt.constraint)
		})
	}

	t.Run("base that is the row itself", func(t *testing.T) {
		_, err := db.ExecContext(ctx, `UPDATE asset_definitions SET estimate_base_id = id WHERE id = $1`, ids["estimate"])
		wantPgError(t, err, "23514", "asset_definitions_estimate_base_other")
	})
	t.Run("base marked as an estimate", func(t *testing.T) {
		_, err := db.ExecContext(ctx, `UPDATE asset_definitions SET estimate_base_is_estimate = true WHERE id = $1`, ids["estimate"])
		wantPgError(t, err, "23514", "asset_definitions_estimate_base_is_estimate_check")
	})
}

func TestAssetDefinitions_KeepTheBase(t *testing.T) {
	db, ctx := openMigrated(t)
	ids := insertValidAssets(t, ctx, db)

	t.Run("change of a base to estimate", func(t *testing.T) {
		_, err := db.ExecContext(ctx, `UPDATE asset_definitions SET price_method = 'estimate',
			price_currency = NULL, price_source = NULL, estimate_base_id = $1,
			estimate_coefficient = 2, estimate_coefficient_changed_on = '2026-01-15',
			is_estimate = true WHERE id = $2`, ids["exchange"], ids["source"])
		wantPgError(t, err, "23503", "asset_definitions_estimate_base_fkey")
	})
	t.Run("delete of a base", func(t *testing.T) {
		_, err := db.ExecContext(ctx, `DELETE FROM asset_definitions WHERE id = $1`, ids["source"])
		wantPgError(t, err, "23503", "asset_definitions_estimate_base_fkey")
	})
	t.Run("delete of an asset that is not a base", func(t *testing.T) {
		if _, err := db.ExecContext(ctx, `DELETE FROM asset_definitions WHERE id = $1`, ids["manual"]); err != nil {
			t.Errorf("delete = %v, want nil", err)
		}
	})
}

func TestAssetDefinitions_KeepIDAndCoefficient(t *testing.T) {
	db, ctx := openMigrated(t)
	ids := insertValidAssets(t, ctx, db)

	var id int64
	if err := db.QueryRowContext(ctx, `UPDATE asset_definitions SET code = '5678'
		WHERE id = $1 RETURNING id`, ids["source"]).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if id != ids["source"] {
		t.Errorf("id after the update of code = %d, want %d", id, ids["source"])
	}
	var name string
	if err := db.QueryRowContext(ctx, `SELECT name FROM asset_definitions WHERE code = '5678'`).Scan(&name); err != nil {
		t.Fatal(err)
	}
	if name != "Example Stock" {
		t.Errorf("name of the code 5678 = %q, want %q", name, "Example Stock")
	}

	const coefficient = "1.23456789012345678901"
	r := validAssets(ids["source"])["estimate"]
	r.code, r.coefficient = "0000000B", coefficient
	estimateID, err := insertAssetRow(ctx, db, r)
	if err != nil {
		t.Fatal(err)
	}
	var got string
	if err := db.QueryRowContext(ctx, `SELECT estimate_coefficient FROM asset_definitions
		WHERE id = $1`, estimateID).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if got != coefficient {
		t.Errorf("coefficient = %s, want %s", got, coefficient)
	}
}

func TestAssetDefinitions_KeepThePriceUnitSize(t *testing.T) {
	db, ctx := openMigrated(t)
	ids := insertValidAssets(t, ctx, db)

	sizeOf := func(id int64) int64 {
		t.Helper()
		var size int64
		if err := db.QueryRowContext(ctx, `SELECT price_unit_size FROM asset_definitions
			WHERE id = $1`, id).Scan(&size); err != nil {
			t.Fatal(err)
		}
		return size
	}
	for method, id := range ids {
		if got := sizeOf(id); got != 1 {
			t.Errorf("price unit size of the method %s without the column = %d, want 1", method, got)
		}
	}

	var id int64
	if err := db.QueryRowContext(ctx, `INSERT INTO asset_definitions (name, code, kind,
		price_method, price_currency, price_source, is_estimate, price_unit_size)
		VALUES ('Example Fund B', '0000000C', 'stock', 'source', 'JPY', 'mufg_fund_api', false, 10000)
		RETURNING id`).Scan(&id); err != nil {
		t.Fatalf("insert with the price unit size 10000 = %v, want nil", err)
	}
	if got := sizeOf(id); got != 10000 {
		t.Errorf("price unit size = %d, want 10000", got)
	}

	for _, tt := range []struct {
		name, method     string
		size             int
		code, constraint string
	}{
		{"zero", "manual", 0, "23514", "asset_definitions_price_unit_size_positive"},
		{"negative", "manual", -10000, "23514", "asset_definitions_price_unit_size_positive"},
		{"fixed with 10000", "fixed", 10000, "23514", "asset_definitions_price_unit_size_fixed"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := db.ExecContext(ctx, `UPDATE asset_definitions SET price_unit_size = $1
				WHERE id = $2`, tt.size, ids[tt.method])
			wantPgError(t, err, tt.code, tt.constraint)
		})
	}
	t.Run("NULL", func(t *testing.T) {
		_, err := db.ExecContext(ctx, `UPDATE asset_definitions SET price_unit_size = NULL
			WHERE id = $1`, ids["manual"])
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "23502" || pgErr.ColumnName != "price_unit_size" {
			t.Errorf("update = %v, want the error 23502 of the column price_unit_size", err)
		}
	})
}

// TestAssetDefinitions_GiveExistingRowsThePriceUnitSize1 applies the
// migration of the price unit size to a database that already holds an asset
// definition.
func TestAssetDefinitions_GiveExistingRowsThePriceUnitSize1(t *testing.T) {
	const sizeMigration = "migrations/20261206122321_price_unit_size.sql"
	cfg := databasetest.Start(t, rand.Text())
	files, err := fs.Glob(schema.Migrations, "migrations/*.sql")
	if err != nil {
		t.Fatal(err)
	}
	run := func(file string) {
		t.Helper()
		sql, err := fs.ReadFile(schema.Migrations, file)
		if err != nil {
			t.Fatal(err)
		}
		databasetest.Exec(t, cfg, string(sql))
	}
	found := false
	for _, file := range files { // fs.Glob sorts the names.
		if file == sizeMigration {
			found = true
			break
		}
		run(file)
	}
	if !found {
		t.Fatalf("no migration %s", sizeMigration)
	}
	databasetest.Exec(t, cfg, `INSERT INTO asset_definitions (name, code, kind, price_method,
		price_currency, is_estimate) VALUES ('Example Bond', 'EXB1', 'bond', 'manual', 'USD', false)`)
	run(sizeMigration)

	db, err := database.Open(cfg, timeout)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	ctx, cancel := context.WithTimeout(t.Context(), timeout)
	t.Cleanup(cancel)
	var size int64
	if err := db.QueryRowContext(ctx, `SELECT price_unit_size FROM asset_definitions
		WHERE code = 'EXB1'`).Scan(&size); err != nil {
		t.Fatal(err)
	}
	if size != 1 {
		t.Errorf("price unit size of the existing row = %d, want 1", size)
	}
}

// TestAssetDefinitions_TrimTheWhiteSpaceOfAccounts keeps the lists of white
// space of the name and the code equal to the list of accounts_name_trimmed,
// which TestAccounts_RefusesWhiteSpaceThatGoTrims keeps equal to Go.
func TestAssetDefinitions_TrimTheWhiteSpaceOfAccounts(t *testing.T) {
	db, ctx := openMigrated(t)

	btrimList := regexp.MustCompile(`btrim\(\w+, '([^']*)'::text\)`)
	list := func(constraint string) string {
		t.Helper()
		var expr string
		if err := db.QueryRowContext(ctx, `SELECT pg_get_expr(conbin, conrelid) FROM pg_constraint
			WHERE conname = $1`, constraint).Scan(&expr); err != nil {
			t.Fatalf("expression of %s: %v", constraint, err)
		}
		m := btrimList.FindAllStringSubmatch(expr, -1)
		if len(m) != 1 {
			t.Fatalf("expression of %s = %q, want one btrim with a list", constraint, expr)
		}
		return m[0][1]
	}
	want := list("accounts_name_trimmed")
	for _, constraint := range []string{"asset_definitions_name_trimmed", "asset_definitions_code_normalized"} {
		if got := list(constraint); got != want {
			t.Errorf("list of %s = %+q, want the list of accounts_name_trimmed %+q", constraint, got, want)
		}
	}
}
