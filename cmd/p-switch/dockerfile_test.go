package main

import (
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// dockerfiles are the Dockerfiles of the repository, relative to this
// directory.
var dockerfiles = []string{
	"../../Dockerfile",
	"../../Dockerfile.migrate",
	"../../tools/plantuml/Dockerfile",
}

// digest is the form of the digest of an image index.
var digest = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

// fromImages returns the image of every FROM in the Dockerfile.
func fromImages(dockerfile string) []string {
	var images []string
	for line := range strings.Lines(dockerfile) {
		fields := strings.Fields(line)
		if len(fields) == 0 || !strings.EqualFold(fields[0], "FROM") {
			continue
		}
		image := ""
		for _, f := range fields[1:] {
			if !strings.HasPrefix(f, "--") {
				image = f
				break
			}
		}
		images = append(images, image)
	}
	return images
}

// pinned reports whether the image has a tag and a digest. The tag stays for
// the reader and for an updater; the digest decides the build.
func pinned(image string) bool {
	ref, d, ok := strings.Cut(image, "@")
	if !ok || !digest.MatchString(d) {
		return false
	}
	// A registry can have a port, so the tag follows the last "/".
	_, tag, ok := strings.Cut(ref[strings.LastIndex(ref, "/")+1:], ":")
	return ok && tag != ""
}

// unpinnedImages returns the image of every FROM in the Dockerfile that has
// no tag or no digest.
func unpinnedImages(dockerfile string) []string {
	var unpinned []string
	for _, image := range fromImages(dockerfile) {
		if !pinned(image) {
			unpinned = append(unpinned, image)
		}
	}
	return unpinned
}

func TestDockerfiles_PinEveryFromByTagAndDigest(t *testing.T) {
	for _, name := range dockerfiles {
		data, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if len(fromImages(string(data))) == 0 {
			t.Errorf("%s has no FROM", name)
		}
		if unpinned := unpinnedImages(string(data)); len(unpinned) > 0 {
			t.Errorf("%s: FROM without a tag and a digest: %q", name, unpinned)
		}
	}
}

func TestUnpinnedImages(t *testing.T) {
	const d = "@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	tests := []struct {
		name       string
		dockerfile string
		want       []string
	}{
		{"tag and digest", "FROM alpine:3.23" + d + "\n", nil},
		{"platform flag and stage name", "FROM --platform=$BUILDPLATFORM golang:1.27" + d + " AS build\n", nil},
		{"namespace", "from plantuml/plantuml:1.2025.4" + d + "\n", nil},
		{"registry with a port", "FROM registry.example:5000/team/app:1.0" + d + "\n", nil},
		{"tag only", "FROM alpine:3.23\n", []string{"alpine:3.23"}},
		{"digest only", "FROM alpine" + d + "\n", []string{"alpine" + d}},
		{"name only", "FROM alpine AS base\n", []string{"alpine"}},
		{"short digest", "FROM alpine:3.23@sha256:0123\n", []string{"alpine:3.23@sha256:0123"}},
		{"second stage", "FROM alpine:3.23" + d + "\nRUN true\nFROM golang:1.27\n", []string{"golang:1.27"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := unpinnedImages(tt.dockerfile); !slices.Equal(got, tt.want) {
				t.Errorf("unpinnedImages(%q) = %q, want %q", tt.dockerfile, got, tt.want)
			}
		})
	}
}
