package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "test.toml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoad_ReadsAddress(t *testing.T) {
	got, err := Load(writeFile(t, "[http]\naddress = \"127.0.0.1:9000\"\n"))
	if err != nil {
		t.Fatal(err)
	}
	want := Config{HTTP: HTTP{Address: "127.0.0.1:9000"}}
	if got != want {
		t.Errorf("Load = %+v, want %+v", got, want)
	}
}

func TestLoad_AcceptsCommittedFile(t *testing.T) {
	got, err := Load("../../../config/p-switch.toml")
	if err != nil {
		t.Fatal(err)
	}
	if want := ":8080"; got.HTTP.Address != want {
		t.Errorf("address = %q, want %q", got.HTTP.Address, want)
	}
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
