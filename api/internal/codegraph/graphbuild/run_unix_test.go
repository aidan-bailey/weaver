//go:build unix

package graphbuild

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/google/uuid"
)

// processGone reports whether pid has exited; a zombie that waits for its reaper has.
func processGone(pid int) bool {
	if err := syscall.Kill(pid, 0); errors.Is(err, syscall.ESRCH) {
		return true
	}
	stat, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return false
	}
	return strings.HasPrefix(string(stat[strings.LastIndex(string(stat), ")")+1:]), " Z")
}

// startSleep is the script lines that start a sleep in the background, and stopped checks that it
// has ended.
func startSleep(t *testing.T, redirect string) (lines string, stopped func()) {
	t.Helper()
	file := filepath.Join(t.TempDir(), "pid")
	return "sleep 300 " + redirect + " &\necho $! >'" + file + "'\n", func() {
		t.Helper()
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatalf("the script did not write its child's PID: %v", err)
		}
		pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
		if err != nil {
			t.Fatal(err)
		}
		for deadline := time.Now().Add(2 * time.Second); !processGone(pid); time.Sleep(10 * time.Millisecond) {
			if time.Now().After(deadline) {
				_ = syscall.Kill(pid, syscall.SIGKILL)
				t.Fatal("the extractor's child still runs")
			}
		}
	}
}

func TestBuild_StopsEverythingAtTheDeadline(t *testing.T) {
	sleep, stopped := startSleep(t, "")
	started := filepath.Join(t.TempDir(), "started")
	b := newBuilder(t, sample(t), script(t, "echo reading the code\n"+sleep+"touch '"+started+"'\nwait\n"))
	// The sleep holds the script's output open, so that only its own end lets Build return.
	b.waitDelay = time.Hour
	ctx := newEndable()
	type answer struct {
		result *Result
		err    error
	}
	done := make(chan answer, 1)
	go func() {
		got, err := b.Build(ctx, uuid.New(), "commit")
		done <- answer{got, err}
	}()
	waitFor(t, "the extractor to start", func() bool { _, err := os.Stat(started); return err == nil })
	ctx.end()
	select {
	case got := <-done:
		if got.result != nil || !errors.Is(got.err, context.DeadlineExceeded) || errors.Is(got.err, ErrExtract) {
			t.Errorf("Build() = %v, %v; want context.DeadlineExceeded alone", got.result, got.err)
		}
		if got.err != nil && !strings.Contains(got.err.Error(), "reading the code") {
			t.Errorf("the error does not say what the extractor printed: %v", got.err)
		}
	case <-time.After(20 * time.Second):
		stopped() // or it holds this test's own output too
		t.Fatal("Build() waits for the extractor's child after the deadline")
	}
	stopped()
}

// Comments and groups are made after the last byte is read, and take a while in a large graph.
func TestBuild_NoGraphAfterTheDeadline(t *testing.T) {
	where := filepath.Join(t.TempDir(), "code")
	const file = "internal/api/orders.go"
	b := newBuilder(t, sample(t), script(t, writeSample(t)+`rm "$2/`+file+`" && mkfifo "$2/`+file+`" && echo "$2" >'`+where+"'\n"))
	ctx, done := newEndable(), make(chan error, 1)
	go func() {
		_, err := b.Build(ctx, uuid.New(), "commit")
		done <- err
	}()
	waitFor(t, "the pipe", func() bool { data, _ := os.ReadFile(where); return strings.HasSuffix(string(data), "\n") })
	code, err := os.ReadFile(where)
	if err != nil {
		t.Fatal(err)
	}
	// This opens when Build does, to look for comments.
	pipe, err := os.OpenFile(filepath.Join(strings.TrimSpace(string(code)), file), os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	ctx.end()
	pipe.Close()
	if err := <-done; !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Build() error = %v, want context.DeadlineExceeded", err)
	}
}

