package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestMain drops the overrides of the developer.
func TestMain(m *testing.M) {
	os.Unsetenv(envDatabaseHost)
	os.Unsetenv(envDatabasePasswordFile)
	os.Exit(m.Run())
}

func writeFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "test.toml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

const (
	httpTable     = "[http]\naddress = \"127.0.0.1:9000\"\n"
	databaseTable = `[database]
host = "db.example"
port = 5433
name = "test_name"
user = "test_user"
ssl_mode = "verify-full"
password_file = "/test/password"
`
)

var wantConfig = Config{
	HTTP: HTTP{Address: "127.0.0.1:9000"},
	Database: Database{
		Host: "db.example", Port: 5433, Name: "test_name", User: "test_user",
		SSLMode: "verify-full", PasswordFile: "/test/password",
	},
}

func TestLoad_ReadsSettings(t *testing.T) {
	got, err := Load(writeFile(t, httpTable+databaseTable))
	if err != nil {
		t.Fatal(err)
	}
	want := wantConfig
	if got != want {
		t.Errorf("Load = %+v, want %+v", got, want)
	}
}

func TestLoad_AcceptsCommittedFile(t *testing.T) {
	got, err := Load("../../../config/p-switch.toml")
	if err != nil {
		t.Fatal(err)
	}
	want := Config{
		HTTP: HTTP{Address: ":8080"},
		Database: Database{
			Host: "postgres", Port: 5432, Name: "p_switch", User: "p_switch",
			SSLMode: "disable", PasswordFile: "/run/secrets/postgres_password",
		},
	}
	if got != want {
		t.Errorf("Load = %+v, want %+v", got, want)
	}
}

func TestLoad_EnvironmentOverridesSetting(t *testing.T) {
	for _, tt := range []struct {
		name, value, line string
		set               func(*Config)
	}{
		{"P_SWITCH_DATABASE_HOST", "other.example", "host = \"db.example\"\n", func(c *Config) { c.Database.Host = "other.example" }},
		{"P_SWITCH_DATABASE_PASSWORD_FILE", "/other/password", "password_file = \"/test/password\"\n", func(c *Config) { c.Database.PasswordFile = "/other/password" }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			path := writeFile(t, httpTable+databaseTable)
			want := wantConfig
			tt.set(&want)
			t.Setenv(tt.name, tt.value)
			got, err := Load(path)
			if err != nil {
				t.Fatal(err)
			}
			if got != want {
				t.Errorf("Load = %+v, want %+v", got, want)
			}

			absent := writeFile(t, httpTable+strings.Replace(databaseTable, tt.line, "", 1))
			got, err = Load(absent)
			if err != nil {
				t.Fatalf("Load without the setting in the file = %v, want nil", err)
			}
			if got != want {
				t.Errorf("Load without the setting in the file = %+v, want %+v", got, want)
			}

			t.Setenv(tt.name, "")
			_, err = Load(path)
			checkError(t, err, tt.name, "is empty")
		})
	}
}

func TestLoad_IgnoresOtherEnvironment(t *testing.T) {
	for _, name := range []string{"PORT", "NAME", "USER", "SSL_MODE", "PASSWORD"} {
		t.Setenv("P_SWITCH_DATABASE_"+name, "other")
	}
	got, err := Load(writeFile(t, httpTable+databaseTable))
	if err != nil {
		t.Fatal(err)
	}
	if got != wantConfig {
		t.Errorf("Load = %+v, want %+v", got, wantConfig)
	}
}

func TestLoad_RejectsWrongDatabase(t *testing.T) {
	for _, tt := range []struct {
		name, old, new, problem string
	}{
		{"empty host", `"db.example"`, `""`, "database.host is empty"},
		{"empty name", `"test_name"`, `""`, "database.name is empty"},
		{"empty user", `"test_user"`, `""`, "database.user is empty"},
		{"empty password file", `"/test/password"`, `""`, "database.password_file is empty"},
		{"port too small", "5433", "0", "database.port is 0"},
		{"port too large", "5433", "65536", "database.port is 65536"},
		{"unknown SSL mode", `"verify-full"`, `"on"`, `database.ssl_mode is "on"`},
		{"password as a setting", "password_file", "password", "unknown key: database.password"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			path := writeFile(t, httpTable+strings.Replace(databaseTable, tt.old, tt.new, 1))
			_, err := Load(path)
			checkError(t, err, path, tt.problem)
		})
	}
	t.Run("no database table", func(t *testing.T) {
		path := writeFile(t, httpTable)
		_, err := Load(path)
		checkError(t, err, path, "database.host is empty")
	})
}

func TestLoad_MissingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing.toml")
	_, err := Load(path)
	checkError(t, err, path, "no such file")
}

func TestLoad_RejectsWrongContent(t *testing.T) {
	const valid = "[http]\naddress = \":8080\"\n"
	for _, tt := range []struct {
		name, content, problem string
	}{
		{"invalid TOML", "[http\naddress = \":8080\"\n", "toml: line 2"},
		{"wrong type", "[http]\naddress = 8080\n", "http.address"},
		{"unknown key", valid + "port = 8080\n", "unknown key: http.port"},
		{"unknown table", valid + "[unknown]\n", "unknown key: unknown"},
		{"table in other case", "[HTTP]\naddress = \":8080\"\n", "unknown key: HTTP, HTTP.address"},
		{"key in other case", "[http]\nAddress = \":8080\"\n", "unknown key: http.Address"},
		{"table in both cases", valid + "[HTTP]\naddress = \":8081\"\n", "unknown key: HTTP, HTTP.address"},
		{"key in both cases", valid + "Address = \":8081\"\n", "unknown key: http.Address"},
		{"key with a letter that folds to ASCII", "[http]\n\"addre\u017fs\" = \":8080\"\n", "unknown key: http."},
		{"empty address", "[http]\naddress = \"\"\n", "http.address is empty"},
		{"address with no port", "[http]\naddress = \"localhost\"\n", "http.address: address localhost: missing port"},
		{"address with an empty port", "[http]\naddress = \":\"\n", "http.address \":\" has no port"},
		{"no address", "[http]\n", "http.address is empty"},
		{"empty file", "", "http.address is empty"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			path := writeFile(t, tt.content)
			_, err := Load(path)
			checkError(t, err, path, tt.problem)
		})
	}
}

func checkError(t *testing.T, err error, path, problem string) {
	t.Helper()
	if err == nil {
		t.Fatal("Load = nil error, want an error")
	}
	for _, want := range []string{path, problem} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error = %q, want it to contain %q", err, want)
		}
	}
}
