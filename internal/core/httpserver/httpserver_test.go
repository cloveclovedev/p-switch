package httpserver

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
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

// stillRuns is a part of the warning about a handler that does not end.
const stillRuns = "a handler still runs"

// captureLog returns the buffer that gets the log of the test. Read it after
// Serve returned.
func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	logger, output, flags := slog.Default(), log.Writer(), log.Flags()
	t.Cleanup(func() {
		slog.SetDefault(logger)
		// SetDefault redirects the log package too.
		log.SetOutput(output)
		log.SetFlags(flags)
	})
	var buf bytes.Buffer
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	return &buf
}

// openRequest sends a request whose body never arrives, so net/http does not
// notice the closed connection. Only the context of the server cancels it.
func openRequest(t *testing.T, ln net.Listener) net.Conn {
	t.Helper()
	conn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	if _, err := io.WriteString(conn, "POST / HTTP/1.1\r\nHost: test\r\nContent-Length: 1\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	return conn
}

func checkClosed(t *testing.T, conn net.Conn) {
	t.Helper()
	conn.SetReadDeadline(time.Now().Add(timeout))
	if _, err := io.ReadAll(conn); errors.Is(err, os.ErrDeadlineExceeded) {
		t.Error("the connection is still open after Serve returned")
	}
}

func TestServe_CancelsRequestOverTheLimit(t *testing.T) {
	logged := captureLog(t)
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
	go func() { done <- serve(ctx, ln, handler, limit, 100*time.Millisecond) }()

	conn := openRequest(t, ln)
	wait(t, started, "the request did not start")

	stopped := time.Now()
	stop()
	if got := wait(t, cancelled, "the request was not cancelled").Sub(stopped); got < limit {
		t.Errorf("the request was cancelled after %v, before the limit of %v", got, limit)
	}
	if err := wait(t, done, "Serve did not return"); err != nil {
		t.Errorf("Serve = %v, want nil", err)
	}

	checkClosed(t, conn)
	if !strings.Contains(logged.String(), stillRuns) {
		t.Errorf("the log has no warning about the handler: %q", logged)
	}
}

func TestServe_WaitsForCleanupOfCancelledRequest(t *testing.T) {
	logged := captureLog(t)
	ln := listen(t)
	ctx, stop := context.WithCancel(t.Context())
	defer stop()

	started := make(chan struct{})
	var cleaned atomic.Bool
	handler := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
		time.Sleep(100 * time.Millisecond)
		cleaned.Store(true)
	})
	done := make(chan error, 1)
	// Serve covers the wait that the process uses.
	go func() { done <- Serve(ctx, ln, handler, 50*time.Millisecond) }()

	conn := openRequest(t, ln)
	wait(t, started, "the request did not start")
	stop()
	if err := wait(t, done, "Serve did not return"); err != nil {
		t.Errorf("Serve = %v, want nil", err)
	}
	if !cleaned.Load() {
		t.Error("Serve returned before the cleanup of the handler ended")
	}
	checkClosed(t, conn)
	if strings.Contains(logged.String(), stillRuns) {
		t.Errorf("the log warns about a handler that ended: %q", logged)
	}
}

func TestServe_StopsAtOnceWithoutOpenRequest(t *testing.T) {
	ln := listen(t)
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	done := make(chan error, 1)
	go func() { done <- serve(ctx, ln, http.NotFoundHandler(), timeout, timeout) }()

	client := &http.Client{Transport: &http.Transport{}, Timeout: timeout}
	t.Cleanup(client.CloseIdleConnections)
	resp, err := client.Get("http://" + ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(io.Discard, resp.Body); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()

	stopped := time.Now()
	stop()
	if err := wait(t, done, "Serve did not return"); err != nil {
		t.Errorf("Serve = %v, want nil", err)
	}
	if got := time.Since(stopped); got >= time.Second {
		t.Errorf("the stop took %v, want less than 1 second", got)
	}
}

func TestRunningHandlers_RefusesRequestAfterTheWaitBegan(t *testing.T) {
	called := false
	running := &runningHandlers{next: http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		called = true
	})}
	if !running.wait(timeout) {
		t.Fatal("wait = false without a running handler, want true")
	}

	rec := httptest.NewRecorder()
	running.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusServiceUnavailable)
	}
	if called {
		t.Error("the handler ran after the wait began")
	}
}

