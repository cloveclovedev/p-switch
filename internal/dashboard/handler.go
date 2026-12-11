// Package dashboard shows the dashboard.
package dashboard

import (
	"cmp"
	"embed"
	"encoding/json"
	"html/template"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/shopspring/decimal"

	"github.com/mkuri/p-switch/internal/asset"
	"github.com/mkuri/p-switch/internal/core/page"
	"github.com/mkuri/p-switch/internal/valuation"
)

//go:embed templates
var templates embed.FS

// Handler answers the requests for the dashboard.
type Handler struct {
	valuations *valuation.Service
	warnings   *Service
	dashboard  *template.Template
}

// NewHandler parses the templates of the dashboard, which reads the valuation
// of today from valuations and the warnings from warnings. It panics when a
// template is wrong, so only the process that serves the dashboard calls it.
func NewHandler(valuations *valuation.Service, warnings *Service) *Handler {
	return &Handler{
		valuations: valuations,
		warnings:   warnings,
		dashboard:  page.MustParse(templates, "templates/dashboard.html"),
	}
}

// oldHoldingRecord is a warning on an account whose newest holding record is
// old, as the dashboard shows it.
type oldHoldingRecord struct {
	AccountName string
	// HeldOn is the date of the newest holding record, as YYYY-MM-DD.
	HeldOn string
}

// oldPrice is a warning on an asset whose newest saved price is old, as the
// dashboard shows it.
type oldPrice struct {
	AssetName string
	AssetCode string
	// PricedOn is the date of the newest saved price, as YYYY-MM-DD.
	PricedOn string
}

// oldCoefficient is a warning on an estimated asset whose coefficient is old,
// as the dashboard shows it.
type oldCoefficient struct {
	AssetName string
	AssetCode string
	// ChangedOn is the date of the last change of the coefficient, as
	// YYYY-MM-DD.
	ChangedOn string
}

// leftOut is one asset that is not in the total, as the dashboard shows it.
type leftOut struct {
	AccountName string
	AssetName   string
	AssetCode   string
}

// change is the change of the total from an earlier day, as the dashboard
// shows it.
type change struct {
	// From is the earlier day, as YYYY-MM-DD.
	From string
	// Amount is the change in yen with its sign. It is empty when Available
	// is false.
	Amount    string
	Available bool
	// Direction is "increase" or "decrease" by the sign of Amount. It is
	// empty when Amount has no sign or Available is false.
	Direction string
}

// item is one item of an allocation, as the dashboard shows it.
type item struct {
	Name string
	// Code is the code of the asset in the view by asset. It is empty in the
	// other views.
	Code string
	// Value is the value in yen.
	Value string
	// Share is the share of the total, with one decimal place and %.
	Share string
	// Color is the name of the CSS variable of the color of the item, which
	// the square of the row and the segment of the bar share. The template
	// writes it in a style attribute, which html/template filters out for a
	// string. The name comes only from kindVariable and seriesVariable.
	Color template.CSS
}

// chartItem is one item of an allocation, as the bar chart reads it from the
// JSON in the page.
type chartItem struct {
	Name string `json:"name"`
	Code string `json:"code"`
	// Value is the value in yen, rounded to the yen, as a JSON integer.
	Value json.Number `json:"value"`
	// Share is the share of the total with one decimal place, the number
	// that the table shows, as a JSON number.
	Share json.Number `json:"share"`
	// Color is the name of the CSS variable of the color of the segment, the
	// same as the square of the row of the item in the table.
	Color string `json:"color"`
}

// allocationTable is one view of the allocation of today, as the dashboard
// shows it in a table and in a bar of 100%.
type allocationTable struct {
	// ID is the id of the table element. The chart area has the id ID-chart
	// and the JSON of the chart has the id ID-data.
	ID string
	// Heading is the heading of the table, and Column is the heading of the
	// column of the items.
	Heading string
	Column  string
	Items   []item
	// Chart holds the items of the table for the bar, in the same order.
	Chart []chartItem
}

// kindColor is the color of one asset kind in the trend chart, as the trend
// chart reads it from the JSON in the page.
type kindColor struct {
	// Kind is the word of the glossary for the asset kind, as the trend
	// chart names it.
	Kind string `json:"kind"`
	// Variable is the name of the CSS variable of @theme in input.css that
	// holds the color.
	Variable string `json:"variable"`
}

// kindColors returns the colors of the asset kinds, in the order of
// asset.Kinds.
func kindColors() []kindColor {
	var colors []kindColor
	for _, k := range asset.Kinds {
		colors = append(colors, kindColor{Kind: k.Label(), Variable: kindVariable(k)})
	}
	return colors
}

