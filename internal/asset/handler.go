package asset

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

// Handler answers the requests for the account pages and the asset
// definition pages.
type Handler struct {
	service   *Service
	list      *template.Template
	form      *template.Template
	assets    *template.Template
	assetForm *template.Template
}

// NewHandler parses the templates of the account pages and the asset
// definition pages, which read and write db. It panics when a template is wrong, so only the process that serves the
// pages calls it.
func NewHandler(db *sql.DB) *Handler {
	return &Handler{
		service:   NewService(NewStore(db)),
		list:      page.MustParse(templates, "templates/accounts.html"),
		form:      page.MustParse(templates, "templates/account_form.html"),
		assets:    page.MustParse(templates, "templates/assets.html"),
		assetForm: page.MustParse(templates, "templates/asset_form.html"),
	}
}

// Routes adds the routes of the account pages and the asset definition pages
// to mux.
func (h *Handler) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /accounts", h.List)
	mux.HandleFunc("GET /accounts/new", h.New)
	mux.HandleFunc("POST /accounts", h.Create)
	mux.HandleFunc("GET /accounts/{id}/edit", h.Edit)
	mux.HandleFunc("POST /accounts/{id}", h.Update)
	mux.HandleFunc("POST /accounts/{id}/not-in-use", h.NotInUse)
	mux.HandleFunc("POST /accounts/{id}/in-use", h.InUse)
	mux.HandleFunc("POST /accounts/{id}/delete", h.Delete)
	mux.HandleFunc("GET /assets", h.ListAssets)
	mux.HandleFunc("GET /assets/new", h.NewAsset)
	mux.HandleFunc("POST /assets", h.CreateAsset)
}

// formData is the data of the template of the account form.
type formData struct {
	Title   string
	Action  string
	Name    string
	Method  string
	Methods []UpdateMethod
	Errors  FieldErrors
}

// List answers GET /accounts with the list of the accounts.
func (h *Handler) List(w http.ResponseWriter, r *http.Request) {
	accounts, err := h.service.Accounts(r.Context())
	if err != nil {
		serverError(w, err)
		return
	}
	page.Render(w, h.list, accounts)
}

// New answers GET /accounts/new with an empty form.
func (h *Handler) New(w http.ResponseWriter, _ *http.Request) {
	page.Render(w, h.form, formData{Title: "口座を登録する", Action: "/accounts", Methods: UpdateMethods})
}

// Create answers POST /accounts. It saves the account and redirects to the
// list, or answers 422 with the form and the wrong fields.
func (h *Handler) Create(w http.ResponseWriter, r *http.Request) {
	in := input(r)
	errs, err := h.service.Register(r.Context(), in)
	if err != nil {
		serverError(w, err)
		return
	}
	if errs != nil {
		h.renderErrors(w, formData{Title: "口座を登録する", Action: "/accounts"}, in, errs)
		return
	}
	http.Redirect(w, r, "/accounts", http.StatusSeeOther)
}

// Edit answers GET /accounts/{id}/edit with the form of the account.
func (h *Handler) Edit(w http.ResponseWriter, r *http.Request) {
	id, ok := accountID(w, r)
	if !ok {
		return
	}
	a, err := h.service.Account(r.Context(), id)
	if errors.Is(err, ErrNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		serverError(w, err)
		return
	}
	page.Render(w, h.form, formData{
		Title: "口座を編集する", Action: editAction(id),
		Name: a.Name, Method: string(a.UpdateMethod), Methods: UpdateMethods,
	})
}

// Update answers POST /accounts/{id}. It saves the account and redirects to
// the list, or answers 422 with the form and the wrong fields.
func (h *Handler) Update(w http.ResponseWriter, r *http.Request) {
	id, ok := accountID(w, r)
	if !ok {
		return
	}
	in := input(r)
	errs, err := h.service.Edit(r.Context(), id, in)
	if errors.Is(err, ErrNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		serverError(w, err)
		return
	}
	if errs != nil {
		h.renderErrors(w, formData{Title: "口座を編集する", Action: editAction(id)}, in, errs)
		return
	}
	http.Redirect(w, r, "/accounts", http.StatusSeeOther)
}

