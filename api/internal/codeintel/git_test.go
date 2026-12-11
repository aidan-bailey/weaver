package codeintel

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

var bg = context.Background()

func TestMirrorHead(t *testing.T) {
	g := testGit(t)

	t.Run("returns the default branch and its commit", func(t *testing.T) {
		mirror, commit := newMirror(t)
		want := commit(map[string]string{"a.go": "package a"})
		head, ok, err := g.MirrorHead(bg, mirror)
		if err != nil || !ok {
			t.Fatalf("MirrorHead = %v, %v, %v", head, ok, err)
		}
		if head.Branch != "main" || head.Commit != want {
			t.Errorf("head = %+v, want main at %s", head, want)
		}
	})

	t.Run("not ok for an empty mirror", func(t *testing.T) {
		mirror, _ := newMirror(t)
		head, ok, err := g.MirrorHead(bg, mirror)
		if err != nil || ok || head != (Head{}) {
			t.Errorf("MirrorHead = %v, %v, %v; want zero, false, nil", head, ok, err)
		}
	})

	t.Run("not ok for a missing directory", func(t *testing.T) {
		head, ok, err := g.MirrorHead(bg, filepath.Join(t.TempDir(), "absent.git"))
		if err != nil || ok || head != (Head{}) {
			t.Errorf("MirrorHead = %v, %v, %v; want zero, false, nil", head, ok, err)
		}
	})

	t.Run("not ok for a path that is a file", func(t *testing.T) {
		f := filepath.Join(t.TempDir(), "file")
		if err := os.WriteFile(f, nil, 0o644); err != nil {
			t.Fatal(err)
		}
		if _, ok, err := g.MirrorHead(bg, f); err != nil || ok {
			t.Errorf("ok = %v, err = %v; want false, nil", ok, err)
		}
	})

	t.Run("a directory that is no repository is an error", func(t *testing.T) {
		if _, _, err := g.MirrorHead(bg, t.TempDir()); err == nil {
			t.Error("want an error")
		}
	})

	t.Run("HEAD that names no branch is an error", func(t *testing.T) {
		mirror, commit := newMirror(t)
		id := commit(map[string]string{"a.go": "package a"})
		if err := os.WriteFile(filepath.Join(mirror, "HEAD"), []byte("ref: refs/tags/v1\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, _, err := g.MirrorHead(bg, mirror); err == nil {
			t.Errorf("want an error for HEAD at a tag of %s", id)
		}
	})

	t.Run("relative mirror path", func(t *testing.T) {
		mirror, commit := newMirror(t)
		want := commit(map[string]string{"a.go": "package a"})
		wd, err := os.Getwd()
		if err != nil {
			t.Fatal(err)
		}
		rel, err := filepath.Rel(wd, mirror)
		if err != nil {
			t.Skip(err)
		}
		head, ok, err := g.MirrorHead(bg, rel)
		if err != nil || !ok || head.Commit != want {
			t.Errorf("MirrorHead = %v, %v, %v", head, ok, err)
		}
	})
}

func TestSync_ClonesShared(t *testing.T) {
	g := testGit(t)
	mirror, commit := newMirror(t)
	id := commit(map[string]string{"a.go": "package a", "sub/b.txt": "b"})
	checkout := filepath.Join(t.TempDir(), "deep", "er", "checkout")

	if err := g.Sync(bg, mirror, checkout, id); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, checkout, "a.go"); got != "package a" {
		t.Errorf("a.go = %q", got)
	}
	if got := readFile(t, checkout, "sub/b.txt"); got != "b" {
		t.Errorf("sub/b.txt = %q", got)
	}
	if head := readFile(t, checkout, ".git/HEAD"); strings.HasPrefix(head, "ref:") {
		t.Errorf(".git/HEAD = %q, want a detached HEAD", head)
	}
	if got := runGit(t, checkout, "rev-parse", "HEAD"); got != id {
		t.Errorf("HEAD = %s, want %s", got, id)
	}
	alt := readFile(t, checkout, ".git/objects/info/alternates")
	realMirror, err := filepath.EvalSymlinks(mirror)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(alt, filepath.Join(realMirror, "objects")) {
		t.Errorf("alternates = %q, want the mirror's objects %s", alt, realMirror)
	}
	if got, err := g.CheckoutCommit(bg, checkout); err != nil || got != id {
		t.Errorf("CheckoutCommit = %q, %v; want %s", got, err, id)
	}
}

