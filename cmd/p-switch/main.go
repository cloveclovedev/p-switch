// Command p-switch runs the processes of p-switch, one for each subcommand.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/mkuri/p-switch/internal/core/config"
	"github.com/mkuri/p-switch/internal/core/health"
	"github.com/mkuri/p-switch/internal/core/httpserver"
)

const usage = `Usage: p-switch <subcommand> [flags]

Subcommands:
  web   serve the dashboard

Flags of web:
  -config <path>   the settings file (default "` + defaultConfig + `")
`

const (
	// defaultConfig is relative to the working directory.
	defaultConfig = "config/p-switch.toml"
	// stopLimit is how long web waits for the open requests when it stops.
	stopLimit = 10 * time.Second
)

// errUsage means that the arguments are wrong. The usage is already printed.
var errUsage = errors.New("wrong arguments")

func main() {
	err := run(context.Background(), os.Args[1:], os.Stderr, listenWeb)
	if err != nil && !errors.Is(err, errUsage) {
		slog.Error("p-switch failed", "error", err)
	}
	os.Exit(exitCode(err))
}

func exitCode(err error) int {
	switch {
	case err == nil:
		return 0
	case errors.Is(err, errUsage):
		return 2
	default:
		return 1
	}
}

func listenWeb(address string) (net.Listener, error) {
	return net.Listen("tcp", address)
}

// run starts the subcommand that args name, and returns when it ends.
func run(ctx context.Context, args []string, stderr io.Writer, listen func(address string) (net.Listener, error)) error {
	if len(args) == 0 || args[0] != "web" {
		fmt.Fprint(stderr, usage)
		return errUsage
	}
	flags := flag.NewFlagSet("web", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() { fmt.Fprint(stderr, usage) }
	configPath := flags.String("config", defaultConfig, "")
	// Parse prints the problem and the usage when it fails.
	if err := flags.Parse(args[1:]); err != nil {
		return errUsage
	}
	if flags.NArg() > 0 {
		flags.Usage()
		return errUsage
	}

	cfg, err := config.Load(*configPath)
	if err != nil {
		return err
	}
	ln, err := listen(cfg.HTTP.Address)
	if err != nil {
		return fmt.Errorf("listen on http.address of %s: %w", *configPath, err)
	}
	return web(ctx, ln, webHandler())
}

// web serves handler until ctx ends or the process gets SIGTERM or SIGINT.
func web(ctx context.Context, ln net.Listener, handler http.Handler) error {
	ctx, stop := signal.NotifyContext(ctx, syscall.SIGTERM, syscall.SIGINT)
	defer stop()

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
