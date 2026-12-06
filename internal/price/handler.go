package price

import (
	"database/sql"
	"embed"
	"errors"
	"html/template"
	"log/slog"
	"net/http"
	"strconv"
	"time"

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
	mux.HandleFunc("POST /assets/{id}/prices", h.SavePrice)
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

// assetPricesData is the data of the template of the prices of an asset.
type assetPricesData struct {
	AssetPrices
	// Today is the day in Japan time, at midnight in UTC. It is the latest
	// date of the form.
	Today  time.Time
	Input  PriceInput
	Posted bool
	Errors FieldErrors
}

// AssetPrices answers GET /assets/{id}/prices with every price of the asset
// and the price form, with the date of today in Japan time.
func (h *Handler) AssetPrices(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	now := today()
	h.renderPrices(w, r, http.StatusOK, id, now, PriceInput{Date: now.Format(time.DateOnly)}, nil)
}

// SavePrice answers POST /assets/{id}/prices. It saves the price of manual
// entry and redirects to the prices of the asset. It checks the asset (404),
// then the body (400), then the fields (422, with the entered values).
func (h *Handler) SavePrice(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	// The save checks the asset again under a lock.
	_, err := h.service.Asset(r.Context(), id)
	if errors.Is(err, ErrNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		serverError(w, err)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	in := PriceInput{Date: r.PostForm.Get(FieldDate), Value: r.PostForm.Get(FieldValue)}
	// One day for the check and the form, also at the change of the day.
	now := today()
	errs, err := h.service.SaveManual(r.Context(), id, in, now)
	if errors.Is(err, ErrNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		serverError(w, err)
		return
	}
	if errs != nil {
		h.renderPrices(w, r, http.StatusUnprocessableEntity, id, now, in, errs)
		return
	}
	http.Redirect(w, r, "/assets/"+strconv.FormatInt(id, 10)+"/prices", http.StatusSeeOther)
}

// pathID returns the id in the path. It answers 404 and returns false when
// the id is not a positive integer.
func pathID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		http.NotFound(w, r)
		return 0, false
	}
	return id, true
}

// renderPrices answers status with every price of the asset with id and the
// price form with the values of in and errs. today is the latest date of the
// form.
func (h *Handler) renderPrices(w http.ResponseWriter, r *http.Request, status int, id int64, today time.Time, in PriceInput, errs FieldErrors) {
	ap, err := h.service.AssetPrices(r.Context(), id)
	if errors.Is(err, ErrNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		serverError(w, err)
		return
	}
	data := assetPricesData{AssetPrices: ap, Today: today, Input: in, Posted: r.Method == http.MethodPost, Errors: errs}
	page.RenderStatus(w, h.assetPrices, status, data)
}

// serverError logs err and answers 500 without the cause.
func serverError(w http.ResponseWriter, err error) {
	slog.Error("serve a price page", "error", err)
	http.Error(w, "internal server error", http.StatusInternalServerError)
}
