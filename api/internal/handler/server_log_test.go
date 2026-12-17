package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/rs/zerolog"

	"github.com/aidan-bailey/weaver/internal/middleware"
	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/service"
)

// logHTTPStore is a ServerLogStore over a slice, newest ID first, that
// honours the namespace part of the filter the way the repository does, so a
// test through HTTP proves what the service handed it. It records the filter.
type logHTTPStore struct {
	entries   []model.ServerLogEntry
	gotFilter model.ServerLogFilter
	lists     int
	stats     model.ServerLogStats
}

func (s *logHTTPStore) List(_ context.Context, f model.ServerLogFilter) (*model.ServerLogPage, error) {
	s.gotFilter = f
	s.lists++
	page := &model.ServerLogPage{}
	for _, e := range s.entries {
		switch {
		case f.NoNamespace && e.NamespaceID != nil:
			continue
		case f.NamespaceID != nil && (e.NamespaceID == nil || *e.NamespaceID != *f.NamespaceID):
			continue
		}
		if f.Limit > 0 && len(page.Entries) == f.Limit {
			page.HasMore = true
			break
		}
		page.Entries = append(page.Entries, e)
	}
	return page, nil
}

func (s *logHTTPStore) Get(_ context.Context, id uuid.UUID) (*model.ServerLogEntry, error) {
	for i := range s.entries {
		if s.entries[i].ID == id {
			e := s.entries[i]
			return &e, nil
		}
	}
	return nil, model.ErrNotFound
}

func (s *logHTTPStore) Stats(context.Context) (model.ServerLogStats, error) { return s.stats, nil }

type logHTTPNamespaces struct{ bySlug map[string]*model.Namespace }

func (n logHTTPNamespaces) GetBySlug(_ context.Context, slug string) (*model.Namespace, error) {
	if ns, ok := n.bySlug[slug]; ok {
		return ns, nil
	}
	return nil, model.ErrNotFound
}

func (n logHTTPNamespaces) List(context.Context) ([]model.Namespace, error) { return nil, nil }

// logHTTPMembers holds the roles users have in the one namespace it is for.
type logHTTPMembers struct {
	nsID  uuid.UUID
	roles map[uuid.UUID]string // by user
}

func (m logHTTPMembers) GetByNamespaceAndUser(_ context.Context, nsID, userID uuid.UUID) (*model.NamespaceMember, error) {
	if role, ok := m.roles[userID]; ok && nsID == m.nsID {
		return &model.NamespaceMember{NamespaceID: nsID, UserID: userID, Role: role}, nil
	}
	return nil, model.ErrNotFound
}

func (m logHTTPMembers) ListNamespaceIDsByUser(context.Context, uuid.UUID) ([]uuid.UUID, error) {
	return nil, nil
}

type logHTTPFixture struct {
	store                          *logHTTPStore
	router                         http.Handler
	acme, other                    *model.Namespace
	acmeEntry, otherEntry, noEntry model.ServerLogEntry
	acmeAdmin, acmeMember, nobody  *model.AuthInfo
}

// mountServerLogRoutes registers the five routes the way main nests them.
func mountServerLogRoutes(r chi.Router, h *ServerLogHandler) {
	r.Route("/api/v1", func(r chi.Router) {
		r.Route("/admin", func(r chi.Router) {
			r.Route("/"+PathLogs, func(r chi.Router) {
				r.Get("/", h.ListSystem)
				r.Get("/stats", h.Stats)
				r.Get("/{logId}", h.GetSystem)
			})
		})
		r.Route("/namespaces", func(r chi.Router) {
			r.Route("/{slug}", func(r chi.Router) {
				r.Route("/"+PathLogs, func(r chi.Router) {
					r.Get("/", h.ListNamespace)
					r.Get("/{logId}", h.GetNamespace)
				})
			})
		})
	})
}

