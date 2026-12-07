package main

import (
	"context"
	"fmt"
	"log/slog"
	"os/signal"
	"syscall"

	"github.com/mkuri/p-switch/internal/backup"
	"github.com/mkuri/p-switch/internal/core/config"
)

// pgDumpCommand is the path of pg_dump. The image keeps it in /usr/bin. The
// tests replace it with the pg_dump of a container.
var pgDumpCommand = "/usr/bin/pg_dump"

// runExport writes one dump of the database into backup.inbox_dir, as the
// user of [database]. It fails without backup.inbox_dir, so that it never
// writes a dump to a place that nobody set. The signal SIGTERM or SIGINT
// stops pg_dump, and the run fails.
func runExport(ctx context.Context, cfg config.Config, configPath string) error {
	if cfg.Backup.InboxDir == "" {
		return fmt.Errorf("settings file %s: backup.inbox_dir is empty, want the directory of the dump", configPath)
	}
	ctx, stop := signal.NotifyContext(ctx, syscall.SIGTERM, syscall.SIGINT)
	defer stop()

	if err := backup.Dump(ctx, pgDumpCommand, cfg.Database, cfg.Backup.InboxDir); err != nil {
		return fmt.Errorf("export: %w", err)
	}
	slog.Info("export finished", "dump", backup.DumpName)
	return nil
}
