package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/mkuri/p-switch/internal/core/config"
	"github.com/mkuri/p-switch/internal/core/database"
	"github.com/mkuri/p-switch/internal/core/database/databasetest"
	"github.com/mkuri/p-switch/internal/core/job"
)

// envRunMain makes the test binary run main instead of the tests.
const envRunMain = "P_SWITCH_TEST_RUN_MAIN"

// envTestJob tells the job test-job what to do in a worker that a test starts.
const envTestJob = "P_SWITCH_TEST_JOB"

func TestMain(m *testing.M) {
	if os.Getenv(envRunMain) != "" {
		workerJobs = append(workerJobs, testJobs(os.Getenv(envTestJob))...)
		main()
		return
	}
	// The tests do not use the overrides of the developer.
	os.Unsetenv("P_SWITCH_DATABASE_HOST")
	os.Unsetenv("P_SWITCH_DATABASE_PASSWORD_FILE")
	os.Unsetenv("P_SWITCH_HEALTHCHECKS_PING_KEY_FILE")
	os.Unsetenv("P_SWITCH_BACKUP_INBOX_DIR")
	os.Exit(m.Run())
}

// testJobs returns the jobs that the test binary adds to the list of worker.
// The job test-job returns nil at once when mode is empty, and an
// amountError at once when mode is "amount-error". Otherwise it logs
// that it waits, and waits for the end of its context. Then it returns an
// error when mode is "error-on-stop", and nil when mode is "nil-on-stop". The
// job test-second-job returns nil at once.
func testJobs(mode string) []job.Job {
	return []job.Job{
		{Name: "test-job", Run: func(ctx context.Context) error {
			switch mode {
			case "":
				return nil
			case "amount-error":
				return amountError{}
			}
			slog.Info("test job waits for the stop")
			<-ctx.Done()
			if mode == "error-on-stop" {
				return fmt.Errorf("made-up work: %w", ctx.Err())
			}
			return nil
		}},
		{Name: "test-second-job", Run: func(context.Context) error { return nil }},
	}
}

// madeUpAmount is the made-up amount in the text of an amountError.
const madeUpAmount = "12345.67 JPY"

// amountError is an error of a job whose text holds an amount, with an
// external reason without it.
type amountError struct{}

func (amountError) Error() string { return "made-up balance " + madeUpAmount + " is wrong" }

func (amountError) FailureReasonExternal() string { return "made-up kind" }

func writeDatabaseConfig(t *testing.T, db config.Database) string {
	t.Helper()
	return writeConfig(t, workerConfig(db))
}

// writeJobConfig writes the settings of db with the test jobs. Both jobs have
// a set time about 12 hours from now, so that only the missed runs start
// during a test.
func writeJobConfig(t *testing.T, db config.Database) string {
	t.Helper()
	at := time.Now().UTC().Add(12 * time.Hour).Format("15:04")
	return writeConfig(t, workerConfig(db)+fmt.Sprintf(`
[worker.jobs.test-job]
times = [%q]

[worker.jobs.test-second-job]
times = [%q]
`, at, at))
}

// workerConfig returns the settings of a worker that connects to db.
func workerConfig(db config.Database) string {
	return fmt.Sprintf(`
[http]
address = "127.0.0.1:0"

[database]
host = %q
port = %d
name = %q
user = %q
ssl_mode = %q
password_file = %q

[worker]
time_zone = "UTC"
`, db.Host, db.Port, db.Name, db.User, db.SSLMode, db.PasswordFile)
}

// process is a p-switch that runs in its own process.
type process struct {
	cmd *exec.Cmd
	// lines gets each line of the output, and closes at the end of the output.
	lines chan string
	// output holds the lines that the test received.
	output strings.Builder
}

// startWorker starts worker with the settings file at path, and with env added
// to the environment.
func startWorker(t *testing.T, path string, env ...string) *process {
	t.Helper()
	return startProcess(t, "worker", path, env...)
}

// startProcess starts subcommand with the settings file at path, and with env
// added to the environment.
func startProcess(t *testing.T, subcommand, path string, env ...string) *process {
	t.Helper()
	p := &process{
		cmd:   exec.Command(os.Args[0], subcommand, "-config", path),
		lines: make(chan string, 100),
	}
	p.cmd.Env = append(os.Environ(), envRunMain+"=1")
	p.cmd.Env = append(p.cmd.Env, env...)
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	p.cmd.Stdout, p.cmd.Stderr = w, w
	err = p.cmd.Start()
	w.Close()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.cmd.Process.Kill() })
	go func() {
		defer close(p.lines)
		for s := bufio.NewScanner(r); s.Scan(); {
			p.lines <- s.Text()
		}
	}()
	return p
}

