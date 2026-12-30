//go:build unix

package gitmirror

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/google/uuid"
)

func keepAll(string) bool { return true }

func keepGo(path string) bool { return strings.HasSuffix(path, ".go") }

// exportOptions is limits no fixture reaches.
func exportOptions(keep func(string) bool) ExportOptions {
	return ExportOptions{Keep: keep, MaxFile: 1 << 20, MaxFiles: 1000, MaxBytes: 1 << 20}
}

// exportDir returns a new empty directory and a root on it, alone in its
// parent so that a test can see anything written beside it.
func exportDir(t *testing.T) (string, *os.Root) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "dst")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Close() })
	return dir, root
}

// filesUnder returns everything under dir but its directories, by
// slash-separated path, with each file's content.
func filesUnder(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		body, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		files[filepath.ToSlash(rel)] = string(body)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// mktreeT writes a tree object with the given `ls-tree` lines, as a crafted
// repository can hold, and returns its ID.
func mktreeT(t *testing.T, gitDir string, lines ...string) string {
	t.Helper()
	cmd := exec.Command("git", "mktree")
	cmd.Dir = gitDir
	cmd.Stdin = strings.NewReader(strings.Join(lines, "\n") + "\n")
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("git mktree %q: %v", lines, err)
	}
	return strings.TrimSpace(string(out))
}

func commitTreeT(t *testing.T, gitDir, tree string) string {
	t.Helper()
	return gitT(t, gitDir, "commit-tree", "-m", "crafted", tree)
}

func TestReader_Export_WritesTheKeptFiles(t *testing.T) {
	root, id := newMirrorWith(t, map[string]string{
		"src/price list #1 (é).ts": "export const price = 1\n",
		"web/[id]/page.tsx":        "export default null\n",
		// Larger than a pipe holds, with NULs and newlines in it.
		"blob.bin": strings.Repeat("\x00\n\xff", 100_000),
		// The same object as src/a.go, so git is asked for it twice.
		"dup.go": "package src\n",
	})
	r, id, commit := readerFor(t, root, id)
	dir, dst := exportDir(t)

	got, err := r.Export(context.Background(), id, commit, dst, exportOptions(func(path string) bool {
		for _, suffix := range []string{".go", ".ts", ".tsx", ".bin", "noeol.txt"} {
			if strings.HasSuffix(path, suffix) {
				return true
			}
		}
		return false
	}))
	if err != nil {
		t.Fatal(err)
	}

	want := []string{"blob.bin", "dup.go", "noeol.txt", "src/a.go", "src/b.go", "src/price list #1 (é).ts", "web/[id]/page.tsx"}
	if !reflect.DeepEqual(got.Paths, want) {
		t.Errorf("Paths = %q, want %q", got.Paths, want)
	}
	if len(got.Skipped) != 0 {
		t.Errorf("Skipped = %q, want none", got.Skipped)
	}
	files := filesUnder(t, dir)
	if len(files) != len(want) {
		t.Errorf("the directory holds %d files, want %d", len(files), len(want))
	}
	var total int64
	for _, path := range want {
		show := exec.Command("git", "show", commit+":"+path)
		show.Dir = filepath.Join(root, id.String()+".git")
		blob, err := show.Output()
		if err != nil {
			t.Fatalf("git show %s: %v", path, err)
		}
		if files[path] != string(blob) {
			t.Errorf("%s holds %d bytes, want git's %d", path, len(files[path]), len(blob))
		}
		total += int64(len(blob))
	}
	if got.Bytes != total {
		t.Errorf("Bytes = %d, want %d", got.Bytes, total)
	}
}

// The extractor reads the files as another user, so their modes must not
// follow the worker's umask.
func TestReader_Export_ModesDoNotFollowTheUmask(t *testing.T) {
	r, id, commit := readerAt(t)
	dir, dst := exportDir(t)
	old := syscall.Umask(0o077)
	defer syscall.Umask(old)

	if _, err := r.Export(context.Background(), id, commit, dst, exportOptions(keepGo)); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]os.FileMode{"src": os.ModeDir | 0o755, "src/a.go": 0o644} {
		info, err := os.Stat(filepath.Join(dir, path))
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode() != want {
			t.Errorf("%s mode = %v, want %v", path, info.Mode(), want)
		}
	}
}

