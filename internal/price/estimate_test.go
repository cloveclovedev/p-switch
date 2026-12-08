package price

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/shopspring/decimal"

	"github.com/mkuri/p-switch/internal/core/japantime"
)

// todayText is the day in Japan time, as a date.
func todayText() string {
	return japantime.Today().Format(time.DateOnly)
}

// saveEstimates runs the estimate once and fails the test on an error.
func (p *pricePages) saveEstimates(t *testing.T) {
	t.Helper()
	if err := NewService(NewStore(p.db)).SaveEstimates(t.Context()); err != nil {
		t.Fatalf("SaveEstimates = %v, want nil", err)
	}
}

// coefficients returns the coefficient of each price of the asset in the
// order of the date. A price without one gives an empty string.
func (p *pricePages) coefficients(t *testing.T, asset int64) []string {
	t.Helper()
	rows, err := p.db.QueryContext(t.Context(),
		`SELECT estimate_coefficient FROM prices WHERE asset_definition_id = $1 ORDER BY priced_on`, asset)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var c decimal.NullDecimal
		if err := rows.Scan(&c); err != nil {
			t.Fatal(err)
		}
		s := ""
		if c.Valid {
			s = c.Decimal.String()
		}
		got = append(got, s)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return got
}

// countPrices returns the number of saved prices of every asset.
func (p *pricePages) countPrices(t *testing.T) int {
	t.Helper()
	var n int
	if err := p.db.QueryRowContext(t.Context(),
		`SELECT count(*) FROM prices WHERE asset_definition_id IS NOT NULL`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestSaveEstimates_ProductOfBasePriceRateAndCoefficient(t *testing.T) {
	p := newPricePages(t)
	base := p.insertAsset(t, "Example US Index", "EXUI", PriceExchange, 0)
	fund := p.insertAsset(t, "Example Index Fund", "EXIF", PriceEstimate, base)
	p.exec(t, `UPDATE asset_definitions SET estimate_coefficient = '0.0123456789' WHERE id = $1`, fund)
	day := todayText()
	p.insertPrice(t, base, day, "5000.25", "USD")
	p.insertRate(t, "USD", day, "150.5")

	p.saveEstimates(t)

	// 5000.25 × 150.5 × 0.0123456789, with every digit.
	p.checkPrices(t, fund, []savedPrice{
		{Asset: fund, PricedOn: day, Value: dec("9290.5878784186125"), Currency: "JPY", Method: "automatic", Base: base},
	})
}

func TestSaveEstimates_DividesBasePriceByUnitSize(t *testing.T) {
	p := newPricePages(t)
	base := p.insertAsset(t, "Example Index Fund", "EXIF", PriceSource, 0)
	p.setUnitSize(t, base, 10000)
	fund := p.insertAsset(t, "Example Estimated Fund", "EXEST", PriceEstimate, base)
	p.exec(t, `UPDATE asset_definitions SET estimate_coefficient = '3' WHERE id = $1`, fund)
	day := todayText()
	p.insertPrice(t, base, day, "12345", "JPY")

	p.saveEstimates(t)

	// 12345 / 10000 × 3
	p.checkPrices(t, fund, []savedPrice{
		{Asset: fund, PricedOn: day, Value: dec("3.7035"), Currency: "JPY", Method: "automatic", Base: base},
	})
}

func TestSaveEstimates_KeepsTheDefinitionOfTheRun(t *testing.T) {
	p := newPricePages(t)
	base := p.insertAsset(t, "Example Index", "EXI", PriceManual, 0)
	other := p.insertAsset(t, "Example Other Index", "EXOI", PriceManual, 0)
	fund := p.insertAsset(t, "Example Index Fund", "EXIF", PriceEstimate, base)
	day := todayText()
	p.insertPrice(t, base, day, "20000", "JPY")
	p.insertPrice(t, other, day, "30000", "JPY")

	p.saveEstimates(t)
	p.exec(t, `UPDATE asset_definitions SET estimate_base_id = $1, estimate_coefficient = '0.25' WHERE id = $2`, other, fund)

	want := []savedPrice{
		{Asset: fund, PricedOn: day, Value: dec("10000"), Currency: "JPY", Method: "automatic", Base: base},
	}
	p.checkPrices(t, fund, want)
	if got := p.coefficients(t, fund); len(got) != 1 || got[0] != "0.5" {
		t.Errorf("coefficients = %v, want [0.5]", got)
	}
}

func TestSaveEstimates_SkipsAssetWithoutBasePrice(t *testing.T) {
	p := newPricePages(t)
	priced := p.insertAsset(t, "Example Index", "EXI", PriceManual, 0)
	unpriced := p.insertAsset(t, "Example US Index", "EXUI", PriceExchange, 0)
	fund := p.insertAsset(t, "Example Index Fund", "EXIF", PriceEstimate, priced)
	noBase := p.insertAsset(t, "Example US Index Fund", "EXUF", PriceEstimate, unpriced)
	day := todayText()
	p.insertPrice(t, priced, day, "20000", "JPY")
	// A price in USD without a rate has no price in yen.
	p.insertPrice(t, unpriced, day, "100", "USD")

	p.saveEstimates(t)

	p.checkPrices(t, fund, []savedPrice{
		{Asset: fund, PricedOn: day, Value: dec("10000"), Currency: "JPY", Method: "automatic", Base: priced},
	})
	p.checkPrices(t, noBase, nil)
}

func TestSaveEstimates_ManualPriceStaysAndRunsReplace(t *testing.T) {
	p := newPricePages(t)
	base := p.insertAsset(t, "Example Index", "EXI", PriceManual, 0)
	manual := p.insertAsset(t, "Example Index Fund", "EXIF", PriceEstimate, base)
	automatic := p.insertAsset(t, "Example Other Fund", "EXOF", PriceEstimate, base)
	day := todayText()
	p.insertPrice(t, base, day, "20000", "JPY")
	p.insertPrice(t, manual, day, "9999", "JPY")

	p.saveEstimates(t)
	count := p.countPrices(t)
	p.exec(t, `UPDATE prices SET value = '24000' WHERE asset_definition_id = $1`, base)
	p.saveEstimates(t)

	if got := p.countPrices(t); got != count {
		t.Errorf("prices after the second run = %d, want %d", got, count)
	}
	p.checkPrices(t, manual, []savedPrice{
		{Asset: manual, PricedOn: day, Value: dec("9999"), Currency: "JPY", Method: "manual"},
	})
	p.checkPrices(t, automatic, []savedPrice{
		{Asset: automatic, PricedOn: day, Value: dec("12000"), Currency: "JPY", Method: "automatic", Base: base},
	})
}

func TestSaveEstimates_CancelledContextSavesNothing(t *testing.T) {
	p := newPricePages(t)
	base := p.insertAsset(t, "Example Index", "EXI", PriceManual, 0)
	p.insertAsset(t, "Example Index Fund", "EXIF", PriceEstimate, base)
	p.insertPrice(t, base, todayText(), "20000", "JPY")

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := NewService(NewStore(p.db)).SaveEstimates(ctx); err == nil {
		t.Error("SaveEstimates with a cancelled context = nil, want an error")
	}
	if got := p.countPrices(t); got != 1 {
		t.Errorf("prices = %d, want only the price of the base asset", got)
	}
}

func TestSaveEstimates_TodayInJapan(t *testing.T) {
	p := newPricePages(t)
	base := p.insertAsset(t, "Example Index", "EXI", PriceManual, 0)
	fund := p.insertAsset(t, "Example Index Fund", "EXIF", PriceEstimate, base)
	p.insertPrice(t, base, "2000-01-01", "20000", "JPY")
	p.insertPrice(t, base, "2000-01-02", "22000", "JPY")

	synctest.Test(t, func(t *testing.T) {
		// The clock of the bubble starts at 2000-01-01 00:00 UTC.
		time.Sleep(14*time.Hour + 59*time.Minute)
		p.saveEstimates(t)
		time.Sleep(time.Minute)
		p.saveEstimates(t)
	})
	p.checkPrices(t, fund, []savedPrice{
		{Asset: fund, PricedOn: "2000-01-01", Value: dec("10000"), Currency: "JPY", Method: "automatic", Base: base},
		{Asset: fund, PricedOn: "2000-01-02", Value: dec("11000"), Currency: "JPY", Method: "automatic", Base: base},
	})
}
