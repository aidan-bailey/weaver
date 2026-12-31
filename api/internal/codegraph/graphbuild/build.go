// Package graphbuild builds the code graph of one commit: it writes the commit's code out of the
// repository's mirror, runs graphify on it, walled off from the worker, and reads what it wrote.
package graphbuild

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/aidan-bailey/weaver/internal/codegraph"
	"github.com/aidan-bailey/weaver/internal/vcs/gitmirror"
	"github.com/google/uuid"
)

// What a repository may hold: a larger file is left out, and more in all fails the build.
const (
	maxFile  = 1 << 20
	maxFiles = 20_000
	maxBytes = 200 << 20
)

const maxGraphJSON = 256 << 20

// extractorID is the user and the group that the extractor runs as in its own root. Nothing else may
// run as that user in the worker's container, since a build ends all that does (endStrays), and the
// limit on its processes counts those of every container. So it isn't nobody, whom others use too,
// but one of 65520 to 65533, which systemd leaves unused, and a container with 65,536 users has.
const extractorID = 65521

// workPrefix starts the name of each build's directory.
const workPrefix = "weaver-code-graph-"

// The directories of a build. The code's has the same name every time, since graphify puts it
// into the IDs of what files at the repository's root define.
const (
	codeDir = "repo"
	homeDir = "home"
	outDir  = "out"
)

var (
	ErrExtractorMissing = errors.New("graphify is not installed")
	ErrExtractorBlocked = errors.New("graphify may not be started in its own root directory")
	ErrExtract          = errors.New("graphify failed")
)

// Exporter writes a commit's files into a directory; *gitmirror.Reader is one.
type Exporter interface {
	Export(ctx context.Context, repoID uuid.UUID, commit string, dst *os.Root, opts gitmirror.ExportOptions) (gitmirror.Exported, error)
}

// Options say which program extracts a graph, and where.
type Options struct {
	Bin     string // the program: a name on PATH, or its path inside Root; "" is graphify
	Root    string // the extractor's own root directory; "" runs it in the worker's file system
	TempDir string // where work goes without a Root; "" is the system's
}

// Result is a built graph.
type Result struct {
	Graph *codegraph.Graph
	Files int // code files the rule keeps, those over 1 MB included
	// Warnings are the lines that graphify warned in, at most 4 KB of them. They are as untrusted
	// as the code: for a log's field and nothing else.
	Warnings string
}

// Builder builds graphs, one at a time.
type Builder struct {
	mirror Exporter
	opts   Options
	turn   chan struct{} // held by the build that runs, and by a sweep

	waitDelay time.Duration // how long an extractor's output may stay open after its end
}

// New returns a Builder over the repositories of mirror. A Root is one process's alone: a build
// removes whatever other builds left in it.
func New(mirror Exporter, opts Options) *Builder {
	if opts.Bin == "" {
		opts.Bin = "graphify"
	}
	if opts.TempDir == "" {
		opts.TempDir = os.TempDir()
	}
	if abs, err := filepath.Abs(opts.TempDir); err == nil {
		opts.TempDir = abs
	}
	return &Builder{mirror: mirror, opts: opts, turn: make(chan struct{}, 1), waitDelay: 3 * time.Second}
}

// Build builds the graph of a commit. ctx carries the time limit. A commit without code gives a
// graph without nodes.
//
// graphify parses code that nobody reviewed, so once it has started, it and what it wrote are
// hostile. Its walls are in command and walls_linux.go, what it leaves is removed by remove.go,
// and what it may have made is opened by openMade.
func (b *Builder) Build(ctx context.Context, repoID uuid.UUID, commit string) (result *Result, err error) {
	if !canExtract {
		return nil, ErrExtractorMissing
	}
	// In turn, because all extractors run as one user in one root.
	select {
	case b.turn <- struct{}{}:
		defer func() { <-b.turn }()
	case <-ctx.Done():
		return nil, fmt.Errorf("waiting for another build: %w", ctx.Err())
	}

	// First of all, and before any code is written, which something of an earlier build could read.
	if b.opts.Root != "" {
		if err := enterRoot(); err != nil {
			return nil, err
		}
	}
	w, err := b.newWork(ctx)
	if err != nil {
		return nil, err
	}
	defer func() {
		if left := w.remove(ctx); left != nil {
			result, err = nil, removalError(left, err, b.opts.Root != "")
		}
	}()

	exported, err := b.mirror.Export(ctx, repoID, commit, w.code, gitmirror.ExportOptions{
		Keep:     func(file string) bool { return codegraph.IsCode(file) || codegraph.IsProject(file) },
		MaxFile:  maxFile,
		MaxFiles: maxFiles,
		MaxBytes: maxBytes,
	})
	if err != nil {
		return nil, fmt.Errorf("exporting the code: %w", err)
	}
	files := codeOf(exported.Paths)
	result = &Result{Files: len(files) + len(codeOf(exported.Skipped))}
	if len(files) == 0 { // graphify exits with 1 on such a directory
		result.Graph = &codegraph.Graph{Nodes: []codegraph.Node{}}
		return result, nil
	}
	if err := w.writeIgnoreFile(); err != nil {
		return nil, err
	}

	answer, warned, err := b.extract(ctx, w)
	if err != nil {
		return nil, err
	}
	result.Warnings = warned
	defer answer.Close()
	reader := &contextReader{ctx: ctx, r: answer}
	result.Graph, err = codegraph.FromGraphify(reader, codeFS{w.code}, files)
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		return nil, fmt.Errorf("reading graphify's answer: %w", err)
	}
	return result, nil
}

