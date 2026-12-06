package price

import (
	"crypto/rand"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mkuri/p-switch/internal/core/database"
	"github.com/mkuri/p-switch/internal/core/database/databasetest"
)

// pricePages are the price pages on a migrated PostgreSQL.
type pricePages struct {
	db  *sql.DB
	mux *http.ServeMux
}

func newPricePages(t *testing.T) *pricePages {
	t.Helper()
	db, err := database.Open(databasetest.StartMigrated(t, rand.Text()), 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	mux := http.NewServeMux()
	NewHandler(db).Routes(mux)
	return &pricePages{db: db, mux: mux}
}

// insertAsset saves an asset definition with SQL and returns its id. base is
// the base asset of an asset with the price method estimate, and 0 for the
// other methods.
func (p *pricePages) insertAsset(t *testing.T, name, code string, method PriceMethod, base int64) int64 {
	t.Helper()
	kind, currency := "stock", any(nil)
	var baseID, coefficient, changedOn any
	switch method {
	case PriceFixed:
		kind, currency = "cash", code
	case PriceSource, PriceManual:
		currency = "JPY"
	case PriceEstimate:
		baseID, coefficient, changedOn = base, "0.5", "2026-01-05"
	}
	var source any
	if method == PriceSource {
		source = "yahoo_finance"
	}
	var id int64
	err := p.db.QueryRowContext(t.Context(), `INSERT INTO asset_definitions
		(name, code, kind, price_method, price_currency, price_source,
		estimate_base_id, estimate_coefficient, estimate_coefficient_changed_on, is_estimate)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10) RETURNING id`,
		name, code, kind, method, currency, source, baseID, coefficient, changedOn, method == PriceEstimate).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// exec runs a statement that saves test data.
func (p *pricePages) exec(t *testing.T, query string, args ...any) {
	t.Helper()
	if _, err := p.db.ExecContext(t.Context(), query, args...); err != nil {
		t.Fatal(err)
	}
}

// get answers GET path and returns the response.
func (p *pricePages) get(path string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	p.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	return rec
}

// show answers GET path, checks the status 200, and returns the body.
func (p *pricePages) show(t *testing.T, path string) string {
	t.Helper()
	rec := p.get(path)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s = %d, want %d:\n%s", path, rec.Code, http.StatusOK, rec.Body)
	}
	if got, want := rec.Header().Get("Content-Type"), "text/html; charset=utf-8"; got != want {
		t.Errorf("Content-Type = %q, want %q", got, want)
	}
	return rec.Body.String()
}

func pricesPath(id int64) string {
	return "/assets/" + strconv.FormatInt(id, 10) + "/prices"
}

var rowPattern = regexp.MustCompile(`(?s)<tr role="row" class="border-b max-sm:flex.*?</tr>`)
var tagPattern = regexp.MustCompile(`<[^>]*>`)

// rows returns the cells of each row of the table on body, without the tags.
func rows(body string) [][]string {
	var rows [][]string
	for _, row := range rowPattern.FindAllString(body, -1) {
		parts := strings.Split(row, "</td>")
		var cells []string
		for _, cell := range parts[:len(parts)-1] {
			cells = append(cells, tagPattern.ReplaceAllString(cell, ""))
		}
		rows = append(rows, cells)
	}
	return rows
}

func checkRows(t *testing.T, got, want [][]string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("rows = %q, want %q", got, want)
	}
	for i := range want {
		if !slices.Equal(got[i], want[i]) {
			t.Errorf("row %d = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestPricesPage_ListsAssetsWithoutFixed(t *testing.T) {
	p := newPricePages(t)
	base := p.insertAsset(t, "Example Index Fund", "EXIDX", PriceSource, 0)
	p.insertAsset(t, "Example Yen", "JPY", PriceFixed, 0)
	p.insertAsset(t, "Example Coin", "EXC", PriceExchange, 0)
	estimate := p.insertAsset(t, "Example Estimated Fund", "EXEST", PriceEstimate, base)
	manual := p.insertAsset(t, "Example <Manual> Fund", "EXMAN", PriceManual, 0)

	body := p.show(t, "/prices")
	checkRows(t, rows(body), [][]string{
		{"Example Index Fund", "EXIDX", "価格の情報源", "価格の一覧"},
		{"Example Coin", "EXC", "暗号資産取引所", "価格の一覧"},
		{"Example Estimated Fund", "EXEST", "推定", "価格の一覧"},
		{"Example &lt;Manual&gt; Fund", "EXMAN", "手動入力", "価格の一覧"},
	})
	for _, want := range []string{
		`<a class="underline" href="/prices">価格</a>`,
		`href="` + pricesPath(base) + `"`,
		`href="` + pricesPath(estimate) + `"`,
		`href="` + pricesPath(manual) + `"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("body = %q, want %q in it", body, want)
		}
	}
}

func TestPricesPage_NoAsset(t *testing.T) {
	p := newPricePages(t)
	p.insertAsset(t, "Example Yen", "JPY", PriceFixed, 0)
	body := p.show(t, "/prices")
	if !strings.Contains(body, "まだ価格を持つ資産の定義がありません。") || strings.Contains(body, "<table") {
		t.Errorf("body = %q, want the sentence of no asset and no table", body)
	}
}

func TestAssetPricesPage_ShowsPricesNewestFirst(t *testing.T) {
	p := newPricePages(t)
	base := p.insertAsset(t, "Example Index Fund", "EXIDX", PriceSource, 0)
	fund := p.insertAsset(t, "Example Estimated Fund", "EXEST", PriceEstimate, base)
	other := p.insertAsset(t, "Example Other Fund", "EXOTH", PriceManual, 0)
	// The rows go in out of order, so that the order of id does not decide.
	p.exec(t, `INSERT INTO prices (asset_definition_id, priced_on, value, currency, record_method, recorded_at)
		VALUES ($1, '2026-02-02', 10123.12345678901234567890, 'JPY', 'manual', '2026-02-02 15:30:00Z')`, fund)
	p.exec(t, `INSERT INTO prices (asset_definition_id, priced_on, value, currency, record_method,
		estimate_base_id, estimate_coefficient, recorded_at)
		VALUES ($1, '2026-02-03', 5061.5, 'JPY', 'automatic', $2, 0.50000000000000000001, '2026-02-03 01:05:00Z')`, fund, base)
	p.exec(t, `INSERT INTO prices (asset_definition_id, priced_on, value, currency, record_method, recorded_at)
		VALUES ($1, '2026-01-30', 9876, 'JPY', 'import', '2026-02-01 00:00:00Z')`, fund)
	p.exec(t, `INSERT INTO prices (asset_definition_id, priced_on, value, currency, record_method, source, recorded_at)
		VALUES ($1, '2026-02-03', 20000, 'JPY', 'automatic', 'yahoo_finance', '2026-02-03 01:00:00Z')`, base)
	p.exec(t, `INSERT INTO prices (asset_definition_id, priced_on, value, currency, record_method, recorded_at)
		VALUES ($1, '2026-02-04', 1, 'JPY', 'manual', '2026-02-04 01:00:00Z')`, other)

	body := p.show(t, pricesPath(fund))
	if !strings.Contains(body, "<h1 class=\"wrap-anywhere\">Example Estimated Fundの価格</h1>") || !strings.Contains(body, "<code class=\"wrap-anywhere\">EXEST</code>") {
		t.Errorf("body = %q, want the name and the code of the asset", body)
	}
	checkRows(t, rows(body), [][]string{
		{"2026-02-03", "5061.5", "JPY", "自動取得", "", "Example Index Fund（EXIDX）係数 0.50000000000000000001", "2026-02-03 10:05"},
		{"2026-02-02", "10123.1234567890123456789", "JPY", "手動入力", "", "", "2026-02-03 00:30"},
		{"2026-01-30", "9876", "JPY", "インポート", "", "", "2026-02-01 09:00"},
	})
	if !strings.Contains(body, `href="/prices">価格の一覧に戻る</a>`) {
		t.Errorf("body = %q, want the link back to the list", body)
	}

	checkRows(t, rows(p.show(t, pricesPath(base))), [][]string{
		{"2026-02-03", "20000", "JPY", "自動取得", "yahoo_finance", "", "2026-02-03 10:00"},
	})
}

func TestAssetPricesPage_ValueOfTwentyDecimalPlaces(t *testing.T) {
	p := newPricePages(t)
	asset := p.insertAsset(t, "Example Coin", "EXC", PriceExchange, 0)
	p.exec(t, `INSERT INTO prices (asset_definition_id, priced_on, value, currency, record_method, recorded_at)
		VALUES ($1, '2026-02-02', 0.00000000000000000001, 'JPY', 'manual', now()),
		($1, '2026-02-01', 123456789012.12345678901234567891, 'JPY', 'manual', now())`, asset)

	got := rows(p.show(t, pricesPath(asset)))
	if len(got) != 2 || len(got[0]) != 7 || len(got[1]) != 7 {
		t.Fatalf("rows = %q, want two rows of 7 cells", got)
	}
	if got[0][1] != "0.00000000000000000001" || got[1][1] != "123456789012.12345678901234567891" {
		t.Errorf("values = %q, %q, want every digit", got[0][1], got[1][1])
	}
}

func TestAssetPricesPage_NoPrice(t *testing.T) {
	p := newPricePages(t)
	asset := p.insertAsset(t, "Example Coin", "EXC", PriceExchange, 0)
	body := p.show(t, pricesPath(asset))
	if !strings.Contains(body, "まだ価格がありません。") || strings.Contains(body, "<table") {
		t.Errorf("body = %q, want the sentence of no price and no table", body)
	}
}

func TestAssetPricesPage_NotFound(t *testing.T) {
	p := newPricePages(t)
	fixed := p.insertAsset(t, "Example Yen", "JPY", PriceFixed, 0)
	for _, path := range []string{
		pricesPath(fixed + 1000),
		"/assets/0/prices",
		"/assets/-1/prices",
		"/assets/x/prices",
		"/assets/99999999999999999999/prices",
		pricesPath(fixed),
	} {
		if rec := p.get(path); rec.Code != http.StatusNotFound {
			t.Errorf("GET %s = %d, want %d", path, rec.Code, http.StatusNotFound)
		}
	}
}

func TestPricePages_DatabaseError(t *testing.T) {
	p := newPricePages(t)
	p.db.Close()
	for _, path := range []string{"/prices", "/assets/1/prices"} {
		rec := p.get(path)
		if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "sql") {
			t.Errorf("GET %s = %d, %q, want %d and no cause", path, rec.Code, rec.Body, http.StatusInternalServerError)
		}
	}
}