func TestSync_UpdatesAndKeepsUntracked(t *testing.T) {
	g := testGit(t)
	mirror, commit := newMirror(t)
	first := commit(map[string]string{"a.go": "one", "gone.go": "x"})
	checkout := filepath.Join(t.TempDir(), "checkout")
	if err := g.Sync(bg, mirror, checkout, first); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(checkout, "node_modules"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(checkout, "node_modules", "x"), []byte("dep"), 0o644); err != nil {
		t.Fatal(err)
	}
	// A local edit of a tracked file is overwritten.
	if err := os.WriteFile(filepath.Join(checkout, "a.go"), []byte("edited"), 0o644); err != nil {
		t.Fatal(err)
	}

	second := commit(map[string]string{"a.go": "two", "new.go": "n"})
	if err := g.Sync(bg, mirror, checkout, second); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, checkout, "a.go"); got != "two" {
		t.Errorf("a.go = %q, want two", got)
	}
	if got := readFile(t, checkout, "new.go"); got != "n" {
		t.Errorf("new.go = %q", got)
	}
	if got := readFile(t, checkout, "node_modules/x"); got != "dep" {
		t.Errorf("untracked node_modules/x = %q, want it kept", got)
	}
	if got, err := g.CheckoutCommit(bg, checkout); err != nil || got != second {
		t.Errorf("CheckoutCommit = %q, %v; want %s", got, err, second)
	}

	files, err := g.TrackedFiles(bg, checkout)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"a.go", "gone.go", "new.go"}; !reflect.DeepEqual(files, want) {
		t.Errorf("TrackedFiles = %v, want %v", files, want)
	}
}

func TestSync_ReclonesBrokenCheckout(t *testing.T) {
	g := testGit(t)
	mirror, commit := newMirror(t)
	id := commit(map[string]string{"a.go": "package a"})
	checkout := filepath.Join(t.TempDir(), "checkout")
	if err := g.Sync(bg, mirror, checkout, id); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(checkout, ".git", "HEAD"), []byte("garbage\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err := g.CheckoutCommit(bg, checkout); err != nil || got != "" {
		t.Errorf("CheckoutCommit of a broken checkout = %q, %v; want empty, nil", got, err)
	}

	second := commit(map[string]string{"a.go": "package b"})
	if err := g.Sync(bg, mirror, checkout, second); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, checkout, "a.go"); got != "package b" {
		t.Errorf("a.go = %q", got)
	}
	if got, err := g.CheckoutCommit(bg, checkout); err != nil || got != second {
		t.Errorf("CheckoutCommit = %q, %v; want %s", got, err, second)
	}
}

