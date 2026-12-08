package price

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/mkuri/p-switch/internal/core/japantime"
)

// savedRate is one saved rate of a currency, as the table holds it.
type savedRate struct {
	Currency, PricedOn, Value, InCurrency, Method, Source string
}

// rates returns every saved rate, in the order of the currency and the date.
func (p *pricePages) rates(t *testing.T) []savedRate {
	t.Helper()
	rows, err := p.db.QueryContext(t.Context(), `SELECT target_currency, priced_on::text, value::text,
		currency, record_method, coalesce(source, '')
		FROM prices WHERE target_currency IS NOT NULL ORDER BY target_currency, priced_on`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []savedRate
	for rows.Next() {
		var r savedRate
		if err := rows.Scan(&r.Currency, &r.PricedOn, &r.Value, &r.InCurrency, &r.Method, &r.Source); err != nil {
			t.Fatal(err)
		}
		got = append(got, r)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return got
}

// checkRates fails t unless the saved rates are want.
func (p *pricePages) checkRates(t *testing.T, want []savedRate) {
	t.Helper()
	got := p.rates(t)
	if len(got) != len(want) {
		t.Fatalf("rates = %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("rate %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestRetrievePrices_SavesTheRateOfEachCurrency(t *testing.T) {
	p := newPricePages(t)
	p.insertSourced(t, "EXE", "yahoo_finance", "USD")
	day := yesterdayText()
	listed := newFakeSource(map[string]fakeQuote{"EXE": {Value: "321.5", On: day}})
	rates := newFakeSource(map[string]fakeQuote{"USD": {Value: "150.123456789012345678", On: day}})

	err := p.retrieveWithRates(t.Context(), map[string]Source{"yahoo_finance": listed}, rates)
	if err != nil {
		t.Fatalf("RetrievePrices = %v, want nil", err)
	}

	p.checkRates(t, []savedRate{
		{Currency: "USD", PricedOn: day, Value: "150.123456789012345678", InCurrency: "JPY", Method: "automatic", Source: "yahoo_finance"},
	})
}

func TestRetrievePrices_AsksForTheRateOfEachCurrencyOtherThanYenOnce(t *testing.T) {
	day := yesterdayText()

	t.Run("yen only", func(t *testing.T) {
		p := newPricePages(t)
		p.insertSourced(t, "EXF1", "mufg_fund_api", "JPY")
		p.insertAsset(t, "Example Fund", "EXF2", PriceManual, 0)
		funds := newFakeSource(map[string]fakeQuote{"EXF1": {Value: "12000", On: day}})
		rates := newFakeSource(nil)

		if err := p.retrieveWithRates(t.Context(), map[string]Source{"mufg_fund_api": funds}, rates); err != nil {
			t.Fatalf("RetrievePrices = %v, want nil", err)
		}

		if len(rates.calls) != 0 {
			t.Errorf("rate calls = %v, want none", rates.calls)
		}
		p.checkRates(t, nil)
	})

	t.Run("two definitions in USD", func(t *testing.T) {
		p := newPricePages(t)
		p.insertSourced(t, "EXE", "yahoo_finance", "USD")
		// A price method other than source also needs the rate.
		manual := p.insertAsset(t, "Example US Stock", "EXUS", PriceManual, 0)
		p.exec(t, `UPDATE asset_definitions SET price_currency = 'USD' WHERE id = $1`, manual)
		listed := newFakeSource(map[string]fakeQuote{"EXE": {Value: "321.5", On: day}})
		rates := newFakeSource(map[string]fakeQuote{"USD": {Value: "150", On: day}})

		if err := p.retrieveWithRates(t.Context(), map[string]Source{"yahoo_finance": listed}, rates); err != nil {
			t.Fatalf("RetrievePrices = %v, want nil", err)
		}

		if len(rates.calls) != 1 || rates.calls["USD"] != 1 {
			t.Errorf("rate calls = %v, want one call of USD", rates.calls)
		}
	})
}

func TestRetrievePrices_FailureOfOneRate(t *testing.T) {
	tomorrow := japantime.Today().AddDate(0, 0, 1).Format(time.DateOnly)
	for _, tt := range []struct {
		name     string
		rates    Rates
		reason   string
		external string
	}{
		{"error of the source", namedRates(newFakeSource(map[string]fakeQuote{"USD": {Err: errors.New("made-up rate unavailable")}})),
			"rate USD: made-up rate unavailable", "yahoo_finance rate USD: error"},
		{"value of 0", namedRates(newFakeSource(map[string]fakeQuote{"USD": {Value: "0", On: yesterdayText()}})),
			"rate USD: the value 0 is not greater than 0", "yahoo_finance rate USD: value not positive"},
		{"no date", namedRates(newFakeSource(map[string]fakeQuote{"USD": {Value: "150"}})),
			"rate USD: the source gave no date", "yahoo_finance rate USD: no date"},
		{"date after today", namedRates(newFakeSource(map[string]fakeQuote{"USD": {Value: "150", On: tomorrow}})),
			"rate USD: the date " + tomorrow + " is after today", "yahoo_finance rate USD: date after today"},
		{"no source of rates", Rates{Name: "yahoo_finance"}, "rate USD: no source of rates", "yahoo_finance rate USD: no rate source"},
		{"no name of the source", Rates{Source: newFakeSource(map[string]fakeQuote{"USD": {Value: "150", On: yesterdayText()}})},
			"rate USD: the source of rates has no name", "rate USD: no source name"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			p := newPricePages(t)
			etf := p.insertSourced(t, "EXE", "yahoo_finance", "USD")
			p.insertRate(t, "USD", "2026-01-05", "149")
			day := yesterdayText()
			listed := newFakeSource(map[string]fakeQuote{"EXE": {Value: "321.5", On: day}})

			err := NewService(NewStore(p.db)).RetrievePrices(t.Context(), map[string]Source{"yahoo_finance": listed}, tt.rates)
			if err == nil || !strings.Contains(err.Error(), tt.reason) || !strings.Contains(err.Error(), "1 of 1 currencies failed") {
				t.Errorf("RetrievePrices = %v, want an error that holds %q", err, tt.reason)
			}
			if got := externalLines(t, err); !slices.Equal(got, []string{tt.external}) {
				t.Errorf("external reason = %q, want %q", got, tt.external)
			}

			p.checkPrices(t, etf, []savedPrice{
				{Asset: etf, PricedOn: day, Value: dec("321.5"), Currency: "USD", Method: "automatic", Source: "yahoo_finance"},
			})
			p.checkRates(t, []savedRate{
				{Currency: "USD", PricedOn: "2026-01-05", Value: "149", InCurrency: "JPY", Method: "manual"},
			})
		})
	}
}

// namedRates is src as the source of rates with the name yahoo_finance.
func namedRates(src RateSource) Rates {
	return Rates{Name: "yahoo_finance", Source: src}
}

func TestRetrievePrices_SkipsRateOfCurrencyThatNoDefinitionHasAnyMore(t *testing.T) {
	p := newPricePages(t)
	stock := p.insertAsset(t, "Example US Stock", "EXUS", PriceManual, 0)
	p.exec(t, `UPDATE asset_definitions SET price_currency = 'USD' WHERE id = $1`, stock)
	rates := newFakeSource(map[string]fakeQuote{"USD": {Value: "150", On: yesterdayText()}})
	// The only definition in USD changes to JPY during the call of the rate.
	rates.during = func(string) {
		p.exec(t, `UPDATE asset_definitions SET price_currency = 'JPY' WHERE id = $1`, stock)
	}

	if err := p.retrieveWithRates(t.Context(), nil, rates); err != nil {
		t.Fatalf("RetrievePrices = %v, want nil", err)
	}

	if rates.calls["USD"] != 1 {
		t.Errorf("rate calls = %v, want one call of USD", rates.calls)
	}
	p.checkRates(t, nil)
}

func TestRetrievePrices_ContextEndsDuringTheRatesSavesNothing(t *testing.T) {
	p := newPricePages(t)
	p.insertSourced(t, "EXE", "yahoo_finance", "USD")
	day := yesterdayText()
	listed := newFakeSource(map[string]fakeQuote{"EXE": {Value: "321.5", On: day}})
	rates := newFakeSource(map[string]fakeQuote{"USD": {Value: "150", On: day}})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	// The signal comes after the price of the asset came back.
	rates.during = func(string) { cancel() }

	err := p.retrieveWithRates(ctx, map[string]Source{"yahoo_finance": listed}, rates)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("RetrievePrices = %v, want the error of the context", err)
	}

	if got := p.countPrices(t); got != 0 {
		t.Errorf("prices = %d, want 0", got)
	}
	p.checkRates(t, nil)
}

func TestRetrievePrices_RunsReplaceTheRateAndManualRateStays(t *testing.T) {
	p := newPricePages(t)
	p.insertSourced(t, "EXE", "yahoo_finance", "USD")
	day := yesterdayText()
	before := japantime.Today().AddDate(0, 0, -2).Format(time.DateOnly)
	p.insertRate(t, "USD", before, "149")
	listed := newFakeSource(map[string]fakeQuote{"EXE": {Value: "321.5", On: day}})
	rates := newFakeSource(map[string]fakeQuote{"USD": {Value: "150", On: day}})
	sources := map[string]Source{"yahoo_finance": listed}

	if err := p.retrieveWithRates(t.Context(), sources, rates); err != nil {
		t.Fatalf("first RetrievePrices = %v, want nil", err)
	}
	count := len(p.rates(t))
	rates.quotes["USD"] = fakeQuote{Value: "151.25", On: day}
	if err := p.retrieveWithRates(t.Context(), sources, rates); err != nil {
		t.Fatalf("second RetrievePrices = %v, want nil", err)
	}

	if got := len(p.rates(t)); got != count {
		t.Errorf("rates after the second run = %d, want %d", got, count)
	}
	p.checkRates(t, []savedRate{
		{Currency: "USD", PricedOn: before, Value: "149", InCurrency: "JPY", Method: "manual"},
		{Currency: "USD", PricedOn: day, Value: "151.25", InCurrency: "JPY", Method: "automatic", Source: "yahoo_finance"},
	})

	// A run on the date of a manual rate leaves the manual rate.
	rates.quotes["USD"] = fakeQuote{Value: "152", On: before}
	if err := p.retrieveWithRates(t.Context(), sources, rates); err != nil {
		t.Fatalf("third RetrievePrices = %v, want nil", err)
	}
	p.checkRates(t, []savedRate{
		{Currency: "USD", PricedOn: before, Value: "149", InCurrency: "JPY", Method: "manual"},
		{Currency: "USD", PricedOn: day, Value: "151.25", InCurrency: "JPY", Method: "automatic", Source: "yahoo_finance"},
	})
}

func TestRetrievePrices_PriceInYenUsesTheRetrievedRate(t *testing.T) {
	p := newPricePages(t)
	etf := p.insertSourced(t, "EXE", "yahoo_finance", "USD")
	day := yesterdayText()
	listed := newFakeSource(map[string]fakeQuote{"EXE": {Value: "321.5", On: day}})
	rates := newFakeSource(map[string]fakeQuote{"USD": {Value: "150.25", On: day}})

	if err := p.retrieveWithRates(t.Context(), map[string]Source{"yahoo_finance": listed}, rates); err != nil {
		t.Fatalf("RetrievePrices = %v, want nil", err)
	}

	// 321.5 times 150.25.
	p.checkPriceInYen(t, etf, day, "48305.375")
}

func TestCallRates_WaitsAndCallsAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		src := newAnsweringRates(map[string][]answer{
			"USD": {{Err: waitError{30 * time.Second}}, {Value: "150"}},
		})

		rates, failures, err := callRates(t.Context(), Rates{Name: "yahoo_finance", Source: src}, []string{"USD"}, japantime.Today())
		if err != nil {
			t.Fatalf("callRates = %v, want nil", err)
		}

		if len(failures) != 0 {
			t.Errorf("failures = %v, want none", failures)
		}
		if len(rates) != 1 || !rates[0].Value.Equal(dec("150")) || rates[0].Currency != "USD" {
			t.Errorf("rates = %+v, want the value 150 of USD", rates)
		}
		calls := src.calls["USD"]
		if len(calls) != 2 {
			t.Fatalf("calls = %d, want 2", len(calls))
		}
		if got := calls[1].Sub(calls[0]); got != 30*time.Second {
			t.Errorf("time between the calls = %s, want 30s", got)
		}
	})
}

