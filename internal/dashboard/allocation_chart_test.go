package dashboard

import (
	"encoding/json"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/mkuri/p-switch/internal/asset"
)

const needsScriptForAllocation = "配分の図を出すには、JavaScriptが要ります。"

// rawChartItem is one item of the JSON of an allocation chart, with the
// numbers as written.
type rawChartItem struct {
	Name  string          `json:"name"`
	Code  string          `json:"code"`
	Value json.RawMessage `json:"value"`
	Share json.RawMessage `json:"share"`
	Color string          `json:"color"`
}

// chartData returns the items of the JSON of the allocation chart of the
// table id in body.
func chartData(t *testing.T, body, id string) []rawChartItem {
	t.Helper()
	_, rest, ok := strings.Cut(body, `<script type="application/json" id="`+id+`-data">`)
	if !ok {
		t.Fatalf("body = %q, want the data of the chart of %s", body, id)
	}
	data, _, _ := strings.Cut(rest, "</script>")
	var items []rawChartItem
	if err := json.Unmarshal([]byte(data), &items); err != nil {
		t.Fatalf("data of the chart of %s %q: %v", id, data, err)
	}
	return items
}

// showAllocation saves the records of the test of the allocation, whose
// shares are not round, and answers GET /.
func showAllocation(t *testing.T) string {
	t.Helper()
	p := newDashboardPage(t)
	bank := p.insertAccount(t, "Example Bank")
	broker := p.insertAccount(t, "Example Broker")
	fund := p.insertAsset(t, "Example Fund", "EXF")
	stock := p.insertAsset(t, "Example Stock", "EXS")
	bond := p.insertAssetOfKind(t, "Example Bond", "EXB", asset.KindBond)
	coin := p.insertAssetOfKind(t, "Example Coin", "EXC", asset.KindCrypto)
	p.insertHolding(t, bank, fund, "2026-01-05", "2")
	p.insertHolding(t, bank, bond, "2026-01-05", "1")
	p.insertHolding(t, broker, fund, "2026-01-05", "1")
	p.insertHolding(t, broker, stock, "2026-01-05", "3.5")
	p.insertHolding(t, broker, coin, "2026-01-05", "0.25")
	p.insertPrice(t, fund, "2026-01-05", "1500.4")
	p.insertPrice(t, stock, "2026-01-05", "50")
	p.insertPrice(t, bond, "2026-01-05", "1000")
	p.insertPrice(t, coin, "2026-01-05", "3333.3")
	return p.show(t)
}

func TestDashboard_AllocationChartDataMatchesTable(t *testing.T) {
	body := showAllocation(t)
	// The values are 4501.2 for the fund, 175 for the stock, 1000 for the
	// bond, and 833.325 for the coin. The total is 6509.525, so the shares
	// are 69.15%, 2.69%, 15.36%, and 12.80%.
	checkTable(t, body, "allocation-asset", [][]string{
		{"Example Fund（EXF）", "4,501円", "69.1%"},
		{"Example Bond（EXB）", "1,000円", "15.4%"},
		{"Example Coin（EXC）", "833円", "12.8%"},
		{"Example Stock（EXS）", "175円", "2.7%"},
	})
	for _, id := range []string{"allocation-asset", "allocation-account", "allocation-kind"} {
		rows := tableRows(t, body, id)
		items := chartData(t, body, id)
		if len(items) != len(rows) {
			t.Errorf("%s: %d items in the chart, want %d as in the table", id, len(items), len(rows))
			continue
		}
		for i, it := range items {
			name := it.Name
			if it.Code != "" {
				name += "（" + it.Code + "）"
			}
			value, share := string(it.Value), string(it.Share)
			if !regexp.MustCompile(`^[0-9]+$`).MatchString(value) {
				t.Errorf("%s: value %s, want an integer of yen", id, value)
			}
			if !regexp.MustCompile(`^[0-9]+\.[0-9]$`).MatchString(share) {
				t.Errorf("%s: share %s, want a number with one decimal place", id, share)
			}
			if got, want := []string{name, value, share + "%"}, []string{rows[i][0], strings.ReplaceAll(strings.TrimSuffix(rows[i][1], "円"), ",", ""), rows[i][2]}; !slices.Equal(got, want) {
				t.Errorf("%s: item %d of the chart = %q, want %q as in the table", id, i, got, want)
			}
		}
	}
}

