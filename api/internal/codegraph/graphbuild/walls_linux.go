package graphbuild

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

// The walls around an extractor that Linux gives, beside those in command: no network and nothing
// that outlives it without a process (refuseCalls), so many processes (limitProcesses), and an end
// to all of them (endStrays).

// maxProcesses is how many processes the extractor's user may have. Nothing reaps what it leaves
// before graphify ends, so without a limit it could fill the container until the worker can start
// no thread.
const maxProcesses = 2048

// enterRoot makes the extractor's root ready for a build: nothing of an earlier one runs.
func enterRoot() error {
	if err := checkRoot(os.Geteuid(), os.Getpid()); err != nil {
		return err
	}
	if err := limitProcesses(); err != nil {
		return fmt.Errorf("%w: limiting its processes: %v", ErrExtractorBlocked, err)
	}
	if err := endStrays(); err != nil {
		return fmt.Errorf("%w: in an earlier build: %v", ErrExtract, err)
	}
	return nil
}

// checkRoot says whether a worker of that user and PID may run extractors in a root. It must be
// root, or its own processes would be of the extractor's user, or could not be told from it. And
// it must be PID 1: then everything it sees is its container's, and whatever loses its parent
// becomes its child, to be reaped.
func checkRoot(uid, pid int) error {
	if uid != 0 || pid != 1 {
		return fmt.Errorf("%w: the worker must be root and PID 1 in its container, and is user %d and PID %d", ErrExtractorBlocked, uid, pid)
	}
	return nil
}

// limitProcesses sets the limit on the worker, whose children inherit it. Root is exempt from it.
func limitProcesses() error {
	var limit unix.Rlimit
	if err := unix.Getrlimit(unix.RLIMIT_NPROC, &limit); err != nil {
		return err
	}
	if limit.Cur <= maxProcesses && limit.Max <= maxProcesses {
		return nil
	}
	return unix.Setrlimit(unix.RLIMIT_NPROC, &unix.Rlimit{Cur: min(limit.Cur, maxProcesses), Max: min(limit.Max, maxProcesses)})
}

// startWalled starts cmd behind refuseCalls, with a root and without.
func startWalled(cmd *exec.Cmd) (err error) {
	onOwnThread(func() {
		if err = refuseCalls(); err != nil {
			err = fmt.Errorf("%w: refusing it system calls: %v", ErrExtractorBlocked, err)
			return
		}
		err = cmd.Start()
	})
	return err
}

// refused are the system calls that the extractor may not make, nor anything it starts.
var refused = []uint32{
	// The container's network holds the database and the API. See also refuseCalls for pairs.
	unix.SYS_SOCKET,
	// It can open a socket without that call.
	unix.SYS_IO_URING_SETUP,
	// What they make has no process or file, and stays for the next extractor to read.
	unix.SYS_SHMGET, unix.SYS_SEMGET, unix.SYS_MSGGET, unix.SYS_MQ_OPEN,
	unix.SYS_ADD_KEY, unix.SYS_REQUEST_KEY, unix.SYS_KEYCTL,
}

