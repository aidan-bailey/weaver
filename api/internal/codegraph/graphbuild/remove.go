package graphbuild

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"strings"
	"time"
)

// What an extractor made is removed here and never with os.RemoveAll, which holds a directory
// open for each level of a tree and every name of a directory. A tree can be deep enough, and a
// directory large enough, for that to end the worker. This takes the same few megabytes whatever
// is there, stops with its context, and goes on from there when it is called again.

// remove removes what dir holds under a name. That nothing does is no error.
func remove(ctx context.Context, dir, name string) error {
	return within(dir, func(root *os.Root) error { return removeAll(ctx, root, name) })
}

// removeAllIn removes everything that dir holds.
func removeAllIn(ctx context.Context, dir string) error {
	return within(dir, func(root *os.Root) error { return empty(ctx, root) })
}

// removeOld removes what dir holds under names with the prefix, once it is olderThan old. What
// can't be removed doesn't keep the rest.
func removeOld(ctx context.Context, dir, prefix string, olderThan time.Duration) error {
	return within(dir, func(root *os.Root) error {
		var first error
		err := eachName(ctx, root, ".", func(name string) error {
			if !strings.HasPrefix(name, prefix) {
				return nil
			}
			if info, err := root.Lstat(name); err != nil || time.Since(info.ModTime()) < olderThan {
				return nil
			}
			if err := removeAll(ctx, root, name); first == nil {
				first = err
			}
			return nil
		})
		if first != nil {
			return first
		}
		return err
	})
}

// within calls f with dir, if there is one. Of an error it gives only the cause: the rest is
// names, which are the extractor's and may be of any length.
func within(dir string, f func(*os.Root) error) error {
	root, err := os.OpenRoot(dir)
	if err == nil {
		err = f(root)
		root.Close()
	} else if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	for cause := errors.Unwrap(err); cause != nil; cause = errors.Unwrap(err) {
		err = cause
	}
	return err
}

func removeAll(ctx context.Context, root *os.Root, name string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	holds, err := removeOne(root, name)
	if err != nil || !holds {
		return err
	}
	// In a temporary directory that others share, a link may have taken the directory's place.
	was, err := root.Lstat(name)
	if err != nil {
		return err
	}
	dir, err := root.OpenRoot(name)
	if err != nil {
		return err
	}
	defer dir.Close()
	if is, err := dir.Stat("."); err != nil || !os.SameFile(was, is) {
		return errors.Join(err, errors.New("a directory changed while it was removed"))
	}
	if err := empty(ctx, dir); err != nil {
		return err
	}
	return root.Remove(name)
}

// removeOne removes a file, a link or an empty directory. A directory that holds something it
// opens to this process's user instead, who may have been locked out of it, and says so.
func removeOne(root *os.Root, name string) (holds bool, err error) {
	err = root.Remove(name)
	if err == nil || errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if info, infoErr := root.Lstat(name); infoErr != nil || !info.IsDir() {
		return false, err
	}
	return true, root.Chmod(name, 0o700)
}

// empty removes everything in root, in rounds. A round removes one directory, current, and the
// directories in it. Those that are deeper it moves together into one of them, next, which is the
// next round's: so no path has more than three names, no directory is moved more than once a
// level, and none is made, which a full disk would refuse.
func empty(ctx context.Context, root *os.Root) error {
	for current := "."; ; {
		next := ""
		err := eachName(ctx, root, current, func(name string) error {
			name = path.Join(current, name)
			if holds, err := removeOne(root, name); err != nil || !holds {
				return err
			}
			err := eachName(ctx, root, name, func(under string) error {
				under = path.Join(name, under)
				if holds, err := removeOne(root, under); err != nil || !holds {
					return err
				}
				if next == "" {
					next = name
				}
				if next == name {
					return nil
				}
				return root.Rename(under, path.Join(next, rand.Text()))
			})
			if err != nil || next == name {
				return err
			}
			return root.Remove(name)
		})
		if err != nil {
			return err
		}
		if current != "." {
			if next != "" {
				out := rand.Text()
				if err := root.Rename(next, out); err != nil {
					return err
				}
				next = out
			}
			if err := root.Remove(current); err != nil {
				return err
			}
		}
		if next == "" {
			return nil
		}
		current = next
	}
}

// eachName calls f with every name in a directory, which it reads once and in batches.
func eachName(ctx context.Context, root *os.Root, name string, f func(string) error) error {
	dir, err := root.Open(name)
	if err != nil {
		return err
	}
	defer dir.Close()
	for {
		names, err := dir.Readdirnames(1024)
		for _, name := range names {
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := f(name); err != nil {
				return err
			}
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}
