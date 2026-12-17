package runner

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/assistant"
)

// TestMain doubles as the fake claude: the manager starts the test binary
// with GO_WANT_FAKE_CLAUDE=1 and claude's argv.
func TestMain(m *testing.M) {
	if os.Getenv("GO_WANT_FAKE_CLAUDE") == "1" {
		fakeClaude()
		return
	}
	os.Exit(m.Run())
}

func argAfter(args []string, flag string) string {
	for i, a := range args {
		if a == flag && i+1 < len(args) {
			return args[i+1]
		}
	}
	return ""
}

func fakeClaude() {
	args := os.Args[1:]
	if len(args) == 1 && args[0] == "--version" {
		fmt.Println("2.1.334 (Claude Code)")
		os.Exit(0)
	}
	if len(args) == 2 && args[0] == "auth" && args[1] == "status" {
		// Like Claude Code: any ANTHROPIC_API_KEY reads as signed in, valid or not.
		if os.Getenv("ANTHROPIC_API_KEY") != "" {
			fmt.Println(`{"loggedIn": true, "authMethod": "api_key"}`)
			os.Exit(0)
		}
		b, _ := os.ReadFile(os.Getenv("FAKE_AUTH_FILE"))
		_, _ = os.Stdout.Write(b)
		if strings.Contains(string(b), `"loggedIn": true`) {
			os.Exit(0)
		}
		os.Exit(1)
	}
	cwd, _ := os.Getwd()
	if p := os.Getenv("FAKE_CLAUDE_LOG"); p != "" {
		b, _ := json.Marshal(map[string]any{
			"args": args, "cwd": cwd,
			"anthropic_api_key": os.Getenv("ANTHROPIC_API_KEY"),
			"has_config_var":    os.Getenv("ASSISTANT_ANTHROPIC_API_KEY") != "",
			"has_context7_var":  os.Getenv("ASSISTANT_CONTEXT7_API_KEY") != "",
		})
		f, _ := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		_, _ = f.Write(append(b, '\n'))
		_ = f.Close()
	}
	var cfg struct {
		MCPServers map[string]struct {
			Env map[string]string `json:"env"`
		} `json:"mcpServers"`
	}
	if b, err := os.ReadFile(argAfter(args, "--mcp-config")); err == nil {
		_ = json.Unmarshal(b, &cfg)
	}
	appr := cfg.MCPServers["assistant"].Env
	session := "fake-session"
	if r := argAfter(args, "--resume"); r != "" {
		session = r
	}
	out := bufio.NewWriter(os.Stdout)
	emit := func(s string) { _, _ = out.WriteString(s + "\n"); _ = out.Flush() }
	// call runs one Weaver tool the way Claude Code does: it asks the approval
	// server, then reports the tool's result as an error unless allowed.
	call := func(tool string, input json.RawMessage) {
		emit(`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"toolu_w","name":"mcp__weaver__` + tool + `","input":` + string(input) + `}]}}`)
		conv, _ := uuid.Parse(appr["ASSISTANT_CONVERSATION"])
		resp, err := requestApproval(context.Background(), appr["ASSISTANT_APPROVAL_SOCKET"],
			approvalRequest{Conversation: conv, ToolName: "mcp__weaver__" + tool, Input: input})
		allowed := err == nil && resp.Allow
		result, _ := json.Marshal(resp.Message)
		emit(fmt.Sprintf(`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"toolu_w","is_error":%t,"content":%s}]}}`, !allowed, result))
		emit(`{"type":"assistant","message":{"content":[{"type":"text","text":"wrote"}]}}`)
	}
	sc := bufio.NewScanner(os.Stdin)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		var msg struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		}
		_ = json.Unmarshal(sc.Bytes(), &msg)
		text := msg.Message.Content
		emit(`{"type":"system","subtype":"init","session_id":"` + session + `"}`)
		switch {
		case strings.Contains(text, "crash"):
			os.Exit(1)
		case strings.Contains(text, "huge batch"):
			// Two targets and a description too large for an approval card.
			call("update_items", json.RawMessage(`{"updates":[{"items":["TF-1","TF-2"],"description":"`+strings.Repeat("x", approvalInputMaxBytes)+`"}]}`))
		case strings.Contains(text, "huge drop"):
			call("save_workflow", hugeDropInput())
		case strings.Contains(text, "huge single"):
			call("update_items", json.RawMessage(`{"updates":[{"items":["TF-1"],"description":"`+strings.Repeat("x", approvalInputMaxBytes)+`"}]}`))
		case strings.Contains(text, "delete"):
			call("delete", json.RawMessage(`{"kind":"item","targets":[{"item":"TF-1"}]}`))
		case strings.Contains(text, "drop actions"):
			call("save_workflow", json.RawMessage(`{"workflow":"Dev","transitions":[{"from":"a","to":"b","remove":true}],"drops_actions_on":["a -> b"]}`))
		case strings.Contains(text, "save workflow"):
			call("save_workflow", json.RawMessage(`{"workflow":"Dev","transitions":[{"from":"a","to":"b","remove":true}]}`))
		case strings.Contains(text, "write"):
			call("update_items", json.RawMessage(`{"updates":[{"items":["TF-1"],"status":"Done"}]}`))
		case strings.Contains(text, "slow"):
			time.Sleep(300 * time.Millisecond)
			emit(`{"type":"assistant","message":{"content":[{"type":"text","text":"slow"}]}}`)
		default:
			emit(`{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"Hello"}}}`)
			emit(`{"type":"assistant","message":{"content":[{"type":"text","text":"Hello"}]}}`)
		}
		emit(`{"type":"result","subtype":"success","is_error":false,"result":"ok"}`)
	}
	os.Exit(0)
}

type harness struct {
	m    *Manager
	cfg  Config
	log  string
	conv uuid.UUID
}

func newHarness(t *testing.T, mut func(*Config)) *harness {
	t.Helper()
	t.Setenv("GO_WANT_FAKE_CLAUDE", "1")
	logPath := filepath.Join(t.TempDir(), "fake.log")
	t.Setenv("FAKE_CLAUDE_LOG", logPath)
	sockDir, err := os.MkdirTemp("", "as")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(sockDir) })
	cfg := Config{
		Model: "opus", Effort: "medium",
		ClaudePath: os.Args[0], WeaverMCPPath: "weaver-mcp", WeaverURL: "http://api:8080", SelfPath: "assistant",
		WorkRoot: t.TempDir(), ApprovalSocket: filepath.Join(sockDir, "a.sock"),
		IdleTimeout: time.Hour, ApprovalTimeout: time.Hour, BufferTurns: 2,
	}
	if mut != nil {
		mut(&cfg)
	}
	m := NewManager(cfg)
	ln, err := net.Listen("unix", cfg.ApprovalSocket)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: NewApprovalSocketHandler(m)}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		m.Shutdown(ctx)
		_ = srv.Shutdown(ctx)
	})
	return &harness{m: m, cfg: cfg, log: logPath, conv: uuid.New()}
}

