package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/service"
)

// fakeLoomWorkspace stands in for the service's three methods.
type fakeLoomWorkspace struct {
	state *service.LoomRepoState
	err   error

	calls  []string
	slug   string
	repoID uuid.UUID
	info   *model.AuthInfo
	target string
}

func (f *fakeLoomWorkspace) record(call string, info *model.AuthInfo, slug string, repoID uuid.UUID) {
	f.calls = append(f.calls, call)
	f.info, f.slug, f.repoID = info, slug, repoID
}

func (f *fakeLoomWorkspace) State(_ context.Context, info *model.AuthInfo, slug string, repoID uuid.UUID) (*service.LoomRepoState, error) {
	f.record("state", info, slug, repoID)
	return f.state, f.err
}

func (f *fakeLoomWorkspace) RequestSetup(_ context.Context, info *model.AuthInfo, slug string, repoID uuid.UUID) (*service.LoomRepoState, error) {
	f.record("setup", info, slug, repoID)
	return f.state, f.err
}

// MoveOrigin validates the target the way the service does: only weaver and
// github pass, so a missing or non-string target (passed on as "") is refused.
func (f *fakeLoomWorkspace) MoveOrigin(_ context.Context, info *model.AuthInfo, slug string, repoID uuid.UUID, target string) (*service.LoomRepoState, error) {
	f.record("origin", info, slug, repoID)
	f.target = target
	if target != "weaver" && target != "github" {
		return nil, model.NewKeyedError(model.ErrValidation, "loom_origin_target_invalid", "the target must be weaver or github", nil)
	}
	return f.state, f.err
}

const lwRepoID = "0f8fad5b-d9cb-469f-a165-70867728950e"

func lwServe(f *fakeLoomWorkspace, method, path, body string, info *model.AuthInfo) *httptest.ResponseRecorder {
	h := NewLoomWorkspaceHandler(f)
	r := chi.NewRouter()
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			if info != nil {
				req = req.WithContext(model.ContextWithAuthInfo(req.Context(), info))
			}
			next.ServeHTTP(w, req)
		})
	})
	r.Route("/namespaces/{slug}/repositories/{repoId}", func(r chi.Router) {
		r.Get("/loom", h.State)
		r.Post("/loom/setup", h.Setup)
		r.Put("/loom/origin", h.MoveOrigin)
	})
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(method, "/namespaces/acme/repositories/"+path, bytes.NewBufferString(body)))
	return w
}

func lwStrPtr(s string) *string { return &s }

func lwBody(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var got map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode: %v (%s)", err, w.Body.String())
	}
	return got
}

func TestLoomWorkspaceHandler_State(t *testing.T) {
	owner := &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleUser}

	t.Run("a repository with a workspace", func(t *testing.T) {
		f := &fakeLoomWorkspace{state: &service.LoomRepoState{Workspace: lwStrPtr("weaver"), Origin: lwStrPtr("github")}}
		w := lwServe(f, http.MethodGet, lwRepoID+"/loom", "", owner)
		if w.Code != http.StatusOK {
			t.Fatalf("status %d: %s", w.Code, w.Body.String())
		}
		want := `{"data":{"workspace":"weaver","origin":"github","setup":{"state":null,"error":null,"detail":null,"at":null},"warning":""}}`
		if got := bytes.TrimSpace(w.Body.Bytes()); string(got) != want {
			t.Fatalf("body\n got %s\nwant %s", got, want)
		}
		if f.slug != "acme" || f.repoID.String() != lwRepoID || f.info != owner {
			t.Fatalf("service got slug %q repo %s info %v", f.slug, f.repoID, f.info)
		}
	})

	t.Run("a failed set-up", func(t *testing.T) {
		at := time.Date(2026, 12, 16, 14, 30, 0, 0, time.FixedZone("x", 2*3600))
		f := &fakeLoomWorkspace{state: &service.LoomRepoState{Setup: service.LoomSetupView{
			State: lwStrPtr("failed"), Error: lwStrPtr("loom_unreachable"), Detail: lwStrPtr("connection refused"), At: &at,
		}}}
		w := lwServe(f, http.MethodGet, lwRepoID+"/loom", "", owner)
		var data struct {
			Setup map[string]any `json:"setup"`
		}
		srData(t, w, &data)
		want := map[string]any{"state": "failed", "error": "loom_unreachable", "detail": "connection refused", "at": "2026-12-16T12:30:00Z"}
		for k, v := range want {
			if data.Setup[k] != v {
				t.Errorf("setup.%s = %v, want %v (%s)", k, data.Setup[k], v, w.Body.String())
			}
		}
	})

	t.Run("no workspace", func(t *testing.T) {
		f := &fakeLoomWorkspace{state: &service.LoomRepoState{}}
		w := lwServe(f, http.MethodGet, lwRepoID+"/loom", "", owner)
		var data map[string]any
		srData(t, w, &data)
		if v, ok := data["workspace"]; !ok || v != nil {
			t.Errorf("workspace = %v (present %v), want null", v, ok)
		}
		if v, ok := data["origin"]; !ok || v != nil {
			t.Errorf("origin = %v (present %v), want null", v, ok)
		}
	})

	t.Run("no caller", func(t *testing.T) {
		f := &fakeLoomWorkspace{state: &service.LoomRepoState{}}
		w := lwServe(f, http.MethodGet, lwRepoID+"/loom", "", nil)
		if w.Code != http.StatusUnauthorized || len(f.calls) != 0 {
			t.Fatalf("status %d, calls %v", w.Code, f.calls)
		}
	})
}

