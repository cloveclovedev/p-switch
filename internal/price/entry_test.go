package price

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/shopspring/decimal"
)

const (
	wrongDate   = "日付は2026-01-31のような形で入力してください。"
	futureDate  = "日付には今日（"
	emptyDate   = "日付を入力してください。"
	emptyValue  = "値を入力してください。"
	wrongValue  = "値は半角の数字と小数点で入力してください。"
	notPositive = "値は0より大きい数にしてください。"
	longValue   = "値は100文字以内にしてください。"
)

// savedPrice is one row of prices.
type savedPrice struct {
	Asset      int64
	PricedOn   string
	Value      decimal.Decimal
	Currency   string
	Method     string
	Source     string
	Base       int64
	RecordedAt time.Time
}

// equal reports whether s and o hold the same values.
func (s savedPrice) equal(o savedPrice) bool {
	return s.Asset == o.Asset && s.PricedOn == o.PricedOn && s.Value.Equal(o.Value) && s.Currency == o.Currency &&
		s.Method == o.Method && s.Source == o.Source && s.Base == o.Base && s.RecordedAt.Equal(o.RecordedAt)
}

// prices returns every price of the asset in the order of the date.
func (p *pricePages) prices(t *testing.T, asset int64) []savedPrice {
	t.Helper()
	rows, err := p.db.QueryContext(t.Context(),
		`SELECT asset_definition_id, priced_on, value, currency, record_method, coalesce(source, ''),
		coalesce(estimate_base_id, 0), recorded_at
		FROM prices WHERE asset_definition_id = $1 ORDER BY priced_on`, asset)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var prices []savedPrice
	for rows.Next() {
		var (
			s        savedPrice
			pricedOn time.Time
		)
		if err := rows.Scan(&s.Asset, &pricedOn, &s.Value, &s.Currency, &s.Method, &s.Source, &s.Base, &s.RecordedAt); err != nil {
			t.Fatal(err)
		}
		s.PricedOn = pricedOn.Format(time.DateOnly)
		prices = append(prices, s)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return prices
}

// checkPrices checks every price of the asset, without the time of saving.
func (p *pricePages) checkPrices(t *testing.T, asset int64, want []savedPrice) {
	t.Helper()
	got := p.prices(t, asset)
	if len(got) != len(want) {
		t.Fatalf("prices = %v, want %v", got, want)
	}
	for i := range want {
		g := got[i]
		g.RecordedAt = want[i].RecordedAt
		if !g.equal(want[i]) {
			t.Errorf("price %d = %v, want %v", i, got[i], want[i])
		}
	}
}

// post answers POST path with form and returns the response.
func (p *pricePages) post(path string, form url.Values) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	p.mux.ServeHTTP(rec, req)
	return rec
}

// enter posts a price of the asset on date.
func (p *pricePages) enter(asset int64, date, value string) *httptest.ResponseRecorder {
	return p.post(pricesPath(asset), url.Values{FieldDate: {date}, FieldValue: {value}})
}

// checkEntered checks a 303 to the prices of the asset.
func checkEntered(t *testing.T, rec *httptest.ResponseRecorder, asset int64) {
	t.Helper()
	if want := pricesPath(asset); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != want {
		t.Fatalf("status = %d, Location = %q, want %d to %s:\n%s",
			rec.Code, rec.Header().Get("Location"), http.StatusSeeOther, want, rec.Body)
	}
}

// checkRefused checks a 422 with each message and each value in the body.
func checkRefused(t *testing.T, rec *httptest.ResponseRecorder, want ...string) {
	t.Helper()
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want %d:\n%s", rec.Code, http.StatusUnprocessableEntity, rec.Body)
	}
	body := rec.Body.String()
	for _, w := range append([]string{"入力に誤りがあります。保存していません。"}, want...) {
		if !strings.Contains(body, w) {
			t.Errorf("body = %q, want %q in it", body, w)
		}
	}
}

func dec(s string) decimal.Decimal {
	return decimal.RequireFromString(s)
}