func TestReader_Export_LeavesLinksAndSubmodulesOut(t *testing.T) {
	root, id := newMirror(t)
	gitDir := filepath.Join(root, id.String()+".git")
	// main's own entries, the symbolic link among them, and a submodule.
	lines := append(strings.Split(gitT(t, gitDir, "ls-tree", "refs/heads/main"), "\n"),
		"160000 commit "+strings.Repeat("1", 40)+"\tsub")
	commit := commitTreeT(t, gitDir, mktreeT(t, gitDir, lines...))
	r := NewReader(ReaderOptions{Root: root})
	dir, dst := exportDir(t)

	got, err := r.Export(context.Background(), id, commit, dst, exportOptions(keepAll))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"link", "sub"} {
		if _, err := os.Lstat(filepath.Join(dir, name)); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s: Lstat = %v, want it not written", name, err)
		}
		for _, path := range append(got.Paths, got.Skipped...) {
			if path == name {
				t.Errorf("%s is in Paths %q or Skipped %q", name, got.Paths, got.Skipped)
			}
		}
	}
	if _, ok := filesUnder(t, dir)["README.md"]; !ok {
		t.Error("README.md was not written")
	}
}

func TestReader_Export_SkipsALargeFile(t *testing.T) {
	r, id, commit := readerAt(t)
	// src/b.go is 25 bytes, src/a.go 12.
	for _, tc := range []struct {
		maxFile        int64
		paths, skipped []string
	}{
		{maxFile: 25, paths: []string{"src/a.go", "src/b.go"}},
		{maxFile: 24, paths: []string{"src/a.go"}, skipped: []string{"src/b.go"}},
		{maxFile: 0, skipped: []string{"src/a.go", "src/b.go"}},
	} {
		dir, dst := exportDir(t)
		opts := exportOptions(keepGo)
		opts.MaxFile = tc.maxFile
		got, err := r.Export(context.Background(), id, commit, dst, opts)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got.Paths, tc.paths) || !reflect.DeepEqual(got.Skipped, tc.skipped) {
			t.Errorf("MaxFile %d: Paths %q Skipped %q, want %q and %q", tc.maxFile, got.Paths, got.Skipped, tc.paths, tc.skipped)
		}
		if files := filesUnder(t, dir); len(files) != len(tc.paths) {
			t.Errorf("MaxFile %d: the directory holds %d files, want %d", tc.maxFile, len(files), len(tc.paths))
		}
	}
}

func TestReader_Export_TooLarge(t *testing.T) {
	// The two .go files hold 37 bytes.
	for _, tc := range []struct {
		name     string
		maxFiles int
		maxBytes int64
		maxList  int // 0 leaves the reader's own
		tooLarge bool
	}{
		{name: "at both limits", maxFiles: 2, maxBytes: 37},
		{name: "one file over", maxFiles: 1, maxBytes: 37, tooLarge: true},
		{name: "one byte over", maxFiles: 2, maxBytes: 36, tooLarge: true},
		{name: "no files allowed", maxFiles: 0, maxBytes: 37, tooLarge: true},
		{name: "no bytes allowed", maxFiles: 2, maxBytes: 0, tooLarge: true},
		{name: "a listing cut at its cap", maxFiles: 2, maxBytes: 37, maxList: 100, tooLarge: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, id, commit := readerAt(t)
			if tc.maxList > 0 {
				r.maxExportList = tc.maxList
			}
			dir, dst := exportDir(t)
			opts := exportOptions(keepGo)
			opts.MaxFiles, opts.MaxBytes = tc.maxFiles, tc.maxBytes
			_, err := r.Export(context.Background(), id, commit, dst, opts)
			if !tc.tooLarge {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if !errors.Is(err, ErrExportTooLarge) {
				t.Errorf("Export = %v, want ErrExportTooLarge", err)
			}
			entries, readErr := os.ReadDir(dir)
			if readErr != nil || len(entries) != 0 {
				t.Errorf("the directory holds %v (%v), want nothing", entries, readErr)
			}
		})
	}
}

