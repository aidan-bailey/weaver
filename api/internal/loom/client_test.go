package loom

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog"

	"github.com/aidan-bailey/weaver/internal/model"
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
	if _, ok := body["account"]; ok {
		t.Fatal("an empty account must be omitted, so loom uses the workspace default")
	}
	if _, ok := body["branch"]; ok {
		t.Fatal("an empty branch must be omitted, so loom cuts a new one")
	}
}

func TestCreate_Branch(t *testing.T) {
	s, c := newStub(t)
	s.on("POST", "/api/v1/sessions", 201, `{"id":1}`)
	if _, err := c.Create(context.Background(), CreateRequest{Workspace: "weaver", Title: "t", Prompt: "p", Branch: "agent/7"}); err != nil {
		t.Fatal(err)
	}
	var body map[string]any
	if err := json.Unmarshal([]byte(s.lastBody), &body); err != nil {
		t.Fatal(err)
	}
	if body["branch"] != "agent/7" {
		t.Fatalf("request body %s", s.lastBody)
	}
}

func TestCreate_Account(t *testing.T) {
	s, c := newStub(t)
	s.on("POST", "/api/v1/sessions", 201, `{"id":1}`)
	if _, err := c.Create(context.Background(), CreateRequest{Workspace: "weaver", Title: "t", Prompt: "p", Account: "work"}); err != nil {
		t.Fatal(err)
	}
	var body map[string]any
	if err := json.Unmarshal([]byte(s.lastBody), &body); err != nil {
		t.Fatal(err)
	}
	if body["account"] != "work" {
		t.Fatalf("request body %s", s.lastBody)
	}
}

func TestCreate_ModelEffort(t *testing.T) {
	s, c := newStub(t)
	s.on("POST", "/api/v1/sessions", 201, `{"id":1}`)
	if _, err := c.Create(context.Background(), CreateRequest{Workspace: "weaver", Title: "t", Prompt: "p", Model: "opus", Effort: "max"}); err != nil {
		t.Fatal(err)
	}
	var body map[string]any
	if err := json.Unmarshal([]byte(s.lastBody), &body); err != nil {
		t.Fatal(err)
	}
	if body["model"] != "opus" || body["effort"] != "max" {
		t.Fatalf("request body %s", s.lastBody)
	}
	if _, err := c.Create(context.Background(), CreateRequest{Workspace: "weaver", Title: "t", Prompt: "p"}); err != nil {
		t.Fatal(err)
	}
	body = nil
	if err := json.Unmarshal([]byte(s.lastBody), &body); err != nil {
		t.Fatal(err)
	}
	if _, ok := body["model"]; ok {
		t.Fatalf("an empty model must be left out: %s", s.lastBody)
	}
	if _, ok := body["effort"]; ok {
		t.Fatalf("an empty effort must be left out: %s", s.lastBody)
	}
}

func TestLaunchDefaults(t *testing.T) {
	s, c := newStub(t)
	s.on(http.MethodGet, "/api/v1/launch-defaults", 200, `{"account":"work","accounts":["default","work"],
		"model":"opus","models":["default","opus"],"effort":"high","efforts":["default","high"],"usage":[{"account":"work","plan":"max","five_hour":{"pct":42.4,"resets_at":"2026-12-08T15:00:00Z"},
		"seven_day":null,"at":"2026-12-08T12:00:00Z"}],"usage_stale_after_s":240}`)
	got, err := c.LaunchDefaults(context.Background(), "my ws")
	if err != nil {
		t.Fatal(err)
	}
	if s.lastQuery.Get("workspace") != "my ws" || s.lastAuth != "Bearer secret" {
		t.Fatalf("query %v auth %q", s.lastQuery, s.lastAuth)
	}
	if got.Account != "work" || strings.Join(got.Accounts, ",") != "default,work" || got.UsageStaleAfterS != 240 ||
		len(got.Usage) != 1 || got.Usage[0].Account != "work" || got.Usage[0].Plan != "max" ||
		got.Usage[0].FiveHour == nil || got.Usage[0].FiveHour.Pct != 42.4 || got.Usage[0].FiveHour.ResetsAt != "2026-12-08T15:00:00Z" ||
		got.Usage[0].SevenDay != nil || got.Usage[0].At != "2026-12-08T12:00:00Z" {
		t.Fatalf("got %+v", got)
	}
	if got.Model != "opus" || strings.Join(got.Models, ",") != "default,opus" ||
		got.Effort != "high" || strings.Join(got.Efforts, ",") != "default,high" {
		t.Fatalf("model and effort choices: got %+v", got)
	}
}

func TestLaunchDefaults_NullSlicesAreEmpty(t *testing.T) {
	s, c := newStub(t)
	s.on(http.MethodGet, "/api/v1/launch-defaults", 200, `{"account":"","accounts":null,"models":null,"efforts":null,"usage":null,"usage_stale_after_s":240}`)
	got, err := c.LaunchDefaults(context.Background(), "ws")
	if err != nil || got.Accounts == nil || got.Usage == nil || len(got.Accounts)+len(got.Usage) != 0 {
		t.Fatalf("got %+v err %v", got, err)
	}
	if got.Models == nil || got.Efforts == nil || len(got.Models)+len(got.Efforts) != 0 {
		t.Fatalf("null model and effort lists must be empty: got %+v", got)
	}
}

