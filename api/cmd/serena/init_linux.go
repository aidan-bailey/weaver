//go:build linux

package main

import (
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
)

// isInit reports whether this process is pid 1 of its container.
func isInit() bool { return os.Getpid() == 1 }

// initRun is what pid 1 does in place of the supervisor: it starts argv as its
// only child, hands that child the signals a container stop sends to pid 1,
// reaps every process the supervisor's instances leave behind (a language
// server whose parent, Serena, has gone is reparented to pid 1), and returns
// the child's status when it ends (128 plus the signal for a killed one, as a
// shell reports it).
//
// Docker's own init (`init: true`) would do the same, but it holds the
// container's environment, SERENA_TOKEN included, in a process that is
// dumpable and runs as the service's user, so every child could read
// /proc/1/environ. This process is made non-dumpable by main before it gets
// here, and it passes its environment to the child it starts, which makes
// itself non-dumpable the same way.
func initRun(argv []string) int {
	path, err := exec.LookPath(argv[0])
	if err != nil {
		fmt.Fprintf(os.Stderr, "serena init: %v\n", err)
		return 127
	}
	// Before the child exists: a signal in between is not lost.
	sigs := make(chan os.Signal, 8)
	signal.Notify(sigs, syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP, syscall.SIGQUIT)
	defer signal.Stop(sigs)
	child, err := syscall.ForkExec(path, argv, &syscall.ProcAttr{
		Env:   os.Environ(),
		Files: []uintptr{os.Stdin.Fd(), os.Stdout.Fd(), os.Stderr.Fd()},
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "serena init: starting %s: %v\n", path, err)
		return 127
	}
	go func() {
		for s := range sigs {
			if sig, ok := s.(syscall.Signal); ok {
				_ = syscall.Kill(child, sig)
			}
		}
	}()
	for {
		var ws syscall.WaitStatus
		pid, err := syscall.Wait4(-1, &ws, 0, nil)
		switch {
		case err == syscall.EINTR:
			continue
		case err != nil:
			// No child is left, which only happens when the status of ours was
			// taken somewhere else.
			fmt.Fprintf(os.Stderr, "serena init: waiting: %v\n", err)
			return 1
		case pid != child:
			continue // an orphan, reaped
		case ws.Signaled():
			return 128 + int(ws.Signal())
		default:
			return ws.ExitStatus()
		}
	}
}