func TestReader_Export_StaysInsideTheDirectory(t *testing.T) {
	root, id := newMirror(t)
	gitDir := filepath.Join(root, id.String()+".git")
	blob := gitT(t, gitDir, "rev-parse", "refs/heads/main:src/a.go")
	evil := mktreeT(t, gitDir, "100644 blob "+blob+"\tevil.go")
	commit := commitTreeT(t, gitDir, mktreeT(t, gitDir,
		"040000 tree "+evil+"\t..",
		"100644 blob "+blob+"\tok.go",
	))
	r := NewReader(ReaderOptions{Root: root})
	dir, dst := exportDir(t)

	got, err := r.Export(context.Background(), id, commit, dst, exportOptions(keepAll))
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"../evil.go"}; !reflect.DeepEqual(got.Skipped, want) {
		t.Errorf("Skipped = %q, want %q", got.Skipped, want)
	}
	if want := []string{"ok.go"}; !reflect.DeepEqual(got.Paths, want) {
		t.Errorf("Paths = %q, want %q", got.Paths, want)
	}
	beside, err := os.ReadDir(filepath.Dir(dir))
	if err != nil || len(beside) != 1 {
		t.Errorf("the directory's parent holds %v (%v), want only the directory", beside, err)
	}
}

// Paths filepath.IsLocal accepts but an fs.FS can't open are skipped too, as
// is an entry that names the directory itself.
func TestReader_Export_SkipsAPathAnFSCannotOpen(t *testing.T) {
	root, id := newMirror(t)
	gitDir := filepath.Join(root, id.String()+".git")
	blob := gitT(t, gitDir, "rev-parse", "refs/heads/main:src/a.go")
	file := func(name string) string { return "100644 blob " + blob + "\t" + name }
	up := mktreeT(t, gitDir, "040000 tree "+mktreeT(t, gitDir, file("b.go"))+"\t..")
	commit := commitTreeT(t, gitDir, mktreeT(t, gitDir,
		file("."),
		"040000 tree "+up+"\ta",
		file("caf\xe9.go"), // not UTF-8
		file("ok.go"),
	))
	r := NewReader(ReaderOptions{Root: root})
	dir, dst := exportDir(t)

	got, err := r.Export(context.Background(), id, commit, dst, exportOptions(keepAll))
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{".", "a/../b.go", "caf\xe9.go"}; !reflect.DeepEqual(got.Skipped, want) {
		t.Errorf("Skipped = %q, want %q", got.Skipped, want)
	}
	if files := filesUnder(t, dir); !reflect.DeepEqual(files, map[string]string{"ok.go": "package src\n"}) {
		t.Errorf("the directory holds %q, want only ok.go", files)
	}
}

// catFileGit is a fake git that lists with the real one and answers cat-file
// with body, which reads the object IDs from its standard input.
func catFileGit(t *testing.T, body string) string {
	t.Helper()
	return fakeGit(t, "if [ \"$1\" != cat-file ]; then exec git \"$@\"; fi\n"+body)
}

// An answer that is not the listed blob is an error, never an empty file.
func TestReader_Export_RefusesAnAnswerThatIsNotTheListedBlob(t *testing.T) {
	root, id := newMirror(t)
	_, _, commit := readerFor(t, root, id)
	// The one file kept is src/a.go: 12 bytes.
	for _, tc := range []struct{ name, body, want string }{
		{"missing", `read id; echo "$id missing"`, "missing"},
		{"another type", `read id; printf '%s tree 12\npackage src\n\n' "$id"`, " tree 12"},
		{"another size", `read id; printf '%s blob 0\n\n' "$id"`, " blob 0"},
		{"another object", `read id; printf '%040d blob 12\npackage src\n\n' 0`, "0000000000"},
		{"cut short", `read id; printf '%s blob 12\npack' "$id"`, "unexpected EOF"},
		{"no answer", `read id`, "unexpected EOF"},
		{"an endless header", `read id; head -c 100000 /dev/zero`, "buffer full"},
		{"content longer than said", `read id; printf '%s blob 12\npackage src\nxx\n' "$id"`, "newline"},
		{"more than was asked", `read id; printf '%s blob 12\npackage src\n\nmore' "$id"`, "more than"},
		{"a failure after the last object", `read id; printf '%s blob 12\npackage src\n\n' "$id"; echo 'fatal: boom' >&2; exit 3`, "exit status 3: fatal: boom"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := NewReader(ReaderOptions{Root: root, GitPath: catFileGit(t, tc.body)})
			_, dst := exportDir(t)
			got, err := r.Export(context.Background(), id, commit, dst, exportOptions(func(p string) bool { return p == "src/a.go" }))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("Export = %+v, %v; want an error holding %q", got, err, tc.want)
			}
		})
	}
}

