package sample

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// gitEnv is the environment of git in these tests. It has no GIT_ variable
// of the caller, such as the GIT_DIR of a hook, and no global or system
// configuration, so that no setting of the machine changes the repository,
// the object format, or the names.
func gitEnv(ceiling string) []string {
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "GIT_") {
			env = append(env, kv)
		}
	}
	return append(env,
		"GIT_CONFIG_GLOBAL="+os.DevNull,
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CEILING_DIRECTORIES="+ceiling,
	)
}

// runGit runs git with the arguments args in the directory dir and returns
// its output without the trailing newline.
func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = gitEnv(filepath.Dir(dir))
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSuffix(string(out), "\n")
}

// newRepo returns the top directory of a new git repository with one commit,
// in the object format format.
func newRepo(t *testing.T, format string) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	runGit(t, dir, "init", "--quiet", "--object-format="+format, "--initial-branch=main")
	runGit(t, dir, "-c", "user.name=test", "-c", "user.email=test@example.com",
		"commit", "--quiet", "--allow-empty", "--message=init")
	return dir
}

// projectFrom returns the project name that scripts/lib/stack.sh sets for the
// worktree root, when the file runs in the directory dir. git looks for a
// repository up to the parent of root, the directory of the test.
func projectFrom(t *testing.T, root, dir string) string {
	t.Helper()
	stack, err := filepath.Abs(filepath.Join("..", "lib", "stack.sh"))
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("sh", "-c", `. "$1" && printf '%s' "$project"`, "sh", stack)
	cmd.Dir = dir
	cmd.Env = append(gitEnv(filepath.Dir(root)), "root="+root)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("stack.sh in %s: %v\n%s", dir, err, out)
	}
	return string(out)
}

// sha256Blob returns the SHA-256 object name of a git blob with the content
// content.
func sha256Blob(content string) string {
	sum := sha256.Sum256(fmt.Appendf(nil, "blob %d\x00%s", len(content), content))
	return hex.EncodeToString(sum[:])
}

func TestStack_DetachedHeadGivesOneProjectFromEveryDirectory(t *testing.T) {
	// SHA-256 differs from the default SHA-1 of git outside a repository and
	// of the other repository, so a hash in the current directory differs.
	root := newRepo(t, "sha256")
	runGit(t, root, "checkout", "--quiet", "--detach")
	want := "p-switch-detached-" + sha256Blob(runGit(t, root, "rev-parse", "--show-toplevel"))[:8]

	outside, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for name, dir := range map[string]string{
		"the worktree":                   root,
		"a subdirectory of the worktree": mkdir(t, filepath.Join(root, "sub")),
		"a directory outside git":        outside,
		"another SHA-1 repository":       newRepo(t, "sha1"),
	} {
		if got := projectFrom(t, root, dir); got != want {
			t.Errorf("project from %s = %q, want %q", name, got, want)
		}
	}
}

func TestStack_BranchGivesItsNameFromEveryDirectory(t *testing.T) {
	root := newRepo(t, "sha1")
	runGit(t, root, "checkout", "--quiet", "-b", "Feature/Sample_Data")
	const want = "p-switch-feature-sample-data"

	outside, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for name, dir := range map[string]string{
		"the worktree":            root,
		"a directory outside git": outside,
	} {
		if got := projectFrom(t, root, dir); got != want {
			t.Errorf("project from %s = %q, want %q", name, got, want)
		}
	}
}

// mkdir creates the directory dir and returns it.
func mkdir(t *testing.T, dir string) string {
	t.Helper()
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}
