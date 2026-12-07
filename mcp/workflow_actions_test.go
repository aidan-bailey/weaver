package main

import (
	"context"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/mark3labs/mcp-go/mcp"
)

const (
	testWorkflowID = "0198f1a0-aaaa-7000-8000-000000000001"
	testTransOne   = "0198f1a0-bbbb-7000-8000-000000000001"
	testTransTwo   = "0198f1a0-bbbb-7000-8000-000000000002"
	testActionID   = "0198f1a0-cccc-7000-8000-000000000001"
)

const testOptionsJSON = `{"action_types":[` +
	`{"type":"start_session","session_policies":["new","reuse_or_new"],"prompt_required":true},` +
	`{"type":"prompt_session","session_policies":["reuse","reuse_or_new"],"prompt_required":true},` +
	`{"type":"end_session","session_policies":["end"],"prompt_required":false}],` +
	`"context_fields":["title","description","comments","repositories","relations","labels","sub_items"],` +
	`"placeholders":["title","display_id","from_status","to_status"],"prompt_max_length":20000}`

func workflowJSON(projectID string) string {
	project := ""
	if projectID != "" {
		project = `"project_id":"` + projectID + `",`
	}
	return `{"id":"` + testWorkflowID + `",` + project + `"name":"Engineering","is_default":true,` +
		`"statuses":[` +
		`{"id":"s1","name":"open","display_name":"Open","category":"todo","position":0},` +
		`{"id":"s2","name":"doing","display_name":"Doing","category":"in_progress","position":1},` +
		`{"id":"s3","name":"done","display_name":"Done","category":"done","position":2}],` +
		`"transitions":[` +
		`{"id":"` + testTransOne + `","from_status":"open","to_status":"doing"},` +
		`{"id":"` + testTransTwo + `","from_status":"doing","to_status":"done","name":"Finish"}]}`
}

func actionJSON(id, prompt string, position int) string {
	return `{"id":"` + id + `","transition_id":"` + testTransOne + `","action_type":"start_session",` +
		`"prompt":` + jsonString(prompt) + `,"context_fields":["title","comments"],` +
		`"session_policy":"reuse_or_new","post_output_as_comment":true,"enabled":true,"position":` +
		strconv.Itoa(position) + `}`
}

func jsonString(s string) string {
	var sb strings.Builder
	sb.WriteByte('"')
	for _, r := range s {
		switch r {
		case '\n':
			sb.WriteString(`\n`)
		case '"':
			sb.WriteString(`\"`)
		case '\\':
			sb.WriteString(`\\`)
		default:
			sb.WriteRune(r)
		}
	}
	sb.WriteByte('"')
	return sb.String()
}

