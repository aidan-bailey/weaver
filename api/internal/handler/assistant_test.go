package handler

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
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
	order []uuid.UUID // item conversations, oldest first
}

// ahtItemID is the work item the fake item services resolve for number n.
func ahtItemID(n int) uuid.UUID { return uuid.NewSHA1(uuid.NameSpaceOID, []byte{byte(n)}) }

const ahtItemTitle = "Fix the thing"

func ahtRef(id uuid.UUID) model.AssistantItemRef {
	for n := 1; n < 256; n++ {
		if ahtItemID(n) == id {
			return model.AssistantItemRef{WorkItemID: id, Namespace: "default", ProjectKey: "ADEVT", Number: n, Title: ahtItemTitle}
		}
	}
	panic("unknown item")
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

func (r *ahtRepo) GetItemConversation(_ context.Context, user, item uuid.UUID) (*model.AssistantConversation, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, id := range r.order {
		if c := r.convs[id]; c.UserID == user && *c.WorkItemID == item {
			cp := *c
			return &cp, nil
		}
	}
	return nil, model.ErrNotFound
}

func (r *ahtRepo) EnsureItemConversation(ctx context.Context, user, item uuid.UUID) (*model.AssistantConversation, error) {
	if c, err := r.GetItemConversation(ctx, user, item); err == nil {
		_ = r.SetClosed(ctx, c.ID, false)
		return r.GetConversation(ctx, c.ID)
	}
	r.mu.Lock()
	id := uuid.New()
	r.convs[id] = &model.AssistantConversation{ID: id, UserID: user, WorkItemID: &item, LastActiveAt: time.Now(), UpdatedAt: time.Now()}
	r.order = append(r.order, id)
	r.mu.Unlock()
	return r.GetConversation(ctx, id)
}

func (r *ahtRepo) CreateTemp(ctx context.Context, user uuid.UUID) (*model.AssistantConversation, error) {
	r.mu.Lock()
	id := uuid.New()
	r.convs[id] = &model.AssistantConversation{ID: id, UserID: user, Temporary: true, LastActiveAt: time.Now(), UpdatedAt: time.Now()}
	r.mu.Unlock()
	return r.GetConversation(ctx, id)
}

func (r *ahtRepo) DeleteTemp(_ context.Context, id uuid.UUID) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if c, ok := r.convs[id]; !ok || !c.Temporary {
		return nil
	}
	delete(r.convs, id)
	kept := r.msgs[:0]
	for _, m := range r.msgs {
		if m.ConversationID != id {
			kept = append(kept, m)
		}
	}
	r.msgs = kept
	return nil
}

func (r *ahtRepo) DeleteStaleTemp(context.Context, time.Time, []uuid.UUID) ([]model.AssistantConversation, error) {
	return nil, nil
}

func (r *ahtRepo) ListOpenItemConversations(_ context.Context, user uuid.UUID) ([]model.AssistantItemConversation, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []model.AssistantItemConversation
	for _, id := range r.order {
		if c := r.convs[id]; c.UserID == user && c.ClosedAt == nil {
			out = append(out, model.AssistantItemConversation{Conversation: *c, Item: ahtRef(*c.WorkItemID)})
		}
	}
	return out, nil
}

func (r *ahtRepo) GetItemRef(_ context.Context, id uuid.UUID) (*model.AssistantItemRef, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	c, ok := r.convs[id]
	if !ok || c.WorkItemID == nil {
		return nil, model.ErrNotFound
	}
	ref := ahtRef(*c.WorkItemID)
	return &ref, nil
}

func (r *ahtRepo) ListUserConversationIDs(_ context.Context, u uuid.UUID) ([]uuid.UUID, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := []uuid.UUID{u}
	for _, id := range r.order {
		if r.convs[id].UserID == u {
			out = append(out, id)
		}
	}
	return out, nil
}

func (r *ahtRepo) SetClosed(_ context.Context, id uuid.UUID, closed bool) error {
	return r.set(id, func(c *model.AssistantConversation) {
		c.ClosedAt = nil
		if closed {
			now := time.Now()
			c.ClosedAt = &now
		}
	})
}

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
	kept := r.msgs[:0]
	for _, m := range r.msgs {
		if m.ConversationID != u {
			kept = append(kept, m)
		}
	}
	r.msgs = kept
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

func (r *ahtRepo) ClearAttention(_ context.Context, id uuid.UUID) (int64, error) {
	var turn int64
	err := r.set(id, func(c *model.AssistantConversation) {
		c.AttentionTurn++
		c.Attention, turn = nil, c.AttentionTurn
	})
	return turn, err
}

func (r *ahtRepo) SetAttention(_ context.Context, id uuid.UUID, turn int64, a model.AssistantAttention) (bool, error) {
	landed := false
	err := r.set(id, func(c *model.AssistantConversation) {
		if c.AttentionTurn == turn && c.ClosedAt == nil {
			c.Attention, landed = &a, true
		}
	})
	return landed, err
}