func TestServe_WaitsForHandlerWhenTheListenerFails(t *testing.T) {
	logged := captureLog(t)
	ln := listen(t)

	started := make(chan struct{})
	cancelled := make(chan error, 1)
	var ended atomic.Bool
	handler := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
		cancelled <- r.Context().Err()
		time.Sleep(100 * time.Millisecond)
		ended.Store(true)
	})
	done := make(chan error, 1)
	// The limit is for a normal stop, so it does not delay this return.
	go func() { done <- Serve(t.Context(), ln, handler, time.Hour) }()

	conn := openRequest(t, ln)
	wait(t, started, "the request did not start")
	ln.Close()
	if err := wait(t, cancelled, "the request was not cancelled"); !errors.Is(err, context.Canceled) {
		t.Errorf("the context of the request ended with %v, want %v", err, context.Canceled)
	}
	if err := wait(t, done, "Serve did not return"); !errors.Is(err, net.ErrClosed) {
		t.Errorf("Serve = %v, want %v", err, net.ErrClosed)
	}
	if !ended.Load() {
		t.Error("Serve returned before the handler ended")
	}
	checkClosed(t, conn)
	if strings.Contains(logged.String(), stillRuns) {
		t.Errorf("the log warns about a handler that ended: %q", logged)
	}
}

func TestServe_StopsWaitingForHandlerWhenTheListenerFails(t *testing.T) {
	logged := captureLog(t)
	ln := listen(t)
	const limit = 100 * time.Millisecond

	started := make(chan struct{})
	// The handler stays open after the cancel, so that only the server can
	// close the connection.
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	handler := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		close(started)
		<-release
	})
	done := make(chan error, 1)
	go func() { done <- serve(t.Context(), ln, handler, time.Hour, limit) }()

	conn := openRequest(t, ln)
	wait(t, started, "the request did not start")
	failed := time.Now()
	ln.Close()
	if err := wait(t, done, "Serve did not return"); !errors.Is(err, net.ErrClosed) {
		t.Errorf("Serve = %v, want %v", err, net.ErrClosed)
	}
	if got := time.Since(failed); got < limit {
		t.Errorf("Serve returned after %v, before the wait of %v", got, limit)
	}
	checkClosed(t, conn)
	cause, warning, found := strings.Cut(logged.String(), stillRuns)
	if !found {
		t.Errorf("the log has no warning about the handler: %q", logged)
	}
	if !strings.Contains(cause, net.ErrClosed.Error()) {
		t.Errorf("the log does not hold the cause before the warning: %q, then %q", cause, warning)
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

// errAccept is the failure of failingListener.
var errAccept = errors.New("accept failed")

// stopError is a failure of Accept that ends only when Shutdown closed the
// listener. net/http asks Temporary after it checked for a stop, so the failure
// always reaches Serve.
type stopError struct{ l *failingListener }

func (e stopError) Error() string { return errAccept.Error() }
func (e stopError) Unwrap() error { return errAccept }
func (e stopError) Timeout() bool { return false }

func (e stopError) Temporary() bool {
	close(e.l.checked)
	<-e.l.closed
	return false
}

// failingListener fails on the first Accept. The failure reaches srv.Serve only
// after the stop began.
type failingListener struct {
	net.Listener
	// checked closes after net/http checked for a stop.
	checked   chan struct{}
	closed    chan struct{}
	closeOnce sync.Once
}

func (l *failingListener) Accept() (net.Conn, error) {
	return nil, stopError{l: l}
}

func (l *failingListener) Close() error {
	l.closeOnce.Do(func() { close(l.closed) })
	return l.Listener.Close()
}

func TestServe_ReportsFailureAtTheMomentOfTheStop(t *testing.T) {
	logged := captureLog(t)
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	ln := &failingListener{Listener: listen(t), checked: make(chan struct{}), closed: make(chan struct{})}
	done := make(chan error, 1)
	go func() { done <- serve(ctx, ln, http.NotFoundHandler(), timeout, timeout) }()

	wait(t, ln.checked, "the server did not fail")
	stop()
	if err := wait(t, done, "Serve did not return"); !errors.Is(err, errAccept) {
		t.Errorf("Serve = %v, want %v", err, errAccept)
	}
	if !strings.Contains(logged.String(), "the server failed during the stop") {
		t.Errorf("the log does not hold the failure of the server during the stop: %q", logged)
	}
}
