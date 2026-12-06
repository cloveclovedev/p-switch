package asset

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// postAsset posts form to POST /assets.
func (p *accountPages) postAsset(t *testing.T, form url.Values) *httptest.ResponseRecorder {
	t.Helper()
	return p.postAssetTo(t, "/assets", form)
}

// postAssetTo posts form to path.
func (p *accountPages) postAssetTo(t *testing.T, path string, form url.Values) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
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

// registerAsset saves an asset definition through the page and returns its
// id.
func (p *accountPages) registerAsset(t *testing.T, form url.Values) int64 {
	t.Helper()
	checkAssetSaved(t, p.postAsset(t, form))
	rows := p.assetRows(t)
	return rows[len(rows)-1].ID
}

// assetRow returns the asset definition with id from the store.
func (p *accountPages) assetRow(t *testing.T, id int64) AssetDefinition {
	t.Helper()
	d, err := NewStore(p.db).GetAsset(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// assetListRow returns the row of the list that shows name, or "" when the
// list shows no such row.
func (p *accountPages) assetListRow(t *testing.T, name string) string {
	t.Helper()
	rec := p.get(t, "/assets")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /assets = %d, want %d", rec.Code, http.StatusOK)
	}
	for _, row := range strings.Split(rec.Body.String(), "<tr")[1:] {
		if strings.Contains(row, ">"+name+"<") {
			return row
		}
	}
	return ""
}

func assetPath(id int64) string { return "/assets/" + strconv.FormatInt(id, 10) }

// assetForm returns a right form for a manual entry, changed by the pairs of
// field name and value in changes.
func assetForm(changes ...string) url.Values {
	form := url.Values{
		FieldName: {"Example Fund"}, FieldCode: {"EX01"}, FieldKind: {string(KindMixed)},
		FieldPriceMethod: {string(PriceManual)}, FieldCurrency: {string(CurrencyJPY)}, FieldUnitSize: {"1"},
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
	emptyAssetName   = "表示用の名前を入力してください。"
	emptyCode        = "コードを入力してください。"
	takenCode        = "このコードは、ほかの資産の定義が使っています。"
	wrongKind        = "資産の種類は一覧から選んでください。"
	fixedNotCash     = "固定は資産の種類が現金の資産にだけ使えます。ほかの価格の取得方法を選んでください。"
	cashNotFixed     = "現金の価格の取得方法は固定にしてください。"
	cashCode         = "現金のコードは価格の通貨（JPY）と同じにしてください。"
	wrongPriceMeth   = "価格の取得方法は暗号資産取引所、価格の情報源、推定、固定、手動入力から選んでください。"
	wrongCurrency    = "価格の通貨は日本円（JPY）か米ドル（USD）から選んでください。"
	wrongSource      = "価格の情報源はYahoo Financeか投信情報APIから選んでください。"
	wrongCodeLetter  = "コードに使えない文字があります。"
	emptyUnitSize    = "価格の単位数を入力してください。"
	unitSizeDigits   = "価格の単位数は半角の数字だけで入力してください。"
	unitSizeBelowOne = "価格の単位数は1以上にしてください。"
	unitSizeTooLong  = "価格の単位数は9桁以内にしてください。"
	unitSizeOfFixed  = "価格の取得方法が固定のときは、価格の単位数を1にしてください。"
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
			{Name: "Sample Coin", Code: "SMPC", Kind: KindCrypto, PriceMethod: PriceExchange, PriceUnitSize: 1},
			{Name: "Sample Stock", Code: "SMPS", Kind: KindStock, PriceMethod: PriceSource, Currency: CurrencyUSD, Source: SourceYahooFinance, PriceUnitSize: 1},
			{Name: "Sample Fund", Code: "SMPF", Kind: KindOther, PriceMethod: PriceManual, Currency: CurrencyJPY, PriceUnitSize: 1},
			{Name: "Sample Cash", Code: "JPY", Kind: KindCash, PriceMethod: PriceFixed, Currency: CurrencyJPY, PriceUnitSize: 1},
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
			{"another method", assetForm(FieldPriceMethod, "quote"), wrongPriceMeth},
			{"estimate without base", assetForm(FieldPriceMethod, string(PriceEstimate), FieldCoefficient, "1"), wrongBase},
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

func TestAssetPages_EditAndDelete(t *testing.T) {
	p := newAccountPages(t)

	t.Run("edit every item", func(t *testing.T) {
		id := p.registerAsset(t, assetForm(FieldName, "Edit Fund", FieldCode, "ED01"))
		edit := p.get(t, assetPath(id)+"/edit")
		if edit.Code != http.StatusOK {
			t.Fatalf("GET edit = %d, want %d", edit.Code, http.StatusOK)
		}
		for _, want := range []string{"資産の定義を編集する", `action="` + assetPath(id) + `"`, `value="Edit Fund"`,
			`name="code" type="text" value="ED01"`, `value="mixed" checked`, `value="manual" checked`, `value="JPY" checked`} {
			if !strings.Contains(edit.Body.String(), want) {
				t.Errorf("edit page = %q, want %q in it", edit.Body, want)
			}
		}

		checkAssetSaved(t, p.postAssetTo(t, assetPath(id), assetForm(FieldName, " Edited Stock ", FieldCode, "ed02",
			FieldKind, string(KindStock), FieldPriceMethod, string(PriceSource),
			FieldCurrency, string(CurrencyUSD), FieldSource, string(SourceYahooFinance))))
		want := AssetDefinition{ID: id, Name: "Edited Stock", Code: "ED02", Kind: KindStock,
			PriceMethod: PriceSource, Currency: CurrencyUSD, Source: SourceYahooFinance, PriceUnitSize: 1}
		if got := p.assetRow(t, id); got != want {
			t.Errorf("row = %v, want %v", got, want)
		}

		// The items of the old method are not kept.
		checkAssetSaved(t, p.postAssetTo(t, assetPath(id), assetForm(FieldName, "Edited Coin", FieldCode, "ED03",
			FieldKind, string(KindCrypto), FieldPriceMethod, string(PriceExchange),
			FieldCurrency, string(CurrencyUSD), FieldSource, string(SourceYahooFinance))))
		want = AssetDefinition{ID: id, Name: "Edited Coin", Code: "ED03", Kind: KindCrypto, PriceMethod: PriceExchange, PriceUnitSize: 1}
		if got := p.assetRow(t, id); got != want {
			t.Errorf("row = %v, want %v", got, want)
		}
		if row := p.assetListRow(t, "Edited Coin"); !strings.Contains(row, `href="`+assetPath(id)+`/edit"`) {
			t.Errorf("row = %q, want the link to edit it", row)
		}
	})

	t.Run("code of another definition", func(t *testing.T) {
		p.registerAsset(t, assetForm(FieldName, "Taken Code", FieldCode, "TK01"))
		other := p.registerAsset(t, assetForm(FieldName, "Other Code", FieldCode, "TK02"))
		before := p.assetRows(t)

		checkAssetRefused(t, p.postAssetTo(t, assetPath(other), assetForm(FieldName, "Other Code", FieldCode, " tk01")),
			takenCode, `name="code" type="text" value=" tk01"`)
		if got := p.assetRows(t); !slices.Equal(got, before) {
			t.Errorf("rows = %v, want %v", got, before)
		}

		checkAssetSaved(t, p.postAssetTo(t, assetPath(other), assetForm(FieldName, "Own Code", FieldCode, "tk02")))
		want := AssetDefinition{ID: other, Name: "Own Code", Code: "TK02", Kind: KindMixed, PriceMethod: PriceManual, Currency: CurrencyJPY, PriceUnitSize: 1}
		if got := p.assetRow(t, other); got != want {
			t.Errorf("row = %v, want %v", got, want)
		}
	})

	t.Run("wrong input", func(t *testing.T) {
		id := p.registerAsset(t, assetForm(FieldName, "Unchanged Fund", FieldCode, "UN01"))
		before := p.assetRows(t)
		tests := []struct {
			name    string
			form    url.Values
			message string
		}{
			{"empty name", assetForm(FieldName, "", FieldCode, "UN01"), emptyAssetName},
			{"empty code", assetForm(FieldCode, " "), emptyCode},
			{"another kind", assetForm(FieldCode, "UN01", FieldKind, "commodity"), wrongKind},
			{"another method", assetForm(FieldCode, "UN01", FieldPriceMethod, "quote"), wrongPriceMeth},
			{"estimate without coefficient", assetForm(FieldCode, "UN01", FieldPriceMethod, string(PriceEstimate)), emptyCoefficient},
			{"fixed with mixed", assetForm(FieldCode, "UN01", FieldPriceMethod, string(PriceFixed)), fixedNotCash},
			{"cash with manual", assetForm(FieldCode, "JPY", FieldKind, string(KindCash)), cashNotFixed},
			{"cash with USD and JPY", assetForm(FieldKind, string(KindCash), FieldCode, "USD", FieldPriceMethod, string(PriceFixed)), cashCode},
			{"manual with EUR", assetForm(FieldCode, "UN01", FieldCurrency, "EUR"), wrongCurrency},
			{"another source", assetForm(FieldCode, "UN01", FieldPriceMethod, string(PriceSource), FieldSource, "google_finance"), wrongSource},
			{"NUL in code", assetForm(FieldCode, "A\x00B"), wrongCodeLetter},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				checkAssetRefused(t, p.postAssetTo(t, assetPath(id), tt.form), tt.message, `action="`+assetPath(id)+`"`)
			})
		}

		form := url.Values{
			FieldName: {"Kept Name"}, FieldCode: {""}, FieldKind: {string(KindBond)},
			FieldPriceMethod: {string(PriceSource)}, FieldCurrency: {"EUR"}, FieldSource: {string(SourceMUFGFundAPI)},
		}
		checkAssetRefused(t, p.postAssetTo(t, assetPath(id), form), emptyCode, wrongCurrency,
			"資産の定義を編集する", `value="Kept Name"`, `id="code-error"`, `id="price_currency-error"`,
			`value="bond" checked`, `value="source" checked`, `value="mufg_fund_api" checked`)
		if got := p.assetRows(t); !slices.Equal(got, before) {
			t.Errorf("rows = %v, want %v", got, before)
		}
	})

	t.Run("delete", func(t *testing.T) {
		kept := p.registerAsset(t, assetForm(FieldName, "Kept Asset", FieldCode, "DL01"))
		id := p.registerAsset(t, assetForm(FieldName, "Deleted Asset", FieldCode, "DL02"))
		p.checkDeleteLink(t, "/assets", p.assetListRow(t, "Deleted Asset"), assetPath(id)+"/delete")
		before := p.assetRows(t)

		p.checkConfirmation(t, assetPath(id)+"/delete", "/assets", "資産の定義の一覧に戻る", "資産の定義を削除する", ">Deleted Asset<", "<code>DL02</code>")
		if got := p.assetRows(t); !slices.Equal(got, before) {
			t.Errorf("rows after GET = %v, want %v", got, before)
		}

		checkAssetSaved(t, p.act(t, assetPath(id)+"/delete"))
		if row := p.assetListRow(t, "Deleted Asset"); row != "" {
			t.Errorf("row = %q, want no row", row)
		}
		if _, err := NewStore(p.db).GetAsset(t.Context(), id); err != ErrNotFound {
			t.Errorf("get the deleted asset definition: error = %v, want %v", err, ErrNotFound)
		}
		want := slices.DeleteFunc(slices.Clone(before), func(d AssetDefinition) bool { return d.ID == id })
		if got := p.assetRows(t); !slices.Equal(got, want) || !slices.ContainsFunc(got, func(d AssetDefinition) bool { return d.ID == kept }) {
			t.Errorf("rows = %v, want %v", got, want)
		}
		// The code of the deleted definition is free again.
		p.registerAsset(t, assetForm(FieldName, "Deleted Asset", FieldCode, "DL02"))
	})

	t.Run("unknown id", func(t *testing.T) {
		for _, path := range []string{"/assets/999999/edit", "/assets/abc/edit", "/assets/0/edit",
			"/assets/999999/delete", "/assets/abc/delete", "/assets/0/delete"} {
			if rec := p.get(t, path); rec.Code != http.StatusNotFound {
				t.Errorf("GET %s = %d, want %d", path, rec.Code, http.StatusNotFound)
			}
		}
		before := p.assetRows(t)
		for _, form := range []url.Values{assetForm(FieldCode, "UK01"), assetForm(FieldCode, "")} {
			if rec := p.postAssetTo(t, "/assets/999999", form); rec.Code != http.StatusNotFound {
				t.Errorf("POST with the code %q = %d, want %d", form.Get(FieldCode), rec.Code, http.StatusNotFound)
			}
		}
		for _, id := range []string{"999999", "abc", "0"} {
			path := "/assets/" + id + "/delete"
			if rec := p.act(t, path); rec.Code != http.StatusNotFound {
				t.Errorf("POST %s = %d, want %d", path, rec.Code, http.StatusNotFound)
			}
		}
		if got := p.assetRows(t); !slices.Equal(got, before) {
			t.Errorf("rows = %v, want %v", got, before)
		}
	})
}

func TestAssetPages_NewFormIsEmpty(t *testing.T) {
	p := newAccountPages(t)
	rec := p.get(t, "/assets/new")
	body := rec.Body.String()
	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	for _, want := range []string{
		"資産の定義を登録する", `action="/assets"`, "表示用の名前", "コード",
		"株式", "債券", "複合", "暗号資産", "現金", "そのほか",
		"暗号資産取引所", "価格の情報源", `value="estimate"`, "推定", `value="fixed"`, "固定", "手動入力", "日本円（JPY）", "米ドル（USD）", "Yahoo Finance", "投信情報API",
		`name="estimate_base"`, "推定に使う資産", `name="estimate_coefficient"`, "係数",
		"価格の単位数", `name="price_unit_size" type="text" inputmode="numeric" value="1"`, "日本の投資信託は10000です。",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("body = %q, want %q in it", body, want)
		}
	}
	if strings.Contains(body, "checked") || strings.Contains(body, "selected") {
		t.Errorf("body = %q, want no chosen value", body)
	}
}

