//go:build unix

package graphbuild

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/aidan-bailey/weaver/internal/codegraph"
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
	ctx := &endsAfterReading{Context: context.Background()}
	got, err := newBuilder(t, sample(t), script(t, writeSample(t))).Build(ctx, uuid.New(), "commit")
	if got != nil || !ctx.reading || !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Build() = %v, %v, and it read the answer: %v; want context.DeadlineExceeded", got, err, ctx.reading)
	}
}

// endsAfterReading is a context whose deadline passes once the answer has been read.
type endsAfterReading struct {
	context.Context
	reading bool
}

func (e *endsAfterReading) Err() error {
	pc, _, _, _ := runtime.Caller(1)
	switch {
	case strings.HasSuffix(runtime.FuncForPC(pc).Name(), "(*contextReader).Read"):
		e.reading = true
		return nil
	case e.reading:
		return context.DeadlineExceeded
	}
	return nil
}

// Without a root the extractor is the worker's own user, and can put anything in place of the
// code that the comments are read from.
func TestBuild_CodeReplaced(t *testing.T) {
	outside := absolute(t, sampleDir+"/internal/api/orders.go")
	for name, tt := range map[string]struct {
		put  string // in place of $file
		want error
	}{
		"a pipe that nobody fills": {`mkfifo "$file"`, ErrExtract},
		"a directory":              {`mkdir "$file"`, ErrExtract},
		"a link to a file outside": {`ln -s '` + outside + `' "$file"`, ErrExtract},
		"1 MB and a byte":          {`dd if=/dev/null of="$file" bs=1 seek=1048577`, codegraph.ErrTooLarge},
		"1 MB":                     {`dd if=/dev/null of="$file" bs=1 seek=1048576`, nil},
		"nothing":                  {"", nil},
	} {
		t.Run(name, func(t *testing.T) {
			b := newBuilder(t, sample(t), script(t, writeSample(t)+`file="$2/internal/api/orders.go"; rm "$file"; `+tt.put+"\n"))
			done := make(chan error, 1)
			go func() {
				_, err := b.Build(context.Background(), uuid.New(), "commit")
				done <- err
			}()
			select {
			case err := <-done:
				if !errors.Is(err, tt.want) {
					t.Errorf("Build() error = %v, want %v", err, tt.want)
				}
			case <-time.After(20 * time.Second):
				t.Fatal("Build() still reads it")
			}
		})
	}
}

// What still writes to a file makes it no longer than it was allowed to be.
func TestOpenMade_ReadsNoMoreThanItMay(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "file")) // one byte
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	file, err := openMade(root, "file", 3)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if err := os.WriteFile(filepath.Join(dir, "file"), []byte("longer"), 0o644); err != nil {
		t.Fatal(err)
	}
	if data, err := io.ReadAll(file); string(data) != "lon" || err != nil {
		t.Errorf("read %q, %v; want the first 3 bytes", data, err)
	}
}

// A file that grows once it was looked at is not one that grew before: no memory is taken for it.
func TestCodeFS_AFileThatGrows(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "file")) // one byte
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	file, err := codeFS{root}.Open("file")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if err := os.Truncate(filepath.Join(dir, "file"), 15<<40); err != nil {
		t.Skipf("no file system for a file of 15 TB: %v", err)
	}
	info, err := file.Stat()
	if err != nil || info.Size() != 1 {
		t.Fatalf("Stat() gives %d bytes, %v; want the 1 that was checked", info.Size(), err)
	}
	data, err := fs.ReadFile(opened{file}, "file")
	if err != nil || len(data) != maxFile || cap(data) > 2*maxFile {
		t.Errorf("read %d bytes into %d, %v; want no more than %d", len(data), cap(data), err, maxFile)
	}
}

// opened is a file system whose only file is open already.
type opened struct{ file fs.File }

func (o opened) Open(string) (fs.File, error) { return o.file, nil }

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
		if c := attr.Credential; c.Uid != 65521 || c.Gid != 65521 || len(c.Groups) != 0 || c.NoSetGroups {
			t.Errorf("Credential = %+v, want 65521:65521 and no other group", c)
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
