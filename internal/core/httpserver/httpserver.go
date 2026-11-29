// Package httpserver runs an HTTP server that stops cleanly.
package httpserver

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"time"
)

// readHeaderTimeout bounds how long a client may take to send the headers.
const readHeaderTimeout = 5 * time.Second

// Serve answers requests on ln until ctx ends. Then it refuses new connections
// and lets the open requests finish. When limit passes first, it cancels the
// open requests and closes their connections. Both are a clean stop: Serve
// returns nil. Serve closes ln.
func Serve(ctx context.Context, ln net.Listener, handler http.Handler, limit time.Duration) error {
	// The requests outlive ctx, so that they can finish during the stop.
	base := context.WithoutCancel(ctx)
	requests, cancelRequests := context.WithCancel(base)
	defer cancelRequests()

	srv := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: readHeaderTimeout,
		BaseContext:       func(net.Listener) context.Context { return requests },
	}
	served := make(chan error, 1)
	go func() { served <- srv.Serve(ln) }()

	select {
	case err := <-served:
		return fmt.Errorf("serve HTTP: %w", err)
	case <-ctx.Done():
	}

	deadline, cancelDeadline := context.WithTimeout(base, limit)
	defer cancelDeadline()
	err := srv.Shutdown(deadline)
	if errors.Is(err, context.DeadlineExceeded) {
		slog.Warn("cancel the open requests: the stop reached its limit", "limit", limit)
		cancelRequests()
		err = srv.Close()
	}
	<-served
	if err != nil {
		return fmt.Errorf("stop the HTTP server: %w", err)
	}
	return nil
}