func TestLaunchDefaults_ErrorMapping(t *testing.T) {
	s, c := newStub(t)
	// No route registered: the stub answers 404, as a loom older than ADEVT-402 does.
	if _, err := c.LaunchDefaults(context.Background(), "ws"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("404: %v", err)
	}
	s.on(http.MethodGet, "/api/v1/launch-defaults", 400, `{"error":"workspace: no such workspace"}`)
	var rej *RejectedError
	if _, err := c.LaunchDefaults(context.Background(), "ws"); !errors.As(err, &rej) || rej.Message != "workspace: no such workspace" {
		t.Fatalf("400: %v", err)
	}
	s.on(http.MethodGet, "/api/v1/launch-defaults", 200, `not json`)
	if _, err := c.LaunchDefaults(context.Background(), "ws"); err == nil || !strings.Contains(err.Error(), "decoding loom launch defaults") {
		t.Fatalf("bad body: %v", err)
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
	raw := `{"id":7,"status":"Prompting","group":"needs_you","verdict":"needs_you","wait":{"reason":"question","detail":"d"},"since":"2026-12-03T10:00:05Z","asks":[]}`
	s.on("GET", "/api/v1/sessions/7", 200, raw)
	got, st, err := c.Session(context.Background(), 7)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != raw {
		t.Fatalf("raw JSON must pass through unchanged: %s", got)
	}
	want := SessionState{Status: "Prompting", Group: "needs_you", Verdict: "needs_you", WaitReason: "question", Since: "2026-12-03T10:00:05Z"}
	if st != want {
		t.Fatalf("state %+v, want %+v", st, want)
	}
}

// loom's own word for the status rides along as it sent it; a loom that sends none gives "".
func TestDecodeSessionState_ReadsLabel(t *testing.T) {
	_, st, err := decodeSessionState(context.Background(), []byte(`{"id":7,"status":"Ready","group":"needs_you","label":"Asks you"}`))
	if err != nil {
		t.Fatal(err)
	}
	if st.Label != "Asks you" {
		t.Errorf("Label = %q, want %q", st.Label, "Asks you")
	}
	_, st, err = decodeSessionState(context.Background(), []byte(`{"id":7,"status":"Ready","group":"needs_you"}`))
	if err != nil {
		t.Fatal(err)
	}
	if st.Label != "" {
		t.Errorf("Label = %q for a session with no label, want empty", st.Label)
	}
}

func TestSession_DecodesBranch(t *testing.T) {
	s, c := newStub(t)
	s.on("GET", "/api/v1/sessions/7", 200, `{"id":7,"status":"Running","branch":"aidanb/adevt-12-x"}`)
	_, st, err := c.Session(context.Background(), 7)
	if err != nil {
		t.Fatal(err)
	}
	if st.Branch != "aidanb/adevt-12-x" {
		t.Fatalf("branch %q, want aidanb/adevt-12-x", st.Branch)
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

func TestMockup(t *testing.T) {
	s, c := newStub(t)
	page := `{"screen":"layout.html","changed":"2026-12-11T10:00:00Z","html":"` + strings.Repeat("x", 1<<20) + `"}`
	s.on("GET", "/api/v1/sessions/7/mockup/page", 200, page)
	raw, err := c.Mockup(context.Background(), 7)
	if err != nil || string(raw) != page {
		t.Fatalf("mockup: %d bytes, %v", len(raw), err)
	}
	s.on("GET", "/api/v1/sessions/8/mockup/page", 409, `{"error":"no brainstorm companion is running in this session's worktree"}`)
	var rej *RejectedError
	if _, err := c.Mockup(context.Background(), 8); !errors.As(err, &rej) || rej.Status != 409 || !strings.Contains(rej.Message, "no brainstorm companion") {
		t.Fatalf("409: %v", err)
	}
	s.on("GET", "/api/v1/sessions/9/mockup/page", 404, `{"error":"not found"}`)
	if _, err := c.Mockup(context.Background(), 9); !errors.Is(err, ErrNotFound) {
		t.Fatalf("404: %v", err)
	}
	s.on("GET", "/api/v1/sessions/10/mockup/page", 504, ``)
	if _, err := c.Mockup(context.Background(), 10); !errors.Is(err, ErrUnreachable) {
		t.Fatalf("504: %v", err)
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

func TestPause_PostsAndMaps503(t *testing.T) {
	ctx := context.Background()
	s, c := newStub(t)
	s.on("POST", "/api/v1/sessions/7/pause", 200, `{"notices":null}`)
	if err := c.Pause(ctx, 7); err != nil {
		t.Fatalf("pause 200: %v", err)
	}
	if s.lastAuth != "Bearer secret" {
		t.Fatalf("auth header %q", s.lastAuth)
	}
	s.on("POST", "/api/v1/sessions/7/pause", 503, `{"error":"busy"}`)
	err := c.Pause(ctx, 7)
	if !errors.Is(err, ErrNotFinished) || errors.Is(err, ErrUnreachable) {
		t.Fatalf("pause 503: %v", err)
	}
	s.on("POST", "/api/v1/sessions/7/pause", 409, `{"error":"already paused"}`)
	var rej *RejectedError
	if err := c.Pause(ctx, 7); !errors.As(err, &rej) || rej.Status != 409 {
		t.Fatalf("pause 409: %v", err)
	}
}

func TestKill_503IsNotFinished(t *testing.T) {
	ctx := context.Background()
	s, c := newStub(t)
	s.on("POST", "/api/v1/sessions/7/kill", 503, `{"error":"busy"}`)
	if err := c.Kill(ctx, 7); !errors.Is(err, ErrNotFinished) {
		t.Fatalf("kill 503: %v", err)
	}
	s.on("POST", "/api/v1/sessions/7/kill", 502, `bad gateway`)
	if err := c.Kill(ctx, 7); !errors.Is(err, ErrUnreachable) || errors.Is(err, ErrNotFinished) {
		t.Fatalf("kill 502: %v", err)
	}
}

func TestSend_503IsUnreachable(t *testing.T) {
	s, c := newStub(t)
	s.on("POST", "/api/v1/sessions/7/send", 503, `x`)
	if err := c.Send(context.Background(), 7, json.RawMessage(`{}`)); !errors.Is(err, ErrUnreachable) || errors.Is(err, ErrNotFinished) {
		t.Fatalf("send 503: %v", err)
	}
}

func TestSession_CountsLiveJobs(t *testing.T) {
	s, c := newStub(t)
	s.on("GET", "/api/v1/sessions/7", 200, `{"id":7,"status":"Prompting","jobs":[{"state":"held"},{"state":"queued"},{"state":"running"},{"state":"done"},{"state":"failed"}]}`)
	_, st, err := c.Session(context.Background(), 7)
	if err != nil || st.LiveJobs != 3 {
		t.Fatalf("LiveJobs = %d, %v", st.LiveJobs, err)
	}
	s.on("GET", "/api/v1/sessions/7", 200, `{"id":7,"jobs":null}`)
	_, st, err = c.Session(context.Background(), 7)
	if err != nil || st.LiveJobs != 0 {
		t.Fatalf("null jobs: LiveJobs = %d, %v", st.LiveJobs, err)
	}
}

func floatPtr(f float64) *float64 { return &f }

func TestSession_DecodesUsage(t *testing.T) {
	s, c := newStub(t)
	s.on("GET", "/api/v1/sessions/7", 200, `{"id":7,"status":"Running","usage":{"account":"default","usd":10.4,"usd_thinking":1.4,
		"unpriced":["x-model"],"tokens":{"input":150000,"output":60000,"cache_read":9700000,"cache_write":450000,"thinking":40000},
		"by_model":[{"model":"claude-opus-5-5","usd":9.6,"usd_thinking":1.35,"input":120000,"output":48000,"cache_read":9100000,"cache_write":410000,"thinking":38000},
		{"model":"x-model","usd":null,"usd_thinking":null,"input":1,"output":2,"cache_read":3,"cache_write":4,"thinking":0}],
		"plan":{"five_hour":31.2,"seven_day":null},"at":"2026-12-10T14:02:00Z"}}`)
	_, st, err := c.Session(context.Background(), 7)
	if err != nil {
		t.Fatal(err)
	}
	if st.Status != "Running" {
		t.Fatalf("status %q", st.Status)
	}
	want := &model.LoomSessionUsage{
		Account:     "default",
		USD:         10.4,
		USDThinking: 1.4,
		Unpriced:    []string{"x-model"},
		Tokens:      model.LoomTokens{Input: 150000, Output: 60000, CacheRead: 9700000, CacheWrite: 450000, Thinking: 40000},
		ByModel: []model.LoomModelUsage{
			{Model: "claude-opus-5-5", USD: floatPtr(9.6), USDThinking: floatPtr(1.35),
				LoomTokens: model.LoomTokens{Input: 120000, Output: 48000, CacheRead: 9100000, CacheWrite: 410000, Thinking: 38000}},
			{Model: "x-model", LoomTokens: model.LoomTokens{Input: 1, Output: 2, CacheRead: 3, CacheWrite: 4}},
		},
		Plan: &model.LoomPlanShare{FiveHour: floatPtr(31.2)},
		At:   "2026-12-10T14:02:00Z",
	}
	if st.Usage == nil || !reflect.DeepEqual(st.Usage, want) {
		t.Fatalf("usage %+v, want %+v", st.Usage, want)
	}
}

func TestSession_NoUsage(t *testing.T) {
	for _, body := range []string{`{"id":7,"status":"Running"}`, `{"id":7,"status":"Running","usage":null}`} {
		s, c := newStub(t)
		s.on("GET", "/api/v1/sessions/7", 200, body)
		_, st, err := c.Session(context.Background(), 7)
		if err != nil || st.Status != "Running" || st.Usage != nil {
			t.Fatalf("%s: status %q, usage %+v, err %v", body, st.Status, st.Usage, err)
		}
	}
}

const loomHeadSHA = "0123456789abcdef0123456789abcdef01234567"

func loomIntPtr(n int) *int { return &n }

func TestSession_DecodesWhereabouts(t *testing.T) {
	s, c := newStub(t)
	s.on("GET", "/api/v1/sessions/7", 200, `{"id":7,"status":"Running","branch":"agent/7","head":"`+loomHeadSHA+`",
		"ahead":3,"behind":0,"parity_known":true,"pr":{"number":12,"state":"open","checks":"passing","url":"https://gh/pr/12"}}`)
	_, st, err := c.Session(context.Background(), 7)
	if err != nil {
		t.Fatal(err)
	}
	want := model.LoomWhereaboutsRead{Head: loomHeadSHA, Ahead: loomIntPtr(3), PR: &model.LoomPullRequest{Number: 12, URL: "https://gh/pr/12"}}
	if st.Branch != "agent/7" || !reflect.DeepEqual(st.Whereabouts, want) {
		t.Fatalf("branch %q whereabouts %+v, want agent/7 and %+v", st.Branch, st.Whereabouts, want)
	}
}

// Zero commits ahead is a known count, distinct from the unknown the other bodies give.
func TestSession_DecodesAheadZero(t *testing.T) {
	s, c := newStub(t)
	s.on("GET", "/api/v1/sessions/7", 200, `{"id":7,"status":"Running","branch":"agent/7","head":"`+loomHeadSHA+`","ahead":0,"behind":0,"parity_known":true}`)
	_, st, err := c.Session(context.Background(), 7)
	if err != nil {
		t.Fatal(err)
	}
	if st.Whereabouts.Ahead == nil || *st.Whereabouts.Ahead != 0 {
		t.Fatalf("ahead %v, want non-nil 0", st.Whereabouts.Ahead)
	}
}

func TestSession_DecodesPush(t *testing.T) {
	s, c := newStub(t)
	s.on("GET", "/api/v1/sessions/7", 200, `{"id":7,"status":"Running","branch":"agent/7","head":"`+loomHeadSHA+`",
		"push":{"auto":true,"head":"`+loomHeadSHA+`","at":"2026-12-15T10:00:00Z","error":"rejected","error_at":"2026-12-15T10:05:00+02:00"}}`)
	_, st, err := c.Session(context.Background(), 7)
	if err != nil {
		t.Fatal(err)
	}
	p := st.Whereabouts.Push
	if p == nil {
		t.Fatal("push is nil, want the block")
	}
	at, errAt := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC), time.Date(2026, 12, 15, 8, 5, 0, 0, time.UTC)
	if p.Head != loomHeadSHA || p.Error != "rejected" || p.At == nil || !p.At.Equal(at) || p.ErrorAt == nil || !p.ErrorAt.Equal(errAt) {
		t.Fatalf("push %+v (at %v, error_at %v), want head %s at %v error rejected at %v", p, p.At, p.ErrorAt, loomHeadSHA, at, errAt)
	}
	if p.At.Location() != time.UTC || p.ErrorAt.Location() != time.UTC {
		t.Fatalf("push times %v and %v, want UTC", p.At.Location(), p.ErrorAt.Location())
	}
}

func TestSession_PushUnknowns(t *testing.T) {
	for _, tc := range []struct {
		name, push string
		wantNil    bool
		wantHead   string
	}{
		{name: "no block", push: ``, wantNil: true},
		{name: "null block", push: `,"push":null`, wantNil: true},
		{name: "empty block", push: `,"push":{"auto":false,"head":"","at":"","error":"","error_at":""}`},
		{name: "unreadable time", push: `,"push":{"head":"` + loomHeadSHA + `","at":"soon"}`, wantHead: loomHeadSHA},
	} {
		s, c := newStub(t)
		s.on("GET", "/api/v1/sessions/7", 200, `{"id":7,"status":"Running"`+tc.push+`}`)
		_, st, err := c.Session(context.Background(), 7)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		p := st.Whereabouts.Push
		if tc.wantNil {
			if p != nil {
				t.Fatalf("%s: push %+v, want nil", tc.name, p)
			}
			continue
		}
		if p == nil || p.Head != tc.wantHead || p.Error != "" || p.At != nil || p.ErrorAt != nil {
			t.Fatalf("%s: push %+v, want head %q, no error and no times", tc.name, p, tc.wantHead)
		}
	}
}

// A push block Weaver can't read is ignored: the rest of the session still decodes, so one bad
// block never stops loom.sync or the feed.
func TestSession_MalformedPushIsIgnored(t *testing.T) {
	for _, push := range []string{`"soon"`, `{"head":5}`, `{"at":1765792800}`, `[]`} {
		s, c := newStub(t)
		s.on("GET", "/api/v1/sessions/7", 200, `{"id":7,"status":"Running","branch":"agent/7","head":"`+loomHeadSHA+`","push":`+push+`}`)
		_, st, err := c.Session(context.Background(), 7)
		if err != nil {
			t.Fatalf("push %s: %v, want the session decoded", push, err)
		}
		if st.Status != "Running" || st.Whereabouts.Head != loomHeadSHA || st.Whereabouts.Push != nil {
			t.Fatalf("push %s: status %q head %q push %+v, want Running, %s and no push", push, st.Status, st.Whereabouts.Head, st.Whereabouts.Push, loomHeadSHA)
		}
	}
}

func TestSession_WhereaboutsUnknowns(t *testing.T) {
	for _, tc := range []struct{ body, branch string }{
		{`{"id":7,"status":"Paused","branch":"agent/7","head":"","ahead":0,"parity_known":false,"pr":null}`, "agent/7"},
		{`{"id":7,"status":"Running"}`, ""},                                  // a loom without these keys
		{`{"id":7,"status":"Running","pr":{"number":0,"state":"open"}}`, ""}, // no number is no PR
	} {
		s, c := newStub(t)
		s.on("GET", "/api/v1/sessions/7", 200, tc.body)
		_, st, err := c.Session(context.Background(), 7)
		if err != nil {
			t.Fatalf("%s: %v", tc.body, err)
		}
		if st.Whereabouts.Ahead != nil || st.Whereabouts.PR != nil || st.Whereabouts.Head != "" || st.Branch != tc.branch {
			t.Fatalf("%s: branch %q whereabouts %+v", tc.body, st.Branch, st.Whereabouts)
		}
	}
}

func TestSession_PRWithoutURL(t *testing.T) {
	s, c := newStub(t)
	s.on("GET", "/api/v1/sessions/7", 200, `{"id":7,"status":"Running","pr":{"number":12,"state":"draft","checks":"none"}}`)
	_, st, err := c.Session(context.Background(), 7)
	if err != nil {
		t.Fatal(err)
	}
	if want := (&model.LoomPullRequest{Number: 12}); !reflect.DeepEqual(st.Whereabouts.PR, want) {
		t.Fatalf("pr %+v, want %+v", st.Whereabouts.PR, want)
	}
}

func TestSession_MalformedUsageKeepsState(t *testing.T) {
	for _, usage := range []string{`{"usd":"x"}`, `"x"`} {
		s, c := newStub(t)
		s.on("GET", "/api/v1/sessions/7", 200, `{"id":7,"status":"Running","usage":`+usage+`}`)
		var logged bytes.Buffer
		_, st, err := c.Session(zerolog.New(&logged).WithContext(context.Background()), 7)
		if err != nil || st.Status != "Running" || st.Usage != nil {
			t.Fatalf("usage %s: status %q, usage %+v, err %v", usage, st.Status, st.Usage, err)
		}
		// The dropped block leaves a trace: without the warning, a loom that
		// changed its usage shape would show no cost and say nothing.
		if !strings.Contains(logged.String(), "loom sent an unreadable usage block; ignoring it") {
			t.Errorf("usage %s: no warning logged, got %q", usage, logged.String())
		}
	}
}

func TestSession_UsageNullSlicesAreEmpty(t *testing.T) {
	s, c := newStub(t)
	s.on("GET", "/api/v1/sessions/7", 200, `{"id":7,"status":"Running","usage":{"account":"default","usd":1,"usd_thinking":0,"unpriced":null,"tokens":{},"by_model":null,"plan":null,"at":"t"}}`)
	_, st, err := c.Session(context.Background(), 7)
	if err != nil || st.Usage == nil {
		t.Fatalf("usage %+v, err %v", st.Usage, err)
	}
	if st.Usage.Unpriced == nil || len(st.Usage.Unpriced) != 0 || st.Usage.ByModel == nil || len(st.Usage.ByModel) != 0 {
		t.Fatalf("Unpriced %#v and ByModel %#v must be non-nil and empty", st.Usage.Unpriced, st.Usage.ByModel)
	}
	if st.Usage.Plan != nil {
		t.Fatalf("Plan %+v, want nil", st.Usage.Plan)
	}
}

func TestChats_DecodesIndex(t *testing.T) {
	s, c := newStub(t)
	s.on("GET", "/api/v1/sessions/7/chats", 200, `{"conversations":[{"id":"c1","entrypoint":"cli","current":true,"started":"2026-12-01T10:00:00Z","updated":"2026-12-01T11:00:00Z","bytes":123}],`+
		`"agents":[{"id":"a1","conversation":"c1","type":"Explore","description":"look","teammate":true,"state":"done","started":"2026-12-01T10:30:00Z","missing":true,"bytes":45}]}`)
	got, err := c.Chats(context.Background(), 7)
	if err != nil {
		t.Fatal(err)
	}
	want := Chats{
		Conversations: []ChatConversation{{ID: "c1", Entrypoint: "cli", Current: true, Started: "2026-12-01T10:00:00Z", Updated: "2026-12-01T11:00:00Z", Bytes: 123}},
		Agents:        []ChatAgent{{ID: "a1", Conversation: "c1", Type: "Explore", Description: "look", Teammate: true, State: "done", Started: "2026-12-01T10:30:00Z", Missing: true, Bytes: 45}},
	}
	if len(got.Conversations) != 1 || got.Conversations[0] != want.Conversations[0] || len(got.Agents) != 1 || got.Agents[0] != want.Agents[0] {
		t.Fatalf("got %+v, want %+v", got, want)
	}

	s.on("GET", "/api/v1/sessions/7/chats", 200, `{"conversations":null,"agents":null}`)
	got, err = c.Chats(context.Background(), 7)
	if err != nil || got.Conversations == nil || got.Agents == nil || len(got.Conversations) != 0 || len(got.Agents) != 0 {
		t.Fatalf("null lists must decode to empty slices: %+v, %v", got, err)
	}

	s.on("GET", "/api/v1/sessions/7/chats", 200, `not json`)
	if _, err := c.Chats(context.Background(), 7); err == nil {
		t.Fatal("expected a decode error")
	}
}

func TestChatTurns_PassesParams(t *testing.T) {
	s, c := newStub(t)
	ctx := context.Background()
	const conv = "0b9c1a52-6f43-4d58-8d2a-1f6f2c5d7e11"
	s.on("GET", "/api/v1/sessions/7/turns", 200, `{"turns":[{"n":1},{"n":2}],"earlier":12}`)
	page, err := c.ChatTurns(ctx, 7, conv, "a1", "40")
	if err != nil {
		t.Fatal(err)
	}
	if s.lastQuery.Get("of") != conv || s.lastQuery.Get("agent") != "a1" || s.lastQuery.Get("before") != "40" {
		t.Fatalf("query %v", s.lastQuery)
	}
	if len(page.Turns) != 2 || string(page.Turns[0]) != `{"n":1}` || page.Earlier == nil || *page.Earlier != 12 {
		t.Fatalf("page %+v", page)
	}

	s.on("GET", "/api/v1/sessions/7/turns", 200, `{"turns":null,"earlier":null}`)
	page, err = c.ChatTurns(ctx, 7, conv, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := s.lastQuery["agent"]; ok {
		t.Fatalf("empty agent must be omitted: %v", s.lastQuery)
	}
	if _, ok := s.lastQuery["before"]; ok {
		t.Fatalf("empty before must be omitted: %v", s.lastQuery)
	}
	if page.Earlier != nil || page.Turns == nil || len(page.Turns) != 0 {
		t.Fatalf("null earlier must be nil and null turns empty: %+v", page)
	}

	s.on("GET", "/api/v1/sessions/7/turns", 200, `not json`)
	if _, err := c.ChatTurns(ctx, 7, conv, "", ""); err == nil {
		t.Fatal("expected a decode error")
	}
}

func TestChatsArchive_StreamsPastMaxBody(t *testing.T) {
	const size = 9 << 20
	var accept, auth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		accept, auth = r.Header.Get("Accept"), r.Header.Get("Authorization")
		if r.Method != http.MethodGet || r.URL.Path != "/api/v1/sessions/7/chats/archive" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/zip")
		w.Header().Set("Content-Length", "9437184")
		_, _ = w.Write(bytes.Repeat([]byte{'z'}, size))
	}))
	t.Cleanup(srv.Close)
	c := New(srv.URL, "secret")

	body, n, err := c.ChatsArchive(context.Background(), 7)
	if err != nil {
		t.Fatal(err)
	}
	defer body.Close()
	data, err := io.ReadAll(body)
	if err != nil || len(data) != size || n != size {
		t.Fatalf("read %d bytes (size %d), %v", len(data), n, err)
	}
	if accept != "application/zip" || auth != "Bearer secret" {
		t.Fatalf("headers: Accept %q, Authorization %q", accept, auth)
	}
}

func TestChatsArchive_ErrorMapping(t *testing.T) {
	s, c := newStub(t)
	ctx := context.Background()
	path := "/api/v1/sessions/7/chats/archive"
	s.on("GET", path, 504, `timeout`)
	if _, _, err := c.ChatsArchive(ctx, 7); !errors.Is(err, ErrArchiveBusy) || errors.Is(err, ErrUnreachable) {
		t.Fatalf("504: %v", err)
	}
	s.on("GET", path, 409, `{"error":"session is running"}`)
	var rej *RejectedError
	if _, _, err := c.ChatsArchive(ctx, 7); !errors.As(err, &rej) || rej.Status != 409 || rej.Message != "session is running" {
		t.Fatalf("409: %v", err)
	}
	s.on("GET", path, 404, `{}`)
	if _, _, err := c.ChatsArchive(ctx, 7); !errors.Is(err, ErrNotFound) {
		t.Fatalf("404: %v", err)
	}
	s.on("GET", path, 500, `oops`)
	if _, _, err := c.ChatsArchive(ctx, 7); !errors.Is(err, ErrUnreachable) {
		t.Fatalf("500: %v", err)
	}

	dead := New("http://127.0.0.1:1", "secret")
	_, _, err := dead.ChatsArchive(ctx, 7)
	if !errors.Is(err, ErrUnreachable) || strings.Contains(err.Error(), "secret") {
		t.Fatalf("dial failure: %v", err)
	}
}

func TestConnectWeaver_PutsURLAndKey(t *testing.T) {
	s, c := newStub(t)
	s.on("PUT", "/api/v1/weaver", 204, ``)
	if err := c.ConnectWeaver(context.Background(), "http://localhost:8080", "wvk_abc"); err != nil {
		t.Fatal(err)
	}
	if s.lastAuth != "Bearer secret" {
		t.Errorf("auth header %q", s.lastAuth)
	}
	var got map[string]string
	if err := json.Unmarshal([]byte(s.lastBody), &got); err != nil {
		t.Fatalf("body %q: %v", s.lastBody, err)
	}
	if len(got) != 2 || got["url"] != "http://localhost:8080" || got["api_key"] != "wvk_abc" {
		t.Errorf("body = %v", got)
	}
}

// Loom's 400 names the problem but quotes neither value; the error carries
// loom's text and never the key Weaver sent.
func TestConnectWeaver_RefusedIsRejectedWithoutTheKey(t *testing.T) {
	s, c := newStub(t)
	s.on("PUT", "/api/v1/weaver", 400, `{"error":"the URL must be the API base, with no path"}`)
	err := c.ConnectWeaver(context.Background(), "http://localhost:8080/x", "wvk_SECRET")
	var rej *RejectedError
	if !errors.As(err, &rej) || rej.Status != 400 || rej.Message != "the URL must be the API base, with no path" {
		t.Fatalf("err = %v, want a RejectedError with loom's text", err)
	}
	if strings.Contains(err.Error(), "SECRET") {
		t.Errorf("error carries the key: %v", err)
	}
}

// hijackClose answers a request by closing its connection with no response.
func hijackClose(w http.ResponseWriter, _ *http.Request) {
	conn, _, err := w.(http.Hijacker).Hijack()
	if err == nil {
		_ = conn.Close()
	}
}

func TestClient_NeverConnectedIsErrNotSent(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	c := New(srv.URL, "secret")
	srv.Close()
	_, err := c.Create(context.Background(), CreateRequest{Workspace: "w", Title: "t", Prompt: "p"})
	if !errors.Is(err, ErrNotSent) || !errors.Is(err, ErrUnreachable) {
		t.Fatalf("got %v", err)
	}
}

func TestClient_DroppedAfterSendIsNotErrNotSent(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(hijackClose))
	t.Cleanup(srv.Close)
	c := New(srv.URL, "secret")
	_, err := c.Create(context.Background(), CreateRequest{Workspace: "w", Title: "t", Prompt: "p"})
	if !errors.Is(err, ErrUnreachable) || errors.Is(err, ErrNotSent) {
		t.Fatalf("got %v", err)
	}
}

func TestClient_5xxIsNotErrNotSent(t *testing.T) {
	s, c := newStub(t)
	s.on("POST", "/api/v1/sessions", 502, `bad gateway`)
	s.on("POST", "/api/v1/sessions/7/send", 502, `bad gateway`)
	_, err := c.Create(context.Background(), CreateRequest{Workspace: "w", Title: "t", Prompt: "p"})
	if !errors.Is(err, ErrUnreachable) || errors.Is(err, ErrNotSent) {
		t.Fatalf("create: %v", err)
	}
	err = c.Send(context.Background(), 7, json.RawMessage(`{}`))
	if !errors.Is(err, ErrUnreachable) || errors.Is(err, ErrNotSent) {
		t.Fatalf("send: %v", err)
	}
}

func TestClient_TimeoutAfterSendIsNotErrNotSent(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		select {
		case <-release:
		case <-time.After(2 * time.Second):
		}
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(func() { close(release) })
	c := New(srv.URL, "secret")
	c.createHTTP.Timeout = 50 * time.Millisecond
	_, err := c.Create(context.Background(), CreateRequest{Workspace: "w", Title: "t", Prompt: "p"})
	if !errors.Is(err, ErrUnreachable) || errors.Is(err, ErrNotSent) {
		t.Fatalf("got %v", err)
	}
}

func TestClient_DeadPooledConnectionIsNotErrNotSent(t *testing.T) {
	var calls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if calls > 1 {
			hijackClose(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"status":"Running"}`))
	}))
	t.Cleanup(srv.Close)
	c := New(srv.URL, "secret")
	if _, _, err := c.Session(context.Background(), 7); err != nil {
		t.Fatalf("session: %v", err)
	}
	srv.CloseClientConnections()
	err := c.Send(context.Background(), 7, json.RawMessage(`{"text":"hi"}`))
	if !errors.Is(err, ErrUnreachable) || errors.Is(err, ErrNotSent) {
		t.Fatalf("got %v", err)
	}
}

func TestClient_FindSessions(t *testing.T) {
	var gotMethod, gotPath string
	var gotQuery url.Values
	body := `[{"id":7,"created_at":"2026-12-12T10:00:00.25Z"}]`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod, gotPath, gotQuery = r.Method, r.URL.Path, r.URL.Query()
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	c := New(srv.URL, "secret")
	got, err := c.FindSessions(context.Background(), "ws", "[P-1] T")
	if err != nil {
		t.Fatal(err)
	}
	if gotMethod != "GET" || gotPath != "/api/v1/sessions" || gotQuery.Get("workspace") != "ws" || gotQuery.Get("title") != "[P-1] T" {
		t.Fatalf("request %s %s %v", gotMethod, gotPath, gotQuery)
	}
	want := time.Date(2026, 12, 12, 10, 0, 0, 250_000_000, time.UTC)
	if len(got) != 1 || got[0].ID != 7 || !got[0].CreatedAt.Equal(want) {
		t.Fatalf("got %+v", got)
	}
	body = `[]`
	got, err = c.FindSessions(context.Background(), "ws", "[P-1] T")
	if err != nil || got == nil || len(got) != 0 {
		t.Fatalf("empty: %#v %v", got, err)
	}
	body = `null`
	got, err = c.FindSessions(context.Background(), "ws", "[P-1] T")
	if err != nil || got == nil || len(got) != 0 {
		t.Fatalf("null: %#v %v", got, err)
	}
}

func TestClient_FindSessions_Unsupported(t *testing.T) {
	status := http.StatusNotFound
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
	}))
	t.Cleanup(srv.Close)
	c := New(srv.URL, "secret")
	for _, st := range []int{http.StatusNotFound, http.StatusMethodNotAllowed} {
		status = st
		_, err := c.FindSessions(context.Background(), "ws", "t")
		if !errors.Is(err, ErrLookupUnsupported) || errors.Is(err, ErrNotFound) || errors.Is(err, ErrUnreachable) {
			t.Fatalf("status %d: %v", st, err)
		}
	}
}

func TestClient_Resume(t *testing.T) {
	ctx := context.Background()
	s, c := newStub(t)
	s.on("POST", "/api/v1/sessions/7/resume", 200, `{}`)
	if err := c.Resume(ctx, 7); err != nil {
		t.Fatalf("resume 200: %v", err)
	}
	s.on("POST", "/api/v1/sessions/7/resume", 503, `{"error":"busy"}`)
	if err := c.Resume(ctx, 7); !errors.Is(err, ErrNotFinished) {
		t.Fatalf("resume 503: %v", err)
	}
	s.on("POST", "/api/v1/sessions/7/resume", 409, `{"error":"the session is not paused (Running)"}`)
	var rej *RejectedError
	if err := c.Resume(ctx, 7); !errors.As(err, &rej) || rej.Status != 409 {
		t.Fatalf("resume 409: %v", err)
	}
}

func TestFlowDoc(t *testing.T) {
	s, c := newStub(t)
	ctx := context.Background()
	body := `{"path":"docs/superpowers/specs/a b-design.md","blocks":[{"t":"p"}],"cut":false}`
	s.on("GET", "/api/v1/sessions/7/flow/doc", 200, body)
	raw, err := c.FlowDoc(ctx, 7, "docs/superpowers/specs/a b-design.md", "spec")
	if err != nil || string(raw) != body {
		t.Fatalf("flow doc: %q, %v", raw, err)
	}
	if got := s.lastQuery.Get("plan"); got != "docs/superpowers/specs/a b-design.md" {
		t.Fatalf("plan sent as %q", got)
	}
	if got := s.lastQuery.Get("doc"); got != "spec" {
		t.Fatalf("doc sent as %q", got)
	}
	s.on("GET", "/api/v1/sessions/8/flow/doc", 409, `{"error":"no flow p.md in /w"}`)
	var rej *RejectedError
	if _, err := c.FlowDoc(ctx, 8, "p.md", "plan"); !errors.As(err, &rej) || rej.Status != 409 || rej.Message != "no flow p.md in /w" {
		t.Fatalf("409: %v", err)
	}
	s.on("GET", "/api/v1/sessions/9/flow/doc", 404, `{"error":"x"}`)
	if _, err := c.FlowDoc(ctx, 9, "p.md", "plan"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("404: %v", err)
	}
	s.on("GET", "/api/v1/sessions/10/flow/doc", 504, ``)
	if _, err := c.FlowDoc(ctx, 10, "p.md", "plan"); !errors.Is(err, ErrUnreachable) {
		t.Fatalf("504: %v", err)
	}
	s.on("GET", "/api/v1/sessions/11/flow/doc", 200, `{"path":"p.md","blocks":[{"t":"p"`)
	if raw, err := c.FlowDoc(ctx, 11, "p.md", "plan"); !errors.Is(err, ErrInvalidBody) || raw != nil {
		t.Fatalf("cut body: %q, %v", raw, err)
	}
}

func TestDiff(t *testing.T) {
	s, c := newStub(t)
	patch := `{"base":"6aebaa2","files":[{"path":"a.go","old_path":"","status":"M","binary":false,"added":1,"removed":0,"hunks":[{"header":"@@ -1 +1,2 @@","lines":[" a","+b"],"cut":null}],"omitted":""}]}`
	s.on("GET", "/api/v1/sessions/7/diff", 200, patch)
	raw, err := c.Diff(context.Background(), 7, "")
	if err != nil || string(raw) != patch {
		t.Fatalf("diff: %q, %v", raw, err)
	}
	s.on("GET", "/api/v1/sessions/8/diff", 409, `{"error":"the worktree is gone"}`)
	var rej *RejectedError
	if _, err := c.Diff(context.Background(), 8, ""); !errors.As(err, &rej) || rej.Status != 409 || rej.Message != "the worktree is gone" {
		t.Fatalf("409: %v", err)
	}
	s.on("GET", "/api/v1/sessions/9/diff", 404, `{"error":"not found"}`)
	if _, err := c.Diff(context.Background(), 9, ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("404: %v", err)
	}
	s.on("GET", "/api/v1/sessions/10/diff", 504, ``)
	if _, err := c.Diff(context.Background(), 10, ""); !errors.Is(err, ErrUnreachable) {
		t.Fatalf("504: %v", err)
	}
	// A body cut short (maxBody) is never relayed.
	s.on("GET", "/api/v1/sessions/11/diff", 200, `{"base":"6aebaa2","files":[{"path":"a.go"`)
	if raw, err := c.Diff(context.Background(), 11, ""); !errors.Is(err, ErrInvalidBody) || raw != nil {
		t.Fatalf("cut body: %q, %v", raw, err)
	}
}

func TestClient_Commands(t *testing.T) {
	s, c := newStub(t)
	list := `{"commands":[{"name":"compact","description":"Compact the conversation","runnable":true}]}`
	s.on("GET", "/api/v1/sessions/7/commands", 200, list)
	raw, err := c.Commands(context.Background(), 7)
	if err != nil || string(raw) != list {
		t.Fatalf("commands: %q, %v", raw, err)
	}
	s.on("GET", "/api/v1/sessions/8/commands", 409, `{"error":"the session is paused"}`)
	var rej *RejectedError
	if _, err := c.Commands(context.Background(), 8); !errors.As(err, &rej) || rej.Status != 409 || rej.Message != "the session is paused" {
		t.Fatalf("409: %v", err)
	}
	s.on("GET", "/api/v1/sessions/9/commands", 404, `{"error":"not found"}`)
	if _, err := c.Commands(context.Background(), 9); !errors.Is(err, ErrNotFound) {
		t.Fatalf("404: %v", err)
	}
	s.on("GET", "/api/v1/sessions/10/commands", 504, ``)
	if _, err := c.Commands(context.Background(), 10); !errors.Is(err, ErrUnreachable) {
		t.Fatalf("504: %v", err)
	}
	// A body cut short (maxBody) is never relayed.
	s.on("GET", "/api/v1/sessions/11/commands", 200, `{"commands":[{"name":"comp`)
	if raw, err := c.Commands(context.Background(), 11); !errors.Is(err, ErrInvalidBody) || raw != nil {
		t.Fatalf("cut body: %q, %v", raw, err)
	}
}

// An against mode is sent as loom's query parameter only when it is set, so a plain read asks
// loom exactly what it asked before the mode existed.
func TestDiff_SendsAgainstOnlyWhenSet(t *testing.T) {
	s, c := newStub(t)
	s.on("GET", "/api/v1/sessions/7/diff", 200, `{"base":"6aebaa2","head":"","against":"head","files":[]}`)
	if _, err := c.Diff(context.Background(), 7, "head"); err != nil {
		t.Fatalf("diff against head: %v", err)
	}
	if got := s.lastQuery.Encode(); got != "against=head" {
		t.Fatalf("query %q, want against=head", got)
	}
	if _, err := c.Diff(context.Background(), 7, ""); err != nil {
		t.Fatalf("plain diff: %v", err)
	}
	if got := s.lastQuery.Encode(); got != "" {
		t.Fatalf("query %q, want none", got)
	}
}

// landRecorder answers every request with a status and body and records the
// method, path, Content-Type and body of the last one.
type landRecorder struct {
	method, path, contentType, body string
}

func newLandServer(t *testing.T, status int, answer string) (*landRecorder, *Client) {
	t.Helper()
	rec := &landRecorder{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("reading the request body: %v", err)
		}
		rec.method, rec.path, rec.contentType, rec.body = r.Method, r.URL.Path, r.Header.Get("Content-Type"), string(b)
		w.WriteHeader(status)
		_, _ = w.Write([]byte(answer))
	}))
	t.Cleanup(srv.Close)
	return rec, New(srv.URL, "secret")
}

func TestLand_PostsTheHeadAndRelaysTheAnswer(t *testing.T) {
	head := strings.Repeat("ab", 20)
	answer := `{"base":"main","head":"` + head + `","already":false,"notices":null}`
	rec, c := newLandServer(t, 200, answer)
	raw, err := c.Land(context.Background(), 7, head)
	if err != nil || string(raw) != answer {
		t.Fatalf("land: %q, %v", raw, err)
	}
	if rec.method != "POST" || rec.path != "/api/v1/sessions/7/land" {
		t.Fatalf("request %s %s", rec.method, rec.path)
	}
	if rec.contentType != "application/json" || rec.body != `{"head":"`+head+`"}` {
		t.Fatalf("content type %q, body %q", rec.contentType, rec.body)
	}
}

func TestLand_WithoutAHeadSendsNoBody(t *testing.T) {
	rec, c := newLandServer(t, 200, `{"base":"main","head":"","already":true,"notices":null}`)
	if _, err := c.Land(context.Background(), 7, ""); err != nil {
		t.Fatalf("land: %v", err)
	}
	if rec.body != "" || rec.contentType != "" {
		t.Fatalf("body %q, content type %q", rec.body, rec.contentType)
	}
}

func TestLand_MapsLoomsStatuses(t *testing.T) {
	const refusal = "land x: the worktree has 2 uncommitted files"
	cases := []struct {
		name   string
		status int
		body   string
		check  func(t *testing.T, err error)
	}{
		{"400 is a rejection", 400, `{"error":"invalid body"}`, func(t *testing.T, err error) {
			var rej *RejectedError
			if !errors.As(err, &rej) || rej.Status != 400 || rej.Message != "invalid body" {
				t.Fatalf("got %v", err)
			}
		}},
		{"409 is a refusal", 409, `{"error":"` + refusal + `"}`, func(t *testing.T, err error) {
			var rej *RejectedError
			if !errors.As(err, &rej) || rej.Status != 409 || rej.Message != refusal {
				t.Fatalf("got %v", err)
			}
		}},
		{"404 is not found", 404, `{"error":"not found"}`, func(t *testing.T, err error) {
			if !errors.Is(err, ErrNotFound) {
				t.Fatalf("got %v", err)
			}
		}},
		{"503 is unreachable", 503, `{"error":"still landing"}`, func(t *testing.T, err error) {
			if !errors.Is(err, ErrUnreachable) || errors.Is(err, ErrNotSent) || errors.Is(err, ErrNotFinished) {
				t.Fatalf("got %v", err)
			}
		}},
		{"500 is unreachable", 500, ``, func(t *testing.T, err error) {
			if !errors.Is(err, ErrUnreachable) || errors.Is(err, ErrNotSent) {
				t.Fatalf("got %v", err)
			}
		}},
		{"401 is unauthorized", 401, ``, func(t *testing.T, err error) {
			if !errors.Is(err, ErrUnauthorized) {
				t.Fatalf("got %v", err)
			}
		}},
		{"a cut 200 body is invalid", 200, `{"base":`, func(t *testing.T, err error) {
			if !errors.Is(err, ErrInvalidBody) {
				t.Fatalf("got %v", err)
			}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, c := newLandServer(t, tc.status, tc.body)
			raw, err := c.Land(context.Background(), 7, "")
			if raw != nil {
				t.Fatalf("relayed %q", raw)
			}
			tc.check(t, err)
		})
	}
}

func TestLand_UsesItsOwnTimeout(t *testing.T) {
	if got := New("http://x", "t").landHTTP.Timeout; got != LandTimeout {
		t.Fatalf("land timeout %v, want %v", got, LandTimeout)
	}
	if LandTimeout <= 30*time.Second {
		t.Fatalf("LandTimeout %v does not outlast loom's 30 s token 503", LandTimeout)
	}
}

func TestPush_PostsNoBodyAndRelaysTheAnswer(t *testing.T) {
	answer := `{"notices":[{"text":"pushed","error":false,"at":"2026-12-13T00:00:00Z"}]}`
	rec, c := newLandServer(t, 200, answer)
	raw, err := c.Push(context.Background(), 7)
	if err != nil || string(raw) != answer {
		t.Fatalf("push: %q, %v", raw, err)
	}
	if rec.method != "POST" || rec.path != "/api/v1/sessions/7/push" {
		t.Fatalf("request %s %s", rec.method, rec.path)
	}
	if rec.body != "" || rec.contentType != "" {
		t.Fatalf("body %q, content type %q", rec.body, rec.contentType)
	}
}

func TestPush_MapsLoomsStatuses(t *testing.T) {
	const refusal = "push x: failed to push branch: rejected"
	cases := []struct {
		name   string
		status int
		body   string
		check  func(t *testing.T, err error)
	}{
		{"409 is a refusal", 409, `{"error":"` + refusal + `"}`, func(t *testing.T, err error) {
			var rej *RejectedError
			if !errors.As(err, &rej) || rej.Status != 409 || rej.Message != refusal {
				t.Fatalf("got %v", err)
			}
		}},
		{"404 is not found", 404, `{"error":"not found"}`, func(t *testing.T, err error) {
			if !errors.Is(err, ErrNotFound) {
				t.Fatalf("got %v", err)
			}
		}},
		{"503 is unreachable", 503, `{"error":"still pushing"}`, func(t *testing.T, err error) {
			if !errors.Is(err, ErrUnreachable) || errors.Is(err, ErrNotSent) || errors.Is(err, ErrNotFinished) {
				t.Fatalf("got %v", err)
			}
		}},
		{"500 is unreachable", 500, ``, func(t *testing.T, err error) {
			if !errors.Is(err, ErrUnreachable) || errors.Is(err, ErrNotSent) {
				t.Fatalf("got %v", err)
			}
		}},
		{"401 is unauthorized", 401, ``, func(t *testing.T, err error) {
			if !errors.Is(err, ErrUnauthorized) {
				t.Fatalf("got %v", err)
			}
		}},
		{"a cut 200 body is invalid", 200, `{"notices":`, func(t *testing.T, err error) {
			if !errors.Is(err, ErrInvalidBody) {
				t.Fatalf("got %v", err)
			}
		}},
		{"a 200 array is invalid", 200, ` []`, func(t *testing.T, err error) {
			if !errors.Is(err, ErrInvalidBody) {
				t.Fatalf("got %v", err)
			}
		}},
		{"a 200 string is invalid", 200, `"ok"`, func(t *testing.T, err error) {
			if !errors.Is(err, ErrInvalidBody) {
				t.Fatalf("got %v", err)
			}
		}},
		{"400 is a rejection", 400, `{"error":"invalid body"}`, func(t *testing.T, err error) {
			var rej *RejectedError
			if !errors.As(err, &rej) || rej.Status != 400 || rej.Message != "invalid body" {
				t.Fatalf("got %v", err)
			}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, c := newLandServer(t, tc.status, tc.body)
			raw, err := c.Push(context.Background(), 7)
			if raw != nil {
				t.Fatalf("relayed %q", raw)
			}
			tc.check(t, err)
		})
	}
}

func TestPush_UsesItsOwnTimeout(t *testing.T) {
	if got := New("http://x", "t").pushHTTP.Timeout; got != PushTimeout {
		t.Fatalf("push timeout %v, want %v", got, PushTimeout)
	}
	if PushTimeout <= 30*time.Second {
		t.Fatalf("PushTimeout %v does not outlast loom's 30 s token 503", PushTimeout)
	}
}

// refusingTransport fails every request: the transport of a client that must
// not be the one to send.
type refusingTransport struct{}

func (refusingTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("sent through the default client")
}

// Push and Land outlast loom's 30 s token 503 only on their own clients, so
// with the default client broken both must still get through.
func TestPushAndLand_SendThroughTheirOwnClients(t *testing.T) {
	_, c := newLandServer(t, 200, ` {"notices":null}`)
	c.http = &http.Client{Transport: refusingTransport{}}
	if _, err := c.Push(context.Background(), 7); err != nil {
		t.Errorf("Push used the default client: %v", err)
	}
	if _, err := c.Land(context.Background(), 7, ""); err != nil {
		t.Errorf("Land used the default client: %v", err)
	}
}

func TestJobLog(t *testing.T) {
	s, c := newStub(t)
	body := `{"text":"ok\n","start":0,"end":3,"cut":false,"reset":false}`
	s.on("GET", "/api/v1/sessions/7/jobs/216/log", 200, body)
	raw, err := c.JobLog(context.Background(), 7, 216, "")
	if err != nil || string(raw) != body {
		t.Fatalf("log: %q, %v", raw, err)
	}
	if _, ok := s.lastQuery["after"]; ok {
		t.Fatalf("no after expected, got %v", s.lastQuery)
	}
	if _, err := c.JobLog(context.Background(), 7, 216, "3"); err != nil {
		t.Fatalf("log after: %v", err)
	}
	if s.lastQuery.Get("after") != "3" || s.lastAuth != "Bearer secret" {
		t.Fatalf("query %v auth %q", s.lastQuery, s.lastAuth)
	}

	s.on("GET", "/api/v1/sessions/8/jobs/216/log", 409, `{"error":"job 216 is not in the queue"}`)
	var rej *RejectedError
	if _, err := c.JobLog(context.Background(), 8, 216, ""); !errors.As(err, &rej) || rej.Status != 409 || rej.Message != "job 216 is not in the queue" {
		t.Fatalf("409: %v", err)
	}
	s.on("GET", "/api/v1/sessions/9/jobs/216/log", 400, `{"error":"bad after"}`)
	rej = nil
	if _, err := c.JobLog(context.Background(), 9, 216, "x"); !errors.As(err, &rej) || rej.Status != 400 {
		t.Fatalf("400: %v", err)
	}
	s.on("GET", "/api/v1/sessions/10/jobs/216/log", 404, `{"error":"not found"}`)
	if _, err := c.JobLog(context.Background(), 10, 216, ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("404: %v", err)
	}
	s.on("GET", "/api/v1/sessions/11/jobs/216/log", 401, ``)
	if _, err := c.JobLog(context.Background(), 11, 216, ""); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("401: %v", err)
	}
	s.on("GET", "/api/v1/sessions/12/jobs/216/log", 504, ``)
	if _, err := c.JobLog(context.Background(), 12, 216, ""); !errors.Is(err, ErrUnreachable) {
		t.Fatalf("504: %v", err)
	}
}

func TestCreateRequest_OmitsEmptyPermissionMode(t *testing.T) {
	s, c := newStub(t)
	s.on("POST", "/api/v1/sessions", 201, `{"id":1}`)
	body := func(req CreateRequest) map[string]any {
		t.Helper()
		if _, err := c.Create(context.Background(), req); err != nil {
			t.Fatal(err)
		}
		var out map[string]any
		if err := json.Unmarshal([]byte(s.lastBody), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	if got := body(CreateRequest{Workspace: "weaver", Title: "t", Prompt: "p", PermissionMode: "auto"}); got["permission_mode"] != "auto" {
		t.Fatalf("request body %s", s.lastBody)
	}
	if _, ok := body(CreateRequest{Workspace: "weaver", Title: "t", Prompt: "p"})["permission_mode"]; ok {
		t.Fatalf("an empty permission mode must be left out: %s", s.lastBody)
	}
}

func TestClient_Workspaces_CarriesOrigin(t *testing.T) {
	id := uuid.New()
	s, c := newStub(t)
	s.on("GET", "/api/v1/workspaces", 200,
		`[{"name":"a","label":"a","origin":{"kind":"weaver","repository_id":"`+id.String()+`"}},{"name":"b","label":"b"}]`)
	ws, err := c.Workspaces(context.Background())
	if err != nil || len(ws) != 2 {
		t.Fatalf("got %+v, %v", ws, err)
	}
	if ws[0].Origin == nil || ws[0].Origin.Kind != OriginWeaver || ws[0].Origin.RepositoryID != id.String() {
		t.Fatalf("first origin %+v", ws[0].Origin)
	}
	if ws[1].Origin != nil {
		t.Fatalf("second origin %+v, want nil", ws[1].Origin)
	}
}

func TestClient_EnsureWorkspace(t *testing.T) {
	id := uuid.New()
	for _, tc := range []struct {
		retry bool
		body  string
	}{{true, `{"retry":true}`}, {false, `{"retry":false}`}} {
		rec, c := newLandServer(t, 200, `{"state":"cloning","workspace":"","origin":null,"error":""}`)
		got, err := c.EnsureWorkspace(context.Background(), id, tc.retry)
		if err != nil || got.State != SetupCloning || got.Origin != nil {
			t.Fatalf("retry %v: got %+v, %v", tc.retry, got, err)
		}
		if rec.method != "PUT" || rec.path != "/api/v1/weaver/repositories/"+id.String()+"/workspace" {
			t.Fatalf("request %s %s", rec.method, rec.path)
		}
		if rec.contentType != "application/json" || rec.body != tc.body {
			t.Fatalf("content type %q, body %q, want %q", rec.contentType, rec.body, tc.body)
		}
	}
}

func TestClient_EnsureWorkspace_DecodesAReadySetup(t *testing.T) {
	id := uuid.New()
	_, c := newLandServer(t, 200, `{"state":"ready","workspace":"w","origin":{"kind":"weaver","repository_id":"`+id.String()+`"},"error":""}`)
	got, err := c.EnsureWorkspace(context.Background(), id, false)
	want := WorkspaceSetup{State: SetupReady, Workspace: "w", Origin: &WorkspaceOrigin{Kind: OriginWeaver, RepositoryID: id.String()}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestClient_EnsureWorkspace_Statuses(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
		check  func(t *testing.T, err error)
	}{
		{"404 is an older loom", 404, `{"error":"not found"}`, func(t *testing.T, err error) {
			if !errors.Is(err, ErrWorkspaceSetupUnsupported) || errors.Is(err, ErrNotFound) {
				t.Fatalf("got %v", err)
			}
		}},
		{"405 is an older loom", 405, ``, func(t *testing.T, err error) {
			if !errors.Is(err, ErrWorkspaceSetupUnsupported) {
				t.Fatalf("got %v", err)
			}
		}},
		{"409 is a refusal", 409, `{"error":"several workspaces match"}`, func(t *testing.T, err error) {
			var rej *RejectedError
			if !errors.As(err, &rej) || rej.Status != 409 || rej.Message != "several workspaces match" {
				t.Fatalf("got %v", err)
			}
		}},
		{"401 is unauthorized", 401, ``, func(t *testing.T, err error) {
			if !errors.Is(err, ErrUnauthorized) {
				t.Fatalf("got %v", err)
			}
		}},
		{"503 is unreachable", 503, ``, func(t *testing.T, err error) {
			if !errors.Is(err, ErrUnreachable) || errors.Is(err, ErrNotSent) {
				t.Fatalf("got %v", err)
			}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, c := newLandServer(t, tc.status, tc.body)
			_, err := c.EnsureWorkspace(context.Background(), uuid.New(), false)
			tc.check(t, err)
		})
	}
}

func TestClient_EnsureWorkspace_UnknownState(t *testing.T) {
	for _, body := range []string{`{"state":"sleeping"}`, `{}`, `{"state":`} {
		_, c := newLandServer(t, 200, body)
		if _, err := c.EnsureWorkspace(context.Background(), uuid.New(), false); !errors.Is(err, ErrInvalidBody) {
			t.Fatalf("body %q: got %v", body, err)
		}
	}
}

func TestClient_SetWorkspaceOrigin(t *testing.T) {
	id := uuid.New()
	rec, c := newLandServer(t, 200, `{"origin":{"kind":"weaver","repository_id":"`+id.String()+`"},"warning":"pushed nothing"}`)
	got, err := c.SetWorkspaceOrigin(context.Background(), id, "w", TargetWeaver)
	if err != nil {
		t.Fatalf("set origin: %v", err)
	}
	want := OriginMove{Origin: WorkspaceOrigin{Kind: OriginWeaver, RepositoryID: id.String()}, Warning: "pushed nothing"}
	if got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	if rec.method != "PUT" || rec.path != "/api/v1/weaver/repositories/"+id.String()+"/origin" {
		t.Fatalf("request %s %s", rec.method, rec.path)
	}
	if rec.contentType != "application/json" || rec.body != `{"workspace":"w","target":"weaver"}` {
		t.Fatalf("content type %q, body %q", rec.contentType, rec.body)
	}
}

func TestClient_SetWorkspaceOrigin_Statuses(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
		check  func(t *testing.T, err error)
	}{
		{"404 is an older loom", 404, `{"error":"not found"}`, func(t *testing.T, err error) {
			if !errors.Is(err, ErrWorkspaceSetupUnsupported) {
				t.Fatalf("got %v", err)
			}
		}},
		{"405 is an older loom", 405, ``, func(t *testing.T, err error) {
			if !errors.Is(err, ErrWorkspaceSetupUnsupported) {
				t.Fatalf("got %v", err)
			}
		}},
		{"409 is a refusal", 409, `{"error":"the workspace has unpushed commits"}`, func(t *testing.T, err error) {
			var rej *RejectedError
			if !errors.As(err, &rej) || rej.Status != 409 || rej.Message != "the workspace has unpushed commits" {
				t.Fatalf("got %v", err)
			}
		}},
		{"503 is unreachable and may have been sent", 503, ``, func(t *testing.T, err error) {
			if !errors.Is(err, ErrUnreachable) || errors.Is(err, ErrNotSent) {
				t.Fatalf("got %v", err)
			}
		}},
		{"a body that is not an object is invalid", 200, `["ok"]`, func(t *testing.T, err error) {
			if !errors.Is(err, ErrInvalidBody) {
				t.Fatalf("got %v", err)
			}
		}},
		{"a cut body is invalid", 200, `{"origin":`, func(t *testing.T, err error) {
			if !errors.Is(err, ErrInvalidBody) {
				t.Fatalf("got %v", err)
			}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, c := newLandServer(t, tc.status, tc.body)
			_, err := c.SetWorkspaceOrigin(context.Background(), uuid.New(), "w", TargetGitHub)
			tc.check(t, err)
		})
	}
}

func TestClient_SetWorkspaceOrigin_NotSent(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	c := New(srv.URL, "secret")
	srv.Close()
	_, err := c.SetWorkspaceOrigin(context.Background(), uuid.New(), "w", TargetWeaver)
	if !errors.Is(err, ErrNotSent) {
		t.Fatalf("got %v", err)
	}
}

// Both calls outlast loom's 30 s token 503 only on their own client, so with
// the default client broken both must still get through.
func TestOriginCalls_SendThroughTheirOwnClient(t *testing.T) {
	if got := New("http://x", "t").originHTTP.Timeout; got != OriginTimeout {
		t.Fatalf("origin timeout %v, want %v", got, OriginTimeout)
	}
	if OriginTimeout <= 30*time.Second {
		t.Fatalf("OriginTimeout %v does not outlast loom's 30 s token 503", OriginTimeout)
	}
	_, c := newLandServer(t, 200, `{"state":"ready","origin":{"kind":"none","repository_id":""}}`)
	c.http = &http.Client{Transport: refusingTransport{}}
	if _, err := c.EnsureWorkspace(context.Background(), uuid.New(), false); err != nil {
		t.Errorf("EnsureWorkspace used the default client: %v", err)
	}
	if _, err := c.SetWorkspaceOrigin(context.Background(), uuid.New(), "w", TargetWeaver); err != nil {
		t.Errorf("SetWorkspaceOrigin used the default client: %v", err)
	}
}

func TestClient_SendMessage(t *testing.T) {
	cases := []struct {
		name, mode, answer, wantBody, wantID string
	}{
		{"no mode", "", `{"id":"00000000000000ab","notices":null}`, `{"text":"hi"}`, "00000000000000ab"},
		{"a mode", "next_step", `{"id":"00000000000000ab","notices":null}`, `{"text":"hi","mode":"next_step"}`, "00000000000000ab"},
		{"an answer without an id", "", `{"notices":null}`, `{"text":"hi"}`, ""},
		{"an empty answer", "", ``, `{"text":"hi"}`, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, c := newStub(t)
			s.on("POST", "/api/v1/sessions/7/send", 200, tc.answer)
			id, err := c.SendMessage(context.Background(), 7, "hi", tc.mode)
			if err != nil || id != tc.wantID {
				t.Fatalf("got %q, %v, want %q", id, err, tc.wantID)
			}
			if s.lastBody != tc.wantBody {
				t.Fatalf("body %s, want %s", s.lastBody, tc.wantBody)
			}
		})
	}

	s, c := newStub(t)
	s.on("POST", "/api/v1/sessions/7/send", 409, `{"error":"now is not available yet"}`)
	var rej *RejectedError
	if _, err := c.SendMessage(context.Background(), 7, "hi", "now"); !errors.As(err, &rej) || rej.Status != 409 {
		t.Fatalf("409: %v", err)
	}
}

func TestClient_Interrupt(t *testing.T) {
	ctx := context.Background()
	s, c := newStub(t)
	// The stub answers any other method or path with a 404.
	s.on("POST", "/api/v1/sessions/7/interrupt", 200, `{"interrupted":true,"notices":null}`)
	cut, err := c.Interrupt(ctx, 7)
	if err != nil || !cut || s.lastBody != "" {
		t.Fatalf("interrupt: %v, %v, body %q", cut, err, s.lastBody)
	}

	s.on("POST", "/api/v1/sessions/7/interrupt", 200, `{"interrupted":false,"notices":null}`)
	if cut, err := c.Interrupt(ctx, 7); err != nil || cut {
		t.Fatalf("no turn: %v, %v", cut, err)
	}

	s.on("POST", "/api/v1/sessions/7/interrupt", 200, `not json`)
	if cut, err := c.Interrupt(ctx, 7); !errors.Is(err, ErrInvalidBody) || cut {
		t.Fatalf("unreadable: %v, %v", cut, err)
	}

	s.on("POST", "/api/v1/sessions/7/interrupt", 409, `{"error":"an ask is open"}`)
	var rej *RejectedError
	if _, err := c.Interrupt(ctx, 7); !errors.As(err, &rej) || rej.Status != 409 || rej.Message != "an ask is open" {
		t.Fatalf("409: %v", err)
	}

	s.on("POST", "/api/v1/sessions/7/interrupt", 404, `{"error":"not found"}`)
	if _, err := c.Interrupt(ctx, 7); !errors.Is(err, ErrNotFound) {
		t.Fatalf("404: %v", err)
	}

	s.on("POST", "/api/v1/sessions/7/interrupt", 503, `{"error":"busy"}`)
	if _, err := c.Interrupt(ctx, 7); !errors.Is(err, ErrUnreachable) || errors.Is(err, ErrNotFinished) {
		t.Fatalf("503: %v", err)
	}
}

// The call outlasts loom's 30 s token 503 only on its own client, so with the
// default client broken it must still get through.
func TestClient_Interrupt_SendsThroughItsOwnClient(t *testing.T) {
	if got := New("http://x", "t").interruptHTTP.Timeout; got != InterruptTimeout {
		t.Fatalf("interrupt timeout %v, want %v", got, InterruptTimeout)
	}
	if InterruptTimeout <= 30*time.Second {
		t.Fatalf("InterruptTimeout %v does not outlast loom's 30 s token 503", InterruptTimeout)
	}
	s, c := newStub(t)
	s.on("POST", "/api/v1/sessions/7/interrupt", 200, `{"interrupted":true,"notices":null}`)
	c.http = &http.Client{Transport: refusingTransport{}}
	if _, err := c.Interrupt(context.Background(), 7); err != nil {
		t.Errorf("Interrupt used the default client: %v", err)
	}
}

func TestClient_CancelMessage(t *testing.T) {
	ctx := context.Background()
	s, c := newStub(t)
	s.on("POST", "/api/v1/sessions/7/messages/00000000000000ab/cancel", 200, `{"notices":null}`)
	if err := c.CancelMessage(ctx, 7, "00000000000000ab"); err != nil || s.lastBody != "" {
		t.Fatalf("cancel: %v, body %q", err, s.lastBody)
	}

	s.on("POST", "/api/v1/sessions/7/messages/00000000000000ab/cancel", 409, `{"error":"the message is no longer held"}`)
	var rej *RejectedError
	if err := c.CancelMessage(ctx, 7, "00000000000000ab"); !errors.As(err, &rej) || rej.Status != 409 || rej.Message != "the message is no longer held" {
		t.Fatalf("409: %v", err)
	}

	// An id is one path segment whatever it holds.
	var path string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.EscapedPath()
	}))
	t.Cleanup(srv.Close)
	if err := New(srv.URL, "secret").CancelMessage(ctx, 7, "a/b?c"); err != nil {
		t.Fatalf("escaped cancel: %v", err)
	}
	if want := "/api/v1/sessions/7/messages/a%2Fb%3Fc/cancel"; path != want {
		t.Fatalf("path %s, want %s", path, want)
	}
}

func TestSessionUndelivered(t *testing.T) {
	cases := []struct {
		name, raw string
		want      []Undelivered
		has       bool
	}{
		{"an older loom", `{"id":1}`, nil, false},
		{"null", `{"undelivered":null}`, nil, true},
		{"entries", `{"undelivered":[{"id":"a","text":"t","mode":"next_step","queued":"x","held":false},{"id":"b","mode":"when_finished","held":true,"failed":"lost"}]}`,
			[]Undelivered{{ID: "a", Mode: "next_step"}, {ID: "b", Mode: "when_finished", Held: true, Failed: "lost"}}, true},
		{"not json", `not json`, nil, false},
		{"not an object", `[1]`, nil, false},
		{"not an array", `{"undelivered":"soon"}`, nil, false},
		{"an unreadable entry", `{"undelivered":[1]}`, nil, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			list, has := SessionUndelivered(json.RawMessage(tc.raw))
			if has != tc.has || !reflect.DeepEqual(list, tc.want) {
				t.Fatalf("got %#v, %v, want %#v, %v", list, has, tc.want, tc.has)
			}
		})
	}
}
