// Package database opens the connection to PostgreSQL.
package database

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	pgxdecimal "github.com/jackc/pgx-shopspring-decimal"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"

	"github.com/mkuri/p-switch/internal/core/config"
)

// Open reads the password file and returns a database that is ready to
// connect. Open does not connect. connectLimit limits each connect: the pool
// also connects without the context of a caller, and a server that stays
// silent would keep that place of the pool.
func Open(cfg config.Database, connectLimit time.Duration) (*sql.DB, error) {
	return OpenTraced(cfg, connectLimit, nil)
}

// OpenTraced is Open, and also gives every query of the database to tracer.
// A nil tracer traces nothing.
func OpenTraced(cfg config.Database, connectLimit time.Duration, tracer pgx.QueryTracer) (*sql.DB, error) {
	conn, err := connConfig(cfg)
	if err != nil {
		return nil, err
	}
	conn.ConnectTimeout = connectLimit
	conn.Tracer = tracer
	// shopspring/decimal reads and writes NUMERIC without floating point.
	return stdlib.OpenDB(*conn, stdlib.OptionAfterConnect(func(_ context.Context, c *pgx.Conn) error {
		pgxdecimal.Register(c.TypeMap())
		return nil
	})), nil
}

func connConfig(cfg config.Database) (*pgx.ConnConfig, error) {
	password, err := ReadPassword(cfg.PasswordFile)
	if err != nil {
		return nil, err
	}
	// The password stays out of the connection string, so that no character of
	// it needs an escape and no parse error can hold it.
	query := url.Values{
		"host":    {cfg.Host},
		"port":    {strconv.Itoa(cfg.Port)},
		"dbname":  {cfg.Name},
		"user":    {cfg.User},
		"sslmode": {cfg.SSLMode},
	}
	// pgx does not decode "+" as a space.
	conn, err := pgx.ParseConfig("postgres:///?" + strings.ReplaceAll(query.Encode(), "+", "%20"))
	if err != nil {
		return nil, fmt.Errorf("database settings: %w", err)
	}
	// This also replaces a password that pgx took from PGPASSWORD or a passfile.
	conn.Password = password
	return conn, nil
}

// ReadPassword returns the content of the file at path without the trailing
// newlines. Every error names path.
func ReadPassword(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read the password file: %w", err)
	}
	password := strings.TrimRight(string(data), "\r\n")
	if password == "" {
		return "", fmt.Errorf("password file %s is empty", path)
	}
	return password, nil
}
