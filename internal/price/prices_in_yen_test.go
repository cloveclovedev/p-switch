package price

import (
	"context"
	"database/sql"
	"fmt"
	"testing"
	"time"
)

// day returns the date in s, at midnight in UTC.
func day(t *testing.T, s string) time.Time {
	t.Helper()
	d, err := time.Parse(time.DateOnly, s)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// pricesInYen returns the prices in yen of every asset on the day on.
func (p *pricePages) pricesInYen(t *testing.T, on string) map[int64]YenPrice {
	t.Helper()
	got, err := NewService(NewStore(p.db)).PricesInYen(t.Context(), day(t, on))
	if err != nil {
		t.Fatalf("PricesInYen(%s) error = %v", on, err)
	}
	return got
}

// insertEstimatedPrice saves an automatic estimated price in yen of asset,
// with the base asset base and a coefficient, with SQL.
func (p *pricePages) insertEstimatedPrice(t *testing.T, asset, base int64, pricedOn, value string) {
	t.Helper()
	p.exec(t, `INSERT INTO prices (asset_definition_id, priced_on, value, currency, record_method,
		estimate_base_id, estimate_coefficient, recorded_at)
		VALUES ($1, $2, $3, 'JPY', 'automatic', $4, '0.5', now())`, asset, pricedOn, value, base)
}

// checkYenPrice checks the entry of asset in got. want is empty when the
// asset has no entry, and wantOn is empty for an entry without a date.
func checkYenPrice(t *testing.T, got map[int64]YenPrice, asset int64, want, wantOn string, wantEstimated bool) {
	t.Helper()
	p, ok := got[asset]
	switch {
	case want == "" && ok:
		t.Errorf("entry of %d = %+v, want no entry", asset, p)
		return
	case want == "":
		return
	case !ok:
		t.Errorf("entry of %d = no entry, want %s", asset, want)
		return
	}
	var on string
	if !p.On.IsZero() {
		on = p.On.Format(time.DateOnly)
	}
	if p.Value.String() != want || on != wantOn || p.Estimated != wantEstimated {
		t.Errorf("entry of %d = %s on %q estimated %v, want %s on %q estimated %v",
			asset, p.Value, on, p.Estimated, want, wantOn, wantEstimated)
	}
}

func TestPricesInYen_EqualsPriceInYen(t *testing.T) {
	p := newPricePages(t)
	// The data of the cases of PriceInYen, in one database.
	fund := p.insertAsset(t, "Example Fund", "EXF", PriceManual, 0)
	p.insertPrice(t, fund, "2026-01-08", "10100", "JPY")
	p.insertPrice(t, fund, "2026-01-09", "10200", "JPY")
	p.insertPrice(t, fund, "2026-01-13", "10300", "JPY")
	stock := p.insertAsset(t, "Example US Stock", "EXUS", PriceExchange, 0)
	p.insertPrice(t, stock, "2026-01-05", "100", "USD")
	p.insertPrice(t, stock, "2026-01-07", "120.5", "USD")
	p.insertRate(t, "USD", "2026-01-06", "150")
	p.insertRate(t, "USD", "2026-01-08", "152")
	yenCash := p.insertAsset(t, "Example Yen", "JPY", PriceFixed, 0)
	dollarCash := p.insertAsset(t, "Example Dollar", "USD", PriceFixed, 0)
	unitFund := p.insertAsset(t, "Example Unit Fund", "EXUNIT", PriceSource, 0)
	p.setUnitSize(t, unitFund, 10000)
	p.insertPrice(t, unitFund, "2026-01-05", "12345", "JPY")
	usFund := p.insertUSDAsset(t, "Example US Fund", "EXUF")
	p.setUnitSize(t, usFund, 10000)
	p.insertPrice(t, usFund, "2026-01-06", "250", "USD")
	assets := []int64{fund, stock, yenCash, dollarCash, unitFund, usFund}

	svc := NewService(NewStore(p.db))
	for _, on := range []string{"2026-01-04", "2026-01-05", "2026-01-06", "2026-01-07",
		"2026-01-09", "2026-01-10", "2026-01-12", "2026-01-13"} {
		got := p.pricesInYen(t, on)
		for _, a := range assets {
			want, wantOK, err := svc.PriceInYen(t.Context(), a, day(t, on))
			if err != nil {
				t.Fatal(err)
			}
			entry, ok := got[a]
			if ok != wantOK || (ok && !entry.Value.Equal(want)) {
				t.Errorf("on %s: entry of %d = %s, %v, want PriceInYen = %s, %v", on, a, entry.Value, ok, want, wantOK)
			}
		}
	}

	// A sample of the same days, with the values and the dates.
	got := p.pricesInYen(t, "2026-01-12")
	// 2026-01-12 is a holiday on a Monday.
	checkYenPrice(t, got, fund, "10200", "2026-01-09", false)
	// 120.5 × 152, with the price and the rate on different dates.
	checkYenPrice(t, got, stock, "18316", "2026-01-07", false)
	checkYenPrice(t, got, yenCash, "1", "", false)
	checkYenPrice(t, got, dollarCash, "152", "", false)
	checkYenPrice(t, got, unitFund, "1.2345", "2026-01-05", false)
	// 250 × 152 / 10000
	checkYenPrice(t, got, usFund, "3.8", "2026-01-06", false)
}

func TestPricesInYen_NoPriceOrNoRateHasNoEntry(t *testing.T) {
	p := newPricePages(t)
	if got := p.pricesInYen(t, "2026-01-06"); len(got) != 0 {
		t.Errorf("PricesInYen without assets = %v, want no entry", got)
	}

	fund := p.insertAsset(t, "Example Fund", "EXF", PriceManual, 0)
	p.insertPrice(t, fund, "2026-01-07", "10000", "JPY")
	stock := p.insertAsset(t, "Example US Stock", "EXUS", PriceExchange, 0)
	p.insertPrice(t, stock, "2026-01-05", "100", "USD")
	dollarCash := p.insertAsset(t, "Example Dollar", "USD", PriceFixed, 0)
	p.insertRate(t, "USD", "2026-01-07", "150")

	got := p.pricesInYen(t, "2026-01-06")
	// The fund has only a price after the day, and USD has no rate on or
	// before the day.
	checkYenPrice(t, got, fund, "", "", false)
	checkYenPrice(t, got, stock, "", "", false)
	checkYenPrice(t, got, dollarCash, "", "", false)

	got = p.pricesInYen(t, "2026-01-07")
	checkYenPrice(t, got, fund, "10000", "2026-01-07", false)
	checkYenPrice(t, got, stock, "15000", "2026-01-05", false)
	checkYenPrice(t, got, dollarCash, "150", "", false)
}

func TestPricesInYen_DateAndEstimatedOfSavedPrice(t *testing.T) {
	p := newPricePages(t)
	base := p.insertAsset(t, "Example Base Fund", "EXB", PriceManual, 0)
	p.insertPrice(t, base, "2026-01-05", "20000", "JPY")
	fund := p.insertAsset(t, "Example Estimated Fund", "EXE", PriceEstimate, base)
	p.insertEstimatedPrice(t, fund, base, "2026-01-05", "10000")
	p.insertPrice(t, fund, "2026-01-07", "10100", "JPY")
	p.insertEstimatedPrice(t, fund, base, "2026-01-09", "10200")
	yenCash := p.insertAsset(t, "Example Yen", "JPY", PriceFixed, 0)

	for _, tc := range []struct {
		on, want, wantOn string
		estimated        bool
	}{
		{"2026-01-05", "10000", "2026-01-05", true},
		{"2026-01-06", "10000", "2026-01-05", true},
		// A manual price of an estimated asset has no base asset.
		{"2026-01-08", "10100", "2026-01-07", false},
		{"2026-01-09", "10200", "2026-01-09", true},
	} {
		got := p.pricesInYen(t, tc.on)
		checkYenPrice(t, got, fund, tc.want, tc.wantOn, tc.estimated)
		checkYenPrice(t, got, base, "20000", "2026-01-05", false)
		checkYenPrice(t, got, yenCash, "1", "", false)
	}
}

// countingQuerier counts the statements that it runs on q.
type countingQuerier struct {
	q querier
	n int
}

func (c *countingQuerier) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	c.n++
	return c.q.ExecContext(ctx, query, args...)
}

