package middleware

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/rs/zerolog"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/serverlog"
)

// fakeRecorder keeps what Logging records, and the context each entry came with.
type fakeRecorder struct {
	mu      sync.Mutex
	entries []model.ServerLogEntry
	ctxs    []context.Context
	// onRecord, when set, runs inside Record.
	onRecord func()
}

func (f *fakeRecorder) Record(ctx context.Context, e model.ServerLogEntry) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.entries = append(f.entries, e)
	f.ctxs = append(f.ctxs, ctx)
	if f.onRecord != nil {
		f.onRecord()
	}
}

func (f *fakeRecorder) all() []model.ServerLogEntry {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]model.ServerLogEntry(nil), f.entries...)
}

// only fails the test unless exactly one entry was recorded.
func (f *fakeRecorder) only(t *testing.T) model.ServerLogEntry {
	t.Helper()
	got := f.all()
	if len(got) != 1 {
		t.Fatalf("recorded %d entries, want 1: %+v", len(got), got)
	}
	return got[0]
}

func newActivityRouter(rec ActivityRecorder) *chi.Mux {
	r := chi.NewRouter()
	r.Use(RequestID)
	r.Use(Logging(zerolog.Nop(), rec, nil))
	return r
}

// authStub stands in for Auth: it hands the AuthInfo to the holder the way Auth does.
func authStub(info *model.AuthInfo) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			NoteAuth(r.Context(), info)
			next.ServeHTTP(w, r)
		})
	}
}

func ok200(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }

func serve(h http.Handler, method, target string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(method, target, nil))
	return w
}

func TestLogging_RecordsRequestEntry(t *testing.T) {
	rec := &fakeRecorder{}
	userID := uuid.New()
	r := newActivityRouter(rec)
	r.Route("/api/v1/{namespace}/projects/{projectKey}/items/{itemNumber}", func(r chi.Router) {
		r.With(authStub(&model.AuthInfo{UserID: userID, Email: "ada@example.test", GlobalRole: model.RoleAdmin})).Get("/", ok200)
	})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/acme/projects/ADEVT/items/940", nil)
	req.RemoteAddr = "203.0.113.7:4444"
	req.Header.Set("User-Agent", "weaver-test/1.0")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	e := rec.only(t)
	if e.Kind != model.ServerLogKindAPI || e.Trigger != model.ServerLogTriggerRequest {
		t.Errorf("kind/trigger = %q/%q", e.Kind, e.Trigger)
	}
	if want := "/api/v1/{namespace}/projects/{projectKey}/items/{itemNumber}"; e.Name != want {
		t.Errorf("Name = %q, want %q", e.Name, want)
	}
	if e.Path != "/api/v1/acme/projects/ADEVT/items/940" {
		t.Errorf("Path = %q, want the raw path", e.Path)
	}
	if e.Method != "GET" || e.Status != 200 || e.Outcome != model.ServerLogOutcomeOK {
		t.Errorf("method/status/outcome = %q/%d/%q", e.Method, e.Status, e.Outcome)
	}
	if e.NamespaceSlug != "acme" || e.NamespaceID != nil {
		t.Errorf("namespace = %q / %v, want slug acme and no ID", e.NamespaceSlug, e.NamespaceID)
	}
	if e.ActorType != model.ServerLogActorUser || e.UserEmail != "ada@example.test" || e.UserID == nil || *e.UserID != userID {
		t.Errorf("actor = %q %q %v", e.ActorType, e.UserEmail, e.UserID)
	}
	if e.RemoteAddr != "203.0.113.7" || e.UserAgent != "weaver-test/1.0" {
		t.Errorf("remote/ua = %q / %q", e.RemoteAddr, e.UserAgent)
	}
	// The pipeline reads the request ID from the context Logging passes.
	if got := GetRequestID(rec.ctxs[0]); got == "" || got != w.Header().Get("X-Request-ID") {
		t.Errorf("recorded context carries request ID %q, response header %q", got, w.Header().Get("X-Request-ID"))
	}
}

