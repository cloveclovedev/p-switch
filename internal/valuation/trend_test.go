package valuation

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/shopspring/decimal"

	"github.com/mkuri/p-switch/internal/asset"
	"github.com/mkuri/p-switch/internal/price"
)

// insertKindAsset saves an asset of the kind with the currency JPY and the
// price method manual, and returns its id.
func (v *valuationDB) insertKindAsset(t *testing.T, name, code string, kind asset.Kind) int64 {
	t.Helper()
	return v.insertID(t, `INSERT INTO asset_definitions
		(name, code, kind, price_method, price_currency, is_estimate)
		VALUES ($1, $2, $3, 'manual', 'JPY', false) RETURNING id`, name, code, kind)
}

// service returns a valuation service on the database.
func (v *valuationDB) service() *Service {
	return NewService(asset.NewService(asset.NewStore(v.db)), price.NewService(price.NewStore(v.db)))
}

// trend returns the trend of the period, and the number of statements that
// the service sent to read it.
func (v *valuationDB) trend(t *testing.T, period Period) ([]DayTotal, int64) {
	t.Helper()
	before := v.statements.Count()
	got, err := v.service().Trend(t.Context(), period)
	if err != nil {
		t.Fatalf("Trend(%d) error = %v", period, err)
	}
	return got, v.statements.Count() - before
}

// checkDays checks that days has one entry for each day from first to last,
// that the total of each entry equals the total of On of that day, and that
// the values by asset kind add up to the total.
func (v *valuationDB) checkDays(t *testing.T, days []DayTotal, first, last string) {
	t.Helper()
	from, to := parseDate(t, first), parseDate(t, last)
	if want := int(to.Sub(from).Hours()/24) + 1; len(days) != want {
		t.Fatalf("Trend gave %d days, want %d from %s to %s", len(days), want, first, last)
	}
	for i, d := range days {
		if want := from.AddDate(0, 0, i); !d.On.Equal(want) {
			t.Fatalf("day %d is %v, want %v", i, d.On, want)
		}
		on, _ := v.onTime(t, d.On)
		if !d.Total.Equal(on.Total) {
			t.Errorf("Total on %s = %s, want %s of On", d.On.Format(time.DateOnly), d.Total, on.Total)
		}
		sum := decimal.Zero
		for _, kv := range d.ByKind {
			sum = sum.Add(kv.Value)
		}
		if !sum.Equal(d.Total) {
			t.Errorf("sum of ByKind on %s = %s, want the total %s", d.On.Format(time.DateOnly), sum, d.Total)
		}
	}
}

// checkValues checks the total and the values of the stocks and the bonds of
// each day. Every other asset kind must have the value 0.
func checkValues(t *testing.T, days []DayTotal, want map[string][3]string) {
	t.Helper()
	for _, d := range days {
		on := d.On.Format(time.DateOnly)
		w, ok := want[on]
		if !ok {
			t.Errorf("unexpected day %s", on)
			continue
		}
		if d.Total.String() != w[0] {
			t.Errorf("Total on %s = %s, want %s", on, d.Total, w[0])
		}
		for i, kv := range d.ByKind {
			value := "0"
			switch kv.Kind {
			case asset.KindStock:
				value = w[1]
			case asset.KindBond:
				value = w[2]
			}
			if kv.Kind != asset.Kinds[i] || kv.Value.String() != value {
				t.Errorf("ByKind[%d] on %s = %s %s, want %s %s", i, on, kv.Kind, kv.Value, asset.Kinds[i], value)
			}
		}
	}
}