// waitLine returns the first line that holds text.
func (p *process) waitLine(t *testing.T, text string) string {
	t.Helper()
	for {
		line, ok := p.nextLine(t)
		if !ok {
			t.Fatalf("the output ended without %q:\n%s", text, p.output.String())
		}
		if strings.Contains(line, text) {
			return line
		}
	}
}

func (p *process) nextLine(t *testing.T) (line string, ok bool) {
	t.Helper()
	select {
	case line, ok = <-p.lines:
		p.output.WriteString(line + "\n")
		return line, ok
	case <-time.After(timeout):
		t.Fatalf("timed out: the output so far:\n%s", p.output.String())
		panic("unreachable")
	}
}

// end waits for the end of the process and returns its exit code and output.
func (p *process) end(t *testing.T) (int, string) {
	t.Helper()
	for {
		if _, ok := p.nextLine(t); !ok {
			break
		}
	}
	err := p.cmd.Wait()
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		t.Fatal(err)
	}
	return p.cmd.ProcessState.ExitCode(), p.output.String()
}

func (p *process) signal(t *testing.T, sig os.Signal) {
	t.Helper()
	if err := p.cmd.Process.Signal(sig); err != nil {
		t.Fatal(err)
	}
}

func TestWorker_ConnectsAndStopsOnSignal(t *testing.T) {
	password := rand.Text()
	// worker reads job_runs when it starts.
	db := databasetest.StartMigrated(t, password)

	overridden := db
	overridden.Host = "host.invalid"
	overridden.PasswordFile = filepath.Join(t.TempDir(), "missing")
	overrides := []string{
		"P_SWITCH_DATABASE_HOST=" + db.Host,
		"P_SWITCH_DATABASE_PASSWORD_FILE=" + db.PasswordFile,
	}

	for _, tt := range []struct {
		name string
		db   config.Database
		env  []string
		sig  os.Signal
	}{
		{"SIGTERM", db, nil, syscall.SIGTERM},
		{"SIGINT", db, nil, syscall.SIGINT},
		{"overrides", overridden, overrides, syscall.SIGTERM},
	} {
		t.Run(tt.name, func(t *testing.T) {
			p := startWorker(t, writeDatabaseConfig(t, tt.db), tt.env...)
			p.waitLine(t, "worker started")
			p.signal(t, tt.sig)
			code, output := p.end(t)
			if code != 0 || !strings.Contains(output, "worker stopped") {
				t.Errorf("worker ended with code %d, want 0 and a clean stop:\n%s", code, output)
			}
			if strings.Contains(output, password) {
				t.Errorf("the output holds the password")
			}
		})
	}

	t.Run("wrong password", func(t *testing.T) {
		wrong := rand.Text()
		db := db
		db.PasswordFile = databasetest.WritePasswordFile(t, wrong+"\n")
		code, output := startWorker(t, writeDatabaseConfig(t, db)).end(t)
		if code != 1 || !strings.Contains(output, "password authentication failed") {
			t.Errorf("worker ended with code %d, want 1 and a failed authentication:\n%s", code, output)
		}
		if strings.Contains(output, wrong) {
			t.Errorf("the output holds the password")
		}

		err := run(t.Context(), []string{"worker", "-config", writeDatabaseConfig(t, db)}, io.Discard, io.Discard, nil)
		if err == nil {
			t.Fatal("run = nil, want an error")
		}
		for e := err; e != nil; e = errors.Unwrap(e) {
			if strings.Contains(e.Error(), wrong) {
				t.Errorf("an error text holds the password")
			}
		}
	})
}

