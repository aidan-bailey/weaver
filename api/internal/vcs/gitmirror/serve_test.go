package gitmirror

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
)

// signalWriter collects what git writes and closes started on the first write,
// so a test can wait for a fake git without polling.
type signalWriter struct {
	mu      sync.Mutex
	buf     bytes.Buffer
	once    sync.Once
	started chan struct{}
}

func newSignalWriter() *signalWriter { return &signalWriter{started: make(chan struct{})} }

func (w *signalWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	n, err := w.buf.Write(p)
	w.mu.Unlock()
	w.once.Do(func() { close(w.started) })
	return n, err
}

func (w *signalWriter) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.String()
}

func newServerT(t *testing.T, body string, mod func(*ServerOptions)) (*Server, string) {
	t.Helper()
	o := ServerOptions{Root: t.TempDir(), GitPath: fakeGit(t, body)}
	if mod != nil {
		mod(&o)
	}
	return NewServer(o), o.Root
}

func serveT(t *testing.T, s *Server, req ServeRequest) (string, error) {
	t.Helper()
	var out bytes.Buffer
	req.Out = &out
	if req.Service == "" {
		req.Service = ServiceUploadPack
	}
	err := s.Serve(context.Background(), req)
	return out.String(), err
}

func TestServer_RejectsUnlistedSubcommands(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "ran")
	s, _ := newServerT(t, "touch "+marker, nil)
	for _, service := range []string{"fetch", "push", "gc", "", "upload-pack --foo", "UPLOAD-PACK"} {
		err := s.Serve(context.Background(), ServeRequest{RepoID: uuid.New(), Service: service, Out: &bytes.Buffer{}})
		if !errors.Is(err, ErrSubcommandNotAllowed) {
			t.Errorf("Serve(%q) = %v, want ErrSubcommandNotAllowed", service, err)
		}
	}
	if _, err := os.Stat(marker); err == nil {
		t.Error("git ran for a service outside the allowlist")
	}
}

func TestServer_RejectsServiceBeforeTakingASlot(t *testing.T) {
	s, _ := newServerT(t, "true", func(o *ServerOptions) { o.MaxConcurrent = 1 })
	s.slots <- struct{}{} // the pool is full
	err := s.Serve(context.Background(), ServeRequest{RepoID: uuid.New(), Service: "push", Out: &bytes.Buffer{}})
	if !errors.Is(err, ErrSubcommandNotAllowed) {
		t.Errorf("Serve with a full pool and a bad service = %v, want ErrSubcommandNotAllowed", err)
	}
}

func TestServer_Argv(t *testing.T) {
	s, root := newServerT(t, `printf '%s\n' "$@"`, nil)
	id := uuid.New()
	dir := filepath.Join(root, id.String()+".git")
	for _, service := range []string{ServiceUploadPack, ServiceReceivePack} {
		got, err := serveT(t, s, ServeRequest{RepoID: id, Service: service})
		if err != nil {
			t.Fatal(err)
		}
		if want := service + "\n--stateless-rpc\n" + dir + "\n"; got != want {
			t.Errorf("%s argv = %q, want %q", service, got, want)
		}
		got, err = serveT(t, s, ServeRequest{RepoID: id, Service: service, AdvertiseRefs: true})
		if err != nil {
			t.Fatal(err)
		}
		if want := service + "\n--stateless-rpc\n--advertise-refs\n" + dir + "\n"; got != want {
			t.Errorf("%s advertise argv = %q, want %q", service, got, want)
		}
	}
}

// parseEnv splits `env` output into variables, and returns the
// GIT_CONFIG_KEY_n/VALUE_n pairs in numeric order.
func parseEnv(t *testing.T, out string) (map[string]string, [][2]string) {
	t.Helper()
	vars := map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		k, v, ok := strings.Cut(line, "=")
		if ok {
			vars[k] = v
		}
	}
	n, err := strconv.Atoi(vars["GIT_CONFIG_COUNT"])
	if err != nil {
		t.Fatalf("GIT_CONFIG_COUNT = %q: %v", vars["GIT_CONFIG_COUNT"], err)
	}
	var pairs [][2]string
	for i := 0; i < n; i++ {
		k, ok := vars[fmt.Sprintf("GIT_CONFIG_KEY_%d", i)]
		if !ok {
			t.Fatalf("GIT_CONFIG_KEY_%d missing", i)
		}
		pairs = append(pairs, [2]string{k, vars[fmt.Sprintf("GIT_CONFIG_VALUE_%d", i)]})
	}
	return vars, pairs
}

