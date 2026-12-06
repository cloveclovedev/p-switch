package yahoofinance

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// request is one request that the fake chart API received.
type request struct {
	target    string
	userAgent string
}

// fakeAPI is a fake chart API that answers every request with status,
// header, and body, and records each request.
type fakeAPI struct {
	mu   sync.Mutex
	reqs []request
}

func (f *fakeAPI) requests() []request {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]request(nil), f.reqs...)
}

func newFakeAPI(t *testing.T, status int, header http.Header, body string) (*fakeAPI, *Client) {
	t.Helper()
	f := &fakeAPI{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.reqs = append(f.reqs, request{r.Method + " " + r.URL.RequestURI(), r.UserAgent()})
		f.mu.Unlock()
		for k, v := range header {
			w.Header()[k] = v
		}
		w.Header().Set("Content-Type", "application/json;charset=utf-8")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	// A trailing slash of the base address does not double the slash.
	return f, New(srv.URL + "/")
}

// chartAnswer is an answer of the chart API with made-up values. timestamps
// and closes are the JSON texts of the lists.
func chartAnswer(currency, zone, timestamps, closes string) string {
	return `{"chart":{"result":[{"meta":{"currency":"` + currency + `","symbol":"MADEUP",` +
		`"exchangeTimezoneName":"` + zone + `","gmtoffset":32400,"regularMarketPrice":1234.5},` +
		`"timestamp":` + timestamps + `,"indicators":{"quote":[{"open":[1,2,3],"close":` + closes +
		`,"volume":[10,20,30]}],"adjclose":[{"adjclose":[1,2,3]}]}}],"error":null}}`
}

// Made-up daily bars of the Tokyo exchange: 2026-01-05, 2026-01-06, and
// 2026-01-07 at 09:00 in Tokyo, which is 00:00 UTC.
const tokyoBars = `[1767571200,1767657600,1767744000]`

func tokyo(t *testing.T) *time.Location {
	t.Helper()
	zone, err := time.LoadLocation("Asia/Tokyo")
	if err != nil {
		t.Fatal(err)
	}
	return zone
}

func TestLatest_GivesTheCloseAndTheDayOfTheNewestBar(t *testing.T) {
	newYork, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name, currency, zone, timestamps, closes, want string
		day                                            time.Time
	}{
		{"Tokyo", "JPY", "Asia/Tokyo", tokyoBars, `[1001.5,1002.5,1003.5]`, "1003.5",
			time.Date(2026, 1, 7, 0, 0, 0, 0, tokyo(t))},
		// 2026-01-06 at 23:30 UTC is 2026-01-07 at 08:30 in Tokyo.
		{"near midnight UTC, Tokyo", "JPY", "Asia/Tokyo", `[1767655800,1767742200]`, `[1001,1002]`, "1002",
			time.Date(2026, 1, 7, 0, 0, 0, 0, tokyo(t))},
		// 2026-01-07 at 00:30 UTC is 2026-01-06 at 19:30 in New York.
		{"near midnight UTC, New York", "USD", "America/New_York", `[1767659400,1767745800]`, `[101,102]`, "102",
			time.Date(2026, 1, 6, 0, 0, 0, 0, newYork)},
		{"many decimal places", "JPY", "Asia/Tokyo", tokyoBars, `[1,2,1003.8999938964843750123456789]`,
			"1003.8999938964843750123456789", time.Date(2026, 1, 7, 0, 0, 0, 0, tokyo(t))},
		{"null close of the newest bar", "JPY", "Asia/Tokyo", tokyoBars, `[1001.5,1002.5,null]`, "1002.5",
			time.Date(2026, 1, 6, 0, 0, 0, 0, tokyo(t))},
		{"null timestamp of the newest bar", "JPY", "Asia/Tokyo", `[1767571200,1767657600,null]`,
			`[1001.5,1002.5,1003.5]`, "1002.5", time.Date(2026, 1, 6, 0, 0, 0, 0, tokyo(t))},
		{"zero timestamp of the newest bar", "JPY", "Asia/Tokyo", `[1767571200,1767657600,0]`,
			`[1001.5,1002.5,1003.5]`, "1002.5", time.Date(2026, 1, 6, 0, 0, 0, 0, tokyo(t))},
		{"zero close of the newest bar", "JPY", "Asia/Tokyo", tokyoBars, `[1001.5,1002.5,0]`, "1002.5",
			time.Date(2026, 1, 6, 0, 0, 0, 0, tokyo(t))},
		{"negative close of the newest bar", "JPY", "Asia/Tokyo", tokyoBars, `[1001.5,1002.5,-1]`, "1002.5",
			time.Date(2026, 1, 6, 0, 0, 0, 0, tokyo(t))},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, c := newFakeAPI(t, http.StatusOK, nil, chartAnswer(tt.currency, tt.zone, tt.timestamps, tt.closes))

			value, on, err := c.Latest(t.Context(), "9999", tt.currency)
			if err != nil {
				t.Fatalf("Latest = %v, want nil", err)
			}
			if got := value.String(); got != tt.want {
				t.Errorf("value = %s, want %s", got, tt.want)
			}
			if !on.Equal(tt.day) || on.Location().String() != tt.zone {
				t.Errorf("date = %v, want %v", on, tt.day)
			}
		})
	}
}

