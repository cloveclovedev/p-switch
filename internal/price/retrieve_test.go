package price

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"github.com/mkuri/p-switch/internal/core/japantime"
)

// fakeQuote is what the fake source returns for one code. An empty On gives
// the zero time.
type fakeQuote struct {
	Value string
	On    string
	Err   error
}

// fakeSource is a price source that returns made-up prices by code, and
// counts its calls.
type fakeSource struct {
	quotes map[string]fakeQuote
	calls  map[string]int
	// during runs in each call, when it is not nil.
	during func(code string)
}

func newFakeSource(quotes map[string]fakeQuote) *fakeSource {
	return &fakeSource{quotes: quotes, calls: map[string]int{}}
}

func (f *fakeSource) Latest(ctx context.Context, code, currency string) (decimal.Decimal, time.Time, error) {
	f.calls[code]++
	if f.during != nil {
		f.during(code)
	}
	if err := ctx.Err(); err != nil {
		return decimal.Decimal{}, time.Time{}, err
	}
	q, ok := f.quotes[code]
	if !ok {
		return decimal.Decimal{}, time.Time{}, errors.New("made-up unknown code")
	}
	if q.Err != nil {
		return decimal.Decimal{}, time.Time{}, q.Err
	}
	if q.On == "" {
		return decimal.RequireFromString(q.Value), time.Time{}, nil
	}
	on, err := time.Parse(time.DateOnly, q.On)
	if err != nil {
		panic(err)
	}
	// A source gives the date in its own time zone.
	return decimal.RequireFromString(q.Value), time.Date(on.Year(), on.Month(), on.Day(), 0, 0, 0, 0, japantime.Zone()), nil
}

// RateInYen gives the made-up rate of currency as the quote of the code
// currency, and counts the call under that code.
func (f *fakeSource) RateInYen(ctx context.Context, currency string) (decimal.Decimal, time.Time, error) {
	return f.Latest(ctx, currency, yen)
}

// insertSourced saves an asset definition with the price method source, with
// the source and the currency, and returns its id.
func (p *pricePages) insertSourced(t *testing.T, code, source, currency string) int64 {
	t.Helper()
	id := p.insertAsset(t, "Example "+code, code, PriceSource, 0)
	p.exec(t, `UPDATE asset_definitions SET price_source = $1, price_currency = $2 WHERE id = $3`, source, currency, id)
	return id
}

// retrievePrices runs the retrieval once with sources and returns its error.
// The source of the rates gives a made-up rate of USD on yesterday.
func (p *pricePages) retrievePrices(ctx context.Context, sources map[string]Source) error {
	rates := newFakeSource(map[string]fakeQuote{"USD": {Value: "150", On: yesterdayText()}})
	return p.retrieveWithRates(ctx, sources, rates)
}

// retrieveWithRates runs the retrieval once with sources and the source of
// the rates rates, with the name yahoo_finance, and returns its error.
func (p *pricePages) retrieveWithRates(ctx context.Context, sources map[string]Source, rates RateSource) error {
	return NewService(NewStore(p.db)).RetrievePrices(ctx, sources, Rates{Name: "yahoo_finance", Source: rates})
}

// yesterdayText is the day before today in Japan time, as a date.
func yesterdayText() string {
	return japantime.Today().AddDate(0, 0, -1).Format(time.DateOnly)
}

func TestRetrievePrices_SavesTheNAVAsItIs(t *testing.T) {
	p := newPricePages(t)
	fund := p.insertSourced(t, "EXF1", "mufg_fund_api", "JPY")
	etf := p.insertSourced(t, "EXE", "yahoo_finance", "USD")
	day := yesterdayText()
	funds := newFakeSource(map[string]fakeQuote{"EXF1": {Value: "12345.12345678901234567890", On: day}})
	listed := newFakeSource(map[string]fakeQuote{"EXE": {Value: "321.5", On: "2026-01-05"}})

	err := p.retrievePrices(t.Context(), map[string]Source{"mufg_fund_api": funds, "yahoo_finance": listed})
	if err != nil {
		t.Fatalf("RetrievePrices = %v, want nil", err)
	}

	p.checkPrices(t, fund, []savedPrice{
		{Asset: fund, PricedOn: day, Value: dec("12345.12345678901234567890"), Currency: "JPY", Method: "automatic", Source: "mufg_fund_api"},
	})
	if got := p.prices(t, fund)[0].Value.String(); got != "12345.1234567890123456789" {
		t.Errorf("value = %s, want every decimal place of the source", got)
	}
	p.checkPrices(t, etf, []savedPrice{
		{Asset: etf, PricedOn: "2026-01-05", Value: dec("321.5"), Currency: "USD", Method: "automatic", Source: "yahoo_finance"},
	})
}

