package main

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/aidan-bailey/weaver/internal/config"
	"github.com/aidan-bailey/weaver/internal/handler"
)

// walkRoutes returns every route of the API as "METHOD /pattern", sorted, with
// trailing slashes trimmed. The router is built with zero-value deps and never
// serves a request: a value is real only where registering the routes reads it.
func walkRoutes(t *testing.T) []string {
	t.Helper()

	r := newRouter(routerDeps{
		cfg:        &config.Config{},                                             // body and rate limits
		gitHandler: handler.NewGitHandler(nil, nil, handler.GitHandlerOptions{}), // its Routes reads the body caps
	})

	var routes []string
	err := chi.Walk(r, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		if trimmed := strings.TrimRight(route, "/"); trimmed != "" {
			route = trimmed
		}
		routes = append(routes, method+" "+route)
		return nil
	})
	if err != nil {
		t.Fatalf("walking the router: %v", err)
	}
	slices.Sort(routes)
	return routes
}

func TestRouter_BuildsAndWalks(t *testing.T) {
	routes := walkRoutes(t)

	if len(routes) != 423 {
		t.Errorf("router has %d routes, want 423", len(routes))
	}
	for _, want := range []string{
		"GET /healthz",
		"POST /api/v1/auth/login",
		"PATCH /api/v1/{namespace}/projects/{projectKey}/items/{itemNumber}",
		"POST /git/{repoId}/{name}/git-receive-pack",
	} {
		if !slices.Contains(routes, want) {
			t.Errorf("route %q is missing", want)
		}
	}
}
