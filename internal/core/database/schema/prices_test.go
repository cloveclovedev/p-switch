package schema_test

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

// priceRow is a row of prices. A nil field is NULL.
type priceRow struct {
	assetID, targetCurrency     any
	pricedOn, value, currency   any
	method, source              any
	estimateBaseID, coefficient any
	recordedAt                  any
}

const insertPrice = `INSERT INTO prices (asset_definition_id, target_currency,
	priced_on, value, currency, record_method, source, estimate_base_id,
	estimate_coefficient, recorded_at)
	VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10) RETURNING id`

func insertPriceRow(ctx context.Context, db *sql.DB, r priceRow) (int64, error) {
	var id int64
	err := db.QueryRowContext(ctx, insertPrice, r.assetID, r.targetCurrency,
		r.pricedOn, r.value, r.currency, r.method, r.source, r.estimateBaseID,
		r.coefficient, r.recordedAt).Scan(&id)
	return id, err
}

// assetPrice returns a valid manual price of the asset definition.
func assetPrice(assetID int64) priceRow {
	return priceRow{
		assetID:    assetID,
		pricedOn:   "2026-01-15",
		value:      "1234.5",
		currency:   "JPY",
		method:     "manual",
		recordedAt: time.Date(2026, 1, 15, 3, 0, 0, 0, time.UTC),
	}
}

// currencyRate returns a valid automatic rate of the US dollar in yen.
func currencyRate() priceRow {
	return priceRow{
		targetCurrency: "USD",
		pricedOn:       "2026-01-15",
		value:          "150.25",
		currency:       "JPY",
		method:         "automatic",
		source:         "example_source",
		recordedAt:     time.Date(2026, 1, 15, 3, 0, 0, 0, time.UTC),
	}
}

// estimatedPrice returns a valid estimated price of the asset definition
// from the base asset.
func estimatedPrice(assetID, baseID int64) priceRow {
	r := assetPrice(assetID)
	r.method = "automatic"
	r.estimateBaseID, r.coefficient = baseID, "0.98765"
	return r
}

func TestPrices_AcceptsValidRows(t *testing.T) {
	db, ctx := openMigrated(t)
	ids := insertValidAssets(t, ctx, db)

	for _, tt := range []struct {
		name string
		row  priceRow
	}{
		{"price of an asset", assetPrice(ids["manual"])},
		{"rate of a currency", currencyRate()},
		{"estimated price", estimatedPrice(ids["estimate"], ids["source"])},
		{"automatic price with a source", func() priceRow {
			r := assetPrice(ids["source"])
			r.method, r.source = "automatic", "example_source"
			return r
		}()},
		{"imported price", func() priceRow {
			r := assetPrice(ids["exchange"])
			r.method = "import"
			return r
		}()},
		{"imported estimated price", func() priceRow {
			r := estimatedPrice(ids["estimate"], ids["source"])
			r.method, r.pricedOn = "import", "2026-01-16"
			return r
		}()},
		{"imported estimated price without a coefficient", func() priceRow {
			r := estimatedPrice(ids["estimate"], ids["source"])
			r.method, r.pricedOn, r.coefficient = "import", "2026-01-17", nil
			return r
		}()},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := insertPriceRow(ctx, db, tt.row); err != nil {
				t.Errorf("insert = %v, want nil", err)
			}
		})
	}
}

