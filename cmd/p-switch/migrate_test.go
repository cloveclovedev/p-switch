package main

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/mkuri/p-switch/internal/core/config"
	"github.com/mkuri/p-switch/internal/core/database"
	"github.com/mkuri/p-switch/internal/core/database/databasetest"
)

// fakeAtlas replaces Atlas until the test ends with a script that writes its
// arguments to the returned file and exits with code.
func fakeAtlas(t *testing.T, code int) (argsFile string) {
	t.Helper()
	dir := t.TempDir()
	argsFile = filepath.Join(dir, "args")
	script := filepath.Join(dir, "atlas")
	content := fmt.Sprintf("#!/bin/sh\necho \"$@\" >%q\nexit %d\n", argsFile, code)
	if err := os.WriteFile(script, []byte(content), 0o700); err != nil {
		t.Fatal(err)
	}
	old := atlasCommand
	atlasCommand = script
	t.Cleanup(func() { atlasCommand = old })
	return argsFile
}

// writeMigrateConfig writes a settings file whose database and migrate tables
// name db and the user appUser with the password file appPasswordFile.
func writeMigrateConfig(t *testing.T, db config.Database, appPasswordFile string) string {
	t.Helper()
	content := fmt.Sprintf(`[http]
address = ":8080"

[database]
host = %q
port = %d
name = %q
user = "unused_user"
ssl_mode = "disable"
password_file = "unused_password_file"

[worker]
time_zone = "UTC"

[migrate]
user = %q
password_file = %q
app_user = "p_switch_app"
app_password_file = %q
`, db.Host, db.Port, db.Name, db.User, db.PasswordFile, appPasswordFile)
	path := filepath.Join(t.TempDir(), "p-switch.toml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func runMigrateCommand(t *testing.T, configPath string) error {
	t.Helper()
	return run(t.Context(), []string{"migrate", "-config", configPath}, io.Discard, io.Discard, func(string) (net.Listener, error) {
		return nil, errors.New("listen must not be called")
	})
}

func TestRun_MigrateStopsWhenAtlasFails(t *testing.T) {
	argsFile := fakeAtlas(t, 3)
	// No PostgreSQL listens here, and the password files do not exist, so the
	// steps after Atlas would fail with another error.
	missing := filepath.Join(t.TempDir(), "missing")
	configPath := writeMigrateConfig(t, config.Database{Host: "127.0.0.1", Port: 1, Name: "p_switch", User: "p_switch", PasswordFile: missing}, missing)

	err := runMigrateCommand(t, configPath)
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 3 {
		t.Fatalf("run migrate = %v, want the exit code 3 of Atlas", err)
	}
	if !strings.HasPrefix(err.Error(), "atlas migrate apply: ") {
		t.Errorf("error = %q, want only the error of Atlas", err)
	}
	if code := exitCode(err); code == 0 {
		t.Errorf("exitCode = 0, want another code")
	}
	args, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := strings.TrimSpace(string(args)), "migrate apply --env local"; got != want {
		t.Errorf("arguments of Atlas = %q, want %q", got, want)
	}
}

func TestRun_MigrateRejectsMissingSettings(t *testing.T) {
	argsFile := fakeAtlas(t, 0)
	path := filepath.Join(t.TempDir(), "p-switch.toml")
	if err := os.WriteFile(path, []byte("[http]\naddress = \":8080\"\n"+databaseConfig), 0o600); err != nil {
		t.Fatal(err)
	}
	err := runMigrateCommand(t, path)
	if err == nil || !strings.Contains(err.Error(), "migrate.user is empty") || !strings.Contains(err.Error(), path) {
		t.Errorf("run migrate = %v, want the empty migrate.user of %s", err, path)
	}
	if _, err := os.Stat(argsFile); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("Atlas ran, want no run before the settings are right")
	}
}

