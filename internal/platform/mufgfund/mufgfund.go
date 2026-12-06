// Package mufgfund reads the latest NAV of a fund from the fund API of
// Mitsubishi UFJ Asset Management.
package mufgfund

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

// bodyReadLimit limits the part of an answer that a call reads. An answer for
// one fund is a few kilobytes.
const bodyReadLimit = 1 << 20

// maxRetryAfter caps the wait of Retry-After before the conversion to a
// time.Duration, so that a very large number does not overflow. The job
// refuses any wait above one minute, so a cap of one hour changes no result.
const maxRetryAfter = 60 * 60

// yen is the only currency of the NAVs of the fund API.
const yen = "JPY"

// japan is the time zone of the dates of the fund API.
var japan = time.FixedZone("JST", 9*60*60)

// Client calls the fund API at one base address. It needs no key.
type Client struct {
	// base is the base address without a trailing slash.
	base  string
	limit time.Duration
	http  *http.Client
}

// New returns a client of the fund API at the base address base, such as
// https://developer.am.mufg.jp.
func New(base string) *Client {
	return &Client{
		base:  strings.TrimRight(base, "/"),
		limit: callLimit,
		http:  &http.Client{},
	}
}

// WaitError is a refusal of the fund API that asks the caller to wait before
// the next call: the status 429 or 503 with Retry-After in seconds.
type WaitError struct {
	code   string
	status string
	wait   time.Duration
}

func (e *WaitError) Error() string {
	return fmt.Sprintf("MUFG fund API, fund %s: status %s, retry after %s", e.code, e.status, e.wait)
}

// RetryAfter is the time that the fund API asks the caller to wait.
func (e *WaitError) RetryAfter() time.Duration {
	return e.wait
}

// answer is the body of an answer of the fund API. The fund API answers
// errors with the HTTP status 200, and gives the status in result.status.
type answer struct {
	Result struct {
		Status int `json:"status"`
	} `json:"result"`
	// Datasets is the list of funds. The specification names the key
	// detaets, and the fund API answers with datasets, so the client reads
	// both.
	Datasets []fund `json:"datasets"`
	Detaets  []fund `json:"detaets"`
}

// fund is one item of the list of funds.
type fund struct {
	// Code is the association code of the fund.
	Code string `json:"association_fund_cd"`
	// NAV is a JSON number. The fund API gives null, or a hyphen as a
	// string, for a missing value.
	NAV json.RawMessage `json:"nav"`
	// BaseDate is the date of the NAV as YYYYMMDD.
	BaseDate string `json:"base_date"`
}

// Latest returns the latest NAV of the fund with the association code code
// (協会コード), as the fund API gives it, and its date in Japan time. It
// sends one GET, limited to 10 seconds. A currency other than JPY, an HTTP
// status other than 200, a result.status other than 200, an empty list, a
// fund with another code, a missing nav, and a wrong date are errors. The status 429 or 503 with
// Retry-After in seconds gives a *WaitError. Every error names the source and
// the code.
func (c *Client) Latest(ctx context.Context, code, currency string) (decimal.Decimal, time.Time, error) {
	value, on, err := c.latest(ctx, code, currency)
	if err != nil {
		var wait *WaitError
		if errors.As(err, &wait) {
			return decimal.Decimal{}, time.Time{}, err
		}
		return decimal.Decimal{}, time.Time{}, fmt.Errorf("MUFG fund API, fund %s: %w", code, err)
	}
	return value, on, nil
}

func (c *Client) latest(ctx context.Context, code, currency string) (decimal.Decimal, time.Time, error) {
	if currency != yen {
		return decimal.Decimal{}, time.Time{}, fmt.Errorf("the currency %s is not %s, the only currency of the fund API", currency, yen)
	}
	if code == "" {
		return decimal.Decimal{}, time.Time{}, errors.New("the code is empty")
	}
	ctx, cancel := context.WithTimeout(ctx, c.limit)
	defer cancel()
	address := c.base + "/fund_information_latest/association_fund_cd/" + url.PathEscape(code)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return decimal.Decimal{}, time.Time{}, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return decimal.Decimal{}, time.Time{}, err
	}
	defer resp.Body.Close()
	body := io.LimitReader(resp.Body, bodyReadLimit)
	if resp.StatusCode != http.StatusOK {
		// Reading the rest of the answer lets the client reuse the connection.
		_, _ = io.Copy(io.Discard, body)
		if wait, ok := retryAfter(resp); ok {
			return decimal.Decimal{}, time.Time{}, &WaitError{code: code, status: resp.Status, wait: wait}
		}
		return decimal.Decimal{}, time.Time{}, fmt.Errorf("status %s", resp.Status)
	}
	var a answer
	if err := json.NewDecoder(body).Decode(&a); err != nil {
		return decimal.Decimal{}, time.Time{}, fmt.Errorf("decode the answer: %w", err)
	}
	_, _ = io.Copy(io.Discard, body)
	return a.latest(code)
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

// latest returns the NAV and the date of the first fund of a, which must be
// the fund with the association code code.
func (a answer) latest(code string) (decimal.Decimal, time.Time, error) {
	if a.Result.Status != http.StatusOK {
		return decimal.Decimal{}, time.Time{}, fmt.Errorf("result.status %d", a.Result.Status)
	}
	funds := a.Datasets
	if len(funds) == 0 {
		funds = a.Detaets
	}
	if len(funds) == 0 {
		return decimal.Decimal{}, time.Time{}, errors.New("the list of funds is empty")
	}
	f := funds[0]
	if f.Code != code {
		return decimal.Decimal{}, time.Time{}, fmt.Errorf("the answer is for the fund %q", f.Code)
	}
	value, err := f.nav()
	if err != nil {
		return decimal.Decimal{}, time.Time{}, err
	}
	on, err := time.ParseInLocation("20060102", f.BaseDate, japan)
	if err != nil {
		return decimal.Decimal{}, time.Time{}, fmt.Errorf("base_date %q is not a date as YYYYMMDD", f.BaseDate)
	}
	return value, on, nil
}

// nav returns the NAV of f as a decimal, with no floating point. A missing
// nav, null, and a hyphen are "nav is missing".
func (f fund) nav() (decimal.Decimal, error) {
	raw := strings.TrimSpace(string(f.NAV))
	if raw == "" || raw == "null" || raw == `"-"` {
		return decimal.Decimal{}, errors.New("nav is missing")
	}
	var n json.Number
	if err := json.Unmarshal(f.NAV, &n); err != nil {
		return decimal.Decimal{}, fmt.Errorf("nav %s is not a number", raw)
	}
	value, err := decimal.NewFromString(n.String())
	if err != nil {
		return decimal.Decimal{}, fmt.Errorf("nav %s is not a decimal number", raw)
	}
	return value, nil
}
