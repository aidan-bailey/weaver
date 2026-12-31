//go:build unix

package graphbuild

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/aidan-bailey/weaver/internal/codegraph"
	"github.com/aidan-bailey/weaver/internal/vcs/gitmirror"
	"github.com/google/uuid"
)

const (
	sampleDir   = "../testdata/sample"
	sampleGraph = "../testdata/sample.graph.json"
)

// mirror is a fake Exporter over files held in memory.
type mirror struct {
	files map[string]string
	err   error
	opts  gitmirror.ExportOptions // what Export was last given
	first func()                  // called as Export starts, if set
}

func (m *mirror) Export(ctx context.Context, _ uuid.UUID, _ string, dst *os.Root, opts gitmirror.ExportOptions) (gitmirror.Exported, error) {
	m.opts = opts
	if m.first != nil {
		m.first()
	}
	if err := errors.Join(m.err, ctx.Err()); err != nil {
		return gitmirror.Exported{}, err
	}
	// As the real one: 0755 and 0644, whatever the umask is.
	defer syscall.Umask(syscall.Umask(0))
	var out gitmirror.Exported
	for _, file := range slices.Sorted(maps.Keys(m.files)) {
		data := m.files[file]
		switch {
		case !opts.Keep(file):
			continue
		case int64(len(data)) > opts.MaxFile:
			out.Skipped = append(out.Skipped, file)
			continue
		}
		if err := dst.MkdirAll(path.Dir(file), 0o755); err != nil {
			return gitmirror.Exported{}, err
		}
		if err := dst.WriteFile(file, []byte(data), 0o644); err != nil {
			return gitmirror.Exported{}, err
		}
		out.Paths = append(out.Paths, file)
		out.Bytes += int64(len(data))
	}
	return out, nil
}

// sample is a mirror of the recorded sample, with a file that no graph is made from.
func sample(t *testing.T) *mirror {
	t.Helper()
	files := map[string]string{"README.md": "# Shop\n"}
	err := fs.WalkDir(os.DirFS(sampleDir), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(filepath.Join(sampleDir, p))
		files[p] = string(data)
		return err
	})
	if err != nil {
		t.Fatalf("reading the sample: %v", err)
	}
	return &mirror{files: files}
}

func absolute(t *testing.T, file string) string {
	t.Helper()
	abs, err := filepath.Abs(file)
	if err != nil {
		t.Fatal(err)
	}
	return abs
}

// writeSample is the script line that answers with the recorded sample. In every script $2 is the
// code and $5 the output directory.
func writeSample(t *testing.T) string {
	return `mkdir -p "$5/graphify-out" && cp '` + absolute(t, sampleGraph) + `' "$5/graphify-out/graph.json"` + "\n"
}

// script writes a stand-in for graphify and returns its path.
func script(t *testing.T, body string) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "graphify")
	if err := os.WriteFile(file, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
	return file
}

// newBuilder is a Builder without a root. The test fails when it leaves anything in its work directory.
func newBuilder(t *testing.T, m Exporter, bin string) *Builder {
	t.Helper()
	work := t.TempDir()
	t.Cleanup(func() { mustBeEmpty(t, work) })
	return New(m, Options{Bin: bin, TempDir: work})
}

func mustBeEmpty(t *testing.T, dir string) {
	t.Helper()
	left, err := os.ReadDir(dir)
	if err != nil {
		t.Errorf("reading %s: %v", dir, err)
	}
	for _, entry := range left {
		t.Errorf("%s was left in %s", entry.Name(), dir)
	}
}

func build(t *testing.T, b *Builder) *Result {
	t.Helper()
	got, err := b.Build(context.Background(), uuid.New(), "commit")
	if err != nil {
		t.Fatalf("Build() error = %v", err)
	}
	return got
}

