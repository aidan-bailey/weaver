package handler

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/rs/zerolog"

	"github.com/aidan-bailey/weaver/internal/middleware"
	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/service"
	"github.com/aidan-bailey/weaver/internal/vcs/gitmirror"
)

// Fakes of the GitService's dependencies. The mirror, the server and the
// service are real; only who the callers are and what the database says is
// faked.

type gitTestKeys struct{ byKey map[string]*model.AuthInfo }

func (k *gitTestKeys) ValidateAPIKey(_ context.Context, key string) (*model.AuthInfo, error) {
	if info, ok := k.byKey[key]; ok {
		return info, nil
	}
	if key == keyLookupFails {
		return nil, errors.New("getting api key: dial tcp: connection refused")
	}
	return nil, model.ErrUnauthorized
}

type gitTestRepos struct{ repo *model.SourceRepo }

func (r *gitTestRepos) GetByID(_ context.Context, id uuid.UUID) (*model.SourceRepo, error) {
	if id != r.repo.ID {
		return nil, model.ErrNotFound
	}
	return r.repo, nil
}

type gitTestMembers struct{ members map[uuid.UUID]bool }

func (m *gitTestMembers) GetByNamespaceAndUser(_ context.Context, _, userID uuid.UUID) (*model.NamespaceMember, error) {
	if m.members[userID] {
		return &model.NamespaceMember{}, nil
	}
	return nil, model.ErrNotFound
}

type gitTestAccess struct{ read, write map[uuid.UUID]bool }

func (a *gitTestAccess) UserHasProjectAccess(_ context.Context, userID, _ uuid.UUID) (bool, error) {
	return a.read[userID], nil
}

func (a *gitTestAccess) UserHasProjectWriteAccess(_ context.Context, userID, _ uuid.UUID) (bool, error) {
	return a.write[userID], nil
}

// gitTestMirrors reports every repository as synced, or as used by no
// project when unmirrored is set.
type gitTestMirrors struct{ unmirrored bool }

func (g gitTestMirrors) Statuses(_ context.Context, ids []uuid.UUID) (map[uuid.UUID]model.SourceRepoMirror, error) {
	now := time.Now()
	out := make(map[uuid.UUID]model.SourceRepoMirror, len(ids))
	for _, id := range ids {
		if g.unmirrored {
			out[id] = model.SourceRepoMirror{Status: model.MirrorStatusNone}
			continue
		}
		out[id] = model.SourceRepoMirror{Status: model.MirrorStatusOK, LastSyncedAt: &now}
	}
	return out, nil
}

// The keys the tests send.
const (
	keyOwner    = "wvk_owner"    // a namespace member, full access
	keyReadOnly = "wvk_readonly" // the same member, a read-only key
	keyViewer   = "wvk_viewer"   // a project viewer
	keyStranger = "wvk_stranger" // no access at all
	keyAgent    = "wvk_agent"    // an agent user that is a namespace member

	keyLookupFails = "wvk_dbdown" // its lookup fails, as while the database is unreachable
)

type gitEnvConfig struct {
	repoName      string
	emptyUpstream bool
	gitPath       string // the serving runner's git; "" = the real one
	maxConcurrent int
	uploadMax     int64
	pushMax       int64
	failBurst     int
	unmirrored    bool   // no project uses the repository, so there is no copy
	noLayout      bool   // the copy has not been converted to the hosted layout
	layoutText    string // when set, the layout file holds this: a version this build does not know
	hostingOff    bool   // MIRROR_DIR is unset: the service has no mirror server
	readOnlyDir   bool   // the copy's directory is not writable (skips as root)
}

// gitEnv is a running API router with the git routes, over a real mirror.
type gitEnv struct {
	t         *testing.T
	srv       *httptest.Server
	repo      *model.SourceRepo
	mirrorDir string // the repository's bare mirror
	upstream  string // the working repository the mirror follows
	taps      *gitTaps
	inflight  atomic.Int32 // git requests the handler has not returned from
	released  atomic.Int32 // connections that went idle or closed
}

// gitTaps records the info/refs responses the server sent.
type gitTaps struct {
	mu        sync.Mutex
	infoRefs  []string
	protocols []string
}

func (g *gitTaps) last() (body, protocol string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if len(g.infoRefs) == 0 {
		return "", ""
	}
	return g.infoRefs[len(g.infoRefs)-1], g.protocols[len(g.protocols)-1]
}

type tapWriter struct {
	http.ResponseWriter
	buf bytes.Buffer
}

func (w *tapWriter) Write(p []byte) (int, error) {
	w.buf.Write(p)
	return w.ResponseWriter.Write(p)
}
func (w *tapWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func gitEnvVars() []string {
	return append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0")
}

// gitClient runs the real git client in dir and returns its combined output.
func gitClient(t *testing.T, dir string, args ...string) (string, error) {
	t.Helper()
	full := append([]string{"-c", "user.name=Test", "-c", "user.email=test@example.com", "-c", "init.defaultBranch=main"}, args...)
	cmd := exec.Command("git", full...)
	cmd.Dir = dir
	cmd.Env = gitEnvVars()
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func gitOK(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := gitClient(t, dir, args...)
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return out
}

func commitFile(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	gitOK(t, dir, "add", name)
	gitOK(t, dir, "commit", "--quiet", "-m", "add "+name)
}

func newGitTestServer(t *testing.T, mod ...func(*gitEnvConfig)) *gitEnv {
	t.Helper()
	cfg := gitEnvConfig{repoName: "demo", maxConcurrent: 4, uploadMax: 1 << 20, pushMax: 256 << 20, failBurst: 100}
	for _, m := range mod {
		m(&cfg)
	}

	upstream := t.TempDir()
	gitOK(t, upstream, "init", "--quiet")
	if !cfg.emptyUpstream {
		commitFile(t, upstream, "README", "hello\n")
	}

	repo := &model.SourceRepo{ID: uuid.New(), NamespaceID: uuid.New(), Name: cfg.repoName}
	root := t.TempDir()
	mirrorDir := filepath.Join(root, repo.ID.String()+".git")
	m := gitmirror.New(gitmirror.Options{AllowFileProtocol: true})
	if err := m.Ensure(context.Background(), mirrorDir, "file://"+upstream); err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	if !cfg.emptyUpstream {
		if err := m.Fetch(context.Background(), mirrorDir, ""); err != nil {
			t.Fatalf("Fetch: %v", err)
		}
	}

	if cfg.layoutText != "" {
		if err := os.WriteFile(filepath.Join(mirrorDir, gitmirror.LayoutFile), []byte(cfg.layoutText), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if cfg.noLayout {
		if err := os.Remove(filepath.Join(mirrorDir, gitmirror.LayoutFile)); err != nil {
			t.Fatal(err)
		}
	}
	if cfg.readOnlyDir {
		if os.Geteuid() == 0 {
			t.Skip("root writes through a 0555 directory")
		}
		if err := os.Chmod(mirrorDir, 0o555); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(mirrorDir, 0o755) })
	}

	ownerID, readOnlyID, viewerID, strangerID, agentID := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	keys := &gitTestKeys{byKey: map[string]*model.AuthInfo{
		keyOwner:    {UserID: ownerID, GlobalRole: model.RoleUser, KeyType: model.KeyTypeUser},
		keyReadOnly: {UserID: readOnlyID, GlobalRole: model.RoleUser, KeyType: model.KeyTypeUser, Permissions: []string{model.PermissionRead}},
		keyViewer:   {UserID: viewerID, GlobalRole: model.RoleUser, KeyType: model.KeyTypeUser},
		keyStranger: {UserID: strangerID, GlobalRole: model.RoleUser, KeyType: model.KeyTypeUser},
		keyAgent:    {UserID: agentID, GlobalRole: model.RoleUser, KeyType: model.KeyTypeUser, Kind: model.UserKindAgent},
	}}
	srvOpts := gitmirror.ServerOptions{Root: root, GitPath: cfg.gitPath, MaxConcurrent: cfg.maxConcurrent, PushMaxBytes: cfg.pushMax}
	deps := service.GitDeps{
		Keys:             keys,
		Repos:            &gitTestRepos{repo: repo},
		NamespaceMembers: &gitTestMembers{members: map[uuid.UUID]bool{ownerID: true, readOnlyID: true, agentID: true}},
		ProjectAccess:    &gitTestAccess{read: map[uuid.UUID]bool{viewerID: true}, write: map[uuid.UUID]bool{}},
		Mirrors:          gitTestMirrors{unmirrored: cfg.unmirrored},
		Mirror:           gitmirror.NewServer(srvOpts),
	}
	if cfg.hostingOff {
		deps.Mirror = nil
	}
	svc := service.NewGitService(deps)
	limiter := middleware.NewFailureLimiter(0.0001, cfg.failBurst, nil)
	return startGitRouter(t, svc, limiter, GitHandlerOptions{Timeout: time.Minute, UploadMaxBytes: cfg.uploadMax, PushMaxBytes: cfg.pushMax}, repo, mirrorDir, upstream)
}

func startGitRouter(t *testing.T, svc gitService, limiter *middleware.FailureLimiter, o GitHandlerOptions, repo *model.SourceRepo, mirrorDir, upstream string, outer ...func(http.Handler) http.Handler) *gitEnv {
	t.Helper()
	env := &gitEnv{t: t, repo: repo, mirrorDir: mirrorDir, upstream: upstream, taps: &gitTaps{}}
	h := NewGitHandler(svc, limiter, o)
	r := chi.NewRouter()
	for _, mw := range outer {
		r.Use(mw)
	}
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			env.inflight.Add(1)
			defer env.inflight.Add(-1)
			if !strings.HasSuffix(req.URL.Path, "/info/refs") {
				next.ServeHTTP(w, req)
				return
			}
			tw := &tapWriter{ResponseWriter: w}
			next.ServeHTTP(tw, req)
			env.taps.mu.Lock()
			env.taps.infoRefs = append(env.taps.infoRefs, tw.buf.String())
			env.taps.protocols = append(env.taps.protocols, req.Header.Get("Git-Protocol"))
			env.taps.mu.Unlock()
		})
	})
	r.Use(middleware.BodyLimit(DefaultMaxBodySize))
	r.Route("/git/{repoId}/{name}", h.Routes)
	env.srv = httptest.NewUnstartedServer(r)
	env.srv.Config.ConnState = func(_ net.Conn, st http.ConnState) {
		if st == http.StateIdle || st == http.StateClosed {
			env.released.Add(1)
		}
	}
	env.srv.Start()
	t.Cleanup(env.srv.Close)
	return env
}