func TestLoomWorkspaceHandler_Setup(t *testing.T) {
	owner := &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleUser}
	f := &fakeLoomWorkspace{state: &service.LoomRepoState{Setup: service.LoomSetupView{State: lwStrPtr("pending")}}}
	w := lwServe(f, http.MethodPost, lwRepoID+"/loom/setup", "", owner)
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	var data struct {
		Setup struct {
			State string `json:"state"`
		} `json:"setup"`
	}
	srData(t, w, &data)
	if data.Setup.State != "pending" {
		t.Fatalf("setup.state = %q: %s", data.Setup.State, w.Body.String())
	}
	if len(f.calls) != 1 || f.calls[0] != "setup" || f.repoID.String() != lwRepoID || f.slug != "acme" {
		t.Fatalf("calls %v repo %s slug %s", f.calls, f.repoID, f.slug)
	}
}

func TestLoomWorkspaceHandler_MoveOrigin(t *testing.T) {
	owner := &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleUser}

	t.Run("the target reaches the service", func(t *testing.T) {
		f := &fakeLoomWorkspace{state: &service.LoomRepoState{
			Workspace: lwStrPtr("weaver"), Origin: lwStrPtr("weaver"), Warning: "loom is mid-fetch",
		}}
		w := lwServe(f, http.MethodPut, lwRepoID+"/loom/origin", `{"target":"weaver"}`, owner)
		if w.Code != http.StatusOK {
			t.Fatalf("status %d: %s", w.Code, w.Body.String())
		}
		if f.target != "weaver" || f.repoID.String() != lwRepoID || f.slug != "acme" {
			t.Fatalf("service got target %q repo %s slug %s", f.target, f.repoID, f.slug)
		}
		var data map[string]any
		srData(t, w, &data)
		if data["origin"] != "weaver" || data["warning"] != "loom is mid-fetch" {
			t.Fatalf("answer %s", w.Body.String())
		}
	})

	for name, body := range map[string]string{
		"a number":     `{"target": 42}`,
		"a missing":    `{}`,
		"a null":       `{"target": null}`,
		"a bare array": `{"target": ["weaver"]}`,
	} {
		t.Run("target is "+name, func(t *testing.T) {
			f := &fakeLoomWorkspace{state: &service.LoomRepoState{}}
			w := lwServe(f, http.MethodPut, lwRepoID+"/loom/origin", body, owner)
			if w.Code != http.StatusBadRequest || ashErrorKey(t, w) != "loom_origin_target_invalid" {
				t.Fatalf("status %d: %s", w.Code, w.Body.String())
			}
			if f.target != "" {
				t.Fatalf("service got target %q, want the empty string", f.target)
			}
		})
	}

	t.Run("a body that is not JSON", func(t *testing.T) {
		f := &fakeLoomWorkspace{state: &service.LoomRepoState{}}
		w := lwServe(f, http.MethodPut, lwRepoID+"/loom/origin", `not json`, owner)
		if w.Code != http.StatusBadRequest || len(f.calls) != 0 {
			t.Fatalf("status %d calls %v: %s", w.Code, f.calls, w.Body.String())
		}
	})
}

