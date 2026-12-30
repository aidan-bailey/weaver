// Package graphbuild builds the code graph of one commit: it writes the commit's code out of the
// repository's mirror, runs graphify on it, walled off from the worker, and reads what it wrote.
package graphbuild

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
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

// extractorID is the user and the group that the extractor runs as in its own root: nobody's.
const extractorID = 65534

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
}

// Builder builds graphs, one at a time.
type Builder struct {
	mirror Exporter
	opts   Options
	turn   chan struct{} // held by the build that runs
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
	return &Builder{mirror: mirror, opts: opts, turn: make(chan struct{}, 1)}
}

// Build builds the graph of a commit. ctx carries the time limit. A commit without code gives a
// graph without nodes.
//
// graphify parses code that nobody reviewed, so once it has started, it and what it wrote are
// hostile: see command for its walls, endStrays for what is left of it and openGraph for its answer.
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

	// What an earlier build could not end would read this one's code, so no code is written before
	// it is gone.
	if b.opts.Root != "" {
		if err := endStrays(extractorID); err != nil {
			return nil, fmt.Errorf("%w: in an earlier build: %v", ErrExtract, err)
		}
	}
	w, err := b.newWork()
	if err != nil {
		return nil, err
	}
	defer func() {
		if left := w.remove(); left != nil {
			result, err = nil, errors.Join(err, fmt.Errorf("removing a build's files: %w", left))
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

	answer, err := b.extract(ctx, w)
	if err != nil {
		return nil, err
	}
	defer answer.Close()
	result.Graph, err = codegraph.FromGraphify(io.LimitReader(answer, maxGraphJSON), w.code.FS(), files)
	if err != nil {
		return nil, fmt.Errorf("reading graphify's answer: %w", err)
	}
	return result, nil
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
func (b *Builder) Sweep(olderThan time.Duration) error {
	if err := removeIn(b.workDir(), workPrefix, olderThan); err != nil {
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
// directories, and what is in /dev/shm, the one other place where an extractor can write.
func (b *Builder) emptyRoot() error {
	if b.opts.Root == "" {
		return nil
	}
	return errors.Join(
		removeIn(b.workDir(), workPrefix, 0),
		removeIn(filepath.Join(b.opts.Root, "dev", "shm"), "", 0),
	)
}

// removeIn removes what stands in dir under a name with the prefix, once it is olderThan old.
func removeIn(dir, prefix string, olderThan time.Duration) error {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	errs := []error{err}
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), prefix) {
			continue
		}
		// Without an age, all of it: the extractor can set any time on its files.
		if olderThan > 0 {
			info, err := entry.Info()
			if err != nil || time.Since(info.ModTime()) < olderThan {
				continue
			}
		}
		errs = append(errs, os.RemoveAll(filepath.Join(dir, entry.Name())))
	}
	return errors.Join(errs...)
}

// work is the directory of one build. It and the code's stay the worker's, so that an extractor
// that is another user can put nothing in place of what they hold.
type work struct {
	name      string // in the builder's workDir
	code, out *os.Root
	remove    func() error
}

// newWork makes the directory of a build.
func (b *Builder) newWork() (*work, error) {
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
	if err := b.emptyRoot(); err != nil {
		return nil, failed(err)
	}
	dir, err := os.MkdirTemp(b.workDir(), workPrefix) // of mode 0700
	if err != nil {
		return nil, failed(err)
	}
	w := &work{name: filepath.Base(dir)}
	w.remove = func() error {
		for _, root := range []*os.Root{w.code, w.out} {
			if root != nil {
				root.Close()
			}
		}
		return errors.Join(os.RemoveAll(dir), b.emptyRoot())
	}
	if err := w.fill(dir, rooted); err != nil {
		return nil, errors.Join(failed(err), w.remove())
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

// tail keeps the last 4 KB written to it.
type tail struct{ text []byte }

func (t *tail) Write(p []byte) (int, error) {
	const most = 4 << 10
	t.text = append(t.text, p[max(0, len(p)-most):]...)
	t.text = append(t.text[:0], t.text[max(0, len(t.text)-most):]...)
	return len(p), nil
}

// String is that text, in which anything may stand, as valid UTF-8 and no longer than it was.
func (t *tail) String() string { return strings.TrimSpace(strings.ToValidUTF8(string(t.text), "?")) }