func (h *harness) send(t *testing.T, text, resume string) {
	t.Helper()
	_, err := h.m.Send(context.Background(), h.conv, assistant.TurnRequest{
		Text: text, SystemPrompt: "prompt", WeaverAPIKey: "wvk_key", ResumeSessionID: resume,
	})
	if err != nil {
		t.Fatalf("send %q: %v", text, err)
	}
}

// fakeStart is one claude process the fake logged: its argv, cwd and what it
// saw of the two API key variables.
type fakeStart struct {
	Args            []string `json:"args"`
	Cwd             string   `json:"cwd"`
	AnthropicAPIKey string   `json:"anthropic_api_key"`
	HasConfigVar    bool     `json:"has_config_var"`
	HasContext7Var  bool     `json:"has_context7_var"`
}

func (h *harness) starts(t *testing.T) []fakeStart {
	t.Helper()
	var out []fakeStart
	b, _ := os.ReadFile(h.log)
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if l == "" {
			continue
		}
		var s fakeStart
		if err := json.Unmarshal([]byte(l), &s); err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	return out
}

type recorder struct {
	mu     sync.Mutex
	evs    []assistant.Event
	cancel func()
}

func (h *harness) record(t *testing.T, after int64) *recorder {
	t.Helper()
	return h.recordConv(t, h.conv, after)
}

func (h *harness) recordConv(t *testing.T, conv uuid.UUID, after int64) *recorder {
	t.Helper()
	backlog, live, cancel, err := h.m.Subscribe(context.Background(), conv, after)
	if err != nil {
		t.Fatalf("subscribe: %v", err)
	}
	r := &recorder{evs: backlog, cancel: cancel}
	go func() {
		for e := range live {
			r.mu.Lock()
			r.evs = append(r.evs, e)
			r.mu.Unlock()
		}
	}()
	t.Cleanup(cancel)
	return r
}

func (r *recorder) snapshot() []assistant.Event {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.evs)
}

func count(evs []assistant.Event, typ assistant.EventType) int {
	n := 0
	for _, e := range evs {
		if e.Type == typ {
			n++
		}
	}
	return n
}

func (r *recorder) waitFor(t *testing.T, typ assistant.EventType, n int) []assistant.Event {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if evs := r.snapshot(); count(evs, typ) >= n {
			return evs
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %d %s; got %v", n, typ, types(r.snapshot()))
	return nil
}

func lastOf(evs []assistant.Event, typ assistant.EventType) assistant.Event {
	for i := len(evs) - 1; i >= 0; i-- {
		if evs[i].Type == typ {
			return evs[i]
		}
	}
	return assistant.Event{}
}

func TestManager_TextTurn(t *testing.T) {
	h := newHarness(t, nil)
	h.send(t, "hello", "")
	r := h.record(t, 0)
	evs := r.waitFor(t, assistant.EventTurnDone, 1)
	want := []assistant.EventType{assistant.EventSession, assistant.EventTextDelta, assistant.EventTextDone, assistant.EventTurnDone}
	if got := types(evs); !slices.Equal(got, want) {
		t.Fatalf("events %v, want %v", got, want)
	}
	for i := 1; i < len(evs); i++ {
		if evs[i].Seq <= evs[i-1].Seq {
			t.Fatalf("seq not increasing: %d then %d", evs[i-1].Seq, evs[i].Seq)
		}
		if evs[i].At.IsZero() {
			t.Fatal("event without timestamp")
		}
	}
	st := h.starts(t)
	if len(st) != 1 {
		t.Fatalf("want one process start, got %d", len(st))
	}
	if st[0].Cwd != filepath.Join(h.cfg.WorkRoot, h.conv.String()) {
		t.Fatalf("cwd %q", st[0].Cwd)
	}
	wantArgs := ClaudeArgs(ProcessSpec{
		MCPConfigPath: filepath.Join(h.cfg.WorkRoot, h.conv.String(), ".assistant", "mcp.json"), SystemPrompt: "prompt",
		Model: "opus", Effort: "medium", ToolSet: toolSet(t, assistant.ToolSetAssistant),
	})
	if !slices.Equal(st[0].Args, wantArgs) {
		t.Fatalf("argv\n got %q\nwant %q", st[0].Args, wantArgs)
	}
}

// A turn's model and effort override the runner's config, each on its own.
func TestManager_RequestModelSettingsOverrideConfig(t *testing.T) {
	cases := map[string]struct {
		model, effort         string
		wantModel, wantEffort string
	}{
		"both":        {"sonnet", "high", "sonnet", "high"},
		"effort only": {"", "max", "opus", "max"},
		"model only":  {"claude-opus-5-5", "", "claude-opus-5-5", "medium"},
		"neither":     {"", "", "opus", "medium"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, nil) // config: opus at medium
			_, err := h.m.Send(context.Background(), h.conv, assistant.TurnRequest{
				Text: "hello", SystemPrompt: "prompt", WeaverAPIKey: "wvk_key", Model: tc.model, Effort: tc.effort,
			})
			if err != nil {
				t.Fatal(err)
			}
			h.record(t, 0).waitFor(t, assistant.EventTurnDone, 1)
			st := h.starts(t)
			if len(st) != 1 {
				t.Fatalf("want one process start, got %d", len(st))
			}
			wantArgs := ClaudeArgs(ProcessSpec{
				MCPConfigPath: filepath.Join(h.cfg.WorkRoot, h.conv.String(), ".assistant", "mcp.json"), SystemPrompt: "prompt",
				Model: tc.wantModel, Effort: tc.wantEffort, ToolSet: toolSet(t, assistant.ToolSetAssistant),
			})
			if !slices.Equal(st[0].Args, wantArgs) {
				t.Fatalf("argv\n got %q\nwant %q", st[0].Args, wantArgs)
			}
		})
	}
}

// The switch alone decides the credential: an ANTHROPIC_API_KEY the runner
// inherited never reaches a subscription process, and the runner's own
// ASSISTANT_ANTHROPIC_API_KEY never reaches any process under that name.
func TestManager_ProcessEnvFollowsAuth(t *testing.T) {
	cases := map[string]struct {
		auth, wantKey string
	}{
		"empty":        {"", ""},
		"subscription": {"subscription", ""},
		"api key":      {"api_key", "sk-config"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Setenv("ANTHROPIC_API_KEY", "sk-inherited")
			t.Setenv("ASSISTANT_ANTHROPIC_API_KEY", "sk-config")
			h := newHarness(t, func(c *Config) { c.APIKey = "sk-config" })
			if _, err := h.m.Send(context.Background(), h.conv, assistant.TurnRequest{
				Text: "hello", SystemPrompt: "prompt", WeaverAPIKey: "wvk_key", Auth: tc.auth,
			}); err != nil {
				t.Fatal(err)
			}
			h.record(t, 0).waitFor(t, assistant.EventTurnDone, 1)
			st := h.starts(t)
			if len(st) != 1 {
				t.Fatalf("want one process start, got %d", len(st))
			}
			if st[0].AnthropicAPIKey != tc.wantKey || st[0].HasConfigVar {
				t.Fatalf("ANTHROPIC_API_KEY %q (want %q), ASSISTANT_ANTHROPIC_API_KEY seen %t", st[0].AnthropicAPIKey, tc.wantKey, st[0].HasConfigVar)
			}
		})
	}
}

