package asset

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

// Handler answers the requests for the account pages, the asset definition
// pages, and the holdings pages.
type Handler struct {
	service   *Service
	list      *template.Template
	form      *template.Template
	assets    *template.Template
	assetForm *template.Template
	confirm   *template.Template
	manual    *template.Template
	holdings  *template.Template
}

// NewHandler parses the templates of the account pages, the asset definition
// pages, and the holdings pages, which read and write db. It panics when a template is wrong, so only the process that serves the
// pages calls it.
func NewHandler(db *sql.DB) *Handler {
	return &Handler{
		service:   NewService(NewStore(db)),
		list:      page.MustParse(templates, "templates/accounts.html"),
		form:      page.MustParse(templates, "templates/account_form.html"),
		assets:    page.MustParse(templates, "templates/assets.html"),
		assetForm: page.MustParse(templates, "templates/asset_form.html"),
		confirm:   page.MustParse(templates, "templates/delete_confirm.html"),
		manual:    page.MustParse(templates, "templates/manual_entry.html"),
		holdings:  page.MustParse(templates, "templates/account_holdings.html"),
	}
}

// Routes adds the routes of the account pages, the asset definition pages,
// and the holdings pages to mux.
func (h *Handler) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /accounts", h.List)
	mux.HandleFunc("GET /accounts/new", h.New)
	mux.HandleFunc("POST /accounts", h.Create)
	mux.HandleFunc("GET /accounts/{id}/edit", h.Edit)
	mux.HandleFunc("POST /accounts/{id}", h.Update)
	mux.HandleFunc("POST /accounts/{id}/not-in-use", h.NotInUse)
	mux.HandleFunc("POST /accounts/{id}/in-use", h.InUse)
	mux.HandleFunc("GET /accounts/{id}/delete", h.ConfirmDelete)
	mux.HandleFunc("POST /accounts/{id}/delete", h.Delete)
	mux.HandleFunc("GET /assets", h.ListAssets)
	mux.HandleFunc("GET /assets/new", h.NewAsset)
	mux.HandleFunc("POST /assets", h.CreateAsset)
	mux.HandleFunc("GET /assets/{id}/edit", h.EditAsset)
	mux.HandleFunc("POST /assets/{id}", h.UpdateAsset)
	mux.HandleFunc("GET /assets/{id}/delete", h.ConfirmDeleteAsset)
	mux.HandleFunc("POST /assets/{id}/delete", h.DeleteAsset)
	mux.HandleFunc("GET /holdings", h.ManualEntry)
	mux.HandleFunc("GET /accounts/{id}/holdings", h.Holdings)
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
	id, ok := pathID(w, r)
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
	id, ok := pathID(w, r)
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

// deleteData is the data of the template of the confirmation page of a
// delete. One template serves every delete.
type deleteData struct {
	Title string
	// Items name what the delete removes.
	Items []deleteItem
	// Action is the path of the POST that deletes.
	Action string
	// Back is the path of the list, and BackLabel the text of its link.
	Back, BackLabel string
	// Refusal is the reason why the row cannot be deleted. When it is set,
	// the page shows the reason and the rows of Blockers in place of the form.
	Refusal string
	// Blockers name the rows that keep the row from the delete, under the
	// heading BlockersLabel.
	BlockersLabel string
	Blockers      []string
}

// deleteItem is one label and value of what a delete removes.
type deleteItem struct {
	Label, Value string
	// Code shows Value as a code.
	Code bool
}

// ConfirmDelete answers GET /accounts/{id}/delete with the confirmation page
// of the delete of the account. It deletes nothing.
func (h *Handler) ConfirmDelete(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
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
	page.Render(w, h.confirm, deleteData{
		Title:  "口座を削除する",
		Items:  []deleteItem{{Label: "表示用の名前", Value: a.Name}},
		Action: editAction(id) + "/delete", Back: "/accounts", BackLabel: "口座の一覧に戻る",
	})
}

// Delete answers POST /accounts/{id}/delete. It removes the account and
// redirects to the list.
func (h *Handler) Delete(w http.ResponseWriter, r *http.Request) {
	h.act(w, r, func(id int64) error { return h.service.Delete(r.Context(), id) })
}

// act runs action on the id of the path and redirects to the list. It answers
// 404 when no account has the id.
func (h *Handler) act(w http.ResponseWriter, r *http.Request, action func(id int64) error) {
	id, ok := pathID(w, r)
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

// pathID reads the id of the path. It answers 404 when the id is not a
// positive number.
func pathID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		http.NotFound(w, r)
		return 0, false
	}
	return id, true
}

