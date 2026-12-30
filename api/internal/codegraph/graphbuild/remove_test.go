//go:build unix

package graphbuild

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
)

// makeDeep makes a directory in a directory, levels times, as no path could name them.
func makeDeep(t *testing.T, dir string, levels int) {
	t.Helper()
	fd, err := unix.Open(dir, unix.O_RDONLY|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	for range levels {
		if err := unix.Mkdirat(fd, "d", 0o755); err != nil {
			t.Fatal(err)
		}
		next, err := unix.Openat(fd, "d", unix.O_RDONLY|unix.O_CLOEXEC, 0)
		if err != nil {
			t.Fatal(err)
		}
		unix.Close(fd)
		fd = next
	}
	unix.Close(fd)
}

// withFewFiles lets the test open no more than 64 files at once for as long as f runs.
func withFewFiles(t *testing.T, f func()) {
	t.Helper()
	var had syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_NOFILE, &had); err != nil {
		t.Fatal(err)
	}
	few := had
	few.Cur = 64
	if err := syscall.Setrlimit(syscall.RLIMIT_NOFILE, &few); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := syscall.Setrlimit(syscall.RLIMIT_NOFILE, &had); err != nil {
			t.Fatal(err)
		}
	}()
	f()
}

func write(t *testing.T, file string) {
	t.Helper()
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// tree makes what an extractor may leave: more files than one batch of names, deep trees under a
// wide directory, directories nobody may open, a pipe, and links that lead out.
func tree(t *testing.T) (dir, outside string) {
	t.Helper()
	dir, outside = filepath.Join(t.TempDir(), "tree"), t.TempDir()
	write(t, filepath.Join(outside, "kept"))
	for _, d := range []string{"shut/in/side", "wide/1", "wide/2/deep", ".left-over/7/8"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 3000 {
		write(t, filepath.Join(dir, strings.Repeat("n", 200)+strconv.Itoa(i)))
	}
	write(t, filepath.Join(dir, "shut/in/file"))
	for _, link := range []string{"link", "wide/link", "wide/1/link"} {
		if err := os.Symlink(outside, filepath.Join(dir, link)); err != nil {
			t.Fatal(err)
		}
	}
	makeDeep(t, filepath.Join(dir, "wide/2/deep"), 20_000)
	makeDeep(t, filepath.Join(dir, "wide/1"), 300)
	if err := unix.Mkfifo(filepath.Join(dir, "wide/pipe"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{"shut/in", "shut"} {
		if err := os.Chmod(filepath.Join(dir, d), 0); err != nil {
			t.Fatal(err)
		}
	}
	return dir, outside
}

func mustBeGone(t *testing.T, dir, outside string) {
	t.Helper()
	if _, err := os.Lstat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("it is still there: %v", err)
	}
	if _, err := os.Stat(filepath.Join(outside, "kept")); err != nil {
		t.Errorf("a file outside of it is gone: %v", err)
	}
}

func TestRemove_WhateverIsThere(t *testing.T) {
	dir, outside := tree(t)
	withFewFiles(t, func() {
		if err := remove(context.Background(), filepath.Dir(dir), filepath.Base(dir)); err != nil {
			t.Errorf("remove() error = %v", err)
		}
	})
	mustBeGone(t, dir, outside)
	if err := remove(context.Background(), filepath.Dir(dir), filepath.Base(dir)); err != nil {
		t.Errorf("remove() of nothing: %v", err)
	}
}

// countdown is a context that is cancelled once it has been looked at so many times.
type countdown struct {
	context.Context
	left int
}

func (c *countdown) Err() error {
	if c.left--; c.left < 0 {
		return context.Canceled
	}
	return nil
}

// A second call goes on where the first was stopped.
func TestRemove_StopsWithItsContext(t *testing.T) {
	dir, outside := tree(t)
	for _, looks := range []int{0, 1000, 9000} { // before anything, among the files, in the deep tree
		ctx := &countdown{Context: context.Background(), left: looks}
		if err := remove(ctx, filepath.Dir(dir), filepath.Base(dir)); !errors.Is(err, context.Canceled) {
			t.Fatalf("stopped after %d looks at the context: %v, want context.Canceled", looks, err)
		}
		if _, err := os.Stat(dir); err != nil {
			t.Fatalf("stopped after %d looks: %v, want the tree", looks, err)
		}
	}
	withFewFiles(t, func() {
		if err := remove(context.Background(), filepath.Dir(dir), filepath.Base(dir)); err != nil {
			t.Errorf("the last call: %v", err)
		}
	})
	mustBeGone(t, dir, outside)
}

// A name in the shared temporary directory may be another user's link to a directory of ours.
func TestRemove_FollowsNoLink(t *testing.T) {
	dir, target := t.TempDir(), t.TempDir()
	write(t, filepath.Join(target, "kept"))
	if err := os.Symlink(target, filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	if err := remove(context.Background(), dir, "link"); err != nil {
		t.Errorf("remove() error = %v", err)
	}
	mustBeGone(t, filepath.Join(dir, "link"), target)
}

func TestRemove_ErrorHoldsNoName(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root removes it")
	}
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "SECRET"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	err := remove(context.Background(), dir, "SECRET")
	if text := fmt.Sprint(err); !errors.Is(err, os.ErrPermission) || strings.Contains(text, "SECRET") || len(text) > 200 {
		t.Errorf("remove() error = %v, want a permission error without the name", err)
	}
}
