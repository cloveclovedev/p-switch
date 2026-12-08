// Package dashboard shows the dashboard.
package dashboard

import (
	"embed"
	"html/template"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/shopspring/decimal"

	"github.com/mkuri/p-switch/internal/core/page"
	"github.com/mkuri/p-switch/internal/valuation"
)

//go:embed templates
var templates embed.FS

// Handler answers the requests for the dashboard.
type Handler struct {
	valuations *valuation.Service
	dashboard  *template.Template
}

// NewHandler parses the templates of the dashboard, which reads the valuation
// of today from valuations. It panics when a template is wrong, so only the
// process that serves the dashboard calls it.
func NewHandler(valuations *valuation.Service) *Handler {
	return &Handler{
		valuations: valuations,
		dashboard:  page.MustParse(templates, "templates/dashboard.html"),
	}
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
}

// dashboardData is the data of the template of the dashboard.
type dashboardData struct {
	// On is the day of the valuation, as YYYY-MM-DD.
	On string
	// Total is the total of the valuation in yen, as the dashboard shows it.
	Total           string
	FromDayBefore   change
	FromMonthBefore change
	LeftOut         []leftOut
	HasRecord       bool
}

// Show answers GET / with the dashboard: the total of today first, and the
// changes from the day before and from a month before, and the assets that
// are not in the total. It reads only the saved data.
func (h *Handler) Show(w http.ResponseWriter, r *http.Request) {
	v, err := h.valuations.Today(r.Context())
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
	}
	for _, p := range v.LeftOut {
		data.LeftOut = append(data.LeftOut, leftOut{AccountName: p.AccountName, AssetName: p.AssetName, AssetCode: p.AssetCode})
	}
	page.Render(w, h.dashboard, data)
}

// changeOf returns the change c as the dashboard shows it.
func changeOf(c valuation.Change) change {
	shown := change{From: c.From.Format(time.DateOnly), Available: c.Available}
	if c.Available {
		shown.Amount = signedYen(c.Amount)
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
