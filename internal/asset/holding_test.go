package asset

import (
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

const (
	wrongDate  = "日付は2026-01-31のような形で入力してください。"
	futureDate = "日付には今日（"
)

// insertHolding saves a holding record with SQL, because no page writes one.
func (p *accountPages) insertHolding(t *testing.T, account, asset int64, heldOn, quantity string) {
	t.Helper()
	_, err := p.db.ExecContext(t.Context(),
		`INSERT INTO holding_records (account_id, asset_definition_id, held_on, quantity, record_method, recorded_at)
		VALUES ($1, $2, $3, $4, 'manual', now())`, account, asset, heldOn, quantity)
	if err != nil {
		t.Fatal(err)
	}
}

func holdingsPath(id int64) string { return "/accounts/" + strconv.FormatInt(id, 10) + "/holdings" }

// holdingRow finds the name and the quantity of one row of the holdings.
var holdingRow = regexp.MustCompile(`<tr class="border-b"><td[^>]*>([^<]*)<br>.*?</td><td[^>]*>([^<]*)</td></tr>`)

// holdings returns the quantity of each asset name on the page at path, which
// must answer 200.
func (p *accountPages) holdings(t *testing.T, path string) map[string]string {
	t.Helper()
	rec := p.get(t, path)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s = %d, want %d:\n%s", path, rec.Code, http.StatusOK, rec.Body)
	}
	got := map[string]string{}
	for _, m := range holdingRow.FindAllStringSubmatch(rec.Body.String(), -1) {
		got[m[1]] = m[2]
	}
	return got
}

// checkHoldings checks the quantity of each asset name on the page at path.
func (p *accountPages) checkHoldings(t *testing.T, path string, want map[string]string) {
	t.Helper()
	got := p.holdings(t, path)
	if len(got) != len(want) {
		t.Errorf("GET %s shows %v, want %v", path, got, want)
		return
	}
	for name, q := range want {
		if got[name] != q {
			t.Errorf("GET %s shows %v, want %v", path, got, want)
			return
		}
	}
}

func TestHoldingsPages_QuantityOnDate(t *testing.T) {
	p := newAccountPages(t)
	account := p.register(t, "Example Bank", UpdateManual)
	other := p.register(t, "Other Bank", UpdateManual)
	fund := p.registerAsset(t, assetForm(FieldName, "Fund A", FieldCode, "FA01"))
	p.insertHolding(t, account, fund, "2020-01-10", "1.5")
	p.insertHolding(t, account, fund, "2020-02-10", "2.25")
	p.insertHolding(t, account, fund, "2020-03-10", "3")
	// A record of another account stays off the page.
	p.insertHolding(t, other, fund, "2020-01-01", "100")

	path := holdingsPath(account)
	for _, tc := range []struct {
		date string
		want map[string]string
	}{
		{"2020-01-09", map[string]string{}},
		{"2020-01-10", map[string]string{"Fund A": "1.5"}},
		{"2020-02-09", map[string]string{"Fund A": "1.5"}},
		{"2020-03-09", map[string]string{"Fund A": "2.25"}},
		{"2020-03-10", map[string]string{"Fund A": "3"}},
		{"2020-12-31", map[string]string{"Fund A": "3"}},
		{"", map[string]string{"Fund A": "3"}},
	} {
		p.checkHoldings(t, path+"?date="+tc.date, tc.want)
	}
	if body := p.get(t, path+"?date=2020-01-09").Body.String(); !strings.Contains(body, "2020-01-09に持っている資産はありません。") {
		t.Errorf("body = %q, want the message of no asset", body)
	}
	if body := p.get(t, path+"?date=2020-02-09").Body.String(); !strings.Contains(body, `value="2020-02-09"`) {
		t.Errorf("body = %q, want the date in the date field", body)
	}
}

func TestHoldingsPages_ZeroAndDecimalPlaces(t *testing.T) {
	p := newAccountPages(t)
	account := p.register(t, "Example Bank", UpdateManual)
	sold := p.registerAsset(t, assetForm(FieldName, "Sold Fund", FieldCode, "SF01"))
	precise := p.registerAsset(t, assetForm(FieldName, "Precise Coin", FieldCode, "PC01"))
	p.insertHolding(t, account, sold, "2020-01-10", "5")
	p.insertHolding(t, account, sold, "2020-02-10", "0")
	p.insertHolding(t, account, precise, "2020-01-10", "12345.67890123456789012345")

	path := holdingsPath(account)
	p.checkHoldings(t, path+"?date=2020-02-09", map[string]string{"Sold Fund": "5", "Precise Coin": "12345.67890123456789012345"})
	p.checkHoldings(t, path+"?date=2020-02-10", map[string]string{"Sold Fund": "0", "Precise Coin": "12345.67890123456789012345"})
	p.checkHoldings(t, path, map[string]string{"Sold Fund": "0", "Precise Coin": "12345.67890123456789012345"})
}

