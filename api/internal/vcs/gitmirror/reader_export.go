package gitmirror

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/google/uuid"
)

// The longest path Export writes, and the longest name in one, in bytes.
const (
	maxExportPath = 1024
	maxExportName = 255
)

// ExportOptions says which of a commit's files Export writes. The limits mean
// what they say: 0 is a limit of 0.
type ExportOptions struct {
	Keep     func(path string) bool // asked for each regular file, by its path in the repository
	MaxFile  int64                  // a larger file is skipped, not written
	MaxFiles int                    // more files to write than this, or directories to make for them, is ErrExportTooLarge
	MaxBytes int64                  // and so are more bytes in all
}

// Exported is what Export did.
type Exported struct {
	Paths   []string // written, in git's order
	Skipped []string // wanted by Keep, but over MaxFile or with a path that is not written
	Bytes   int64
}

// ErrExportTooLarge is a commit whose wanted files are over Export's limits.
var ErrExportTooLarge = errors.New("export too large")

// exportFile is one file of a commit to write: its path in the repository and
// its blob.
type exportFile struct {
	path, object string
	size         int64
}

// Export writes the files of commit that opts.Keep wants into dst, which must
// be empty. Symbolic links and submodules are left out. A tree can be crafted,
// so a path that writablePath refuses, or that an earlier one has taken, is
// skipped. The limits are checked on the listing, before anything is written.
//
// The listing is read under the reader's deadline, the contents and the
// writing of them under ctx alone. After an error in either, dst may hold part
// of the files.
func (r *Reader) Export(ctx context.Context, repoID uuid.UUID, commit string, dst *os.Root, opts ExportOptions) (Exported, error) {
	dir, _, err := r.readTarget(repoID, commit, "")
	if err != nil {
		return Exported{}, err
	}
	files, out, err := r.exportList(ctx, dir, commit, opts)
	if err != nil || len(files) == 0 {
		return out, err
	}
	var objects strings.Builder
	for _, f := range files {
		objects.WriteString(f.object + "\n")
	}
	read := func(stdout io.Reader) error { return writeBlobs(ctx, stdout, dst, files) }
	if err := r.runner.stream(ctx, dir, strings.NewReader(objects.String()), read, "cat-file", "--batch"); err != nil {
		return Exported{}, fmt.Errorf("exporting files: %w", err)
	}
	for _, f := range files {
		out.Paths = append(out.Paths, f.path)
		out.Bytes += f.size
	}
	return out, nil
}

// exportList lists commit and returns the files to write, with the paths
// skipped in the Exported.
func (r *Reader) exportList(ctx context.Context, dir, commit string, opts ExportOptions) ([]exportFile, Exported, error) {
	listing, cut, code, err := r.runner.run(ctx, dir, r.maxExportList, "ls-tree", "-r", "--long", "-z", commit)
	if err != nil {
		if gitNotFound(code, err) {
			return nil, Exported{}, fmt.Errorf("%w: commit %s", ErrRefNotFound, commit)
		}
		return nil, Exported{}, fmt.Errorf("listing files to export (exit %d): %w", code, err)
	}
	if cut {
		return nil, Exported{}, fmt.Errorf("%w: the listing is over %d bytes", ErrExportTooLarge, r.maxExportList)
	}
	var files []exportFile
	var out Exported
	var total int64
	taken := exportPaths{files: map[string]bool{}, dirs: map[string]bool{}}
	for rec := range bytes.SplitSeq(listing, []byte{0}) {
		if len(rec) == 0 {
			continue
		}
		tr, err := parseTreeRecord(string(rec))
		if err != nil {
			return nil, Exported{}, err
		}
		// A regular file: not a symbolic link or a submodule.
		if (tr.mode != "100644" && tr.mode != "100755") || !opts.Keep(tr.name) {
			continue
		}
		if tr.size > opts.MaxFile || !writablePath(tr.name) || !taken.take(tr.name) {
			out.Skipped = append(out.Skipped, tr.name)
			continue
		}
		if len(files) >= opts.MaxFiles {
			return nil, Exported{}, fmt.Errorf("%w: more than %d files", ErrExportTooLarge, opts.MaxFiles)
		}
		if len(taken.dirs) > opts.MaxFiles {
			return nil, Exported{}, fmt.Errorf("%w: more than %d directories", ErrExportTooLarge, opts.MaxFiles)
		}
		if tr.size > opts.MaxBytes-total {
			return nil, Exported{}, fmt.Errorf("%w: more than %d bytes", ErrExportTooLarge, opts.MaxBytes)
		}
		total += tr.size
		files = append(files, exportFile{path: tr.name, object: tr.object, size: tr.size})
	}
	return files, out, nil
}