func (c *countingQuerier) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	c.n++
	return c.q.QueryContext(ctx, query, args...)
}

func (c *countingQuerier) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	c.n++
	return c.q.QueryRowContext(ctx, query, args...)
}

func TestPricesInYen_AtMostTwoQueries(t *testing.T) {
	p := newPricePages(t)
	p.insertRate(t, "USD", "2026-01-05", "150")
	var assets int
	check := func() {
		t.Helper()
		c := &countingQuerier{q: p.db}
		got, err := NewService(&Store{q: c}).PricesInYen(t.Context(), day(t, "2026-01-06"))
		if err != nil {
			t.Fatal(err)
		}
		if c.n > 2 {
			t.Errorf("PricesInYen of %d assets ran %d queries, want at most 2", assets, c.n)
		}
		if len(got) != assets {
			t.Errorf("PricesInYen of %d assets = %d entries, want %d", assets, len(got), assets)
		}
	}

	check()
	p.insertAsset(t, "Example Dollar", "USD", PriceFixed, 0)
	assets++
	check()
	for i := range 5 {
		fund := p.insertAsset(t, fmt.Sprintf("Example Fund %d", i), fmt.Sprintf("EXF%d", i), PriceManual, 0)
		p.insertPrice(t, fund, "2026-01-05", "10000", "JPY")
		stock := p.insertAsset(t, fmt.Sprintf("Example US Stock %d", i), fmt.Sprintf("EXUS%d", i), PriceExchange, 0)
		p.insertPrice(t, stock, "2026-01-05", "100", "USD")
		assets += 2
	}
	check()
}

