package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

// fakeAPI stands in for the Weaver API in a tool test. Register the routes a
// tool should call; any other request fails the test. Tests that use it must
// not run in parallel: it sets the environment and the lookup cache.
type fakeAPI struct {
	t        *testing.T
	srv      *httptest.Server
	mu       sync.Mutex
	routes   map[string]http.HandlerFunc
	patterns []patternRoute
	calls    []apiCall
}

type patternRoute struct {
	method string
	prefix string
	fn     http.HandlerFunc
}

// apiCall is one request the fake received.
type apiCall struct {
	Method, Path, Query, Body string
}

// newFakeAPI starts the fake, points the tools at it with no home namespace,
// and empties the lookup cache.
func newFakeAPI(t *testing.T) *fakeAPI {
	t.Helper()
	f := &fakeAPI{t: t, routes: map[string]http.HandlerFunc{}}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	t.Setenv("WEAVER_URL", f.srv.URL)
	t.Setenv("WEAVER_API_KEY", "wvk_test")
	t.Setenv("WEAVER_NAMESPACE", "")
	resetLookups()
	t.Cleanup(resetLookups)
	return f
}

func (f *fakeAPI) serve(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	f.calls = append(f.calls, apiCall{Method: r.Method, Path: r.URL.Path, Query: r.URL.RawQuery, Body: string(body)})
	fn, ok := f.routes[r.Method+" "+r.URL.Path]
	if !ok {
		for _, p := range f.patterns {
			if p.method == r.Method && strings.HasPrefix(r.URL.Path, p.prefix) {
				fn, ok = p.fn, true
				break
			}
		}
	}
	f.mu.Unlock()
	if !ok {
		f.t.Errorf("unexpected request: %s %s", r.Method, r.URL.RequestURI())
		writeAPIError(w, http.StatusNotFound, "not found")
		return
	}
	r.Body = io.NopCloser(strings.NewReader(string(body)))
	fn(w, r)
}

// on registers a handler for an exact "METHOD /path".
func (f *fakeAPI) on(route string, fn http.HandlerFunc) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.routes[route] = fn
}

// onPrefix registers a handler for every path of the method that starts with
// prefix; exact routes win.
func (f *fakeAPI) onPrefix(method, prefix string, fn http.HandlerFunc) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.patterns = append(f.patterns, patternRoute{method, prefix, fn})
}

// data makes route answer 200 with {"data": v}.
func (f *fakeAPI) data(route string, v any) {
	f.on(route, func(w http.ResponseWriter, _ *http.Request) { writeAPIData(w, v, nil) })
}

// fails makes route answer with an API error.
func (f *fakeAPI) fails(route string, status int, message string) {
	f.on(route, func(w http.ResponseWriter, _ *http.Request) { writeAPIError(w, status, message) })
}

// projects registers the cross-namespace project list, which reference
// resolution reads. Each entry is "namespace/KEY".
func (f *fakeAPI) projects(refs ...string) {
	list := make([]map[string]any, len(refs))
	for i, ref := range refs {
		ns, key, _ := strings.Cut(ref, "/")
		list[i] = map[string]any{"key": key, "name": key + " project", "namespace_slug": ns}
	}
	f.data("GET /api/v1/projects", list)
}

// requests returns every request received, as "METHOD /path" (with "?query"
// when there is one).
func (f *fakeAPI) requests() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]string, len(f.calls))
	for i, c := range f.calls {
		out[i] = c.Method + " " + c.Path
		if c.Query != "" {
			out[i] += "?" + c.Query
		}
	}
	return out
}

// sent returns the calls whose "METHOD /path" starts with prefix.
func (f *fakeAPI) sent(prefix string) []apiCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []apiCall
	for _, c := range f.calls {
		if strings.HasPrefix(c.Method+" "+c.Path, prefix) {
			out = append(out, c)
		}
	}
	return out
}

// bodyOf decodes a call's JSON body.
func bodyOf(t *testing.T, c apiCall) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(c.Body), &m); err != nil {
		t.Fatalf("decoding body of %s %s: %v (%q)", c.Method, c.Path, err, c.Body)
	}
	return m
}

func writeAPIData(w http.ResponseWriter, v any, meta map[string]any) {
	w.Header().Set("Content-Type", "application/json")
	resp := map[string]any{"data": v}
	if meta != nil {
		resp["meta"] = meta
	}
	_ = json.NewEncoder(w).Encode(resp)
}

func writeAPIError(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"code": "error", "message": message}})
}

// runTool runs a tool handler with args, as the MCP server would after
// decoding a request, and returns its text and whether it is an error result.
func runTool(t *testing.T, handle server.ToolHandlerFunc, args map[string]any) (string, bool) {
	t.Helper()
	// Round-trip through JSON so the handler sees what a client sends: float64
	// numbers and []any lists.
	raw, err := json.Marshal(args)
	if err != nil {
		t.Fatalf("encoding args: %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("decoding args: %v", err)
	}
	var req mcp.CallToolRequest
	req.Params.Arguments = decoded
	result, err := handle(context.Background(), req)
	if err != nil {
		t.Fatalf("handler returned an error: %v", err)
	}
	var sb strings.Builder
	for _, c := range result.Content {
		text, ok := c.(mcp.TextContent)
		if !ok {
			t.Fatalf("unexpected content type %T", c)
		}
		sb.WriteString(text.Text)
	}
	return sb.String(), result.IsError
}
