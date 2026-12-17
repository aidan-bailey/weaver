package gitmirror

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog"

	"github.com/aidan-bailey/weaver/internal/model"
)

// diffFixture is a mirror of an upstream with two commits on main.
type diffFixture struct {
	r        *Reader
	id       uuid.UUID
	from, to string
	gitDir   string
}

// newDiffMirror mirrors an upstream whose first commit holds before and whose
// second is made after change edits the work tree (all of it staged).
func newDiffMirror(t *testing.T, before map[string]string, change func(dir string)) diffFixture {
	t.Helper()
	up := t.TempDir()
	gitT(t, up, "init", "--quiet")
	writeFiles(t, up, before)
	gitT(t, up, "add", "-A")
	gitT(t, up, "commit", "--quiet", "--allow-empty", "-m", "before")
	change(up)
	gitT(t, up, "add", "-A")
	gitT(t, up, "commit", "--quiet", "--allow-empty", "-m", "after")
	root := t.TempDir()
	id := uuid.New()
	gitDir := filepath.Join(root, id.String()+".git")
	gitT(t, root, "clone", "--quiet", "--bare", up, gitDir)
	return diffFixture{
		r: NewReader(ReaderOptions{Root: root}), id: id, gitDir: gitDir,
		from: gitT(t, up, "rev-parse", "HEAD~1"), to: gitT(t, up, "rev-parse", "HEAD"),
	}
}

func writeFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, body := range files {
		full := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func (f diffFixture) diff(t *testing.T) model.CodeDiff {
	t.Helper()
	d, err := f.r.Diff(context.Background(), f.id, f.from, f.to)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// patchText is git's patch for the fixture, as the reader's patch call reads
// it, for placing an output cap.
func (f diffFixture) patchText(t *testing.T) string {
	t.Helper()
	return gitT(t, f.gitDir, "diff", "--no-color", "--no-ext-diff", "--no-textconv", "-M", "--unified=3",
		"--src-prefix=a/", "--dst-prefix=b/", f.from, f.to)
}

func repeatLines(n int, text string) string {
	return strings.Repeat(text+"\n", n)
}

func paths(files []model.CodeDiffFile) []string {
	out := []string{}
	for _, f := range files {
		out = append(out, f.Status+" "+f.Path)
	}
	return out
}

func fileAt(t *testing.T, files []model.CodeDiffFile, path string) model.CodeDiffFile {
	t.Helper()
	for _, f := range files {
		if f.Path == path {
			return f
		}
	}
	t.Fatalf("no file %q in %v", path, paths(files))
	return model.CodeDiffFile{}
}

func TestReader_Diff_Statuses(t *testing.T) {
	f := newDiffMirror(t, map[string]string{
		"mod.txt":   "a\nb\n",
		"del.txt":   "gone\n",
		"old.txt":   repeatLines(10, "the same line"),
		"bin.dat":   "ab\x00cd",
		"exec.sh":   "echo hi\n",
		"noeol.txt": "a\nb\n",
	}, func(dir string) {
		writeFiles(t, dir, map[string]string{"mod.txt": "a\nc\n", "bin.dat": "ab\x00ce", "add.txt": "new\n", "empty.txt": "", "noeol.txt": "a\nb"})
		must(t, os.Remove(filepath.Join(dir, "del.txt")))
		must(t, os.Rename(filepath.Join(dir, "old.txt"), filepath.Join(dir, "new.txt")))
		must(t, os.Chmod(filepath.Join(dir, "exec.sh"), 0o755))
	})
	d := f.diff(t)
	if d.Truncated || len(d.Files) != 8 {
		t.Fatalf("files = %v (truncated %v), want 8 and not truncated", paths(d.Files), d.Truncated)
	}
	for _, want := range []struct {
		path, old, status string
		binary            bool
		added, removed    int
		hunks             bool
	}{
		{"mod.txt", "", "M", false, 1, 1, true},
		{"del.txt", "", "D", false, 0, 1, true},
		{"new.txt", "old.txt", "R", false, 0, 0, false},
		{"bin.dat", "", "M", true, 0, 0, false},
		{"add.txt", "", "A", false, 1, 0, true},
		{"empty.txt", "", "A", false, 0, 0, false},
		{"exec.sh", "", "M", false, 0, 0, false},
		{"noeol.txt", "", "M", false, 1, 1, true},
	} {
		got := fileAt(t, d.Files, want.path)
		if got.OldPath != want.old || got.Status != want.status || got.Binary != want.binary ||
			got.Added != want.added || got.Removed != want.removed || (len(got.Hunks) > 0) != want.hunks || got.Omitted != "" {
			t.Errorf("%s = %+v, want %+v", want.path, got, want)
		}
	}
	noeol := fileAt(t, d.Files, "noeol.txt").Hunks[0].Lines
	if want := []string{" a", "-b", "+b", `\ No newline at end of file`}; !reflect.DeepEqual(noeol, want) {
		t.Errorf("noeol.txt lines = %q, want %q", noeol, want)
	}
}

func TestReader_Diff_SameCommitIsEmpty(t *testing.T) {
	f := newDiffMirror(t, map[string]string{"a.txt": "a\n"}, func(string) {})
	d := f.diff(t)
	if d.Files == nil || len(d.Files) != 0 || d.Truncated {
		t.Errorf("Diff = %+v, want no files, not nil, not truncated", d)
	}
}

// An added line reading "+++ x" is a line of its hunk, not a file header: the
// hunk's ranges say how many lines it holds.
func TestReader_Diff_HunkShape(t *testing.T) {
	f := newDiffMirror(t, map[string]string{"f.txt": "1\n2\n3\n"}, func(dir string) {
		writeFiles(t, dir, map[string]string{"f.txt": "1\n2\n++ x\n3\n"})
	})
	d := f.diff(t)
	want := []model.CodeDiffHunk{{Header: "@@ -1,3 +1,4 @@", Lines: []string{" 1", " 2", "+++ x", " 3"}}}
	if len(d.Files) != 1 || !reflect.DeepEqual(d.Files[0].Hunks, want) || d.Files[0].Added != 1 || d.Files[0].Removed != 0 {
		t.Errorf("files = %+v, want one with hunks %+v and +1 -0", d.Files, want)
	}
}

// git C-quotes a path with a tab, a quote or non-ASCII in the patch; each
// comes back verbatim.
func TestReader_Diff_OddPaths(t *testing.T) {
	odd := []string{"sp ace.txt", "tab\tname", `quo"te`, "é.txt"}
	before := map[string]string{"a b.txt": repeatLines(10, "renamed")}
	for _, p := range odd {
		before[p] = "one\n"
	}
	f := newDiffMirror(t, before, func(dir string) {
		after := map[string]string{"new é.txt": "added\n"}
		for _, p := range odd {
			after[p] = "two\n"
		}
		writeFiles(t, dir, after)
		must(t, os.Rename(filepath.Join(dir, "a b.txt"), filepath.Join(dir, "c d.txt")))
	})
	d := f.diff(t)
	for _, p := range odd {
		if got := fileAt(t, d.Files, p); got.Status != "M" || got.Added != 1 || got.Removed != 1 {
			t.Errorf("%q = %+v, want M +1 -1", p, got)
		}
	}
	if got := fileAt(t, d.Files, "new é.txt"); got.Status != "A" {
		t.Errorf("new é.txt = %+v, want A", got)
	}
	if got := fileAt(t, d.Files, "c d.txt"); got.Status != "R" || got.OldPath != "a b.txt" {
		t.Errorf("c d.txt = %+v, want R from a b.txt", got)
	}
}

// A file that becomes a symlink is a delete and an add of the same path, as
// loom shows it.
func TestReader_Diff_Typechange(t *testing.T) {
	f := newDiffMirror(t, map[string]string{"t": "x\n"}, func(dir string) {
		must(t, os.Remove(filepath.Join(dir, "t")))
		must(t, os.Symlink("target", filepath.Join(dir, "t")))
	})
	d := f.diff(t)
	if got := paths(d.Files); !reflect.DeepEqual(got, []string{"D t", "A t"}) {
		t.Errorf("files = %v, want [D t, A t]", got)
	}
}

func TestReader_Diff_LineLimits(t *testing.T) {
	f := newDiffMirror(t, map[string]string{}, func(dir string) {
		// "+" and eight a's take bytes 0 to 8, and é bytes 9 and 10, so a cut
		// at 10 bytes falls inside é.
		writeFiles(t, dir, map[string]string{
			"bad.txt":   strings.Repeat("\x80", 30) + "\n", // invalid UTF-8: no byte starts a rune
			"big.txt":   repeatLines(5, "line"),
			"long.txt":  "aaaaaaaaé and more after it\n",
			"small.txt": "one\n",
		})
	})
	f.r.maxDiffLineBytes = 10
	f.r.maxDiffFileLines = 3
	d := f.diff(t)
	if got := fileAt(t, d.Files, "big.txt"); got.Omitted != model.CodeDiffOmittedLines || got.Hunks != nil || got.Added != 5 {
		t.Errorf("big.txt = %+v, want omitted lines, no hunks, +5", got)
	}
	long := fileAt(t, d.Files, "long.txt")
	if len(long.Hunks) != 1 || !reflect.DeepEqual(long.Hunks[0].Lines, []string{"+aaaaaaaa"}) || !reflect.DeepEqual(long.Hunks[0].Cut, []int{0}) {
		t.Errorf("long.txt hunks = %+v, want one line cut to %q with Cut [0]", long.Hunks, "+aaaaaaaa")
	}
	if got := fileAt(t, d.Files, "small.txt"); got.Omitted != "" || len(got.Hunks) != 1 {
		t.Errorf("small.txt = %+v, want its hunk kept", got)
	}
	// A line with no rune boundary to back up to is cut where asked, and keeps
	// the + its kind is read from.
	bad := fileAt(t, d.Files, "bad.txt")
	if want := "+" + strings.Repeat("\x80", 9); len(bad.Hunks) != 1 || !reflect.DeepEqual(bad.Hunks[0].Lines, []string{want}) || !reflect.DeepEqual(bad.Hunks[0].Cut, []int{0}) {
		t.Errorf("bad.txt hunks = %+v, want one line cut to %q with Cut [0]", bad.Hunks, want)
	}
}

// Once the kept lines reach the budget, every later file keeps only its
// counts, small ones included.
func TestReader_Diff_Budget(t *testing.T) {
	f := newDiffMirror(t, map[string]string{}, func(dir string) {
		writeFiles(t, dir, map[string]string{"a.txt": repeatLines(3, "aaa"), "b.txt": repeatLines(20, "bbb"), "c.txt": "c\n"})
	})
	full := f.diff(t)
	a := full.Files[0]
	size := len(a.Hunks[0].Header)
	for _, l := range a.Hunks[0].Lines {
		size += len(l)
	}
	f.r.maxDiffBytes = size + 1
	d := f.diff(t)
	if got := paths(d.Files); !reflect.DeepEqual(got, []string{"A a.txt", "A b.txt", "A c.txt"}) {
		t.Fatalf("files = %v", got)
	}
	if d.Files[0].Omitted != "" || len(d.Files[0].Hunks) != 1 {
		t.Errorf("a.txt = %+v, want its hunk kept", d.Files[0])
	}
	for i, added := range map[int]int{1: 20, 2: 1} {
		if got := d.Files[i]; got.Omitted != model.CodeDiffOmittedBudget || got.Hunks != nil || got.Added != added {
			t.Errorf("%s = %+v, want omitted budget, no hunks, +%d", got.Path, got, added)
		}
	}
}

// Parsing a patch allocates about what it keeps, never a copy of every line:
// a file past the line limit, and every file after the budget is spent, cost
// their counts alone. The patch is up to maxDiffOut (8 MiB) of short lines,
// and up to 8 requests parse at once.
func TestReader_Diff_ParseMemoryIsBounded(t *testing.T) {
	file := func(name string, n int, line string) string {
		return fmt.Sprintf("diff --git a/%[1]s b/%[1]s\nindex 1111111..2222222 100644\n--- a/%[1]s\n+++ b/%[1]s\n@@ -0,0 +1,%[2]d @@\n", name, n) +
			repeatLines(n, line)
	}
	var spent strings.Builder
	spent.WriteString(file("big", 5000, "+"+strings.Repeat("x", 250)))
	for i := range 800 {
		spent.WriteString(file(fmt.Sprintf("f%d", i), 4000, "+"))
	}
	for _, tc := range []struct {
		name    string
		patch   string
		files   int
		omitted string
		added   int // the last file's
	}{
		{"a file past the line limit", file("huge", 1_000_000, "+"), 1, model.CodeDiffOmittedLines, 1_000_000},
		{"files after the budget is spent", spent.String(), 801, model.CodeDiffOmittedBudget, 4000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := NewReader(ReaderOptions{Root: t.TempDir()})
			patch := []byte(tc.patch)
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			files := r.splitPatch(patch, false)
			runtime.ReadMemStats(&after)
			if got := after.TotalAlloc - before.TotalAlloc; got > 4<<20 {
				t.Errorf("parsing a %d-byte patch allocated %d bytes, want at most %d", len(tc.patch), got, 4<<20)
			}
			if len(files) != tc.files {
				t.Fatalf("got %d files, want %d", len(files), tc.files)
			}
			last := files[len(files)-1]
			if last.Omitted != tc.omitted || last.Hunks != nil || last.Added != tc.added {
				t.Errorf("last file = {Omitted:%q Hunks:%d Added:%d}, want omitted %q, no hunks, +%d",
					last.Omitted, len(last.Hunks), last.Added, tc.omitted, tc.added)
			}
		})
	}
}

// A patch cut inside its first file still lists every file, from the index,
// with exact counts, statuses and paths.
func TestReader_Diff_OutputCapFallsBackToTheIndex(t *testing.T) {
	f := newDiffMirror(t, map[string]string{"c.txt": "gone\n", "r1.txt": repeatLines(10, "moved")}, func(dir string) {
		writeFiles(t, dir, map[string]string{"a.txt": repeatLines(100, "a"), "b.bin": "x\x00y", "b.txt": "b\nb\n"})
		must(t, os.Remove(filepath.Join(dir, "c.txt")))
		must(t, os.Rename(filepath.Join(dir, "r1.txt"), filepath.Join(dir, "r2.txt")))
	})
	f.r.maxDiffOut = 200
	d := f.diff(t)
	want := []model.CodeDiffFile{
		{Path: "a.txt", Status: "A", Added: 100, Omitted: "budget"},
		{Path: "b.bin", Status: "A", Binary: true, Omitted: "budget"},
		{Path: "b.txt", Status: "A", Added: 2, Omitted: "budget"},
		{Path: "c.txt", Status: "D", Removed: 1, Omitted: "budget"},
		{Path: "r2.txt", OldPath: "r1.txt", Status: "R", Omitted: "budget"},
	}
	if !reflect.DeepEqual(d.Files, want) || d.Truncated {
		t.Errorf("files = %+v\nwant %+v, not truncated", d.Files, want)
	}
}

// A file the patch read whole before its cut keeps its hunks.
func TestReader_Diff_OutputCapKeepsTheWholeFilesBeforeIt(t *testing.T) {
	f := newDiffMirror(t, map[string]string{}, func(dir string) {
		writeFiles(t, dir, map[string]string{"0.txt": "zero\n", "big.txt": repeatLines(100, "big"), "z.txt": "z\n"})
	})
	text := f.patchText(t)
	f.r.maxDiffOut = strings.Index(text, "diff --git a/big.txt") + 60
	d := f.diff(t)
	if got := paths(d.Files); !reflect.DeepEqual(got, []string{"A 0.txt", "A big.txt", "A z.txt"}) {
		t.Fatalf("files = %v", got)
	}
	if got := d.Files[0]; got.Omitted != "" || len(got.Hunks) != 1 || got.Added != 1 {
		t.Errorf("0.txt = %+v, want its hunk kept", got)
	}
	for _, got := range d.Files[1:] {
		if got.Omitted != model.CodeDiffOmittedBudget || got.Hunks != nil {
			t.Errorf("%s = %+v, want omitted budget", got.Path, got)
		}
	}
	if d.Files[1].Added != 100 {
		t.Errorf("big.txt added = %d, want 100", d.Files[1].Added)
	}
}

// A cut between a typechange's two patch sections leaves no stray delete: the
// index's one entry for the path comes back as one modified file.
func TestReader_Diff_OutputCapAtATypechange(t *testing.T) {
	f := newDiffMirror(t, map[string]string{"a.txt": "a\n", "t": "x\n", "z.txt": "z\n"}, func(dir string) {
		writeFiles(t, dir, map[string]string{"a.txt": "a2\n", "z.txt": "z2\n"})
		must(t, os.Remove(filepath.Join(dir, "t")))
		must(t, os.Symlink("target", filepath.Join(dir, "t")))
	})
	text := f.patchText(t)
	first := strings.Index(text, "diff --git a/t b/t")
	second := first + 1 + strings.Index(text[first+1:], "diff --git a/t b/t")
	f.r.maxDiffOut = second + 25
	d := f.diff(t)
	if got := paths(d.Files); !reflect.DeepEqual(got, []string{"M a.txt", "M t", "M z.txt"}) {
		t.Fatalf("files = %v, want [M a.txt, M t, M z.txt]", got)
	}
	if got := d.Files[0]; got.Omitted != "" || len(got.Hunks) != 1 {
		t.Errorf("a.txt = %+v, want its hunk kept", got)
	}
	if got := d.Files[1]; got.Omitted != model.CodeDiffOmittedBudget || got.Added != 1 || got.Removed != 1 {
		t.Errorf("t = %+v, want omitted budget, +1 -1", got)
	}
}

func TestReader_Diff_FileCap(t *testing.T) {
	f := newDiffMirror(t, map[string]string{}, func(dir string) {
		writeFiles(t, dir, map[string]string{"a.txt": "a\n", "b.txt": "b\n", "c.txt": "c\n"})
	})
	f.r.maxDiffFiles = 2
	for name, out := range map[string]int{"from the patch": 8 << 20, "from the index": 1} {
		f.r.maxDiffOut = out
		d := f.diff(t)
		if got := paths(d.Files); !reflect.DeepEqual(got, []string{"A a.txt", "A b.txt"}) || !d.Truncated {
			t.Errorf("%s: files = %v (truncated %v), want a.txt and b.txt, truncated", name, got, d.Truncated)
		}
	}
}

// An index cut inside its counts ends the list before the first file whose
// counts it lost.
func TestReader_Diff_IndexCut(t *testing.T) {
	f := newDiffMirror(t, map[string]string{}, func(dir string) {
		writeFiles(t, dir, map[string]string{"a.txt": "a\n", "b.txt": "b\n", "c.txt": "c\n"})
	})
	raw := gitT(t, f.gitDir, "diff", "--raw", "-z", f.from, f.to)
	f.r.maxDiffOut = 1
	// The raw records, which the numstat records follow directly, a.txt's
	// numstat record and part of b.txt's.
	f.r.maxDiffIndexOut = len(raw) + len("1\t0\ta.txt\x00") + 3
	d := f.diff(t)
	if got := paths(d.Files); !reflect.DeepEqual(got, []string{"A a.txt"}) || !d.Truncated {
		t.Errorf("files = %v (truncated %v), want only a.txt, truncated", got, d.Truncated)
	}
	if d.Files[0].Added != 1 {
		t.Errorf("a.txt = %+v, want +1", d.Files[0])
	}
}

func TestReader_Diff_PinsItsArguments(t *testing.T) {
	root, id, _ := newCompareMirror(t)
	record := filepath.Join(t.TempDir(), "args")
	from, to := strings.Repeat("ab", 20), strings.Repeat("cd", 20)
	git := fakeGit(t, `printf '%s\n' "$@" >> `+record+`
printf '\n--\n' >> `+record+`
case "$*" in
*--raw*) ;;
*) echo "diff --git a/x b/x" ;;
esac`)
	calls := func() [][]string {
		data, err := os.ReadFile(record)
		if err != nil {
			t.Fatal(err)
		}
		var out [][]string
		for _, call := range strings.Split(string(data), "\n--\n") {
			if lines := strings.Split(strings.TrimSpace(call), "\n"); lines[0] != "" {
				out = append(out, lines)
			}
		}
		return out
	}
	patch := []string{"diff", "--no-color", "--no-ext-diff", "--no-textconv", "-M", "--unified=3",
		"--src-prefix=a/", "--dst-prefix=b/", "--end-of-options", from, to}
	index := []string{"diff", "--no-color", "--no-ext-diff", "--no-textconv", "-M", "--unified=3",
		"--raw", "--numstat", "-z", "--end-of-options", from, to}

	r := NewReader(ReaderOptions{Root: root, GitPath: git})
	if _, err := r.Diff(context.Background(), id, from, to); err != nil {
		t.Fatal(err)
	}
	if got := calls(); !reflect.DeepEqual(got, [][]string{patch}) {
		t.Errorf("uncut patch: calls = %q, want only the patch call %q", got, patch)
	}

	must(t, os.Remove(record))
	r.maxDiffOut = 5
	if _, err := r.Diff(context.Background(), id, from, to); err != nil {
		t.Fatal(err)
	}
	if got := calls(); !reflect.DeepEqual(got, [][]string{patch, index}) {
		t.Errorf("cut patch: calls = %q, want %q then %q", got, patch, index)
	}
}

// When the file list that finishes a cut patch cannot be read in time, the
// diff keeps the files the patch read whole and says it is truncated, instead
// of failing the whole compare. The test is at the reader, not the compare
// route: the behaviour lives here, the route's handler tests use a fake
// service that never reaches it, and a route test would need a mirror and a
// fake git for no more coverage than this. The Timeout is long enough for the
// patch call on a loaded host; only the file list call outlasts it.
func TestReader_Diff_IndexCallTimingOutKeepsThePatchFiles(t *testing.T) {
	root, id, _ := newCompareMirror(t)
	from, to := strings.Repeat("ab", 20), strings.Repeat("cd", 20)
	first := "diff --git a/x b/x\n--- a/x\n+++ b/x\n@@ -1 +1 @@\n-a\n+b\n"
	second := "diff --git a/y b/y\n--- a/y\n+++ b/y\n@@ -1 +1 @@\n-c\n+d\n"
	patch := filepath.Join(t.TempDir(), "patch")
	must(t, os.WriteFile(patch, []byte(first+second), 0o644))
	git := fakeGit(t, `case "$*" in
*--raw*) sleep 30 ;;
*) cat `+patch+` ;;
esac`)
	r := NewReader(ReaderOptions{Root: root, GitPath: git, Timeout: 2 * time.Second})
	r.maxDiffOut = len(first) + 12 // the patch ends inside the second file's header

	var logs bytes.Buffer
	ctx := zerolog.New(&logs).WithContext(context.Background())
	diff, err := r.Diff(ctx, id, from, to)
	if err != nil {
		t.Fatalf("Diff = %v, want the patch's files and no error", err)
	}
	if !diff.Truncated || len(diff.Files) != 1 || diff.Files[0].Path != "x" || diff.Files[0].Added != 1 || diff.Files[0].Removed != 1 {
		t.Fatalf("diff = %+v, want the file x read whole and Truncated", diff)
	}
	if line := logs.String(); !strings.Contains(line, `"level":"warn"`) || !strings.Contains(line, "mirror fetch timed out") {
		t.Errorf("log = %q, want a warning that names the timeout", line)
	}
}

func TestReader_Diff_Errors(t *testing.T) {
	f := newDiffMirror(t, map[string]string{"a.txt": "a\n"}, func(dir string) {
		writeFiles(t, dir, map[string]string{"a.txt": "b\n"})
	})
	ctx := context.Background()
	if _, err := f.r.Diff(ctx, f.id, f.from[:12], f.to); !errors.Is(err, ErrInvalidRef) {
		t.Errorf("short hash: error = %v, want ErrInvalidRef", err)
	}
	if _, err := f.r.Diff(ctx, f.id, f.from, strings.Repeat("ab", 20)); !errors.Is(err, ErrRefNotFound) {
		t.Errorf("unknown commit: error = %v, want ErrRefNotFound", err)
	}
	if _, err := f.r.Diff(ctx, uuid.New(), f.from, f.to); !errors.Is(err, ErrMirrorMissing) {
		t.Errorf("no mirror: error = %v, want ErrMirrorMissing", err)
	}
}

// The index's records must name the files its raw records do; anything else
// is an error, not a silently wrong list.
func TestParseDiffIndex_Malformed(t *testing.T) {
	for name, out := range map[string]string{
		"a numstat path that differs": ":000000 100644 0000000 1234567 A\x00a.txt\x001\t0\tb.txt\x00",
		"a bad raw record":            ":000000 A\x00a.txt\x00",
		"a bad count":                 ":000000 100644 0000000 1234567 A\x00a.txt\x00x\t0\ta.txt\x00",
	} {
		if _, err := parseDiffIndex([]byte(out), false); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	entries, err := parseDiffIndex(nil, false)
	if err != nil || len(entries) != 0 {
		t.Errorf("empty index = %+v, %v; want none", entries, err)
	}
	// A cut leaves the records it reached; those whose counts it lost are
	// marked so.
	entries, err = parseDiffIndex([]byte(":000000 100644 0000000 1234567 A\x00a.txt\x00:000000 100644 0000000 1234567 A\x00b.txt\x001\t0\ta.txt\x001\t"), true)
	if err != nil || len(entries) != 2 || !entries[0].counted || entries[1].counted {
		t.Errorf("cut index = %+v, %v; want a.txt counted and b.txt not", entries, err)
	}
}

// hunkCounts reads what the pattern ^@@ -\d+(,\d+)? \+\d+(,\d+)? @@ reads, a
// count git leaves out being 1.
func TestHunkCounts(t *testing.T) {
	for _, tc := range []struct {
		header     string
		oldN, newN int
		ok         bool
	}{
		{"@@ -1,3 +1,4 @@", 3, 4, true},
		{"@@ -1 +1 @@", 1, 1, true},
		{"@@ -0,0 +1,5 @@ func main() {", 0, 5, true},
		{"@@ -12,0 +13 @@", 0, 1, true},
		{"@@ -1,3 +1,4", 0, 0, false},
		{"@@ -1,3 +1,4 @", 0, 0, false},
		{"@@ -a +1 @@", 0, 0, false},
		{"@@ -1, +1 @@", 0, 0, false},
		{"@@ -1,3 -1,4 @@", 0, 0, false},
		{"@@ +1,3 +1,4 @@", 0, 0, false},
		{"@@@ -1,3 -1,3 +1,4 @@@", 0, 0, false},
		{"@@ -1,99999999999999999999 +1 @@", 0, 0, false},
	} {
		oldN, newN, ok := hunkCounts([]byte(tc.header))
		if oldN != tc.oldN || newN != tc.newN || ok != tc.ok {
			t.Errorf("hunkCounts(%q) = %d, %d, %v, want %d, %d, %v", tc.header, oldN, newN, ok, tc.oldN, tc.newN, tc.ok)
		}
	}
}
