package main

import (
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// root is the root of the repository, relative to this directory.
const root = "../.."

// knownDockerfiles must be among the Dockerfiles that the test finds, so that
// a broken search cannot pass with no file.
var knownDockerfiles = []string{
	"Dockerfile",
	"Dockerfile.migrate",
	"tools/plantuml/Dockerfile",
}

// digest is the form of a digest. The form does not tell an image index from
// the manifest of one platform.
var digest = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

// findDockerfiles returns every file named Dockerfile or Dockerfile.* of the
// repository, relative to the root. It skips the directories whose names
// start with a dot, such as .git.
func findDockerfiles(t *testing.T) []string {
	t.Helper()
	var files []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != root && strings.HasPrefix(d.Name(), ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Name() == "Dockerfile" || strings.HasPrefix(d.Name(), "Dockerfile.") {
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			files = append(files, filepath.ToSlash(rel))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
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

// fromProblems returns one message for every FROM of the Dockerfile that does
// not name its image by tag and digest. A FROM of an earlier stage names no
// image, so it is no problem. The test reads one line at a time, so a FROM
// must name its image directly on its own line.
func fromProblems(dockerfile string) (froms int, problems []string) {
	stages := map[string]bool{}
	for line := range strings.Lines(dockerfile) {
		fields := strings.Fields(line)
		if len(fields) == 0 || !strings.EqualFold(fields[0], "FROM") {
			continue
		}
		froms++
		if fields[len(fields)-1] == `\` {
			problems = append(problems, fmt.Sprintf("FROM continues on the next line, write it on one line: %q", strings.TrimSpace(line)))
			continue
		}
		i := 1
		for i < len(fields) && strings.HasPrefix(fields[i], "--") {
			i++
		}
		if i == len(fields) {
			problems = append(problems, fmt.Sprintf("FROM names no image: %q", strings.TrimSpace(line)))
			continue
		}
		image := fields[i]
		switch {
		case strings.Contains(image, "$"):
			problems = append(problems, fmt.Sprintf("FROM names its image by a build argument, name it directly: %q", image))
		case stages[strings.ToLower(image)]:
			// An earlier stage of the same Dockerfile.
		case !pinned(image):
			problems = append(problems, fmt.Sprintf("FROM has no tag or no digest: %q", image))
		}
		// The stage name counts only for the later FROM lines.
		if i+2 < len(fields) && strings.EqualFold(fields[i+1], "AS") {
			stages[strings.ToLower(fields[i+2])] = true
		}
	}
	return froms, problems
}

func TestDockerfiles_PinEveryFromByTagAndDigest(t *testing.T) {
	files := findDockerfiles(t)
	for _, name := range knownDockerfiles {
		if !slices.Contains(files, name) {
			t.Errorf("Dockerfiles = %q, want %s among them", files, name)
		}
	}
	for _, name := range files {
		data, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		froms, problems := fromProblems(string(data))
		if froms == 0 {
			t.Errorf("%s has no FROM", name)
		}
		for _, p := range problems {
			t.Errorf("%s: %s", name, p)
		}
	}
}

func TestFromProblems(t *testing.T) {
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
		{"earlier stage", "FROM golang:1.27" + d + " AS build\nFROM Build AS debug\n", nil},
		{"tag only", "FROM alpine:3.23\n", []string{`FROM has no tag or no digest: "alpine:3.23"`}},
		{"tag only with a stage name", "FROM alpine:3.23 AS base\n", []string{`FROM has no tag or no digest: "alpine:3.23"`}},
		{"digest only", "FROM alpine" + d + "\n", []string{`FROM has no tag or no digest: "alpine` + d + `"`}},
		{"short digest", "FROM alpine:3.23@sha256:0123\n", []string{`FROM has no tag or no digest: "alpine:3.23@sha256:0123"`}},
		{"stage of the same FROM", "FROM base AS base\n", []string{`FROM has no tag or no digest: "base"`}},
		{"second stage", "FROM alpine:3.23" + d + "\nRUN true\nFROM golang:1.27\n", []string{`FROM has no tag or no digest: "golang:1.27"`}},
		{"build argument", "ARG BASE=alpine:3.23" + d + "\nFROM ${BASE}\n", []string{`FROM names its image by a build argument, name it directly: "${BASE}"`}},
		{"line continuation", "FROM \\\n  alpine:3.23" + d + "\n", []string{`FROM continues on the next line, write it on one line: "FROM \\"`}},
		{"no image", "FROM --platform=linux/amd64\n", []string{`FROM names no image: "FROM --platform=linux/amd64"`}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			froms, got := fromProblems(tt.dockerfile)
			if froms == 0 {
				t.Errorf("fromProblems(%q) found no FROM", tt.dockerfile)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("fromProblems(%q) = %q, want %q", tt.dockerfile, got, tt.want)
			}
		})
	}
}

// migrateSources is every source that Dockerfile.migrate copies from the build
// context. None of them holds a secret.
var migrateSources = []string{
	"go.mod", "go.sum", "cmd/", "internal/",
	"atlas.hcl", "internal/core/database/schema/migrations/", "config/p-switch.toml",
}

// The schema package checks that the image is Atlas.
func TestDockerfileMigrate_RunsMigrateWithoutSecret(t *testing.T) {
	data, err := os.ReadFile(filepath.Join(root, "Dockerfile.migrate"))
	if err != nil {
		t.Fatal(err)
	}
	var entrypoint string
	for line := range strings.Lines(string(data)) {
		fields := strings.Fields(line)
		if len(fields) == 0 || strings.HasPrefix(fields[0], "#") {
			continue
		}
		switch strings.ToUpper(fields[0]) {
		case "ENTRYPOINT":
			entrypoint = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), fields[0]))
		case "ENV", "ARG":
			// A value of ENV or ARG stays in the image or in its history.
			if upper := strings.ToUpper(line); strings.Contains(upper, "PASSWORD") || strings.Contains(upper, "SECRET") {
				t.Errorf("Dockerfile.migrate sets a secret: %q", strings.TrimSpace(line))
			}
		case "COPY", "ADD":
			args := fields[1:]
			fromStage := false
			for len(args) > 0 && strings.HasPrefix(args[0], "--") {
				fromStage = fromStage || strings.HasPrefix(args[0], "--from=")
				args = args[1:]
			}
			if fromStage {
				continue
			}
			for _, source := range args[:len(args)-1] {
				if !slices.Contains(migrateSources, source) {
					t.Errorf("Dockerfile.migrate copies %q, want only %q", source, migrateSources)
				}
			}
		}
	}
	if want := `["/usr/local/bin/p-switch", "migrate"]`; entrypoint != want {
		t.Errorf("ENTRYPOINT of Dockerfile.migrate = %s, want %s", entrypoint, want)
	}
	ignore, err := os.ReadFile(filepath.Join(root, ".dockerignore"))
	if err != nil {
		t.Fatal(err)
	}
	// The secret files of the local stack are in .local.
	if !slices.Contains(strings.Split(string(ignore), "\n"), ".local/") {
		t.Error(".dockerignore does not hold .local/, want the secret files out of the build context")
	}
}

// copiesContextOrScripts reports whether the source of a COPY or an ADD from
// the build context can be the whole context or a path under scripts/. Any
// source with a pattern counts, because a pattern can match scripts.
func copiesContextOrScripts(source string) bool {
	source = strings.Trim(source, `"[],`)
	source = strings.TrimPrefix(source, "./")
	return source == "" || source == "." || strings.ContainsAny(source, "*?[") ||
		strings.HasPrefix(source, "scripts")
}

// contextSources returns every source that the Dockerfile copies from the
// build context. A COPY or an ADD with --from copies from a stage or an image.
func contextSources(dockerfile string) []string {
	var sources []string
	joined := strings.ReplaceAll(dockerfile, "\\\n", " ")
	for line := range strings.Lines(joined) {
		fields := strings.Fields(line)
		if len(fields) == 0 || !slices.Contains([]string{"COPY", "ADD"}, strings.ToUpper(fields[0])) {
			continue
		}
		args := fields[1:]
		fromStage := false
		for len(args) > 0 && strings.HasPrefix(args[0], "--") {
			fromStage = fromStage || strings.HasPrefix(args[0], "--from=")
			args = args[1:]
		}
		if fromStage || len(args) < 2 {
			continue
		}
		sources = append(sources, args[:len(args)-1]...)
	}
	return sources
}

// withoutComments returns the YAML text without its comments. A # starts a
// comment at the start of a line or after a space or a tab.
func withoutComments(yaml string) string {
	var b strings.Builder
	for line := range strings.Lines(yaml) {
		for i := 0; i < len(line); i++ {
			if line[i] == '#' && (i == 0 || line[i-1] == ' ' || line[i-1] == '\t') {
				line = strings.TrimRight(line[:i], " \t") + "\n"
				break
			}
		}
		b.WriteString(line)
	}
	return b.String()
}

// sampleProblems returns one message for each way that the sample data of the
// development environment can reach production: a production image that
// copies it, the production Compose file that names it, the command that
// names the production directory, or a program file that names it.
func sampleProblems(dockerfiles map[string]string, deployCompose, sampleCommand string, goFiles map[string]string) []string {
	var problems []string
	for _, name := range slices.Sorted(maps.Keys(dockerfiles)) {
		for _, source := range contextSources(dockerfiles[name]) {
			if copiesContextOrScripts(source) {
				problems = append(problems, fmt.Sprintf("%s copies %q, want neither scripts/ nor the whole build context", name, source))
			}
		}
	}
	yaml := strings.ToLower(withoutComments(deployCompose))
	for _, word := range []string{"scripts/", "sample"} {
		if strings.Contains(yaml, word) {
			problems = append(problems, fmt.Sprintf("deploy/compose.yaml names %q", word))
		}
	}
	if strings.Contains(sampleCommand, "deploy/") {
		problems = append(problems, `scripts/sample.sh names "deploy/"`)
	}
	for _, name := range slices.Sorted(maps.Keys(goFiles)) {
		if strings.Contains(goFiles[name], "scripts/sample") {
			problems = append(problems, fmt.Sprintf("%s names %q", name, "scripts/sample"))
		}
	}
	return problems
}

// readSampleSources reads the files that sampleProblems checks.
func readSampleSources(t *testing.T) (dockerfiles map[string]string, deployCompose, sampleCommand string, goFiles map[string]string) {
	t.Helper()
	read := func(name string) string {
		data, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	// The production images come from the Dockerfiles at the top of the
	// repository.
	names, err := filepath.Glob(filepath.Join(root, "Dockerfile*"))
	if err != nil {
		t.Fatal(err)
	}
	dockerfiles = map[string]string{}
	for _, name := range names {
		dockerfiles[filepath.Base(name)] = read(filepath.Base(name))
	}
	for _, name := range []string{"Dockerfile", "Dockerfile.migrate"} {
		if _, ok := dockerfiles[name]; !ok {
			t.Fatalf("Dockerfiles at the top = %q, want %s among them", slices.Sorted(maps.Keys(dockerfiles)), name)
		}
	}
	goFiles = map[string]string{}
	for _, dir := range []string{"cmd", "internal"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() || !strings.HasSuffix(d.Name(), ".go") || strings.HasSuffix(d.Name(), "_test.go") {
				return nil
			}
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			goFiles[filepath.ToSlash(rel)] = read(rel)
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(goFiles) == 0 {
		t.Fatal("no Go file found under cmd/ and internal/")
	}
	return dockerfiles, read("deploy/compose.yaml"), read("scripts/sample.sh"), goFiles
}

func TestSampleData_NeverReachesProduction(t *testing.T) {
	for _, p := range sampleProblems(readSampleSources(t)) {
		t.Error(p)
	}
}

func TestSampleProblems(t *testing.T) {
	dockerfiles, deployCompose, sampleCommand, goFiles := readSampleSources(t)
	if got := sampleProblems(dockerfiles, deployCompose, sampleCommand, goFiles); len(got) != 0 {
		t.Fatalf("sampleProblems of the repository = %q, want none", got)
	}
	with := func(m map[string]string, name, content string) map[string]string {
		c := maps.Clone(m)
		c[name] = content
		return c
	}
	tests := []struct {
		name          string
		dockerfiles   map[string]string
		deployCompose string
		sampleCommand string
		goFiles       map[string]string
	}{
		{"Dockerfile copies scripts/", with(dockerfiles, "Dockerfile", dockerfiles["Dockerfile"]+"COPY scripts/ scripts/\n"), deployCompose, sampleCommand, goFiles},
		{"Dockerfile copies the whole context", with(dockerfiles, "Dockerfile", dockerfiles["Dockerfile"]+"COPY --chown=1:1 . /src\n"), deployCompose, sampleCommand, goFiles},
		{"Dockerfile.migrate copies a file of scripts/", with(dockerfiles, "Dockerfile.migrate", dockerfiles["Dockerfile.migrate"]+"COPY go.mod \\\n  ./scripts/sample/sample.sql /x/\n"), deployCompose, sampleCommand, goFiles},
		{"Dockerfile copies a pattern", with(dockerfiles, "Dockerfile", dockerfiles["Dockerfile"]+"COPY scr?pts/ /x/\n"), deployCompose, sampleCommand, goFiles},
		{"a new Dockerfile copies the whole context", with(dockerfiles, "Dockerfile.export", "FROM x\nCOPY . /src\n"), deployCompose, sampleCommand, goFiles},
		{"Dockerfile.migrate copies the whole context in the JSON form", with(dockerfiles, "Dockerfile.migrate", dockerfiles["Dockerfile.migrate"]+`ADD ["./", "/src"]`+"\n"), deployCompose, sampleCommand, goFiles},
		{"deploy/compose.yaml names scripts/", dockerfiles, deployCompose + "    volumes:\n      - ./scripts/:/scripts\n", sampleCommand, goFiles},
		{"deploy/compose.yaml names sample", dockerfiles, deployCompose + "  sample:\n    image: x\n", sampleCommand, goFiles},
		{"scripts/sample.sh names deploy/", dockerfiles, deployCompose, sampleCommand + "docker compose --file deploy/compose.yaml up\n", goFiles},
		{"a Go file names scripts/sample", dockerfiles, deployCompose, sampleCommand, with(goFiles, "internal/x/x.go", "package x\n\nconst f = \"scripts/sample/sample.sql\"\n")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := sampleProblems(tt.dockerfiles, tt.deployCompose, tt.sampleCommand, tt.goFiles); len(got) != 1 {
				t.Errorf("sampleProblems = %q, want one problem", got)
			}
		})
	}
	if got := withoutComments("# scripts/x\nkey: value # sample\nimage: x\t# scripts/\nurl: a#b\n"); got != "\nkey: value\nimage: x\nurl: a#b\n" {
		t.Errorf("withoutComments = %q", got)
	}
}