func TestBuild_Sample(t *testing.T) {
	m := sample(t)
	// What graphify is given: the code and the project files, named in its ignore file, and no more.
	given := `[ -f "$2/web/tsconfig.json" ] && [ -f "$2/go.mod" ] && [ ! -e "$2/README.md" ] || exit 7
cmp "$2/.graphifyignore" '` + absolute(t, "../graphifyignore") + `' || exit 8
[ "$1 $3 $4 $6 $7 $#" = "extract --code-only --out --max-workers 2 7" ] || exit 9
[ "$(basename "$2")" = repo ] || exit 10
`
	got := build(t, newBuilder(t, m, script(t, given+writeSample(t))))
	if len(got.Graph.Nodes) != 43 || len(got.Graph.Groups) != 11 || got.Graph.FilesRead() != 9 || got.Files != 9 {
		t.Errorf("%d nodes in %d groups from %d of %d files, want 43 in 11 from 9 of 9",
			len(got.Graph.Nodes), len(got.Graph.Groups), got.Graph.FilesRead(), got.Files)
	}
	commented := slices.ContainsFunc(got.Graph.Nodes, func(n codegraph.Node) bool { return strings.HasPrefix(n.Comment, "Place prices an order") })
	if !commented {
		t.Error("no node has the comment of OrderService.Place()")
	}
	if m.opts.MaxFile != 1<<20 || m.opts.MaxFiles != 20_000 || m.opts.MaxBytes != 200<<20 {
		t.Errorf("the export's limits are %d bytes a file, %d files and %d bytes", m.opts.MaxFile, m.opts.MaxFiles, m.opts.MaxBytes)
	}
}

func TestBuild_NoCode(t *testing.T) {
	tooLarge := strings.Repeat("x", 1<<20+1)
	for name, tt := range map[string]struct {
		files map[string]string
		want  int
	}{
		"no code":                       {files: map[string]string{"README.md": "# Notes\n", "go.mod": "module m\n"}},
		"nothing at all":                {},
		"only a file that is too large": {files: map[string]string{"a.go": tooLarge}, want: 1},
	} {
		t.Run(name, func(t *testing.T) {
			ran := filepath.Join(t.TempDir(), "ran")
			got := build(t, newBuilder(t, &mirror{files: tt.files}, script(t, "touch '"+ran+"'\n"+writeSample(t))))
			if got.Files != tt.want || got.Graph == nil || len(got.Graph.Nodes) != 0 || len(got.Graph.Links) != 0 {
				t.Errorf("Build() = %+v with graph %+v, want an empty graph and %d files", got, got.Graph, tt.want)
			}
			if _, err := os.Stat(ran); err == nil {
				t.Error("the extractor was started")
			}
		})
	}
}

func TestBuild_SkippedFiles(t *testing.T) {
	m := sample(t)
	m.files["internal/service/generated.go"] = strings.Repeat("x", 1<<20+1)
	m.files["notes.txt"] = strings.Repeat("x", 1<<20+1) // not code, so not counted
	got := build(t, newBuilder(t, m, script(t, writeSample(t))))
	if got.Files != 10 || got.Graph.FilesRead() != 9 {
		t.Errorf("%d of %d files, want 9 of 10", got.Graph.FilesRead(), got.Files)
	}
}

func TestBuild_OddFileNames(t *testing.T) {
	const file = "web/src/pages/price list #1 (é).ts"
	m := &mirror{files: map[string]string{file: "// Prices of the week.\nexport function prices() {}\n"}}
	got := build(t, newBuilder(t, m, script(t, `[ -f "$2/`+file+`" ] || exit 7
mkdir "$5/graphify-out"
cat >"$5/graphify-out/graph.json" <<'END'
{"graph": {"graphify_version": "`+codegraph.ExtractorVersion+`"}, "links": [], "nodes": [
  {"id": "p", "label": "prices()", "source_file": "`+file+`", "source_location": "L2", "community": 0}
]}
END
`)))
	if len(got.Graph.Nodes) != 1 {
		t.Fatalf("%d nodes, want 1", len(got.Graph.Nodes))
	}
	if n := got.Graph.Nodes[0]; n.Where() != file+":2" || n.Comment != "Prices of the week." {
		t.Errorf("the node is at %q with comment %q", n.Where(), n.Comment)
	}
}

