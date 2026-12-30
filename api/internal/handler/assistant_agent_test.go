package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/assistant"
	"github.com/aidan-bailey/weaver/internal/middleware"
	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/service"
)

// --- fakes ---

// aahRepo is an in-memory service.AssistantAgentRepo. List returns the live
// rows in the real query's order, lower(name) then id.
type aahRepo struct {
	mu   sync.Mutex
	rows []model.AssistantAgent
}

func (r *aahRepo) List(context.Context) ([]model.AssistantAgent, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := []model.AssistantAgent{}
	for _, a := range r.rows {
		if a.DeletedAt == nil {
			out = append(out, a)
		}
	}
	slices.SortFunc(out, func(a, b model.AssistantAgent) int {
		if c := strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)); c != 0 {
			return c
		}
		return strings.Compare(a.ID.String(), b.ID.String())
	})
	return out, nil
}

func (r *aahRepo) find(match func(a *model.AssistantAgent) bool) (*model.AssistantAgent, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.rows {
		if a := &r.rows[i]; a.DeletedAt == nil && match(a) {
			cp := *a
			return &cp, nil
		}
	}
	return nil, model.ErrNotFound
}

func (r *aahRepo) GetByKey(_ context.Context, key string) (*model.AssistantAgent, error) {
	return r.find(func(a *model.AssistantAgent) bool { return a.Key == key })
}

func (r *aahRepo) GetByID(_ context.Context, id uuid.UUID) (*model.AssistantAgent, error) {
	return r.find(func(a *model.AssistantAgent) bool { return a.ID == id })
}

// RefsByID returns every row asked for, deleted ones included, as the real
// query does.
func (r *aahRepo) RefsByID(_ context.Context, ids []uuid.UUID) (map[uuid.UUID]model.AssistantAgentRef, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := map[uuid.UUID]model.AssistantAgentRef{}
	for _, a := range r.rows {
		if slices.Contains(ids, a.ID) {
			out[a.ID] = model.AssistantAgentRef{ID: a.ID, Key: a.Key, Name: a.Name, Icon: a.Icon}
		}
	}
	return out, nil
}

func (r *aahRepo) Create(_ context.Context, a *model.AssistantAgent) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, x := range r.rows {
		if x.DeletedAt == nil && x.Key == a.Key {
			return model.ErrConflict
		}
	}
	a.ID, a.Builtin = uuid.New(), false
	r.rows = append(r.rows, *a)
	return nil
}

func (r *aahRepo) Update(_ context.Context, a *model.AssistantAgent) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.rows {
		if r.rows[i].ID == a.ID && r.rows[i].DeletedAt == nil {
			key, builtin := r.rows[i].Key, r.rows[i].Builtin
			r.rows[i] = *a
			r.rows[i].Key, r.rows[i].Builtin = key, builtin
			return nil
		}
	}
	return model.ErrNotFound
}

func (r *aahRepo) SoftDelete(_ context.Context, id uuid.UUID) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.rows {
		if r.rows[i].ID == id && r.rows[i].DeletedAt == nil && !r.rows[i].Builtin {
			now := r.rows[i].UpdatedAt
			r.rows[i].DeletedAt = &now
			return nil
		}
	}
	return model.ErrNotFound
}

// aahChats records which agents' chats were stopped or closed.
type aahChats struct {
	mu            sync.Mutex
	stopped, shut []uuid.UUID
	closeErr      error // returned by CloseAgentChats when set
}

func (c *aahChats) StopAgentChats(_ context.Context, id uuid.UUID) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.stopped = append(c.stopped, id)
	return nil
}

func (c *aahChats) CloseAgentChats(_ context.Context, id uuid.UUID) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.shut = append(c.shut, id)
	return c.closeErr
}

// counts reads how many agents' chats were stopped and closed, under the
// lock the writers take.
func (c *aahChats) counts() (stopped, shut int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.stopped), len(c.shut)
}

// aahActions is a service.AgentActionCounter that reports one count for every
// agent, or an error.
type aahActions struct {
	mu    sync.Mutex
	count int
	err   error
}

func (a *aahActions) CountByAgent(context.Context, uuid.UUID) (int, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.count, a.err
}

func (a *aahActions) set(count int, err error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.count, a.err = count, err
}

// --- harness ---

type aahEnv struct {
	router  chi.Router
	admin   *model.AuthInfo
	user    *model.AuthInfo
	chats   *aahChats
	actions *aahActions
}

const aahPath = "/admin/" + PathAssistantAgents

// newAahEnv mounts the handler as api/cmd/server/main.go does, over the real
// service, a repo holding the built-in Assistant and a fake of its chats.
func newAahEnv(t *testing.T) *aahEnv {
	t.Helper()
	repo := &aahRepo{rows: []model.AssistantAgent{{
		ID: uuid.New(), Key: assistant.AgentKeyAssistant, Name: "Assistant", Description: "The general assistant",
		Icon: "sparkles", ToolSet: assistant.ToolSetAssistant, UnattendedRule: assistant.UnattendedStandard, Builtin: true,
	}}}
	actions := &aahActions{}
	svc := service.NewAssistantAgentService(service.AssistantAgentDeps{Repo: repo, Actions: actions})
	chats := &aahChats{}
	svc.SetChats(chats)
	h := NewAssistantAgentHandler(svc)

	r := chi.NewRouter()
	r.Route("/api/v1", func(r chi.Router) {
		r.Route("/admin", func(r chi.Router) {
			r.Use(middleware.RequireAdmin)
			r.Route("/"+PathAssistantAgents, h.Routes)
		})
	})
	return &aahEnv{
		router: r, chats: chats, actions: actions,
		admin: &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleAdmin},
		user:  &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleUser},
	}
}

