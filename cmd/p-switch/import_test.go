package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mkuri/p-switch/internal/core/database"
	"github.com/mkuri/p-switch/internal/core/database/databasetest"
)

// importDump is the made-up dump of the tests. Its quantity records hold
// the accounts Example Bank and Old Sample Broker, and the codes AAA and BBB.
const importDump = "testdata/import.sql"

// runImportCommand runs the subcommand import with args after the settings
// file at path, and returns the text on stdout and the error.
func runImportCommand(t *testing.T, path string, args ...string) (string, error) {
	t.Helper()
	var stdout bytes.Buffer
	err := run(t.Context(), append([]string{"import", "-config", path}, args...), &stdout, &bytes.Buffer{}, func(string) (net.Listener, error) {
		return nil, errors.New("listen must not be called")
	})
	return stdout.String(), err
}

func writeFile(t *testing.T, name, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func countRows(t *testing.T, db *sql.DB, query string, args ...any) int {
	t.Helper()
	var n int
	if err := db.QueryRowContext(t.Context(), query, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func insertID(t *testing.T, db *sql.DB, query string, args ...any) int64 {
	t.Helper()
	var id int64
	if err := db.QueryRowContext(t.Context(), query, args...).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

// wantNothingSaved fails the test when the database holds a holding record
// or a price.
func wantNothingSaved(t *testing.T, db *sql.DB) {
	t.Helper()
	if n := countRows(t, db, `SELECT count(*) FROM holding_records`) + countRows(t, db, `SELECT count(*) FROM prices`); n != 0 {
		t.Errorf("the database holds %d holding records and prices, want none", n)
	}
}

// wantDetailsOnStdout fails the test when err is not errImportDetails, or
// when err names a value of the dump.
func wantDetailsOnStdout(t *testing.T, err error) {
	t.Helper()
	if !errors.Is(err, errImportDetails) {
		t.Fatalf("run import = %v, want errImportDetails", err)
	}
	if code := exitCode(err); code != 1 {
		t.Errorf("exit code = %d, want 1", code)
	}
	for _, value := range []string{"Example", "Sample", "AAA", "BBB", "2024"} {
		if strings.Contains(err.Error(), value) {
			t.Errorf("error %q holds %q, want no value of the dump", err, value)
		}
	}
}

func TestRun_Import(t *testing.T) {
	cfg := databasetest.StartMigrated(t, rand.Text())
	db, err := database.Open(cfg, timeout)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	path := writeDatabaseConfig(t, cfg)
	accounts := map[string]int64{}
	for _, name := range []string{"Example Bank", "Sample Broker"} {
		accounts[name] = insertID(t, db, `INSERT INTO accounts (name, update_method) VALUES ($1, 'manual') RETURNING id`, name)
	}
	insertID(t, db, `INSERT INTO asset_definitions (name, code, kind, price_method, price_currency, is_estimate)
		VALUES ('Example Fund', 'AAA', 'mixed', 'manual', 'JPY', false) RETURNING id`)
	renames := writeFile(t, "accounts.toml", "[accounts]\n\"Old Sample Broker\" = \"Sample Broker\"\n")

	t.Run("a file that is no such dump", func(t *testing.T) {
		stdout, err := runImportCommand(t, path, writeFile(t, "notes.txt", "made-up notes\n"))
		wantDetailsOnStdout(t, err)
		if !strings.Contains(stdout, "Import saved nothing: read the dump") {
			t.Errorf("stdout = %q, want the error of the dump", stdout)
		}
		wantNothingSaved(t, db)
	})

	t.Run("an unmatched code", func(t *testing.T) {
		stdout, err := runImportCommand(t, path, "-accounts", renames, importDump)
		wantDetailsOnStdout(t, err)
		if !strings.Contains(stdout, "Codes that match no asset definition (add the asset definition):\n  BBB\n") {
			t.Errorf("stdout = %q, want the unmatched code BBB", stdout)
		}
		wantNothingSaved(t, db)
	})

	insertID(t, db, `INSERT INTO asset_definitions (name, code, kind, price_method, is_estimate)
		VALUES ('Example Coin', 'BBB', 'crypto', 'exchange', false) RETURNING id`)

	t.Run("a renamed account without the file of -accounts", func(t *testing.T) {
		stdout, err := runImportCommand(t, path, importDump)
		wantDetailsOnStdout(t, err)
		if !strings.Contains(stdout, "Accounts that match no account (add the account, or a line to the file of -accounts):\n  Old Sample Broker\n") {
			t.Errorf("stdout = %q, want the unmatched account Old Sample Broker", stdout)
		}
		wantNothingSaved(t, db)
	})

	t.Run("the report", func(t *testing.T) {
		stdout, err := runImportCommand(t, path, "-accounts", renames, importDump)
		if err != nil {
			t.Fatalf("run import = %v, want nil; stdout = %q", err, stdout)
		}
		holdings := countRows(t, db, `SELECT count(*) FROM holding_records WHERE record_method = 'import'`)
		prices := countRows(t, db, `SELECT count(*) FROM prices WHERE record_method = 'import' AND asset_definition_id IS NOT NULL`)
		rates := countRows(t, db, `SELECT count(*) FROM prices WHERE record_method = 'import' AND target_currency = 'USD'`)
		if holdings != 3 || prices != 3 || rates != 1 {
			t.Errorf("the database holds %d holding records, %d prices, and %d rates, want 3, 3, and 1", holdings, prices, rates)
		}
		for _, want := range []string{
			fmt.Sprintf("  holding records: %d\n", holdings),
			fmt.Sprintf("  prices of assets: %d\n", prices),
			fmt.Sprintf("  rates of the US dollar: %d\n", rates),
			"  oldest date: 2024-01-05\n",
			"  newest date: 2024-01-12\n",
			"  price rows with a fixed source: 1\n",
			"  skipped price records: 1\n    2024-01-05T12:00:00+09:00 ZZZ: unmatched code\n",
			"Weekly totals (difference = total of p-switch - past total, in yen): 2\n  2024-01-05 past 1010000, p-switch 1010000, difference 0\n",
		} {
			if !strings.Contains(stdout, want) {
				t.Errorf("stdout = %q, want %q", stdout, want)
			}
		}
		if n := countRows(t, db, `SELECT count(*) FROM holding_records WHERE account_id = $1`, accounts["Sample Broker"]); n != 1 {
			t.Errorf("Sample Broker has %d holding records, want 1 through the file of -accounts", n)
		}
	})
}

func TestRun_ImportRejectsWrongRenameFile(t *testing.T) {
	for _, tt := range []struct {
		name, content, want string
	}{
		{"unknown table", "[acounts]\n\"Old Sample Broker\" = \"Sample Broker\"\n", "unknown key"},
		{"empty display name", "[accounts]\n\"Old Sample Broker\" = \"\"\n", "is empty"},
		{"no TOML", "[accounts\n", "read the file of -accounts"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			path := writeConfig(t, "[http]\naddress = \":8080\"\n"+databaseConfig)
			stdout, err := runImportCommand(t, path, "-accounts", writeFile(t, "accounts.toml", tt.content), importDump)
			wantDetailsOnStdout(t, err)
			if !strings.Contains(stdout, tt.want) {
				t.Errorf("stdout = %q, want %q", stdout, tt.want)
			}
		})
	}
}

func TestRun_ImportWrongArgumentsPrintUsage(t *testing.T) {
	path := writeConfig(t, "[http]\naddress = \":8080\"\n"+databaseConfig)
	for _, args := range [][]string{{"import"}, {"import", "-config", path}, {"import", "-config", path, "a.sql", "b.sql"}, {"export", "-accounts", "accounts.toml"}} {
		var stderr bytes.Buffer
		err := run(t.Context(), args, &bytes.Buffer{}, &stderr, nil)
		if !errors.Is(err, errUsage) {
			t.Errorf("run(%q) = %v, want errUsage", args, err)
		}
		if !strings.Contains(stderr.String(), "Usage: p-switch") {
			t.Errorf("run(%q) printed %q, want the usage", args, stderr.String())
		}
	}
}

func TestRun_UsageNamesImport(t *testing.T) {
	if !strings.Contains(usage, "  import ") || !strings.Contains(usage, "-accounts <path>") {
		t.Errorf("usage = %q, want the subcommand import and its flag -accounts", usage)
	}
}

func TestJobList_HoldsNoImport(t *testing.T) {
	none := func(context.Context) error { return nil }
	for _, j := range jobList(none, none, none, none) {
		if strings.Contains(j.Name, "import") {
			t.Errorf("worker has the job %s, want no job of the import", j.Name)
		}
	}
}

// failingWriter fails every write, as a closed pipe does.
type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("closed pipe") }

func TestPrintDetails_ReturnsTheErrorOfTheWrite(t *testing.T) {
	err := printDetails(failingWriter{}, "Import saved nothing", errors.New("made-up problem"))
	if !errors.Is(err, errImportDetails) || !strings.Contains(err.Error(), "write the details: closed pipe") {
		t.Errorf("printDetails = %v, want errImportDetails and the error of the write", err)
	}
}