func TestLatest_SendsOneRequestForTheSymbol(t *testing.T) {
	for _, tt := range []struct {
		currency, zone, want string
	}{
		{"JPY", "Asia/Tokyo", "GET /v8/finance/chart/9999.T?interval=1d&range=5d"},
		{"USD", "America/New_York", "GET /v8/finance/chart/EXMP?interval=1d&range=5d"},
	} {
		t.Run(tt.currency, func(t *testing.T) {
			api, c := newFakeAPI(t, http.StatusOK, nil, chartAnswer(tt.currency, tt.zone, tokyoBars, `[1,2,3]`))
			code := map[string]string{"JPY": "9999", "USD": "EXMP"}[tt.currency]

			if _, _, err := c.Latest(t.Context(), code, tt.currency); err != nil {
				t.Fatalf("Latest = %v, want nil", err)
			}

			got := api.requests()
			if len(got) != 1 || got[0].target != tt.want {
				t.Fatalf("requests = %q, want one %q", got, tt.want)
			}
			if got[0].userAgent != userAgent || !strings.HasPrefix(got[0].userAgent, "Mozilla/5.0 ") {
				t.Errorf("User-Agent = %q, want %q", got[0].userAgent, userAgent)
			}
		})
	}
}

func TestLatest_Failures(t *testing.T) {
	for _, tt := range []struct {
		name     string
		status   int
		body     string
		currency string
		want     string
	}{
		{"error in the body", http.StatusOK,
			`{"chart":{"result":null,"error":{"code":"Not Found","description":"made-up"}}}`,
			"JPY", `error "Not Found" (made-up)`},
		{"HTTP status 404 with an error in the body", http.StatusNotFound,
			`{"chart":{"result":null,"error":{"code":"Not Found","description":"made-up"}}}`,
			"JPY", `status 404 Not Found: error "Not Found" (made-up)`},
		{"different currency", http.StatusOK, chartAnswer("USD", "Asia/Tokyo", tokyoBars, `[1,2,3]`),
			"JPY", `the answer is in the currency "USD", not JPY`},
		{"no close", http.StatusOK, chartAnswer("JPY", "Asia/Tokyo", tokyoBars, `[null,null,null]`),
			"JPY", "no bar has a close"},
		{"no usable bar", http.StatusOK, chartAnswer("JPY", "Asia/Tokyo", `[null,1767657600,1767744000]`, `[1001,0,null]`),
			"JPY", "no bar has a close"},
		{"no bar", http.StatusOK, chartAnswer("JPY", "Asia/Tokyo", `[]`, `[]`), "JPY", "no bar has a close"},
		{"no quote", http.StatusOK,
			`{"chart":{"result":[{"meta":{"currency":"JPY","exchangeTimezoneName":"Asia/Tokyo"},"timestamp":[1767571200],"indicators":{"quote":[]}}],"error":null}}`,
			"JPY", "no bar has a close"},
		{"no chart", http.StatusOK, `{"chart":{"result":[],"error":null}}`, "JPY", "the answer has no chart"},
		{"no time zone", http.StatusOK, chartAnswer("JPY", "", tokyoBars, `[1,2,3]`),
			"JPY", "no time zone of the exchange"},
		{"unknown time zone", http.StatusOK, chartAnswer("JPY", "Made/Up", tokyoBars, `[1,2,3]`),
			"JPY", `the time zone of the exchange "Made/Up"`},
		{"close of a word", http.StatusOK, chartAnswer("JPY", "Asia/Tokyo", tokyoBars, `[1,2,"abc"]`),
			"JPY", "decode the answer"},
		{"HTTP status 500", http.StatusInternalServerError, `<html></html>`, "JPY", "status 500"},
		{"HTTP status 429 without Retry-After", http.StatusTooManyRequests, `Too Many Requests`, "JPY", "status 429"},
		{"not JSON", http.StatusOK, `<html></html>`, "JPY", "decode the answer"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, c := newFakeAPI(t, tt.status, nil, tt.body)

			_, _, err := c.Latest(t.Context(), "9999", tt.currency)
			if err == nil {
				t.Fatal("Latest = nil, want an error")
			}
			for _, want := range []string{"Yahoo Finance", "9999.T", tt.want} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error = %q, want it to hold %q", err, want)
				}
			}
			var wait *WaitError
			if errors.As(err, &wait) {
				t.Errorf("error = %v, want no request to wait", err)
			}
		})
	}
}