// assetFormData is the data of the template of the asset definition form.
type assetFormData struct {
	Title        string
	Action       string
	Input        AssetInput
	Kinds        []Kind
	PriceMethods []PriceMethod
	Currencies   []Currency
	Sources      []Source
	// Bases are the asset definitions that the estimate can use.
	Bases  []AssetDefinition
	Errors FieldErrors
}

// renderAssetForm answers status with the form of the asset definition with
// id, which is 0 for a new one.
func (h *Handler) renderAssetForm(w http.ResponseWriter, r *http.Request, status int, id int64, in AssetInput, errs FieldErrors) {
	title, action := newAssetTitle, "/assets"
	if id != 0 {
		title, action = editAssetTitle, assetAction(id)
	}
	bases, err := h.service.BaseCandidates(r.Context(), id)
	if err != nil {
		serverError(w, err)
		return
	}
	page.RenderStatus(w, h.assetForm, status, assetFormData{
		Title: title, Action: action, Input: in, Kinds: Kinds, PriceMethods: PriceMethods,
		Currencies: Currencies, Sources: Sources, Bases: bases, Errors: errs,
	})
}

// assetsData is the data of the template of the asset definition list.
type assetsData struct {
	Assets []AssetDefinition
	// ByID holds the same asset definitions by id, for the base of an estimate.
	ByID map[int64]AssetDefinition
	// Error is a message for the user, such as the reason of a refused delete.
	Error string
}

const (
	newAssetTitle  = "資産の定義を登録する"
	editAssetTitle = "資産の定義を編集する"
)

// ListAssets answers GET /assets with the list of the asset definitions.
func (h *Handler) ListAssets(w http.ResponseWriter, r *http.Request) {
	h.renderAssets(w, r, http.StatusOK, "")
}

// renderAssets answers status with the list of the asset definitions and
// message.
func (h *Handler) renderAssets(w http.ResponseWriter, r *http.Request, status int, message string) {
	defs, err := h.service.AssetDefinitions(r.Context())
	if err != nil {
		serverError(w, err)
		return
	}
	byID := make(map[int64]AssetDefinition, len(defs))
	for _, d := range defs {
		byID[d.ID] = d
	}
	page.RenderStatus(w, h.assets, status, assetsData{Assets: defs, ByID: byID, Error: message})
}

// NewAsset answers GET /assets/new with an empty form.
func (h *Handler) NewAsset(w http.ResponseWriter, r *http.Request) {
	h.renderAssetForm(w, r, http.StatusOK, 0, AssetInput{}, nil)
}

// CreateAsset answers POST /assets. It saves the asset definition and
// redirects to the list, or answers 422 with the form, the entered values, and
// the wrong fields.
func (h *Handler) CreateAsset(w http.ResponseWriter, r *http.Request) {
	in := assetInput(r)
	errs, err := h.service.RegisterAsset(r.Context(), in)
	if err != nil {
		serverError(w, err)
		return
	}
	if errs != nil {
		h.renderAssetForm(w, r, http.StatusUnprocessableEntity, 0, in, errs)
		return
	}
	http.Redirect(w, r, "/assets", http.StatusSeeOther)
}

// EditAsset answers GET /assets/{id}/edit with the form of the asset
// definition.
func (h *Handler) EditAsset(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	d, err := h.service.AssetDefinition(r.Context(), id)
	if errors.Is(err, ErrNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		serverError(w, err)
		return
	}
	in := AssetInput{
		Name: d.Name, Code: d.Code, Kind: string(d.Kind), PriceMethod: string(d.PriceMethod),
		Currency: string(d.Currency), Source: string(d.Source),
	}
	if d.PriceMethod == PriceEstimate {
		in.Base, in.Coefficient = strconv.FormatInt(d.BaseID, 10), d.Coefficient.String()
	}
	h.renderAssetForm(w, r, http.StatusOK, id, in, nil)
}

// UpdateAsset answers POST /assets/{id}. It saves the asset definition and
// redirects to the list, or answers 422 with the form, the entered values, and
// the wrong fields.
func (h *Handler) UpdateAsset(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	in := assetInput(r)
	errs, err := h.service.EditAsset(r.Context(), id, in)
	if errors.Is(err, ErrNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		serverError(w, err)
		return
	}
	if errs != nil {
		h.renderAssetForm(w, r, http.StatusUnprocessableEntity, id, in, errs)
		return
	}
	http.Redirect(w, r, "/assets", http.StatusSeeOther)
}