func TestServer_EnvCarriesPushRules(t *testing.T) {
	t.Setenv("WEAVER_SERVE_TEST_LEAK", "secret")
	t.Setenv("GIT_DIR", "/elsewhere")
	t.Setenv("GIT_PROTOCOL", "version=9")
	t.Setenv("GITHUB_TOKEN", "t0ken")
	s, _ := newServerT(t, "env", func(o *ServerOptions) { o.PushMaxBytes = 4096 })
	id := uuid.New()
	out, err := serveT(t, s, ServeRequest{RepoID: id, Service: ServiceReceivePack})
	if err != nil {
		t.Fatal(err)
	}
	vars, pairs := parseEnv(t, out)

	if vars["GIT_CONFIG_NOSYSTEM"] != "1" || vars["GIT_CONFIG_GLOBAL"] != "/dev/null" {
		t.Errorf("NOSYSTEM = %q, GLOBAL = %q, want 1 and /dev/null", vars["GIT_CONFIG_NOSYSTEM"], vars["GIT_CONFIG_GLOBAL"])
	}
	// Every name git sees is one Server.env builds on purpose: a name added
	// there is added here, and a variable of the worker's own never gets in.
	// GIT_PROTOCOL is missing on purpose: the test plants one in the worker's
	// environment, and only the request's own protocol header may set it, so it
	// must not appear here.
	allowed := map[string]bool{
		"PATH": true, "HOME": true, "LC_ALL": true,
		"GIT_CONFIG_GLOBAL": true, "GIT_CONFIG_NOSYSTEM": true, "GIT_TERMINAL_PROMPT": true,
		"GIT_CONFIG_COUNT": true,
		// Set by the shell that starts the fake git, not by Server.env.
		"PWD": true, "OLDPWD": true, "SHLVL": true, "_": true,
	}
	for i := range pairs {
		allowed["GIT_CONFIG_KEY_"+strconv.Itoa(i)] = true
		allowed["GIT_CONFIG_VALUE_"+strconv.Itoa(i)] = true
	}
	for name, v := range vars {
		if !allowed[name] {
			t.Errorf("%s=%q is in git's environment but not in the allowed set", name, v)
		}
	}
	if vars["PATH"] != os.Getenv("PATH") {
		t.Errorf("PATH = %q, want the worker's", vars["PATH"])
	}

	want := [][2]string{
		{"core.hooksPath", "/dev/null"},
		{"safe.directory", s.dir(id)}, // this repository only, never "*"
		{"receive.hideRefs", "refs/"},
		{"receive.hideRefs", "!refs/heads/"},
		{"receive.denyDeleteCurrent", "refuse"},
		{"receive.autogc", "false"},
		{"receive.maxInputSize", "4096"},
		{"pack.threads", "1"},
		{"pack.windowMemory", "32m"},
		{"uploadpack.allowFilter", "true"},
		{"uploadpack.hideRefs", "refs/weaver"},
	}
	if len(pairs) != len(want) {
		t.Fatalf("config pairs = %v, want %v", pairs, want)
	}
	for i := range want {
		if pairs[i] != want[i] {
			t.Errorf("config pair %d = %v, want %v", i, pairs[i], want[i])
		}
	}
	for _, p := range pairs {
		if p[0] == "receive.fsckObjects" {
			t.Error("receive.fsckObjects is set; a push of a legacy object would be refused")
		}
	}
}

func TestServer_DefaultsFillZeroOptions(t *testing.T) {
	s := NewServer(ServerOptions{Root: t.TempDir()})
	if s.gitPath != "git" || cap(s.slots) != DefaultServeConcurrency || s.pushMaxBytes != DefaultPushMaxBytes {
		t.Errorf("defaults = %q, %d, %d; want git, %d, %d", s.gitPath, cap(s.slots), s.pushMaxBytes, DefaultServeConcurrency, DefaultPushMaxBytes)
	}
}

func TestServer_ProtocolHeader(t *testing.T) {
	s, _ := newServerT(t, `printf '[%s]' "${GIT_PROTOCOL-unset}"`, nil)
	for _, tc := range []struct{ in, want string }{
		{"version=2", "[version=2]"},
		{"version=2:version=1", "[version=2:version=1]"},
		{"version=2;rm -rf", "[unset]"},
		{"version=2\nGIT_DIR=/x", "[unset]"},
		{strings.Repeat("a", 64), "[" + strings.Repeat("a", 64) + "]"},
		{strings.Repeat("a", 65), "[unset]"},
		{"", "[unset]"},
	} {
		got, err := serveT(t, s, ServeRequest{RepoID: uuid.New(), Protocol: tc.in})
		if err != nil {
			t.Fatal(err)
		}
		if got != tc.want {
			t.Errorf("Protocol %q: git saw %s, want %s", tc.in, got, tc.want)
		}
	}
}