func TestLogging_NeverStoresSecrets(t *testing.T) {
	rec := &fakeRecorder{}
	r := newActivityRouter(rec)
	r.Post("/api/v1/invites/{code}/accept", func(w http.ResponseWriter, req *http.Request) {
		var b bytes.Buffer
		_, _ = b.ReadFrom(req.Body) // the handler reads the body; the log must not
		w.WriteHeader(http.StatusOK)
	})

	req := httptest.NewRequest(http.MethodPost, "/api/v1/invites/SECRETCODE/accept?token=SECRETQUERY",
		strings.NewReader(`{"password":"SECRETBODY"}`))
	req.Header.Set("Authorization", "Bearer SECRETBEARER")
	req.Header.Set("Cookie", "sid=SECRETCOOKIE")
	req.Header.Set("X-Api-Key", "SECRETBEARER")
	req.Header.Set("X-Custom-Header", "SECRETHEADER") // no header but User-Agent is kept
	r.ServeHTTP(httptest.NewRecorder(), req)

	e := rec.only(t)
	raw, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"SECRETCODE", "SECRETQUERY", "SECRETBEARER", "SECRETCOOKIE", "SECRETBODY", "SECRETHEADER"} {
		if bytes.Contains(raw, []byte(secret)) {
			t.Errorf("entry contains %s: %s", secret, raw)
		}
	}
	if e.Path != "/api/v1/invites/…/accept" {
		t.Errorf("Path = %q, want /api/v1/invites/…/accept", e.Path)
	}

	// A git client's credential travels in Authorization as Basic base64(x:key).
	rec3 := &fakeRecorder{}
	r3 := newActivityRouter(rec3)
	r3.Get("/git/{repoId}/{name}/info/refs", ok200)
	basicKey := base64.StdEncoding.EncodeToString([]byte("x:SECRETKEY"))
	gitReq := httptest.NewRequest(http.MethodGet, "/git/"+uuid.NewString()+"/repo.git/info/refs?service=git-upload-pack", nil)
	gitReq.Header.Set("Authorization", "Basic "+basicKey)
	r3.ServeHTTP(httptest.NewRecorder(), gitReq)
	raw3, err := json.Marshal(rec3.only(t))
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"SECRETKEY", basicKey} {
		if bytes.Contains(raw3, []byte(secret)) {
			t.Errorf("git entry contains %s: %s", secret, raw3)
		}
	}

	// A request no route matches has no pattern to say which path segments
	// are identifiers, so none of its path is kept.
	rec2 := &fakeRecorder{}
	r2 := newActivityRouter(rec2)
	r2.Get("/known", ok200)
	miss := httptest.NewRequest(http.MethodPost, "/api/v1/invites/SECRETUNMATCHED/accept/x?token=SECRETQUERY",
		strings.NewReader(`{"password":"SECRETBODY"}`))
	miss.Header.Set("Authorization", "Bearer SECRETBEARER")
	miss.Header.Set("X-Custom-Header", "SECRETHEADER")
	r2.ServeHTTP(httptest.NewRecorder(), miss)

	e2 := rec2.only(t)
	raw2, err := json.Marshal(e2)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"SECRETUNMATCHED", "SECRETQUERY", "SECRETBEARER", "SECRETBODY", "SECRETHEADER", "invites"} {
		if bytes.Contains(raw2, []byte(secret)) {
			t.Errorf("unmatched entry contains %s: %s", secret, raw2)
		}
	}
}

// collectSink is a serverlog.LogSink that keeps each entry it is given.
type collectSink struct {
	mu      sync.Mutex
	entries []model.ServerLogEntry
}

func (c *collectSink) Write(_ context.Context, entries []model.ServerLogEntry) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries = append(c.entries, entries...)
	return nil
}

