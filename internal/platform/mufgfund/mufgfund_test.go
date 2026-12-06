package mufgfund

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

// fakeAPI is a fake fund API that answers every request with status, header,
// and body, and records the path of each request.
type fakeAPI struct {
	mu    sync.Mutex
	paths []string
}

func (f *fakeAPI) requests() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.paths...)
}

func newFakeAPI(t *testing.T, status int, header http.Header, body string) (*fakeAPI, *Client) {
	t.Helper()
	f := &fakeAPI{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.paths = append(f.paths, r.Method+" "+r.URL.EscapedPath())
		f.mu.Unlock()
		for k, v := range header {
			w.Header()[k] = v
		}
		w.Header().Set("Content-Type", "application/json;charset=UTF-8")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	// A trailing slash of the base address does not double the slash.
	return f, New(srv.URL + "/")
}

// fundAnswer is an answer of the fund API for one fund, with made-up values.
// nav is the JSON text of the field nav.
func fundAnswer(listKey, nav, baseDate string) string {
	return `{"result":{"status":200,"retcount":1,"errcd":null,"errmsg":null,"function":"made-up"},` +
		`"errors":null,"` + listKey + `":[{"fund_cd":"999999","isin_cd":"JP0000000000",` +
		`"association_fund_cd":"EXF00001","base_date":"` + baseDate + `","fund_name":"Example fund",` +
		`"nav":` + nav + `,"cmp_prev_day":"12","nav_max_1m":"12345"}]}`
}

func TestLatest_GivesTheNAVAndItsDate(t *testing.T) {
	for _, tt := range []struct {
		name, listKey, nav, want string
	}{
		{"datasets", "datasets", "12345", "12345"},
		{"detaets of the specification", "detaets", "12345", "12345"},
		{"many decimal places", "datasets", "12345.12345678901234567890123", "12345.12345678901234567890123"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, c := newFakeAPI(t, http.StatusOK, nil, fundAnswer(tt.listKey, tt.nav, "20260105"))

			value, on, err := c.Latest(t.Context(), "EXF00001", "JPY")
			if err != nil {
				t.Fatalf("Latest = %v, want nil", err)
			}
			if got := value.String(); got != tt.want {
				t.Errorf("value = %s, want %s", got, tt.want)
			}
			if want := time.Date(2026, 1, 5, 0, 0, 0, 0, japan); !on.Equal(want) || on.Location() != japan {
				t.Errorf("date = %v, want %v", on, want)
			}
		})
	}
}

func TestLatest_SendsOneRequestToThePathWithTheCode(t *testing.T) {
	api, c := newFakeAPI(t, http.StatusOK, nil, fundAnswer("datasets", "12345", "20260105"))

	if _, _, err := c.Latest(t.Context(), "EXF00001", "JPY"); err != nil {
		t.Fatalf("Latest = %v, want nil", err)
	}

	got := api.requests()
	want := []string{"GET /fund_information_latest/association_fund_cd/EXF00001"}
	if len(got) != 1 || got[0] != want[0] {
		t.Errorf("requests = %q, want %q", got, want)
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
		{"result.status 404 with HTTP 200", http.StatusOK,
			`{"result":{"status":404,"retcount":0,"errcd":"MADEUP1","errmsg":"made-up"},"errors":{"count":1},"datasets":null}`,
			"JPY", "result.status 404"},
		{"nav of null", http.StatusOK, fundAnswer("datasets", "null", "20260105"), "JPY", "nav is missing"},
		{"nav of a hyphen", http.StatusOK, fundAnswer("datasets", `"-"`, "20260105"), "JPY", "nav is missing"},
		{"nav of a word", http.StatusOK, fundAnswer("datasets", `"abc"`, "20260105"), "JPY", `nav "abc" is not a number`},
		{"no nav", http.StatusOK, `{"result":{"status":200},"datasets":[{"association_fund_cd":"EXF00001","base_date":"20260105"}]}`, "JPY", "nav is missing"},
		{"another fund", http.StatusOK, strings.Replace(fundAnswer("datasets", "12345", "20260105"), "EXF00001", "EXF00009", 1), "JPY", `the answer is for the fund "EXF00009"`},
		{"empty list", http.StatusOK, `{"result":{"status":200},"datasets":[]}`, "JPY", "the list of funds is empty"},
		{"no result", http.StatusOK, `{"datasets":[]}`, "JPY", "result.status 0"},
		{"wrong date", http.StatusOK, fundAnswer("datasets", "12345", "2026-01-05"), "JPY", `base_date "2026-01-05"`},
		{"HTTP status 500", http.StatusInternalServerError, `{}`, "JPY", "status 500"},
		{"HTTP status 429 without Retry-After", http.StatusTooManyRequests, `{}`, "JPY", "status 429"},
		{"not JSON", http.StatusOK, `<html></html>`, "JPY", "decode the answer"},
		{"currency other than JPY", http.StatusOK, fundAnswer("datasets", "12345", "20260105"), "USD", "the currency USD is not JPY"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, c := newFakeAPI(t, tt.status, nil, tt.body)

			_, _, err := c.Latest(t.Context(), "EXF00001", tt.currency)
			if err == nil {
				t.Fatal("Latest = nil, want an error")
			}
			for _, want := range []string{"MUFG fund API", "EXF00001", tt.want} {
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

func TestLatest_CurrencyOtherThanJPYSendsNoRequest(t *testing.T) {
	api, c := newFakeAPI(t, http.StatusOK, nil, fundAnswer("datasets", "12345", "20260105"))

	if _, _, err := c.Latest(t.Context(), "EXF00001", "USD"); err == nil {
		t.Fatal("Latest = nil, want an error")
	}
	if got := api.requests(); len(got) != 0 {
		t.Errorf("requests = %q, want none", got)
	}
}

func TestLatest_RequestToWait(t *testing.T) {
	for _, status := range []int{http.StatusTooManyRequests, http.StatusServiceUnavailable} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			_, c := newFakeAPI(t, status, http.Header{"Retry-After": {"30"}}, `{}`)

			_, _, err := c.Latest(t.Context(), "EXF00001", "JPY")
			var wait interface{ RetryAfter() time.Duration }
			if !errors.As(err, &wait) {
				t.Fatalf("Latest = %v, want an error with RetryAfter", err)
			}
			if got := wait.RetryAfter(); got != 30*time.Second {
				t.Errorf("RetryAfter = %s, want 30s", got)
			}
			if !strings.Contains(err.Error(), "MUFG fund API") || !strings.Contains(err.Error(), "EXF00001") {
				t.Errorf("error = %q, want it to name the source and the code", err)
			}
		})
	}
}

func TestLatest_VeryLargeRetryAfterStaysLong(t *testing.T) {
	_, c := newFakeAPI(t, http.StatusTooManyRequests, http.Header{"Retry-After": {"10000000000"}}, `{}`)

	_, _, err := c.Latest(t.Context(), "EXF00001", "JPY")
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

	_, _, err := c.Latest(t.Context(), "EXF00001", "JPY")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Latest = %v, want the end of the time limit", err)
	}
}
