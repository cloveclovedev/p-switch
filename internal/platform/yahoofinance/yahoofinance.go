// Package yahoofinance reads the closing price of a listed asset and the
// rate in yen of a currency from the unofficial chart API of Yahoo Finance.
package yahoofinance

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/shopspring/decimal"
)

// callLimit limits one call, so that a server that does not answer keeps the
// job waiting for at most this time.
const callLimit = 10 * time.Second

// bodyReadLimit limits the part of an answer that a call reads. An answer
// with the daily bars of 5 days is a few kilobytes.
const bodyReadLimit = 1 << 20

// maxRetryAfter caps the wait of Retry-After before the conversion to a
// time.Duration, so that a very large number does not overflow. The job
// refuses any wait above one minute, so a cap of one hour changes no result.
const maxRetryAfter = 60 * 60

// userAgent is the User-Agent of every call. The chart API refuses the
// User-Agent of a command line tool with the status 429, and answers the
// User-Agent of a browser.
const userAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"

// suffixes maps a price currency to the suffix of the symbol of its
// exchange: Tokyo for JPY, and none for the US exchanges for USD.
var suffixes = map[string]string{
	"JPY": ".T",
	"USD": "",
}

// Client calls the chart API at one base address. It needs no key.
type Client struct {
	// base is the base address without a trailing slash.
	base  string
	limit time.Duration
	http  *http.Client
	// now gives the time of a call. RateInYen skips the bar of a day that
	// has not ended at that time.
	now func() time.Time
}

// New returns a client of the chart API at the base address base, such as
// https://query1.finance.yahoo.com.
func New(base string) *Client {
	return &Client{
		base:  strings.TrimRight(base, "/"),
		limit: callLimit,
		http:  &http.Client{},
		now:   time.Now,
	}
}

// WaitError is a refusal of the chart API that asks the caller to wait before
// the next call: the status 429 or 503 with Retry-After in seconds.
type WaitError struct {
	symbol string
	status string
	wait   time.Duration
}

func (e *WaitError) Error() string {
	return fmt.Sprintf("Yahoo Finance, symbol %s: status %s, retry after %s", e.symbol, e.status, e.wait)
}

// RetryAfter is the time that the chart API asks the caller to wait.
func (e *WaitError) RetryAfter() time.Duration {
	return e.wait
}

// answer is the body of an answer of the chart API.
type answer struct {
	Chart struct {
		Result []result    `json:"result"`
		Error  *chartError `json:"error"`
	} `json:"chart"`
}

// chartError is the error of an answer, such as an unknown symbol.
type chartError struct {
	Code        string `json:"code"`
	Description string `json:"description"`
}

// result is the chart of one symbol.
type result struct {
	Meta struct {
		Currency             string `json:"currency"`
		ExchangeTimezoneName string `json:"exchangeTimezoneName"`
	} `json:"meta"`
	// Timestamp holds the start of each daily bar, in seconds since the Unix
	// epoch. A JSON null, which leaves nil, is a bar with no start.
	Timestamp  []*int64 `json:"timestamp"`
	Indicators struct {
		Quote []struct {
			// Close holds the close of each daily bar. A JSON null, which
			// leaves the empty json.Number, is a bar with no close.
			Close []json.Number `json:"close"`
		} `json:"quote"`
	} `json:"indicators"`
}

// Latest returns the close of the newest daily bar with a close of the
// listed asset with code in currency, as the chart API gives it, and the day
// of that bar in the time zone of the exchange. The symbol is the code with
// .T for JPY, and the code as it is for USD. It sends one GET, limited to 10
// seconds. Another currency, an HTTP status other than 200, an error in the
// body, no bar with a close, and a currency of the answer other than
// currency are errors. The status 429 or 503 with Retry-After in seconds
// gives a *WaitError. Every error names the source and the symbol.
func (c *Client) Latest(ctx context.Context, code, currency string) (decimal.Decimal, time.Time, error) {
	suffix, ok := suffixes[currency]
	if !ok {
		return decimal.Decimal{}, time.Time{}, fmt.Errorf("Yahoo Finance, code %s: the currency %s has no exchange", code, currency)
	}
	if code == "" {
		return decimal.Decimal{}, time.Time{}, errors.New("Yahoo Finance: the code is empty")
	}
	return c.call(ctx, code+suffix, currency, time.Time{})
}

// RateInYen returns the price in yen of one unit of currency: the close of
// the newest finished daily bar with a close of the symbol <currency>JPY=X,
// as the chart API gives it, and the day of that bar in the time zone of the
// answer. A bar is finished when its day is before the day of the call in
// that time zone. The currency market trades at the time of the job, so the
// bar of the current day holds a live value, not a close. It sends one GET,
// limited to 10 seconds, with the rules and the errors of Latest. The
// currency of the answer must be JPY. An empty currency and JPY are errors.
func (c *Client) RateInYen(ctx context.Context, currency string) (decimal.Decimal, time.Time, error) {
	if currency == "" || currency == "JPY" {
		return decimal.Decimal{}, time.Time{}, fmt.Errorf("Yahoo Finance: no rate in yen of the currency %q", currency)
	}
	return c.call(ctx, currency+"JPY=X", "JPY", c.now())
}

