//go:build linux

package main

import (
	"fmt"
	"syscall"
)

// prSetDumpable is PR_SET_DUMPABLE of prctl(2).
const prSetDumpable = 4

// denyEnvironRead makes the process non-dumpable. Every child of the
// supervisor runs as the same user, and a same-user process may read
// /proc/<pid>/environ of a dumpable one, which holds SERENA_TOKEN. For a
// non-dumpable process those files belong to root and the read is refused
// (and no core file is written). Its reads of /proc/<child>/{stat,statm,
// environ,exe} and of its own stat and status still work (findByMarker reads
// other processes' environ and skips its own, which is now refused to it too),
// and a child it starts is dumpable again after exec, as any process is. It does not stop root, or a process
// with CAP_SYS_PTRACE.
func denyEnvironRead() error {
	if _, _, errno := syscall.RawSyscall(syscall.SYS_PRCTL, prSetDumpable, 0, 0); errno != 0 {
		return fmt.Errorf("prctl(PR_SET_DUMPABLE, 0): %w", errno)
	}
	return nil
}