func TestSync_ReclonesDirectoryThatIsNotARepository(t *testing.T) {
	g := testGit(t)
	mirror, commit := newMirror(t)
	id := commit(map[string]string{"a.go": "package a"})
	checkout := filepath.Join(t.TempDir(), "checkout")
	if err := os.MkdirAll(checkout, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(checkout, "stray"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err := g.CheckoutCommit(bg, checkout); err != nil || got != "" {
		t.Errorf("CheckoutCommit = %q, %v; want empty, nil", got, err)
	}
	if err := g.Sync(bg, mirror, checkout, id); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, checkout, "a.go"); got != "package a" {
		t.Errorf("a.go = %q", got)
	}
	if _, err := os.Stat(filepath.Join(checkout, "stray")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("stray file survived the reclone: %v", err)
	}
}

func TestSync_ReclonesAfterForcePush(t *testing.T) {
	g := testGit(t)
	mirror, commit := newMirror(t)
	id := commit(map[string]string{"a.go": "one"})
	checkout := filepath.Join(t.TempDir(), "checkout")
	if err := g.Sync(bg, mirror, checkout, id); err != nil {
		t.Fatal(err)
	}
	// Rewrite history: main moves to an unrelated root commit.
	runGit(t, mirror, "update-ref", "-d", "refs/heads/main")
	other := t.TempDir()
	runGit(t, other, "init", "--initial-branch=main")
	if err := os.WriteFile(filepath.Join(other, "a.go"), []byte("rewritten"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, other, "add", "-A")
	runGit(t, other, "commit", "-m", "rewritten")
	rewritten := runGit(t, other, "rev-parse", "HEAD")
	runGit(t, other, "push", mirror, "main")

	if err := g.Sync(bg, mirror, checkout, rewritten); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, checkout, "a.go"); got != "rewritten" {
		t.Errorf("a.go = %q", got)
	}
}

func TestSync_ReadOnlyMirror(t *testing.T) {
	g := testGit(t)
	mirror, commit := newMirror(t)
	first := commit(map[string]string{"a.go": "one"})
	root := filepath.Dir(mirror)
	setWritable := func(mode string) {
		t.Helper()
		runCmd(t, "chmod", "-R", mode, mirror)
	}
	// The mirror is deleted with the temp dir, which needs write access back.
	t.Cleanup(func() { setWritable("u+w") })

	checkout := filepath.Join(root, "checkout")
	setWritable("a-w")
	if err := g.Sync(bg, mirror, checkout, first); err != nil {
		t.Fatalf("clone from a read-only mirror: %v", err)
	}

	setWritable("u+w")
	second := commit(map[string]string{"a.go": "two"})
	setWritable("a-w")
	if err := g.Sync(bg, mirror, checkout, second); err != nil {
		t.Fatalf("update from a read-only mirror: %v", err)
	}
	if got := readFile(t, checkout, "a.go"); got != "two" {
		t.Errorf("a.go = %q, want two", got)
	}
	if _, ok, err := g.MirrorHead(bg, mirror); err != nil || !ok {
		t.Errorf("MirrorHead on a read-only mirror: %v, %v", ok, err)
	}
}

func runCmd(t *testing.T, name string, args ...string) {
	t.Helper()
	if out, err := exec.Command(name, args...).CombinedOutput(); err != nil {
		t.Fatalf("%s %v: %v\n%s", name, args, err, out)
	}
}

func TestSync_Errors(t *testing.T) {
	g := testGit(t)
	mirror, commit := newMirror(t)
	id := commit(map[string]string{"a.go": "package a"})

	t.Run("not a full commit id", func(t *testing.T) {
		checkout := filepath.Join(t.TempDir(), "checkout")
		for _, bad := range []string{"", "main", "--upload-pack=x", id[:12]} {
			if err := g.Sync(bg, mirror, checkout, bad); err == nil {
				t.Errorf("Sync(%q) succeeded", bad)
			}
		}
	})

	t.Run("a commit the mirror lacks leaves no checkout", func(t *testing.T) {
		checkout := filepath.Join(t.TempDir(), "checkout")
		missing := strings.Repeat("a", 40)
		if err := g.Sync(bg, mirror, checkout, missing); err == nil {
			t.Fatal("want an error")
		}
		if _, err := os.Stat(checkout); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("checkout left behind: %v", err)
		}
	})

	t.Run("a missing mirror", func(t *testing.T) {
		checkout := filepath.Join(t.TempDir(), "checkout")
		if err := g.Sync(bg, filepath.Join(t.TempDir(), "absent.git"), checkout, id); err == nil {
			t.Error("want an error")
		}
	})

	t.Run("a cancelled context", func(t *testing.T) {
		ctx, cancel := context.WithCancel(bg)
		cancel()
		checkout := filepath.Join(t.TempDir(), "checkout")
		err := g.Sync(ctx, mirror, checkout, id)
		if !errors.Is(err, context.Canceled) {
			t.Errorf("err = %v, want context.Canceled", err)
		}
	})

	t.Run("a cancelled context keeps an existing checkout", func(t *testing.T) {
		checkout := filepath.Join(t.TempDir(), "checkout")
		if err := g.Sync(bg, mirror, checkout, id); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(bg)
		cancel()
		if err := g.Sync(ctx, mirror, checkout, id); !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
		if got, _ := g.CheckoutCommit(bg, checkout); got != id {
			t.Errorf("a cancelled update removed the checkout (commit %q)", got)
		}
	})
}

func TestCheckoutCommit_NoCheckout(t *testing.T) {
	g := testGit(t)
	got, err := g.CheckoutCommit(bg, filepath.Join(t.TempDir(), "absent"))
	if err != nil || got != "" {
		t.Errorf("CheckoutCommit = %q, %v; want empty, nil", got, err)
	}
}

