// Package backup writes the dump of the database into the backup inbox.
package backup

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/mkuri/p-switch/internal/core/config"
	"github.com/mkuri/p-switch/internal/core/database"
)

// DumpName is the fixed name of the dump in the inbox.
const DumpName = "p-switch.dump"

// partialName is the name of the dump while pg_dump writes it. The backup of
// the inbox leaves *.partial out.
const partialName = DumpName + ".partial"

// stopLimit is how long Dump waits for pg_dump after it sends SIGTERM to
// pg_dump.
const stopLimit = 5 * time.Second

// connectLimit limits each connect of pg_dump, in seconds, so that a host that
// does not answer cannot stop a run forever.
const connectLimit = "10"

// ErrBusy means that another run of Dump holds the inbox.
var ErrBusy = errors.New("another dump runs in the inbox")

// Dump runs the pg_dump at the path pgDump, and writes one complete dump of
// the database of db into the directory inbox, as the user of db. pg_dump
// writes inbox/p-switch.dump.partial, and a rename then replaces
// inbox/p-switch.dump. Both files have the mode 0600. Dump first removes a
// .partial of an earlier run. A failed run removes its .partial and keeps the
// earlier dump. The password reaches pg_dump only through a pass file in a new
// temporary directory, which Dump removes before it returns. A run holds a
// lock on inbox, and Dump returns ErrBusy while another run holds it.
func Dump(ctx context.Context, pgDump string, db config.Database, inbox string) (err error) {
	if db.SSLMode == "verify-ca" {
		// libpq accepts the roots of the system only with verify-full.
		return errors.New(`database.ssl_mode "verify-ca" has no root certificate for pg_dump, want "verify-full"`)
	}
	password, err := database.ReadPassword(db.PasswordFile)
	if err != nil {
		return err
	}
	if strings.ContainsAny(password, "\r\n") {
		// The pass file has one entry on each line.
		return fmt.Errorf("password file %s holds a line break inside the password", db.PasswordFile)
	}
	unlock, err := lock(inbox)
	if err != nil {
		return err
	}
	defer unlock()
	partial := filepath.Join(inbox, partialName)
	if err := os.Remove(partial); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("remove the dump of an earlier run: %w", err)
	}
	// pg_dump truncates the file and keeps its mode, so the dump is never
	// readable by other users.
	f, err := os.OpenFile(partial, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("create the dump: %w", err)
	}
	if err := f.Close(); err != nil {
		return removePartial(partial, fmt.Errorf("create the dump: %w", err))
	}
	dir, err := os.MkdirTemp("", "p-switch-backup-")
	if err != nil {
		return removePartial(partial, fmt.Errorf("create the temporary directory: %w", err))
	}
	defer func() {
		if removeErr := os.RemoveAll(dir); removeErr != nil {
			err = errors.Join(err, fmt.Errorf("remove the temporary directory: %w", removeErr))
		}
	}()
	passFile := filepath.Join(dir, "pgpass")
	if err := os.WriteFile(passFile, []byte(passFileLine(password)), 0o600); err != nil {
		return removePartial(partial, fmt.Errorf("write the pass file: %w", err))
	}

	if err := runPGDump(ctx, pgDump, db, passFile, partial); err != nil {
		return removePartial(partial, err)
	}
	if err := syncFile(partial); err != nil {
		return removePartial(partial, err)
	}
	if err := os.Rename(partial, filepath.Join(inbox, DumpName)); err != nil {
		return removePartial(partial, fmt.Errorf("rename the dump: %w", err))
	}
	return syncFile(inbox)
}

// lock takes the exclusive lock of the directory inbox without a wait. The
// lock is on the directory itself, so that it puts no file into the inbox,
// and it holds also between containers that mount the same directory.
func lock(inbox string) (unlock func(), err error) {
	dir, err := os.Open(inbox)
	if err != nil {
		return nil, fmt.Errorf("open the inbox: %w", err)
	}
	if err := syscall.Flock(int(dir.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		dir.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, ErrBusy
		}
		return nil, fmt.Errorf("lock the inbox: %w", err)
	}
	// Closing the directory releases the lock.
	return func() { dir.Close() }, nil
}

// removePartial removes the unfinished dump at partial after the failure
// err, and returns err with the failure of the remove.
func removePartial(partial string, err error) error {
	if removeErr := os.Remove(partial); removeErr != nil && !errors.Is(removeErr, fs.ErrNotExist) {
		err = errors.Join(err, fmt.Errorf("remove the unfinished dump: %w", removeErr))
	}
	return err
}

// passFileLine returns the entry of the pass file that gives password to any
// host, port, database, and user. The pass file serves one run of pg_dump
// only.
func passFileLine(password string) string {
	escaped := strings.NewReplacer(`\`, `\\`, `:`, `\:`).Replace(password)
	return "*:*:*:*:" + escaped + "\n"
}

// runPGDump runs the pg_dump at the path pgDump in the custom format with no
// compression, and writes the dump to file.
func runPGDump(ctx context.Context, pgDump string, db config.Database, passFile, file string) error {
	cmd := exec.CommandContext(ctx, pgDump,
		"--format=custom",
		"--compress=0",
		"--no-password",
		"--host", db.Host,
		"--port", strconv.Itoa(db.Port),
		"--username", db.User,
		"--dbname", db.Name,
		"--file", file,
	)
	cmd.Env = pgDumpEnv(db.SSLMode, passFile)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	// The signal reaches pg_dump first; then pg_dump has time to stop by
	// itself.
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = stopLimit
	if err := cmd.Run(); err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return fmt.Errorf("pg_dump: %w: %s", err, msg)
		}
		return fmt.Errorf("pg_dump: %w", err)
	}
	return nil
}

// pgDumpEnv returns the whole environment of pg_dump, so that no variable of
// this process reaches it. With verify-full, libpq checks the certificate of
// the server with the roots of the system, as pgx does for web and worker.
// The default of libpq, ~/.postgresql/root.crt, needs a home directory.
func pgDumpEnv(sslMode, passFile string) []string {
	env := []string{
		"PGPASSFILE=" + passFile,
		"PGSSLMODE=" + sslMode,
		"PGCONNECT_TIMEOUT=" + connectLimit,
	}
	if sslMode == "verify-full" {
		env = append(env, "PGSSLROOTCERT=system")
	}
	return env
}

// syncFile writes the content of the file or directory at path to the disk,
// so that the dump survives a crash after the rename.
func syncFile(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("open %s to sync it: %w", path, err)
	}
	err = f.Sync()
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return fmt.Errorf("sync %s: %w", path, err)
	}
	return nil
}
