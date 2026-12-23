package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/config"
	"github.com/aidan-bailey/weaver/internal/handler"
	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/serverlog"
	"github.com/aidan-bailey/weaver/internal/service"
)

func TestRouter_EveryRouteClassifiedForAgents(t *testing.T) {
	routes := walkRoutes(t)

	for _, route := range routes {
		open, closed := agentOpenRoutes[route], agentClosedRoutes[route]
		switch {
		case !open && !closed:
			t.Errorf("route %q is in neither list of agent_routes.go: add it to agentClosedRoutes, unless an agent needs it", route)
		case open && closed:
			t.Errorf("route %q is in both agentOpenRoutes and agentClosedRoutes: keep it in one", route)
		}
	}
	for name, list := range map[string]map[string]bool{"agentOpenRoutes": agentOpenRoutes, "agentClosedRoutes": agentClosedRoutes} {
		for route, listed := range list {
			if !listed {
				t.Errorf("%s has %q as false: remove it, and list the route in the other map", name, route)
			}
			if !slices.Contains(routes, route) {
				t.Errorf("%s has %q, which is not a route: remove it", name, route)
			}
		}
	}
}

func TestAgentRoutes_OpenListIsTheDesigns(t *testing.T) {
	const project = "/api/v1/{namespace}/projects/{projectKey}"

	// Opening a route to agents is a decision about the wall: change the count
	// with the design's table, not to make the test pass.
	if len(agentOpenRoutes) != 84 {
		t.Errorf("agentOpenRoutes has %d routes, want 84", len(agentOpenRoutes))
	}
	if route := "POST " + project + "/items/{itemNumber}/agent-session/land"; !agentOpenRoutes[route] {
		t.Errorf("%q is not open", route)
	}
	for _, route := range []string{
		"POST " + project + "/items/{itemNumber}/agent-session/send",
		"POST " + project + "/pull-requests/{repoId}/{number}/merge",
		"GET /metrics",
		"POST /api/v1/user/api-keys",
		"POST " + project + "/members",
		"PATCH " + project,
	} {
		if agentOpenRoutes[route] {
			t.Errorf("%q is open", route)
		}
	}
}

// The gate's own answers, asked directly. In the router it runs only for a
// request that matched a route, since chi runs a group's middleware on its
// endpoints alone; TestAgentKey_ThroughTheRealRouter shows what a client gets.
func TestAgentGate(t *testing.T) {
	gate := agentGate(unservedRouter())
	const (
		project = "/api/v1/acme/projects/WEAV"
		repo    = "/api/v1/repositories/0193d3a5-7c1e-7b52-9c55-0d8f4a1b2c3d"
		pull    = project + "/pull-requests/0193d3a5-7c1e-7b52-9c55-0d8f4a1b2c3d/7"
	)

	for _, tc := range []struct {
		method, target string
		open           bool
	}{
		{"GET", "/api/v1/users", true},
		{"GET", "/api/v1/users?q=ada", true},
		{"GET", "/api/v1/users/search", false},
		{"POST", "/api/v1/users", false},
		{"HEAD", "/api/v1/users", false},
		{"get", "/api/v1/users", false},
		{"GET", "/api/v1/nope", false},
		{"GET", "/", false},

		// Nested routers: an open route and a closed one beside it.
		{"GET", project, true},
		{"PATCH", project, false},
		{"GET", project + "/items/12/comments", true},
		{"GET", project + "/items/12/comments/", true}, // chi serves it too
		{"GET", project + "/items/12/watchers", false},
		{"POST", project + "/items/12/agent-session/land", true},
		{"POST", project + "/items/12/agent-session/send", false},
		{"GET", project + "/items/12/agent-session", false},
		{"POST", pull + "/close", true},
		{"POST", pull + "/merge", false},
		{"GET", repo + "/memories/file", true},
		{"PUT", repo + "/memories/file", false},
		{"GET", project + "/members", true},
		{"POST", project + "/members", false},

		// An escaped slash is part of a segment, for chi and so for the gate.
		{"GET", "/api/v1/users%2Fsearch", false},
		{"GET", "/api/v1/ci-runs/summary", true},
		{"GET", "/api/v1/ci-runs%2Fsummary", false},
		{"GET", "/api/v1/repositories/a%2Fb/tree", true},
	} {
		if got := gate(httptest.NewRequest(tc.method, tc.target, nil)); got != tc.open {
			t.Errorf("%s %s: open = %v, want %v", tc.method, tc.target, got, tc.open)
		}
	}
}

