package backup

import (
	"crypto/rand"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mkuri/p-switch/internal/core/config"
	"github.com/mkuri/p-switch/internal/core/database/databasetest"
)

// image holds the pg_dump and the pg_restore of the tests. Its major version
// is the one of the server of databasetest and of the client of Dockerfile.
const image = "postgres:18"

// dockerHost is the name of the host of the tests inside a container.
const dockerHost = "host.docker.internal"

// dumpSetup is one run of Dump against a throwaway PostgreSQL.
type dumpSetup struct {
	db       config.Database
	password string
	inbox    string
	// tmp is the temporary directory of Dump.
	tmp string
	// log holds what the fake pg_dump saw: its arguments, its environment,
	// and the mode of the pass file.
	log string
}

// setup starts a migrated PostgreSQL, and replaces pgDumpCommand with a
// script that runs pg_dump in a container of image. The container has a
// read-only file system, and sees only the temporary directory of Dump, also
// read-only. pg_dump writes the dump to its output, and the script writes
// that output to the file of --file on the host. A bind mount of the inbox
// would let a cache of the container see a file that the host renamed. The
// container runs with the user and the group of the test, which have no name
// in it.
func setup(t *testing.T) dumpSetup {
	t.Helper()
	docker, err := exec.LookPath("docker")
	if err != nil {
		t.Fatal(err)
	}
	s := dumpSetup{password: rand.Text(), inbox: t.TempDir(), tmp: t.TempDir(), log: t.TempDir()}
	s.db = databasetest.StartMigrated(t, s.password)
	s.db.Host = dockerHost
	t.Setenv("TMPDIR", s.tmp)

	// The script gets only the environment that Dump gives pg_dump, so it
	// sets what the docker client needs after it records that environment.
	var env strings.Builder
	for _, name := range []string{"HOME", "DOCKER_HOST", "DOCKER_CONTEXT", "DOCKER_CONFIG"} {
		if value, ok := os.LookupEnv(name); ok {
			fmt.Fprintf(&env, "export %s=%s\n", name, quote(value))
		}
	}
	script := fmt.Sprintf(`#!/bin/sh
printf '%%s\n' "$@" > %[1]s/args
env > %[1]s/env
ls -ln "$PGPASSFILE" > %[1]s/passfile
%[2]s
# Move --file and its value out of the arguments.
file=
n=$#
while [ "$n" -gt 0 ]; do
  arg=$1
  shift
  n=$((n - 1))
  if [ "$arg" = --file ]; then
    file=$1
    shift
    n=$((n - 1))
    continue
  fi
  set -- "$@" "$arg"
done
exec %[3]s run --rm --read-only --user %[4]d:%[5]d \
  --add-host %[6]s:host-gateway \
  -v %[7]s:%[7]s:ro -e PGPASSFILE -e PGSSLMODE \
  %[8]s pg_dump "$@" > "$file"
`, quote(s.log), env.String(), quote(docker), os.Getuid(), os.Getgid(), dockerHost,
		quote(s.tmp), image)
	path := filepath.Join(t.TempDir(), "pg_dump")
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	old := pgDumpCommand
	pgDumpCommand = path
	t.Cleanup(func() { pgDumpCommand = old })
	return s
}

// quote quotes value for the shell.
func quote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}

