package price

import (
	"context"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/shopspring/decimal"

	"github.com/mkuri/p-switch/internal/core/japantime"
)

// waitError is an error of a source that asks the caller to wait.
type waitError struct {
	wait time.Duration
}

func (e waitError) Error() string { return "made-up request to wait" }

func (e waitError) RetryAfter() time.Duration { return e.wait }

// answer is one answer of the answering source: a value, or an error.
type answer struct {
	Value string
	Err   error
}

// answeringSource is a price source that gives the answers of a code in
// order, the last one again after the end. It keeps the time of each call.
// Its dates are yesterday in Japan time.
type answeringSource struct {
	answers map[string][]answer
	calls   map[string][]time.Time
}

func newAnsweringSource(answers map[string][]answer) *answeringSource {
	return &answeringSource{answers: answers, calls: map[string][]time.Time{}}
}

func (s *answeringSource) Latest(ctx context.Context, code, currency string) (decimal.Decimal, time.Time, error) {
	n := len(s.calls[code])
	s.calls[code] = append(s.calls[code], time.Now())
	if err := ctx.Err(); err != nil {
		return decimal.Decimal{}, time.Time{}, err
	}
	answers := s.answers[code]
	a := answers[min(n, len(answers)-1)]
	if a.Err != nil {
		return decimal.Decimal{}, time.Time{}, a.Err
	}
	return decimal.RequireFromString(a.Value), japantime.Today().AddDate(0, 0, -1), nil
}

// answeringRates is a source of rates that gives the answers of the
// answering source for each currency.
type answeringRates struct {
	*answeringSource
}

func newAnsweringRates(answers map[string][]answer) answeringRates {
	return answeringRates{newAnsweringSource(answers)}
}

func (s answeringRates) RateInYen(ctx context.Context, currency string) (decimal.Decimal, time.Time, error) {
	return s.Latest(ctx, currency, yen)
}

// fundAssets returns an asset definition with the source mufg_fund_api and
// the currency JPY for each code, with the ids 1, 2, and so on.
func fundAssets(codes ...string) []sourced {
	assets := make([]sourced, len(codes))
	for i, code := range codes {
		assets[i] = sourced{AssetID: int64(i + 1), Code: code, Currency: "JPY", Source: "mufg_fund_api"}
	}
	return assets
}

// checkCalls fails t unless src got want calls for each code.
func checkCalls(t *testing.T, src *answeringSource, want map[string]int) {
	t.Helper()
	for code, n := range want {
		if got := len(src.calls[code]); got != n {
			t.Errorf("calls of %s = %d, want %d", code, got, n)
		}
	}
}

func TestCallSources_WaitsAndCallsAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		src := newAnsweringSource(map[string][]answer{
			"EXF1": {{Err: waitError{30 * time.Second}}, {Value: "12000"}},
		})

		prices, called, failures, err := callSources(t.Context(), map[string]Source{"mufg_fund_api": src}, fundAssets("EXF1"), japantime.Today())
		if err != nil {
			t.Fatalf("callSources = %v, want nil", err)
		}

		if len(failures) != 0 {
			t.Errorf("failures = %v, want none", failures)
		}
		if len(prices) != 1 || !prices[0].Value.Equal(dec("12000")) || prices[0].AssetID != 1 {
			t.Errorf("prices = %+v, want the value 12000 of the asset 1", prices)
		}
		if _, ok := called[1]; !ok {
			t.Errorf("called = %v, want the asset 1", called)
		}
		calls := src.calls["EXF1"]
		if len(calls) != 2 {
			t.Fatalf("calls = %d, want 2", len(calls))
		}
		if got := calls[1].Sub(calls[0]); got != 30*time.Second {
			t.Errorf("time between the calls = %s, want 30s", got)
		}
	})
}

func TestCallSources_FailureAfterTheWait(t *testing.T) {
	for _, tt := range []struct {
		name     string
		second   answer
		reason   string
		external string
	}{
		{"error", answer{Err: errors.New("made-up service unavailable")}, "mufg_fund_api EXF2: made-up service unavailable",
			"mufg_fund_api EXF2: error"},
		{"second wait", answer{Err: waitError{10 * time.Second}}, "mufg_fund_api EXF2: the source asked to wait again after a wait of 30s",
			"mufg_fund_api EXF2: second wait"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				src := newAnsweringSource(map[string][]answer{
					"EXF1": {{Value: "12000"}},
					"EXF2": {{Err: waitError{30 * time.Second}}, tt.second},
					"EXF3": {{Value: "13000"}},
				})

				prices, _, failures, err := callSources(t.Context(), map[string]Source{"mufg_fund_api": src}, fundAssets("EXF1", "EXF2", "EXF3"), japantime.Today())
				if err != nil {
					t.Fatalf("callSources = %v, want nil", err)
				}

				if len(failures) != 1 || !strings.Contains(failures[0].Error(), tt.reason) || failures[0].external() != tt.external {
					t.Errorf("failures = %v, want one that holds %q, with the external reason %q", failures, tt.reason, tt.external)
				}
				if len(prices) != 2 || prices[0].AssetID != 1 || prices[1].AssetID != 3 {
					t.Errorf("prices = %+v, want the prices of the assets 1 and 3", prices)
				}
				checkCalls(t, src, map[string]int{"EXF1": 1, "EXF2": 2, "EXF3": 1})
			})
		})
	}
}

