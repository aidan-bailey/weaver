package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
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

// hscScreenAgents wraps the real agent resolver and gives the agent with key
// "designer" a tool set that holds show_screen. No real set has it yet.
type hscScreenAgents struct{ service.AssistantAgentResolver }

var hscScreenSet = assistant.ToolSet{Name: "screens", Tools: []assistant.Tool{{Name: assistant.ToolShowScreen, Kind: assistant.ToolWrite}}}

// hscPatch answers a, or for the Designer a copy with the screen tool set: the
// agent the real resolver returned is never changed in place.
func hscPatch(a *service.ResolvedAgent) *service.ResolvedAgent {
	if a == nil || a.Key != "designer" {
		return a
	}
	cp := *a
	cp.Set = hscScreenSet
	return &cp
}

func (r hscScreenAgents) ResolveByKey(ctx context.Context, key string) (*service.ResolvedAgent, error) {
	a, err := r.AssistantAgentResolver.ResolveByKey(ctx, key)
	return hscPatch(a), err
}

func (r hscScreenAgents) ResolveByID(ctx context.Context, id uuid.UUID) (*service.ResolvedAgent, error) {
	a, err := r.AssistantAgentResolver.ResolveByID(ctx, id)
	return hscPatch(a), err
}

func (r hscScreenAgents) ListResolved(ctx context.Context) ([]service.ResolvedAgent, error) {
	list, err := r.AssistantAgentResolver.ListResolved(ctx)
	out := make([]service.ResolvedAgent, len(list))
	for i := range list {
		out[i] = *hscPatch(&list[i])
	}
	return out, err
}

// hscStore is an in-memory service.AssistantScreenStore over ahtRepo's chats.
type hscStore struct {
	repo *ahtRepo

	mu      sync.Mutex
	screens map[uuid.UUID][]model.AssistantScreen
}

func (s *hscStore) ConversationByAPIKey(_ context.Context, keyID uuid.UUID) (*model.AssistantConversation, error) {
	s.repo.mu.Lock()
	defer s.repo.mu.Unlock()
	for _, c := range s.repo.convs {
		if c.APIKeyID != nil && *c.APIKeyID == keyID {
			cp := *c
			return &cp, nil
		}
	}
	return nil, model.ErrNotFound
}

func (s *hscStore) CreateScreen(_ context.Context, conv uuid.UUID, title, html string, limit int) (*model.AssistantScreen, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.screens[conv]) >= limit {
		return nil, model.ErrConflict
	}
	sc := model.AssistantScreen{ID: uuid.New(), ConversationID: conv, Number: len(s.screens[conv]) + 1, Title: title, HTML: html,
		Bytes: len(html), CreatedAt: time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)}
	s.screens[conv] = append(s.screens[conv], sc)
	sc.HTML = ""
	return &sc, nil
}

func (s *hscStore) ListScreens(_ context.Context, conv uuid.UUID) ([]model.AssistantScreen, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []model.AssistantScreen{}
	for _, sc := range s.screens[conv] {
		sc.HTML = ""
		out = append(out, sc)
	}
	return out, nil
}

func (s *hscStore) GetScreen(_ context.Context, conv, id uuid.UUID) (*model.AssistantScreen, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, sc := range s.screens[conv] {
		if sc.ID == id {
			return &sc, nil
		}
	}
	return nil, model.ErrNotFound
}

func (s *hscStore) ScreensByID(_ context.Context, conv uuid.UUID, ids []uuid.UUID) (map[uuid.UUID]model.AssistantScreen, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[uuid.UUID]model.AssistantScreen{}
	for _, sc := range s.screens[conv] {
		if slices.Contains(ids, sc.ID) {
			sc.HTML = ""
			out[sc.ID] = sc
		}
	}
	return out, nil
}

func (s *hscStore) count(conv uuid.UUID) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.screens[conv])
}

type hscEnv struct {
	*ahtEnv
	store    *hscStore
	designer uuid.UUID // the agent whose set has show_screen
}

