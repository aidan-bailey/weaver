package graphbuild

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"

	"github.com/aidan-bailey/weaver/internal/codegraph"
)

// openMade opens a file that an extractor may have made, or put in place of another: it can be a
// link that leads out of root, a pipe that nobody fills or a file without an end. What it opens is
// a regular file, without waiting for one, and no more than most bytes of it are read, whatever
// is still written to it. Its errors don't hold the name.
func openMade(root *os.Root, name string, most int64) (*madeFile, error) {
	file, err := root.OpenFile(name, os.O_RDONLY|withoutWaiting, 0)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("%w: %w", ErrExtract, fs.ErrNotExist)
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrExtract, causeOf(err))
	}
	info, err := file.Stat()
	switch {
	case err != nil:
		err = fmt.Errorf("%w: %v", ErrExtract, causeOf(err))
	case !info.Mode().IsRegular():
		err = fmt.Errorf("%w: not a regular file but %v", ErrExtract, info.Mode())
	case info.Size() > most:
		err = fmt.Errorf("%w: a file of %d bytes", codegraph.ErrTooLarge, info.Size())
	}
	if err != nil {
		file.Close()
		return nil, err
	}
	return &madeFile{Reader: io.LimitReader(file, most), file: file, info: info}, nil
}

// madeFile is an open file that ends where openMade says. It doesn't offer the file's other ways
// to be read, which know no end, and says of the file what openMade checked: one that has grown
// since would have its reader take memory for its new size.
type madeFile struct {
	io.Reader
	file *os.File
	info fs.FileInfo
}

func (m *madeFile) Stat() (fs.FileInfo, error) { return m.info, nil }

func (m *madeFile) Close() error { return m.file.Close() }

// codeFS gives the exported files, which without a root the extractor may have replaced.
type codeFS struct{ root *os.Root }

func (c codeFS) Open(name string) (fs.File, error) {
	file, err := openMade(c.root, name, maxFile)
	if err != nil {
		return nil, err // and not a madeFile that is nil
	}
	return file, nil
}

// causeOf is what an error of the file system comes down to. The rest of it is names, which may be
// the extractor's and of any length.
func causeOf(err error) error {
	for cause := errors.Unwrap(err); cause != nil; cause = errors.Unwrap(err) {
		err = cause
	}
	return err
}