func (e *aahEnv) do(info *model.AuthInfo, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "/api/v1"+path, bytes.NewBufferString(body))
	if info != nil {
		req = req.WithContext(model.ContextWithAuthInfo(req.Context(), info))
	}
	w := httptest.NewRecorder()
	e.router.ServeHTTP(w, req)
	return w
}

// aahBody is a create body with one field overridden (or, with a nil value,
// removed).
func aahBody(t *testing.T, over map[string]any) string {
	t.Helper()
	m := map[string]any{
		"key": "explainer", "name": "Explainer", "description": "Explains things", "icon": "search",
		"instructions": "Explain it simply.", "tool_set": "reader",
	}
	for k, v := range over {
		if v == nil {
			delete(m, k)
		} else {
			m[k] = v
		}
	}
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func aahDecode(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var resp map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("bad json %q: %v", w.Body, err)
	}
	return resp
}

// aahData returns the response's "data" object, failing unless the status is want.
func aahData(t *testing.T, w *httptest.ResponseRecorder, want int) map[string]any {
	t.Helper()
	if w.Code != want {
		t.Fatalf("status %d, want %d: %s", w.Code, want, w.Body)
	}
	d, _ := aahDecode(t, w)["data"].(map[string]any)
	return d
}

// aahRefusal checks the response is an error with the status, code and key.
func aahRefusal(t *testing.T, w *httptest.ResponseRecorder, status int, code, key string) {
	t.Helper()
	if w.Code != status {
		t.Fatalf("status %d, want %d: %s", w.Code, status, w.Body)
	}
	errObj, _ := aahDecode(t, w)["error"].(map[string]any)
	if errObj["code"] != code {
		t.Errorf("code %v, want %s: %s", errObj["code"], code, w.Body)
	}
	if key != "" && errObj["error_key"] != key {
		t.Errorf("error_key %v, want %s: %s", errObj["error_key"], key, w.Body)
	}
}

// --- tests ---

func TestAssistantAgentHandler_AdminOnly(t *testing.T) {
	e := newAahEnv(t)
	body := aahBody(t, nil)
	for _, c := range []struct{ method, path, body string }{
		{"GET", aahPath, ""},
		{"POST", aahPath, body},
		{"GET", aahPath + "/options", ""},
		{"GET", aahPath + "/assistant", ""},
		{"PATCH", aahPath + "/assistant", `{"name":"X"}`},
		{"DELETE", aahPath + "/assistant", ""},
		{"POST", aahPath + "/assistant/reset-instructions", ""},
	} {
		if w := e.do(e.user, c.method, c.path, c.body); w.Code != http.StatusForbidden {
			t.Errorf("%s %s as a user: %d, want 403", c.method, c.path, w.Code)
		}
		if w := e.do(nil, c.method, c.path, c.body); w.Code != http.StatusForbidden && w.Code != http.StatusUnauthorized {
			t.Errorf("%s %s without auth: %d, want 401 or 403", c.method, c.path, w.Code)
		}
	}
	// Nothing was created by the refused POSTs.
	d := aahDecode(t, e.do(e.admin, "GET", aahPath, ""))["data"].([]any)
	if len(d) != 1 {
		t.Errorf("%d agents after refused creates, want only the Assistant", len(d))
	}
}

func TestAssistantAgentHandler_CreateReadUpdateDelete(t *testing.T) {
	e := newAahEnv(t)

	created := aahData(t, e.do(e.admin, "POST", aahPath, aahBody(t, nil)), http.StatusCreated)
	if created["key"] != "explainer" || created["builtin"] != false || created["tool_set"] != "reader" ||
		created["unattended_rule"] != "off" || created["instructions"] != "Explain it simply." {
		t.Errorf("created agent %v", created)
	}
	if created["instructions_default"] != false {
		t.Errorf("instructions_default %v, want false", created["instructions_default"])
	}
	if _, has := created["default_instructions"]; has {
		t.Error("a custom agent has default_instructions")
	}
	if v, has := created["model"]; !has || v != nil {
		t.Errorf("model %v (present %v), want null", v, has)
	}
	if v, has := created["effort"]; !has || v != nil {
		t.Errorf("effort %v (present %v), want null", v, has)
	}

	list := aahDecode(t, e.do(e.admin, "GET", aahPath, ""))["data"].([]any)
	if len(list) != 2 || list[0].(map[string]any)["key"] != "assistant" || list[1].(map[string]any)["key"] != "explainer" {
		t.Fatalf("list %v, want the Assistant then explainer", list)
	}
	for _, a := range list {
		for _, f := range []string{"instructions", "default_instructions"} {
			if _, has := a.(map[string]any)[f]; has {
				t.Errorf("the list shows %s", f)
			}
		}
	}

	got := aahData(t, e.do(e.admin, "GET", aahPath+"/explainer", ""), http.StatusOK)
	if got["name"] != "Explainer" || got["instructions"] != "Explain it simply." {
		t.Errorf("got %v", got)
	}

	// A key sent on a patch is ignored.
	patched := aahData(t, e.do(e.admin, "PATCH", aahPath+"/explainer", `{"name":"Teacher","key":"other","model":"","unattended_rule":"read_only"}`), http.StatusOK)
	if patched["name"] != "Teacher" || patched["key"] != "explainer" || patched["unattended_rule"] != "read_only" {
		t.Errorf("patched %v", patched)
	}
	if patched["instructions"] != "Explain it simply." {
		t.Errorf("a patch without instructions changed them: %v", patched["instructions"])
	}

	if w := e.do(e.admin, "DELETE", aahPath+"/explainer", ""); w.Code != http.StatusNoContent {
		t.Fatalf("delete: %d %s", w.Code, w.Body)
	}
	if _, shut := e.chats.counts(); shut != 1 {
		t.Errorf("delete closed the chats of %d agents, want 1", shut)
	}
	aahRefusal(t, e.do(e.admin, "GET", aahPath+"/explainer", ""), http.StatusNotFound, CodeNotFound, "assistant_agent_unknown")
	aahRefusal(t, e.do(e.admin, "PATCH", aahPath+"/explainer", `{"name":"X"}`), http.StatusNotFound, CodeNotFound, "assistant_agent_unknown")
	aahRefusal(t, e.do(e.admin, "DELETE", aahPath+"/explainer", ""), http.StatusNotFound, CodeNotFound, "assistant_agent_unknown")
}