// A running process keeps the credential it started with, so a turn asking
// for the other one never reaches it: without a Weaver key the runner asks for
// one (the API mints and retries), and with one it stops the old process and
// resumes the session in a new one on the asked-for credential. This holds
// whatever happened to the API's stop on a settings change.
func TestManager_TurnOnOtherAuthRestartsProcess(t *testing.T) {
	h := newHarness(t, func(c *Config) { c.APIKey = "sk-config" })
	ctx := context.Background()
	if _, err := h.m.Send(ctx, h.conv, assistant.TurnRequest{Text: "one", SystemPrompt: "prompt", WeaverAPIKey: "wvk_1"}); err != nil {
		t.Fatal(err)
	}
	r := h.record(t, 0)
	r.waitFor(t, assistant.EventTurnDone, 1)

	_, err := h.m.Send(ctx, h.conv, assistant.TurnRequest{Text: "two", Auth: assistant.AuthAPIKey})
	if !errors.Is(err, ErrKeyRequired) {
		t.Fatalf("turn on the key to a subscription process without a Weaver key: %v, want ErrKeyRequired", err)
	}
	if st := h.starts(t); len(st) != 1 {
		t.Fatalf("process starts %d, want 1", len(st))
	}

	if _, err := h.m.Send(ctx, h.conv, assistant.TurnRequest{
		Text: "two", SystemPrompt: "prompt", WeaverAPIKey: "wvk_2", ResumeSessionID: "fake-session", Auth: assistant.AuthAPIKey,
	}); err != nil {
		t.Fatal(err)
	}
	r.waitFor(t, assistant.EventTurnDone, 2)
	st := h.starts(t)
	if len(st) != 2 {
		t.Fatalf("process starts %d, want 2", len(st))
	}
	if a := st[1].Args; st[1].AnthropicAPIKey != "sk-config" || a[len(a)-2] != "--resume" || a[len(a)-1] != "fake-session" {
		t.Fatalf("second start: ANTHROPIC_API_KEY %q, argv %q", st[1].AnthropicAPIKey, a)
	}
	if live := h.m.Live(); len(live.Conversations) != 1 {
		t.Fatalf("live %+v, want only the new process", live)
	}

	// The same credential again goes to the running process.
	if _, err := h.m.Send(ctx, h.conv, assistant.TurnRequest{Text: "three", Auth: assistant.AuthAPIKey}); err != nil {
		t.Fatal(err)
	}
	r.waitFor(t, assistant.EventTurnDone, 3)
	if st := h.starts(t); len(st) != 2 {
		t.Fatalf("process starts %d, want 2", len(st))
	}
}

// A turn asking for the key on a runner with none is refused before the
// running subscription process is stopped, so that chat keeps working.
func TestManager_TurnOnKeyWithoutKeyKeepsProcess(t *testing.T) {
	h := newHarness(t, nil)
	h.send(t, "one", "")
	h.record(t, 0).waitFor(t, assistant.EventTurnDone, 1)
	_, err := h.m.Send(context.Background(), h.conv, assistant.TurnRequest{Text: "two", WeaverAPIKey: "wvk_2", Auth: assistant.AuthAPIKey})
	if !errors.Is(err, ErrAPIKeyMissing) {
		t.Fatalf("err %v, want ErrAPIKeyMissing", err)
	}
	if live := h.m.Live(); len(live.Conversations) != 1 {
		t.Fatalf("live %+v: the subscription process was stopped", live)
	}
}

func TestManager_APIKeyMissing(t *testing.T) {
	h := newHarness(t, nil)
	_, err := h.m.Send(context.Background(), h.conv, assistant.TurnRequest{
		Text: "hello", SystemPrompt: "prompt", WeaverAPIKey: "wvk_key", Auth: "api_key",
	})
	if !errors.Is(err, ErrAPIKeyMissing) {
		t.Fatalf("err %v, want ErrAPIKeyMissing", err)
	}
	if st := h.starts(t); len(st) != 0 {
		t.Fatalf("claude started without a key: %v", st)
	}
}

func TestManager_TurnInFlight(t *testing.T) {
	h := newHarness(t, nil)
	h.send(t, "slow", "")
	_, err := h.m.Send(context.Background(), h.conv, assistant.TurnRequest{Text: "again", WeaverAPIKey: "k"})
	if !errors.Is(err, ErrTurnInFlight) {
		t.Fatalf("got %v, want ErrTurnInFlight", err)
	}
}

func TestManager_KeyRequired(t *testing.T) {
	h := newHarness(t, nil)
	_, err := h.m.Send(context.Background(), h.conv, assistant.TurnRequest{Text: "hello"})
	if !errors.Is(err, ErrKeyRequired) {
		t.Fatalf("got %v, want ErrKeyRequired", err)
	}
	if len(h.starts(t)) != 0 {
		t.Fatal("no process may start without a key")
	}
}

func TestManager_SecondTurnReusesProcess(t *testing.T) {
	h := newHarness(t, nil)
	h.send(t, "one", "")
	r := h.record(t, 0)
	first := r.waitFor(t, assistant.EventTurnDone, 1)
	after, err := h.m.Send(context.Background(), h.conv, assistant.TurnRequest{Text: "two"})
	if err != nil {
		t.Fatalf("second turn on a live process needs no key: %v", err)
	}
	if want := first[len(first)-1].Seq; after != want {
		t.Fatalf("second turn's after = %d, want %d (the last event of turn one)", after, want)
	}
	for _, ev := range r.waitFor(t, assistant.EventTurnDone, 2)[len(first):] {
		if ev.Seq <= after {
			t.Fatalf("turn two event %+v is not after %d", ev, after)
		}
	}
	if n := len(h.starts(t)); n != 1 {
		t.Fatalf("process starts %d, want 1", n)
	}
}

