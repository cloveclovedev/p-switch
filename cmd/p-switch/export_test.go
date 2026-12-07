package main

import (
	"errors"
	"io"
	"net"
	"os"
	"strings"
	"testing"
)

// runExportCommand runs the subcommand export with the settings file at path.
func runExportCommand(t *testing.T, path string) error {
	t.Helper()
	return run(t.Context(), []string{"export", "-config", path}, io.Discard, func(string) (net.Listener, error) {
		return nil, errors.New("listen must not be called")
	})
}

func TestRun_ExportRejectsMissingInbox(t *testing.T) {
	path := writeConfig(t, "[http]\naddress = \":8080\"\n"+databaseConfig)
	err := runExportCommand(t, path)
	if err == nil || !strings.Contains(err.Error(), "backup.inbox_dir is empty") || !strings.Contains(err.Error(), path) {
		t.Errorf("run export = %v, want the empty backup.inbox_dir of %s", err, path)
	}
	if code := exitCode(err); code != 1 {
		t.Errorf("exit code = %d, want 1", code)
	}
}

func TestRun_ExportFailsWithoutPasswordFile(t *testing.T) {
	inbox := t.TempDir()
	t.Setenv("P_SWITCH_BACKUP_INBOX_DIR", inbox)
	path := writeConfig(t, "[http]\naddress = \":8080\"\n"+databaseConfig)
	err := runExportCommand(t, path)
	if err == nil || !strings.Contains(err.Error(), "read the password file") {
		t.Errorf("run export = %v, want the error of the password file", err)
	}
	if code := exitCode(err); code != 1 {
		t.Errorf("exit code = %d, want 1", code)
	}
	entries, err := os.ReadDir(inbox)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("inbox holds %d files, want none", len(entries))
	}
}

func TestRun_UsageNamesExport(t *testing.T) {
	if !strings.Contains(usage, "  export ") {
		t.Errorf("usage = %q, want the subcommand export", usage)
	}
}