// names returns the names of the entries of dir.
func names(t *testing.T, dir string) []string {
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

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// restoreList runs pg_restore --list of image on the dump in inbox.
func restoreList(t *testing.T, inbox string) string {
	t.Helper()
	out, err := exec.CommandContext(t.Context(), "docker", "run", "--rm",
		"-v", inbox+":"+inbox+":ro", image,
		"pg_restore", "--list", filepath.Join(inbox, DumpName)).CombinedOutput()
	if err != nil {
		t.Fatalf("pg_restore --list: %v\n%s", err, out)
	}
	return string(out)
}

func TestDump_TwoRunsLeaveOneCompleteDump(t *testing.T) {
	s := setup(t)
	for run := 1; run <= 2; run++ {
		if err := Dump(t.Context(), s.db, s.inbox); err != nil {
			t.Fatalf("run %d: Dump = %v, want nil", run, err)
		}
		if got := names(t, s.inbox); !slices.Equal(got, []string{DumpName}) {
			t.Errorf("run %d: inbox holds %q, want only %s", run, got, DumpName)
		}
	}
	list := restoreList(t, s.inbox)
	for _, want := range []string{"Format: CUSTOM", "Compression: none", "TABLE public accounts"} {
		if !strings.Contains(list, want) {
			t.Errorf("pg_restore --list does not hold %q:\n%s", want, list)
		}
	}
}

func TestDump_WritesOnlyTheInbox(t *testing.T) {
	s := setup(t)
	if err := Dump(t.Context(), s.db, s.inbox); err != nil {
		t.Fatal(err)
	}
	if got := names(t, s.tmp); len(got) != 0 {
		t.Errorf("temporary directory holds %q after Dump, want nothing", got)
	}
	if got := names(t, s.inbox); !slices.Equal(got, []string{DumpName}) {
		t.Errorf("inbox holds %q, want only %s", got, DumpName)
	}
}

func TestDump_RemovesPartialOfEarlierRun(t *testing.T) {
	s := setup(t)
	partial := filepath.Join(s.inbox, partialName)
	if err := os.WriteFile(partial, []byte("unfinished"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Dump(t.Context(), s.db, s.inbox); err != nil {
		t.Fatal(err)
	}
	if got := names(t, s.inbox); !slices.Equal(got, []string{DumpName}) {
		t.Errorf("inbox holds %q, want only %s", got, DumpName)
	}
}

func TestDump_FailedRunKeepsEarlierDump(t *testing.T) {
	s := setup(t)
	earlier := filepath.Join(s.inbox, DumpName)
	if err := os.WriteFile(earlier, []byte("earlier dump"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.inbox, partialName), []byte("unfinished"), 0o600); err != nil {
		t.Fatal(err)
	}
	s.db.PasswordFile = databasetest.WritePasswordFile(t, "wrong-"+s.password+"\n")
	err := Dump(t.Context(), s.db, s.inbox)
	if err == nil || !strings.Contains(err.Error(), "pg_dump") {
		t.Fatalf("Dump with a wrong password = %v, want an error of pg_dump", err)
	}
	if got := readFile(t, earlier); got != "earlier dump" {
		t.Errorf("earlier dump = %q after a failed run, want it unchanged", got)
	}
	if got := names(t, s.inbox); !slices.Equal(got, []string{DumpName}) {
		t.Errorf("inbox holds %q, want only %s", got, DumpName)
	}
	if got := names(t, s.tmp); len(got) != 0 {
		t.Errorf("temporary directory holds %q after Dump, want nothing", got)
	}
}

func TestDump_PasswordOnlyInPassFile(t *testing.T) {
	s := setup(t)
	// A password in the environment of this process must not reach pg_dump.
	t.Setenv("PGPASSWORD", s.password)
	if err := Dump(t.Context(), s.db, s.inbox); err != nil {
		t.Fatal(err)
	}
	args := readFile(t, filepath.Join(s.log, "args"))
	env := readFile(t, filepath.Join(s.log, "env"))
	if strings.Contains(args, s.password) {
		t.Errorf("an argument of pg_dump holds the password:\n%s", args)
	}
	if strings.Contains(env, s.password) {
		t.Errorf("an environment variable of pg_dump holds the password:\n%s", env)
	}
	if !strings.Contains(env, "PGPASSFILE="+s.tmp) {
		t.Errorf("environment of pg_dump has no PGPASSFILE in %s:\n%s", s.tmp, env)
	}
	for _, want := range []string{"--format=custom", "--compress=0", "--username\n" + s.db.User + "\n", "--file\n" + filepath.Join(s.inbox, partialName) + "\n"} {
		if !strings.Contains(args, want) {
			t.Errorf("arguments of pg_dump do not hold %q:\n%s", want, args)
		}
	}
	if mode := readFile(t, filepath.Join(s.log, "passfile")); !strings.HasPrefix(mode, "-rw------- ") {
		t.Errorf("pass file = %q, want the mode 0600", mode)
	}
}

func TestDump_RejectsLineBreakInPassword(t *testing.T) {
	inbox := t.TempDir()
	db := config.Database{PasswordFile: databasetest.WritePasswordFile(t, "made\nup\n")}
	err := Dump(t.Context(), db, inbox)
	if err == nil || !strings.Contains(err.Error(), db.PasswordFile) || strings.Contains(err.Error(), "made") {
		t.Errorf("Dump = %v, want an error that names the file and not the password", err)
	}
	if got := names(t, inbox); len(got) != 0 {
		t.Errorf("inbox holds %q, want nothing", got)
	}
}

func TestPassFileLine_EscapesSeparators(t *testing.T) {
	if got, want := passFileLine(`a:b\c`), `*:*:*:*:a\:b\\c`+"\n"; got != want {
		t.Errorf("passFileLine = %q, want %q", got, want)
	}
}
