// Package health holds the health check endpoints.
package health

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"time"
)

// readyLimit limits the ping of one readiness check.
const readyLimit = 2 * time.Second

// Livez answers GET /livez. It succeeds while the process runs.
func Livez(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	io.WriteString(w, "ok\n")
}

// Readyz returns the handler of GET /readyz. It succeeds only when ping
// succeeds within readyLimit. The log holds the cause of a failure, and the
// response does not. A request that ended early says nothing about the
// database, so its failure is not logged.
func Readyz(ping func(context.Context) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), readyLimit)
		defer cancel()
		if err := ping(ctx); err != nil {
			if r.Context().Err() == nil {
				slog.Warn("not ready: the ping of the database failed", "error", err)
			}
			http.Error(w, "not ready", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		io.WriteString(w, "ok\n")
	}
}
