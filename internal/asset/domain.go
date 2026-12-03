// Package asset registers, edits, marks, and deletes the accounts, and
// registers the asset definitions.
package asset

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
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

// ErrNotFound means that no account has the id.
var ErrNotFound = errors.New("asset: account not found")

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
	switch {
	case a.Name == "":
		errs[FieldName] = "表示用の名前を入力してください。"
	case !utf8.ValidString(a.Name) || strings.ContainsRune(a.Name, 0):
		// PostgreSQL refuses text with these bytes.
		errs[FieldName] = "表示用の名前に使えない文字があります。"
	case utf8.RuneCountInString(a.Name) > MaxNameLength:
		errs[FieldName] = "表示用の名前は200文字以内にしてください。"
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
	PriceManual   PriceMethod = "manual"
)

// PriceMethods lists the price methods of the pages in their order.
var PriceMethods = []PriceMethod{PriceExchange, PriceSource, PriceManual}

// Label is the word of the glossary for m.
func (m PriceMethod) Label() string {
	switch m {
	case PriceExchange:
		return "暗号資産取引所"
	case PriceSource:
		return "価格の情報源"
	case PriceManual:
		return "手動入力"
	default:
		return string(m)
	}
}

// needsCurrency reports whether the method has a price currency.
func (m PriceMethod) needsCurrency() bool {
	return m == PriceSource || m == PriceManual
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

// AssetDefinition is one asset definition. Currency and Source are empty when
// the price method has no such item.
type AssetDefinition struct {
	ID          int64
	Name        string
	Code        string
	Kind        Kind
	PriceMethod PriceMethod
	Currency    Currency
	Source      Source
}

// The names of the fields of an asset definition form, beside FieldName.
const (
	FieldCode        = "code"
	FieldKind        = "kind"
	FieldPriceMethod = "price_method"
	FieldCurrency    = "price_currency"
	FieldSource      = "price_source"
)

// MaxCodeLength is the most characters of a code. It keeps the entry of the
// unique index of the code far below the limit of PostgreSQL.
const MaxCodeLength = 200

// errCodeTaken means that another asset definition has the code.
var errCodeTaken = errors.New("asset: code taken")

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
}

// Definition returns the asset definition that in describes. The display name
// and the code lose their surrounding spaces, and the code turns to upper
// case. The definition keeps only the items of its price method. Every wrong
// field has an entry in the errors.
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
	switch {
	case !slices.Contains(Kinds, d.Kind):
		errs[FieldKind] = "資産の種類は一覧から選んでください。"
	case d.Kind == KindCash && slices.Contains(PriceMethods, d.PriceMethod):
		// Cash always uses the fixed price, which these pages do not offer.
		errs[FieldKind] = "現金の価格の取得方法は固定だけです。ほかの資産の種類を選んでください。"
	}
	if !slices.Contains(PriceMethods, d.PriceMethod) {
		errs[FieldPriceMethod] = "価格の取得方法は暗号資産取引所、価格の情報源、手動入力から選んでください。"
	}
	if d.PriceMethod.needsCurrency() {
		d.Currency = Currency(in.Currency)
		if !slices.Contains(Currencies, d.Currency) {
			errs[FieldCurrency] = "価格の通貨は日本円（JPY）か米ドル（USD）から選んでください。"
		}
	}
	if d.PriceMethod == PriceSource {
		d.Source = Source(in.Source)
		if !slices.Contains(Sources, d.Source) {
			errs[FieldSource] = "価格の情報源はYahoo Financeか投信情報APIから選んでください。"
		}
	}
	if len(errs) > 0 {
		return AssetDefinition{}, errs
	}
	return d, nil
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