// A client may send any X-Request-ID, and RequestID keeps it for the stderr
// line and the response header. The entry goes through a real Pipeline, the
// one that fills the entry's request ID the way the server's does, and must
// hold none of it; a UUID is kept, so a request's entries stay together.
func TestLogging_ClientRequestIDIsNotStoredUnlessAUUID(t *testing.T) {
	for _, tc := range []struct{ header, want string }{
		{"SECRETRID", ""},
		{"Bearer SECRETRID", ""},
		{"0197D1B2-3C4D-7E5F-8A6B-7C8D9E0F1A2B", "0197d1b2-3c4d-7e5f-8a6b-7c8d9e0f1a2b"},
		{"", "generated"},
	} {
		t.Run(tc.header, func(t *testing.T) {
			sink := &collectSink{}
			p := serverlog.NewPipeline(serverlog.Options{Source: model.ServerLogSourceAPI, Sink: sink, RequestID: GetRequestID})
			r := newActivityRouter(p)
			r.Get("/known", ok200)

			req := httptest.NewRequest(http.MethodGet, "/known", nil)
			if tc.header != "" {
				req.Header.Set("X-Request-ID", tc.header)
			}
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)

			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			p.Shutdown(ctx)

			sink.mu.Lock()
			defer sink.mu.Unlock()
			if len(sink.entries) != 1 {
				t.Fatalf("sink got %d entries, want 1", len(sink.entries))
			}
			raw, err := json.Marshal(sink.entries[0])
			if err != nil {
				t.Fatal(err)
			}
			if bytes.Contains(raw, []byte("SECRETRID")) {
				t.Errorf("entry contains the client's request ID: %s", raw)
			}
			// The header and the stderr line are not the log's concern.
			if tc.header != "" && w.Header().Get("X-Request-ID") != tc.header {
				t.Errorf("response X-Request-ID = %q, want the client's %q", w.Header().Get("X-Request-ID"), tc.header)
			}
			got := sink.entries[0].RequestID
			if tc.want == "generated" {
				if got != w.Header().Get("X-Request-ID") || uuid.Validate(got) != nil {
					t.Errorf("RequestID = %q, want the generated %q", got, w.Header().Get("X-Request-ID"))
				}
			} else if got != tc.want {
				t.Errorf("RequestID = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestLogging_UnlistedParamIsRedacted(t *testing.T) {
	rec := &fakeRecorder{}
	r := newActivityRouter(rec)
	r.Get("/x/{brandNewParam}", ok200)

	serve(r, http.MethodGet, "/x/hunter2")

	if got := rec.only(t).Path; got != "/x/…" {
		t.Errorf("Path = %q, want /x/…", got)
	}
}

func TestLogging_SkipsHealthMetricsAndLogReads(t *testing.T) {
	rec := &fakeRecorder{}
	r := newActivityRouter(rec)
	skipped := []string{
		"/healthz", "/readyz", "/metrics",
		"/api/v1/admin/logs", "/api/v1/admin/logs/stats", "/api/v1/admin/logs/0190aaaa",
		"/api/v1/namespaces/acme/logs", "/api/v1/namespaces/acme/logs/0190aaaa",
	}
	for _, p := range []string{"/healthz", "/readyz", "/metrics", "/api/v1/admin/logs", "/api/v1/admin/logs/stats",
		"/api/v1/admin/logs/{logId}", "/api/v1/namespaces/{slug}/logs", "/api/v1/namespaces/{slug}/logs/{logId}",
		"/api/v1/admin/users"} {
		r.Get(p, ok200)
	}

	for _, p := range skipped {
		if w := serve(r, http.MethodGet, p); w.Code != http.StatusOK {
			t.Fatalf("GET %s = %d", p, w.Code)
		}
	}
	if got := rec.all(); len(got) != 0 {
		t.Fatalf("recorded %d entries for skipped routes: %+v", len(got), got)
	}

	serve(r, http.MethodGet, "/api/v1/admin/users")
	if e := rec.only(t); e.Name != "/api/v1/admin/users" {
		t.Errorf("Name = %q", e.Name)
	}

	// A log read that fails shows the log itself failing, so a 5xx is
	// recorded; a 4xx is not, so a stale Logs tab that polls writes nothing.
	// A probe stays out at any status.
	answering := func(status int) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status) }
	}
	for _, tc := range []struct {
		status      int
		path        string
		wantEntries int
	}{
		{http.StatusInternalServerError, "/api/v1/namespaces/acme/logs", 1},
		{http.StatusForbidden, "/api/v1/namespaces/acme/logs", 0},
		{http.StatusInternalServerError, "/healthz", 0},
	} {
		rec := &fakeRecorder{}
		r := newActivityRouter(rec)
		r.Get("/healthz", answering(tc.status))
		r.Get("/api/v1/namespaces/{slug}/logs", answering(tc.status))

		serve(r, http.MethodGet, tc.path)

		got := rec.all()
		if len(got) != tc.wantEntries {
			t.Errorf("GET %s answering %d recorded %d entries, want %d", tc.path, tc.status, len(got), tc.wantEntries)
			continue
		}
		if tc.wantEntries == 1 && (got[0].Status != tc.status || got[0].Name != "/api/v1/namespaces/{slug}/logs") {
			t.Errorf("GET %s entry = name %q status %d", tc.path, got[0].Name, got[0].Status)
		}
	}
}

func TestSkipActivity_TrimsTrailingSlash(t *testing.T) {
	for pattern, want := range map[string]bool{
		"/healthz/":                       true,
		"/api/v1/admin/logs/":             true,
		"/api/v1/admin/logs/{logId}":      true,
		"/api/v1/admin/logs/stats/":       true,
		"/api/v1/admin/users":             false,
		"/api/v1/{namespace}/logs":        false,
		"/api/v1/namespaces/{slug}/logs/": true,
		"unmatched":                       false,
		"":                                false,
	} {
		if got := skipActivity(pattern, http.StatusOK); got != want {
			t.Errorf("skipActivity(%q) = %v, want %v", pattern, got, want)
		}
	}
}

func TestLogging_RefusedRequestKeepsURLNamespace(t *testing.T) {
	rec := &fakeRecorder{}
	r := newActivityRouter(rec)
	r.Get("/api/v1/{namespace}/projects", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden) // answered before any NoteAuth
	})

	serve(r, http.MethodGet, "/api/v1/acme/projects")

	e := rec.only(t)
	if e.NamespaceSlug != "acme" || e.ActorType != model.ServerLogActorAnonymous ||
		e.Outcome != model.ServerLogOutcomeError || e.Status != 403 {
		t.Errorf("entry = slug %q actor %q outcome %q status %d", e.NamespaceSlug, e.ActorType, e.Outcome, e.Status)
	}
	if e.UserID != nil || e.UserEmail != "" || e.KeyID != nil {
		t.Errorf("anonymous entry carries an identity: %+v", e)
	}
}