// kindVariable returns the name of the CSS variable of the color of the
// asset kind k.
func kindVariable(k asset.Kind) string {
	return "--color-kind-" + string(k)
}

// seriesColors is the number of the colors of the items in the views by
// asset and by account: the CSS variables --color-series-1 to
// --color-series-8 of @theme.
const seriesColors = 8

// seriesVariable returns the name of the CSS variable of the color of the
// item at index i, from 0, of a view by asset or by account. The 9th item
// starts the list of colors again.
func seriesVariable(i int) string {
	return "--color-series-" + strconv.Itoa(i%seriesColors+1)
}

// kindColorOf returns the color of the item at index i of the view by asset
// kind: the color of the asset kind whose label is the name of the item.
func kindColorOf(it valuation.Item, i int) string {
	for _, k := range asset.Kinds {
		if k.Label() == it.Name {
			return kindVariable(k)
		}
	}
	return seriesVariable(i)
}

// seriesColorOf returns the color of the item at index i of a view by asset
// or by account.
func seriesColorOf(_ valuation.Item, i int) string {
	return seriesVariable(i)
}

// holding is one row of the holdings table, as the dashboard shows it: one
// account and one asset of today.
type holding struct {
	AccountName string
	AssetName   string
	AssetCode   string
	// Quantity is the quantity held, with every digit.
	Quantity string
	// Price is the price in yen of one unit, with every digit, and Value is
	// the value in yen. Both are empty for an asset that is not in the total.
	Price string
	Value string
	// Estimated reports whether Price is an estimated price.
	Estimated bool
	// HeldOn is the date of the holding record, as YYYY-MM-DD.
	HeldOn string
	// PricedOn is the date of the saved price, as YYYY-MM-DD. It is empty for
	// an asset that is not in the total, and for an asset with the price
	// method fixed.
	PricedOn string
}

// trendRow is the value of one asset kind on one day of the trend, as the
// chart reads it from the JSON in the page.
type trendRow struct {
	// Date is the day, as YYYY-MM-DD.
	Date string `json:"date"`
	// Kind is the word of the glossary for the asset kind.
	Kind string `json:"kind"`
	// Value is the value in yen, rounded once to the yen, as a JSON
	// integer.
	Value json.Number `json:"value"`
}

// periodChoice is one period of the trend that the user can choose, as the
// dashboard shows it in a link.
type periodChoice struct {
	// Value is the value of the query parameter period.
	Value  string
	Label  string
	period valuation.Period
}

// periods are the periods of the trend, in the order of the links. The first
// one is the period of a missing, empty, or unknown value.
var periods = []periodChoice{
	{Value: "1m", Label: "1か月", period: valuation.PeriodMonth},
	{Value: "1y", Label: "1年", period: valuation.PeriodYear},
	{Value: "all", Label: "全期間", period: valuation.PeriodAll},
}

// periodOf returns the period of the trend for the value of the query
// parameter period: 1m, 1y, or all. Any other value gives the first of
// periods, one month.
func periodOf(value string) periodChoice {
	for _, p := range periods {
		if p.Value == value {
			return p
		}
	}
	return periods[0]
}

// dashboardData is the data of the template of the dashboard.
type dashboardData struct {
	// OldHoldingRecords are the warnings on the accounts whose newest holding
	// record is old.
	OldHoldingRecords []oldHoldingRecord
	// OldPrices are the warnings on the assets whose newest saved price is
	// old.
	OldPrices []oldPrice
	// OldCoefficients are the warnings on the estimated assets whose
	// coefficient is old.
	OldCoefficients []oldCoefficient
	// On is the day of the valuation, as YYYY-MM-DD.
	On string
	// Total is the total of the valuation in yen, as the dashboard shows it.
	Total           string
	FromDayBefore   change
	FromMonthBefore change
	LeftOut         []leftOut
	HasRecord       bool
	// Allocation holds the tables of the allocation by asset, by account,
	// and by asset kind. It is empty when no asset is in the total.
	Allocation []allocationTable
	// Holdings are the rows of the holdings table, the assets that are not
	// in the total included.
	Holdings []holding
	// Trend holds the rows of the chart of the trend of Period, one for each
	// day and asset kind. It is empty when the period has no day.
	Trend []trendRow
	// Period is the chosen period of the trend, and Periods are all the
	// periods that the user can choose.
	Period  periodChoice
	Periods []periodChoice
	// KindColors are the colors of the asset kinds that the trend chart
	// uses. The page holds them when it holds the trend chart.
	KindColors []kindColor
}