func newLogHTTPFixture(t *testing.T) *logHTTPFixture {
	t.Helper()
	fx := &logHTTPFixture{
		acme:       &model.Namespace{ID: uuid.New(), Slug: "acme"},
		other:      &model.Namespace{ID: uuid.New(), Slug: "other"},
		acmeAdmin:  &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleUser},
		acmeMember: &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleUser},
		nobody:     &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleUser},
	}
	newEntry := func(name string, ns *model.Namespace) model.ServerLogEntry {
		e := model.ServerLogEntry{
			ID: uuid.Must(uuid.NewV7()), Time: time.Now().UTC(), Kind: model.ServerLogKindAPI,
			Source: model.ServerLogSourceAPI, Name: name, Outcome: model.ServerLogOutcomeOK,
			ActorType: model.ServerLogActorUser, Metadata: map[string]any{"detail": name},
		}
		if ns != nil {
			e.NamespaceID, e.NamespaceSlug = &ns.ID, ns.Slug
		}
		return e
	}
	// A reused slug: other's entry still says "acme", and only the ID differs.
	fx.otherEntry = newEntry("other", fx.other)
	fx.otherEntry.NamespaceSlug = "acme"
	fx.acmeEntry = newEntry("acme", fx.acme)
	fx.noEntry = newEntry("none", nil)
	fx.store = &logHTTPStore{}
	// Newest first, as the repository returns them.
	fx.store.entries = []model.ServerLogEntry{fx.noEntry, fx.otherEntry, fx.acmeEntry}

	svc := service.NewServerLogService(service.ServerLogDeps{
		Store: fx.store,
		Namespaces: logHTTPNamespaces{bySlug: map[string]*model.Namespace{
			"acme": fx.acme, "other": fx.other,
		}},
		NSMembers: logHTTPMembers{nsID: fx.acme.ID, roles: map[uuid.UUID]string{
			fx.acmeAdmin.UserID: model.NamespaceRoleAdmin, fx.acmeMember.UserID: model.NamespaceRoleMember,
		}},
	})
	r := chi.NewRouter()
	mountServerLogRoutes(r, NewServerLogHandler(svc))
	fx.router = r
	return fx
}

// do sends a GET as info (nil: unauthenticated) and decodes the JSON body.
func (fx *logHTTPFixture) do(t *testing.T, info *model.AuthInfo, target string) (int, map[string]any) {
	t.Helper()
	return serveLogRequest(t, fx.router, info, target)
}

func serveLogRequest(t *testing.T, h http.Handler, info *model.AuthInfo, target string) (int, map[string]any) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, target, nil)
	if info != nil {
		req = req.WithContext(model.ContextWithAuthInfo(req.Context(), info))
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	var body map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("GET %s: body %q is not JSON: %v", target, w.Body.String(), err)
	}
	return w.Code, body
}

func serverLogAdminInfo() *model.AuthInfo {
	return &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleAdmin}
}

func serverLogErrorCode(body map[string]any) string {
	e, _ := body["error"].(map[string]any)
	code, _ := e["code"].(string)
	return code
}

func serverLogDataIDs(t *testing.T, body map[string]any) []string {
	t.Helper()
	rows, ok := body["data"].([]any)
	if !ok {
		t.Fatalf("data = %#v, want an array", body["data"])
	}
	var ids []string
	for _, row := range rows {
		ids = append(ids, row.(map[string]any)["id"].(string))
	}
	return ids
}

func TestServerLogHandler_AdminList_NonAdminForbidden(t *testing.T) {
	fx := newLogHTTPFixture(t)
	for _, target := range []string{"/api/v1/admin/logs", "/api/v1/admin/logs/stats", "/api/v1/admin/logs/" + uuid.NewString()} {
		code, body := fx.do(t, fx.nobody, target)
		if code != http.StatusForbidden || serverLogErrorCode(body) != CodeForbidden {
			t.Errorf("GET %s as a plain user: %d %v, want 403 %s", target, code, body, CodeForbidden)
		}
	}
	if fx.store.lists != 0 {
		t.Error("the store was queried for a plain user")
	}
}

func TestServerLogHandler_AdminList_Unauthenticated(t *testing.T) {
	fx := newLogHTTPFixture(t)
	for _, target := range []string{
		"/api/v1/admin/logs", "/api/v1/admin/logs/stats", "/api/v1/admin/logs/" + uuid.NewString(),
		"/api/v1/namespaces/acme/logs", "/api/v1/namespaces/acme/logs/" + uuid.NewString(),
	} {
		code, body := fx.do(t, nil, target)
		if code != http.StatusUnauthorized || serverLogErrorCode(body) != CodeUnauthorized {
			t.Errorf("GET %s with no auth: %d %v, want 401 %s", target, code, body, CodeUnauthorized)
		}
	}
}

