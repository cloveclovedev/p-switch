package asset

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/shopspring/decimal"
)

// checkNewRecords checks that the records of the account are before and the
// new records in want, in the order of the asset and the date.
func (p *accountPages) checkNewRecords(t *testing.T, account int64, before []savedRecord, want ...savedRecord) {
	t.Helper()
	got := p.records(t, account)
	if len(got) != len(before)+len(want) {
		t.Fatalf("records = %+v, want %d records more than %+v", got, len(want), before)
	}
	var added []savedRecord
	for _, r := range got {
		old := false
		for _, b := range before {
			if r.equal(b) {
				old = true
				break
			}
		}
		if !old {
			added = append(added, r)
		}
	}
	if len(added) != len(want) {
		t.Fatalf("new records = %+v, want %+v", added, want)
	}
	for i, r := range added {
		w := want[i]
		if r.Asset != w.Asset || r.HeldOn != w.HeldOn || !r.Quantity.Equal(w.Quantity) || r.Method != "manual" {
			t.Errorf("new record %d = %+v, want %+v", i, r, w)
		}
	}
}

// checkNoNewRecords checks that the records of the account are before.
func (p *accountPages) checkNoNewRecords(t *testing.T, account int64, before []savedRecord) {
	t.Helper()
	got := p.records(t, account)
	if len(got) != len(before) {
		t.Fatalf("records = %+v, want %+v", got, before)
	}
	for i := range got {
		if !got[i].equal(before[i]) {
			t.Errorf("record %d = %+v, want %+v", i, got[i], before[i])
		}
	}
}

func newRecord(asset int64, heldOn, quantity string) savedRecord {
	return savedRecord{Asset: asset, HeldOn: heldOn, Quantity: decimal.RequireFromString(quantity)}
}

func TestHoldingsSave_OneChangedQuantity(t *testing.T) {
	p := newAccountPages(t)
	account := p.register(t, "Example Bank", UpdateManual)
	fund := p.registerAsset(t, assetForm(FieldName, "Fund A", FieldCode, "FA01"))
	coin := p.registerAsset(t, assetForm(FieldName, "Coin B", FieldCode, "CB01"))
	bond := p.registerAsset(t, assetForm(FieldName, "Bond C", FieldCode, "BC01"))
	p.insertHolding(t, account, fund, "2020-01-10", "1")
	p.insertHolding(t, account, coin, "2020-01-10", "2")
	p.insertHolding(t, account, bond, "2020-01-10", "3")

	body := p.get(t, holdingsPath(account)+"?date=2020-02-01").Body.String()
	for _, want := range []string{
		`id="` + QuantityField(fund) + `" name="` + QuantityField(fund) + `" type="text" inputmode="decimal" value="1" aria-label="Fund Aの保有数量"`,
		`name="` + QuantityField(coin) + `" type="text" inputmode="decimal" value="2"`,
		`name="` + QuantityField(bond) + `" type="text" inputmode="decimal" value="3"`,
		`<input type="hidden" name="` + ShownField(fund) + `" value="1">`,
		`<input type="hidden" name="` + ShownField(bond) + `" value="3">`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("GET holdings = %q, want %q in it", body, want)
		}
	}

	before := p.records(t, account)
	rec := p.save(t, account, "2020-02-01", map[int64]string{fund: "1", coin: "5", bond: "3.0"}, "", "")
	checkEntered(t, rec, account, "2020-02-01")
	p.checkNewRecords(t, account, before, newRecord(coin, "2020-02-01", "5"))
	p.checkHoldings(t, holdingsPath(account)+"?date=2020-02-01", map[string]string{"Fund A": "1", "Coin B": "5", "Bond C": "3"})
}

