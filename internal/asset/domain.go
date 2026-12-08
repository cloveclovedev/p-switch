// Package asset registers, edits, marks, and deletes the accounts, and
// registers, edits, and deletes the asset definitions.
package asset

import (
	"errors"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/shopspring/decimal"

	"github.com/mkuri/p-switch/internal/core/japantime"
)

// UpdateMethod says how the holding records of an account become new.
type UpdateMethod string

// The update methods of an account.
const (
	UpdateAutomatic UpdateMethod = "automatic"
	UpdateManual    UpdateMethod = "manual"
)

// UpdateMethods lists the update methods in the order of the pages.
var UpdateMethods = []UpdateMethod{UpdateAutomatic, UpdateManual}

// Label is the word of the glossary for m.
func (m UpdateMethod) Label() string {
	switch m {
	case UpdateAutomatic:
		return "自動取得"
	case UpdateManual:
		return "手動入力"
	default:
		return string(m)
	}
}

// Account is one account.
type Account struct {
	ID           int64
	Name         string
	UpdateMethod UpdateMethod
	// InUse is false when the user marked the account as not in use.
	InUse bool
}

// The names of the fields of an account form.
const (
	FieldName         = "name"
	FieldUpdateMethod = "update_method"
)

// MaxNameLength is the most characters of a display name. It keeps the entry
// of the unique index of the name far below the limit of PostgreSQL.
const MaxNameLength = 200

// FieldErrors maps the name of a wrong field to its message for the user.
type FieldErrors map[string]string

// ErrNotFound means that no account or no asset definition has the id.
var ErrNotFound = errors.New("asset: not found")

// errNameTaken means that another account has the display name.
var errNameTaken = errors.New("asset: display name taken")

// AccountInput is an account as the user entered it.
type AccountInput struct {
	Name         string
	UpdateMethod string
}

// Account returns the account that in describes, with id. The display name
// loses its surrounding spaces. InUse is true, as for a new account; an edit
// keeps the saved state. Every wrong field has an entry in the errors.
func (in AccountInput) Account(id int64) (Account, FieldErrors) {
	errs := FieldErrors{}
	a := Account{ID: id, Name: strings.TrimSpace(in.Name), UpdateMethod: UpdateMethod(in.UpdateMethod), InUse: true}
	if msg := checkText("表示用の名前", a.Name, MaxNameLength); msg != "" {
		errs[FieldName] = msg
	}
	if a.UpdateMethod != UpdateAutomatic && a.UpdateMethod != UpdateManual {
		errs[FieldUpdateMethod] = "更新方法は自動取得か手動入力から選んでください。"
	}
	if len(errs) > 0 {
		return Account{}, errs
	}
	return a, nil
}

// Kind is the asset kind of an asset definition.
type Kind string

// The six asset kinds.
const (
	KindStock  Kind = "stock"
	KindBond   Kind = "bond"
	KindMixed  Kind = "mixed"
	KindCrypto Kind = "crypto"
	KindCash   Kind = "cash"
	KindOther  Kind = "other"
)

// Kinds lists the asset kinds in the order of the pages.
var Kinds = []Kind{KindStock, KindBond, KindMixed, KindCrypto, KindCash, KindOther}

// Label is the word of the glossary for k.
func (k Kind) Label() string {
	switch k {
	case KindStock:
		return "株式"
	case KindBond:
		return "債券"
	case KindMixed:
		return "複合"
	case KindCrypto:
		return "暗号資産"
	case KindCash:
		return "現金"
	case KindOther:
		return "そのほか"
	default:
		return string(k)
	}
}

// PriceMethod says how p-switch gets the price of an asset.
type PriceMethod string

// The price methods that the pages register.
const (
	PriceExchange PriceMethod = "exchange"
	PriceSource   PriceMethod = "source"
	PriceEstimate PriceMethod = "estimate"
	PriceFixed    PriceMethod = "fixed"
	PriceManual   PriceMethod = "manual"
)

// PriceMethods lists the price methods of the pages in their order.
var PriceMethods = []PriceMethod{PriceExchange, PriceSource, PriceEstimate, PriceFixed, PriceManual}

// Label is the word of the glossary for m.
func (m PriceMethod) Label() string {
	switch m {
	case PriceExchange:
		return "暗号資産取引所"
	case PriceSource:
		return "価格の情報源"
	case PriceEstimate:
		return "推定"
	case PriceFixed:
		return "固定"
	case PriceManual:
		return "手動入力"
	default:
		return string(m)
	}
}