func TestReader_Export_StopsWithItsContext(t *testing.T) {
	root, id := newMirror(t)
	_, _, commit := readerFor(t, root, id)
	pidFile := filepath.Join(t.TempDir(), "pid")
	// The reader's own timeout is shorter than the caller's deadline: were it
	// applied to cat-file, the error would come early.
	r := NewReader(ReaderOptions{Root: root, Timeout: time.Second,
		GitPath: catFileGit(t, "sleep 30 &\necho $! > "+pidFile+"\nwait")})
	_, dst := exportDir(t)
	begin := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	_, err := r.Export(ctx, id, commit, dst, exportOptions(keepGo))
	if !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, ErrTimeout) {
		t.Errorf("Export = %v, want the caller's DeadlineExceeded", err)
	}
	if took := time.Since(begin); took < 2*time.Second || took > 5*time.Second {
		t.Errorf("took %v, want the caller's 2s deadline", took)
	}
	waitGone(t, pidFile)
}

// When git dies in the middle of an object, the error says what git said as
// well as what the read saw.
func TestReader_Export_KeepsGitsReasonWhenItDies(t *testing.T) {
	root, id := newMirror(t)
	_, _, commit := readerFor(t, root, id)
	const cut = `read id; printf '%s blob 12\npack' "$id"; echo 'fatal: loose object is corrupt' >&2; `
	for _, tc := range []struct{ name, body, status string }{
		{"exit", cut + "exit 128", "exit status 128"},
		{"killed from outside", cut + "kill -KILL $$", "signal: killed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := NewReader(ReaderOptions{Root: root, GitPath: catFileGit(t, tc.body)})
			_, dst := exportDir(t)
			_, err := r.Export(context.Background(), id, commit, dst, exportOptions(func(p string) bool { return p == "src/a.go" }))
			if !errors.Is(err, io.ErrUnexpectedEOF) {
				t.Fatalf("Export = %v, want it to wrap the read's unexpected EOF", err)
			}
			want := "git cat-file: " + tc.status + ": fatal: loose object is corrupt"
			if !strings.Contains(err.Error(), want) {
				t.Errorf("Export = %v, want it to hold %q", err, want)
			}
		})
	}
}

// deepCommitT commits files of 12 bytes, a00, a01 and so on, each under its
// own name and then depth directories named d. The directories share their
// tree objects, so the repository stays small however many files there are.
func deepCommitT(t *testing.T, gitDir string, files, depth int) string {
	t.Helper()
	blob := gitT(t, gitDir, "rev-parse", "refs/heads/main:src/a.go")
	var in strings.Builder
	in.WriteString("commit refs/heads/deep\ncommitter T <t@example.com> 0 +0000\ndata 0\n\n")
	for i := range files {
		fmt.Fprintf(&in, "M 100644 %s a%02d/%sf.go\n", blob, i, strings.Repeat("d/", depth))
	}
	cmd := exec.Command("git", "fast-import", "--quiet")
	cmd.Dir = gitDir
	cmd.Stdin = strings.NewReader(in.String())
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git fast-import: %v\n%s", err, out)
	}
	return gitT(t, gitDir, "rev-parse", "refs/heads/deep")
}

func assertEmpty(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 {
		t.Errorf("the directory holds %d entries (%v), want nothing made", len(entries), err)
	}
}

// The directories to make count against MaxFiles: a small repository can name
// hundreds of thousands of them.
func TestReader_Export_TooManyDirectories(t *testing.T) {
	for _, tc := range []struct {
		name         string
		files, depth int
		maxFiles     int
		tooLarge     bool
	}{
		{name: "at the limit", files: 1, depth: 3, maxFiles: 4},
		{name: "one over", files: 1, depth: 3, maxFiles: 3, tooLarge: true},
		{name: "a shared directory counts once", files: 1, depth: 0, maxFiles: 1},
		{name: "a deep shared tree", files: 60, depth: 500, maxFiles: 60, tooLarge: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, id := newMirror(t)
			commit := deepCommitT(t, filepath.Join(root, id.String()+".git"), tc.files, tc.depth)
			r := NewReader(ReaderOptions{Root: root})
			dir, dst := exportDir(t)
			opts := exportOptions(keepGo)
			opts.MaxFiles, opts.MaxBytes = tc.maxFiles, int64(12*tc.files)
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()

			got, err := r.Export(ctx, id, commit, dst, opts)
			if !tc.tooLarge {
				if err != nil || len(got.Paths) != tc.files {
					t.Errorf("Export = %d paths, %v; want %d", len(got.Paths), err, tc.files)
				}
				return
			}
			if !errors.Is(err, ErrExportTooLarge) {
				t.Errorf("Export = %v, want ErrExportTooLarge", err)
			}
			assertEmpty(t, dir)
		})
	}
}