func newHscEnv(t *testing.T) *hscEnv { return newHscEnvTags(t, nil) }

// newHscEnvTags is newHscEnv with a tag service, for sends that carry tags.
func newHscEnvTags(t *testing.T, tags service.AssistantTags) *hscEnv {
	t.Helper()
	runner := &ahtRunner{stream: make(chan assistant.Event, 16), streams: map[uuid.UUID]chan assistant.Event{},
		status: assistant.Status{SignedIn: true, Version: "2.1.334", ToolSets: []string{"assistant", "reader", "screens"}}}
	agents := newAhtAgentRepo()
	repo := &ahtRepo{convs: map[uuid.UUID]*model.AssistantConversation{}, agents: agents}
	keys := &ahtKeys{}
	store := &hscStore{repo: repo, screens: map[uuid.UUID][]model.AssistantScreen{}}
	svc := service.NewAssistantService(service.AssistantDeps{
		Repo: repo, Runner: runner, Settings: ahtSettings{on: true},
		Namespaces: ahtNamespaces{}, Projects: ahtProjects{}, WorkItems: ahtWorkItems{}, KeyMinter: keys, KeyRevoker: keys,
		BaseURL: "https://weaver.example",
		Agents:  hscScreenAgents{service.NewAssistantAgentService(service.AssistantAgentDeps{Repo: agents}).In(assistant.PlaceChat)},
		Screens: store, Tags: tags,
	})
	t.Cleanup(svc.Close)
	e := &hscEnv{
		ahtEnv: &ahtEnv{h: NewAssistantHandler(svc, time.Second), runner: runner, repo: repo, agents: agents, keys: keys,
			admin: &model.AuthInfo{UserID: uuid.New(), Email: "ada@example.test", GlobalRole: model.RoleAdmin}},
		store: store,
	}
	e.designer = e.addAgent(t, "designer", "Designer", "Shows screens.")
	return e
}

// router mounts the handler as main.go does: the assistant's admin gate, the
// screen route with its own body cap under the app-wide cap, then Routes.
func (e *hscEnv) router(info *model.AuthInfo) http.Handler {
	r := chi.NewRouter()
	r.Use(middleware.Logging(zerolog.Nop(), nil, nil), middleware.Metrics)
	r.Use(middleware.BodyLimit(DefaultMaxBodySize))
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
		r.With(middleware.MaxBodySize(AssistantScreenMaxBody)).Post("/screens", e.h.ShowScreen)
		e.h.Routes(r)
	})
	return r
}

func (e *hscEnv) serve(method, target, body string, info *model.AuthInfo) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	e.router(info).ServeHTTP(w, httptest.NewRequest(method, target, bytes.NewBufferString(body)))
	return w
}

// chat stores an item chat of the agent for the admin, holding a new key, and
// returns the chat and an auth info carrying that key.
func (e *hscEnv) chat(t *testing.T, agent uuid.UUID) (uuid.UUID, *model.AuthInfo) {
	t.Helper()
	c, err := e.repo.EnsureItemConversation(context.Background(), e.admin.UserID, ahtItemID(len(e.repo.order)+1), agent)
	if err != nil {
		t.Fatal(err)
	}
	key := uuid.New()
	if err := e.repo.SetAPIKey(context.Background(), c.ID, &key); err != nil {
		t.Fatal(err)
	}
	info := *e.admin
	info.KeyID, info.KeyType = key, model.KeyTypeUser
	return c.ID, &info
}

func hscBody(title, html string) string {
	b, _ := json.Marshal(map[string]string{"title": title, "html": html})
	return string(b)
}

type hscShown struct {
	Data map[string]any `json:"data"`
}

func hscDecode(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var resp hscShown
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("%v: %s", err, w.Body)
	}
	return resp.Data
}