// needsCurrency reports whether the method has a price currency.
func (m PriceMethod) needsCurrency() bool {
	return m == PriceSource || m == PriceFixed || m == PriceManual
}

// Currency is the currency of a price.
type Currency string

// The price currencies.
const (
	CurrencyJPY Currency = "JPY"
	CurrencyUSD Currency = "USD"
)

// Currencies lists the price currencies in the order of the pages.
var Currencies = []Currency{CurrencyJPY, CurrencyUSD}

// Label is the word of the glossary for c.
func (c Currency) Label() string {
	switch c {
	case CurrencyJPY:
		return "日本円（JPY）"
	case CurrencyUSD:
		return "米ドル（USD）"
	default:
		return string(c)
	}
}

// Source is the price source of a price method.
type Source string

// The price sources.
const (
	SourceYahooFinance Source = "yahoo_finance"
	SourceMUFGFundAPI  Source = "mufg_fund_api"
)

// Sources lists the price sources in the order of the pages.
var Sources = []Source{SourceYahooFinance, SourceMUFGFundAPI}

// Label is the word of the glossary for s.
func (s Source) Label() string {
	switch s {
	case SourceYahooFinance:
		return "Yahoo Finance"
	case SourceMUFGFundAPI:
		return "投信情報API"
	default:
		return string(s)
	}
}

// AssetDefinition is one asset definition. Currency, Source, BaseID,
// Coefficient, and CoefficientChangedOn are zero when the price method has no
// such item.
type AssetDefinition struct {
	ID          int64
	Name        string
	Code        string
	Kind        Kind
	PriceMethod PriceMethod
	Currency    Currency
	Source      Source
	// BaseID is the asset definition whose price the estimate uses.
	BaseID      int64
	Coefficient decimal.Decimal
	// CoefficientChangedOn is the day in Japan time of the last change of the
	// coefficient, at midnight in UTC.
	CoefficientChangedOn time.Time
	// PriceUnitSize is the number of units that one price covers.
	PriceUnitSize int64
}

// The names of the fields of an asset definition form, beside FieldName.
const (
	FieldCode        = "code"
	FieldKind        = "kind"
	FieldPriceMethod = "price_method"
	FieldCurrency    = "price_currency"
	FieldSource      = "price_source"
	FieldBase        = "estimate_base"
	FieldCoefficient = "estimate_coefficient"
	FieldUnitSize    = "price_unit_size"
	// FieldForm holds a message for the whole form.
	FieldForm = "form"
)

// MaxCoefficientLength is the most characters of a coefficient. It keeps the
// value far inside the range of NUMERIC.
const MaxCoefficientLength = 100

// MaxUnitSizeDigits is the most digits of a price unit size. It keeps the
// value inside the range of integer in PostgreSQL.
const MaxUnitSizeDigits = 9

// plainNumber matches a number without an exponent, with an optional sign.
var plainNumber = regexp.MustCompile(`^[+-]?[0-9]+(\.[0-9]+)?$`)

// MaxCodeLength is the most characters of a code. It keeps the entry of the
// unique index of the code far below the limit of PostgreSQL.
const MaxCodeLength = 200

// errCodeTaken means that another asset definition has the code.
var errCodeTaken = errors.New("asset: code taken")

// ErrIsBase means that the asset definition cannot be deleted, because
// another asset definition estimates its price from it.
var ErrIsBase = errors.New("asset: asset definition is used by an estimate")

// ErrHasRecords means that the account or the asset definition cannot be
// deleted, because holding records refer to it.
var ErrHasRecords = errors.New("asset: holding records refer to the row")

// ErrHasPrices means that the asset definition cannot be deleted, because a
// price is of it or was estimated from it.
var ErrHasPrices = errors.New("asset: prices refer to the asset definition")

// errConstraint means that PostgreSQL refused a write for a broken constraint
// that the checks before the write did not find.
var errConstraint = errors.New("asset: constraint broken")

// errConflict means that PostgreSQL stopped a transaction for another
// transaction at the same time, for example for a deadlock.
var errConflict = errors.New("asset: conflict with another transaction")

// errCodeNotNormal means that PostgreSQL refused the code as not normalized.
var errCodeNotNormal = errors.New("asset: code not normalized")

