package handler

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/rs/zerolog"

	"github.com/aidan-bailey/weaver/internal/assistant"
	"github.com/aidan-bailey/weaver/internal/middleware"
	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/service"
)

// --- fakes ---

type ahtRepo struct {
	mu    sync.Mutex
	convs map[uuid.UUID]*model.AssistantConversation
	msgs  []model.AssistantMessage
}

func (r *ahtRepo) GetConversation(_ context.Context, u uuid.UUID) (*model.AssistantConversation, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	c, ok := r.convs[u]
	if !ok {
		return nil, model.ErrNotFound
	}
	cp := *c
	return &cp, nil
}

func (r *ahtRepo) EnsureGeneral(ctx context.Context, u uuid.UUID) (*model.AssistantConversation, error) {
	r.mu.Lock()
	if _, ok := r.convs[u]; !ok {
		r.convs[u] = &model.AssistantConversation{ID: u, UserID: u, UpdatedAt: time.Now()}
	}
	r.mu.Unlock()
	return r.GetConversation(ctx, u)
}

// The legacy routes reach only General, so the item methods find nothing.

func (r *ahtRepo) GetItemConversation(context.Context, uuid.UUID, uuid.UUID) (*model.AssistantConversation, error) {
	return nil, model.ErrNotFound
}

func (r *ahtRepo) EnsureItemConversation(context.Context, uuid.UUID, uuid.UUID) (*model.AssistantConversation, error) {
	return nil, model.ErrNotFound
}

func (r *ahtRepo) ListOpenItemConversations(context.Context, uuid.UUID) ([]model.AssistantItemConversation, error) {
	return nil, nil
}

func (r *ahtRepo) GetItemRef(context.Context, uuid.UUID) (*model.AssistantItemRef, error) {
	return nil, model.ErrNotFound
}

func (r *ahtRepo) ListUserConversationIDs(_ context.Context, u uuid.UUID) ([]uuid.UUID, error) {
	return []uuid.UUID{u}, nil
}

func (r *ahtRepo) SetClosed(context.Context, uuid.UUID, bool) error { return nil }

func (r *ahtRepo) Touch(context.Context, uuid.UUID) error { return nil }

func (r *ahtRepo) set(u uuid.UUID, f func(*model.AssistantConversation)) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if c, ok := r.convs[u]; ok {
		f(c)
	}
	return nil
}

func (r *ahtRepo) SetAPIKey(_ context.Context, u uuid.UUID, k *uuid.UUID) error {
	return r.set(u, func(c *model.AssistantConversation) { c.APIKeyID = k })
}

func (r *ahtRepo) ClearAPIKey(_ context.Context, u, k uuid.UUID) error {
	return r.set(u, func(c *model.AssistantConversation) {
		if c.APIKeyID != nil && *c.APIKeyID == k {
			c.APIKeyID = nil
		}
	})
}

func (r *ahtRepo) SetSession(_ context.Context, u uuid.UUID, s string) error {
	return r.set(u, func(c *model.AssistantConversation) { c.ClaudeSessionID = &s })
}

func (r *ahtRepo) SetProgress(_ context.Context, u uuid.UUID, e string, seq int64) error {
	return r.set(u, func(c *model.AssistantConversation) { c.RunnerEpoch = &e; c.LastSeq = seq })
}

func (r *ahtRepo) ListWithKeys(context.Context) ([]model.AssistantConversation, error) {
	return nil, nil
}

func (r *ahtRepo) ResetConversation(_ context.Context, u uuid.UUID) error {
	r.mu.Lock()
	r.msgs = nil
	r.mu.Unlock()
	return r.set(u, func(c *model.AssistantConversation) { c.RunnerEpoch = nil; c.LastSeq = 0 })
}

func (r *ahtRepo) AppendMessage(_ context.Context, m *model.AssistantMessage) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	m.ID = uuid.Must(uuid.NewV7())
	m.CreatedAt = time.Now().UTC()
	r.msgs = append(r.msgs, *m)
	return nil
}

func (r *ahtRepo) SetApprovalOutcome(context.Context, uuid.UUID, string, string) error { return nil }

func (r *ahtRepo) ListMessages(_ context.Context, _ uuid.UUID, before *uuid.UUID, limit int) ([]model.AssistantMessage, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := []model.AssistantMessage{}
	for _, m := range r.msgs {
		if before == nil || m.ID.String() < before.String() {
			out = append(out, m)
		}
	}
	if len(out) > limit {
		out = out[len(out)-limit:]
	}
	return out, nil
}