// A trailing slash reaches the same handler on a nested router's root and
// nothing on a plain route. The gate has to follow chi in both.
func TestAgentGate_TrailingSlashFollowsChi(t *testing.T) {
	r := unservedRouter()
	gate := agentGate(r)

	for target, want := range map[string]string{
		"/api/v1/users/":      "",
		"/api/v1/namespaces/": "GET /api/v1/namespaces",
	} {
		key := ""
		if pattern := r.Find(chi.NewRouteContext(), http.MethodGet, target); pattern != "" {
			key = routeKey(http.MethodGet, pattern)
		}
		if key != want {
			t.Errorf("chi finds %q for %s, want %q", key, target, want)
		}
		if open := gate(httptest.NewRequest(http.MethodGet, target, nil)); open != (want != "") {
			t.Errorf("GET %s: open = %v, but chi finds %q", target, open, key)
		}
	}
}

// The lists are written in the patterns chi.Walk reports and the gate reads the
// ones Find reports. A request for each route has to be found under the walk's
// pattern, or an entry would never match.
func TestAgentGate_FindsEveryRouteAsWalked(t *testing.T) {
	r := unservedRouter()
	gate := agentGate(r)
	param := regexp.MustCompile(`\{[^}]+\}`)

	for _, route := range walkRoutes(t) {
		method, pattern, _ := strings.Cut(route, " ")
		target := param.ReplaceAllString(pattern, "some-value")

		if found := routeKey(method, r.Find(chi.NewRouteContext(), method, target)); found != route {
			t.Errorf("%s %s is found as %q, want %q", method, target, found, route)
		}
		if open := gate(httptest.NewRequest(method, target, nil)); open != agentOpenRoutes[route] {
			t.Errorf("%s: gate says %v, the list %v", route, open, agentOpenRoutes[route])
		}
	}
}

// The fakes hold what ValidateAPIKey and the handlers reached below read.
type gatedUsers struct {
	service.UserRepository
	byID map[uuid.UUID]*model.User
}

func (g gatedUsers) GetByID(_ context.Context, id uuid.UUID) (*model.User, error) {
	if u, ok := g.byID[id]; ok {
		return u, nil
	}
	return nil, model.ErrNotFound
}

func (gatedUsers) Search(context.Context, uuid.UUID, string) ([]model.UserWithNamespaces, error) {
	return nil, nil
}

type gatedKeys struct {
	service.APIKeyRepository
	byHash map[string]*model.APIKey
}

func (g gatedKeys) GetByKeyHash(_ context.Context, hash string) (*model.APIKey, error) {
	if k, ok := g.byHash[hash]; ok {
		return k, nil
	}
	return nil, model.ErrNotFound
}

func (gatedKeys) UpdateLastUsed(context.Context, uuid.UUID) error { return nil }

type noSettings struct{ service.UserSettingRepository }

func (noSettings) ListGlobal(context.Context, uuid.UUID) ([]model.UserSetting, error) {
	return nil, nil
}

type discardLogs struct{}

func (discardLogs) Write(context.Context, []model.ServerLogEntry) error { return nil }