// The delete stands once the agent row is gone: a runner that cannot close the
// chats is not the admin's failure, and a retry would only answer that the
// agent is unknown.
func TestAssistantAgentHandler_Delete_ClosingTheChatsFailsAfterTheDelete(t *testing.T) {
	e := newAahEnv(t)
	aahData(t, e.do(e.admin, "POST", aahPath, aahBody(t, nil)), http.StatusCreated)
	e.chats.closeErr = errors.New("runner down")

	if w := e.do(e.admin, "DELETE", aahPath+"/explainer", ""); w.Code != http.StatusNoContent {
		t.Fatalf("delete: %d %s, want 204", w.Code, w.Body)
	}
	if _, shut := e.chats.counts(); shut != 1 {
		t.Errorf("delete tried to close the chats of %d agents, want 1", shut)
	}
	aahRefusal(t, e.do(e.admin, "GET", aahPath+"/explainer", ""), http.StatusNotFound, CodeNotFound, "assistant_agent_unknown")
}

func TestAssistantAgentHandler_ToolSetChangeStopsChats(t *testing.T) {
	e := newAahEnv(t)
	aahData(t, e.do(e.admin, "POST", aahPath, aahBody(t, nil)), http.StatusCreated)
	aahData(t, e.do(e.admin, "PATCH", aahPath+"/explainer", `{"tool_set":"assistant","model":"opus","effort":"high"}`), http.StatusOK)
	// They are stopped off the request.
	for deadline := time.Now().Add(3 * time.Second); ; time.Sleep(time.Millisecond) {
		stopped, _ := e.chats.counts()
		if stopped == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("a tool set change stopped the chats of %d agents, want 1", stopped)
		}
	}
}

func TestAssistantAgentHandler_Refusals(t *testing.T) {
	e := newAahEnv(t)
	aahData(t, e.do(e.admin, "POST", aahPath, aahBody(t, nil)), http.StatusCreated)

	for name, c := range map[string]struct {
		body   string
		status int
		code   string
		key    string
	}{
		"a bad key":        {aahBody(t, map[string]any{"key": "Bad Key"}), 400, CodeValidationError, "assistant_agent_key_invalid"},
		"a reserved key":   {aahBody(t, map[string]any{"key": "options"}), 400, CodeValidationError, "assistant_agent_key_invalid"},
		"a built-in's key": {aahBody(t, map[string]any{"key": "assistant"}), 400, CodeValidationError, "assistant_agent_key_invalid"},
		"a taken key":      {aahBody(t, nil), 409, CodeConflict, "assistant_agent_key_taken"},
		"too large": {aahBody(t, map[string]any{"key": "big", "instructions": strings.Repeat("a", assistant.MaxAgentInstructionsBytes+1)}),
			400, CodeValidationError, "assistant_agent_instructions_too_large"},
		"a tool set code lacks": {aahBody(t, map[string]any{"key": "full", "tool_set": "full"}), 400, CodeValidationError, "assistant_agent_toolset_invalid"},
		"no name":               {aahBody(t, map[string]any{"key": "nameless", "name": nil}), 400, CodeValidationError, "assistant_agent_name_invalid"},
		"a bad icon":            {aahBody(t, map[string]any{"key": "iconic", "icon": "nope"}), 400, CodeValidationError, "assistant_agent_icon_invalid"},
		"a bad rule":            {aahBody(t, map[string]any{"key": "ruled", "unattended_rule": "always"}), 400, CodeValidationError, "assistant_agent_rule_invalid"},
		"malformed JSON":        {`{"key":`, 400, CodeValidationError, ""},
	} {
		t.Run("create "+name, func(t *testing.T) {
			aahRefusal(t, e.do(e.admin, "POST", aahPath, c.body), c.status, c.code, c.key)
		})
	}

	max := assistant.MaxAgentInstructionsBytes
	if w := e.do(e.admin, "POST", aahPath, aahBody(t, map[string]any{"key": "exact", "instructions": strings.Repeat("a", max)})); w.Code != http.StatusCreated {
		t.Errorf("instructions of exactly %d bytes: %d %s", max, w.Code, w.Body)
	}
	// 65,536 bytes escaped as \uXXXX are 393,216 bytes of body, and pass the cap.
	escaped := strings.Repeat(`\u0061`, max)
	if w := e.do(e.admin, "POST", aahPath, `{"key":"escaped","name":"Escaped","description":"d","icon":"search","tool_set":"reader","instructions":"`+escaped+`"}`); w.Code != http.StatusCreated {
		t.Errorf("escaped instructions: %d %.200s", w.Code, w.Body.String())
	}
	// A body past the cap is refused without being read whole.
	aahRefusal(t, e.do(e.admin, "POST", aahPath, aahBody(t, map[string]any{"key": "huge", "instructions": strings.Repeat("a", 600<<10)})),
		http.StatusBadRequest, CodeValidationError, "")

	aahRefusal(t, e.do(e.admin, "PATCH", aahPath+"/assistant", `{"tool_set":"reader"}`), 400, CodeValidationError, "assistant_agent_builtin")
	aahRefusal(t, e.do(e.admin, "DELETE", aahPath+"/assistant", ""), 400, CodeValidationError, "assistant_agent_builtin")
	aahRefusal(t, e.do(e.admin, "POST", aahPath+"/explainer/reset-instructions", ""), 400, CodeValidationError, "assistant_agent_not_builtin")
	aahRefusal(t, e.do(e.admin, "PATCH", aahPath+"/explainer", `{"name":`), 400, CodeValidationError, "")
	aahRefusal(t, e.do(e.admin, "POST", aahPath+"/nobody/reset-instructions", ""), 404, CodeNotFound, "assistant_agent_unknown")
	aahRefusal(t, e.do(e.admin, "GET", aahPath+"/nobody", ""), 404, CodeNotFound, "assistant_agent_unknown")
}

