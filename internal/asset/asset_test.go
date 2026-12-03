package asset

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
)

// postAsset posts form to POST /assets.
func (p *accountPages) postAsset(t *testing.T, form url.Values) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/assets", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	p.mux.ServeHTTP(rec, req)
	return rec
}

// assetRows returns every asset definition in the order of id.
func (p *accountPages) assetRows(t *testing.T) []AssetDefinition {
	t.Helper()
	defs, err := NewStore(p.db).ListAssets(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return defs
}

// assetForm returns a right form for a manual entry, changed by the pairs of
// field name and value in changes.
func assetForm(changes ...string) url.Values {
	form := url.Values{
		FieldName: {"Example Fund"}, FieldCode: {"EX01"}, FieldKind: {string(KindMixed)},
		FieldPriceMethod: {string(PriceManual)}, FieldCurrency: {string(CurrencyJPY)},
	}
	for i := 0; i < len(changes); i += 2 {
		form.Set(changes[i], changes[i+1])
	}
	return form
}

func checkAssetSaved(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/assets" {
		t.Fatalf("status = %d, Location = %q, want %d to /assets:\n%s",
			rec.Code, rec.Header().Get("Location"), http.StatusSeeOther, rec.Body)
	}
}

// checkAssetRefused checks a 422 page that shows each of wants.
func checkAssetRefused(t *testing.T, rec *httptest.ResponseRecorder, wants ...string) {
	t.Helper()
	if rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusUnprocessableEntity)
	}
	for _, want := range wants {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("body = %q, want %q in it", rec.Body, want)
		}
	}
}

const (
	emptyAssetName  = "表示用の名前を入力してください。"
	emptyCode       = "コードを入力してください。"
	takenCode       = "このコードは、ほかの資産の定義が使っています。"
	wrongKind       = "資産の種類は一覧から選んでください。"
	fixedNotCash    = "固定は資産の種類が現金の資産にだけ使えます。ほかの価格の取得方法を選んでください。"
	cashNotFixed    = "現金の価格の取得方法は固定にしてください。"
	cashCode        = "現金のコードは価格の通貨（JPY）と同じにしてください。"
	wrongPriceMeth  = "価格の取得方法は暗号資産取引所、価格の情報源、固定、手動入力から選んでください。"
	wrongCurrency   = "価格の通貨は日本円（JPY）か米ドル（USD）から選んでください。"
	wrongSource     = "価格の情報源はYahoo Financeか投信情報APIから選んでください。"
	wrongCodeLetter = "コードに使えない文字があります。"
)