// AssetInput is an asset definition as the user entered it.
type AssetInput struct {
	Name        string
	Code        string
	Kind        string
	PriceMethod string
	Currency    string
	Source      string
	Base        string
	Coefficient string
	UnitSize    string
}

// Definition returns the asset definition that in describes. The display name
// and the code lose their surrounding spaces, and the code turns to upper
// case. The definition keeps only the items of its price method. Only cash
// uses the fixed price, cash always uses it, and the code of cash is its price
// currency. An estimate has a base and a coefficient above 0. Every method has
// a price unit size of 1 or more, and the fixed price has 1. The rules that
// need other asset definitions are the service's. Every wrong field has an
// entry in the errors.
func (in AssetInput) Definition() (AssetDefinition, FieldErrors) {
	errs := FieldErrors{}
	d := AssetDefinition{
		Name:        strings.TrimSpace(in.Name),
		Code:        upperASCII(strings.TrimSpace(in.Code)),
		Kind:        Kind(in.Kind),
		PriceMethod: PriceMethod(in.PriceMethod),
	}
	if msg := checkText("表示用の名前", d.Name, MaxNameLength); msg != "" {
		errs[FieldName] = msg
	}
	if msg := checkText("コード", d.Code, MaxCodeLength); msg != "" {
		errs[FieldCode] = msg
	}
	if !slices.Contains(Kinds, d.Kind) {
		errs[FieldKind] = "資産の種類は一覧から選んでください。"
	}
	switch {
	case !slices.Contains(PriceMethods, d.PriceMethod):
		errs[FieldPriceMethod] = "価格の取得方法は暗号資産取引所、価格の情報源、推定、固定、手動入力から選んでください。"
	case errs[FieldKind] != "":
		// The rules of cash need a right kind.
	case d.PriceMethod == PriceFixed && d.Kind != KindCash:
		errs[FieldPriceMethod] = "固定は資産の種類が現金の資産にだけ使えます。ほかの価格の取得方法を選んでください。"
	case d.Kind == KindCash && d.PriceMethod != PriceFixed:
		errs[FieldPriceMethod] = "現金の価格の取得方法は固定にしてください。"
	}
	if d.PriceMethod.needsCurrency() {
		d.Currency = Currency(in.Currency)
		if !slices.Contains(Currencies, d.Currency) {
			errs[FieldCurrency] = "価格の通貨は日本円（JPY）か米ドル（USD）から選んでください。"
		}
	}
	if d.Kind == KindCash && d.PriceMethod.needsCurrency() && errs[FieldCode] == "" && errs[FieldCurrency] == "" &&
		d.Code != string(d.Currency) {
		errs[FieldCode] = "現金のコードは価格の通貨（" + string(d.Currency) + "）と同じにしてください。"
	}
	if d.PriceMethod == PriceSource {
		d.Source = Source(in.Source)
		if !slices.Contains(Sources, d.Source) {
			errs[FieldSource] = "価格の情報源はYahoo Financeか投信情報APIから選んでください。"
		}
	}
	if d.PriceMethod == PriceEstimate {
		if id, err := strconv.ParseInt(in.Base, 10, 64); err != nil || id <= 0 {
			errs[FieldBase] = "推定に使う資産を一覧から選んでください。"
		} else {
			d.BaseID = id
		}
		c, msg := parseCoefficient(in.Coefficient)
		if msg != "" {
			errs[FieldCoefficient] = msg
		}
		d.Coefficient = c
	}
	n, msg := parseUnitSize(in.UnitSize)
	switch {
	case msg != "":
		errs[FieldUnitSize] = msg
	case d.PriceMethod == PriceFixed && n != 1:
		errs[FieldUnitSize] = "価格の取得方法が固定のときは、価格の単位数を1にしてください。"
	}
	d.PriceUnitSize = n
	if len(errs) > 0 {
		return AssetDefinition{}, errs
	}
	return d, nil
}