func TestManager_ResumeAfterIdle(t *testing.T) {
	h := newHarness(t, func(c *Config) { c.IdleTimeout = 50 * time.Millisecond })
	h.send(t, "one", "")
	r := h.record(t, 0)
	r.waitFor(t, assistant.EventProcessExited, 1)
	if live := h.m.Live(); len(live.Conversations) != 0 {
		t.Fatalf("idle process still live: %+v", live)
	}
	h.send(t, "two", "s1")
	r.waitFor(t, assistant.EventTurnDone, 2)
	st := h.starts(t)
	if len(st) != 2 {
		t.Fatalf("process starts %d, want 2", len(st))
	}
	a := st[1].Args
	if a[len(a)-2] != "--resume" || a[len(a)-1] != "s1" {
		t.Fatalf("second start argv %q", a)
	}
}

func startWrite(t *testing.T, h *harness) (*recorder, assistant.Event) {
	t.Helper()
	h.send(t, "write it", "")
	r := h.record(t, 0)
	evs := r.waitFor(t, assistant.EventApprovalRequested, 1)
	req := lastOf(evs, assistant.EventApprovalRequested)
	if req.ApprovalID == "" || req.Tool != "update_items" || req.Summary != "update_items TF-1: status → Done" {
		t.Fatalf("approval_requested %+v", req)
	}
	if string(req.Input) != `{"updates":[{"items":["TF-1"],"status":"Done"}]}` {
		t.Fatalf("approval_requested input %s", req.Input)
	}
	return r, req
}

func TestApprovalInput(t *testing.T) {
	small := json.RawMessage(`{"updates":[{"items":["TF-1"],"status":"Done"}]}`)
	// 20,000 four-byte runes: the longest prompt, 80,000+ bytes, still fits the cap.
	wide := json.RawMessage(`{"prompt":"` + strings.Repeat("𝄞", 20000) + `"}`)
	tooBig := json.RawMessage(strings.Repeat("1", approvalInputMaxBytes+1))
	cases := []struct {
		name string
		in   json.RawMessage
		want json.RawMessage
	}{
		{"small", small, small},
		{"max-length non-Latin prompt", wide, wide},
		{"over the cap", tooBig, nil},
		{"not json", json.RawMessage("not json"), nil},
		{"empty", nil, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := approvalInput(tc.in); string(got) != string(tc.want) {
				t.Fatalf("approvalInput = %.60s (len %d), want len %d", got, len(got), len(tc.want))
			}
		})
	}
}

func TestManager_ApprovalAllow(t *testing.T) {
	h := newHarness(t, nil)
	r, req := startWrite(t, h)
	if err := h.m.Answer(context.Background(), h.conv, req.ApprovalID, assistant.ApprovalAnswer{Allow: true}); err != nil {
		t.Fatal(err)
	}
	evs := r.waitFor(t, assistant.EventTurnDone, 1)
	if res := lastOf(evs, assistant.EventApprovalResolved); res.Outcome != assistant.OutcomeAllowed || res.ApprovalID != req.ApprovalID {
		t.Fatalf("resolved %+v", res)
	}
	if fin := lastOf(evs, assistant.EventToolFinished); fin.IsError {
		t.Fatal("allowed tool reported as error")
	}
}

func TestManager_ApprovalDeny(t *testing.T) {
	h := newHarness(t, nil)
	r, req := startWrite(t, h)
	if err := h.m.Answer(context.Background(), h.conv, req.ApprovalID, assistant.ApprovalAnswer{Allow: false}); err != nil {
		t.Fatal(err)
	}
	evs := r.waitFor(t, assistant.EventTurnDone, 1)
	if res := lastOf(evs, assistant.EventApprovalResolved); res.Outcome != assistant.OutcomeDenied {
		t.Fatalf("resolved %+v", res)
	}
	if fin := lastOf(evs, assistant.EventToolFinished); !fin.IsError {
		t.Fatal("denied tool should finish as an error")
	}
}

// A denial gives the model the answer's own message when it has one, and the
// default otherwise.
func TestManagerAnswer_UsesTheGivenDenyMessage(t *testing.T) {
	h := newHarness(t, nil)
	r, first := startWrite(t, h)
	type verdict struct {
		allow bool
		msg   string
	}
	ask := func(wantRequests int, a assistant.ApprovalAnswer) verdict {
		done := make(chan verdict, 1)
		go func() {
			allow, msg := h.m.RequestApproval(context.Background(), h.conv, "update_items", json.RawMessage(`{"updates":[{"items":["TF-1"],"status":"Done"}]}`))
			done <- verdict{allow, msg}
		}()
		evs := r.waitFor(t, assistant.EventApprovalRequested, wantRequests)
		id := lastOf(evs, assistant.EventApprovalRequested).ApprovalID
		if err := h.m.Answer(context.Background(), h.conv, id, a); err != nil {
			t.Fatal(err)
		}
		return <-done
	}
	if got := ask(2, assistant.ApprovalAnswer{Allow: false, Message: "refused: status"}); got != (verdict{false, "refused: status"}) {
		t.Fatalf("given message: %+v", got)
	}
	if got := ask(3, assistant.ApprovalAnswer{Allow: false}); got != (verdict{false, "the user denied this action"}) {
		t.Fatalf("empty message: %+v", got)
	}
	if err := h.m.Answer(context.Background(), h.conv, first.ApprovalID, assistant.ApprovalAnswer{Allow: true}); err != nil {
		t.Fatal(err)
	}
	r.waitFor(t, assistant.EventTurnDone, 1)
}

func TestManager_ApprovalTimeout(t *testing.T) {
	h := newHarness(t, func(c *Config) { c.ApprovalTimeout = 50 * time.Millisecond })
	h.send(t, "write it", "")
	r := h.record(t, 0)
	evs := r.waitFor(t, assistant.EventTurnDone, 1)
	if res := lastOf(evs, assistant.EventApprovalResolved); res.Outcome != assistant.OutcomeTimedOut {
		t.Fatalf("resolved %+v", res)
	}
	if fin := lastOf(evs, assistant.EventToolFinished); !fin.IsError {
		t.Fatal("timed-out approval must deny the tool")
	}
}

func TestManager_ApproveAllForChat(t *testing.T) {
	h := newHarness(t, nil)
	r, req := startWrite(t, h)
	if err := h.m.Answer(context.Background(), h.conv, req.ApprovalID, assistant.ApprovalAnswer{Allow: true, ForChat: true}); err != nil {
		t.Fatal(err)
	}
	r.waitFor(t, assistant.EventTurnDone, 1)
	h.send(t, "write again", "")
	evs := r.waitFor(t, assistant.EventTurnDone, 2)
	if n := count(evs, assistant.EventApprovalRequested); n != 1 {
		t.Fatalf("approve-all should skip the second request; got %d requests", n)
	}
	if fin := lastOf(evs, assistant.EventToolFinished); fin.IsError {
		t.Fatal("approve-all should allow the second write")
	}
}

