package price

import (
	"crypto/rand"
	"fmt"
	"testing"
	"time"

	"github.com/mkuri/p-switch/internal/core/database"
	"github.com/mkuri/p-switch/internal/core/database/databasetest"
)

// pricesInYenBetween returns the prices in yen of every day from from to to.
func (p *pricePages) pricesInYenBetween(t *testing.T, from, to string) []DayPrices {
	t.Helper()
	got, err := NewService(NewStore(p.db)).PricesInYenBetween(t.Context(), day(t, from), day(t, to))
	if err != nil {
		t.Fatalf("PricesInYenBetween(%s, %s) error = %v", from, to, err)
	}
	return got
}

// checkDays checks that got has one entry for each day from from to to, in
// the order of the days, and returns the prices by the day.
func checkDays(t *testing.T, got []DayPrices, from, to string) map[string]map[int64]YenPrice {
	t.Helper()
	byDay := map[string]map[int64]YenPrice{}
	want := day(t, from)
	for _, d := range got {
		if !d.On.Equal(want) || d.On.Location() != time.UTC {
			t.Fatalf("day = %v, want %v", d.On, want)
		}
		byDay[d.On.Format(time.DateOnly)] = d.Prices
		want = want.AddDate(0, 0, 1)
	}
	if last := want.AddDate(0, 0, -1); !last.Equal(day(t, to)) {
		t.Fatalf("last day = %v, want %s", last, to)
	}
	return byDay
}

func TestPricesInYenBetween_EqualsPricesInYenOfEachDay(t *testing.T) {
	p := newPricePages(t)
	// A price before the period, one inside it, and one after it.
	fund := p.insertAsset(t, "Example Fund", "EXF", PriceManual, 0)
	p.insertPrice(t, fund, "2026-01-02", "10000", "JPY")
	p.insertPrice(t, fund, "2026-01-08", "10100", "JPY")
	p.insertPrice(t, fund, "2026-01-16", "10900", "JPY")
	// A price in USD, with a rate that changes inside the period.
	stock := p.insertAsset(t, "Example US Stock", "EXUS", PriceExchange, 0)
	p.insertPrice(t, stock, "2026-01-03", "100", "USD")
	p.insertPrice(t, stock, "2026-01-09", "110.5", "USD")
	p.insertRate(t, "USD", "2026-01-02", "150")
	p.insertRate(t, "USD", "2026-01-07", "152")
	p.insertRate(t, "USD", "2026-01-12", "149.25")
	p.insertRate(t, "USD", "2026-01-15", "160")
	// The first price is inside the period.
	newFund := p.insertAsset(t, "Example New Fund", "EXN", PriceManual, 0)
	p.insertPrice(t, newFund, "2026-01-10", "5000", "JPY")
	yenCash := p.insertAsset(t, "Example Yen", "JPY", PriceFixed, 0)
	dollarCash := p.insertAsset(t, "Example Dollar", "USD", PriceFixed, 0)
	// Estimated prices, and a manual price between them.
	base := p.insertAsset(t, "Example Base Fund", "EXB", PriceManual, 0)
	p.insertPrice(t, base, "2026-01-01", "20000", "JPY")
	estimated := p.insertAsset(t, "Example Estimated Fund", "EXE", PriceEstimate, base)
	p.insertEstimatedPrice(t, estimated, base, "2026-01-04", "10000")
	p.insertPrice(t, estimated, "2026-01-08", "10050", "JPY")
	p.insertEstimatedPrice(t, estimated, base, "2026-01-13", "10070")
	// Price unit sizes of 10000, in yen and in USD.
	unitFund := p.insertAsset(t, "Example Unit Fund", "EXUNIT", PriceSource, 0)
	p.setUnitSize(t, unitFund, 10000)
	p.insertPrice(t, unitFund, "2026-01-06", "12345", "JPY")
	usFund := p.insertUSDAsset(t, "Example US Fund", "EXUF")
	p.setUnitSize(t, usFund, 10000)
	p.insertPrice(t, usFund, "2026-01-05", "250", "USD")

	got := checkDays(t, p.pricesInYenBetween(t, "2026-01-05", "2026-01-14"), "2026-01-05", "2026-01-14")
	for on, prices := range got {
		want := p.pricesInYen(t, on)
		if len(prices) != len(want) {
			t.Errorf("on %s: %d entries, want %d of PricesInYen", on, len(prices), len(want))
		}
		for id, w := range want {
			g, ok := prices[id]
			if !ok || !g.Value.Equal(w.Value) || !g.On.Equal(w.On) || g.Estimated != w.Estimated {
				t.Errorf("on %s: entry of %d = %+v, %v, want %+v of PricesInYen", on, id, g, ok, w)
			}
		}
	}

	// A sample of the days, with the values and the dates.
	checkYenPrice(t, got["2026-01-05"], fund, "10000", "2026-01-02", false)
	checkYenPrice(t, got["2026-01-14"], fund, "10100", "2026-01-08", false)
	// 100 × 150, then 110.5 × 152, then 110.5 × 149.25.
	checkYenPrice(t, got["2026-01-06"], stock, "15000", "2026-01-03", false)
	checkYenPrice(t, got["2026-01-09"], stock, "16796", "2026-01-09", false)
	checkYenPrice(t, got["2026-01-12"], stock, "16492.125", "2026-01-09", false)
	checkYenPrice(t, got["2026-01-09"], newFund, "", "", false)
	checkYenPrice(t, got["2026-01-10"], newFund, "5000", "2026-01-10", false)
	checkYenPrice(t, got["2026-01-14"], yenCash, "1", "", false)
	checkYenPrice(t, got["2026-01-14"], dollarCash, "149.25", "", false)
	checkYenPrice(t, got["2026-01-07"], estimated, "10000", "2026-01-04", true)
	checkYenPrice(t, got["2026-01-08"], estimated, "10050", "2026-01-08", false)
	checkYenPrice(t, got["2026-01-13"], estimated, "10070", "2026-01-13", true)
	checkYenPrice(t, got["2026-01-05"], unitFund, "", "", false)
	checkYenPrice(t, got["2026-01-06"], unitFund, "1.2345", "2026-01-06", false)
	// 250 × 150 / 10000, then 250 × 152 / 10000.
	checkYenPrice(t, got["2026-01-05"], usFund, "3.75", "2026-01-05", false)
	checkYenPrice(t, got["2026-01-07"], usFund, "3.8", "2026-01-05", false)
}