func TestLogging_SlugParamNamesNamespace(t *testing.T) {
	rec := &fakeRecorder{}
	r := newActivityRouter(rec)
	r.Get("/api/v1/namespaces/{slug}/members", ok200)

	serve(r, http.MethodGet, "/api/v1/namespaces/acme/members")

	e := rec.only(t)
	if e.NamespaceSlug != "acme" || e.Path != "/api/v1/namespaces/acme/members" {
		t.Errorf("slug %q path %q", e.NamespaceSlug, e.Path)
	}
}

// No part of an unmatched path, nor its length or trailing slash, is kept.
func TestLogging_UnmatchedRoute(t *testing.T) {
	rec := &fakeRecorder{}
	r := newActivityRouter(rec)
	r.Get("/known", ok200)

	serve(r, http.MethodGet, "/nope")

	e := rec.only(t)
	if e.Name != "unmatched" || e.Status != 404 || e.NamespaceSlug != "" || e.Path != "/…" {
		t.Errorf("entry = name %q status %d slug %q path %q", e.Name, e.Status, e.NamespaceSlug, e.Path)
	}
	if e.Outcome != model.ServerLogOutcomeError {
		t.Errorf("Outcome = %q", e.Outcome)
	}
}

// A method the route does not allow answers 405 with no route pattern, so it
// is stored like an unmatched request: none of its path, name "unmatched".
func TestLogging_MethodNotAllowedIsStoredAsUnmatched(t *testing.T) {
	rec := &fakeRecorder{}
	r := newActivityRouter(rec)
	r.Get("/api/v1/{namespace}/things", ok200)

	w := serve(r, http.MethodDelete, "/api/v1/acme/things")
	if w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405 from the router", w.Code)
	}

	e := rec.only(t)
	if e.Name != "unmatched" || e.Status != http.StatusMethodNotAllowed || e.NamespaceSlug != "" || e.Path != "/…" {
		t.Errorf("entry = name %q status %d slug %q path %q", e.Name, e.Status, e.NamespaceSlug, e.Path)
	}
	if e.Method != "DELETE" || e.Outcome != model.ServerLogOutcomeError {
		t.Errorf("method/outcome = %q/%q", e.Method, e.Outcome)
	}
}

