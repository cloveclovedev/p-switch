package main

import (
	"crypto/rand"
	"database/sql"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/mkuri/p-switch/internal/core/config"
	"github.com/mkuri/p-switch/internal/core/database"
	"github.com/mkuri/p-switch/internal/core/database/databasetest"
)

// pingRequest is a request that the fake Healthchecks.io received.
type pingRequest struct {
	method, path string
}

// writeHealthcheckConfig writes the settings of db with the job
// daily-healthcheck and the pings to pingURL. The set time of the job is about
// 12 hours from now, and the job has no run, so it runs once at the start.
// An empty keyFile leaves out healthchecks.ping_key_file.
func writeHealthcheckConfig(t *testing.T, db config.Database, pingURL, keyFile string) string {
	t.Helper()
	at := time.Now().UTC().Add(12 * time.Hour).Format("15:04")
	content := workerConfig(db) + fmt.Sprintf(`
[worker.jobs.daily-healthcheck]
times = [%q]

[healthchecks]
ping_url = %q
`, at, pingURL)
	if keyFile != "" {
		content += fmt.Sprintf("ping_key_file = %q\n", keyFile)
	}
	return writeConfig(t, content)
}

func writeKeyFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "ping_key")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// failureReasons returns the reason of each failed run of daily-healthcheck.
func failureReasons(t *testing.T, db *sql.DB) []string {
	t.Helper()
	rows, err := db.QueryContext(t.Context(), `SELECT failure_reason FROM job_runs
		WHERE job_name = 'daily-healthcheck' AND result = 'failure' ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var reasons []string
	for rows.Next() {
		var reason string
		if err := rows.Scan(&reason); err != nil {
			t.Fatal(err)
		}
		reasons = append(reasons, reason)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return reasons
}

func TestWorker_DailyHealthcheck(t *testing.T) {
	cfg := databasetest.StartMigrated(t, rand.Text())
	db, err := database.Open(cfg, timeout)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	key := rand.Text()
	keyFile := writeKeyFile(t, key+"\n")
	reset := func(t *testing.T) {
		t.Helper()
		if _, err := db.ExecContext(t.Context(), `DELETE FROM job_runs`); err != nil {
			t.Fatal(err)
		}
	}
	// stop sends SIGTERM to p and checks the clean stop and that the output
	// does not hold the ping key.
	stop := func(t *testing.T, p *process) string {
		t.Helper()
		p.signal(t, syscall.SIGTERM)
		code, output := p.end(t)
		if code != 0 || !strings.Contains(output, "worker stopped") {
			t.Errorf("worker ended with code %d, want 0 and a clean stop:\n%s", code, output)
		}
		if strings.Contains(output, key) {
			t.Errorf("the output holds the ping key:\n%s", output)
		}
		return output
	}

	t.Run("success ping", func(t *testing.T) {
		reset(t)
		requests := make(chan pingRequest, 10)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requests <- pingRequest{r.Method, r.URL.EscapedPath()}
		}))
		t.Cleanup(srv.Close)
		p := startWorker(t, writeHealthcheckConfig(t, cfg, srv.URL, keyFile))
		p.waitLine(t, "job ended job=daily-healthcheck")
		stop(t, p)
		if got, want := wait(t, requests, "no ping"), (pingRequest{"POST", "/" + key + "/daily-healthcheck"}); got != want {
			t.Errorf("ping = %+v, want %+v", got, want)
		}
		if len(requests) != 0 {
			t.Errorf("%d more pings, want one ping", len(requests))
		}
	})

	t.Run("status 500", func(t *testing.T) {
		reset(t)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
		}))
		t.Cleanup(srv.Close)
		p := startWorker(t, writeHealthcheckConfig(t, cfg, srv.URL, keyFile))
		p.waitLine(t, "job failed job=daily-healthcheck")
		stop(t, p)
		reasons := failureReasons(t, db)
		if len(reasons) != 1 || !strings.Contains(reasons[0], "500") {
			t.Errorf("reasons of the failed runs = %q, want one with the status", reasons)
		}
		if slices.ContainsFunc(reasons, func(r string) bool { return strings.Contains(r, key) }) {
			t.Errorf("a run record holds the ping key")
		}
	})

	t.Run("no answer", func(t *testing.T) {
		reset(t)
		received := make(chan struct{}, 1)
		gaveUp := make(chan struct{}, 1)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// The server sees the close of the connection only after it read
			// the body.
			io.Copy(io.Discard, r.Body)
			received <- struct{}{}
			<-r.Context().Done()
			gaveUp <- struct{}{}
		}))
		t.Cleanup(srv.Close)
		p := startWorker(t, writeHealthcheckConfig(t, cfg, srv.URL, keyFile))
		wait(t, received, "no ping")
		// The ping waits for at most 10 seconds.
		select {
		case <-gaveUp:
		case <-time.After(20 * time.Second):
			t.Fatal("the ping did not stop at its limit")
		}
		p.waitLine(t, "job failed job=daily-healthcheck")
		stop(t, p)
		reasons := failureReasons(t, db)
		if len(reasons) != 1 {
			t.Errorf("reasons of the failed runs = %q, want one", reasons)
		}
		if slices.ContainsFunc(reasons, func(r string) bool { return strings.Contains(r, key) }) {
			t.Errorf("a run record holds the ping key")
		}
	})

	t.Run("no ping key file", func(t *testing.T) {
		reset(t)
		requests := make(chan pingRequest, 10)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requests <- pingRequest{r.Method, r.URL.EscapedPath()}
		}))
		t.Cleanup(srv.Close)
		p := startWorker(t, writeHealthcheckConfig(t, cfg, srv.URL, ""))
		p.waitLine(t, "job ended job=daily-healthcheck")
		output := stop(t, p)
		if n := strings.Count(output, "ping_key_file is not set"); n != 1 {
			t.Errorf("the output logs the missing ping key file %d times, want once:\n%s", n, output)
		}
		if len(requests) != 0 {
			t.Errorf("the fake server got %d requests, want none", len(requests))
		}
	})
}

func TestWorker_DailyHealthcheckSendsNoAmount(t *testing.T) {
	cfg := databasetest.StartMigrated(t, rand.Text())
	db, err := database.Open(cfg, timeout)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	bodies := make(chan string, 10)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		bodies <- r.URL.EscapedPath() + "\n" + string(body)
	}))
	t.Cleanup(srv.Close)
	// test-job has the same set time as daily-healthcheck and comes first in
	// the list, so both run once at the start, test-job first.
	at := time.Now().UTC().Add(12 * time.Hour).Format("15:04")
	path := writeConfig(t, workerConfig(cfg)+fmt.Sprintf(`
[worker.jobs.test-job]
times = [%q]

[worker.jobs.daily-healthcheck]
times = [%q]

[healthchecks]
ping_url = %q
ping_key_file = %q
`, at, at, srv.URL, writeKeyFile(t, rand.Text())))

	p := startWorker(t, path, envTestJob+"=amount-error")
	p.waitLine(t, "job ended job=daily-healthcheck")
	p.signal(t, syscall.SIGTERM)
	if code, output := p.end(t); code != 0 {
		t.Errorf("worker ended with code %d, want 0:\n%s", code, output)
	}

	got := wait(t, bodies, "no ping")
	if !strings.Contains(got, "/daily-healthcheck/fail\n") || !strings.Contains(got, "failed: test-job at ") ||
		!strings.Contains(got, ": made-up kind\n") {
		t.Errorf("ping = %q, want a failure ping with test-job and its external reason", got)
	}
	if strings.Contains(got, madeUpAmount) {
		t.Errorf("ping = %q holds the amount", got)
	}
	var reason string
	if err := db.QueryRowContext(t.Context(), `SELECT failure_reason FROM job_runs
		WHERE job_name = 'test-job'`).Scan(&reason); err != nil {
		t.Fatal(err)
	}
	if reason != (amountError{}).Error() {
		t.Errorf("failure_reason = %q, want the full text %q", reason, amountError{}.Error())
	}
}

func TestWorker_RejectsPingKeyFile(t *testing.T) {
	for _, tt := range []struct {
		name, path string
	}{
		{"missing", filepath.Join(t.TempDir(), "missing")},
		{"empty", writeKeyFile(t, "\n")},
	} {
		t.Run(tt.name, func(t *testing.T) {
			db := silentDatabase(t, make(chan struct{}, 1))
			code, output := startWorker(t, writeHealthcheckConfig(t, db, "http://127.0.0.1:1", tt.path)).end(t)
			if code != 1 || !strings.Contains(output, tt.path) {
				t.Errorf("worker ended with code %d, want 1 and an error that names %s:\n%s", code, tt.path, output)
			}
		})
	}
}
