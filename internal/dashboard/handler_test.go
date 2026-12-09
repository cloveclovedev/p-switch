package dashboard

import (
	"crypto/rand"
	"database/sql"
	"fmt"
	"html"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/shopspring/decimal"

	"github.com/mkuri/p-switch/internal/asset"
	"github.com/mkuri/p-switch/internal/core/database"
	"github.com/mkuri/p-switch/internal/core/database/databasetest"
	"github.com/mkuri/p-switch/internal/price"
	"github.com/mkuri/p-switch/internal/valuation"
)

const (
	// heldOnLabel and pricedOnLabel name the two dates of a row of the
	// holdings table below sm.
	heldOnLabel    = "保有記録の日付 "
	pricedOnLabel  = "価格の日付 "
	allocationText = "今日の配分"
	noRecord       = "まだ保有記録がありません。"
	leftOutText    = "次の資産は、価格か為替がないため合計に入っていません。"
	notAvailable   = "出せません（その日以前の保有記録がありません）"
	trendText      = "1か月の推移"
	needsScript    = "推移の図を出すには、JavaScriptが要ります。"
)

// dashboardPage is the dashboard on a migrated PostgreSQL, and the number of
// queries that the database received.
type dashboardPage struct {
	db         *sql.DB
	handler    *Handler
	valuations *valuation.Service
	statements *databasetest.QueryCounter
}

// defaultDays are the days of the warnings that the settings give by
// default.
var defaultDays = Days{Automatic: 2, Manual: 35, Price: 7, Coefficient: 365}

func newDashboardPage(t *testing.T) *dashboardPage {
	t.Helper()
	return newDashboardPageWith(t, defaultDays)
}

// newDashboardPageWith returns the dashboard that warns about the holding
// records older than days.
func newDashboardPageWith(t *testing.T, days Days) *dashboardPage {
	t.Helper()
	tracer := &databasetest.QueryCounter{}
	db, err := database.OpenTraced(databasetest.StartMigrated(t, rand.Text()), 10*time.Second, tracer)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	accounts := asset.NewService(asset.NewStore(db))
	prices := price.NewService(price.NewStore(db))
	valuations := valuation.NewService(accounts, prices)
	handler := NewHandler(valuations, NewService(accounts, prices, days))
	return &dashboardPage{db: db, handler: handler, valuations: valuations, statements: tracer}
}

