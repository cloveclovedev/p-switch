// Package dashboard shows the dashboard.
package dashboard

import (
	"embed"
	"html/template"
	"net/http"

	"github.com/mkuri/p-switch/internal/core/page"
)

//go:embed templates
var templates embed.FS

// Handler answers the requests for the dashboard.
type Handler struct {
	dashboard *template.Template
}

// NewHandler parses the templates of the dashboard. It panics when a template
// is wrong, so only the process that serves the dashboard calls it.
func NewHandler() *Handler {
	return &Handler{dashboard: page.MustParse(templates, "templates/dashboard.html")}
}

// Show answers GET / with the dashboard. It reads no data yet.
func (h *Handler) Show(w http.ResponseWriter, _ *http.Request) {
	page.Render(w, h.dashboard, nil)
}