func parseDate(t *testing.T, s string) time.Time {
	t.Helper()
	d, err := time.Parse(time.DateOnly, s)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestTrend_ValuesByKind(t *testing.T) {
	v := newValuationDB(t)
	account := v.insertAccount(t, "Example Bank", true)
	fund := v.insertKindAsset(t, "Example Fund", "EXF", asset.KindStock)
	stock := v.insertAsset(t, "Example US Stock", "EXUS", "USD")
	bond := v.insertKindAsset(t, "Example Bond", "EXB", asset.KindBond)
	coin := v.insertKindAsset(t, "Example Coin", "EXC", asset.KindCrypto)
	v.insertHolding(t, account, fund, "1999-12-29", "2.5")
	v.insertHolding(t, account, stock, "1999-12-30", "3")
	v.insertHolding(t, account, bond, "1999-12-29", "4")
	// The coin has no price, so it is in no asset kind.
	v.insertHolding(t, account, coin, "1999-12-29", "1.5")
	v.insertPrice(t, fund, "1999-12-29", "1000", "JPY")
	v.insertPrice(t, fund, "1999-12-31", "1100", "JPY")
	v.insertPrice(t, stock, "1999-12-29", "10.5", "USD")
	v.insertRate(t, "USD", "1999-12-29", "150")
	v.insertPrice(t, bond, "1999-12-29", "100", "JPY")

	synctest.Test(t, func(t *testing.T) {
		// The clock of the bubble starts at 2000-01-01 00:00 UTC, which is
		// 2000-01-01 09:00 in Japan time. A month before is 1999-12-01, so
		// the period starts at the oldest holding record.
		got, _ := v.trend(t, PeriodMonth)
		v.checkDays(t, got, "1999-12-29", "2000-01-01")
		// {total, stock, bond}, computed by hand. Fund: 2.5 × 1000, then
		// 2.5 × 1100. US stock: 3 × 10.5 × 150. Bond: 4 × 100.
		checkValues(t, got, map[string][3]string{
			"1999-12-29": {"2900", "2500", "400"},
			"1999-12-30": {"7625", "7225", "400"},
			"1999-12-31": {"7875", "7475", "400"},
			"2000-01-01": {"7875", "7475", "400"},
		})

		// A holding record on a past day changes the entries from that day on.
		v.insertHolding(t, account, bond, "1999-12-31", "6")
		got, _ = v.trend(t, PeriodMonth)
		v.checkDays(t, got, "1999-12-29", "2000-01-01")
		checkValues(t, got, map[string][3]string{
			"1999-12-29": {"2900", "2500", "400"},
			"1999-12-30": {"7625", "7225", "400"},
			"1999-12-31": {"8075", "7475", "600"},
			"2000-01-01": {"8075", "7475", "600"},
		})
	})
}

func TestTrend_StartsAtOldestRecord(t *testing.T) {
	v := newValuationDB(t)
	account := v.insertAccount(t, "Example Bank", true)
	fund := v.insertKindAsset(t, "Example Fund", "EXF", asset.KindStock)
	// 10 days before 2000-01-01, the today of the bubble.
	v.insertHolding(t, account, fund, "1999-12-22", "2")
	v.insertPrice(t, fund, "1999-12-22", "100", "JPY")

	synctest.Test(t, func(t *testing.T) {
		for _, period := range []Period{PeriodMonth, PeriodYear, PeriodAll} {
			got, _ := v.trend(t, period)
			if len(got) != 11 {
				t.Errorf("Trend(%d) gave %d days, want 11", period, len(got))
			}
			v.checkDays(t, got, "1999-12-22", "2000-01-01")
		}
	})
}

func TestTrend_LastDayInJapanTime(t *testing.T) {
	v := newValuationDB(t)
	account := v.insertAccount(t, "Example Bank", true)
	fund := v.insertKindAsset(t, "Example Fund", "EXF", asset.KindStock)
	v.insertHolding(t, account, fund, "1999-12-31", "1")
	v.insertPrice(t, fund, "1999-12-31", "100", "JPY")
	v.insertPrice(t, fund, "2000-01-02", "200", "JPY")

	synctest.Test(t, func(t *testing.T) {
		// 14:59 UTC is 23:59 in Japan time, still 2000-01-01.
		time.Sleep(14*time.Hour + 59*time.Minute)
		got, _ := v.trend(t, PeriodMonth)
		v.checkDays(t, got, "1999-12-31", "2000-01-01")
		if last := got[len(got)-1]; last.Total.String() != "100" {
			t.Errorf("Total on %v = %s, want 100", last.On, last.Total)
		}
		// 15:00 UTC is 00:00 of 2000-01-02 in Japan time.
		time.Sleep(time.Minute)
		got, _ = v.trend(t, PeriodMonth)
		v.checkDays(t, got, "1999-12-31", "2000-01-02")
		if last := got[len(got)-1]; last.Total.String() != "200" {
			t.Errorf("Total on %v = %s, want 200", last.On, last.Total)
		}
	})
}

func TestTrendUntil_EndsOnTheDay(t *testing.T) {
	v := newValuationDB(t)
	account := v.insertAccount(t, "Example Bank", true)
	fund := v.insertKindAsset(t, "Example Fund", "EXF", asset.KindStock)
	v.insertHolding(t, account, fund, "1999-12-31", "1")
	v.insertPrice(t, fund, "1999-12-31", "100", "JPY")
	v.insertPrice(t, fund, "2000-01-02", "200", "JPY")

	synctest.Test(t, func(t *testing.T) {
		// 15:00 UTC is 00:00 of 2000-01-02 in Japan time, but the trend ends
		// on the day that the caller gives.
		time.Sleep(15 * time.Hour)
		got, err := v.service().TrendUntil(t.Context(), PeriodMonth, parseDate(t, "2000-01-01"))
		if err != nil {
			t.Fatal(err)
		}
		v.checkDays(t, got, "1999-12-31", "2000-01-01")
		if last := got[len(got)-1]; last.Total.String() != "100" {
			t.Errorf("Total on %v = %s, want 100", last.On, last.Total)
		}
	})
}

func TestTrend_SameQueriesForAnyLength(t *testing.T) {
	v := newValuationDB(t)
	account := v.insertAccount(t, "Example Bank", true)
	fund := v.insertKindAsset(t, "Example Fund", "EXF", asset.KindStock)
	stock := v.insertAsset(t, "Example US Stock", "EXUS", "USD")
	v.insertRate(t, "USD", "1997-01-01", "150")
	for _, on := range []string{"1997-01-01", "1998-06-15", "1999-12-20"} {
		v.insertHolding(t, account, fund, on, "1")
		v.insertHolding(t, account, stock, on, "2")
		v.insertPrice(t, fund, on, "1000", "JPY")
		v.insertPrice(t, stock, on, "10", "USD")
	}

	synctest.Test(t, func(t *testing.T) {
		month, monthQueries := v.trend(t, PeriodMonth)
		all, allQueries := v.trend(t, PeriodAll)
		if len(month) != 32 || len(all) != 1096 {
			t.Errorf("Trend gave %d days for a month and %d for 3 years, want 32 and 1096", len(month), len(all))
		}
		if monthQueries != allQueries {
			t.Errorf("Trend sent %d statements for a month and %d for 3 years, want the same", monthQueries, allQueries)
		}
		// The oldest holding record, the holdings of the period, and the two
		// queries of the prices in yen of the period.
		if allQueries != 4 {
			t.Errorf("Trend sent %d statements, want 4", allQueries)
		}
	})
}

func TestTrend_NoHoldingRecord(t *testing.T) {
	v := newValuationDB(t)
	for _, period := range []Period{PeriodMonth, PeriodYear, PeriodAll} {
		got, n := v.trend(t, period)
		if len(got) != 0 {
			t.Errorf("Trend(%d) on an empty database = %+v, want no day", period, got)
		}
		if n != 1 {
			t.Errorf("Trend(%d) on an empty database sent %d statements, want 1", period, n)
		}
	}
	before := v.statements.Count()
	if _, err := v.service().Trend(t.Context(), Period(99)); err == nil {
		t.Error("Trend of an unknown period gave no error")
	}
	if n := v.statements.Count() - before; n != 0 {
		t.Errorf("Trend of an unknown period sent %d statements, want 0", n)
	}
}