func TestBuild_Failures(t *testing.T) {
	graph := absolute(t, sampleGraph)
	const out = `mkdir "$5/graphify-out" && cd "$5/graphify-out" && `
	missing := filepath.Join(t.TempDir(), "graphify")
	notAProgram := filepath.Join(t.TempDir(), "graphify")
	if err := os.WriteFile(notAProgram, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	noLoader := script(t, "")
	if err := os.WriteFile(noLoader, []byte("#!/no/such/loader\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name   string
		script string
		bin    string // instead of a script
		err    error  // of the export
		want   error
		says   string // what the error's text holds
	}{
		{name: "it fails", script: "echo out; echo no parser >&2; exit 3\n", want: ErrExtract, says: "exit status 3: out\nno parser"},
		{
			name:   "it fails after 50 MB of output",
			script: "head -c 50000000 /dev/zero | tr '\\0' x\necho the end\nexit 3\n", want: ErrExtract, says: "xxxthe end",
		},
		{name: "it prints no text", script: "head -c 9000 /dev/zero | tr '\\0' '\\377'\nprintf 'a\\377b'\nexit 3\n", want: ErrExtract, says: "a?b"},
		{name: "it kills itself", script: "kill -9 $$\n", want: ErrExtract, says: "signal: killed"},
		{
			name:   "another version",
			script: out + "sed s/0.9.138/0.9.139/ '" + graph + "' >graph.json\n", want: codegraph.ErrExtractorVersion, says: "0.9.139",
		},
		{name: "no output", script: "exit 0\n", want: ErrExtract},
		{name: "a link to a file outside", script: out + "ln -s '" + graph + "' graph.json\n", want: ErrExtract},
		{
			name:   "a link to a directory outside",
			script: `mkdir "$5/../elsewhere" && cp '` + graph + `' "$5/../elsewhere/graph.json" && ln -s ../elsewhere "$5/graphify-out"` + "\n", want: ErrExtract,
		},
		{
			name:   "a link in place of the output directory",
			script: `mkdir -p "$5/../elsewhere/graphify-out" && cp '` + graph + `' "$5/../elsewhere/graphify-out/graph.json" && rmdir "$5" && ln -s elsewhere "$5"` + "\n", want: ErrExtract,
		},
		{name: "a named pipe", script: out + "mkfifo graph.json\n", want: ErrExtract, says: "not a regular file"},
		{name: "a directory", script: out + "mkdir graph.json\n", want: ErrExtract, says: "not a regular file"},
		{name: "256 MB and a byte", script: out + "dd if=/dev/null of=graph.json bs=1 seek=268435457\n", want: codegraph.ErrTooLarge},
		{name: "no such program on the path", bin: "weaver-has-no-such-program", want: ErrExtractorMissing},
		{name: "no such program", bin: missing, want: ErrExtractorMissing},
		{name: "a file that is no program", bin: notAProgram, want: ErrExtractorMissing},
		{name: "a program without its loader", bin: noLoader, want: ErrExtractorMissing},
		{name: "a commit that is too large", err: gitmirror.ErrExportTooLarge, want: gitmirror.ErrExportTooLarge},
		{name: "a mirror that is busy", err: gitmirror.ErrBusy, want: gitmirror.ErrBusy},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := sample(t)
			m.err = tt.err
			if tt.bin == "" {
				tt.bin = script(t, tt.script)
			}
			start := time.Now()
			got, err := newBuilder(t, m, tt.bin).Build(context.Background(), uuid.New(), "commit")
			if got != nil || !errors.Is(err, tt.want) {
				t.Fatalf("Build() = %v, %v; want %v", got, err, tt.want)
			}
			if tt.want != ErrExtract && errors.Is(err, ErrExtract) {
				t.Errorf("the error is ErrExtract too: %v", err)
			}
			text := err.Error()
			if !strings.Contains(text, tt.says) || len(text) >= 5<<10 || !utf8.ValidString(text) {
				t.Errorf("the error has %d bytes, valid %v, and ends with %q; want it to hold %q",
					len(text), utf8.ValidString(text), text[max(0, len(text)-60):], tt.says)
			}
			// Nothing waits for a named pipe's other end. The flood takes a moment.
			if took := time.Since(start); took > 5*time.Second {
				t.Errorf("it took %v", took)
			}
		})
	}
}

