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

// held returns a holding of the asset id in the account with names, the asset
// kind, and the quantity q.
func held(account int64, accountName string, id int64, assetName string, kind asset.Kind, q string) asset.DayHolding {
	h := holding(account, id, q)
	h.AccountName, h.AssetName, h.AssetCode, h.Kind = accountName, assetName, assetName+" Code", kind
	return h
}

// checkItems checks the name, the code, the value, and the share of each item.
func checkItems(t *testing.T, view string, got []Item, want [][4]string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s = %+v, want %d items", view, got, len(want))
	}
	for i, w := range want {
		g := got[i]
		if g.Name != w[0] || g.Code != w[1] || g.Value.String() != w[2] || g.Share.String() != w[3] {
			t.Errorf("%s[%d] = %s %q %s %s, want %s %q %s %s", view, i, g.Name, g.Code, g.Value, g.Share, w[0], w[1], w[2], w[3])
		}
	}
}

func TestAllocate(t *testing.T) {
	v := valueOn(testDay, []asset.DayHolding{
		held(1, "Example Bank", 10, "Example Fund", asset.KindStock, "2"),
		held(1, "Example Bank", 11, "Example Bond", asset.KindBond, "1"),
		held(2, "Example Broker", 10, "Example Fund", asset.KindStock, "1"),
		held(2, "Example Broker", 12, "Example Stock", asset.KindStock, "3"),
		held(2, "Example Broker", 13, "Example Coin", asset.KindCrypto, "5"),
	}, map[int64]price.YenPrice{10: yen("150"), 11: yen("100"), 12: yen("50")})
	a := allocate(v)
	// The values are 300, 100, 150, and 150. The coin has no price and is
	// left out, so the total is 700.
	if got := v.Total.String(); got != "700" {
		t.Fatalf("Total = %s, want 700", got)
	}
	for _, view := range []struct {
		name  string
		items []Item
	}{{"ByAsset", a.ByAsset}, {"ByAccount", a.ByAccount}, {"ByKind", a.ByKind}} {
		sum := decimal.Zero
		for _, it := range view.items {
			sum = sum.Add(it.Value)
		}
		if !sum.Equal(v.Total) {
			t.Errorf("sum of %s = %s, want the total %s", view.name, sum, v.Total)
		}
	}
	// The shares are the value × 100 / 700, computed by hand to 16 decimal
	// places.
	checkItems(t, "ByAsset", a.ByAsset, [][4]string{
		{"Example Fund", "Example Fund Code", "450", "64.2857142857142857"},
		{"Example Stock", "Example Stock Code", "150", "21.4285714285714286"},
		{"Example Bond", "Example Bond Code", "100", "14.2857142857142857"},
	})
	checkItems(t, "ByAccount", a.ByAccount, [][4]string{
		{"Example Bank", "", "400", "57.1428571428571429"},
		{"Example Broker", "", "300", "42.8571428571428571"},
	})
	checkItems(t, "ByKind", a.ByKind, [][4]string{
		{"株式", "", "600", "85.7142857142857143"},
		{"債券", "", "100", "14.2857142857142857"},
	})
}

func TestAllocate_ShareOfUnroundedValues(t *testing.T) {
	v := valueOn(testDay, []asset.DayHolding{
		held(1, "Example Bank", 10, "Example Fund", asset.KindStock, "1"),
		held(2, "Example Broker", 11, "Example Bond", asset.KindBond, "2"),
	}, map[int64]price.YenPrice{10: yen("100.4"), 11: yen("100.2")})
	// 100.4 × 100 / 300.8. The rounded values give 100 × 100 / 301 = 33.22.
	checkItems(t, "ByAccount", allocate(v).ByAccount, [][4]string{
		{"Example Broker", "", "200.4", "66.6223404255319149"},
		{"Example Bank", "", "100.4", "33.3776595744680851"},
	})
}

func TestAllocate_ZeroTotalAndSameValues(t *testing.T) {
	v := valueOn(testDay, []asset.DayHolding{
		held(1, "Example Bank", 11, "Example Bond", asset.KindBond, "1"),
		held(1, "Example Bank", 10, "Example Fund", asset.KindStock, "1"),
	}, map[int64]price.YenPrice{10: yen("0"), 11: yen("0")})
	// Items of the same value keep the order of their first position.
	checkItems(t, "ByAsset", allocate(v).ByAsset, [][4]string{
		{"Example Bond", "Example Bond Code", "0", "0"},
		{"Example Fund", "Example Fund Code", "0", "0"},
	})
}

