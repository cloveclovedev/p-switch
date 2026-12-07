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

	"github.com/mkuri/p-switch/internal/core/config"
	"github.com/mkuri/p-switch/internal/core/database"
)

// atlasCommand is the path of Atlas. The image of Dockerfile.migrate keeps
// Atlas at /atlas, outside the search path. The tests replace it with a fake
// Atlas.
var atlasCommand = "/atlas"

// atlasEnv is the environment of atlas.hcl that migrate applies.
const atlasEnv = "local"

// atlasStopLimit is how long migrate waits for Atlas after it sends SIGTERM to
// Atlas. It stays below the stop time of the container migrate (10 seconds,
// the default of Docker), so that the error of Atlas reaches the log.
const atlasStopLimit = 5 * time.Second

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
	if err := database.GrantRead(ctx, db, database.RevisionsSchema, app); err != nil {
		return err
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
	cmd.WaitDelay = atlasStopLimit
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("atlas migrate apply: %w", err)
	}
	return nil
}
