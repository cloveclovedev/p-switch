// Package price shows the prices of the assets and saves them.
package price

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/shopspring/decimal"

	"github.com/mkuri/p-switch/internal/core/japantime"
)

// ErrNotFound means that no asset definition has the id. The price pages
// also return it for an asset with the price method fixed, which has no saved
// prices, and for an unknown price or a price of such an asset.
var ErrNotFound = errors.New("price: not found")

// ErrNotEditable means that the price has the record method automatic or
// import, which a page cannot edit or delete.
var ErrNotEditable = errors.New("price: price not editable")

// errConstraint means that PostgreSQL refused a price for a constraint.
var errConstraint = errors.New("price: constraint broken")

// errConflict means that PostgreSQL stopped a transaction for another
// transaction at the same time, for example for a deadlock.
var errConflict = errors.New("price: conflict with another transaction")

// PriceMethod says how p-switch gets the price of an asset.
type PriceMethod string

// The price methods, as asset_definitions holds them.
const (
	PriceExchange PriceMethod = "exchange"
	PriceSource   PriceMethod = "source"
	PriceEstimate PriceMethod = "estimate"
	PriceFixed    PriceMethod = "fixed"
	PriceManual   PriceMethod = "manual"
)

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

// RecordMethod says how a price was saved.
type RecordMethod string

// The record methods, as prices holds them.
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

// Asset is an asset definition, with the items that the price pages show.
type Asset struct {
	ID          int64
	Name        string
	Code        string
	PriceMethod PriceMethod
	// Currency is the currency of the prices of the asset: the price
	// currency of the definition, or JPY for a definition without one.
	Currency string
}

// Price is one saved price of an asset.
type Price struct {
	ID int64
	// PricedOn is the date of the price, at midnight in UTC.
	PricedOn time.Time
	Value    decimal.Decimal
	Currency string
	Method   RecordMethod
	// Source is empty for a price without a source.
	Source string
	// BaseName and BaseCode are those of the base asset of an estimated
	// price. Both are empty for a price that is not estimated.
	BaseName    string
	BaseCode    string
	Coefficient decimal.Decimal
	RecordedAt  time.Time
}

// Estimated reports whether p is an estimated price, which has a base asset
// and a coefficient.
func (p Price) Estimated() bool {
	return p.BaseCode != ""
}

// Editable reports whether a page can edit and delete p: only a price of
// manual entry.
func (p Price) Editable() bool {
	return p.Method == RecordManual
}

// RecordedAtJapan is the time of saving of p in Japan time, to the minute.
func (p Price) RecordedAtJapan() string {
	return p.RecordedAt.In(japantime.Zone()).Format("2006-01-02 15:04")
}

// AssetPrices is every price of one asset.
type AssetPrices struct {
	Asset Asset
	// Prices are in the order of the date, the newest first.
	Prices []Price
}

// AssetPrice is one saved price with its asset definition.
type AssetPrice struct {
	Asset Asset
	Price Price
}

// yen is the currency of the prices in yen, and of every rate.
const yen = "JPY"

// Quote is a value in a currency.
type Quote struct {
	Value    decimal.Decimal
	Currency string
}

// YenPrice is the price in yen of one unit of an asset on a day.
type YenPrice struct {
	Value decimal.Decimal
	// On is the date of the saved price that Value uses, at midnight in UTC.
	// It is zero for an asset with the price method fixed, which uses no
	// saved price.
	On time.Time
	// Estimated reports whether the saved price that Value uses is an
	// estimated price, which has a base asset and a coefficient.
	Estimated bool
}

// assetOn is an asset definition with its newest price on or before a day.
type assetOn struct {
	ID     int64
	Method PriceMethod
	// Currency is the price currency of the asset definition. It is empty
	// for the price methods without one.
	Currency string
	// Newest is the saved price with the newest date on or before the day,
	// and nil when no such price exists.
	Newest *Dated
	// Estimated reports whether Newest has a base asset and a coefficient.
	Estimated bool
	// UnitSize is the price unit size of the asset definition: the number of
	// units that one price covers.
	UnitSize int64
}

