package graphbuild

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/google/uuid"
	"golang.org/x/sys/unix"
)

// TestEndStrays makes the test the parent of what its children leave behind, as the worker is as
// PID 1 of its container.
func TestEndStrays(t *testing.T) {
	if err := unix.Prctl(unix.PR_SET_CHILD_SUBREAPER, 1, 0, 0, 0); err != nil {
		t.Skipf("no subreaper: %v", err)
	}
	t.Cleanup(func() { _ = unix.Prctl(unix.PR_SET_CHILD_SUBREAPER, 0, 0, 0, 0) })
	if _, err := exec.LookPath("setsid"); err != nil {
		t.Skip("no setsid")
	}
	pids := filepath.Join(t.TempDir(), "pids")
	// A process in a session of its own, with another one under it, as the script leaves them.
	body := `setsid sh -c 'setsid sleep 300 & echo $$ $! >"` + pids + `.new"; mv "` + pids + `.new" "` + pids + `"; wait' >/dev/null 2>&1 &` + "\n"
	if err := exec.Command(script(t, body)).Run(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the strays", func() bool { _, err := os.Stat(pids); return err == nil })
	data, err := os.ReadFile(pids)
	if err != nil {
		t.Fatal(err)
	}
	strays := strings.Fields(string(data))
	if len(strays) != 2 {
		t.Fatalf("the script left %q, want two PIDs", data)
	}
	exists := func(pid string) bool { _, err := os.Stat("/proc/" + pid); return err == nil }

	uid := uint32(os.Geteuid())
	waitFor(t, "the first stray to be this process's child", func() bool { return len(childrenOf(os.Getpid(), uid)) > 0 })
	if own := childrenOf(os.Getpid(), uid); len(own) != 1 || strconv.Itoa(own[0]) != strays[0] {
		t.Fatalf("children = %v, want %s alone: %s is its child", own, strays[0], strays[1])
	}
	if err := endStrays(uid + 1); err != nil {
		t.Errorf("endStrays() of another user: %v", err)
	}
	for _, pid := range strays {
		if !exists(pid) {
			t.Errorf("process %s is gone, though it is not of the user asked for", pid)
		}
	}
	if err := endStrays(uid); err != nil {
		t.Errorf("endStrays() error = %v", err)
	}
	for _, pid := range strays {
		if exists(pid) { // a zombie does
			t.Errorf("process %s is still there", pid)
		}
	}
}

// inTheImage returns the extractor's root in the worker's image, where scripts/ask-code-graphs.sh
// runs this test as the worker runs: as root, and as PID 1.
func inTheImage(t *testing.T) string {
	t.Helper()
	root := os.Getenv("GRAPHIFY_ROOT")
	if os.Geteuid() != 0 || root == "" {
		t.Skip("needs root and GRAPHIFY_ROOT: run scripts/ask-code-graphs.sh")
	}
	if os.Getpid() != 1 {
		t.Fatal("the test must be PID 1, as the worker is")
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

func nothingIsLeft(t *testing.T, root string) {
	t.Helper()
	mustBeEmpty(t, filepath.Join(root, "work"))
	mustBeEmpty(t, filepath.Join(root, "dev/shm"))
	processes, err := os.ReadDir("/proc")
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range processes {
		var stat syscall.Stat_t
		if _, err := strconv.Atoi(p.Name()); err != nil || syscall.Stat("/proc/"+p.Name(), &stat) != nil || stat.Uid != 65534 {
			continue
		}
		status, _ := os.ReadFile("/proc/" + p.Name() + "/stat")
		t.Errorf("a process of the extractor's user is left: %s", status)
	}
}

func TestInTheImage_ExtractorSeesItsRootAlone(t *testing.T) {
	root := inTheImage(t)
	t.Setenv("WEAVER_TEST_SECRET", "hunter2")
	b := standIn(t, root, `
import json, os, sys
code, out = sys.argv[2], sys.argv[5]
work = os.path.dirname(code)
def refused(act, *args):
    try:
        act(*args)
    except OSError as e:
        return e.strerror
    return "allowed"
print("SEEN " + json.dumps({
    "users": os.getresuid(), "groups": os.getresgid(), "others": os.getgroups(),
    "variables": dict(os.environ), "directory": os.getcwd(), "code": code,
    "root": sorted(os.listdir("/")), "works": os.listdir("/work"), "proc": os.path.exists("/proc"),
    "writable": sorted(d for d, _, _ in os.walk("/") if os.access(d, os.W_OK)),
    "refused": {
        "a new file in the code": refused(open, code + "/new", "w"),
        "a file of the code": refused(open, code + "/go.mod", "a"),
        "a new file beside it": refused(open, work + "/new", "w"),
        "another output directory": refused(os.rename, out, work + "/other"),
        "to be root": refused(os.setuid, 0),
        "a root of its own": refused(os.chroot, out),
    },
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
		Users, Groups, Others []int
		Variables             map[string]string
		Directory, Code       string
		Root, Works, Writable []string
		Proc, Read            bool
		Refused               map[string]string
	}
	if err := json.Unmarshal([]byte(text), &seen); err != nil {
		t.Fatal(err)
	}
	nobody := []int{65534, 65534, 65534}
	if !slices.Equal(seen.Users, nobody) || !slices.Equal(seen.Groups, nobody) || len(seen.Others) != 0 {
		t.Errorf("it runs as users %v, groups %v and %v beside them; want 65534 alone", seen.Users, seen.Groups, seen.Others)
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
	for act, answer := range seen.Refused {
		if answer != "Permission denied" && answer != "Operation not permitted" {
			t.Errorf("%s: %s", act, answer)
		}
	}
	if !seen.Read || len(seen.Refused) != 6 {
		t.Errorf("it read the code: %v; %d acts tried, want 6", seen.Read, len(seen.Refused))
	}
	nothingIsLeft(t, root)
}

func TestInTheImage_NothingOutlivesTheBuild(t *testing.T) {
	root := inTheImage(t)
	// Leaves one process in its group and two that left it, one of them the other's child, and a
	// file and a directory in /dev/shm.
	const leaves = `
import json, os, subprocess, sys, time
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
os.makedirs(sys.argv[5] + "/graphify-out")
`
	t.Run("after a normal end", func(t *testing.T) {
		b := standIn(t, root, leaves+`
json.dump({"graph": {"graphify_version": "0.9.138"}, "nodes": [], "links": []}, open(sys.argv[5] + "/graphify-out/graph.json", "w"))
`)
		build(t, b)
		nothingIsLeft(t, root)
	})
	t.Run("at the deadline", func(t *testing.T) {
		b := standIn(t, root, leaves+"print('waiting', flush=True)\ntime.sleep(300)\n")
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		start := time.Now()
		_, err := b.Build(ctx, uuid.New(), "commit")
		if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "waiting") {
			t.Errorf("Build() error = %v, want context.DeadlineExceeded, and that it got to its wait", err)
		}
		if took := time.Since(start); took > 7*time.Second {
			t.Errorf("Build() took %v with a limit of 3 s", took)
		}
		nothingIsLeft(t, root)
	})
	t.Run("what an earlier build could not end goes before the code is written", func(t *testing.T) {
		stray := exec.Command("sleep", "300")
		stray.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: extractorID, Gid: extractorID}}
		if err := stray.Start(); err != nil {
			t.Fatal(err)
		}
		b := standIn(t, root, "raise SystemExit(3)\n")
		exported := false
		b.mirror.(*mirror).first = func() {
			exported = true
			if left := childrenOf(os.Getpid(), extractorID); len(left) != 0 {
				t.Errorf("the code is written while %v still run as the extractor's user", left)
			}
		}
		if _, err := b.Build(context.Background(), uuid.New(), "commit"); !errors.Is(err, ErrExtract) || !exported {
			t.Errorf("Build() error = %v after an export: %v; want the stand-in's ErrExtract", err, exported)
		}
		nothingIsLeft(t, root)
	})
	t.Run("what a crash left goes before the next start", func(t *testing.T) {
		for _, file := range []string{"work/" + workPrefix + "crashed/repo/secret.go", "dev/shm/secret.go"} {
			if err := os.MkdirAll(filepath.Dir(filepath.Join(root, file)), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(root, file), nil, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		b := standIn(t, root, "import os, sys\nprint('SEEN', len(os.listdir('/work')), os.listdir('/dev/shm'))\nsys.exit(3)\n")
		if _, err := b.Build(context.Background(), uuid.New(), "commit"); err == nil || !strings.Contains(err.Error(), "SEEN 1 []") {
			t.Errorf("Build() error = %v, want nothing left of another build", err)
		}
		nothingIsLeft(t, root)
	})
}
