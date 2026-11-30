// Package config reads the settings that are not secret from a TOML file.
package config

import (
	"errors"
	"fmt"
	"net"
	"os"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"
)

// Config holds the settings of p-switch.
type Config struct {
	HTTP     HTTP     `toml:"http"`
	Database Database `toml:"database"`
}

// HTTP holds the settings of the HTTP server.
type HTTP struct {
	// Address is the address that the server listens on.
	Address string `toml:"address"`
}

// Database holds the settings of the connection to PostgreSQL. The password
// itself is never a setting.
type Database struct {
	Host    string `toml:"host"`
	Port    int    `toml:"port"`
	Name    string `toml:"name"`
	User    string `toml:"user"`
	SSLMode string `toml:"ssl_mode"`
	// PasswordFile is the path of the file that holds the password.
	PasswordFile string `toml:"password_file"`
}

// The environment variables that override a setting, for the values that
// change by deployment.
const (
	envDatabaseHost         = "P_SWITCH_DATABASE_HOST"
	envDatabasePasswordFile = "P_SWITCH_DATABASE_PASSWORD_FILE"
)

// knownKeys holds the exact name of each table and key of Config.
var knownKeys = []string{
	"http", "http.address",
	"database", "database.host", "database.port", "database.name",
	"database.user", "database.ssl_mode", "database.password_file",
}

var sslModes = []string{"disable", "allow", "prefer", "require", "verify-ca", "verify-full"}

// Load reads the settings file at path, applies the overrides of the
// environment, and validates the result. Every error names path or the
// environment variable.
func Load(path string) (Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, fmt.Errorf("read the settings file: %w", err)
	}
	cfg, err := parse(string(data))
	if err != nil {
		return Config{}, fmt.Errorf("settings file %s: %w", path, err)
	}
	if err := cfg.override(); err != nil {
		return Config{}, err
	}
	if err := cfg.validate(); err != nil {
		return Config{}, fmt.Errorf("settings file %s: %w", path, err)
	}
	return cfg, nil
}

// override replaces the settings that the environment holds.
func (c *Config) override() error {
	for _, o := range []struct {
		name  string
		value *string
	}{
		{envDatabaseHost, &c.Database.Host},
		{envDatabasePasswordFile, &c.Database.PasswordFile},
	} {
		value, ok := os.LookupEnv(o.name)
		if !ok {
			continue
		}
		if value == "" {
			return fmt.Errorf("environment variable %s is empty", o.name)
		}
		*o.value = value
	}
	return nil
}

func parse(data string) (Config, error) {
	var cfg Config
	meta, err := toml.Decode(data, &cfg)
	if err != nil {
		return Config{}, err
	}
	// meta.Undecoded is not enough: Decode also accepts a key that differs from
	// a known key only in case.
	var unknown []string
	for _, key := range meta.Keys() {
		if name := key.String(); !slices.Contains(knownKeys, name) {
			unknown = append(unknown, name)
		}
	}
	if len(unknown) > 0 {
		return Config{}, fmt.Errorf("unknown key: %s", strings.Join(unknown, ", "))
	}
	return cfg, nil
}

func (c Config) validate() error {
	if c.HTTP.Address == "" {
		return errors.New("http.address is empty")
	}
	_, port, err := net.SplitHostPort(c.HTTP.Address)
	if err != nil {
		return fmt.Errorf("http.address: %w", err)
	}
	if port == "" {
		return fmt.Errorf("http.address %q has no port", c.HTTP.Address)
	}
	return c.Database.validate()
}

func (d Database) validate() error {
	for _, s := range []struct{ key, value string }{
		{"host", d.Host},
		{"name", d.Name},
		{"user", d.User},
		{"password_file", d.PasswordFile},
	} {
		if s.value == "" {
			return fmt.Errorf("database.%s is empty", s.key)
		}
	}
	if d.Port < 1 || d.Port > 65535 {
		return fmt.Errorf("database.port is %d, want 1 to 65535", d.Port)
	}
	if !slices.Contains(sslModes, d.SSLMode) {
		return fmt.Errorf("database.ssl_mode is %q, want one of: %s", d.SSLMode, strings.Join(sslModes, ", "))
	}
	return nil
}