func TestLogging_SystemKeyAndUserKeyActors(t *testing.T) {
	keyID, userID := uuid.New(), uuid.New()
	for _, tc := range []struct {
		name      string
		info      *model.AuthInfo
		wantActor string
		wantUser  bool
		wantKey   bool
	}{
		{"jwt user", &model.AuthInfo{UserID: userID, Email: "a@example.test"}, model.ServerLogActorUser, true, false},
		{"user key", &model.AuthInfo{UserID: userID, Email: "a@example.test", KeyType: model.KeyTypeUser, KeyID: keyID, KeyName: "ci"}, model.ServerLogActorAPIKey, true, true},
		{"system key", &model.AuthInfo{KeyType: model.KeyTypeSystem, KeyID: keyID, KeyName: "prometheus"}, model.ServerLogActorSystemKey, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := &fakeRecorder{}
			r := newActivityRouter(rec)
			r.With(authStub(tc.info)).Get("/things", ok200)

			serve(r, http.MethodGet, "/things")

			e := rec.only(t)
			if e.ActorType != tc.wantActor {
				t.Errorf("ActorType = %q, want %q", e.ActorType, tc.wantActor)
			}
			if (e.UserID != nil) != tc.wantUser || (tc.wantUser && *e.UserID != userID) {
				t.Errorf("UserID = %v, want set=%v", e.UserID, tc.wantUser)
			}
			if (e.KeyID != nil) != tc.wantKey || (tc.wantKey && *e.KeyID != keyID) {
				t.Errorf("KeyID = %v, want set=%v", e.KeyID, tc.wantKey)
			}
			if e.KeyType != tc.info.KeyType || e.KeyName != tc.info.KeyName || e.UserEmail != tc.info.Email {
				t.Errorf("key type/name/email = %q/%q/%q", e.KeyType, e.KeyName, e.UserEmail)
			}
		})
	}
}

func TestLogging_StreamRecordsOnceWhenItEnds(t *testing.T) {
	var returned atomic.Bool
	rec := &fakeRecorder{}
	recordedAfterReturn := true
	rec.onRecord = func() { recordedAfterReturn = returned.Load() }

	r := chi.NewRouter()
	r.Use(RequestID)
	r.Use(Logging(zerolog.Nop(), rec, nil))
	// Marks the moment the handler below it has returned, inside Logging.
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			next.ServeHTTP(w, req)
			returned.Store(true)
		})
	})
	r.Get("/stream", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		rc := http.NewResponseController(w)
		for i := 0; i < 3; i++ {
			_, _ = w.Write([]byte("data: chunk\n\n"))
			if err := rc.Flush(); err != nil {
				t.Errorf("flush through the logging writer: %v", err)
			}
			if n := len(rec.all()); n != 0 {
				t.Errorf("entry recorded while the stream was still open (%d)", n)
			}
		}
	})

	w := serve(r, http.MethodGet, "/stream")

	if w.Body.String() != strings.Repeat("data: chunk\n\n", 3) {
		t.Errorf("body = %q", w.Body.String())
	}
	e := rec.only(t)
	if !recordedAfterReturn {
		t.Error("entry was recorded before the handler returned")
	}
	if e.Status != 200 || e.Name != "/stream" {
		t.Errorf("entry = status %d name %q", e.Status, e.Name)
	}
}

func TestLogging_NilRecorderOnlyLogs(t *testing.T) {
	var buf bytes.Buffer
	r := chi.NewRouter()
	r.Use(RequestID)
	r.Use(Logging(zerolog.New(&buf), nil, nil))
	r.Get("/x", ok200)

	if w := serve(r, http.MethodGet, "/x"); w.Code != http.StatusOK {
		t.Fatalf("status = %d", w.Code)
	}
	if !strings.Contains(buf.String(), `"message":"http request"`) {
		t.Errorf("stderr line missing: %q", buf.String())
	}
}

func TestLogging_RemoteAddrUsesClientIP(t *testing.T) {
	t.Run("untrusted peer's X-Forwarded-For is ignored", func(t *testing.T) {
		rec := &fakeRecorder{}
		r := newActivityRouter(rec)
		r.Get("/x", ok200)
		req := httptest.NewRequest(http.MethodGet, "/x", nil)
		req.RemoteAddr = "198.51.100.4:5000"
		req.Header.Set("X-Forwarded-For", "9.9.9.9")
		r.ServeHTTP(httptest.NewRecorder(), req)
		if got := rec.only(t).RemoteAddr; got != "198.51.100.4" {
			t.Errorf("RemoteAddr = %q, want the peer", got)
		}
	})
	t.Run("trusted proxy's X-Real-IP is used, stderr keeps the peer", func(t *testing.T) {
		rec := &fakeRecorder{}
		var buf bytes.Buffer
		r := chi.NewRouter()
		r.Use(Logging(zerolog.New(&buf), rec, []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}))
		r.Get("/x", ok200)
		req := httptest.NewRequest(http.MethodGet, "/x", nil)
		req.RemoteAddr = "10.0.0.2:5000"
		req.Header.Set("X-Real-IP", "7.7.7.7")
		r.ServeHTTP(httptest.NewRecorder(), req)
		if got := rec.only(t).RemoteAddr; got != "7.7.7.7" {
			t.Errorf("RemoteAddr = %q, want 7.7.7.7", got)
		}
		if !strings.Contains(buf.String(), `"remote_addr":"10.0.0.2:5000"`) {
			t.Errorf("stderr line changed its remote_addr: %s", buf.String())
		}
	})
}