func TestAssetPages_UnitSize(t *testing.T) {
	p := newAccountPages(t)
	unitSizeInput := func(v string) string {
		return `name="price_unit_size" type="text" inputmode="numeric" value="` + v + `"`
	}

	t.Run("register, show, and edit", func(t *testing.T) {
		id := p.registerAsset(t, assetForm(FieldName, "Unit Fund", FieldCode, "UF01", FieldPriceMethod, string(PriceSource),
			FieldSource, string(SourceMUFGFundAPI), FieldUnitSize, " 10000 "))
		if got := p.assetRow(t, id).PriceUnitSize; got != 10000 {
			t.Errorf("price unit size = %d, want 10000", got)
		}
		if row := p.assetListRow(t, "Unit Fund"); !strings.Contains(row, "価格の単位数 10000") {
			t.Errorf("row = %q, want the price unit size 10000", row)
		}
		if edit := p.get(t, assetPath(id)+"/edit"); !strings.Contains(edit.Body.String(), unitSizeInput("10000")) {
			t.Errorf("edit page = %q, want the price unit size 10000", edit.Body)
		}

		checkAssetSaved(t, p.postAssetTo(t, assetPath(id), assetForm(FieldName, "Unit Fund", FieldCode, "UF01", FieldUnitSize, "1")))
		if got := p.assetRow(t, id).PriceUnitSize; got != 1 {
			t.Errorf("price unit size = %d, want 1", got)
		}
		if row := p.assetListRow(t, "Unit Fund"); !strings.Contains(row, "価格の単位数 1<") {
			t.Errorf("row = %q, want the price unit size 1", row)
		}
	})

	t.Run("wrong values", func(t *testing.T) {
		id := p.registerAsset(t, assetForm(FieldName, "Kept Unit Fund", FieldCode, "UF02"))
		before := p.assetRows(t)
		tests := []struct {
			name, value, message string
		}{
			{"empty", "", emptyUnitSize},
			{"zero", "0", unitSizeBelowOne},
			{"negative", "-1", unitSizeDigits},
			{"decimal", "1.5", unitSizeDigits},
			{"letters", "abc", unitSizeDigits},
			{"exponent", "1e3", unitSizeDigits},
			{"full-width digits", "１００", unitSizeDigits},
			{"ten digits", "1000000000", unitSizeTooLong},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				for _, path := range []string{"/assets", assetPath(id)} {
					checkAssetRefused(t, p.postAssetTo(t, path, assetForm(FieldName, "Unit Fund", FieldCode, "UF03", FieldUnitSize, tt.value)),
						tt.message, `id="price_unit_size-error"`, unitSizeInput(tt.value), `value="Unit Fund"`)
				}
			})
		}
		t.Run("fixed", func(t *testing.T) {
			form := assetForm(FieldName, "Unit Cash", FieldCode, "JPY", FieldKind, string(KindCash),
				FieldPriceMethod, string(PriceFixed), FieldUnitSize, "10000")
			for _, path := range []string{"/assets", assetPath(id)} {
				checkAssetRefused(t, p.postAssetTo(t, path, form), unitSizeOfFixed, `id="price_unit_size-error"`, unitSizeInput("10000"))
			}
		})
		if got := p.assetRows(t); !slices.Equal(got, before) {
			t.Errorf("rows = %v, want %v", got, before)
		}
	})
}
