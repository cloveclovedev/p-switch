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

	"github.com/mkuri/p-switch/internal/core/japantime"
	"github.com/mkuri/p-switch/internal/core/page"
)

//go:embed templates
var templates embed.FS

// Handler answers the requests for the price pages.
type Handler struct {
	service     *Service
	assets      *template.Template
	assetPrices *template.Template
	priceForm   *template.Template
	confirm     *template.Template
	coefficient *template.Template
}

// NewHandler parses the templates of the price pages, which read db. It
// panics when a template is wrong, so only the process that serves the pages
// calls it.
func NewHandler(db *sql.DB) *Handler {
	return &Handler{
		service:     NewService(NewStore(db)),
		assets:      page.MustParse(templates, "templates/prices.html"),
		assetPrices: page.MustParse(templates, "templates/asset_prices.html"),
		priceForm:   page.MustParse(templates, "templates/price_form.html"),
		confirm:     page.MustParse(templates, "templates/delete_confirm.html"),
		coefficient: page.MustParse(templates, "templates/coefficient.html"),
	}
}

// Routes adds the routes of the price pages to mux.
func (h *Handler) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /prices", h.Assets)
	mux.HandleFunc("GET /assets/{id}/prices", h.AssetPrices)
	mux.HandleFunc("POST /assets/{id}/prices", h.SavePrice)
	mux.HandleFunc("GET /prices/{id}/edit", h.EditPrice)
	mux.HandleFunc("POST /prices/{id}", h.UpdatePrice)
	mux.HandleFunc("GET /prices/{id}/delete", h.ConfirmDeletePrice)
	mux.HandleFunc("POST /prices/{id}/delete", h.DeletePrice)
	mux.HandleFunc("GET /prices/{id}/coefficient", h.Coefficient)
	mux.HandleFunc("POST /prices/{id}/coefficient", h.ApplyCoefficient)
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
	now := japantime.Today()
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
	now := japantime.Today()
	saved, errs, err := h.service.SaveManual(r.Context(), id, in, now)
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
	if saved.Asset.PriceMethod == PriceEstimate {
		http.Redirect(w, r, coefficientPath(saved.Price.ID), http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, pricesPath(id), http.StatusSeeOther)
}

// coefficientPath is the path of the new coefficient from the price with id.
func coefficientPath(id int64) string {
	return pricePath(id) + "/coefficient"
}

// coefficientData is the data of the template of the new coefficient.
type coefficientData struct {
	Proposal
	Errors FieldErrors
}

// Coefficient answers GET /prices/{id}/coefficient with the new coefficient
// from a price of manual entry of an asset with the price method estimate,
// beside the current one. It changes nothing. It answers 404 when no such
// price has the id.
func (h *Handler) Coefficient(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	h.renderCoefficient(w, r, http.StatusOK, id, nil)
}

// ApplyCoefficient answers POST /prices/{id}/coefficient. It saves the posted
// coefficient on the asset definition with the date of today in Japan time,
// and redirects to the prices of the asset. It answers 404 when no price of
// manual entry of an asset with the price method estimate has the id, 400
// for an unreadable body, and 422 for a value that is not a plain number
// greater than 0.
func (h *Handler) ApplyCoefficient(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := r.ParseForm(); err != nil {
		_, err := h.service.Proposal(r.Context(), id)
		if errors.Is(err, ErrNotFound) {
			http.NotFound(w, r)
		} else if err != nil {
			serverError(w, err)
		} else {
			http.Error(w, "bad request", http.StatusBadRequest)
		}
		return
	}
	e, errs, err := h.service.ApplyCoefficient(r.Context(), id, r.PostForm.Get(FieldCoefficient), japantime.Today())
	if errors.Is(err, ErrNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		serverError(w, err)
		return
	}
	if errs != nil {
		h.renderCoefficient(w, r, http.StatusUnprocessableEntity, id, errs)
		return
	}
	http.Redirect(w, r, pricesPath(e.Asset.ID), http.StatusSeeOther)
}

// renderCoefficient answers status with the new coefficient from the price
// with id, and the errors errs.
func (h *Handler) renderCoefficient(w http.ResponseWriter, r *http.Request, status int, id int64, errs FieldErrors) {
	p, err := h.service.Proposal(r.Context(), id)
	if errors.Is(err, ErrNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		serverError(w, err)
		return
	}
	page.RenderStatus(w, h.coefficient, status, coefficientData{Proposal: p, Errors: errs})
}

// pricesPath is the path of the prices of the asset with id.
func pricesPath(id int64) string {
	return "/assets/" + strconv.FormatInt(id, 10) + "/prices"
}

// pricePath is the path of the price with id.
func pricePath(id int64) string {
	return "/prices/" + strconv.FormatInt(id, 10)
}

