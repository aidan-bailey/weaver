package codeintel

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// realGitDir is the directory of the git binary on the test process's PATH,
// the pathEnv a Git under test is given.
func realGitDir(t *testing.T) string {
	t.Helper()
	p, err := exec.LookPath("git")
	if err != nil {
		t.Skipf("git is not installed: %v", err)
	}
	return filepath.Dir(p)
}

// testGit returns a Git over the real git binary.
func testGit(t *testing.T) *Git {
	t.Helper()
	return NewGit(realGitDir(t))
}

// runGit runs the real git in dir with an author identity from the
// environment, not from any global config, and returns its trimmed output.
func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.com",
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

// newMirror creates a bare repository under a temp dir whose HEAD points at
// main, as the fetcher's mirrors do. commit writes files (path to content) in
// a scratch working repository, commits them on main, pushes to the mirror
// and returns the new commit's id.
func newMirror(t *testing.T) (dir string, commit func(files map[string]string) string) {
	t.Helper()
	root := t.TempDir()
	return newMirrorAt(t, filepath.Join(root, "mirror.git"), filepath.Join(root, "work"))
}

// newMirrorAt is newMirror with the bare repository at dir and the scratch
// working repository at work.
func newMirrorAt(t *testing.T, dir, work string) (string, func(files map[string]string) string) {
	t.Helper()
	root := filepath.Dir(dir)
	runGit(t, root, "init", "--bare", "--initial-branch=main", dir)
	runGit(t, root, "init", "--initial-branch=main", work)
	commit := func(files map[string]string) string {
		t.Helper()
		for name, content := range files {
			p := filepath.Join(work, filepath.FromSlash(name))
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		runGit(t, work, "add", "-A")
		runGit(t, work, "commit", "-m", "test commit")
		runGit(t, work, "push", dir, "main")
		return runGit(t, work, "rev-parse", "HEAD")
	}
	return dir, commit
}

// readFile returns the content of a file of a checkout.
func readFile(t *testing.T, dir, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(name)))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
