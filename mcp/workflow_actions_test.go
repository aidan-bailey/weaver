package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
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
		string(rune('0'+position)) + `}`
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