// A name or description is printed into the prompt frame's first line, so a
// line separator, a bidi override or another invisible format character is
// refused on create and patch alike. The zero-width joiner and non-joiner,
// which emoji sequences and Persian and Indic text need, are kept, and so are
// the bidi marks that mixed Hebrew or Arabic and Latin text carries.
func TestAssistantAgentHandler_InvisibleCharacters(t *testing.T) {
	e := newAahEnv(t)
	aahData(t, e.do(e.admin, "POST", aahPath, aahBody(t, nil)), http.StatusCreated)

	for name, c := range map[string]struct{ field, value, key string }{
		"a line separator in the name":          {"name", "Ex\u2028plainer", "assistant_agent_name_invalid"},
		"a paragraph separator in the name":     {"name", "Ex\u2029plainer", "assistant_agent_name_invalid"},
		"a bidi override in the name":           {"name", "\u202erenialpxe", "assistant_agent_name_invalid"},
		"a bidi isolate in the name":            {"name", "Ex\u2067plainer", "assistant_agent_name_invalid"},
		"a zero-width space in the description": {"description", "Explains\u200bthings", "assistant_agent_description_invalid"},
	} {
		t.Run("create "+name, func(t *testing.T) {
			body := aahBody(t, map[string]any{"key": "hidden", c.field: c.value})
			aahRefusal(t, e.do(e.admin, "POST", aahPath, body), 400, CodeValidationError, c.key)
		})
		t.Run("patch "+name, func(t *testing.T) {
			body, err := json.Marshal(map[string]string{c.field: c.value})
			if err != nil {
				t.Fatal(err)
			}
			aahRefusal(t, e.do(e.admin, "PATCH", aahPath+"/explainer", string(body)), 400, CodeValidationError, c.key)
		})
	}
	if got := aahData(t, e.do(e.admin, "GET", aahPath+"/explainer", ""), http.StatusOK); got["name"] != "Explainer" || got["description"] != "Explains things" {
		t.Errorf("a refused patch changed the agent: %v", got)
	}
	if w := e.do(e.admin, "GET", aahPath+"/hidden", ""); w.Code != http.StatusNotFound {
		t.Errorf("a refused create stored an agent: %d %s", w.Code, w.Body)
	}

	coder := "Coder \U0001F469\u200d\U0001F4BB"                   // woman technologist: a ZWJ sequence
	persian := "\u0645\u06cc\u200c\u062e\u0648\u0627\u0647\u0645" // a ZWNJ inside a Persian word
	created := aahData(t, e.do(e.admin, "POST", aahPath, aahBody(t, map[string]any{"key": "coder", "name": coder, "description": persian})), http.StatusCreated)
	if created["name"] != coder || created["description"] != persian {
		t.Errorf("created %q / %q, want the joiners kept", created["name"], created["description"])
	}
	body, _ := json.Marshal(map[string]string{"name": persian, "description": coder})
	patched := aahData(t, e.do(e.admin, "PATCH", aahPath+"/explainer", string(body)), http.StatusOK)
	if patched["name"] != persian || patched["description"] != coder {
		t.Errorf("patched %q / %q, want the joiners kept", patched["name"], patched["description"])
	}

	hebrew := "\u05e2\u05d5\u05d6\u05e8 AI\u200f"                // a right-to-left mark after Latin text in a Hebrew name
	latin := "Helper\u200e \u0645\u0633\u0627\u0639\u062f\u061c" // a left-to-right mark and an Arabic letter mark
	created = aahData(t, e.do(e.admin, "POST", aahPath, aahBody(t, map[string]any{"key": "marks", "name": hebrew, "description": latin})), http.StatusCreated)
	if created["name"] != hebrew || created["description"] != latin {
		t.Errorf("created %q / %q, want the bidi marks kept", created["name"], created["description"])
	}
	body, _ = json.Marshal(map[string]string{"name": hebrew, "description": latin})
	patched = aahData(t, e.do(e.admin, "PATCH", aahPath+"/explainer", string(body)), http.StatusOK)
	if patched["name"] != hebrew || patched["description"] != latin {
		t.Errorf("patched %q / %q, want the bidi marks kept", patched["name"], patched["description"])
	}
}

