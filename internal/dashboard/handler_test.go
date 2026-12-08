package dashboard

import (
	"context"
	"crypto/rand"
	"database/sql"
	"fmt"
	"html"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"github.com/mkuri/p-switch/internal/asset"
	"github.com/mkuri/p-switch/internal/core/database"
	"github.com/mkuri/p-switch/internal/core/database/databasetest"
	"github.com/mkuri/p-switch/internal/price"
	"github.com/mkuri/p-switch/internal/valuation"
)

const (
	noRecord     = "まだ保有記録がありません。"
	leftOutText  = "次の資産は、価格か為替がないため合計に入っていません。"
	notAvailable = "出せません（その日以前の保有記録がありません）"
)

// countingTracer counts the queries that the database receives.
type countingTracer struct {
	n atomic.Int64
}

func (c *countingTracer) TraceQueryStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryStartData) context.Context {
	c.n.Add(1)
	return ctx
}

func (c *countingTracer) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

// dashboardPage is the dashboard on a migrated PostgreSQL, and the number of
// queries that the database received.
type dashboardPage struct {
	db         *sql.DB
	handler    *Handler
	statements *countingTracer
}

func newDashboardPage(t *testing.T) *dashboardPage {
	t.Helper()
	tracer := &countingTracer{}
	db, err := database.OpenTraced(databasetest.StartMigrated(t, rand.Text()), 10*time.Second, tracer)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	valuations := valuation.NewService(asset.NewService(asset.NewStore(db)), price.NewService(price.NewStore(db)))
	return &dashboardPage{db: db, handler: NewHandler(valuations), statements: tracer}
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
	return p.insertID(t, `INSERT INTO asset_definitions
		(name, code, kind, price_method, price_currency, is_estimate)
		VALUES ($1, $2, 'stock', 'manual', 'JPY', false) RETURNING id`, name, code)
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

// show answers GET /, checks the status 200, and returns the body.
func (p *dashboardPage) show(t *testing.T) string {
	t.Helper()
	rec := httptest.NewRecorder()
	p.handler.Show(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET / = %d, want %d:\n%s", rec.Code, http.StatusOK, rec.Body)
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
	if strings.Contains(body, leftOutText) {
		t.Errorf("body = %q, want no %q", body, leftOutText)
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
	if want := "Example &lt;Broker&gt;: Example Unpriced Fund（<code>EXU</code>）"; !strings.Contains(list, want) {
		t.Errorf("list = %q, want %q in it", list, want)
	}
	if strings.Contains(list, "Example Fund（") || strings.Contains(body, noRecord) {
		t.Errorf("body = %q, want only the unpriced fund in the list, and holding records", body)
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
	before := p.statements.n.Load()
	p.show(t)
	empty := p.statements.n.Load() - before
	for i := range 4 {
		account := p.insertAccount(t, fmt.Sprintf("Example Bank %d", i))
		for j := range 2 {
			fund := p.insertAsset(t, fmt.Sprintf("Example Fund %d-%d", i, j), fmt.Sprintf("EXF%d%d", i, j))
			p.insertHolding(t, account, fund, "2000-01-01", "1")
			p.insertPrice(t, fund, "2000-01-01", "100")
		}
	}
	before = p.statements.n.Load()
	p.show(t)
	many := p.statements.n.Load() - before
	if many != empty {
		t.Errorf("GET / sent %d statements for 4 accounts and 8 assets, and %d for none, want the same", many, empty)
	}
	// Three days, each with one query of the holdings and two of the prices.
	if many != 9 {
		t.Errorf("GET / sent %d statements, want 9", many)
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
