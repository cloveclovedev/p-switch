// Package backuptest runs the pg_dump of a container for the tests of the
// dump.
package backuptest

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mkuri/p-switch/internal/core/database/databasetest"
)

// Image holds the pg_dump and the pg_restore of the tests. It is the image of
// the server of databasetest. Its major version is the one of the client of
// Dockerfile.
const Image = databasetest.Image

// DockerHost is the name of the host of the tests inside a container. Give
// it as the host of the database to the pg_dump of PGDump.
const DockerHost = "host.docker.internal"

// PGDump writes a script that runs pg_dump in a container of Image, and
// returns the path of the script. tmp is the temporary directory of the dump,
// and the test sets TMPDIR to it. The script writes what it saw into the
// directory log: its arguments (args), its environment (env), and the mode of
// the pass file (passfile).
//
// The container has a read-only file system, and sees only tmp, also
// read-only. pg_dump writes the dump to its output, and the script writes that
// output to the file of --file on the host. A bind mount of the inbox would
// let a cache of the container see a file that the host renamed. The container
// runs with the user and the group of the test, which have no name in it.
func PGDump(t *testing.T, tmp, log string) string {
	t.Helper()
	docker, err := exec.LookPath("docker")
	if err != nil {
		t.Fatal(err)
	}
	// The script gets only the environment that the dump gives pg_dump, so
	// it sets what the docker client needs after it records that environment.
	var env strings.Builder
	for _, name := range []string{"HOME", "DOCKER_HOST", "DOCKER_CONTEXT", "DOCKER_CONFIG"} {
		if value, ok := os.LookupEnv(name); ok {
			fmt.Fprintf(&env, "export %s=%s\n", name, quote(value))
		}
	}
	script := fmt.Sprintf(`#!/bin/sh
printf '%%s\n' "$@" > %[1]s/args
env > %[1]s/env
ls -ln "$PGPASSFILE" > %[1]s/passfile
%[2]s
# Move --file and its value out of the arguments.
file=
n=$#
while [ "$n" -gt 0 ]; do
  arg=$1
  shift
  n=$((n - 1))
  if [ "$arg" = --file ]; then
    file=$1
    shift
    n=$((n - 1))
    continue
  fi
  set -- "$@" "$arg"
done
exec %[3]s run --rm --read-only --user %[4]d:%[5]d \
  --add-host %[6]s:host-gateway \
  -v %[7]s:%[7]s:ro -e PGPASSFILE -e PGSSLMODE -e PGCONNECT_TIMEOUT \
  %[8]s pg_dump "$@" > "$file"
`, quote(log), env.String(), quote(docker), os.Getuid(), os.Getgid(), DockerHost,
		quote(tmp), Image)
	path := filepath.Join(t.TempDir(), "pg_dump")
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

// quote quotes value for the shell.
func quote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}

// RestoreList runs pg_restore --list of Image on the dump at path, and
// returns its output.
func RestoreList(t *testing.T, path string) string {
	t.Helper()
	dir := filepath.Dir(path)
	out, err := exec.CommandContext(t.Context(), "docker", "run", "--rm",
		"-v", dir+":"+dir+":ro", Image, "pg_restore", "--list", path).CombinedOutput()
	if err != nil {
		t.Fatalf("pg_restore --list: %v\n%s", err, out)
	}
	return string(out)
}
