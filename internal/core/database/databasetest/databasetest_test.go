package databasetest_test

import (
	"os"
	"strings"
	"testing"

	"github.com/mkuri/p-switch/internal/core/database/databasetest"
)

// TestImage_IsTheImageOfProduction keeps the PostgreSQL of the tests on the
// image of production, by tag and digest.
func TestImage_IsTheImageOfProduction(t *testing.T) {
	data, err := os.ReadFile("../../../../deploy/compose.yaml")
	if err != nil {
		t.Fatal(err)
	}
	want := serviceImage(string(data), "postgres")
	if want == "" {
		t.Fatal("deploy/compose.yaml has no image of the service postgres")
	}
	if databasetest.Image != want {
		t.Errorf("Image = %q, want %q of deploy/compose.yaml", databasetest.Image, want)
	}
	if !databasetest.Pinned(databasetest.Image) {
		t.Errorf("Image = %q, want a tag and a digest", databasetest.Image)
	}
}

func TestServiceImage_ReadsTheValueOfCompose(t *testing.T) {
	const want = "postgres:18@sha256:0000000000000000000000000000000000000000000000000000000000000000"
	for _, tt := range []struct{ name, value string }{
		{"plain", want},
		{"double quotes", `"` + want + `"`},
		{"single quotes", "'" + want + "'"},
		{"comment", want + " # pinned"},
		{"quotes and comment", `"` + want + `" # pinned`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			compose := "services:\n  web:\n    image: example\n  postgres:\n    image: " + tt.value + "\nvolumes:\n  postgres:\n"
			if got := serviceImage(compose, "postgres"); got != want {
				t.Errorf("serviceImage = %q, want %q", got, want)
			}
		})
	}
	if got := serviceImage("volumes:\n  postgres:\n    image: example\n", "postgres"); got != "" {
		t.Errorf("serviceImage outside services = %q, want empty", got)
	}
}

func TestPinned(t *testing.T) {
	const digest = "@sha256:0000000000000000000000000000000000000000000000000000000000000000"
	for image, want := range map[string]bool{
		"postgres:18" + digest:                       true,
		"registry.example:5000/postgres:18" + digest: true,
		"postgres:18":                                false,
		"postgres" + digest:                          false,
		"registry.example:5000/postgres" + digest:    false,
		"postgres:18@sha256:00":                      false,
	} {
		if got := databasetest.Pinned(image); got != want {
			t.Errorf("Pinned(%q) = %t, want %t", image, got, want)
		}
	}
}

// serviceImage returns the value of image of the service name in the
// services of a Compose file, or "" when there is none. It reads the layout
// of deploy/compose.yaml: a service at an indent of two spaces, and its keys
// at four. It removes a trailing comment and the quotes of the value.
func serviceImage(compose, name string) string {
	inServices, inService := false, false
	for line := range strings.Lines(compose) {
		line = strings.TrimRight(line, "\r\n")
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		indent := len(line) - len(strings.TrimLeft(line, " "))
		switch indent {
		case 0:
			inServices, inService = trimmed == "services:", false
		case 2:
			inService = inServices && trimmed == name+":"
		case 4:
			if value, ok := strings.CutPrefix(trimmed, "image:"); ok && inService {
				value, _, _ = strings.Cut(value, " #")
				value = strings.TrimSpace(value)
				if len(value) >= 2 && (value[0] == '"' || value[0] == '\'') && value[len(value)-1] == value[0] {
					value = value[1 : len(value)-1]
				}
				return value
			}
		}
	}
	return ""
}
