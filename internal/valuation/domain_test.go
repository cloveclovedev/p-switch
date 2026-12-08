package valuation

import (
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"github.com/mkuri/p-switch/internal/asset"
	"github.com/mkuri/p-switch/internal/price"
)

var testDay = time.Date(2026, 1, 9, 0, 0, 0, 0, time.UTC)

// holding returns a holding of the asset id in account with the quantity q.
func holding(account, id int64, q string) asset.DayHolding {
	return asset.DayHolding{
		AccountID: account, AccountName: "Example Account", AssetID: id,
		AssetName: "Example Asset", AssetCode: "EXA", Kind: asset.KindStock,
		Quantity: decimal.RequireFromString(q), HeldOn: testDay,
	}
}

// yen returns a price in yen of the value v on testDay.
func yen(v string) price.YenPrice {
	return price.YenPrice{Value: decimal.RequireFromString(v), On: testDay}
}

func TestValueOn_ExactProduct(t *testing.T) {
	v := valueOn(testDay, []asset.DayHolding{holding(1, 10, "123.456789")},
		map[int64]price.YenPrice{10: yen("9876.54321")})
	if len(v.Positions) != 1 {
		t.Fatalf("Positions = %+v, want 1 position", v.Positions)
	}
	// 123.456789 × 9876.54321, computed by hand.
	want := "1219326.31112635269"
	if got := v.Positions[0].Value.String(); got != want {
		t.Errorf("Value = %s, want %s", got, want)
	}
	if got := v.Total.String(); got != want {
		t.Errorf("Total = %s, want %s", got, want)
	}
}

func TestValueOn_TotalIsSumOfUnroundedValues(t *testing.T) {
	v := valueOn(testDay, []asset.DayHolding{
		holding(1, 10, "0.3"),
		holding(1, 11, "0.7"),
		holding(2, 10, "1"),
	}, map[int64]price.YenPrice{10: yen("0.333"), 11: yen("0.667")})
	// 0.0999 + 0.4669 + 0.333
	if got, want := v.Total.String(), "0.8998"; got != want {
		t.Errorf("Total = %s, want %s", got, want)
	}
	if len(v.Positions) != 3 || len(v.LeftOut) != 0 {
		t.Errorf("Positions = %+v, LeftOut = %+v, want 3 positions and none left out", v.Positions, v.LeftOut)
	}
}

func TestValueOn_NoPriceIsLeftOut(t *testing.T) {
	estimated := yen("200")
	estimated.Estimated = true
	v := valueOn(testDay, []asset.DayHolding{
		holding(1, 10, "2"),
		holding(1, 11, "5"),
		holding(2, 12, "3"),
	}, map[int64]price.YenPrice{12: estimated})
	if got, want := v.Total.String(), "600"; got != want {
		t.Errorf("Total = %s, want %s", got, want)
	}
	if len(v.Positions) != 1 || v.Positions[0].AssetID != 12 || v.Positions[0].Price != estimated {
		t.Errorf("Positions = %+v, want the asset 12 with its price", v.Positions)
	}
	if len(v.LeftOut) != 2 || v.LeftOut[0].AssetID != 10 || v.LeftOut[1].AssetID != 11 {
		t.Fatalf("LeftOut = %+v, want the assets 10 and 11", v.LeftOut)
	}
	if !v.LeftOut[0].Value.IsZero() || !v.LeftOut[0].Quantity.Equal(decimal.RequireFromString("2")) {
		t.Errorf("LeftOut[0] = %+v, want the quantity 2 and no value", v.LeftOut[0])
	}
}

func TestValueOn_ZeroQuantityHasNoPosition(t *testing.T) {
	v := valueOn(testDay, []asset.DayHolding{holding(1, 10, "0"), holding(1, 11, "0")},
		map[int64]price.YenPrice{10: yen("100")})
	if len(v.Positions) != 0 || len(v.LeftOut) != 0 {
		t.Errorf("Positions = %+v, LeftOut = %+v, want none", v.Positions, v.LeftOut)
	}
	if !v.Total.IsZero() || !v.HasRecord {
		t.Errorf("Total = %s, HasRecord = %v, want 0 and true", v.Total, v.HasRecord)
	}
}

func TestValueOn_NoHolding(t *testing.T) {
	v := valueOn(testDay, nil, map[int64]price.YenPrice{10: yen("100")})
	if len(v.Positions) != 0 || len(v.LeftOut) != 0 || v.HasRecord {
		t.Errorf("valueOn without holdings = %+v, want no position and no holding record", v)
	}
	if got := v.Total.String(); got != "0" {
		t.Errorf("Total = %s, want 0", got)
	}
	if !v.On.Equal(testDay) {
		t.Errorf("On = %v, want %v", v.On, testDay)
	}
}

func TestEarlierDays(t *testing.T) {
	for _, tc := range []struct{ day, dayBefore, monthBefore string }{
		// February 2026 has no 31st, so a month before is its last day.
		{"2026-03-31", "2026-03-30", "2026-02-28"},
		// 2028 is a leap year, so February has a 29th.
		{"2028-03-30", "2028-03-29", "2028-02-29"},
		{"2026-01-15", "2026-01-14", "2025-12-15"},
		{"2026-03-01", "2026-02-28", "2026-02-01"},
		{"2026-01-01", "2025-12-31", "2025-12-01"},
		{"2026-05-31", "2026-05-30", "2026-04-30"},
		{"2026-12-31", "2026-12-30", "2026-11-30"},
	} {
		day, err := time.Parse(time.DateOnly, tc.day)
		if err != nil {
			t.Fatal(err)
		}
		dayBefore, monthBefore := earlierDays(day)
		if got := dayBefore.Format(time.DateOnly); got != tc.dayBefore {
			t.Errorf("day before %s = %s, want %s", tc.day, got, tc.dayBefore)
		}
		if got := monthBefore.Format(time.DateOnly); got != tc.monthBefore {
			t.Errorf("month before %s = %s, want %s", tc.day, got, tc.monthBefore)
		}
		if dayBefore.Location() != time.UTC || monthBefore.Location() != time.UTC ||
			dayBefore.Hour() != 0 || monthBefore.Hour() != 0 {
			t.Errorf("earlierDays(%s) = %v, %v, want midnight in UTC", tc.day, dayBefore, monthBefore)
		}
	}
}

func TestChangeFrom(t *testing.T) {
	earlier := testDay.AddDate(0, 0, -1)
	later := Valuation{On: testDay, Total: decimal.RequireFromString("1000.25"), HasRecord: true}
	for _, tc := range []struct {
		name      string
		earlier   Valuation
		amount    string
		available bool
	}{
		{"up", Valuation{On: earlier, Total: decimal.RequireFromString("900.5"), HasRecord: true}, "99.75", true},
		{"down", Valuation{On: earlier, Total: decimal.RequireFromString("1200"), HasRecord: true}, "-199.75", true},
		{"from zero quantities", Valuation{On: earlier, Total: decimal.Zero, HasRecord: true}, "1000.25", true},
		{"no holding record", Valuation{On: earlier, Total: decimal.Zero}, "0", false},
	} {
		got := changeFrom(tc.earlier, later)
		if got.Amount.String() != tc.amount || got.Available != tc.available || !got.From.Equal(earlier) {
			t.Errorf("%s: changeFrom = %+v, want %s, available %v, from %v", tc.name, got, tc.amount, tc.available, earlier)
		}
	}
}
