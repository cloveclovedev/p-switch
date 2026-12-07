package database

import (
	"crypto/rand"
	"errors"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/mkuri/p-switch/internal/core/database/databasetest"
)

// appUser is the database user of web and worker. A migration creates it.
const appUser = "p_switch_app"

// wantWrongPassword fails the test unless err is the error of a wrong password.
func wantWrongPassword(t *testing.T, err error) {
	t.Helper()
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "28P01" {
		t.Errorf("ping = %v, want a wrong password", err)
	}
}

func TestSetPassword_AppUserLogsInWithPasswordOfFile(t *testing.T) {
	owner := databasetest.StartMigratedOwner(t, rand.Text())
	db, err := Open(owner, timeout)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	app := owner
	app.User = appUser

	// The second password replaces the first, as at a second run of migrate.
	first, second := rand.Text(), ` a b'c"d\$:`+rand.Text()+" "
	for _, password := range []string{first, second} {
		passwordFile := databasetest.WritePasswordFile(t, password+"\n")
		if err := SetPassword(t.Context(), db, appUser, passwordFile); err != nil {
			t.Fatal(err)
		}
		app.PasswordFile = passwordFile
		if err := ping(t, app); err != nil {
			t.Errorf("ping with the password of the file = %v, want nil", err)
		}
	}
	for _, wrong := range []string{first, rand.Text()} {
		app.PasswordFile = databasetest.WritePasswordFile(t, wrong)
		wantWrongPassword(t, ping(t, app))
	}
}

func TestSetPasswordStatement_HoldsNoPassword(t *testing.T) {
	password := rand.Text()
	statement, err := setPasswordStatement(appUser, password)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(statement, password) {
		t.Errorf("statement = %q, want no password in it", statement)
	}
	const prefix = `ALTER ROLE "p_switch_app" PASSWORD 'SCRAM-SHA-256$4096:`
	if !strings.HasPrefix(statement, prefix) || !strings.HasSuffix(statement, "'") {
		t.Errorf("statement = %q, want %s...'", statement, prefix)
	}
	again, err := setPasswordStatement(appUser, password)
	if err != nil {
		t.Fatal(err)
	}
	if again == statement {
		t.Error("two statements for one password are the same, want a new salt each time")
	}
}

func TestSetPassword_RefusesPasswordOutsidePrintableASCII(t *testing.T) {
	for _, password := range []string{"pässword", "tab\tpassword", "line\npassword"} {
		passwordFile := databasetest.WritePasswordFile(t, password)
		// No database is needed: the check comes before the statement.
		err := SetPassword(t.Context(), nil, appUser, passwordFile)
		if err == nil || !strings.Contains(err.Error(), "printable ASCII") {
			t.Errorf("SetPassword(%q) = %v, want an error on printable ASCII", password, err)
			continue
		}
		if strings.Contains(err.Error(), password) {
			t.Errorf("error = %q, want no password in it", err)
		}
		if !strings.Contains(err.Error(), passwordFile) {
			t.Errorf("error = %q, want the path %s in it", err, passwordFile)
		}
	}
}

func TestSetPassword_EmptyFile(t *testing.T) {
	passwordFile := databasetest.WritePasswordFile(t, "\n")
	err := SetPassword(t.Context(), nil, appUser, passwordFile)
	if err == nil || !strings.Contains(err.Error(), "is empty") {
		t.Errorf("SetPassword = %v, want an empty file", err)
	}
}
