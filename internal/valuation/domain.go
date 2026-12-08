// Package valuation computes the value of the assets held on a day from the
// holding records and the prices.
package valuation

import (
	"fmt"
	"slices"
	"time"

	"github.com/shopspring/decimal"

	"github.com/mkuri/p-switch/internal/asset"
	"github.com/mkuri/p-switch/internal/price"
)

// Position is the quantity held of one asset in one account on a day, with
// its price in yen and its value.
type Position struct {
	AccountID   int64
	AccountName string
	// AssetID, AssetName, AssetCode, and Kind are those of the asset
	// definition.
	AssetID   int64
	AssetName string
	AssetCode string
	Kind      asset.Kind
	Quantity  decimal.Decimal
	// HeldOn is the date of the holding record that gives Quantity, at
	// midnight in UTC.
	HeldOn time.Time
	// Price is the price in yen of one unit on the day, with the date of the
	// saved price and whether it is estimated. It is zero for a position
	// without a price in yen.
	Price price.YenPrice
	// Value is Quantity times the price in yen. The multiplication does not
	// round. The price in yen of one unit follows the rules of
	// price.Service.PricesInYen, which can round the division by the price
	// unit size. It is zero for a position without a price in yen.
	Value decimal.Decimal
}

// Valuation is the value of the assets held on one day.
type Valuation struct {
	// On is the day in Japan time, at midnight in UTC.
	On time.Time
	// Positions are the positions with a price in yen, in the order of the
	// account id and then the asset definition id.
	Positions []Position
	// Total is the sum of the values of Positions, without rounding.
	Total decimal.Decimal
	// LeftOut are the positions without a price in yen on the day, in the
	// same order. They are not in Total.
	LeftOut []Position
	// HasRecord reports whether a holding record exists on or before the day.
	HasRecord bool
}

// TodayValuation is the valuation of today, with the changes of its total
// from the day before and from a month before.
type TodayValuation struct {
	Valuation
	FromDayBefore   Change
	FromMonthBefore Change
	Allocation      Allocation
}

// valueOn returns the valuation of the day on from the quantities held on
// that day and the prices in yen on that day by the id of the asset
// definition. A quantity of 0 gives no position. An asset without a price in
// yen is left out of the total. It multiplies and adds in decimal, without
// rounding. The prices in yen come as PricesInYen gives them.
func valueOn(on time.Time, holdings []asset.DayHolding, prices map[int64]price.YenPrice) Valuation {
	v := Valuation{On: on, Total: decimal.Zero, HasRecord: len(holdings) > 0}
	for _, h := range holdings {
		if !h.Quantity.IsPositive() {
			continue
		}
		p := Position{
			AccountID:   h.AccountID,
			AccountName: h.AccountName,
			AssetID:     h.AssetID,
			AssetName:   h.AssetName,
			AssetCode:   h.AssetCode,
			Kind:        h.Kind,
			Quantity:    h.Quantity,
			HeldOn:      h.HeldOn,
			Value:       decimal.Zero,
		}
		yen, ok := prices[h.AssetID]
		if !ok {
			v.LeftOut = append(v.LeftOut, p)
			continue
		}
		p.Price = yen
		p.Value = h.Quantity.Mul(yen.Value)
		v.Total = v.Total.Add(p.Value)
		v.Positions = append(v.Positions, p)
	}
	return v
}

// Change is the change of the total from an earlier day.
type Change struct {
	// From is the earlier day, at midnight in UTC.
	From time.Time
	// Amount is the total of the later day minus the total of From, without
	// rounding. It is zero when Available is false.
	Amount decimal.Decimal
	// Available reports whether a holding record exists on or before From.
	Available bool
}

// changeFrom returns the change of the total from earlier to later. The
// change is not available when earlier has no holding record. It is the
// plain difference of the totals, so an asset that is left out of only one
// of the two days counts in the change at its full value.
func changeFrom(earlier, later Valuation) Change {
	if !earlier.HasRecord {
		return Change{From: earlier.On, Amount: decimal.Zero}
	}
	return Change{From: earlier.On, Amount: later.Total.Sub(earlier.Total), Available: true}
}

// earlierDays returns the day before day and the day a month before day. The
// day before is day minus one day. A month before is the same day number in
// the earlier month, or the last day of the earlier month when that month
// has no such day. day is at midnight in UTC, and so are the results.
func earlierDays(day time.Time) (dayBefore, monthBefore time.Time) {
	y, m, d := day.Date()
	// The day 0 of a month is the last day of the month before it.
	last := time.Date(y, m, 0, 0, 0, 0, 0, time.UTC)
	monthBefore = time.Date(last.Year(), last.Month(), min(d, last.Day()), 0, 0, 0, 0, time.UTC)
	return day.AddDate(0, 0, -1), monthBefore
}

// Allocation is the allocation of the total of a day in three views. The
// positions left out of the total are in no item. Each view lists its items
// in the order of the value, the largest first.
type Allocation struct {
	ByAsset   []Item
	ByAccount []Item
	ByKind    []Item
}