// "Approve for this chat" covers writes, never a delete: what a delete removes
// cannot be put back, so each one shows its card.
func TestManager_ApproveAllNeverCoversDelete(t *testing.T) {
	h := newHarness(t, nil)
	r, req := startWrite(t, h)
	if err := h.m.Answer(context.Background(), h.conv, req.ApprovalID, assistant.ApprovalAnswer{Allow: true, ForChat: true}); err != nil {
		t.Fatal(err)
	}
	r.waitFor(t, assistant.EventTurnDone, 1)
	h.send(t, "delete it", "")
	evs := r.waitFor(t, assistant.EventApprovalRequested, 2)
	del := lastOf(evs, assistant.EventApprovalRequested)
	if del.Tool != "delete" || del.Summary != "delete item TF-1" {
		t.Fatalf("the delete must ask after approve-all; got %+v", del)
	}
	if err := h.m.Answer(context.Background(), h.conv, del.ApprovalID, assistant.ApprovalAnswer{Allow: true, ForChat: true}); err != nil {
		t.Fatal(err)
	}
	r.waitFor(t, assistant.EventTurnDone, 2)
	// And the next delete asks again, whatever the answer to the last one said.
	h.send(t, "delete it again", "")
	r.waitFor(t, assistant.EventApprovalRequested, 3)
}

// "Approve for this chat" covers a save_workflow call, but not one that drops
// transition actions: its card is where the user sees which ones.
func TestManager_ApproveAllNeverCoversDroppedActions(t *testing.T) {
	h := newHarness(t, nil)
	r, req := startWrite(t, h)
	if err := h.m.Answer(context.Background(), h.conv, req.ApprovalID, assistant.ApprovalAnswer{Allow: true, ForChat: true}); err != nil {
		t.Fatal(err)
	}
	r.waitFor(t, assistant.EventTurnDone, 1)

	h.send(t, "save workflow", "")
	evs := r.waitFor(t, assistant.EventTurnDone, 2)
	if n := count(evs, assistant.EventApprovalRequested); n != 1 {
		t.Fatalf("a save_workflow call that drops nothing must not ask after approve-all; got %d requests in all", n)
	}
	if fin := lastOf(evs, assistant.EventToolFinished); fin.IsError {
		t.Fatalf("the approved save_workflow call must run; got %+v", fin)
	}

	h.send(t, "drop actions", "")
	evs = r.waitFor(t, assistant.EventApprovalRequested, 2)
	drop := lastOf(evs, assistant.EventApprovalRequested)
	if drop.Tool != "save_workflow" {
		t.Fatalf("a call that drops actions must ask after approve-all; got %+v", drop)
	}
	if err := h.m.Answer(context.Background(), h.conv, drop.ApprovalID, assistant.ApprovalAnswer{Allow: true, ForChat: true}); err != nil {
		t.Fatal(err)
	}
	r.waitFor(t, assistant.EventTurnDone, 3)
	// And the next such call asks again, whatever the answer to the last one said.
	h.send(t, "drop actions again", "")
	r.waitFor(t, assistant.EventApprovalRequested, 3)
}

// A call on several things whose input is too large for the card is denied
// without asking: its card would show a one-line summary and nothing else.
func TestManager_BatchTooLargeToShowIsDenied(t *testing.T) {
	h := newHarness(t, nil)
	h.send(t, "huge batch", "")
	r := h.record(t, 0)
	evs := r.waitFor(t, assistant.EventTurnDone, 1)
	if n := count(evs, assistant.EventApprovalRequested); n != 0 {
		t.Fatalf("a batch too large to show must not ask; got %d requests", n)
	}
	if fin := lastOf(evs, assistant.EventToolFinished); !fin.IsError {
		t.Fatal("a batch too large to show must be denied")
	}
}

// After approve-all nothing is approved from a card at all, so size is no
// reason to refuse.
func TestManager_ApproveAllCoversABatchTooLargeToShow(t *testing.T) {
	h := newHarness(t, nil)
	r, req := startWrite(t, h)
	if err := h.m.Answer(context.Background(), h.conv, req.ApprovalID, assistant.ApprovalAnswer{Allow: true, ForChat: true}); err != nil {
		t.Fatal(err)
	}
	r.waitFor(t, assistant.EventTurnDone, 1)
	h.send(t, "huge batch", "")
	evs := r.waitFor(t, assistant.EventTurnDone, 2)
	if fin := lastOf(evs, assistant.EventToolFinished); fin.IsError {
		t.Fatal("approve-all should allow a large batch like any other write")
	}
}

// hugeDropInput is a save_workflow input with one removal that drops actions
// and a description too large for an approval card.
func hugeDropInput() json.RawMessage {
	return json.RawMessage(`{"workflow":"Dev","description":"` + strings.Repeat("x", approvalInputMaxBytes) + `","statuses":[{"name":"review","remove":true}],"drops_actions_on":["review -> done"]}`)
}

// A save_workflow call that drops actions, with an input too large for the
// card, is denied without asking: the summary line cuts the drops it must name.
func TestManager_DropTooLargeToShowIsDenied(t *testing.T) {
	h := newHarness(t, nil)
	h.send(t, "huge drop", "")
	r := h.record(t, 0)
	evs := r.waitFor(t, assistant.EventTurnDone, 1)
	if n := count(evs, assistant.EventApprovalRequested); n != 0 {
		t.Fatalf("a drop too large to show must not ask; got %d requests", n)
	}
	if fin := lastOf(evs, assistant.EventToolFinished); !fin.IsError {
		t.Fatal("a drop too large to show must be denied")
	}
	// The tool-finished event carries no text, so the message the model reads
	// is checked by asking again on the live process. A request that asked
	// instead would wait for an answer: the deadline ends it as a cancel.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if allow, msg := h.m.RequestApproval(ctx, h.conv, "mcp__weaver__save_workflow", hugeDropInput()); allow || msg != approvalTooLargeMessage {
		t.Fatalf("answer = (%v, %q), want a deny with approvalTooLargeMessage", allow, msg)
	}
}

// One target over the cap still asks: the summary names the one thing changed.
func TestManager_OneTargetTooLargeToShowStillAsks(t *testing.T) {
	h := newHarness(t, nil)
	h.send(t, "huge single", "")
	r := h.record(t, 0)
	evs := r.waitFor(t, assistant.EventApprovalRequested, 1)
	req := lastOf(evs, assistant.EventApprovalRequested)
	if req.Tool != "update_items" || !strings.HasPrefix(req.Summary, "update_items TF-1: description → ") || req.Input != nil {
		t.Fatalf("approval_requested %+v", req)
	}
	if err := h.m.Answer(context.Background(), h.conv, req.ApprovalID, assistant.ApprovalAnswer{Allow: true}); err != nil {
		t.Fatal(err)
	}
	r.waitFor(t, assistant.EventTurnDone, 1)
}