// Price returns the price of a on the day, and whether one exists. An asset
// with the price method fixed has the price 1 in its price currency, without
// a saved price.
func (a assetOn) Price() (Quote, bool) {
	if a.Method == PriceFixed {
		return Quote{Value: decimal.NewFromInt(1), Currency: a.Currency}, true
	}
	if a.Newest == nil {
		return Quote{}, false
	}
	return a.Newest.Quote, true
}

// yenPrice returns the price in yen of one unit of a on the day, as InYen
// computes it, and whether one exists. rateOn returns the price in yen of one
// unit of a currency on the day, and a result that is not valid when no rate
// exists. yenPrice calls rateOn only for a price in another currency than
// yen.
func (a assetOn) yenPrice(rateOn func(currency string) (decimal.NullDecimal, error)) (YenPrice, bool, error) {
	price, ok := a.Price()
	if !ok {
		return YenPrice{}, false, nil
	}
	var rate decimal.NullDecimal
	if price.Currency != yen {
		var err error
		if rate, err = rateOn(price.Currency); err != nil {
			return YenPrice{}, false, err
		}
	}
	v, ok := InYen(price, rate, a.UnitSize)
	if !ok {
		return YenPrice{}, false, nil
	}
	p := YenPrice{Value: v}
	if a.Method != PriceFixed {
		p.On, p.Estimated = a.Newest.On, a.Estimated
	}
	return p, true, nil
}

// DayPrices is the price in yen of one unit of every asset definition on one
// day, as PricesInYen returns it for that day.
type DayPrices struct {
	// On is the day, at midnight in UTC.
	On     time.Time
	Prices map[int64]YenPrice
}

// periodPrice is a saved price of an asset, and whether it is estimated.
type periodPrice struct {
	Dated
	Estimated bool
}

// assetPeriod is an asset definition with its saved prices of a period: the
// newest price on or before the first day, and every price after the first
// day up to the last day.
type assetPeriod struct {
	// asset holds the id, the price method, the price currency, and the
	// price unit size. Its Newest is nil.
	asset assetOn
	// prices are in the order of the date, the oldest first.
	prices []periodPrice
}

// on returns a as an asset definition with its newest price on or before
// day. day is in the period of a.
func (a assetPeriod) on(day time.Time) assetOn {
	asset := a.asset
	if i := newestOn(a.prices, day, func(p periodPrice) time.Time { return p.On }); i >= 0 {
		p := a.prices[i]
		asset.Newest, asset.Estimated = &p.Dated, p.Estimated
	}
	return asset
}

// newestOn returns the index of the last element of s with a date on or
// before day, and -1 when no such element exists. s is in the order of the
// date, the oldest first, and date returns the date of an element.
func newestOn[T any](s []T, day time.Time, date func(T) time.Time) int {
	return sort.Search(len(s), func(i int) bool { return date(s[i]).After(day) }) - 1
}

// InYen returns the price in yen of one unit of an asset with price, and
// whether one exists. rate is the price in yen of one unit of the currency of
// price, and is not valid when no rate exists. A price in yen needs no rate.
// unitSize is the price unit size of the asset, 1 or more: the number of
// units that price covers. The price in yen is price, times rate for a
// price in another currency, divided by unitSize. The product is exact. The
// quotient is exact when the division ends, and is rounded half up to 16
// decimal places (decimal.DivisionPrecision) otherwise. A positive price
// whose quotient rounds to 0 has no price in yen, because a price of 0 cannot
// be saved or divided by.
func InYen(price Quote, rate decimal.NullDecimal, unitSize int64) (decimal.Decimal, bool) {
	v := price.Value
	if price.Currency != yen {
		if !rate.Valid {
			return decimal.Decimal{}, false
		}
		v = v.Mul(rate.Decimal)
	}
	q := perUnit(v, unitSize)
	if q.IsZero() && !v.IsZero() {
		return decimal.Decimal{}, false
	}
	return q, true
}

