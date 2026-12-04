package asset

import (
	"net/http"
	"strings"
	"testing"
)

const (
	accountHasRecords = "この口座には保有記録があるので削除できません。"
	assetHasRecords   = "この資産の定義には保有記録があるので削除できません。"
)

// insertRecord saves a holding record of the account and the asset definition
// with SQL and returns its id.
func (p *accountPages) insertRecord(t *testing.T, account, asset int64, heldOn string) int64 {
	t.Helper()
	var id int64
	err := p.db.QueryRowContext(t.Context(),
		`INSERT INTO holding_records (account_id, asset_definition_id, held_on, quantity, record_method, recorded_at)
		VALUES ($1, $2, $3, 12.5, 'manual', now()) RETURNING id`, account, asset, heldOn).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// recordOwners returns the account and the asset definition of the holding
// record with id.
func (p *accountPages) recordOwners(t *testing.T, id int64) (account, asset int64) {
	t.Helper()
	err := p.db.QueryRowContext(t.Context(),
		`SELECT account_id, asset_definition_id FROM holding_records WHERE id = $1`, id).Scan(&account, &asset)
	if err != nil {
		t.Fatalf("read the holding record %d: %v", id, err)
	}
	return account, asset
}

// checkRefusedConfirmation checks the confirmation page at path of a row that
// cannot be deleted: it shows each of wants and holds no form.
func (p *accountPages) checkRefusedConfirmation(t *testing.T, path string, wants ...string) {
	t.Helper()
	rec := p.get(t, path)
	if rec.Code != http.StatusOK {
		t.Errorf("GET %s = %d, want %d", path, rec.Code, http.StatusOK)
	}
	body := rec.Body.String()
	for _, want := range wants {
		if !strings.Contains(body, want) {
			t.Errorf("confirmation = %q, want %q in it", body, want)
		}
	}
	if strings.Contains(body, "<form") {
		t.Errorf("confirmation = %q, want no form", body)
	}
}

// checkConflict posts to path and checks a 409 page that shows each of wants.
func (p *accountPages) checkConflict(t *testing.T, path string, wants ...string) {
	t.Helper()
	rec := p.act(t, path)
	if rec.Code != http.StatusConflict {
		t.Errorf("POST %s = %d, want %d", path, rec.Code, http.StatusConflict)
	}
	for _, want := range wants {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("body = %q, want %q in it", rec.Body, want)
		}
	}
}

func TestDeletePages_HoldingRecords(t *testing.T) {
	p := newAccountPages(t)
	account := p.register(t, "Recorded Account", UpdateManual)
	asset := p.registerAsset(t, assetForm(FieldName, "Recorded Asset", FieldCode, "RC01"))
	record := p.insertRecord(t, account, asset, "2026-01-15")
	store := NewStore(p.db)

	t.Run("account with a holding record", func(t *testing.T) {
		path := editPath(account) + "/delete"
		p.checkRefusedConfirmation(t, path, "<h1>口座を削除できません</h1>", accountHasRecords, ">Recorded Account<",
			`href="/accounts">口座の一覧に戻る</a>`)
		p.checkConflict(t, path, "<p>「Recorded Account」を削除できませんでした。</p>", "<p>"+accountHasRecords, `role="alert"`, ">Recorded Account<")
		if _, err := store.Get(t.Context(), account); err != nil {
			t.Errorf("get the account: %v, want the account to stay", err)
		}
		if a, _ := p.recordOwners(t, record); a != account {
			t.Errorf("account of the holding record = %d, want %d", a, account)
		}
	})

	t.Run("asset definition with a holding record", func(t *testing.T) {
		path := assetPath(asset) + "/delete"
		p.checkRefusedConfirmation(t, path, "<h1>資産の定義を削除できません</h1>", assetHasRecords, ">Recorded Asset<",
			"<code>RC01</code>", `href="/assets">資産の定義の一覧に戻る</a>`)
		p.checkConflict(t, path, "<p>「Recorded Asset（RC01）」を削除できませんでした。</p>", "<p>"+assetHasRecords, `role="alert"`, ">Recorded Asset<")
		if _, err := store.GetAsset(t.Context(), asset); err != nil {
			t.Errorf("get the asset definition: %v, want the asset definition to stay", err)
		}
		if _, d := p.recordOwners(t, record); d != asset {
			t.Errorf("asset definition of the holding record = %d, want %d", d, asset)
		}
	})

	t.Run("base of an estimate with a holding record", func(t *testing.T) {
		base := p.registerAsset(t, assetForm(FieldName, "Recorded Base", FieldCode, "RB01"))
		p.registerAsset(t, estimateForm(base, "3", FieldName, "Base Estimate", FieldCode, "RE01"))
		p.insertRecord(t, account, base, "2026-01-15")

		path := assetPath(base) + "/delete"
		// Each reason is its own paragraph, on the page and after the POST.
		p.checkRefusedConfirmation(t, path, "<p>"+baseNotDeleted, "<p>"+assetHasRecords, "Base Estimate（RE01）")
		p.checkConflict(t, path, "<p>「Recorded Base（RB01）」を削除できませんでした。</p>", "<p>"+baseNotDeleted, "<p>"+assetHasRecords, ">Recorded Base<")
		if _, err := store.GetAsset(t.Context(), base); err != nil {
			t.Errorf("get the base: %v, want the base to stay", err)
		}
	})

	t.Run("edit of an asset definition with a holding record", func(t *testing.T) {
		checkAssetSaved(t, p.postAssetTo(t, assetPath(asset), assetForm(FieldName, "Renamed Asset", FieldCode, "RC02")))
		if d := p.assetRow(t, asset); d.Name != "Renamed Asset" || d.Code != "RC02" {
			t.Errorf("row = %+v, want the new name and code", d)
		}
		if _, d := p.recordOwners(t, record); d != asset {
			t.Errorf("asset definition of the holding record = %d, want %d", d, asset)
		}
	})

	t.Run("delete after the holding records are gone", func(t *testing.T) {
		if _, err := p.db.ExecContext(t.Context(), `DELETE FROM holding_records WHERE account_id = $1`, account); err != nil {
			t.Fatal(err)
		}
		p.checkConfirmation(t, editPath(account)+"/delete", "/accounts", "口座の一覧に戻る", "<h1>口座を削除する</h1>")
		p.checkConfirmation(t, assetPath(asset)+"/delete", "/assets", "資産の定義の一覧に戻る", "<h1>資産の定義を削除する</h1>")
		checkSaved(t, p.act(t, editPath(account)+"/delete"))
		checkAssetSaved(t, p.act(t, assetPath(asset)+"/delete"))
		if _, err := store.Get(t.Context(), account); err != ErrNotFound {
			t.Errorf("get the deleted account: error = %v, want %v", err, ErrNotFound)
		}
		if _, err := store.GetAsset(t.Context(), asset); err != ErrNotFound {
			t.Errorf("get the deleted asset definition: error = %v, want %v", err, ErrNotFound)
		}
	})
}