// priceFormData is the data of the template of the form of a price.
type priceFormData struct {
	AssetPrice
	// Value is the value of the value field.
	Value  string
	Errors FieldErrors
}

// EditPrice answers GET /prices/{id}/edit with the form of the value of a
// price of manual entry. It answers 404 when no price of an asset has the id,
// and 409 when the price has the record method automatic or import.
func (h *Handler) EditPrice(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	ap, err := h.service.Price(r.Context(), id)
	if err == nil && !ap.Price.Editable() {
		err = ErrNotEditable
	}
	if h.priceError(w, r, ap, err, notEditableTitle) {
		return
	}
	page.Render(w, h.priceForm, priceFormData{AssetPrice: ap, Value: ap.Price.Value.String()})
}

// UpdatePrice answers POST /prices/{id}. It saves the value of the price of
// manual entry and redirects to the prices of its asset, or answers 422 with
// the form, the entered value, and the wrong field. It answers 404 when no
// price of an asset has the id, and 409 when the price has the record method
// automatic or import. It checks the price (404, 409) before the body (400).
func (h *Handler) UpdatePrice(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := r.ParseForm(); err != nil {
		ap, err := h.service.Price(r.Context(), id)
		if err == nil && !ap.Price.Editable() {
			err = ErrNotEditable
		}
		if !h.priceError(w, r, ap, err, notEditableTitle) {
			http.Error(w, "bad request", http.StatusBadRequest)
		}
		return
	}
	value := r.PostForm.Get(FieldValue)
	ap, errs, err := h.service.EditPrice(r.Context(), id, value)
	if h.priceError(w, r, ap, err, notEditableTitle) {
		return
	}
	if errs != nil {
		page.RenderStatus(w, h.priceForm, http.StatusUnprocessableEntity, priceFormData{AssetPrice: ap, Value: value, Errors: errs})
		return
	}
	http.Redirect(w, r, pricesPath(ap.Asset.ID), http.StatusSeeOther)
}

// ConfirmDeletePrice answers GET /prices/{id}/delete with the confirmation
// page of the delete of a price of manual entry. It deletes nothing. It
// answers 404 when no price of an asset has the id, and 409 when the price
// has the record method automatic or import.
func (h *Handler) ConfirmDeletePrice(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	ap, err := h.service.Price(r.Context(), id)
	if err == nil && !ap.Price.Editable() {
		err = ErrNotEditable
	}
	if h.priceError(w, r, ap, err, notDeletableTitle) {
		return
	}
	page.Render(w, h.confirm, deleteData{
		Title: "価格を削除する", AssetPrice: ap, Action: pricePath(id) + "/delete", Back: pricesPath(ap.Asset.ID),
	})
}

// DeletePrice answers POST /prices/{id}/delete. It removes the price of
// manual entry and redirects to the prices of its asset. It answers 404 when
// no price of an asset has the id, and 409 when the price has the record
// method automatic or import.
func (h *Handler) DeletePrice(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	ap, err := h.service.DeletePrice(r.Context(), id)
	if h.priceError(w, r, ap, err, notDeletableTitle) {
		return
	}
	http.Redirect(w, r, pricesPath(ap.Asset.ID), http.StatusSeeOther)
}

const (
	notEditableTitle  = "価格を編集できません"
	notDeletableTitle = "価格を削除できません"
)

// notManualMessage is the reason why a page cannot edit or delete a price of
// automatic retrieval or import.
const notManualMessage = "この価格は記録方法が自動取得かインポートなので、画面から編集も削除もできません。手動入力の価格だけを編集し、削除できます。"

// deleteData is the data of the template of the confirmation page of the
// delete of a price, and of the page that refuses a change of a price.
type deleteData struct {
	Title string
	AssetPrice
	// Action is the path of the POST that deletes.
	Action string
	// Back is the path of the prices of the asset.
	Back string
	// Refusal is the reason why the price cannot be changed. When it is set,
	// the page shows it in place of the form.
	Refusal string
}

// priceError answers err of the price ap and reports whether it answered: 404
// for ErrNotFound, 409 with the page title, the price, and the reason for
// ErrNotEditable, and 500 for another error.
func (h *Handler) priceError(w http.ResponseWriter, r *http.Request, ap AssetPrice, err error, title string) bool {
	switch {
	case err == nil:
		return false
	case errors.Is(err, ErrNotFound):
		http.NotFound(w, r)
	case errors.Is(err, ErrNotEditable):
		page.RenderStatus(w, h.confirm, http.StatusConflict, deleteData{
			Title: title, AssetPrice: ap, Refusal: notManualMessage, Back: pricesPath(ap.Asset.ID),
		})
	default:
		serverError(w, err)
	}
	return true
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
