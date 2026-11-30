package health

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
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
	rec := getReadyz(t, func(context.Context) error { return errors.New("the cause") })
	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusServiceUnavailable)
	}
	if got, want := rec.Body.String(), "not ready\n"; got != want {
		t.Errorf("body = %q, want %q", got, want)
	}
}

func TestReadyz_StopsPingAtLimit(t *testing.T) {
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
	})
}