// A path over 1,024 bytes is skipped, so its directories are neither counted
// nor made.
func TestReader_Export_SkipsADeepTree(t *testing.T) {
	root, id := newMirror(t)
	commit := deepCommitT(t, filepath.Join(root, id.String()+".git"), 60, 1000)
	r := NewReader(ReaderOptions{Root: root})
	dir, dst := exportDir(t)
	opts := exportOptions(keepGo)
	opts.MaxFiles = 100_000

	got, err := r.Export(context.Background(), id, commit, dst, opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Skipped) != 60 || len(got.Paths) != 0 || got.Bytes != 0 {
		t.Errorf("Skipped %d, Paths %d, Bytes %d; want 60, 0, 0", len(got.Skipped), len(got.Paths), got.Bytes)
	}
	assertEmpty(t, dir)
}

// rawTreeT writes a tree object holding exactly these entries in this order,
// which git mktree would sort. Each is "<mode> <name>" and an object ID.
func rawTreeT(t *testing.T, gitDir string, entries ...[2]string) string {
	t.Helper()
	var body bytes.Buffer
	for _, e := range entries {
		id, err := hex.DecodeString(e[1])
		if err != nil {
			t.Fatal(err)
		}
		body.WriteString(e[0] + "\x00")
		body.Write(id)
	}
	cmd := exec.Command("git", "hash-object", "-t", "tree", "--literally", "-w", "--stdin")
	cmd.Dir = gitDir
	cmd.Stdin = &body
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("git hash-object: %v", err)
	}
	return strings.TrimSpace(string(out))
}

// One rule says which paths are written, whatever a crafted tree holds: a path
// that can't be written loses that file, not the export.
func TestReader_Export_SkipsAPathItCannotWrite(t *testing.T) {
	root, id := newMirror(t)
	gitDir := filepath.Join(root, id.String()+".git")
	a := gitT(t, gitDir, "rev-parse", "refs/heads/main:src/a.go") // 12 bytes
	b := gitT(t, gitDir, "rev-parse", "refs/heads/main:src/b.go") // 25 bytes
	file := func(name, blob string) [2]string { return [2]string{"100644 " + name, blob} }
	sub := func(name, tree string) [2]string { return [2]string{"40000 " + name, tree} }
	tree := func(entries ...[2]string) string { return rawTreeT(t, gitDir, entries...) }
	// Four directories of 250 bytes are 1,004 bytes with their slashes.
	deep := tree(file(strings.Repeat("f", 17)+".go", a), file(strings.Repeat("g", 18)+".go", a))
	for _, c := range "4321" {
		deep = tree(sub(strings.Repeat(string(c), 250), deep))
	}
	long := strings.Repeat("1", 250) + "/" + strings.Repeat("2", 250) + "/" + strings.Repeat("3", 250) + "/" + strings.Repeat("4", 250) + "/"
	name255 := strings.Repeat("n", 252) + ".go"
	name256 := strings.Repeat("o", 253) + ".go"
	inner := tree(file("x.go", a))

	for _, tc := range []struct {
		name           string
		tree           string
		paths, skipped []string
		bytes          int64
	}{
		{name: "a file twice", tree: tree(file("d.go", a), file("d.go", b)),
			paths: []string{"d.go"}, skipped: []string{"d.go"}, bytes: 12},
		{name: "a file, then a path through it", tree: tree(file("a", a), sub("a", inner)),
			paths: []string{"a"}, skipped: []string{"a/x.go"}, bytes: 12},
		{name: "a path, then a file where its directory is", tree: tree(sub("a", inner), file("a", b)),
			paths: []string{"a/x.go"}, skipped: []string{"a"}, bytes: 12},
		{name: "a file, then a deeper path through it", tree: tree(file("a", a), sub("a", tree(sub("c", inner)))),
			paths: []string{"a"}, skipped: []string{"a/c/x.go"}, bytes: 12},
		{name: "a deeper path, then a file where its first directory is", tree: tree(sub("a", tree(sub("c", inner))), file("a", b)),
			paths: []string{"a/c/x.go"}, skipped: []string{"a"}, bytes: 12},
		{name: "a name of 255 and one of 256 bytes", tree: tree(file(name255, a), file(name256, a)),
			paths: []string{name255}, skipped: []string{name256}, bytes: 12},
		{name: "a path of 1,024 and one of 1,025 bytes", tree: deep,
			paths: []string{long + strings.Repeat("f", 17) + ".go"}, skipped: []string{long + strings.Repeat("g", 18) + ".go"}, bytes: 12},
		{name: "git's own directory, in any case", tree: tree(sub(".GIT", inner), sub(".git", inner), file("ok.go", a), sub("v", tree(file(".Git", a)))),
			paths: []string{"ok.go"}, skipped: []string{".GIT/x.go", ".git/x.go", "v/.Git"}, bytes: 12},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := NewReader(ReaderOptions{Root: root})
			dir, dst := exportDir(t)
			got, err := r.Export(context.Background(), id, commitTreeT(t, gitDir, tc.tree), dst, exportOptions(keepAll))
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got.Paths, tc.paths) || !reflect.DeepEqual(got.Skipped, tc.skipped) || got.Bytes != tc.bytes {
				t.Errorf("Paths %q Skipped %q Bytes %d\nwant %q, %q, %d", got.Paths, got.Skipped, got.Bytes, tc.paths, tc.skipped, tc.bytes)
			}
			files := filesUnder(t, dir)
			var onDisk int64
			for _, body := range files {
				onDisk += int64(len(body))
			}
			if len(files) != len(tc.paths) || onDisk != tc.bytes {
				t.Errorf("the directory holds %d files of %d bytes, want %d of %d", len(files), onDisk, len(tc.paths), tc.bytes)
			}
		})
	}
}