func TestRetrievePrices_FailureOfOneAsset(t *testing.T) {
	p := newPricePages(t)
	ok := p.insertSourced(t, "EXF1", "mufg_fund_api", "JPY")
	failing := p.insertSourced(t, "EXF2", "mufg_fund_api", "JPY")
	zero := p.insertSourced(t, "EXF3", "mufg_fund_api", "JPY")
	noDate := p.insertSourced(t, "EXF4", "mufg_fund_api", "JPY")
	future := p.insertSourced(t, "EXF5", "mufg_fund_api", "JPY")
	unknown := p.insertSourced(t, "EXE", "yahoo_finance", "USD")
	p.insertPrice(t, failing, "2026-01-05", "10000", "JPY")
	day := yesterdayText()
	tomorrow := japantime.Today().AddDate(0, 0, 1).Format(time.DateOnly)
	funds := newFakeSource(map[string]fakeQuote{
		"EXF1": {Value: "12000", On: day},
		"EXF2": {Err: errors.New("made-up service unavailable")},
		"EXF3": {Value: "0", On: day},
		"EXF4": {Value: "12000"},
		"EXF5": {Value: "12000", On: tomorrow},
	})

	err := p.retrievePrices(t.Context(), map[string]Source{"mufg_fund_api": funds})
	if err == nil {
		t.Fatal("RetrievePrices = nil, want an error")
	}

	p.checkPrices(t, ok, []savedPrice{
		{Asset: ok, PricedOn: day, Value: dec("12000"), Currency: "JPY", Method: "automatic", Source: "mufg_fund_api"},
	})
	p.checkPrices(t, failing, []savedPrice{
		{Asset: failing, PricedOn: "2026-01-05", Value: dec("10000"), Currency: "JPY", Method: "manual"},
	})
	p.checkPrices(t, zero, nil)
	p.checkPrices(t, noDate, nil)
	p.checkPrices(t, future, nil)
	p.checkPrices(t, unknown, nil)
	for _, want := range []string{
		"5 of 6 assets failed",
		"mufg_fund_api EXF2: made-up service unavailable",
		"mufg_fund_api EXF3: the value 0 is not greater than 0",
		"mufg_fund_api EXF4: the source gave no date",
		"mufg_fund_api EXF5: the date " + tomorrow + " is after today",
		"yahoo_finance EXE: no source with this name",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("RetrievePrices = %q, want it to hold %q", err, want)
		}
	}
	if strings.Contains(err.Error(), "EXF1") {
		t.Errorf("RetrievePrices = %q, want no name of the saved asset", err)
	}
	wantExternal := []string{
		"mufg_fund_api EXF2: error",
		"mufg_fund_api EXF3: value not positive",
		"mufg_fund_api EXF4: no date",
		"mufg_fund_api EXF5: date after today",
		"yahoo_finance EXE: no source",
	}
	if got := externalLines(t, err); !slices.Equal(got, wantExternal) {
		t.Errorf("external reason = %q, want %q", got, wantExternal)
	}
}

func TestRetrievePrices_ExternalReasonHoldsNoAmount(t *testing.T) {
	p := newPricePages(t)
	p.insertSourced(t, "EXF1", "mufg_fund_api", "JPY")
	p.insertSourced(t, "EXF2", "mufg_fund_api", "JPY")
	funds := newFakeSource(map[string]fakeQuote{
		"EXF1": {Err: errors.New("made-up answer with the value 12345.678")},
		"EXF2": {Value: "-12345.678", On: yesterdayText()},
	})

	err := p.retrievePrices(t.Context(), map[string]Source{"mufg_fund_api": funds})
	if err == nil || strings.Count(err.Error(), "12345.678") != 2 {
		t.Fatalf("RetrievePrices = %v, want an error with both values", err)
	}

	want := []string{"mufg_fund_api EXF1: error", "mufg_fund_api EXF2: value not positive"}
	if got := externalLines(t, err); !slices.Equal(got, want) {
		t.Errorf("external reason = %q, want %q", got, want)
	}
}

// externalLines returns the lines of the external reason of err, the text
// of FailureReasonExternal.
func externalLines(t *testing.T, err error) []string {
	t.Helper()
	var e interface{ FailureReasonExternal() string }
	if !errors.As(err, &e) {
		t.Fatalf("RetrievePrices = %v, want an error with FailureReasonExternal", err)
	}
	return strings.Split(e.FailureReasonExternal(), "\n")
}

func TestRetrievePrices_RunsReplaceAndManualPriceStays(t *testing.T) {
	p := newPricePages(t)
	automatic := p.insertSourced(t, "EXF1", "mufg_fund_api", "JPY")
	manual := p.insertSourced(t, "EXF2", "mufg_fund_api", "JPY")
	day := yesterdayText()
	p.insertPrice(t, manual, day, "9999", "JPY")
	funds := newFakeSource(map[string]fakeQuote{
		"EXF1": {Value: "12000", On: day},
		"EXF2": {Value: "13000", On: day},
	})
	sources := map[string]Source{"mufg_fund_api": funds}

	if err := p.retrievePrices(t.Context(), sources); err != nil {
		t.Fatalf("first RetrievePrices = %v, want nil", err)
	}
	count := p.countPrices(t)
	funds.quotes["EXF1"] = fakeQuote{Value: "12500.5", On: day}
	if err := p.retrievePrices(t.Context(), sources); err != nil {
		t.Fatalf("second RetrievePrices = %v, want nil", err)
	}

	if got := p.countPrices(t); got != count {
		t.Errorf("prices after the second run = %d, want %d", got, count)
	}
	p.checkPrices(t, automatic, []savedPrice{
		{Asset: automatic, PricedOn: day, Value: dec("12500.5"), Currency: "JPY", Method: "automatic", Source: "mufg_fund_api"},
	})
	p.checkPrices(t, manual, []savedPrice{
		{Asset: manual, PricedOn: day, Value: dec("9999"), Currency: "JPY", Method: "manual"},
	})
}