func TestHoldingsSave_ChangedQuantityAndAddedAsset(t *testing.T) {
	p := newAccountPages(t)
	account := p.register(t, "Example Bank", UpdateManual)
	fund := p.registerAsset(t, assetForm(FieldName, "Fund A", FieldCode, "FA01"))
	coin := p.registerAsset(t, assetForm(FieldName, "Coin B", FieldCode, "CB01"))
	p.insertHolding(t, account, fund, "2020-01-10", "1")

	before := p.records(t, account)
	rec := p.save(t, account, "2020-02-01", map[int64]string{fund: "4"}, idText(coin), "0.5")
	checkEntered(t, rec, account, "2020-02-01")
	p.checkNewRecords(t, account, before, newRecord(fund, "2020-02-01", "4"), newRecord(coin, "2020-02-01", "0.5"))
	p.checkHoldings(t, holdingsPath(account)+"?date=2020-02-01", map[string]string{"Fund A": "4", "Coin B": "0.5"})
}

func TestHoldingsSave_Zero(t *testing.T) {
	p := newAccountPages(t)
	account := p.register(t, "Example Bank", UpdateManual)
	fund := p.registerAsset(t, assetForm(FieldName, "Fund A", FieldCode, "FA01"))
	p.insertHolding(t, account, fund, "2020-01-10", "1")

	before := p.records(t, account)
	checkEntered(t, p.save(t, account, "2020-02-01", map[int64]string{fund: "0"}, "", ""), account, "2020-02-01")
	p.checkNewRecords(t, account, before, newRecord(fund, "2020-02-01", "0"))
	p.checkHoldings(t, holdingsPath(account)+"?date=2020-02-01", map[string]string{"Fund A": "0"})
}

func TestHoldingsSave_WrongQuantity(t *testing.T) {
	p := newAccountPages(t)
	account := p.register(t, "Example Bank", UpdateManual)
	fund := p.registerAsset(t, assetForm(FieldName, "Fund A", FieldCode, "FA01"))
	coin := p.registerAsset(t, assetForm(FieldName, "Coin B", FieldCode, "CB01"))
	p.insertHolding(t, account, fund, "2020-01-10", "1")
	p.insertHolding(t, account, coin, "2020-01-10", "2")
	before := p.records(t, account)

	for _, tc := range []struct{ quantity, message string }{
		{"ten", "数量は半角の数字と小数点で入力してください。"},
		{"-1", "数量は0以上の数にしてください。"},
		{"", "数量を入力してください。"},
	} {
		t.Run(tc.quantity, func(t *testing.T) {
			rec := p.save(t, account, "2020-02-01", map[int64]string{fund: "7", coin: tc.quantity}, "", "")
			field := QuantityField(coin)
			checkAssetRefused(t, rec, tc.message, "入力に誤りがあります。保存していません。",
				`id="`+field+`-error"`, `name="`+field+`" type="text" inputmode="decimal" value="`+tc.quantity+`" aria-label="Coin Bの保有数量" aria-invalid="true" aria-describedby="`+field+`-error"`,
				`name="`+QuantityField(fund)+`" type="text" inputmode="decimal" value="7" aria-label="Fund Aの保有数量">`)
			if strings.Contains(rec.Body.String(), `id="`+QuantityField(fund)+`-error"`) {
				t.Errorf("body = %q, want no error of the quantity of Fund A", rec.Body)
			}
			p.checkNoNewRecords(t, account, before)
		})
	}
}

func TestHoldingsSave_FutureDate(t *testing.T) {
	p := newAccountPages(t)
	account := p.register(t, "Example Bank", UpdateManual)
	fund := p.registerAsset(t, assetForm(FieldName, "Fund A", FieldCode, "FA01"))
	p.insertHolding(t, account, fund, "2020-01-10", "1")
	before := p.records(t, account)

	future := time.Now().AddDate(0, 0, 2).Format(time.DateOnly)
	rec := p.save(t, account, future, map[int64]string{fund: "2"}, "", "")
	checkAssetRefused(t, rec, futureDate, `id="date-error"`)
	p.checkNoNewRecords(t, account, before)
}