func TestAssistantAgentHandler_InUseRefusals(t *testing.T) {
	e := newAahEnv(t)
	aahData(t, e.do(e.admin, "POST", aahPath, aahBody(t, map[string]any{"unattended_rule": "standard"})), http.StatusCreated)
	e.actions.set(2, nil)

	inUse := func(t *testing.T, w *httptest.ResponseRecorder) {
		t.Helper()
		aahRefusal(t, w, http.StatusConflict, CodeConflict, "assistant_agent_in_use")
		errObj, _ := aahDecode(t, w)["error"].(map[string]any)
		if params, _ := errObj["params"].(map[string]any); params["count"] != "2" {
			t.Errorf("params %v, want count 2", errObj["params"])
		}
	}
	rule := func(t *testing.T) any {
		t.Helper()
		return aahData(t, e.do(e.admin, "GET", aahPath+"/explainer", ""), http.StatusOK)["unattended_rule"]
	}

	inUse(t, e.do(e.admin, "DELETE", aahPath+"/explainer", ""))
	aahData(t, e.do(e.admin, "GET", aahPath+"/explainer", ""), http.StatusOK) // still there
	if _, shut := e.chats.counts(); shut != 0 {
		t.Errorf("a refused delete closed the chats of %d agents", shut)
	}

	inUse(t, e.do(e.admin, "PATCH", aahPath+"/explainer", `{"unattended_rule":"off","name":"Renamed"}`))
	if got := rule(t); got != "standard" {
		t.Errorf("a refused turn-off left the rule %v, want standard", got)
	}
	if got := aahData(t, e.do(e.admin, "GET", aahPath+"/explainer", ""), http.StatusOK)["name"]; got != "Explainer" {
		t.Errorf("a refused turn-off still renamed the agent: %v", got)
	}

	// Narrowing the rule keeps what the actions do, short of unattended use.
	if got := aahData(t, e.do(e.admin, "PATCH", aahPath+"/explainer", `{"unattended_rule":"read_only"}`), http.StatusOK)["unattended_rule"]; got != "read_only" {
		t.Errorf("rule %v, want read_only", got)
	}

	t.Run("a counter error is a 500 and changes nothing", func(t *testing.T) {
		e.actions.set(0, context.DeadlineExceeded)
		aahRefusal(t, e.do(e.admin, "DELETE", aahPath+"/explainer", ""), http.StatusInternalServerError, CodeInternalError, "")
		aahRefusal(t, e.do(e.admin, "PATCH", aahPath+"/explainer", `{"unattended_rule":"off"}`), http.StatusInternalServerError, CodeInternalError, "")
		if got := rule(t); got != "read_only" {
			t.Errorf("rule %v after a failed count, want read_only", got)
		}
	})

	t.Run("an agent already off is not counted", func(t *testing.T) {
		e.actions.set(0, nil)
		aahData(t, e.do(e.admin, "PATCH", aahPath+"/explainer", `{"unattended_rule":"off"}`), http.StatusOK)
		e.actions.set(0, context.DeadlineExceeded)
		aahData(t, e.do(e.admin, "PATCH", aahPath+"/explainer", `{"unattended_rule":"off","name":"Teacher"}`), http.StatusOK)
	})

	t.Run("with no action naming it both succeed", func(t *testing.T) {
		e.actions.set(0, nil)
		aahData(t, e.do(e.admin, "PATCH", aahPath+"/explainer", `{"unattended_rule":"standard"}`), http.StatusOK)
		aahData(t, e.do(e.admin, "PATCH", aahPath+"/explainer", `{"unattended_rule":"off"}`), http.StatusOK)
		if w := e.do(e.admin, "DELETE", aahPath+"/explainer", ""); w.Code != http.StatusNoContent {
			t.Fatalf("delete: %d %s", w.Code, w.Body)
		}
		aahRefusal(t, e.do(e.admin, "GET", aahPath+"/explainer", ""), http.StatusNotFound, CodeNotFound, "assistant_agent_unknown")
	})
}

func TestAssistantAgentHandler_BuiltinReadAndReset(t *testing.T) {
	e := newAahEnv(t)

	a := aahData(t, e.do(e.admin, "GET", aahPath+"/assistant", ""), http.StatusOK)
	if a["builtin"] != true || a["instructions_default"] != true || a["tool_set"] != "assistant" || a["unattended_rule"] != "standard" {
		t.Errorf("assistant %v", a)
	}
	def, _ := a["default_instructions"].(string)
	if def == "" || def != a["instructions"] {
		t.Errorf("default_instructions %q, instructions %q: want equal and non-empty", def, a["instructions"])
	}

	a = aahData(t, e.do(e.admin, "PATCH", aahPath+"/assistant", `{"instructions":"Be terse."}`), http.StatusOK)
	if a["instructions"] != "Be terse." || a["instructions_default"] != false || a["default_instructions"] != def {
		t.Errorf("edited assistant: instructions %q, default flag %v, default text kept %v", a["instructions"], a["instructions_default"], a["default_instructions"] == def)
	}

	a = aahData(t, e.do(e.admin, "POST", aahPath+"/assistant/reset-instructions", ""), http.StatusOK)
	if a["instructions_default"] != true || a["instructions"] != def {
		t.Errorf("reset assistant: default flag %v, instructions restored %v", a["instructions_default"], a["instructions"] == def)
	}

	// Patching the default text back stores nothing: the flag reads true.
	aahData(t, e.do(e.admin, "PATCH", aahPath+"/assistant", `{"instructions":"Be terse."}`), http.StatusOK)
	b, _ := json.Marshal(map[string]string{"instructions": def})
	a = aahData(t, e.do(e.admin, "PATCH", aahPath+"/assistant", string(b)), http.StatusOK)
	if a["instructions_default"] != true {
		t.Errorf("instructions patched back to the default: flag %v, want true", a["instructions_default"])
	}
}