// stubGit writes an executable `git` into a new directory that sh runs, and
// returns that directory.
func stubGit(t *testing.T, script string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "git"), []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestGit_Environment(t *testing.T) {
	realDir := realGitDir(t)
	envBin, err := exec.LookPath("env")
	if err != nil {
		t.Skip(err)
	}
	mirror, commit := newMirror(t)
	commit(map[string]string{"a.go": "package a"})

	dump := filepath.Join(t.TempDir(), "env.txt")
	stub := stubGit(t, envBin+` > '`+dump+`'
exec '`+filepath.Join(realDir, "git")+`' "$@"`)

	t.Setenv("GIT_TRACE", "1")
	t.Setenv("CODEINTEL_TEST_MARKER", "leak")
	t.Setenv("SERENA_TOKEN", "secret")
	t.Setenv("GIT_DIR", "/nonexistent")

	g := NewGit(stub + string(os.PathListSeparator) + realDir)
	if _, ok, err := g.MirrorHead(bg, mirror); err != nil || !ok {
		t.Fatalf("MirrorHead = %v, %v", ok, err)
	}
	b, err := os.ReadFile(dump)
	if err != nil {
		t.Fatalf("the stub git did not run: %v", err)
	}
	env := strings.Split(strings.TrimSpace(string(b)), "\n")
	for _, bad := range []string{"GIT_TRACE=", "CODEINTEL_TEST_MARKER=", "SERENA_TOKEN="} {
		for _, line := range env {
			if strings.HasPrefix(line, bad) {
				t.Errorf("the child inherited %q", line)
			}
		}
	}
	for _, want := range []string{
		"PATH=" + stub + string(os.PathListSeparator) + realDir,
		"HOME=" + os.TempDir(),
		"LC_ALL=C",
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_TERMINAL_PROMPT=0",
		"GIT_CONFIG_COUNT=4",
		"GIT_CONFIG_KEY_0=safe.directory",
		"GIT_CONFIG_VALUE_0=*",
		// A repository must not run a hook or a monitor, nor check out a link.
		"GIT_CONFIG_KEY_1=core.hooksPath",
		"GIT_CONFIG_VALUE_1=/dev/null",
		"GIT_CONFIG_KEY_2=core.fsmonitor",
		"GIT_CONFIG_VALUE_2=false",
		"GIT_CONFIG_KEY_3=core.symlinks",
		"GIT_CONFIG_VALUE_3=false",
		"GIT_ALLOW_PROTOCOL=file",
		"GIT_DIR=" + mirror,
	} {
		if !slices.Contains(env, want) {
			t.Errorf("environment lacks %q:\n%s", want, b)
		}
	}
}

func TestGit_UsesItsOwnPath(t *testing.T) {
	// A stub git first on the supervisor's own PATH must not be found.
	mirror, _ := newMirror(t)
	g := NewGit(realGitDir(t))
	marker := filepath.Join(t.TempDir(), "ran")
	t.Setenv("PATH", stubGit(t, "echo ran > '"+marker+"'; exit 1")+string(os.PathListSeparator)+os.Getenv("PATH"))
	if _, _, err := g.MirrorHead(bg, mirror); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Error("git was found through the process PATH")
	}
}

func TestGit_NoGitOnPath(t *testing.T) {
	mirror, _ := newMirror(t)
	g := NewGit(t.TempDir() + string(os.PathListSeparator) + "")
	if _, _, err := g.MirrorHead(bg, mirror); err == nil || !strings.Contains(err.Error(), "git not found") {
		t.Errorf("err = %v, want git not found", err)
	}
}

func TestGit_TimeoutKillsTheGroup(t *testing.T) {
	mirror, _ := newMirror(t)
	sleep, err := exec.LookPath("sleep")
	if err != nil {
		t.Skip(err)
	}
	// The sleeping child holds the stdout pipe; the group kill ends both.
	g := NewGit(stubGit(t, sleep+" 30 & wait"))
	g.timeout = 200 * time.Millisecond
	start := time.Now()
	_, _, err = g.MirrorHead(bg, mirror)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v, want a deadline error", err)
	}
	if d := time.Since(start); d > 10*time.Second {
		t.Errorf("took %v to give up", d)
	}
}

func TestGit_OutputTooLarge(t *testing.T) {
	var b limitBuffer
	b.max = 4
	if n, err := b.Write([]byte("abcd")); err != nil || n != 4 {
		t.Fatalf("Write = %d, %v", n, err)
	}
	if _, err := b.Write([]byte("e")); !errors.Is(err, errOutputTooLarge) {
		t.Errorf("err = %v, want errOutputTooLarge", err)
	}

	w := &capWriter{max: 3}
	if n, err := w.Write([]byte("abcdef")); err != nil || n != 6 {
		t.Fatalf("capWriter.Write = %d, %v", n, err)
	}
	if n, err := w.Write([]byte("gh")); err != nil || n != 2 {
		t.Fatalf("capWriter.Write = %d, %v", n, err)
	}
	if got := w.buf.String(); got != "abc" {
		t.Errorf("capWriter kept %q, want abc", got)
	}
}

