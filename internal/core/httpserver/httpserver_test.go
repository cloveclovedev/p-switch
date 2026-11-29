package httpserver

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"testing"
	"time"
)

// timeout only bounds a test that would otherwise hang.
const timeout = 10 * time.Second

func listen(t *testing.T) net.Listener {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	return ln
}

func wait[T any](t *testing.T, ch <-chan T, what string) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(timeout):
		t.Fatalf("timed out: %s", what)
		panic("unreachable")
	}
}

func TestServe_CancelsRequestOverTheLimit(t *testing.T) {
	ln := listen(t)
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	const limit = 100 * time.Millisecond

	started := make(chan struct{})
	cancelled := make(chan time.Time, 1)
	// The handler stays open after the cancel, so that only the server can
	// close the connection.
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	handler := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
		cancelled <- time.Now()
		<-release
	})
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, ln, handler, limit) }()

	conn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	// The body never arrives, so net/http does not notice the closed
	// connection. Only the context of the server cancels this request.
	if _, err := io.WriteString(conn, "POST / HTTP/1.1\r\nHost: test\r\nContent-Length: 1\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	wait(t, started, "the request did not start")

	stopped := time.Now()
	stop()
	if got := wait(t, cancelled, "the request was not cancelled").Sub(stopped); got < limit {
		t.Errorf("the request was cancelled after %v, before the limit of %v", got, limit)
	}
	if err := wait(t, done, "Serve did not return"); err != nil {
		t.Errorf("Serve = %v, want nil", err)
	}

	conn.SetReadDeadline(time.Now().Add(timeout))
	if _, err := io.ReadAll(conn); errors.Is(err, os.ErrDeadlineExceeded) {
		t.Error("the connection is still open after Serve returned")
	}
}

func TestServe_ReportsFailedListener(t *testing.T) {
	ln := listen(t)
	ln.Close()
	done := make(chan error, 1)
	go func() { done <- Serve(t.Context(), ln, http.NotFoundHandler(), time.Second) }()
	if err := wait(t, done, "Serve did not return"); err == nil {
		t.Error("Serve = nil, want an error")
	}
}