func TestAssistantAgentHandler_Options(t *testing.T) {
	e := newAahEnv(t)
	o := aahData(t, e.do(e.admin, "GET", aahPath+"/options", ""), http.StatusOK)

	if o["instructions_max_bytes"] != float64(65536) {
		t.Errorf("instructions_max_bytes %v", o["instructions_max_bytes"])
	}
	sets, _ := o["tool_sets"].([]any)
	var names []string
	for _, s := range sets {
		m := s.(map[string]any)
		names = append(names, m["name"].(string))
		tools, _ := m["tools"].([]any)
		if len(tools) == 0 {
			t.Errorf("tool set %v has no tools", m["name"])
		}
		for _, tl := range tools {
			tm := tl.(map[string]any)
			if _, ok := tm["asks"].(bool); !ok || tm["name"] == "" || tm["kind"] == "" {
				t.Errorf("tool %v lacks name, kind or asks", tm)
			}
		}
	}
	if !slices.Equal(names, assistant.ToolSetNames()) {
		t.Errorf("tool sets %v, want %v", names, assistant.ToolSetNames())
	}
	for field, want := range map[string][]string{"unattended_rules": assistant.UnattendedRules, "icons": assistant.AgentIcons} {
		var got []string
		for _, v := range o[field].([]any) {
			got = append(got, v.(string))
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s %v, want %v", field, got, want)
		}
	}

	// "options" is the options route, and never an agent.
	aahRefusal(t, e.do(e.admin, "PATCH", aahPath+"/options", `{"name":"X"}`), http.StatusNotFound, CodeNotFound, "assistant_agent_unknown")
}

// --- places ---

// aahSessionBody is a create body for a session agent, with fields overridden.
func aahSessionBody(t *testing.T, over map[string]any) string {
	t.Helper()
	m := map[string]any{
		"key": "implementer", "place": "session", "tool_set": "agent", "instructions": "Build it.",
		"model": "opus", "effort": "high", "account": "work", "permission_mode": "auto",
	}
	for k, v := range over {
		m[k] = v
	}
	return aahBody(t, m)
}

// aahParams reads the refusal's params.
func aahParams(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	errObj, _ := aahDecode(t, w)["error"].(map[string]any)
	p, _ := errObj["params"].(map[string]any)
	return p
}

func TestAssistantAgentHandler_Create_SessionAgent(t *testing.T) {
	e := newAahEnv(t)
	d := aahData(t, e.do(e.admin, "POST", aahPath, aahSessionBody(t, nil)), http.StatusCreated)
	if d["place"] != "session" || d["account"] != "work" || d["permission_mode"] != "auto" ||
		d["unattended_rule"] != "off" || d["tool_set"] != "agent" || d["model"] != "opus" || d["effort"] != "high" {
		t.Errorf("created session agent %v", d)
	}

	// An empty account or permission mode is stored as unset, and shows as null.
	d = aahData(t, e.do(e.admin, "POST", aahPath, aahSessionBody(t, map[string]any{"key": "bare", "account": "", "permission_mode": ""})), http.StatusCreated)
	if v, has := d["account"]; !has || v != nil {
		t.Errorf("account %v (present %v), want null", v, has)
	}
	if v, has := d["permission_mode"]; !has || v != nil {
		t.Errorf("permission_mode %v (present %v), want null", v, has)
	}
	got := aahData(t, e.do(e.admin, "GET", aahPath+"/implementer", ""), http.StatusOK)
	if got["place"] != "session" || got["account"] != "work" {
		t.Errorf("got %v", got)
	}
	for _, a := range aahDecode(t, e.do(e.admin, "GET", aahPath, ""))["data"].([]any) {
		m := a.(map[string]any)
		if m["key"] == "implementer" && (m["place"] != "session" || m["permission_mode"] != "auto" || m["tool_set"] != "agent") {
			t.Errorf("list entry %v", m)
		}
	}
}

func TestAssistantAgentHandler_Create_NoPlaceIsAChatAgent(t *testing.T) {
	e := newAahEnv(t)
	d := aahData(t, e.do(e.admin, "POST", aahPath, aahBody(t, nil)), http.StatusCreated)
	if d["place"] != "chat" {
		t.Errorf("place %v, want chat", d["place"])
	}
	if v, has := d["account"]; !has || v != nil {
		t.Errorf("account %v (present %v), want null", v, has)
	}
	d = aahData(t, e.do(e.admin, "POST", aahPath, aahBody(t, map[string]any{"key": "blank", "place": ""})), http.StatusCreated)
	if d["place"] != "chat" {
		t.Errorf("an empty place gave %v, want chat", d["place"])
	}
	if a := aahData(t, e.do(e.admin, "GET", aahPath+"/assistant", ""), http.StatusOK); a["place"] != "chat" {
		t.Errorf("the built-in Assistant's place %v, want chat", a["place"])
	}
}