func TestPricesInYenBetween_NoRateHasNoEntry(t *testing.T) {
	p := newPricePages(t)
	got := checkDays(t, p.pricesInYenBetween(t, "2026-01-06", "2026-01-07"), "2026-01-06", "2026-01-07")
	for on, prices := range got {
		if len(prices) != 0 {
			t.Errorf("on %s without assets: %v, want no entry", on, prices)
		}
	}

	fund := p.insertAsset(t, "Example Fund", "EXF", PriceManual, 0)
	p.insertPrice(t, fund, "2026-01-05", "10000", "JPY")
	stock := p.insertAsset(t, "Example US Stock", "EXUS", PriceExchange, 0)
	p.insertPrice(t, stock, "2026-01-05", "100", "USD")
	dollarCash := p.insertAsset(t, "Example Dollar", "USD", PriceFixed, 0)
	p.insertRate(t, "USD", "2026-01-08", "150")

	got = checkDays(t, p.pricesInYenBetween(t, "2026-01-06", "2026-01-09"), "2026-01-06", "2026-01-09")
	// USD has no rate before 2026-01-08.
	for _, on := range []string{"2026-01-06", "2026-01-07"} {
		checkYenPrice(t, got[on], fund, "10000", "2026-01-05", false)
		checkYenPrice(t, got[on], stock, "", "", false)
		checkYenPrice(t, got[on], dollarCash, "", "", false)
	}
	for _, on := range []string{"2026-01-08", "2026-01-09"} {
		checkYenPrice(t, got[on], stock, "15000", "2026-01-05", false)
		checkYenPrice(t, got[on], dollarCash, "150", "", false)
	}
}

func TestPricesInYenBetween_DaysInJapanTime(t *testing.T) {
	p := newPricePages(t)
	fund := p.insertAsset(t, "Example Fund", "EXF", PriceManual, 0)
	p.insertPrice(t, fund, "2026-01-09", "10100", "JPY")
	p.insertPrice(t, fund, "2026-01-10", "10200", "JPY")

	svc := NewService(NewStore(p.db))
	// 15:00 UTC is 00:00 of the next day in Japan, and 14:00 UTC is 23:00 of
	// the same day.
	got, err := svc.PricesInYenBetween(t.Context(),
		time.Date(2026, 1, 9, 15, 0, 0, 0, time.UTC), time.Date(2026, 1, 11, 14, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	byDay := checkDays(t, got, "2026-01-10", "2026-01-11")
	checkYenPrice(t, byDay["2026-01-10"], fund, "10200", "2026-01-10", false)

	got, err = svc.PricesInYenBetween(t.Context(), day(t, "2026-01-10"), day(t, "2026-01-09"))
	if err != nil || len(got) != 0 {
		t.Errorf("PricesInYenBetween with to before from = %v, %v, want no day and no error", got, err)
	}
}

func TestPricesInYenBetween_QueriesForAnyDaysAndAssets(t *testing.T) {
	tracer := &databasetest.QueryCounter{}
	db, err := database.OpenTraced(databasetest.StartMigrated(t, rand.Text()), 10*time.Second, tracer)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	p := &pricePages{db: db}
	svc := NewService(NewStore(db))
	queries := func(days int, assets int) int64 {
		t.Helper()
		from := day(t, "2026-01-05")
		before := tracer.Count()
		got, err := svc.PricesInYenBetween(t.Context(), from, from.AddDate(0, 0, days-1))
		if err != nil {
			t.Fatal(err)
		}
		n := tracer.Count() - before
		if len(got) != days {
			t.Fatalf("PricesInYenBetween of %d days = %d days", days, len(got))
		}
		if len(got[days-1].Prices) != assets {
			t.Errorf("last of %d days = %d entries, want %d", days, len(got[days-1].Prices), assets)
		}
		return n
	}

	p.insertRate(t, "USD", "2026-01-01", "150")
	p.insertRate(t, "USD", "2026-03-01", "152")
	p.insertAsset(t, "Example Dollar", "USD", PriceFixed, 0)
	short, long := queries(2, 1), queries(400, 1)
	for i := range 19 {
		id := p.insertAsset(t, fmt.Sprintf("Example US Stock %d", i), fmt.Sprintf("EXUS%d", i), PriceExchange, 0)
		p.insertPrice(t, id, "2026-01-02", "100", "USD")
		p.insertPrice(t, id, "2026-06-01", "110", "USD")
	}
	shortMany, longMany := queries(2, 20), queries(400, 20)
	if short != long || short != shortMany || short != longMany {
		t.Errorf("queries: %d for 2 days and 1 asset, %d for 400 days, %d for 20 assets, %d for both, want the same",
			short, long, shortMany, longMany)
	}
	// One query of the assets with their prices, and one of the rates.
	if short != 2 {
		t.Errorf("queries = %d, want 2", short)
	}
}