func TestManager_ApproveAllClearedOnRestart(t *testing.T) {
	h := newHarness(t, nil)
	r, req := startWrite(t, h)
	if err := h.m.Answer(context.Background(), h.conv, req.ApprovalID, assistant.ApprovalAnswer{Allow: true, ForChat: true}); err != nil {
		t.Fatal(err)
	}
	r.waitFor(t, assistant.EventTurnDone, 1)
	if err := h.m.Stop(context.Background(), h.conv); err != nil {
		t.Fatal(err)
	}
	r.waitFor(t, assistant.EventProcessExited, 1)
	h.send(t, "write again", "fake-session")
	r.waitFor(t, assistant.EventApprovalRequested, 2)
}

func TestManager_ApprovalGone(t *testing.T) {
	h := newHarness(t, nil)
	r, req := startWrite(t, h)
	if err := h.m.Answer(context.Background(), h.conv, req.ApprovalID, assistant.ApprovalAnswer{Allow: true}); err != nil {
		t.Fatal(err)
	}
	if err := h.m.Answer(context.Background(), h.conv, req.ApprovalID, assistant.ApprovalAnswer{Allow: false}); !errors.Is(err, ErrApprovalGone) {
		t.Fatalf("second answer: %v, want ErrApprovalGone", err)
	}
	if err := h.m.Answer(context.Background(), h.conv, "nope", assistant.ApprovalAnswer{}); !errors.Is(err, ErrApprovalGone) {
		t.Fatalf("unknown id: %v", err)
	}
	r.waitFor(t, assistant.EventTurnDone, 1)
}

func TestManager_StopCancelsApproval(t *testing.T) {
	h := newHarness(t, nil)
	r, _ := startWrite(t, h)
	if err := h.m.Stop(context.Background(), h.conv); err != nil {
		t.Fatal(err)
	}
	evs := r.waitFor(t, assistant.EventProcessExited, 1)
	if res := lastOf(evs, assistant.EventApprovalResolved); res.Outcome != assistant.OutcomeCancelled {
		t.Fatalf("resolved %+v", res)
	}
	if err := h.m.Stop(context.Background(), h.conv); err != nil {
		t.Fatalf("stop is idempotent: %v", err)
	}
}

func TestManager_IdleNotDuringApproval(t *testing.T) {
	h := newHarness(t, func(c *Config) { c.IdleTimeout = 50 * time.Millisecond })
	r, req := startWrite(t, h)
	time.Sleep(200 * time.Millisecond)
	if live := h.m.Live(); len(live.Conversations) != 1 || !live.Conversations[0].TurnInFlight {
		t.Fatalf("process must stay live while an approval is pending: %+v", live)
	}
	if err := h.m.Answer(context.Background(), h.conv, req.ApprovalID, assistant.ApprovalAnswer{Allow: true}); err != nil {
		t.Fatal(err)
	}
	r.waitFor(t, assistant.EventProcessExited, 1)
}

func TestManager_Crash(t *testing.T) {
	h := newHarness(t, nil)
	h.send(t, "crash now", "")
	r := h.record(t, 0)
	evs := r.waitFor(t, assistant.EventProcessExited, 1)
	n := len(evs)
	if n < 3 || evs[n-3].Type != assistant.EventError || evs[n-3].Code != assistant.ErrCodeClaudeCrashed ||
		evs[n-2].Type != assistant.EventTurnDone {
		t.Fatalf("crash events %v", types(evs))
	}
	if _, err := h.m.Send(context.Background(), h.conv, assistant.TurnRequest{Text: "after", WeaverAPIKey: "k"}); err != nil {
		t.Fatalf("a crash must not leave the turn in flight: %v", err)
	}
}

func TestManager_SubscribeBacklog(t *testing.T) {
	h := newHarness(t, nil)
	h.send(t, "one", "")
	r := h.record(t, 0)
	r.waitFor(t, assistant.EventTurnDone, 1)
	h.send(t, "two", "")
	all := r.waitFor(t, assistant.EventTurnDone, 2)
	k := all[2].Seq
	backlog, _, cancel, err := h.m.Subscribe(context.Background(), h.conv, k)
	if err != nil {
		t.Fatal(err)
	}
	defer cancel()
	var want []int64
	for _, e := range all {
		if e.Seq > k {
			want = append(want, e.Seq)
		}
	}
	var got []int64
	for _, e := range backlog {
		got = append(got, e.Seq)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("backlog seqs %v, want %v", got, want)
	}
}

func TestManager_BufferKeepsLastTurns(t *testing.T) {
	h := newHarness(t, func(c *Config) { c.BufferTurns = 1 })
	h.send(t, "one", "")
	r := h.record(t, 0)
	r.waitFor(t, assistant.EventTurnDone, 1)
	h.send(t, "two", "")
	r.waitFor(t, assistant.EventTurnDone, 2)
	backlog, _, cancel, err := h.m.Subscribe(context.Background(), h.conv, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer cancel()
	if n := count(backlog, assistant.EventTurnDone); n != 1 {
		t.Fatalf("buffer of one turn holds %d turns", n)
	}
}

func TestManager_NoConversation(t *testing.T) {
	h := newHarness(t, nil)
	if _, _, _, err := h.m.Subscribe(context.Background(), h.conv, 0); !errors.Is(err, ErrNoConversation) {
		t.Fatalf("got %v", err)
	}
}

func TestManager_MCPConfigPerms(t *testing.T) {
	h := newHarness(t, nil)
	h.send(t, "hello", "")
	r := h.record(t, 0)
	r.waitFor(t, assistant.EventTurnDone, 1)
	path := filepath.Join(h.cfg.WorkRoot, h.conv.String(), ".assistant", "mcp.json")
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("mcp config mode %v", fi.Mode().Perm())
	}
	b, _ := os.ReadFile(path)
	if !strings.Contains(string(b), "wvk_key") {
		t.Fatal("config should carry the key")
	}
	if err := h.m.Stop(context.Background(), h.conv); err != nil {
		t.Fatal(err)
	}
	r.waitFor(t, assistant.EventProcessExited, 1)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("config must be removed after exit: %v", err)
	}
}

func TestManager_LiveAndEpoch(t *testing.T) {
	h := newHarness(t, nil)
	if h.m.Epoch() == "" {
		t.Fatal("empty epoch")
	}
	h.send(t, "hello", "")
	r := h.record(t, 0)
	evs := r.waitFor(t, assistant.EventTurnDone, 1)
	live := h.m.Live()
	if live.Epoch != h.m.Epoch() || len(live.Conversations) != 1 {
		t.Fatalf("live %+v", live)
	}
	c := live.Conversations[0]
	if c.ConversationID != h.conv || c.LastSeq != evs[len(evs)-1].Seq || c.TurnInFlight {
		t.Fatalf("live conversation %+v", c)
	}
}