func TestPricesInYen_DayInJapanTime(t *testing.T) {
	p := newPricePages(t)
	fund := p.insertAsset(t, "Example Fund", "EXF", PriceManual, 0)
	p.insertPrice(t, fund, "2026-01-09", "10100", "JPY")
	p.insertPrice(t, fund, "2026-01-10", "10200", "JPY")
	stock := p.insertAsset(t, "Example US Stock", "EXUS", PriceExchange, 0)
	p.insertPrice(t, stock, "2026-01-05", "100", "USD")
	p.insertRate(t, "USD", "2026-01-09", "150")
	p.insertRate(t, "USD", "2026-01-10", "152")

	svc := NewService(NewStore(p.db))
	for _, tc := range []struct {
		on     time.Time
		fund   string
		fundOn string
		stock  string
	}{
		// 14:00 UTC is 23:00 of the same day in Japan.
		{time.Date(2026, 1, 9, 14, 0, 0, 0, time.UTC), "10100", "2026-01-09", "15000"},
		// 15:00 UTC is 00:00 of the next day in Japan.
		{time.Date(2026, 1, 9, 15, 0, 0, 0, time.UTC), "10200", "2026-01-10", "15200"},
		{time.Date(2026, 1, 10, 0, 0, 0, 0, time.UTC), "10200", "2026-01-10", "15200"},
	} {
		got, err := svc.PricesInYen(t.Context(), tc.on)
		if err != nil {
			t.Fatalf("PricesInYen(%v) error = %v", tc.on, err)
		}
		checkYenPrice(t, got, fund, tc.fund, tc.fundOn, false)
		checkYenPrice(t, got, stock, tc.stock, "2026-01-05", false)

		one, ok, err := svc.PriceInYen(t.Context(), fund, tc.on)
		if err != nil {
			t.Fatalf("PriceInYen(%v) error = %v", tc.on, err)
		}
		if !ok || one.String() != tc.fund {
			t.Errorf("PriceInYen(%v) = %s, %v, want %s", tc.on, one, ok, tc.fund)
		}
	}
}
