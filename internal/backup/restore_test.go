package backup

import (
	"crypto/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mkuri/p-switch/internal/backup/backuptest"
	"github.com/mkuri/p-switch/internal/core/config"
	"github.com/mkuri/p-switch/internal/core/database"
	"github.com/mkuri/p-switch/internal/core/database/databasetest"
)

// restoreProcedure is the procedure of the restore. Its steps 2 and 3 run the
// commands of createAppRole and restoreDump in the container of PostgreSQL.
const restoreProcedure = "../../docs/ja/operations/restore.md"

// createAppRole creates the database user of web and worker without a
// password, before the restore gives it its rights.
var createAppRole = []string{"psql", "--username=p_switch", "--dbname=p_switch",
	"--set=ON_ERROR_STOP=1", "--command=CREATE ROLE p_switch_app LOGIN"}

// restoreDump restores the dump from its input, as the user that owns the
// tables.
var restoreDump = []string{"pg_restore", "--no-owner", "--exit-on-error",
	"--single-transaction", "--username=p_switch", "--dbname=p_switch"}

// fillEveryTable holds made-up rows for every table of the schema.
const fillEveryTable = `
INSERT INTO accounts (name, update_method, in_use) VALUES
	('Example Bank', 'manual', true),
	('Example Exchange', 'automatic', false);
INSERT INTO asset_definitions (name, code, kind, price_method, price_currency, is_estimate) VALUES
	('Example Yen', 'JPY', 'cash', 'fixed', 'JPY', false);
INSERT INTO asset_definitions (name, code, kind, price_method, price_currency, price_source,
	is_estimate, price_unit_size) VALUES
	('Example Fund', 'EXF', 'mixed', 'source', 'JPY', 'mufg_fund_api', false, 10000);
INSERT INTO asset_definitions (name, code, kind, price_method, estimate_base_id,
	estimate_coefficient, estimate_coefficient_changed_on, is_estimate) VALUES
	('Example Estimate', 'EXE', 'stock', 'estimate',
		(SELECT id FROM asset_definitions WHERE code = 'EXF'), 1.25, '2026-01-05', true);
INSERT INTO holding_records (account_id, asset_definition_id, held_on, quantity, record_method, recorded_at)
	SELECT a.id, d.id, '2026-01-05', 12.3456789, 'manual', '2026-01-05 09:30:00+09'
	FROM accounts AS a, asset_definitions AS d;
INSERT INTO prices (asset_definition_id, priced_on, value, currency, record_method, source, recorded_at) VALUES
	((SELECT id FROM asset_definitions WHERE code = 'EXF'), '2026-01-05', 12345.6789, 'JPY',
		'automatic', 'Example Source', '2026-01-05 18:00:00+09');
INSERT INTO prices (asset_definition_id, priced_on, value, currency, record_method,
	estimate_base_id, estimate_coefficient, recorded_at) VALUES
	((SELECT id FROM asset_definitions WHERE code = 'EXE'), '2026-01-05', 15432.098625, 'JPY',
		'automatic', (SELECT id FROM asset_definitions WHERE code = 'EXF'), 1.25, '2026-01-05 18:00:00+09');
INSERT INTO prices (target_currency, priced_on, value, currency, record_method, recorded_at) VALUES
	('USD', '2026-01-05', 150.25, 'JPY', 'manual', '2026-01-05 18:00:00+09');
INSERT INTO job_runs (job_name, started_at, ended_at, result, failure_reason, failure_reason_external) VALUES
	('example-job', '2026-01-05 02:30:00+09', '2026-01-05 02:31:00+09', 'success', NULL, NULL),
	('example-job', '2026-01-06 02:30:00+09', '2026-01-06 02:31:00+09', 'failure',
		'made-up reason', 'made-up external reason');
`