// Two conversations run side by side: each gets its own process in its own
// work dir, and a subscriber sees only its own conversation's events.
func TestManager_TwoConversationsRunAtOnce(t *testing.T) {
	h := newHarness(t, nil)
	convA, convB := uuid.New(), uuid.New()
	for conv, resume := range map[uuid.UUID]string{convA: "sess-a", convB: "sess-b"} {
		// "slow" keeps each fake process busy long enough for both turns to overlap.
		if _, err := h.m.Send(context.Background(), conv, assistant.TurnRequest{
			Text: "slow", SystemPrompt: "prompt", WeaverAPIKey: "wvk_key", ResumeSessionID: resume,
		}); err != nil {
			t.Fatalf("send on %s: %v", conv, err)
		}
	}
	recA, recB := h.recordConv(t, convA, 0), h.recordConv(t, convB, 0)

	live := h.m.Live()
	inFlight := map[uuid.UUID]bool{}
	for _, c := range live.Conversations {
		inFlight[c.ConversationID] = c.TurnInFlight
	}
	if len(live.Conversations) != 2 || !inFlight[convA] || !inFlight[convB] {
		t.Fatalf("live %+v, want both conversations with a turn in flight", live)
	}

	// The fake logs its cwd as it starts, so the log may lag the sends.
	wantCwds := []string{filepath.Join(h.cfg.WorkRoot, convA.String()), filepath.Join(h.cfg.WorkRoot, convB.String())}
	slices.Sort(wantCwds)
	var cwds []string
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		cwds = cwds[:0]
		for _, s := range h.starts(t) {
			cwds = append(cwds, s.Cwd)
		}
		slices.Sort(cwds)
		if slices.Equal(cwds, wantCwds) {
			break
		}
	}
	if !slices.Equal(cwds, wantCwds) {
		t.Fatalf("claude cwds %v, want %v", cwds, wantCwds)
	}

	// The fake echoes --resume as the session id, which tells the two apart.
	for rec, want := range map[*recorder]string{recA: "sess-a", recB: "sess-b"} {
		evs := rec.waitFor(t, assistant.EventTurnDone, 1)
		if got := count(evs, assistant.EventTurnDone); got != 1 {
			t.Fatalf("%s: %d turn_done events, want 1: %v", want, got, types(evs))
		}
		if got := lastOf(evs, assistant.EventSession).SessionID; got != want {
			t.Fatalf("subscriber for %s saw session %q", want, got)
		}
	}
}