func TestHoldingsPages_ManualAccounts(t *testing.T) {
	p := newAccountPages(t)
	manual := p.register(t, "Manual Bank", UpdateManual)
	p.register(t, "Auto Exchange", UpdateAutomatic)
	old := p.register(t, "Old Bank", UpdateManual)
	fund := p.registerAsset(t, assetForm(FieldName, "Fund A", FieldCode, "FA01"))
	p.insertHolding(t, old, fund, "2020-01-10", "1")

	list := func() string {
		t.Helper()
		rec := p.get(t, "/holdings")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /holdings = %d, want %d", rec.Code, http.StatusOK)
		}
		return rec.Body.String()
	}
	link := func(id int64, name string) string { return `href="` + holdingsPath(id) + `">` + name + `<` }
	body := list()
	for _, want := range []string{link(manual, "Manual Bank"), link(old, "Old Bank")} {
		if !strings.Contains(body, want) {
			t.Errorf("GET /holdings = %q, want %q in it", body, want)
		}
	}
	if strings.Contains(body, "Auto Exchange") {
		t.Errorf("GET /holdings = %q, want no account with automatic retrieval", body)
	}
	p.checkHoldings(t, holdingsPath(old), map[string]string{"Fund A": "1"})

	checkSaved(t, p.act(t, "/accounts/"+strconv.FormatInt(old, 10)+"/not-in-use"))
	if body := list(); strings.Contains(body, "Old Bank") {
		t.Errorf("GET /holdings = %q, want no account that is not in use", body)
	}
	if rec := p.get(t, holdingsPath(old)); rec.Code != http.StatusNotFound {
		t.Errorf("GET holdings of an account not in use = %d, want %d", rec.Code, http.StatusNotFound)
	}
	var n int
	if err := p.db.QueryRowContext(t.Context(), `SELECT count(*) FROM holding_records WHERE account_id = $1`, old).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("holding records of the account not in use = %d, want 1", n)
	}
}

func TestHoldingsPages_TodayInJapan(t *testing.T) {
	p := newAccountPages(t)
	account := p.register(t, "Example Bank", UpdateManual)
	fund := p.registerAsset(t, assetForm(FieldName, "Fund A", FieldCode, "FA01"))
	p.insertHolding(t, account, fund, "2000-01-01", "1")
	p.insertHolding(t, account, fund, "2000-01-02", "2")
	path := holdingsPath(account)

	synctest.Test(t, func(t *testing.T) {
		// The clock of the bubble starts at 2000-01-01 00:00 UTC.
		time.Sleep(14*time.Hour + 59*time.Minute)
		p.checkHoldings(t, path, map[string]string{"Fund A": "1"})
		if body := p.get(t, path).Body.String(); !strings.Contains(body, `value="2000-01-01" max="2000-01-01"`) {
			t.Errorf("body at 14:59 UTC = %q, want the date and the latest date 2000-01-01", body)
		}
		checkAssetRefused(t, p.get(t, path+"?date=2000-01-02"), futureDate+"2000-01-01）")

		time.Sleep(time.Minute)
		p.checkHoldings(t, path, map[string]string{"Fund A": "2"})
		if body := p.get(t, path).Body.String(); !strings.Contains(body, `value="2000-01-02" max="2000-01-02"`) {
			t.Errorf("body at 15:00 UTC = %q, want the date and the latest date 2000-01-02", body)
		}
		p.checkHoldings(t, path+"?date=2000-01-02", map[string]string{"Fund A": "2"})
	})
}

func TestHoldingsPages_WrongRequest(t *testing.T) {
	p := newAccountPages(t)
	account := p.register(t, "Example Bank", UpdateManual)
	auto := p.register(t, "Auto Exchange", UpdateAutomatic)
	path := holdingsPath(account)

	future := time.Now().AddDate(0, 0, 2).Format(time.DateOnly)
	for _, tc := range []struct{ date, message string }{
		{future, futureDate},
		{"2020-02-30", wrongDate},
		{"yesterday", wrongDate},
		// time.Parse takes the year 0, and PostgreSQL has no such year.
		{"0000-01-01", wrongDate},
	} {
		rec := p.get(t, path+"?date="+tc.date)
		checkAssetRefused(t, rec, tc.message, `id="date-error"`, `aria-describedby="date-error"`, `value="`+tc.date+`"`)
	}

	for _, path := range []string{holdingsPath(999999), holdingsPath(auto), "/accounts/abc/holdings", holdingsPath(999999) + "?date=yesterday"} {
		if rec := p.get(t, path); rec.Code != http.StatusNotFound {
			t.Errorf("GET %s = %d, want %d", path, rec.Code, http.StatusNotFound)
		}
	}
}
