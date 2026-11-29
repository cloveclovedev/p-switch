// Command p-switch runs the processes of p-switch, one for each subcommand.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/mkuri/p-switch/internal/core/health"
	"github.com/mkuri/p-switch/internal/core/httpserver"
)

const usage = `Usage: p-switch <subcommand>

Subcommands:
  web   serve the dashboard
`

const (
	webAddress = ":8080"
	// stopLimit is how long web waits for the open requests when it stops.
	stopLimit = 10 * time.Second
)

// errUsage means that the arguments are wrong. The usage is already printed.
var errUsage = errors.New("wrong arguments")

func main() {
	err := run(context.Background(), os.Args[1:], os.Stderr, listenWeb)
	switch {
	case errors.Is(err, errUsage):
		os.Exit(2)
	case err != nil:
		slog.Error("p-switch failed", "error", err)
		os.Exit(1)
	}
}

func listenWeb() (net.Listener, error) {
	return net.Listen("tcp", webAddress)
}

// run starts the subcommand that args name, and returns when it ends.
func run(ctx context.Context, args []string, stderr io.Writer, listen func() (net.Listener, error)) error {
	if len(args) != 1 || args[0] != "web" {
		fmt.Fprint(stderr, usage)
		return errUsage
	}
	ln, err := listen()
	if err != nil {
		return err
	}
	return web(ctx, ln, webHandler())
}

// web serves handler until ctx ends or the process gets SIGTERM or SIGINT.
func web(ctx context.Context, ln net.Listener, handler http.Handler) error {
	ctx, stop := signal.NotifyContext(ctx, syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	// A second signal ends the process without waiting for the open requests.
	context.AfterFunc(ctx, stop)

	slog.Info("web started", "address", ln.Addr().String())
	if err := httpserver.Serve(ctx, ln, handler, stopLimit); err != nil {
		return err
	}
	slog.Info("web stopped")
	return nil
}

func webHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /livez", health.Livez)
	return mux
}
