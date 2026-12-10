package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// timeout only bounds a test that would otherwise hang.
const timeout = 8 * time.Second

// databaseConfig holds valid database and worker settings for the tests that
// connect to no database.
const databaseConfig = `
[database]
host = "127.0.0.1"
port = 5432
name = "p_switch"
user = "p_switch"
ssl_mode = "disable"
password_file = "postgres_password"

[worker]
time_zone = "UTC"
`

func listenLoopback(t *testing.T) net.Listener {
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

func TestRun_WrongArgumentsPrintUsage(t *testing.T) {
	for _, args := range [][]string{nil, {"unknown"}, {"web", "extra"}, {"web", "-unknown"}, {"web", "-config"}, {"worker", "extra"}, {"worker", "-unknown"}} {
		var stderr bytes.Buffer
		err := run(t.Context(), args, io.Discard, &stderr, func(string) (net.Listener, error) {
			return nil, errors.New("listen must not be called")
		})
		if !errors.Is(err, errUsage) {
			t.Errorf("run(%q) = %v, want errUsage", args, err)
		}
		if !strings.Contains(stderr.String(), "Usage: p-switch") {
			t.Errorf("run(%q) printed %q, want the usage", args, stderr.String())
		}
	}
}

func TestExitCode(t *testing.T) {
	for _, tt := range []struct {
		err  error
		want int
	}{{nil, 0}, {errUsage, 2}, {errors.New("failed"), 1}} {
		if got := exitCode(tt.err); got != tt.want {
			t.Errorf("exitCode(%v) = %d, want %d", tt.err, got, tt.want)
		}
	}
}

func TestRun_WebAnswersLivezUntilContextEnds(t *testing.T) {
	ln := listenLoopback(t)
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	path := writeDatabaseConfig(t, unreachableDatabase(t))
	done := make(chan error, 1)
	go func() {
		done <- run(ctx, []string{"web", "-config", path}, io.Discard, io.Discard, func(string) (net.Listener, error) { return ln, nil })
	}()

	client := &http.Client{Timeout: timeout}
	resp, err := client.Get("http://" + ln.Addr().String() + "/livez")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("status = %d, want %d", resp.StatusCode, http.StatusOK)
	}

	stop()
	if err := wait(t, done, "web did not return"); err != nil {
		t.Errorf("run = %v, want nil", err)
	}
}

func writeConfig(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "test.toml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestRun_WebListensOnAddressOfConfig(t *testing.T) {
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	path := writeConfig(t, "[http]\naddress = \"127.0.0.1:9000\"\n"+databaseConfig)
	for _, tt := range []struct {
		name string
		args []string
		file string
		want string
	}{
		{"flag", []string{"web", "-config", path}, path, "127.0.0.1:9000"},
		{"default file", []string{"web"}, defaultConfig, ":8080"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Chdir(root)
			errListen := errors.New("stop here")
			var got string
			err := run(t.Context(), tt.args, io.Discard, io.Discard, func(address string) (net.Listener, error) {
				got = address
				return nil, errListen
			})
			if !errors.Is(err, errListen) {
				t.Errorf("run = %v, want %v", err, errListen)
			}
			if err == nil || !strings.Contains(err.Error(), "http.address of "+tt.file) {
				t.Errorf("run = %v, want an error that names http.address of %s", err, tt.file)
			}
			if got != tt.want {
				t.Errorf("address = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestListenWeb_UsesAddress(t *testing.T) {
	taken := listenLoopback(t)
	ln, err := listenWeb("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	if host, _, _ := net.SplitHostPort(ln.Addr().String()); host != "127.0.0.1" {
		t.Errorf("host = %q, want 127.0.0.1", host)
	}
	if ln, err := listenWeb(taken.Addr().String()); err == nil {
		ln.Close()
		t.Error("listenWeb on a taken address = nil error, want an error")
	}
}

func TestRun_WrongConfigStopsTheStart(t *testing.T) {
	const valid = "[http]\naddress = \":8080\"\n"
	for _, tt := range []struct {
		name, path string
	}{
		{"missing file", filepath.Join(t.TempDir(), "missing.toml")},
		{"invalid TOML", writeConfig(t, "[http")},
		{"unknown key", writeConfig(t, valid+"port = 1\n"+databaseConfig)},
		{"empty value", writeConfig(t, "[http]\naddress = \"\"\n"+databaseConfig)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			err := run(t.Context(), []string{"web", "-config", tt.path}, io.Discard, io.Discard, func(string) (net.Listener, error) {
				return nil, errors.New("listen must not be called")
			})
			if err == nil || !strings.Contains(err.Error(), tt.path) {
				t.Errorf("run = %v, want an error that names %s", err, tt.path)
			}
		})
	}
}

func TestWeb_FinishesOpenRequestOnSignal(t *testing.T) {
	for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGINT} {
		t.Run(sig.String(), func(t *testing.T) {
			ln := listenLoopback(t)
			addr := ln.Addr().String()
			started := make(chan struct{})
			release := make(chan struct{})
			releaseOnce := sync.OnceFunc(func() { close(release) })
			t.Cleanup(releaseOnce)
			handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				close(started)
				<-release
				io.WriteString(w, "finished")
			})
			done := make(chan error, 1)
			go func() { done <- web(t.Context(), ln, handler) }()

			type result struct {
				body string
				err  error
			}
			got := make(chan result, 1)
			go func() {
				resp, err := (&http.Client{Timeout: timeout}).Get("http://" + addr)
				if err != nil {
					got <- result{err: err}
					return
				}
				defer resp.Body.Close()
				body, err := io.ReadAll(resp.Body)
				got <- result{string(body), err}
			}()
			// The server answers only after web set up its signals, so the
			// signal cannot end the test process.
			wait(t, started, "the request did not start")
			if err := syscall.Kill(syscall.Getpid(), sig); err != nil {
				t.Fatal(err)
			}

			waitRefused(t, addr)
			select {
			case err := <-done:
				t.Fatalf("web returned %v while a request was open", err)
			default:
			}

			releaseOnce()
			if r := wait(t, got, "the request did not finish"); r.err != nil || r.body != "finished" {
				t.Errorf("open request = %q, %v, want %q, nil", r.body, r.err, "finished")
			}
			if err := wait(t, done, "web did not return"); err != nil {
				t.Errorf("web = %v, want nil", err)
			}
		})
	}
}

// waitRefused returns when addr refuses a new connection.
func waitRefused(t *testing.T, addr string) {
	t.Helper()
	for deadline := time.Now().Add(timeout); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		conn, err := net.DialTimeout("tcp", addr, time.Second)
		if errors.Is(err, syscall.ECONNREFUSED) {
			return
		}
		if err == nil {
			conn.Close()
		}
	}
	t.Fatal("new connections were not refused")
}