// url is the clone URL with key as the password.
func (e *gitEnv) url(key string) string {
	u := strings.TrimPrefix(e.srv.URL, "http://")
	creds := ""
	if key != "" {
		creds = "x:" + key + "@"
	}
	return "http://" + creds + u + "/git/" + e.repo.ID.String() + "/" + url.PathEscape(e.repo.Name) + ".git"
}

func (e *gitEnv) clone(key string) string {
	e.t.Helper()
	dir := filepath.Join(e.t.TempDir(), "clone")
	gitOK(e.t, filepath.Dir(dir), "clone", "--quiet", e.url(key), dir)
	return dir
}

func (e *gitEnv) mirrorRef(ref string) (string, bool) {
	out, err := gitClient(e.t, e.mirrorDir, "rev-parse", "--verify", "--quiet", ref)
	return out, err == nil
}

func (e *gitEnv) refs() string {
	e.t.Helper()
	return gitOK(e.t, e.mirrorDir, "for-each-ref", "--format=%(objectname) %(refname)")
}

type rawReq struct {
	method, path, key string
	body              io.Reader
	header            map[string]string
	contentLength     int64 // -1 = unset, let the client decide
}

// do sends a raw request to the server and returns the response with its body.
func (e *gitEnv) do(rr rawReq) (*http.Response, string) {
	e.t.Helper()
	req, err := http.NewRequest(rr.method, e.srv.URL+rr.path, rr.body)
	if err != nil {
		e.t.Fatal(err)
	}
	if rr.key != "" {
		req.Header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte("x:"+rr.key)))
	}
	for k, v := range rr.header {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatalf("%s %s: %v", rr.method, rr.path, err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp, string(b)
}

func (e *gitEnv) repoPath(name, rest string) string {
	return "/git/" + e.repo.ID.String() + "/" + name + rest
}

func (e *gitEnv) get(rest, key string) (*http.Response, string) {
	return e.do(rawReq{method: http.MethodGet, path: e.repoPath(e.repo.Name+".git", rest), key: key})
}

// post sends a POST to a git route with the Content-Type a git client sends
// for it, unless hdr names another.
func (e *gitEnv) post(rest, key string, body io.Reader, hdr map[string]string) (*http.Response, string) {
	if _, set := hdr["Content-Type"]; !set {
		withType := map[string]string{"Content-Type": "application/x-" + strings.TrimPrefix(rest, "/") + "-request"}
		for k, v := range hdr {
			withType[k] = v
		}
		hdr = withType
	}
	return e.do(rawReq{method: http.MethodPost, path: e.repoPath(e.repo.Name+".git", rest), key: key, body: body, header: hdr})
}

func gzipped(t *testing.T, b []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write(b); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// fakeGit writes a shell script standing in for git and returns its path.
func fakeGit(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "git")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

// A zero option takes the default; the push cap's is the serving runner's
// own, so the handler's 413 and git's receive.maxInputSize agree.
func TestNewGitHandler_Defaults(t *testing.T) {
	h := NewGitHandler(nil, nil, GitHandlerOptions{})
	if h.opts.Timeout != 30*time.Minute || h.opts.UploadMaxBytes != 32<<20 || h.opts.PushMaxBytes != gitmirror.DefaultPushMaxBytes {
		t.Errorf("defaults = %+v, want 30m, 32 MiB and gitmirror.DefaultPushMaxBytes", h.opts)
	}
}

func TestGit_CloneFetchPush(t *testing.T) {
	env := newGitTestServer(t)
	dir := env.clone(keyOwner)

	if got, want := gitOK(t, dir, "rev-parse", "HEAD"), gitOK(t, env.upstream, "rev-parse", "main"); got != want {
		t.Fatalf("clone HEAD = %s, want upstream main %s", got, want)
	}

	gitOK(t, dir, "checkout", "--quiet", "-b", "work")
	commitFile(t, dir, "one", "1\n")
	first := gitOK(t, dir, "rev-parse", "HEAD")
	gitOK(t, dir, "push", "--quiet", "origin", "work")
	if got, _ := env.mirrorRef("refs/heads/work"); got != first {
		t.Fatalf("mirror work = %q after the push, want %s", got, first)
	}

	commitFile(t, dir, "two", "2\n")
	second := gitOK(t, dir, "rev-parse", "HEAD")
	gitOK(t, dir, "push", "--quiet", "origin", "work")
	if got, _ := env.mirrorRef("refs/heads/work"); got != second {
		t.Fatalf("mirror work = %q after a fast-forward, want %s", got, second)
	}

	gitOK(t, dir, "push", "--quiet", "--force", "origin", first+":refs/heads/work")
	if got, _ := env.mirrorRef("refs/heads/work"); got != first {
		t.Fatalf("mirror work = %q after a forced rewind, want %s", got, first)
	}

	gitOK(t, dir, "push", "--quiet", "origin", "--delete", "work")
	if got, ok := env.mirrorRef("refs/heads/work"); ok {
		t.Fatalf("mirror work = %s after a delete, want it gone", got)
	}

	// The same clone fetches again through the routes the push used.
	gitOK(t, dir, "fetch", "--quiet", "origin")
}

// A clone URL keeps working when its name is not the repository's: the ID
// alone identifies it, so a rename in Weaver breaks no checkout.
func TestGit_AnyNameIsAccepted(t *testing.T) {
	env := newGitTestServer(t)
	renamed := strings.Replace(env.url(keyOwner), "/"+env.repo.Name+".git", "/renamed.git", 1)
	if renamed == env.url(keyOwner) {
		t.Fatalf("url = %s, want it to carry the repository's name", renamed)
	}

	dir := filepath.Join(t.TempDir(), "clone")
	gitOK(t, filepath.Dir(dir), "clone", "--quiet", renamed, dir)
	commitFile(t, dir, "topic", "t\n")
	head := gitOK(t, dir, "rev-parse", "HEAD")
	gitOK(t, dir, "push", "--quiet", "origin", "HEAD:refs/heads/topic")
	if got, _ := env.mirrorRef("refs/heads/topic"); got != head {
		t.Fatalf("mirror topic = %q after the push, want %s", got, head)
	}

	// The shape check stays: a name without .git is still not found.
	noSuffix := strings.TrimSuffix(renamed, ".git")
	if out, err := gitClient(t, dir, "ls-remote", noSuffix); err == nil {
		t.Fatalf("ls-remote of a name without .git succeeded: %s", out)
	}
}

func TestGit_ProtocolV2(t *testing.T) {
	env := newGitTestServer(t)
	dir := t.TempDir()

	gitOK(t, dir, "-c", "protocol.version=2", "ls-remote", env.url(keyOwner))
	body, proto := env.taps.last()
	if !strings.Contains(proto, "version=2") {
		t.Fatalf("the client sent Git-Protocol %q, want version=2", proto)
	}
	if strings.Contains(body, "# service=") {
		t.Errorf("a v2 advertisement carries a service line: %q", body)
	}

	gitOK(t, dir, "-c", "protocol.version=0", "ls-remote", env.url(keyOwner))
	body, _ = env.taps.last()
	if !strings.HasPrefix(body, "001e# service=git-upload-pack\n0000") {
		t.Errorf("a v0 advertisement starts %q, want 001e# service=git-upload-pack\\n0000", body[:min(len(body), 40)])
	}
}

func TestGit_GzipBody(t *testing.T) {
	t.Run("a gzipped request is read", func(t *testing.T) {
		env := newGitTestServer(t)
		resp, body := env.post("/git-upload-pack", keyOwner, bytes.NewReader(gzipped(t, []byte("0000"))),
			map[string]string{"Content-Encoding": "gzip", "Content-Type": "application/x-git-upload-pack-request"})
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("status = %d (%q), want 200", resp.StatusCode, body)
		}
	})

	t.Run("the cap counts decompressed bytes", func(t *testing.T) {
		// A fake git counts what reaches its stdin. Deflate cannot pack more
		// than about 1000:1, so the cap is 4 KiB and the 1 MiB of zeros
		// travel in about 1 KiB.
		count := filepath.Join(t.TempDir(), "count")
		env := newGitTestServer(t, func(c *gitEnvConfig) {
			c.gitPath = fakeGit(t, "wc -c > "+count)
			c.uploadMax = 4 << 10
		})
		packed := gzipped(t, make([]byte, 1<<20))
		if len(packed) >= 4<<10 {
			t.Fatalf("test body is %d bytes compressed, want under the cap", len(packed))
		}
		resp, _ := env.post("/git-upload-pack", keyOwner, bytes.NewReader(packed), map[string]string{"Content-Encoding": "gzip"})
		if resp.StatusCode != http.StatusRequestEntityTooLarge {
			t.Errorf("status = %d, want 413", resp.StatusCode)
		}
		raw, err := os.ReadFile(count)
		if err != nil {
			t.Fatal(err)
		}
		if n, _ := strconv.Atoi(strings.TrimSpace(string(raw))); n > 4<<10 || n == 0 {
			t.Errorf("git read %d bytes, want between 1 and 4096", n)
		}
	})

	t.Run("a body that is not gzip is refused", func(t *testing.T) {
		env := newGitTestServer(t)
		resp, _ := env.post("/git-upload-pack", keyOwner, strings.NewReader("not gzip"), map[string]string{"Content-Encoding": "gzip"})
		if resp.StatusCode != http.StatusBadRequest {
			t.Errorf("status = %d, want 400", resp.StatusCode)
		}
	})

	t.Run("another encoding is refused", func(t *testing.T) {
		env := newGitTestServer(t)
		resp, _ := env.post("/git-upload-pack", keyOwner, strings.NewReader("0000"), map[string]string{"Content-Encoding": "br"})
		if resp.StatusCode != http.StatusUnsupportedMediaType {
			t.Errorf("status = %d, want 415", resp.StatusCode)
		}
	})
}

func TestGit_FetchUpstreamRefs(t *testing.T) {
	env := newGitTestServer(t)
	// The follow step's bookkeeping lives under refs/weaver/ and stays private.
	gitOK(t, env.mirrorDir, "update-ref", "refs/weaver/followed/main", gitOK(t, env.mirrorDir, "rev-parse", "refs/upstream/heads/main"))

	dir := t.TempDir()
	gitOK(t, dir, "init", "--quiet")
	gitOK(t, dir, "fetch", "--quiet", env.url(keyOwner), "refs/upstream/heads/main")
	if got, want := gitOK(t, dir, "rev-parse", "FETCH_HEAD"), gitOK(t, env.upstream, "rev-parse", "main"); got != want {
		t.Errorf("fetched %s, want upstream main %s", got, want)
	}

	listed := gitOK(t, dir, "ls-remote", env.url(keyOwner))
	if strings.Contains(listed, "refs/weaver/") {
		t.Errorf("ls-remote lists the follow step's refs:\n%s", listed)
	}
	if !strings.Contains(listed, "refs/upstream/heads/main") {
		t.Errorf("ls-remote hides the upstream branches:\n%s", listed)
	}
}

func TestGit_PushRefusals(t *testing.T) {
	env := newGitTestServer(t)
	dir := env.clone(keyOwner)
	commitFile(t, dir, "x", "x\n")
	before := env.refs()

	for _, refspec := range []string{"HEAD:refs/upstream/heads/main", "HEAD:refs/tags/v9", "HEAD:refs/notes/x"} {
		if out, err := gitClient(t, dir, "push", "origin", refspec); err == nil {
			t.Errorf("push %s succeeded:\n%s", refspec, out)
		}
	}
	out, err := gitClient(t, dir, "push", "origin", "--delete", "main")
	if err == nil {
		t.Errorf("deleting main succeeded:\n%s", out)
	}
	if !strings.Contains(out, "deletion of the current branch prohibited") {
		t.Errorf("the delete's refusal does not say why:\n%s", out)
	}
	if after := env.refs(); after != before {
		t.Errorf("a refused push changed the mirror's refs:\nbefore:\n%s\nafter:\n%s", before, after)
	}
}

// The git routes authenticate outside middleware.Auth, so the route gate never
// sees an agent user's key: it fetches here, and both push routes refuse it,
// membership or not.
func TestGit_AgentKey_FetchesAndCannotPush(t *testing.T) {
	const refusal = "an agent's key can't push to Weaver yet\n"
	env := newGitTestServer(t)
	dir := env.clone(keyAgent)
	gitOK(t, dir, "fetch", "--quiet", "origin")
	commitFile(t, dir, "x", "x\n")
	before := env.refs()

	resp, body := env.post("/git-receive-pack", keyAgent, strings.NewReader("0000"), nil)
	if resp.StatusCode != http.StatusForbidden || body != refusal {
		t.Errorf("receive-pack = %d %q, want 403 %q", resp.StatusCode, body, refusal)
	}
	resp, body = env.get("/info/refs?service=git-receive-pack", keyAgent)
	if resp.StatusCode != http.StatusForbidden || body != refusal {
		t.Errorf("receive-pack info/refs = %d %q, want 403 %q", resp.StatusCode, body, refusal)
	}

	out, err := gitClient(t, dir, "push", "origin", "HEAD:refs/heads/agent")
	if err == nil || !strings.Contains(out, "an agent's key can't push to Weaver yet") {
		t.Errorf("git push: err = %v, want the refusal shown to the client:\n%s", err, out)
	}
	if after := env.refs(); after != before {
		t.Errorf("a refused push changed the mirror's refs:\nbefore:\n%s\nafter:\n%s", before, after)
	}
}

func TestGit_EmptyRepository(t *testing.T) {
	env := newGitTestServer(t, func(c *gitEnvConfig) { c.emptyUpstream = true })
	dir := env.clone(keyOwner)
	commitFile(t, dir, "first", "1\n")
	gitOK(t, dir, "push", "--quiet", "origin", "HEAD:refs/heads/main")
	if got, want := func() string { v, _ := env.mirrorRef("refs/heads/main"); return v }(), gitOK(t, dir, "rev-parse", "HEAD"); got != want {
		t.Errorf("mirror main = %q, want %s", got, want)
	}
}

func TestGit_AwkwardName(t *testing.T) {
	env := newGitTestServer(t, func(c *gitEnvConfig) { c.repoName = "My Repo.git" })
	if !strings.HasSuffix(env.url(keyOwner), "/My%20Repo.git.git") {
		t.Fatalf("url = %s, want it to end in /My%%20Repo.git.git", env.url(keyOwner))
	}
	env.clone(keyOwner)
}

func TestGit_NoCredentials(t *testing.T) {
	env := newGitTestServer(t)
	resp, _ := env.get("/info/refs?service=git-upload-pack", "")
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", resp.StatusCode)
	}
	if got := resp.Header.Get("WWW-Authenticate"); got != `Basic realm="Weaver"` {
		t.Errorf("WWW-Authenticate = %q", got)
	}
	if got := resp.Header.Get("Content-Type"); got != "text/plain; charset=utf-8" {
		t.Errorf("Content-Type = %q", got)
	}
}