func serveJSON(w http.ResponseWriter, data string) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"data":` + data + `}`))
}

// workflowServer serves a workflow, its transitions' actions and the options,
// and counts the calls to every actions route.
type workflowServer struct {
	*httptest.Server
	actionCalls int
}

func newWorkflowServer(t *testing.T, workflow, firstActions string) *workflowServer {
	t.Helper()
	ws := &workflowServer{}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/admin/workflows/transition-action-options", func(w http.ResponseWriter, r *http.Request) {
		serveJSON(w, testOptionsJSON)
	})
	mux.HandleFunc("/api/v1/admin/workflows/"+testWorkflowID, func(w http.ResponseWriter, r *http.Request) {
		serveJSON(w, workflow)
	})
	mux.HandleFunc("/api/v1/admin/workflows/"+testWorkflowID+"/transitions/"+testTransOne+"/actions", func(w http.ResponseWriter, r *http.Request) {
		ws.actionCalls++
		serveJSON(w, firstActions)
	})
	mux.HandleFunc("/api/v1/admin/workflows/"+testWorkflowID+"/transitions/"+testTransTwo+"/actions", func(w http.ResponseWriter, r *http.Request) {
		ws.actionCalls++
		serveJSON(w, `[]`)
	})
	ws.Server = httptest.NewServer(mux)
	t.Cleanup(ws.Close)
	useServerURL(t, ws.URL)
	return ws
}

func TestListWorkflows(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/admin/workflows", func(w http.ResponseWriter, r *http.Request) {
		serveJSON(w, `[`+
			`{"id":"wf-1","name":"Engineering","is_default":true,"statuses":[{"id":"s1","name":"open","display_name":"Open","category":"todo","position":0}]},`+
			`{"id":"wf-2","name":"Support","is_default":false,"statuses":[{"id":"s2","name":"done","display_name":"Done","category":"done","position":0}]}]`)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	useServerURL(t, srv.URL)

	result, err := handleListWorkflows(t.Context(), toolRequest(nil))
	if err != nil || result.IsError {
		t.Fatalf("handleListWorkflows: err=%v result=%s", err, resultText(t, result))
	}
	text := resultText(t, result)
	for _, want := range []string{"Engineering", "wf-1", "(default)", "Support", "wf-2", "Open (open, todo)", "Done (done, done)"} {
		if !strings.Contains(text, want) {
			t.Errorf("text missing %q:\n%s", want, text)
		}
	}
	if strings.Count(text, "(default)") != 1 {
		t.Errorf("want one (default) marker:\n%s", text)
	}
}

func TestGetWorkflow(t *testing.T) {
	ws := newWorkflowServer(t, workflowJSON(""), `[`+actionJSON(testActionID, "Work on {{display_id}}", 0)+`]`)

	result, err := handleGetWorkflow(t.Context(), toolRequest(map[string]any{"workflow_id": testWorkflowID}))
	if err != nil || result.IsError {
		t.Fatalf("handleGetWorkflow: err=%v result=%s", err, resultText(t, result))
	}
	text := resultText(t, result)
	for _, want := range []string{
		testTransOne, "Open (open) → Doing (doing)",
		testActionID, "start_session", "reuse_or_new", "enabled", "title, comments", "Work on {{display_id}}",
		"No actions",
		"## Rules",
		"start_session: new, reuse_or_new",
		"end_session: end (prompt optional)",
		"Context fields: title, description, comments, repositories, relations, labels, sub_items",
		"title, display_id, from_status, to_status",
		"20000 characters",
		`{{name}} inserts a placeholder; \{{ and \}} write a literal {{ and }}`,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("text missing %q:\n%s", want, text)
		}
	}
	// "No actions" belongs under the second transition, after the first's action.
	if strings.Index(text, "No actions") < strings.Index(text, testActionID) {
		t.Errorf("No actions should come after the first transition's action:\n%s", text)
	}
	if strings.Count(text, "No actions") != 1 {
		t.Errorf("want No actions once:\n%s", text)
	}
	if ws.actionCalls != 2 {
		t.Errorf("actions calls = %d, want 2", ws.actionCalls)
	}
}

func TestGetWorkflow_PromptWithBackticks(t *testing.T) {
	prompt := "Run:\n```\nmake test\n```"
	newWorkflowServer(t, workflowJSON(""), `[`+actionJSON(testActionID, prompt, 0)+`]`)

	result, err := handleGetWorkflow(t.Context(), toolRequest(map[string]any{"workflow_id": testWorkflowID}))
	if err != nil || result.IsError {
		t.Fatalf("handleGetWorkflow: err=%v result=%s", err, resultText(t, result))
	}
	text := resultText(t, result)
	want := "````\n" + prompt + "\n````"
	if !strings.Contains(text, want) {
		t.Errorf("prompt is not inside a four-backtick fence:\n%s", text)
	}
}

func TestGetWorkflow_PromptWithLongBacktickRunGrowsFence(t *testing.T) {
	prompt := "Run:\n`````\nmake test\n`````"
	newWorkflowServer(t, workflowJSON(""), `[`+actionJSON(testActionID, prompt, 0)+`]`)

	result, err := handleGetWorkflow(t.Context(), toolRequest(map[string]any{"workflow_id": testWorkflowID}))
	if err != nil || result.IsError {
		t.Fatalf("handleGetWorkflow: err=%v result=%s", err, resultText(t, result))
	}
	text := resultText(t, result)
	want := "``````\n" + prompt + "\n``````"
	if !strings.Contains(text, want) {
		t.Errorf("prompt is not inside a six-backtick fence with its five-backtick run intact:\n%s", text)
	}
}

func TestGetWorkflow_ProjectWorkflow(t *testing.T) {
	ws := newWorkflowServer(t, workflowJSON("0198f1a0-dddd-7000-8000-000000000001"), `[]`)

	result, err := handleGetWorkflow(t.Context(), toolRequest(map[string]any{"workflow_id": testWorkflowID}))
	if err != nil || result.IsError {
		t.Fatalf("handleGetWorkflow: err=%v result=%s", err, resultText(t, result))
	}
	text := resultText(t, result)
	for _, want := range []string{"project workflow", "actions can't attach"} {
		if !strings.Contains(text, want) {
			t.Errorf("text missing %q:\n%s", want, text)
		}
	}
	if ws.actionCalls != 0 {
		t.Errorf("actions calls = %d, want 0", ws.actionCalls)
	}
}

func TestListTransitionActions(t *testing.T) {
	second := strings.Replace(actionJSON("0198f1a0-cccc-7000-8000-000000000002", "Second prompt", 1), `"start_session"`, `"prompt_session"`, 1)
	newWorkflowServer(t, workflowJSON(""), `[`+actionJSON(testActionID, "First prompt", 0)+`,`+second+`]`)

	args := map[string]any{"workflow_id": testWorkflowID, "transition_id": testTransOne}
	result, err := handleListTransitionActions(t.Context(), toolRequest(args))
	if err != nil || result.IsError {
		t.Fatalf("handleListTransitionActions: err=%v result=%s", err, resultText(t, result))
	}
	text := resultText(t, result)
	first, next := strings.Index(text, "First prompt"), strings.Index(text, "Second prompt")
	if first < 0 || next < 0 || first > next {
		t.Errorf("want both full prompts in position order:\n%s", text)
	}
	if strings.Contains(text, "No actions") {
		t.Errorf("unexpected No actions:\n%s", text)
	}

	args["transition_id"] = testTransTwo
	result, err = handleListTransitionActions(t.Context(), toolRequest(args))
	if err != nil || result.IsError {
		t.Fatalf("handleListTransitionActions (empty): err=%v", err)
	}
	if !strings.Contains(resultText(t, result), "No actions") {
		t.Errorf("empty list should say No actions: %s", resultText(t, result))
	}
}

func TestToolError_KeepsErrorKey(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error":{"code":"NOT_FOUND","error_key":"transition_not_found","message":"transition not found in this workflow"}}`))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	useServerURL(t, srv.URL)

	args := map[string]any{"workflow_id": testWorkflowID, "transition_id": testTransOne}
	result, err := handleListTransitionActions(t.Context(), toolRequest(args))
	if err != nil {
		t.Fatalf("handler error: %v", err)
	}
	if !result.IsError {
		t.Fatal("want an error result")
	}
	text := resultText(t, result)
	for _, want := range []string{"transition_not_found", "HTTP 404"} {
		if !strings.Contains(text, want) {
			t.Errorf("text missing %q: %s", want, text)
		}
	}
}