// hscParams reads the error's params from a refused request's body.
func hscParams(t *testing.T, w *httptest.ResponseRecorder) map[string]string {
	t.Helper()
	var resp struct {
		Error struct {
			Params map[string]string `json:"params"`
		} `json:"error"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("%v: %s", err, w.Body)
	}
	return resp.Error.Params
}

const hscShow = ahtBase + "/screens"

// --- POST /screens ---

func TestShowScreen_ChatKeyStoresTheNextNumber(t *testing.T) {
	e := newHscEnv(t)
	chat, info := e.chat(t, e.designer)
	for n := 1; n <= 2; n++ {
		w := e.serve("POST", hscShow, hscBody(fmt.Sprintf("Layout %d", n), "<p>hi</p>"), info)
		if w.Code != http.StatusCreated {
			t.Fatalf("screen %d: %d %s", n, w.Code, w.Body)
		}
		d := hscDecode(t, w)
		if d["number"] != float64(n) || d["title"] != fmt.Sprintf("Layout %d", n) || d["id"] == "" || d["created_at"] == nil {
			t.Errorf("screen %d: %v", n, d)
		}
		if _, has := d["html"]; has {
			t.Errorf("screen %d carries its html: %v", n, d)
		}
	}
	if n := e.store.count(chat); n != 2 {
		t.Errorf("the chat holds %d screens, want 2", n)
	}
}

func TestShowScreen_KeyNoChatHolds(t *testing.T) {
	e := newHscEnv(t)
	_, chatKey := e.chat(t, e.designer)
	cases := map[string]*model.AuthInfo{
		"a JWT": e.admin,
		"a personal user key no chat holds": func() *model.AuthInfo {
			i := *e.admin
			i.KeyID, i.KeyType = uuid.New(), model.KeyTypeUser
			return &i
		}(),
		"a system key": func() *model.AuthInfo {
			i := *chatKey
			i.KeyType = model.KeyTypeSystem
			return &i
		}(),
	}
	for name, info := range cases {
		w := e.serve("POST", hscShow, hscBody("T", "<p>"), info)
		if w.Code != http.StatusForbidden || errorKeyOf(t, w) != "assistant_screens_no_chat" {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
		}
	}
}

func TestShowScreen_AgentWithoutTheTool(t *testing.T) {
	e := newHscEnv(t)
	chat, info := e.chat(t, ahtAssistantAgentID)
	w := e.serve("POST", hscShow, hscBody("T", "<p>"), info)
	if w.Code != http.StatusForbidden || errorKeyOf(t, w) != "assistant_screens_not_allowed" {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if n := e.store.count(chat); n != 0 {
		t.Errorf("%d screens stored", n)
	}
}

func TestShowScreen_NonAdminKeyIsRefusedByTheAssistantGate(t *testing.T) {
	e := newHscEnv(t)
	_, info := e.chat(t, e.designer)
	info.GlobalRole = model.RoleUser
	if w := e.serve("POST", hscShow, hscBody("T", "<p>"), info); w.Code != http.StatusForbidden {
		t.Errorf("%d %s", w.Code, w.Body)
	}
}

func TestShowScreen_TitleChecks(t *testing.T) {
	e := newHscEnv(t)
	chat, info := e.chat(t, e.designer)
	for name, title := range map[string]string{
		"spaces only":             "     ",
		"control characters only": "\u0001\u0002\n\t",
		"81 runes":                strings.Repeat("é", 81),
	} {
		w := e.serve("POST", hscShow, hscBody(title, "<p>"), info)
		if w.Code != http.StatusBadRequest || errorKeyOf(t, w) != "assistant_screen_title_invalid" {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
		}
		if params := hscParams(t, w); params["max"] != "80" {
			t.Errorf("%s: params %v, want max 80: %s", name, params, w.Body)
		}
	}
	if n := e.store.count(chat); n != 0 {
		t.Fatalf("%d screens stored by refused requests", n)
	}

	multibyte := strings.Repeat("é", 80)
	if w := e.serve("POST", hscShow, hscBody(multibyte, "<p>"), info); w.Code != http.StatusCreated || hscDecode(t, w)["title"] != multibyte {
		t.Errorf("80 multibyte runes: %d %s", w.Code, w.Body)
	}
	if w := e.serve("POST", hscShow, hscBody("Two\nlines", "<p>"), info); w.Code != http.StatusCreated || hscDecode(t, w)["title"] != "Twolines" {
		t.Errorf("a newline inside: %d %s", w.Code, w.Body)
	}
}

func TestShowScreen_SizeChecks(t *testing.T) {
	e := newHscEnv(t)
	chat, info := e.chat(t, e.designer)
	for name, html := range map[string]string{
		"empty":    "",
		"one over": strings.Repeat("<", model.AssistantScreenMaxBytes+1),
	} {
		w := e.serve("POST", hscShow, hscBody("T", html), info)
		if w.Code != http.StatusBadRequest || errorKeyOf(t, w) != "assistant_screen_too_large" {
			t.Errorf("%s: %d %.200s", name, w.Code, w.Body)
		}
	}
	if n := e.store.count(chat); n != 0 {
		t.Fatalf("%d screens stored by refused requests", n)
	}
	// Review Focus 5: a screen at the cap, all of it markup characters Go's
	// encoder escapes to six bytes each, still fits the route's own cap.
	body := hscBody("T", strings.Repeat("<", model.AssistantScreenMaxBytes))
	if len(body) <= DefaultMaxBodySize {
		t.Fatalf("the body (%d bytes) does not exceed the app-wide cap, so this proves nothing", len(body))
	}
	w := e.serve("POST", hscShow, body, info)
	if w.Code != http.StatusCreated {
		t.Fatalf("a screen at the cap: %d %.200s", w.Code, w.Body)
	}
	if d := hscDecode(t, w); d["bytes"] != float64(model.AssistantScreenMaxBytes) {
		t.Errorf("stored %v bytes, want %d", d["bytes"], model.AssistantScreenMaxBytes)
	}
}

func TestShowScreen_BodyOverTheRouteCap(t *testing.T) {
	e := newHscEnv(t)
	chat, info := e.chat(t, e.designer)
	// Just over the route's cap, whole of it one string the decoder reads to the end.
	body := hscBody("T", strings.Repeat("x", AssistantScreenMaxBody))
	if len(body) <= AssistantScreenMaxBody {
		t.Fatalf("the body (%d bytes) is not over the route's cap", len(body))
	}
	w := e.serve("POST", hscShow, body, info)
	if w.Code != http.StatusBadRequest || errorKeyOf(t, w) != "assistant_screen_too_large" {
		t.Fatalf("%d %.200s", w.Code, w.Body)
	}
	if params := hscParams(t, w); params["max"] != "256 KiB" {
		t.Errorf("params %v, want max 256 KiB", params)
	}
	if n := e.store.count(chat); n != 0 {
		t.Errorf("%d screens stored", n)
	}
}

func TestShowScreen_NULsAreRemovedFromTheHTML(t *testing.T) {
	e := newHscEnv(t)
	chat, info := e.chat(t, e.designer)
	w := e.serve("POST", hscShow, `{"title":"T","html":"<p>a\u0000b</p>"}`, info)
	if w.Code != http.StatusCreated {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	shown := hscDecode(t, w)
	got := hscDecode(t, e.serve("GET", ahtBase+"/conversations/"+chat.String()+"/screens/"+shown["id"].(string), "", e.admin))
	if got["html"] != "<p>ab</p>" || got["bytes"] != float64(len("<p>ab</p>")) {
		t.Errorf("stored %v, want <p>ab</p>", got)
	}
	w = e.serve("POST", hscShow, `{"title":"T","html":"\u0000\u0000"}`, info)
	if w.Code != http.StatusBadRequest || errorKeyOf(t, w) != "assistant_screen_too_large" {
		t.Errorf("html of NULs alone: %d %s", w.Code, w.Body)
	}
}

func TestShowScreen_UnknownBodyKey(t *testing.T) {
	e := newHscEnv(t)
	chat, info := e.chat(t, e.designer)
	other, _ := e.chat(t, e.designer)
	for name, body := range map[string]string{
		"a chat in the body": fmt.Sprintf(`{"title":"x","html":"y","chat":%q}`, other),
		"not json":           `nope`,
		"two documents":      `{"title":"x","html":"y"}{"title":"x","html":"y"}`,
		"a wrong type":       `{"title":5,"html":"y"}`,
		"empty body":         ``,
	} {
		w := e.serve("POST", hscShow, body, info)
		if w.Code != http.StatusBadRequest || errorKeyOf(t, w) != "assistant_screen_body_invalid" {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
		}
		if msg := decodeMap(t, w)["error"].(map[string]any)["message"]; msg != "invalid request body" {
			t.Errorf("%s: message %q, want the unchanged \"invalid request body\"", name, msg)
		}
	}
	if e.store.count(chat)+e.store.count(other) != 0 {
		t.Errorf("a refused body stored a screen")
	}
}

func TestShowScreen_101stScreen(t *testing.T) {
	e := newHscEnv(t)
	chat, info := e.chat(t, e.designer)
	for i := 0; i < model.AssistantScreensPerChat; i++ {
		if w := e.serve("POST", hscShow, hscBody("T", "<p>"), info); w.Code != http.StatusCreated {
			t.Fatalf("screen %d: %d %s", i+1, w.Code, w.Body)
		}
	}
	w := e.serve("POST", hscShow, hscBody("T", "<p>"), info)
	if w.Code != http.StatusConflict || errorKeyOf(t, w) != "assistant_screen_limit" {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if n := e.store.count(chat); n != 100 {
		t.Errorf("the chat holds %d screens, want 100", n)
	}
}

// --- the reads ---

func TestListScreens_NoHTML(t *testing.T) {
	e := newHscEnv(t)
	chat, info := e.chat(t, e.designer)
	for _, title := range []string{"One", "Two"} {
		if w := e.serve("POST", hscShow, hscBody(title, "<h1>"+title+"</h1>"), info); w.Code != http.StatusCreated {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
	}
	w := e.serve("GET", ahtBase+"/conversations/"+chat.String()+"/screens", "", e.admin)
	if w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	var resp struct {
		Data []map[string]any `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if len(resp.Data) != 2 || resp.Data[0]["title"] != "One" || resp.Data[1]["number"] != float64(2) {
		t.Fatalf("list = %s", w.Body)
	}
	for _, row := range resp.Data {
		if _, has := row["html"]; has {
			t.Errorf("a list row carries html: %v", row)
		}
		if row["bytes"] == nil || row["id"] == nil || row["created_at"] == nil {
			t.Errorf("a list row lacks a field: %v", row)
		}
	}
}

func TestScreen_ReturnsTheHTML(t *testing.T) {
	e := newHscEnv(t)
	chat, info := e.chat(t, e.designer)
	shown := hscDecode(t, e.serve("POST", hscShow, hscBody("One", "<h1>one</h1>"), info))
	w := e.serve("GET", ahtBase+"/conversations/"+chat.String()+"/screens/"+shown["id"].(string), "", e.admin)
	if w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if d := hscDecode(t, w); d["html"] != "<h1>one</h1>" || d["title"] != "One" {
		t.Errorf("screen = %v", d)
	}
	for name, id := range map[string]string{"an unknown id": uuid.NewString(), "a malformed id": "nope"} {
		w := e.serve("GET", ahtBase+"/conversations/"+chat.String()+"/screens/"+id, "", e.admin)
		want := http.StatusNotFound
		if name == "a malformed id" {
			want = http.StatusBadRequest
		}
		if w.Code != want {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
		}
	}
	if w := e.serve("GET", ahtBase+"/conversations/nope/screens", "", e.admin); w.Code != http.StatusBadRequest {
		t.Errorf("a malformed chat id: %d %s", w.Code, w.Body)
	}
}

// otherUsersChat stores a screen on a chat of another user and returns the
// chat and the screen.
func (e *hscEnv) otherUsersChat(t *testing.T) (uuid.UUID, string) {
	t.Helper()
	c, err := e.repo.EnsureItemConversation(context.Background(), uuid.New(), ahtItemID(200), e.designer)
	if err != nil {
		t.Fatal(err)
	}
	key := uuid.New()
	_ = e.repo.SetAPIKey(context.Background(), c.ID, &key)
	theirs := *e.admin
	theirs.KeyID, theirs.KeyType = key, model.KeyTypeUser
	shown := hscDecode(t, e.serve("POST", hscShow, hscBody("Secret", "<p>secret</p>"), &theirs))
	return c.ID, shown["id"].(string)
}

func TestListScreens_OtherUsersChat(t *testing.T) {
	e := newHscEnv(t)
	other, _ := e.otherUsersChat(t)
	w := e.serve("GET", ahtBase+"/conversations/"+other.String()+"/screens", "", e.admin)
	if w.Code != http.StatusNotFound || strings.Contains(w.Body.String(), "Secret") {
		t.Errorf("%d %s", w.Code, w.Body)
	}
}

func TestScreen_OtherUsersChat(t *testing.T) {
	e := newHscEnv(t)
	other, screen := e.otherUsersChat(t)
	w := e.serve("GET", ahtBase+"/conversations/"+other.String()+"/screens/"+screen, "", e.admin)
	if w.Code != http.StatusNotFound || strings.Contains(w.Body.String(), "secret") {
		t.Errorf("%d %s", w.Code, w.Body)
	}
}

func TestScreenRoutes_AdminOnly(t *testing.T) {
	e := newHscEnv(t)
	chat, _ := e.chat(t, e.designer)
	user := &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleUser}
	for _, target := range []string{
		ahtBase + "/conversations/" + chat.String() + "/screens",
		ahtBase + "/conversations/" + chat.String() + "/screens/" + uuid.NewString(),
	} {
		if w := e.serve("GET", target, "", user); w.Code != http.StatusForbidden {
			t.Errorf("GET %s: %d", target, w.Code)
		}
	}
}