func TestAssetPages(t *testing.T) {
	p := newAccountPages(t)

	t.Run("each method", func(t *testing.T) {
		before := p.assetRows(t)
		// Each form also sends the items of another method, which are not saved.
		checkAssetSaved(t, p.postAsset(t, assetForm(FieldName, "Sample Coin", FieldCode, "SMPC", FieldKind, string(KindCrypto),
			FieldPriceMethod, string(PriceExchange), FieldCurrency, string(CurrencyUSD), FieldSource, string(SourceYahooFinance))))
		checkAssetSaved(t, p.postAsset(t, assetForm(FieldName, "Sample Stock", FieldCode, "SMPS", FieldKind, string(KindStock),
			FieldPriceMethod, string(PriceSource), FieldCurrency, string(CurrencyUSD), FieldSource, string(SourceYahooFinance))))
		checkAssetSaved(t, p.postAsset(t, assetForm(FieldName, "Sample Fund", FieldCode, "SMPF", FieldKind, string(KindOther),
			FieldPriceMethod, string(PriceManual), FieldCurrency, string(CurrencyJPY), FieldSource, string(SourceMUFGFundAPI))))
		checkAssetSaved(t, p.postAsset(t, assetForm(FieldName, "Sample Cash", FieldCode, "jpy", FieldKind, string(KindCash),
			FieldPriceMethod, string(PriceFixed), FieldCurrency, string(CurrencyJPY), FieldSource, string(SourceYahooFinance))))

		got := p.assetRows(t)[len(before):]
		want := []AssetDefinition{
			{Name: "Sample Coin", Code: "SMPC", Kind: KindCrypto, PriceMethod: PriceExchange},
			{Name: "Sample Stock", Code: "SMPS", Kind: KindStock, PriceMethod: PriceSource, Currency: CurrencyUSD, Source: SourceYahooFinance},
			{Name: "Sample Fund", Code: "SMPF", Kind: KindOther, PriceMethod: PriceManual, Currency: CurrencyJPY},
			{Name: "Sample Cash", Code: "JPY", Kind: KindCash, PriceMethod: PriceFixed, Currency: CurrencyJPY},
		}
		for i := range got {
			got[i].ID = 0
		}
		if !slices.Equal(got, want) {
			t.Errorf("rows = %v, want %v", got, want)
		}

		list := p.get(t, "/assets")
		if list.Code != http.StatusOK {
			t.Fatalf("GET /assets = %d, want %d", list.Code, http.StatusOK)
		}
		for _, want := range []string{"Sample Coin", "暗号資産取引所", "Sample Stock", "Yahoo Finance", "USD", "Sample Fund", "手動入力", "日本円（JPY）", "米ドル（USD）", "Sample Cash", "現金", "固定"} {
			if !strings.Contains(list.Body.String(), want) {
				t.Errorf("list = %q, want %q in it", list.Body, want)
			}
		}
	})

	t.Run("code and name are normalized", func(t *testing.T) {
		checkAssetSaved(t, p.postAsset(t, assetForm(FieldName, " 　Sample Token\t", FieldCode, " btc ")))
		rows := p.assetRows(t)
		if got := rows[len(rows)-1]; got.Code != "BTC" || got.Name != "Sample Token" {
			t.Errorf("row = %+v, want the code BTC and the name Sample Token", got)
		}
		checkAssetRefused(t, p.postAsset(t, assetForm(FieldCode, "Btc")), takenCode, `value="Btc"`)
		if got := p.assetRows(t); len(got) != len(rows) {
			t.Errorf("rows = %v, want %v", got, rows)
		}
	})

	t.Run("wrong fields", func(t *testing.T) {
		before := p.assetRows(t)
		tests := []struct {
			name    string
			form    url.Values
			message string
		}{
			{"empty name", assetForm(FieldName, ""), emptyAssetName},
			{"only spaces", assetForm(FieldName, " \t　 "), emptyAssetName},
			{"empty code", assetForm(FieldCode, ""), emptyCode},
			{"code of only spaces", assetForm(FieldCode, "　 "), emptyCode},
			{"no kind", assetForm(FieldKind, ""), wrongKind},
			{"another kind", assetForm(FieldKind, "commodity"), wrongKind},
			{"no method", assetForm(FieldPriceMethod, ""), wrongPriceMeth},
			{"fixed with mixed", assetForm(FieldPriceMethod, string(PriceFixed)), fixedNotCash},
			{"estimate", assetForm(FieldPriceMethod, "estimate"), wrongPriceMeth},
			{"manual without currency", assetForm(FieldCurrency, ""), wrongCurrency},
			{"manual with EUR", assetForm(FieldCurrency, "EUR"), wrongCurrency},
			{"source without currency", assetForm(FieldPriceMethod, string(PriceSource), FieldSource, string(SourceMUFGFundAPI), FieldCurrency, ""), wrongCurrency},
			{"source with EUR", assetForm(FieldPriceMethod, string(PriceSource), FieldSource, string(SourceMUFGFundAPI), FieldCurrency, "EUR"), wrongCurrency},
			{"source without source", assetForm(FieldPriceMethod, string(PriceSource)), wrongSource},
			{"another source", assetForm(FieldPriceMethod, string(PriceSource), FieldSource, "google_finance"), wrongSource},
			{"cash with exchange", assetForm(FieldKind, string(KindCash), FieldCode, "JPY", FieldPriceMethod, string(PriceExchange)), cashNotFixed},
			{"cash with source", assetForm(FieldKind, string(KindCash), FieldCode, "JPY", FieldPriceMethod, string(PriceSource), FieldSource, string(SourceYahooFinance)), cashNotFixed},
			{"cash with manual", assetForm(FieldKind, string(KindCash), FieldCode, "JPY"), cashNotFixed},
			{"cash with no method", assetForm(FieldKind, string(KindCash), FieldCode, "JPY", FieldPriceMethod, ""), wrongPriceMeth},
			{"cash with USD and JPY", assetForm(FieldKind, string(KindCash), FieldCode, "USD", FieldPriceMethod, string(PriceFixed)), cashCode},
			{"fixed without currency", assetForm(FieldKind, string(KindCash), FieldCode, "JPY", FieldPriceMethod, string(PriceFixed), FieldCurrency, ""), wrongCurrency},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				checkAssetRefused(t, p.postAsset(t, tt.form), tt.message)
			})
		}
		if got := p.assetRows(t); !slices.Equal(got, before) {
			t.Errorf("rows = %v, want %v", got, before)
		}
	})

	t.Run("each rule of cash names its field", func(t *testing.T) {
		before := p.assetRows(t)
		checkAssetRefused(t, p.postAsset(t, assetForm(FieldPriceMethod, string(PriceFixed))),
			`id="price_method-error"`, `value="fixed" checked`, `value="mixed" checked`)
		checkAssetRefused(t, p.postAsset(t, assetForm(FieldKind, string(KindCash), FieldCode, "JPY")),
			`id="price_method-error"`, `value="manual" checked`, `value="cash" checked`)
		checkAssetRefused(t, p.postAsset(t, assetForm(FieldKind, string(KindCash), FieldCode, "USD", FieldPriceMethod, string(PriceFixed))),
			`id="code-error"`, `name="code" type="text" value="USD"`, `value="JPY" checked`)
		if got := p.assetRows(t); !slices.Equal(got, before) {
			t.Errorf("rows = %v, want %v", got, before)
		}
	})

	t.Run("wrong input keeps the values", func(t *testing.T) {
		before := p.assetRows(t)
		form := url.Values{
			FieldName: {"Kept Name"}, FieldCode: {""}, FieldKind: {string(KindBond)},
			FieldPriceMethod: {string(PriceSource)}, FieldCurrency: {"EUR"}, FieldSource: {string(SourceMUFGFundAPI)},
		}
		checkAssetRefused(t, p.postAsset(t, form), emptyCode, wrongCurrency,
			`value="Kept Name"`, `id="code-error"`, `id="price_currency-error"`,
			`value="bond" checked`, `value="source" checked`, `value="mufg_fund_api" checked`)
		if got := p.assetRows(t); !slices.Equal(got, before) {
			t.Errorf("rows = %v, want %v", got, before)
		}
	})

	t.Run("codes that PostgreSQL refuses", func(t *testing.T) {
		before := p.assetRows(t)
		for _, code := range []string{"A\x00B", "A\xffB", strings.Repeat("A", MaxCodeLength+1)} {
			if rec := p.postAsset(t, assetForm(FieldCode, code)); rec.Code != http.StatusUnprocessableEntity {
				t.Errorf("code %q: status = %d, want %d", code, rec.Code, http.StatusUnprocessableEntity)
			}
		}
		// upper() of PostgreSQL may change a letter that is not English.
		if rec := p.postAsset(t, assetForm(FieldCode, "é1")); rec.Code != http.StatusSeeOther {
			checkAssetRefused(t, rec, wrongCodeLetter)
		}
		rows := p.assetRows(t)
		if len(rows) > len(before)+1 || !slices.Equal(rows[:len(before)], before) {
			t.Errorf("rows = %v, want %v and at most the code é1", rows, before)
		}
	})
}

func TestAssetPages_NewFormIsEmpty(t *testing.T) {
	rec := httptest.NewRecorder()
	mux := http.NewServeMux()
	NewHandler(nil).Routes(mux)
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/assets/new", nil))
	body := rec.Body.String()
	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	for _, want := range []string{
		"資産の定義を登録する", `action="/assets"`, "表示用の名前", "コード",
		"株式", "債券", "複合", "暗号資産", "現金", "そのほか",
		"暗号資産取引所", "価格の情報源", `value="fixed"`, "固定", "手動入力", "日本円（JPY）", "米ドル（USD）", "Yahoo Finance", "投信情報API",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("body = %q, want %q in it", body, want)
		}
	}
	if strings.Contains(body, "checked") || strings.Contains(body, `value="estimate"`) {
		t.Errorf("body = %q, want no chosen value and only the four methods", body)
	}
}
