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
	HTTP HTTP `toml:"http"`
}

// HTTP holds the settings of the HTTP server.
type HTTP struct {
	// Address is the address that the server listens on.
	Address string `toml:"address"`
}

// knownKeys holds the exact name of each table and key of Config.
var knownKeys = []string{"http", "http.address"}

// Load reads and validates the settings file at path. Every error names path.
func Load(path string) (Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, fmt.Errorf("read the settings file: %w", err)
	}
	cfg, err := parse(string(data))
	if err != nil {
		return Config{}, fmt.Errorf("settings file %s: %w", path, err)
	}
	return cfg, nil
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
	if err := cfg.validate(); err != nil {
		return Config{}, err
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
	return nil
}
