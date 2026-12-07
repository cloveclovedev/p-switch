package main

import (
	"context"
	"crypto/rand"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/mkuri/p-switch/internal/backup"
	"github.com/mkuri/p-switch/internal/backup/backuptest"
	"github.com/mkuri/p-switch/internal/core/config"
	"github.com/mkuri/p-switch/internal/core/database"
	"github.com/mkuri/p-switch/internal/core/database/databasetest"
	"github.com/mkuri/p-switch/internal/core/job"
)

// entryNames returns the names of the entries of dir.
func entryNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

// writeScript writes an executable shell script with body, and returns its
// path.
func writeScript(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "pg_dump")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestDumpDatabase_TwoRunsLeaveOneCompleteDump(t *testing.T) {
	db := databasetest.StartMigrated(t, rand.Text())
	db.Host = backuptest.DockerHost
	inbox, tmp := t.TempDir(), t.TempDir()
	t.Setenv("TMPDIR", tmp)
	work := dumpDatabase(backuptest.PGDump(t, tmp, t.TempDir()), db, inbox, dumpLimit)
	for run := 1; run <= 2; run++ {
		if err := work(t.Context()); err != nil {
			t.Fatalf("run %d = %v, want nil", run, err)
		}
		if got := entryNames(t, inbox); !slices.Equal(got, []string{backup.DumpName}) {
			t.Errorf("run %d: inbox holds %q, want only %s", run, got, backup.DumpName)
		}
	}
	list := backuptest.RestoreList(t, filepath.Join(inbox, backup.DumpName))
	for _, want := range []string{"Format: CUSTOM", "TABLE public accounts", "TABLE public job_runs"} {
		if !strings.Contains(list, want) {
			t.Errorf("pg_restore --list does not hold %q:\n%s", want, list)
		}
	}
}

func TestDumpDatabase_RunOverTheLimitFails(t *testing.T) {
	inbox := t.TempDir()
	t.Setenv("TMPDIR", t.TempDir())
	db := config.Database{
		Host: "127.0.0.1", Port: 5432, Name: "p_switch", User: "p_switch_app", SSLMode: "disable",
		PasswordFile: databasetest.WritePasswordFile(t, rand.Text()),
	}
	// The fake pg_dump never ends by itself.
	work := dumpDatabase(writeScript(t, "exec sleep 60"), db, inbox, 100*time.Millisecond)
	err := work(t.Context())
	if err == nil || !strings.Contains(err.Error(), "ran over its limit of 100ms") {
		t.Errorf("run = %v, want an error of the limit", err)
	}
	if got := entryNames(t, inbox); len(got) != 0 {
		t.Errorf("inbox holds %q, want nothing", got)
	}
}

func TestDumpDatabase_WithoutInboxWritesNothing(t *testing.T) {
	tmp, dir := t.TempDir(), t.TempDir()
	t.Setenv("TMPDIR", tmp)
	t.Chdir(dir)
	marker := filepath.Join(t.TempDir(), "started")
	db := config.Database{
		Host: "127.0.0.1", Port: 5432, Name: "p_switch", User: "p_switch_app", SSLMode: "disable",
		PasswordFile: filepath.Join(t.TempDir(), "missing"),
	}
	work := dumpDatabase(writeScript(t, "touch "+marker), db, "", dumpLimit)
	if err := work(t.Context()); err != nil {
		t.Errorf("run = %v, want nil", err)
	}
	if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("pg_dump started: stat = %v", err)
	}
	for _, d := range []string{tmp, dir} {
		if got := entryNames(t, d); len(got) != 0 {
			t.Errorf("%s holds %q, want nothing", d, got)
		}
	}
}

// emptyConnector is a database/sql connector without a server. Every query
// returns no row, and every statement succeeds. It does no I/O, so a
// schedule can run on it in a synctest bubble.
type emptyConnector struct{}

func (emptyConnector) Connect(context.Context) (driver.Conn, error) { return emptyConn{}, nil }
func (emptyConnector) Driver() driver.Driver                        { return nil }

type emptyConn struct{}

func (emptyConn) Prepare(string) (driver.Stmt, error) { return emptyStmt{}, nil }
func (emptyConn) Close() error                        { return nil }
func (emptyConn) Begin() (driver.Tx, error)           { return nil, errors.New("no transactions") }

type emptyStmt struct{}

func (emptyStmt) Close() error  { return nil }
func (emptyStmt) NumInput() int { return -1 }
func (emptyStmt) Exec([]driver.Value) (driver.Result, error) {
	return driver.RowsAffected(1), nil
}
func (emptyStmt) Query([]driver.Value) (driver.Rows, error) { return emptyRows{}, nil }

type emptyRows struct{}

func (emptyRows) Columns() []string         { return []string{"job_name", "max"} }
func (emptyRows) Close() error              { return nil }
func (emptyRows) Next([]driver.Value) error { return io.EOF }

