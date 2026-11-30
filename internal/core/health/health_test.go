package health

import (
	"bytes"
	"context"
	"errors"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestLivez_ReturnsOK(t *testing.T) {
	rec := httptest.NewRecorder()
	Livez(rec, httptest.NewRequest(http.MethodGet, "/livez", nil))
	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusOK)
	}
}

// captureLog returns a buffer that gets the log until the test ends.
func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	old := log.Writer()
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(old) })
	return &buf
}

func getReadyz(t *testing.T, ping func(context.Context) error) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	Readyz(ping)(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/readyz", nil))
	return rec
}

func TestReadyz_ReturnsOKWhenPingSucceeds(t *testing.T) {
	rec := getReadyz(t, func(context.Context) error { return nil })
	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusOK)
	}
}

func TestReadyz_HidesCauseWhenPingFails(t *testing.T) {
	logged := captureLog(t)
	rec := getReadyz(t, func(context.Context) error { return errors.New("the cause") })
	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusServiceUnavailable)
	}
	if got, want := rec.Body.String(), "not ready\n"; got != want {
		t.Errorf("body = %q, want %q", got, want)
	}
	if !strings.Contains(logged.String(), "the cause") {
		t.Errorf("log = %q, want the cause", logged)
	}
}

func TestReadyz_DoesNotLogWhenRequestEnds(t *testing.T) {
	logged := captureLog(t)
	ctx, endRequest := context.WithCancel(t.Context())
	defer endRequest()
	rec := httptest.NewRecorder()
	Readyz(func(ctx context.Context) error {
		endRequest()
		<-ctx.Done()
		return ctx.Err()
	})(rec, httptest.NewRequestWithContext(ctx, http.MethodGet, "/readyz", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusServiceUnavailable)
	}
	if logged.Len() > 0 {
		t.Errorf("log = %q, want no line", logged)
	}
}

func TestReadyz_StopsPingAtLimit(t *testing.T) {
	logged := captureLog(t)
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		rec := getReadyz(t, func(ctx context.Context) error {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Minute):
				return nil
			}
		})
		if rec.Code != http.StatusServiceUnavailable {
			t.Errorf("status = %d, want %d", rec.Code, http.StatusServiceUnavailable)
		}
		if got, want := time.Since(start), 2*time.Second; got != want {
			t.Errorf("the check took %v, want %v", got, want)
		}
		if !strings.Contains(logged.String(), context.DeadlineExceeded.Error()) {
			t.Errorf("log = %q, want the cause", logged)
		}
	})
}
