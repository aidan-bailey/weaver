package loom

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// stub answers each "METHOD /path" with a status and body, and records the
// last request it saw.
type stub struct {
	routes map[string]struct {
		status int
		body   string
	}
	lastAuth  string
	lastBody  string
	lastQuery url.Values
}

func newStub(t *testing.T) (*stub, *Client) {
	t.Helper()
	s := &stub{routes: map[string]struct {
		status int
		body   string
	}{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.lastAuth = r.Header.Get("Authorization")
		b, _ := io.ReadAll(r.Body)
		s.lastBody = string(b)
		s.lastQuery = r.URL.Query()
		route, ok := s.routes[r.Method+" "+r.URL.Path]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"no such route"}`))
			return
		}
		w.WriteHeader(route.status)
		_, _ = w.Write([]byte(route.body))
	}))
	t.Cleanup(srv.Close)
	return s, New(srv.URL+"/", "secret")
}

func (s *stub) on(method, path string, status int, body string) {
	s.routes[method+" "+path] = struct {
		status int
		body   string
	}{status, body}
}

func TestWorkspaces(t *testing.T) {
	s, c := newStub(t)
	s.on("GET", "/api/v1/workspaces", 200, `[{"name":"weaver","label":"Weaver"}]`)
	ws, err := c.Workspaces(context.Background())
	if err != nil || len(ws) != 1 || ws[0] != (Workspace{Name: "weaver", Label: "Weaver"}) {
		t.Fatalf("got %+v, %v", ws, err)
	}
	if s.lastAuth != "Bearer secret" {
		t.Fatalf("auth header %q", s.lastAuth)
	}
}

func TestCreate(t *testing.T) {
	s, c := newStub(t)
	s.on("POST", "/api/v1/sessions", 201, `{"id":9007199254740991,"notices":null}`)
	id, err := c.Create(context.Background(), CreateRequest{
		Workspace: "weaver", Title: "[P-1] t", Prompt: "p",
		MCPServers: map[string]MCPServer{"weaver": {Command: "weaver-mcp", Env: map[string]string{"WEAVER_API_KEY": "k"}}},
	})
	if err != nil || id != 9007199254740991 {
		t.Fatalf("got %d, %v", id, err)
	}
	var body map[string]any
	if err := json.Unmarshal([]byte(s.lastBody), &body); err != nil {
		t.Fatal(err)
	}
	mcp := body["mcp_servers"].(map[string]any)["weaver"].(map[string]any)
	if body["workspace"] != "weaver" || mcp["command"] != "weaver-mcp" || mcp["env"].(map[string]any)["WEAVER_API_KEY"] != "k" {
		t.Fatalf("request body %s", s.lastBody)
	}
	if _, ok := mcp["args"]; ok {
		t.Fatal("empty args must be omitted")
	}
}

func TestCreate_NoID(t *testing.T) {
	s, c := newStub(t)
	s.on("POST", "/api/v1/sessions", 201, `{"notices":null}`)
	if _, err := c.Create(context.Background(), CreateRequest{}); err == nil {
		t.Fatal("a 201 without an id must be an error")
	}
}

func TestSession(t *testing.T) {
	s, c := newStub(t)
	raw := `{"id":7,"status":"Prompting","group":"needs_you","verdict":"needs_you","wait":{"reason":"question","detail":"d"},"asks":[]}`
	s.on("GET", "/api/v1/sessions/7", 200, raw)
	got, st, err := c.Session(context.Background(), 7)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != raw {
		t.Fatalf("raw JSON must pass through unchanged: %s", got)
	}
	want := SessionState{Status: "Prompting", Group: "needs_you", Verdict: "needs_you", WaitReason: "question"}
	if st != want {
		t.Fatalf("state %+v, want %+v", st, want)
	}
}

func TestTurnsSendAnswerKill(t *testing.T) {
	s, c := newStub(t)
	s.on("GET", "/api/v1/sessions/7/turns", 200, `{"turns":[]}`)
	s.on("POST", "/api/v1/sessions/7/send", 200, `{"notices":null}`)
	s.on("POST", "/api/v1/sessions/7/asks/a b/answer", 200, `{"notices":null}`)
	s.on("POST", "/api/v1/sessions/7/kill", 200, `{"notices":null}`)
	ctx := context.Background()

	raw, err := c.Turns(ctx, 7, url.Values{"before": {"12"}})
	if err != nil || string(raw) != `{"turns":[]}` || s.lastQuery.Get("before") != "12" {
		t.Fatalf("turns: %s, %v, query %v", raw, err, s.lastQuery)
	}
	if err := c.Send(ctx, 7, json.RawMessage(`{"text":"hi"}`)); err != nil || s.lastBody != `{"text":"hi"}` {
		t.Fatalf("send: %v, body %s", err, s.lastBody)
	}
	if err := c.Answer(ctx, 7, "a b", json.RawMessage(`{"allow":true}`)); err != nil || s.lastBody != `{"allow":true}` {
		t.Fatalf("answer: %v, body %s", err, s.lastBody)
	}
	if err := c.Kill(ctx, 7); err != nil {
		t.Fatalf("kill: %v", err)
	}
}

func TestErrorMapping(t *testing.T) {
	cases := []struct {
		status int
		body   string
		check  func(error) bool
	}{
		{401, `{"error":"bad token"}`, func(err error) bool { return errors.Is(err, ErrUnauthorized) }},
		{404, `{"error":"no such session"}`, func(err error) bool { return errors.Is(err, ErrNotFound) }},
		{500, `oops`, func(err error) bool { return errors.Is(err, ErrUnreachable) }},
		{409, `{"error":"title taken"}`, func(err error) bool {
			var rej *RejectedError
			return errors.As(err, &rej) && rej.Status == 409 && rej.Message == "title taken"
		}},
		{400, `not json`, func(err error) bool {
			var rej *RejectedError
			return errors.As(err, &rej) && rej.Status == 400 && rej.Message == "not json"
		}},
	}
	for _, c := range cases {
		s, cl := newStub(t)
		s.on("POST", "/api/v1/sessions/1/send", c.status, c.body)
		err := cl.Send(context.Background(), 1, json.RawMessage(`{}`))
		if !c.check(err) {
			t.Errorf("status %d: got %v", c.status, err)
		}
		if err != nil && strings.Contains(err.Error(), "secret") {
			t.Errorf("status %d: the error leaks the token: %v", c.status, err)
		}
	}
}

func TestUnreachable(t *testing.T) {
	c := New("http://127.0.0.1:1", "secret")
	_, err := c.Workspaces(context.Background())
	if !errors.Is(err, ErrUnreachable) {
		t.Fatalf("got %v", err)
	}
}
