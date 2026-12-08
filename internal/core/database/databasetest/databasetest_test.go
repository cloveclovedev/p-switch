package databasetest_test

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/mkuri/p-switch/internal/core/database/databasetest"
)

// pinned is the form of an image with a tag and a digest.
var pinned = regexp.MustCompile(`^[^@\s]+:[^@/:\s]+@sha256:[0-9a-f]{64}$`)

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
	if !pinned.MatchString(databasetest.Image) {
		t.Errorf("Image = %q, want a tag and a digest", databasetest.Image)
	}
}

// serviceImage returns the value of image of the service name in the
// services of a Compose file, or "" when there is none. It reads the layout
// of deploy/compose.yaml: a service at an indent of two spaces, and its keys
// at four.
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
				return strings.TrimSpace(value)
			}
		}
	}
	return ""
}