func TestGit_AccessAnswers(t *testing.T) {
	env := newGitTestServer(t)
	upload := "/info/refs?service=git-upload-pack"
	receive := "/info/refs?service=git-receive-pack"
	tests := []struct {
		name string
		key  string
		post string // "" = a GET of info/refs
		get  string
		want int
	}{
		{"bad key", "wvk_nope", "", upload, 401},
		{"stranger reads", keyStranger, "", upload, 404},
		{"stranger pushes", keyStranger, "", receive, 404},
		{"viewer clones", keyViewer, "", upload, 200},
		{"viewer clones, POST", keyViewer, "/git-upload-pack", "", 200},
		{"viewer pushes, info/refs", keyViewer, "", receive, 403},
		{"viewer pushes, POST", keyViewer, "/git-receive-pack", "", 403},
		{"read-only key clones", keyReadOnly, "", upload, 200},
		{"read-only key clones, POST", keyReadOnly, "/git-upload-pack", "", 200},
		{"read-only key pushes, info/refs", keyReadOnly, "", receive, 403},
		{"read-only key pushes, POST", keyReadOnly, "/git-receive-pack", "", 403},
		{"owner pushes, info/refs", keyOwner, "", receive, 200},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var resp *http.Response
			var body string
			if tt.post != "" {
				resp, body = env.post(tt.post, tt.key, strings.NewReader("0000"), nil)
			} else {
				resp, body = env.get(tt.get, tt.key)
			}
			if resp.StatusCode != tt.want {
				t.Errorf("status = %d (%q), want %d", resp.StatusCode, body, tt.want)
			}
			if tt.want >= 400 && !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/plain") {
				t.Errorf("Content-Type = %q, want plain text", resp.Header.Get("Content-Type"))
			}
		})
	}
}