// The service's own gate refuses a non-admin with an error that has no key.
// The routes reach it only if they are ever mounted without RequireAdmin, as
// here; its 403 then reads as on the other assistant routes, not with the
// gate's own words.
func TestScreenRoutes_UnkeyedForbiddenSaysInsufficientPermissions(t *testing.T) {
	e := newHscEnv(t)
	chat, _ := e.chat(t, e.designer)
	user := &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleUser}
	r := chi.NewRouter()
	r.Route("/api/v1/"+PathAssistant, e.h.Routes)
	for _, target := range []string{
		ahtBase + "/conversations/" + chat.String() + "/screens",
		ahtBase + "/conversations/" + chat.String() + "/screens/" + uuid.NewString(),
	} {
		req := httptest.NewRequest("GET", target, nil)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req.WithContext(model.ContextWithAuthInfo(req.Context(), user)))
		if w.Code != http.StatusForbidden {
			t.Errorf("GET %s: %d %s", target, w.Code, w.Body)
		}
		if key := errorKeyOf(t, w); key != "" || !strings.Contains(w.Body.String(), "insufficient permissions") {
			t.Errorf("GET %s: key %q, body %s; want no key and \"insufficient permissions\"", target, key, w.Body)
		}
	}
}

// --- the agents list ---

func TestAgents_ScreensFlag(t *testing.T) {
	e := newHscEnv(t)
	w := e.serve("GET", ahtBase+"/agents", "", e.admin)
	if w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	var resp struct {
		Data []map[string]any `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	flags := map[string]any{}
	for _, a := range resp.Data {
		flags[a["key"].(string)] = a["screens"]
	}
	if len(flags) != 2 || flags["assistant"] != false || flags["designer"] != true {
		t.Errorf("screens flags = %v, want designer true and assistant false", flags)
	}
}