func TestRetrievePrices_CallsTheSourceOnceForEachAsset(t *testing.T) {
	p := newPricePages(t)
	p.insertSourced(t, "EXF1", "mufg_fund_api", "JPY")
	p.insertSourced(t, "EXF2", "mufg_fund_api", "JPY")
	p.insertSourced(t, "EXE", "yahoo_finance", "USD")
	day := yesterdayText()
	funds := newFakeSource(map[string]fakeQuote{
		"EXF1": {Value: "12000", On: day},
		"EXF2": {Err: errors.New("made-up failure")},
	})
	listed := newFakeSource(map[string]fakeQuote{"EXE": {Value: "321.5", On: day}})

	err := p.retrievePrices(t.Context(), map[string]Source{"mufg_fund_api": funds, "yahoo_finance": listed})
	if err == nil {
		t.Fatal("RetrievePrices = nil, want the error of EXF2")
	}

	for _, c := range []struct {
		source *fakeSource
		calls  map[string]int
	}{
		{funds, map[string]int{"EXF1": 1, "EXF2": 1}},
		{listed, map[string]int{"EXE": 1}},
	} {
		if len(c.source.calls) != len(c.calls) {
			t.Errorf("calls = %v, want %v", c.source.calls, c.calls)
		}
		for code, n := range c.calls {
			if c.source.calls[code] != n {
				t.Errorf("calls = %v, want %v", c.source.calls, c.calls)
			}
		}
	}
}

func TestRetrievePrices_CancelledContextSavesNothing(t *testing.T) {
	p := newPricePages(t)
	p.insertSourced(t, "EXF1", "mufg_fund_api", "JPY")
	p.insertSourced(t, "EXF2", "mufg_fund_api", "JPY")
	day := yesterdayText()
	funds := newFakeSource(map[string]fakeQuote{
		"EXF1": {Value: "12000", On: day},
		"EXF2": {Value: "13000", On: day},
	})

	t.Run("before the run", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if err := p.retrievePrices(ctx, map[string]Source{"mufg_fund_api": funds}); !errors.Is(err, context.Canceled) {
			t.Errorf("RetrievePrices = %v, want the error of the context", err)
		}
		if got := p.countPrices(t); got != 0 {
			t.Errorf("prices = %d, want 0", got)
		}
	})

	t.Run("during the calls", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		// The signal comes after the first call returned a price.
		funds.during = func(code string) {
			if code == "EXF2" {
				cancel()
			}
		}
		if err := p.retrievePrices(ctx, map[string]Source{"mufg_fund_api": funds}); !errors.Is(err, context.Canceled) {
			t.Errorf("RetrievePrices = %v, want the error of the context", err)
		}
		if got := p.countPrices(t); got != 0 {
			t.Errorf("prices = %d, want 0", got)
		}
	})
}

func TestRetrievePrices_SkipsDefinitionChangedDuringTheCalls(t *testing.T) {
	p := newPricePages(t)
	same := p.insertSourced(t, "EXF1", "mufg_fund_api", "JPY")
	changed := p.insertSourced(t, "EXF2", "mufg_fund_api", "JPY")
	manual := p.insertSourced(t, "EXF3", "mufg_fund_api", "JPY")
	day := yesterdayText()
	funds := newFakeSource(map[string]fakeQuote{
		"EXF1": {Value: "12000", On: day},
		"EXF2": {Value: "13000", On: day},
		"EXF3": {Value: "14000", On: day},
	})
	funds.during = func(code string) {
		switch code {
		case "EXF2":
			p.exec(t, `UPDATE asset_definitions SET price_currency = 'USD' WHERE id = $1`, changed)
		case "EXF3":
			p.exec(t, `UPDATE asset_definitions SET price_method = 'manual', price_source = NULL WHERE id = $1`, manual)
		}
	}

	if err := p.retrievePrices(t.Context(), map[string]Source{"mufg_fund_api": funds}); err != nil {
		t.Fatalf("RetrievePrices = %v, want nil", err)
	}

	p.checkPrices(t, same, []savedPrice{
		{Asset: same, PricedOn: day, Value: dec("12000"), Currency: "JPY", Method: "automatic", Source: "mufg_fund_api"},
	})
	p.checkPrices(t, changed, nil)
	p.checkPrices(t, manual, nil)
}