func TestGit_ReadinessRefusals(t *testing.T) {
	const upload = "/info/refs?service=git-upload-pack"
	const receive = "/info/refs?service=git-receive-pack"
	tests := []struct {
		name      string
		mod       func(*gitEnvConfig)
		cloneable bool   // a clone works, so only a push is refused
		status    int    // the refusal's status
		message   string // and what it says
	}{
		{"a repository no project uses", func(c *gitEnvConfig) { c.unmirrored = true }, false, 409,
			"this repository is not used by any project, so Weaver holds no copy of it"},
		{"a copy not yet converted to the hosted layout", func(c *gitEnvConfig) { c.noLayout = true }, true, 409,
			"Weaver's copy is not ready for pushes yet; it converts at its next sync"},
		{"a copy whose layout version is unknown", func(c *gitEnvConfig) { c.layoutText = "3\n" }, true, 409,
			"Weaver's copy is in a layout this version of Weaver does not know, so it cannot take pushes"},
		{"MIRROR_DIR unset", func(c *gitEnvConfig) { c.hostingOff = true }, false, 503,
			"repository hosting is not available"},
		{"a read-only mirror directory", func(c *gitEnvConfig) { c.readOnlyDir = true }, true, 503,
			"the API's mirror mount is read-only"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := newGitTestServer(t, tt.mod)
			code := strconv.Itoa(tt.status)

			// The raw answers: the status, the plain-text message and the
			// retry hint only a busy server sends.
			path := receive
			if !tt.cloneable {
				path = upload
			}
			resp, body := env.get(path, keyOwner)
			if resp.StatusCode != tt.status || !strings.Contains(body, tt.message) {
				t.Errorf("GET %s = %d %q, want %d %q", path, resp.StatusCode, body, tt.status, tt.message)
			}
			if !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/plain") {
				t.Errorf("Content-Type = %q, want plain text", resp.Header.Get("Content-Type"))
			}

			if !tt.cloneable {
				out, err := gitClient(t, t.TempDir(), "clone", "--quiet", env.url(keyOwner), filepath.Join(t.TempDir(), "c"))
				if err == nil || !strings.Contains(out, code) {
					t.Errorf("clone: err = %v, output %q, want a failure that names %s", err, out, code)
				}
				return
			}
			// Reading still works; only the push is refused.
			dir := env.clone(keyOwner)
			gitOK(t, dir, "checkout", "--quiet", "-b", "work")
			commitFile(t, dir, "one", "1\n")
			out, err := gitClient(t, dir, "push", "origin", "work")
			if err == nil || !strings.Contains(out, code) {
				t.Errorf("push: err = %v, output %q, want a failure that names %s", err, out, code)
			}
			if got, ok := env.mirrorRef("refs/heads/work"); ok {
				t.Errorf("the refused push moved refs/heads/work to %s", got)
			}
		})
	}
}

func TestGit_PostNeedsGitsMediaType(t *testing.T) {
	body := func() io.Reader { return strings.NewReader("0000") }
	tests := []struct {
		name string
		rest string
		ct   string // "" = send none
		want int
	}{
		{"upload-pack, its type", "/git-upload-pack", "application/x-git-upload-pack-request", 200},
		{"receive-pack, its type", "/git-receive-pack", "application/x-git-receive-pack-request", 200},
		{"the type is not case-sensitive", "/git-receive-pack", "Application/X-Git-Receive-Pack-Request", 200},
		{"a form post (the cross-site case)", "/git-receive-pack", "text/plain", 415},
		{"a urlencoded form", "/git-receive-pack", "application/x-www-form-urlencoded", 415},
		{"no type", "/git-receive-pack", "", 415},
		{"upload-pack's type on receive-pack", "/git-receive-pack", "application/x-git-upload-pack-request", 415},
		{"receive-pack's type on upload-pack", "/git-upload-pack", "application/x-git-receive-pack-request", 415},
		{"a parameter git never sends", "/git-upload-pack", "application/x-git-upload-pack-request; charset=utf-8", 415},
		{"the advertisement's type", "/git-upload-pack", "application/x-git-upload-pack-advertisement", 415},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := &stubGitService{}
			env := newStubEnv(t, svc)
			hdr := map[string]string{"Content-Type": tt.ct}
			// A header set to "" is sent empty, which Go's server reads as absent.
			resp, text := env.post(tt.rest, keyOwner, body(), hdr)
			if resp.StatusCode != tt.want {
				t.Fatalf("status = %d (%q), want %d", resp.StatusCode, text, tt.want)
			}
			if tt.want == 415 {
				if !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/plain") {
					t.Errorf("Content-Type = %q, want a plain-text answer", resp.Header.Get("Content-Type"))
				}
				if svc.lastServe.Service != "" {
					t.Errorf("git ran for a request of the wrong media type: %+v", svc.lastServe)
				}
			}
		})
	}

	t.Run("info/refs needs none", func(t *testing.T) {
		env := newStubEnv(t, &stubGitService{})
		resp, _ := env.get("/info/refs?service=git-upload-pack", keyOwner)
		if resp.StatusCode != http.StatusOK {
			t.Errorf("status = %d, want 200", resp.StatusCode)
		}
	})

	t.Run("a refused media type is checked before the credential", func(t *testing.T) {
		// A cross-site form post must not reach authentication, whose
		// answers (and failure count) a page could provoke.
		authed := false
		svc := &stubGitService{auth: func(string) (*model.AuthInfo, error) {
			authed = true
			return &model.AuthInfo{UserID: uuid.New()}, nil
		}}
		env := newStubEnv(t, svc)
		env.post("/git-receive-pack", keyOwner, body(), map[string]string{"Content-Type": "text/plain"})
		if authed {
			t.Error("a request of the wrong media type reached authentication")
		}
	})
}