func (r *ahtRepo) ListMessages(_ context.Context, conv uuid.UUID, before *uuid.UUID, limit int) ([]model.AssistantMessage, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := []model.AssistantMessage{}
	for _, m := range r.msgs {
		if m.ConversationID != conv {
			continue
		}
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
	turns     []assistant.TurnRequest
	live      []assistant.LiveConversation
	answers   int // Answer calls
}

func (r *ahtRunner) Status(context.Context) (assistant.Status, error) {
	return assistant.Status{SignedIn: true, Version: "2.1.334"}, nil
}

func (r *ahtRunner) Live(context.Context) (assistant.LiveList, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return assistant.LiveList{Epoch: "e1", Conversations: r.live}, nil
}

func (r *ahtRunner) SendTurn(_ context.Context, _ uuid.UUID, req assistant.TurnRequest) (assistant.TurnAccepted, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.turns = append(r.turns, req)
	if r.sendErr != nil {
		return assistant.TurnAccepted{}, r.sendErr
	}
	return assistant.TurnAccepted{Epoch: "e1"}, nil
}

func (r *ahtRunner) Answer(context.Context, uuid.UUID, string, assistant.ApprovalAnswer) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.answers++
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

// ahtSettings answers assistant_enabled from on and
// feature_assistant_waiting from waiting.
type ahtSettings struct{ on, waiting bool }

func (s ahtSettings) Get(_ context.Context, key string) (*model.SystemSetting, error) {
	var v bool
	switch key {
	case model.SettingAssistantEnabled:
		v = s.on
	case model.SettingFeatureAssistantWaiting:
		v = s.waiting
	default:
		return nil, model.ErrNotFound
	}
	b, _ := json.Marshal(v)
	return &model.SystemSetting{Key: key, Value: b}, nil
}

type ahtNamespaces struct{}

func (ahtNamespaces) GetBySlug(_ context.Context, slug string) (*model.Namespace, error) {
	if slug != "default" {
		return nil, model.ErrNotFound
	}
	return &model.Namespace{ID: uuid.New(), Slug: slug}, nil
}

type ahtProjects struct{}

func (ahtProjects) GetByKey(_ context.Context, key string) (*model.Project, error) {
	if key != "ADEVT" {
		return nil, model.ErrNotFound
	}
	return &model.Project{ID: uuid.New(), Key: key}, nil
}

type ahtWorkItems struct{}

// GetByProjectAndNumber finds items 1 to 99; others do not exist.
func (ahtWorkItems) GetByProjectAndNumber(_ context.Context, _ uuid.UUID, n int) (*model.WorkItem, error) {
	if n < 1 || n > 99 {
		return nil, model.ErrNotFound
	}
	return &model.WorkItem{ID: ahtItemID(n), ItemNumber: n, Title: ahtItemTitle}, nil
}

// --- harness ---

type ahtEnv struct {
	h      *AssistantHandler
	runner *ahtRunner
	repo   *ahtRepo
	admin  *model.AuthInfo
}

func newAhtEnv(t *testing.T, enabled bool, heartbeat time.Duration) *ahtEnv {
	t.Helper()
	return newAhtEnvWithSkills(t, enabled, heartbeat, nil)
}

// newAhtEnvWithSkills is newAhtEnv with a skill lookup; nil leaves every slash
// command unknown.
func newAhtEnvWithSkills(t *testing.T, enabled bool, heartbeat time.Duration, skills service.AssistantSkills) *ahtEnv {
	t.Helper()
	return newAhtEnvFull(t, enabled, heartbeat, skills, nil)
}

// newAhtEnvWithTags is newAhtEnv with a tag search and renderer.
func newAhtEnvWithTags(t *testing.T, tags service.AssistantTags) *ahtEnv {
	t.Helper()
	return newAhtEnvFull(t, true, time.Second, nil, tags)
}

func newAhtEnvFull(t *testing.T, enabled bool, heartbeat time.Duration, skills service.AssistantSkills, tags service.AssistantTags) *ahtEnv {
	t.Helper()
	return newAhtEnvSettings(t, ahtSettings{on: enabled}, heartbeat, skills, tags)
}

func newAhtEnvSettings(t *testing.T, settings ahtSettings, heartbeat time.Duration, skills service.AssistantSkills, tags service.AssistantTags) *ahtEnv {
	t.Helper()
	runner := &ahtRunner{stream: make(chan assistant.Event, 16)}
	repo := &ahtRepo{convs: map[uuid.UUID]*model.AssistantConversation{}}
	svc := service.NewAssistantService(service.AssistantDeps{
		Repo: repo, Runner: runner,
		Settings: settings, Namespaces: ahtNamespaces{}, Projects: ahtProjects{}, WorkItems: ahtWorkItems{}, Skills: skills, Tags: tags, KeyMinter: ahtKeys{}, KeyRevoker: ahtKeys{}, BaseURL: "https://weaver.example",
	})
	t.Cleanup(svc.Close)
	return &ahtEnv{
		h: NewAssistantHandler(svc, heartbeat), runner: runner, repo: repo,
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
	// The Features card reads the limits' defaults by these names; an unset
	// setting is left out.
	var raw struct {
		Data map[string]json.RawMessage `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &raw)
	if string(raw.Data["max_chats_default"]) != "4" || string(raw.Data["run_concurrency_default"]) != "2" {
		t.Fatalf("limit defaults: %s", w.Body)
	}
	if _, ok := raw.Data["max_chats_setting"]; ok {
		t.Fatalf("unset max_chats_setting was sent: %s", w.Body)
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

// A run's approvals are answered by the unattended rule alone: a person's
// answer during a run's turn is gone, and never reaches the runner.
func TestAssistantAnswer_RefusedDuringARunTurn(t *testing.T) {
	e := newAhtEnv(t, true, time.Second)
	ctx := context.Background()
	conv, err := e.h.svc.EnsureRunChat(ctx, e.admin.UserID, ahtItemID(5))
	if err != nil {
		t.Fatal(err)
	}
	if err := e.h.svc.StartRun(ctx, conv, service.AssistantRunTurn{RunID: uuid.New(), User: e.admin, Text: "triage it"}); err != nil {
		t.Fatal(err)
	}
	w := e.serve("POST", ahtBase+"/conversations/"+conv.String()+"/approvals/a1", `{"allow":true,"for_chat":true}`, e.admin)
	if w.Code != http.StatusConflict || errorKeyOf(t, w) != "assistant_approval_gone" {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	e.runner.mu.Lock()
	defer e.runner.mu.Unlock()
	if e.runner.answers != 0 {
		t.Fatalf("the runner was answered %d times", e.runner.answers)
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

// --- conversation routes ---

type ahtTab struct {
	ID               uuid.UUID `json:"id"`
	Kind             string    `json:"kind"`
	TurnInFlight     bool      `json:"turn_in_flight"`
	AwaitingApproval bool      `json:"awaiting_approval"`
	Item             *struct {
		DisplayID string `json:"display_id"`
		Number    int    `json:"number"`
	} `json:"item"`
}

func itemBody(n int) string {
	return fmt.Sprintf(`{"namespace":"default","project_key":"ADEVT","item_number":%d}`, n)
}

// openItem creates (or reopens) the caller's conversation on item n.
func (e *ahtEnv) openItem(t *testing.T, info *model.AuthInfo, n int) ahtTab {
	t.Helper()
	w := e.serve("POST", ahtBase+"/conversations/items", itemBody(n), info)
	if w.Code != http.StatusOK {
		t.Fatalf("create item %d: %d %s", n, w.Code, w.Body)
	}
	var resp struct {
		Data ahtTab `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &resp)
	return resp.Data
}

func (e *ahtEnv) tabs(t *testing.T, info *model.AuthInfo) []ahtTab {
	t.Helper()
	w := e.serve("GET", ahtBase+"/conversations", "", info)
	if w.Code != http.StatusOK {
		t.Fatalf("list %d %s", w.Code, w.Body)
	}
	var resp struct {
		Data []ahtTab `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &resp)
	return resp.Data
}

func TestAssistantHandler_ListConversations(t *testing.T) {
	e := newAhtEnv(t, true, time.Second)
	tabs := e.tabs(t, e.admin)
	if len(tabs) != 1 || tabs[0].Kind != "general" || tabs[0].ID != e.admin.UserID {
		t.Fatalf("%+v", tabs)
	}
}

func TestAssistantHandler_ListConversations_Attention(t *testing.T) {
	e := newAhtEnvSettings(t, ahtSettings{on: true, waiting: true}, time.Second, nil, nil)
	item := e.openItem(t, e.admin, 3)
	at := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	_ = e.repo.set(item.ID, func(c *model.AssistantConversation) {
		c.Attention = &model.AssistantAttention{Verdict: "needs_you", Gist: "choose A or B", At: at}
	})

	w := e.serve("GET", ahtBase+"/conversations", "", e.admin)
	if w.Code != http.StatusOK {
		t.Fatalf("list %d %s", w.Code, w.Body)
	}
	var resp struct {
		Data []map[string]json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil || len(resp.Data) != 2 {
		t.Fatalf("list %s (%v)", w.Body, err)
	}
	if got := string(resp.Data[0]["attention"]); got != "null" {
		t.Errorf("general's attention %s", got)
	}
	var a map[string]string
	if err := json.Unmarshal(resp.Data[1]["attention"], &a); err != nil {
		t.Fatalf("item's attention %s: %v", resp.Data[1]["attention"], err)
	}
	want := map[string]string{"verdict": "needs_you", "gist": "choose A or B", "at": "2026-12-13T10:00:00Z"}
	if !reflect.DeepEqual(a, want) {
		t.Fatalf("item's attention %v, want %v", a, want)
	}
}

func TestAssistantHandler_ListConversations_AttentionNullWhileSwitchedOff(t *testing.T) {
	e := newAhtEnvSettings(t, ahtSettings{on: true, waiting: false}, time.Second, nil, nil)
	item := e.openItem(t, e.admin, 3)
	_ = e.repo.set(item.ID, func(c *model.AssistantConversation) {
		c.Attention = &model.AssistantAttention{Verdict: "needs_you", Gist: "choose A or B", At: time.Now().UTC()}
	})

	w := e.serve("GET", ahtBase+"/conversations", "", e.admin)
	if w.Code != http.StatusOK {
		t.Fatalf("list %d %s", w.Code, w.Body)
	}
	var resp struct {
		Data []map[string]json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil || len(resp.Data) != 2 {
		t.Fatalf("list %s (%v)", w.Body, err)
	}
	for i, tab := range resp.Data {
		if got := string(tab["attention"]); got != "null" {
			t.Errorf("tab %d's attention %s with the switch off", i, got)
		}
	}
}

func TestAssistantHandler_OpenItemNotFound(t *testing.T) {
	e := newAhtEnv(t, true, time.Second)
	w := e.serve("POST", ahtBase+"/conversations/items/open", itemBody(7), e.admin)
	if w.Code != http.StatusNotFound || errorKeyOf(t, w) != "assistant_conversation_not_found" {
		t.Fatalf("no conversation yet: %d %s", w.Code, w.Body)
	}
	tab := e.openItem(t, e.admin, 7)
	w = e.serve("POST", ahtBase+"/conversations/items/open", itemBody(7), e.admin)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), tab.ID.String()) {
		t.Fatalf("existing conversation: %d %s", w.Code, w.Body)
	}
	// An unknown item answers the same way, so it cannot be told apart.
	w = e.serve("POST", ahtBase+"/conversations/items", itemBody(500), e.admin)
	if w.Code != http.StatusNotFound || errorKeyOf(t, w) != "assistant_conversation_not_found" {
		t.Fatalf("unknown item: %d %s", w.Code, w.Body)
	}
}

func TestAssistantHandler_CreateItemIdempotent(t *testing.T) {
	e := newAhtEnv(t, true, time.Second)
	body := `{"namespace":"default","project_key":"ADEVT","item_number":92}`
	var ids [2]uuid.UUID
	for i := range ids {
		w := e.serve("POST", ahtBase+"/conversations/items", body, e.admin)
		if w.Code != http.StatusOK {
			t.Fatalf("create %d: %d %s", i, w.Code, w.Body)
		}
		var resp struct {
			Data ahtTab `json:"data"`
		}
		_ = json.Unmarshal(w.Body.Bytes(), &resp)
		if resp.Data.Kind != "item" || resp.Data.Item == nil || resp.Data.Item.DisplayID != "ADEVT-92" {
			t.Fatalf("create %d: %+v", i, resp.Data)
		}
		ids[i] = resp.Data.ID
	}
	if ids[0] != ids[1] || ids[0] == uuid.Nil {
		t.Fatalf("ids differ: %v", ids)
	}
	if tabs := e.tabs(t, e.admin); len(tabs) != 2 || tabs[1].ID != ids[0] {
		t.Fatalf("%+v", tabs)
	}
}

func TestAssistantHandler_ItemLookupValidation(t *testing.T) {
	e := newAhtEnv(t, true, time.Second)
	for name, body := range map[string]string{
		"zero number":   `{"namespace":"default","project_key":"ADEVT","item_number":0}`,
		"no namespace":  `{"project_key":"ADEVT","item_number":1}`,
		"no project":    `{"namespace":"default","item_number":1}`,
		"bad json":      `{`,
		"wrong type":    `{"namespace":"default","project_key":"ADEVT","item_number":"1"}`,
		"negative item": `{"namespace":"default","project_key":"ADEVT","item_number":-3}`,
	} {
		for _, path := range []string{"/conversations/items", "/conversations/items/open"} {
			if w := e.serve("POST", ahtBase+path, body, e.admin); w.Code != http.StatusBadRequest {
				t.Errorf("%s %s: %d %s", name, path, w.Code, w.Body)
			}
		}
	}
}

func TestAssistantHandler_OtherUsersConversation404(t *testing.T) {
	e := newAhtEnv(t, true, time.Second)
	tab := e.openItem(t, e.admin, 3)
	other := &model.AuthInfo{UserID: uuid.New(), Email: "bob@example.test", GlobalRole: model.RoleAdmin}
	base := ahtBase + "/conversations/" + tab.ID.String()
	for _, rt := range [][3]string{
		{"GET", base, ""},
		{"POST", base + "/messages", `{"text":"hi"}`},
		{"DELETE", base, ""},
		{"GET", base + "/stream", ""},
		{"POST", base + "/close", ""},
		{"POST", base + "/approvals/a1", `{"allow":true}`},
	} {
		w := e.serve(rt[0], rt[1], rt[2], other)
		if w.Code != http.StatusNotFound || errorKeyOf(t, w) != "assistant_conversation_not_found" {
			t.Errorf("%s %s: %d %s", rt[0], rt[1], w.Code, w.Body)
		}
	}
	// The owner is unaffected, and the conversation was not closed.
	if w := e.serve("GET", base, "", e.admin); w.Code != http.StatusOK {
		t.Fatalf("owner: %d %s", w.Code, w.Body)
	}
	if tabs := e.tabs(t, e.admin); len(tabs) != 2 {
		t.Fatalf("%+v", tabs)
	}
}

func TestAssistantHandler_BadConversationID(t *testing.T) {
	e := newAhtEnv(t, true, time.Second)
	base := ahtBase + "/conversations/not-a-uuid"
	for _, rt := range [][3]string{
		{"GET", base, ""},
		{"POST", base + "/messages", `{"text":"hi"}`},
		{"DELETE", base, ""},
		{"GET", base + "/stream", ""},
		{"POST", base + "/close", ""},
		{"POST", base + "/approvals/a1", `{"allow":true}`},
	} {
		w := e.serve(rt[0], rt[1], rt[2], e.admin)
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "conversationId must be a conversation id") {
			t.Errorf("%s %s: %d %s", rt[0], rt[1], w.Code, w.Body)
		}
	}
}

func TestAssistantHandler_SendToItem(t *testing.T) {
	e := newAhtEnv(t, true, time.Second)
	tab := e.openItem(t, e.admin, 92)
	body := `{"text":"summarise this","context":{"namespace":"default","project_key":"OTHER","page":"item","item_number":5}}`
	w := e.serve("POST", ahtBase+"/conversations/"+tab.ID.String()+"/messages", body, e.admin)
	if w.Code != http.StatusCreated {
		t.Fatalf("send %d %s", w.Code, w.Body)
	}
	e.runner.mu.Lock()
	turns := e.runner.turns
	e.runner.mu.Unlock()
	if len(turns) != 1 {
		t.Fatalf("turns %+v", turns)
	}
	if strings.Contains(turns[0].Text, "OTHER") || !strings.Contains(turns[0].Text, "ADEVT-92") {
		t.Fatalf("the item, not the client's context, scopes the turn: %q", turns[0].Text)
	}
	w = e.serve("GET", ahtBase+"/conversations/"+tab.ID.String(), "", e.admin)
	var conv struct {
		Data service.AssistantConversationView `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &conv)
	if w.Code != http.StatusOK || len(conv.Data.Messages) != 1 || !conv.Data.TurnInFlight {
		t.Fatalf("conversation %d %+v", w.Code, conv.Data)
	}
	// The General conversation did not get it.
	w = e.serve("GET", ahtBase+"/conversation", "", e.admin)
	_ = json.Unmarshal(w.Body.Bytes(), &conv)
	if len(conv.Data.Messages) != 0 || conv.Data.TurnInFlight {
		t.Fatalf("general %+v", conv.Data)
	}
}

func TestAssistantHandler_TooManyChats(t *testing.T) {
	e := newAhtEnv(t, true, time.Second)
	var live []assistant.LiveConversation
	for n := 1; n <= 4; n++ {
		live = append(live, assistant.LiveConversation{ConversationID: e.openItem(t, e.admin, n).ID, TurnInFlight: true})
	}
	e.runner.mu.Lock()
	e.runner.live = live
	e.runner.mu.Unlock()
	fifth := e.openItem(t, e.admin, 5)
	w := e.serve("POST", ahtBase+"/conversations/"+fifth.ID.String()+"/messages", `{"text":"hi"}`, e.admin)
	if w.Code != http.StatusConflict || errorKeyOf(t, w) != "assistant_too_many_chats" {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if !strings.Contains(w.Body.String(), `"max":"4"`) {
		t.Fatalf("no max param: %s", w.Body)
	}
}

func TestAssistantHandler_CloseGeneral(t *testing.T) {
	e := newAhtEnv(t, true, time.Second)
	w := e.serve("POST", ahtBase+"/conversations/"+e.admin.UserID.String()+"/close", "", e.admin)
	if w.Code != http.StatusBadRequest || errorKeyOf(t, w) != "assistant_general_not_closable" {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}

func TestAssistantHandler_CloseItem(t *testing.T) {
	e := newAhtEnv(t, true, time.Second)
	tab := e.openItem(t, e.admin, 8)
	if w := e.serve("POST", ahtBase+"/conversations/"+tab.ID.String()+"/close", "", e.admin); w.Code != http.StatusNoContent {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if tabs := e.tabs(t, e.admin); len(tabs) != 1 || tabs[0].Kind != "general" {
		t.Fatalf("closed tab still listed: %+v", tabs)
	}
	// Opening it again brings the tab back.
	if again := e.openItem(t, e.admin, 8); again.ID != tab.ID {
		t.Fatalf("reopened as %v, not %v", again.ID, tab.ID)
	}
	if tabs := e.tabs(t, e.admin); len(tabs) != 2 {
		t.Fatalf("%+v", tabs)
	}
}

func TestAssistantHandler_LegacyRoutesHitGeneral(t *testing.T) {
	e := newAhtEnv(t, true, time.Second)
	if w := e.serve("POST", ahtBase+"/conversation/messages", `{"text":"legacy hello"}`, e.admin); w.Code != http.StatusCreated {
		t.Fatalf("send %d %s", w.Code, w.Body)
	}
	w := e.serve("GET", ahtBase+"/conversations/"+e.admin.UserID.String(), "", e.admin)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "legacy hello") {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if w := e.serve("DELETE", ahtBase+"/conversations/"+e.admin.UserID.String(), "", e.admin); w.Code != http.StatusNoContent {
		t.Fatalf("new chat %d %s", w.Code, w.Body)
	}
	w = e.serve("GET", ahtBase+"/conversation", "", e.admin)
	if strings.Contains(w.Body.String(), "legacy hello") {
		t.Fatalf("new chat kept the message: %s", w.Body)
	}
}

func TestAssistantHandler_NonAdmin(t *testing.T) {
	e := newAhtEnv(t, true, time.Second)
	user := &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleUser}
	conv := uuid.New().String()
	for _, rt := range [][3]string{
		{"GET", ahtBase + "/conversations", ""},
		{"POST", ahtBase + "/conversations/items/open", itemBody(1)},
		{"POST", ahtBase + "/conversations/items", itemBody(1)},
		{"GET", ahtBase + "/conversations/" + conv, ""},
		{"DELETE", ahtBase + "/conversations/" + conv, ""},
		{"POST", ahtBase + "/conversations/" + conv + "/messages", `{"text":"hi"}`},
		{"GET", ahtBase + "/conversations/" + conv + "/stream", ""},
		{"POST", ahtBase + "/conversations/" + conv + "/approvals/a1", `{"allow":true}`},
		{"POST", ahtBase + "/conversations/" + conv + "/close", ""},
	} {
		if w := e.serve(rt[0], rt[1], rt[2], user); w.Code != http.StatusForbidden {
			t.Errorf("%s %s: %d", rt[0], rt[1], w.Code)
		}
	}
}

// ahtSkills is a fake service.AssistantSkills: InEffect records its context
// arguments and answers eff.
type ahtSkills struct {
	mu                    sync.Mutex
	namespace, projectKey string
	eff                   model.AssistantSkillsInEffect
}

func (f *ahtSkills) Find(context.Context, *model.AuthInfo, string, string, bool, string) (*model.AssistantSkill, error) {
	return nil, model.ErrNotFound
}

func (f *ahtSkills) InEffect(_ context.Context, _ *model.AuthInfo, namespace, projectKey string) (*model.AssistantSkillsInEffect, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.namespace, f.projectKey = namespace, projectKey
	return &f.eff, nil
}

func TestAssistantHandler_Skills_PassesContext(t *testing.T) {
	sk := &ahtSkills{}
	e := newAhtEnvWithSkills(t, true, time.Second, sk)
	w := e.serve("GET", ahtBase+"/skills?namespace=acme&project=ADEVT", "", e.admin)
	if w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if sk.namespace != "acme" || sk.projectKey != "ADEVT" {
		t.Errorf("service got namespace %q project %q", sk.namespace, sk.projectKey)
	}
	if got := strings.TrimSpace(w.Body.String()); got != `{"data":{"shared":[],"personal":[]}}` {
		t.Errorf("empty body = %s", got)
	}

	id := uuid.New()
	sk.eff = model.AssistantSkillsInEffect{
		Shared:   []model.AssistantSkill{{ID: id, Scope: "project", Name: "review", Description: "Review it", Body: "SECRET BODY", Version: 4}},
		Personal: []model.AssistantSkill{{ID: uuid.New(), Scope: "user", Name: "mine", Description: "Mine", Version: 1}},
	}
	w = e.serve("GET", ahtBase+"/skills", "", e.admin)
	if w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if sk.namespace != "" || sk.projectKey != "" {
		t.Errorf("no query: service got %q %q", sk.namespace, sk.projectKey)
	}
	if strings.Contains(w.Body.String(), "SECRET BODY") {
		t.Errorf("in-effect list leaks bodies: %s", w.Body)
	}
	var resp struct {
		Data struct {
			Shared   []map[string]any `json:"shared"`
			Personal []map[string]any `json:"personal"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if len(resp.Data.Shared) != 1 || len(resp.Data.Personal) != 1 {
		t.Fatalf("resp = %s", w.Body)
	}
	got := resp.Data.Shared[0]
	if got["id"] != id.String() || got["scope"] != "project" || got["name"] != "review" || got["description"] != "Review it" || got["version"] != float64(4) || len(got) != 5 {
		t.Errorf("shared[0] = %v", got)
	}
}

func TestAssistantHandler_Skills_AdminOnly(t *testing.T) {
	e := newAhtEnvWithSkills(t, true, time.Second, &ahtSkills{})
	user := &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleUser}
	if w := e.serve("GET", ahtBase+"/skills", "", user); w.Code != http.StatusForbidden {
		t.Fatalf("%d", w.Code)
	}
}

func TestAssistantHandler_Send_UnknownSkill_400Keyed(t *testing.T) {
	e := newAhtEnvWithSkills(t, true, time.Second, &ahtSkills{})
	w := e.serve("POST", ahtBase+"/conversation/messages", `{"text":"/nope do it"}`, e.admin)
	if w.Code != http.StatusBadRequest || errorKeyOf(t, w) != "assistant_skill_unknown" {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	var resp struct {
		Error struct {
			Params map[string]string `json:"params"`
		} `json:"error"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &resp)
	if resp.Error.Params["name"] != "/nope" {
		t.Errorf("params = %v", resp.Error.Params)
	}
}

// ahtTags is a fake AssistantTags that records what it was asked.
type ahtTags struct {
	mu      sync.Mutex
	results []model.AssistantTagResult
	block   string
	stored  []model.AssistantStoredTag
	err     error

	query string
	ctx   model.AssistantTagContext
	refs  []model.AssistantTagRef
}

func (f *ahtTags) Search(_ context.Context, _ *model.AuthInfo, q string, c model.AssistantTagContext) ([]model.AssistantTagResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.query, f.ctx = q, c
	return f.results, f.err
}

func (f *ahtTags) Render(_ context.Context, _ *model.AuthInfo, refs []model.AssistantTagRef, c model.AssistantTagContext) (string, []model.AssistantStoredTag, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.refs, f.ctx = refs, c
	return f.block, f.stored, f.err
}

func TestAssistantHandler_Tags(t *testing.T) {
	fake := &ahtTags{results: []model.AssistantTagResult{{Kind: model.AssistantTagWorkItem, Label: "@ADEVT-22", Title: "Tags",
		Ref: model.AssistantTagRef{Kind: model.AssistantTagWorkItem, Namespace: "personal", ProjectKey: "ADEVT", Number: 22}}}}
	e := newAhtEnvWithTags(t, fake)
	w := e.serve("GET", ahtBase+"/tags?q=AD&namespace=personal&project=ADEVT", "", e.admin)
	if w.Code != http.StatusOK {
		t.Fatalf("tags %d %s", w.Code, w.Body)
	}
	var got struct {
		Data []model.AssistantTagResult `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &got)
	if len(got.Data) != 1 || got.Data[0].Label != "@ADEVT-22" {
		t.Fatalf("data %+v", got.Data)
	}
	if fake.query != "AD" || fake.ctx != (model.AssistantTagContext{Namespace: "personal", ProjectKey: "ADEVT"}) {
		t.Fatalf("fake got %q %+v", fake.query, fake.ctx)
	}

	user := &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleUser}
	if w := e.serve("GET", ahtBase+"/tags?q=AD", "", user); w.Code != http.StatusForbidden {
		t.Fatalf("non-admin %d", w.Code)
	}

	fake.results = nil
	w = e.serve("GET", ahtBase+"/tags", "", e.admin)
	if w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != `{"data":[]}` {
		t.Fatalf("empty %d %s", w.Code, w.Body)
	}
}

func TestAssistantHandler_SendWithTags(t *testing.T) {
	ref := model.AssistantTagRef{Kind: model.AssistantTagWorkItem, Namespace: "personal", ProjectKey: "ADEVT", Number: 22}
	fake := &ahtTags{block: "[tag block for ADEVT-22]",
		stored: []model.AssistantStoredTag{{Kind: model.AssistantTagWorkItem, Label: "@ADEVT-22", Ref: ref}}}
	e := newAhtEnvWithTags(t, fake)
	body := `{"text":"look at this","tags":[{"kind":"work_item","namespace":"personal","project_key":"ADEVT","number":22}]}`
	w := e.serve("POST", ahtBase+"/conversation/messages", body, e.admin)
	if w.Code != http.StatusCreated {
		t.Fatalf("send %d %s", w.Code, w.Body)
	}
	if len(fake.refs) != 1 || fake.refs[0] != ref {
		t.Fatalf("render got %+v", fake.refs)
	}
	e.runner.mu.Lock()
	turns := e.runner.turns
	e.runner.mu.Unlock()
	if len(turns) != 1 || !strings.Contains(turns[0].Text, fake.block) || !strings.HasSuffix(turns[0].Text, "look at this") {
		t.Fatalf("turns %+v", turns)
	}
	if !strings.Contains(w.Body.String(), `"@ADEVT-22"`) {
		t.Fatalf("stored tags missing from %s", w.Body)
	}
}

func TestAssistantHandler_SendTagErrors(t *testing.T) {
	fake := &ahtTags{}
	e := newAhtEnvWithTags(t, fake)
	body := `{"text":"hi","tags":[{"kind":"project","namespace":"personal","project_key":"ADEVT"}]}`
	for _, key := range []string{"assistant_tags_too_many", "assistant_tag_invalid", "assistant_tag_unavailable"} {
		fake.err = model.NewKeyedError(model.ErrValidation, key, "refused", map[string]string{"tag": "@ADEVT"})
		w := e.serve("POST", ahtBase+"/conversation/messages", body, e.admin)
		if w.Code != http.StatusBadRequest || errorKeyOf(t, w) != key {
			t.Errorf("%s: %d %s", key, w.Code, w.Body)
		}
	}
	e.runner.mu.Lock()
	n := len(e.runner.turns)
	e.runner.mu.Unlock()
	if n != 0 {
		t.Fatalf("a refused tag reached the runner: %d turns", n)
	}
}

// The send endpoint's tag validation runs in the real AssistantTagService; it
// refuses a bad list before the service reads anything, so none of its
// dependencies are needed.
func TestAssistantHandler_SendTagValidation(t *testing.T) {
	e := newAhtEnvWithTags(t, service.NewAssistantTagService(service.AssistantTagDeps{}))
	elevenRefs := make([]string, 11)
	for i := range elevenRefs {
		elevenRefs[i] = fmt.Sprintf(`{"kind":"work_item","namespace":"personal","project_key":"ADEVT","number":%d}`, i+1)
	}
	for name, c := range map[string]struct{ tags, key string }{
		"eleven distinct tags":    {"[" + strings.Join(elevenRefs, ",") + "]", "assistant_tags_too_many"},
		"a repository id no UUID": {`[{"kind":"repository","repository_id":"not-a-uuid"}]`, "assistant_tag_invalid"},
	} {
		t.Run(name, func(t *testing.T) {
			w := e.serve("POST", ahtBase+"/conversation/messages", `{"text":"hi","tags":`+c.tags+`}`, e.admin)
			if w.Code != http.StatusBadRequest || errorKeyOf(t, w) != c.key {
				t.Fatalf("%d %s", w.Code, w.Body)
			}
			if c.key == "assistant_tags_too_many" && !strings.Contains(w.Body.String(), `"max":"10"`) {
				t.Errorf("max param missing from %s", w.Body)
			}
		})
	}
	e.runner.mu.Lock()
	n := len(e.runner.turns)
	e.runner.mu.Unlock()
	if n != 0 {
		t.Fatalf("a refused tag list reached the runner: %d turns", n)
	}
}

// createTemp creates a temp chat for info and returns its tab.
func (e *ahtEnv) createTemp(t *testing.T, info *model.AuthInfo) ahtTab {
	t.Helper()
	w := e.serve("POST", ahtBase+"/conversations/temp", "", info)
	if w.Code != http.StatusCreated {
		t.Fatalf("create temp: %d %s", w.Code, w.Body)
	}
	var resp struct {
		Data ahtTab `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &resp)
	return resp.Data
}

func TestAssistantHandler_CreateTemp(t *testing.T) {
	e := newAhtEnv(t, true, time.Second)
	tab := e.createTemp(t, e.admin)
	if tab.Kind != "temp" || tab.ID == uuid.Nil || tab.Item != nil {
		t.Fatalf("%+v", tab)
	}
	if tabs := e.tabs(t, e.admin); len(tabs) != 1 || tabs[0].Kind != "general" {
		t.Fatalf("temp chat listed as a tab: %+v", tabs)
	}
}

func TestAssistantHandler_CloseTempDeletes(t *testing.T) {
	e := newAhtEnv(t, true, time.Second)
	base := ahtBase + "/conversations/" + e.createTemp(t, e.admin).ID.String()
	if w := e.serve("POST", base+"/messages", `{"text":"hi"}`, e.admin); w.Code != http.StatusCreated {
		t.Fatalf("send: %d %s", w.Code, w.Body)
	}
	if w := e.serve("POST", base+"/close", "", e.admin); w.Code != http.StatusNoContent {
		t.Fatalf("close: %d %s", w.Code, w.Body)
	}
	for _, rt := range [][3]string{{"GET", base, ""}, {"POST", base + "/messages", `{"text":"again"}`}} {
		w := e.serve(rt[0], rt[1], rt[2], e.admin)
		if w.Code != http.StatusNotFound || errorKeyOf(t, w) != "assistant_conversation_not_found" {
			t.Errorf("%s %s after close: %d %s", rt[0], rt[1], w.Code, w.Body)
		}
	}
}

func TestAssistantHandler_TempOtherUser404(t *testing.T) {
	e := newAhtEnv(t, true, time.Second)
	base := ahtBase + "/conversations/" + e.createTemp(t, e.admin).ID.String()
	other := &model.AuthInfo{UserID: uuid.New(), Email: "bob@example.test", GlobalRole: model.RoleAdmin}
	for _, rt := range [][3]string{{"GET", base, ""}, {"POST", base + "/messages", `{"text":"hi"}`}, {"POST", base + "/close", ""}} {
		w := e.serve(rt[0], rt[1], rt[2], other)
		if w.Code != http.StatusNotFound || errorKeyOf(t, w) != "assistant_conversation_not_found" {
			t.Errorf("%s %s: %d %s", rt[0], rt[1], w.Code, w.Body)
		}
	}
	if w := e.serve("GET", base, "", e.admin); w.Code != http.StatusOK {
		t.Fatalf("owner after the other user's calls: %d %s", w.Code, w.Body)
	}
}

func TestAssistantHandler_CreateTempAdminOnly(t *testing.T) {
	e := newAhtEnv(t, true, time.Second)
	user := &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleUser}
	if w := e.serve("POST", ahtBase+"/conversations/temp", "", user); w.Code != http.StatusForbidden {
		t.Fatalf("non-admin: %d %s", w.Code, w.Body)
	}
	off := newAhtEnv(t, false, time.Second)
	if w := off.serve("POST", ahtBase+"/conversations/temp", "", off.admin); w.Code != http.StatusConflict || errorKeyOf(t, w) != "assistant_unavailable" {
		t.Fatalf("assistant off: %d %s", w.Code, w.Body)
	}
}
