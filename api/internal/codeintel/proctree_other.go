//go:build !linux

package codeintel

import "syscall"

// Only Linux has /proc: elsewhere the supervisor cannot see an instance's
// process tree, so it measures and stops the process group alone. The
// supervisor runs in a Linux container; this keeps the package building on a
// developer's machine.

type procRef struct{ pid int }

func snapshotTree(int) []procRef { return nil }

func refOf(pid int) (procRef, bool) { return procRef{pid: pid}, false }

func (procRef) exists() bool { return false }

func snapshotRooted(procRef) []procRef { return nil }

func findByMarker(string) []procRef { return nil }

func sumRSS(int, []procRef) int64 { return 0 }

func descendants(int) []int { return nil }

func (procRef) alive() bool { return false }

func (procRef) signal(syscall.Signal) {}

func treeRSS(int) int64 { return 0 }