func TestGit_RouteShape(t *testing.T) {
	env := newGitTestServer(t)
	id := env.repo.ID.String()
	tests := []struct {
		name   string
		method string
		path   string
		want   int
	}{
		{"name without .git", "GET", "/git/" + id + "/demo/info/refs?service=git-upload-pack", 404},
		{"name that is only .git", "GET", "/git/" + id + "/.git/info/refs?service=git-upload-pack", 404},
		{"repoId not a UUID", "GET", "/git/nope/demo.git/info/refs?service=git-upload-pack", 404},
		{"another service", "GET", "/git/" + id + "/demo.git/info/refs?service=git-foo", 404},
		{"no service (dumb protocol)", "GET", "/git/" + id + "/demo.git/info/refs", 403},
		{"GET of upload-pack", "GET", "/git/" + id + "/demo.git/git-upload-pack", 405},
		{"GET of receive-pack", "GET", "/git/" + id + "/demo.git/git-receive-pack", 405},
		{"POST of info/refs", "POST", "/git/" + id + "/demo.git/info/refs?service=git-upload-pack", 405},
		{"an escaped slash in the name is only a name", "GET", "/git/" + id + "/de%2Fmo.git/info/refs?service=git-upload-pack", 200},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resp, body := env.do(rawReq{method: tt.method, path: tt.path, key: keyOwner})
			if resp.StatusCode != tt.want {
				t.Errorf("status = %d (%q), want %d", resp.StatusCode, body, tt.want)
			}
		})
	}
}

func TestGit_PushOverCap(t *testing.T) {
	env := newGitTestServer(t, func(c *gitEnvConfig) { c.pushMax = 64 << 10 })
	dir := env.clone(keyOwner)
	gitOK(t, dir, "checkout", "--quiet", "-b", "big")
	blob := make([]byte, 1<<20)
	rand.New(rand.NewSource(1)).Read(blob)
	if err := os.WriteFile(filepath.Join(dir, "blob"), blob, 0o644); err != nil {
		t.Fatal(err)
	}
	gitOK(t, dir, "add", "blob")
	gitOK(t, dir, "commit", "--quiet", "-m", "big blob")

	// A big post buffer sends Content-Length; 1 KiB sends the pack chunked.
	for name, buffer := range map[string]string{"content-length": "http.postBuffer=104857600", "chunked": "http.postBuffer=1024"} {
		if out, err := gitClient(t, dir, "-c", buffer, "push", "origin", "big"); err == nil {
			t.Errorf("%s: the push over the cap succeeded:\n%s", name, out)
		}
		if got, ok := env.mirrorRef("refs/heads/big"); ok {
			t.Errorf("%s: mirror has refs/heads/big at %s", name, got)
		}
	}

	resp, _ := env.post("/git-receive-pack", keyOwner, bytes.NewReader(bytes.Repeat([]byte("a"), 70<<10)), nil)
	if resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Errorf("a POST over the cap = %d, want 413", resp.StatusCode)
	}
}

// stubGitService answers each call from a field, for the cases a real mirror
// makes hard to reach.
type stubGitService struct {
	auth      func(string) (*model.AuthInfo, error)
	open      error
	serve     func(gitmirror.ServeRequest) error
	lastServe gitmirror.ServeRequest
	mu        sync.Mutex // guards lastServe against concurrent requests
}

func (s *stubGitService) Authenticate(_ context.Context, authorization string) (*model.AuthInfo, error) {
	if s.auth != nil {
		return s.auth(authorization)
	}
	return &model.AuthInfo{UserID: uuid.New()}, nil
}

func (s *stubGitService) Open(context.Context, *model.AuthInfo, uuid.UUID, bool) error {
	return s.open
}

func (s *stubGitService) Serve(_ context.Context, req gitmirror.ServeRequest) error {
	s.mu.Lock()
	s.lastServe = req
	s.mu.Unlock()
	if s.serve != nil {
		return s.serve(req)
	}
	return nil
}

func newStubEnv(t *testing.T, svc gitService) *gitEnv {
	t.Helper()
	repo := &model.SourceRepo{ID: uuid.New(), Name: "demo"}
	return startGitRouter(t, svc, middleware.NewFailureLimiter(1, 5, nil), GitHandlerOptions{}, repo, "", "")
}

// gitLogRecorder keeps the server log entries Logging records.
type gitLogRecorder struct {
	mu      sync.Mutex
	entries []model.ServerLogEntry
}

func (g *gitLogRecorder) Record(_ context.Context, e model.ServerLogEntry) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.entries = append(g.entries, e)
}

func (g *gitLogRecorder) all() []model.ServerLogEntry {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]model.ServerLogEntry(nil), g.entries...)
}

func TestGit_ServerLogNamesTheCaller(t *testing.T) {
	caller := &model.AuthInfo{UserID: uuid.New(), Email: "ada@example.test", KeyType: model.KeyTypeUser, KeyID: uuid.New(), KeyName: "laptop"}
	svc := &stubGitService{auth: func(authorization string) (*model.AuthInfo, error) {
		if authorization == "" {
			return nil, &service.GitError{Status: http.StatusUnauthorized, Message: "authentication required", Challenge: true}
		}
		return caller, nil
	}}
	rec := &gitLogRecorder{}
	repo := &model.SourceRepo{ID: uuid.New(), Name: "demo"}
	env := startGitRouter(t, svc, middleware.NewFailureLimiter(1, 5, nil), GitHandlerOptions{}, repo, "", "",
		middleware.Logging(zerolog.Nop(), rec, nil))

	env.get("/info/refs?service=git-upload-pack", "")
	env.get("/info/refs?service=git-upload-pack", keyOwner)

	got := rec.all()
	if len(got) != 2 {
		t.Fatalf("recorded %d entries, want 2: %+v", len(got), got)
	}
	if anon := got[0]; anon.ActorType != model.ServerLogActorAnonymous || anon.UserID != nil || anon.UserEmail != "" {
		t.Errorf("a refused request recorded a caller: %+v", anon)
	}
	e := got[1]
	if e.ActorType != model.ServerLogActorAPIKey || e.UserID == nil || *e.UserID != caller.UserID || e.UserEmail != caller.Email {
		t.Errorf("actor = %q %v %q, want the API key's user", e.ActorType, e.UserID, e.UserEmail)
	}
	if e.KeyID == nil || *e.KeyID != caller.KeyID || e.KeyName != "laptop" {
		t.Errorf("key = %v %q, want the key the caller used", e.KeyID, e.KeyName)
	}
}

