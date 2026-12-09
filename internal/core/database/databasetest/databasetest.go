// Package databasetest starts a throwaway PostgreSQL for tests.
package databasetest

import (
	"crypto/rand"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"

	"github.com/mkuri/p-switch/internal/core/config"
	"github.com/mkuri/p-switch/internal/core/database/schema"
)

// Image is the PostgreSQL of the tests. It is the image of the service
// postgres of deploy/compose.yaml, with its digest, and a test checks it.
const Image = "postgres:18@sha256:64c8b0d31e4ab6ea665e8426ea406a94bf52de3c05b3a4a8bf713704eefa9328"

// pinned is the form of an image with a tag and a digest.
var pinned = regexp.MustCompile(`^[^@\s]+:[^@/:\s]+@sha256:[0-9a-f]{64}$`)

// Pinned reports whether image names its image by tag and digest, as every
// image of the tests does.
func Pinned(image string) bool {
	return pinned.MatchString(image)
}

const (
	port = "5432/tcp"
	name = "p_switch"
	user = "p_switch"
	// appUser is the database user of web and worker. A migration creates it.
	appUser = "p_switch_app"
)

// Start runs a PostgreSQL whose password is password until the test ends. The
// password file of the returned settings holds password and a newline.
func Start(t *testing.T, password string) config.Database {
	t.Helper()
	db, _ := StartWithStop(t, password)
	return db
}

// StartMigrated is StartMigratedOwner, but returns the settings of the
// database user of web and worker, with the password password. A test with
// these settings so has the rights of web and worker. The user that owns the
// tables gets another, random password, so that only the database user of web
// and worker logs in with password.
func StartMigrated(t *testing.T, password string) config.Database {
	t.Helper()
	return AppUser(t, StartMigratedOwner(t, rand.Text()), password)
}

// StartMigratedOwner is Start, and also runs the committed migration files.
// It returns the settings of the user that owns the tables, for a test that
// changes the tables.
func StartMigratedOwner(t *testing.T, password string) config.Database {
	t.Helper()
	db := Start(t, password)
	Migrate(t, db)
	return db
}

// StartWithStop is Start, and also returns a function that stops the
// PostgreSQL before the test ends.
func StartWithStop(t *testing.T, password string) (db config.Database, stop func()) {
	t.Helper()
	ctr, db := StartContainer(t, password)
	stop = func() {
		t.Helper()
		if err := ctr.Stop(t.Context(), nil); err != nil {
			t.Fatal(err)
		}
	}
	return db, stop
}

// StartContainer is Start, and also returns the container of the PostgreSQL.
func StartContainer(t *testing.T, password string) (testcontainers.Container, config.Database) {
	t.Helper()
	ctr, err := testcontainers.Run(t.Context(), Image,
		testcontainers.WithEnv(map[string]string{
			"POSTGRES_DB":       name,
			"POSTGRES_USER":     user,
			"POSTGRES_PASSWORD": password,
		}),
		testcontainers.WithExposedPorts(port),
		// The image starts a temporary server first, which prints the line too.
		testcontainers.WithWaitStrategy(
			wait.ForLog("database system is ready to accept connections").WithOccurrence(2),
			wait.ForListeningPort(port),
		),
	)
	testcontainers.CleanupContainer(t, ctr)
	if err != nil {
		t.Fatal(err)
	}
	host, err := ctr.Host(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	mapped, err := ctr.MappedPort(t.Context(), port)
	if err != nil {
		t.Fatal(err)
	}
	return ctr, config.Database{
		Host:         host,
		Port:         int(mapped.Num()),
		Name:         name,
		User:         user,
		SSLMode:      "disable",
		PasswordFile: WritePasswordFile(t, password+"\n"),
	}
}

// Migrate runs the committed migration files on db, in the order of their
// names, as Atlas does. Each file always runs in one transaction, so a file
// with the Atlas directive "atlas:txmode none" needs a change of Migrate.
func Migrate(t *testing.T, db config.Database) {
	t.Helper()
	files, err := fs.Glob(schema.Migrations, "migrations/*.sql")
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatal("no migration file")
	}
	for _, file := range files { // fs.Glob sorts the names.
		sql, err := fs.ReadFile(schema.Migrations, file)
		if err != nil {
			t.Fatal(err)
		}
		if err := exec(t, db, string(sql)); err != nil {
			t.Fatalf("migration %s: %v", path.Base(file), err)
		}
	}
}

// AppUser gives the database user of web and worker the password password,
// and returns the settings of that user on the database of db. db is the
// settings of the user that owns the tables, after Migrate. The role and its
// password belong to the whole server, so a new call on the same server
// replaces the password of an earlier call, also for another database.
func AppUser(t *testing.T, db config.Database, password string) config.Database {
	t.Helper()
	// ALTER ROLE takes no parameter, so the password is a quoted literal.
	Exec(t, db, "ALTER ROLE "+appUser+" PASSWORD '"+strings.ReplaceAll(password, "'", "''")+"'")
	db.User = appUser
	db.PasswordFile = WritePasswordFile(t, password+"\n")
	return db
}

// Exec runs sql on db. sql may hold several statements, which run in one
// transaction.
func Exec(t *testing.T, db config.Database, sql string) {
	t.Helper()
	if err := exec(t, db, sql); err != nil {
		t.Fatal(err)
	}
}

// ExecError is Exec, but returns the error of running sql, for a test that
// expects sql to fail. An error before sql runs, such as a failed
// connection, still stops the test.
func ExecError(t *testing.T, db config.Database, sql string) error {
	t.Helper()
	return exec(t, db, sql)
}

func exec(t *testing.T, db config.Database, sql string) error {
	t.Helper()
	password, err := os.ReadFile(db.PasswordFile)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := pgconn.ParseConfig("")
	if err != nil {
		t.Fatal(err)
	}
	cfg.Host = db.Host
	cfg.Port = uint16(db.Port)
	cfg.Database = db.Name
	cfg.User = db.User
	cfg.Password = strings.TrimRight(string(password), "\r\n")
	cfg.TLSConfig = nil
	cfg.Fallbacks = nil
	conn, err := pgconn.ConnectConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(t.Context())
	// The simple protocol runs several statements as one transaction.
	_, err = conn.Exec(t.Context(), sql).ReadAll()
	return err
}

// WritePasswordFile writes content to a temporary file and returns its path.
func WritePasswordFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "postgres_password")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}