// perUnit returns v divided by unitSize, 1 or more. The quotient is exact
// when the division ends, and is rounded half up to 16 decimal places
// (decimal.DivisionPrecision) otherwise.
func perUnit(v decimal.Decimal, unitSize int64) decimal.Decimal {
	if unitSize == 1 {
		return v
	}
	size := decimal.NewFromInt(unitSize)
	// The quotient ends when the divisor that remains after the common
	// factors with the digits of v has no prime factor other than 2 and 5.
	// Each factor 2 or 5 needs one more decimal place than v has.
	common := new(big.Int).GCD(nil, nil, new(big.Int).Abs(v.Coefficient()), big.NewInt(unitSize))
	rest := unitSize / common.Int64()
	var twos, fives int32
	for ; rest%2 == 0; rest /= 2 {
		twos++
	}
	for ; rest%5 == 0; rest /= 5 {
		fives++
	}
	if rest != 1 {
		return v.DivRound(size, int32(decimal.DivisionPrecision))
	}
	return v.DivRound(size, max(0, max(twos, fives)-v.Exponent()))
}

// FieldErrors maps the name of a wrong field to its message for the user.
type FieldErrors map[string]string

// The names of the fields of the price form. FieldForm is the place of an
// error of the whole form.
const (
	FieldDate  = "date"
	FieldValue = "value"
	FieldForm  = "form"
)

// MaxValueLength is the most characters of a value. It keeps the value far
// inside the range of NUMERIC.
const MaxValueLength = 100

// plainNumber matches a number without an exponent, with an optional sign.
var plainNumber = regexp.MustCompile(`^[+-]?[0-9]+(\.[0-9]+)?$`)

// PriceInput is a price as the user entered it.
type PriceInput struct {
	Date  string
	Value string
}

// NewPrice is a price of an asset before it is saved. The store sets the time
// of saving.
type NewPrice struct {
	AssetID int64
	// PricedOn is the date of the price, at midnight in UTC.
	PricedOn time.Time
	Value    decimal.Decimal
	Currency string
	Method   RecordMethod
	// Source is empty for a price without a source.
	Source string
	// BaseID is the base asset of an estimated price, and 0 for a price that
	// is not estimated. Coefficient is used only with a BaseID.
	BaseID      int64
	Coefficient decimal.Decimal
}

// estimate is an asset definition with the price method estimate, with the
// items that its estimated price needs.
type estimate struct {
	AssetID     int64
	BaseID      int64
	Coefficient decimal.Decimal
}

// Price returns the estimated price of e on the day on, from baseYen, the
// price in yen of one unit of the base asset on that day. The product is exact, without
// rounding.
func (e estimate) Price(on time.Time, baseYen decimal.Decimal) NewPrice {
	return NewPrice{
		AssetID: e.AssetID, PricedOn: on, Value: baseYen.Mul(e.Coefficient), Currency: yen,
		Method: RecordAutomatic, BaseID: e.BaseID, Coefficient: e.Coefficient,
	}
}

// Source gives the latest price of an asset from one price source. It uses
// no type of this package, so that an adapter of a source does not import it.
// The job calls the sources one at a time, so an adapter limits each call
// with its own time limit, and returns when ctx ends. The text of an error
// goes into the log and into the run record of the job, so it holds no
// secret, such as a URL with a key.
//
// An error with the method RetryAfter() time.Duration asks the job to wait.
// The job waits that long, at least 1 second, and calls Latest once again
// for the same code. A wait above 60 seconds, and a second request to wait,
// are failures of the asset.
type Source interface {
	// Latest returns the latest price of the asset with code in currency,
	// and the date of the price as the source gives it.
	Latest(ctx context.Context, code, currency string) (value decimal.Decimal, on time.Time, err error)
}

// RateSource gives the latest rate in yen of a currency from one price
// source, with the same rules as Source: its own time limit on each call, no
// secret in the text of an error, and an error with RetryAfter() to ask the
// job to wait.
type RateSource interface {
	// RateInYen returns the latest price in yen of one unit of currency,
	// and the date of the rate as the source gives it.
	RateInYen(ctx context.Context, currency string) (value decimal.Decimal, on time.Time, err error)
}

// Rates is the source of the rates of the job, with the name of the source
// that each saved rate holds.
type Rates struct {
	Name   string
	Source RateSource
}

// waitRequest is an error of a source that asks the caller to wait before
// the next call. An adapter returns such an error with the method
// RetryAfter, so that it does not import this package.
type waitRequest interface {
	error
	// RetryAfter is the time that the caller waits before the next call.
	RetryAfter() time.Duration
}

// maxWait is the longest wait that the job takes for a source. A longer wait
// is a failure of the asset, so that one asset does not hold the run for
// long.
const maxWait = 60 * time.Second

