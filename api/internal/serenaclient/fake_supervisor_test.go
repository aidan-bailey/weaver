package serenaclient

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

const (
	fakeToken  = "fake-token"
	fakeCommit = "0123456789abcdef0123456789abcdef01234567"
)

// recordedCall is one fixture: a tool, the arguments it was called with, and
// what Serena answered.
type recordedCall struct {
	Tool      string         `json:"tool"`
	Arguments map[string]any `json:"arguments"`
	IsError   bool           `json:"isError"`
	Text      string         `json:"text"`
}

type statusAnswer struct {
	code int
	body string
}

// fakeSupervisor stands in for the supervisor: bearer-token auth, the status
// answers of a repository that is not ready, and an MCP server whose tools
// answer with the recorded fixtures. Set the knobs before the first call.
type fakeSupervisor struct {
	*httptest.Server
	mcp http.Handler

	fixtures []recordedCall

	// status answers a repository's requests with a code and body instead of
	// proxying them.
	status map[uuid.UUID]statusAnswer
	// callStatus and closeStatus answer a repository's tool calls and DELETEs
	// with a code and body, as the supervisor does once the session exists. Only
	// a request that carries Mcp-Session-Id is answered, so opening the session
	// still works.
	callStatus  map[uuid.UUID]statusAnswer
	closeStatus map[uuid.UUID]statusAnswer
	// hook runs before proxying; it answers the request itself when it
	// returns true.
	hook func(w http.ResponseWriter, r *http.Request) bool
	// answer overrides the fixtures: it answers a tool call when it returns
	// true.
	answer func(tool string, args map[string]any) (*mcp.CallToolResult, bool)
	// block, when non-nil, holds every tool handler until it is closed or the
	// request ends.
	block chan struct{}
	// blockRepos holds the tool handlers of the repositories it names, as block
	// holds every one's.
	blockRepos map[uuid.UUID]chan struct{}
	// hangFirst makes the first tool call wait until its request ends, never
	// for a lift; later calls answer. firstEnded is closed when it has.
	hangFirst  bool
	firstEnded chan struct{}
	stop       chan struct{} // closed at cleanup, so a hung call never keeps the server open
	// noCommit leaves X-Weaver-Commit off proxied responses.
	noCommit bool

	mu        sync.Mutex
	inits     map[uuid.UUID]int
	deletes   map[uuid.UUID]int
	toolCalls int
}

func newFakeSupervisor(t *testing.T) *fakeSupervisor {
	t.Helper()
	f := &fakeSupervisor{
		status:  map[uuid.UUID]statusAnswer{},
		stop:    make(chan struct{}),
		inits:   map[uuid.UUID]int{},
		deletes: map[uuid.UUID]int{},
	}
	f.loadFixtures(t)

	mcpServer := server.NewMCPServer("fake-serena", "1")
	schema := json.RawMessage(`{"type":"object"}`)
	for _, name := range []string{"find_symbol", "find_referencing_symbols"} {
		mcpServer.AddTool(mcp.NewToolWithRawSchema(name, "fake "+name, schema), f.handleTool(name))
	}
	// Stateful, as Serena is: initialize hands out a session id the client closes.
	// The handler does not check the path itself, so the wrapper's /repos/<id>/mcp
	// reaches it as it is.
	f.mcp = server.NewStreamableHTTPServer(mcpServer, server.WithStateful(true))

	f.Server = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.Server.Close)
	t.Cleanup(func() { close(f.stop) }) // runs first
	return f
}

func (f *fakeSupervisor) loadFixtures(t *testing.T) {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(fixtureDir, "*.json"))
	noErr(t, err)
	isTrue(t, len(paths) > 0, "no fixtures found")
	for _, p := range paths {
		raw, err := os.ReadFile(p)
		noErr(t, err)
		var rc recordedCall
		noErr(t, json.Unmarshal(raw, &rc))
		f.fixtures = append(f.fixtures, rc)
	}
}

// repoOf reads <id> from /repos/<id>/mcp.
func repoOf(path string) (uuid.UUID, bool) {
	rest, ok := strings.CutPrefix(path, "/repos/")
	if !ok {
		return uuid.Nil, false
	}
	idText, tail, _ := strings.Cut(rest, "/")
	id, err := uuid.Parse(idText)
	return id, err == nil && tail == "mcp"
}