type ahtRunner struct {
	mu        sync.Mutex
	sendErr   error
	answerErr error
	stream    chan assistant.Event
}

func (r *ahtRunner) Status(context.Context) (assistant.Status, error) {
	return assistant.Status{SignedIn: true, Version: "2.1.334"}, nil
}

func (r *ahtRunner) Live(context.Context) (assistant.LiveList, error) {
	return assistant.LiveList{Epoch: "e1"}, nil
}

func (r *ahtRunner) SendTurn(context.Context, uuid.UUID, assistant.TurnRequest) (assistant.TurnAccepted, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.sendErr != nil {
		return assistant.TurnAccepted{}, r.sendErr
	}
	return assistant.TurnAccepted{Epoch: "e1"}, nil
}

func (r *ahtRunner) Answer(context.Context, uuid.UUID, string, assistant.ApprovalAnswer) error {
	return r.answerErr
}

func (r *ahtRunner) Stop(context.Context, uuid.UUID) error { return nil }

func (r *ahtRunner) Events(ctx context.Context, _ uuid.UUID, _ int64, fn func(assistant.Event) error) error {
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case ev := <-r.stream:
			if err := fn(ev); err != nil {
				return err
			}
		}
	}
}

type ahtKeys struct{}

func (ahtKeys) CreateAPIKey(context.Context, uuid.UUID, string, []string, *time.Time) (*model.APIKey, string, error) {
	return &model.APIKey{ID: uuid.New()}, "wvk_x", nil
}

func (ahtKeys) DeleteByID(context.Context, uuid.UUID) error { return nil }

type ahtSettings struct{ on bool }

func (s ahtSettings) Get(_ context.Context, key string) (*model.SystemSetting, error) {
	if key != model.SettingAssistantEnabled {
		return nil, model.ErrNotFound
	}
	v, _ := json.Marshal(s.on)
	return &model.SystemSetting{Key: key, Value: v}, nil
}

// --- harness ---

type ahtEnv struct {
	h      *AssistantHandler
	runner *ahtRunner
	admin  *model.AuthInfo
}

func newAhtEnv(t *testing.T, enabled bool, heartbeat time.Duration) *ahtEnv {
	t.Helper()
	runner := &ahtRunner{stream: make(chan assistant.Event, 16)}
	svc := service.NewAssistantService(service.AssistantDeps{
		Repo: &ahtRepo{convs: map[uuid.UUID]*model.AssistantConversation{}}, Runner: runner,
		Settings: ahtSettings{on: enabled}, KeyMinter: ahtKeys{}, KeyRevoker: ahtKeys{}, BaseURL: "https://weaver.example",
	})
	t.Cleanup(svc.Close)
	return &ahtEnv{
		h: NewAssistantHandler(svc, heartbeat), runner: runner,
		admin: &model.AuthInfo{UserID: uuid.New(), Email: "ada@example.test", GlobalRole: model.RoleAdmin},
	}
}

func (e *ahtEnv) router(info *model.AuthInfo) http.Handler {
	r := chi.NewRouter()
	// The production stack wraps the writer; the stream must still flush and
	// clear its write deadline through it.
	r.Use(middleware.Logging(zerolog.Nop()), middleware.Metrics)
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			if info != nil {
				req = req.WithContext(model.ContextWithAuthInfo(req.Context(), info))
			}
			next.ServeHTTP(w, req)
		})
	})
	r.Route("/api/v1/"+PathAssistant, func(r chi.Router) {
		r.Use(middleware.RequireAdmin)
		e.h.Routes(r)
	})
	return r
}

func (e *ahtEnv) serve(method, target, body string, info *model.AuthInfo) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	e.router(info).ServeHTTP(w, httptest.NewRequest(method, target, bytes.NewBufferString(body)))
	return w
}

const ahtBase = "/api/v1/assistant"