// cancelOnRead ends a context at the first read.
type cancelOnRead struct {
	r      io.Reader
	cancel context.CancelFunc
}

func (c cancelOnRead) Read(p []byte) (int, error) {
	c.cancel()
	return c.r.Read(p)
}

// Killing git does not stop the writing: the answers already read from the
// pipe are still there.
func TestWriteBlobs_StopsWithItsContext(t *testing.T) {
	object := strings.Repeat("1", 40)
	answer := object + " blob 2\nhi\n"
	files := []exportFile{
		{path: "a.go", object: object, size: 2},
		{path: "b.go", object: object, size: 2},
		{path: "c/d.go", object: object, size: 2},
	}
	dir, dst := exportDir(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	err := writeBlobs(ctx, cancelOnRead{strings.NewReader(strings.Repeat(answer, 3)), cancel}, dst, files)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("writeBlobs = %v, want context.Canceled", err)
	}
	if got := filesUnder(t, dir); !reflect.DeepEqual(got, map[string]string{"a.go": "hi"}) {
		t.Errorf("the directory holds %q, want only the file being written", got)
	}
	if err := makeDirs(ctx, dst, "e/f", map[string]bool{".": true}); !errors.Is(err, context.Canceled) {
		t.Errorf("makeDirs = %v, want context.Canceled", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "e")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Stat(e) = %v, want no directory made", err)
	}
}