func TestServerLogHandler_AdminList_Envelope(t *testing.T) {
	fx := newLogHTTPFixture(t)
	code, body := fx.do(t, serverLogAdminInfo(), "/api/v1/admin/logs?limit=2")
	if code != http.StatusOK {
		t.Fatalf("status %d: %v", code, body)
	}
	if got, want := serverLogDataIDs(t, body), []string{fx.noEntry.ID.String(), fx.otherEntry.ID.String()}; !slices.Equal(got, want) {
		t.Errorf("ids = %v, want %v", got, want)
	}
	meta := body["meta"].(map[string]any)
	if meta["cursor"] != fx.otherEntry.ID.String() || meta["has_more"] != true {
		t.Errorf("meta = %v, want the last row's ID as the cursor and has_more", meta)
	}
	for _, row := range body["data"].([]any) {
		if _, has := row.(map[string]any)["metadata"]; has {
			t.Errorf("a list row carries metadata: %v", row)
		}
	}

	// The cursor the request carries reaches the store as the filter's cursor.
	code, body = fx.do(t, serverLogAdminInfo(), "/api/v1/admin/logs?limit=2&cursor="+fx.otherEntry.ID.String())
	if code != http.StatusOK {
		t.Fatalf("status %d: %v", code, body)
	}
	if fx.store.gotFilter.Cursor == nil || *fx.store.gotFilter.Cursor != fx.otherEntry.ID {
		t.Errorf("the store's cursor = %v, want the request's", fx.store.gotFilter.Cursor)
	}

	// An empty result is an empty array, never null, and no more rows.
	fx.store.entries = nil
	code, body = fx.do(t, serverLogAdminInfo(), "/api/v1/admin/logs")
	if code != http.StatusOK {
		t.Fatalf("status %d: %v", code, body)
	}
	if rows, ok := body["data"].([]any); !ok || len(rows) != 0 {
		t.Errorf("data = %#v, want []", body["data"])
	}
	meta = body["meta"].(map[string]any)
	if meta["cursor"] != "" || meta["has_more"] != false {
		t.Errorf("meta = %v, want an empty cursor and no more", meta)
	}
}

func TestServerLogHandler_AdminList_DefaultLimit(t *testing.T) {
	fx := newLogHTTPFixture(t)
	if code, body := fx.do(t, serverLogAdminInfo(), "/api/v1/admin/logs"); code != http.StatusOK {
		t.Fatalf("status %d: %v", code, body)
	}
	if fx.store.gotFilter.Limit != model.DefaultServerLogPageLimit {
		t.Errorf("limit = %d, want the default %d", fx.store.gotFilter.Limit, model.DefaultServerLogPageLimit)
	}
	fx.do(t, serverLogAdminInfo(), "/api/v1/admin/logs?limit=100000")
	if fx.store.gotFilter.Limit != model.MaxServerLogPageLimit {
		t.Errorf("limit = %d, want it clamped to %d", fx.store.gotFilter.Limit, model.MaxServerLogPageLimit)
	}
}

