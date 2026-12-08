package dashboard

import (
	"crypto/rand"
	"database/sql"
	"net/http"
	"net/http/httptest"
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
	noRecord    = "まだ保有記録がありません。"
	leftOutText = "次の資産は、価格がないため合計に入っていません。"
)

// dashboardPage is the dashboard on a migrated PostgreSQL.
type dashboardPage struct {
	db      *sql.DB
	handler *Handler
}

func newDashboardPage(t *testing.T) *dashboardPage {
	t.Helper()
	db, err := database.Open(databasetest.StartMigrated(t, rand.Text()), 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	valuations := valuation.NewService(asset.NewService(asset.NewStore(db)), price.NewService(price.NewStore(db)))
	return &dashboardPage{db: db, handler: NewHandler(valuations)}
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

// total returns the total that body shows.
func total(t *testing.T, body string) string {
	t.Helper()
	_, rest, ok := strings.Cut(body, `<p id="total" `)
	if !ok {
		t.Fatalf("body = %q, want the total", body)
	}
	_, rest, _ = strings.Cut(rest, ">")
	got, _, _ := strings.Cut(rest, "<")
	return got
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
	if !strings.Contains(body, "今日（"+time.Now().In(time.FixedZone("JST", 9*60*60)).Format(time.DateOnly)+"）") {
		t.Errorf("body = %q, want the date of today in Japan time", body)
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
	p.insertHolding(t, account, fund, "2000-01-01", "1")
	p.insertPrice(t, fund, "2000-01-01", "100")
	p.insertPrice(t, fund, "2000-01-02", "200")

	synctest.Test(t, func(t *testing.T) {
		// The clock of the bubble starts at 2000-01-01 00:00 UTC.
		time.Sleep(14*time.Hour + 59*time.Minute)
		body := p.show(t)
		if got := total(t, body); got != "100円" || !strings.Contains(body, "今日（2000-01-01）") {
			t.Errorf("at 14:59 UTC: total = %q, body = %q, want 100円 on 2000-01-01", got, body)
		}

		time.Sleep(time.Minute)
		body = p.show(t)
		if got := total(t, body); got != "200円" || !strings.Contains(body, "今日（2000-01-02）") {
			t.Errorf("at 15:00 UTC: total = %q, body = %q, want 200円 on 2000-01-02", got, body)
		}
	})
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
