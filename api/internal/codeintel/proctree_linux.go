//go:build linux

package codeintel

import (
	"bytes"
	"os"
	"strconv"
	"syscall"
)

// procRef names one process so that a pid reused after it died is not taken
// for it: the pid and the start time from /proc/<pid>/stat.
type procRef struct {
	pid   int
	start uint64
}

// procStat is what the supervisor reads of /proc/<pid>/stat.
type procStat struct {
	ppid  int
	state byte
	start uint64
}

// readStat reads /proc/<pid>/stat. It reports ok=false when the process does
// not exist or the file is malformed.
func readStat(pid int) (procStat, bool) {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return procStat{}, false
	}
	return parseStat(b)
}

// parseStat parses a /proc/<pid>/stat line. The command name is in
// parentheses and may hold spaces and parentheses itself, so the fields after
// it start at the last ')'.
func parseStat(b []byte) (procStat, bool) {
	end := bytes.LastIndexByte(b, ')')
	if end < 0 {
		return procStat{}, false
	}
	// fields[0] is the state (field 3 of the file); ppid is field 4 and the
	// start time field 22.
	fields := bytes.Fields(b[end+1:])
	if len(fields) < 20 || len(fields[0]) != 1 {
		return procStat{}, false
	}
	ppid, err := strconv.Atoi(string(fields[1]))
	if err != nil {
		return procStat{}, false
	}
	start, err := strconv.ParseUint(string(fields[19]), 10, 64)
	if err != nil {
		return procStat{}, false
	}
	return procStat{ppid: ppid, state: fields[0][0], start: start}, true
}

// snapshotTree returns the processes below pid, found by walking the parent
// ids of /proc/*/stat: language servers may start in a session of their own,
// which the process group does not cover. It is a snapshot: a process forked
// while the walk runs may be missed.
func snapshotTree(pid int) []procRef {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	children := map[int][]procRef{}
	for _, e := range entries {
		p, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		if st, ok := readStat(p); ok {
			children[st.ppid] = append(children[st.ppid], procRef{pid: p, start: st.start})
		}
	}
	var out []procRef
	queue := []int{pid}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, c := range children[cur] {
			out = append(out, c)
			queue = append(queue, c.pid)
		}
	}
	return out
}

// descendants returns the pids of the processes below pid.
func descendants(pid int) []int {
	refs := snapshotTree(pid)
	pids := make([]int, len(refs))
	for i, r := range refs {
		pids[i] = r.pid
	}
	return pids
}

// alive reports whether the process r names still runs: a zombie, which
// nothing has reaped yet, does not.
func (r procRef) alive() bool {
	st, ok := readStat(r.pid)
	return ok && st.start == r.start && st.state != 'Z' && st.state != 'X'
}

// signal sends sig to the process r names, if it still is that process.
func (r procRef) signal(sig syscall.Signal) {
	if r.alive() {
		_ = syscall.Kill(r.pid, sig)
	}
}

// rss returns the resident set size of one process in bytes: field 2 of
// /proc/<pid>/statm, in pages. It is 0 for a process that is gone.
func rss(pid int) int64 {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/statm")
	if err != nil {
		return 0
	}
	fields := bytes.Fields(b)
	if len(fields) < 2 {
		return 0
	}
	pages, err := strconv.ParseInt(string(fields[1]), 10, 64)
	if err != nil || pages < 0 {
		return 0
	}
	return pages * int64(os.Getpagesize())
}

// treeRSS returns the resident set size in bytes of pid and every process
// below it.
func treeRSS(pid int) int64 {
	total := rss(pid)
	for _, d := range descendants(pid) {
		total += rss(d)
	}
	return total
}