// removalError is the error of a build that had ended with built, nil or not, and whose files could
// not be removed because of left. With a root they are another user's, so a worker without the right
// to remove them lacks what a root needs, and the next build would fail for that alone.
func removalError(left, built error, rooted bool) error {
	if rooted && errors.Is(left, fs.ErrPermission) {
		err := fmt.Errorf("%w: removing the build's files: %v", ErrExtractorBlocked, left)
		if built != nil {
			err = fmt.Errorf("%w; the build itself: %v", err, built)
		}
		return err
	}
	if built == nil {
		built = ErrExtract
	}
	return fmt.Errorf("%w: removing the build's files: %v", built, left)
}

// contextReader ends the reading of r with a context.
type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (c *contextReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

func codeOf(files []string) []string {
	var code []string
	for _, file := range files {
		if codegraph.IsCode(file) {
			code = append(code, file)
		}
	}
	return code
}

// Sweep removes the directories that builds left behind in a crash, once they are olderThan old.
// While a build runs it does nothing: with a root, the build has done it.
func (b *Builder) Sweep(ctx context.Context, olderThan time.Duration) error {
	select {
	case b.turn <- struct{}{}:
		defer func() { <-b.turn }()
	default:
		return nil
	}
	if err := removeOld(ctx, b.workDir(), workPrefix, olderThan); err != nil {
		return fmt.Errorf("sweeping code graph builds: %w", err)
	}
	return nil
}

// workDir holds the builds' directories.
func (b *Builder) workDir() string {
	if b.opts.Root != "" {
		return filepath.Join(b.opts.Root, "work")
	}
	return b.opts.TempDir
}

// emptyRoot removes what other builds may have left where the next extractor could read it: their
// directories, and what is in /dev/shm, the one other place where an extractor can write files.
// What would be neither a file nor a process, refuseCalls keeps it from making.
func (b *Builder) emptyRoot(ctx context.Context) error {
	if b.opts.Root == "" {
		return nil
	}
	return cmp.Or( // the first error, but both are emptied
		removeOld(ctx, b.workDir(), workPrefix, math.MinInt64), // the extractor can set any time on its files
		removeAllIn(ctx, filepath.Join(b.opts.Root, "dev", "shm")),
	)
}

// cleanUpTime is the time to remove a build's files in: a minute, since the build's own may be
// over, or two seconds from when it is cancelled, which is the worker shutting down. With a root
// the next build removes what is left.
func cleanUpTime(build context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(build), time.Minute)
	stop := context.AfterFunc(build, func() {
		if !errors.Is(build.Err(), context.Canceled) {
			return
		}
		select {
		case <-ctx.Done():
		case <-time.After(2 * time.Second):
			cancel()
		}
	})
	return ctx, func() {
		stop()
		cancel()
	}
}

// work is the directory of one build. It and the code's stay the worker's, so that an extractor
// that is another user can put nothing in place of what they hold.
type work struct {
	name      string // in the builder's workDir
	code, out *os.Root
	remove    func(build context.Context) error
}