func errorKeyOf(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	var resp struct {
		Error struct {
			Key string `json:"error_key"`
		} `json:"error"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &resp)
	return resp.Error.Key
}

// --- tests ---

func TestAssistantHandler_AdminOnly(t *testing.T) {
	e := newAhtEnv(t, true, time.Second)
	user := &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleUser}
	for _, rt := range [][2]string{
		{"GET", ahtBase + "/status"}, {"GET", ahtBase + "/conversation"}, {"POST", ahtBase + "/conversation/messages"},
		{"GET", ahtBase + "/conversation/stream"}, {"POST", ahtBase + "/conversation/approvals/a1"}, {"DELETE", ahtBase + "/conversation"},
	} {
		if w := e.serve(rt[0], rt[1], `{"text":"hi"}`, user); w.Code != http.StatusForbidden {
			t.Errorf("%s %s: %d", rt[0], rt[1], w.Code)
		}
	}
}

func TestAssistantHandler_Status(t *testing.T) {
	e := newAhtEnv(t, false, time.Second)
	w := e.serve("GET", ahtBase+"/status", "", e.admin)
	if w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	var resp struct {
		Data service.AssistantStatusView `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &resp)
	if !resp.Data.Configured || resp.Data.Enabled || !resp.Data.SignedIn {
		t.Fatalf("%+v", resp.Data)
	}
}