func TestCallSources_WaitAboveTheLimitFails(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		src := newAnsweringSource(map[string][]answer{
			"EXF1": {{Err: waitError{61 * time.Second}}, {Value: "12000"}},
		})
		began := time.Now()

		prices, _, failures, err := callSources(t.Context(), map[string]Source{"mufg_fund_api": src}, fundAssets("EXF1"), japantime.Today())
		if err != nil {
			t.Fatalf("callSources = %v, want nil", err)
		}

		if len(prices) != 0 {
			t.Errorf("prices = %+v, want none", prices)
		}
		want := "mufg_fund_api EXF1: the source asked to wait 1m1s, longer than the limit of 1m0s"
		if len(failures) != 1 || !strings.Contains(failures[0].Error(), want) {
			t.Errorf("failures = %v, want one that holds %q", failures, want)
		}
		if len(failures) == 1 && failures[0].external() != "mufg_fund_api EXF1: wait too long" {
			t.Errorf("external reason = %q, want the kind wait too long", failures[0].external())
		}
		checkCalls(t, src, map[string]int{"EXF1": 1})
		if got := time.Since(began); got != 0 {
			t.Errorf("time of the run = %s, want no wait", got)
		}
	})
}

func TestCallSources_ContextEndsDuringTheWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		src := newAnsweringSource(map[string][]answer{
			"EXF1": {{Value: "12000"}},
			"EXF2": {{Err: waitError{30 * time.Second}}, {Value: "13000"}},
		})
		// The signal comes 10 seconds into the wait of EXF2.
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()

		prices, _, failures, err := callSources(ctx, map[string]Source{"mufg_fund_api": src}, fundAssets("EXF1", "EXF2"), japantime.Today())
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("callSources = %v, want the error of the context", err)
		}
		if prices != nil || failures != nil {
			t.Errorf("callSources = %+v, %v, want no prices and no failures", prices, failures)
		}
		checkCalls(t, src, map[string]int{"EXF1": 1, "EXF2": 1})
	})
}

func TestCallSources_CallsOnceAndTwiceAfterAWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		funds := newAnsweringSource(map[string][]answer{
			"EXF1": {{Value: "12000"}},
			"EXF2": {{Err: waitError{5 * time.Second}}, {Value: "13000"}},
		})
		listed := newAnsweringSource(map[string][]answer{
			"EXE": {{Err: waitError{time.Second}}, {Value: "321.5"}},
		})
		assets := append(fundAssets("EXF1", "EXF2"), sourced{AssetID: 3, Code: "EXE", Currency: "USD", Source: "yahoo_finance"})

		prices, _, failures, err := callSources(t.Context(), map[string]Source{"mufg_fund_api": funds, "yahoo_finance": listed}, assets, japantime.Today())
		if err != nil {
			t.Fatalf("callSources = %v, want nil", err)
		}

		if len(prices) != 3 || len(failures) != 0 {
			t.Errorf("callSources = %+v, %v, want 3 prices and no failures", prices, failures)
		}
		checkCalls(t, funds, map[string]int{"EXF1": 1, "EXF2": 2})
		checkCalls(t, listed, map[string]int{"EXE": 2})
	})
}

func TestCallSources_WaitOfZeroOrLessWaitsOneSecond(t *testing.T) {
	for _, wait := range []time.Duration{0, -5 * time.Second} {
		t.Run(wait.String(), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				src := newAnsweringSource(map[string][]answer{
					"EXF1": {{Err: waitError{wait}}, {Value: "12000"}},
				})

				prices, _, failures, err := callSources(t.Context(), map[string]Source{"mufg_fund_api": src}, fundAssets("EXF1"), japantime.Today())
				if err != nil {
					t.Fatalf("callSources = %v, want nil", err)
				}

				if len(prices) != 1 || len(failures) != 0 {
					t.Errorf("callSources = %+v, %v, want one price and no failures", prices, failures)
				}
				calls := src.calls["EXF1"]
				if len(calls) != 2 {
					t.Fatalf("calls = %d, want 2", len(calls))
				}
				if got := calls[1].Sub(calls[0]); got != time.Second {
					t.Errorf("time between the calls = %s, want 1s", got)
				}
			})
		})
	}
}