func TestCleanProtocol(t *testing.T) {
	for in, want := range map[string]string{
		"version=2":           "version=2",
		"version=2:version=1": "version=2:version=1",
		"version=2 extra":     "",
		"VERSION=2":           "",
		"version=2\nA=b":      "",
		"":                    "",
	} {
		if got := CleanProtocol(in); got != want {
			t.Errorf("CleanProtocol(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestIsProtocolV2(t *testing.T) {
	for in, want := range map[string]bool{
		"version=2":           true,
		"version=2:version=1": true,
		"version=1:version=2": true,
		"version=1":           false,
		"version=22":          false,
		"xversion=2":          false,
		"x=version=2":         false,
		"version=2x:a":        false,
		"":                    false,
	} {
		if got := IsProtocolV2(in); got != want {
			t.Errorf("IsProtocolV2(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestServer_BusyBeyondConcurrency(t *testing.T) {
	s, _ := newServerT(t, "echo up\nsleep 60", func(o *ServerOptions) { o.MaxConcurrent = 1 })
	ctx, cancel := context.WithCancel(context.Background())
	first := newSignalWriter()
	done := make(chan error, 1)
	go func() {
		done <- s.Serve(ctx, ServeRequest{RepoID: uuid.New(), Service: ServiceUploadPack, Out: first})
	}()
	<-first.started

	start := time.Now()
	var out bytes.Buffer
	err := s.Serve(context.Background(), ServeRequest{RepoID: uuid.New(), Service: ServiceUploadPack, Out: &out})
	if !errors.Is(err, ErrServeBusy) {
		t.Errorf("second Serve = %v, want ErrServeBusy", err)
	}
	if d := time.Since(start); d > time.Second {
		t.Errorf("second Serve took %v, want an immediate answer", d)
	}
	if out.Len() != 0 {
		t.Errorf("a refused Serve wrote %q", out.String())
	}
	cancel()
	<-done
}

func TestServer_StreamsStdinAndStdout(t *testing.T) {
	s, _ := newServerT(t, "cat", nil)
	body := strings.Repeat("0032want abc\n", 20000) // larger than a pipe buffer
	got, err := serveT(t, s, ServeRequest{RepoID: uuid.New(), In: strings.NewReader(body)})
	if err != nil {
		t.Fatal(err)
	}
	if got != body {
		t.Errorf("Out has %d bytes, want the %d bytes of In", len(got), len(body))
	}
}

func TestServer_StderrStaysOutOfOut(t *testing.T) {
	s, _ := newServerT(t, "head -c 100000 /dev/zero | tr '\\0' Q >&2\nexit 1", nil)
	got, err := serveT(t, s, ServeRequest{RepoID: uuid.New()})
	if err == nil {
		t.Fatal("Serve = nil for a git that exits 1")
	}
	if got != "" {
		t.Errorf("Out = %q, want empty", got)
	}
	if n := strings.Count(err.Error(), "Q"); n == 0 || n > 8<<10 {
		t.Errorf("error holds %d bytes of stderr, want 1..8192", n)
	}
	var ee *exec.ExitError
	if !errors.As(err, &ee) {
		t.Errorf("error %v does not wrap the *exec.ExitError", err)
	}
}

func TestServer_ExistsAndCheckLayout(t *testing.T) {
	s, root := newServerT(t, "true", nil)
	id := uuid.New()
	if ok, err := s.CheckLayout(id); s.Exists(id) || ok || err != nil {
		t.Errorf("Exists = %v, CheckLayout = %v, %v for a repository with no directory, want false, false, nil", s.Exists(id), ok, err)
	}
	dir := filepath.Join(root, id.String()+".git")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.CheckLayout(id); !s.Exists(id) || ok || err != nil {
		t.Errorf("Exists = %v, CheckLayout = %v, %v for a bare directory, want true, false, nil", s.Exists(id), ok, err)
	}
	if err := os.WriteFile(filepath.Join(dir, LayoutFile), []byte(layoutVersion+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.CheckLayout(id); !ok || err != nil {
		t.Errorf("CheckLayout = %v, %v for a directory with the layout file, want true, nil", ok, err)
	}
	if err := os.WriteFile(filepath.Join(dir, LayoutFile), []byte("3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.CheckLayout(id); ok || !errors.Is(err, ErrUnknownLayout) {
		t.Errorf("CheckLayout = %v, %v for a layout version this build does not know, want false and ErrUnknownLayout", ok, err)
	}
	if !s.RootWritable() {
		t.Error("RootWritable = false for a temp directory")
	}
	if NewServer(ServerOptions{Root: filepath.Join(root, "missing")}).RootWritable() {
		t.Error("RootWritable = true for a missing root")
	}
}
