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

// dashboardData is the data of the template of the dashboard.
type dashboardData struct {
	// On is the day of the valuation, as YYYY-MM-DD.
	On string
	// Total is the total of the valuation in yen, as the dashboard shows it.
	Total     string
	LeftOut   []leftOut
	HasRecord bool
}

// Show answers GET / with the dashboard: the total of today first, and the
// assets that are not in the total. It reads only the saved data.
func (h *Handler) Show(w http.ResponseWriter, r *http.Request) {
	v, err := h.valuations.Today(r.Context())
	if err != nil {
		slog.Error("serve the dashboard", "error", err)
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}
	data := dashboardData{
		On:        v.On.Format(time.DateOnly),
		Total:     yen(v.Total),
		HasRecord: v.HasRecord,
	}
	for _, p := range v.LeftOut {
		data.LeftOut = append(data.LeftOut, leftOut{AccountName: p.AccountName, AssetName: p.AssetName, AssetCode: p.AssetCode})
	}
	page.Render(w, h.dashboard, data)
}

// yen returns the amount d in yen for display: rounded to the yen, half away
// from zero, with a comma every three digits, and 円 at the end. An amount
// of the valuation is never negative, so the rounding is half up.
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
