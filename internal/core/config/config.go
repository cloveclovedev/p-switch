// Package config reads the settings that are not secret from a TOML file.
package config

import (
	"errors"
	"fmt"
	"os"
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
	if unknown := meta.Undecoded(); len(unknown) > 0 {
		names := make([]string, len(unknown))
		for i, key := range unknown {
			names[i] = key.String()
		}
		return Config{}, fmt.Errorf("unknown key: %s", strings.Join(names, ", "))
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
	return nil
}