func TestDashboard_AllocationChartAreaBesideEachTable(t *testing.T) {
	body := showAllocation(t)
	for _, id := range []string{"allocation-asset", "allocation-account", "allocation-kind"} {
		_, card, ok := strings.Cut(body, `id="`+id+`-chart"`)
		if !ok {
			t.Fatalf("body = %q, want the chart area of %s", body, id)
		}
		// The chart area is in the card of the table, before the table.
		card, _, _ = strings.Cut(card, `id="`+id+`"`)
		if strings.Contains(card, "</table>") || strings.Contains(card, "<h3") {
			t.Errorf("chart area of %s = %q, want it in the card of its table", id, card)
		}
		area, _, _ := strings.Cut(card, "</div>")
		if !strings.Contains(area, needsScriptForAllocation) {
			t.Errorf("chart area of %s = %q, want %q in it", id, area, needsScriptForAllocation)
		}
	}
	if !strings.Contains(body, `<script defer src="/static/allocation-chart.js"></script>`) {
		t.Errorf("body = %q, want the script of the allocation charts", body)
	}
}

func TestDashboard_AllocationChartLoadsPlotOnce(t *testing.T) {
	body := showAllocation(t)
	// The trend and the allocation charts share one copy of D3 and Plot. The
	// script of the charts comes after Plot, as defer keeps the order.
	for _, src := range []string{"/static/d3.min.js", "/static/plot.umd.min.js", "/static/allocation-chart.js"} {
		if got := strings.Count(body, `src="`+src+`"`); got != 1 {
			t.Errorf("body loads %s %d times, want once", src, got)
		}
	}
	if strings.Index(body, "/static/plot.umd.min.js") > strings.Index(body, "/static/allocation-chart.js") {
		t.Errorf("body = %q, want Plot before the script of the allocation charts", body)
	}
}

func TestDashboard_KindColorsForEveryKind(t *testing.T) {
	// The page has a value only in three asset kinds, and holds the colors of
	// every asset kind in the order of asset.Kinds, so that a kind has the
	// same color whichever kinds have a value.
	body := showAllocation(t)
	_, rest, ok := strings.Cut(body, `<script type="application/json" id="kind-colors">`)
	if !ok {
		t.Fatalf("body = %q, want the colors of the asset kinds", body)
	}
	data, _, _ := strings.Cut(rest, "</script>")
	var got []kindColor
	if err := json.Unmarshal([]byte(data), &got); err != nil {
		t.Fatalf("colors of the asset kinds %q: %v", data, err)
	}
	var want []kindColor
	for _, k := range asset.Kinds {
		want = append(want, kindColor{Kind: k.Label(), Variable: "--color-kind-" + string(k)})
	}
	if !slices.Equal(got, want) {
		t.Errorf("colors of the asset kinds = %v, want %v", got, want)
	}
}

// rowSquares returns the CSS variables of the squares of the rows of the
// table id in body, in the order of the rows.
func rowSquares(t *testing.T, body, id string) []string {
	t.Helper()
	_, table, ok := strings.Cut(body, ` id="`+id+`"`)
	if !ok {
		t.Fatalf("body = %q, want the table %s", body, id)
	}
	table, _, _ = strings.Cut(table, "</table>")
	var squares []string
	for _, tr := range strings.Split(table, "<tr>")[2:] {
		m := regexp.MustCompile(`^<td[^>]*><span class="legend-square" style="background-color: var\((--[a-z0-9-]+)\)" aria-hidden="true"></span>`).FindStringSubmatch(tr)
		if m == nil {
			t.Errorf("%s: row %q, want a square at its start", id, tr)
			continue
		}
		squares = append(squares, m[1])
	}
	return squares
}