func TestLatest_CurrencyWithNoExchangeSendsNoRequest(t *testing.T) {
	api, c := newFakeAPI(t, http.StatusOK, nil, chartAnswer("EUR", "Europe/Berlin", tokyoBars, `[1,2,3]`))

	_, _, err := c.Latest(t.Context(), "9999", "EUR")
	if err == nil || !strings.Contains(err.Error(), "Yahoo Finance") || !strings.Contains(err.Error(), "9999") {
		t.Errorf("Latest = %v, want an error that names the source and the code", err)
	}
	if got := api.requests(); len(got) != 0 {
		t.Errorf("requests = %q, want none", got)
	}
}

func TestLatest_RequestToWait(t *testing.T) {
	for _, status := range []int{http.StatusTooManyRequests, http.StatusServiceUnavailable} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			_, c := newFakeAPI(t, status, http.Header{"Retry-After": {"30"}}, `Too Many Requests`)

			_, _, err := c.Latest(t.Context(), "9999", "JPY")
			var wait interface{ RetryAfter() time.Duration }
			if !errors.As(err, &wait) {
				t.Fatalf("Latest = %v, want an error with RetryAfter", err)
			}
			if got := wait.RetryAfter(); got != 30*time.Second {
				t.Errorf("RetryAfter = %s, want 30s", got)
			}
			if !strings.Contains(err.Error(), "Yahoo Finance") || !strings.Contains(err.Error(), "9999.T") {
				t.Errorf("error = %q, want it to name the source and the symbol", err)
			}
		})
	}
}

func TestLatest_VeryLargeRetryAfterStaysLong(t *testing.T) {
	_, c := newFakeAPI(t, http.StatusTooManyRequests, http.Header{"Retry-After": {"10000000000"}}, `{}`)

	_, _, err := c.Latest(t.Context(), "9999", "JPY")
	var wait interface{ RetryAfter() time.Duration }
	if !errors.As(err, &wait) {
		t.Fatalf("Latest = %v, want an error with RetryAfter", err)
	}
	if got := wait.RetryAfter(); got != time.Hour {
		t.Errorf("RetryAfter = %s, want the cap of 1h0m0s", got)
	}
}

func TestLatest_TimeLimit(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(func() { close(release) })
	c := New(srv.URL)
	c.limit = 50 * time.Millisecond

	_, _, err := c.Latest(t.Context(), "9999", "JPY")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Latest = %v, want the end of the time limit", err)
	}
}

// Made-up daily bars of the currency market: 2026-01-05 and 2026-01-06 at
// 00:00 in London, which is 00:00 UTC.
const londonBars = `[1767571200,1767657600]`

func TestRateInYen_AsksForTheSymbolAndKeepsEveryDigit(t *testing.T) {
	api, c := newFakeAPI(t, http.StatusOK, nil, chartAnswer("JPY", "Europe/London", londonBars, `[150.5,150.123456789012345678901]`))

	value, on, err := c.RateInYen(t.Context(), "USD")
	if err != nil {
		t.Fatalf("RateInYen = %v, want nil", err)
	}

	got := api.requests()
	if want := "GET /v8/finance/chart/USDJPY=X?interval=1d&range=5d"; len(got) != 1 || got[0].target != want {
		t.Fatalf("requests = %q, want one %q", got, want)
	}
	if value.String() != "150.123456789012345678901" {
		t.Errorf("value = %s, want 150.123456789012345678901", value)
	}
	if y, m, d := on.Date(); y != 2026 || m != time.January || d != 6 || on.Location().String() != "Europe/London" {
		t.Errorf("day = %s, want 2026-01-06 in Europe/London", on)
	}
}

