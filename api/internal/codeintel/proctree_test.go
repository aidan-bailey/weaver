//go:build linux

package codeintel

import (
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"syscall"
	"testing"
)

// statLine builds a /proc/<pid>/stat line with the command name as given.
func statLine(pid int, comm string, state byte, ppid int, start uint64) string {
	// Fields 5..21 are not read; 52 fields in all on a current kernel.
	return fmt.Sprintf("%d (%s) %c %d %s %d %s", pid, comm, state, ppid, strings.Repeat("0 ", 17), start, strings.Repeat("0 ", 30))
}

func TestParseStat(t *testing.T) {
	for _, comm := range []string{"serena", "my prog", "a) S 1 2", "((x))", ")", ""} {
		t.Run(comm, func(t *testing.T) {
			st, ok := parseStat([]byte(statLine(42, comm, 'S', 7, 123456)))
			if !ok {
				t.Fatal("not parsed")
			}
			wantEqual(t, "stat", st, procStat{ppid: 7, state: 'S', start: 123456})
		})
	}
	for name, line := range map[string]string{
		"empty":      "",
		"no paren":   "42 serena S 1",
		"too short":  "42 (x) S 1 2 3",
		"bad ppid":   "42 (x) S abc " + strings.Repeat("0 ", 40),
		"bad start":  "42 (x) S 1 " + strings.Repeat("0 ", 17) + "nope " + strings.Repeat("0 ", 30),
		"long state": "42 (x) SS 1 " + strings.Repeat("0 ", 40),
	} {
		if _, ok := parseStat([]byte(line)); ok {
			t.Errorf("%s: parsed", name)
		}
	}
}

func TestReadStat_Self(t *testing.T) {
	st, ok := readStat(os.Getpid())
	if !ok {
		t.Fatal("cannot read own stat")
	}
	wantEqual(t, "ppid", st.ppid, os.Getppid())
	if _, ok := readStat(1 << 30); ok {
		t.Error("read the stat of a process that does not exist")
	}
}

// startSleepers starts a shell with two sleeping children, one of them in a
// session of its own, and returns the shell.
func startSleepers(t *testing.T) *exec.Cmd {
	t.Helper()
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh")
	}
	cmd := exec.Command(sh, "-c", "sleep 60 & sleep 60 & wait")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	check(t, cmd.Start())
	t.Cleanup(func() {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		_ = cmd.Wait()
	})
	eventually(t, "the shell's two children", func() bool { return len(descendants(cmd.Process.Pid)) == 2 })
	return cmd
}

func TestDescendantsAndTreeRSS(t *testing.T) {
	cmd := startSleepers(t)
	pid := cmd.Process.Pid
	kids := descendants(pid)
	if slices.Contains(kids, pid) {
		t.Errorf("descendants %v hold the process itself", kids)
	}
	want := rss(pid)
	for _, k := range kids {
		if r := rss(k); r <= 0 {
			t.Errorf("rss of %d = %d", k, r)
		} else {
			want += r
		}
	}
	// Allow for a sleeper's pages moving between the two reads.
	if got := treeRSS(pid); got < want/2 || got <= rss(pid) {
		t.Errorf("treeRSS = %d, want about %d and more than the shell's own %d", got, want, rss(pid))
	}
	if got := treeRSS(1 << 30); got != 0 {
		t.Errorf("treeRSS of nothing = %d", got)
	}
	wantEqual(t, "descendants of nothing", len(descendants(1<<30)), 0)
}

func TestProcRef_AliveAndSignal(t *testing.T) {
	cmd := startSleepers(t)
	refs := snapshotTree(cmd.Process.Pid)
	if len(refs) != 2 {
		t.Fatalf("refs = %v", refs)
	}
	for _, r := range refs {
		if !r.alive() {
			t.Fatalf("%v is not alive", r)
		}
	}
	refs[0].signal(syscall.SIGKILL)
	eventually(t, "the signalled process to die", func() bool { return !refs[0].alive() })
	if !refs[1].alive() {
		t.Error("the other sleeper died")
	}

	// A reused pid is not the process: same pid, another start time.
	stale := procRef{pid: refs[1].pid, start: refs[1].start + 1}
	if stale.alive() {
		t.Error("a ref with another start time is alive")
	}
	stale.signal(syscall.SIGKILL)
	if !refs[1].alive() {
		t.Error("signalling a stale ref killed the process")
	}
}
