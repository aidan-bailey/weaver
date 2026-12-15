//go:build unix

package gitmirror

import "golang.org/x/sys/unix"

// accessWritable asks the kernel whether this process may write dir.
func accessWritable(dir string) bool { return unix.Access(dir, unix.W_OK) == nil }
