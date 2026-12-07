package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mkuri/p-switch/internal/core/config"
	"github.com/mkuri/p-switch/internal/core/database"
)

// atlasCommand is the path of Atlas. The image of Dockerfile.migrate keeps
// Atlas at /atlas, outside the search path. The tests replace it with a fake
// Atlas.
var atlasCommand = "/atlas"

// atlasEnv is the environment of atlas.hcl that migrate applies.
const atlasEnv = "local"

// revisionsSchema is the schema of the table in which Atlas records the
// applied migrations. It is the default of Atlas.
const revisionsSchema = "atlas_schema_revisions"

// migrateLimit limits the work of migrate on the database after Atlas: the
// connect, the password, and the grants.
const migrateLimit = 30 * time.Second

// runMigrate applies the migrations with Atlas, then sets the password of the
// database user of web and worker as the user that owns the tables, then lets
// that user read the revisions of Atlas, so that a dump of that user holds
// them. A step runs only after the step before it succeeded.
func runMigrate(ctx context.Context, cfg config.Config, configPath string) error {
	if err := cfg.Migrate.Validate(); err != nil {
		return fmt.Errorf("settings file %s: %w", configPath, err)
	}
	ctx, stop := signal.NotifyContext(ctx, syscall.SIGTERM, syscall.SIGINT)
	defer stop()

	if err := applyMigrations(ctx); err != nil {
		return err
	}
	owner := cfg.Database
	owner.User = cfg.Migrate.User
	owner.PasswordFile = cfg.Migrate.PasswordFile
	db, err := database.Open(owner, migrateLimit)
	if err != nil {
		return err
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(ctx, migrateLimit)
	defer cancel()
	app := cfg.Migrate.AppUser
	if err := database.SetPassword(ctx, db, app, cfg.Migrate.AppPasswordFile); err != nil {
		return err
	}
	schema := pgx.Identifier{revisionsSchema}.Sanitize()
	role := pgx.Identifier{app}.Sanitize()
	// The simple protocol runs both statements in one transaction.
	grants := "GRANT USAGE ON SCHEMA " + schema + " TO " + role + ";\n" +
		"GRANT SELECT ON ALL TABLES IN SCHEMA " + schema + " TO " + role
	if _, err := db.ExecContext(ctx, grants); err != nil {
		return fmt.Errorf("let %s read the revisions of Atlas: %w", app, err)
	}
	slog.Info("migrate finished", "app_user", app)
	return nil
}

// applyMigrations runs atlas migrate apply as a child process, with the output
// of this process. Atlas reads atlas.hcl in the working directory.
func applyMigrations(ctx context.Context) error {
	cmd := exec.CommandContext(ctx, atlasCommand, "migrate", "apply", "--env", atlasEnv)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	// The signal reaches Atlas first; then Atlas has time to stop by itself.
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = stopLimit
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("atlas migrate apply: %w", err)
	}
	return nil
}