func TestBuild_StopsWhatIsLeftAfterANormalEnd(t *testing.T) {
	sleep, stopped := startSleep(t, ">/dev/null 2>&1")
	got := build(t, newBuilder(t, sample(t), script(t, sleep+writeSample(t))))
	if len(got.Graph.Nodes) != 43 {
		t.Errorf("%d nodes, want 43", len(got.Graph.Nodes))
	}
	stopped()
}

// graphify waits for its own workers, so an exit that leaves something writing is not graphify's.
func TestBuild_OutputHeldOpen(t *testing.T) {
	sleep, stopped := startSleep(t, "")
	got, err := newBuilder(t, sample(t), script(t, sleep+writeSample(t))).Build(context.Background(), uuid.New(), "commit")
	if got != nil || !errors.Is(err, ErrExtract) {
		t.Errorf("Build() = %v, %v; want ErrExtract", got, err)
	}
	stopped()
}

func TestBuild_GivesTheExtractorNoSecret(t *testing.T) {
	if _, err := os.Stat("/proc/self/environ"); err != nil {
		t.Skip("no /proc")
	}
	t.Setenv("WEAVER_TEST_SECRET", "hunter2")
	seen := filepath.Join(t.TempDir(), "environ")
	b := newBuilder(t, sample(t), script(t, "cat /proc/$$/environ >'"+seen+"'\n"+writeSample(t)))
	build(t, b)
	data, err := os.ReadFile(seen)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, variable := range strings.Split(strings.TrimSuffix(string(data), "\x00"), "\x00") {
		name, value, _ := strings.Cut(variable, "=")
		names = append(names, name)
		if name == "HOME" && !strings.HasPrefix(value, b.opts.TempDir+"/"+workPrefix) {
			t.Errorf("HOME is %q, want a directory of the build's own", value)
		}
	}
	slices.Sort(names)
	if want := []string{"HOME", "LANG", "PATH"}; !slices.Equal(names, want) {
		t.Errorf("the extractor's variables are %v, want %v", names, want)
	}
}

// The system's temporary directory is shared with every user of the machine.
func TestBuild_NoOneElseReadsTheCode(t *testing.T) {
	b := newBuilder(t, sample(t), script(t, `ls -ld "$2/.." | cut -c1-10; exit 3`+"\n"))
	if _, err := b.Build(context.Background(), uuid.New(), "commit"); err == nil || !strings.Contains(err.Error(), "drwx------") {
		t.Errorf("the work directory is not the worker's alone: %v", err)
	}
}

func TestBuild_ExtractorIsKilledFirstWhenMemoryRunsOut(t *testing.T) {
	if _, err := os.Stat("/proc/self/oom_score_adj"); err != nil {
		t.Skip("no /proc/self/oom_score_adj")
	}
	// The worker writes it just after the start, so the script may have to wait for it.
	b := newBuilder(t, sample(t), script(t, `for i in 1 2 3 4 5 6 7 8 9 10; do
	[ "$(cat /proc/$$/oom_score_adj)" = 1000 ] && break
	sleep 0.2
done
echo "score $(cat /proc/$$/oom_score_adj)"
exit 3
`))
	if _, err := b.Build(context.Background(), uuid.New(), "commit"); err == nil || !strings.Contains(err.Error(), "score 1000") {
		t.Errorf("Build() error = %v, want a score of 1000 in it", err)
	}
}

