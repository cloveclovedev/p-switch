// Package valuation computes the value of the assets held on a day from the
// holding records and the prices.
package valuation

import (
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