func TestGit_Busy(t *testing.T) {
	// A fake service stands in for a server whose slots are all taken.
	svc := &stubGitService{serve: func(gitmirror.ServeRequest) error {
		return &service.GitError{Status: http.StatusServiceUnavailable, Message: "Weaver's copy is busy, try again"}
	}}
	env := newStubEnv(t, svc)
	resp, body := env.get("/info/refs?service=git-upload-pack", keyOwner)
	if resp.StatusCode != http.StatusServiceUnavailable || resp.Header.Get("Retry-After") != "5" {
		t.Errorf("status = %d, Retry-After = %q, want 503 and 5", resp.StatusCode, resp.Header.Get("Retry-After"))
	}
	if !strings.Contains(body, "busy") {
		t.Errorf("body = %q", body)
	}
}

func TestGit_ServiceFailuresAreNotSentToTheClient(t *testing.T) {
	t.Run("before git answered", func(t *testing.T) {
		env := newStubEnv(t, &stubGitService{serve: func(gitmirror.ServeRequest) error {
			return errors.New("git upload-pack: exit status 128: fatal: SECRET stderr")
		}})
		resp, body := env.get("/info/refs?service=git-upload-pack", keyOwner)
		if resp.StatusCode != http.StatusInternalServerError || strings.Contains(body, "SECRET") {
			t.Errorf("status = %d, body = %q, want 500 without git's stderr", resp.StatusCode, body)
		}
	})
	t.Run("after git started writing", func(t *testing.T) {
		var out io.Writer
		svc := &stubGitService{}
		svc.serve = func(req gitmirror.ServeRequest) error {
			out = req.Out
			_, _ = out.Write([]byte("partial"))
			return errors.New("git died: SECRET stderr")
		}
		env := newStubEnv(t, svc)
		resp, body := env.post("/git-upload-pack", keyOwner, strings.NewReader("0000"), nil)
		if resp.StatusCode != http.StatusOK || strings.Contains(body, "SECRET") || body != "partial" {
			t.Errorf("status = %d, body = %q, want the 200 already sent and no stderr", resp.StatusCode, body)
		}
	})
	t.Run("a dependency failure in Open", func(t *testing.T) {
		env := newStubEnv(t, &stubGitService{open: errors.New("loading mirror status: SECRET dsn")})
		resp, body := env.get("/info/refs?service=git-upload-pack", keyOwner)
		if resp.StatusCode != http.StatusInternalServerError || strings.Contains(body, "SECRET") {
			t.Errorf("status = %d, body = %q, want 500 without the cause", resp.StatusCode, body)
		}
	})
}

func TestGit_ProtocolHeaderDecidesBothTogether(t *testing.T) {
	const serviceLine = "001e# service=git-upload-pack\n0000"
	tests := []struct {
		name        string
		header      string
		wantEnv     string // what reaches git as the Git-Protocol
		wantService bool   // the advertisement starts with the # service line
	}{
		{"no header", "", "", true},
		{"version 2", "version=2", "version=2", false},
		{"version 2 or 1", "version=2:version=1", "version=2:version=1", false},
		{"version 1", "version=1", "version=1", true},
		{"version 2 listed after version 1", "version=1:version=2", "version=1:version=2", false},
		{"a version that merely starts with 2", "version=22", "version=22", true},
		{"a key that merely ends in version", "xversion=2", "xversion=2", true},
		{"version 2 as the value of another key", "x=version=2", "x=version=2", true},
		{"version 2 beside something git would drop", "version=2 extra", "", true},
		{"version 2 in capitals", "VERSION=2", "", true},
		{"version 2 too long", "version=2" + strings.Repeat(":a", 40), "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := &stubGitService{serve: func(req gitmirror.ServeRequest) error {
				_, err := req.Out.Write([]byte("0008ADV\n"))
				return err
			}}
			env := newStubEnv(t, svc)
			hdr := map[string]string{}
			if tt.header != "" {
				hdr["Git-Protocol"] = tt.header
			}
			env.do(rawReq{method: "GET", path: env.repoPath("demo.git", "/info/refs?service=git-upload-pack"), key: keyOwner, header: hdr})
			if svc.lastServe.Protocol != tt.wantEnv {
				t.Errorf("git was handed Protocol %q, want %q", svc.lastServe.Protocol, tt.wantEnv)
			}
			body, _ := env.taps.last()
			if got := strings.HasPrefix(body, serviceLine); got != tt.wantService {
				t.Errorf("advertisement %q: service line present = %v, want %v", body, got, tt.wantService)
			}
		})
	}
}

func TestGit_ProtocolReachesUploadPackOnly(t *testing.T) {
	svc := &stubGitService{}
	env := newStubEnv(t, svc)
	hdr := map[string]string{"Git-Protocol": "version=2"}

	env.do(rawReq{method: "GET", path: env.repoPath("demo.git", "/info/refs?service=git-upload-pack"), key: keyOwner, header: hdr})
	if svc.lastServe.Protocol != "version=2" || !svc.lastServe.AdvertiseRefs {
		t.Errorf("upload-pack advertisement: %+v", svc.lastServe)
	}
	env.do(rawReq{method: "GET", path: env.repoPath("demo.git", "/info/refs?service=git-receive-pack"), key: keyOwner, header: hdr})
	if svc.lastServe.Protocol != "" || svc.lastServe.Service != gitmirror.ServiceReceivePack {
		t.Errorf("receive-pack advertisement: %+v", svc.lastServe)
	}
}

func TestGit_RateLimit(t *testing.T) {
	t.Run("failed credentials count", func(t *testing.T) {
		env := newGitTestServer(t, func(c *gitEnvConfig) { c.failBurst = 3 })
		var got []int
		for range 4 {
			resp, _ := env.get("/info/refs?service=git-upload-pack", "wvk_nope")
			got = append(got, resp.StatusCode)
		}
		if want := []int{401, 401, 401, 429}; !equalInts(got, want) {
			t.Fatalf("statuses = %v, want %v", got, want)
		}
		resp, body := env.get("/info/refs?service=git-upload-pack", keyOwner)
		if resp.StatusCode != http.StatusTooManyRequests {
			t.Errorf("a good key from the blocked address = %d (%q), want 429", resp.StatusCode, body)
		}
		if !strings.Contains(body, "too many failed attempts") {
			t.Errorf("body = %q", body)
		}
		if got := resp.Header.Get("Retry-After"); got != "60" {
			t.Errorf("Retry-After = %q, want 60", got)
		}
	})
	t.Run("requests with no credentials do not", func(t *testing.T) {
		env := newGitTestServer(t, func(c *gitEnvConfig) { c.failBurst = 3 })
		for i := range 10 {
			resp, _ := env.get("/info/refs?service=git-upload-pack", "")
			if resp.StatusCode != http.StatusUnauthorized {
				t.Fatalf("request %d = %d, want 401", i+1, resp.StatusCode)
			}
		}
		if resp, _ := env.get("/info/refs?service=git-upload-pack", keyOwner); resp.StatusCode != http.StatusOK {
			t.Errorf("a good key after ten anonymous requests = %d, want 200", resp.StatusCode)
		}
	})
}

// concurrentGets sends n info/refs requests with the key at once, counts the
// 429s in limited as they arrive, and returns a func that waits for them all
// and tallies their statuses.
func concurrentGets(t *testing.T, env *gitEnv, n int, key string, limited *atomic.Int32) func() map[int]int {
	t.Helper()
	url := env.srv.URL + env.repoPath("demo.git", "/info/refs?service=git-upload-pack")
	auth := "Basic " + base64.StdEncoding.EncodeToString([]byte("x:"+key))
	statuses := make(chan int, n)
	var wg sync.WaitGroup
	for range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			req, err := http.NewRequest(http.MethodGet, url, nil)
			if err != nil {
				t.Error(err)
				return
			}
			req.Header.Set("Authorization", auth)
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Error(err)
				return
			}
			_, _ = io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			if resp.StatusCode == http.StatusTooManyRequests {
				limited.Add(1)
			}
			statuses <- resp.StatusCode
		}()
	}
	return func() map[int]int {
		wg.Wait()
		close(statuses)
		count := map[int]int{}
		for st := range statuses {
			count[st]++
		}
		return count
	}
}

