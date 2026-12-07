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

// pgDumpCommand is the pg_dump that Dump runs. The image keeps it in
// /usr/bin. The tests replace it with a pg_dump in a container.
var pgDumpCommand = "/usr/bin/pg_dump"

// stopLimit is how long Dump waits for pg_dump after it sends SIGTERM to
// pg_dump.
const stopLimit = 5 * time.Second

// Dump writes one complete dump of the database of db into the directory
// inbox, as the user of db. pg_dump writes inbox/p-switch.dump.partial, and a
// rename then replaces inbox/p-switch.dump. Dump first removes a .partial of
// an earlier run. A failed run removes its .partial and keeps the earlier
// dump. The password reaches pg_dump only through a pass file in a new
// temporary directory, which Dump removes before it returns.
func Dump(ctx context.Context, db config.Database, inbox string) (err error) {
	password, err := database.ReadPassword(db.PasswordFile)
	if err != nil {
		return err
	}
	if strings.ContainsAny(password, "\r\n") {
		// The pass file has one entry on each line.
		return fmt.Errorf("password file %s holds a line break inside the password", db.PasswordFile)
	}
	partial := filepath.Join(inbox, partialName)
	if err := os.Remove(partial); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("remove the dump of an earlier run: %w", err)
	}
	dir, err := os.MkdirTemp("", "p-switch-backup-")
	if err != nil {
		return fmt.Errorf("create the temporary directory: %w", err)
	}
	defer func() {
		if removeErr := os.RemoveAll(dir); removeErr != nil {
			err = errors.Join(err, fmt.Errorf("remove the temporary directory: %w", removeErr))
		}
	}()
	passFile := filepath.Join(dir, "pgpass")
	if err := os.WriteFile(passFile, []byte(passFileLine(password)), 0o600); err != nil {
		return fmt.Errorf("write the pass file: %w", err)
	}

	if err := runPGDump(ctx, db, passFile, partial); err != nil {
		if removeErr := os.Remove(partial); removeErr != nil && !errors.Is(removeErr, fs.ErrNotExist) {
			err = errors.Join(err, fmt.Errorf("remove the unfinished dump: %w", removeErr))
		}
		return err
	}
	if err := syncFile(partial); err != nil {
		os.Remove(partial)
		return err
	}
	if err := os.Rename(partial, filepath.Join(inbox, DumpName)); err != nil {
		os.Remove(partial)
		return fmt.Errorf("rename the dump: %w", err)
	}
	return syncFile(inbox)
}

// passFileLine returns the entry of the pass file that gives password to any
// host, port, database, and user. The pass file serves one run of pg_dump
// only.
func passFileLine(password string) string {
	escaped := strings.NewReplacer(`\`, `\\`, `:`, `\:`).Replace(password)
	return "*:*:*:*:" + escaped + "\n"
}

// runPGDump runs pg_dump in the custom format with no compression, and
// writes the dump to file. pg_dump gets only the environment variables of the
// pass file and the SSL mode, so that no variable of this process reaches it.
func runPGDump(ctx context.Context, db config.Database, passFile, file string) error {
	cmd := exec.CommandContext(ctx, pgDumpCommand,
		"--format=custom",
		"--compress=0",
		"--no-password",
		"--host", db.Host,
		"--port", strconv.Itoa(db.Port),
		"--username", db.User,
		"--dbname", db.Name,
		"--file", file,
	)
	cmd.Env = []string{
		"PGPASSFILE=" + passFile,
		"PGSSLMODE=" + db.SSLMode,
	}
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