func TestRun_MigrateSetsPasswordOfAppUser(t *testing.T) {
	fakeAtlas(t, 0)
	// The fake Atlas applies nothing, so the test applies the migrations and
	// creates the table of the revisions as Atlas does.
	owner := databasetest.StartMigratedOwner(t, rand.Text())
	databasetest.Exec(t, owner, "CREATE SCHEMA atlas_schema_revisions;\n"+
		"CREATE TABLE atlas_schema_revisions.atlas_schema_revisions (version text PRIMARY KEY);\n"+
		"INSERT INTO atlas_schema_revisions.atlas_schema_revisions VALUES ('20260101000000')")
	app := owner
	app.User = "p_switch_app"

	var old string
	for _, password := range []string{rand.Text(), rand.Text()} {
		app.PasswordFile = databasetest.WritePasswordFile(t, password+"\n")
		if err := runMigrateCommand(t, writeMigrateConfig(t, owner, app.PasswordFile)); err != nil {
			t.Fatal(err)
		}
		var version string
		if err := queryRow(t, app, "SELECT version FROM atlas_schema_revisions.atlas_schema_revisions", &version); err != nil {
			t.Errorf("read the revisions as p_switch_app = %v, want nil", err)
		}
		if old != "" {
			// A second run with a new password in the file changes the password.
			wrong := app
			wrong.PasswordFile = databasetest.WritePasswordFile(t, old)
			var pgErr *pgconn.PgError
			if err := queryRow(t, wrong, "SELECT 1", new(int)); !errors.As(err, &pgErr) || pgErr.Code != "28P01" {
				t.Errorf("login with the old password = %v, want a wrong password", err)
			}
		}
		old = password
	}
}

// queryRow runs query as the user of cfg and scans its one row into dest.
func queryRow(t *testing.T, cfg config.Database, query string, dest any) error {
	t.Helper()
	db, err := database.Open(cfg, timeout)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(t.Context(), timeout)
	defer cancel()
	return db.QueryRowContext(ctx, query).Scan(dest)
}

// atlasURL is the form of the address of the database in atlas.hcl.
var atlasURL = regexp.MustCompile(`url\s*=\s*"postgres://([^:@/]+):\$\{local\.postgres_password\}@([^:/]+):([0-9]+)/([^?"]+)`)

// TestAtlasHCL_MatchesSettingsOfMigrate keeps Atlas and the steps after Atlas
// on one database: atlas.hcl fixes its connection, and the steps after Atlas
// read the committed settings file.
func TestAtlasHCL_MatchesSettingsOfMigrate(t *testing.T) {
	for _, name := range []string{"P_SWITCH_DATABASE_HOST", "P_SWITCH_DATABASE_PASSWORD_FILE"} {
		// Setenv restores the value of the developer when the test ends.
		t.Setenv(name, "")
		os.Unsetenv(name)
	}
	cfg, err := config.Load(filepath.Join(root, defaultConfig))
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(root, "atlas.hcl"))
	if err != nil {
		t.Fatal(err)
	}
	hcl := string(data)

	if !strings.Contains(hcl, `env "`+atlasEnv+`"`) {
		t.Errorf("atlas.hcl has no env %q", atlasEnv)
	}
	m := atlasURL.FindStringSubmatch(hcl)
	if m == nil {
		t.Fatalf("atlas.hcl has no url in the form %s", atlasURL)
	}
	got := []string{m[1], m[2], m[3], m[4]}
	want := []string{cfg.Migrate.User, cfg.Database.Host, strconv.Itoa(cfg.Database.Port), cfg.Database.Name}
	if !slices.Equal(got, want) {
		t.Errorf("user, host, port, and database of atlas.hcl = %q, want %q from %s", got, want, defaultConfig)
	}
	if file := `file("` + cfg.Migrate.PasswordFile + `")`; !strings.Contains(hcl, file) {
		t.Errorf("atlas.hcl does not read %s, the migrate.password_file of %s", file, defaultConfig)
	}
	// Without the setting, Atlas uses its default revisions schema.
	if strings.Contains(hcl, "revisions_schema") {
		t.Errorf("atlas.hcl sets revisions_schema, want the default %s", database.RevisionsSchema)
	}
}
