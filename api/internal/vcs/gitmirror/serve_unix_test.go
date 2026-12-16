//go:build unix

package gitmirror

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/google/uuid"
)

// processGone reports whether pid has exited, a zombie awaiting its reaper
// counting as gone.
func processGone(pid int) bool {
	if err := syscall.Kill(pid, 0); errors.Is(err, syscall.ESRCH) {
		return true
	}
	stat, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return false
	}
	s := string(stat)
	return strings.HasPrefix(s[strings.LastIndex(s, ")")+2:], "Z")
}

func TestServer_KillsGitOnCancel(t *testing.T) {
	flag := filepath.Join(t.TempDir(), "free")
	body := `if [ -e ` + flag + ` ]; then echo done; exit 0; fi
sleep 60 &
echo "$$ $!"
wait`
	s, _ := newServerT(t, body, func(o *ServerOptions) { o.MaxConcurrent = 1 })
	ctx, cancel := context.WithCancel(context.Background())
	out := newSignalWriter()
	done := make(chan error, 1)
	go func() {
		done <- s.Serve(ctx, ServeRequest{RepoID: uuid.New(), Service: ServiceUploadPack, Out: out})
	}()
	<-out.started
	fields := strings.Fields(out.String())
	if len(fields) != 2 {
		t.Fatalf("fake git printed %q, want two PIDs", out.String())
	}
	gitPID, _ := strconv.Atoi(fields[0])
	childPID, _ := strconv.Atoi(fields[1])

	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("Serve after cancel = %v, want it to wrap context.Canceled", err)
		}
	case <-time.After(waitDelay + time.Second):
		t.Fatal("Serve did not return within waitDelay+1s of the cancel")
	}
	deadline := time.Now().Add(2 * time.Second)
	for _, pid := range []int{gitPID, childPID} {
		for !processGone(pid) {
			if time.Now().After(deadline) {
				t.Fatalf("process %d still alive after the cancel", pid)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}

	if err := os.WriteFile(flag, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	var next bytes.Buffer
	if err := s.Serve(context.Background(), ServeRequest{RepoID: uuid.New(), Service: ServiceUploadPack, Out: &next}); err != nil {
		t.Fatalf("Serve after the cancel = %v, want the slot to be free", err)
	}
	if next.String() != "done\n" {
		t.Errorf("Serve after the cancel wrote %q", next.String())
	}
}

// A cancelled request still carries what git said before it died, so the log
// line for a timed-out clone says why git was slow; the text stays out of Out.
func TestServer_CancelKeepsGitsStderr(t *testing.T) {
	s, _ := newServerT(t, "echo '  fatal: pack is corrupt  ' >&2\necho up\nsleep 60", nil)
	ctx, cancel := context.WithCancel(context.Background())
	out := newSignalWriter()
	done := make(chan error, 1)
	go func() {
		done <- s.Serve(ctx, ServeRequest{RepoID: uuid.New(), Service: ServiceUploadPack, Out: out})
	}()
	<-out.started
	cancel()
	err := <-done
	if !errors.Is(err, context.Canceled) {
		t.Errorf("Serve after cancel = %v, want it to wrap context.Canceled", err)
	}
	if err == nil || !strings.HasSuffix(err.Error(), ": fatal: pack is corrupt") {
		t.Errorf("error %q does not end with git's trimmed stderr", err)
	}
	if strings.Contains(out.String(), "fatal") {
		t.Errorf("Out = %q, want git's stderr kept out of it", out.String())
	}
}

// With nothing on stderr the cancelled error is the bare wrapped context error.
func TestServer_CancelWithoutStderrAddsNothing(t *testing.T) {
	s, _ := newServerT(t, "echo up\nsleep 60", nil)
	ctx, cancel := context.WithCancel(context.Background())
	out := newSignalWriter()
	done := make(chan error, 1)
	go func() {
		done <- s.Serve(ctx, ServeRequest{RepoID: uuid.New(), Service: ServiceUploadPack, Out: out})
	}()
	<-out.started
	cancel()
	err := <-done
	if want := "git upload-pack: context canceled"; err == nil || err.Error() != want {
		t.Errorf("Serve after cancel = %v, want %q", err, want)
	}
}

func TestServer_TimeoutWrapsDeadline(t *testing.T) {
	s, _ := newServerT(t, "sleep 60", nil)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	err := s.Serve(ctx, ServeRequest{RepoID: uuid.New(), Service: ServiceReceivePack, Out: &bytes.Buffer{}})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Serve past its deadline = %v, want it to wrap context.DeadlineExceeded", err)
	}
}

func TestServer_Writable(t *testing.T) {
	s, root := newServerT(t, "true", nil)
	id := uuid.New()
	if s.Writable(id) {
		t.Error("Writable = true for a missing directory")
	}
	dir := filepath.Join(root, id.String()+".git")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if !s.Writable(id) {
		t.Error("Writable = false for a 0755 directory")
	}
	if os.Geteuid() == 0 {
		t.Skip("root writes through a 0555 directory")
	}
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	if s.Writable(id) {
		t.Error("Writable = true for a 0555 directory")
	}
	if err := os.Chmod(root, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(root, 0o755) })
	if s.RootWritable() {
		t.Error("RootWritable = true for a 0555 root")
	}
}