func TestBuild_EndedContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	got, err := newBuilder(t, sample(t), script(t, writeSample(t))).Build(ctx, uuid.New(), "commit")
	if got != nil || !errors.Is(err, context.Canceled) {
		t.Errorf("Build() = %v, %v; want context.Canceled", got, err)
	}
}

// All extractors run as one user in one root, so a second build waits for the first.
func TestBuild_OneAtATime(t *testing.T) {
	started := filepath.Join(t.TempDir(), "started")
	b := newBuilder(t, sample(t), script(t, "touch '"+started+"'\nsleep 60\n"))
	first, stop := context.WithCancel(context.Background())
	defer stop()
	done := make(chan error, 1)
	go func() {
		_, err := b.Build(first, uuid.New(), "commit")
		done <- err
	}()
	waitFor(t, "the first build", func() bool { _, err := os.Stat(started); return err == nil })
	if err := os.Remove(started); err != nil {
		t.Fatal(err)
	}

	second, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	if _, err := b.Build(second, uuid.New(), "commit"); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("a second Build() gave %v, want context.DeadlineExceeded", err)
	}
	if _, err := os.Stat(started); err == nil {
		t.Error("the second build started its extractor beside the first")
	}
	// Nor does a sweep, whatever the age of what it finds, touch the work of a build that runs.
	if err := b.Sweep(context.Background(), 0); err != nil {
		t.Errorf("Sweep() error = %v", err)
	}
	if work, err := os.ReadDir(b.opts.TempDir); err != nil || len(work) != 1 {
		t.Errorf("a sweep left %v, %v; want the running build's directory", work, err)
	}
	stop()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Errorf("the first Build() gave %v, want context.Canceled", err)
	}
}

// Wherever in a build its context ends, the answer is the context's error alone.
func TestBuild_ContextEndsAnywhere(t *testing.T) {
	bin := script(t, writeSample(t))
	for looks := range 1000 {
		ctx := &countdown{Context: context.Background(), left: looks}
		got, err := newBuilder(t, sample(t), bin).Build(ctx, uuid.New(), "commit")
		if err == nil {
			if looks < 10 || got.Graph == nil {
				t.Errorf("Build() = %+v after %d looks at the context", got, looks)
			}
			return
		}
		if got != nil || !errors.Is(err, context.Canceled) || errors.Is(err, ErrExtract) {
			t.Fatalf("ended after %d looks: Build() = %v, %v; want context.Canceled alone", looks, got, err)
		}
	}
	t.Error("it never ended well")
}

func TestBuild_CleanUpFails(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root removes it")
	}
	b := New(sample(t), Options{Bin: script(t, writeSample(t)+`chmod 0555 "$2/../.."`+"\n"), TempDir: t.TempDir()})
	t.Cleanup(func() { _ = os.Chmod(b.opts.TempDir, 0o755) })
	got, err := b.Build(context.Background(), uuid.New(), "commit")
	if got != nil || !errors.Is(err, ErrExtract) || strings.Contains(err.Error(), "\n") {
		t.Errorf("Build() = %v, %q; want ErrExtract on one line", got, err)
	}
	if err := b.Sweep(context.Background(), 0); !errors.Is(err, os.ErrPermission) {
		t.Errorf("Sweep() error = %v, want os.ErrPermission", err)
	}
	if err := os.Chmod(b.opts.TempDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := b.Sweep(context.Background(), 0); err != nil {
		t.Errorf("Sweep() error = %v", err)
	}
	mustBeEmpty(t, b.opts.TempDir)
}

