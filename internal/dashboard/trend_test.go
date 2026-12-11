package dashboard

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mkuri/p-switch/internal/asset"
)

// showTrend saves the records of three days and answers GET / on 2000-01-03
// in Japan time. The month starts on 1999-12-03, and the oldest holding record
// on 2000-01-01 bounds it.
func showTrend(t *testing.T) string {
	t.Helper()
	p := newDashboardPage(t)
	bank := p.insertAccount(t, "Example Bank")
	broker := p.insertAccount(t, "Example Broker")
	fund := p.insertAsset(t, "Example Fund", "EXF")
	stock := p.insertAsset(t, "Example Stock", "EXS")
	bond := p.insertAssetOfKind(t, "Example Bond", "EXB", asset.KindBond)
	coin := p.insertAssetOfKind(t, "Example Coin", "EXC", asset.KindCrypto)
	unpriced := p.insertAssetOfKind(t, "Example Unpriced", "EXU", asset.KindOther)
	p.insertHolding(t, bank, fund, "2000-01-01", "2")
	p.insertHolding(t, bank, stock, "2000-01-01", "1")
	p.insertHolding(t, bank, bond, "2000-01-01", "1")
	p.insertHolding(t, broker, coin, "2000-01-02", "0.5")
	p.insertHolding(t, broker, unpriced, "2000-01-01", "7")
	p.insertPrice(t, fund, "2000-01-01", "100.1")
	p.insertPrice(t, fund, "2000-01-02", "150.25")
	p.insertPrice(t, stock, "2000-01-01", "0.3")
	p.insertPrice(t, bond, "2000-01-01", "1000")
	p.insertPrice(t, coin, "2000-01-01", "333.3")
	return p.showAt(t, 2*24*time.Hour)
}

// rawTrendRow is one row of the JSON of the trend, with the value as written.
type rawTrendRow struct {
	Date  string          `json:"date"`
	Kind  string          `json:"kind"`
	Value json.RawMessage `json:"value"`
}

// trendData returns the rows of the JSON of the trend in body.
func trendData(t *testing.T, body string) []rawTrendRow {
	t.Helper()
	_, rest, ok := strings.Cut(body, `<script type="application/json" id="trend-data">`)
	if !ok {
		t.Fatalf("body = %q, want the data of the trend", body)
	}
	data, _, _ := strings.Cut(rest, "</script>")
	var rows []rawTrendRow
	if err := json.Unmarshal([]byte(data), &rows); err != nil {
		t.Fatalf("data of the trend %q: %v", data, err)
	}
	return rows
}

func TestDashboard_TrendData(t *testing.T) {
	// The stock kind on 2000-01-01: 2 × 100.1 + 1 × 0.3 = 200.5, which
	// rounds once to 201. Each value would round down, to 200 and 0. On
	// 2000-01-02: 2 × 150.25 + 0.3 = 300.8. The coin from 2000-01-02:
	// 0.5 × 333.3 = 166.65. The unpriced asset is in no kind. The prices of
	// 2000-01-02 hold on 2000-01-03.
	values := map[string]map[asset.Kind]string{
		"2000-01-01": {asset.KindStock: "201", asset.KindBond: "1000"},
		"2000-01-02": {asset.KindStock: "301", asset.KindBond: "1000", asset.KindCrypto: "167"},
		"2000-01-03": {asset.KindStock: "301", asset.KindBond: "1000", asset.KindCrypto: "167"},
	}
	var want []rawTrendRow
	for _, day := range []string{"2000-01-01", "2000-01-02", "2000-01-03"} {
		for _, k := range asset.Kinds {
			value := values[day][k]
			if value == "" {
				value = "0"
			}
			want = append(want, rawTrendRow{Date: day, Kind: k.Label(), Value: json.RawMessage(value)})
		}
	}
	got := trendData(t, showTrend(t))
	equal := func(a, b rawTrendRow) bool {
		return a.Date == b.Date && a.Kind == b.Kind && string(a.Value) == string(b.Value)
	}
	if !slices.EqualFunc(got, want, equal) {
		t.Errorf("data of the trend = %s, want %s", rowsString(got), rowsString(want))
	}
}

// rowsString returns the rows for a message of a failed test.
func rowsString(rows []rawTrendRow) string {
	var b strings.Builder
	for _, r := range rows {
		b.WriteString("\n" + r.Date + " " + r.Kind + " " + string(r.Value))
	}
	return b.String()
}

func TestDashboard_TrendChartLoadsOnlyStaticScripts(t *testing.T) {
	body := showTrend(t)
	if got, want := strings.Count(body, "<script"), strings.Count(body, "</script>"); got != want {
		t.Fatalf("body has %d script start tags and %d end tags, want the same", got, want)
	}
	var sources []string
	for _, m := range regexp.MustCompile(`(?s)(<script[^>]*>)(.*?)</script>`).FindAllStringSubmatch(body, -1) {
		tag, content := m[1], m[2]
		if regexp.MustCompile(`^<script type="application/json" id="(trend-data|kind-colors|allocation-(asset|account|kind)-data)">$`).MatchString(tag) {
			continue
		}
		src := regexp.MustCompile(`^<script defer src="([^"]*)">$`).FindStringSubmatch(tag)
		if src == nil || content != "" {
			t.Errorf("script %q with %q, want the data of a chart or an empty script with defer and src only", tag, content)
			continue
		}
		sources = append(sources, src[1])
	}
	if want := []string{"/static/d3.min.js", "/static/plot.umd.min.js", "/static/trend-chart.js", "/static/allocation-chart.js"}; !slices.Equal(sources, want) {
		t.Errorf("sources of the scripts = %q, want %q", sources, want)
	}
	for _, unwanted := range []string{"http://", "https://"} {
		if strings.Contains(body, unwanted) {
			t.Errorf("body = %q, want no %q", body, unwanted)
		}
	}
}

func TestDashboard_TrendSectionAfterTotal(t *testing.T) {
	body := showTrend(t)
	if !strings.Contains(body, needsScript) {
		t.Errorf("body = %q, want %q", body, needsScript)
	}
	// The total, the allocation, and the holdings table stay. 201 + 1000 + 167
	// is the total of 2000-01-03, 300.8 + 1000 + 166.65 = 1467.45.
	if got := total(t, body); got != "1,467円" {
		t.Errorf("total = %q, want 1,467円", got)
	}
	order := []string{`id="total-heading"`, `id="trend-heading"`, `id="trend-chart"`, `id="allocation-heading"`, `id="holdings"`}
	last := -1
	for _, id := range order {
		i := strings.Index(body, id)
		if i <= last {
			t.Fatalf("body = %q, want the elements in the order %q", body, order)
		}
		last = i
	}
	_, chart, _ := strings.Cut(body, `id="trend-chart"`)
	chart, _, _ = strings.Cut(chart, "</div>")
	if !strings.Contains(chart, needsScript) {
		t.Errorf("chart area = %q, want %q in it", chart, needsScript)
	}
}