// jobRows returns the result of each row of job_runs by the name of the job.
func jobRows(t *testing.T, db *sql.DB) map[string][]string {
	t.Helper()
	rows, err := db.QueryContext(t.Context(), `SELECT job_name, result FROM job_runs ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	results := make(map[string][]string)
	for rows.Next() {
		var name, result string
		if err := rows.Scan(&name, &result); err != nil {
			t.Fatal(err)
		}
		results[name] = append(results[name], result)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return results
}

func TestWorker_StopsTheRunningJobOnSignal(t *testing.T) {
	cfg := databasetest.StartMigrated(t, rand.Text())
	db, err := database.Open(cfg, timeout)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	path := writeJobConfig(t, cfg)

	// stopDuringJob starts worker with mode, sends SIGTERM while test-job
	// waits, and checks the clean stop. Both jobs have no run at or after
	// their last set time, so both are due at the signal. test-second-job
	// must not start.
	stopDuringJob := func(t *testing.T, mode string) string {
		t.Helper()
		p := startWorker(t, path, envTestJob+"="+mode)
		p.waitLine(t, "test job waits for the stop")
		p.signal(t, syscall.SIGTERM)
		code, output := p.end(t)
		if code != 0 || !strings.Contains(output, "worker stopped") {
			t.Errorf("worker ended with code %d, want 0 and a clean stop:\n%s", code, output)
		}
		if strings.Contains(output, "job started job=test-second-job") {
			t.Errorf("test-second-job started after the signal:\n%s", output)
		}
		return output
	}

	t.Run("error on stop", func(t *testing.T) {
		output := stopDuringJob(t, "error-on-stop")
		if !strings.Contains(output, "job stopped, so its run is not recorded job=test-job") {
			t.Errorf("the output does not log the stopped run:\n%s", output)
		}
		if got := jobRows(t, db); len(got) != 0 {
			t.Errorf("rows of job_runs after the stopped run: %v, want none", got)
		}

		// The stopped run left no row, so the next start runs test-job again.
		p := startWorker(t, path)
		p.waitLine(t, "job ended job=test-second-job")
		p.signal(t, syscall.SIGTERM)
		if code, output := p.end(t); code != 0 {
			t.Errorf("worker ended with code %d, want 0:\n%s", code, output)
		}
		if got := jobRows(t, db)["test-job"]; !slices.Equal(got, []string{"success"}) {
			t.Errorf("rows of test-job after the next start: %v, want one success", got)
		}
	})

	t.Run("nil on stop", func(t *testing.T) {
		if _, err := db.ExecContext(t.Context(), `DELETE FROM job_runs`); err != nil {
			t.Fatal(err)
		}
		stopDuringJob(t, "nil-on-stop")
		got := jobRows(t, db)
		if want := map[string][]string{"test-job": {"success"}}; !maps.EqualFunc(got, want, slices.Equal) {
			t.Errorf("rows of job_runs after the stop: %v, want %v", got, want)
		}
	})
}

func TestWorker_FailsWhenTheRunRecordsCannotBeRead(t *testing.T) {
	// The database has no migrations, so job_runs is missing.
	db := databasetest.Start(t, rand.Text())
	code, output := startWorker(t, writeDatabaseConfig(t, db)).end(t)
	if code != 1 || !strings.Contains(output, "read the last runs of the jobs") || !strings.Contains(output, "job_runs") {
		t.Errorf("worker ended with code %d, want 1 and an error of the read:\n%s", code, output)
	}
	if strings.Contains(output, "worker stopped") {
		t.Errorf("worker logged a clean stop:\n%s", output)
	}
}

func TestWorker_KnowsRetrievePricesWithoutTimes(t *testing.T) {
	db := databasetest.StartMigrated(t, rand.Text())
	p := startWorker(t, writeDatabaseConfig(t, db))
	// The settings give no job a time, so worker logs each job of its list
	// in the order of the list.
	retrieve := p.waitLine(t, "job="+retrievePricesName)
	if !strings.Contains(retrieve, "no times in the settings") {
		t.Errorf("line of %s = %q, want no times", retrievePricesName, retrieve)
	}
	p.waitLine(t, "job="+estimatePricesName)
	p.waitLine(t, "worker started")
	p.signal(t, syscall.SIGTERM)
	code, output := p.end(t)
	if code != 0 {
		t.Errorf("worker ended with code %d, want 0:\n%s", code, output)
	}
	// dump-database does not run, so the missing inbox needs no line.
	if strings.Contains(output, "backup.inbox_dir is not set") {
		t.Errorf("the output logs the missing inbox of a job that does not run:\n%s", output)
	}
}

func TestRun_WorkerReadsDefaultConfig(t *testing.T) {
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(root)
	// The password file of the committed settings is only in the container.
	t.Setenv("P_SWITCH_DATABASE_PASSWORD_FILE", databasetest.WritePasswordFile(t, rand.Text()))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	// The context ends before the ping, so worker stops cleanly after it read
	// the settings.
	if err := run(ctx, []string{"worker"}, io.Discard, io.Discard, nil); err != nil {
		t.Errorf("run = %v, want nil", err)
	}
}

func TestCommittedSettings_RetrievePricesRunsBeforeEstimatePrices(t *testing.T) {
	cfg, err := config.Load("../../" + defaultConfig)
	if err != nil {
		t.Fatal(err)
	}
	retrieve, ok := cfg.Worker.Jobs[retrievePricesName]
	if !ok {
		t.Fatalf("the committed settings give %s no times", retrievePricesName)
	}
	estimate, ok := cfg.Worker.Jobs[estimatePricesName]
	if !ok {
		t.Fatalf("the committed settings give %s no times", estimatePricesName)
	}
	// From the start of a day, the first run of retrieve-prices comes before
	// the first run of estimate-prices.
	start := time.Date(2026, 1, 5, 0, 0, 0, 0, cfg.Worker.Location)
	first := job.Next(retrieve.TimesOfDay, cfg.Worker.Location, start)
	next := job.Next(estimate.TimesOfDay, cfg.Worker.Location, start)
	if !first.Before(next) {
		t.Errorf("first run of %s = %v, want it before the first run of %s, %v",
			retrievePricesName, first, estimatePricesName, next)
	}
}

func TestRun_WorkerRejectsUnknownJob(t *testing.T) {
	path := writeConfig(t, `
[http]
address = "127.0.0.1:0"

[database]
host = "host.invalid"
port = 5432
name = "p_switch"
user = "p_switch"
ssl_mode = "disable"
password_file = "missing"

[worker]
time_zone = "Asia/Tokyo"

[worker.jobs.made-up-job]
times = ["06:00"]
`)
	// The database is not reachable and the password file is missing, so the
	// error comes before worker reads a secret file or connects.
	err := run(t.Context(), []string{"worker", "-config", path}, io.Discard, io.Discard, nil)
	if err == nil || !strings.Contains(err.Error(), path) || !strings.Contains(err.Error(), "made-up-job") {
		t.Errorf("run = %v, want an error that names %s and the job", err, path)
	}
}

func TestWorker_RejectsPasswordFile(t *testing.T) {
	for _, tt := range []struct {
		name, path string
	}{
		{"missing", filepath.Join(t.TempDir(), "missing")},
		{"empty", databasetest.WritePasswordFile(t, "\n")},
	} {
		t.Run(tt.name, func(t *testing.T) {
			db := silentDatabase(t, make(chan struct{}, 1))
			db.PasswordFile = tt.path
			code, output := startWorker(t, writeDatabaseConfig(t, db)).end(t)
			if code != 1 || !strings.Contains(output, tt.path) {
				t.Errorf("worker ended with code %d, want 1 and an error that names %s:\n%s", code, tt.path, output)
			}
		})
	}
}

// silentDatabase is a server that accepts a connection, sends to accepted, and
// never answers.
func silentDatabase(t *testing.T, accepted chan<- struct{}) config.Database {
	t.Helper()
	ln := listenLoopback(t)
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			defer conn.Close()
			select {
			case accepted <- struct{}{}:
			default:
			}
		}
	}()
	return config.Database{
		Host: "127.0.0.1", Port: ln.Addr().(*net.TCPAddr).Port,
		Name: "p_switch", User: "p_switch", SSLMode: "disable",
		PasswordFile: databasetest.WritePasswordFile(t, rand.Text()),
	}
}

func TestWorker_StopsOnSignalDuringPing(t *testing.T) {
	accepted := make(chan struct{}, 1)
	p := startWorker(t, writeDatabaseConfig(t, silentDatabase(t, accepted)))
	wait(t, accepted, "worker did not connect")
	p.signal(t, syscall.SIGTERM)
	if code, output := p.end(t); code != 0 || !strings.Contains(output, "before it reached PostgreSQL") || !strings.Contains(output, "ping PostgreSQL") {
		t.Errorf("worker ended with code %d, want 0 and the cause:\n%s", code, output)
	}
}

func TestWorker_PingOverTheLimitFails(t *testing.T) {
	limit := 100 * time.Millisecond
	db, err := database.Open(silentDatabase(t, make(chan struct{}, 1)), limit)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- worker(t.Context(), db, "127.0.0.1", limit, job.Schedule{}) }()
	if err := wait(t, done, "worker did not return"); err == nil {
		t.Error("worker = nil, want an error")
	}
}