// insertID runs a statement that saves test data and returns the id.
func (p *dashboardPage) insertID(t *testing.T, query string, args ...any) int64 {
	t.Helper()
	var id int64
	if err := p.db.QueryRowContext(t.Context(), query, args...).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

// exec runs a statement that saves test data.
func (p *dashboardPage) exec(t *testing.T, query string, args ...any) {
	t.Helper()
	if _, err := p.db.ExecContext(t.Context(), query, args...); err != nil {
		t.Fatal(err)
	}
}

// insertAccount saves an account of manual entry and returns its id.
func (p *dashboardPage) insertAccount(t *testing.T, name string) int64 {
	t.Helper()
	return p.insertID(t, `INSERT INTO accounts (name, update_method, in_use)
		VALUES ($1, 'manual', true) RETURNING id`, name)
}

// insertAsset saves a stock with a manual price in yen and returns its id.
func (p *dashboardPage) insertAsset(t *testing.T, name, code string) int64 {
	t.Helper()
	return p.insertAssetOfKind(t, name, code, asset.KindStock)
}

// insertAssetOfKind saves an asset of the kind with a manual price in yen and
// returns its id.
func (p *dashboardPage) insertAssetOfKind(t *testing.T, name, code string, kind asset.Kind) int64 {
	t.Helper()
	return p.insertID(t, `INSERT INTO asset_definitions
		(name, code, kind, price_method, price_currency, is_estimate)
		VALUES ($1, $2, $3, 'manual', 'JPY', false) RETURNING id`, name, code, kind)
}

// insertHolding saves a holding record of manual entry.
func (p *dashboardPage) insertHolding(t *testing.T, account, assetID int64, heldOn, quantity string) {
	t.Helper()
	p.exec(t, `INSERT INTO holding_records (account_id, asset_definition_id, held_on, quantity, record_method, recorded_at)
		VALUES ($1, $2, $3, $4, 'manual', now())`, account, assetID, heldOn, quantity)
}

// insertPrice saves a manual price in yen of the asset.
func (p *dashboardPage) insertPrice(t *testing.T, assetID int64, pricedOn, value string) {
	t.Helper()
	p.exec(t, `INSERT INTO prices (asset_definition_id, priced_on, value, currency, record_method, recorded_at)
		VALUES ($1, $2, $3, 'JPY', 'manual', now())`, assetID, pricedOn, value)
}

// valuationStatements reads the valuation of today and the trend of one
// month, as the page does, and returns the number of statements that they
// sent.
func (p *dashboardPage) valuationStatements(t *testing.T) int64 {
	t.Helper()
	before := p.statements.Count()
	if _, err := p.valuations.Today(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := p.valuations.Trend(t.Context(), valuation.PeriodMonth); err != nil {
		t.Fatal(err)
	}
	return p.statements.Count() - before
}

// show answers GET /, checks the status 200, and returns the body.
func (p *dashboardPage) show(t *testing.T) string {
	t.Helper()
	return p.showTarget(t, "/")
}

// showTarget answers GET of target, a path of the dashboard with a query,
// checks the status 200, and returns the body.
func (p *dashboardPage) showTarget(t *testing.T, target string) string {
	t.Helper()
	rec := httptest.NewRecorder()
	p.handler.Show(rec, httptest.NewRequest(http.MethodGet, target, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s = %d, want %d:\n%s", target, rec.Code, http.StatusOK, rec.Body)
	}
	if got, want := rec.Header().Get("Content-Type"), "text/html; charset=utf-8"; got != want {
		t.Errorf("Content-Type = %q, want %q", got, want)
	}
	return rec.Body.String()
}

// showAt answers GET / after the time d passes on the clock of a synctest
// bubble, which starts at 2000-01-01 00:00 UTC, and returns the body.
func (p *dashboardPage) showAt(t *testing.T, d time.Duration) string {
	t.Helper()
	var body string
	synctest.Test(t, func(t *testing.T) {
		time.Sleep(d)
		body = p.show(t)
	})
	return body
}

// shown returns the text of the element with the id in body, unescaped as a
// browser shows it.
func shown(t *testing.T, body, id string) string {
	t.Helper()
	_, rest, ok := strings.Cut(body, ` id="`+id+`"`)
	if !ok {
		t.Fatalf("body = %q, want the element %s", body, id)
	}
	_, rest, _ = strings.Cut(rest, ">")
	got, _, _ := strings.Cut(rest, "<")
	return html.UnescapeString(got)
}

// total returns the total that body shows.
func total(t *testing.T, body string) string {
	t.Helper()
	return shown(t, body, "total")
}

// tableRows returns the text of the cells of each row in the body of the
// table with the id in body, unescaped as a browser shows it.
func tableRows(t *testing.T, body, id string) [][]string {
	t.Helper()
	_, rest, ok := strings.Cut(body, ` id="`+id+`"`)
	if !ok {
		t.Fatalf("body = %q, want the table %s", body, id)
	}
	table, _, _ := strings.Cut(rest, "</table>")
	_, tbody, _ := strings.Cut(table, "<tbody")
	_, tbody, _ = strings.Cut(tbody, ">")
	var rows [][]string
	for _, tr := range strings.Split(tbody, "<tr")[1:] {
		var cells []string
		for _, td := range strings.Split(tr, "<td")[1:] {
			_, cell, _ := strings.Cut(td, ">")
			cell, _, _ = strings.Cut(cell, "</td>")
			cells = append(cells, html.UnescapeString(untag(cell)))
		}
		rows = append(rows, cells)
	}
	return rows
}

// untag returns s without its tags.
func untag(s string) string {
	var b strings.Builder
	for {
		text, rest, ok := strings.Cut(s, "<")
		b.WriteString(text)
		if !ok {
			return b.String()
		}
		_, s, _ = strings.Cut(rest, ">")
	}
}

// checkTable checks the rows of the table with the id in body.
func checkTable(t *testing.T, body, id string, want [][]string) {
	t.Helper()
	if got := tableRows(t, body, id); !slices.EqualFunc(got, want, slices.Equal) {
		t.Errorf("%s = %q, want %q", id, got, want)
	}
}

// checkChanges checks the total, and the changes from the day before and from
// a month before, with their dates, that body shows.
func checkChanges(t *testing.T, body, wantTotal, dayBefore, fromDayBefore, monthBefore, fromMonthBefore string) {
	t.Helper()
	if got := total(t, body); got != wantTotal {
		t.Errorf("total = %q, want %q", got, wantTotal)
	}
	for _, c := range []struct{ id, label, day, want string }{
		{"change-day-before", "前日", dayBefore, fromDayBefore},
		{"change-month-before", "1か月前", monthBefore, fromMonthBefore},
	} {
		if got := shown(t, body, c.id); got != c.want {
			t.Errorf("%s = %q, want %q", c.id, got, c.want)
		}
		if label := c.label + "（" + c.day + "）から"; !strings.Contains(body, label) {
			t.Errorf("body = %q, want %q", body, label)
		}
	}
}

func TestDashboard_TotalIsSumRoundedOnce(t *testing.T) {
	p := newDashboardPage(t)
	account := p.insertAccount(t, "Example Bank")
	fund := p.insertAsset(t, "Example Fund", "EXF")
	stock := p.insertAsset(t, "Example Stock", "EXS")
	// The values are 100.4 and 200.4 yen. Each rounds down, but the sum
	// 300.8 rounds up.
	p.insertHolding(t, account, fund, "2026-01-05", "1")
	p.insertHolding(t, account, stock, "2026-01-05", "2")
	p.insertPrice(t, fund, "2026-01-05", "100.4")
	p.insertPrice(t, stock, "2026-01-05", "100.2")

	body := p.show(t)
	if got := total(t, body); got != "301円" {
		t.Errorf("total = %q, want 301円", got)
	}
	for _, unwanted := range []string{noRecord, leftOutText} {
		if strings.Contains(body, unwanted) {
			t.Errorf("body = %q, want no %q", body, unwanted)
		}
	}
}

func TestDashboard_Empty(t *testing.T) {
	p := newDashboardPage(t)
	body := p.show(t)
	if got := total(t, body); got != "0円" {
		t.Errorf("total = %q, want 0円", got)
	}
	for _, id := range []string{"change-day-before", "change-month-before"} {
		if got := shown(t, body, id); got != notAvailable {
			t.Errorf("%s = %q, want %q", id, got, notAvailable)
		}
	}
	if !strings.Contains(body, noRecord) {
		t.Errorf("body = %q, want %q", body, noRecord)
	}
	for _, unwanted := range []string{leftOutText, allocationText, "<table", trendText, "trend-data", "<script"} {
		if strings.Contains(body, unwanted) {
			t.Errorf("body = %q, want no %q", body, unwanted)
		}
	}
}

func TestDashboard_ListsAssetsLeftOut(t *testing.T) {
	p := newDashboardPage(t)
	bank := p.insertAccount(t, "Example Bank")
	broker := p.insertAccount(t, "Example <Broker>")
	fund := p.insertAsset(t, "Example Fund", "EXF")
	unpriced := p.insertAsset(t, "Example Unpriced Fund", "EXU")
	p.insertHolding(t, bank, fund, "2026-01-05", "3")
	p.insertHolding(t, broker, unpriced, "2026-01-05", "7")
	p.insertPrice(t, fund, "2026-01-05", "1234.5")

	body := p.show(t)
	if got := total(t, body); got != "3,704円" {
		t.Errorf("total = %q, want 3,704円", got)
	}
	_, list, ok := strings.Cut(body, leftOutText)
	if !ok {
		t.Fatalf("body = %q, want %q", body, leftOutText)
	}
	list, _, _ = strings.Cut(list, "</ul>")
	if want := "Example &lt;Broker&gt;: Example Unpriced Fund（<code>EXU</code>）"; !strings.Contains(list, want) {
		t.Errorf("list = %q, want %q in it", list, want)
	}
	if strings.Contains(list, "Example Fund（") || strings.Contains(body, noRecord) {
		t.Errorf("body = %q, want only the unpriced fund in the list, and holding records", body)
	}
	// The unpriced fund is in no table of the allocation.
	checkTable(t, body, "allocation-asset", [][]string{{"Example Fund（EXF）", "3,704円", "100.0%"}})
	checkTable(t, body, "allocation-account", [][]string{{"Example Bank", "3,704円", "100.0%"}})
	checkTable(t, body, "allocation-kind", [][]string{{"株式", "3,704円", "100.0%"}})
}

func TestDashboard_OnlyAssetsLeftOutShowNoAllocation(t *testing.T) {
	p := newDashboardPage(t)
	account := p.insertAccount(t, "Example Bank")
	unpriced := p.insertAsset(t, "Example Unpriced Fund", "EXU")
	p.insertHolding(t, account, unpriced, "2026-01-05", "7")

	body := p.show(t)
	if !strings.Contains(body, leftOutText) {
		t.Errorf("body = %q, want %q", body, leftOutText)
	}
	// Only the holdings table shows, with the asset that is not in the total.
	checkTable(t, body, "holdings", [][]string{{"Example Bank", "Example Unpriced Fund（EXU）", "7", "", "", heldOnLabel + "2026-01-05", ""}})
	for _, unwanted := range []string{allocationText, "allocation-"} {
		if strings.Contains(body, unwanted) {
			t.Errorf("body = %q, want no %q", body, unwanted)
		}
	}
}

func TestDashboard_Allocation(t *testing.T) {
	p := newDashboardPage(t)
	bank := p.insertAccount(t, "Example Bank")
	broker := p.insertAccount(t, "Example Broker")
	fund := p.insertAsset(t, "Example Fund", "EXF")
	stock := p.insertAsset(t, "Example Stock", "EXS")
	bond := p.insertAssetOfKind(t, "Example Bond", "EXB", asset.KindBond)
	coin := p.insertAssetOfKind(t, "Example Coin", "EXC", asset.KindCrypto)
	// The values are 2 × 150 = 300 and 1 × 100 = 100 in the bank, and
	// 1 × 150 = 150 and 3 × 50 = 150 in the broker. The coin has no price.
	p.insertHolding(t, bank, fund, "2026-01-05", "2")
	p.insertHolding(t, bank, bond, "2026-01-05", "1")
	p.insertHolding(t, broker, fund, "2026-01-05", "1")
	p.insertHolding(t, broker, stock, "2026-01-05", "3")
	p.insertHolding(t, broker, coin, "2026-01-05", "5")
	p.insertPrice(t, fund, "2026-01-05", "150")
	p.insertPrice(t, stock, "2026-01-05", "50")
	p.insertPrice(t, bond, "2026-01-05", "100")

	body := p.show(t)
	if got := total(t, body); got != "700円" {
		t.Errorf("total = %q, want 700円", got)
	}
	// The fund in two accounts is one item: 450 / 700 = 64.29%.
	checkTable(t, body, "allocation-asset", [][]string{
		{"Example Fund（EXF）", "450円", "64.3%"},
		{"Example Stock（EXS）", "150円", "21.4%"},
		{"Example Bond（EXB）", "100円", "14.3%"},
	})
	// 400 / 700 = 57.14% and 300 / 700 = 42.86%.
	checkTable(t, body, "allocation-account", [][]string{
		{"Example Bank", "400円", "57.1%"},
		{"Example Broker", "300円", "42.9%"},
	})
	// The fund and the stock are one item: 600 / 700 = 85.71%.
	checkTable(t, body, "allocation-kind", [][]string{
		{"株式", "600円", "85.7%"},
		{"債券", "100円", "14.3%"},
	})
}

func TestDashboard_AllocationShareOfUnroundedValues(t *testing.T) {
	p := newDashboardPage(t)
	bank := p.insertAccount(t, "Example Bank")
	broker := p.insertAccount(t, "Example Broker")
	fund := p.insertAsset(t, "Example Fund", "EXF")
	stock := p.insertAsset(t, "Example Stock", "EXS")
	p.insertHolding(t, bank, fund, "2026-01-05", "1")
	p.insertHolding(t, broker, stock, "2026-01-05", "2")
	p.insertPrice(t, fund, "2026-01-05", "100.4")
	p.insertPrice(t, stock, "2026-01-05", "100.2")

	// The values are 100.4 and 200.4 yen, and the total is 300.8 yen.
	// 200.4 / 300.8 = 66.62% and 100.4 / 300.8 = 33.38%. The rounded values
	// would give 200 / 301 = 66.45% and 100 / 301 = 33.22%.
	checkTable(t, p.show(t), "allocation-account", [][]string{
		{"Example Broker", "200円", "66.6%"},
		{"Example Bank", "100円", "33.4%"},
	})
}

func TestDashboard_HoldingsTable(t *testing.T) {
	p := newDashboardPage(t)
	bank := p.insertAccount(t, "Example Bank")
	broker := p.insertAccount(t, "Example Broker")
	fund := p.insertAsset(t, "Example Fund", "EXF")
	unpriced := p.insertAsset(t, "Example Unpriced Fund", "EXU")
	estimated := p.insertID(t, `INSERT INTO asset_definitions
		(name, code, kind, price_method, estimate_base_id, estimate_coefficient, estimate_coefficient_changed_on, is_estimate)
		VALUES ('Example Estimated Fund', 'EXE', 'mixed', 'estimate', $1, 1.5, '2026-01-01', true) RETURNING id`, fund)
	cash := p.insertID(t, `INSERT INTO asset_definitions
		(name, code, kind, price_method, price_currency, is_estimate)
		VALUES ('Example Yen', 'JPY', 'cash', 'fixed', 'JPY', false) RETURNING id`)
	usStock := p.insertID(t, `INSERT INTO asset_definitions
		(name, code, kind, price_method, price_currency, price_source, is_estimate)
		VALUES ('Example US Stock', 'EXUS', 'stock', 'source', 'USD', 'yahoo_finance', false) RETURNING id`)
	unitFund := p.insertID(t, `INSERT INTO asset_definitions
		(name, code, kind, price_method, price_currency, is_estimate, price_unit_size)
		VALUES ('Example Unit Fund', 'EXUF', 'mixed', 'manual', 'JPY', false, 10000) RETURNING id`)
	p.insertHolding(t, bank, fund, "2026-01-04", "3")
	p.insertHolding(t, bank, fund, "2026-01-07", "12.5")
	p.insertHolding(t, bank, unpriced, "2026-01-05", "7")
	p.insertHolding(t, bank, cash, "2026-01-05", "50000")
	p.insertHolding(t, broker, fund, "2026-01-05", "0.00412345")
	p.insertHolding(t, broker, estimated, "2026-01-06", "2")
	p.insertHolding(t, broker, usStock, "2026-01-05", "3.25")
	p.insertHolding(t, broker, unitFund, "2026-01-05", "100000")
	p.insertPrice(t, fund, "2026-01-05", "1000")
	p.insertPrice(t, fund, "2026-01-06", "1234.5")
	p.exec(t, `INSERT INTO prices (asset_definition_id, priced_on, value, currency, record_method,
		estimate_base_id, estimate_coefficient, recorded_at)
		VALUES ($1, '2026-01-06', 1851.7512345678, 'JPY', 'automatic', $2, 1.5, now())`, estimated, fund)
	p.exec(t, `INSERT INTO prices (asset_definition_id, priced_on, value, currency, record_method, recorded_at)
		VALUES ($1, '2026-01-06', 123.45, 'USD', 'manual', now())`, usStock)
	p.exec(t, `INSERT INTO prices (target_currency, priced_on, value, currency, record_method, recorded_at)
		VALUES ('USD', '2026-01-05', 152.3, 'JPY', 'manual', now())`)
	p.insertPrice(t, unitFund, "2026-01-04", "12345")

	body := p.show(t)
	// The fund in the bank: 12.5 × 1234.5 = 15431.25. The fund in the
	// broker: 0.00412345 × 1234.5 = 5.0904990… The estimated fund:
	// 2 × 1851.7512345678 = 3703.5024691356. The yen: 50000 × 1. The
	// unpriced fund sits between the fund and the yen, in the order of the
	// asset definition id. The US stock: 123.45 USD × 152.3 = 18801.435 yen
	// of one unit, and 3.25 × 18801.435 = 61104.66375. Its price date is the
	// date of the price, not of the rate. The unit fund: 12345 / 10000 =
	// 1.2345 yen of one unit, and 100000 × 1.2345 = 123450.
	checkTable(t, body, "holdings", [][]string{
		{"Example Bank", "Example Fund（EXF）", "12.5", "1234.5", "15,431円", heldOnLabel + "2026-01-07", pricedOnLabel + "2026-01-06"},
		{"Example Bank", "Example Unpriced Fund（EXU）", "7", "", "", heldOnLabel + "2026-01-05", ""},
		{"Example Bank", "Example Yen（JPY）", "50000", "1", "50,000円", heldOnLabel + "2026-01-05", ""},
		{"Example Broker", "Example Fund（EXF）", "0.00412345", "1234.5", "5円", heldOnLabel + "2026-01-05", pricedOnLabel + "2026-01-06"},
		{"Example Broker", "Example Estimated Fund（EXE）", "2", "1851.7512345678 推定", "3,704円", heldOnLabel + "2026-01-06", pricedOnLabel + "2026-01-06"},
		{"Example Broker", "Example US Stock（EXUS）", "3.25", "18801.435", "61,105円", heldOnLabel + "2026-01-05", pricedOnLabel + "2026-01-06"},
		{"Example Broker", "Example Unit Fund（EXUF）", "100000", "1.2345", "123,450円", heldOnLabel + "2026-01-05", pricedOnLabel + "2026-01-04"},
	})
	_, table, _ := strings.Cut(body, ` id="holdings"`)
	table, _, _ = strings.Cut(table, "</table>")
	if got := strings.Count(table, "推定"); got != 1 {
		t.Errorf("holdings = %q, want 推定 once", table)
	}
	if !strings.Contains(table, `<thead role="rowgroup" class="max-sm:sr-only">`) {
		t.Errorf("holdings = %q, want the header hidden below sm", table)
	}
}

func TestDashboard_TodayInJapanTime(t *testing.T) {
	p := newDashboardPage(t)
	account := p.insertAccount(t, "Example Bank")
	fund := p.insertAsset(t, "Example Fund", "EXF")
	p.insertHolding(t, account, fund, "1999-12-01", "1")
	for on, value := range map[string]string{
		"1999-12-01": "100", "1999-12-02": "110", "1999-12-31": "150",
		"2000-01-01": "170", "2000-01-02": "200",
	} {
		p.insertPrice(t, fund, on, value)
	}

	synctest.Test(t, func(t *testing.T) {
		// The clock of the bubble starts at 2000-01-01 00:00 UTC.
		time.Sleep(14*time.Hour + 59*time.Minute)
		body := p.show(t)
		if !strings.Contains(body, "今日（2000-01-01）") {
			t.Errorf("at 14:59 UTC: body = %q, want today 2000-01-01", body)
		}
		// 170 - 150 and 170 - 100.
		checkChanges(t, body, "170円", "1999-12-31", "+20円", "1999-12-01", "+70円")

		time.Sleep(time.Minute)
		body = p.show(t)
		if !strings.Contains(body, "今日（2000-01-02）") {
			t.Errorf("at 15:00 UTC: body = %q, want today 2000-01-02", body)
		}
		// 200 - 170 and 200 - 110.
		checkChanges(t, body, "200円", "2000-01-01", "+30円", "1999-12-02", "+90円")
	})
}

func TestDashboard_TotalAndChanges(t *testing.T) {
	p := newDashboardPage(t)
	account := p.insertAccount(t, "Example Bank")
	fund := p.insertAsset(t, "Example Fund", "EXF")
	stock := p.insertAsset(t, "Example Stock", "EXS")
	p.insertHolding(t, account, fund, "1999-12-20", "10")
	p.insertHolding(t, account, fund, "2000-01-30", "12")
	p.insertPrice(t, fund, "1999-12-20", "100.4")
	p.insertPrice(t, fund, "2000-01-31", "99.6")
	p.insertHolding(t, account, stock, "1999-12-01", "3")
	p.insertHolding(t, account, stock, "2000-01-31", "3")
	p.insertPrice(t, stock, "1999-12-01", "1000.5")
	p.insertPrice(t, stock, "2000-01-31", "1500")

	// 2000-01-31 00:00 UTC is 2000-01-31 09:00 in Japan time.
	at := 30 * 24 * time.Hour
	// Today: 12 × 99.6 + 3 × 1500 = 5695.2. The day before:
	// 12 × 100.4 + 3 × 1000.5 = 4206.3. A month before, the 31st of
	// December: 10 × 100.4 + 3 × 1000.5 = 4005.5.
	checkChanges(t, p.showAt(t, at), "5,695円", "2000-01-30", "+1,489円", "1999-12-31", "+1,690円")

	// A holding record on the day before changes only the change from the day
	// before: 12 × 100.4 + 4 × 1000.5 = 5206.8, and 5695.2 - 5206.8 = 488.4.
	p.insertHolding(t, account, stock, "2000-01-30", "4")
	checkChanges(t, p.showAt(t, at), "5,695円", "2000-01-30", "+488円", "1999-12-31", "+1,690円")

	// A smaller total gives a negative change: 12 × 99.6 + 3 × 600 = 2995.2,
	// 2995.2 - 5206.8 = -2211.6, and 2995.2 - 4005.5 = -1010.3.
	p.exec(t, `UPDATE prices SET value = 600 WHERE asset_definition_id = $1 AND priced_on = '2000-01-31'`, stock)
	checkChanges(t, p.showAt(t, at), "2,995円", "2000-01-30", "-2,212円", "1999-12-31", "-1,010円")
}

func TestDashboard_ChangeNotAvailable(t *testing.T) {
	p := newDashboardPage(t)
	account := p.insertAccount(t, "Example Bank")
	fund := p.insertAsset(t, "Example Fund", "EXF")
	p.insertHolding(t, account, fund, "1999-12-31", "2")
	p.insertPrice(t, fund, "1999-12-31", "100")
	p.insertPrice(t, fund, "2000-01-01", "150")

	// Today is 2000-01-01. A month before, 1999-12-01, has no holding record.
	body := p.showAt(t, 0)
	checkChanges(t, body, "300円", "1999-12-31", "+100円", "1999-12-01", notAvailable)
	if strings.Contains(shown(t, body, "change-month-before"), "円") {
		t.Errorf("change-month-before = %q, want no amount", shown(t, body, "change-month-before"))
	}
}

func TestDashboard_SameQueriesForAnyNumber(t *testing.T) {
	p := newDashboardPage(t)
	// The empty page does not depend on the clock. It runs outside a
	// synctest bubble, so that the bubble does not open the connections that
	// the statements below reuse.
	before := p.statements.Count()
	if body := p.show(t); strings.Contains(body, "trend-data") {
		t.Errorf("body = %q, want no data of the trend", body)
	}
	empty := p.statements.Count() - before
	// count answers GET / on the clock of a synctest bubble, which starts at
	// 2000-01-01 00:00 UTC, 2000-01-01 in Japan time. It returns the number
	// of statements, and checks that the page has the data of the trend.
	count := func() int64 {
		t.Helper()
		var n int64
		synctest.Test(t, func(t *testing.T) {
			before := p.statements.Count()
			body := p.show(t)
			n = p.statements.Count() - before
			if !strings.Contains(body, "trend-data") {
				t.Errorf("body = %q, want the data of the trend", body)
			}
		})
		return n
	}
	// One record of today gives one day of the trend.
	first := p.insertAccount(t, "Example Bank")
	firstFund := p.insertAsset(t, "Example Fund", "EXF")
	p.insertHolding(t, first, firstFund, "2000-01-01", "1")
	p.insertPrice(t, firstFund, "2000-01-01", "100")
	one := count()
	// Without a holding record, the trend reads only the oldest holding
	// record, and skips the holdings and the two queries of the prices of
	// the period.
	if one-empty != 3 {
		t.Errorf("GET / sent %d statements for 1 account, and %d for none, want 3 more", one, empty)
	}
	// Records from 1999-11-01 give the whole month from 1999-12-01, 32 days.
	for i := range 4 {
		account := p.insertAccount(t, fmt.Sprintf("Example Bank %d", i))
		for j := range 2 {
			fund := p.insertAsset(t, fmt.Sprintf("Example Fund %d-%d", i, j), fmt.Sprintf("EXF%d%d", i, j))
			p.insertHolding(t, account, fund, "1999-11-01", "1")
			p.insertPrice(t, fund, "1999-11-01", "100")
		}
	}
	if many := count(); many != one {
		t.Errorf("GET / sent %d statements for 5 accounts, 9 assets, and 32 days, and %d for 1 of each, want the same", many, one)
	}
}

// periodTargets are the targets of the three periods of the trend.
var periodTargets = []string{"/?period=1m", "/?period=1y", "/?period=all"}

// newPeriodPage returns the dashboard with holding records from 1998-06-01,
// more than a year before 2000-01-01, the first day of a synctest bubble in
// Japan time. The total of 2000-01-01 is 2 × 150 = 300.
func newPeriodPage(t *testing.T) *dashboardPage {
	t.Helper()
	p := newDashboardPage(t)
	account := p.insertAccount(t, "Example Bank")
	fund := p.insertAsset(t, "Example Fund", "EXF")
	p.insertHolding(t, account, fund, "1998-06-01", "2")
	p.insertPrice(t, fund, "1998-06-01", "100")
	p.insertPrice(t, fund, "1999-12-15", "150")
	return p
}

// showTargets answers GET of each target on the first day of a synctest
// bubble, 2000-01-01 in Japan time, and returns the bodies and the number of
// statements of each target.
func (p *dashboardPage) showTargets(t *testing.T, targets []string) ([]string, []int64) {
	t.Helper()
	bodies := make([]string, len(targets))
	statements := make([]int64, len(targets))
	synctest.Test(t, func(t *testing.T) {
		for i, target := range targets {
			before := p.statements.Count()
			bodies[i] = p.showTarget(t, target)
			statements[i] = p.statements.Count() - before
		}
	})
	return bodies, statements
}

// withoutTrend returns body without the trend section.
func withoutTrend(t *testing.T, body string) string {
	t.Helper()
	before, rest, ok := strings.Cut(body, `<section aria-labelledby="trend-heading"`)
	if !ok {
		t.Fatalf("body = %q, want the trend section", body)
	}
	_, after, _ := strings.Cut(rest, "</section>")
	return before + after
}

func TestDashboard_TrendPeriods(t *testing.T) {
	p := newPeriodPage(t)
	bodies, _ := p.showTargets(t, periodTargets)
	// A month before 2000-01-01 is 1999-12-01, and the same day of the year
	// before is 1999-01-01. The whole period starts on the oldest holding
	// record.
	tests := []struct {
		heading string
		first   string
		days    int
	}{
		{heading: "1か月の推移", first: "1999-12-01", days: 32},
		{heading: "1年の推移", first: "1999-01-01", days: 366},
		{heading: "全期間の推移", first: "1998-06-01", days: 580},
	}
	for i, tt := range tests {
		target, body := periodTargets[i], bodies[i]
		if got := shown(t, body, "trend-heading"); got != tt.heading {
			t.Errorf("GET %s: heading of the trend = %q, want %q", target, got, tt.heading)
		}
		rows := trendData(t, body)
		var dates []string
		for _, r := range rows {
			if len(dates) == 0 || dates[len(dates)-1] != r.Date {
				dates = append(dates, r.Date)
			}
		}
		if len(dates) == 0 {
			t.Fatalf("GET %s: no day in the data of the trend, want %d days from %s to 2000-01-01", target, tt.days, tt.first)
		}
		if len(dates) != tt.days || dates[0] != tt.first || dates[len(dates)-1] != "2000-01-01" {
			t.Errorf("GET %s: %d days from %s to %s, want %d days from %s to 2000-01-01",
				target, len(dates), dates[0], dates[len(dates)-1], tt.days, tt.first)
		}
	}
}

func TestDashboard_TrendPeriodFallsBackToMonth(t *testing.T) {
	p := newPeriodPage(t)
	targets := []string{"/?period=1m", "/", "/?period=", "/?period=x", "/?period=1M"}
	bodies, _ := p.showTargets(t, targets)
	for i, body := range bodies[1:] {
		if body != bodies[0] {
			t.Errorf("GET %s = %q, want the page of GET %s, %q", targets[i+1], body, targets[0], bodies[0])
		}
	}
}

func TestDashboard_TrendPeriodLinks(t *testing.T) {
	p := newPeriodPage(t)
	bodies, _ := p.showTargets(t, periodTargets)
	link := regexp.MustCompile(`<a [^>]*href="([^"]*)"[^>]*>`)
	for i, body := range bodies {
		_, nav, ok := strings.Cut(body, `<nav aria-label="推移の期間"`)
		if !ok {
			t.Fatalf("GET %s = %q, want the links of the periods", periodTargets[i], body)
		}
		nav, _, _ = strings.Cut(nav, "</nav>")
		var hrefs, current []string
		for _, m := range link.FindAllStringSubmatch(nav, -1) {
			hrefs = append(hrefs, html.UnescapeString(m[1]))
			if strings.Contains(m[0], ` aria-current="true"`) {
				current = append(current, html.UnescapeString(m[1]))
			}
		}
		if !slices.Equal(hrefs, periodTargets) {
			t.Errorf("GET %s: links = %q, want %q", periodTargets[i], hrefs, periodTargets)
		}
		if want := []string{periodTargets[i]}; !slices.Equal(current, want) {
			t.Errorf("GET %s: links with aria-current = %q, want %q", periodTargets[i], current, want)
		}
	}
}

func TestDashboard_TrendPeriodChangesOnlyTrend(t *testing.T) {
	p := newPeriodPage(t)
	bodies, statements := p.showTargets(t, periodTargets)
	for i, body := range bodies {
		if got := total(t, body); got != "300円" {
			t.Errorf("GET %s: total = %q, want 300円", periodTargets[i], got)
		}
		checkTable(t, body, "holdings", [][]string{
			{"Example Bank", "Example Fund（EXF）", "2", "150", "300円", heldOnLabel + "1998-06-01", pricedOnLabel + "1999-12-15"},
		})
		// The warning on the old holding record, the total, the allocation,
		// and the holdings table are the same outside the trend section.
		if got, want := withoutTrend(t, body), withoutTrend(t, bodies[0]); got != want {
			t.Errorf("GET %s without the trend = %q, want the page of GET %s without the trend, %q", periodTargets[i], got, periodTargets[0], want)
		}
		if statements[i] != statements[0] {
			t.Errorf("GET %s sent %d statements, and GET %s sent %d, want the same", periodTargets[i], statements[i], periodTargets[0], statements[0])
		}
	}
	if !strings.Contains(bodies[0], `id="warnings"`) {
		t.Errorf("body = %q, want the warning on the old holding record", bodies[0])
	}
}

func TestDashboard_DatabaseError(t *testing.T) {
	p := newDashboardPage(t)
	p.db.Close()
	rec := httptest.NewRecorder()
	p.handler.Show(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "sql") {
		t.Errorf("GET / = %d, %q, want %d and no cause", rec.Code, rec.Body, http.StatusInternalServerError)
	}
}

func TestSignedYen(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"0", "0円"},
		{"0.49", "0円"},
		{"-0.49", "0円"},
		{"0.5", "+1円"},
		{"1234.5", "+1,235円"},
		{"-1234.5", "-1,235円"},
		{"-1234.4", "-1,234円"},
	} {
		if got := signedYen(decimal.RequireFromString(tc.in)); got != tc.want {
			t.Errorf("signedYen(%s) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestYen(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"0", "0円"},
		{"0.49", "0円"},
		{"0.5", "1円"},
		{"999.5", "1,000円"},
		{"123456", "123,456円"},
		{"1234567.5", "1,234,568円"},
		{"1234567.4999", "1,234,567円"},
		{"-1234.5", "-1,235円"},
	} {
		if got := yen(decimal.RequireFromString(tc.in)); got != tc.want {
			t.Errorf("yen(%s) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestPercent(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"0", "0.0%"},
		{"0.04", "0.0%"},
		{"0.05", "0.1%"},
		{"12.25", "12.3%"},
		{"12.3499", "12.3%"},
		{"64.2857142857142857", "64.3%"},
		{"100", "100.0%"},
	} {
		if got := percent(decimal.RequireFromString(tc.in)); got != tc.want {
			t.Errorf("percent(%s) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
