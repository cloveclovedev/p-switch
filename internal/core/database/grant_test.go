package database

import (
	"crypto/rand"
	"testing"

	"github.com/mkuri/p-switch/internal/core/database/databasetest"
)

func TestGrantRead_AppUserReadsTablesOfSchema(t *testing.T) {
	owner := databasetest.StartMigratedOwner(t, rand.Text())
	databasetest.Exec(t, owner, "CREATE SCHEMA test_revisions;\n"+
		"CREATE TABLE test_revisions.revisions (version text PRIMARY KEY);\n"+
		"INSERT INTO test_revisions.revisions VALUES ('20260101000000')")
	app := databasetest.AppUser(t, owner, rand.Text())
	db, err := Open(owner, timeout)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	appDB, err := Open(app, timeout)
	if err != nil {
		t.Fatal(err)
	}
	defer appDB.Close()

	const query = "SELECT version FROM test_revisions.revisions"
	var version string
	if err := appDB.QueryRowContext(t.Context(), query).Scan(&version); err == nil {
		t.Fatalf("%s before GrantRead = nil, want a refusal", query)
	}
	// The second call shows that a new run of migrate does not fail.
	for range 2 {
		if err := GrantRead(t.Context(), db, "test_revisions", appUser); err != nil {
			t.Fatal(err)
		}
	}
	if err := appDB.QueryRowContext(t.Context(), query).Scan(&version); err != nil {
		t.Errorf("%s after GrantRead = %v, want nil", query, err)
	}
	if _, err := appDB.ExecContext(t.Context(), "INSERT INTO test_revisions.revisions VALUES ('20260102000000')"); err == nil {
		t.Error("INSERT after GrantRead = nil, want a refusal: GrantRead gives only the right to read")
	}
}

func TestGrantRead_MissingSchema(t *testing.T) {
	owner := databasetest.StartMigratedOwner(t, rand.Text())
	db, err := Open(owner, timeout)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := GrantRead(t.Context(), db, "missing_schema", appUser); err == nil {
		t.Error("GrantRead on a missing schema = nil, want an error")
	}
}