func TestHoldingsSave_OneTransaction(t *testing.T) {
	p := newAccountPages(t)
	account := p.register(t, "Example Bank", UpdateManual)
	fund := p.registerAsset(t, assetForm(FieldName, "Fund A", FieldCode, "FA01"))
	coin := p.registerAsset(t, assetForm(FieldName, "Coin B", FieldCode, "CB01"))
	p.insertHolding(t, account, fund, "2020-01-10", "1.5")
	// The save writes the record of the coin second, and the automatic
	// record refuses it.
	_, err := p.db.ExecContext(t.Context(),
		`INSERT INTO holding_records (account_id, asset_definition_id, held_on, quantity, record_method, recorded_at)
		VALUES ($1, $2, '2020-02-01', 2, 'automatic', '2020-01-01T00:00:00Z')`, account, coin)
	if err != nil {
		t.Fatal(err)
	}
	before := p.records(t, account)

	rec := p.save(t, account, "2020-02-01", map[int64]string{fund: "3", coin: "4"}, "", "")
	checkAssetRefused(t, rec, "自動取得かインポートの保有記録があります。", `id="`+QuantityField(coin)+`-error"`)
	p.checkNoNewRecords(t, account, before)

	t.Run("no change", func(t *testing.T) {
		rec := p.save(t, account, "2020-02-01", map[int64]string{fund: "1.50", coin: "2"}, "", "")
		checkEntered(t, rec, account, "2020-02-01")
		p.checkNoNewRecords(t, account, before)
	})
}

func TestHoldingsSave_AddedAsset(t *testing.T) {
	p := newAccountPages(t)
	account := p.register(t, "Example Bank", UpdateManual)
	fund := p.registerAsset(t, assetForm(FieldName, "Fund A", FieldCode, "FA01"))
	coin := p.registerAsset(t, assetForm(FieldName, "Coin B", FieldCode, "CB01"))
	p.insertHolding(t, account, fund, "2020-01-10", "1")
	before := p.records(t, account)

	t.Run("listed asset", func(t *testing.T) {
		rec := p.save(t, account, "2020-02-01", map[int64]string{fund: "2"}, idText(fund), "3")
		checkAssetRefused(t, rec, "この資産は上の表にあります。表の数量を変えてください。", `id="asset-error"`,
			`<option value="`+idText(fund)+`" selected>`, `value="2"`, `value="3"`)
		p.checkNoNewRecords(t, account, before)
	})

	t.Run("no quantity", func(t *testing.T) {
		rec := p.save(t, account, "2020-02-01", map[int64]string{fund: "2"}, idText(coin), "")
		checkAssetRefused(t, rec, `id="quantity-error"`, `<option value="`+idText(coin)+`" selected>`)
		p.checkNoNewRecords(t, account, before)
	})

	t.Run("asset that the page did not list", func(t *testing.T) {
		rec := p.saveShown(t, account, "2020-02-01", nil, nil, idText(fund), "3")
		checkAssetRefused(t, rec, "この資産は上の表にあります。表の数量を変えてください。", `id="asset-error"`)
		p.checkNoNewRecords(t, account, before)
	})

	t.Run("wrong shown quantity", func(t *testing.T) {
		rec := p.saveShown(t, account, "2020-02-01", map[int64]string{fund: "x"}, map[int64]string{fund: "2"}, "", "")
		checkAssetRefused(t, rec, "画面を開き直してから", `id="`+QuantityField(fund)+`-error"`)
		p.checkNoNewRecords(t, account, before)
	})

	t.Run("empty fields", func(t *testing.T) {
		rec := p.save(t, account, "2020-02-01", map[int64]string{fund: "1"}, " ", " ")
		checkEntered(t, rec, account, "2020-02-01")
		p.checkNoNewRecords(t, account, before)
	})

	if rec := p.save(t, 999999, "2020-02-01", map[int64]string{fund: "2"}, "", ""); rec.Code != http.StatusNotFound {
		t.Errorf("POST holdings of an unknown account = %d, want %d", rec.Code, http.StatusNotFound)
	}
}

