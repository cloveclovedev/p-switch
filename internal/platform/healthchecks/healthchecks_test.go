package healthchecks

import (
	"crypto/rand"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mkuri/p-switch/internal/core/config"
)

// request is a request that the fake Healthchecks.io received.
type request struct {
	method, path, body string
}

// fakeServer is a fake Healthchecks.io that answers each ping with status, and
// sends each request to requests.
func fakeServer(t *testing.T, status int, requests chan<- request) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		requests <- request{r.Method, r.URL.EscapedPath(), string(body)}
		w.WriteHeader(status)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func writeKeyFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "ping_key")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func newClient(t *testing.T, pingURL, key string) *Client {
	t.Helper()
	c, err := New(config.Healthchecks{PingURL: pingURL, PingKeyFile: writeKeyFile(t, key+"\n")})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestClient_SendsPings(t *testing.T) {
	requests := make(chan request, 1)
	srv := fakeServer(t, http.StatusOK, requests)
	key := rand.Text()
	// A trailing slash of the base address does not double the slash. The
	// white space around the key is not part of the key.
	c, err := New(config.Healthchecks{PingURL: srv.URL + "/", PingKeyFile: writeKeyFile(t, " "+key+" \t\r\n")})
	if err != nil {
		t.Fatal(err)
	}

	if err := c.Success(t.Context(), "made-up-check"); err != nil {
		t.Fatalf("Success = %v, want nil", err)
	}
	if got, want := <-requests, (request{"POST", "/" + key + "/made-up-check", ""}); got != want {
		t.Errorf("success ping = %+v, want %+v", got, want)
	}

	if err := c.Fail(t.Context(), "made-up-check", "failed: made-up-job\n"); err != nil {
		t.Fatalf("Fail = %v, want nil", err)
	}
	if got, want := <-requests, (request{"POST", "/" + key + "/made-up-check/fail", "failed: made-up-job\n"}); got != want {
		t.Errorf("failure ping = %+v, want %+v", got, want)
	}
}

func TestClient_FailedPingHidesTheKey(t *testing.T) {
	key := rand.Text()

	t.Run("status 500", func(t *testing.T) {
		srv := fakeServer(t, http.StatusInternalServerError, make(chan request, 1))
		err := newClient(t, srv.URL, key).Success(t.Context(), "made-up-check")
		if err == nil || !strings.Contains(err.Error(), "500") {
			t.Fatalf("Success = %v, want an error with the status", err)
		}
		if strings.Contains(err.Error(), key) {
			t.Errorf("the error holds the ping key: %v", err)
		}
	})

	t.Run("no answer", func(t *testing.T) {
		release := make(chan struct{})
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			<-release
		}))
		t.Cleanup(srv.Close)
		// Cleanups run in reverse order, so the handler returns before Close.
		t.Cleanup(func() { close(release) })
		c := newClient(t, srv.URL, key)
		c.limit = 100 * time.Millisecond
		err := c.Fail(t.Context(), "made-up-check", "made-up body")
		if err == nil {
			t.Fatal("Fail = nil, want an error")
		}
		if strings.Contains(err.Error(), key) {
			t.Errorf("the error holds the ping key: %v", err)
		}
	})

	t.Run("no server", func(t *testing.T) {
		srv := httptest.NewServer(http.NotFoundHandler())
		srv.Close()
		err := newClient(t, srv.URL, key).Success(t.Context(), "made-up-check")
		if err == nil {
			t.Fatal("Success = nil, want an error")
		}
		if strings.Contains(err.Error(), key) {
			t.Errorf("the error holds the ping key: %v", err)
		}
	})
}

func TestNew_RejectsKeyFile(t *testing.T) {
	for _, tt := range []struct {
		name, path string
	}{
		{"missing", filepath.Join(t.TempDir(), "missing")},
		{"empty", writeKeyFile(t, "\n")},
		{"only white space", writeKeyFile(t, " \t\n")},
		{"white space inside", writeKeyFile(t, "made-up key\n")},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := New(config.Healthchecks{PingURL: "https://hc-ping.invalid", PingKeyFile: tt.path})
			if err == nil || !strings.Contains(err.Error(), tt.path) {
				t.Errorf("New = %v, want an error that names %s", err, tt.path)
			}
			if err != nil && strings.Contains(err.Error(), "made-up key") {
				t.Errorf("the error holds the key: %v", err)
			}
		})
	}
}