func TestPriceEntry_SavesManualPrice(t *testing.T) {
	p := newPricePages(t)
	asset := p.insertAsset(t, "Example Fund", "EXF", PriceManual, 0)
	other := p.insertAsset(t, "Example Other Fund", "EXO", PriceManual, 0)

	before := time.Now()
	checkEntered(t, p.enter(asset, "2026-02-02", " 1234.56789012345678901234 "), asset)
	after := time.Now()

	got := p.prices(t, asset)
	if len(got) != 1 {
		t.Fatalf("prices = %v, want one", got)
	}
	want := savedPrice{Asset: asset, PricedOn: "2026-02-02", Value: dec("1234.56789012345678901234"),
		Currency: "JPY", Method: "manual", RecordedAt: got[0].RecordedAt}
	if !got[0].equal(want) || got[0].Value.String() != "1234.56789012345678901234" {
		t.Errorf("price = %v, want %v", got[0], want)
	}
	if got[0].RecordedAt.Before(before.Add(-time.Second)) || got[0].RecordedAt.After(after.Add(time.Second)) {
		t.Errorf("time of saving = %v, want between %v and %v", got[0].RecordedAt, before, after)
	}
	if n := len(p.prices(t, other)); n != 0 {
		t.Errorf("prices of the other asset = %d, want 0", n)
	}

	body := p.show(t, pricesPath(asset))
	checkRows(t, rows(body)[:1], [][]string{
		{"2026-02-02", "1234.56789012345678901234", "JPY", "手動入力", "", "", got[0].RecordedAtJapan(), "編集削除"},
	})
}

// RecordedAtJapan is the time of saving in Japan time, as the page shows it.
func (s savedPrice) RecordedAtJapan() string {
	return Price{RecordedAt: s.RecordedAt}.RecordedAtJapan()
}

func TestPriceEntry_CurrencyOfDefinition(t *testing.T) {
	p := newPricePages(t)
	base := p.insertAsset(t, "Example Index Fund", "EXIDX", PriceSource, 0)
	dollar := p.insertAsset(t, "Example Dollar Fund", "EXUSD", PriceManual, 0)
	p.exec(t, `UPDATE asset_definitions SET price_currency = 'USD' WHERE id = $1`, dollar)
	coin := p.insertAsset(t, "Example Coin", "EXC", PriceExchange, 0)
	estimate := p.insertAsset(t, "Example Estimated Fund", "EXEST", PriceEstimate, base)

	for _, tc := range []struct {
		asset    int64
		currency string
	}{{dollar, "USD"}, {coin, "JPY"}, {estimate, "JPY"}} {
		if body := p.show(t, pricesPath(tc.asset)); !strings.Contains(body, "値（"+tc.currency+"）") {
			t.Errorf("form of %d = %q, want the currency %s", tc.asset, body, tc.currency)
		}
		if rec := p.enter(tc.asset, "2026-02-02", "12.5"); tc.asset == estimate {
			p.checkEnteredEstimate(t, rec, tc.asset, "2026-02-02")
		} else {
			checkEntered(t, rec, tc.asset)
		}
		p.checkPrices(t, tc.asset, []savedPrice{
			{Asset: tc.asset, PricedOn: "2026-02-02", Value: dec("12.5"), Currency: tc.currency, Method: "manual"},
		})
	}
}

func TestPriceEntry_ReplacesPriceOnSameDate(t *testing.T) {
	p := newPricePages(t)
	base := p.insertAsset(t, "Example Index Fund", "EXIDX", PriceSource, 0)
	asset := p.insertAsset(t, "Example Estimated Fund", "EXEST", PriceEstimate, base)

	p.checkEnteredEstimate(t, p.enter(asset, "2026-02-02", "100"), asset, "2026-02-02")
	first := p.prices(t, asset)[0].RecordedAt
	p.checkEnteredEstimate(t, p.enter(asset, "2026-02-02", "200.5"), asset, "2026-02-02")
	got := p.prices(t, asset)
	p.checkPrices(t, asset, []savedPrice{
		{Asset: asset, PricedOn: "2026-02-02", Value: dec("200.5"), Currency: "JPY", Method: "manual"},
	})
	if got[0].RecordedAt.Before(first) {
		t.Errorf("time of saving = %v, want %v or later", got[0].RecordedAt, first)
	}

	// A manual save replaces every item of an automatic estimated price.
	p.exec(t, `INSERT INTO prices (asset_definition_id, priced_on, value, currency, record_method,
		estimate_base_id, estimate_coefficient, recorded_at)
		VALUES ($1, '2026-02-03', 50, 'JPY', 'automatic', $2, 0.5, '2026-02-03 01:00:00Z')`, asset, base)
	p.checkEnteredEstimate(t, p.enter(asset, "2026-02-03", "60"), asset, "2026-02-03")
	p.checkPrices(t, asset, []savedPrice{
		{Asset: asset, PricedOn: "2026-02-02", Value: dec("200.5"), Currency: "JPY", Method: "manual"},
		{Asset: asset, PricedOn: "2026-02-03", Value: dec("60"), Currency: "JPY", Method: "manual"},
	})
	if got := p.prices(t, asset)[1].RecordedAt; got.Equal(time.Date(2026, time.February, 3, 1, 0, 0, 0, time.UTC)) {
		t.Errorf("time of saving = %v, want the time of the manual save", got)
	}
}