func TestAssistantAgentHandler_PlaceRefusals(t *testing.T) {
	e := newAahEnv(t)
	aahData(t, e.do(e.admin, "POST", aahPath, aahBody(t, nil)), http.StatusCreated)
	aahData(t, e.do(e.admin, "POST", aahPath, aahSessionBody(t, nil)), http.StatusCreated)

	type fieldPlace struct{ field, place string }
	for name, c := range map[string]struct {
		method, path, body string
		status             int
		code, key          string
		params             *fieldPlace
	}{
		"create with an unknown place": {"POST", aahPath, aahBody(t, map[string]any{"key": "far", "place": "moon"}), 400, CodeValidationError, "assistant_agent_place_invalid", nil},
		"update a chat agent's place":  {"PATCH", aahPath + "/explainer", `{"place":"session"}`, 400, CodeValidationError, "assistant_agent_place_fixed", nil},
		"update a session agent's place": {"PATCH", aahPath + "/implementer", `{"place":"chat"}`, 400, CodeValidationError,
			"assistant_agent_place_fixed", nil},
		"update the built-in's place": {"PATCH", aahPath + "/assistant", `{"place":"session"}`, 400, CodeValidationError, "assistant_agent_place_fixed", nil},
		"create a chat agent with an account": {"POST", aahPath, aahBody(t, map[string]any{"key": "c1", "account": "work"}), 400, CodeValidationError,
			"assistant_agent_field_place", &fieldPlace{"account", "chat"}},
		"create a chat agent with a permission mode": {"POST", aahPath, aahBody(t, map[string]any{"key": "c2", "permission_mode": "plan"}), 400, CodeValidationError,
			"assistant_agent_field_place", &fieldPlace{"permission_mode", "chat"}},
		"update a chat agent's account": {"PATCH", aahPath + "/explainer", `{"account":"work"}`, 400, CodeValidationError,
			"assistant_agent_field_place", &fieldPlace{"account", "chat"}},
		"update a chat agent's permission mode": {"PATCH", aahPath + "/explainer", `{"permission_mode":"plan"}`, 400, CodeValidationError,
			"assistant_agent_field_place", &fieldPlace{"permission_mode", "chat"}},
		"update the built-in's account": {"PATCH", aahPath + "/assistant", `{"account":"work"}`, 400, CodeValidationError,
			"assistant_agent_field_place", &fieldPlace{"account", "chat"}},
		"create a session agent with a rule": {"POST", aahPath, aahSessionBody(t, map[string]any{"key": "s1", "unattended_rule": "standard"}), 400, CodeValidationError,
			"assistant_agent_field_place", &fieldPlace{"unattended_rule", "session"}},
		"update a session agent's rule": {"PATCH", aahPath + "/implementer", `{"unattended_rule":"read_only"}`, 400, CodeValidationError,
			"assistant_agent_field_place", &fieldPlace{"unattended_rule", "session"}},
		"a session agent on a chat tool set": {"POST", aahPath, aahSessionBody(t, map[string]any{"key": "s2", "tool_set": "reader"}), 400, CodeValidationError,
			"assistant_agent_toolset_invalid", nil},
		"update a session agent's tool set": {"PATCH", aahPath + "/implementer", `{"tool_set":"reader"}`, 400, CodeValidationError,
			"assistant_agent_toolset_invalid", nil},
		"a chat agent on the agent tool set": {"POST", aahPath, aahBody(t, map[string]any{"key": "c3", "tool_set": "agent"}), 400, CodeValidationError,
			"assistant_agent_toolset_invalid", nil},
		"a session agent's instructions over its limit": {"POST", aahPath, aahSessionBody(t, map[string]any{
			"key": "s3", "instructions": strings.Repeat("a", assistant.MaxSessionAgentInstructionsBytes+1)}), 400, CodeValidationError,
			"assistant_agent_instructions_too_large", nil},
		"a bad permission mode": {"POST", aahPath, aahSessionBody(t, map[string]any{"key": "s4", "permission_mode": "yolo"}), 400, CodeValidationError,
			"assistant_agent_permission_mode_invalid", nil},
		"update to a bad permission mode": {"PATCH", aahPath + "/implementer", `{"permission_mode":"yolo"}`, 400, CodeValidationError,
			"assistant_agent_permission_mode_invalid", nil},
		"an account of 65 bytes": {"POST", aahPath, aahSessionBody(t, map[string]any{"key": "s5", "account": strings.Repeat("a", 65)}), 400, CodeValidationError,
			"assistant_agent_account_invalid", nil},
		"an account over two lines": {"POST", aahPath, aahSessionBody(t, map[string]any{"key": "s6", "account": "a\nb"}), 400, CodeValidationError,
			"assistant_agent_account_invalid", nil},
		"update to a two-line account": {"PATCH", aahPath + "/implementer", `{"account":"a\nb"}`, 400, CodeValidationError,
			"assistant_agent_account_invalid", nil},
	} {
		t.Run(name, func(t *testing.T) {
			w := e.do(e.admin, c.method, c.path, c.body)
			aahRefusal(t, w, c.status, c.code, c.key)
			if c.params != nil {
				if p := aahParams(t, w); p["field"] != c.params.field || p["place"] != c.params.place {
					t.Errorf("params %v, want field %s place %s", p, c.params.field, c.params.place)
				}
			}
		})
	}

	// None of the refusals changed the stored agents.
	got := aahData(t, e.do(e.admin, "GET", aahPath+"/implementer", ""), http.StatusOK)
	if got["place"] != "session" || got["account"] != "work" || got["permission_mode"] != "auto" || got["tool_set"] != "agent" {
		t.Errorf("a refused update changed the agent: %v", got)
	}
}

func TestAssistantAgentHandler_SessionAgent_Limits(t *testing.T) {
	e := newAahEnv(t)
	max := assistant.MaxSessionAgentInstructionsBytes
	aahData(t, e.do(e.admin, "POST", aahPath, aahSessionBody(t, map[string]any{"key": "exact", "instructions": strings.Repeat("a", max), "account": strings.Repeat("a", 64)})), http.StatusCreated)
	for _, mode := range assistant.PermissionModes {
		aahData(t, e.do(e.admin, "POST", aahPath, aahSessionBody(t, map[string]any{"key": "mode-" + strings.ToLower(mode), "permission_mode": mode})), http.StatusCreated)
	}
}

