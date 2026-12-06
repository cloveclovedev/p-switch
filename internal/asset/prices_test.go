package asset

import (
	"database/sql"
	"testing"
)

const assetHasPrices = "この資産の定義には、この資産の価格か、この資産から推定した価格があるので削除できません。"

// insertPrice saves a manual price of the asset definition with SQL and
// returns its id.
func (p *accountPages) insertPrice(t *testing.T, asset int64, pricedOn string) int64 {
	t.Helper()
	var id int64
	err := p.db.QueryRowContext(t.Context(),
		`INSERT INTO prices (asset_definition_id, priced_on, value, currency, record_method, recorded_at)
		VALUES ($1, $2, 1234.5, 'JPY', 'manual', now()) RETURNING id`, asset, pricedOn).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// insertEstimatedPrice saves an automatic price of the asset definition that
// was estimated from base with SQL and returns its id.
func (p *accountPages) insertEstimatedPrice(t *testing.T, asset, base int64, pricedOn string) int64 {
	t.Helper()
	var id int64
	err := p.db.QueryRowContext(t.Context(),
		`INSERT INTO prices (asset_definition_id, priced_on, value, currency, record_method,
			estimate_base_id, estimate_coefficient, recorded_at)
		VALUES ($1, $2, 617.25, 'JPY', 'automatic', $3, 0.5, now()) RETURNING id`, asset, pricedOn, base).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// checkPriceStays checks that the price with id still refers to asset and
// base. base is 0 for a price that was not estimated.
func (p *accountPages) checkPriceStays(t *testing.T, id, asset, base int64) {
	t.Helper()
	var gotAsset int64
	var gotBase sql.NullInt64
	err := p.db.QueryRowContext(t.Context(),
		`SELECT asset_definition_id, estimate_base_id FROM prices WHERE id = $1`, id).Scan(&gotAsset, &gotBase)
	if err != nil {
		t.Fatalf("read the price %d: %v, want the price to stay", id, err)
	}
	if gotAsset != asset || gotBase.Int64 != base {
		t.Errorf("price %d = asset %d, base %d, want asset %d, base %d", id, gotAsset, gotBase.Int64, asset, base)
	}
}

func TestDeletePages_Prices(t *testing.T) {
	p := newAccountPages(t)
	store := NewStore(p.db)

	t.Run("asset definition with a price", func(t *testing.T) {
		asset := p.registerAsset(t, assetForm(FieldName, "Priced Asset", FieldCode, "PR01"))
		price := p.insertPrice(t, asset, "2026-01-15")

		path := assetPath(asset) + "/delete"
		p.checkRefusedConfirmation(t, path, "<h1>資産の定義を削除できません</h1>", "<p>"+assetHasPrices, ">Priced Asset<",
			"<code>PR01</code>", `href="/assets">資産の定義の一覧に戻る</a>`)
		p.checkConflict(t, path, "<p>「Priced Asset（PR01）」を削除できませんでした。</p>", "<p>"+assetHasPrices, `role="alert"`, ">Priced Asset<")
		if _, err := store.GetAsset(t.Context(), asset); err != nil {
			t.Errorf("get the asset definition: %v, want the asset definition to stay", err)
		}
		p.checkPriceStays(t, price, asset, 0)
	})

	t.Run("estimate base of a saved price", func(t *testing.T) {
		// The target of the price no longer estimates from the base, so only
		// the saved price refers to the base.
		base := p.registerAsset(t, assetForm(FieldName, "Price Base", FieldCode, "PB01"))
		target := p.registerAsset(t, assetForm(FieldName, "Price Target", FieldCode, "PT01"))
		price := p.insertEstimatedPrice(t, target, base, "2026-01-15")

		path := assetPath(base) + "/delete"
		p.checkRefusedConfirmation(t, path, "<h1>資産の定義を削除できません</h1>", "<p>"+assetHasPrices, ">Price Base<", "<code>PB01</code>")
		p.checkConflict(t, path, "<p>「Price Base（PB01）」を削除できませんでした。</p>", "<p>"+assetHasPrices, `role="alert"`, ">Price Base<")
		if _, err := store.GetAsset(t.Context(), base); err != nil {
			t.Errorf("get the base: %v, want the base to stay", err)
		}
		p.checkPriceStays(t, price, target, base)
	})

	t.Run("asset definition with a holding record and a price", func(t *testing.T) {
		account := p.register(t, "Priced Account", UpdateManual)
		asset := p.registerAsset(t, assetForm(FieldName, "Recorded Priced", FieldCode, "RP01"))
		p.insertRecord(t, account, asset, "2026-01-15")
		price := p.insertPrice(t, asset, "2026-01-15")

		path := assetPath(asset) + "/delete"
		// Each reason is its own paragraph, on the page and after the POST.
		p.checkRefusedConfirmation(t, path, "<p>"+assetHasRecords, "<p>"+assetHasPrices)
		p.checkConflict(t, path, "<p>「Recorded Priced（RP01）」を削除できませんでした。</p>", "<p>"+assetHasRecords, "<p>"+assetHasPrices)
		if _, err := store.GetAsset(t.Context(), asset); err != nil {
			t.Errorf("get the asset definition: %v, want the asset definition to stay", err)
		}
		p.checkPriceStays(t, price, asset, 0)
	})

	t.Run("delete after the prices are gone", func(t *testing.T) {
		asset := p.registerAsset(t, assetForm(FieldName, "Formerly Priced", FieldCode, "FP01"))
		price := p.insertPrice(t, asset, "2026-01-15")
		if _, err := p.db.ExecContext(t.Context(), `DELETE FROM prices WHERE id = $1`, price); err != nil {
			t.Fatal(err)
		}

		p.checkConfirmation(t, assetPath(asset)+"/delete", "/assets", "資産の定義の一覧に戻る", "<h1>資産の定義を削除する</h1>")
		checkAssetSaved(t, p.act(t, assetPath(asset)+"/delete"))
		if _, err := store.GetAsset(t.Context(), asset); err != ErrNotFound {
			t.Errorf("get the deleted asset definition: error = %v, want %v", err, ErrNotFound)
		}
	})
}
