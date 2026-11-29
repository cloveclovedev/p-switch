package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// timeout only bounds a test that would otherwise hang.
const timeout = 8 * time.Second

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
	for _, args := range [][]string{nil, {"unknown"}, {"web", "extra"}} {
		var stderr bytes.Buffer
		err := run(t.Context(), args, &stderr, func() (net.Listener, error) {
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
	done := make(chan error, 1)
	go func() {
		done <- run(ctx, []string{"web"}, io.Discard, func() (net.Listener, error) { return ln, nil })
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