// minWait is the shortest wait that the job takes for a source. A request to
// wait for 0 or less, such as a time in the past, gets this wait, so that the
// second call never comes at once.
const minWait = time.Second

// sourced is an asset definition with the price method source, with the
// items that the retrieval of its price needs.
type sourced struct {
	AssetID  int64
	Code     string
	Currency string
	// Source is the name of the price source, as price_source holds it.
	Source string
}

// Price returns the automatic price of s from the value and the date on that
// its source gave. The date is the calendar day of on in its own location.
// The value stays as it is, without rounding. A value of 0 or less, a zero
// on, and a day after today are errors. today is the day in Japan time, at
// midnight in UTC.
func (s sourced) Price(value decimal.Decimal, on, today time.Time) (NewPrice, error) {
	day, err := sourceDay(value, on, today)
	if err != nil {
		return NewPrice{}, err
	}
	return NewPrice{
		AssetID: s.AssetID, PricedOn: day, Value: value,
		Currency: s.Currency, Method: RecordAutomatic, Source: s.Source,
	}, nil
}

// sourceDay checks the value and the date on that a source gave, and
// returns the calendar day of on in its own location, at midnight in UTC. A
// value of 0 or less, a zero on, and a day after today are errors. today is
// the day in Japan time, at midnight in UTC.
func sourceDay(value decimal.Decimal, on, today time.Time) (time.Time, error) {
	if !value.IsPositive() {
		return time.Time{}, withKind(kindNotPositive, fmt.Errorf("the value %s is not greater than 0", value))
	}
	if on.IsZero() {
		return time.Time{}, withKind(kindNoDate, errors.New("the source gave no date"))
	}
	y, m, d := on.Date()
	day := time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
	if day.After(today) {
		return time.Time{}, withKind(kindFutureDate,
			fmt.Errorf("the date %s is after today (%s)", day.Format(time.DateOnly), today.Format(time.DateOnly)))
	}
	return day, nil
}

// failureKind is the kind of the failure of one asset or one rate in the
// retrieval of the prices. The text of a failure that leaves the home server
// names the failure only by its kind, so that it holds no amount and no
// quantity.
type failureKind string

// The kinds of a failure. An error that is not on this list, such as an
// error of a source, has the kind kindUnknown.
const (
	kindUnknown      failureKind = "error"
	kindNoSource     failureKind = "no source"
	kindNoRateSource failureKind = "no rate source"
	kindNoSourceName failureKind = "no source name"
	kindNotPositive  failureKind = "value not positive"
	kindNoDate       failureKind = "no date"
	kindFutureDate   failureKind = "date after today"
	kindLongWait     failureKind = "wait too long"
	kindSecondWait   failureKind = "second wait"
)

// kindError is an error with its kind of failure. Its text is the text of
// err.
type kindError struct {
	kind failureKind
	err  error
}

func (e *kindError) Error() string { return e.err.Error() }

func (e *kindError) Unwrap() error { return e.err }

// withKind returns err with the kind k.
func withKind(k failureKind, err error) error {
	return &kindError{kind: k, err: err}
}

// kindOf returns the kind of the first error in the tree of err that has
// one, and kindUnknown when no error has one.
func kindOf(err error) failureKind {
	var k *kindError
	if errors.As(err, &k) {
		return k.kind
	}
	return kindUnknown
}

// retrievalFailure is the failure of one asset or one rate in the retrieval
// of the prices.
type retrievalFailure struct {
	// target names the asset by its source and its code, or the rate by
	// "rate" and its currency.
	target string
	// externalTarget is the target in the text that may leave the home
	// server. It is empty when it is the same as target.
	externalTarget string
	err            error
}

func (f retrievalFailure) Error() string { return f.target + ": " + f.err.Error() }

func (f retrievalFailure) Unwrap() error { return f.err }

// external returns the text of f that may leave the home server: the target
// and the kind of the error.
func (f retrievalFailure) external() string {
	target := f.externalTarget
	if target == "" {
		target = f.target
	}
	return target + ": " + string(kindOf(f.err))
}

// retrievalError is the error of a retrieval with failed assets or rates.
// Its text is the text of err, which names each failure with its reason.
type retrievalError struct {
	err      error
	failures []retrievalFailure
}