func TestChangedFiles(t *testing.T) {
	g := testGit(t)
	mirror, commit := newMirror(t)
	first := commit(map[string]string{"a.go": "one", "b.go": "one", "keep.go": "k"})
	checkout := filepath.Join(t.TempDir(), "checkout")
	if err := g.Sync(bg, mirror, checkout, first); err != nil {
		t.Fatal(err)
	}
	second := commit(map[string]string{"a.go": "two", "sub/c.go": "new"})
	if err := g.Sync(bg, mirror, checkout, second); err != nil {
		t.Fatal(err)
	}

	got, err := g.ChangedFiles(bg, checkout, first, second)
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(got)
	if want := []string{"a.go", "sub/c.go"}; !reflect.DeepEqual(got, want) {
		t.Errorf("ChangedFiles = %v, want %v", got, want)
	}

	if got, err := g.ChangedFiles(bg, checkout, second, second); err != nil || len(got) != 0 {
		t.Errorf("ChangedFiles of one commit = %v, %v; want none", got, err)
	}
	if got, err := g.ChangedFiles(bg, checkout, "", second); err != nil || got != nil {
		t.Errorf("ChangedFiles from empty = %v, %v; want nil, nil", got, err)
	}
	if _, err := g.ChangedFiles(bg, checkout, "main", second); err == nil {
		t.Error("want an error for a from that is no commit id")
	}
	if _, err := g.ChangedFiles(bg, checkout, strings.Repeat("b", 40), second); err == nil {
		t.Error("want an error for a commit the checkout lacks")
	}
}

func TestTrackedFiles_NamesWithSpecialCharacters(t *testing.T) {
	g := testGit(t)
	mirror, commit := newMirror(t)
	id := commit(map[string]string{"dir with space/é.go": "x", "a.go": "y"})
	checkout := filepath.Join(t.TempDir(), "checkout")
	if err := g.Sync(bg, mirror, checkout, id); err != nil {
		t.Fatal(err)
	}
	files, err := g.TrackedFiles(bg, checkout)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"a.go", "dir with space/é.go"}; !reflect.DeepEqual(files, want) {
		t.Errorf("TrackedFiles = %q, want %q", files, want)
	}
	if _, err := g.TrackedFiles(bg, filepath.Join(t.TempDir(), "absent")); err == nil {
		t.Error("want an error for a missing checkout")
	}
}

func TestIgnoredTracked(t *testing.T) {
	g := testGit(t)
	mirror, commit := newMirror(t)
	commit(map[string]string{"a.go": "x", "gen/b.go": "y", "keep.go": "z", "dir with space/é.log": "w"})
	id := commit(map[string]string{".gitignore": "/a.go\ngen/\n*.log\n"}) // ignored, yet still tracked
	checkout := filepath.Join(t.TempDir(), "checkout")
	if err := g.Sync(bg, mirror, checkout, id); err != nil {
		t.Fatal(err)
	}
	got, err := g.IgnoredTracked(bg, checkout)
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(got)
	if want := []string{"a.go", "dir with space/é.log", "gen/b.go"}; !reflect.DeepEqual(got, want) {
		t.Errorf("IgnoredTracked = %q, want %q", got, want)
	}
	if _, err := g.IgnoredTracked(bg, filepath.Join(t.TempDir(), "absent")); err == nil {
		t.Error("want an error for a missing checkout")
	}
}