func TestStoreSave_AutomaticKeepsManual(t *testing.T) {
	p := newPricePages(t)
	base := p.insertAsset(t, "Example Index Fund", "EXIDX", PriceSource, 0)
	asset := p.insertAsset(t, "Example Estimated Fund", "EXEST", PriceEstimate, base)
	store := NewStore(p.db)
	day := func(d int) time.Time { return time.Date(2026, time.February, d, 0, 0, 0, 0, time.UTC) }
	// save saves price and checks whether Save wrote it.
	save := func(price NewPrice, wantWritten bool) {
		t.Helper()
		written, err := store.Save(t.Context(), price)
		if err != nil {
			t.Fatal(err)
		}
		if written != wantWritten {
			t.Errorf("Save(%s %s %s) wrote = %v, want %v", price.Method, price.PricedOn.Format(time.DateOnly), price.Value, written, wantWritten)
		}
	}
	manual := NewPrice{AssetID: asset, PricedOn: day(2), Value: dec("100"), Currency: "JPY", Method: RecordManual}
	save(manual, true)
	keptAt := p.prices(t, asset)[0].RecordedAt

	automatic := NewPrice{AssetID: asset, PricedOn: day(2), Value: dec("90"), Currency: "JPY", Method: RecordAutomatic,
		BaseID: base, Coefficient: dec("0.5")}
	save(automatic, false)
	got := p.prices(t, asset)
	if len(got) != 1 || !got[0].equal(savedPrice{Asset: asset, PricedOn: "2026-02-02", Value: dec("100"),
		Currency: "JPY", Method: "manual", RecordedAt: keptAt}) {
		t.Errorf("prices after an automatic save on a manual price = %v, want the manual price unchanged", got)
	}

	automatic.PricedOn = day(3)
	save(automatic, true)
	automatic.Value, automatic.Coefficient = dec("95"), dec("0.25")
	save(automatic, true)
	p.checkPrices(t, asset, []savedPrice{
		{Asset: asset, PricedOn: "2026-02-02", Value: dec("100"), Currency: "JPY", Method: "manual"},
		{Asset: asset, PricedOn: "2026-02-03", Value: dec("95"), Currency: "JPY", Method: "automatic", Base: base},
	})
	var coefficient decimal.Decimal
	if err := p.db.QueryRowContext(t.Context(), `SELECT estimate_coefficient FROM prices
		WHERE asset_definition_id = $1 AND priced_on = '2026-02-03'`, asset).Scan(&coefficient); err != nil {
		t.Fatal(err)
	}
	if !coefficient.Equal(dec("0.25")) {
		t.Errorf("coefficient = %v, want 0.25", coefficient)
	}

	// A source save replaces the whole price, and a manual save removes the
	// source.
	source := NewPrice{AssetID: base, PricedOn: day(3), Value: dec("10"), Currency: "JPY", Method: RecordAutomatic, Source: "yahoo_finance"}
	save(source, true)
	save(NewPrice{AssetID: base, PricedOn: day(3), Value: dec("11"), Currency: "JPY", Method: RecordManual}, true)
	p.checkPrices(t, base, []savedPrice{
		{Asset: base, PricedOn: "2026-02-03", Value: dec("11"), Currency: "JPY", Method: "manual"},
	})
}