// waitGone waits for the process whose ID pidFile holds to end.
func waitGone(t *testing.T, pidFile string) {
	t.Helper()
	text, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(text)))
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for !processGone(pid) {
		if time.Now().After(deadline) {
			t.Fatalf("process %d is still alive: the group was not killed", pid)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestReader_Export_NoCommitOrMirror(t *testing.T) {
	r, id, commit := readerAt(t)
	_, dst := exportDir(t)
	blob := revParse(t, r.root, id, commit+":README.md")
	for _, tc := range []struct {
		name   string
		repoID uuid.UUID
		commit string
		want   error
	}{
		{"unknown commit", id, strings.Repeat("1", 40), ErrRefNotFound},
		{"not a commit", id, blob, ErrRefNotFound},
		{"not an object ID", id, "main", ErrInvalidRef},
		{"no mirror", uuid.New(), commit, ErrMirrorMissing},
	} {
		if _, err := r.Export(context.Background(), tc.repoID, tc.commit, dst, exportOptions(keepAll)); !errors.Is(err, tc.want) {
			t.Errorf("%s: Export = %v, want %v", tc.name, err, tc.want)
		}
	}
}

func readAll(out io.Reader) error {
	_, err := io.Copy(io.Discard, out)
	return err
}

func TestReadRunner_StreamRefusesWhatRunRefuses(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "started")
	r := NewReader(ReaderOptions{Root: t.TempDir(), GitPath: fakeGit(t, "touch "+marker)})
	for _, args := range [][]string{
		nil,
		{"update-ref", "refs/heads/main", "HEAD"},
		{"diff", "--output=/tmp/x", "HEAD"},
		{"diff", "--end-of-options", "--no-index", "/etc/passwd", "/dev/null"},
		{"rev-list", "--output=/tmp/x", "HEAD"},
	} {
		called := false
		err := r.runner.stream(context.Background(), t.TempDir(), strings.NewReader(""), func(io.Reader) error {
			called = true
			return nil
		}, args...)
		if !errors.Is(err, ErrSubcommandNotAllowed) || called {
			t.Errorf("stream(%q) = %v (read called: %v), want ErrSubcommandNotAllowed", args, err, called)
		}
		if _, err := os.Stat(marker); err == nil {
			t.Errorf("a process was started for %q", args)
			os.Remove(marker)
		}
	}
}

// git reads its input while its output is read: a megabyte each way through
// pipes that hold 64 KB.
func TestReadRunner_StreamFeedsInputWhileReading(t *testing.T) {
	r := NewReader(ReaderOptions{Root: t.TempDir(), GitPath: fakeGit(t, "cat")})
	in := strings.Repeat("0123456789abcdef\n", 60_000)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var out strings.Builder
	err := r.runner.stream(ctx, t.TempDir(), strings.NewReader(in), func(stdout io.Reader) error {
		_, err := io.Copy(&out, stdout)
		return err
	}, "cat-file", "--batch")
	if err != nil || out.String() != in {
		t.Errorf("stream = %v with %d bytes, want %d", err, out.Len(), len(in))
	}
}

func TestReadRunner_StreamReportsGitFailure(t *testing.T) {
	// More warnings than are kept, then what killed git.
	git := fakeGit(t, "echo partial; yes 'warning: noise' | head -n 2000 >&2; echo 'fatal: boom' >&2; exit 3")
	r := NewReader(ReaderOptions{Root: t.TempDir(), GitPath: git})
	err := r.runner.stream(context.Background(), t.TempDir(), strings.NewReader(""), readAll, "cat-file", "--batch")
	if err == nil || !strings.Contains(err.Error(), "git cat-file: exit status 3: ") || !strings.HasSuffix(err.Error(), "fatal: boom") {
		t.Fatalf("stream = %v, want the exit status and the end of stderr", err)
	}
	if len(err.Error()) > maxStderr+100 {
		t.Errorf("the error is %d bytes, want stderr bounded", len(err.Error()))
	}
}

func TestReadRunner_StreamEndsGitWhenReadReturns(t *testing.T) {
	broken := errors.New("broken")
	for _, want := range []error{broken, nil} {
		pidFile := filepath.Join(t.TempDir(), "pid")
		// Endless output: only the kill can stop it.
		r := NewReader(ReaderOptions{Root: t.TempDir(), GitPath: fakeGit(t, "sleep 30 &\necho $! > "+pidFile+"\nexec yes")})
		// So that a git left running fails the test instead of hanging it.
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		begin := time.Now()
		err := r.runner.stream(ctx, t.TempDir(), strings.NewReader(""), func(out io.Reader) error {
			if _, err := io.ReadFull(out, make([]byte, 100)); err != nil {
				return err
			}
			return want
		}, "cat-file", "--batch")
		if err != want {
			t.Errorf("stream = %v, want read's %v", err, want)
		}
		if took := time.Since(begin); took > 3*time.Second {
			t.Errorf("took %v: the process group was not killed", took)
		}
		waitGone(t, pidFile)
	}
}

// Waiting for a slot ends with the caller's context, not the reader's timeout.
func TestReadRunner_StreamWaitsForASlotAsLongAsItsContext(t *testing.T) {
	r := NewReader(ReaderOptions{Root: t.TempDir(), MaxConcurrent: 1, Timeout: 100 * time.Millisecond})
	r.runner.slots <- struct{}{}
	begin := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	err := r.runner.stream(ctx, t.TempDir(), strings.NewReader(""), readAll, "cat-file", "--batch")
	if !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, ErrBusy) {
		t.Errorf("stream = %v, want the caller's DeadlineExceeded", err)
	}
	if took := time.Since(begin); took < 300*time.Millisecond {
		t.Errorf("took %v: the reader's timeout ended the wait", took)
	}
}
