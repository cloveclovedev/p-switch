// Package price shows the prices of the assets.
package price

import (
	"errors"
	"time"

	"github.com/shopspring/decimal"
)

// japan is the time zone of Japan, which has no daylight saving time.
var japan = time.FixedZone("JST", 9*60*60)

// ErrNotFound means that no asset definition with prices has the id: the id
// is unknown, or the asset has the price method fixed.
var ErrNotFound = errors.New("price: not found")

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
}

// Price is one saved price of an asset.
type Price struct {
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

// RecordedAtJapan is the time of saving of p in Japan time, to the minute.
func (p Price) RecordedAtJapan() string {
	return p.RecordedAt.In(japan).Format("2006-01-02 15:04")
}

// AssetPrices is every price of one asset.
type AssetPrices struct {
	Asset Asset
	// Prices are in the order of the date, the newest first.
	Prices []Price
}
