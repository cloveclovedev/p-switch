// Package databasetest starts a throwaway PostgreSQL for tests.
package databasetest

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"

	"github.com/mkuri/p-switch/internal/core/config"
)

const (
	image = "postgres:18"
	port  = "5432/tcp"
	name  = "p_switch"
	user  = "p_switch"
)

// Start runs a PostgreSQL whose password is password until the test ends. The
// password file of the returned settings holds password and a newline.
func Start(t *testing.T, password string) config.Database {
	t.Helper()
	db, _ := StartWithStop(t, password)
	return db
}

// StartWithStop is Start, and also returns a function that stops the
// PostgreSQL before the test ends.
func StartWithStop(t *testing.T, password string) (db config.Database, stop func()) {
	t.Helper()
	ctr, err := testcontainers.Run(t.Context(), image,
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
	db = config.Database{
		Host:         host,
		Port:         int(mapped.Num()),
		Name:         name,
		User:         user,
		SSLMode:      "disable",
		PasswordFile: WritePasswordFile(t, password+"\n"),
	}
	stop = func() {
		t.Helper()
		if err := ctr.Stop(t.Context(), nil); err != nil {
			t.Fatal(err)
		}
	}
	return db, stop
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