// addRevisions creates the table in which Atlas records the applied
// migrations, with one made-up row, and gives the database user of web and
// worker the right to read it, as migrate does.
func addRevisions(t *testing.T, owner config.Database) {
	t.Helper()
	databasetest.Exec(t, owner, "CREATE SCHEMA "+database.RevisionsSchema+";\n"+
		"CREATE TABLE "+database.RevisionsSchema+".atlas_schema_revisions (version text PRIMARY KEY);\n"+
		"INSERT INTO "+database.RevisionsSchema+".atlas_schema_revisions VALUES ('20260101000000')")
	conn, err := database.Open(owner, 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := database.GrantRead(t.Context(), conn, database.RevisionsSchema, "p_switch_app"); err != nil {
		t.Fatal(err)
	}
}

// contents returns the rows of every table and the value of every sequence of
// every schema of db other than the system schemas, as text, by the
// qualified name of the table or sequence.
func contents(t *testing.T, db config.Database) map[string]string {
	t.Helper()
	conn, err := database.Open(db, 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	ctx := t.Context()
	got := map[string]string{}
	rows, err := conn.QueryContext(ctx, `SELECT schemaname, tablename, 'table' FROM pg_tables
		WHERE schemaname <> 'information_schema' AND schemaname NOT LIKE 'pg\_%'
		UNION ALL SELECT schemaname, sequencename, 'sequence' FROM pg_sequences
		WHERE schemaname <> 'information_schema' AND schemaname NOT LIKE 'pg\_%'`)
	if err != nil {
		t.Fatal(err)
	}
	type relation struct{ schema, name, kind string }
	var relations []relation
	for rows.Next() {
		var r relation
		if err := rows.Scan(&r.schema, &r.name, &r.kind); err != nil {
			t.Fatal(err)
		}
		relations = append(relations, r)
	}
	if err := rows.Close(); err != nil {
		t.Fatal(err)
	}
	for _, r := range relations {
		ident := pgx.Identifier{r.schema, r.name}.Sanitize()
		query := `SELECT coalesce(string_agg(r::text, E'\n' ORDER BY r::text), '') FROM ` + ident + ` AS r`
		if r.kind == "sequence" {
			query = `SELECT last_value::text || ' ' || is_called::text FROM ` + ident
		}
		var text string
		if err := conn.QueryRowContext(ctx, query).Scan(&text); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
		got[r.kind+" "+r.schema+"."+r.name] = text
	}
	return got
}

// runIn runs the command args in the container id of PostgreSQL, with the
// file at input as its input when input is not empty.
func runIn(t *testing.T, id, input string, args []string) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "docker", append([]string{"exec", "-i", id}, args...)...)
	if input != "" {
		f, err := os.Open(input)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		cmd.Stdin = f
	}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%s: %v\n%s", strings.Join(args, " "), err, out)
	}
}

func TestRestore_GivesTheSameRowsAndTheRights(t *testing.T) {
	// The database of the dump, with made-up rows in every table.
	owner := databasetest.StartMigratedOwner(t, rand.Text())
	databasetest.Exec(t, owner, fillEveryTable)
	addRevisions(t, owner)
	want := contents(t, owner)
	if _, ok := want["table "+database.RevisionsSchema+".atlas_schema_revisions"]; !ok {
		t.Fatal("no table of the revisions of Atlas before the dump")
	}
	for name, text := range want {
		if strings.HasPrefix(name, "table ") && text == "" {
			t.Errorf("%s has no row before the dump, want made-up rows", name)
		}
	}

	app := databasetest.AppUser(t, owner, rand.Text())
	app.Host = backuptest.DockerHost
	tmp, inbox := t.TempDir(), t.TempDir()
	t.Setenv("TMPDIR", tmp)
	if err := Dump(t.Context(), backuptest.PGDump(t, tmp, t.TempDir()), app, inbox); err != nil {
		t.Fatal(err)
	}

	// Step 1 of the procedure: an empty PostgreSQL. Steps 2 and 3: the role
	// without a password, and the restore as the owner.
	ctr, restored := databasetest.StartContainer(t, rand.Text())
	runIn(t, ctr.GetContainerID(), "", createAppRole)
	runIn(t, ctr.GetContainerID(), filepath.Join(inbox, DumpName), restoreDump)

	got := contents(t, restored)
	for name, text := range want {
		if got[name] != text {
			t.Errorf("%s after the restore:\n%s\nwant:\n%s", name, got[name], text)
		}
	}
	for name := range got {
		if _, ok := want[name]; !ok {
			t.Errorf("%s exists only after the restore", name)
		}
	}

	// Step 4 sets the password, as migrate does. The rights of the dump
	// reach the tables and the default privileges.
	restoredApp := databasetest.AppUser(t, restored, rand.Text())
	databasetest.Exec(t, restored, `CREATE TABLE example_later (
		id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY, name text NOT NULL)`)
	databasetest.Exec(t, restoredApp, `
		INSERT INTO accounts (name, update_method) VALUES ('Example Broker', 'manual');
		UPDATE accounts SET in_use = false WHERE name = 'Example Broker';
		DELETE FROM accounts WHERE name = 'Example Broker';
		INSERT INTO example_later (name) VALUES ('example');
		UPDATE example_later SET name = 'example 2';
		SELECT count(*) FROM example_later;
		DELETE FROM example_later;`)
	// The next daily dump reads every table and sequence as the database
	// user of web and worker, the later table and the revisions included.
	restoredApp.Host = backuptest.DockerHost
	if err := Dump(t.Context(), backuptest.PGDump(t, tmp, t.TempDir()), restoredApp, t.TempDir()); err != nil {
		t.Errorf("dump as p_switch_app after the restore = %v, want nil", err)
	}
}

func TestRestoreProcedure_UsesTheCommandsOfTheTest(t *testing.T) {
	data, err := os.ReadFile(restoreProcedure)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(data), "\n")
	// The shell of the procedure needs quotes around the statement.
	role := strings.Replace(strings.Join(createAppRole, " "), "--command=", "--command='", 1) + "'"
	// Cases 1 and 2 hold the commands; case 3 refers to case 1.
	for _, want := range []string{
		"compose exec -T postgres " + role,
		"compose exec -T postgres " + strings.Join(restoreDump, " ") + ` < "$dump"`,
	} {
		count := 0
		for _, line := range lines {
			if line == want {
				count++
			}
		}
		if count != 2 {
			t.Errorf("%s holds this line %d times, want 2 (cases 1 and 2):\n%s", restoreProcedure, count, want)
		}
	}
}
