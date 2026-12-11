//go:build linux

package main

import (
	"os"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Not covered, by design: main's pid 1 branch and isInit (a test process is never
// pid 1; the container run in docs/claude/checking-the-serena-service.md shows
// the supervisor as pid 1 with its environment unreadable) and initRun's
// EINTR and lost-child branches (a wait interrupted by a signal; a child whose
// status something else took). The tests below run initRun itself.

// prSetChildSubreaper is PR_SET_CHILD_SUBREAPER of prctl(2): orphans of this
// process's descendants are handed to it, as they are to pid 1, so the test
// process can stand in for the container's init. initRun reaps whatever
// children the process has, which these tests do not mind: none of them starts
// a process of its own besides the command under test.
const prSetChildSubreaper = 36

func standInForInit(t *testing.T) {
	t.Helper()
	if _, _, errno := syscall.RawSyscall(syscall.SYS_PRCTL, prSetChildSubreaper, 1, 0); errno != 0 {
		t.Skipf("PR_SET_CHILD_SUBREAPER: %v", errno)
	}
}

// zombieChildren counts the zombies whose parent is this process.
func zombieChildren() int {
	entries, _ := os.ReadDir("/proc")
	n := 0
	for _, e := range entries {
		if _, err := strconv.Atoi(e.Name()); err != nil {
			continue
		}
		b, err := os.ReadFile("/proc/" + e.Name() + "/stat")
		if err != nil {
			continue
		}
		// pid (comm) state ppid ...: comm may hold spaces and parentheses.
		s := string(b)
		fields := strings.Fields(s[strings.LastIndex(s, ")")+1:])
		if len(fields) > 1 && fields[0] == "Z" && fields[1] == strconv.Itoa(os.Getpid()) {
			n++
		}
	}
	return n
}

// The container's pid 1 must reap what a stopped instance leaves behind: a
// language server whose parent (Serena) has gone is handed to pid 1, and with
// nobody waiting for it it stays a zombie.
func TestInitRun_ReapsOrphans(t *testing.T) {
	standInForInit(t)
	zombies := make(chan int, 1)
	go func() {
		// The subshell below starts a sleep and exits, so the sleep is an orphan
		// that ends after a second, while the main command still runs.
		time.Sleep(2500 * time.Millisecond)
		zombies <- zombieChildren()
	}()
	if code := initRun([]string{"sh", "-c", "(sleep 1 &); sleep 3"}); code != 0 {
		t.Errorf("exit = %d, want 0", code)
	}
	if n := <-zombies; n != 0 {
		t.Errorf("%d zombies while the command ran, want 0", n)
	}
}

func TestInitRun_ExitsWithTheChildsStatus(t *testing.T) {
	standInForInit(t)
	if code := initRun([]string{"sh", "-c", "exit 7"}); code != 7 {
		t.Errorf("exit = %d, want 7", code)
	}
}

// A container stop sends SIGTERM to pid 1 only; the supervisor must get it to
// stop its instances, and the init ends with the shell's 128+signal status.
func TestInitRun_ForwardsSIGTERM(t *testing.T) {
	standInForInit(t)
	go func() {
		time.Sleep(500 * time.Millisecond)
		_ = syscall.Kill(os.Getpid(), syscall.SIGTERM)
	}()
	start := time.Now()
	if code := initRun([]string{"sleep", "30"}); code != 128+int(syscall.SIGTERM) {
		t.Errorf("exit = %d, want %d", code, 128+int(syscall.SIGTERM))
	}
	if time.Since(start) > 10*time.Second {
		t.Errorf("the child was not signalled: the run took %v", time.Since(start))
	}
}

func TestInitRun_CannotStartTheCommand(t *testing.T) {
	standInForInit(t)
	if code := initRun([]string{"/nonexistent/serena"}); code != 127 {
		t.Errorf("exit = %d, want 127", code)
	}
}
