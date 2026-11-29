// Package health holds the health check endpoints.
package health

import (
	"io"
	"net/http"
)

// Livez answers GET /livez. It succeeds while the process runs.
func Livez(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	io.WriteString(w, "ok\n")
}