func TestServerLogHandler_AdminList_ParsesEveryFilter(t *testing.T) {
	fx := newLogHTTPFixture(t)
	user, key, session, cursor := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	from, to := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 12, 2, 12, 30, 0, 0, time.UTC)
	q := url.Values{
		"from": {from.Format(time.RFC3339)}, "to": {to.Format(time.RFC3339)},
		"kind": {"api,task"}, "actor_type": {"user,agent_session"}, "status_class": {"4xx,5xx"},
		"user": {user.String()}, "key_id": {key.String()}, "session_id": {session.String()},
		"method": {"post"}, "q": {"  Items_1  "}, "request_id": {"req-1"}, "item": {"ACME-7"},
		"outcome": {"error"}, "namespace": {"acme"}, "cursor": {cursor.String()}, "limit": {"25"},
	}
	code, body := fx.do(t, serverLogAdminInfo(), "/api/v1/admin/logs?"+q.Encode())
	if code != http.StatusOK {
		t.Fatalf("status %d: %v", code, body)
	}
	f := fx.store.gotFilter
	check := func(name string, ok bool) {
		t.Helper()
		if !ok {
			t.Errorf("filter %s is wrong: %+v", name, f)
		}
	}
	check("from", f.From != nil && f.From.Equal(from))
	check("to", f.To != nil && f.To.Equal(to))
	check("kind", slices.Equal(f.Kinds, []string{"api", "task"}))
	check("actor_type", slices.Equal(f.ActorTypes, []string{"user", "agent_session"}))
	check("status_class", slices.Equal(f.StatusClasses, []int{4, 5}))
	check("user", f.UserID != nil && *f.UserID == user)
	check("key_id", f.KeyID != nil && *f.KeyID == key)
	check("session_id", f.SessionID != nil && *f.SessionID == session)
	check("method", f.Method == "POST")
	check("q", f.Q == "Items_1")
	check("request_id", f.RequestID == "req-1")
	check("item", f.Item == "ACME-7")
	check("outcome", f.Outcome == "error")
	check("namespace", f.NamespaceID != nil && *f.NamespaceID == fx.acme.ID && !f.NoNamespace)
	check("cursor", f.Cursor != nil && *f.Cursor == cursor)
	check("limit", f.Limit == 25)

	// A request ID is stored as a canonical UUID, so the filter is canonicalised too.
	const requestID = "0190A000-0000-7000-8000-00000000ABCD"
	fx.do(t, serverLogAdminInfo(), "/api/v1/admin/logs?request_id="+requestID)
	if got := fx.store.gotFilter.RequestID; got != "0190a000-0000-7000-8000-00000000abcd" {
		t.Errorf("request_id=%s: filter = %q, want it in lower case", requestID, got)
	}

	fx.do(t, serverLogAdminInfo(), "/api/v1/admin/logs?namespace=none")
	if fx.store.gotFilter.NamespaceID != nil || !fx.store.gotFilter.NoNamespace {
		t.Errorf("namespace=none: filter = %+v, want NoNamespace", fx.store.gotFilter)
	}
	if code, body := fx.do(t, serverLogAdminInfo(), "/api/v1/admin/logs?namespace=ghost"); code != http.StatusNotFound {
		t.Errorf("namespace=ghost: %d %v, want 404", code, body)
	}
}

func TestServerLogHandler_AdminList_BadParams(t *testing.T) {
	fx := newLogHTTPFixture(t)
	long := make([]byte, 201)
	for i := range long {
		long[i] = 'x'
	}
	for _, c := range []struct{ name, query string }{
		{"kind", "kind=foo"},
		{"one bad kind among good ones", "kind=api,foo"},
		{"actor_type", "actor_type=robot"},
		{"status_class", "status_class=6xx"},
		{"status_class 1xx", "status_class=1xx"},
		{"outcome", "outcome=maybe"},
		{"from", "from=yesterday"},
		{"to", "to=2026-12-01"},
		{"from after to", "from=2026-12-02T00:00:00Z&to=2026-12-01T00:00:00Z"},
		{"user", "user=notauuid"},
		{"key_id", "key_id=notauuid"},
		{"session_id", "session_id=notauuid"},
		{"cursor", "cursor=x"},
		{"limit negative", "limit=-1"},
		{"limit zero", "limit=0"},
		{"limit text", "limit=lots"},
		{"q too long", "q=" + string(long)},
	} {
		t.Run(c.name, func(t *testing.T) {
			code, body := fx.do(t, serverLogAdminInfo(), "/api/v1/admin/logs?"+c.query)
			if code != http.StatusBadRequest || serverLogErrorCode(body) != CodeValidationError {
				t.Errorf("%d %v, want 400 %s", code, body, CodeValidationError)
			}
		})
	}
	if fx.store.lists != 0 {
		t.Errorf("the store was queried %d times for invalid requests", fx.store.lists)
	}
	// A 200-rune q is accepted, counted in runes and not bytes.
	runes := make([]rune, 200)
	for i := range runes {
		runes[i] = 'é'
	}
	if code, body := fx.do(t, serverLogAdminInfo(), "/api/v1/admin/logs?q="+url.QueryEscape(string(runes))); code != http.StatusOK {
		t.Errorf("a 200-rune q: %d %v, want 200", code, body)
	}
}