// NotInUse answers POST /accounts/{id}/not-in-use. It marks the account as
// not in use and redirects to the list.
func (h *Handler) NotInUse(w http.ResponseWriter, r *http.Request) {
	h.act(w, r, func(id int64) error { return h.service.SetInUse(r.Context(), id, false) })
}

// InUse answers POST /accounts/{id}/in-use. It marks the account as in use
// and redirects to the list.
func (h *Handler) InUse(w http.ResponseWriter, r *http.Request) {
	h.act(w, r, func(id int64) error { return h.service.SetInUse(r.Context(), id, true) })
}

// Delete answers POST /accounts/{id}/delete. It removes the account and
// redirects to the list.
func (h *Handler) Delete(w http.ResponseWriter, r *http.Request) {
	h.act(w, r, func(id int64) error { return h.service.Delete(r.Context(), id) })
}

// act runs action on the id of the path and redirects to the list. It answers
// 404 when no account has the id.
func (h *Handler) act(w http.ResponseWriter, r *http.Request, action func(id int64) error) {
	id, ok := accountID(w, r)
	if !ok {
		return
	}
	err := action(id)
	if errors.Is(err, ErrNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		serverError(w, err)
		return
	}
	http.Redirect(w, r, "/accounts", http.StatusSeeOther)
}

// renderErrors answers 422 with the form, the entered values, and errs.
func (h *Handler) renderErrors(w http.ResponseWriter, data formData, in AccountInput, errs FieldErrors) {
	data.Name, data.Method, data.Methods, data.Errors = in.Name, in.UpdateMethod, UpdateMethods, errs
	page.RenderStatus(w, h.form, http.StatusUnprocessableEntity, data)
}

func input(r *http.Request) AccountInput {
	return AccountInput{Name: r.PostFormValue(FieldName), UpdateMethod: r.PostFormValue(FieldUpdateMethod)}
}

func editAction(id int64) string {
	return "/accounts/" + strconv.FormatInt(id, 10)
}

// accountID reads the id of the path. It answers 404 when the id is not a
// positive number.
func accountID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		http.NotFound(w, r)
		return 0, false
	}
	return id, true
}

// assetFormData is the data of the template of the asset definition form.
type assetFormData struct {
	Input        AssetInput
	Kinds        []Kind
	PriceMethods []PriceMethod
	Currencies   []Currency
	Sources      []Source
	Errors       FieldErrors
}

func newAssetFormData(in AssetInput, errs FieldErrors) assetFormData {
	return assetFormData{
		Input: in, Kinds: Kinds, PriceMethods: PriceMethods,
		Currencies: Currencies, Sources: Sources, Errors: errs,
	}
}

// ListAssets answers GET /assets with the list of the asset definitions.
func (h *Handler) ListAssets(w http.ResponseWriter, r *http.Request) {
	defs, err := h.service.AssetDefinitions(r.Context())
	if err != nil {
		serverError(w, err)
		return
	}
	page.Render(w, h.assets, defs)
}

// NewAsset answers GET /assets/new with an empty form.
func (h *Handler) NewAsset(w http.ResponseWriter, _ *http.Request) {
	page.Render(w, h.assetForm, newAssetFormData(AssetInput{}, nil))
}

// CreateAsset answers POST /assets. It saves the asset definition and
// redirects to the list, or answers 422 with the form, the entered values, and
// the wrong fields.
func (h *Handler) CreateAsset(w http.ResponseWriter, r *http.Request) {
	in := AssetInput{
		Name:        r.PostFormValue(FieldName),
		Code:        r.PostFormValue(FieldCode),
		Kind:        r.PostFormValue(FieldKind),
		PriceMethod: r.PostFormValue(FieldPriceMethod),
		Currency:    r.PostFormValue(FieldCurrency),
		Source:      r.PostFormValue(FieldSource),
	}
	errs, err := h.service.RegisterAsset(r.Context(), in)
	if err != nil {
		serverError(w, err)
		return
	}
	if errs != nil {
		page.RenderStatus(w, h.assetForm, http.StatusUnprocessableEntity, newAssetFormData(in, errs))
		return
	}
	http.Redirect(w, r, "/assets", http.StatusSeeOther)
}

func serverError(w http.ResponseWriter, err error) {
	slog.Error("serve the asset pages", "error", err)
	http.Error(w, "internal server error", http.StatusInternalServerError)
}
