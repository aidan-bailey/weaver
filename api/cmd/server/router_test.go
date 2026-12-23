package main

import (
	"net/http"
	"slices"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/aidan-bailey/weaver/internal/config"
	"github.com/aidan-bailey/weaver/internal/handler"
)

// unservedRouter is the API's router built with zero-value deps. It never serves
// a request: a value is real only where registering the routes reads it.
func unservedRouter() chi.Router {
	return newRouter(routerDeps{
		cfg:        &config.Config{},                                             // body and rate limits
		gitHandler: handler.NewGitHandler(nil, nil, handler.GitHandlerOptions{}), // its Routes reads the body caps
	})
}

// walkRoutes returns every route of the API under its routeKey, sorted.
func walkRoutes(t *testing.T) []string {
	t.Helper()

	r := unservedRouter()

	var routes []string
	err := chi.Walk(r, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		routes = append(routes, routeKey(method, route))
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

	// A new route raises this count, and goes in one of agent_routes.go's lists:
	// closed to agents, unless an agent needs it.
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