// refuseCalls puts a filter on the calls of this thread, and of the processes it starts, for good.
func refuseCalls() error {
	var arch uint32
	switch runtime.GOARCH {
	case "amd64":
		arch = unix.AUDIT_ARCH_X86_64
	case "arm64":
		arch = unix.AUDIT_ARCH_AARCH64
	default:
		return errors.New("no filter is known for " + runtime.GOARCH)
	}
	// The filter's data is the call's number, 4 bytes, the architecture it is of, 4 bytes, where it
	// was made, 8 bytes, and its arguments.
	load := func(offset uint32) unix.SockFilter {
		return unix.SockFilter{Code: unix.BPF_LD | unix.BPF_W | unix.BPF_ABS, K: offset}
	}
	// when skips so many steps when the comparison holds, or when it doesn't.
	when := func(op uint16, value uint32, holds, not uint8) unix.SockFilter {
		return unix.SockFilter{Code: unix.BPF_JMP | op | unix.BPF_K, K: value, Jt: holds, Jf: not}
	}
	answer := func(value uint32) unix.SockFilter {
		return unix.SockFilter{Code: unix.BPF_RET | unix.BPF_K, K: value}
	}
	no := answer(unix.SECCOMP_RET_ERRNO | uint32(unix.EACCES))
	filter := []unix.SockFilter{
		// Another architecture has other numbers for the same calls, and so has x32, from this one on.
		load(4), when(unix.BPF_JEQ, arch, 1, 0), no,
		load(0), when(unix.BPF_JGE, 0x40000000, 0, 1), no,
	}
	for _, call := range refused {
		filter = append(filter, when(unix.BPF_JEQ, call, 0, 1), no)
	}
	// Python's processes use pairs of sockets. Those of a stream reach each other alone, but one of
	// datagrams can also send to any socket of the network that has an abstract name.
	const family, kind, kindBits = 16, 24, 0xf // the first two arguments, 8 bytes each; the rest of kind is flags
	filter = append(filter,
		when(unix.BPF_JEQ, unix.SYS_SOCKETPAIR, 0, 7),
		load(family), when(unix.BPF_JEQ, unix.AF_UNIX, 1, 0), no,
		load(kind), unix.SockFilter{Code: unix.BPF_ALU | unix.BPF_AND | unix.BPF_K, K: kindBits},
		when(unix.BPF_JEQ, unix.SOCK_STREAM, 1, 0), no,
		answer(unix.SECCOMP_RET_ALLOW))

	// Without this only root may set a filter. No program can give more rights from here on.
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		return err
	}
	prog := unix.SockFprog{Len: uint16(len(filter)), Filter: &filter[0]}
	_, _, errno := unix.RawSyscall(unix.SYS_PRCTL, unix.PR_SET_SECCOMP, unix.SECCOMP_MODE_FILTER, uintptr(unsafe.Pointer(&prog)))
	runtime.KeepAlive(filter)
	if errno != 0 {
		return errno
	}
	return nil
}

// endStrays ends and reaps every process of the extractor's user. A process that leaves the
// extractor's group is out of reach of the group's end, and becomes a child of the worker when
// its parent ends: hence the looks.
func endStrays() error {
	const looks, pause = 300, 10 * time.Millisecond
	for range looks {
		strays := processesOf(extractorID)
		if len(strays) == 0 {
			return nil
		}
		if err := killExtractors(); err != nil {
			return fmt.Errorf("ending what it left running: %w", err)
		}
		for _, pid := range strays {
			_, _ = syscall.Wait4(pid, nil, syscall.WNOHANG, nil)
		}
		time.Sleep(pause)
	}
	return errors.New("something it left running did not end")
}

// killExtractors kills every process of the extractor's user in one step, which no fork escapes.
// The signal goes to all that the sender may signal: so a thread of the worker becomes that user
// first, and unless that succeeds nothing is sent.
func killExtractors() (err error) {
	if err := checkRoot(os.Geteuid(), os.Getpid()); err != nil {
		return err
	}
	onOwnThread(func() {
		// The effective user is the extractor's. The real and the saved one, by which a receiver is
		// judged, belong to nothing at all: were they the extractor's too, what is about to be killed
		// could signal this thread, and through it end the worker. A sender is judged by its real user
		// as well, so the signal also reaches what runs as noOne: there is nothing.
		// Not syscall.Setresuid, which changes every thread.
		const noOne = extractorID - 1
		if _, _, errno := unix.RawSyscall(unix.SYS_SETRESUID, noOne, extractorID, noOne); errno != 0 {
			err = errno
			return
		}
		everything := -1
		if _, _, errno := unix.RawSyscall(unix.SYS_KILL, uintptr(everything), uintptr(unix.SIGKILL), 0); errno != 0 && errno != unix.ESRCH {
			err = errno
		}
	})
	return err
}

// onOwnThread runs f on a thread that ends with it, so that what f gives up is given up for no
// other goroutine. That is never the main thread: it can't end, and the kernel takes its user for
// the whole process's.
func onOwnThread(f func()) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		runtime.LockOSThread()
		if unix.Gettid() != os.Getpid() {
			f()
			return // still locked, which ends the thread
		}
		onOwnThread(f) // while this one is held
		runtime.UnlockOSThread()
	}()
	<-done
}

// processesOf lists the processes of a user, zombies included.
func processesOf(uid uint32) []int {
	entries, _ := os.ReadDir("/proc")
	var pids []int
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		var owner syscall.Stat_t
		if err == nil && syscall.Stat("/proc/"+entry.Name(), &owner) == nil && owner.Uid == uid {
			pids = append(pids, pid)
		}
	}
	return pids
}