func TestServerLogHandler_AdminGet_ReturnsMetadata(t *testing.T) {
	fx := newLogHTTPFixture(t)
	code, body := fx.do(t, serverLogAdminInfo(), "/api/v1/admin/logs/"+fx.acmeEntry.ID.String())
	if code != http.StatusOK {
		t.Fatalf("status %d: %v", code, body)
	}
	data := body["data"].(map[string]any)
	if data["id"] != fx.acmeEntry.ID.String() || data["metadata"].(map[string]any)["detail"] != "acme" {
		t.Errorf("data = %v, want the entry with its metadata", data)
	}
	if code, _ := fx.do(t, serverLogAdminInfo(), "/api/v1/admin/logs/"+uuid.NewString()); code != http.StatusNotFound {
		t.Errorf("unknown ID: %d, want 404", code)
	}
	if code, body := fx.do(t, serverLogAdminInfo(), "/api/v1/admin/logs/not-a-uuid"); code != http.StatusBadRequest || serverLogErrorCode(body) != CodeValidationError {
		t.Errorf("malformed ID: %d %v, want 400", code, body)
	}
}

// A malformed entry ID is checked after the access check, so a caller who may
// not read the entry learns nothing from the ID's shape: they get the same
// 403 or 404 as for a well-formed one. An authorised caller gets the 400.
func TestServerLogHandler_Get_BadIDAnsweredAfterTheAccessCheck(t *testing.T) {
	fx := newLogHTTPFixture(t)
	for _, tc := range []struct {
		who      string
		info     *model.AuthInfo
		target   string
		wantCode int
		wantErr  string
	}{
		{"a plain user", fx.nobody, "/api/v1/admin/logs/not-a-uuid", http.StatusForbidden, CodeForbidden},
		{"a non-member", fx.nobody, "/api/v1/namespaces/acme/logs/not-a-uuid", http.StatusNotFound, CodeNotFound},
		{"a member without the role", fx.acmeMember, "/api/v1/namespaces/acme/logs/not-a-uuid", http.StatusForbidden, CodeForbidden},
		{"an unknown namespace", fx.acmeAdmin, "/api/v1/namespaces/ghost/logs/not-a-uuid", http.StatusNotFound, CodeNotFound},
	} {
		code, body := fx.do(t, tc.info, tc.target)
		if code != tc.wantCode || serverLogErrorCode(body) != tc.wantErr {
			t.Errorf("GET %s as %s: %d %v, want %d %s", tc.target, tc.who, code, body, tc.wantCode, tc.wantErr)
		}
	}

	want := `{"error":{"code":"` + CodeValidationError + `","message":"invalid log entry ID"}}`
	for _, tc := range []struct {
		who    string
		info   *model.AuthInfo
		target string
	}{
		{"a system admin", serverLogAdminInfo(), "/api/v1/admin/logs/not-a-uuid"},
		{"the namespace's admin", fx.acmeAdmin, "/api/v1/namespaces/acme/logs/not-a-uuid"},
		{"a system admin", serverLogAdminInfo(), "/api/v1/namespaces/acme/logs/not-a-uuid"},
	} {
		code, body := fx.do(t, tc.info, tc.target)
		if got := serverLogMustJSON(t, body); code != http.StatusBadRequest || got != want {
			t.Errorf("GET %s as %s: %d %s, want 400 %s", tc.target, tc.who, code, got, want)
		}
	}
}

func TestServerLogHandler_AdminStats(t *testing.T) {
	fx := newLogHTTPFixture(t)
	oldest := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	fx.store.stats = model.ServerLogStats{TotalBytes: 2048, Entries: 12, OldestAt: &oldest}
	code, body := fx.do(t, serverLogAdminInfo(), "/api/v1/admin/logs/stats")
	if code != http.StatusOK {
		t.Fatalf("status %d: %v", code, body)
	}
	data := body["data"].(map[string]any)
	if data["total_bytes"] != float64(2048) || data["entries"] != float64(12) ||
		data["oldest_at"] != "2026-12-01T08:00:00Z" || data["pending"] != nil {
		t.Errorf("data = %v", data)
	}
	if _, has := data["pending"]; !has {
		t.Error("pending is missing, want an explicit null without NATS")
	}
}

