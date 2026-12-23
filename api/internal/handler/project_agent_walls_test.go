package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

// A project's four "needs a person" switches, read and set through its routes.

// wallsOf is agent_walls as the response has it, key for key.
func wallsOf(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s, want 200", w.Code, w.Body.String())
	}
	var resp struct {
		Data struct {
			AgentWalls map[string]any `json:"agent_walls"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	return resp.Data.AgentWalls
}

func TestUpdateProject_AgentWalls(t *testing.T) {
	const pattern, path = "/projects/{projectKey}", "/projects/TEST"
	setup := func(t *testing.T) (f *agentProjectFakes, patch func(caller *model.AuthInfo, body string) *httptest.ResponseRecorder, get func() map[string]any) {
		f = newAgentProjectFakes(t)
		h := NewProjectHandler(f.svc, "")
		patch = func(caller *model.AuthInfo, body string) *httptest.ResponseRecorder {
			return serveAs(caller, h.Update, http.MethodPatch, pattern, path, body)
		}
		get = func() map[string]any {
			return wallsOf(t, serveAs(f.owner, h.Get, http.MethodGet, pattern, path, ""))
		}
		return f, patch, get
	}
	walls := func(off ...string) map[string]any {
		m := map[string]any{"merge": true, "push": true, "done": true, "delete": true}
		for _, k := range off {
			m[k] = false
		}
		return m
	}
	check := func(t *testing.T, what string, got, want map[string]any) {
		t.Helper()
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: agent_walls = %v, want %v", what, got, want)
		}
	}

	t.Run("a member can't change them", func(t *testing.T) {
		f, patch, get := setup(t)
		member := &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleUser, Kind: model.UserKindPerson}
		f.addMember(t, member.UserID, model.ProjectRoleMember)
		if w := patch(member, `{"agent_walls":{"push":false}}`); w.Code != http.StatusForbidden {
			t.Errorf("status %d: %s, want 403", w.Code, w.Body.String())
		}
		check(t, "after the refusal", get(), walls())
	})

	t.Run("a partial change leaves the others", func(t *testing.T) {
		for _, key := range []string{"merge", "push", "done", "delete"} {
			f, patch, get := setup(t)
			check(t, "at first", get(), walls())
			check(t, key+" off", wallsOf(t, patch(f.owner, `{"agent_walls":{"`+key+`":false}}`)), walls(key))
			check(t, key+" off, read back", get(), walls(key))
			check(t, key+" back on", wallsOf(t, patch(f.owner, `{"agent_walls":{"`+key+`":true}}`)), walls())
		}
	})

	t.Run("a change without the key, or with nothing in it, changes none", func(t *testing.T) {
		f, patch, get := setup(t)
		patch(f.owner, `{"agent_walls":{"merge":false,"done":false}}`)
		for _, body := range []string{`{"name":"Renamed"}`, `{"agent_walls":null}`, `{"agent_walls":{}}`, `{"agent_walls":{"push":null}}`} {
			check(t, body, wallsOf(t, patch(f.owner, body)), walls("merge", "done"))
		}
		check(t, "read back", get(), walls("merge", "done"))
	})

	t.Run("a switch that isn't true or false is refused", func(t *testing.T) {
		f, patch, get := setup(t)
		if w := patch(f.owner, `{"agent_walls":{"push":"no"}}`); w.Code != http.StatusBadRequest {
			t.Errorf("status %d: %s, want 400", w.Code, w.Body.String())
		}
		check(t, "after the refusal", get(), walls())
	})
}