// newWork makes the directory of a build.
func (b *Builder) newWork(ctx context.Context) (*work, error) {
	rooted := b.opts.Root != ""
	failed := func(err error) error {
		switch {
		case rooted && errors.Is(err, fs.ErrPermission):
			return fmt.Errorf("%w: %v", ErrExtractorBlocked, err)
		case rooted && errors.Is(err, fs.ErrNotExist):
			return fmt.Errorf("%w: %v", ErrExtractorMissing, err)
		}
		return fmt.Errorf("making a directory for the build: %w", err)
	}
	if err := b.emptyRoot(ctx); err != nil {
		return nil, failed(err)
	}
	dir, err := os.MkdirTemp(b.workDir(), workPrefix) // of mode 0700
	if err != nil {
		return nil, failed(err)
	}
	w := &work{name: filepath.Base(dir)}
	w.remove = func(build context.Context) error {
		for _, root := range []*os.Root{w.code, w.out} {
			if root != nil {
				root.Close()
			}
		}
		ctx, stop := cleanUpTime(build)
		defer stop()
		if err := remove(ctx, b.workDir(), w.name); err != nil {
			return err
		}
		return b.emptyRoot(ctx)
	}
	if err := w.fill(dir, rooted); err != nil {
		_ = w.remove(ctx) // no code is in it yet
		return nil, failed(err)
	}
	return w, nil
}

// fill makes the directories inside dir. With a root the extractor is another user, who enters
// all of them and owns home and out.
func (w *work) fill(dir string, rooted bool) error {
	for _, name := range []string{codeDir, homeDir, outDir} {
		sub := filepath.Join(dir, name)
		if err := os.Mkdir(sub, 0o755); err != nil {
			return err
		}
		if !rooted {
			continue
		}
		if err := os.Chmod(sub, 0o755); err != nil { // whatever the umask is
			return err
		}
		if name == codeDir {
			continue
		}
		if err := os.Chown(sub, extractorID, extractorID); err != nil {
			return err
		}
	}
	// Opened before the extractor runs: what it may put in their place later is never opened.
	var err error
	if w.code, err = os.OpenRoot(filepath.Join(dir, codeDir)); err != nil {
		return err
	}
	if w.out, err = os.OpenRoot(filepath.Join(dir, outDir)); err != nil {
		return err
	}
	if rooted {
		return os.Chmod(dir, 0o755)
	}
	return nil
}

// writeIgnoreFile tells graphify which of the files only resolve imports.
func (w *work) writeIgnoreFile() error {
	err := w.code.WriteFile(codegraph.IgnoreFile, []byte(codegraph.IgnoreText()), 0o644)
	if err == nil {
		err = w.code.Chmod(codegraph.IgnoreFile, 0o644) // whatever the umask is
	}
	if err != nil {
		return fmt.Errorf("writing graphify's ignore file: %w", err)
	}
	return nil
}

// maxPrinted is how much is kept of what an extractor prints, in a tail and in warnings.
const maxPrinted = 4 << 10

// printable is text in which anything may stand, as valid UTF-8 and no longer than it was.
func printable(text []byte) string { return strings.TrimSpace(strings.ToValidUTF8(string(text), "?")) }

// tail keeps the last maxPrinted bytes written to it.
type tail struct{ text []byte }

func (t *tail) Write(p []byte) (int, error) {
	t.text = append(t.text, p[max(0, len(p)-maxPrinted):]...)
	t.text = append(t.text[:0], t.text[max(0, len(t.text)-maxPrinted):]...)
	return len(p), nil
}

func (t *tail) String() string { return printable(t.text) }

// warnings keeps the lines written to it that hold "warning" or "skipping", the first maxPrinted
// bytes of them. graphify ends well after it skipped a file, or a whole pass that links files, and
// says so in a line that has often left the tail by its end. A failed pass goes through Python's
// logging, which prints the bare message: hence the second word.
type warnings struct{ kept, line []byte }

func (w *warnings) Write(p []byte) (int, error) {
	for rest := p; len(rest) > 0; {
		part, end := rest, bytes.IndexAny(rest, "\r\n")
		if end < 0 {
			rest = nil
		} else {
			part, rest = rest[:end], rest[end+1:]
		}
		w.line = append(w.line, part[:min(len(part), maxPrinted-len(w.line))]...) // a line may never end
		if end >= 0 {
			w.endLine()
		}
	}
	return len(p), nil
}

func (w *warnings) endLine() {
	line := bytes.ToLower(w.line)
	if bytes.Contains(line, []byte("warning")) || bytes.Contains(line, []byte("skipping")) {
		w.kept = append(append(w.kept, w.line...), '\n')
		w.kept = w.kept[:min(len(w.kept), maxPrinted)]
	}
	w.line = w.line[:0]
}

// String ends the line being written and gives what was kept.
func (w *warnings) String() string {
	w.endLine()
	return printable(w.kept)
}