func TestLogging_StderrLineUnchanged(t *testing.T) {
	var buf bytes.Buffer
	rec := &fakeRecorder{}
	r := chi.NewRouter()
	r.Use(RequestID)
	r.Use(Logging(zerolog.New(&buf), rec, nil))
	r.Get("/api/v1/{namespace}/things", ok200)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/acme/things?token=SECRETQUERY", nil)
	req.RemoteAddr = "203.0.113.7:4444"
	r.ServeHTTP(httptest.NewRecorder(), req)

	var line map[string]any
	if err := json.Unmarshal(buf.Bytes(), &line); err != nil {
		t.Fatalf("stderr line is not one JSON object: %v: %q", err, buf.String())
	}
	want := map[string]bool{"level": true, "message": true, "method": true, "path": true, "status": true,
		"duration_ms": true, "remote_addr": true, "request_id": true}
	for k := range line {
		if !want[k] {
			t.Errorf("unexpected field %q in the stderr line", k)
		}
	}
	for k := range want {
		if _, ok := line[k]; !ok {
			t.Errorf("stderr line lacks %q", k)
		}
	}
	if line["path"] != "/api/v1/acme/things" || line["remote_addr"] != "203.0.113.7:4444" || line["message"] != "http request" {
		t.Errorf("stderr line = %v", line)
	}
	if len(rec.all()) != 1 {
		t.Errorf("recorded %d entries", len(rec.all()))
	}
}

func TestAuth_FillsActivityHolder(t *testing.T) {
	userID, keyID := uuid.New(), uuid.New()
	auth := &mockAuthenticator{apiKeyInfo: &model.AuthInfo{
		UserID: userID, Email: "ada@example.test", KeyType: model.KeyTypeUser, KeyID: keyID, KeyName: "ci",
	}}
	rec := &fakeRecorder{}
	r := newActivityRouter(rec)
	r.With(Auth(auth, nil)).Get("/me", ok200)

	req := httptest.NewRequest(http.MethodGet, "/me", nil)
	req.Header.Set("Authorization", "Bearer wvk_abc")
	r.ServeHTTP(httptest.NewRecorder(), req)

	e := rec.only(t)
	if e.ActorType != model.ServerLogActorAPIKey || e.UserID == nil || *e.UserID != userID ||
		e.KeyID == nil || *e.KeyID != keyID || e.KeyName != "ci" || e.UserEmail != "ada@example.test" {
		t.Errorf("entry = %+v", e)
	}

	// A refused token leaves the holder empty.
	rec2 := &fakeRecorder{}
	r2 := newActivityRouter(rec2)
	r2.With(Auth(&mockAuthenticator{}, nil)).Get("/me", ok200)
	req = httptest.NewRequest(http.MethodGet, "/me", nil)
	req.Header.Set("Authorization", "Bearer wvk_bad")
	r2.ServeHTTP(httptest.NewRecorder(), req)
	if e := rec2.only(t); e.ActorType != model.ServerLogActorAnonymous || e.Status != 401 {
		t.Errorf("refused entry = actor %q status %d", e.ActorType, e.Status)
	}
}

func TestNoteAuth_WithoutHolderIsANoOp(t *testing.T) {
	NoteAuth(context.Background(), &model.AuthInfo{Email: "x@example.test"}) // must not panic
}

