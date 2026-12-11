//go:build linux

package main

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestHelperProcess is the supervisor stand-in the tests below run: it makes
// itself non-dumpable, as main does, then checks what its own /proc reads can
// still do and waits for its parent to read its environment.
func TestHelperProcess(t *testing.T) {
	if os.Getenv("SERENA_HARDEN_HELPER") != "1" {
		t.Skip("helper process")
	}
	if os.Getenv("SERENA_HARDEN_SKIP") != "1" {
		if err := denyEnvironRead(); err != nil {
			fmt.Println("harden error:", err)
			os.Exit(3)
		}
	}
	child := exec.Command("sleep", "300")
	child.Env = []string{"CHILD_MARKER=1"}
	if err := child.Start(); err != nil {
		fmt.Println("child error:", err)
		os.Exit(3)
	}
	defer func() { _ = child.Process.Kill(); _, _ = child.Process.Wait() }()
	pid := strconv.Itoa(child.Process.Pid)
	var failed []string
	for _, p := range []string{"/proc/self/stat", "/proc/self/status", "/proc/" + pid + "/stat", "/proc/" + pid + "/environ"} {
		if _, err := os.ReadFile(p); err != nil {
			failed = append(failed, p+": "+err.Error())
		}
	}
	if _, err := os.Readlink("/proc/" + pid + "/exe"); err != nil {
		failed = append(failed, "exe of the child: "+err.Error())
	}
	fmt.Println("own reads:", strings.Join(failed, "; "))
	fmt.Println("ready")
	time.Sleep(time.Minute) // killed by the test
}

// A child of the supervisor runs as the same user, so it could read the
// supervisor's /proc/<pid>/environ and so its SERENA_TOKEN. Not dumpable, the
// supervisor's /proc files belong to root and the read is refused; the
// supervisor's own reads (itself, its children) still work.
func TestDenyEnvironRead(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads /proc/<pid>/environ whatever the dumpable flag says")
	}
	for _, harden := range []bool{false, true} {
		name := "without"
		if harden {
			name = "with"
		}
		t.Run(name, func(t *testing.T) {
			cmd := exec.Command(os.Args[0], "-test.run=^TestHelperProcess$")
			cmd.Env = append(os.Environ(), "SERENA_HARDEN_HELPER=1", "SERENA_TOKEN=canary-token")
			if !harden {
				cmd.Env = append(cmd.Env, "SERENA_HARDEN_SKIP=1")
			}
			out, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
			sc := bufio.NewScanner(out)
			var ownReads string
			for sc.Scan() {
				line := sc.Text()
				if rest, ok := strings.CutPrefix(line, "own reads:"); ok {
					ownReads = strings.TrimSpace(rest)
				}
				if line == "ready" {
					break
				}
			}
			if !harden {
				// The control: an ordinary process's environ is readable by a sibling.
				b, err := os.ReadFile(fmt.Sprintf("/proc/%d/environ", cmd.Process.Pid))
				if err != nil || !strings.Contains(string(b), "SERENA_TOKEN=canary-token") {
					t.Fatalf("control: reading an ordinary process's environ = %v, %v", err, len(b))
				}
				return
			}
			_, err = os.ReadFile(fmt.Sprintf("/proc/%d/environ", cmd.Process.Pid))
			if !errors.Is(err, os.ErrPermission) {
				t.Errorf("a same-user process read the supervisor's environ: err = %v", err)
			}
			if ownReads != "" {
				t.Errorf("the supervisor lost reads of its own /proc files: %s", ownReads)
			}
		})
	}
}

// denyEnvironRead clears the process's dumpable flag (PR_GET_DUMPABLE is 3).
func TestDenyEnvironRead_ClearsTheDumpableFlag(t *testing.T) {
	const prGetDumpable, prSetDumpable = 3, 4
	dumpable := func() uintptr {
		r, _, errno := syscall.RawSyscall(syscall.SYS_PRCTL, prGetDumpable, 0, 0)
		if errno != 0 {
			t.Fatal(errno)
		}
		return r
	}
	was := dumpable()
	t.Cleanup(func() { _, _, _ = syscall.RawSyscall(syscall.SYS_PRCTL, prSetDumpable, was, 0) })
	if err := denyEnvironRead(); err != nil {
		t.Fatal(err)
	}
	if got := dumpable(); got != 0 {
		t.Errorf("PR_GET_DUMPABLE = %d after denyEnvironRead, want 0", got)
	}
}