func (f *fakeSupervisor) serve(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "Bearer "+fakeToken {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"error":"unauthorized"}`)
		return
	}
	id, ok := repoOf(r.URL.Path)
	if !ok {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"error":"not found"}`)
		return
	}
	if ans, ok := f.status[id]; ok {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(ans.code)
		_, _ = io.WriteString(w, ans.body)
		return
	}
	if f.hook != nil && f.hook(w, r) {
		return
	}
	f.count(id, r)
	if ans, ok := f.sessionAnswer(id, r); ok {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(ans.code)
		_, _ = io.WriteString(w, ans.body)
		return
	}
	if !f.noCommit {
		w.Header().Set(commitHeader, fakeCommit)
	}
	f.mcp.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), repoKey{}, id)))
}

// repoKey carries the repository of a request to the tool handlers.
type repoKey struct{}

// count tallies initializations and DELETEs per repository.
func (f *fakeSupervisor) count(id uuid.UUID, r *http.Request) {
	switch r.Method {
	case http.MethodDelete:
		f.mu.Lock()
		f.deletes[id]++
		f.mu.Unlock()
	case http.MethodPost:
		if requestMethod(r) == "initialize" {
			f.mu.Lock()
			f.inits[id]++
			f.mu.Unlock()
		}
	}
}

// sessionAnswer is the callStatus or closeStatus answer for a request of an
// open session, when there is one.
func (f *fakeSupervisor) sessionAnswer(id uuid.UUID, r *http.Request) (statusAnswer, bool) {
	if r.Header.Get("Mcp-Session-Id") == "" {
		return statusAnswer{}, false
	}
	switch {
	case r.Method == http.MethodPost && requestMethod(r) == "tools/call":
		ans, ok := f.callStatus[id]
		return ans, ok
	case r.Method == http.MethodDelete:
		ans, ok := f.closeStatus[id]
		return ans, ok
	}
	return statusAnswer{}, false
}

// requestMethod reads the JSON-RPC method of a request's body and leaves the
// body readable.
func requestMethod(r *http.Request) string {
	body, _ := io.ReadAll(r.Body)
	r.Body = io.NopCloser(bytes.NewReader(body))
	var msg struct {
		Method string `json:"method"`
	}
	_ = json.Unmarshal(body, &msg)
	return msg.Method
}

func (f *fakeSupervisor) initializations(id uuid.UUID) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.inits[id]
}

func (f *fakeSupervisor) deleteCount(id uuid.UUID) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.deletes[id]
}

func (f *fakeSupervisor) toolCallCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.toolCalls
}

func (f *fakeSupervisor) handleTool(tool string) server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		f.mu.Lock()
		f.toolCalls++
		first := f.toolCalls == 1
		f.mu.Unlock()
		if first && f.hangFirst {
			select {
			case <-ctx.Done():
				close(f.firstEnded)
			case <-f.stop:
			}
			return nil, ctx.Err()
		}
		for _, ch := range []chan struct{}{f.block, f.blockRepos[ctx.Value(repoKey{}).(uuid.UUID)]} {
			if ch == nil {
				continue
			}
			select {
			case <-ch:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		args := req.GetArguments()
		if f.answer != nil {
			if res, ok := f.answer(tool, args); ok {
				return res, nil
			}
		}
		for _, fx := range f.fixtures {
			if fx.Tool == tool && sameJSON(fx.Arguments, args) {
				if fx.IsError {
					return mcp.NewToolResultError(fx.Text), nil
				}
				return mcp.NewToolResultText(fx.Text), nil
			}
		}
		got, _ := json.Marshal(args)
		return mcp.NewToolResultError("unexpected arguments: " + string(got)), nil
	}
}

// sameJSON compares two values as decoded JSON.
func sameJSON(a, b any) bool {
	norm := func(v any) any {
		raw, _ := json.Marshal(v)
		var out any
		_ = json.Unmarshal(raw, &out)
		return out
	}
	return reflect.DeepEqual(norm(a), norm(b))
}