// ConfirmDeleteAsset answers GET /assets/{id}/delete with the confirmation
// page of the delete of the asset definition. It deletes nothing.
func (h *Handler) ConfirmDeleteAsset(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	d, err := h.service.AssetDefinition(r.Context(), id)
	if errors.Is(err, ErrNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		serverError(w, err)
		return
	}
	estimates, err := h.service.Estimates(r.Context(), id)
	if err != nil {
		serverError(w, err)
		return
	}
	data := deleteData{
		Title: "資産の定義を削除する",
		Items: []deleteItem{
			{Label: "表示用の名前", Value: d.Name},
			{Label: "コード", Value: d.Code, Code: true},
		},
		Action: assetAction(id) + "/delete", Back: "/assets", BackLabel: "資産の定義の一覧に戻る",
	}
	if len(estimates) > 0 {
		data.Title = "資産の定義を削除できません"
		data.Refusal, data.BlockersLabel = isBaseMessage, "この資産の定義を推定に使っている資産"
		for _, e := range estimates {
			data.Blockers = append(data.Blockers, e.Name+"（"+e.Code+"）")
		}
	}
	page.Render(w, h.confirm, data)
}

// isBaseMessage is the reason why an asset definition that an estimate uses
// cannot be deleted.
const isBaseMessage = "この資産の定義は、ほかの資産の推定に使われているので削除できません。先に、その資産の価格の取得方法を変えてください。"

// DeleteAsset answers POST /assets/{id}/delete. It removes the asset
// definition and redirects to the list. It answers 404 when no asset
// definition has the id, and 409 with the list and the reason when an
// estimate uses the asset definition.
func (h *Handler) DeleteAsset(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	err := h.service.DeleteAsset(r.Context(), id)
	if errors.Is(err, ErrIsBase) {
		h.renderAssets(w, r, http.StatusConflict, isBaseMessage)
		return
	}
	if errors.Is(err, ErrNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		serverError(w, err)
		return
	}
	http.Redirect(w, r, "/assets", http.StatusSeeOther)
}

func assetInput(r *http.Request) AssetInput {
	return AssetInput{
		Name:        r.PostFormValue(FieldName),
		Code:        r.PostFormValue(FieldCode),
		Kind:        r.PostFormValue(FieldKind),
		PriceMethod: r.PostFormValue(FieldPriceMethod),
		Currency:    r.PostFormValue(FieldCurrency),
		Source:      r.PostFormValue(FieldSource),
		Base:        r.PostFormValue(FieldBase),
		Coefficient: r.PostFormValue(FieldCoefficient),
	}
}

func assetAction(id int64) string {
	return "/assets/" + strconv.FormatInt(id, 10)
}

// ManualEntry answers GET /holdings with the accounts that are in use and
// whose update method is manual entry.
func (h *Handler) ManualEntry(w http.ResponseWriter, r *http.Request) {
	accounts, err := h.service.ManualAccounts(r.Context())
	if err != nil {
		serverError(w, err)
		return
	}
	page.Render(w, h.manual, accounts)
}

// holdingsData is the data of the template of the holdings of an account.
type holdingsData struct {
	AccountHoldings
	// Date is the date of the date field.
	Date string
	// Today is the latest date that the date field takes.
	Today  string
	Errors FieldErrors
}

// Holdings answers GET /accounts/{id}/holdings with the quantity held of each
// asset of the account on the date of the query, which is today when it is
// empty. It answers 422 with the date field when the date is wrong, and 404
// when the account is unknown, not in use, or has automatic retrieval.
func (h *Handler) Holdings(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	date := r.URL.Query().Get(FieldDate)
	ah, errs, err := h.service.Holdings(r.Context(), id, date)
	if errors.Is(err, ErrNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		serverError(w, err)
		return
	}
	data := holdingsData{AccountHoldings: ah, Date: date, Today: today().Format(time.DateOnly), Errors: errs}
	if errs != nil {
		page.RenderStatus(w, h.holdings, http.StatusUnprocessableEntity, data)
		return
	}
	data.Date = ah.On.Format(time.DateOnly)
	page.Render(w, h.holdings, data)
}

func serverError(w http.ResponseWriter, err error) {
	slog.Error("serve the asset pages", "error", err)
	http.Error(w, "internal server error", http.StatusInternalServerError)
}
