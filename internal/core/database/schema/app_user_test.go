package schema_test

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"io/fs"
	"path"
	"regexp"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/mkuri/p-switch/internal/core/config"
	"github.com/mkuri/p-switch/internal/core/database"
	"github.com/mkuri/p-switch/internal/core/database/databasetest"
	"github.com/mkuri/p-switch/internal/core/database/schema"
)

// appUser is the database user of web and worker.
const appUser = "p_switch_app"

// openAs opens db and closes it when the test ends.
func openAs(t *testing.T, cfg config.Database) (*sql.DB, context.Context) {
	t.Helper()
	db, err := database.Open(cfg, timeout)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	ctx, cancel := context.WithTimeout(t.Context(), timeout)
	t.Cleanup(cancel)
	return db, ctx
}

// startWithAppUser starts a migrated PostgreSQL, and opens it as the user that
// owns the tables and as the database user of web and worker.
func startWithAppUser(t *testing.T) (owner, app *sql.DB, ctx context.Context) {
	t.Helper()
	ownerCfg := databasetest.StartMigrated(t, rand.Text())
	owner, ctx = openAs(t, ownerCfg)
	app, _ = openAs(t, databasetest.AppUser(t, ownerCfg, rand.Text()))
	return owner, app, ctx
}

// queryNames returns the first column of the rows of query, as text.
func queryNames(t *testing.T, ctx context.Context, db *sql.DB, query string) []string {
	t.Helper()
	rows, err := db.QueryContext(ctx, query)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		names = append(names, name)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return names
}

// wantRefused fails the test unless err is the error of a missing privilege.
func wantRefused(t *testing.T, statement string, err error) {
	t.Helper()
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "42501" {
		t.Errorf("%s = %v, want the error 42501 (insufficient privilege)", statement, err)
	}
}

// useEveryRight runs SELECT, INSERT, UPDATE, and DELETE on table as db. The
// statements change no row, but PostgreSQL checks the privileges of each.
func useEveryRight(t *testing.T, ctx context.Context, db *sql.DB, table string) {
	t.Helper()
	ident := pgx.Identifier{"public", table}.Sanitize()
	// UPDATE needs a column. An identity column takes only DEFAULT, so the
	// first column that is not one is enough.
	var column string
	if err := db.QueryRowContext(ctx, `SELECT attname FROM pg_attribute
		WHERE attrelid = $1::regclass AND attnum > 0 AND NOT attisdropped
			AND attidentity = '' AND attgenerated = ''
		ORDER BY attnum LIMIT 1`, ident).Scan(&column); err != nil {
		t.Fatal(err)
	}
	c := pgx.Identifier{column}.Sanitize()
	for _, statement := range []string{
		"SELECT * FROM " + ident + " LIMIT 0",
		"INSERT INTO " + ident + " OVERRIDING SYSTEM VALUE SELECT * FROM " + ident + " WHERE false",
		"UPDATE " + ident + " SET " + c + " = " + c + " WHERE false",
		"DELETE FROM " + ident + " WHERE false",
	} {
		if _, err := db.ExecContext(ctx, statement); err != nil {
			t.Errorf("%s = %v, want nil", statement, err)
		}
	}
}

func TestAppUser_ReadsAndWritesEveryTable(t *testing.T) {
	owner, app, ctx := startWithAppUser(t)

	tables := queryNames(t, ctx, owner, `SELECT tablename FROM pg_tables
		WHERE schemaname = 'public' ORDER BY tablename`)
	if len(tables) == 0 {
		t.Fatal("no table in the schema public")
	}
	for _, table := range tables {
		t.Run(table, func(t *testing.T) { useEveryRight(t, ctx, app, table) })
	}

	sequences := queryNames(t, ctx, owner, `SELECT sequencename FROM pg_sequences
		WHERE schemaname = 'public' ORDER BY sequencename`)
	if len(sequences) == 0 {
		t.Fatal("no sequence in the schema public")
	}
	for _, sequence := range sequences {
		t.Run(sequence, func(t *testing.T) {
			ident := pgx.Identifier{"public", sequence}.Sanitize()
			if _, err := app.ExecContext(ctx, `SELECT nextval($1::regclass)`, ident); err != nil {
				t.Errorf("nextval(%s) = %v, want nil", ident, err)
			}
			if _, err := app.ExecContext(ctx, "SELECT last_value FROM "+ident); err != nil {
				t.Errorf("SELECT last_value FROM %s = %v, want nil", ident, err)
			}
		})
	}

	// One table end to end, with a row that takes its id from a sequence.
	var id int64
	if err := app.QueryRowContext(ctx, `INSERT INTO accounts (name, update_method)
		VALUES ('Example Bank', 'manual') RETURNING id`).Scan(&id); err != nil {
		t.Fatalf("insert = %v, want nil", err)
	}
	if _, err := app.ExecContext(ctx, `UPDATE accounts SET in_use = false WHERE id = $1`, id); err != nil {
		t.Fatalf("update = %v, want nil", err)
	}
	var inUse bool
	if err := app.QueryRowContext(ctx, `SELECT in_use FROM accounts WHERE id = $1`, id).Scan(&inUse); err != nil {
		t.Fatalf("select = %v, want nil", err)
	}
	if inUse {
		t.Error("in_use = true after the update, want false")
	}
	if _, err := app.ExecContext(ctx, `DELETE FROM accounts WHERE id = $1`, id); err != nil {
		t.Fatalf("delete = %v, want nil", err)
	}
}