func TestCommittedSettings_DumpDatabaseRunsAt0230Tokyo(t *testing.T) {
	cfg, err := config.Load("../../" + defaultConfig)
	if err != nil {
		t.Fatal(err)
	}
	tokyo, err := time.LoadLocation("Asia/Tokyo")
	if err != nil {
		t.Fatal(err)
	}
	synctest.Test(t, func(t *testing.T) {
		// The fake clock starts at 2000-01-01 09:00 in Tokyo. The jobs have no
		// run, so each runs once at the start, then at its set times.
		began := time.Now()
		var mu sync.Mutex
		var starts []time.Time
		dump := func(context.Context) error {
			mu.Lock()
			starts = append(starts, time.Now())
			mu.Unlock()
			return nil
		}
		none := func(context.Context) error { return nil }
		schedule, err := job.Plan(jobList(dump, none, none, none), cfg.Worker)
		if err != nil {
			t.Fatal(err)
		}
		db := sql.OpenDB(emptyConnector{})
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() { done <- schedule.Run(ctx, job.NewStore(db)) }()
		time.Sleep(24 * time.Hour)
		cancel()
		if err := <-done; err != nil {
			t.Errorf("Run = %v, want nil", err)
		}
		db.Close()

		at := time.Date(2000, 1, 2, 2, 30, 0, 0, tokyo)
		want := []time.Time{began, at}
		mu.Lock()
		defer mu.Unlock()
		if !slices.EqualFunc(starts, want, time.Time.Equal) {
			t.Errorf("starts of %s = %v, want %v", dumpDatabaseName, starts, want)
		}
		if end := at.Add(dumpLimit); !end.Before(time.Date(2000, 1, 2, 2, 45, 0, 0, tokyo)) {
			t.Errorf("a run from %v may end at %v, want before 02:45", at, end)
		}
	})
}

func TestWorker_DumpDatabase(t *testing.T) {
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
	// writePath writes the settings with dump-database and daily-healthcheck
	// at the same set time, about 12 hours from now. Both jobs have no run,
	// so both run once at the start, dump-database first. extra goes to the
	// end of the settings.
	writePath := func(t *testing.T, extra string) string {
		t.Helper()
		at := time.Now().UTC().Add(12 * time.Hour).Format("15:04")
		return writeConfig(t, workerConfig(cfg)+fmt.Sprintf(`
[worker.jobs.dump-database]
times = [%q]

[worker.jobs.daily-healthcheck]
times = [%q]

[healthchecks]
ping_url = %q
ping_key_file = %q
`, at, at, srv.URL, writeKeyFile(t, rand.Text()))+extra)
	}
	runOnce := func(t *testing.T, path string) string {
		t.Helper()
		if _, err := db.ExecContext(t.Context(), `DELETE FROM job_runs`); err != nil {
			t.Fatal(err)
		}
		p := startWorker(t, path)
		p.waitLine(t, "job ended job=daily-healthcheck")
		p.signal(t, syscall.SIGTERM)
		code, output := p.end(t)
		if code != 0 {
			t.Errorf("worker ended with code %d, want 0:\n%s", code, output)
		}
		return output
	}

	t.Run("no inbox", func(t *testing.T) {
		output := runOnce(t, writePath(t, ""))
		if n := strings.Count(output, "backup.inbox_dir is not set"); n != 1 {
			t.Errorf("the output logs the missing inbox %d times, want once:\n%s", n, output)
		}
		if got := jobRows(t, db)[dumpDatabaseName]; !slices.Equal(got, []string{"success"}) {
			t.Errorf("rows of %s = %v, want one success", dumpDatabaseName, got)
		}
		if got := wait(t, bodies, "no ping"); strings.Contains(got, "/fail") {
			t.Errorf("ping = %q, want a success ping", got)
		}
	})

	t.Run("failed dump", func(t *testing.T) {
		// The inbox does not exist, so the dump fails before pg_dump.
		missing := filepath.Join(t.TempDir(), "missing")
		output := runOnce(t, writePath(t, fmt.Sprintf("\n[backup]\ninbox_dir = %q\n", missing)))
		if !strings.Contains(output, "job failed job=dump-database") {
			t.Errorf("the output does not log the failed dump:\n%s", output)
		}
		if got := jobRows(t, db)[dumpDatabaseName]; !slices.Equal(got, []string{"failure"}) {
			t.Errorf("rows of %s = %v, want one failure", dumpDatabaseName, got)
		}
		got := wait(t, bodies, "no ping")
		if !strings.Contains(got, "/daily-healthcheck/fail\n") || !strings.Contains(got, "failed: dump-database at ") {
			t.Errorf("ping = %q, want a failure ping with %s", got, dumpDatabaseName)
		}
	})
}