func TestAllocate_NoPosition(t *testing.T) {
	a := allocate(valueOn(testDay, nil, nil))
	if a.ByAsset != nil || a.ByAccount != nil || a.ByKind != nil {
		t.Errorf("allocate without positions = %+v, want no item", a)
	}
}

func TestFirstDay(t *testing.T) {
	const old = "1990-01-01"
	for _, tc := range []struct {
		period              Period
		today, oldest, want string
	}{
		// February 2026 has no 31st, so a month before is its last day.
		{PeriodMonth, "2026-03-31", old, "2026-02-28"},
		{PeriodMonth, "2026-01-15", old, "2025-12-15"},
		// 2027 is not a leap year, so 02-29 gives 02-28.
		{PeriodYear, "2028-02-29", old, "2027-02-28"},
		{PeriodYear, "2026-03-31", old, "2025-03-31"},
		{PeriodYear, "2026-01-01", old, "2025-01-01"},
		{PeriodAll, "2026-03-31", old, old},
		// No period starts before the oldest holding record.
		{PeriodMonth, "2026-03-31", "2026-03-21", "2026-03-21"},
		{PeriodYear, "2026-03-31", "2026-03-21", "2026-03-21"},
		{PeriodAll, "2026-03-31", "2026-03-31", "2026-03-31"},
	} {
		today, err := time.Parse(time.DateOnly, tc.today)
		if err != nil {
			t.Fatal(err)
		}
		oldest, err := time.Parse(time.DateOnly, tc.oldest)
		if err != nil {
			t.Fatal(err)
		}
		got, ok := firstDay(tc.period, today, oldest)
		if !ok || got.Format(time.DateOnly) != tc.want || got.Location() != time.UTC || got.Hour() != 0 {
			t.Errorf("firstDay(%d, %s, %s) = %v, %v, want %s at midnight in UTC", tc.period, tc.today, tc.oldest, got, ok, tc.want)
		}
	}
	if _, ok := firstDay(Period(99), testDay, testDay); ok {
		t.Error("firstDay of an unknown period reports true, want false")
	}
}

func TestDayTotal(t *testing.T) {
	v := valueOn(testDay, []asset.DayHolding{
		held(1, "Example Bank", 10, "Example Fund", asset.KindStock, "2.5"),
		held(1, "Example Bank", 11, "Example Bond", asset.KindBond, "3"),
		held(2, "Example Broker", 12, "Example Stock", asset.KindStock, "1"),
		held(2, "Example Broker", 13, "Example Coin", asset.KindCrypto, "4"),
	}, map[int64]price.YenPrice{10: yen("100.4"), 11: yen("50"), 12: yen("7.25")})
	got, err := dayTotal(v)
	if err != nil {
		t.Fatal(err)
	}
	// Stock: 2.5 × 100.4 + 1 × 7.25. Bond: 3 × 50. The coin has no price.
	want := map[asset.Kind]string{asset.KindStock: "258.25", asset.KindBond: "150"}
	if !got.On.Equal(testDay) || got.Total.String() != "408.25" {
		t.Errorf("dayTotal = %s on %v, want 408.25 on %v", got.Total, got.On, testDay)
	}
	if len(got.ByKind) != len(asset.Kinds) {
		t.Fatalf("ByKind = %+v, want one value for each of %v", got.ByKind, asset.Kinds)
	}
	sum := decimal.Zero
	for i, kv := range got.ByKind {
		w, ok := want[kv.Kind]
		if !ok {
			w = "0"
		}
		if kv.Kind != asset.Kinds[i] || kv.Value.String() != w {
			t.Errorf("ByKind[%d] = %s %s, want %s %s", i, kv.Kind, kv.Value, asset.Kinds[i], w)
		}
		sum = sum.Add(kv.Value)
	}
	if !sum.Equal(got.Total) {
		t.Errorf("sum of ByKind = %s, want the total %s", sum, got.Total)
	}
}

func TestDayTotal_KindNotInKinds(t *testing.T) {
	v := valueOn(testDay, []asset.DayHolding{
		held(1, "Example Bank", 10, "Example Fund", asset.Kind("unknown"), "1"),
	}, map[int64]price.YenPrice{10: yen("100")})
	if got, err := dayTotal(v); err == nil {
		t.Errorf("dayTotal of a kind not in asset.Kinds = %+v, want an error", got)
	}
}
