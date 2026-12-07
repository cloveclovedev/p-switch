package database

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// RevisionsSchema is the schema of the table in which Atlas records the
// applied migrations. It is the default of Atlas, and atlas.hcl keeps it.
const RevisionsSchema = "atlas_schema_revisions"

// GrantRead lets role use schema and read every table in it, through db. Both
// rights go in one transaction, and a second call changes nothing.
func GrantRead(ctx context.Context, db *sql.DB, schema, role string) error {
	s := pgx.Identifier{schema}.Sanitize()
	r := pgx.Identifier{role}.Sanitize()
	// The simple protocol runs both statements in one transaction.
	grants := "GRANT USAGE ON SCHEMA " + s + " TO " + r + ";\n" +
		"GRANT SELECT ON ALL TABLES IN SCHEMA " + s + " TO " + r
	if _, err := db.ExecContext(ctx, grants); err != nil {
		return fmt.Errorf("let %s read the schema %s: %w", role, schema, err)
	}
	return nil
}