func TestToolError_KeyedParamsSorted(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":{"code":"VALIDATION","error_key":"prompt_too_long","message":"prompt too long","params":{"max":"20000","field":"prompt"}}}`))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	useServerURL(t, srv.URL)

	client, err := getClient()
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.ListTransitionActions(testWorkflowID, testTransOne)
	want := "prompt too long (HTTP 400, error_key prompt_too_long, field=prompt, max=20000)"
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("error = %v, want it to contain %q", err, want)
	}
}

func TestToolError_WithoutKeyUnchanged(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"error":{"code":"INTERNAL","message":"boom"}}`))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	useServerURL(t, srv.URL)

	args := map[string]any{"workflow_id": testWorkflowID, "transition_id": testTransOne}
	result, err := handleListTransitionActions(t.Context(), toolRequest(args))
	if err != nil {
		t.Fatalf("handler error: %v", err)
	}
	text := resultText(t, result)
	if !strings.Contains(text, "boom (HTTP 500)") || strings.Contains(text, "error_key") {
		t.Errorf("text = %s", text)
	}
}

func TestTransitionActionsPath_EscapesIDs(t *testing.T) {
	got := transitionActionsPath("a/b", "c d")
	want := "/api/v1/admin/workflows/a%2Fb/transitions/c%20d/actions"
	if got != want {
		t.Errorf("path = %q, want %q", got, want)
	}
}

// recordedRequest is what a write-tool test's server received.
type recordedRequest struct {
	method string
	path   string
	body   map[string]any
	calls  int
}

// newRecordingServer answers every request with status and body (none when
// body is empty) and records the last request's method, path and JSON body.
func newRecordingServer(t *testing.T, status int, body string) *recordedRequest {
	t.Helper()
	rec := &recordedRequest{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec.calls++
		rec.method = r.Method
		rec.path = r.URL.Path
		rec.body = nil
		raw, _ := io.ReadAll(r.Body)
		if len(raw) > 0 {
			if err := json.Unmarshal(raw, &rec.body); err != nil {
				t.Errorf("request body is not JSON: %v\n%s", err, raw)
			}
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		if body != "" {
			_, _ = w.Write([]byte(body))
		}
	}))
	t.Cleanup(srv.Close)
	useServerURL(t, srv.URL)
	return rec
}

func assertBody(t *testing.T, got map[string]any, want string) {
	t.Helper()
	var wantMap map[string]any
	if err := json.Unmarshal([]byte(want), &wantMap); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, wantMap) {
		t.Errorf("body = %v, want %s", got, want)
	}
}

func TestCreateTransitionAction(t *testing.T) {
	created := `{"id":"` + testActionID + `","transition_id":"` + testTransOne + `","action_type":"prompt_session",` +
		`"prompt":"Review {{display_id}}","context_fields":["comments"],"session_policy":"reuse_or_new",` +
		`"post_output_as_comment":false,"enabled":true,"position":0}`
	rec := newRecordingServer(t, http.StatusCreated, `{"data":`+created+`}`)

	result, err := handleCreateTransitionAction(t.Context(), toolRequest(map[string]any{
		"workflow_id":    testWorkflowID,
		"transition_id":  testTransOne,
		"action_type":    "prompt_session",
		"prompt":         "Review {{display_id}}",
		"context_fields": []any{"comments"},
	}))
	if err != nil || result.IsError {
		t.Fatalf("handleCreateTransitionAction: err=%v result=%s", err, resultText(t, result))
	}
	if rec.method != "POST" || rec.path != "/api/v1/admin/workflows/"+testWorkflowID+"/transitions/"+testTransOne+"/actions" {
		t.Errorf("request = %s %s", rec.method, rec.path)
	}
	assertBody(t, rec.body, `{"action_type":"prompt_session","prompt":"Review {{display_id}}","context_fields":["comments"]}`)
	text := resultText(t, result)
	for _, want := range []string{testActionID, "prompt_session"} {
		if !strings.Contains(text, want) {
			t.Errorf("text missing %q:\n%s", want, text)
		}
	}
}

func TestCreateTransitionAction_SendsOnlyGivenKeys(t *testing.T) {
	rec := newRecordingServer(t, http.StatusCreated, `{"data":`+actionJSON(testActionID, "x", 0)+`}`)

	result, err := handleCreateTransitionAction(t.Context(), toolRequest(map[string]any{
		"workflow_id": testWorkflowID, "transition_id": testTransOne,
		"action_type": "end_session", "session_policy": "end",
		"post_output_as_comment": false, "enabled": false,
	}))
	if err != nil || result.IsError {
		t.Fatalf("handleCreateTransitionAction: err=%v result=%s", err, resultText(t, result))
	}
	assertBody(t, rec.body, `{"action_type":"end_session","session_policy":"end","post_output_as_comment":false,"enabled":false}`)
}

func TestCreateTransitionAction_KeyedError(t *testing.T) {
	newRecordingServer(t, http.StatusBadRequest,
		`{"error":{"code":"VALIDATION","error_key":"transition_action_policy_mismatch","message":"session policy does not fit the action type","params":{"type":"end_session","policy":"reuse"}}}`)

	result, err := handleCreateTransitionAction(t.Context(), toolRequest(map[string]any{
		"workflow_id": testWorkflowID, "transition_id": testTransOne,
		"action_type": "end_session", "session_policy": "reuse",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if !result.IsError {
		t.Fatalf("want a tool error, got %s", resultText(t, result))
	}
	text := resultText(t, result)
	for _, want := range []string{"transition_action_policy_mismatch", "policy=reuse", "type=end_session"} {
		if !strings.Contains(text, want) {
			t.Errorf("text missing %q:\n%s", want, text)
		}
	}
}

func TestUpdateTransitionAction_OmittedVsEmpty(t *testing.T) {
	rec := newRecordingServer(t, http.StatusOK, `{"data":`+actionJSON(testActionID, "", 0)+`}`)
	ids := map[string]any{"workflow_id": testWorkflowID, "transition_id": testTransOne, "action_id": testActionID}
	wantPath := "/api/v1/admin/workflows/" + testWorkflowID + "/transitions/" + testTransOne + "/actions/" + testActionID

	args := map[string]any{"prompt": "", "context_fields": []any{}}
	maps.Copy(args, ids)
	result, err := handleUpdateTransitionAction(t.Context(), toolRequest(args))
	if err != nil || result.IsError {
		t.Fatalf("clear: err=%v result=%s", err, resultText(t, result))
	}
	if rec.method != "PATCH" || rec.path != wantPath {
		t.Errorf("request = %s %s", rec.method, rec.path)
	}
	assertBody(t, rec.body, `{"prompt":"","context_fields":[]}`)

	args = map[string]any{"enabled": false}
	maps.Copy(args, ids)
	result, err = handleUpdateTransitionAction(t.Context(), toolRequest(args))
	if err != nil || result.IsError {
		t.Fatalf("disable: err=%v result=%s", err, resultText(t, result))
	}
	assertBody(t, rec.body, `{"enabled":false}`)
}

func TestDeleteTransitionAction(t *testing.T) {
	rec := newRecordingServer(t, http.StatusNoContent, "")

	result, err := handleDeleteTransitionAction(t.Context(), toolRequest(map[string]any{
		"workflow_id": testWorkflowID, "transition_id": testTransOne, "action_id": testActionID,
	}))
	if err != nil || result.IsError {
		t.Fatalf("handleDeleteTransitionAction: err=%v result=%s", err, resultText(t, result))
	}
	wantPath := "/api/v1/admin/workflows/" + testWorkflowID + "/transitions/" + testTransOne + "/actions/" + testActionID
	if rec.method != "DELETE" || rec.path != wantPath {
		t.Errorf("request = %s %s", rec.method, rec.path)
	}
	if got := resultText(t, result); got != "Deleted action "+testActionID {
		t.Errorf("text = %q", got)
	}
}

func TestReorderTransitionActions(t *testing.T) {
	rec := newRecordingServer(t, http.StatusOK, `{"data":[`+actionJSON("b", "Second", 0)+`,`+actionJSON("a", "First", 1)+`]}`)

	result, err := handleReorderTransitionActions(t.Context(), toolRequest(map[string]any{
		"workflow_id": testWorkflowID, "transition_id": testTransOne, "action_ids": []any{"b", "a"},
	}))
	if err != nil || result.IsError {
		t.Fatalf("handleReorderTransitionActions: err=%v result=%s", err, resultText(t, result))
	}
	wantPath := "/api/v1/admin/workflows/" + testWorkflowID + "/transitions/" + testTransOne + "/actions/order"
	if rec.method != "PUT" || rec.path != wantPath {
		t.Errorf("request = %s %s", rec.method, rec.path)
	}
	assertBody(t, rec.body, `{"action_ids":["b","a"]}`)
	text := resultText(t, result)
	if b, a := strings.Index(text, "Action b:"), strings.Index(text, "Action a:"); b < 0 || a < 0 || b > a {
		t.Errorf("actions not listed in returned order b, a:\n%s", text)
	}
}

func TestTransitionActionWriteTools_RejectBadArguments(t *testing.T) {
	rec := newRecordingServer(t, http.StatusOK, `{"data":{}}`)
	full := func(drop string) map[string]any {
		args := map[string]any{
			"workflow_id": testWorkflowID, "transition_id": testTransOne, "action_id": testActionID,
			"action_type": "end_session", "action_ids": []any{"a"},
		}
		delete(args, drop)
		return args
	}
	handlers := map[string]func(context.Context, mcp.CallToolRequest) (*mcp.CallToolResult, error){
		"create":  handleCreateTransitionAction,
		"update":  handleUpdateTransitionAction,
		"delete":  handleDeleteTransitionAction,
		"reorder": handleReorderTransitionActions,
	}
	needs := map[string][]string{
		"create":  {"workflow_id", "transition_id", "action_type"},
		"update":  {"workflow_id", "transition_id", "action_id"},
		"delete":  {"workflow_id", "transition_id", "action_id"},
		"reorder": {"workflow_id", "transition_id", "action_ids"},
	}
	for name, h := range handlers {
		for _, missing := range needs[name] {
			result, err := h(t.Context(), toolRequest(full(missing)))
			if err != nil || !result.IsError {
				t.Errorf("%s without %s: err=%v result=%s", name, missing, err, resultText(t, result))
			}
		}
	}

	bad := map[string]map[string]any{
		"create non-string context field": {"workflow_id": testWorkflowID, "transition_id": testTransOne, "action_type": "end_session", "context_fields": []any{"title", 3}},
		"update non-array context fields": {"workflow_id": testWorkflowID, "transition_id": testTransOne, "action_id": testActionID, "context_fields": "title"},
		"reorder non-string id":           {"workflow_id": testWorkflowID, "transition_id": testTransOne, "action_ids": []any{"a", 2}},
	}
	for name, args := range bad {
		var result *mcp.CallToolResult
		var err error
		switch {
		case strings.HasPrefix(name, "create"):
			result, err = handleCreateTransitionAction(t.Context(), toolRequest(args))
		case strings.HasPrefix(name, "update"):
			result, err = handleUpdateTransitionAction(t.Context(), toolRequest(args))
		default:
			result, err = handleReorderTransitionActions(t.Context(), toolRequest(args))
		}
		if err != nil || !result.IsError {
			t.Errorf("%s: err=%v result=%s", name, err, resultText(t, result))
		}
	}
	if rec.calls != 0 {
		t.Errorf("sent %d requests for invalid arguments", rec.calls)
	}
}
