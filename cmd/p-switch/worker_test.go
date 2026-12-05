package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/mkuri/p-switch/internal/core/config"
	"github.com/mkuri/p-switch/internal/core/database/databasetest"
	"github.com/mkuri/p-switch/internal/core/job"
)

// envRunMain makes the test binary run main instead of the tests.
const envRunMain = "P_SWITCH_TEST_RUN_MAIN"

func TestMain(m *testing.M) {
	if os.Getenv(envRunMain) != "" {
		main()
		return
	}
	// The tests do not use the overrides of the developer.
	os.Unsetenv("P_SWITCH_DATABASE_HOST")
	os.Unsetenv("P_SWITCH_DATABASE_PASSWORD_FILE")
	os.Unsetenv("P_SWITCH_HEALTHCHECKS_PING_KEY_FILE")
	os.Exit(m.Run())
}

func writeDatabaseConfig(t *testing.T, db config.Database) string {
	t.Helper()
	return writeConfig(t, fmt.Sprintf(`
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
`, db.Host, db.Port, db.Name, db.User, db.SSLMode, db.PasswordFile))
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

		err := run(t.Context(), []string{"worker", "-config", writeDatabaseConfig(t, db)}, io.Discard, nil)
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
	if err := run(ctx, []string{"worker"}, io.Discard, nil); err != nil {
		t.Errorf("run = %v, want nil", err)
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
	// The database is not reachable, so the error comes before worker connects.
	err := run(t.Context(), []string{"worker", "-config", path}, io.Discard, nil)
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
	db := silentDatabase(t, make(chan struct{}, 1))
	done := make(chan error, 1)
	go func() { done <- worker(t.Context(), db, 100*time.Millisecond, job.Schedule{}) }()
	if err := wait(t, done, "worker did not return"); err == nil {
		t.Error("worker = nil, want an error")
	}
}
