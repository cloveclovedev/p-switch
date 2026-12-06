package price

import (
	"database/sql"
	"embed"
	"errors"
	"html/template"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/mkuri/p-switch/internal/core/page"
)

//go:embed templates
var templates embed.FS

// Handler answers the requests for the price pages.
type Handler struct {
	service     *Service
	assets      *template.Template
	assetPrices *template.Template
}

// NewHandler parses the templates of the price pages, which read db. It
// panics when a template is wrong, so only the process that serves the pages
// calls it.
func NewHandler(db *sql.DB) *Handler {
	return &Handler{
		service:     NewService(NewStore(db)),
		assets:      page.MustParse(templates, "templates/prices.html"),
		assetPrices: page.MustParse(templates, "templates/asset_prices.html"),
	}
}

// Routes adds the routes of the price pages to mux.
func (h *Handler) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /prices", h.Assets)
	mux.HandleFunc("GET /assets/{id}/prices", h.AssetPrices)
}

// assetsData is the data of the template of the list of the assets.
type assetsData struct {
	Assets []Asset
}

// Assets answers GET /prices with every asset definition except the price
// method fixed.
func (h *Handler) Assets(w http.ResponseWriter, r *http.Request) {
	assets, err := h.service.Assets(r.Context())
	if err != nil {
		serverError(w, err)
		return
	}
	page.Render(w, h.assets, assetsData{Assets: assets})
}

// AssetPrices answers GET /assets/{id}/prices with every price of the asset.
func (h *Handler) AssetPrices(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		http.NotFound(w, r)
		return
	}
	ap, err := h.service.AssetPrices(r.Context(), id)
	if errors.Is(err, ErrNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		serverError(w, err)
		return
	}
	page.Render(w, h.assetPrices, ap)
}

// serverError logs err and answers 500 without the cause.
func serverError(w http.ResponseWriter, err error) {
	slog.Error("serve a price page", "error", err)
	http.Error(w, "internal server error", http.StatusInternalServerError)
}
