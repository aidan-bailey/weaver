package gitmirror

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/rs/zerolog"

	"github.com/aidan-bailey/weaver/internal/model"
)

var hex40 = regexp.MustCompile(`^[0-9a-f]{40}$`)

// newMirror builds a bare mirror of an upstream with branches main and
// feature and tag v1, where main also holds README.md, src/a.go, src/b.go,
// bin.dat (binary), noeol.txt (no trailing newline), link (a symlink to
// README.md) and weird/:(glob)x.txt (a name made of pathspec magic).
func newMirror(t *testing.T) (root string, id uuid.UUID) {
	t.Helper()
	return newMirrorWith(t, nil)
}

// newMirrorWith is newMirror with extra files committed to main as well.
func newMirrorWith(t *testing.T, extra map[string]string) (root string, id uuid.UUID) {
	t.Helper()
	up := newUpstream(t)
	files := map[string]string{
		"README.md":          "hello\n",
		"src/a.go":           "package src\n",
		"src/b.go":           "package src\n\nfunc B() {}\n",
		"bin.dat":            "ab\x00cd",
		"noeol.txt":          "a\nb",
		"weird/:(glob)x.txt": "magic\n",
	}
	for name, body := range extra {
		files[name] = body
	}
	var names []string
	for name, body := range files {
		full := filepath.Join(up, name)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		names = append(names, name)
	}
	if err := os.Symlink("README.md", filepath.Join(up, "link")); err != nil {
		t.Fatal(err)
	}
	names = append(names, "link")
	gitT(t, up, append([]string{"add", "--"}, names...)...)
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

func TestReader_Refs(t *testing.T) {
	root, id := newMirror(t)
	r := NewReader(ReaderOptions{Root: root})
	refs, err := r.Refs(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, b := range refs.Branches {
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
	if refs.DefaultBranch != "main" {
		t.Errorf("default = %q, want main", refs.DefaultBranch)
	}
}

// Tags come sorted, an annotated tag reports the commit it peels to, and a
// short listing is not truncated.
func TestReader_Refs_Tags(t *testing.T) {
	root, id := newMirror(t)
	gitT(t, filepath.Join(root, id.String()+".git"), "tag", "-a", "v2", "-m", "annotated", "refs/heads/feature")
	r := NewReader(ReaderOptions{Root: root})
	refs, err := r.Refs(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tg := range refs.Tags {
		names = append(names, tg.Name)
		if want := revParse(t, root, id, "refs/tags/"+tg.Name+"^{commit}"); tg.Commit != want {
			t.Errorf("tag %s commit = %s, want the peeled commit %s", tg.Name, tg.Commit, want)
		}
	}
	if want := []string{"v1", "v2"}; !reflect.DeepEqual(names, want) {
		t.Errorf("tags = %v, want %v", names, want)
	}
	if refs.Truncated {
		t.Error("Truncated = true, want false")
	}
}

// A list cut at the output cap is reported as Truncated, whichever of the
// branch and tag lists it is, and the line the cut left half-written is dropped.
func TestReader_Refs_Truncated(t *testing.T) {
	const refsCap = 100 // two or three ref lines at most; feature and main alone take 95 bytes
	cases := []struct {
		name     string
		branches []string
		tags     []string
	}{
		{name: "branches cut", branches: []string{"b1", "b2", "b3", "b4"}},
		{name: "tags cut", tags: []string{"t1", "t2", "t3", "t4", "t5"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root, id := newMirror(t)
			dir := filepath.Join(root, id.String()+".git")
			for _, b := range tc.branches {
				gitT(t, dir, "branch", b, "refs/heads/main")
			}
			for _, tg := range tc.tags {
				gitT(t, dir, "tag", tg, "refs/heads/main")
			}
			r := NewReader(ReaderOptions{Root: root})
			full, err := r.Refs(context.Background(), id)
			if err != nil {
				t.Fatal(err)
			}
			if full.Truncated {
				t.Fatal("Truncated = true with the default cap, want false")
			}

			r.maxRefsOut = refsCap
			cut, err := r.Refs(context.Background(), id)
			if err != nil {
				t.Fatal(err)
			}
			if !cut.Truncated {
				t.Error("Truncated = false, want true")
			}
			if len(cut.Branches) >= len(full.Branches) && len(cut.Tags) >= len(full.Tags) {
				t.Errorf("cut = %d branches, %d tags; want fewer than the full %d, %d", len(cut.Branches), len(cut.Tags), len(full.Branches), len(full.Tags))
			}
			for _, pair := range [][2][]model.CodeBranch{{cut.Branches, full.Branches}, {cut.Tags, full.Tags}} {
				for _, ref := range pair[0] {
					if !slices.Contains(pair[1], ref) {
						t.Errorf("ref %+v is not a real ref; the cut left a partial record", ref)
					}
				}
			}
		})
	}
}

// A tag named like a branch must not change the branch's name in the listing.
func TestReader_Refs_TagWithBranchName(t *testing.T) {
	root, id := newMirror(t)
	gitT(t, filepath.Join(root, id.String()+".git"), "tag", "main", "refs/heads/feature")
	r := NewReader(ReaderOptions{Root: root})
	refs, err := r.Refs(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	branches := refs.Branches
	if len(branches) != 2 || branches[1].Name != "main" || refs.DefaultBranch != "main" {
		t.Errorf("branches = %v, default = %q", branches, refs.DefaultBranch)
	}
	if !slices.ContainsFunc(refs.Tags, func(tg model.CodeBranch) bool { return tg.Name == "main" }) {
		t.Errorf("tags = %v, want one named main", refs.Tags)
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

func TestReader_Refs_EmptyMirror(t *testing.T) {
	root, id := newEmptyMirror(t)
	refs, err := NewReader(ReaderOptions{Root: root}).Refs(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	if len(refs.Branches) != 0 || refs.DefaultBranch != "main" {
		t.Errorf("branches = %v, default = %q; want none and main", refs.Branches, refs.DefaultBranch)
	}
	if len(refs.Tags) != 0 || refs.Tags == nil {
		t.Errorf("tags = %#v, want an empty non-nil slice", refs.Tags)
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
	if _, err := r.Refs(context.Background(), id); !errors.Is(err, ErrMirrorMissing) {
		t.Errorf("Refs = %v, want ErrMirrorMissing", err)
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
	for _, sub := range []string{"fetch", "push", "config", "init", "ls-remote", "count-objects", "log", "merge-tree", "format-patch", ""} {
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
	// The nine listed subcommands do start, and they are the whole list: a
	// tenth must fail here until someone has judged it can neither write nor
	// reach the network.
	listed := []string{"for-each-ref", "rev-parse", "symbolic-ref", "ls-tree", "cat-file", "grep", "rev-list", "diff", "merge-base"}
	if len(readAllowed) != len(listed) {
		t.Errorf("readAllowed has %d subcommands, want exactly %v", len(readAllowed), listed)
	}
	for _, sub := range listed {
		if !readAllowed[sub] {
			t.Errorf("readAllowed lacks %q", sub)
		}
	}
	for _, sub := range listed {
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
	env := NewReader(ReaderOptions{Root: t.TempDir()}).runner.env("/mirrors/x.git")
	have := map[string]bool{}
	for _, kv := range env {
		have[kv] = true
		if strings.Contains(kv, "ghp_secret") || (strings.HasPrefix(kv, "GIT_DIR=") && kv != "GIT_DIR=/mirrors/x.git") || strings.HasPrefix(kv, "GITHUB_TOKEN=") {
			t.Errorf("env leaks %q", kv)
		}
		if strings.Contains(kv, "extraHeader") || strings.Contains(kv, "insteadOf") || strings.Contains(kv, "credential") {
			t.Errorf("env has network configuration %q", kv)
		}
	}
	for _, want := range []string{
		"GIT_LITERAL_PATHSPECS=1", "GIT_NO_LAZY_FETCH=1", "LC_ALL=C", "GIT_TERMINAL_PROMPT=0",
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_COUNT=1",
		"GIT_CONFIG_KEY_0=safe.directory", "GIT_CONFIG_VALUE_0=*",
		// git is pointed at the mirror, so it never searches parent directories.
		"GIT_DIR=/mirrors/x.git",
	} {
		if !have[want] {
			t.Errorf("env lacks %q: %v", want, env)
		}
	}
}

// holdSlot starts a git that sleeps while holding r's only slot and returns
// once it is running. The holder gets a longer deadline than the reader's, so
// it still owns the slot when another call's deadline runs out.
func holdSlot(t *testing.T, r *Reader) {
	t.Helper()
	started := filepath.Join(t.TempDir(), "started")
	holder := *r.runner
	holder.timeout = 5 * time.Second
	holder.gitPath = fakeGit(t, "touch "+started+"\nexec sleep 2")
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
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the holding git never started")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestReader_Busy(t *testing.T) {
	r := NewReader(ReaderOptions{Root: t.TempDir(), MaxConcurrent: 1, Timeout: 200 * time.Millisecond})
	holdSlot(t, r)
	begin := time.Now()
	_, _, _, err := r.runner.run(context.Background(), t.TempDir(), 1024, "rev-parse")
	if !errors.Is(err, ErrBusy) {
		t.Fatalf("second call = %v, want ErrBusy", err)
	}
	if took := time.Since(begin); took > time.Second {
		t.Errorf("ErrBusy took %v, want about the 200ms timeout", took)
	}
}

// The caller's own deadline or cancellation while waiting for a slot is the
// caller's error, not ErrBusy; only the reader's timeout is "busy".
func TestReader_WaitStageCallerContext(t *testing.T) {
	r := NewReader(ReaderOptions{Root: t.TempDir(), MaxConcurrent: 1, Timeout: 5 * time.Second})
	holdSlot(t, r)

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	_, _, _, err := r.runner.run(ctx, t.TempDir(), 1024, "rev-parse")
	if !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, ErrBusy) {
		t.Errorf("caller deadline while waiting = %v, want DeadlineExceeded and not ErrBusy", err)
	}

	ctx, cancel = context.WithCancel(context.Background())
	time.AfterFunc(100*time.Millisecond, cancel)
	_, _, _, err = r.runner.run(ctx, t.TempDir(), 1024, "rev-parse")
	if !errors.Is(err, context.Canceled) || errors.Is(err, ErrBusy) {
		t.Errorf("caller cancel while waiting = %v, want Canceled and not ErrBusy", err)
	}
}

func TestReadRunner_TimesOutARunningGit(t *testing.T) {
	r := NewReader(ReaderOptions{Root: t.TempDir(), GitPath: fakeGit(t, "sleep 30 &\nsleep 30"), Timeout: 200 * time.Millisecond})
	begin := time.Now()
	_, _, _, err := r.runner.run(context.Background(), t.TempDir(), 1024, "rev-parse")
	if !errors.Is(err, ErrTimeout) || errors.Is(err, ErrBusy) || errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v, want ErrTimeout, which is neither ErrBusy nor the caller's DeadlineExceeded", err)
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
	if !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, ErrBusy) || errors.Is(err, ErrTimeout) {
		t.Errorf("err = %v, want the caller's DeadlineExceeded, not ErrBusy or ErrTimeout", err)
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
	if _, err := r.Refs(context.Background(), id); err == nil || errors.Is(err, ErrMirrorMissing) {
		t.Errorf("Refs = %v, want a git failure", err)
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

// A mirror directory that is not a repository must not make git read the
// repository that happens to enclose it.
func TestReader_DoesNotWalkUpToAParentRepo(t *testing.T) {
	outer := t.TempDir()
	gitT(t, outer, "init", "--quiet")
	gitT(t, outer, "commit", "--allow-empty", "--quiet", "-m", "outer")
	root := filepath.Join(outer, "mirrors")
	id := uuid.New()
	if err := os.MkdirAll(filepath.Join(root, id.String()+".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	r := NewReader(ReaderOptions{Root: root})
	if refs, err := r.Refs(context.Background(), id); err == nil {
		t.Errorf("Refs read the parent repository: %v", refs)
	}
	got, err := r.Resolve(context.Background(), id, "main")
	if err == nil || errors.Is(err, ErrRefNotFound) {
		t.Errorf("Resolve(main) = %+v, %v; want a git failure", got, err)
	}
}

// readerAt returns a reader over a new default mirror and main's commit.
func readerAt(t *testing.T) (*Reader, uuid.UUID, string) {
	t.Helper()
	root, id := newMirror(t)
	return readerFor(t, root, id)
}

func readerFor(t *testing.T, root string, id uuid.UUID) (*Reader, uuid.UUID, string) {
	t.Helper()
	r := NewReader(ReaderOptions{Root: root})
	ref, err := r.Resolve(context.Background(), id, "")
	if err != nil {
		t.Fatal(err)
	}
	return r, id, ref.Commit
}

func entryByPath(entries []model.CodeTreeEntry, path string) (model.CodeTreeEntry, bool) {
	for _, e := range entries {
		if e.Path == path {
			return e, true
		}
	}
	return model.CodeTreeEntry{}, false
}

func TestReader_Tree_Root(t *testing.T) {
	r, id, commit := readerAt(t)
	tree, err := r.Tree(context.Background(), id, commit, "", false)
	if err != nil {
		t.Fatal(err)
	}
	if tree.Truncated {
		t.Error("Truncated = true")
	}
	readme, ok := entryByPath(tree.Entries, "README.md")
	if !ok || readme.Type != model.CodeEntryFile || readme.Size == nil || *readme.Size != 6 {
		t.Errorf("README.md = %+v", readme)
	}
	src, ok := entryByPath(tree.Entries, "src")
	if !ok || src.Type != model.CodeEntryDir || src.Size != nil {
		t.Errorf("src = %+v", src)
	}
	link, ok := entryByPath(tree.Entries, "link")
	if !ok || link.Type != model.CodeEntrySymlink || link.Size != nil {
		t.Errorf("link = %+v", link)
	}
}

func TestReader_Tree_Subdir(t *testing.T) {
	r, id, commit := readerAt(t)
	for _, path := range []string{"src", "src/"} {
		tree, err := r.Tree(context.Background(), id, commit, path, false)
		if err != nil {
			t.Fatal(err)
		}
		if tree.Path != "src" {
			t.Errorf("Tree(%q).Path = %q, want the cleaned src", path, tree.Path)
		}
		var paths []string
		for _, e := range tree.Entries {
			paths = append(paths, e.Path)
		}
		if want := []string{"src/a.go", "src/b.go"}; !reflect.DeepEqual(paths, want) {
			t.Errorf("Tree(%q) = %v, want %v", path, paths, want)
		}
	}
}

func TestReader_Tree_Recursive(t *testing.T) {
	r, id, commit := readerAt(t)
	tree, err := r.Tree(context.Background(), id, commit, "", true)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := entryByPath(tree.Entries, "src/a.go"); !ok {
		t.Errorf("entries lack src/a.go: %+v", tree.Entries)
	}
	for _, e := range tree.Entries {
		if e.Type == model.CodeEntryDir {
			t.Errorf("recursive listing has a dir entry %+v", e)
		}
	}
	sub, err := r.Tree(context.Background(), id, commit, "src", true)
	if err != nil || len(sub.Entries) != 2 || sub.Entries[0].Path != "src/a.go" {
		t.Errorf("recursive src = %+v, %v", sub, err)
	}
}

func TestReader_Tree_FilePath(t *testing.T) {
	r, id, commit := readerAt(t)
	tree, err := r.Tree(context.Background(), id, commit, "README.md", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(tree.Entries) != 1 || tree.Entries[0].Path != "README.md" || tree.Entries[0].Type != model.CodeEntryFile ||
		tree.Entries[0].Size == nil || *tree.Entries[0].Size != 6 {
		t.Errorf("entries = %+v, want exactly README.md", tree.Entries)
	}
}

func TestReader_Tree_Submodule(t *testing.T) {
	root, id := newMirror(t)
	gitDir := filepath.Join(root, id.String()+".git")
	// A gitlink entry (mode 160000) pointing at a commit that is not in the
	// mirror, as a submodule's commit normally is not.
	main := strings.Repeat("1", 40)
	treeText := "160000 commit " + main + "\tsub\n"
	cmd := exec.Command("git", "mktree")
	cmd.Dir = gitDir
	cmd.Stdin = strings.NewReader(treeText)
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	tree := strings.TrimSpace(string(out))
	commit := gitT(t, gitDir, "-c", "user.name=T", "-c", "user.email=t@example.com", "commit-tree", "-m", "sm", tree)
	r := NewReader(ReaderOptions{Root: root})
	got, err := r.Tree(context.Background(), id, commit, "", false)
	if err != nil || len(got.Entries) != 1 || got.Entries[0].Type != model.CodeEntrySubmodule || got.Entries[0].Size != nil {
		t.Errorf("tree = %+v, %v", got, err)
	}
	one, err := r.Tree(context.Background(), id, commit, "sub", false)
	if err != nil || len(one.Entries) != 1 || one.Entries[0].Path != "sub" || one.Entries[0].Type != model.CodeEntrySubmodule {
		t.Errorf("tree of the submodule path = %+v, %v", one, err)
	}
	if _, err := r.File(context.Background(), id, commit, "sub", model.CodeFileRange{}); !errors.Is(err, ErrPathNotFound) {
		t.Errorf("File(submodule) = %v, want ErrPathNotFound", err)
	}
}

func TestReader_Tree_Missing(t *testing.T) {
	r, id, commit := readerAt(t)
	for _, path := range []string{"nope", "README.md/x", "src/nope/deeper"} {
		if _, err := r.Tree(context.Background(), id, commit, path, false); !errors.Is(err, ErrPathNotFound) {
			t.Errorf("Tree(%q) = %v, want ErrPathNotFound", path, err)
		}
	}
}

func TestReader_Tree_Truncated(t *testing.T) {
	r, id, commit := readerAt(t)
	r.maxEntries = 2
	tree, err := r.Tree(context.Background(), id, commit, "", false)
	if err != nil {
		t.Fatal(err)
	}
	if !tree.Truncated || len(tree.Entries) != 2 {
		t.Errorf("tree = %d entries, truncated %v; want 2, true", len(tree.Entries), tree.Truncated)
	}
	// Exactly maxEntries entries is not truncated.
	r.maxEntries = 2
	exact, err := r.Tree(context.Background(), id, commit, "src", false)
	if err != nil || exact.Truncated || len(exact.Entries) != 2 {
		t.Errorf("src = %+v, %v; want 2 entries, not truncated", exact, err)
	}
}

func TestReader_Tree_OutputCapTruncates(t *testing.T) {
	r, id, commit := readerAt(t)
	r.maxTreeOut = 150 // a few records at most, the last one cut
	tree, err := r.Tree(context.Background(), id, commit, "", true)
	if err != nil {
		t.Fatal(err)
	}
	if !tree.Truncated || len(tree.Entries) == 0 {
		t.Fatalf("tree = %+v, want some entries and Truncated", tree)
	}
	full, err := NewReader(ReaderOptions{Root: r.root}).Tree(context.Background(), id, commit, "", true)
	if err != nil {
		t.Fatal(err)
	}
	for i, e := range tree.Entries {
		if e.Path != full.Entries[i].Path || e.Type != full.Entries[i].Type {
			t.Errorf("entry %d = %+v, want %+v (no partial record)", i, e, full.Entries[i])
		}
	}
}

func TestReader_BadCommitIsInvalidRef(t *testing.T) {
	r, id, _ := readerAt(t)
	ctx := context.Background()
	for _, commit := range []string{"", "main", "--output=x", strings.Repeat("A", 40), strings.Repeat("a", 39), "HEAD"} {
		if _, err := r.Tree(ctx, id, commit, "", false); !errors.Is(err, ErrInvalidRef) {
			t.Errorf("Tree(%q) = %v, want ErrInvalidRef", commit, err)
		}
		if _, err := r.File(ctx, id, commit, "README.md", model.CodeFileRange{}); !errors.Is(err, ErrInvalidRef) {
			t.Errorf("File(%q) = %v, want ErrInvalidRef", commit, err)
		}
		if _, err := r.Search(ctx, id, commit, "x", model.CodeSearchOptions{}); !errors.Is(err, ErrInvalidRef) {
			t.Errorf("Search(%q) = %v, want ErrInvalidRef", commit, err)
		}
	}
}

func TestReader_BadPathAndMissingMirror(t *testing.T) {
	r, id, commit := readerAt(t)
	ctx := context.Background()
	if _, err := r.Tree(ctx, id, commit, "../x", false); !errors.Is(err, ErrInvalidPath) {
		t.Errorf("Tree(../x) = %v, want ErrInvalidPath", err)
	}
	if _, err := r.File(ctx, id, commit, "/etc/passwd", model.CodeFileRange{}); !errors.Is(err, ErrInvalidPath) {
		t.Errorf("File(/etc/passwd) = %v, want ErrInvalidPath", err)
	}
	if _, err := r.File(ctx, id, commit, "", model.CodeFileRange{}); !errors.Is(err, ErrPathNotFound) {
		t.Errorf("File(\"\") = %v, want ErrPathNotFound", err)
	}
	if _, err := r.Search(ctx, id, commit, "x", model.CodeSearchOptions{Path: "a//b"}); !errors.Is(err, ErrInvalidPath) {
		t.Errorf("Search(path a//b) = %v, want ErrInvalidPath", err)
	}
	other := uuid.New()
	if _, err := r.Tree(ctx, other, commit, "", false); !errors.Is(err, ErrMirrorMissing) {
		t.Errorf("Tree = %v, want ErrMirrorMissing", err)
	}
	if _, err := r.File(ctx, other, commit, "a", model.CodeFileRange{}); !errors.Is(err, ErrMirrorMissing) {
		t.Errorf("File = %v, want ErrMirrorMissing", err)
	}
	if _, err := r.Search(ctx, other, commit, "a", model.CodeSearchOptions{}); !errors.Is(err, ErrMirrorMissing) {
		t.Errorf("Search = %v, want ErrMirrorMissing", err)
	}
	// A valid but unknown commit is not found, not a git failure.
	unknown := strings.Repeat("1", 40)
	if _, err := r.Tree(ctx, id, unknown, "", false); !errors.Is(err, ErrRefNotFound) {
		t.Errorf("Tree(unknown commit) = %v, want ErrRefNotFound", err)
	}
	if _, err := r.Tree(ctx, id, unknown, "src", false); !errors.Is(err, ErrRefNotFound) {
		t.Errorf("Tree(unknown commit, src) = %v, want ErrRefNotFound", err)
	}
	if _, err := r.File(ctx, id, unknown, "README.md", model.CodeFileRange{}); !errors.Is(err, ErrRefNotFound) {
		t.Errorf("File(unknown commit) = %v, want ErrRefNotFound", err)
	}
}

func TestReader_File_Whole(t *testing.T) {
	r, id, commit := readerAt(t)
	got, err := r.File(context.Background(), id, commit, "README.md", model.CodeFileRange{})
	if err != nil {
		t.Fatal(err)
	}
	want := model.CodeFile{Size: 6, Content: "hello\n", TotalLines: 1, StartLine: 1, EndLine: 1}
	if got != want {
		t.Errorf("File = %+v, want %+v", got, want)
	}
}

func TestReader_File_Symlink(t *testing.T) {
	r, id, commit := readerAt(t)
	got, err := r.File(context.Background(), id, commit, "link", model.CodeFileRange{})
	if err != nil || got.Content != "README.md" {
		t.Errorf("File(link) = %+v, %v; want the link target text", got, err)
	}
}

func TestReader_File_NoTrailingNewline(t *testing.T) {
	r, id, commit := readerAt(t)
	got, err := r.File(context.Background(), id, commit, "noeol.txt", model.CodeFileRange{})
	if err != nil || got.TotalLines != 2 || got.Content != "a\nb" || got.EndLine != 2 {
		t.Errorf("File = %+v, %v", got, err)
	}
	got, err = r.File(context.Background(), id, commit, "noeol.txt", model.CodeFileRange{StartLine: 2, EndLine: 2})
	if err != nil || got.Content != "b" || got.StartLine != 2 || got.EndLine != 2 {
		t.Errorf("File {2,2} = %+v, %v", got, err)
	}
}

func TestReader_File_Range(t *testing.T) {
	r, id, commit := readerAt(t)
	got, err := r.File(context.Background(), id, commit, "src/b.go", model.CodeFileRange{StartLine: 2})
	if err != nil || got.Content != "\nfunc B() {}\n" || got.StartLine != 2 || got.EndLine != 3 || got.TotalLines != 3 {
		t.Errorf("File {2,0} = %+v, %v", got, err)
	}
	got, err = r.File(context.Background(), id, commit, "src/b.go", model.CodeFileRange{StartLine: 1, EndLine: 1})
	if err != nil || got.Content != "package src\n" || got.EndLine != 1 || got.Truncated {
		t.Errorf("File {1,1} = %+v, %v", got, err)
	}
}

func TestReader_File_RangePastEnd(t *testing.T) {
	r, id, commit := readerAt(t)
	got, err := r.File(context.Background(), id, commit, "noeol.txt", model.CodeFileRange{StartLine: 5, EndLine: 9})
	if err != nil {
		t.Fatal(err)
	}
	if got.Content != "" || got.StartLine != 5 || got.EndLine != 4 || got.TotalLines != 2 {
		t.Errorf("File {5,9} = %+v", got)
	}
	got, err = r.File(context.Background(), id, commit, "noeol.txt", model.CodeFileRange{StartLine: 1, EndLine: 99})
	if err != nil || got.EndLine != 2 || got.Content != "a\nb" {
		t.Errorf("File {1,99} = %+v, %v", got, err)
	}
	// The line just after the last one of a newline-terminated file.
	got, err = r.File(context.Background(), id, commit, "README.md", model.CodeFileRange{StartLine: 2, EndLine: 3})
	if err != nil || got.Content != "" || got.StartLine != 2 || got.EndLine != 1 || got.TotalLines != 1 {
		t.Errorf("File {2,3} = %+v, %v", got, err)
	}
}

func TestReader_File_Binary(t *testing.T) {
	r, id, commit := readerAt(t)
	got, err := r.File(context.Background(), id, commit, "bin.dat", model.CodeFileRange{})
	if err != nil {
		t.Fatal(err)
	}
	if !got.Binary || got.Content != "" || got.Size != 5 {
		t.Errorf("File = %+v, want binary, empty content, size 5", got)
	}
}

func TestReader_File_Empty(t *testing.T) {
	root, id := newMirrorWith(t, map[string]string{"empty.txt": ""})
	r, id, commit := readerFor(t, root, id)
	got, err := r.File(context.Background(), id, commit, "empty.txt", model.CodeFileRange{})
	if err != nil || got.Size != 0 || got.Content != "" || got.TotalLines != 0 || got.Binary {
		t.Errorf("File = %+v, %v", got, err)
	}
}

func TestReader_File_Truncated(t *testing.T) {
	root, id := newMirrorWith(t, map[string]string{"five.txt": "abc\nabc\nabc\nabc\nabc\n"})
	r, id, commit := readerFor(t, root, id)
	r.maxContent = 10
	got, err := r.File(context.Background(), id, commit, "five.txt", model.CodeFileRange{})
	if err != nil {
		t.Fatal(err)
	}
	if got.Content != "abc\nabc\n" || got.EndLine != 2 || !got.Truncated || got.TotalLines != 5 || got.StartLine != 1 {
		t.Errorf("File = %+v, want 2 lines, EndLine 2, Truncated", got)
	}
	// A range that fits the cap is not truncated, even though the file is cut.
	got, err = r.File(context.Background(), id, commit, "five.txt", model.CodeFileRange{StartLine: 4, EndLine: 5})
	if err != nil || got.Truncated || got.Content != "abc\nabc\n" {
		t.Errorf("File {4,5} = %+v, %v", got, err)
	}
	// Reading on from the cut continues where it stopped.
	got, err = r.File(context.Background(), id, commit, "five.txt", model.CodeFileRange{StartLine: 3})
	if err != nil || got.EndLine != 4 || !got.Truncated {
		t.Errorf("File {3,0} = %+v, %v", got, err)
	}
}

// One line longer than the cap would otherwise return nothing, leaving the
// caller with no way forward.
func TestReader_File_LongLineIsCutOnARuneBoundary(t *testing.T) {
	root, id := newMirrorWith(t, map[string]string{"long.txt": strings.Repeat("é", 20) + "\nnext\n"})
	r, id, commit := readerFor(t, root, id)
	r.maxContent = 11
	got, err := r.File(context.Background(), id, commit, "long.txt", model.CodeFileRange{})
	if err != nil {
		t.Fatal(err)
	}
	if got.Content != strings.Repeat("é", 5) || !got.Truncated || got.StartLine != 1 || got.EndLine != 1 || !utf8.ValidString(got.Content) {
		t.Errorf("File = %+v", got)
	}
}

func TestReader_File_TooLarge(t *testing.T) {
	r, id, commit := readerAt(t)
	r.maxBlob = 3
	if _, err := r.File(context.Background(), id, commit, "README.md", model.CodeFileRange{}); !errors.Is(err, ErrFileTooLarge) {
		t.Errorf("File = %v, want ErrFileTooLarge", err)
	}
}

func TestReader_File_NotAFile(t *testing.T) {
	r, id, commit := readerAt(t)
	for _, path := range []string{"src", "nope", "src/nope.go", "README.md/x"} {
		if _, err := r.File(context.Background(), id, commit, path, model.CodeFileRange{}); !errors.Is(err, ErrPathNotFound) {
			t.Errorf("File(%q) = %v, want ErrPathNotFound", path, err)
		}
	}
}

func TestReader_PathspecMagicIsLiteral(t *testing.T) {
	r, id, commit := readerAt(t)
	ctx := context.Background()
	got, err := r.File(ctx, id, commit, "weird/:(glob)x.txt", model.CodeFileRange{})
	if err != nil || got.Content != "magic\n" {
		t.Errorf("File = %+v, %v", got, err)
	}
	tree, err := r.Tree(ctx, id, commit, "weird", false)
	if err != nil || len(tree.Entries) != 1 || tree.Entries[0].Path != "weird/:(glob)x.txt" {
		t.Errorf("Tree = %+v, %v", tree, err)
	}
	res, err := r.Search(ctx, id, commit, "magic", model.CodeSearchOptions{Path: ":(glob)**"})
	if !errors.Is(err, ErrPathNotFound) {
		t.Errorf("Search with a magic path = %+v, %v; want ErrPathNotFound (no file has that name)", res, err)
	}
	res, err = r.Search(ctx, id, commit, "magic", model.CodeSearchOptions{Path: "weird/:(glob)x.txt"})
	if err != nil || len(res.Matches) != 1 {
		t.Errorf("Search with the literal path = %+v, %v; want one match", res, err)
	}
}

func TestReader_Search_Fixed(t *testing.T) {
	root, id := newMirrorWith(t, map[string]string{"dots.txt": "a.b\naxb\n"})
	r, id, commit := readerFor(t, root, id)
	ctx := context.Background()
	res, err := r.Search(ctx, id, commit, "hello", model.CodeSearchOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if want := []model.CodeMatch{{Path: "README.md", Line: 1, Text: "hello"}}; !reflect.DeepEqual(res.Matches, want) || res.Truncated {
		t.Errorf("hello = %+v, want %+v", res, want)
	}
	res, err = r.Search(ctx, id, commit, "a.b", model.CodeSearchOptions{})
	if err != nil || !reflect.DeepEqual(res.Matches, []model.CodeMatch{{Path: "dots.txt", Line: 1, Text: "a.b"}}) {
		t.Errorf("fixed a.b = %+v, %v; want only line 1", res, err)
	}
	res, err = r.Search(ctx, id, commit, "a.b", model.CodeSearchOptions{Regex: true})
	if err != nil || len(res.Matches) != 2 || res.Matches[1].Text != "axb" {
		t.Errorf("regex a.b = %+v, %v; want both lines", res, err)
	}
}

func TestReader_Search_IgnoreCase(t *testing.T) {
	r, id, commit := readerAt(t)
	res, err := r.Search(context.Background(), id, commit, "HELLO", model.CodeSearchOptions{})
	if err != nil || len(res.Matches) != 0 {
		t.Errorf("case sensitive = %+v, %v", res, err)
	}
	res, err = r.Search(context.Background(), id, commit, "HELLO", model.CodeSearchOptions{IgnoreCase: true})
	if err != nil || len(res.Matches) != 1 || res.Matches[0].Path != "README.md" {
		t.Errorf("ignore case = %+v, %v", res, err)
	}
}

func TestReader_Search_PathFilter(t *testing.T) {
	r, id, commit := readerAt(t)
	res, err := r.Search(context.Background(), id, commit, "package", model.CodeSearchOptions{})
	if err != nil || len(res.Matches) != 2 {
		t.Fatalf("unfiltered = %+v, %v", res, err)
	}
	for _, path := range []string{"src", "src/"} {
		res, err = r.Search(context.Background(), id, commit, "package", model.CodeSearchOptions{Path: path})
		if err != nil || len(res.Matches) != 2 || !strings.HasPrefix(res.Matches[0].Path, "src/") {
			t.Errorf("Path %q = %+v, %v", path, res, err)
		}
	}
	res, err = r.Search(context.Background(), id, commit, "package", model.CodeSearchOptions{Path: "src/a.go"})
	if err != nil || len(res.Matches) != 1 || res.Matches[0].Path != "src/a.go" {
		t.Errorf("one file = %+v, %v", res, err)
	}
}

func TestReader_Search_NoMatchAndBinary(t *testing.T) {
	r, id, commit := readerAt(t)
	res, err := r.Search(context.Background(), id, commit, "zzzzz", model.CodeSearchOptions{})
	if err != nil || res.Matches == nil || len(res.Matches) != 0 || res.Truncated {
		t.Errorf("no match = %+v, %v; want empty non-nil Matches", res, err)
	}
	// bin.dat holds "ab\0cd": binary files are skipped.
	res, err = r.Search(context.Background(), id, commit, "ab", model.CodeSearchOptions{})
	if err != nil || len(res.Matches) != 0 {
		t.Errorf("binary file matched: %+v, %v", res, err)
	}
}

func TestReader_Search_Caps(t *testing.T) {
	root, id := newMirrorWith(t, map[string]string{
		"many.txt": strings.Repeat("needle\n", 30),
		"wide.txt": "wide " + strings.Repeat("x", 600) + "\n",
		"utf.txt":  "utf " + strings.Repeat("é", 600) + "\n",
	})
	r, id, commit := readerFor(t, root, id)
	ctx := context.Background()
	res, err := r.Search(ctx, id, commit, "needle", model.CodeSearchOptions{})
	if err != nil || len(res.Matches) != 20 || !res.Truncated {
		t.Errorf("per-file cap: %d matches, truncated %v, %v; want 20, true (the file has more)", len(res.Matches), res.Truncated, err)
	}
	r.maxMatches = 5
	res, err = r.Search(ctx, id, commit, "needle", model.CodeSearchOptions{})
	if err != nil || len(res.Matches) != 5 || !res.Truncated {
		t.Errorf("total cap: %d matches, truncated %v, %v; want 5, true", len(res.Matches), res.Truncated, err)
	}
	// Hitting the per-file cap exactly, with no further match, is not a cut.
	res, err = r.Search(ctx, id, commit, "a", model.CodeSearchOptions{Path: "src/b.go"})
	if err != nil || res.Truncated {
		t.Errorf("small file: truncated %v, %v", res.Truncated, err)
	}
	r.maxMatches = 2
	res, err = r.Search(ctx, id, commit, "package", model.CodeSearchOptions{Path: "src"})
	if err != nil || len(res.Matches) != 2 || res.Truncated {
		t.Errorf("exactly maxMatches matches: %d, truncated %v, %v; want 2, false", len(res.Matches), res.Truncated, err)
	}
	r.maxMatches = 200
	res, err = r.Search(ctx, id, commit, "wide", model.CodeSearchOptions{})
	if err != nil || len(res.Matches) != 1 || utf8.RuneCountInString(res.Matches[0].Text) != 500 {
		t.Errorf("long line: %+v, %v; want 500 characters", res, err)
	}
	res, err = r.Search(ctx, id, commit, "utf", model.CodeSearchOptions{})
	if err != nil || len(res.Matches) != 1 || utf8.RuneCountInString(res.Matches[0].Text) != 500 || !utf8.ValidString(res.Matches[0].Text) {
		t.Errorf("long multibyte line: %d runes, %v", utf8.RuneCountInString(res.Matches[0].Text), err)
	}
}

func TestReader_Search_OutputCapTruncates(t *testing.T) {
	root, id := newMirrorWith(t, map[string]string{"many.txt": strings.Repeat("needle\n", 10)})
	r, id, commit := readerFor(t, root, id)
	r.maxSearchOut = 130 // a few records, the last one cut
	res, err := r.Search(context.Background(), id, commit, "needle", model.CodeSearchOptions{})
	if err != nil || !res.Truncated || len(res.Matches) == 0 || len(res.Matches) >= 10 {
		t.Fatalf("res = %d matches, truncated %v, %v", len(res.Matches), res.Truncated, err)
	}
	for _, m := range res.Matches {
		if m.Path != "many.txt" || m.Text != "needle" {
			t.Errorf("match %+v is not a whole record", m)
		}
	}
}

func TestReader_Search_InvalidQuery(t *testing.T) {
	r, id, commit := readerAt(t)
	ctx := context.Background()
	for _, tc := range []struct {
		name, query string
		regex       bool
	}{
		{"empty", "", false},
		{"too long", strings.Repeat("x", 501), false},
		{"nul", "a\x00b", false},
		{"bad regex", "(", true},
		{"bad bracket", "[a", true},
	} {
		if _, err := r.Search(ctx, id, commit, tc.query, model.CodeSearchOptions{Regex: tc.regex}); !errors.Is(err, ErrInvalidQuery) {
			t.Errorf("%s: %v, want ErrInvalidQuery", tc.name, err)
		}
	}
	// The same text as a fixed string is fine, and 500 bytes is the limit.
	if _, err := r.Search(ctx, id, commit, "(", model.CodeSearchOptions{}); err != nil {
		t.Errorf("fixed ( = %v", err)
	}
	if _, err := r.Search(ctx, id, commit, strings.Repeat("x", 500), model.CodeSearchOptions{}); err != nil {
		t.Errorf("500 bytes = %v", err)
	}
}

func TestReader_Search_DashQueryIsLiteral(t *testing.T) {
	root, id := newMirrorWith(t, map[string]string{"dash.txt": "x -e y\n--help\n"})
	r, id, commit := readerFor(t, root, id)
	for _, q := range []string{"-e", "--help", "-f"} {
		res, err := r.Search(context.Background(), id, commit, q, model.CodeSearchOptions{})
		if err != nil {
			t.Errorf("Search(%q) = %v", q, err)
		}
		if q != "-f" && len(res.Matches) == 0 {
			t.Errorf("Search(%q) found nothing", q)
		}
	}
}

func TestReader_ReadsFailWithoutARepository(t *testing.T) {
	// A mirror directory that is no repository: a git failure, never "not found".
	root := t.TempDir()
	id := uuid.New()
	if err := os.Mkdir(filepath.Join(root, id.String()+".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	r := NewReader(ReaderOptions{Root: root})
	commit := strings.Repeat("1", 40)
	ctx := context.Background()
	if _, err := r.File(ctx, id, commit, "a", model.CodeFileRange{}); err == nil || errors.Is(err, ErrPathNotFound) {
		t.Errorf("File = %v, want a git failure", err)
	}
	if _, err := r.Tree(ctx, id, commit, "a", false); err == nil || errors.Is(err, ErrPathNotFound) {
		t.Errorf("Tree = %v, want a git failure", err)
	}
	if _, err := r.Search(ctx, id, commit, "a", model.CodeSearchOptions{}); err == nil || errors.Is(err, ErrInvalidQuery) {
		t.Errorf("Search = %v, want a git failure", err)
	}
}

// A file name with a newline in it (git allows it) must not break Search for
// the rest of the repository, and Tree and File must handle it.
func TestReader_NewlineInPath(t *testing.T) {
	const name = "dir/a\nb.txt"
	root, id := newMirrorWith(t, map[string]string{name: "needle\n", "plain.txt": "needle\n"})
	r, id, commit := readerFor(t, root, id)
	ctx := context.Background()

	res, err := r.Search(ctx, id, commit, "needle", model.CodeSearchOptions{})
	if err != nil {
		t.Fatalf("Search failed because of one odd file name: %v", err)
	}
	if len(res.Matches) == 0 || res.Matches[0].Path != "plain.txt" {
		t.Errorf("Search = %+v, want the plain.txt match", res.Matches)
	}
	for _, m := range res.Matches {
		if strings.Contains(m.Path, "\n") {
			t.Errorf("match with a broken path %q", m.Path)
		}
	}

	tree, err := r.Tree(ctx, id, commit, "dir", false)
	if err != nil || len(tree.Entries) != 1 || tree.Entries[0].Path != name {
		t.Errorf("Tree(dir) = %+v, %v", tree, err)
	}
	tree, err = r.Tree(ctx, id, commit, name, false)
	if err != nil || len(tree.Entries) != 1 || tree.Entries[0].Path != name {
		t.Errorf("Tree(file) = %+v, %v", tree, err)
	}
	rec, err := r.Tree(ctx, id, commit, "", true)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := entryByPath(rec.Entries, name); !ok {
		t.Errorf("recursive tree lacks %q: %+v", name, rec.Entries)
	}
	file, err := r.File(ctx, id, commit, name, model.CodeFileRange{})
	if err != nil || file.Content != "needle\n" {
		t.Errorf("File = %+v, %v", file, err)
	}
}

func TestReader_Search_RunsGrepOnOneThread(t *testing.T) {
	argv := filepath.Join(t.TempDir(), "argv")
	r := NewReader(ReaderOptions{Root: t.TempDir(), GitPath: fakeGit(t, `printf '%s\n' "$@" > `+argv+"\nexit 1")})
	id := uuid.New()
	if err := os.MkdirAll(r.dir(id), 0o755); err != nil {
		t.Fatal(err)
	}
	// Exit 1 is grep's "no match", which Search reports as an empty result.
	if _, err := r.Search(context.Background(), id, strings.Repeat("a", 40), "x", model.CodeSearchOptions{}); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(argv)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(strings.Split(string(got), "\n"), "--threads=1") {
		t.Errorf("git grep args lack --threads=1: %q", got)
	}
}

func TestReader_Search_MissingPathIsNotFound(t *testing.T) {
	r, id, commit := readerAt(t)
	_, err := r.Search(context.Background(), id, commit, "package", model.CodeSearchOptions{Path: "nope/dir"})
	if !errors.Is(err, ErrPathNotFound) {
		t.Errorf("err = %v, want ErrPathNotFound", err)
	}
}

func TestReader_Search_InvalidRegexCarriesGitsReason(t *testing.T) {
	r, id, commit := readerAt(t)
	_, err := r.Search(context.Background(), id, commit, "(", model.CodeSearchOptions{Regex: true})
	if !errors.Is(err, ErrInvalidQuery) {
		t.Fatalf("err = %v", err)
	}
	reason := QueryReason(err)
	if reason == "" || strings.Contains(reason, "\n") || strings.Contains(reason, r.root) || strings.Contains(reason, "fatal") {
		t.Errorf("QueryReason = %q, want git's one-line reason without paths or the fatal prefix", reason)
	}
	if got := QueryReason(ErrInvalidQuery); got != "" {
		t.Errorf("QueryReason of the bare sentinel = %q, want empty", got)
	}
}

// matchView is a match's place and lines, for comparing in tests.
type matchView struct {
	Path          string
	Line          int
	Text          string
	Before, After []string
}

func viewMatches(ms []model.CodeMatch) []matchView {
	out := make([]matchView, 0, len(ms))
	for _, m := range ms {
		out = append(out, matchView{m.Path, m.Line, m.Text, m.Before, m.After})
	}
	return out
}

func TestReader_Search_Context_FileStartAndEnd(t *testing.T) {
	root, id := newMirrorWith(t, map[string]string{
		"edge.txt": "needle 1\nb\nc\nd\nneedle 5\n",
		"one.txt":  "needle alone",
	})
	r, id, commit := readerFor(t, root, id)
	res, err := r.Search(context.Background(), id, commit, "needle", model.CodeSearchOptions{Context: 2})
	if err != nil {
		t.Fatal(err)
	}
	want := []matchView{
		{"edge.txt", 1, "needle 1", []string{}, []string{"b", "c"}},
		{"edge.txt", 5, "needle 5", []string{"c", "d"}, []string{}},
		{"one.txt", 1, "needle alone", []string{}, []string{}},
	}
	if got := viewMatches(res.Matches); !reflect.DeepEqual(got, want) || res.Truncated {
		t.Errorf("matches = %#v (truncated %v), want %#v", got, res.Truncated, want)
	}
}

func TestReader_Search_Context_AdjacentMatchesShareLines(t *testing.T) {
	var far strings.Builder
	far.WriteString("a\nneedle 2\nb\nneedle 4\nc\nd\ne\n")
	for i := 8; i < 20; i++ {
		fmt.Fprintf(&far, "f%d\n", i)
	}
	far.WriteString("needle 20\nz\n")
	root, id := newMirrorWith(t, map[string]string{"near.txt": far.String()})
	r, id, commit := readerFor(t, root, id)
	res, err := r.Search(context.Background(), id, commit, "needle", model.CodeSearchOptions{Context: 2})
	if err != nil {
		t.Fatal(err)
	}
	// Lines 2 and 4 share one hunk: "b" is context for both, and each match
	// line is context for the other. Line 20 is a hunk of its own, after "--".
	want := []matchView{
		{"near.txt", 2, "needle 2", []string{"a"}, []string{"b", "needle 4"}},
		{"near.txt", 4, "needle 4", []string{"needle 2", "b"}, []string{"c", "d"}},
		{"near.txt", 20, "needle 20", []string{"f18", "f19"}, []string{"z"}},
	}
	if got := viewMatches(res.Matches); !reflect.DeepEqual(got, want) || res.Truncated {
		t.Errorf("matches = %#v (truncated %v), want %#v", got, res.Truncated, want)
	}
}

func TestReader_Search_Context_ZeroIsUnchanged(t *testing.T) {
	root, id := newMirrorWith(t, map[string]string{"near.txt": "a\nneedle 2\nb\nneedle 4\n", "x-1-y.txt": "needle\n"})
	r, id, commit := readerFor(t, root, id)
	ctx := context.Background()
	res, err := r.Search(ctx, id, commit, "hello", model.CodeSearchOptions{})
	if err != nil || !reflect.DeepEqual(res.Matches, []model.CodeMatch{{Path: "README.md", Line: 1, Text: "hello"}}) {
		t.Errorf("no context = %#v, %v; want the bare match, no context slices", res.Matches, err)
	}
	plain, err := r.Search(ctx, id, commit, "needle", model.CodeSearchOptions{})
	if err != nil {
		t.Fatal(err)
	}
	withContext, err := r.Search(ctx, id, commit, "needle", model.CodeSearchOptions{Context: 3})
	if err != nil {
		t.Fatal(err)
	}
	if len(plain.Matches) != 3 || len(withContext.Matches) != len(plain.Matches) {
		t.Fatalf("plain %d matches, with context %d; want 3 each", len(plain.Matches), len(withContext.Matches))
	}
	for i, m := range plain.Matches {
		c := withContext.Matches[i]
		if m.Before != nil || m.After != nil {
			t.Errorf("plain match %+v carries context", m)
		}
		if m.Path != c.Path || m.Line != c.Line || m.Text != c.Text || c.Before == nil || c.After == nil {
			t.Errorf("match %d: plain %+v, with context %+v; want the same match, with context", i, m, c)
		}
	}
}

// Paths with '-' and ':' (git's own separators), a quote and a non-ASCII
// character (both of which git quotes) come back whole; a path with a newline
// is skipped with context as it is without.
func TestReader_Search_Context_OddPaths(t *testing.T) {
	root, id := newMirrorWith(t, map[string]string{
		"a-1-b:2:c.txt": "x-1-y\nneedle\n3:z\n",
		"q\"é.txt":      "needle\nafter\n",
		"dir/a\nb.txt":  "needle\n",
	})
	r, id, commit := readerFor(t, root, id)
	res, err := r.Search(context.Background(), id, commit, "needle", model.CodeSearchOptions{Context: 1})
	if err != nil {
		t.Fatal(err)
	}
	want := []matchView{
		{"a-1-b:2:c.txt", 2, "needle", []string{"x-1-y"}, []string{"3:z"}},
		{"q\"é.txt", 1, "needle", []string{}, []string{"after"}},
	}
	if got := viewMatches(res.Matches); !reflect.DeepEqual(got, want) || res.Truncated {
		t.Errorf("matches = %#v (truncated %v), want %#v", got, res.Truncated, want)
	}
}

func TestReader_Search_Context_CapsCountMatches(t *testing.T) {
	root, id := newMirrorWith(t, map[string]string{
		"many.txt": strings.Repeat("needle\n", 30),
		"wide.txt": "wide\n" + strings.Repeat("x", 600) + "\n",
	})
	r, id, commit := readerFor(t, root, id)
	ctx := context.Background()
	res, err := r.Search(ctx, id, commit, "needle", model.CodeSearchOptions{Context: 2})
	if err != nil || len(res.Matches) != 20 || !res.Truncated {
		t.Fatalf("per-file cap: %d matches, truncated %v, %v; want 20, true", len(res.Matches), res.Truncated, err)
	}
	// Line 21 is the extra match git reports and line 22 a match it shows as
	// context: the 20th match still gets both lines after it.
	if last := res.Matches[19]; last.Line != 20 || !reflect.DeepEqual(last.After, []string{"needle", "needle"}) {
		t.Errorf("20th match = %+v, want line 20 with two lines after", last)
	}
	r.maxMatches = 5
	res, err = r.Search(ctx, id, commit, "needle", model.CodeSearchOptions{Context: 2})
	if err != nil || len(res.Matches) != 5 || !res.Truncated || len(res.Matches[4].After) != 2 {
		t.Errorf("total cap: %+v, %v; want 5 matches, truncated, the last with two lines after", res, err)
	}
	r.maxMatches = 200
	res, err = r.Search(ctx, id, commit, "wide", model.CodeSearchOptions{Context: 1})
	if err != nil || len(res.Matches) != 1 || len(res.Matches[0].After) != 1 || utf8.RuneCountInString(res.Matches[0].After[0]) != maxMatchText {
		t.Errorf("long context line: %+v, %v; want it cut to %d characters", res, err, maxMatchText)
	}
}

// Wherever the output cap cuts, every match returned has all of its context,
// each line in its place, and the cut is reported.
func TestReader_Search_Context_OutputCapKeepsWholeContext(t *testing.T) {
	var body strings.Builder
	for i := 1; i <= 40; i++ {
		if i%4 == 0 {
			fmt.Fprintf(&body, "needle %d\n", i)
		} else {
			fmt.Fprintf(&body, "line %d\n", i)
		}
	}
	root, id := newMirrorWith(t, map[string]string{"many.txt": body.String()})
	r, id, commit := readerFor(t, root, id)
	text := func(no int) string {
		if no%4 == 0 {
			return fmt.Sprintf("needle %d", no)
		}
		return fmt.Sprintf("line %d", no)
	}
	for limit := 60; limit <= 400; limit += 7 {
		r.maxSearchOut = limit
		res, err := r.Search(context.Background(), id, commit, "needle", model.CodeSearchOptions{Context: 2})
		if err != nil || !res.Truncated || len(res.Matches) >= 10 {
			t.Fatalf("limit %d: %d matches, truncated %v, %v", limit, len(res.Matches), res.Truncated, err)
		}
		for _, m := range res.Matches {
			want := matchView{"many.txt", m.Line, text(m.Line),
				[]string{text(m.Line - 2), text(m.Line - 1)}, []string{text(m.Line + 1), text(m.Line + 2)}}
			if got := viewMatches([]model.CodeMatch{m})[0]; !reflect.DeepEqual(got, want) {
				t.Errorf("limit %d: match %#v, want %#v", limit, got, want)
			}
		}
	}
}

func TestReader_Search_Context_OutOfRange(t *testing.T) {
	r, id, commit := readerAt(t)
	for _, n := range []int{-1, model.MaxCodeSearchContext + 1} {
		if _, err := r.Search(context.Background(), id, commit, "hello", model.CodeSearchOptions{Context: n}); !errors.Is(err, ErrInvalidQuery) {
			t.Errorf("context %d: %v, want ErrInvalidQuery", n, err)
		}
	}
	res, err := r.Search(context.Background(), id, commit, "hello", model.CodeSearchOptions{Context: model.MaxCodeSearchContext})
	if err != nil || len(res.Matches) != 1 {
		t.Errorf("context %d = %+v, %v", model.MaxCodeSearchContext, res, err)
	}
}

// newMergeMirror builds a bare mirror whose main holds two --no-ff merges
// ([A-1] and [A-2]) with a fast-forwarded commit dated 2025 between them, and
// whose merged branch aidanb/x has a merge of main into it. hashes maps "A-1"
// and "A-2" to the merge commits' full hashes.
func newMergeMirror(t *testing.T) (root string, id uuid.UUID, hashes map[string]string) {
	t.Helper()
	up := t.TempDir()
	gitT(t, up, "init", "--quiet")
	gitAtT(t, up, "2026-01-01T00:00:00Z", "commit", "--allow-empty", "--quiet", "-m", "first")

	gitT(t, up, "checkout", "--quiet", "-b", "aidanb/x")
	gitAtT(t, up, "2026-01-02T00:00:00Z", "commit", "--allow-empty", "--quiet", "-m", "x work")
	gitAtT(t, up, "2026-01-02T06:00:00Z", "merge", "--no-ff", "--quiet", "-m", "Merge branch 'main' into aidanb/x", "main")
	gitT(t, up, "checkout", "--quiet", "main")
	gitAtT(t, up, "2026-01-03T00:00:00Z", "merge", "--no-ff", "--quiet", "-m", "[A-1] Merge branch 'aidanb/x'", "aidanb/x")

	gitT(t, up, "checkout", "--quiet", "-b", "old")
	gitAtT(t, up, "2025-06-01T00:00:00Z", "commit", "--allow-empty", "--quiet", "-m", "old work")
	gitT(t, up, "checkout", "--quiet", "main")
	gitT(t, up, "merge", "--ff-only", "--quiet", "old")

	gitT(t, up, "checkout", "--quiet", "-b", "aidanb/y")
	gitAtT(t, up, "2026-01-04T00:00:00Z", "commit", "--allow-empty", "--quiet", "-m", "y work")
	gitT(t, up, "checkout", "--quiet", "main")
	gitAtT(t, up, "2026-01-05T00:00:00Z", "merge", "--no-ff", "--quiet", "-m", "[A-2] Merge branch 'aidanb/y'", "aidanb/y")

	root = t.TempDir()
	id = uuid.New()
	gitT(t, root, "clone", "--quiet", "--bare", up, filepath.Join(root, id.String()+".git"))
	hashes = map[string]string{
		"A-1": gitT(t, up, "rev-parse", "main^{/\\[A-1\\]}"),
		"A-2": gitT(t, up, "rev-parse", "main"),
	}
	return root, id, hashes
}

func utc(t *testing.T, s string) time.Time {
	t.Helper()
	ts, err := time.Parse(time.RFC3339, s)
	if err != nil {
		t.Fatal(err)
	}
	return ts.UTC()
}

func TestReader_MergeCommits(t *testing.T) {
	root, id, hashes := newMergeMirror(t)
	r := NewReader(ReaderOptions{Root: root})
	got, err := r.MergeCommits(context.Background(), id, "", utc(t, "2026-01-01T12:00:00Z"))
	if err != nil {
		t.Fatal(err)
	}
	want := []model.MergeCommit{
		{Hash: hashes["A-2"], CommittedAt: utc(t, "2026-01-05T00:00:00Z"), Subject: "[A-2] Merge branch 'aidanb/y'"},
		{Hash: hashes["A-1"], CommittedAt: utc(t, "2026-01-03T00:00:00Z"), Subject: "[A-1] Merge branch 'aidanb/x'"},
	}
	if !reflect.DeepEqual(got.Commits, want) {
		t.Errorf("Commits = %+v, want %+v", got.Commits, want)
	}
	if got.Truncated {
		t.Error("Truncated = true, want false")
	}
	for _, c := range got.Commits {
		if c.CommittedAt.Location() != time.UTC {
			t.Errorf("CommittedAt location = %v, want UTC", c.CommittedAt.Location())
		}
		if strings.Contains(c.Subject, "into aidanb/x") {
			t.Errorf("a non-first-parent merge was returned: %q", c.Subject)
		}
	}
}

// A fast-forwarded commit with an old author date sits between the merges;
// --max-age would stop the walk there and lose the merge behind it.
func TestReader_MergeCommits_PastAnOldDatedCommit(t *testing.T) {
	root, id, hashes := newMergeMirror(t)
	r := NewReader(ReaderOptions{Root: root})
	got, err := r.MergeCommits(context.Background(), id, "", utc(t, "2026-01-01T12:00:00Z"))
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, c := range got.Commits {
		found = found || c.Hash == hashes["A-1"]
	}
	if !found {
		t.Errorf("A-1 (%s) is missing from %+v", hashes["A-1"], got.Commits)
	}
}

func TestReader_MergeCommits_Since(t *testing.T) {
	root, id, hashes := newMergeMirror(t)
	r := NewReader(ReaderOptions{Root: root})
	got, err := r.MergeCommits(context.Background(), id, "", utc(t, "2026-01-04T00:00:00Z"))
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Commits) != 1 || got.Commits[0].Hash != hashes["A-2"] {
		t.Errorf("Commits = %+v, want only A-2", got.Commits)
	}
}

func TestReader_MergeCommits_Errors(t *testing.T) {
	root, id, _ := newMergeMirror(t)
	r := NewReader(ReaderOptions{Root: root})
	since := utc(t, "2026-01-01T00:00:00Z")
	for _, tc := range []struct {
		name string
		id   uuid.UUID
		ref  string
		want error
	}{
		{"unknown ref", id, "no-such", ErrRefNotFound},
		{"invalid ref", id, "-x", ErrInvalidRef},
		{"no mirror", uuid.New(), "", ErrMirrorMissing},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := r.MergeCommits(context.Background(), tc.id, tc.ref, since); !errors.Is(err, tc.want) {
				t.Errorf("error = %v, want %v", err, tc.want)
			}
		})
	}
}

// A cap that cuts the output inside the older record's formatted line, which
// splits into three valid fields, still returns only the whole newer one: the
// partial line must be dropped, not parsed.
func TestReader_MergeCommits_Truncated(t *testing.T) {
	root, id, hashes := newMergeMirror(t)
	r := NewReader(ReaderOptions{Root: root})
	since := utc(t, "2026-01-01T12:00:00Z")
	const ct = len("1767571200")
	record := func(subject string) int { // "commit <hash>\n<hash>\0<ct>\0<subject>\n"
		return len("commit ") + 40 + 1 + 40 + 1 + ct + 1 + len(subject) + 1
	}
	a2 := record("[A-2] Merge branch 'aidanb/y'")
	// A-1's header and the start of its formatted line, then five subject bytes.
	r.maxLogOut = a2 + len("commit ") + 40 + 1 + 40 + 1 + ct + 1 + 5
	got, err := r.MergeCommits(context.Background(), id, "", since)
	if err != nil {
		t.Fatal(err)
	}
	if !got.Truncated {
		t.Error("Truncated = false, want true")
	}
	if len(got.Commits) != 1 || got.Commits[0].Hash != hashes["A-2"] || got.Commits[0].Subject != "[A-2] Merge branch 'aidanb/y'" {
		t.Errorf("Commits = %+v, want only A-2", got.Commits)
	}
}

// mergeCommitsOverFakeGit runs MergeCommits from since over a fake git whose
// rev-list prints revList, and returns rev-list's arguments, the list and the
// log the call wrote.
func mergeCommitsOverFakeGit(t *testing.T, since time.Time, revList string) ([]string, model.MergeCommitList, string) {
	t.Helper()
	root, id, _ := newMergeMirror(t)
	dir := t.TempDir()
	record, out := filepath.Join(dir, "args"), filepath.Join(dir, "rev-list.out")
	if err := os.WriteFile(out, []byte(revList), 0o644); err != nil {
		t.Fatal(err)
	}
	oid := strings.Repeat("ab", 20)
	git := fakeGit(t, `printf '%s\n' "$@" >> `+record+`
printf '\n--\n' >> `+record+`
case "$1" in
symbolic-ref) echo refs/heads/main ;;
rev-parse) echo `+oid+` ;;
rev-list) cat `+out+` ;;
esac`)
	r := NewReader(ReaderOptions{Root: root, GitPath: git})
	var logs bytes.Buffer
	ctx := zerolog.New(&logs).WithContext(context.Background())
	list, err := r.MergeCommits(ctx, id, "", since)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(record)
	if err != nil {
		t.Fatal(err)
	}
	var args []string
	for _, call := range strings.Split(string(data), "\n--\n") {
		if lines := strings.Split(strings.TrimSpace(call), "\n"); lines[0] == "rev-list" {
			args = lines
		}
	}
	return args, list, logs.String()
}

func TestReader_MergeCommits_PinsItsArguments(t *testing.T) {
	oid := strings.Repeat("ab", 20)
	withFilter := func(since time.Time) []string {
		return []string{"rev-list", "--first-parent", "--merges", fmt.Sprintf("--since-as-filter=%d", since.Unix()),
			"--format=%H%x00%ct%x00%s", "--end-of-options", oid}
	}
	noFilter := []string{"rev-list", "--first-parent", "--merges", "--format=%H%x00%ct%x00%s", "--end-of-options", oid}
	// git reads a number under 100000000 as a date's parts, not epoch
	// seconds, so a since before March 1973 gets no filter at all.
	for _, tc := range []struct {
		name  string
		since time.Time
		want  []string
	}{
		{"a since filters by date", utc(t, "2026-01-01T12:00:00Z"), withFilter(utc(t, "2026-01-01T12:00:00Z"))},
		{"the first second git reads as epoch seconds", time.Unix(100_000_000, 0), withFilter(time.Unix(100_000_000, 0))},
		{"a since before it filters nothing", time.Unix(99_999_999, 0), noFilter},
		{"the zero time filters nothing", time.Time{}, noFilter},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, _, _ := mergeCommitsOverFakeGit(t, tc.since, "")
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("rev-list arguments = %q, want %q", got, tc.want)
			}
		})
	}
}

// A record that does not parse is skipped, and the call warns once with how
// many it skipped; the "commit <hash>" header before each record is not one.
func TestReader_MergeCommits_WarnsOfMalformedRecords(t *testing.T) {
	good, bad, worse := strings.Repeat("a1", 20), strings.Repeat("b2", 20), strings.Repeat("c3", 20)
	out := "commit " + good + "\n" + good + "\x001767571200\x00Merge good\n" +
		"commit " + bad + "\n" + bad + "\x00not-a-time\x00Merge bad\n" +
		"commit " + worse + "\n" + "a line with no fields\n"
	_, list, logs := mergeCommitsOverFakeGit(t, utc(t, "2026-01-01T00:00:00Z"), out)

	want := []model.MergeCommit{{Hash: good, CommittedAt: time.Unix(1767571200, 0).UTC(), Subject: "Merge good"}}
	if !reflect.DeepEqual(list.Commits, want) {
		t.Errorf("Commits = %+v, want only the good record", list.Commits)
	}
	lines := strings.Split(strings.TrimSpace(logs), "\n")
	if len(lines) != 1 || !strings.Contains(lines[0], `"level":"warn"`) || !strings.Contains(lines[0], `"skipped":2`) {
		t.Errorf("log = %q, want one warning with skipped 2", logs)
	}

	_, _, logs = mergeCommitsOverFakeGit(t, utc(t, "2026-01-01T00:00:00Z"), "commit "+good+"\n"+good+"\x001767571200\x00Merge good\n")
	if logs != "" {
		t.Errorf("log = %q for well-formed output, want none", logs)
	}
}

// The guard covers rev-list's options only: a search for the text "--output",
// which is a separate git grep argument, must find it.
func TestReader_Search_QueryThatLooksLikeAnOutputOption(t *testing.T) {
	root, id := newMirrorWith(t, map[string]string{"cli.txt": "run --output=json now\n"})
	r, id, commit := readerFor(t, root, id)
	for _, query := range []string{"--output", "--output=json"} {
		res, err := r.Search(context.Background(), id, commit, query, model.CodeSearchOptions{})
		if err != nil {
			t.Fatalf("Search(%q): %v", query, err)
		}
		if want := []model.CodeMatch{{Path: "cli.txt", Line: 1, Text: "run --output=json now"}}; !reflect.DeepEqual(res.Matches, want) {
			t.Errorf("Search(%q) = %+v, want %+v", query, res.Matches, want)
		}
	}
}

// Each subcommand's writing or escaping options are refused among its
// options: rev-list's and diff's --output write a file, and diff --no-index
// reads files outside the mirror.
func TestReadRunner_RefusesOutputOption(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "started")
	r := NewReader(ReaderOptions{Root: t.TempDir(), GitPath: fakeGit(t, "touch "+marker)})
	// tripped is the argument the error names: the one that was refused,
	// whole, not the option prefix it matched.
	for _, tc := range []struct {
		args    []string
		tripped string
	}{
		{[]string{"rev-list", "--output=/tmp/x", "HEAD"}, "--output=/tmp/x"},
		{[]string{"diff", "--output=/tmp/x", "HEAD"}, "--output=/tmp/x"},
		{[]string{"diff", "--output", "/tmp/x", "HEAD"}, `"--output"`},
		{[]string{"diff", "--no-index", "/etc/passwd", "/dev/null"}, "--no-index"},
		{[]string{"diff", "--no-color", "--no-index", "/etc/passwd", "/dev/null"}, "--no-index"},
		// git diff looks for --no-index across its arguments before it parses
		// any, so --end-of-options does not hide it.
		{[]string{"diff", "--end-of-options", "--no-index", "/etc/passwd", "/dev/null"}, "--no-index"},
		{[]string{"diff", "--end-of-options", "--output=/tmp/x"}, "--output=/tmp/x"},
		// -O<file> reads an order file, which may be anywhere.
		{[]string{"diff", "-O/etc/passwd", "HEAD"}, "-O/etc/passwd"},
		{[]string{"diff", "-O", "/etc/passwd", "HEAD"}, `"-O"`},
	} {
		_, _, _, err := r.runner.run(context.Background(), t.TempDir(), 1024, tc.args...)
		if !errors.Is(err, ErrSubcommandNotAllowed) {
			t.Errorf("run(%q) error = %v, want ErrSubcommandNotAllowed", tc.args, err)
		} else if !strings.Contains(err.Error(), tc.tripped) {
			t.Errorf("run(%q) error = %q, want it to name %s", tc.args, err, tc.tripped)
		}
		if _, err := os.Stat(marker); err == nil {
			t.Errorf("a process was started for %q", tc.args)
			os.Remove(marker)
		}
	}
	// After -- an argument is a path, never an option, so the guard lets it
	// through.
	for _, args := range [][]string{
		{"diff", "--", "--no-index"},
		{"diff", "--", "-O/etc/passwd"},
	} {
		os.Remove(marker)
		if _, _, _, err := r.runner.run(context.Background(), t.TempDir(), 1024, args...); err != nil {
			t.Errorf("run(%q): %v", args, err)
		}
		if _, err := os.Stat(marker); err != nil {
			t.Errorf("run(%q) started no process", args)
		}
	}
}
