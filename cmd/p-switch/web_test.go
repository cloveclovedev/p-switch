package main

import (
	"context"
	"crypto/rand"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/mkuri/p-switch/internal/core/config"
	"github.com/mkuri/p-switch/internal/core/database"
	"github.com/mkuri/p-switch/internal/core/database/databasetest"
)

// unreachableDatabase is a server that refuses every connection.
func unreachableDatabase(t *testing.T) config.Database {
	t.Helper()
	ln := listenLoopback(t)
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	return config.Database{
		Host: "127.0.0.1", Port: port,
		Name: "p_switch", User: "p_switch", SSLMode: "disable",
		PasswordFile: databasetest.WritePasswordFile(t, rand.Text()),
	}
}

// startWeb starts web with db in its own process, and returns the URL of web.
func startWeb(t *testing.T, db config.Database) (p *process, url string) {
	t.Helper()
	p = startProcess(t, "web", writeDatabaseConfig(t, db))
	line := p.waitLine(t, "web started")
	_, address, ok := strings.Cut(line, "address=")
	if !ok {
		t.Fatalf("line = %q, want an address", line)
	}
	return p, "http://" + address
}

// checkHealth checks the responses of url to both health checks.
func checkHealth(t *testing.T, url string, ready bool) {
	t.Helper()
	wantStatus, wantBody := http.StatusOK, "ok\n"
	if !ready {
		wantStatus, wantBody = http.StatusServiceUnavailable, "not ready\n"
	}
	checkGet(t, url+"/livez", http.StatusOK, "ok\n")
	checkGet(t, url+"/readyz", wantStatus, wantBody)
}

func checkGet(t *testing.T, url string, wantStatus int, wantBody string) {
	t.Helper()
	resp, err := (&http.Client{Timeout: timeout}).Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != wantStatus || string(body) != wantBody {
		t.Errorf("GET %s = %d, %q, want %d, %q", url, resp.StatusCode, body, wantStatus, wantBody)
	}
}

// stopWeb stops p and returns its output.
func stopWeb(t *testing.T, p *process) string {
	t.Helper()
	p.signal(t, syscall.SIGTERM)
	code, output := p.end(t)
	if code != 0 || !strings.Contains(output, "web stopped") {
		t.Errorf("web ended with code %d, want 0 and a clean stop:\n%s", code, output)
	}
	return output
}

func TestWeb_ReportsIfPostgreSQLIsReachable(t *testing.T) {
	password := rand.Text()
	db, stopDatabase := databasetest.StartWithStop(t, password)

	p, url := startWeb(t, db)
	checkHealth(t, url, true)

	t.Run("wrong password", func(t *testing.T) {
		wrong := rand.Text()
		db := db
		db.PasswordFile = databasetest.WritePasswordFile(t, wrong)
		p, url := startWeb(t, db)
		checkHealth(t, url, false)
		output := stopWeb(t, p)
		if !strings.Contains(output, "password authentication failed") {
			t.Errorf("the output holds no cause:\n%s", output)
		}
		if strings.Contains(output, wrong) {
			t.Error("the output holds the password")
		}
	})

	stopDatabase()
	checkHealth(t, url, false)
	output := stopWeb(t, p)
	if !strings.Contains(output, "not ready") || !strings.Contains(output, "failed to connect") {
		t.Errorf("the output holds no cause:\n%s", output)
	}
	if strings.Contains(output, password) {
		t.Error("the output holds the password")
	}
}

func TestWeb_StartsWithoutPostgreSQL(t *testing.T) {
	p, url := startWeb(t, unreachableDatabase(t))
	checkHealth(t, url, false)
	stopWeb(t, p)
}

func TestOpenWebDatabase_LimitsConnections(t *testing.T) {
	db, err := openWebDatabase(unreachableDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if got, want := db.Stats().MaxOpenConnections, 4; got != want {
		t.Errorf("limit of open connections = %d, want %d", got, want)
	}
}

func TestWeb_RejectsPasswordFile(t *testing.T) {
	db := unreachableDatabase(t)
	db.PasswordFile = filepath.Join(t.TempDir(), "missing")
	code, output := startProcess(t, "web", writeDatabaseConfig(t, db)).end(t)
	if code != 1 || !strings.Contains(output, db.PasswordFile) {
		t.Errorf("web ended with code %d, want 1 and an error that names %s:\n%s", code, db.PasswordFile, output)
	}
}

func TestRun_WebClosesDatabase(t *testing.T) {
	cfg := databasetest.Start(t, rand.Text())
	ln := listenLoopback(t)
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	path := writeDatabaseConfig(t, cfg)
	done := make(chan error, 1)
	go func() {
		done <- run(ctx, []string{"web", "-config", path}, io.Discard, func(string) (net.Listener, error) { return ln, nil })
	}()
	checkHealth(t, "http://"+ln.Addr().String(), true)
	stop()
	if err := wait(t, done, "web did not return"); err != nil {
		t.Fatalf("run = %v, want nil", err)
	}

	db, err := database.Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	// One connection, so that the query does not count another one of its own.
	db.SetMaxOpenConns(1)
	var open int
	// PostgreSQL ends a session shortly after the client closes it.
	for deadline := time.Now().Add(timeout); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		err := db.QueryRowContext(t.Context(), `SELECT count(*) FROM pg_stat_activity
			WHERE backend_type = 'client backend' AND pid <> pg_backend_pid()`).Scan(&open)
		if err != nil {
			t.Fatal(err)
		}
		if open == 0 {
			return
		}
	}
	t.Errorf("open connections of web = %d, want 0", open)
}
