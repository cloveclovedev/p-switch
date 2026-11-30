package database

import (
	"context"
	"crypto/rand"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/mkuri/p-switch/internal/core/config"
	"github.com/mkuri/p-switch/internal/core/database/databasetest"
)

// timeout only bounds a test that would otherwise hang.
const timeout = 30 * time.Second

func ping(t *testing.T, cfg config.Database) error {
	t.Helper()
	db, err := Open(cfg, timeout)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(t.Context(), timeout)
	defer cancel()
	return db.PingContext(ctx)
}

func TestOpen_ConnectsWithPasswordOfFile(t *testing.T) {
	password := ` a b'c"d@e:/?#%41\&= ` + rand.Text() + " "
	cfg := databasetest.Start(t, password)

	for _, ending := range []string{"", "\n", "\r\n", "\n\n"} {
		cfg.PasswordFile = databasetest.WritePasswordFile(t, password+ending)
		if err := ping(t, cfg); err != nil {
			t.Errorf("ping with the file ending %q = %v, want nil", ending, err)
		}
	}

	t.Run("the environment holds the password", func(t *testing.T) {
		wrong := rand.Text()
		t.Setenv("PGPASSWORD", password)
		cfg.PasswordFile = databasetest.WritePasswordFile(t, wrong)
		err := ping(t, cfg)
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "28P01" {
			t.Fatalf("ping = %v, want a wrong password", err)
		}
		if strings.Contains(err.Error(), wrong) {
			t.Errorf("error = %q, want no password in it", err)
		}
	})
}

func TestConnConfig_KeepsSpecialCharacters(t *testing.T) {
	const special = ` a b+c%20d'"@:/?#&=\ `
	for _, tt := range []struct{ name, host string }{
		{"host with a space and a plus", "a b+c%20d"},
		{"IPv6 address", "::1"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := connConfig(config.Database{
				Host: tt.host, Port: 5433, Name: "name" + special, User: "user" + special, SSLMode: "disable",
				PasswordFile: databasetest.WritePasswordFile(t, special),
			})
			if err != nil {
				t.Fatal(err)
			}
			for _, f := range []struct{ field, got, want string }{
				{"host", got.Host, tt.host},
				{"name", got.Database, "name" + special},
				{"user", got.User, "user" + special},
				{"password", got.Password, special},
			} {
				if f.got != f.want {
					t.Errorf("%s = %q, want %q", f.field, f.got, f.want)
				}
			}
			if got.Port != 5433 {
				t.Errorf("port = %d, want 5433", got.Port)
			}
		})
	}
}

func TestOpen_DoesNotConnect(t *testing.T) {
	db, err := Open(config.Database{
		Host: "127.0.0.1", Port: 1, Name: "p_switch", User: "p_switch", SSLMode: "disable",
		PasswordFile: databasetest.WritePasswordFile(t, rand.Text()),
	}, timeout)
	if err != nil {
		t.Fatalf("Open = %v, want nil", err)
	}
	defer db.Close()
	if got := db.Stats().OpenConnections; got != 0 {
		t.Errorf("open connections = %d, want 0", got)
	}
}

func TestOpen_RejectsPasswordFile(t *testing.T) {
	for _, tt := range []struct {
		name, path string
	}{
		{"missing", filepath.Join(t.TempDir(), "missing")},
		{"empty", databasetest.WritePasswordFile(t, "")},
		{"only newlines", databasetest.WritePasswordFile(t, "\r\n\n")},
		{"directory", t.TempDir()},
	} {
		t.Run(tt.name, func(t *testing.T) {
			db, err := Open(config.Database{PasswordFile: tt.path}, timeout)
			if err == nil {
				db.Close()
				t.Fatal("Open = nil error, want an error")
			}
			if !strings.Contains(err.Error(), tt.path) {
				t.Errorf("error = %q, want it to name %s", err, tt.path)
			}
		})
	}
}