// Requests with real keys through the whole router, so an agent user's key is
// shown to reach no handler but an open route's.
func TestAgentKey_ThroughTheRealRouter(t *testing.T) {
	const agentKey, personKey = "wvk_agent", "wvk_person"
	users := gatedUsers{byID: map[uuid.UUID]*model.User{}}
	keys := gatedKeys{byHash: map[string]*model.APIKey{}}
	for key, kind := range map[string]string{agentKey: model.UserKindAgent, personKey: model.UserKindPerson} {
		id := uuid.New()
		users.byID[id] = &model.User{ID: id, GlobalRole: model.RoleUser, IsActive: true, Kind: kind}
		keys.byHash[service.HashAPIKey(key)] = &model.APIKey{ID: uuid.New(), UserID: &id, Type: model.KeyTypeUser}
	}
	authService := service.NewAuthService(users, keys, nil, "test-secret-that-is-at-least-32!", time.Hour, nil)
	r := newRouter(routerDeps{
		cfg:          &config.Config{},
		activityLog:  serverlog.NewPipeline(serverlog.Options{Sink: discardLogs{}}),
		authService:  authService,
		auth:         handler.NewAuthHandler(authService, nil, nil, nil, "http://localhost:3000"),
		userSettings: handler.NewUserSettingHandler(service.NewUserSettingService(noSettings{}, nil, nil)),
		gitHandler:   handler.NewGitHandler(nil, nil, handler.GitHandlerOptions{}),
	})

	send := func(key, method, target string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, target, nil)
		if key != "" {
			req.Header.Set("Authorization", "Bearer "+key)
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}

	const closed = "agent_route_closed"
	for _, tc := range []struct {
		name, key, method, target string
		status                    int
		errorKey                  string
	}{
		{"open", agentKey, "GET", "/api/v1/users", 200, ""},

		{"closed", agentKey, "GET", "/api/v1/users/search", 403, closed},
		{"closed", agentKey, "POST", "/api/v1/user/api-keys", 403, closed},
		{"closed, nested", agentKey, "POST", "/api/v1/acme/projects/WEAV/items/12/agent-session/send", 403, closed},
		{"closed, trailing slash", agentKey, "GET", "/api/v1/user/preferences/", 403, closed},
		{"closed, outside /api/v1", agentKey, "GET", "/metrics", 403, closed},

		// The same requests from a person pass the gate. The 400 is the
		// handler's, for the missing body.
		{"person", personKey, "GET", "/api/v1/users/search", 200, ""},
		{"person", personKey, "POST", "/api/v1/user/api-keys", 400, ""},
		{"person, trailing slash", personKey, "GET", "/api/v1/user/preferences/", 200, ""},
	} {
		t.Run(tc.name+" "+tc.method+" "+tc.target, func(t *testing.T) {
			w := send(tc.key, tc.method, tc.target)

			var body struct {
				Error struct {
					Key string `json:"error_key"`
				} `json:"error"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
				t.Fatalf("answer = %d, not a handler's JSON: %v (body %q)", w.Code, err, w.Body)
			}
			if w.Code != tc.status || body.Error.Key != tc.errorKey {
				t.Errorf("answer = %d %q, want %d %q (body %s)", w.Code, body.Error.Key, tc.status, tc.errorKey, w.Body)
			}
		})
	}

	// The router answers these itself, before Auth runs and for every caller
	// alike, so no handler is reached. A change that makes one of them reach a
	// handler must fail here, and the body is what tells: a handler can answer
	// 404 or 405 too, with a body of its own.
	const notFound, notAllowed = "404 page not found\n", ""
	for _, tc := range []struct {
		name, key, method, target string
		status                    int
		body                      string
	}{
		{"no route", agentKey, "GET", "/api/v1/nope", 404, notFound},
		{"no route, encoded slash", agentKey, "GET", "/api/v1/users%2Fsearch", 404, notFound},
		{"no route, trailing slash", agentKey, "GET", "/api/v1/users/", 404, notFound},
		{"no such method", agentKey, "POST", "/api/v1/users", 405, notAllowed},
		{"no such method", agentKey, "HEAD", "/api/v1/users", 405, notAllowed},
		{"no route, no key", "", "GET", "/api/v1/nope", 404, notFound},
		{"no such method, no key", "", "POST", "/api/v1/users", 405, notAllowed},
	} {
		t.Run(tc.name+" "+tc.method+" "+tc.target, func(t *testing.T) {
			if w := send(tc.key, tc.method, tc.target); w.Code != tc.status || w.Body.String() != tc.body {
				t.Errorf("answer = %d %q, want the router's own %d %q", w.Code, w.Body, tc.status, tc.body)
			}
		})
	}
}