// Show answers GET / with the dashboard: the warnings first, when there is
// one, then the total of today, and the changes from the day before and from
// a month before, the assets that are not in the total, the links of the
// periods and the data of the chart of the trend of the chosen period, the
// allocation of today by asset, by account,
// and by asset kind, and the holdings table of today. The warnings and the
// trend use the day of the valuation as today, so that the page shows one
// day. The warnings take the assets held today from the valuation. The query
// parameter period chooses the period of the trend, as periodOf reads it;
// only the trend depends on it. It reads only the saved data.
func (h *Handler) Show(w http.ResponseWriter, r *http.Request) {
	v, err := h.valuations.Today(r.Context())
	if err != nil {
		slog.Error("serve the dashboard", "error", err)
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}
	old, err := h.warnings.OldHoldingRecords(r.Context(), v.On)
	if err != nil {
		slog.Error("serve the dashboard", "error", err)
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}
	held := heldIn(v.Valuation)
	oldPrices, err := h.warnings.OldPrices(r.Context(), v.On, held)
	if err != nil {
		slog.Error("serve the dashboard", "error", err)
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}
	oldCoefficients, err := h.warnings.OldCoefficients(r.Context(), v.On, held)
	if err != nil {
		slog.Error("serve the dashboard", "error", err)
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}
	period := periodOf(r.URL.Query().Get("period"))
	trend, err := h.valuations.TrendUntil(r.Context(), period.period, v.On)
	if err != nil {
		slog.Error("serve the dashboard", "error", err)
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}
	data := dashboardData{
		On:              v.On.Format(time.DateOnly),
		Total:           yen(v.Total),
		FromDayBefore:   changeOf(v.FromDayBefore),
		FromMonthBefore: changeOf(v.FromMonthBefore),
		HasRecord:       v.HasRecord,
		Period:          period,
		Periods:         periods,
	}
	if len(v.Allocation.ByAsset) > 0 {
		data.Allocation = []allocationTable{
			{ID: "allocation-asset", Heading: "資産ごと", Column: "資産", Items: itemsOf(v.Allocation.ByAsset, seriesColorOf), Chart: chartItemsOf(v.Allocation.ByAsset, seriesColorOf)},
			{ID: "allocation-account", Heading: "口座ごと", Column: "口座", Items: itemsOf(v.Allocation.ByAccount, seriesColorOf), Chart: chartItemsOf(v.Allocation.ByAccount, seriesColorOf)},
			{ID: "allocation-kind", Heading: "資産の種類ごと", Column: "資産の種類", Items: itemsOf(v.Allocation.ByKind, kindColorOf), Chart: chartItemsOf(v.Allocation.ByKind, kindColorOf)},
		}
	}
	for _, p := range v.LeftOut {
		data.LeftOut = append(data.LeftOut, leftOut{AccountName: p.AccountName, AssetName: p.AssetName, AssetCode: p.AssetCode})
	}
	for _, o := range old {
		data.OldHoldingRecords = append(data.OldHoldingRecords, oldHoldingRecord{AccountName: o.AccountName, HeldOn: o.HeldOn.Format(time.DateOnly)})
	}
	for _, o := range oldPrices {
		data.OldPrices = append(data.OldPrices, oldPrice{AssetName: o.AssetName, AssetCode: o.AssetCode, PricedOn: o.PricedOn.Format(time.DateOnly)})
	}
	for _, o := range oldCoefficients {
		data.OldCoefficients = append(data.OldCoefficients, oldCoefficient{AssetName: o.AssetName, AssetCode: o.AssetCode, ChangedOn: o.ChangedOn.Format(time.DateOnly)})
	}
	data.Holdings = holdingsOf(v.Valuation)
	data.Trend = trendRowsOf(trend)
	if len(data.Trend) > 0 {
		data.KindColors = kindColors()
	}
	page.Render(w, h.dashboard, data)
}

// heldIn returns a function that reports whether an account holds the asset
// with the id in v: whether v has a position of the asset, in the total or
// left out of the total. A quantity of 0 gives no position.
func heldIn(v valuation.Valuation) func(id int64) bool {
	held := map[int64]bool{}
	for _, p := range v.Positions {
		held[p.AssetID] = true
	}
	for _, p := range v.LeftOut {
		held[p.AssetID] = true
	}
	return func(id int64) bool { return held[id] }
}

