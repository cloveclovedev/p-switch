package price

import (
	"errors"
	"testing"
	"time"

	"github.com/shopspring/decimal"
)

// insertPrice saves a price of an asset with SQL, because no page writes one.
func (p *pricePages) insertPrice(t *testing.T, asset int64, pricedOn, value, currency string) {
	t.Helper()
	p.exec(t, `INSERT INTO prices (asset_definition_id, priced_on, value, currency, record_method, recorded_at)
		VALUES ($1, $2, $3, $4, 'manual', now())`, asset, pricedOn, value, currency)
}

// insertRate saves a manual price in yen of one unit of currency with SQL,
// because no code writes a manual rate.
func (p *pricePages) insertRate(t *testing.T, currency, pricedOn, value string) {
	t.Helper()
	p.exec(t, `INSERT INTO prices (target_currency, priced_on, value, currency, record_method, recorded_at)
		VALUES ($1, $2, $3, 'JPY', 'manual', now())`, currency, pricedOn, value)
}

// setUnitSize sets the price unit size of the asset definition with id.
func (p *pricePages) setUnitSize(t *testing.T, id int64, size int) {
	t.Helper()
	p.exec(t, `UPDATE asset_definitions SET price_unit_size = $1 WHERE id = $2`, size, id)
}

// checkPriceInYen checks the price in yen of asset on the day on. want is
// empty when the asset has no price in yen on that day.
func (p *pricePages) checkPriceInYen(t *testing.T, asset int64, on, want string) {
	t.Helper()
	day, err := time.Parse(time.DateOnly, on)
	if err != nil {
		t.Fatal(err)
	}
	got, ok, err := NewService(NewStore(p.db)).PriceInYen(t.Context(), asset, day)
	if err != nil {
		t.Fatalf("PriceInYen(%d, %s) error = %v", asset, on, err)
	}
	switch {
	case want == "" && ok:
		t.Errorf("PriceInYen(%d, %s) = %s, want no price", asset, on, got)
	case want != "" && !ok:
		t.Errorf("PriceInYen(%d, %s) = no price, want %s", asset, on, want)
	case want != "" && got.String() != want:
		t.Errorf("PriceInYen(%d, %s) = %s, want %s", asset, on, got, want)
	}
}

func TestPriceInYen_HolidayUsesBusinessDayBefore(t *testing.T) {
	p := newPricePages(t)
	fund := p.insertAsset(t, "Example Fund", "EXF", PriceManual, 0)
	// 2026-01-12 is a holiday on a Monday.
	p.insertPrice(t, fund, "2026-01-08", "10100", "JPY")
	p.insertPrice(t, fund, "2026-01-09", "10200", "JPY")
	p.insertPrice(t, fund, "2026-01-13", "10300", "JPY")

	p.checkPriceInYen(t, fund, "2026-01-10", "10200")
	p.checkPriceInYen(t, fund, "2026-01-12", "10200")
	p.checkPriceInYen(t, fund, "2026-01-13", "10300")
}

func TestPriceInYen_ProductOfNewestPriceAndRate(t *testing.T) {
	p := newPricePages(t)
	stock := p.insertAsset(t, "Example US Stock", "EXUS", PriceExchange, 0)
	p.insertPrice(t, stock, "2026-01-05", "100", "USD")
	p.insertPrice(t, stock, "2026-01-07", "120.5", "USD")
	p.insertRate(t, "USD", "2026-01-06", "150")
	p.insertRate(t, "USD", "2026-01-08", "152")

	for _, tc := range []struct{ on, want string }{
		// The price and the rate have different dates.
		{"2026-01-06", "15000"},
		{"2026-01-07", "18075"},
		{"2026-01-09", "18316"},
	} {
		p.checkPriceInYen(t, stock, tc.on, tc.want)
	}
}

func TestPriceInYen_IgnoresValuesAfterDay(t *testing.T) {
	p := newPricePages(t)
	fund := p.insertAsset(t, "Example Fund", "EXF", PriceManual, 0)
	stock := p.insertAsset(t, "Example US Stock", "EXUS", PriceExchange, 0)
	p.insertPrice(t, fund, "2026-01-07", "10000", "JPY")
	p.insertPrice(t, stock, "2026-01-05", "100", "USD")
	p.insertPrice(t, stock, "2026-01-08", "200", "USD")
	p.insertRate(t, "USD", "2026-01-05", "150")
	p.insertRate(t, "USD", "2026-01-07", "160")

	p.checkPriceInYen(t, stock, "2026-01-06", "15000")
	// The asset has no price on or before the day.
	p.checkPriceInYen(t, fund, "2026-01-06", "")
	p.checkPriceInYen(t, stock, "2026-01-04", "")
}

