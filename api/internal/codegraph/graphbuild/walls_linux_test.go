package graphbuild

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/google/uuid"
	"golang.org/x/sys/unix"
)

func TestCheckRoot(t *testing.T) {
	for _, tt := range []struct {
		uid, pid int
		want     error
	}{
		{0, 1, nil},
		{0, 7, ErrExtractorBlocked},     // what leaves the extractor's group is another process's child
		{65521, 1, ErrExtractorBlocked}, // the worker's own processes are the extractor's user's
		{1000, 1, ErrExtractorBlocked},
	} {
		if err := checkRoot(tt.uid, tt.pid); !errors.Is(err, tt.want) {
			t.Errorf("checkRoot(%d, %d) = %v, want %v", tt.uid, tt.pid, err, tt.want)
		}
	}
}

// The signal to everything of a user must not leave this process unless it is the worker in its
// container: outside, it would end what others run.
func TestKillExtractors_OnlyInTheContainer(t *testing.T) {
	if os.Getpid() == 1 {
		t.Skip("this is a container's first process")
	}
	if err := killExtractors(); !errors.Is(err, ErrExtractorBlocked) {
		t.Errorf("killExtractors() = %v, want ErrExtractorBlocked", err)
	}
}

func TestOnOwnThread(t *testing.T) {
	if !slices.Contains(flag.Args(), "on-the-main-thread") {
		// A program that runs one goroutine at a time begins them on its main thread.
		self, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(self, "-test.run=^TestOnOwnThread$", "on-the-main-thread")
		cmd.Env = append(os.Environ(), "GOMAXPROCS=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		return
	}
	fromMain, before := 0, 0
	for range 100 {
		if unix.Gettid() == os.Getpid() {
			fromMain++
		}
		thread := 0
		onOwnThread(func() { thread = unix.Gettid() })
		if thread == os.Getpid() || thread == before {
			t.Fatalf("it ran on thread %d of process %d, after thread %d", thread, os.Getpid(), before)
		}
		before = thread
	}
	if fromMain == 0 {
		t.Error("it was never called from the main thread, so this showed nothing")
	}
}

// TestTryTheWalls is no test: TestBuild_WallsOfTheThread runs it as the extractor.
func TestTryTheWalls(t *testing.T) {
	if !slices.Contains(flag.Args(), "try-the-walls") {
		t.Skip("run by TestBuild_WallsOfTheThread")
	}
	type try struct {
		name           string
		call           uintptr
		a1, a2, a3, a4 uintptr
		remove         func(made uintptr) // what the call makes, and nothing else would
	}
	remove := func(call uintptr, args ...uintptr) func(uintptr) {
		return func(made uintptr) {
			args := append([]uintptr{made}, append(args, 0, 0)...)
			if _, _, errno := syscall.Syscall(call, args[0], args[1], args[2]); errno != 0 {
				t.Errorf("removing what call %d made: %v", call, errno)
			}
		}
	}
	name, pair := []byte("/weaver-queue\x00"), [2]int32{}
	into := uintptr(unsafe.Pointer(&pair))
	tries := []try{
		{name: "inet", call: unix.SYS_SOCKET, a1: unix.AF_INET, a2: unix.SOCK_STREAM},
		{name: "inet6", call: unix.SYS_SOCKET, a1: unix.AF_INET6, a2: unix.SOCK_STREAM},
		{name: "netlink", call: unix.SYS_SOCKET, a1: unix.AF_NETLINK, a2: unix.SOCK_RAW},
		{name: "packet", call: unix.SYS_SOCKET, a1: unix.AF_PACKET, a2: unix.SOCK_RAW},
		{name: "unix", call: unix.SYS_SOCKET, a1: unix.AF_UNIX, a2: unix.SOCK_STREAM},
		{name: "datagram pair", call: unix.SYS_SOCKETPAIR, a1: unix.AF_UNIX, a2: unix.SOCK_DGRAM | unix.SOCK_CLOEXEC, a4: into},
		{name: "inet pair", call: unix.SYS_SOCKETPAIR, a1: unix.AF_INET, a2: unix.SOCK_STREAM, a4: into},
		{name: "io_uring", call: unix.SYS_IO_URING_SETUP, a1: 1},
		{name: "shmget", call: unix.SYS_SHMGET, a2: 4096, remove: remove(unix.SYS_SHMCTL, unix.IPC_RMID)},
		{name: "semget", call: unix.SYS_SEMGET, a2: 1, remove: remove(unix.SYS_SEMCTL, 0, unix.IPC_RMID)},
		{name: "msgget", call: unix.SYS_MSGGET, remove: remove(unix.SYS_MSGCTL, unix.IPC_RMID)},
		{name: "mq_open", call: unix.SYS_MQ_OPEN, a1: uintptr(unsafe.Pointer(&name[1]))},
		{name: "add_key", call: unix.SYS_ADD_KEY},
		{name: "request_key", call: unix.SYS_REQUEST_KEY},
		{name: "keyctl", call: unix.SYS_KEYCTL, a1: 1 << 20}, // no such operation
	}
	if runtime.GOARCH == "amd64" {
		tries = append(tries, try{name: "getpid of x32", call: 0x40000000 | unix.SYS_GETPID})
	}
	for _, c := range tries {
		made, _, errno := syscall.Syscall6(c.call, c.a1, c.a2, c.a3, c.a4, 0, 0)
		if errno == 0 && c.remove != nil {
			c.remove(made)
		}
		fmt.Printf("TRIED %s: %v\n", c.name, errno)
	}
	fmt.Printf("TRIED all %d\n", len(tries))
	for _, kind := range []int{unix.SOCK_STREAM, unix.SOCK_STREAM | unix.SOCK_CLOEXEC | unix.SOCK_NONBLOCK} {
		_, err := unix.Socketpair(unix.AF_UNIX, kind, 0)
		fmt.Printf("ALLOWED %v\n", err == nil)
	}
}

// The walls that need no rights stand without a root as well: here, and in every CI run.
func TestBuild_WallsOfTheThread(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// Without the walls, the calls fail for other reasons or not at all.
	bare, err := exec.Command(self, "-test.run=^TestTryTheWalls$", "try-the-walls").CombinedOutput()
	if err != nil || strings.Contains(string(bare), "permission denied") {
		t.Fatalf("without the walls: %v\n%s", err, bare)
	}
	for _, call := range []string{"inet", "datagram pair", "shmget", "semget", "msgget"} {
		if !strings.Contains(string(bare), "TRIED "+call+": errno 0") {
			t.Errorf("%s fails without the walls, so this shows nothing:\n%s", call, bare)
		}
	}
	b := newBuilder(t, sample(t), script(t, "'"+self+"' '-test.run=^TestTryTheWalls$' try-the-walls\nexit 3\n"))
	_, err = b.Build(context.Background(), uuid.New(), "commit")
	if !errors.Is(err, ErrExtract) {
		t.Fatalf("Build() error = %v, want ErrExtract", err)
	}
	refused := 0
	for _, line := range strings.Split(err.Error(), "\n") {
		if _, line, ok := strings.Cut(line, "TRIED "); ok && strings.HasSuffix(line, ": permission denied") {
			refused++
		} else if ok && !strings.HasPrefix(line, "all ") {
			t.Errorf("not refused: %s", line)
		}
	}
	if refused < 15 || !strings.Contains(err.Error(), fmt.Sprintf("TRIED all %d\n", refused)) {
		t.Errorf("%d calls refused, want all:\n%v", refused, err)
	}
	if strings.Count(err.Error(), "ALLOWED true") != 2 { // Python's own processes use such pairs
		t.Errorf("it can't make a pair of stream sockets:\n%v", err)
	}
	// The worker keeps its network, on whatever thread this runs.
	for range 200 {
		done := make(chan error)
		go func() {
			fd, err := unix.Socket(unix.AF_INET, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, 0)
			if err == nil {
				unix.Close(fd)
			}
			done <- err
		}()
		if err := <-done; err != nil {
			t.Fatalf("the worker can't open a socket any more: %v", err)
		}
	}
}

// inTheImage returns the extractor's root in the worker's image, where scripts/ask-code-graphs.sh
// runs this test as the worker runs: as root, and as PID 1. There it never skips, whatever else is
// wrong, or the script would pass without a wall looked at. The code for a root runs only there, so
// that a plain go test covers less than 80% of this package.
func inTheImage(t *testing.T) string {
	t.Helper()
	root := os.Getenv("GRAPHIFY_ROOT")
	if root == "" && os.Getpid() != 1 {
		t.Skip("needs the worker's image: run make test-code-graph-walls")
	}
	if root == "" || os.Geteuid() != 0 || os.Getpid() != 1 {
		t.Fatalf("GRAPHIFY_ROOT %q, user %d, PID %d; want the extractor's root, 0 and 1", root, os.Geteuid(), os.Getpid())
	}
	return root
}

// standIn puts a Python program in the root's /usr/local/bin and returns a Builder that runs it.
func standIn(t *testing.T, root, body string) *Builder {
	t.Helper()
	const name = "weaver-stand-in"
	file := filepath.Join(root, "usr/local/bin", name)
	if err := os.WriteFile(file, []byte("#!/usr/local/bin/python -I\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(file) })
	// A worker with a narrow umask still lets the extractor read the code.
	old := syscall.Umask(0o077)
	t.Cleanup(func() { syscall.Umask(old) })
	if err := os.Chmod(file, 0o755); err != nil {
		t.Fatal(err)
	}
	m := &mirror{files: map[string]string{"go.mod": "module shop\n", "web/src/orders.ts": "export function orders() {}\n"}}
	return New(m, Options{Bin: name, Root: root})
}

// answers is the Python that writes a graph without nodes, as an extractor that ends well does.
const answers = `
import json, os, sys
os.makedirs(sys.argv[5] + "/graphify-out")
json.dump({"graph": {"graphify_version": "0.9.138"}, "nodes": [], "links": []}, open(sys.argv[5] + "/graphify-out/graph.json", "w"))
`

func nothingIsLeft(t *testing.T, root string) {
	t.Helper()
	mustBeEmpty(t, filepath.Join(root, "work"))
	mustBeEmpty(t, filepath.Join(root, "dev/shm"))
	if left := processesOf(extractorID); len(left) != 0 { // zombies are among them
		status, _ := os.ReadFile("/proc/" + strconv.Itoa(left[0]) + "/stat")
		t.Errorf("%d processes of the extractor's user are left: %s", len(left), status)
	}
}

func TestInTheImage_ExtractorSeesItsRootAlone(t *testing.T) {
	root := inTheImage(t)
	t.Setenv("WEAVER_TEST_SECRET", "hunter2")
	b := standIn(t, root, `
import ctypes, json, mmap, os, platform, resource, socket, sys
code, out = sys.argv[2], sys.argv[5]
work = os.path.dirname(code)
def refused(act, *args):
    try:
        act(*args)
    except OSError as e:
        return e.strerror
    return "allowed"
libc = ctypes.CDLL(None, use_errno=True)
def call(*args):
    if libc.syscall(*args) < 0:
        raise OSError(ctypes.get_errno(), os.strerror(ctypes.get_errno()))
x86 = platform.machine() == "x86_64"
shmget, semget, msgget, mq_open, add_key = (29, 64, 68, 240, 248) if x86 else (194, 190, 186, 180, 217)
def getpid_of_i386():
    page = mmap.mmap(-1, 4096, prot=mmap.PROT_READ | mmap.PROT_WRITE | mmap.PROT_EXEC)
    page.write(b"\x53\xb8\x14\x00\x00\x00\xcd\x80\x5b\xc3")  # push rbx; eax = 20; int 0x80; pop rbx; ret
    pid = ctypes.CFUNCTYPE(ctypes.c_int)(ctypes.addressof(ctypes.c_char.from_buffer(page)))()
    if pid < 0:
        raise OSError(-pid, os.strerror(-pid))
print("SEEN " + json.dumps({
    "users": os.getresuid(), "groups": os.getresgid(), "others": os.getgroups(),
    "variables": dict(os.environ), "directory": os.getcwd(), "code": code,
    "root": sorted(os.listdir("/")), "works": os.listdir("/work"), "proc": os.path.exists("/proc"),
    "writable": sorted(d for d, _, _ in os.walk("/") if os.access(d, os.W_OK)),
    "processes": resource.getrlimit(resource.RLIMIT_NPROC),
    "refused": {
        "a new file in the code": refused(open, code + "/new", "w"),
        "a file of the code": refused(open, code + "/go.mod", "a"),
        "a new file beside it": refused(open, work + "/new", "w"),
        "another output directory": refused(os.rename, out, work + "/other"),
        "to be root": refused(os.setuid, 0),
        "a root of its own": refused(os.chroot, out),
        "AF_INET": refused(socket.socket, socket.AF_INET, socket.SOCK_STREAM),
        "AF_INET6": refused(socket.socket, socket.AF_INET6, socket.SOCK_STREAM),
        "AF_NETLINK": refused(socket.socket, socket.AF_NETLINK, socket.SOCK_RAW),
        "AF_PACKET": refused(socket.socket, socket.AF_PACKET, socket.SOCK_RAW),
        "a datagram pair": refused(socket.socketpair, socket.AF_UNIX, socket.SOCK_DGRAM),
        "io_uring": refused(call, 425, 1, None),
        "shmget": refused(call, shmget, 0, 4096, 0o1600),
        "semget": refused(call, semget, 0, 1, 0o1600),
        "msgget": refused(call, msgget, 0, 0o1600),
        "mq_open": refused(call, mq_open, b"q", os.O_CREAT | os.O_RDWR, 0o600, None),
        "add_key": refused(call, add_key, b"user", b"weaver", b"code", 4, -4),
        "request_key": refused(call, add_key + 1, b"user", b"weaver", None, 0),
        "keyctl": refused(call, add_key + 2, 0, -4, 1),
        "a call of 32-bit x86": refused(getpid_of_i386) if x86 else "Permission denied",
    },
    "pair": len(socket.socketpair()),
    "read": len(open(code + "/.graphifyignore").read()) > 0 and len(open(code + "/web/src/orders.ts").read()) > 0,
}))
sys.exit(3)
`)
	_, err := b.Build(context.Background(), uuid.New(), "commit")
	if !errors.Is(err, ErrExtract) {
		t.Fatalf("Build() error = %v, want ErrExtract", err)
	}
	_, text, ok := strings.Cut(err.Error(), "SEEN ")
	if !ok {
		t.Fatalf("the stand-in saw nothing: %v", err)
	}
	t.Logf("the extractor sees %s", text)
	var seen struct {
		Users, Groups, Others, Processes []int
		Variables                        map[string]string
		Directory, Code                  string
		Root, Works, Writable            []string
		Proc, Read                       bool
		Pair                             int
		Refused                          map[string]string
	}
	if err := json.Unmarshal([]byte(text), &seen); err != nil {
		t.Fatal(err)
	}
	own := []int{65521, 65521, 65521}
	if !slices.Equal(seen.Users, own) || !slices.Equal(seen.Groups, own) || len(seen.Others) != 0 {
		t.Errorf("it runs as users %v, groups %v and %v beside them; want 65521 alone", seen.Users, seen.Groups, seen.Others)
	}
	work := seen.Directory
	if !strings.HasPrefix(work, "/work/"+workPrefix) || seen.Code != work+"/repo" || len(seen.Works) != 1 {
		t.Errorf("it runs in %q on %q, beside %v", work, seen.Code, seen.Works)
	}
	if v := seen.Variables; len(v) != 3 || v["PATH"] != "/usr/local/bin:/usr/bin:/bin" || v["HOME"] != work+"/home" || v["LANG"] != "C.UTF-8" {
		t.Errorf("its variables are %v", v)
	}
	if seen.Proc || !slices.Equal(seen.Root, []string{"dev", "etc", "lib", "lib64", "usr", "work"}) {
		t.Errorf("its root holds %v, /proc %v", seen.Root, seen.Proc)
	}
	if want := []string{"/dev/shm", work + "/home", work + "/out"}; !slices.Equal(seen.Writable, want) {
		t.Errorf("it can write to %v, want %v", seen.Writable, want)
	}
	if !slices.Equal(seen.Processes, []int{2048, 2048}) {
		t.Errorf("it may have %v processes, want 2048", seen.Processes)
	}
	for act, answer := range seen.Refused {
		want := "Permission denied" // Docker's own filter, which an install may not have, says otherwise
		if act == "to be root" || act == "a root of its own" {
			want = "Operation not permitted"
		}
		if answer != want {
			t.Errorf("%s: %s, want %s", act, answer, want)
		}
	}
	if !seen.Read || seen.Pair != 2 || len(seen.Refused) != 20 {
		t.Errorf("it read the code: %v; a pair of %d sockets; %d acts tried, want 20", seen.Read, seen.Pair, len(seen.Refused))
	}
	nothingIsLeft(t, root)
}

// graphify itself still works behind the walls.
func TestInTheImage_GraphifyReadsTheCode(t *testing.T) {
	root := inTheImage(t)
	m := &mirror{files: map[string]string{
		"go.mod":        "module shop\n",
		"main.go":       "package main\n\nimport \"shop/order\"\n\nfunc main() { order.Place() }\n",
		"order/go.go":   "package order\n\n// Place takes an order.\nfunc Place() { price() }\n\nfunc price() {}\n",
		"web/orders.ts": "export function orders() { return load() }\nfunction load() {}\n",
		"schema.sql":    "CREATE TABLE orders (id int);\n",
	}}
	got := build(t, New(m, Options{Root: root}))
	var names []string
	for _, n := range got.Graph.Nodes {
		names = append(names, n.Name)
	}
	for _, want := range []string{"main()", "Place()", "price()", "orders()", "load()", "orders"} {
		if !slices.Contains(names, want) {
			t.Errorf("the graph has %v, want %s too", names, want)
		}
	}
	if got.Files != 4 || got.Graph.FilesRead() != 4 || len(got.Graph.Links) == 0 {
		t.Errorf("%d links from %d of %d files, want some from 4 of 4", len(got.Graph.Links), got.Graph.FilesRead(), got.Files)
	}
	nothingIsLeft(t, root)
}

func TestInTheImage_NoRoot(t *testing.T) {
	root := inTheImage(t)
	got, err := New(&mirror{}, Options{Root: filepath.Join(root, "gone")}).Build(context.Background(), uuid.New(), "commit")
	if got != nil || !errors.Is(err, ErrExtractorMissing) {
		t.Errorf("Build() = %v, %v; want ErrExtractorMissing", got, err)
	}
}

func TestInTheImage_NothingOutlivesTheBuild(t *testing.T) {
	root := inTheImage(t)
	// Leaves one process in its group and two that left it, one of them the other's child, and a
	// file and a directory in /dev/shm.
	const leaves = `
import os, sys, time
def hold(ready):
    for fd in (0, 1, 2):
        os.close(fd)
    os.close(ready)
    time.sleep(300)
get, ready = os.pipe()
if os.fork() == 0:
    hold(ready)
if os.fork() == 0:
    os.setsid()
    if os.fork() == 0:
        os.setsid()
        os.makedirs("/dev/shm/left/deep")
        open("/dev/shm/left/deep/code", "w").write("x")
        open("/dev/shm/file", "w").write("x")
        hold(ready)
    hold(ready)
os.close(ready)
os.read(get, 1)  # to the end: every one of them runs, and the files are there
`
	t.Run("after a normal end", func(t *testing.T) {
		build(t, standIn(t, root, leaves+answers))
		nothingIsLeft(t, root)
	})
	t.Run("at the deadline", func(t *testing.T) {
		b := standIn(t, root, leaves+"print('waiting', flush=True)\nopen('/dev/shm/waiting', 'w')\ntime.sleep(300)\n")
		ctx, done := newEndable(), make(chan error, 1)
		go func() {
			_, err := b.Build(ctx, uuid.New(), "commit")
			done <- err
		}()
		waitFor(t, "the stand-in to wait", func() bool { _, err := os.Stat(filepath.Join(root, "dev/shm/waiting")); return err == nil })
		ctx.end()
		if err := <-done; !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "waiting") {
			t.Errorf("Build() error = %v, want context.DeadlineExceeded, and what it printed", err)
		}
		nothingIsLeft(t, root)
	})
	t.Run("what forks to get away", func(t *testing.T) {
		b := standIn(t, root, `
import os, time
wait, go = os.pipe()
for _ in range(100):
    if os.fork() == 0:
        os.setsid()
        for fd in (0, 1, 2, go):
            os.close(fd)
        os.read(wait, 1)  # until all of them are there, or they leave no room for the others
        while True:
            try:
                if os.fork():
                    os._exit(0)
            except OSError:  # too many: there is room again when some are reaped
                pass
os.close(go)
time.sleep(0.5)
`+answers)
		// So many forks may take the container's memory, and the extractor is then the first to go:
		// its own build may fail, but nothing else does.
		start := time.Now()
		_, err := b.Build(context.Background(), uuid.New(), "commit")
		t.Logf("over in %v: %v", time.Since(start).Round(time.Millisecond), err)
		nothingIsLeft(t, root)
		build(t, standIn(t, root, answers))
	})
	// For a moment one of the worker's threads is the extractor's user, to end what is left of it.
	t.Run("what signals the worker's threads", func(t *testing.T) {
		b := standIn(t, root, `
import ctypes, os, signal
signal.signal(signal.SIGQUIT, signal.SIG_IGN)  # or they end each other
libc = ctypes.CDLL(None)
for _ in range(8):
    if os.fork() == 0:
        os.setsid()
        for fd in (0, 1, 2):
            os.close(fd)
        while True:
            for thread in range(1, 200):
                libc.tgkill(1, thread, signal.SIGQUIT)  # which ends a Go program
                libc.kill(thread, signal.SIGQUIT)  # reaches the whole process, by any thread's number
`+answers)
		for range 30 {
			build(t, b)
		}
		nothingIsLeft(t, root)
	})
	t.Run("what an earlier build could not end goes before the code is written", func(t *testing.T) {
		stray := exec.Command("sleep", "300")
		stray.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: extractorID, Gid: extractorID}}
		own := exec.Command("sleep", "300") // the worker's own child stays
		for _, cmd := range []*exec.Cmd{stray, own} {
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
		}
		b := standIn(t, root, "raise SystemExit(3)\n")
		exported := false
		b.mirror.(*mirror).first = func() {
			exported = true
			if left := processesOf(extractorID); len(left) != 0 {
				t.Errorf("the code is written while %v still run as the extractor's user", left)
			}
		}
		if _, err := b.Build(context.Background(), uuid.New(), "commit"); !errors.Is(err, ErrExtract) || !exported {
			t.Errorf("Build() error = %v after an export: %v; want the stand-in's ErrExtract", err, exported)
		}
		nothingIsLeft(t, root)
		if err := own.Process.Signal(syscall.Signal(0)); err != nil {
			t.Errorf("the worker's own child is gone: %v", err)
		}
		_ = own.Process.Kill()
		_ = own.Wait()
	})
	t.Run("what a crash left goes before the next start", func(t *testing.T) {
		for _, file := range []string{"work/" + workPrefix + "crashed/repo/secret.go", "dev/shm/secret.go"} {
			if err := os.MkdirAll(filepath.Dir(filepath.Join(root, file)), 0o755); err != nil {
				t.Fatal(err)
			}
			write(t, filepath.Join(root, file))
		}
		b := standIn(t, root, "import os, sys\nprint('SEEN', len(os.listdir('/work')), os.listdir('/dev/shm'))\nsys.exit(3)\n")
		if _, err := b.Build(context.Background(), uuid.New(), "commit"); err == nil || !strings.Contains(err.Error(), "SEEN 1 []") {
			t.Errorf("Build() error = %v, want nothing left of another build", err)
		}
		nothingIsLeft(t, root)
	})
	t.Run("a deep tree and many files", func(t *testing.T) {
		b := standIn(t, root, answers+`
for i in range(20000):
    os.close(os.open("/dev/shm/" + "n" * 230 + str(i), os.O_CREAT))
for top in ("/dev/shm", sys.argv[5]):
    os.chdir(top)
    for i in range(20000):
        os.mkdir("d")
        os.chdir("d")
`)
		withFewFiles(t, func() { build(t, b) })
		nothingIsLeft(t, root)
		build(t, standIn(t, root, answers))
	})
}
