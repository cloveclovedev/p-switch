package asset

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"github.com/mkuri/p-switch/internal/core/japantime"
)

// savedRecord is one row of holding_records.
type savedRecord struct {
	Account, Asset int64
	HeldOn         string
	Quantity       decimal.Decimal
	Method         string
	RecordedAt     time.Time
}

// equal reports whether r and o hold the same values.
func (r savedRecord) equal(o savedRecord) bool {
	return r.Account == o.Account && r.Asset == o.Asset && r.HeldOn == o.HeldOn && r.Quantity.Equal(o.Quantity) &&
		r.Method == o.Method && r.RecordedAt.Equal(o.RecordedAt)
}

// records returns every holding record of the account in the order of the
// asset and the date.
func (p *accountPages) records(t *testing.T, account int64) []savedRecord {
	t.Helper()
	rows, err := p.db.QueryContext(t.Context(),
		`SELECT account_id, asset_definition_id, held_on, quantity, record_method, recorded_at
		FROM holding_records WHERE account_id = $1 ORDER BY asset_definition_id, held_on`, account)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var records []savedRecord
	for rows.Next() {
		var (
			r      savedRecord
			heldOn time.Time
		)
		if err := rows.Scan(&r.Account, &r.Asset, &heldOn, &r.Quantity, &r.Method, &r.RecordedAt); err != nil {
			t.Fatal(err)
		}
		r.HeldOn = heldOn.Format(time.DateOnly)
		records = append(records, r)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return records
}

// enter posts a holding record of the asset with id to the holdings of the
// account.
func (p *accountPages) enter(t *testing.T, account int64, asset, date, quantity string) *httptest.ResponseRecorder {
	t.Helper()
	return p.postAssetTo(t, holdingsPath(account), url.Values{FieldAsset: {asset}, FieldDate: {date}, FieldQuantity: {quantity}})
}

// checkEntered checks a 303 to the holdings of the account on date.
func checkEntered(t *testing.T, rec *httptest.ResponseRecorder, account int64, date string) {
	t.Helper()
	want := holdingsPath(account) + "?date=" + date
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != want {
		t.Fatalf("status = %d, Location = %q, want %d to %s:\n%s",
			rec.Code, rec.Header().Get("Location"), http.StatusSeeOther, want, rec.Body)
	}
}

// save posts the holdings form of the account on date with the quantity of
// each listed asset and the asset to add. The page showed the quantity held
// now for each listed asset in quantities.
func (p *accountPages) save(t *testing.T, account int64, date string, quantities map[int64]string, asset, quantity string) *httptest.ResponseRecorder {
	t.Helper()
	shown := map[int64]string{}
	if on, err := time.Parse(time.DateOnly, date); err == nil {
		held, err := NewStore(p.db).Holdings(t.Context(), account, on)
		if err != nil {
			t.Fatal(err)
		}
		for _, h := range held {
			if _, ok := quantities[h.AssetID]; ok {
				shown[h.AssetID] = h.Quantity.String()
			}
		}
	}
	return p.saveShown(t, account, date, shown, quantities, asset, quantity)
}

// saveShown posts the holdings form of the account on date with the quantity
// that the page showed and the entered quantity of each listed asset, and
// the asset to add.
func (p *accountPages) saveShown(t *testing.T, account int64, date string, shown, quantities map[int64]string, asset, quantity string) *httptest.ResponseRecorder {
	t.Helper()
	form := url.Values{FieldAsset: {asset}, FieldDate: {date}, FieldQuantity: {quantity}}
	for id, q := range shown {
		form.Set(ShownField(id), q)
	}
	for id, q := range quantities {
		form.Set(QuantityField(id), q)
	}
	return p.postAssetTo(t, holdingsPath(account), form)
}

func idText(n int64) string { return strconv.FormatInt(n, 10) }

func TestHoldingEntry_TodayAndPastDate(t *testing.T) {
	p := newAccountPages(t)
	account := p.register(t, "Example Bank", UpdateManual)
	fund := p.registerAsset(t, assetForm(FieldName, "Fund A", FieldCode, "FA01"))
	coin := p.registerAsset(t, assetForm(FieldName, "Coin B", FieldCode, "CB01"))

	body := p.get(t, holdingsPath(account)).Body.String()
	for _, want := range []string{
		`method="post" action="` + holdingsPath(account) + `"`,
		`<input type="hidden" name="date" value="` + japantime.Today().Format(time.DateOnly) + `">`,
		`<option value="` + idText(fund) + `">Fund A（FA01）</option>`,
		`<option value="` + idText(coin) + `">Coin B（CB01）</option>`,
		`>` + japantime.Today().Format(time.DateOnly) + `の数量として保存する</button>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("GET holdings = %q, want %q in it", body, want)
		}
	}

	before := time.Now()
	day := japantime.Today().Format(time.DateOnly)
	checkEntered(t, p.enter(t, account, idText(fund), day, "10.5"), account, day)
	checkEntered(t, p.enter(t, account, idText(coin), "2020-05-01", "0.25"), account, "2020-05-01")

	got := p.records(t, account)
	want := []savedRecord{
		{Account: account, Asset: fund, HeldOn: day, Quantity: decimal.RequireFromString("10.5"), Method: "manual"},
		{Account: account, Asset: coin, HeldOn: "2020-05-01", Quantity: decimal.RequireFromString("0.25"), Method: "manual"},
	}
	if len(got) != len(want) {
		t.Fatalf("records = %+v, want %+v", got, want)
	}
	for i, r := range got {
		w := want[i]
		if r.Account != w.Account || r.Asset != w.Asset || r.HeldOn != w.HeldOn || !r.Quantity.Equal(w.Quantity) || r.Method != w.Method {
			t.Errorf("record %d = %+v, want %+v", i, r, w)
		}
		// The clocks of the test and of PostgreSQL can differ a little.
		if r.RecordedAt.Before(before.Add(-time.Minute)) || r.RecordedAt.After(time.Now().Add(time.Minute)) {
			t.Errorf("record %d saved at %v, want the time of saving", i, r.RecordedAt)
		}
	}
	p.checkHoldings(t, holdingsPath(account), map[string]string{"Fund A": "10.5", "Coin B": "0.25"})
}

func TestHoldingEntry_DecimalPlacesAndZero(t *testing.T) {
	p := newAccountPages(t)
	account := p.register(t, "Example Bank", UpdateManual)
	coin := p.registerAsset(t, assetForm(FieldName, "Precise Coin", FieldCode, "PC01"))
	fund := p.registerAsset(t, assetForm(FieldName, "Sold Fund", FieldCode, "SF01"))

	const precise = "12345.67890123456789012345"
	checkEntered(t, p.enter(t, account, idText(coin), "2020-01-10", precise), account, "2020-01-10")
	checkEntered(t, p.save(t, account, "2020-01-10", map[int64]string{coin: precise}, idText(fund), "5"), account, "2020-01-10")
	checkEntered(t, p.save(t, account, "2020-02-10", map[int64]string{coin: precise, fund: "0"}, "", ""), account, "2020-02-10")

	got := p.records(t, account)
	if len(got) != 3 || !got[0].Quantity.Equal(decimal.RequireFromString(precise)) || got[0].Quantity.String() != precise {
		t.Errorf("records = %+v, want the quantity %s read back equal", got, precise)
	}
	path := holdingsPath(account)
	p.checkHoldings(t, path+"?date=2020-02-09", map[string]string{"Precise Coin": precise, "Sold Fund": "5"})
	p.checkHoldings(t, path+"?date=2020-02-10", map[string]string{"Precise Coin": precise, "Sold Fund": "0"})
	p.checkHoldings(t, path, map[string]string{"Precise Coin": precise, "Sold Fund": "0"})
}

func TestHoldingEntry_SameDateReplaces(t *testing.T) {
	p := newAccountPages(t)
	account := p.register(t, "Example Bank", UpdateManual)
	fund := p.registerAsset(t, assetForm(FieldName, "Fund A", FieldCode, "FA01"))
	checkEntered(t, p.enter(t, account, idText(fund), "2020-01-10", "1"), account, "2020-01-10")
	checkEntered(t, p.save(t, account, "2020-01-20", map[int64]string{fund: "2"}, "", ""), account, "2020-01-20")
	first := p.records(t, account)

	checkEntered(t, p.save(t, account, "2020-01-20", map[int64]string{fund: "3"}, "", ""), account, "2020-01-20")
	got := p.records(t, account)
	if len(got) != 2 {
		t.Fatalf("records = %+v, want 2", got)
	}
	if !got[0].equal(first[0]) {
		t.Errorf("record of the other date = %+v, want %+v", got[0], first[0])
	}
	if !got[1].Quantity.Equal(decimal.NewFromInt(3)) || got[1].Method != "manual" || !got[1].RecordedAt.After(first[1].RecordedAt) {
		t.Errorf("record of the same date = %+v, want the quantity 3 and a new time of saving after %v", got[1], first[1].RecordedAt)
	}
}

func TestHoldingEntry_WrongInput(t *testing.T) {
	p := newAccountPages(t)
	account := p.register(t, "Example Bank", UpdateManual)
	fund := p.registerAsset(t, assetForm(FieldName, "Fund A", FieldCode, "FA01"))
	future := time.Now().AddDate(0, 0, 2).Format(time.DateOnly)

	for _, tc := range []struct {
		name, asset, date, quantity, field, message string
	}{
		{"text", idText(fund), "2020-01-10", "ten", FieldQuantity, "数量は半角の数字と小数点で入力してください。"},
		{"negative", idText(fund), "2020-01-10", "-1", FieldQuantity, "数量は0以上の数にしてください。"},
		{"empty", idText(fund), "2020-01-10", "", FieldQuantity, "数量を入力してください。"},
		{"exponent", idText(fund), "2020-01-10", "1e5", FieldQuantity, "数量は半角の数字と小数点で入力してください。"},
		// NUMERIC holds at most 16383 digits after the decimal point.
		{"too long", idText(fund), "2020-01-10", "0." + strings.Repeat("1", 20000), FieldQuantity, "数量は100文字以内にしてください。"},
		{"future", idText(fund), future, "1", FieldDate, futureDate},
		{"not a date", idText(fund), "2020-02-30", "1", FieldDate, wrongDate},
		{"unknown asset", "999999", "2020-01-10", "1", FieldAsset, "資産を一覧から選んでください。"},
		{"no asset", "", "2020-01-10", "1", FieldAsset, "資産を一覧から選んでください。"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := p.enter(t, account, tc.asset, tc.date, tc.quantity)
			wants := []string{tc.message, `id="` + tc.field + `-error"`, `aria-describedby="` + tc.field + `-error"`,
				`id="date" name="date" type="date" value="` + tc.date + `"`}
			if len(tc.quantity) <= MaxQuantityLength {
				wants = append(wants, `value="`+tc.quantity+`"`)
			}
			if tc.asset == idText(fund) {
				wants = append(wants, `<option value="`+tc.asset+`" selected>`)
			}
			wants = append(wants, "入力に誤りがあります。保存していません。")
			checkAssetRefused(t, rec, wants...)
			if got := p.records(t, account); len(got) != 0 {
				t.Errorf("records = %+v, want none", got)
			}
		})
	}

	t.Run("spaces around the asset", func(t *testing.T) {
		rec := p.enter(t, account, " "+idText(fund)+" ", "2020-01-10", "-1")
		checkAssetRefused(t, rec, `id="quantity-error"`, `<option value="`+idText(fund)+`" selected>`)
		if strings.Contains(rec.Body.String(), `id="asset-error"`) {
			t.Errorf("body = %q, want no error of the asset", rec.Body)
		}
	})

	t.Run("wrong date on GET", func(t *testing.T) {
		rec := p.get(t, holdingsPath(account)+"?date="+future)
		checkAssetRefused(t, rec, `id="date-error"`, "正しい日付を表示してから、保有記録を入力してください。")
		for _, unwanted := range []string{"保存していません", `method="post"`} {
			if strings.Contains(rec.Body.String(), unwanted) {
				t.Errorf("body = %q, want no %q", rec.Body, unwanted)
			}
		}
	})

	t.Run("every field", func(t *testing.T) {
		rec := p.enter(t, account, "x", future, "-2")
		checkAssetRefused(t, rec, `id="asset-error"`, `id="date-error"`, `id="quantity-error"`)
	})
}

func TestHoldingEntry_KeepsOtherRecordMethods(t *testing.T) {
	p := newAccountPages(t)
	account := p.register(t, "Example Bank", UpdateManual)
	fund := p.registerAsset(t, assetForm(FieldName, "Fund A", FieldCode, "FA01"))
	for _, method := range []string{"automatic", "import"} {
		t.Run(method, func(t *testing.T) {
			day := map[string]string{"automatic": "2020-03-01", "import": "2020-04-01"}[method]
			_, err := p.db.ExecContext(t.Context(),
				`INSERT INTO holding_records (account_id, asset_definition_id, held_on, quantity, record_method, recorded_at)
				VALUES ($1, $2, $3, 7, $4, '2020-01-01T00:00:00Z')`, account, fund, day, method)
			if err != nil {
				t.Fatal(err)
			}
			before := p.records(t, account)

			rec := p.save(t, account, day, map[int64]string{fund: "8"}, "", "")
			checkAssetRefused(t, rec, "自動取得かインポートの保有記録があります。", `id="`+QuantityField(fund)+`-error"`, `value="8"`)
			got := p.records(t, account)
			if len(got) != len(before) {
				t.Fatalf("records = %+v, want %+v", got, before)
			}
			for i := range got {
				if !got[i].equal(before[i]) {
					t.Errorf("record %d = %+v, want %+v", i, got[i], before[i])
				}
			}
		})
	}
}

func TestHoldingEntry_UnknownAccount(t *testing.T) {
	p := newAccountPages(t)
	auto := p.register(t, "Auto Exchange", UpdateAutomatic)
	old := p.register(t, "Old Bank", UpdateManual)
	fund := p.registerAsset(t, assetForm(FieldName, "Fund A", FieldCode, "FA01"))
	checkSaved(t, p.act(t, "/accounts/"+idText(old)+"/not-in-use"))

	for _, account := range []int64{999999, auto, old} {
		if rec := p.enter(t, account, idText(fund), "2020-01-10", "1"); rec.Code != http.StatusNotFound {
			t.Errorf("POST holdings of the account %d = %d, want %d", account, rec.Code, http.StatusNotFound)
		}
		// A wrong field also answers 404.
		if rec := p.enter(t, account, "x", "2020-01-10", "-1"); rec.Code != http.StatusNotFound {
			t.Errorf("POST wrong holdings of the account %d = %d, want %d", account, rec.Code, http.StatusNotFound)
		}
	}
	var n int
	if err := p.db.QueryRowContext(t.Context(), `SELECT count(*) FROM holding_records`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Errorf("holding records = %d, want none", n)
	}
}