func TestContextReader_StopsWithItsContext(t *testing.T) {
	ctx := newEndable()
	reader := &contextReader{ctx: ctx, r: strings.NewReader("graph")}
	if n, err := reader.Read(make([]byte, 2)); n != 2 || err != nil {
		t.Errorf("Read() = %d, %v; want 2 bytes", n, err)
	}
	ctx.end()
	if n, err := reader.Read(make([]byte, 2)); n != 0 || !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Read() after the end = %d, %v; want context.DeadlineExceeded", n, err)
	}
}

// endable is a context whose deadline passes when the test says so.
type endable struct {
	context.Context
	done chan struct{}
}

func newEndable() *endable { return &endable{Context: context.Background(), done: make(chan struct{})} }

func (e *endable) end() { close(e.done) }

func (e *endable) Done() <-chan struct{} { return e.done }

func (e *endable) Err() error {
	select {
	case <-e.done:
		return context.DeadlineExceeded
	default:
		return nil
	}
}

func waitFor(t *testing.T, what string, ready func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !ready(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("waited 10 s for %s", what)
		}
	}
}

func TestSweep(t *testing.T) {
	root := t.TempDir()
	for name, tt := range map[string]struct {
		opts Options
		dir  string
	}{
		"without a root": {opts: Options{TempDir: filepath.Join(root, "tmp")}, dir: filepath.Join(root, "tmp")},
		"with a root":    {opts: Options{Root: root, TempDir: "/no/such/directory"}, dir: filepath.Join(root, "work")},
	} {
		t.Run(name, func(t *testing.T) {
			b := New(nil, tt.opts)
			if err := b.Sweep(context.Background(), time.Hour); err != nil {
				t.Errorf("Sweep() without a directory: %v", err)
			}
			for _, made := range []string{workPrefix + "old/repo/a", workPrefix + "new/repo", "another-old"} {
				if err := os.MkdirAll(filepath.Join(tt.dir, made), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			before := time.Now().Add(-2 * time.Hour)
			for _, old := range []string{workPrefix + "old", "another-old"} {
				if err := os.Chtimes(filepath.Join(tt.dir, old), before, before); err != nil {
					t.Fatal(err)
				}
			}
			if err := b.Sweep(context.Background(), time.Hour); err != nil {
				t.Errorf("Sweep() error = %v", err)
			}
			var left []string
			entries, _ := os.ReadDir(tt.dir)
			for _, entry := range entries {
				left = append(left, entry.Name())
			}
			if want := []string{"another-old", workPrefix + "new"}; !slices.Equal(left, want) {
				t.Errorf("Sweep() left %v, want %v", left, want)
			}
		})
	}
}

func TestRemovalError(t *testing.T) {
	for _, refused := range []error{syscall.EPERM, syscall.EACCES} {
		for _, built := range []error{nil, fmt.Errorf("%w: exit status 3", ErrExtract), fmt.Errorf("running graphify: %w", context.DeadlineExceeded)} {
			for _, rooted := range []bool{true, false} {
				err := removalError(refused, built, rooted)
				want := ErrExtract
				switch {
				case rooted:
					want = ErrExtractorBlocked
				case built != nil:
					want = errors.Unwrap(built)
				}
				for _, kind := range []error{ErrExtractorBlocked, ErrExtract, context.DeadlineExceeded} {
					if got := errors.Is(err, kind); got != (kind == want) {
						t.Errorf("%v after %v, rooted %v: is %q = %v, want only %q", refused, built, rooted, kind, got, want)
					}
				}
				if !strings.Contains(err.Error(), refused.Error()) || (built != nil && !strings.Contains(err.Error(), built.Error())) {
					t.Errorf("%q does not hold both reasons, %q and %q", err, refused, built)
				}
			}
		}
	}
	// What is no matter of rights stays the build's own error.
	if err := removalError(syscall.EIO, nil, true); !errors.Is(err, ErrExtract) || errors.Is(err, ErrExtractorBlocked) {
		t.Errorf("a disk that fails: %v, want ErrExtract alone", err)
	}
}

// graphify ends well although it skipped files, or a whole pass that links them.
func TestBuild_Warnings(t *testing.T) {
	const notes = `i=0; while [ $i -lt 200 ]; do echo "  note: node order_$i was extracted twice"; i=$((i+1)); done` + "\n"
	for name, tt := range map[string]struct{ script, want string }{
		"a skipped file, long before the end": {
			"echo '  warning: skipped web/a.js (recursion limit exceeded)' >&2\n" + notes, "warning: skipped web/a.js (recursion limit exceeded)"},
		"a pass that failed": {
			"echo 'Go type-reference resolution failed, skipping: boom' >&2\n" + notes, "Go type-reference resolution failed, skipping: boom"},
		"two, on both outputs":       {"echo Warning: one\n" + notes + "echo SKIPPING two >&2\n", "Warning: one\nSKIPPING two"},
		"what is no text":            {"printf 'warning: a\\377b\\n'\n", "warning: a?b"},
		"progress and notes alone":   {"printf ' 50%%\\r100%%\\n'\n" + notes, ""},
		"progress before it":         {"printf ' 50%%\\r100%%\\rwarning: one\\n'\n", "warning: one"},
		"one without an end of line": {"printf 'warning: one'\n", "warning: one"},
		"several MB without an end": {
			"printf 'warning: '; head -c 5000000 /dev/zero | tr '\\0' x\n", "warning: " + strings.Repeat("x", 4<<10-len("warning: "))},
	} {
		t.Run(name, func(t *testing.T) {
			got := build(t, newBuilder(t, sample(t), script(t, tt.script+writeSample(t))))
			if got.Warnings != tt.want {
				t.Errorf("Warnings = %d bytes, %.200q; want %.200q", len(got.Warnings), got.Warnings, tt.want)
			}
		})
	}
}

func TestWarnings_KeepsTheFirstAndHoldsLittle(t *testing.T) {
	var w warnings
	write := func(text string) {
		if n, err := io.WriteString(&w, text); n != len(text) || err != nil {
			t.Fatalf("Write() = %d, %v; want all %d bytes", n, err, len(text))
		}
	}
	for _, part := range []string{"note\nwar", "nin", "g: the first\nno", "te\n"} { // as a pipe may cut them
		write(part)
	}
	for range 200 {
		write("warning: another " + strings.Repeat("y", 50) + "\n")
	}
	for range 200 {
		write(strings.Repeat("x", 32<<10))
	}
	if held := cap(w.kept) + cap(w.line); held > 32<<10 {
		t.Errorf("it holds %d bytes", held)
	}
	write("warning: the last\n")
	text := w.String()
	if !strings.HasPrefix(text, "warning: the first\nwarning: another ") || len(text) > 4<<10 || len(text) < 3<<10 || strings.Contains(text, "the last") {
		t.Errorf("kept %d bytes: %.80q", len(text), text)
	}
}

func TestStartError(t *testing.T) {
	for _, tt := range []struct {
		err    error
		rooted bool
		want   error
	}{
		{err: syscall.ENOENT, want: ErrExtractorMissing},
		{err: syscall.ENOENT, rooted: true, want: ErrExtractorMissing},
		{err: syscall.EACCES, want: ErrExtractorMissing},
		{err: syscall.EACCES, rooted: true, want: ErrExtractorMissing},
		{err: syscall.EPERM, rooted: true, want: ErrExtractorBlocked},
		{err: syscall.EPERM, want: ErrExtract},
		{err: syscall.ENOEXEC, rooted: true, want: ErrExtract},
	} {
		err := startError(&fs.PathError{Op: "fork", Path: "graphify", Err: tt.err}, tt.rooted)
		for _, kind := range []error{ErrExtractorMissing, ErrExtractorBlocked, ErrExtract} {
			if got := errors.Is(err, kind); got != (kind == tt.want) {
				t.Errorf("%v, rooted %v: is %q = %v, want only %q", tt.err, tt.rooted, kind, got, tt.want)
			}
		}
	}
}