func TestPrices_RefusesWrongRows(t *testing.T) {
	db, ctx := openMigrated(t)
	ids := insertValidAssets(t, ctx, db)
	assetID := ids["manual"]
	for _, r := range []priceRow{assetPrice(assetID), currencyRate()} {
		if _, err := insertPriceRow(ctx, db, r); err != nil {
			t.Fatalf("insert of the valid row = %v, want nil", err)
		}
	}

	// Each change starts from a valid price of the asset on another date.
	for _, tt := range []struct {
		name             string
		change           func(r *priceRow)
		code, constraint string
	}{
		{"same asset and date", func(r *priceRow) { r.pricedOn = "2026-01-15"; r.value = "1300" }, "23505", "prices_asset_definition_id_priced_on_key"},
		{"same currency and date", func(r *priceRow) { *r = currencyRate(); r.value = "151" }, "23505", "prices_target_currency_priced_on_key"},
		{"asset and currency as target", func(r *priceRow) { r.targetCurrency = "USD" }, "23514", "prices_target_items"},
		{"no target", func(r *priceRow) { r.assetID = nil }, "23514", "prices_target_items"},
		{"other target currency", func(r *priceRow) { r.assetID, r.targetCurrency = nil, "EUR" }, "23514", "prices_target_currency_check"},
		{"other currency", func(r *priceRow) { r.currency = "EUR" }, "23514", "prices_currency_check"},
		{"rate in its own currency", func(r *priceRow) { r.assetID, r.targetCurrency, r.currency = nil, "JPY", "JPY" }, "23514", "prices_target_currency_other"},
		{"rate of the yen in US dollars", func(r *priceRow) { r.assetID, r.targetCurrency, r.currency = nil, "JPY", "USD" }, "23514", "prices_rate_in_yen"},
		{"zero value", func(r *priceRow) { r.value = "0" }, "23514", "prices_value_positive"},
		{"negative value", func(r *priceRow) { r.value = "-0.1" }, "23514", "prices_value_positive"},
		{"negative infinity", func(r *priceRow) { r.value = "-Infinity" }, "23514", "prices_value_positive"},
		{"infinity", func(r *priceRow) { r.value = "Infinity" }, "23514", "prices_value_finite"},
		{"NaN", func(r *priceRow) { r.value = "NaN" }, "23514", "prices_value_finite"},
		{"other record method", func(r *priceRow) { r.method = "estimate" }, "23514", "prices_record_method_check"},
		{"empty source", func(r *priceRow) { r.method, r.source = "automatic", "" }, "23514", "prices_source_not_empty"},
		{"source with a leading space", func(r *priceRow) { r.method, r.source = "automatic", " example_source" }, "23514", "prices_source_trimmed"},
		{"source with a trailing ideographic space", func(r *priceRow) { r.method, r.source = "automatic", "example_source　" }, "23514", "prices_source_trimmed"},
		{"source of only spaces", func(r *priceRow) { r.method, r.source = "automatic", "   " }, "23514", "prices_source_trimmed"},
		{"manual price with a source", func(r *priceRow) { r.source = "example_source" }, "23514", "prices_source_items"},
		{"imported price with a source", func(r *priceRow) { r.method, r.source = "import", "example_source" }, "23514", "prices_source_items"},
		{"automatic estimate base without coefficient", func(r *priceRow) { r.method, r.estimateBaseID = "automatic", ids["source"] }, "23514", "prices_estimate_items"},
		{"automatic coefficient without estimate base", func(r *priceRow) { r.method, r.coefficient = "automatic", "0.98765" }, "23514", "prices_estimate_items"},
		{"manual coefficient without estimate base", func(r *priceRow) { r.coefficient = "0.98765" }, "23514", "prices_estimate_items"},
		{"imported coefficient without estimate base", func(r *priceRow) { r.method, r.coefficient = "import", "0.98765" }, "23514", "prices_estimate_items"},
		{"manual price with an estimate base", func(r *priceRow) { r.estimateBaseID, r.coefficient = ids["source"], "0.98765" }, "23514", "prices_estimate_target"},
		{"rate with an estimate base", func(r *priceRow) {
			*r = currencyRate()
			r.pricedOn, r.estimateBaseID, r.coefficient = "2026-01-16", ids["source"], "0.98765"
		}, "23514", "prices_estimate_target"},
		{"asset as its own estimate base", func(r *priceRow) { *r = estimatedPrice(ids["estimate"], ids["estimate"]) }, "23514", "prices_estimate_target"},
		{"zero coefficient", func(r *priceRow) { *r = estimatedPrice(ids["estimate"], ids["source"]); r.coefficient = "0" }, "23514", "prices_estimate_coefficient_positive"},
		{"negative coefficient", func(r *priceRow) { *r = estimatedPrice(ids["estimate"], ids["source"]); r.coefficient = "-0.5" }, "23514", "prices_estimate_coefficient_positive"},
		{"infinite coefficient", func(r *priceRow) { *r = estimatedPrice(ids["estimate"], ids["source"]); r.coefficient = "Infinity" }, "23514", "prices_estimate_coefficient_finite"},
		{"NaN coefficient", func(r *priceRow) { *r = estimatedPrice(ids["estimate"], ids["source"]); r.coefficient = "NaN" }, "23514", "prices_estimate_coefficient_finite"},
		{"asset that does not exist", func(r *priceRow) { r.assetID = int64(1 << 40) }, "23503", "prices_asset_definition_id_fkey"},
		{"estimate base that does not exist", func(r *priceRow) {
			*r = estimatedPrice(ids["estimate"], 0)
			r.estimateBaseID = int64(1 << 40)
		}, "23503", "prices_estimate_base_id_fkey"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := assetPrice(assetID)
			r.pricedOn = "2026-01-16"
			tt.change(&r)
			_, err := insertPriceRow(ctx, db, r)
			wantPgError(t, err, tt.code, tt.constraint)
		})
	}

	for _, tt := range []struct {
		column string
		change func(r *priceRow)
	}{
		{"priced_on", func(r *priceRow) { r.pricedOn = nil }},
		{"value", func(r *priceRow) { r.value = nil }},
		{"currency", func(r *priceRow) { r.currency = nil }},
		{"record_method", func(r *priceRow) { r.method = nil }},
		{"recorded_at", func(r *priceRow) { r.recordedAt = nil }},
	} {
		t.Run("NULL "+tt.column, func(t *testing.T) {
			r := assetPrice(assetID)
			r.pricedOn = "2026-01-16"
			tt.change(&r)
			_, err := insertPriceRow(ctx, db, r)
			var pgErr *pgconn.PgError
			if !errors.As(err, &pgErr) || pgErr.Code != "23502" || pgErr.ColumnName != tt.column {
				t.Errorf("insert = %v, want the error 23502 of the column %s", err, tt.column)
			}
		})
	}
}

