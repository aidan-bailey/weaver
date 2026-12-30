package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/aidan-bailey/weaver/internal/model"
)

// nameRequest sends body to handle as info, with the path parameters params,
// and returns the answer's status and decoded body.
func nameRequest(t *testing.T, handle http.HandlerFunc, info *model.AuthInfo, params map[string]string, body string) (int, map[string]any) {
	t.Helper()
	rctx := chi.NewRouteContext()
	for k, v := range params {
		rctx.URLParams.Add(k, v)
	}
	req := httptest.NewRequest(http.MethodPost, "/", bytes.NewBufferString(body))
	ctx := context.WithValue(req.Context(), chi.RouteCtxKey, rctx)
	w := httptest.NewRecorder()
	handle(w, req.WithContext(model.ContextWithAuthInfo(ctx, info)))
	var resp map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decoding %q: %v", w.Body.String(), err)
	}
	return w.Code, resp
}

// TestNameTaken_AnswersAConflictThatNamesIt creates two of each thing whose
// name is unique in its scope, then creates a third with the first one's name
// and renames the second to it. Both answer 409 with the key and the name the
// web app shows, not a 500.
func TestNameTaken_AnswersAConflictThatNamesIt(t *testing.T) {
	queues, queueInfo, queueProject := queueTestSetup(t)
	categories, categoryInfo, categoryProject, queueID := categoryTestSetup(t)
	teams, teamInfo, teamProject := teamTestSetup(t)
	lists, listInfo, listProject, userID := escalationTestSetup(t)
	levels := `,"levels":[{"threshold_pct":75,"user_ids":["` + userID.String() + `"]}]`

	tests := []struct {
		what           string
		create, update http.HandlerFunc
		info           *model.AuthInfo
		params         map[string]string
		idParam        string
		rest           string // the body's fields besides the name
	}{
		{"queue", queues.Create, queues.Update, queueInfo,
			map[string]string{"projectKey": queueProject}, "queueId", `,"queue_type":"support"`},
		{"queue category", categories.CreateCategory, categories.UpdateCategory, categoryInfo,
			map[string]string{"projectKey": categoryProject, "queueId": queueID}, "categoryId", ``},
		{"team", teams.Create, teams.Update, teamInfo,
			map[string]string{"projectKey": teamProject}, "teamId", ``},
		{"escalation list", lists.Create, lists.Update, listInfo,
			map[string]string{"projectKey": listProject}, "listId", levels},
	}
	for _, tt := range tests {
		t.Run(tt.what, func(t *testing.T) {
			body := func(name string) string { return `{"name":"` + name + `"` + tt.rest + `}` }
			create := func(name string) string {
				t.Helper()
				code, resp := nameRequest(t, tt.create, tt.info, tt.params, body(name))
				if code != http.StatusCreated {
					t.Fatalf("creating %q = %d %v, want 201", name, code, resp)
				}
				return resp["data"].(map[string]any)["id"].(string)
			}
			create("First")
			second := create("Second")

			assertTaken := func(what string, code int, resp map[string]any) {
				t.Helper()
				e, _ := resp["error"].(map[string]any)
				params, _ := e["params"].(map[string]any)
				if code != http.StatusConflict || e["error_key"] != "name_taken" || params["name"] != "First" {
					t.Errorf("%s = %d %v, want 409 with error_key name_taken and the name", what, code, resp)
				}
			}
			// The name is trimmed before it is compared and named.
			code, resp := nameRequest(t, tt.create, tt.info, tt.params, body(" First "))
			assertTaken("creating a second First", code, resp)

			params := map[string]string{tt.idParam: second}
			for k, v := range tt.params {
				params[k] = v
			}
			code, resp = nameRequest(t, tt.update, tt.info, params, body("First"))
			assertTaken("renaming Second to First", code, resp)
		})
	}
}