func TestDashboard_AllocationRowSquaresMatchChartColors(t *testing.T) {
	body := showAllocation(t)
	want := map[string][]string{
		// The views by asset and by account take the colors in the order of
		// the table.
		"allocation-asset":   {"--color-series-1", "--color-series-2", "--color-series-3", "--color-series-4"},
		"allocation-account": {"--color-series-1", "--color-series-2"},
		// The view by asset kind takes the color of each kind.
		"allocation-kind": {"--color-kind-stock", "--color-kind-bond", "--color-kind-crypto"},
	}
	for _, id := range []string{"allocation-asset", "allocation-account", "allocation-kind"} {
		var colors []string
		for _, it := range chartData(t, body, id) {
			colors = append(colors, it.Color)
		}
		if got := rowSquares(t, body, id); !slices.Equal(got, colors) {
			t.Errorf("%s: squares of the rows = %q, want the colors of the JSON %q", id, got, colors)
		}
		if !slices.Equal(colors, want[id]) {
			t.Errorf("%s: colors of the JSON = %q, want %q", id, colors, want[id])
		}
	}
}

func TestSeriesVariable_StartsAgainAfterEight(t *testing.T) {
	for i, want := range map[int]string{0: "--color-series-1", 7: "--color-series-8", 8: "--color-series-1", 9: "--color-series-2"} {
		if got := seriesVariable(i); got != want {
			t.Errorf("seriesVariable(%d) = %q, want %q", i, got, want)
		}
	}
}

func TestInputCSS_HasColorOfEachKind(t *testing.T) {
	data, err := os.ReadFile("../core/page/input.css")
	if err != nil {
		t.Fatal(err)
	}
	block := regexp.MustCompile(`(?s)@theme static \{(.*?)\n\}`).FindStringSubmatch(string(data))
	if block == nil {
		t.Fatal("input.css has no @theme static block")
	}
	var got []string
	for _, m := range regexp.MustCompile(`--color-kind-([a-z]+):\s*#[0-9a-f]{6};`).FindAllStringSubmatch(block[1], -1) {
		got = append(got, m[1])
	}
	var want []string
	for _, k := range asset.Kinds {
		want = append(want, string(k))
	}
	if !slices.Equal(got, want) {
		t.Errorf("colors of the asset kinds in input.css = %q, want %q in the order of asset.Kinds", got, want)
	}
	var series []string
	for _, m := range regexp.MustCompile(`--color-series-([0-9]+):\s*#[0-9a-f]{6};`).FindAllStringSubmatch(block[1], -1) {
		series = append(series, m[1])
	}
	if want := []string{"1", "2", "3", "4", "5", "6", "7", "8"}; !slices.Equal(series, want) {
		t.Errorf("colors of the items in input.css = %q, want %q", series, want)
	}
}

func TestDashboard_NoItemNoAllocationChart(t *testing.T) {
	p := newDashboardPage(t)
	account := p.insertAccount(t, "Example Bank")
	unpriced := p.insertAsset(t, "Example Unpriced Fund", "EXU")
	p.insertHolding(t, account, unpriced, "2026-01-05", "7")

	body := p.show(t)
	for _, unwanted := range []string{"allocation-asset-data", "allocation-account-data", "allocation-kind-data", "allocation-chart.js", needsScriptForAllocation} {
		if strings.Contains(body, unwanted) {
			t.Errorf("body = %q, want no %q", body, unwanted)
		}
	}
	if strings.Contains(body, `id="allocation-`) {
		t.Errorf("body = %q, want no chart area of the allocation", body)
	}
}
