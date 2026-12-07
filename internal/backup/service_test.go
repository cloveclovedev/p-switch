package backup

import (
	"crypto/rand"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mkuri/p-switch/internal/backup/backuptest"
	"github.com/mkuri/p-switch/internal/core/config"
	"github.com/mkuri/p-switch/internal/core/database/databasetest"
)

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
	// pgDump is the path of the pg_dump of backuptest.
	pgDump string
}

// setup starts a migrated PostgreSQL, and writes the pg_dump of backuptest.
func setup(t *testing.T) dumpSetup {
	t.Helper()
	s := dumpSetup{password: rand.Text(), inbox: t.TempDir(), tmp: t.TempDir(), log: t.TempDir()}
	s.db = databasetest.StartMigrated(t, s.password)
	s.db.Host = backuptest.DockerHost
	t.Setenv("TMPDIR", s.tmp)
	s.pgDump = backuptest.PGDump(t, s.tmp, s.log)
	return s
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
		"-v", inbox+":"+inbox+":ro", backuptest.Image,
		"pg_restore", "--list", filepath.Join(inbox, DumpName)).CombinedOutput()
	if err != nil {
		t.Fatalf("pg_restore --list: %v\n%s", err, out)
	}
	return string(out)
}

func TestDump_TwoRunsLeaveOneCompleteDump(t *testing.T) {
	s := setup(t)
	for run := 1; run <= 2; run++ {
		if err := Dump(t.Context(), s.pgDump, s.db, s.inbox); err != nil {
			t.Fatalf("run %d: Dump = %v, want nil", run, err)
		}
		if got := names(t, s.inbox); !slices.Equal(got, []string{DumpName}) {
			t.Errorf("run %d: inbox holds %q, want only %s", run, got, DumpName)
		}
	}
	info, err := os.Stat(filepath.Join(s.inbox, DumpName))
	if err != nil {
		t.Fatal(err)
	}
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Errorf("mode of the dump = %o, want 600", mode)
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
	if err := Dump(t.Context(), s.pgDump, s.db, s.inbox); err != nil {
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
	if err := Dump(t.Context(), s.pgDump, s.db, s.inbox); err != nil {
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
	err := Dump(t.Context(), s.pgDump, s.db, s.inbox)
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
	if err := Dump(t.Context(), s.pgDump, s.db, s.inbox); err != nil {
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
	err := Dump(t.Context(), "/missing/pg_dump", db, inbox)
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

func TestDump_RefusesSecondRun(t *testing.T) {
	inbox := t.TempDir()
	unlock, err := lock(inbox)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	db := config.Database{SSLMode: "disable", PasswordFile: databasetest.WritePasswordFile(t, "made-up\n")}
	if err := Dump(t.Context(), "/missing/pg_dump", db, inbox); !errors.Is(err, ErrBusy) {
		t.Errorf("Dump while another run holds the inbox = %v, want ErrBusy", err)
	}
	if got := names(t, inbox); len(got) != 0 {
		t.Errorf("inbox holds %q, want nothing", got)
	}
}

func TestDump_RefusesVerifyCA(t *testing.T) {
	inbox := t.TempDir()
	db := config.Database{SSLMode: "verify-ca", PasswordFile: databasetest.WritePasswordFile(t, "made-up\n")}
	err := Dump(t.Context(), "/missing/pg_dump", db, inbox)
	if err == nil || !strings.Contains(err.Error(), "verify-ca") {
		t.Errorf("Dump with verify-ca = %v, want an error that names verify-ca", err)
	}
	if got := names(t, inbox); len(got) != 0 {
		t.Errorf("inbox holds %q, want nothing", got)
	}
}

func TestPGDumpEnv(t *testing.T) {
	for _, tt := range []struct {
		sslMode string
		want    []string
	}{
		{"disable", []string{"PGPASSFILE=/t/pgpass", "PGSSLMODE=disable", "PGCONNECT_TIMEOUT=10"}},
		{"verify-full", []string{"PGPASSFILE=/t/pgpass", "PGSSLMODE=verify-full", "PGCONNECT_TIMEOUT=10", "PGSSLROOTCERT=system"}},
	} {
		if got := pgDumpEnv(tt.sslMode, "/t/pgpass"); !slices.Equal(got, tt.want) {
			t.Errorf("pgDumpEnv(%q) = %q, want %q", tt.sslMode, got, tt.want)
		}
	}
}