func TestServerLogHandler_NamespaceList_MemberForbidden(t *testing.T) {
	fx := newLogHTTPFixture(t)
	code, body := fx.do(t, fx.acmeMember, "/api/v1/namespaces/acme/logs")
	if code != http.StatusForbidden || serverLogErrorCode(body) != CodeForbidden {
		t.Errorf("a plain member: %d %v, want 403", code, body)
	}
	code, body = fx.do(t, fx.acmeMember, "/api/v1/namespaces/acme/logs/"+fx.acmeEntry.ID.String())
	if code != http.StatusForbidden || serverLogErrorCode(body) != CodeForbidden {
		t.Errorf("a plain member's detail: %d %v, want 403", code, body)
	}
	if fx.store.lists != 0 {
		t.Error("the store was queried for a plain member")
	}
}

func TestServerLogHandler_NamespaceList_NonMemberNotFound(t *testing.T) {
	fx := newLogHTTPFixture(t)
	for _, target := range []string{
		"/api/v1/namespaces/acme/logs", "/api/v1/namespaces/ghost/logs",
		"/api/v1/namespaces/acme/logs/" + fx.acmeEntry.ID.String(),
	} {
		code, body := fx.do(t, fx.nobody, target)
		if code != http.StatusNotFound || serverLogErrorCode(body) != CodeNotFound {
			t.Errorf("GET %s as a non-member: %d %v, want 404", target, code, body)
		}
	}
	// A namespace admin of acme has no standing in "other".
	if code, _ := fx.do(t, fx.acmeAdmin, "/api/v1/namespaces/other/logs"); code != http.StatusNotFound {
		t.Errorf("another namespace's log: %d, want 404", code)
	}
	if fx.store.lists != 0 {
		t.Error("the store was queried for a non-member")
	}
}

// The store holds entries of acme, of other and with no namespace. Nothing in
// the query string widens what a namespace admin sees.
func TestServerLogHandler_NamespaceList_OnlyOwnNamespace(t *testing.T) {
	fx := newLogHTTPFixture(t)
	want := []string{fx.acmeEntry.ID.String()}
	for _, query := range []string{
		"", "?namespace=other", "?namespace=none", "?namespace=acme", "?namespace=", "?namespace=other&namespace=none",
		"?namespace_id=" + fx.other.ID.String(), "?namespace_slug=other", "?no_namespace=true",
	} {
		code, body := fx.do(t, fx.acmeAdmin, "/api/v1/namespaces/acme/logs"+query)
		if code != http.StatusOK {
			t.Fatalf("GET %q: %d %v", query, code, body)
		}
		if got := serverLogDataIDs(t, body); !slices.Equal(got, want) {
			t.Errorf("GET %q returned %v, want only acme's entry %v", query, got, want)
		}
		f := fx.store.gotFilter
		if f.NamespaceID == nil || *f.NamespaceID != fx.acme.ID || f.NoNamespace {
			t.Errorf("GET %q: the store received %+v, want acme's ID and NoNamespace off", query, f)
		}
	}
	// The other namespace's entry says "acme" in its stored slug: the slug is
	// not what the filter reads, so acme's list still holds one entry (above).
	// Filters narrow within the namespace and still apply.
	code, body := fx.do(t, fx.acmeAdmin, "/api/v1/namespaces/acme/logs?kind=api&limit=1")
	if code != http.StatusOK || len(serverLogDataIDs(t, body)) != 1 || fx.store.gotFilter.Kinds[0] != "api" {
		t.Errorf("a narrowing filter: %d %v", code, body)
	}
}