// parseCoefficient returns the coefficient in s, or the message for a wrong
// one.
func parseCoefficient(s string) (decimal.Decimal, string) {
	s = strings.TrimSpace(s)
	switch {
	case s == "":
		return decimal.Decimal{}, "係数を入力してください。"
	case utf8.RuneCountInString(s) > MaxCoefficientLength:
		return decimal.Decimal{}, "係数は" + strconv.Itoa(MaxCoefficientLength) + "文字以内にしてください。"
	case !plainNumber.MatchString(s):
		return decimal.Decimal{}, "係数は半角の数字と小数点で入力してください。"
	}
	c, err := decimal.NewFromString(s)
	if err != nil {
		return decimal.Decimal{}, "係数は半角の数字と小数点で入力してください。"
	}
	if !c.IsPositive() {
		return decimal.Decimal{}, "係数は0より大きい数にしてください。"
	}
	return c, ""
}

// parseUnitSize returns the price unit size in s, or the message for a wrong
// one.
func parseUnitSize(s string) (int64, string) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, "価格の単位数を入力してください。"
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return 0, "価格の単位数は半角の数字だけで入力してください。"
		}
	}
	// Leading zeros do not count, as they do not change the value.
	if len(strings.TrimLeft(s, "0")) > MaxUnitSizeDigits {
		return 0, "価格の単位数は" + strconv.Itoa(MaxUnitSizeDigits) + "桁以内にしてください。"
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0, "価格の単位数は半角の数字だけで入力してください。"
	}
	if n < 1 {
		return 0, "価格の単位数は1以上にしてください。"
	}
	return n, ""
}

// checkText returns the message for a wrong trimmed text of the field label,
// or "" when the text is right.
func checkText(label, s string, maxLength int) string {
	switch {
	case s == "":
		return label + "を入力してください。"
	case !utf8.ValidString(s) || strings.ContainsRune(s, 0):
		// PostgreSQL refuses text with these bytes.
		return label + "に使えない文字があります。"
	case utf8.RuneCountInString(s) > maxLength:
		return label + "は" + strconv.Itoa(maxLength) + "文字以内にしてください。"
	}
	return ""
}

// upperASCII turns the lower-case English letters of s to upper case, and
// keeps every other byte, so that the check of UTF-8 still sees invalid bytes.
func upperASCII(s string) string {
	b := []byte(s)
	for i, c := range b {
		if 'a' <= c && c <= 'z' {
			b[i] = c - 'a' + 'A'
		}
	}
	return string(b)
}

// Holding is the quantity held of one asset in one account on a day: the
// quantity of the newest holding record on or before that day.
type Holding struct {
	// AssetID, Name, and Code are those of the asset definition.
	AssetID  int64
	Name     string
	Code     string
	Quantity decimal.Decimal
}

// DayHolding is the quantity held of one asset in one account on a day, with
// the date of the holding record that gives it.
type DayHolding struct {
	AccountID   int64
	AccountName string
	// AssetID, AssetName, AssetCode, and Kind are those of the asset
	// definition.
	AssetID   int64
	AssetName string
	AssetCode string
	Kind      Kind
	Quantity  decimal.Decimal
	// HeldOn is the date of the holding record, the day in Japan time, at
	// midnight in UTC.
	HeldOn time.Time
}

// HoldingsOnDay is the quantity held of each asset of every account on one
// day, as HoldingsOn gives it.
type HoldingsOnDay struct {
	// On is the day in Japan time, at midnight in UTC.
	On       time.Time
	Holdings []DayHolding
}

// holdingsByDay returns the holdings of each day from from to to, both days
// at midnight in UTC. records holds, for each account and asset, the newest
// holding record on or before from and every holding record after from up to
// to, in the order of the account id, the asset definition id, and the date.
// The holdings of a day follow the rule of HoldingsOn: for each account and
// asset, the newest holding record on or before the day, in the order of the
// account id, then the asset definition id. A from after to gives no day.
func holdingsByDay(from, to time.Time, records []DayHolding) []HoldingsOnDay {
	// Split the records into one run for each account and asset.
	var runs [][]DayHolding
	for i, r := range records {
		if i == 0 || r.AccountID != records[i-1].AccountID || r.AssetID != records[i-1].AssetID {
			runs = append(runs, nil)
		}
		runs[len(runs)-1] = append(runs[len(runs)-1], r)
	}
	// next[i] is the number of records of runs[i] on or before the day.
	next := make([]int, len(runs))
	var days []HoldingsOnDay
	for on := from; !on.After(to); on = on.AddDate(0, 0, 1) {
		day := HoldingsOnDay{On: on}
		for i, run := range runs {
			for next[i] < len(run) && !run[next[i]].HeldOn.After(on) {
				next[i]++
			}
			if next[i] > 0 {
				day.Holdings = append(day.Holdings, run[next[i]-1])
			}
		}
		days = append(days, day)
	}
	return days
}