// gatedCheck is a credential check that holds every caller until release is
// closed and records how many were inside it at once.
type gatedCheck struct {
	release      chan struct{}
	inside, most atomic.Int32
	calls        atomic.Int32
}

func (g *gatedCheck) enter() {
	g.calls.Add(1)
	now := g.inside.Add(1)
	for {
		m := g.most.Load()
		if now <= m || g.most.CompareAndSwap(m, now) {
			break
		}
	}
	<-g.release
	g.inside.Add(-1)
}

// Credentials checked at the same time share the burst: n bad keys sent
// together from one address get at most burst checks between them. The fake's
// check holds the requests that reach it until all n are in the handler (or
// refused), so none records its failure before the others are counted; the
// rest wait for a check to end and then find the tokens spent.
func TestGit_RateLimit_ConcurrentBadKeys(t *testing.T) {
	const burst, n = 3, 12
	gate := &gatedCheck{release: make(chan struct{})}
	svc := &stubGitService{auth: func(string) (*model.AuthInfo, error) {
		gate.enter()
		return nil, &service.GitError{Status: http.StatusUnauthorized, Message: "authentication required", Challenge: true, BadKey: true}
	}}
	repo := &model.SourceRepo{ID: uuid.New(), Name: "demo"}
	env := startGitRouter(t, svc, middleware.NewFailureLimiter(0.0001, burst, nil), GitHandlerOptions{}, repo, "", "")

	var limited atomic.Int32
	wait := concurrentGets(t, env, n, "wvk_nope", &limited)
	waitFor(t, "the burst to be inside the check and every request in the handler or refused", func() bool {
		return gate.calls.Load() >= burst && env.inflight.Load()+limited.Load() == n
	})
	close(gate.release)
	count := wait()

	if got := gate.calls.Load(); got > burst {
		t.Errorf("%d credentials checked, want at most the burst of %d", got, burst)
	}
	if got := int(gate.calls.Load()); count[http.StatusUnauthorized] != got || count[http.StatusTooManyRequests] != n-got {
		t.Errorf("statuses = %v, want %d of 401 and the rest 429", count, got)
	}
}

// Good keys are not refused for arriving together: a token held by a check
// in flight is not spent, so the requests past the burst wait for one and
// are all served, burst at a time.
func TestGit_RateLimit_ConcurrentGoodKeysAreAllServed(t *testing.T) {
	const burst, n = 2, 8
	gate := &gatedCheck{release: make(chan struct{})}
	svc := &stubGitService{auth: func(string) (*model.AuthInfo, error) {
		gate.enter()
		return &model.AuthInfo{UserID: uuid.New()}, nil
	}}
	repo := &model.SourceRepo{ID: uuid.New(), Name: "demo"}
	env := startGitRouter(t, svc, middleware.NewFailureLimiter(0.0001, burst, nil), GitHandlerOptions{}, repo, "", "")

	var limited atomic.Int32
	wait := concurrentGets(t, env, n, keyOwner, &limited)
	waitFor(t, "the burst to be inside the check and every request in the handler or refused", func() bool {
		return gate.inside.Load() == burst && env.inflight.Load()+limited.Load() == n
	})
	close(gate.release)
	count := wait()

	if count[http.StatusOK] != n {
		t.Errorf("statuses = %v, want all %d answered 200", count, n)
	}
	if got := gate.most.Load(); got > burst {
		t.Errorf("%d checks ran at once, want at most the burst of %d", got, burst)
	}
}

// What is not a guessed key does not count: a key lookup that failed answers
// 503 and a header that holds no credential answers 401, and neither spends
// the address's one token, so the good key after them is served.
func TestGit_RateLimit_OnlyRefusedKeysCount(t *testing.T) {
	const upload = "/info/refs?service=git-upload-pack"
	t.Run("a failed key lookup", func(t *testing.T) {
		env := newGitTestServer(t, func(c *gitEnvConfig) { c.failBurst = 1 })
		for i := range 3 {
			resp, body := env.get(upload, keyLookupFails)
			if resp.StatusCode != http.StatusServiceUnavailable || body != "Weaver could not check the API key, try again\n" {
				t.Fatalf("request %d = %d %q, want 503 and the plain-text message", i+1, resp.StatusCode, body)
			}
			if got := resp.Header.Get("Content-Type"); got != "text/plain; charset=utf-8" {
				t.Errorf("Content-Type = %q, want plain text", got)
			}
			if got := resp.Header.Get("WWW-Authenticate"); got != "" {
				t.Errorf("WWW-Authenticate = %q on an outage, want none: the key may be good", got)
			}
		}
		if resp, body := env.get(upload, keyOwner); resp.StatusCode != http.StatusOK {
			t.Errorf("a good key after three failed lookups = %d (%q), want 200", resp.StatusCode, body)
		}
	})
	t.Run("a malformed Basic header", func(t *testing.T) {
		env := newGitTestServer(t, func(c *gitEnvConfig) { c.failBurst = 1 })
		for i, h := range []string{"Basic !!!", "Basic ", "Basic " + base64.StdEncoding.EncodeToString([]byte("nocolon"))} {
			resp, _ := env.do(rawReq{method: http.MethodGet, path: env.repoPath("demo.git", upload), header: map[string]string{"Authorization": h}})
			if resp.StatusCode != http.StatusUnauthorized || resp.Header.Get("WWW-Authenticate") != `Basic realm="Weaver"` {
				t.Fatalf("header %d = %d, WWW-Authenticate %q; want 401 with the challenge", i+1, resp.StatusCode, resp.Header.Get("WWW-Authenticate"))
			}
		}
		if resp, body := env.get(upload, keyOwner); resp.StatusCode != http.StatusOK {
			t.Errorf("a good key after three malformed headers = %d (%q), want 200", resp.StatusCode, body)
		}
	})
}

