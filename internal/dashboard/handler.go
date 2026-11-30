// Package dashboard shows the dashboard.
package dashboard

import (
	"embed"
	"net/http"

	"github.com/mkuri/p-switch/internal/core/page"
)

//go:embed templates
var templates embed.FS

var dashboardPage = page.MustParse(templates, "templates/dashboard.html")

// Show answers GET / with the dashboard. It reads no data yet.
func Show(w http.ResponseWriter, _ *http.Request) {
	page.Render(w, dashboardPage, nil)
}