func TestAssistantAgentHandler_Update_SessionAgentRepeatsOff(t *testing.T) {
	e := newAahEnv(t)
	aahData(t, e.do(e.admin, "POST", aahPath, aahSessionBody(t, nil)), http.StatusCreated)

	d := aahData(t, e.do(e.admin, "PATCH", aahPath+"/implementer", `{"unattended_rule":"off","place":"session","tool_set":"agent"}`), http.StatusOK)
	if d["unattended_rule"] != "off" || d["place"] != "session" {
		t.Errorf("patched %v", d)
	}

	d = aahData(t, e.do(e.admin, "PATCH", aahPath+"/implementer", `{"account":"home","permission_mode":"plan","instructions":"Plan it."}`), http.StatusOK)
	if d["account"] != "home" || d["permission_mode"] != "plan" || d["instructions"] != "Plan it." {
		t.Errorf("patched %v", d)
	}
	d = aahData(t, e.do(e.admin, "PATCH", aahPath+"/implementer", `{"account":"","permission_mode":""}`), http.StatusOK)
	if v := d["account"]; v != nil {
		t.Errorf("account %v, want null", v)
	}
	if v := d["permission_mode"]; v != nil {
		t.Errorf("permission_mode %v, want null", v)
	}

	// A chat agent may repeat its own place and empty account.
	aahData(t, e.do(e.admin, "POST", aahPath, aahBody(t, nil)), http.StatusCreated)
	aahData(t, e.do(e.admin, "PATCH", aahPath+"/explainer", `{"place":"chat","account":"","permission_mode":""}`), http.StatusOK)
}

func TestAssistantAgentHandler_SessionAgent_HasNoChats(t *testing.T) {
	e := newAahEnv(t)
	aahData(t, e.do(e.admin, "POST", aahPath, aahSessionBody(t, nil)), http.StatusCreated)
	aahData(t, e.do(e.admin, "PATCH", aahPath+"/implementer", `{"tool_set":"agent","name":"Builder"}`), http.StatusOK)
	if stopped, _ := e.chats.counts(); stopped != 0 {
		t.Errorf("a session agent's update stopped the chats of %d agents", stopped)
	}
	if w := e.do(e.admin, "DELETE", aahPath+"/implementer", ""); w.Code != http.StatusNoContent {
		t.Fatalf("delete: %d %s", w.Code, w.Body)
	}
	if _, shut := e.chats.counts(); shut != 0 {
		t.Errorf("deleting a session agent closed the chats of %d agents", shut)
	}
}

func TestAssistantAgentHandler_Options_ListsPlaces(t *testing.T) {
	e := newAahEnv(t)
	o := aahData(t, e.do(e.admin, "GET", aahPath+"/options", ""), http.StatusOK)
	strs := func(field string) []string {
		var out []string
		for _, v := range o[field].([]any) {
			out = append(out, v.(string))
		}
		return out
	}
	if got := strs("places"); !slices.Equal(got, []string{"chat", "session"}) {
		t.Errorf("places %v", got)
	}
	if got := strs("session_tool_sets"); !slices.Equal(got, []string{"agent"}) {
		t.Errorf("session_tool_sets %v", got)
	}
	if got := strs("permission_modes"); len(got) != 7 || !slices.Equal(got, assistant.PermissionModes) {
		t.Errorf("permission_modes %v", got)
	}
	if o["session_instructions_max_bytes"] != float64(16384) {
		t.Errorf("session_instructions_max_bytes %v", o["session_instructions_max_bytes"])
	}
}

func TestAssistantAgentHandler_Create_SessionAgentNeedsInstructions(t *testing.T) {
	e := newAahEnv(t)
	for name, text := range map[string]string{"empty": "", "white space": "  \n "} {
		t.Run(name, func(t *testing.T) {
			aahRefusal(t, e.do(e.admin, "POST", aahPath, aahSessionBody(t, map[string]any{"instructions": text})),
				http.StatusBadRequest, CodeValidationError, "assistant_agent_instructions_required")
		})
	}
	// An absent field is empty too; a chat agent still takes empty instructions.
	aahRefusal(t, e.do(e.admin, "POST", aahPath, aahSessionBody(t, map[string]any{"instructions": nil})),
		http.StatusBadRequest, CodeValidationError, "assistant_agent_instructions_required")
	aahData(t, e.do(e.admin, "POST", aahPath, aahBody(t, map[string]any{"instructions": ""})), http.StatusCreated)
}

func TestAssistantAgentHandler_Update_SessionAgentNeedsInstructions(t *testing.T) {
	e := newAahEnv(t)
	aahData(t, e.do(e.admin, "POST", aahPath, aahSessionBody(t, nil)), http.StatusCreated)
	aahData(t, e.do(e.admin, "POST", aahPath, aahBody(t, nil)), http.StatusCreated)

	for _, body := range []string{`{"instructions":""}`, `{"instructions":" \n"}`} {
		aahRefusal(t, e.do(e.admin, "PATCH", aahPath+"/implementer", body), http.StatusBadRequest, CodeValidationError, "assistant_agent_instructions_required")
	}
	if got := aahData(t, e.do(e.admin, "GET", aahPath+"/implementer", ""), http.StatusOK); got["instructions"] != "Build it." {
		t.Errorf("a refused patch changed the instructions: %v", got["instructions"])
	}
	// A patch without instructions leaves them alone, and a chat agent may clear its own.
	aahData(t, e.do(e.admin, "PATCH", aahPath+"/implementer", `{"name":"Builder"}`), http.StatusOK)
	d := aahData(t, e.do(e.admin, "PATCH", aahPath+"/explainer", `{"instructions":""}`), http.StatusOK)
	if d["instructions"] != "" {
		t.Errorf("chat instructions %v, want empty", d["instructions"])
	}
}