// call returns the close of the newest bar with a close of symbol, which
// must be in currency. A nonzero before skips each bar whose day is not
// before the day of before. Every error other than a *WaitError names the
// source and the symbol.
func (c *Client) call(ctx context.Context, symbol, currency string, before time.Time) (decimal.Decimal, time.Time, error) {
	value, on, err := c.latest(ctx, symbol, currency, before)
	if err != nil {
		var wait *WaitError
		if errors.As(err, &wait) {
			return decimal.Decimal{}, time.Time{}, err
		}
		return decimal.Decimal{}, time.Time{}, fmt.Errorf("Yahoo Finance, symbol %s: %w", symbol, err)
	}
	return value, on, nil
}

func (c *Client) latest(ctx context.Context, symbol, currency string, before time.Time) (decimal.Decimal, time.Time, error) {
	ctx, cancel := context.WithTimeout(ctx, c.limit)
	defer cancel()
	address := c.base + "/v8/finance/chart/" + url.PathEscape(symbol) + "?interval=1d&range=5d"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return decimal.Decimal{}, time.Time{}, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", userAgent)
	resp, err := c.http.Do(req)
	if err != nil {
		return decimal.Decimal{}, time.Time{}, err
	}
	defer resp.Body.Close()
	body := io.LimitReader(resp.Body, bodyReadLimit)
	if resp.StatusCode != http.StatusOK {
		var a answer
		// The chart API gives the reason of a status such as 404 in the
		// body. A body that is not JSON leaves the reason out.
		_ = json.NewDecoder(body).Decode(&a)
		// Reading the rest of the answer lets the client reuse the connection.
		_, _ = io.Copy(io.Discard, body)
		if wait, ok := retryAfter(resp); ok {
			return decimal.Decimal{}, time.Time{}, &WaitError{symbol: symbol, status: resp.Status, wait: wait}
		}
		if e := a.Chart.Error; e != nil {
			return decimal.Decimal{}, time.Time{}, fmt.Errorf("status %s: %s", resp.Status, e)
		}
		return decimal.Decimal{}, time.Time{}, fmt.Errorf("status %s", resp.Status)
	}
	var a answer
	if err := json.NewDecoder(body).Decode(&a); err != nil {
		return decimal.Decimal{}, time.Time{}, fmt.Errorf("decode the answer: %w", err)
	}
	_, _ = io.Copy(io.Discard, body)
	return a.latest(currency, before)
}

func (e *chartError) String() string {
	return fmt.Sprintf("error %q (%s)", e.Code, e.Description)
}

// retryAfter returns the wait of an answer with the status 429 or 503 and
// Retry-After in seconds.
func retryAfter(resp *http.Response) (time.Duration, bool) {
	if resp.StatusCode != http.StatusTooManyRequests && resp.StatusCode != http.StatusServiceUnavailable {
		return 0, false
	}
	seconds, err := strconv.Atoi(strings.TrimSpace(resp.Header.Get("Retry-After")))
	if err != nil || seconds < 0 {
		return 0, false
	}
	return time.Duration(min(seconds, maxRetryAfter)) * time.Second, true
}

// latest returns the close of the newest bar with a close of the first chart
// of a, and the day of that bar in the time zone of the exchange, at
// midnight in that time zone. The chart must be in currency. A nonzero
// before skips each bar whose day in that time zone is not before the day of
// before, so that only a finished bar counts.
func (a answer) latest(currency string, before time.Time) (decimal.Decimal, time.Time, error) {
	if e := a.Chart.Error; e != nil {
		return decimal.Decimal{}, time.Time{}, errors.New(e.String())
	}
	if len(a.Chart.Result) == 0 {
		return decimal.Decimal{}, time.Time{}, errors.New("the answer has no chart")
	}
	r := a.Chart.Result[0]
	if r.Meta.Currency != currency {
		return decimal.Decimal{}, time.Time{}, fmt.Errorf("the answer is in the currency %q, not %s", r.Meta.Currency, currency)
	}
	if r.Meta.ExchangeTimezoneName == "" {
		return decimal.Decimal{}, time.Time{}, errors.New("the answer has no time zone of the exchange")
	}
	zone, err := time.LoadLocation(r.Meta.ExchangeTimezoneName)
	if err != nil {
		return decimal.Decimal{}, time.Time{}, fmt.Errorf("the time zone of the exchange %q: %w", r.Meta.ExchangeTimezoneName, err)
	}
	if len(r.Indicators.Quote) == 0 {
		return decimal.Decimal{}, time.Time{}, errors.New("no bar has a close")
	}
	closes := r.Indicators.Quote[0].Close
	var cut time.Time
	if !before.IsZero() {
		y, m, d := before.In(zone).Date()
		cut = time.Date(y, m, d, 0, 0, 0, 0, zone)
	}
	for i := min(len(closes), len(r.Timestamp)) - 1; i >= 0; i-- {
		// A bar with no start or no close has no usable close, so the bar
		// before it counts.
		start := r.Timestamp[i]
		if start == nil || *start <= 0 || closes[i] == "" {
			continue
		}
		value, err := decimal.NewFromString(closes[i].String())
		if err != nil {
			return decimal.Decimal{}, time.Time{}, fmt.Errorf("close %s is not a decimal number", closes[i])
		}
		// A close of 0 or less is no price, like a JSON null.
		if !value.IsPositive() {
			continue
		}
		y, m, d := time.Unix(*start, 0).In(zone).Date()
		day := time.Date(y, m, d, 0, 0, 0, 0, zone)
		// The bar of a day that has not ended holds a live value.
		if !cut.IsZero() && !day.Before(cut) {
			continue
		}
		return value, day, nil
	}
	if !cut.IsZero() {
		return decimal.Decimal{}, time.Time{}, errors.New("no finished bar has a close")
	}
	return decimal.Decimal{}, time.Time{}, errors.New("no bar has a close")
}