func TestRateInYen_SkipsTheBarOfADayThatHasNotEnded(t *testing.T) {
	for _, tt := range []struct {
		name string
		now  time.Time
		want string
		day  int
	}{
		// 2026-01-06 at 21:15 UTC is 06:15 on 2026-01-07 in Tokyo, the time
		// of the job, and still 2026-01-06 in London.
		{"during the day of the newest bar", time.Date(2026, 1, 6, 21, 15, 0, 0, time.UTC), "150.5", 5},
		{"after the day of the newest bar", time.Date(2026, 1, 7, 0, 0, 0, 0, time.UTC), "151.25", 6},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, c := newFakeAPI(t, http.StatusOK, nil, chartAnswer("JPY", "Europe/London", londonBars, `[150.5,151.25]`))
			c.now = func() time.Time { return tt.now }

			value, on, err := c.RateInYen(t.Context(), "USD")
			if err != nil {
				t.Fatalf("RateInYen = %v, want nil", err)
			}

			if value.String() != tt.want {
				t.Errorf("value = %s, want %s", value, tt.want)
			}
			if y, m, d := on.Date(); y != 2026 || m != time.January || d != tt.day {
				t.Errorf("day = %s, want 2026-01-%02d", on, tt.day)
			}
		})
	}
}

func TestRateInYen_OnlyAnUnfinishedBarFails(t *testing.T) {
	_, c := newFakeAPI(t, http.StatusOK, nil, chartAnswer("JPY", "Europe/London", `[1767657600]`, `[151.25]`))
	c.now = func() time.Time { return time.Date(2026, 1, 6, 21, 15, 0, 0, time.UTC) }

	_, _, err := c.RateInYen(t.Context(), "USD")
	if err == nil || !strings.Contains(err.Error(), "no finished bar has a close") {
		t.Errorf("RateInYen = %v, want an error for no finished bar", err)
	}
}

func TestLatest_KeepsTheBarOfToday(t *testing.T) {
	_, c := newFakeAPI(t, http.StatusOK, nil, chartAnswer("JPY", "Asia/Tokyo", tokyoBars, `[1001.5,1002.5,1003.5]`))
	// 2026-01-07 at 06:00 UTC is 15:00 in Tokyo, during the day of the
	// newest bar. A listed asset takes the newest bar as before.
	c.now = func() time.Time { return time.Date(2026, 1, 7, 6, 0, 0, 0, time.UTC) }

	value, _, err := c.Latest(t.Context(), "9999", "JPY")
	if err != nil || value.String() != "1003.5" {
		t.Errorf("Latest = %s, %v, want 1003.5", value, err)
	}
}

func TestRateInYen_Failures(t *testing.T) {
	for _, tt := range []struct {
		name, body, want string
	}{
		{"answer in another currency", chartAnswer("USD", "Europe/London", londonBars, `[1,2]`), `the currency "USD", not JPY`},
		{"no bar with a close", chartAnswer("JPY", "Europe/London", londonBars, `[null,null]`), "no finished bar has a close"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, c := newFakeAPI(t, http.StatusOK, nil, tt.body)

			_, _, err := c.RateInYen(t.Context(), "USD")
			if err == nil || !strings.Contains(err.Error(), tt.want) ||
				!strings.Contains(err.Error(), "Yahoo Finance, symbol USDJPY=X") {
				t.Errorf("RateInYen = %v, want an error with the source, the symbol, and %q", err, tt.want)
			}
		})
	}
}

func TestRateInYen_YenSendsNoRequest(t *testing.T) {
	for _, currency := range []string{"JPY", ""} {
		api, c := newFakeAPI(t, http.StatusOK, nil, chartAnswer("JPY", "Europe/London", londonBars, `[1,2]`))

		if _, _, err := c.RateInYen(t.Context(), currency); err == nil {
			t.Errorf("RateInYen(%q) = nil, want an error", currency)
		}
		if got := api.requests(); len(got) != 0 {
			t.Errorf("requests = %q, want none", got)
		}
	}
}

func TestRateInYen_RequestToWait(t *testing.T) {
	_, c := newFakeAPI(t, http.StatusTooManyRequests, http.Header{"Retry-After": {"30"}}, `Too Many Requests`)

	_, _, err := c.RateInYen(t.Context(), "USD")
	var wait interface{ RetryAfter() time.Duration }
	if !errors.As(err, &wait) || wait.RetryAfter() != 30*time.Second {
		t.Fatalf("RateInYen = %v, want an error with RetryAfter of 30s", err)
	}
	if !strings.Contains(err.Error(), "USDJPY=X") {
		t.Errorf("error = %q, want it to name the symbol", err)
	}
}