func TestAppUser_CannotChangeTables(t *testing.T) {
	owner, app, ctx := startWithAppUser(t)

	for _, statement := range []string{
		`DROP TABLE accounts`,
		`ALTER TABLE accounts ADD COLUMN example text`,
		`CREATE TABLE example (id bigint)`,
	} {
		_, err := app.ExecContext(ctx, statement)
		wantRefused(t, statement, err)
	}
	var columns int
	if err := owner.QueryRowContext(ctx, `SELECT count(*) FROM information_schema.columns
		WHERE table_schema = 'public' AND table_name = 'accounts' AND column_name = 'example'`).Scan(&columns); err != nil {
		t.Fatal(err)
	}
	if columns != 0 {
		t.Error("accounts has the column example, want no change of the table")
	}
}

func TestAppUser_IsNoSuperuserAndOwnsNoTable(t *testing.T) {
	owner, _ := openAs(t, databasetest.StartMigrated(t, rand.Text()))
	ctx := t.Context()

	var super, createDB, createRole, login, hasPassword bool
	if err := owner.QueryRowContext(ctx, `SELECT rolsuper, rolcreatedb, rolcreaterole,
		rolcanlogin, rolpassword IS NOT NULL FROM pg_authid WHERE rolname = $1`, appUser).Scan(
		&super, &createDB, &createRole, &login, &hasPassword); err != nil {
		t.Fatal(err)
	}
	if super || createDB || createRole || !login {
		t.Errorf("superuser, createdb, createrole, login = %t, %t, %t, %t, want false, false, false, true",
			super, createDB, createRole, login)
	}
	if hasPassword {
		t.Error("the user has a password after the migrations, want none")
	}

	owned := queryNames(t, ctx, owner, `SELECT c.oid::regclass::text FROM pg_class AS c
		JOIN pg_roles AS r ON r.oid = c.relowner WHERE r.rolname = '`+appUser+`'`)
	if len(owned) != 0 {
		t.Errorf("the user owns %q, want nothing", owned)
	}
}

func TestAppUser_GetsTheRightsOnLaterTables(t *testing.T) {
	owner, app, ctx := startWithAppUser(t)

	if _, err := owner.ExecContext(ctx, `CREATE TABLE example_later (
		id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY, name text NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	useEveryRight(t, ctx, app, "example_later")
	var id int64
	if err := app.QueryRowContext(ctx, `INSERT INTO example_later (name)
		VALUES ('example') RETURNING id`).Scan(&id); err != nil {
		t.Fatalf("insert = %v, want nil", err)
	}
	if _, err := app.ExecContext(ctx, `DELETE FROM example_later WHERE id = $1`, id); err != nil {
		t.Fatalf("delete = %v, want nil", err)
	}
	_, err := app.ExecContext(ctx, `DROP TABLE example_later`)
	wantRefused(t, "DROP TABLE example_later", err)
}

// TestAppUserMigration_RunsTwiceOnOneServer applies the migrations to a second
// database of the same server, where the role exists already, and applies the
// migration of the role again.
func TestAppUserMigration_RunsTwiceOnOneServer(t *testing.T) {
	first := databasetest.StartMigrated(t, rand.Text())
	databasetest.Exec(t, first, `CREATE DATABASE p_switch_second`)
	second := first
	second.Name = "p_switch_second"
	databasetest.Migrate(t, second)

	files, err := fs.Glob(schema.Migrations, "migrations/*_app_user.sql")
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 {
		t.Fatalf("migration files of the role = %q, want one", files)
	}
	content, err := fs.ReadFile(schema.Migrations, files[0])
	if err != nil {
		t.Fatal(err)
	}
	databasetest.Exec(t, first, string(content))

	if regexp.MustCompile(`(?i)password\s+'`).Match(content) {
		t.Errorf("%s sets a password, want none", path.Base(files[0]))
	}
	for _, cfg := range []config.Database{first, second} {
		app, ctx := openAs(t, databasetest.AppUser(t, cfg, rand.Text()))
		useEveryRight(t, ctx, app, "accounts")
	}
}