// NewestRecord is an account that has a holding record, with the date of its
// newest holding record.
type NewestRecord struct {
	Account Account
	// HeldOn is the date of the newest holding record of the account, the day
	// in Japan time, at midnight in UTC.
	HeldOn time.Time
}

// AccountHoldings is the quantity held of each asset of one account on one
// day.
type AccountHoldings struct {
	Account Account
	// On is the day in Japan time, at midnight in UTC.
	On time.Time
	// Today is the day in Japan time when the page was read, at midnight in
	// UTC. It is the latest day that the page takes.
	Today    time.Time
	Holdings []Holding
}

// FieldDate is the name of the field of the date of a holdings page.
const FieldDate = "date"

// parseDate returns the day in s, at midnight in UTC, or the message for a
// wrong one. An empty s is today. A day after today is wrong.
func parseDate(s string, today time.Time) (time.Time, string) {
	s = strings.TrimSpace(s)
	if s == "" {
		return today, ""
	}
	d, err := time.Parse(time.DateOnly, s)
	// PostgreSQL has no year 0.
	if err != nil || d.Year() < 1 {
		return time.Time{}, "日付は2026-01-31のような形で入力してください。"
	}
	if d.After(today) {
		return time.Time{}, "日付には今日（" + today.Format(time.DateOnly) + "）までの日を入力してください。"
	}
	return d, ""
}

// HoldingRecord is one holding record of manual entry before it is saved.
// The store sets the record method and the time of saving.
type HoldingRecord struct {
	AccountID int64
	AssetID   int64
	// HeldOn is the day in Japan time, at midnight in UTC.
	HeldOn   time.Time
	Quantity decimal.Decimal
}

// The names of the fields of the asset to add on the holdings form, beside
// FieldDate. QuantityField and ShownField name the fields of a listed asset.
const (
	FieldAsset    = "asset"
	FieldQuantity = "quantity"
	// FieldShown is the start of the name of the hidden field that holds
	// the quantity that the page showed for a listed asset.
	FieldShown = "shown"
)

// staleRowMessage is the message of a listed asset whose shown quantity or
// asset definition the save cannot use.
const staleRowMessage = "この資産の保有数量を読めませんでした。画面を開き直してから、もう一度入力してください。"

// MaxQuantityLength is the most characters of a quantity. It keeps the value
// far inside the range of NUMERIC.
const MaxQuantityLength = 100

// QuantityField returns the name of the quantity field of a listed asset
// with the id of its asset definition.
func QuantityField(assetID int64) string {
	return FieldQuantity + "-" + strconv.FormatInt(assetID, 10)
}

// ShownField returns the name of the hidden field that holds the quantity
// that the page showed for a listed asset with the id of its asset
// definition.
func ShownField(assetID int64) string {
	return FieldShown + "-" + strconv.FormatInt(assetID, 10)
}

// HoldingsInput is the form of the holdings of an account as the user
// entered it.
type HoldingsInput struct {
	Date string
	// Shown is the quantity that the page showed for each listed asset, by
	// the id of its asset definition. An asset in Shown is a listed asset.
	Shown map[int64]string
	// Quantities is the entered quantity of each listed asset, by the id of
	// its asset definition.
	Quantities map[int64]string
	// Asset and Quantity are the asset to add and its quantity.
	Asset    string
	Quantity string
}