// holdingsOf returns the rows of the holdings table of v: the positions in
// the total and the positions left out of the total, in the order of the
// account id and then the asset definition id.
func holdingsOf(v valuation.Valuation) []holding {
	type position struct {
		valuation.Position
		inTotal bool
	}
	var positions []position
	for _, p := range v.Positions {
		positions = append(positions, position{Position: p, inTotal: true})
	}
	for _, p := range v.LeftOut {
		positions = append(positions, position{Position: p})
	}
	slices.SortFunc(positions, func(a, b position) int {
		return cmp.Or(cmp.Compare(a.AccountID, b.AccountID), cmp.Compare(a.AssetID, b.AssetID))
	})
	var rows []holding
	for _, p := range positions {
		row := holding{
			AccountName: p.AccountName,
			AssetName:   p.AssetName,
			AssetCode:   p.AssetCode,
			Quantity:    p.Quantity.String(),
			HeldOn:      p.HeldOn.Format(time.DateOnly),
		}
		if p.inTotal {
			row.Price = p.Price.Value.String()
			row.Value = yen(p.Value)
			row.Estimated = p.Price.Estimated
			if !p.Price.On.IsZero() {
				row.PricedOn = p.Price.On.Format(time.DateOnly)
			}
		}
		rows = append(rows, row)
	}
	return rows
}

// trendRowsOf returns the rows of the chart of the trend days: for each day,
// the oldest first, one row for each asset kind in the order of asset.Kinds.
// Each value is rounded once to the yen, so the rows of a day can add up to a
// sum that differs from the rounded total by a few yen.
func trendRowsOf(days []valuation.DayTotal) []trendRow {
	var rows []trendRow
	for _, d := range days {
		on := d.On.Format(time.DateOnly)
		for _, k := range d.ByKind {
			rows = append(rows, trendRow{Date: on, Kind: k.Kind.Label(), Value: json.Number(k.Value.Round(0).String())})
		}
	}
	return rows
}

// itemsOf returns the items of an allocation as the dashboard shows them, in
// the same order, each with the color that colorOf gives for it and its index.
func itemsOf(items []valuation.Item, colorOf func(valuation.Item, int) string) []item {
	var shown []item
	for i, it := range items {
		shown = append(shown, item{Name: it.Name, Code: it.Code, Value: yen(it.Value), Share: percent(it.Share), Color: template.CSS(colorOf(it, i))})
	}
	return shown
}

// chartItemsOf returns the items of an allocation as the bar reads them, in
// the same order, each with the color that colorOf gives for it and its
// index. The value and the share are rounded as the table shows them, so
// that the bar and the table give the same numbers.
func chartItemsOf(items []valuation.Item, colorOf func(valuation.Item, int) string) []chartItem {
	var shown []chartItem
	for i, it := range items {
		shown = append(shown, chartItem{Name: it.Name, Code: it.Code, Value: json.Number(it.Value.Round(0).String()), Share: json.Number(it.Share.StringFixed(1)), Color: colorOf(it, i)})
	}
	return shown
}

// percent returns the share d for display: rounded to one decimal place, half
// away from zero, with % at the end. A share is not negative, so the rounding
// is half up.
func percent(d decimal.Decimal) string {
	return d.StringFixed(1) + "%"
}

// changeOf returns the change c as the dashboard shows it. The direction
// follows the sign of the amount rounded to the yen, as signedYen shows it, so
// that an amount shown as 0円 has no direction.
func changeOf(c valuation.Change) change {
	shown := change{From: c.From.Format(time.DateOnly), Available: c.Available}
	if c.Available {
		shown.Amount = signedYen(c.Amount)
		switch c.Amount.Round(0).Sign() {
		case 1:
			shown.Direction = "increase"
		case -1:
			shown.Direction = "decrease"
		}
	}
	return shown
}

// signedYen returns the amount d in yen for display as yen does, with + in
// front when the rounded amount is positive. A rounded amount of 0 has no
// sign.
func signedYen(d decimal.Decimal) string {
	rounded := d.Round(0)
	if rounded.IsPositive() {
		return "+" + yen(rounded)
	}
	return yen(rounded)
}

// yen returns the amount d in yen for display: rounded to the yen, half away
// from zero, with a comma every three digits, and 円 at the end. A negative
// amount keeps its - in front.
func yen(d decimal.Decimal) string {
	digits := d.Round(0).String()
	sign := ""
	if rest, ok := strings.CutPrefix(digits, "-"); ok {
		sign, digits = "-", rest
	}
	var b strings.Builder
	for i, c := range digits {
		if i > 0 && (len(digits)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(c)
	}
	return sign + b.String() + "円"
}
