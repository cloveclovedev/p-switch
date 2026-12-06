package asset

import (
	"cmp"
	"context"
	"database/sql"
	"embed"
	"errors"
	"html/template"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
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
	records   *template.Template
	record    *template.Template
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
		records:   page.MustParse(templates, "templates/account_records.html"),
		record:    page.MustParse(templates, "templates/record_form.html"),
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
	mux.HandleFunc("POST /accounts/{id}/holdings", h.SaveHoldings)
	mux.HandleFunc("GET /accounts/{id}/records", h.Records)
	mux.HandleFunc("GET /records/{id}/edit", h.EditRecord)
	mux.HandleFunc("POST /records/{id}", h.UpdateRecord)
	mux.HandleFunc("GET /records/{id}/delete", h.ConfirmDeleteRecord)
	mux.HandleFunc("POST /records/{id}/delete", h.DeleteRecord)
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

// accountsData is the data of the template of the account list.
type accountsData struct {
	Accounts []Account
	// Errors are messages for the user, such as the reasons of a refused
	// delete. Each message is one paragraph.
	Errors []string
}

// List answers GET /accounts with the list of the accounts.
func (h *Handler) List(w http.ResponseWriter, r *http.Request) {
	h.renderAccounts(w, r, http.StatusOK, nil)
}

// renderAccounts answers status with the list of the accounts and messages.
func (h *Handler) renderAccounts(w http.ResponseWriter, r *http.Request, status int, messages []string) {
	accounts, err := h.service.Accounts(r.Context())
	if err != nil {
		serverError(w, err)
		return
	}
	page.RenderStatus(w, h.list, status, accountsData{Accounts: accounts, Errors: messages})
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
	// Refusals are the reasons why the row cannot be deleted. When they are
	// set, the page shows each reason and the rows of Blockers in place of the
	// form.
	Refusals []string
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
	hasRecords, err := h.service.HasRecords(r.Context(), id)
	if err != nil {
		serverError(w, err)
		return
	}
	data := deleteData{
		Title:  "口座を削除する",
		Items:  []deleteItem{{Label: "表示用の名前", Value: a.Name}},
		Action: editAction(id) + "/delete", Back: "/accounts", BackLabel: "口座の一覧に戻る",
	}
	if hasRecords {
		data.Title, data.Refusals = "口座を削除できません", []string{accountHasRecordsMessage}
	}
	page.Render(w, h.confirm, data)
}

// accountHasRecordsMessage is the reason why an account with holding records
// cannot be deleted.
const accountHasRecordsMessage = "この口座には保有記録があるので削除できません。使わなくなった口座は、使っていないにしてください。"

// Delete answers POST /accounts/{id}/delete. It removes the account and
// redirects to the list. It answers 404 when no account has the id, and 409
// with the list and the reason when holding records refer to the account.
func (h *Handler) Delete(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	err := h.service.Delete(r.Context(), id)
	if errors.Is(err, ErrHasRecords) {
		a, err := h.service.Account(r.Context(), id)
		if err != nil {
			serverError(w, err)
			return
		}
		h.renderAccounts(w, r, http.StatusConflict, []string{notDeletedMessage(a.Name), accountHasRecordsMessage})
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
	http.Redirect(w, r, "/accounts", http.StatusSeeOther)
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
	// Errors are messages for the user, such as the reasons of a refused
	// delete. Each message is one paragraph.
	Errors []string
}

const (
	newAssetTitle  = "資産の定義を登録する"
	editAssetTitle = "資産の定義を編集する"
)

// ListAssets answers GET /assets with the list of the asset definitions.
func (h *Handler) ListAssets(w http.ResponseWriter, r *http.Request) {
	h.renderAssets(w, r, http.StatusOK, nil)
}

// renderAssets answers status with the list of the asset definitions and
// messages.
func (h *Handler) renderAssets(w http.ResponseWriter, r *http.Request, status int, messages []string) {
	defs, err := h.service.AssetDefinitions(r.Context())
	if err != nil {
		serverError(w, err)
		return
	}
	byID := make(map[int64]AssetDefinition, len(defs))
	for _, d := range defs {
		byID[d.ID] = d
	}
	page.RenderStatus(w, h.assets, status, assetsData{Assets: defs, ByID: byID, Errors: messages})
}

// NewAsset answers GET /assets/new with an empty form that holds the price
// unit size 1.
func (h *Handler) NewAsset(w http.ResponseWriter, r *http.Request) {
	h.renderAssetForm(w, r, http.StatusOK, 0, AssetInput{UnitSize: "1"}, nil)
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
		Currency: string(d.Currency), Source: string(d.Source), UnitSize: strconv.FormatInt(d.PriceUnitSize, 10),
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
	refusals, estimates, err := h.assetRefusals(r.Context(), id)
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
	if len(refusals) > 0 {
		data.Title, data.Refusals = "資産の定義を削除できません", refusals
	}
	if len(estimates) > 0 {
		data.BlockersLabel = "この資産の定義を推定に使っている資産"
		for _, e := range estimates {
			data.Blockers = append(data.Blockers, e.Name+"（"+e.Code+"）")
		}
	}
	page.Render(w, h.confirm, data)
}

// assetRefusals returns every reason why the asset definition with id cannot
// be deleted, so that the user knows every step before the delete. It also
// returns the asset definitions that estimate their price from it.
func (h *Handler) assetRefusals(ctx context.Context, id int64) ([]string, []AssetDefinition, error) {
	estimates, err := h.service.Estimates(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	hasRecords, err := h.service.AssetHasRecords(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	hasPrices, err := h.service.AssetHasPrices(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	var refusals []string
	if len(estimates) > 0 {
		refusals = append(refusals, isBaseMessage)
	}
	if hasRecords {
		refusals = append(refusals, assetHasRecordsMessage)
	}
	if hasPrices {
		refusals = append(refusals, assetHasPricesMessage)
	}
	return refusals, estimates, nil
}

// notDeletedMessage names the row with name whose delete was refused.
func notDeletedMessage(name string) string {
	return "「" + name + "」を削除できませんでした。"
}

// isBaseMessage is the reason why an asset definition that an estimate uses
// cannot be deleted.
const isBaseMessage = "この資産の定義は、ほかの資産の推定に使われているので削除できません。先に、その資産の価格の取得方法を変えてください。"

// assetHasRecordsMessage is the reason why an asset definition with holding
// records cannot be deleted.
const assetHasRecordsMessage = "この資産の定義には保有記録があるので削除できません。"

// assetHasPricesMessage is the reason why an asset definition that a price is
// of, or that a saved price was estimated from, cannot be deleted.
const assetHasPricesMessage = "この資産の定義には、この資産の価格か、この資産から推定した価格があるので削除できません。"

// DeleteAsset answers POST /assets/{id}/delete. It removes the asset
// definition and redirects to the list. It answers 404 when no asset
// definition has the id, and 409 with the list and the reason when an
// estimate uses the asset definition, or holding records or prices refer to
// it.
func (h *Handler) DeleteAsset(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	err := h.service.DeleteAsset(r.Context(), id)
	if errors.Is(err, ErrIsBase) || errors.Is(err, ErrHasRecords) || errors.Is(err, ErrHasPrices) {
		h.refuseDeleteAsset(w, r, id, err)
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

// refuseDeleteAsset answers 409 with the list, the name of the asset
// definition with id, and every reason why it cannot be deleted. refusal is
// the error of the refused delete, whose reason always shows.
func (h *Handler) refuseDeleteAsset(w http.ResponseWriter, r *http.Request, id int64, refusal error) {
	d, err := h.service.AssetDefinition(r.Context(), id)
	if err != nil {
		serverError(w, err)
		return
	}
	refusals, _, err := h.assetRefusals(r.Context(), id)
	if err != nil {
		serverError(w, err)
		return
	}
	// The rows can change between the delete and the reads.
	reason := assetHasRecordsMessage
	switch {
	case errors.Is(refusal, ErrIsBase):
		reason = isBaseMessage
	case errors.Is(refusal, ErrHasPrices):
		reason = assetHasPricesMessage
	}
	if !slices.Contains(refusals, reason) {
		refusals = append(refusals, reason)
	}
	h.renderAssets(w, r, http.StatusConflict, append([]string{notDeletedMessage(d.Name + "（" + d.Code + "）")}, refusals...))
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
		UnitSize:    r.PostFormValue(FieldUnitSize),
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
	// Date is the date of the date field, which the holdings form also
	// sends.
	Date string
	// Rows are the listed assets with their quantity fields.
	Rows []quantityRow
	// Assets are every asset definition, for the asset to add.
	Assets []AssetDefinition
	// Input is the entered values of the holdings form.
	Input HoldingsInput
	// Posted is true on the answer to a refused save.
	Posted bool
	Errors FieldErrors
}

// quantityRow is one listed asset with its quantity field.
type quantityRow struct {
	Holding
	// Field is the name of the quantity field, and Value its value.
	Field string
	Value string
	// ShownField is the name of the hidden field of the quantity that the
	// page showed, and Shown its value.
	ShownField string
	Shown      string
	// Error is the message of a wrong quantity.
	Error string
}

// Holdings answers GET /accounts/{id}/holdings with the quantity held of each
// asset of the account on the date of the query, which is today when it is
// empty, and the holdings form. It answers 422 with the date field when the
// date is wrong, and 404 when the account is unknown, not in use, or has
// automatic retrieval.
func (h *Handler) Holdings(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	h.renderHoldings(w, r, http.StatusOK, id, HoldingsInput{Date: r.URL.Query().Get(FieldDate)}, nil)
}

// SaveHoldings answers POST /accounts/{id}/holdings. It saves the changed
// quantities and the added asset as holding records of manual entry in one
// transaction, and redirects to the holdings on their date. It answers 422
// with the holdings page, the entered values, and the wrong fields. It
// answers 404 when the account is unknown, not in use, or has automatic
// retrieval, before it reads the body, and 400 when the body cannot be read.
func (h *Handler) SaveHoldings(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	// The save checks the account again under a lock.
	_, err := h.service.ManualAccount(r.Context(), id)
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
	in := HoldingsInput{
		// Records trims the asset too; the trimmed value selects the option.
		Asset:      strings.TrimSpace(r.PostForm.Get(FieldAsset)),
		Date:       r.PostForm.Get(FieldDate),
		Quantity:   r.PostForm.Get(FieldQuantity),
		Shown:      map[int64]string{},
		Quantities: map[int64]string{},
	}
	for name, values := range r.PostForm {
		text, ok := strings.CutPrefix(name, FieldShown+"-")
		if !ok {
			continue
		}
		if assetID, err := strconv.ParseInt(text, 10, 64); err == nil && ShownField(assetID) == name {
			in.Shown[assetID] = values[0]
			in.Quantities[assetID] = r.PostForm.Get(QuantityField(assetID))
		}
	}
	on, errs, err := h.service.SaveHoldings(r.Context(), id, in)
	if errors.Is(err, ErrNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		serverError(w, err)
		return
	}
	if errs != nil {
		h.renderHoldings(w, r, http.StatusUnprocessableEntity, id, in, errs)
		return
	}
	http.Redirect(w, r, holdingsPath(id)+"?"+FieldDate+"="+on.Format(time.DateOnly), http.StatusSeeOther)
}

// renderHoldings answers status with the holdings of the account with id on
// the date of in, the holdings form with the values of in, and errs. On a
// GET, each quantity field holds the quantity held. A wrong date answers 422
// with the date field.
func (h *Handler) renderHoldings(w http.ResponseWriter, r *http.Request, status int, id int64, in HoldingsInput, errs FieldErrors) {
	ah, dateErrs, err := h.service.Holdings(r.Context(), id, in.Date)
	if errors.Is(err, ErrNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		serverError(w, err)
		return
	}
	assets, err := h.service.AssetDefinitions(r.Context())
	if err != nil {
		serverError(w, err)
		return
	}
	if dateErrs != nil {
		status = http.StatusUnprocessableEntity
		if errs == nil {
			errs = FieldErrors{}
		}
		errs[FieldDate] = dateErrs[FieldDate]
	}
	data := holdingsData{AccountHoldings: ah, Date: in.Date, Assets: assets, Input: in, Posted: r.Method == http.MethodPost, Errors: errs}
	if dateErrs == nil {
		data.Date = ah.On.Format(time.DateOnly)
	}
	for _, held := range ah.Holdings {
		row := quantityRow{Holding: held, Field: QuantityField(held.AssetID), Value: held.Quantity.String(),
			ShownField: ShownField(held.AssetID), Shown: held.Quantity.String()}
		// A refused save keeps the entered quantity and the quantity that
		// the page showed. An asset that the post did not list starts anew.
		if shown, ok := in.Shown[held.AssetID]; ok {
			row.Value = in.Quantities[held.AssetID]
			row.Shown = shown
		}
		row.Error = errs[row.Field]
		data.Rows = append(data.Rows, row)
	}
	data.Rows, data.Errors = staleRows(data.Rows, in, assets, errs)
	page.RenderStatus(w, h.holdings, status, data)
}

// staleRows adds to rows a row for each asset that the post listed but that
// has no quantity held now, because a delete removed its last holding record.
// The row keeps the entered quantity and its error. When the asset definition
// is gone too, no row can name the asset, so its error goes to the top of the
// form. The rows stay in the order of the ids of the asset definitions.
func staleRows(rows []quantityRow, in HoldingsInput, assets []AssetDefinition, errs FieldErrors) ([]quantityRow, FieldErrors) {
	for _, assetID := range slices.Sorted(maps.Keys(in.Shown)) {
		if slices.ContainsFunc(rows, func(row quantityRow) bool { return row.AssetID == assetID }) {
			continue
		}
		field := QuantityField(assetID)
		i := slices.IndexFunc(assets, func(d AssetDefinition) bool { return d.ID == assetID })
		if i < 0 {
			if msg := errs[field]; msg != "" && errs[FieldForm] == "" {
				errs[FieldForm] = msg
			}
			continue
		}
		d := assets[i]
		rows = append(rows, quantityRow{
			Holding: Holding{AssetID: assetID, Name: d.Name, Code: d.Code},
			Field:   field, Value: in.Quantities[assetID],
			ShownField: ShownField(assetID), Shown: in.Shown[assetID], Error: errs[field],
		})
	}
	slices.SortFunc(rows, func(a, b quantityRow) int { return cmp.Compare(a.AssetID, b.AssetID) })
	return rows, errs
}

func holdingsPath(id int64) string {
	return editAction(id) + "/holdings"
}

func recordsPath(id int64) string {
	return editAction(id) + "/records"
}

func recordAction(id int64) string {
	return "/records/" + strconv.FormatInt(id, 10)
}

// Records answers GET /accounts/{id}/records with every holding record of
// the account, the newest date first. It also answers for an account that is
// not in use, and 404 when the account is unknown.
func (h *Handler) Records(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	ar, err := h.service.Records(r.Context(), id)
	if errors.Is(err, ErrNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		serverError(w, err)
		return
	}
	page.Render(w, h.records, ar)
}

// recordFormData is the data of the template of the form of a holding
// record.
type recordFormData struct {
	Record StoredRecord
	// Quantity is the value of the quantity field.
	Quantity string
	Errors   FieldErrors
}

// EditRecord answers GET /records/{id}/edit with the form of the quantity of
// a holding record of manual entry. It answers 404 when the holding record is
// unknown, and 409 when it has automatic retrieval or import.
func (h *Handler) EditRecord(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	rec, err := h.service.Record(r.Context(), id)
	if err == nil && !rec.Editable() {
		err = ErrNotEditable
	}
	if h.recordError(w, r, rec, err, notEditableTitle) {
		return
	}
	page.Render(w, h.record, recordFormData{Record: rec, Quantity: rec.Quantity.String()})
}

// UpdateRecord answers POST /records/{id}. It saves the quantity of the
// holding record of manual entry and redirects to the holding records of its
// account, or answers 422 with the form, the entered quantity, and the wrong
// field. It answers 404 when the holding record is unknown, and 409 when it
// has automatic retrieval or import.
func (h *Handler) UpdateRecord(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	quantity := r.PostFormValue(FieldQuantity)
	rec, errs, err := h.service.EditRecord(r.Context(), id, quantity)
	if h.recordError(w, r, rec, err, notEditableTitle) {
		return
	}
	if errs != nil {
		page.RenderStatus(w, h.record, http.StatusUnprocessableEntity, recordFormData{Record: rec, Quantity: quantity, Errors: errs})
		return
	}
	http.Redirect(w, r, recordsPath(rec.AccountID), http.StatusSeeOther)
}

// ConfirmDeleteRecord answers GET /records/{id}/delete with the confirmation
// page of the delete of a holding record of manual entry. It deletes nothing.
// It answers 404 when the holding record is unknown, and 409 when it has
// automatic retrieval or import.
func (h *Handler) ConfirmDeleteRecord(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	rec, err := h.service.Record(r.Context(), id)
	if err == nil && !rec.Editable() {
		err = ErrNotEditable
	}
	if h.recordError(w, r, rec, err, notDeletableTitle) {
		return
	}
	page.Render(w, h.confirm, deleteData{
		Title:  "保有記録を削除する",
		Items:  recordItems(rec),
		Action: recordAction(id) + "/delete", Back: recordsPath(rec.AccountID), BackLabel: recordsBackLabel,
	})
}

// DeleteRecord answers POST /records/{id}/delete. It removes the holding
// record of manual entry and redirects to the holding records of its account.
// It answers 404 when the holding record is unknown, and 409 when it has
// automatic retrieval or import.
func (h *Handler) DeleteRecord(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	rec, err := h.service.DeleteRecord(r.Context(), id)
	if h.recordError(w, r, rec, err, notDeletableTitle) {
		return
	}
	http.Redirect(w, r, recordsPath(rec.AccountID), http.StatusSeeOther)
}

const (
	notEditableTitle  = "保有記録を編集できません"
	notDeletableTitle = "保有記録を削除できません"
	recordsBackLabel  = "保有記録の一覧に戻る"
)

// notManualMessage is the reason why a page cannot edit or delete a holding
// record of automatic retrieval or import.
const notManualMessage = "この保有記録は記録方法が自動取得かインポートなので、画面から編集も削除もできません。手動入力の保有記録だけを編集し、削除できます。"

// recordError answers err of the holding record rec and reports whether it
// answered: 404 for ErrNotFound, 409 with the page title, the holding record,
// and the reason for ErrNotEditable, and 500 for another error.
func (h *Handler) recordError(w http.ResponseWriter, r *http.Request, rec StoredRecord, err error, title string) bool {
	switch {
	case err == nil:
		return false
	case errors.Is(err, ErrNotFound):
		http.NotFound(w, r)
	case errors.Is(err, ErrNotEditable):
		page.RenderStatus(w, h.confirm, http.StatusConflict, deleteData{
			Title: title, Items: recordItems(rec), Refusals: []string{notManualMessage},
			Back: recordsPath(rec.AccountID), BackLabel: recordsBackLabel,
		})
	default:
		serverError(w, err)
	}
	return true
}

// recordItems name the account, the asset, the date, the quantity, and the
// record method of rec.
func recordItems(rec StoredRecord) []deleteItem {
	return []deleteItem{
		{Label: "口座", Value: rec.AccountName},
		{Label: "資産", Value: rec.AssetName + "（" + rec.AssetCode + "）"},
		{Label: "日付", Value: rec.HeldOn.Format(time.DateOnly)},
		{Label: "数量", Value: rec.Quantity.String()},
		{Label: "記録方法", Value: rec.Method.Label()},
	}
}

func serverError(w http.ResponseWriter, err error) {
	slog.Error("serve the asset pages", "error", err)
	http.Error(w, "internal server error", http.StatusInternalServerError)
}