func equalInts(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestGit_ClientGone(t *testing.T) {
	// A fake git that hangs while the marker exists stands in for a clone
	// of a big repository over a slow link; with the marker gone it is the
	// real git. One slot, so a leaked slot answers the next request 503.
	dir := t.TempDir()
	marker, started := filepath.Join(dir, "hang"), filepath.Join(dir, "started")
	if err := os.WriteFile(marker, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	env := newGitTestServer(t, func(c *gitEnvConfig) {
		c.maxConcurrent = 1
		c.gitPath = fakeGit(t, `if [ -e `+marker+` ]; then : > `+started+`; exec sleep 60; fi
exec git "$@"`)
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, env.srv.URL+env.repoPath("demo.git", "/info/refs?service=git-upload-pack"), nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte("x:"+keyOwner)))
	done := make(chan struct{})
	go func() {
		defer close(done)
		if resp, err := http.DefaultClient.Do(req); err == nil {
			resp.Body.Close()
		}
	}()
	waitFor(t, "git to start", func() bool { _, err := os.Stat(started); return err == nil })

	cancel()
	<-done
	waitFor(t, "the handler to return", func() bool { return env.inflight.Load() == 0 })

	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}
	resp, body := env.get("/info/refs?service=git-upload-pack", keyOwner)
	if resp.StatusCode != http.StatusOK {
		t.Errorf("the request after the client left = %d (%q), want 200: the slot did not free", resp.StatusCode, body)
	}
}

func TestGit_ResponseHeaders(t *testing.T) {
	env := newGitTestServer(t)
	resp, _ := env.post("/git-upload-pack", keyOwner, strings.NewReader("0000"), nil)
	if got := resp.Header.Get("Content-Type"); got != "application/x-git-upload-pack-result" {
		t.Errorf("upload POST Content-Type = %q", got)
	}
	if got := resp.Header.Get("Cache-Control"); got != "no-cache" {
		t.Errorf("upload POST Cache-Control = %q", got)
	}

	resp, _ = env.get("/info/refs?service=git-upload-pack", keyOwner)
	if got := resp.Header.Get("Content-Type"); got != "application/x-git-upload-pack-advertisement" {
		t.Errorf("advertisement Content-Type = %q", got)
	}
	if got := resp.Header.Get("Cache-Control"); got != "no-cache" {
		t.Errorf("advertisement Cache-Control = %q", got)
	}

	resp, _ = env.get("/info/refs?service=git-receive-pack", keyOwner)
	if got := resp.Header.Get("Content-Type"); got != "application/x-git-receive-pack-advertisement" {
		t.Errorf("receive-pack advertisement Content-Type = %q", got)
	}
}

// deadlineWriter is a response writer whose connection refuses deadlines
// with err.
type deadlineWriter struct {
	http.ResponseWriter
	err error
}

func (d deadlineWriter) SetReadDeadline(time.Time) error  { return d.err }
func (d deadlineWriter) SetWriteDeadline(time.Time) error { return d.err }

// A deadline that cannot be set because the client hung up is routine and
// logged at debug; any other failure is a warning.
func TestSetConnDeadlines_LogLevel(t *testing.T) {
	gone, cancelGone := context.WithCancel(context.Background())
	cancelGone()
	closed := &net.OpError{Op: "set", Net: "tcp", Err: net.ErrClosed}
	tests := []struct {
		name string
		ctx  context.Context
		err  error
		want string // the level of both lines; "" = nothing logged
	}{
		{"another failure", context.Background(), errors.New("boom"), "warn"},
		{"a closed connection", context.Background(), closed, "debug"},
		{"the request's context is done", gone, errors.New("boom"), "debug"},
		{"not supported", context.Background(), http.ErrNotSupported, ""},
		{"no failure", context.Background(), nil, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			ctx := zerolog.New(&buf).WithContext(tt.ctx)
			rc := http.NewResponseController(deadlineWriter{ResponseWriter: httptest.NewRecorder(), err: tt.err})
			setConnDeadlines(ctx, rc, time.Now())
			lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
			if tt.want == "" {
				if buf.Len() != 0 {
					t.Errorf("logged %q, want nothing", buf.String())
				}
				return
			}
			if len(lines) != 2 {
				t.Fatalf("logged %d lines, want one per deadline: %q", len(lines), buf.String())
			}
			for _, l := range lines {
				if !strings.Contains(l, `"level":"`+tt.want+`"`) {
					t.Errorf("line %s, want level %s", l, tt.want)
				}
			}
		})
	}
}

func TestStopStreams_WaitsForACallInFlight(t *testing.T) {
	var g guard
	g.mu.Lock() // a Read blocked on a client that stopped sending
	unblocked, restored := make(chan struct{}), make(chan struct{})
	go func() {
		<-unblocked
		g.mu.Unlock() // the deadline in the past ends the Read
	}()
	done := make(chan struct{})
	go func() {
		defer close(done)
		stopStreams(func() { close(unblocked) }, func() { close(restored) }, &g)
	}()
	<-done
	select {
	case <-restored:
	default:
		t.Fatal("stopStreams returned before restoring the deadlines")
	}
	if !g.closed.Load() {
		t.Error("the stream is not closed")
	}
}

func TestGitBody_ClosedStreamsFail(t *testing.T) {
	body := &cappedBody{r: strings.NewReader("x")}
	stopStreams(func() {}, func() {}, &body.guard)
	if _, err := body.Read(make([]byte, 1)); !errors.Is(err, errGitStreamClosed) {
		t.Errorf("Read after stop = %v, want errGitStreamClosed", err)
	}
	out := &gitResponse{w: httptest.NewRecorder()}
	stopStreams(func() {}, func() {}, &out.guard)
	if _, err := out.Write([]byte("x")); !errors.Is(err, errGitStreamClosed) {
		t.Errorf("Write after stop = %v, want errGitStreamClosed", err)
	}
}

// A protocol v0 upload-pack answers (ACK ... common) while it is still reading
// the client's haves, so the response starts before the request body ends.
// The fake git writes a line before it reads anything, then counts its stdin.
// net/http drains an unread body at the first write unless the handler asked
// for full duplex, and only the part under 256 KiB, so the body is sized to
// leave that much unread once the pipe to git has filled.
func TestGit_ResponseBeforeTheBodyEnds(t *testing.T) {
	env := newGitTestServer(t, func(c *gitEnvConfig) {
		c.uploadMax = 4 << 20
		c.gitPath = fakeGit(t, `echo first
sleep 0.2
n=$(wc -c | tr -d ' ')
echo "read $n"`)
	})
	const size = 300 << 10
	resp, body := env.post("/git-upload-pack", keyOwner, bytes.NewReader(bytes.Repeat([]byte("x"), size)), nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d (%q), want 200", resp.StatusCode, body)
	}
	if want := "first\nread " + strconv.Itoa(size) + "\n"; body != want {
		t.Errorf("body = %q, want %q: git did not read the whole request", body, want)
	}
}

// A client that sends part of a body and stalls, the request still open,
// must not hold the connection past the request's deadline, whatever git did.
// The stub's Serve reads what was sent and returns only once a reader is
// blocked on the rest, as exec's stdin goroutine is when git exits early and a
// child keeps the pipe. The handler must cut that read off with a deadline
// and return.
//
// With 100 KiB promised, net/http then drains the unread body, which needs a
// deadline to give up. With 1 MiB promised it closes the connection instead,
// and the request's timeout is a minute, so only the deadline the handler sets
// to end a read in flight gets the connection back in time.
func TestGit_StalledBodyDoesNotHoldTheConnection(t *testing.T) {
	tests := []struct {
		name     string
		timeout  time.Duration
		promised int
	}{
		{"the unread body is drained", time.Second, 100 << 10},
		{"a read in flight is cut off", time.Minute, 1 << 20},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			readErr := make(chan error, 1)
			svc := &stubGitService{serve: func(req gitmirror.ServeRequest) error {
				if _, err := io.ReadFull(req.In, make([]byte, 10)); err != nil {
					return err
				}
				go func() {
					_, err := io.Copy(io.Discard, req.In)
					readErr <- err
				}()
				// The stream's lock is held only inside a read, so once it is
				// taken the reader is blocked on the stalled body.
				body := req.In.(*cappedBody)
				for body.mu.TryLock() {
					body.mu.Unlock()
					time.Sleep(time.Millisecond)
				}
				return nil
			}}
			repo := &model.SourceRepo{ID: uuid.New(), Name: "demo"}
			env := startGitRouter(t, svc, middleware.NewFailureLimiter(1, 5, nil),
				GitHandlerOptions{Timeout: tt.timeout, UploadMaxBytes: 4 << 20}, repo, "", "")

			conn, err := net.Dial("tcp", strings.TrimPrefix(env.srv.URL, "http://"))
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			auth := base64.StdEncoding.EncodeToString([]byte("x:" + keyOwner))
			fmt.Fprintf(conn, "POST %s HTTP/1.1\r\nHost: x\r\nAuthorization: Basic %s\r\nContent-Type: application/x-git-upload-pack-request\r\nContent-Length: %d\r\n\r\n0123456789",
				env.repoPath("demo.git", "/git-upload-pack"), auth, tt.promised)

			// Serve wrote nothing, so the response goes out when the handler
			// returns; the connection is the server's again only when nothing
			// waits on the body any more.
			start := time.Now()
			_ = conn.SetReadDeadline(start.Add(8 * time.Second))
			if _, err := http.ReadResponse(bufio.NewReader(conn), nil); err != nil {
				t.Fatalf("no response: %v", err)
			}
			for env.released.Load() == 0 {
				if time.Since(start) > 5*time.Second {
					t.Fatalf("the server still held the connection %v after the response (the handler's timeout is %v)", time.Since(start), tt.timeout)
				}
				time.Sleep(20 * time.Millisecond)
			}
			select {
			case err := <-readErr:
				if !errors.Is(err, os.ErrDeadlineExceeded) {
					t.Errorf("the blocked read ended with %v, want a deadline", err)
				}
			case <-time.After(5 * time.Second):
				t.Error("the blocked read never ended")
			}
		})
	}
}