// Item is one item of an allocation.
type Item struct {
	// Name is the display name of the asset or the account, or the label of
	// the asset kind.
	Name string
	// Code is the code of the asset in the view by asset. It is empty in the
	// other views.
	Code string
	// Value is the sum of the values of the positions of the item, without
	// rounding.
	Value decimal.Decimal
	// Share is Value divided by the total, times 100. It is not rounded to
	// a decimal place for display. A division that does not end rounds to
	// decimal.DivisionPrecision decimal places. It is zero when the total is
	// zero.
	Share decimal.Decimal
}

// allocate returns the allocation of the valuation v by asset, by account,
// and by asset kind.
func allocate(v Valuation) Allocation {
	return Allocation{
		ByAsset: group(v, func(p Position) int64 { return p.AssetID },
			func(p Position) Item { return Item{Name: p.AssetName, Code: p.AssetCode} }),
		ByAccount: group(v, func(p Position) int64 { return p.AccountID },
			func(p Position) Item { return Item{Name: p.AccountName} }),
		ByKind: group(v, func(p Position) asset.Kind { return p.Kind },
			func(p Position) Item { return Item{Name: p.Kind.Label()} }),
	}
}

// hundred turns a ratio into a percentage.
var hundred = decimal.NewFromInt(100)

// group returns one item for each key of the positions of v, with the sum of
// their values and its share of the total of v. item gives the name and the
// code of the item from its first position. The items are in the order of
// the value, the largest first. Items of the same value keep the order of
// their first position.
func group[K comparable](v Valuation, key func(Position) K, item func(Position) Item) []Item {
	var items []Item
	index := map[K]int{}
	for _, p := range v.Positions {
		k := key(p)
		i, ok := index[k]
		if !ok {
			i = len(items)
			index[k] = i
			it := item(p)
			it.Value = decimal.Zero
			items = append(items, it)
		}
		items[i].Value = items[i].Value.Add(p.Value)
	}
	for i := range items {
		items[i].Share = decimal.Zero
		if !v.Total.IsZero() {
			items[i].Share = items[i].Value.Mul(hundred).Div(v.Total)
		}
	}
	slices.SortStableFunc(items, func(a, b Item) int { return b.Value.Cmp(a.Value) })
	return items
}

// Period is the length of a trend that ends today.
type Period int

const (
	// PeriodMonth starts a month before today, as earlierDays gives it.
	PeriodMonth Period = iota
	// PeriodYear starts on the same month and day of the year before today.
	PeriodYear
	// PeriodAll starts on the date of the oldest holding record.
	PeriodAll
)

// DayTotal is the total of one day of a trend, with its breakdown by asset
// kind.
type DayTotal struct {
	// On is the day in Japan time, at midnight in UTC.
	On time.Time
	// Total is the total of the valuation of the day, as Service.On gives
	// it.
	Total decimal.Decimal
	// ByKind holds one value for each asset kind, in the order of
	// asset.Kinds. A kind without a position on the day has the value 0. The
	// positions left out of the total are in no kind, so the values add up
	// to Total.
	ByKind []KindValue
}

// KindValue is the sum of the values of the positions of one asset kind on a
// day, without rounding.
type KindValue struct {
	Kind  asset.Kind
	Value decimal.Decimal
}

// valid reports whether p is one of the periods PeriodMonth, PeriodYear, and
// PeriodAll.
func (p Period) valid() bool {
	return p == PeriodMonth || p == PeriodYear || p == PeriodAll
}

// dayTotal returns the total of the valuation v, with the value of each asset
// kind of asset.Kinds. It returns an error for a position of a kind that is
// not in asset.Kinds.
func dayTotal(v Valuation) (DayTotal, error) {
	byKind := make([]KindValue, len(asset.Kinds))
	index := make(map[asset.Kind]int, len(asset.Kinds))
	for i, k := range asset.Kinds {
		byKind[i] = KindValue{Kind: k, Value: decimal.Zero}
		index[k] = i
	}
	for _, p := range v.Positions {
		i, ok := index[p.Kind]
		if !ok {
			return DayTotal{}, fmt.Errorf("valuation: asset kind %q of the asset %d is not in asset.Kinds", p.Kind, p.AssetID)
		}
		byKind[i].Value = byKind[i].Value.Add(p.Value)
	}
	return DayTotal{On: v.On, Total: v.Total, ByKind: byKind}, nil
}

// firstDay returns the first day of the period that ends on today. A month
// starts on the day a month before today of earlierDays. A year starts on
// the same month and day of the year before, or on 02-28 for 02-29. No
// period starts before oldest, the date of the oldest holding record, so the
// whole period starts on oldest. today and oldest are at midnight in UTC, and
// so is the result. It reports false for an unknown period.
func firstDay(period Period, today, oldest time.Time) (time.Time, bool) {
	var first time.Time
	switch period {
	case PeriodMonth:
		_, first = earlierDays(today)
	case PeriodYear:
		y, m, d := today.Date()
		// The day 0 of the next month is the last day of the month.
		last := time.Date(y-1, m+1, 0, 0, 0, 0, 0, time.UTC)
		first = time.Date(y-1, m, min(d, last.Day()), 0, 0, 0, 0, time.UTC)
	case PeriodAll:
		first = oldest
	default:
		return time.Time{}, false
	}
	if first.Before(oldest) {
		first = oldest
	}
	return first, true
}