func TestAssistantHandler_Unavailable(t *testing.T) {
	e := newAhtEnv(t, false, time.Second)
	w := e.serve("POST", ahtBase+"/conversation/messages", `{"text":"hi"}`, e.admin)
	if w.Code != http.StatusConflict || errorKeyOf(t, w) != "assistant_unavailable" {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}

func TestAssistantHandler_SendAndConversation(t *testing.T) {
	e := newAhtEnv(t, true, time.Second)
	body := `{"text":"close this","context":{"namespace":"acme","project_key":"TF","page":"item","item_number":141}}`
	w := e.serve("POST", ahtBase+"/conversation/messages", body, e.admin)
	if w.Code != http.StatusCreated {
		t.Fatalf("send %d %s", w.Code, w.Body)
	}
	var sent struct {
		Data model.AssistantMessage `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &sent)
	if sent.Data.Role != "user" || !strings.Contains(string(sent.Data.Content), "close this") {
		t.Fatalf("sent %+v", sent.Data)
	}
	w = e.serve("GET", ahtBase+"/conversation?limit=10", "", e.admin)
	if w.Code != http.StatusOK {
		t.Fatalf("conversation %d %s", w.Code, w.Body)
	}
	var conv struct {
		Data service.AssistantConversationView `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &conv)
	if len(conv.Data.Messages) != 1 || !conv.Data.TurnInFlight {
		t.Fatalf("conversation %+v", conv.Data)
	}
	if w := e.serve("GET", ahtBase+"/conversation?before=nope", "", e.admin); w.Code != http.StatusBadRequest {
		t.Fatalf("bad cursor %d", w.Code)
	}
	if w := e.serve("GET", ahtBase+"/conversation?limit=x", "", e.admin); w.Code != http.StatusBadRequest {
		t.Fatalf("bad limit %d", w.Code)
	}
}

func TestAssistantHandler_TurnInFlight(t *testing.T) {
	e := newAhtEnv(t, true, time.Second)
	if w := e.serve("POST", ahtBase+"/conversation/messages", `{"text":"one"}`, e.admin); w.Code != http.StatusCreated {
		t.Fatalf("first %d", w.Code)
	}
	w := e.serve("POST", ahtBase+"/conversation/messages", `{"text":"two"}`, e.admin)
	if w.Code != http.StatusConflict || errorKeyOf(t, w) != "assistant_turn_in_flight" {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}

func TestAssistantHandler_ApprovalGone(t *testing.T) {
	e := newAhtEnv(t, true, time.Second)
	if w := e.serve("POST", ahtBase+"/conversation/approvals/a1", `{"allow":true,"for_chat":true}`, e.admin); w.Code != http.StatusNoContent {
		t.Fatalf("answer %d %s", w.Code, w.Body)
	}
	e.runner.answerErr = assistant.ErrApprovalGone
	w := e.serve("POST", ahtBase+"/conversation/approvals/a1", `{"allow":true}`, e.admin)
	if w.Code != http.StatusConflict || errorKeyOf(t, w) != "assistant_approval_gone" {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if w := e.serve("POST", ahtBase+"/conversation/approvals/a1", `{`, e.admin); w.Code != http.StatusBadRequest {
		t.Fatalf("bad json %d", w.Code)
	}
}

func TestAssistantHandler_SendValidation(t *testing.T) {
	e := newAhtEnv(t, true, time.Second)
	long, _ := json.Marshal(map[string]string{"text": strings.Repeat("a", 16<<10+1)})
	for name, body := range map[string]string{"empty": `{"text":"  "}`, "too long": string(long), "bad json": `{"text":`} {
		if w := e.serve("POST", ahtBase+"/conversation/messages", body, e.admin); w.Code != http.StatusBadRequest {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
		}
	}
}

func TestAssistantHandler_RunnerUnreachable(t *testing.T) {
	e := newAhtEnv(t, true, time.Second)
	e.runner.sendErr = assistant.ErrRunnerUnreachable
	w := e.serve("POST", ahtBase+"/conversation/messages", `{"text":"hi"}`, e.admin)
	if w.Code != http.StatusServiceUnavailable || errorKeyOf(t, w) != "assistant_runner_unreachable" {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}

func TestAssistantHandler_NewChat(t *testing.T) {
	e := newAhtEnv(t, true, time.Second)
	if w := e.serve("DELETE", ahtBase+"/conversation", "", e.admin); w.Code != http.StatusNoContent {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}

// startStream serves the router on a real listener (for streaming and write
// deadlines) and returns the stream's lines, read by one goroutine.
func startStream(t *testing.T, h http.Handler, writeTimeout time.Duration, query string) (<-chan string, func()) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: h, WriteTimeout: writeTimeout}
	go func() { _ = srv.Serve(ln) }()
	ctx, cancel := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(ctx, "GET", "http://"+ln.Addr().String()+ahtBase+"/conversation/stream"+query, nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("stream %d %q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	lines := make(chan string, 64)
	go func() {
		defer close(lines)
		r := bufio.NewReader(resp.Body)
		for {
			l, err := r.ReadString('\n')
			if err != nil {
				return
			}
			lines <- strings.TrimRight(l, "\n")
		}
	}()
	return lines, func() {
		cancel()
		_ = resp.Body.Close()
		_ = srv.Close()
	}
}

func readUntil(t *testing.T, lines <-chan string, want string, timeout time.Duration) []string {
	t.Helper()
	var got []string
	deadline := time.After(timeout)
	for {
		select {
		case l, ok := <-lines:
			if !ok {
				t.Fatalf("stream ended before %q; got %q", want, got)
			}
			got = append(got, l)
			if l == want {
				return got
			}
		case <-deadline:
			t.Fatalf("no %q within %v; got %q", want, timeout, got)
		}
	}
}

func TestAssistantHandler_StreamBacklogAndLive(t *testing.T) {
	e := newAhtEnv(t, true, time.Hour)
	if w := e.serve("POST", ahtBase+"/conversation/messages", `{"text":"hi"}`, e.admin); w.Code != http.StatusCreated {
		t.Fatalf("send %d", w.Code)
	}
	e.runner.stream <- assistant.Event{Seq: 1, Type: assistant.EventTextDelta, Text: "a"}
	e.runner.stream <- assistant.Event{Seq: 2, Type: assistant.EventTextDelta, Text: "b"}
	deadline := time.Now().Add(3 * time.Second)
	for {
		w := e.serve("GET", ahtBase+"/conversation", "", e.admin)
		if strings.Contains(w.Body.String(), `"last_seq":2`) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("consumer did not reach seq 2")
		}
		time.Sleep(5 * time.Millisecond)
	}
	r, stop := startStream(t, e.router(e.admin), 0, "?after=1")
	defer stop()
	got := readUntil(t, r, "id: 2", 3*time.Second)
	if strings.Contains(strings.Join(got, "\n"), "id: 1") {
		t.Fatalf("event 1 replayed despite after=1: %q", got)
	}
	readUntil(t, r, "event: text_delta", time.Second)
	e.runner.stream <- assistant.Event{Seq: 3, Type: assistant.EventTurnDone}
	readUntil(t, r, "id: 3", 3*time.Second)
	readUntil(t, r, "event: turn_done", time.Second)

	if w := e.serve("GET", ahtBase+"/conversation/stream?after=x", "", e.admin); w.Code != http.StatusBadRequest {
		t.Fatalf("bad after %d", w.Code)
	}
}

func TestAssistantHandler_StreamHeartbeatAndDeadline(t *testing.T) {
	e := newAhtEnv(t, true, 20*time.Millisecond)
	r, stop := startStream(t, e.router(e.admin), 100*time.Millisecond, "")
	defer stop()
	time.Sleep(300 * time.Millisecond) // past the server's WriteTimeout
	readUntil(t, r, ": ping", time.Second)
	readUntil(t, r, ": ping", time.Second)
}