func TestLoomWorkspaceHandler_Errors(t *testing.T) {
	owner := &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleUser}
	cases := []struct {
		key      string
		sentinel error
		status   int
		code     string
	}{
		{"loom_workspace_setup_unsupported", model.ErrUnavailable, http.StatusServiceUnavailable, CodeUnavailable},
		{"loom_origin_unconfirmed", model.ErrUnavailable, http.StatusServiceUnavailable, CodeUnavailable},
		{"loom_agent_no_repo_access", model.ErrConflict, http.StatusConflict, CodeConflict},
		{"loom_repo_not_synced", model.ErrConflict, http.StatusConflict, CodeConflict},
		{"loom_setup_has_workspace", model.ErrConflict, http.StatusConflict, CodeConflict},
		{"loom_hosting_off", model.ErrConflict, http.StatusConflict, CodeConflict},
		{"loom_origin_target_invalid", model.ErrValidation, http.StatusBadRequest, CodeValidationError},
		{"loom_not_configured", model.ErrUnavailable, http.StatusServiceUnavailable, CodeUnavailable},
		{"loom_unreachable", model.ErrUnavailable, http.StatusServiceUnavailable, CodeUnavailable},
		{"loom_rejected", model.ErrConflict, http.StatusConflict, CodeConflict},
	}
	routes := []struct{ method, path, body string }{
		{http.MethodGet, "/loom", ""},
		{http.MethodPost, "/loom/setup", ""},
		{http.MethodPut, "/loom/origin", `{"target":"github"}`},
	}
	for _, c := range cases {
		for _, rt := range routes {
			t.Run(c.key+" "+rt.method+rt.path, func(t *testing.T) {
				f := &fakeLoomWorkspace{err: model.NewKeyedError(c.sentinel, c.key, "message", nil)}
				w := lwServe(f, rt.method, lwRepoID+rt.path, rt.body, owner)
				if w.Code != c.status {
					t.Fatalf("status %d, want %d: %s", w.Code, c.status, w.Body.String())
				}
				e, _ := lwBody(t, w)["error"].(map[string]any)
				if e["code"] != c.code || e["error_key"] != c.key {
					t.Fatalf("error %v, want code %s key %s", e, c.code, c.key)
				}
			})
		}
	}

	t.Run("not found", func(t *testing.T) {
		f := &fakeLoomWorkspace{err: model.ErrNotFound}
		if w := lwServe(f, http.MethodGet, lwRepoID+"/loom", "", owner); w.Code != http.StatusNotFound {
			t.Fatalf("status %d", w.Code)
		}
	})

	// What a plain namespace member meets: the service's bare ErrForbidden,
	// which takes a different branch from a keyed error.
	for _, rt := range routes {
		t.Run("a member is refused "+rt.method+rt.path, func(t *testing.T) {
			f := &fakeLoomWorkspace{err: model.ErrForbidden}
			w := lwServe(f, rt.method, lwRepoID+rt.path, rt.body, owner)
			if w.Code != http.StatusForbidden {
				t.Fatalf("status %d, want 403: %s", w.Code, w.Body.String())
			}
			e, _ := lwBody(t, w)["error"].(map[string]any)
			if e["code"] != CodeForbidden || e["message"] != "insufficient permissions" {
				t.Fatalf("error %v, want code %s and \"insufficient permissions\"", e, CodeForbidden)
			}
		})
	}

	t.Run("an unexpected error is a 500 that leaks nothing", func(t *testing.T) {
		f := &fakeLoomWorkspace{err: context.DeadlineExceeded}
		w := lwServe(f, http.MethodGet, lwRepoID+"/loom", "", owner)
		if w.Code != http.StatusInternalServerError || bytes.Contains(w.Body.Bytes(), []byte("deadline")) {
			t.Fatalf("status %d: %s", w.Code, w.Body.String())
		}
	})

	for _, rt := range routes {
		t.Run("a repository ID that is not a UUID "+rt.method+rt.path, func(t *testing.T) {
			f := &fakeLoomWorkspace{state: &service.LoomRepoState{}}
			w := lwServe(f, rt.method, "not-a-uuid"+rt.path, rt.body, owner)
			if w.Code != http.StatusBadRequest || len(f.calls) != 0 {
				t.Fatalf("status %d calls %v: %s", w.Code, f.calls, w.Body.String())
			}
		})
	}
}