func TestHoldingsSave_UnreadableBody(t *testing.T) {
	p := newAccountPages(t)
	account := p.register(t, "Example Bank", UpdateManual)
	auto := p.register(t, "Auto Exchange", UpdateAutomatic)
	old := p.register(t, "Old Bank", UpdateManual)
	fund := p.registerAsset(t, assetForm(FieldName, "Fund A", FieldCode, "FA01"))
	p.insertHolding(t, account, fund, "2020-01-10", "1")
	p.insertHolding(t, old, fund, "2020-01-10", "1")
	checkSaved(t, p.act(t, "/accounts/"+idText(old)+"/not-in-use"))
	p.insertHolding(t, auto, fund, "2020-01-10", "1")
	before := p.records(t, account)
	beforeAuto := p.records(t, auto)
	beforeOld := p.records(t, old)

	post := func(id int64) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, holdingsPath(id), strings.NewReader(FieldQuantity+"=%zz"))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		rec := httptest.NewRecorder()
		p.mux.ServeHTTP(rec, req)
		return rec
	}
	// The account comes before the body.
	for _, notManual := range []int64{999999, auto, old} {
		if rec := post(notManual); rec.Code != http.StatusNotFound {
			t.Errorf("POST an unreadable body to the account %d = %d, want %d", notManual, rec.Code, http.StatusNotFound)
		}
	}
	if rec := post(account); rec.Code != http.StatusBadRequest {
		t.Errorf("POST an unreadable body = %d, want %d", rec.Code, http.StatusBadRequest)
	}
	p.checkNoNewRecords(t, account, before)
	p.checkNoNewRecords(t, auto, beforeAuto)
	p.checkNoNewRecords(t, old, beforeOld)
}

func TestHoldingsSave_SaveBetweenPageAndPost(t *testing.T) {
	p := newAccountPages(t)
	account := p.register(t, "Example Bank", UpdateManual)
	fund := p.registerAsset(t, assetForm(FieldName, "Fund A", FieldCode, "FA01"))
	coin := p.registerAsset(t, assetForm(FieldName, "Coin B", FieldCode, "CB01"))
	bond := p.registerAsset(t, assetForm(FieldName, "Bond C", FieldCode, "BC01"))
	p.insertHolding(t, account, fund, "2020-01-10", "3")
	p.insertHolding(t, account, coin, "2020-01-10", "2")
	// The page showed these quantities.
	shown := map[int64]string{fund: "3", coin: "2"}

	// Another tab saves the fund, and the bond appears after the page.
	checkEntered(t, p.save(t, account, "2020-02-01", map[int64]string{fund: "5", coin: "2"}, "", ""), account, "2020-02-01")
	p.insertHolding(t, account, bond, "2020-01-15", "1")
	before := p.records(t, account)

	t.Run("refused save keeps the shown quantities", func(t *testing.T) {
		rec := p.saveShown(t, account, "2020-02-01", shown, map[int64]string{fund: "3", coin: "x"}, "", "")
		checkAssetRefused(t, rec, `id="`+QuantityField(coin)+`-error"`,
			`name="`+ShownField(fund)+`" value="3">`, `name="`+ShownField(coin)+`" value="2">`, `name="`+ShownField(bond)+`" value="1">`)
		p.checkNoNewRecords(t, account, before)
	})

	rec := p.saveShown(t, account, "2020-02-01", shown, map[int64]string{fund: "3", coin: "4"}, "", "")
	checkEntered(t, rec, account, "2020-02-01")
	p.checkNewRecords(t, account, before, newRecord(coin, "2020-02-01", "4"))
	p.checkHoldings(t, holdingsPath(account)+"?date=2020-02-01", map[string]string{"Fund A": "5", "Coin B": "4", "Bond C": "1"})
}
