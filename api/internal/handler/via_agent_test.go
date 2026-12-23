package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"

	"github.com/aidan-bailey/weaver/internal/middleware"
	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/service"
)

// viaAgentLookupMock is the key-to-agent lookup: it knows the chat keys
// registered on it and nothing else, as assistant_conversations would.
type viaAgentLookupMock struct {
	byKeyID map[uuid.UUID]*model.AssistantAgentRef
}

func (m *viaAgentLookupMock) AgentByAPIKey(_ context.Context, keyID uuid.UUID) (*model.AssistantAgentRef, error) {
	return m.byKeyID[keyID], nil
}

// viaAgentEnv sends real requests through middleware.Auth over a real
// AuthService into the work item handler's comment, item-update and event
// routes, so the mark can only come from the Authorization header's key.
type viaAgentEnv struct {
	t      *testing.T
	router http.Handler
	env    *workItemTestEnv

	apiKeys *mockAPIKeyRepo
	agent   *model.AssistantAgentRef

	// Raw credentials for the env's user. chatKey is held by the agent
	// "designer"; personalKey and loomKey are held by no chat; jwt is a
	// login token.
	chatKey     string
	chatKeyID   uuid.UUID
	personalKey string
	loomKey     string
	jwt         string

	itemNumber int
}

// newViaAgentEnv builds the harness over newWorkItemTestEnv, with one work
// item (number 1) on project TEST.
func newViaAgentEnv(t *testing.T) *viaAgentEnv {
	t.Helper()
	env := newWorkItemTestEnv(t, newMockWorkItemRepo())

	agent := &model.AssistantAgentRef{ID: uuid.New(), Key: "designer", Name: "Designer"}
	env.commentRepo.agents[agent.ID] = agent
	lookup := &viaAgentLookupMock{byKeyID: map[uuid.UUID]*model.AssistantAgentRef{}}

	hash, err := bcrypt.GenerateFromPassword([]byte("pw"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	userRepo := newMockUserRepo()
	userRepo.Create(context.Background(), &model.User{
		ID: env.info.UserID, Email: env.info.Email, GlobalRole: env.info.GlobalRole,
		IsActive: true, PasswordHash: string(hash),
	})
	apiKeys := newMockAPIKeyRepo()
	authSvc := service.NewAuthService(userRepo, apiKeys, newMockOAuthAccountRepo(),
		"test-secret-that-is-at-least-32!", time.Hour, nil)
	authSvc.SetAgentLookup(lookup)

	v := &viaAgentEnv{
		t: t, env: env, apiKeys: apiKeys, agent: agent,
		chatKey:     "wvk_chat-key",
		personalKey: "wvk_personal-key",
		loomKey:     "wvk_loom-session-key",
	}
	uid := env.info.UserID
	addKey := func(raw, name string) uuid.UUID {
		k := &model.APIKey{
			ID: uuid.New(), UserID: &uid, Type: model.KeyTypeUser, Name: name,
			KeyHash: service.HashAPIKey(raw), KeyPrefix: raw[:8],
		}
		if err := apiKeys.Create(context.Background(), k); err != nil {
			t.Fatal(err)
		}
		return k.ID
	}
	v.chatKeyID = addKey(v.chatKey, "assistant chat")
	addKey(v.personalKey, "my key")
	addKey(v.loomKey, "loom session")
	lookup.byKeyID[v.chatKeyID] = agent

	v.jwt, _, err = authSvc.Login(context.Background(), env.info.Email, "pw")
	if err != nil {
		t.Fatalf("logging in: %v", err)
	}

	h := env.handler
	r := chi.NewRouter()
	r.Use(middleware.Auth(authSvc, nil))
	r.Route("/api/v1/{namespace}/projects/{projectKey}/items/{itemNumber}", func(r chi.Router) {
		r.Patch("/", h.Update)
		r.Get("/events", h.ListEvents)
		r.Route("/comments", func(r chi.Router) {
			r.Get("/", h.ListComments)
			r.Post("/", h.CreateComment)
			r.Patch("/{commentId}", h.UpdateComment)
		})
	})
	v.router = r

	item := createTestWorkItem(t, h, env.info, env.projectKey)
	v.itemNumber = int(item["item_number"].(float64))
	return v
}

// itemPath is the item's URL with suffix appended.
func (v *viaAgentEnv) itemPath(suffix string) string {
	return "/api/v1/default/projects/" + v.env.projectKey + "/items/" + strconv.Itoa(v.itemNumber) + suffix
}

// do sends the request with token as the bearer credential.
func (v *viaAgentEnv) do(method, path, token, body string) *httptest.ResponseRecorder {
	v.t.Helper()
	var rd *bytes.Buffer
	if body != "" {
		rd = bytes.NewBufferString(body)
	} else {
		rd = &bytes.Buffer{}
	}
	req := httptest.NewRequest(method, path, rd)
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	v.router.ServeHTTP(w, req)
	return w
}

// data decodes the response's "data" object, failing unless the status is want.
func (v *viaAgentEnv) data(w *httptest.ResponseRecorder, want int) map[string]any {
	v.t.Helper()
	if w.Code != want {
		v.t.Fatalf("status = %d, want %d: %s", w.Code, want, w.Body.String())
	}
	var resp struct {
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		v.t.Fatalf("decoding %s: %v", w.Body.String(), err)
	}
	return resp.Data
}

// comment posts a comment with token and returns its id.
func (v *viaAgentEnv) comment(token, body string) string {
	v.t.Helper()
	d := v.data(v.do(http.MethodPost, v.itemPath("/comments"), token, `{"body":"`+body+`"}`), http.StatusCreated)
	return d["id"].(string)
}

// stored is the comment as the repository holds it.
func (v *viaAgentEnv) stored(id string) *model.Comment {
	v.t.Helper()
	c, ok := v.env.commentRepo.comments[uuid.MustParse(id)]
	if !ok {
		v.t.Fatalf("comment %s was not stored", id)
	}
	return c
}

// assertViaAgent fails unless m's via_agent is the designer, or, when
// marked is false, absent.
func assertViaAgent(t *testing.T, m map[string]any, marked bool) {
	t.Helper()
	got, present := m["via_agent"]
	if !marked {
		if present {
			t.Errorf("via_agent = %v, want the key absent", got)
		}
		return
	}
	obj, ok := got.(map[string]any)
	if !ok || len(obj) != 2 || obj["key"] != "designer" || obj["name"] != "Designer" {
		t.Errorf("via_agent = %v, want exactly {key: designer, name: Designer}", got)
	}
}

// events lists the item's events through GET .../events with token.
func (v *viaAgentEnv) events(token string) []map[string]any {
	v.t.Helper()
	w := v.do(http.MethodGet, v.itemPath("/events"), token, "")
	if w.Code != http.StatusOK {
		v.t.Fatalf("listing events: %d %s", w.Code, w.Body.String())
	}
	var list struct {
		Data []map[string]any `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil {
		v.t.Fatalf("decoding %s: %v", w.Body.String(), err)
	}
	return list.Data
}

// eventsOfType is the listed events of one type, their metadata decoded.
func (v *viaAgentEnv) eventsOfType(token, eventType string) []map[string]any {
	v.t.Helper()
	var out []map[string]any
	for _, e := range v.events(token) {
		if e["event_type"] != eventType {
			continue
		}
		md, _ := e["metadata"].(map[string]any)
		if md == nil {
			md = map[string]any{}
		}
		out = append(out, md)
	}
	return out
}

// assertEventMark fails unless md carries the designer's key and name, or,
// when marked is false, neither.
func assertEventMark(t *testing.T, md map[string]any, marked bool) {
	t.Helper()
	key, hasKey := md["via_agent_key"]
	name, hasName := md["via_agent_name"]
	if !marked {
		if hasKey || hasName {
			t.Errorf("event metadata = %v, want neither via_agent_key nor via_agent_name", md)
		}
		return
	}
	if key != "designer" || name != "Designer" {
		t.Errorf("event metadata = %v, want via_agent_key designer and via_agent_name Designer", md)
	}
}

func TestCreateComment_ChatKeyCarriesItsAgent(t *testing.T) {
	v := newViaAgentEnv(t)

	d := v.data(v.do(http.MethodPost, v.itemPath("/comments"), v.chatKey, `{"body":"from the chat"}`), http.StatusCreated)
	assertViaAgent(t, d, true)

	if got := v.stored(d["id"].(string)).ViaAgentID; got == nil || *got != v.agent.ID {
		t.Errorf("stored ViaAgentID = %v, want %s", got, v.agent.ID)
	}

	w := v.do(http.MethodGet, v.itemPath("/comments"), v.chatKey, "")
	var list struct {
		Data []map[string]any `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil || w.Code != http.StatusOK {
		t.Fatalf("listing: %d %s (%v)", w.Code, w.Body.String(), err)
	}
	if len(list.Data) != 1 {
		t.Fatalf("listed %d comments, want 1", len(list.Data))
	}
	assertViaAgent(t, list.Data[0], true)

	added := v.eventsOfType(v.chatKey, "comment_added")
	if len(added) != 1 {
		t.Fatalf("%d comment_added events, want 1", len(added))
	}
	assertEventMark(t, added[0], true)
}

func TestCreateComment_PersonalKeyCarriesNoMark(t *testing.T) {
	v := newViaAgentEnv(t)

	for name, token := range map[string]string{
		"personal key":     v.personalKey,
		"loom session key": v.loomKey,
		"jwt":              v.jwt,
	} {
		t.Run(name, func(t *testing.T) {
			d := v.data(v.do(http.MethodPost, v.itemPath("/comments"), token, `{"body":"by a person"}`), http.StatusCreated)
			assertViaAgent(t, d, false)
			if got := v.stored(d["id"].(string)).ViaAgentID; got != nil {
				t.Errorf("stored ViaAgentID = %v, want nil", got)
			}
		})
	}
}

func TestCreateComment_BodyCannotSetTheMark(t *testing.T) {
	v := newViaAgentEnv(t)

	body := `{"body":"x","via_agent":{"key":"designer","name":"Designer"},"via_agent_id":"` + v.agent.ID.String() + `"}`
	d := v.data(v.do(http.MethodPost, v.itemPath("/comments"), v.personalKey, body), http.StatusCreated)
	assertViaAgent(t, d, false)
	if got := v.stored(d["id"].(string)).ViaAgentID; got != nil {
		t.Errorf("stored ViaAgentID = %v, want nil", got)
	}
}

func TestCreateComment_RevokedChatKeyIsRefused(t *testing.T) {
	v := newViaAgentEnv(t)

	// A closed or reset chat deletes its key's row.
	delete(v.apiKeys.keys, service.HashAPIKey(v.chatKey))

	w := v.do(http.MethodPost, v.itemPath("/comments"), v.chatKey, `{"body":"too late"}`)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401: %s", w.Code, w.Body.String())
	}
	if n := len(v.env.commentRepo.comments); n != 0 {
		t.Errorf("%d comments stored, want 0", n)
	}
}

func TestUpdateComment_KeepsItsMark(t *testing.T) {
	v := newViaAgentEnv(t)

	t.Run("an agent's comment edited by a person stays marked", func(t *testing.T) {
		id := v.comment(v.chatKey, "agent wrote")
		d := v.data(v.do(http.MethodPatch, v.itemPath("/comments/"+id), v.jwt, `{"body":"person edited"}`), http.StatusOK)
		if d["body"] != "person edited" {
			t.Fatalf("body = %v, want the edit", d["body"])
		}
		assertViaAgent(t, d, true)
		if got := v.stored(id).ViaAgentID; got == nil || *got != v.agent.ID {
			t.Errorf("stored ViaAgentID = %v, want %s", got, v.agent.ID)
		}
	})

	t.Run("a person's comment edited by an agent gains none", func(t *testing.T) {
		id := v.comment(v.jwt, "person wrote")
		d := v.data(v.do(http.MethodPatch, v.itemPath("/comments/"+id), v.chatKey, `{"body":"agent edited"}`), http.StatusOK)
		if d["body"] != "agent edited" {
			t.Fatalf("body = %v, want the edit", d["body"])
		}
		assertViaAgent(t, d, false)
		if got := v.stored(id).ViaAgentID; got != nil {
			t.Errorf("stored ViaAgentID = %v, want nil", got)
		}
	})
}

func TestUpdateItem_ChatKeyMarksTheEvent(t *testing.T) {
	v := newViaAgentEnv(t)
	body := `{"priority":"high"}`

	v.data(v.do(http.MethodPatch, v.itemPath("/"), v.chatKey, body), http.StatusOK)
	changed := v.eventsOfType(v.chatKey, "priority_changed")
	if len(changed) != 1 {
		t.Fatalf("%d priority_changed events, want 1", len(changed))
	}
	assertEventMark(t, changed[0], true)

	t.Run("a personal key writes an unmarked event", func(t *testing.T) {
		v := newViaAgentEnv(t)
		v.data(v.do(http.MethodPatch, v.itemPath("/"), v.personalKey, body), http.StatusOK)
		changed := v.eventsOfType(v.personalKey, "priority_changed")
		if len(changed) != 1 {
			t.Fatalf("%d priority_changed events, want 1", len(changed))
		}
		assertEventMark(t, changed[0], false)
	})
}

func TestUpdateItem_BodyCannotSetTheMark(t *testing.T) {
	v := newViaAgentEnv(t)

	body := `{"priority":"high","via_agent_key":"designer","via_agent_name":"Designer"}`
	v.data(v.do(http.MethodPatch, v.itemPath("/"), v.personalKey, body), http.StatusOK)

	changed := v.eventsOfType(v.personalKey, "priority_changed")
	if len(changed) != 1 {
		t.Fatalf("%d priority_changed events, want 1", len(changed))
	}
	assertEventMark(t, changed[0], false)
}

// inlineThread gives the item a description, then posts with token an inline
// comment anchored to its second line and a reply to it, and returns both
// responses' data.
func (v *viaAgentEnv) inlineThread(token string) (root, reply map[string]any) {
	v.t.Helper()
	v.data(v.do(http.MethodPatch, v.itemPath("/"), v.jwt, `{"description":"First line\nSecond line"}`), http.StatusOK)
	anchor := `{"start_line":2,"start_col":0,"end_line":2,"end_col":0,"snippet":"Second line"}`
	root = v.data(v.do(http.MethodPost, v.itemPath("/comments"), token, `{"body":"on line two","anchor":`+anchor+`}`), http.StatusCreated)
	if a, _ := root["anchor"].(map[string]any); a == nil || a["status"] != model.AnchorStatusActive {
		v.t.Fatalf("anchor = %v, want an active anchor", root["anchor"])
	}
	id := root["id"].(string)
	reply = v.data(v.do(http.MethodPost, v.itemPath("/comments"), token, `{"body":"a reply","parent_comment_id":"`+id+`"}`), http.StatusCreated)
	if reply["parent_comment_id"] != id {
		v.t.Fatalf("reply's parent_comment_id = %v, want %s", reply["parent_comment_id"], id)
	}
	return root, reply
}

func TestCreateInlineComment_ChatKeyCarriesItsAgent(t *testing.T) {
	v := newViaAgentEnv(t)

	root, reply := v.inlineThread(v.chatKey)

	for name, d := range map[string]map[string]any{"anchored comment": root, "reply": reply} {
		assertViaAgent(t, d, true)
		if got := v.stored(d["id"].(string)).ViaAgentID; got == nil || *got != v.agent.ID {
			t.Errorf("%s: stored ViaAgentID = %v, want %s", name, got, v.agent.ID)
		}
	}
	for _, eventType := range []string{"inline_comment_added", "inline_comment_replied"} {
		events := v.eventsOfType(v.chatKey, eventType)
		if len(events) != 1 {
			t.Fatalf("%d %s events, want 1", len(events), eventType)
		}
		assertEventMark(t, events[0], true)
	}
}

func TestCreateInlineComment_PersonalKeyCarriesNoMark(t *testing.T) {
	for _, name := range []string{"personal key", "loom session key", "jwt"} {
		t.Run(name, func(t *testing.T) {
			v := newViaAgentEnv(t)
			token := map[string]string{"personal key": v.personalKey, "loom session key": v.loomKey, "jwt": v.jwt}[name]

			root, reply := v.inlineThread(token)

			for which, d := range map[string]map[string]any{"anchored comment": root, "reply": reply} {
				assertViaAgent(t, d, false)
				if got := v.stored(d["id"].(string)).ViaAgentID; got != nil {
					t.Errorf("%s: stored ViaAgentID = %v, want nil", which, got)
				}
			}
			for _, eventType := range []string{"inline_comment_added", "inline_comment_replied"} {
				events := v.eventsOfType(token, eventType)
				if len(events) != 1 {
					t.Fatalf("%d %s events, want 1", len(events), eventType)
				}
				assertEventMark(t, events[0], false)
			}
		})
	}
}