func TestPriceInYen_NoRate(t *testing.T) {
	p := newPricePages(t)
	stock := p.insertAsset(t, "Example US Stock", "EXUS", PriceExchange, 0)
	p.insertPrice(t, stock, "2026-01-05", "100", "USD")
	p.insertRate(t, "USD", "2026-01-07", "150")

	p.checkPriceInYen(t, stock, "2026-01-06", "")
	p.checkPriceInYen(t, stock, "2026-01-07", "15000")
}

func TestPriceInYen_FixedAsset(t *testing.T) {
	p := newPricePages(t)
	yenCash := p.insertAsset(t, "Example Yen", "JPY", PriceFixed, 0)
	dollarCash := p.insertAsset(t, "Example Dollar", "USD", PriceFixed, 0)
	p.insertRate(t, "USD", "2026-01-05", "150.25")

	p.checkPriceInYen(t, yenCash, "2026-01-01", "1")
	p.checkPriceInYen(t, dollarCash, "2026-01-06", "150.25")
	// A fixed asset in USD without a rate on or before the day.
	p.checkPriceInYen(t, dollarCash, "2026-01-04", "")
}

func TestPriceInYen_ProductHoldsEveryDigit(t *testing.T) {
	p := newPricePages(t)
	coin := p.insertAsset(t, "Example Coin", "EXC", PriceExchange, 0)
	p.insertPrice(t, coin, "2026-01-05", "12345.12345678901234567891", "USD")
	p.insertRate(t, "USD", "2026-01-05", "150.00000000000000000003")

	p.checkPriceInYen(t, coin, "2026-01-05", "1851768.5185183518518522068537037036703703703673")
}

func TestPriceInYen_DividesYenPriceByUnitSize(t *testing.T) {
	p := newPricePages(t)
	fund := p.insertAsset(t, "Example Fund", "EXF", PriceSource, 0)
	p.setUnitSize(t, fund, 10000)
	p.insertPrice(t, fund, "2026-01-05", "12345", "JPY")

	p.checkPriceInYen(t, fund, "2026-01-05", "1.2345")
}

func TestPriceInYen_DividesProductByUnitSize(t *testing.T) {
	p := newPricePages(t)
	stock := p.insertUSDAsset(t, "Example US Fund", "EXUF")
	p.setUnitSize(t, stock, 10000)
	p.insertPrice(t, stock, "2026-01-05", "250", "USD")
	p.insertRate(t, "USD", "2026-01-05", "150.5")

	// 250 × 150.5 / 10000
	p.checkPriceInYen(t, stock, "2026-01-05", "3.7625")
}

func TestPriceInYen_UnknownAsset(t *testing.T) {
	p := newPricePages(t)
	_, _, err := NewService(NewStore(p.db)).PriceInYen(t.Context(), 1, time.Date(2026, 1, 5, 0, 0, 0, 0, time.UTC))
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("PriceInYen of an unknown id error = %v, want ErrNotFound", err)
	}
}

func TestInYen(t *testing.T) {
	rate := decimal.NewNullDecimal(decimal.RequireFromString("150.5"))
	for _, tc := range []struct {
		name   string
		price  Quote
		rate   decimal.NullDecimal
		want   string
		wantOK bool
	}{
		{"yen without a rate", Quote{decimal.RequireFromString("1000"), "JPY"}, decimal.NullDecimal{}, "1000", true},
		{"dollar with a rate", Quote{decimal.RequireFromString("2"), "USD"}, rate, "301", true},
		{"dollar without a rate", Quote{decimal.RequireFromString("2"), "USD"}, decimal.NullDecimal{}, "", false},
		{"many decimal places", Quote{decimal.RequireFromString("0.00000000000000000001"), "USD"},
			decimal.NewNullDecimal(decimal.RequireFromString("0.00000000000000000003")), "0.0000000000000000000000000000000000000003", true},
	} {
		got, ok := InYen(tc.price, tc.rate, 1)
		if ok != tc.wantOK || (ok && got.String() != tc.want) {
			t.Errorf("%s: InYen = %s, %v, want %s, %v", tc.name, got, ok, tc.want, tc.wantOK)
		}
	}
}