// A build that ended cleans up under a time of its own, and a cancelled one, which is the worker
// shutting down, in very little.
func TestCleanUpTime(t *testing.T) {
	for name, tt := range map[string]struct {
		ctx      func() context.Context
		min, max time.Duration
	}{
		"after a normal end":   {func() context.Context { return context.Background() }, 50 * time.Second, time.Minute},
		"after a deadline":     {func() context.Context { ctx := newEndable(); ctx.end(); return ctx }, 50 * time.Second, time.Minute},
		"after a cancellation": {cancelled, 0, 5 * time.Second},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, stop := cleanUpTime(tt.ctx())
			defer stop()
			if ctx.Err() != nil {
				t.Fatalf("it has no time at all: %v", ctx.Err())
			}
			if tt.max < time.Minute {
				select {
				case <-ctx.Done():
				case <-time.After(tt.max):
					t.Errorf("it goes on after %v", tt.max)
				}
				return
			}
			if end, ok := ctx.Deadline(); !ok || time.Until(end) < tt.min || time.Until(end) > tt.max {
				t.Errorf("it ends in %v, want between %v and %v", time.Until(end), tt.min, tt.max)
			}
		})
	}
}

func cancelled() context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	return ctx
}

func TestCommand_RunsInItsOwnRoot(t *testing.T) {
	t.Setenv("PATH", "/worker/bin")
	for bin, want := range map[string]string{
		"":                       "/usr/local/bin/graphify",
		"other":                  "/usr/local/bin/other",
		"/opt/graphify/graphify": "/opt/graphify/graphify",
	} {
		cmd, err := New(nil, Options{Bin: bin, Root: "/srv/root", TempDir: "/not/used"}).command(context.Background(), "weaver-code-graph-1")
		if err != nil {
			t.Fatalf("command() error = %v", err)
		}
		if cmd.Path != want {
			t.Errorf("Bin %q is started as %q, want %q", bin, cmd.Path, want)
		}
		const work = "/work/weaver-code-graph-1"
		if args := []string{"extract", work + "/repo", "--code-only", "--out", work + "/out", "--max-workers", "2"}; !slices.Equal(cmd.Args[1:], args) {
			t.Errorf("arguments = %q, want %q", cmd.Args[1:], args)
		}
		if cmd.Dir != work {
			t.Errorf("directory = %q, want %q", cmd.Dir, work)
		}
		if env := []string{"PATH=/usr/local/bin:/usr/bin:/bin", "HOME=" + work + "/home", "LANG=C.UTF-8"}; !slices.Equal(cmd.Env, env) {
			t.Errorf("variables = %q, want %q", cmd.Env, env)
		}
		attr := cmd.SysProcAttr
		if attr == nil || attr.Credential == nil {
			t.Fatalf("SysProcAttr = %+v, want a root and a user", attr)
		}
		if attr.Chroot != "/srv/root" || !attr.Setpgid {
			t.Errorf("Chroot = %q, Setpgid = %v; want /srv/root and true", attr.Chroot, attr.Setpgid)
		}
		// Without NoSetGroups, Groups being empty drops the worker's own.
		if c := attr.Credential; c.Uid != 65534 || c.Gid != 65534 || len(c.Groups) != 0 || c.NoSetGroups {
			t.Errorf("Credential = %+v, want 65534:65534 and no other group", c)
		}
	}
}

func TestBuild_BlockedWithoutRights(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root has the rights")
	}
	for name, mode := range map[string]os.FileMode{"a work directory it can write": 0o755, "one it can't": 0o555} {
		t.Run(name, func(t *testing.T) {
			root, ran := t.TempDir(), filepath.Join(t.TempDir(), "ran")
			bin, work := filepath.Join(root, "usr/local/bin"), filepath.Join(root, "work")
			for _, dir := range []string{bin, work} {
				if err := os.MkdirAll(dir, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(filepath.Join(bin, "graphify"), []byte("#!/bin/sh\ntouch '"+ran+"'\n"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(work, mode); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(work, 0o755) })

			got, err := New(sample(t), Options{Root: root}).Build(context.Background(), uuid.New(), "commit")
			if got != nil || !errors.Is(err, ErrExtractorBlocked) {
				t.Errorf("Build() = %v, %v; want ErrExtractorBlocked", got, err)
			}
			if _, err := os.Stat(ran); err == nil {
				t.Error("the extractor ran outside its root")
			}
			mustBeEmpty(t, work)
		})
	}
}