func TestPriceEntry_WrongFields(t *testing.T) {
	p := newPricePages(t)
	asset := p.insertAsset(t, "Example Fund", "EXF", PriceManual, 0)
	p.exec(t, `INSERT INTO prices (asset_definition_id, priced_on, value, currency, record_method, recorded_at)
		VALUES ($1, '2026-02-02', 100, 'JPY', 'manual', '2026-02-02 01:00:00Z')`, asset)
	want := p.prices(t, asset)

	future := time.Now().AddDate(0, 0, 2).Format(time.DateOnly)
	long := "1" + strings.Repeat("0", MaxValueLength)
	for _, tc := range []struct {
		date, value string
		messages    []string
	}{
		{"", "200", []string{emptyDate}},
		{"2026-02-30", "200", []string{wrongDate, `value="2026-02-30"`, `value="200"`}},
		{"0000-01-01", "200", []string{wrongDate}},
		{"2026/02/02", "200", []string{wrongDate}},
		{future, "200", []string{futureDate, `value="` + future + `"`}},
		{"2026-02-02", "", []string{emptyValue}},
		{"2026-02-02", "0", []string{notPositive, `value="0"`}},
		{"2026-02-02", "0.000", []string{notPositive}},
		{"2026-02-02", "-1", []string{notPositive, `value="-1"`}},
		{"2026-02-02", "1e3", []string{wrongValue, `value="1e3"`}},
		{"2026-02-02", "1,000", []string{wrongValue}},
		{"2026-02-02", ".5", []string{wrongValue}},
		{"2026-02-02", "NaN", []string{wrongValue}},
		{"2026-02-02", "１００", []string{wrongValue}},
		{"2026-02-02", long, []string{longValue}},
		{"x", "x", []string{wrongDate, wrongValue, `value="x"`}},
	} {
		rec := p.enter(asset, tc.date, tc.value)
		checkRefused(t, rec, tc.messages...)
		// Only the wrong fields have an error.
		for field, prefix := range map[string]string{FieldDate: "日付", FieldValue: "値"} {
			has := strings.Contains(rec.Body.String(), `id="`+field+`-error"`)
			wantErr := slices.ContainsFunc(tc.messages, func(m string) bool { return strings.HasPrefix(m, prefix) })
			if has != wantErr {
				t.Errorf("date %q, value %q: error of %s = %v, want %v", tc.date, tc.value, field, has, wantErr)
			}
		}
		if got := p.prices(t, asset); len(got) != 1 || !got[0].equal(want[0]) {
			t.Errorf("date %q, value %q: prices = %v, want %v", tc.date, tc.value, got, want)
		}
	}
	// A value of 100 characters is saved.
	checkEntered(t, p.enter(asset, "2026-02-03", strings.Repeat("1", MaxValueLength)), asset)
}

func TestPriceEntry_NotFoundAndBadRequest(t *testing.T) {
	p := newPricePages(t)
	asset := p.insertAsset(t, "Example Fund", "EXF", PriceManual, 0)
	fixed := p.insertAsset(t, "Example Yen", "JPY", PriceFixed, 0)
	for _, path := range []string{pricesPath(asset + 1000), pricesPath(fixed), "/assets/0/prices", "/assets/x/prices"} {
		for _, value := range []string{"100", "-1"} {
			if rec := p.post(path, url.Values{FieldDate: {"2026-02-02"}, FieldValue: {value}}); rec.Code != http.StatusNotFound {
				t.Errorf("POST %s with %s = %d, want %d", path, value, rec.Code, http.StatusNotFound)
			}
		}
	}
	// The asset comes first (404), then the body (400).
	for _, tc := range []struct {
		path string
		want int
	}{
		{pricesPath(asset + 1000), http.StatusNotFound},
		{pricesPath(fixed), http.StatusNotFound},
		{pricesPath(asset), http.StatusBadRequest},
	} {
		req := httptest.NewRequest(http.MethodPost, tc.path, strings.NewReader("date=2026-02-02&value=%zz"))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		rec := httptest.NewRecorder()
		p.mux.ServeHTTP(rec, req)
		if rec.Code != tc.want {
			t.Errorf("POST %s with an unreadable body = %d, want %d", tc.path, rec.Code, tc.want)
		}
	}
	var n int
	if err := p.db.QueryRowContext(t.Context(), `SELECT count(*) FROM prices`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Errorf("prices = %d, want 0", n)
	}
}

func TestPriceEntry_TodayInJapan(t *testing.T) {
	p := newPricePages(t)
	asset := p.insertAsset(t, "Example Fund", "EXF", PriceManual, 0)
	path := pricesPath(asset)

	synctest.Test(t, func(t *testing.T) {
		// The clock of the bubble starts at 2000-01-01 00:00 UTC.
		time.Sleep(14*time.Hour + 59*time.Minute)
		if body := p.show(t, path); !strings.Contains(body, `value="2000-01-01" max="2000-01-01"`) {
			t.Errorf("body at 14:59 UTC = %q, want the date and the latest date 2000-01-01", body)
		}
		checkEntered(t, p.enter(asset, "2000-01-01", "1"), asset)
		checkRefused(t, p.enter(asset, "2000-01-02", "2"), futureDate+"2000-01-01）")

		time.Sleep(time.Minute)
		if body := p.show(t, path); !strings.Contains(body, `value="2000-01-02" max="2000-01-02"`) {
			t.Errorf("body at 15:00 UTC = %q, want the date and the latest date 2000-01-02", body)
		}
		checkEntered(t, p.enter(asset, "2000-01-02", "2"), asset)
		checkRefused(t, p.enter(asset, "2000-01-03", "3"), futureDate+"2000-01-02）")
	})
	p.checkPrices(t, asset, []savedPrice{
		{Asset: asset, PricedOn: "2000-01-01", Value: dec("1"), Currency: "JPY", Method: "manual"},
		{Asset: asset, PricedOn: "2000-01-02", Value: dec("2"), Currency: "JPY", Method: "manual"},
	})
}