func TestPrices_RefuseTheDeleteOfTheirAssets(t *testing.T) {
	db, ctx := openMigrated(t)
	ids := insertValidAssets(t, ctx, db)
	// The asset of the method manual is the target, and the asset of the
	// method exchange is the base. Neither is in another row of the test.
	targetID, baseID := ids["manual"], ids["exchange"]
	r := estimatedPrice(targetID, baseID)
	if _, err := insertPriceRow(ctx, db, r); err != nil {
		t.Fatal(err)
	}

	_, err := db.ExecContext(ctx, `DELETE FROM asset_definitions WHERE id = $1`, targetID)
	wantPgError(t, err, "23503", "prices_asset_definition_id_fkey")
	_, err = db.ExecContext(ctx, `DELETE FROM asset_definitions WHERE id = $1`, baseID)
	wantPgError(t, err, "23503", "prices_estimate_base_id_fkey")

	if _, err := db.ExecContext(ctx, `DELETE FROM prices`); err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{targetID, baseID} {
		if _, err := db.ExecContext(ctx, `DELETE FROM asset_definitions WHERE id = $1`, id); err != nil {
			t.Errorf("delete of the asset definition %d without prices = %v, want nil", id, err)
		}
	}
}

func TestPrices_KeepTheValue(t *testing.T) {
	db, ctx := openMigrated(t)
	ids := insertValidAssets(t, ctx, db)

	const value, coefficient = "1.23456789012345678901", "0.98765432109876543210"
	r := estimatedPrice(ids["estimate"], ids["source"])
	r.value, r.coefficient = value, coefficient
	id, err := insertPriceRow(ctx, db, r)
	if err != nil {
		t.Fatal(err)
	}
	var gotValue, gotCoefficient string
	if err := db.QueryRowContext(ctx, `SELECT value, estimate_coefficient
		FROM prices WHERE id = $1`, id).Scan(&gotValue, &gotCoefficient); err != nil {
		t.Fatal(err)
	}
	if gotValue != value {
		t.Errorf("value = %s, want %s", gotValue, value)
	}
	if gotCoefficient != coefficient {
		t.Errorf("estimate_coefficient = %s, want %s", gotCoefficient, coefficient)
	}
}