func TestLoggedPath(t *testing.T) {
	t.Run("repeated safe key keeps each value", func(t *testing.T) {
		rec := &fakeRecorder{}
		r := newActivityRouter(rec)
		r.Route("/x/{key}", func(r chi.Router) {
			r.Get("/y/{key}", ok200)
		})
		serve(r, http.MethodGet, "/x/one/y/two")
		if got := rec.only(t).Path; got != "/x/one/y/two" {
			t.Errorf("Path = %q", got)
		}
	})

	t.Run("repeated unlisted key is redacted at both places", func(t *testing.T) {
		rec := &fakeRecorder{}
		r := newActivityRouter(rec)
		r.Route("/x/{other}", func(r chi.Router) {
			r.Get("/y/{other}", ok200)
		})
		serve(r, http.MethodGet, "/x/one/y/two")
		if got := rec.only(t).Path; got != "/x/…/y/…" {
			t.Errorf("Path = %q", got)
		}
	})

	t.Run("mounted routes and safe params across subrouters", func(t *testing.T) {
		rec := &fakeRecorder{}
		r := newActivityRouter(rec)
		r.Route("/api/v1", func(r chi.Router) {
			r.Route("/{namespace}/projects", func(r chi.Router) {
				r.Route("/{projectKey}", func(r chi.Router) {
					r.Get("/items/{itemNumber}", ok200)
				})
			})
		})
		serve(r, http.MethodGet, "/api/v1/acme/projects/ADEVT/items/940")
		if got := rec.only(t).Path; got != "/api/v1/acme/projects/ADEVT/items/940" {
			t.Errorf("Path = %q", got)
		}
	})

	t.Run("a wildcard's match is redacted", func(t *testing.T) {
		rec := &fakeRecorder{}
		r := newActivityRouter(rec)
		r.Get("/files/*", ok200)
		serve(r, http.MethodGet, "/files/a/SECRETTAIL")
		e := rec.only(t)
		if strings.Contains(e.Path, "SECRETTAIL") || e.Path != "/files/…" {
			t.Errorf("Path = %q", e.Path)
		}
	})

	t.Run("a miss inside a mounted subrouter does not leak the tail", func(t *testing.T) {
		rec := &fakeRecorder{}
		r := newActivityRouter(rec)
		sub := chi.NewRouter()
		sub.Get("/known/{key}", ok200)
		r.Mount("/m", sub)
		w := serve(r, http.MethodGet, "/m/SECRETTAIL/more")
		if w.Code != http.StatusNotFound {
			t.Fatalf("status = %d", w.Code)
		}
		if got := rec.only(t).Path; strings.Contains(got, "SECRETTAIL") {
			t.Errorf("Path = %q leaks the wildcard's match", got)
		}
	})

	t.Run("a trailing slash is kept", func(t *testing.T) {
		rec := &fakeRecorder{}
		r := newActivityRouter(rec)
		r.Route("/things", func(r chi.Router) { r.Get("/", ok200) })
		serve(r, http.MethodGet, "/things/")
		if got := rec.only(t).Path; got != "/things/" {
			t.Errorf("Path = %q", got)
		}
	})

	t.Run("params that do not line up with the pattern redact every value", func(t *testing.T) {
		rctx := chi.NewRouteContext()
		rctx.RoutePatterns = []string{"/a/{key}/b/{key}"}
		rctx.URLParams.Add("key", "only-one")
		if got := loggedPath(rctx, "/a/only-one/b/x"); got != "/a/…/b/…" {
			t.Errorf("loggedPath = %q", got)
		}

		rctx = chi.NewRouteContext()
		rctx.RoutePatterns = []string{"/a/{key}"}
		rctx.URLParams.Add("name", "v") // a different name at that position
		if got := loggedPath(rctx, "/a/v"); got != "/a/…" {
			t.Errorf("loggedPath = %q", got)
		}
	})

	t.Run("no route context or pattern keeps none of the raw path", func(t *testing.T) {
		if got := loggedPath(nil, "/raw/path/"); got != "/…" {
			t.Errorf("nil context: %q", got)
		}
		if got := loggedPath(chi.NewRouteContext(), "/raw/path/"); got != "/…" {
			t.Errorf("no pattern: %q", got)
		}
	})
}

func TestSafePathParams_CoverEveryRouterParamExceptCode(t *testing.T) {
	if safePathParams["code"] {
		t.Error(`"code" (an invite code, a credential) must not be safe`)
	}
	if safePathParams["*"] {
		t.Error(`"*" (a wildcard's match) must not be safe`)
	}
	for _, name := range []string{"namespace", "slug", "projectKey", "itemNumber", "logId", "keyId", "accountId", "documentId", "job", "findingId"} {
		if !safePathParams[name] {
			t.Errorf("%q should be safe", name)
		}
	}
}
