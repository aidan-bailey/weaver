//go:build linux

package codeintel

import (
	"bufio"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/google/uuid"
)

// api serves the fixture's Handler over a real listener.
type api struct {
	t   *testing.T
	f   *supFixture
	srv *httptest.Server
}

func newAPI(t *testing.T, f *supFixture) *api {
	t.Helper()
	srv := httptest.NewServer(f.sup.Handler())
	t.Cleanup(srv.Close)
	return &api{t: t, f: f, srv: srv}
}

// do sends a request with the given Authorization header ("" sends none) and
// returns the response with its body read.
func (a *api) do(method, path, auth, body string) (*http.Response, string) {
	a.t.Helper()
	req, err := http.NewRequest(method, a.srv.URL+path, strings.NewReader(body))
	check(a.t, err)
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	resp, err := http.DefaultClient.Do(req)
	check(a.t, err)
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	check(a.t, err)
	return resp, string(b)
}

const bearer = "Bearer secret"

func (a *api) get(path string) (*http.Response, string) { return a.do("GET", path, bearer, "") }

const initializeBody = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`

func TestHandler_Auth(t *testing.T) {
	f := newSupFixture(t, allowedConfig())
	r, _ := f.addGoRepo("example")
	f.wantReady(r.id)
	a := newAPI(t, f)

	paths := []string{"/status", "/repos/" + r.id.String() + "/mcp", "/nothing", "/repos/not-a-uuid/mcp"}
	headers := map[string]string{
		"no header":           "",
		"wrong token":         "Bearer wrong",
		"token of other case": "Bearer SECRET",
		"no scheme":           "secret",
		"empty token":         "Bearer ",
		"a prefix":            "Bearer secre",
		"a longer token":      "Bearer secretsecret",
		// The scheme is matched case-sensitively; the API always sends "Bearer".
		"lowercase scheme": "bearer secret",
	}
	for _, path := range paths {
		for name, auth := range headers {
			t.Run(path+" "+name, func(t *testing.T) {
				resp, body := a.do("POST", path, auth, initializeBody)
				wantEqual(t, "status", resp.StatusCode, http.StatusUnauthorized)
				wantEqual(t, "WWW-Authenticate", resp.Header.Get("WWW-Authenticate"), "Bearer")
				wantEqual(t, "content type", resp.Header.Get("Content-Type"), "application/json")
				wantEqual(t, "body", body, `{"error":"unauthorized"}`+"\n")
			})
		}
	}
	resp, _ := a.get("/status")
	wantEqual(t, "status with the token", resp.StatusCode, http.StatusOK)
	resp, _ = a.do("GET", "/health", "", "")
	wantEqual(t, "health without a token", resp.StatusCode, http.StatusOK)
}

func TestHandler_NoConfiguredTokenAcceptsNothing(t *testing.T) {
	f := newSupFixture(t, allowedConfig())
	f.cfg.Token = ""
	f.sup = f.newSupervisor()
	a := newAPI(t, f)
	for _, auth := range []string{"", "Bearer ", "Bearer x"} {
		resp, _ := a.do("GET", "/status", auth, "")
		wantEqual(t, "status for "+auth, resp.StatusCode, http.StatusUnauthorized)
	}
}

func TestHandler_Health(t *testing.T) {
	f := newSupFixture(t, allowedConfig())
	a := newAPI(t, f)

	resp, body := a.do("GET", "/health", "", "")
	wantEqual(t, "status before the first pass", resp.StatusCode, http.StatusServiceUnavailable)
	wantEqual(t, "body", body, `{"error":"starting"}`+"\n")

	f.reconcile()
	resp, body = a.do("GET", "/health", "", "")
	wantEqual(t, "status after the first pass", resp.StatusCode, http.StatusOK)
	wantEqual(t, "body", body, `{"status":"ok"}`+"\n")
}

func TestHandler_Status(t *testing.T) {
	f := newSupFixture(t, allowedConfig())
	a := newAPI(t, f)

	_, body := a.get("/status")
	wantEqual(t, "empty", body, `{"repositories":[]}`+"\n")

	r, commit := f.addGoRepo("example")
	empty := f.addRepo("empty")
	f.wantReady(r.id)
	resp, body := a.get("/status")
	wantEqual(t, "status", resp.StatusCode, http.StatusOK)
	wantEqual(t, "content type", resp.Header.Get("Content-Type"), "application/json")

	var got struct {
		Repositories []map[string]any `json:"repositories"`
	}
	check(t, json.Unmarshal([]byte(body), &got))
	wantEqual(t, "repositories", len(got.Repositories), 2)
	byID := map[string]map[string]any{}
	for _, repo := range got.Repositories {
		byID[repo["id"].(string)] = repo
	}
	repo := byID[r.id.String()]
	for key, want := range map[string]any{
		"name": "example", "state": "ready", "branch": "main", "commit": commit, "error": "",
		"languages": []any{"go"}, "languages_dropped": []any{},
		"dependencies": map[string]any{"go": "ok", "node": "skipped", "python": "skipped"},
	} {
		wantEqual(t, key, repo[key], want)
	}
	if rss, _ := repo["rss_bytes"].(float64); rss <= 0 {
		t.Errorf("rss_bytes = %v for a ready instance", repo["rss_bytes"])
	}
	since, err := time.Parse(time.RFC3339, repo["since"].(string))
	check(t, err)
	if !since.Equal(f.clock) || !strings.HasSuffix(repo["since"].(string), "Z") {
		t.Errorf("since = %v, want %v in UTC", repo["since"], f.clock)
	}
	if len(repo) != 11 {
		t.Errorf("%d fields: %v", len(repo), repo)
	}

	// A repository with nothing to show still has arrays and an object, never null.
	idle := byID[empty.id.String()]
	wantEqual(t, "idle languages", idle["languages"], []any{})
	wantEqual(t, "idle languages_dropped", idle["languages_dropped"], []any{})
	wantEqual(t, "idle dependencies", idle["dependencies"], map[string]any{})
	wantEqual(t, "idle rss_bytes", idle["rss_bytes"], float64(0))

	resp, _ = a.do("POST", "/status", bearer, "")
	wantEqual(t, "POST /status", resp.StatusCode, http.StatusMethodNotAllowed)
}

func TestHandler_StatusIsSortedByID(t *testing.T) {
	f := newSupFixture(t, allowedConfig())
	for range 4 {
		f.addRepo("r")
	}
	f.reconcile()
	var ids []string
	for _, s := range f.sup.Status() {
		ids = append(ids, s.ID.String())
	}
	if len(ids) != 4 || !isSorted(ids) {
		t.Errorf("ids not sorted: %v", ids)
	}
}

func isSorted(s []string) bool {
	for i := 1; i < len(s); i++ {
		if s[i] < s[i-1] {
			return false
		}
	}
	return true
}

func TestHandler_ProxyPaths(t *testing.T) {
	f := newSupFixture(t, allowedConfig())
	r, commit := f.addGoRepo("example")
	f.wantReady(r.id)
	a := newAPI(t, f)
	id := r.id.String()

	resp, body := a.do("POST", "/repos/"+id+"/mcp", bearer, initializeBody)
	wantEqual(t, "status", resp.StatusCode, http.StatusOK)
	wantEqual(t, "X-Weaver-Commit", resp.Header.Get("X-Weaver-Commit"), commit)
	if !strings.Contains(body, "fakeserena") {
		t.Errorf("the instance did not answer: %s", body)
	}

	notFound := map[string]string{
		"unlisted":          "/repos/" + uuid.NewString() + "/mcp",
		"not a uuid":        "/repos/not-a-uuid/mcp",
		"uppercase uuid":    "/repos/" + strings.ToUpper(id) + "/mcp",
		"another path":      "/repos/" + id + "/other",
		"a longer path":     "/repos/" + id + "/mcp/more",
		"a trailing slash":  "/repos/" + id + "/mcp/",
		"no path":           "/repos/" + id,
		"no id":             "/repos/",
		"the instance root": "/repos/" + id + "/",
	}
	for name, path := range notFound {
		t.Run(name, func(t *testing.T) {
			resp, body := a.do("POST", path, bearer, initializeBody)
			wantEqual(t, "status", resp.StatusCode, http.StatusNotFound)
			if !strings.Contains(body, `"error"`) {
				t.Errorf("body = %q", body)
			}
		})
	}
}

func TestHandler_ProxyNotReady(t *testing.T) {
	f := newSupFixture(t, allowedConfig())
	empty := f.addRepo("empty") // no commit: preparing
	rust := f.addRepo("rust")
	rust.commit(map[string]string{"a.rs": "fn main() {}\n"})
	f.reconcile()
	a := newAPI(t, f)

	for name, tc := range map[string]struct {
		id   uuid.UUID
		want string
	}{"preparing": {empty.id, "preparing"}, "unsupported": {rust.id, "unsupported"}} {
		t.Run(name, func(t *testing.T) {
			resp, body := a.do("POST", "/repos/"+tc.id.String()+"/mcp", bearer, initializeBody)
			wantEqual(t, "status", resp.StatusCode, http.StatusServiceUnavailable)
			wantEqual(t, "body", body, `{"error":"`+tc.want+`"}`+"\n")
			wantEqual(t, "Retry-After", resp.Header.Get("Retry-After"), "10")
		})
	}
}

// An instance that has died is not forwarded to, even before a pass has
// noticed: its port may be another instance's by then.
func TestHandler_ProxyNeverForwardsToAnExitedInstance(t *testing.T) {
	f := newSupFixture(t, allowedConfig())
	r, _ := f.addGoRepo("example")
	f.wantReady(r.id)
	a := newAPI(t, f)
	inst := f.instance(r.id)
	check(t, syscall.Kill(runningCopies(f.fakeBin)[0], syscall.SIGKILL))
	waitDone(t, inst)

	resp, body := a.do("POST", "/repos/"+r.id.String()+"/mcp", bearer, initializeBody)
	wantEqual(t, "status", resp.StatusCode, http.StatusServiceUnavailable)
	wantEqual(t, "body", body, `{"error":"error"}`+"\n")
	wantEqual(t, "Retry-After", resp.Header.Get("Retry-After"), "10")
}

// inject registers a ready repository whose "instance" is a server the test
// controls, and returns its id.
func injectUpstream(f *supFixture, port int, commit string) uuid.UUID {
	id := uuid.New()
	// The stand-in has no process to stop: forget it before the supervisor's
	// cleanup stops its instances.
	f.t.Cleanup(func() {
		f.sup.mu.Lock()
		defer f.sup.mu.Unlock()
		delete(f.sup.repos, id)
	})
	f.sup.mu.Lock()
	defer f.sup.mu.Unlock()
	f.sup.repos[id] = &repoState{
		id: id, name: "stub", state: stateReady, commit: commit,
		inst: &Instance{port: port, done: make(chan struct{})},
	}
	return id
}

func portOf(t *testing.T, rawURL string) int {
	t.Helper()
	u, err := url.Parse(rawURL)
	check(t, err)
	p, err := strconv.Atoi(u.Port())
	check(t, err)
	return p
}

func TestHandler_ProxyForwardsAsDescribed(t *testing.T) {
	type seen struct {
		method, path, query, host, auth, session, body string
	}
	got := make(chan seen, 1)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got <- seen{r.Method, r.URL.Path, r.URL.RawQuery, r.Host, r.Header.Get("Authorization"), r.Header.Get("Mcp-Session-Id"), string(b)}
		w.Header().Set("Mcp-Session-Id", "from-upstream")
		w.WriteHeader(http.StatusAccepted)
	}))
	defer upstream.Close()
	f := newSupFixture(t, allowedConfig())
	port := portOf(t, upstream.URL)
	id := injectUpstream(f, port, "abc123")
	a := newAPI(t, f)

	for _, method := range []string{"POST", "GET", "DELETE"} {
		req, err := http.NewRequest(method, a.srv.URL+"/repos/"+id.String()+"/mcp?x=1", strings.NewReader("payload"))
		check(t, err)
		req.Header.Set("Authorization", bearer)
		req.Header.Set("Mcp-Session-Id", "client-session")
		resp, err := http.DefaultClient.Do(req)
		check(t, err)
		resp.Body.Close()

		s := <-got
		wantEqual(t, method+" status", resp.StatusCode, http.StatusAccepted)
		wantEqual(t, method+" upstream method", s.method, method)
		wantEqual(t, method+" upstream path", s.path, "/mcp")
		wantEqual(t, method+" upstream query", s.query, "x=1")
		wantEqual(t, method+" upstream host", s.host, "127.0.0.1:"+strconv.Itoa(port))
		wantEqual(t, method+" upstream Authorization", s.auth, "")
		wantEqual(t, method+" upstream session", s.session, "client-session")
		wantEqual(t, method+" upstream body", s.body, "payload")
		wantEqual(t, method+" commit header", resp.Header.Get("X-Weaver-Commit"), "abc123")
		wantEqual(t, method+" session header back", resp.Header.Get("Mcp-Session-Id"), "from-upstream")
	}
}

func TestHandler_ProxyStreams(t *testing.T) {
	release := make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "data: one\n\n")
		w.(http.Flusher).Flush()
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		_, _ = io.WriteString(w, "data: two\n\n")
	}))
	defer upstream.Close()
	f := newSupFixture(t, allowedConfig())
	id := injectUpstream(f, portOf(t, upstream.URL), "abc123")
	a := newAPI(t, f)

	req, err := http.NewRequest("GET", a.srv.URL+"/repos/"+id.String()+"/mcp", nil)
	check(t, err)
	req.Header.Set("Authorization", bearer)
	req.Header.Set("Accept", "text/event-stream")
	resp, err := http.DefaultClient.Do(req)
	check(t, err)
	defer resp.Body.Close()
	wantEqual(t, "content type", resp.Header.Get("Content-Type"), "text/event-stream")
	wantEqual(t, "commit header", resp.Header.Get("X-Weaver-Commit"), "abc123")

	// The first event arrives while the upstream is still holding the second.
	lines := make(chan string, 8)
	go func() {
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
			lines <- sc.Text()
		}
		close(lines)
	}()
	next := func() string {
		select {
		case l := <-lines:
			return l
		case <-time.After(10 * time.Second):
			t.Fatal("the stream did not deliver a chunk: the proxy buffers")
			return ""
		}
	}
	wantEqual(t, "first chunk", next(), "data: one")
	close(release)
	for l := next(); l != "data: two"; l = next() {
		if l != "" {
			t.Fatalf("unexpected line %q", l)
		}
	}
}

func TestHandler_ProxyAnswers502WhenTheInstanceIsGone(t *testing.T) {
	upstream := httptest.NewServer(http.NotFoundHandler())
	port := portOf(t, upstream.URL)
	upstream.Close()
	f := newSupFixture(t, allowedConfig())
	id := injectUpstream(f, port, "abc123")
	a := newAPI(t, f)

	resp, body := a.do("POST", "/repos/"+id.String()+"/mcp", bearer, initializeBody)
	wantEqual(t, "status", resp.StatusCode, http.StatusBadGateway)
	wantEqual(t, "content type", resp.Header.Get("Content-Type"), "application/json")
	var e map[string]string
	check(t, json.Unmarshal([]byte(body), &e))
	if e["error"] == "" {
		t.Errorf("body = %q", body)
	}
}

// An instance that stops between the lookup and the call is a repository that
// is not ready, as at the lookup itself, not a gateway failure: the caller
// retries.
func TestHandler_ProxyAnswers503WhenTheInstanceStopsDuringTheCall(t *testing.T) {
	f := newSupFixture(t, allowedConfig())
	var id uuid.UUID
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// What stopInstance does before it stops the process, then the process going.
		f.sup.update(func() { f.sup.repos[id].state = statePreparing })
		conn, _, err := w.(http.Hijacker).Hijack()
		if err == nil {
			conn.Close()
		}
	}))
	t.Cleanup(upstream.Close)
	id = injectUpstream(f, portOf(t, upstream.URL), "abc123")
	a := newAPI(t, f)

	resp, body := a.do("POST", "/repos/"+id.String()+"/mcp", bearer, initializeBody)
	wantEqual(t, "status", resp.StatusCode, http.StatusServiceUnavailable)
	wantEqual(t, "body", body, `{"error":"preparing"}`+"\n")
	wantEqual(t, "Retry-After", resp.Header.Get("Retry-After"), "10")
}

// proxyFailure answers from the repository's record at the moment of the
// failure: 502 only when the instance that refused is still the one served.
func TestProxyFailure(t *testing.T) {
	for name, tc := range map[string]struct {
		change     func(f *supFixture, id uuid.UUID)
		portOffset int
		status     int
		retryAfter string
		body       string
	}{
		"the instance is still served": {status: http.StatusBadGateway},
		"the repository left ready": {status: http.StatusServiceUnavailable, retryAfter: "10", body: `{"error":"preparing"}`,
			change: func(f *supFixture, id uuid.UUID) {
				f.sup.update(func() { f.sup.repos[id].state = statePreparing })
			}},
		"another instance serves it": {portOffset: 1, status: http.StatusServiceUnavailable, retryAfter: "10", body: `{"error":"starting"}`},
		"the repository is no longer listed": {status: http.StatusNotFound,
			change: func(f *supFixture, id uuid.UUID) {
				f.sup.update(func() { delete(f.sup.repos, id) })
			}},
	} {
		t.Run(name, func(t *testing.T) {
			f := newSupFixture(t, allowedConfig())
			const port = 1
			id := injectUpstream(f, port, "abc123")
			if tc.change != nil {
				tc.change(f, id)
			}
			rec := httptest.NewRecorder()
			f.sup.proxyFailure(rec, id, port+tc.portOffset)
			wantEqual(t, "status", rec.Code, tc.status)
			wantEqual(t, "Retry-After", rec.Header().Get("Retry-After"), tc.retryAfter)
			wantEqual(t, "content type", rec.Header().Get("Content-Type"), "application/json")
			if tc.body != "" {
				wantEqual(t, "body", rec.Body.String(), tc.body+"\n")
			}
		})
	}
}