// A turn with Context7 on gives its process the server, with the runner's key,
// and the two lookup tools; the key itself never reaches the process's env.
func TestManager_Context7ReachesConfigAndArgs(t *testing.T) {
	t.Setenv("ASSISTANT_CONTEXT7_API_KEY", "ctx7sk-env")
	h := newHarness(t, func(c *Config) { c.Context7Key = "ctx7sk-test" })
	if _, err := h.m.Send(context.Background(), h.conv, assistant.TurnRequest{
		Text: "hello", SystemPrompt: "prompt", WeaverAPIKey: "wvk_key", Context7: true,
	}); err != nil {
		t.Fatal(err)
	}
	h.record(t, 0).waitFor(t, assistant.EventTurnDone, 1)
	cfgPath := filepath.Join(h.cfg.WorkRoot, h.conv.String(), ".assistant", "mcp.json")
	b, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		MCPServers map[string]struct {
			Type    string            `json:"type"`
			URL     string            `json:"url"`
			Headers map[string]string `json:"headers"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal(b, &cfg); err != nil {
		t.Fatal(err)
	}
	if c := cfg.MCPServers["context7"]; c.Type != "http" || c.URL != Context7URL || c.Headers["Authorization"] != "Bearer ctx7sk-test" {
		t.Fatalf("context7 server: %+v", c)
	}
	st := h.starts(t)
	if len(st) != 1 {
		t.Fatalf("want one process start, got %d", len(st))
	}
	wantArgs := ClaudeArgs(ProcessSpec{MCPConfigPath: cfgPath, SystemPrompt: "prompt", Model: "opus", Effort: "medium", Context7: true, ToolSet: toolSet(t, assistant.ToolSetAssistant)})
	if !slices.Equal(st[0].Args, wantArgs) {
		t.Fatalf("argv\n got %q\nwant %q", st[0].Args, wantArgs)
	}
	if st[0].HasContext7Var {
		t.Fatal("the claude process saw ASSISTANT_CONTEXT7_API_KEY")
	}
}

// The switch alone decides whether a process can reach Context7: a turn on the
// other value restarts the idle process, resuming its session, whatever became
// of the API's stop when the switch flipped.
func TestManager_TurnOnOtherContext7RestartsProcess(t *testing.T) {
	h := newHarness(t, nil)
	ctx := context.Background()
	if _, err := h.m.Send(ctx, h.conv, assistant.TurnRequest{Text: "one", SystemPrompt: "prompt", WeaverAPIKey: "wvk_1"}); err != nil {
		t.Fatal(err)
	}
	r := h.record(t, 0)
	r.waitFor(t, assistant.EventTurnDone, 1)

	_, err := h.m.Send(ctx, h.conv, assistant.TurnRequest{Text: "two", Context7: true})
	if !errors.Is(err, ErrKeyRequired) {
		t.Fatalf("turn with Context7 on to a process without it, no Weaver key: %v, want ErrKeyRequired", err)
	}
	if st := h.starts(t); len(st) != 1 {
		t.Fatalf("process starts %d, want 1", len(st))
	}

	if _, err := h.m.Send(ctx, h.conv, assistant.TurnRequest{
		Text: "two", SystemPrompt: "prompt", WeaverAPIKey: "wvk_2", ResumeSessionID: "fake-session", Context7: true,
	}); err != nil {
		t.Fatal(err)
	}
	r.waitFor(t, assistant.EventTurnDone, 2)
	st := h.starts(t)
	if len(st) != 2 {
		t.Fatalf("process starts %d, want 2", len(st))
	}
	a := st[1].Args
	if !strings.HasSuffix(argAfter(a, "--allowedTools"), ",mcp__context7__query-docs") || a[len(a)-2] != "--resume" || a[len(a)-1] != "fake-session" {
		t.Fatalf("second start argv %q", a)
	}

	// The same value again goes to the running process.
	if _, err := h.m.Send(ctx, h.conv, assistant.TurnRequest{Text: "three", Context7: true}); err != nil {
		t.Fatal(err)
	}
	r.waitFor(t, assistant.EventTurnDone, 3)
	if st := h.starts(t); len(st) != 2 {
		t.Fatalf("process starts %d, want 2", len(st))
	}
}

// The safety direction: a process started with Context7 on never serves a turn
// sent with it off. Switched off while the API's stop never reached the
// runner, the old process restarts without the server on its next turn.
func TestManager_TurnOffContext7RestartsProcess(t *testing.T) {
	h := newHarness(t, nil)
	ctx := context.Background()
	if _, err := h.m.Send(ctx, h.conv, assistant.TurnRequest{Text: "one", SystemPrompt: "prompt", WeaverAPIKey: "wvk_1", Context7: true}); err != nil {
		t.Fatal(err)
	}
	r := h.record(t, 0)
	r.waitFor(t, assistant.EventTurnDone, 1)

	_, err := h.m.Send(ctx, h.conv, assistant.TurnRequest{Text: "two"})
	if !errors.Is(err, ErrKeyRequired) {
		t.Fatalf("turn with Context7 off to a process with it, no Weaver key: %v, want ErrKeyRequired", err)
	}
	if st := h.starts(t); len(st) != 1 {
		t.Fatalf("process starts %d, want 1", len(st))
	}

	if _, err := h.m.Send(ctx, h.conv, assistant.TurnRequest{
		Text: "two", SystemPrompt: "prompt", WeaverAPIKey: "wvk_2", ResumeSessionID: "fake-session",
	}); err != nil {
		t.Fatal(err)
	}
	r.waitFor(t, assistant.EventTurnDone, 2)
	st := h.starts(t)
	if len(st) != 2 {
		t.Fatalf("process starts %d, want 2", len(st))
	}
	a := st[1].Args
	for _, arg := range a {
		if strings.Contains(arg, "context7") {
			t.Fatalf("second start still names Context7: %q", a)
		}
	}
	if a[len(a)-2] != "--resume" || a[len(a)-1] != "fake-session" {
		t.Fatalf("second start argv %q", a)
	}
}

// weaverToolSet is the WEAVER_TOOLSET of the mcp.json the conversation's
// current process started with.
func (h *harness) weaverToolSet(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(h.cfg.WorkRoot, h.conv.String(), ".assistant", "mcp.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		MCPServers map[string]struct {
			Env map[string]string `json:"env"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal(b, &cfg); err != nil {
		t.Fatal(err)
	}
	return cfg.MCPServers["weaver"].Env["WEAVER_TOOLSET"]
}

// "full" is a set of mcp/toolset.json that the runner must never start.
func TestManager_UnknownToolSetFailsTheTurn(t *testing.T) {
	h := newHarness(t, nil)
	_, err := h.m.Send(context.Background(), h.conv, assistant.TurnRequest{Text: "hi", SystemPrompt: "prompt", WeaverAPIKey: "wvk_1", ToolSet: "full"})
	if !errors.Is(err, assistant.ErrUnknownToolSet) {
		t.Fatalf("err %v, want ErrUnknownToolSet", err)
	}
	if st := h.starts(t); len(st) != 0 {
		t.Fatalf("process starts %d, want 0", len(st))
	}
}

func TestManager_EmptyToolSetIsAssistant(t *testing.T) {
	h := newHarness(t, nil)
	ctx := context.Background()
	if _, err := h.m.Send(ctx, h.conv, assistant.TurnRequest{Text: "one", SystemPrompt: "prompt", WeaverAPIKey: "wvk_1"}); err != nil {
		t.Fatal(err)
	}
	r := h.record(t, 0)
	r.waitFor(t, assistant.EventTurnDone, 1)
	if got := h.weaverToolSet(t); got != assistant.ToolSetAssistant {
		t.Fatalf("WEAVER_TOOLSET %q, want assistant", got)
	}
	if _, err := h.m.Send(ctx, h.conv, assistant.TurnRequest{Text: "two", ToolSet: assistant.ToolSetAssistant}); err != nil {
		t.Fatal(err)
	}
	r.waitFor(t, assistant.EventTurnDone, 2)
	if st := h.starts(t); len(st) != 1 {
		t.Fatalf("process starts %d, want 1", len(st))
	}
}

// A process keeps the tool set it started with: a turn on the other one
// restarts it, resuming the session, and the first process's approve-all does
// not carry over.
func TestManager_TurnOnOtherToolSetRestartsProcess(t *testing.T) {
	h := newHarness(t, nil)
	ctx := context.Background()
	r, req := startWrite(t, h)
	if err := h.m.Answer(ctx, h.conv, req.ApprovalID, assistant.ApprovalAnswer{Allow: true, ForChat: true}); err != nil {
		t.Fatal(err)
	}
	r.waitFor(t, assistant.EventTurnDone, 1)

	_, err := h.m.Send(ctx, h.conv, assistant.TurnRequest{Text: "two", ToolSet: assistant.ToolSetReader})
	if !errors.Is(err, ErrKeyRequired) {
		t.Fatalf("turn on the reader set, no Weaver key: %v, want ErrKeyRequired", err)
	}
	if st := h.starts(t); len(st) != 1 {
		t.Fatalf("process starts %d, want 1", len(st))
	}

	if _, err := h.m.Send(ctx, h.conv, assistant.TurnRequest{
		Text: "two", SystemPrompt: "prompt", WeaverAPIKey: "wvk_2", ResumeSessionID: "fake-session", ToolSet: assistant.ToolSetReader,
	}); err != nil {
		t.Fatal(err)
	}
	r.waitFor(t, assistant.EventTurnDone, 2)
	st := h.starts(t)
	if len(st) != 2 {
		t.Fatalf("process starts %d, want 2", len(st))
	}
	a := st[1].Args
	if a[len(a)-2] != "--resume" || a[len(a)-1] != "fake-session" {
		t.Fatalf("second start argv %q", a)
	}
	if got, want := argAfter(a, "--allowedTools"), prefixed(toolSet(t, assistant.ToolSetReader).NoAsk()); got != want {
		t.Fatalf("second start --allowedTools %q, want %q", got, want)
	}
	if got := h.weaverToolSet(t); got != assistant.ToolSetReader {
		t.Fatalf("WEAVER_TOOLSET %q, want reader", got)
	}

	// The same set again goes to the running process.
	if _, err := h.m.Send(ctx, h.conv, assistant.TurnRequest{Text: "three", ToolSet: assistant.ToolSetReader}); err != nil {
		t.Fatal(err)
	}
	r.waitFor(t, assistant.EventTurnDone, 3)
	if st := h.starts(t); len(st) != 2 {
		t.Fatalf("process starts %d, want 2", len(st))
	}

	// Back to the assistant set: a third process, which asks again.
	if _, err := h.m.Send(ctx, h.conv, assistant.TurnRequest{
		Text: "write it", SystemPrompt: "prompt", WeaverAPIKey: "wvk_3", ResumeSessionID: "fake-session", ToolSet: assistant.ToolSetAssistant,
	}); err != nil {
		t.Fatal(err)
	}
	r.waitFor(t, assistant.EventApprovalRequested, 2)
	if st := h.starts(t); len(st) != 3 {
		t.Fatalf("process starts %d, want 3", len(st))
	}
}
