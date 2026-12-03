// Package schema holds the declarative schema of PostgreSQL and the versioned
// migrations that Atlas generates from it. The tests use both.
package schema

import "embed"

// SQL is the declarative schema in plain SQL, the source of truth for the
// migrations.
//
//go:embed schema.sql
var SQL string

// Migrations holds the directory migrations: the migration files and
// atlas.sum.
//
//go:embed migrations
var Migrations embed.FS
