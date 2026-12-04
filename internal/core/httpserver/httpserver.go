// Package httpserver runs an HTTP server that stops cleanly.
package httpserver

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"time"
)

// readHeaderTimeout bounds how long a client may take to send the headers.
const readHeaderTimeout = 5 * time.Second

// handlerWait bounds how long Serve waits for the handlers of the requests
// that it cancelled.
const handlerWait = 2 * time.Second

// Serve answers requests on ln until ctx ends. Then it refuses new connections
// and lets the open requests finish. When limit passes first, it cancels the
// open requests, closes their connections, and waits at most 2 seconds for
// their handlers to end. It logs a warning when a handler still runs after that
// wait. All of these are a clean stop: Serve returns nil. When the server fails
// before ctx ends, Serve cancels the open requests at once, waits for their
// handlers in the same way, and returns the error. When the server fails at
// the moment that ctx ends, Serve stops in the normal way, then logs the error
// of the server and returns it. It only logs an error of the stop in that case.
// Serve closes ln.
func Serve(ctx context.Context, ln net.Listener, handler http.Handler, limit time.Duration) error {
	return serve(ctx, ln, handler, limit, handlerWait)
}

func serve(ctx context.Context, ln net.Listener, handler http.Handler, limit, handlerWait time.Duration) error {
	// The requests outlive ctx, so that they can finish during the stop.
	base := context.WithoutCancel(ctx)
	requests, cancelRequests := context.WithCancel(base)
	defer cancelRequests()

	running := &runningHandlers{next: handler}
	srv := &http.Server{
		Handler:           running,
		ReadHeaderTimeout: readHeaderTimeout,
		BaseContext:       func(net.Listener) context.Context { return requests },
	}
	// abort cancels the open requests and waits for their handlers.
	abort := func() error {
		cancelRequests()
		// The close also ends a handler that is blocked on its connection.
		err := srv.Close()
		if !running.wait(handlerWait) {
			slog.Warn("stop while a handler still runs: the wait for the handlers reached its limit", "limit", handlerWait)
		}
		return err
	}
	served := make(chan error, 1)
	go func() { served <- srv.Serve(ln) }()

	select {
	case err := <-served:
		slog.Warn("cancel the open requests: the server failed", "error", err)
		// The error of the server is the cause, so it is the one to return.
		_ = abort()
		return fmt.Errorf("serve HTTP: %w", err)
	case <-ctx.Done():
	}

	deadline, cancelDeadline := context.WithTimeout(base, limit)
	defer cancelDeadline()
	err := srv.Shutdown(deadline)
	if errors.Is(err, context.DeadlineExceeded) {
		slog.Warn("cancel the open requests: the stop reached its limit", "limit", limit)
		err = abort()
	}
	if serveErr := <-served; !errors.Is(serveErr, http.ErrServerClosed) {
		// The server failed at the moment of the stop. The error of the server
		// is the cause, so it is the one to return.
		slog.Warn("the server failed during the stop", "error", serveErr)
		if err != nil {
			slog.Warn("the stop failed too", "error", err)
		}
		return fmt.Errorf("serve HTTP: %w", serveErr)
	}
	if err != nil {
		return fmt.Errorf("stop the HTTP server: %w", err)
	}
	return nil
}

// runningHandlers passes the requests to next and counts the running handlers.
type runningHandlers struct {
	next http.Handler

	mu      sync.Mutex
	stopped bool
	wg      sync.WaitGroup
}

func (h *runningHandlers) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !h.start() {
		http.Error(w, "the server stops", http.StatusServiceUnavailable)
		return
	}
	defer h.wg.Done()
	h.next.ServeHTTP(w, r)
}

// start counts one handler. It reports false after wait began, so that no
// handler starts unnoticed.
func (h *runningHandlers) start() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.stopped {
		return false
	}
	h.wg.Add(1)
	return true
}

// wait refuses new requests, and reports whether the running handlers ended
// within limit.
func (h *runningHandlers) wait(limit time.Duration) bool {
	h.mu.Lock()
	h.stopped = true
	h.mu.Unlock()

	ended := make(chan struct{})
	go func() {
		h.wg.Wait()
		close(ended)
	}()
	select {
	case <-ended:
		return true
	case <-time.After(limit):
		return false
	}
}