func TestServerLogHandler_NamespaceGet_OtherNamespaceIs404(t *testing.T) {
	fx := newLogHTTPFixture(t)
	for name, e := range map[string]model.ServerLogEntry{"another namespace's": fx.otherEntry, "a no-namespace": fx.noEntry} {
		code, body := fx.do(t, fx.acmeAdmin, "/api/v1/namespaces/acme/logs/"+e.ID.String())
		if code != http.StatusNotFound || serverLogErrorCode(body) != CodeNotFound {
			t.Errorf("%s entry: %d %v, want 404", name, code, body)
		}
		if _, has := body["data"]; has {
			t.Errorf("%s entry: the body holds data: %v", name, body)
		}
	}
	// Indistinguishable from an ID that does not exist.
	_, unknown := fx.do(t, fx.acmeAdmin, "/api/v1/namespaces/acme/logs/"+uuid.NewString())
	_, other := fx.do(t, fx.acmeAdmin, "/api/v1/namespaces/acme/logs/"+fx.otherEntry.ID.String())
	if a, b := serverLogMustJSON(t, unknown), serverLogMustJSON(t, other); a != b {
		t.Errorf("an unknown ID answers %s but another namespace's entry %s", a, b)
	}
	code, body := fx.do(t, fx.acmeAdmin, "/api/v1/namespaces/acme/logs/"+fx.acmeEntry.ID.String())
	if code != http.StatusOK || body["data"].(map[string]any)["metadata"] == nil {
		t.Errorf("own entry: %d %v, want 200 with metadata", code, body)
	}
}

func TestServerLogHandler_NamespaceList_SystemAdminAllowed(t *testing.T) {
	fx := newLogHTTPFixture(t)
	code, body := fx.do(t, serverLogAdminInfo(), "/api/v1/namespaces/acme/logs?namespace=none")
	if code != http.StatusOK {
		t.Fatalf("status %d: %v", code, body)
	}
	if got, want := serverLogDataIDs(t, body), []string{fx.acmeEntry.ID.String()}; !slices.Equal(got, want) {
		t.Errorf("ids = %v, want %v", got, want)
	}
	if code, _ := fx.do(t, serverLogAdminInfo(), "/api/v1/namespaces/acme/logs/"+fx.acmeEntry.ID.String()); code != http.StatusOK {
		t.Errorf("detail as a system admin: %d, want 200", code)
	}
	if code, _ := fx.do(t, serverLogAdminInfo(), "/api/v1/namespaces/ghost/logs"); code != http.StatusNotFound {
		t.Errorf("unknown namespace as a system admin: %d, want 404", code)
	}
}

func serverLogMustJSON(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

type logActivityRecorder struct {
	mu    sync.Mutex
	names []string
}

func (r *logActivityRecorder) Record(_ context.Context, e model.ServerLogEntry) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.names = append(r.names, e.Name)
}

// The log's own reads that succeed are not recorded: the Logging middleware's skip list
// compares the matched route pattern, so the patterns chi yields for these
// routes must be exactly the ones it names.
func TestServerLogHandler_OwnReadsAreNotRecorded(t *testing.T) {
	fx := newLogHTTPFixture(t)
	rec := &logActivityRecorder{}
	r := chi.NewRouter()
	r.Use(middleware.Logging(zerolog.Nop(), rec, nil))
	mountServerLogRoutes(r, NewServerLogHandler(service.NewServerLogService(service.ServerLogDeps{
		Store:      fx.store,
		Namespaces: logHTTPNamespaces{bySlug: map[string]*model.Namespace{"acme": fx.acme}},
		NSMembers:  logHTTPMembers{},
	})))
	r.Get("/api/v1/other", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })

	id := fx.acmeEntry.ID.String()
	for _, target := range []string{
		"/api/v1/admin/logs", "/api/v1/admin/logs/", "/api/v1/admin/logs/stats", "/api/v1/admin/logs/" + id,
		"/api/v1/namespaces/acme/logs", "/api/v1/namespaces/acme/logs/" + id,
	} {
		req := httptest.NewRequest(http.MethodGet, target, nil)
		req = req.WithContext(model.ContextWithAuthInfo(req.Context(), serverLogAdminInfo()))
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != http.StatusOK && w.Code != http.StatusMovedPermanently {
			t.Errorf("GET %s: %d %s, want it routed", target, w.Code, w.Body.String())
		}
	}
	if len(rec.names) != 0 {
		t.Errorf("the log's own reads were recorded as %v, want nothing", rec.names)
	}

	// Not vacuous: another route is recorded by the same middleware.
	r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/api/v1/other", nil))
	if !slices.Equal(rec.names, []string{"/api/v1/other"}) {
		t.Errorf("recorded = %v, want the other route's entry", rec.names)
	}
}