// A tracked symlink must reach a checkout as a plain file holding the link's
// target: a link to ../<another checkout> would otherwise let an installer
// that empties or fills the directory work outside its own checkout.
func TestSync_TrackedSymlinksArriveAsPlainFiles(t *testing.T) {
	g := testGit(t)
	root := t.TempDir()
	mirror, commit := newMirrorAt(t, filepath.Join(root, "mirror.git"), filepath.Join(root, "work"))
	work := filepath.Join(root, "work")
	link := func(name, target string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(filepath.Join(work, name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, filepath.Join(work, name)); err != nil {
			t.Fatal(err)
		}
	}
	link("node_modules", "../other")
	link(".venv", "../../cache")
	first := commit(map[string]string{"a.go": "package a"})

	checkout := filepath.Join(t.TempDir(), "checkout")
	wantPlain := func(when string) {
		t.Helper()
		for name, target := range map[string]string{"node_modules": "../other", ".venv": "../../cache", "later": "/etc"} {
			p := filepath.Join(checkout, name)
			fi, err := os.Lstat(p)
			if err != nil {
				if name == "later" && when == "clone" {
					continue
				}
				t.Fatalf("%s: %v", when, err)
			}
			if !fi.Mode().IsRegular() {
				t.Errorf("%s: %s is %v, want a plain file", when, name, fi.Mode())
			} else if got := readFile(t, checkout, name); got != target {
				t.Errorf("%s: %s holds %q, want the link's target %q", when, name, got, target)
			}
		}
	}
	if err := g.Sync(bg, mirror, checkout, first); err != nil {
		t.Fatal(err)
	}
	wantPlain("clone")

	link("later", "/etc")
	second := commit(map[string]string{"a.go": "package b"})
	if err := g.Sync(bg, mirror, checkout, second); err != nil {
		t.Fatal(err)
	}
	wantPlain("head move")
}

// SyncFresh says whether the checkout was made from scratch, which loses what
// a caller installed in it.
func TestSyncFresh_ReportsAFreshCheckout(t *testing.T) {
	g := testGit(t)
	mirror, commit := newMirror(t)
	first := commit(map[string]string{"a.go": "package a"})
	checkout := filepath.Join(t.TempDir(), "checkout")

	if fresh, err := g.SyncFresh(bg, mirror, checkout, first); err != nil || !fresh {
		t.Errorf("a new checkout: fresh = %v, err = %v; want true", fresh, err)
	}
	if fresh, err := g.SyncFresh(bg, mirror, checkout, first); err != nil || fresh {
		t.Errorf("an unchanged checkout: fresh = %v, err = %v; want false", fresh, err)
	}
	second := commit(map[string]string{"a.go": "package b"})
	if fresh, err := g.SyncFresh(bg, mirror, checkout, second); err != nil || fresh {
		t.Errorf("a head move: fresh = %v, err = %v; want false", fresh, err)
	}
	if err := os.WriteFile(filepath.Join(checkout, ".git", "HEAD"), []byte("garbage\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	third := commit(map[string]string{"a.go": "package c"})
	if fresh, err := g.SyncFresh(bg, mirror, checkout, third); err != nil || !fresh {
		t.Errorf("a broken checkout: fresh = %v, err = %v; want true", fresh, err)
	}
}

// A clone or fetch from a mirror runs git-upload-pack as a child of git, and
// before git 2.4x (Debian bookworm's 2.39 is the image's) that child drops the
// safe.directory config of GIT_CONFIG_COUNT: it refuses a mirror owned by
// another user ("detected dubious ownership") however the parent is set. So
// both calls name the upload-pack command with the setting in it. The refusal
// needs a mirror owned by another uid, which a test cannot make without root,
// so this pins the arguments and the sync tests above pin that git accepts them.
func TestSync_MirrorCallsCarrySafeDirectoryToUploadPack(t *testing.T) {
	realDir := realGitDir(t)
	mirror, commit := newMirror(t)
	first := commit(map[string]string{"a.go": "package a"})
	second := commit(map[string]string{"a.go": "package a // 2"})

	log := filepath.Join(t.TempDir(), "calls.txt")
	stub := stubGit(t, `printf '%s\n' "$*" >> '`+log+`'
exec '`+filepath.Join(realDir, "git")+`' "$@"`)
	g := NewGit(stub + string(os.PathListSeparator) + realDir)

	checkout := filepath.Join(t.TempDir(), "checkout")
	if err := g.Sync(bg, mirror, checkout, first); err != nil {
		t.Fatal(err)
	}
	if err := g.Sync(bg, mirror, checkout, second); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	const want = "--upload-pack=git -c 'safe.directory=*' upload-pack"
	var clones, fetches int
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		switch {
		case strings.HasPrefix(line, "clone "):
			clones++
		case strings.HasPrefix(line, "fetch "):
			fetches++
		default:
			continue
		}
		if !strings.Contains(line, want) {
			t.Errorf("git call %q lacks %q", line, want)
		}
	}
	if clones != 1 || fetches != 1 {
		t.Errorf("saw %d clones and %d fetches, want 1 and 1:\n%s", clones, fetches, b)
	}
}
