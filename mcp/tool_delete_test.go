package main

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

// answerNoContent makes route answer 204, as the API's delete routes do.
func answerNoContent(api *fakeAPI, route string) {
	api.on(route, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
}

func TestDelete_EachKindHitsItsRoute(t *testing.T) {
	cases := []struct {
		kind   string
		target map[string]any
		route  string
		line   string
	}{
		{"item", map[string]any{"item": "TF-7"}, "DELETE /api/v1/default/projects/TF/items/7", "- deleted item TF-7"},
		{"comment", map[string]any{"item": "TF-7", "id": "c1"}, "DELETE /api/v1/default/projects/TF/items/7/comments/c1", "- deleted comment c1 on TF-7"},
		{"attachment", map[string]any{"item": "TF-7", "id": "a1"}, "DELETE /api/v1/default/projects/TF/items/7/attachments/a1", "- deleted attachment a1 from TF-7"},
		{"time_entry", map[string]any{"item": "TF-7", "id": "e1"}, "DELETE /api/v1/default/projects/TF/items/7/time-entries/e1", "- deleted time entry e1 from TF-7"},
		{"milestone", map[string]any{"project": "TF", "milestone": "v1"}, "DELETE /api/v1/default/projects/TF/milestones/m1", "- deleted milestone v1 (id m1) from TF"},
		{"queue", map[string]any{"project": "TF", "queue": "support"}, "DELETE /api/v1/default/projects/TF/queues/q1", "- deleted queue Support (id q1) from TF"},
		{"project", map[string]any{"project": "TF"}, "DELETE /api/v1/default/projects/TF", "- deleted project TF with all its work items"},
		{"transition_action", map[string]any{"workflow": "Default", "transition": "open -> in_progress", "id": "a1"},
			"DELETE /api/v1/admin/workflows/wf1/transitions/t1/actions/a1", "- deleted action a1 from Default: open -> in_progress"},
	}
	for _, tc := range cases {
		t.Run(tc.kind, func(t *testing.T) {
			api := newFakeAPI(t)
			api.projects("default/TF")
			api.data("GET /api/v1/default/projects/TF/milestones", []map[string]any{{"id": "m1", "name": "v1"}})
			api.data("GET /api/v1/default/projects/TF/queues", []map[string]any{{"id": "q1", "name": "Support"}})
			serveTransitionWorkflow(api)
			answerNoContent(api, tc.route)

			text, isErr := runTool(t, handleDelete, map[string]any{"kind": tc.kind, "targets": []any{tc.target}})
			if isErr || !strings.Contains(text, "Done: 1 of 1") || !strings.Contains(text, tc.line) {
				t.Errorf("want %q, got %v:\n%s", tc.line, isErr, text)
			}
			deletes := api.sent("DELETE ")
			if len(deletes) != 1 || deletes[0].Method+" "+deletes[0].Path != tc.route {
				t.Errorf("deletes = %v, want only %s", deletes, tc.route)
			}
		})
	}
}

func TestDelete_QualifiedItemInItsNamespace(t *testing.T) {
	api := newFakeAPI(t)
	api.projects("acme/TF", "default/TF")
	answerNoContent(api, "DELETE /api/v1/acme/projects/TF/items/7")
	text, isErr := runTool(t, handleDelete, map[string]any{"kind": "item", "targets": []any{map[string]any{"item": "acme/TF-7"}}})
	if isErr || !strings.Contains(text, "deleted item acme/TF-7") {
		t.Errorf("got %v: %s", isErr, text)
	}
}

func TestDelete_OneFailureDoesNotStopTheRest(t *testing.T) {
	api := newFakeAPI(t)
	api.projects("default/TF")
	answerNoContent(api, "DELETE /api/v1/default/projects/TF/items/1")
	api.fails("DELETE /api/v1/default/projects/TF/items/2", http.StatusNotFound, "work item not found")
	api.fails("GET /api/v1/default/projects/TF/milestones", http.StatusForbidden, "forbidden")

	text, isErr := runTool(t, handleDelete, map[string]any{"kind": "item", "targets": []any{
		map[string]any{"item": "TF-1"}, map[string]any{"item": "TF-2"}, map[string]any{"item": "ZZ-1"},
	}})
	if isErr {
		t.Fatalf("one success: not an error result:\n%s", text)
	}
	for _, w := range []string{"Done: 1 of 3", "- deleted item TF-1", "FAILED TF-2: work item not found", "FAILED ZZ-1: no project ZZ"} {
		if !strings.Contains(text, w) {
			t.Errorf("result lacks %q:\n%s", w, text)
		}
	}

	text, isErr = runTool(t, handleDelete, map[string]any{"kind": "milestone", "targets": []any{map[string]any{"project": "TF", "milestone": "v1"}}})
	if !isErr || !strings.Contains(text, "FAILED milestone v1 in TF") {
		t.Errorf("nothing deleted: want an error result, got %v: %s", isErr, text)
	}
}

func TestDelete_FailureLinesNameTheTarget(t *testing.T) {
	for kind, want := range map[string]string{
		"comment":           "comment c1 on TF-7",
		"time_entry":        "time entry c1 on TF-7",
		"queue":             "queue Q in TF",
		"project":           "project TF",
		"transition_action": "action c1 on Default, t1",
	} {
		target := map[string]string{"item": "TF-7", "id": "c1", "project": "TF", "queue": "Q", "workflow": "Default", "transition": "t1"}
		if got := describeDeleteTarget(kind, target); got != want {
			t.Errorf("%s: %q, want %q", kind, got, want)
		}
	}
}

func TestDelete_RefusesMalformedCallsBeforeAnyRequest(t *testing.T) {
	api := newFakeAPI(t)
	many := make([]any, maxTargets+1)
	for i := range many {
		many[i] = map[string]any{"item": fmt.Sprintf("TF-%d", i+1)}
	}
	cases := map[string]map[string]any{
		"no kind":            {"targets": []any{map[string]any{"item": "TF-1"}}},
		"unknown kind":       {"kind": "relation", "targets": []any{map[string]any{"item": "TF-1"}}},
		"no targets":         {"kind": "item", "targets": []any{}},
		"missing field":      {"kind": "comment", "targets": []any{map[string]any{"item": "TF-1"}, map[string]any{"item": "TF-2", "id": "c2"}}},
		"empty field":        {"kind": "project", "targets": []any{map[string]any{"project": " "}}},
		"field not a string": {"kind": "item", "targets": []any{map[string]any{"item": 7}}},
		"field of another":   {"kind": "item", "targets": []any{map[string]any{"item": "TF-1", "id": "c1"}}},
		"target not object":  {"kind": "item", "targets": []any{"TF-1"}},
		"over the limit":     {"kind": "item", "targets": many},
	}
	for name, args := range cases {
		if text, isErr := runTool(t, handleDelete, args); !isErr {
			t.Errorf("%s: want a refusal, got %s", name, text)
		}
	}
	if got := api.requests(); len(got) != 0 {
		t.Errorf("malformed calls made requests: %v", got)
	}
}

func TestDelete_Workflow(t *testing.T) {
	api := newFakeAPI(t)
	api.data("GET /api/v1/admin/workflows", []map[string]any{{"id": "wf3", "name": "Old"}})
	answerNoContent(api, "DELETE /api/v1/admin/workflows/wf3")

	text, isErr := runTool(t, handleDelete, map[string]any{"kind": "workflow", "targets": []any{map[string]any{"workflow": "old"}}})
	if isErr || !strings.Contains(text, "Done: 1 of 1") || !strings.Contains(text, "deleted workflow Old (id wf3)") {
		t.Errorf("got %v:\n%s", isErr, text)
	}
	if deletes := api.sent("DELETE "); len(deletes) != 1 || deletes[0].Path != "/api/v1/admin/workflows/wf3" {
		t.Errorf("deletes = %v, want only the workflow's", deletes)
	}
}

func TestDelete_WorkflowRefusedByTheAPI(t *testing.T) {
	api := newFakeAPI(t)
	api.data("GET /api/v1/admin/workflows", []map[string]any{{"id": "wf3", "name": "Old"}})
	api.fails("DELETE /api/v1/admin/workflows/wf3", http.StatusBadRequest, "workflow is in use by one or more projects")

	text, isErr := runTool(t, handleDelete, map[string]any{"kind": "workflow", "targets": []any{map[string]any{"workflow": "Old"}}})
	if !isErr || !strings.Contains(text, "FAILED workflow Old") || !strings.Contains(text, "workflow is in use by one or more projects") {
		t.Errorf("got %v:\n%s", isErr, text)
	}
}

func TestDelete_WorkflowNonAdmin(t *testing.T) {
	api := newFakeAPI(t)
	api.fails("GET /api/v1/admin/workflows", http.StatusForbidden, "forbidden")

	text, isErr := runTool(t, handleDelete, map[string]any{"kind": "workflow", "targets": []any{map[string]any{"workflow": "Old"}}})
	if !isErr || !strings.Contains(text, "needs a system admin") {
		t.Errorf("got %v:\n%s", isErr, text)
	}
}

func TestDelete_LabelAtEachScope(t *testing.T) {
	cases := []struct {
		scope  string
		target map[string]any
		list   string
		name   string
		count  int
		suffix string
	}{
		{"global", map[string]any{}, "GET /api/v1/admin/labels", "global", 12, "removed from 12 items"},
		{"namespace", map[string]any{"namespace": "acme"}, "GET /api/v1/namespaces/acme/labels", "namespace acme", 12, "removed from 12 items"},
		{"project", map[string]any{"project": "TF"}, "GET /api/v1/default/projects/TF/labels", "project TF", 1, "removed from 1 item"},
		{"repository", map[string]any{"repository": "weaver"}, "GET /api/v1/namespaces/acme/repositories/" + testRepoID + "/labels", "repository weaver", 0, "removed from 0 items"},
	}
	for _, tc := range cases {
		t.Run(tc.scope, func(t *testing.T) {
			api := newFakeAPI(t)
			api.projects("default/TF")
			serveRepository(api)
			api.data(tc.list, []map[string]any{fakeLabel("l1", "size/XS", tc.scope, tc.count)})
			answerNoContent(api, "DELETE /api/v1/labels/l1")
			target := map[string]any{"label": "size/XS"}
			for k, v := range tc.target {
				target[k] = v
			}

			text, isErr := runTool(t, handleDelete, map[string]any{"kind": "label", "targets": []any{target}})
			line := fmt.Sprintf("- deleted %s label size/XS (id l1), %s", tc.name, tc.suffix)
			if isErr || !strings.Contains(text, "Done: 1 of 1") || !strings.Contains(text, line) {
				t.Errorf("want %q, got %v:\n%s", line, isErr, text)
			}
			if deletes := api.sent("DELETE "); len(deletes) != 1 || deletes[0].Path != "/api/v1/labels/l1" {
				t.Errorf("deletes = %v, want only /api/v1/labels/l1", deletes)
			}
		})
	}
}

func TestDelete_LabelInheritedIsNotDeleted(t *testing.T) {
	api := newFakeAPI(t)
	api.projects("default/TF")
	api.data("GET /api/v1/default/projects/TF/labels", []map[string]any{fakeLabel("g1", "bug", "global", 4)})

	text, isErr := runTool(t, handleDelete, map[string]any{"kind": "label", "targets": []any{map[string]any{"label": "bug", "project": "TF"}}})
	if !isErr || !strings.Contains(text, `no label "bug" of project TF`) {
		t.Errorf("want an error naming the missing project label, got %v:\n%s", isErr, text)
	}
	if deletes := api.sent("DELETE "); len(deletes) != 0 {
		t.Errorf("an inherited label must not be deleted, sent %v", deletes)
	}
}

func TestDelete_LabelTargetShape(t *testing.T) {
	api := newFakeAPI(t)
	for i, target := range []map[string]any{
		{"project": "TF"},
		{"label": "x", "namespace": "acme", "project": "TF"},
		{"label": "x", "item": "TF-1"},
	} {
		text, isErr := runTool(t, handleDelete, map[string]any{"kind": "label", "targets": []any{target}})
		want := "targets[0]: a label target is {label}, with namespace, project or repository unless global"
		if !isErr || !strings.Contains(text, want) {
			t.Errorf("case %d: want an error starting %q, got %v: %s", i, want, isErr, text)
		}
	}
	if reqs := api.requests(); len(reqs) != 0 {
		t.Errorf("a refused target must make no request, made %v", reqs)
	}
}