func (e *retrievalError) Error() string { return e.err.Error() }

func (e *retrievalError) Unwrap() error { return e.err }

// FailureReasonExternal returns the reason of the failure that may leave the
// home server: one line for each failed asset and rate, with its target and
// the kind of its error.
func (e *retrievalError) FailureReasonExternal() string {
	lines := make([]string, len(e.failures))
	for i, f := range e.failures {
		lines[i] = f.external()
	}
	return strings.Join(lines, "\n")
}

// NewRate is an automatic rate of a currency before it is saved: the price
// in yen of one unit of the currency. The store sets the time of saving.
type NewRate struct {
	// Currency is the currency of the rate, never JPY.
	Currency string
	// PricedOn is the date of the rate, at midnight in UTC.
	PricedOn time.Time
	Value    decimal.Decimal
	// Source is the name of the source of the rate.
	Source string
}

// rate returns the automatic rate of currency from the value and the date on
// that the source with the name source gave, with the checks of
// sourced.Price. today is the day in Japan time, at midnight in UTC.
func rate(currency, source string, value decimal.Decimal, on, today time.Time) (NewRate, error) {
	day, err := sourceDay(value, on, today)
	if err != nil {
		return NewRate{}, err
	}
	return NewRate{Currency: currency, PricedOn: day, Value: value, Source: source}, nil
}

// Price returns the price of manual entry of a that in describes, or every
// wrong field. today is the day in Japan time, at midnight in UTC. A date
// after today is wrong.
func (in PriceInput) Price(a Asset, today time.Time) (NewPrice, FieldErrors) {
	errs := FieldErrors{}
	on, msg := parseDate(in.Date, today)
	if msg != "" {
		errs[FieldDate] = msg
	}
	v, msg := parseValue(in.Value)
	if msg != "" {
		errs[FieldValue] = msg
	}
	if len(errs) > 0 {
		return NewPrice{}, errs
	}
	return NewPrice{AssetID: a.ID, PricedOn: on, Value: v, Currency: a.Currency, Method: RecordManual}, nil
}

// parseDate returns the day in s, at midnight in UTC, or the message for a
// wrong one. A day after today is wrong.
func parseDate(s string, today time.Time) (time.Time, string) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, "日付を入力してください。"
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

// parseValue returns the value in s, or the message for a wrong one. A value
// is a plain decimal number greater than 0.
func parseValue(s string) (decimal.Decimal, string) {
	s = strings.TrimSpace(s)
	switch {
	case s == "":
		return decimal.Decimal{}, "値を入力してください。"
	case utf8.RuneCountInString(s) > MaxValueLength:
		return decimal.Decimal{}, "値は" + strconv.Itoa(MaxValueLength) + "文字以内にしてください。"
	case !plainNumber.MatchString(s):
		return decimal.Decimal{}, "値は半角の数字と小数点で入力してください。"
	}
	v, err := decimal.NewFromString(s)
	if err != nil {
		return decimal.Decimal{}, "値は半角の数字と小数点で入力してください。"
	}
	if !v.IsPositive() {
		return decimal.Decimal{}, "値は0より大きい数にしてください。"
	}
	return v, ""
}

// FieldCoefficient is the name of the field of the new coefficient.
const FieldCoefficient = "coefficient"

// Dated is a value in a currency on a date.
type Dated struct {
	Quote
	// On is the date of the value, at midnight in UTC. It is zero for the
	// price 1 of an asset with the price method fixed, which has no date.
	On time.Time
}

// Estimate is a price of manual entry of an asset with the price method
// estimate, with the base asset and the coefficient of its definition.
type Estimate struct {
	AssetPrice
	BaseID   int64
	BaseName string
	BaseCode string
	// BaseMethod and BaseCurrency are those of the base asset. BaseCurrency
	// is the price currency of the definition, or JPY without one.
	BaseMethod   PriceMethod
	BaseCurrency string
	// BaseUnitSize is the price unit size of the base asset.
	BaseUnitSize int64
	Coefficient  decimal.Decimal
	// ChangedOn is the date of the change of the coefficient, at midnight in
	// UTC.
	ChangedOn time.Time
}