// writablePath reports whether a file at p may be written: p stays inside the
// directory, an fs.FS can open it, a filesystem can hold it and none of it is
// git's own directory.
func writablePath(p string) bool {
	// "." is a valid fs.FS path, but names the directory itself.
	if len(p) > maxExportPath || p == "." || !filepath.IsLocal(p) || !fs.ValidPath(p) {
		return false
	}
	for name := range strings.SplitSeq(p, "/") {
		if len(name) > maxExportName || strings.EqualFold(name, ".git") {
			return false
		}
	}
	return true
}

// exportPaths is what an export has taken so far: the files to write, and the
// directories to make for them.
type exportPaths struct{ files, dirs map[string]bool }

// take claims the writable path p for a file, and its parents as directories.
// It reports false, and claims nothing, when an earlier path has p as a file
// or a directory, or has one of p's parents as a file.
func (t exportPaths) take(p string) bool {
	if t.files[p] || t.dirs[p] {
		return false
	}
	var parents []string
	for i := strings.LastIndexByte(p, '/'); i > 0; i = strings.LastIndexByte(p[:i], '/') {
		parent := p[:i]
		// The parents of a claimed directory are claimed directories too.
		if t.dirs[parent] {
			break
		}
		if t.files[parent] {
			return false
		}
		parents = append(parents, parent)
	}
	for _, parent := range parents {
		t.dirs[parent] = true
	}
	t.files[p] = true
	return true
}

// writeBlobs copies the answer of `cat-file --batch`, asked for each file's
// object in turn, into dst. It reads to the end of the answer. It looks at ctx
// itself: ending git leaves the answers already read from it.
func writeBlobs(ctx context.Context, stdout io.Reader, dst *os.Root, files []exportFile) error {
	answer := bufio.NewReader(stdout)
	made := map[string]bool{".": true}
	for _, f := range files {
		if err := makeDirs(ctx, dst, path.Dir(f.path), made); err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("writing %q: %w", f.path, err)
		}
		if err := writeBlob(answer, dst, f); err != nil {
			return fmt.Errorf("writing %q: %w", f.path, err)
		}
	}
	switch _, err := answer.ReadByte(); {
	case err == nil:
		return errors.New("git wrote more than was asked for")
	case err != io.EOF:
		return fmt.Errorf("reading the end of git's answer: %w", err)
	}
	return nil
}

// writeBlob reads one object from the answer, "<object> blob <size>\n" and
// then the content and a newline, and writes the content to f's path. Any
// other header, "<object> missing" among them, is an error.
func writeBlob(answer *bufio.Reader, dst *os.Root, f exportFile) error {
	// ReadSlice fails on a line longer than the buffer instead of growing it.
	header, err := answer.ReadSlice('\n')
	if err != nil {
		return fmt.Errorf("reading the object's header: %w", unexpectedEOF(err))
	}
	if want := fmt.Sprintf("%s blob %d\n", f.object, f.size); string(header) != want {
		return fmt.Errorf("git answered %q, want a blob of %d bytes", strings.TrimSuffix(string(header), "\n"), f.size)
	}
	file, err := dst.OpenFile(f.path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	defer file.Close()
	// The umask may have narrowed the mode, and another user may read this.
	if err := file.Chmod(0o644); err != nil {
		return err
	}
	if _, err := io.CopyN(file, answer, f.size); err != nil {
		return unexpectedEOF(err)
	}
	if end, err := answer.ReadByte(); err != nil {
		return unexpectedEOF(err)
	} else if end != '\n' {
		return fmt.Errorf("git wrote %q after the content, want a newline", end)
	}
	return file.Close()
}

// makeDirs creates dir and its parents in dst with mode 0755, whatever the
// umask. made remembers the ones already there.
func makeDirs(ctx context.Context, dst *os.Root, dir string, made map[string]bool) error {
	if made[dir] {
		return nil
	}
	if err := makeDirs(ctx, dst, path.Dir(dir), made); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("making %q: %w", dir, err)
	}
	switch err := dst.Mkdir(dir, 0o755); {
	case err == nil:
		if err := dst.Chmod(dir, 0o755); err != nil {
			return err
		}
	case !errors.Is(err, fs.ErrExist):
		return err
	}
	made[dir] = true
	return nil
}

// unexpectedEOF is err, with an end of input reported as one that came early.
func unexpectedEOF(err error) error {
	if err == io.EOF {
		return io.ErrUnexpectedEOF
	}
	return err
}