func TestCallRates_WaitAboveTheLimitFails(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		src := newAnsweringRates(map[string][]answer{"USD": {{Err: waitError{61 * time.Second}}}})

		rates, failures, err := callRates(t.Context(), Rates{Name: "yahoo_finance", Source: src}, []string{"USD"}, japantime.Today())
		if err != nil {
			t.Fatalf("callRates = %v, want nil", err)
		}

		if len(rates) != 0 || len(failures) != 1 || !strings.Contains(failures[0].Error(), "rate USD: the source asked to wait 1m1s") {
			t.Errorf("rates = %+v, failures = %v, want one failure of USD for the wait", rates, failures)
		}
		if got := len(src.calls["USD"]); got != 1 {
			t.Errorf("calls = %d, want 1", got)
		}
	})
}

func TestCallRates_SecondRequestToWaitFails(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		src := newAnsweringRates(map[string][]answer{
			"USD": {{Err: waitError{10 * time.Second}}, {Err: waitError{10 * time.Second}}},
		})

		rates, failures, err := callRates(t.Context(), namedRates(src), []string{"USD"}, japantime.Today())
		if err != nil {
			t.Fatalf("callRates = %v, want nil", err)
		}

		if len(rates) != 0 || len(failures) != 1 ||
			!strings.Contains(failures[0].Error(), "rate USD: the source asked to wait again after a wait of 10s") {
			t.Errorf("rates = %+v, failures = %v, want one failure of USD for the second wait", rates, failures)
		}
		if got := len(src.calls["USD"]); got != 2 {
			t.Errorf("calls = %d, want 2", got)
		}
	})
}