// Proposal is a new coefficient for an asset with the price method estimate,
// from a price of manual entry and the price in yen of the base asset.
type Proposal struct {
	Estimate
	// BasePrice is the price of the base asset that the new coefficient
	// uses, and nil when no such price exists.
	BasePrice *Dated
	// Rate is the price in yen of one unit of the currency of BasePrice, and
	// nil for a price in yen or when no such rate exists.
	Rate *Dated
	// BaseYen is the price in yen of one unit of the base asset, and New the
	// new coefficient. Both are valid only when OK or OutOfRange is true.
	BaseYen decimal.Decimal
	New     decimal.Decimal
	// OutOfRange reports that New rounds to 0 or is longer than
	// MaxValueLength, so that the apply refuses it.
	OutOfRange bool
	OK         bool
}

// basePriceDay returns the latest date of the price of the base asset for a
// manual price on the day on. A Japanese fund computes its value of a day
// from the close of the same day in Japan, and from the close of the day
// before abroad, with the rate of the same day. currency is the currency of
// the prices of the base asset.
func basePriceDay(currency string, on time.Time) time.Time {
	if currency == yen {
		return on
	}
	return on.AddDate(0, 0, -1)
}

// NewCoefficient returns the coefficient that makes base, the price in yen
// of one unit of the base asset, give the price manual. The quotient has 16 decimal places
// (decimal.DivisionPrecision).
func NewCoefficient(manual, base decimal.Decimal) decimal.Decimal {
	return manual.Div(base)
}

// wrongCoefficient is the message for a posted coefficient that is not a
// plain number greater than 0. The page posts the value that it computed, so
// only a changed request gets it.
const wrongCoefficient = "係数は半角の数字と小数点で書いた0より大きい数にしてください。"

// parseCoefficient returns the coefficient in s, or the message for a wrong
// one. A coefficient is a plain decimal number greater than 0.
func parseCoefficient(s string) (decimal.Decimal, string) {
	s = strings.TrimSpace(s)
	if s == "" || utf8.RuneCountInString(s) > MaxValueLength || !plainNumber.MatchString(s) {
		return decimal.Decimal{}, wrongCoefficient
	}
	c, err := decimal.NewFromString(s)
	if err != nil || !c.IsPositive() {
		return decimal.Decimal{}, wrongCoefficient
	}
	return c, ""
}

// NewestPrice is an asset definition that has a saved price, with the date of
// its newest saved price.
type NewestPrice struct {
	AssetID int64
	Name    string
	Code    string
	// PricedOn is the date of the newest saved price, at midnight in UTC.
	PricedOn time.Time
	// EstimatedBy are the ids of the asset definitions with the price method
	// estimate whose base asset is this asset, in the order of registration.
	EstimatedBy []int64
}

// assetNewest is an asset definition except the price method fixed, with the
// date of its newest saved price. Store.NewestPrices reads it.
type assetNewest struct {
	ID   int64
	Name string
	Code string
	// BaseID is the id of the base asset of an asset with the price method
	// estimate, and 0 for the other price methods.
	BaseID int64
	// PricedOn is the date of the newest saved price, and zero when the
	// asset has no saved price.
	PricedOn time.Time
}

// newestPrices returns each asset of assets that has a saved price, in the
// same order, with the ids of the assets of assets that estimate their price
// from it. assets are in the order of registration.
func newestPrices(assets []assetNewest) []NewestPrice {
	estimatedBy := map[int64][]int64{}
	for _, a := range assets {
		if a.BaseID != 0 {
			estimatedBy[a.BaseID] = append(estimatedBy[a.BaseID], a.ID)
		}
	}
	var prices []NewestPrice
	for _, a := range assets {
		if a.PricedOn.IsZero() {
			continue
		}
		prices = append(prices, NewestPrice{
			AssetID: a.ID, Name: a.Name, Code: a.Code, PricedOn: a.PricedOn, EstimatedBy: estimatedBy[a.ID],
		})
	}
	return prices
}

// Coefficient is an asset definition with the price method estimate, with the
// date of the last change of its coefficient.
type Coefficient struct {
	AssetID int64
	Name    string
	Code    string
	// ChangedOn is the date of the last change of the coefficient, at
	// midnight in UTC.
	ChangedOn time.Time
}