// Records returns the holding records of the account with id on the day on
// that in describes. A listed asset gets a record only when its entered
// quantity differs as a number from the quantity that the page showed, and
// then it is one of assets. The
// added asset gets a record when its asset or quantity is not empty. It is
// one of assets, and is neither listed nor in held, the quantity held of
// each asset on that day. A quantity is a decimal number of 0 or more. Every
// wrong field has an entry in the errors. Records does not check the date.
// The records of the listed assets come first, in the order of their ids.
func (in HoldingsInput) Records(id int64, on time.Time, held []Holding, assets []AssetDefinition) ([]HoldingRecord, FieldErrors) {
	errs := FieldErrors{}
	var records []HoldingRecord
	known := func(assetID int64) bool {
		return slices.ContainsFunc(assets, func(d AssetDefinition) bool { return d.ID == assetID })
	}
	for _, assetID := range slices.Sorted(maps.Keys(in.Shown)) {
		field := QuantityField(assetID)
		q, msg := parseQuantity(in.Quantities[assetID])
		if msg != "" {
			errs[field] = msg
			continue
		}
		shown, msg := parseQuantity(in.Shown[assetID])
		// Only a changed request sends a wrong shown quantity. The asset
		// definition of a listed asset can be gone after a delete of its last
		// holding record; an unchanged quantity of it saves nothing.
		if msg != "" || (!q.Equal(shown) && !known(assetID)) {
			errs[field] = staleRowMessage
			continue
		}
		if !q.Equal(shown) {
			records = append(records, HoldingRecord{AccountID: id, AssetID: assetID, HeldOn: on, Quantity: q})
		}
	}
	asset := strings.TrimSpace(in.Asset)
	if asset != "" || strings.TrimSpace(in.Quantity) != "" {
		assetID, err := strconv.ParseInt(asset, 10, 64)
		_, listed := in.Shown[assetID]
		switch {
		case err != nil || !known(assetID):
			errs[FieldAsset] = "資産を一覧から選んでください。"
		case listed || slices.ContainsFunc(held, func(h Holding) bool { return h.AssetID == assetID }):
			errs[FieldAsset] = "この資産は上の表にあります。表の数量を変えてください。"
		}
		q, msg := parseQuantity(in.Quantity)
		if msg != "" {
			errs[FieldQuantity] = msg
		}
		records = append(records, HoldingRecord{AccountID: id, AssetID: assetID, HeldOn: on, Quantity: q})
	}
	if len(errs) > 0 {
		return nil, errs
	}
	return records, nil
}

// parseQuantity returns the quantity in s, or the message for a wrong one.
func parseQuantity(s string) (decimal.Decimal, string) {
	s = strings.TrimSpace(s)
	switch {
	case s == "":
		return decimal.Decimal{}, "数量を入力してください。"
	case utf8.RuneCountInString(s) > MaxQuantityLength:
		return decimal.Decimal{}, "数量は" + strconv.Itoa(MaxQuantityLength) + "文字以内にしてください。"
	case !plainNumber.MatchString(s):
		return decimal.Decimal{}, "数量は半角の数字と小数点で入力してください。"
	}
	q, err := decimal.NewFromString(s)
	if err != nil {
		return decimal.Decimal{}, "数量は半角の数字と小数点で入力してください。"
	}
	if q.IsNegative() {
		return decimal.Decimal{}, "数量は0以上の数にしてください。"
	}
	return q, ""
}

// RecordMethod says how a holding record was saved.
type RecordMethod string

// The record methods of a holding record.
const (
	RecordAutomatic RecordMethod = "automatic"
	RecordManual    RecordMethod = "manual"
	RecordImport    RecordMethod = "import"
)

// Label is the word of the glossary for m.
func (m RecordMethod) Label() string {
	switch m {
	case RecordAutomatic:
		return "自動取得"
	case RecordManual:
		return "手動入力"
	case RecordImport:
		return "インポート"
	default:
		return string(m)
	}
}

// StoredRecord is one saved holding record, with the names of its account and
// its asset definition.
type StoredRecord struct {
	ID          int64
	AccountID   int64
	AccountName string
	// AssetID, AssetName, and AssetCode are those of the asset definition.
	AssetID   int64
	AssetName string
	AssetCode string
	// HeldOn is the day in Japan time, at midnight in UTC.
	HeldOn     time.Time
	Quantity   decimal.Decimal
	Method     RecordMethod
	RecordedAt time.Time
}

// Editable reports whether a page can edit and delete r: only a holding
// record of manual entry.
func (r StoredRecord) Editable() bool {
	return r.Method == RecordManual
}

// RecordedAtJapan is the time of saving of r in Japan time, to the minute.
func (r StoredRecord) RecordedAtJapan() string {
	return r.RecordedAt.In(japantime.Zone()).Format("2006-01-02 15:04")
}

// AccountRecords is every holding record of one account.
type AccountRecords struct {
	Account Account
	// Records are in the order of the date, the newest first.
	Records []StoredRecord
}

// ErrNotEditable means that a page cannot edit or delete the holding record,
// because it has automatic retrieval or import.
var ErrNotEditable = errors.New("asset: holding record not editable")
