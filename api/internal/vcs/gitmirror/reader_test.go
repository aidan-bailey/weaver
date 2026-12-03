package gitmirror

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

var hex40 = regexp.MustCompile(`^[0-9a-f]{40}$`)

// newMirror builds a bare mirror of an upstream with branches main and
// feature and tag v1, where main also holds README.md, src/a.go and src/b.go.
func newMirror(t *testing.T) (root string, id uuid.UUID) {
	t.Helper()
	up := newUpstream(t)
	if err := os.MkdirAll(filepath.Join(up, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		"README.md": "hello\n",
		"src/a.go":  "package src\n",
		"src/b.go":  "package src\n\nfunc B() {}\n",
	} {
		if err := os.WriteFile(filepath.Join(up, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	gitT(t, up, "add", "README.md", "src")
	gitT(t, up, "commit", "--quiet", "-m", "files")
	root = t.TempDir()
	id = uuid.New()
	gitT(t, root, "clone", "--quiet", "--bare", up, filepath.Join(root, id.String()+".git"))
	return root, id
}

func revParse(t *testing.T, root string, id uuid.UUID, rev string) string {
	t.Helper()
	return gitT(t, filepath.Join(root, id.String()+".git"), "rev-parse", rev)
}

func TestReader_Branches(t *testing.T) {
	root, id := newMirror(t)
	r := NewReader(ReaderOptions{Root: root})
	branches, def, err := r.Branches(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, b := range branches {
		names = append(names, b.Name)
		if !hex40.MatchString(b.Commit) {
			t.Errorf("branch %s commit = %q, want 40 hex", b.Name, b.Commit)
		}
		if want := revParse(t, root, id, "refs/heads/"+b.Name); b.Commit != want {
			t.Errorf("branch %s commit = %s, want %s", b.Name, b.Commit, want)
		}
	}
	if want := []string{"feature", "main"}; !reflect.DeepEqual(names, want) {
		t.Errorf("branches = %v, want %v", names, want)
	}
	if def != "main" {
		t.Errorf("default = %q, want main", def)
	}
}

// A tag named like a branch must not change the branch's name in the listing.
func TestReader_Branches_TagWithBranchName(t *testing.T) {
	root, id := newMirror(t)
	gitT(t, filepath.Join(root, id.String()+".git"), "tag", "main", "refs/heads/feature")
	r := NewReader(ReaderOptions{Root: root})
	branches, def, err := r.Branches(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	if len(branches) != 2 || branches[1].Name != "main" || def != "main" {
		t.Errorf("branches = %v, default = %q", branches, def)
	}
	got, err := r.Resolve(context.Background(), id, "")
	if err != nil || got.Name != "main" || got.Commit != branches[1].Commit {
		t.Errorf("Resolve(\"\") = %+v, %v; want the main branch's commit", got, err)
	}
}

func newEmptyMirror(t *testing.T) (string, uuid.UUID) {
	t.Helper()
	root := t.TempDir()
	id := uuid.New()
	gitT(t, root, "init", "--quiet", "--bare", filepath.Join(root, id.String()+".git"))
	return root, id
}

func TestReader_Branches_EmptyMirror(t *testing.T) {
	root, id := newEmptyMirror(t)
	branches, def, err := NewReader(ReaderOptions{Root: root}).Branches(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	if len(branches) != 0 || def != "main" {
		t.Errorf("branches = %v, default = %q; want none and main", branches, def)
	}
}

func TestReader_Resolve(t *testing.T) {
	root, id := newMirror(t)
	r := NewReader(ReaderOptions{Root: root})
	ctx := context.Background()
	for _, tc := range []struct{ ref, wantName, wantRev string }{
		{"", "main", "refs/heads/main"},
		{"main", "main", "refs/heads/main"},
		{"feature", "feature", "refs/heads/feature"},
		{"v1", "v1", "refs/tags/v1^{commit}"},
	} {
		got, err := r.Resolve(ctx, id, tc.ref)
		if err != nil {
			t.Errorf("Resolve(%q): %v", tc.ref, err)
			continue
		}
		if got.Name != tc.wantName || got.Commit != revParse(t, root, id, tc.wantRev) {
			t.Errorf("Resolve(%q) = %+v, want {%s %s}", tc.ref, got, tc.wantName, revParse(t, root, id, tc.wantRev))
		}
	}
	if _, err := r.Resolve(ctx, id, "nope"); !errors.Is(err, ErrRefNotFound) {
		t.Errorf("Resolve(nope) = %v, want ErrRefNotFound", err)
	}
	if _, err := r.Resolve(ctx, id, "--output=/tmp/x"); !errors.Is(err, ErrInvalidRef) {
		t.Errorf("Resolve(--output) = %v, want ErrInvalidRef", err)
	}
}

func TestReader_Resolve_AnnotatedTagIsPeeled(t *testing.T) {
	root, id := newMirror(t)
	gitDir := filepath.Join(root, id.String()+".git")
	gitT(t, gitDir, "tag", "-a", "-m", "release", "v2", "refs/heads/feature")
	got, err := NewReader(ReaderOptions{Root: root}).Resolve(context.Background(), id, "v2")
	if err != nil {
		t.Fatal(err)
	}
	if want := revParse(t, root, id, "refs/heads/feature"); got.Commit != want {
		t.Errorf("annotated tag commit = %s, want the peeled commit %s", got.Commit, want)
	}
}

func TestReader_Resolve_TagToNonCommitIsNotFound(t *testing.T) {
	root, id := newMirror(t)
	gitDir := filepath.Join(root, id.String()+".git")
	gitT(t, gitDir, "tag", "tree-tag", "refs/heads/main^{tree}")
	if _, err := NewReader(ReaderOptions{Root: root}).Resolve(context.Background(), id, "tree-tag"); !errors.Is(err, ErrRefNotFound) {
		t.Errorf("Resolve(tree-tag) = %v, want ErrRefNotFound", err)
	}
}

func TestReader_Resolve_EmptyMirror(t *testing.T) {
	root, id := newEmptyMirror(t)
	if _, err := NewReader(ReaderOptions{Root: root}).Resolve(context.Background(), id, ""); !errors.Is(err, ErrRefNotFound) {
		t.Errorf("Resolve(\"\") on an empty mirror = %v, want ErrRefNotFound", err)
	}
}

func TestReader_MissingMirror(t *testing.T) {
	r := NewReader(ReaderOptions{Root: t.TempDir()})
	id := uuid.New()
	if r.Exists(id) {
		t.Error("Exists = true for an unknown id")
	}
	if _, _, err := r.Branches(context.Background(), id); !errors.Is(err, ErrMirrorMissing) {
		t.Errorf("Branches = %v, want ErrMirrorMissing", err)
	}
	if _, err := r.Resolve(context.Background(), id, "main"); !errors.Is(err, ErrMirrorMissing) {
		t.Errorf("Resolve = %v, want ErrMirrorMissing", err)
	}
}

func TestReader_Exists(t *testing.T) {
	root, id := newMirror(t)
	r := NewReader(ReaderOptions{Root: root})
	if !r.Exists(id) {
		t.Error("Exists = false for a mirror on disk")
	}
	// A file where the directory should be is not a mirror.
	other := uuid.New()
	if err := os.WriteFile(filepath.Join(root, other.String()+".git"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if r.Exists(other) {
		t.Error("Exists = true for a plain file")
	}
}

func TestReader_RejectsUnlistedSubcommands(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "started")
	r := NewReader(ReaderOptions{Root: t.TempDir(), GitPath: fakeGit(t, "touch "+marker)})
	for _, sub := range []string{"fetch", "push", "config", "init", "ls-remote", "count-objects", ""} {
		_, _, _, err := r.runner.run(context.Background(), t.TempDir(), 1024, sub)
		if !errors.Is(err, ErrSubcommandNotAllowed) {
			t.Errorf("run(%q) error = %v, want ErrSubcommandNotAllowed", sub, err)
		}
	}
	if _, _, _, err := r.runner.run(context.Background(), t.TempDir(), 1024); !errors.Is(err, ErrSubcommandNotAllowed) {
		t.Errorf("run() error = %v, want ErrSubcommandNotAllowed", err)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Error("a process was started for a refused subcommand")
	}
	// The six listed subcommands do start.
	for _, sub := range []string{"for-each-ref", "rev-parse", "symbolic-ref", "ls-tree", "cat-file", "grep"} {
		os.Remove(marker)
		if _, _, _, err := r.runner.run(context.Background(), t.TempDir(), 1024, sub); err != nil {
			t.Errorf("run(%q): %v", sub, err)
		}
		if _, err := os.Stat(marker); err != nil {
			t.Errorf("run(%q) started no process", sub)
		}
	}
}

func TestReader_EnvHasNoCredentialsOrNetworkConfig(t *testing.T) {
	t.Setenv("GIT_DIR", "/nonexistent")
	t.Setenv("GITHUB_TOKEN", "ghp_secret")
	t.Setenv("GIT_CONFIG_COUNT", "99")
	env := NewReader(ReaderOptions{Root: t.TempDir()}).runner.env()
	have := map[string]bool{}
	for _, kv := range env {
		have[kv] = true
		if strings.Contains(kv, "ghp_secret") || strings.HasPrefix(kv, "GIT_DIR=") || strings.HasPrefix(kv, "GITHUB_TOKEN=") {
			t.Errorf("env leaks %q", kv)
		}
		if strings.Contains(kv, "extraHeader") || strings.Contains(kv, "insteadOf") || strings.Contains(kv, "credential") {
			t.Errorf("env has network configuration %q", kv)
		}
	}
	for _, want := range []string{
		"GIT_LITERAL_PATHSPECS=1", "GIT_NO_LAZY_FETCH=1", "LC_ALL=C", "GIT_TERMINAL_PROMPT=0",
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_COUNT=1",
		"GIT_CONFIG_KEY_0=safe.directory", "GIT_CONFIG_VALUE_0=*",
	} {
		if !have[want] {
			t.Errorf("env lacks %q: %v", want, env)
		}
	}
}

func TestReader_Busy(t *testing.T) {
	started := filepath.Join(t.TempDir(), "started")
	git := fakeGit(t, "touch "+started+"\nexec sleep 2")
	r := NewReader(ReaderOptions{Root: t.TempDir(), GitPath: git, MaxConcurrent: 1, Timeout: 200 * time.Millisecond})

	// The holder gets a longer deadline than the reader's, so it still owns
	// the one slot when the second call's deadline runs out.
	holder := *r.runner
	holder.timeout = 5 * time.Second
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		holder.run(ctx, t.TempDir(), 1024, "rev-parse")
	}()
	t.Cleanup(func() { cancel(); <-done })
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := os.Stat(started); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the holding git never started")
		}
		time.Sleep(10 * time.Millisecond)
	}

	begin := time.Now()
	_, _, _, err := r.runner.run(context.Background(), t.TempDir(), 1024, "rev-parse")
	if !errors.Is(err, ErrBusy) {
		t.Fatalf("second call = %v, want ErrBusy", err)
	}
	if took := time.Since(begin); took > time.Second {
		t.Errorf("ErrBusy took %v, want about the 200ms timeout", took)
	}
}

func TestReadRunner_TimesOutARunningGit(t *testing.T) {
	r := NewReader(ReaderOptions{Root: t.TempDir(), GitPath: fakeGit(t, "sleep 30 &\nsleep 30"), Timeout: 200 * time.Millisecond})
	begin := time.Now()
	_, _, _, err := r.runner.run(context.Background(), t.TempDir(), 1024, "rev-parse")
	if !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, ErrBusy) {
		t.Errorf("err = %v, want a deadline error that is not ErrBusy", err)
	}
	if took := time.Since(begin); took > 3*time.Second {
		t.Errorf("took %v: the process group was not killed", took)
	}
}

func TestReadRunner_CallerCancel(t *testing.T) {
	r := NewReader(ReaderOptions{Root: t.TempDir(), GitPath: fakeGit(t, "sleep 30")})
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	// The caller's own deadline is a cancellation of the call, whichever
	// stage it lands in; it must not be reported as ErrBusy.
	_, _, _, err := r.runner.run(ctx, t.TempDir(), 1024, "rev-parse")
	if err == nil || errors.Is(err, ErrBusy) {
		t.Errorf("err = %v, want a non-busy error", err)
	}
}

func TestReadRunner_TruncatesAndKillsGit(t *testing.T) {
	// Endless output: only the cap can stop it, by killing the process group.
	git := fakeGit(t, "yes abcdefghij")
	r := NewReader(ReaderOptions{Root: t.TempDir(), GitPath: git, Timeout: 10 * time.Second})
	begin := time.Now()
	out, truncated, code, err := r.runner.run(context.Background(), t.TempDir(), 100, "cat-file")
	if err != nil || !truncated || code != 0 {
		t.Fatalf("run = truncated %v, code %d, err %v; want truncated, 0, nil", truncated, code, err)
	}
	if len(out) != 100 || !strings.HasPrefix(string(out), "abcdefghij\n") {
		t.Errorf("out = %d bytes %q, want the first 100", len(out), out)
	}
	if took := time.Since(begin); took > 5*time.Second {
		t.Errorf("took %v: git was not killed at the cap", took)
	}
}

func TestReadRunner_ExactCapIsNotTruncated(t *testing.T) {
	r := NewReader(ReaderOptions{Root: t.TempDir(), GitPath: fakeGit(t, "printf 0123456789")})
	out, truncated, _, err := r.runner.run(context.Background(), t.TempDir(), 10, "cat-file")
	if err != nil || truncated || string(out) != "0123456789" {
		t.Errorf("run = %q, truncated %v, err %v", out, truncated, err)
	}
}

func TestReadRunner_NonZeroExit(t *testing.T) {
	// A message that looks like a network failure stays a plain git error.
	git := fakeGit(t, "echo partial; echo 'fatal: Authentication failed' >&2; exit 3")
	r := NewReader(ReaderOptions{Root: t.TempDir(), GitPath: git})
	out, truncated, code, err := r.runner.run(context.Background(), t.TempDir(), 1024, "cat-file")
	if err == nil || code != 3 || truncated || strings.TrimSpace(string(out)) != "partial" {
		t.Fatalf("run = %q, truncated %v, code %d, err %v", out, truncated, code, err)
	}
	if !strings.Contains(err.Error(), "Authentication failed") {
		t.Errorf("err = %v, want git's stderr", err)
	}
}

func TestReadRunner_StartFailure(t *testing.T) {
	r := NewReader(ReaderOptions{Root: t.TempDir(), GitPath: "/nonexistent/git"})
	_, _, code, err := r.runner.run(context.Background(), t.TempDir(), 1024, "rev-parse")
	if err == nil || code == 0 {
		t.Errorf("run = code %d, err %v; want a failure", code, err)
	}
}

func TestReader_GitFailureSurfaces(t *testing.T) {
	// A directory that exists but is no repository: git fails, and the error
	// is neither "not found" nor "missing".
	root := t.TempDir()
	id := uuid.New()
	if err := os.Mkdir(filepath.Join(root, id.String()+".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	r := NewReader(ReaderOptions{Root: root})
	if _, _, err := r.Branches(context.Background(), id); err == nil || errors.Is(err, ErrMirrorMissing) {
		t.Errorf("Branches = %v, want a git failure", err)
	}
	_, err := r.Resolve(context.Background(), id, "main")
	if err == nil || errors.Is(err, ErrRefNotFound) {
		t.Errorf("Resolve = %v, want a git failure, not ErrRefNotFound", err)
	}
}

func TestNewReader_Defaults(t *testing.T) {
	r := NewReader(ReaderOptions{Root: "/x"})
	if r.runner.gitPath != "git" || cap(r.runner.slots) != 8 || r.runner.timeout != 10*time.Second {
		t.Errorf("defaults = %q, %d, %v", r.runner.gitPath, cap(r.runner.slots), r.runner.timeout)
	}
}
