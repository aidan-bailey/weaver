package main

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func TestGetProjects_WithoutProjectsListsEveryNamespaceAndProject(t *testing.T) {
	api := newFakeAPI(t)
	api.data("GET /api/v1/projects", []map[string]any{
		{"key": "TF", "name": "Tasks", "namespace_slug": "acme", "open_count": 2, "in_progress_count": 0},
		{"key": "OPS", "name": "Operations", "namespace_slug": "acme", "open_count": 5, "in_progress_count": 1},
		{"key": "TF", "name": "Taskforce", "namespace_slug": "default", "open_count": 3, "in_progress_count": 1},
	})
	api.data("GET /api/v1/namespaces", []map[string]any{
		{"slug": "default", "display_name": "Default", "is_default": true},
		{"slug": "acme", "display_name": "Acme Corp"},
		{"slug": "empty", "display_name": "Empty"},
	})
	text, isErr := runTool(t, handleGetProjects, map[string]any{})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	for _, want := range []string{
		"## Namespace default (Default)", "- default/TF: Taskforce · 3 open, 1 in progress",
		"## Namespace acme (Acme Corp)", "- OPS: Operations · 5 open, 1 in progress", "- acme/TF: Tasks · 2 open, 0 in progress",
		"## Namespace empty (Empty)\n\nNo projects you can see.",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("result lacks %q:\n%s", want, text)
		}
	}
	if strings.Index(text, "Namespace default") > strings.Index(text, "Namespace acme") {
		t.Errorf("the default namespace comes first:\n%s", text)
	}
}

func TestGetProjects_DefaultSectionsAreStatusesMilestonesAndRepositories(t *testing.T) {
	api := newFakeAPI(t)
	api.data("GET /api/v1/projects", []map[string]any{{"key": "TF", "name": "Tasks", "namespace_slug": "default", "open_count": 4, "in_progress_count": 2}})
	api.data("GET /api/v1/default/projects/TF", map[string]any{"key": "TF", "name": "Tasks", "description": "The main project.", "item_counter": 42})
	api.data("GET /api/v1/default/projects/TF/workflows/statuses", []map[string]any{
		{"name": "open", "display_name": "Open", "category": "todo"}, {"name": "in_progress", "display_name": "in_progress", "category": "in_progress"},
	})
	api.data("GET /api/v1/default/projects/TF/milestones", []map[string]any{
		{"id": "m1", "name": "v1", "status": "open", "due_date": "2027-01-15", "closed_count": 3, "total_count": 10, "description": "First\nrelease"},
	})
	api.data("GET /api/v1/default/projects/TF/repositories", []map[string]any{
		{"id": "repo1", "name": "weaver", "full_name": "acme/weaver", "url": "https://github.com/acme/weaver", "default_branch": "main"},
	})
	text, isErr := runTool(t, handleGetProjects, map[string]any{"projects": []string{"TF"}})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	for _, want := range []string{
		"## TF: Tasks", "**Items**: 4 open, 2 in progress, 42 created in all", "The main project.",
		"### Statuses", `- open ("Open") · todo`, "- in_progress · in_progress",
		"### Milestones", "- v1 · open · due 2027-01-15 · 3/10 closed", "  First release",
		"### Repositories", "- weaver (acme/weaver) · https://github.com/acme/weaver · default branch main",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("result lacks %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "m1") || strings.Contains(text, "repo1") || strings.Contains(text, "### Members") {
		t.Errorf("result prints an ID or a section not asked for:\n%s", text)
	}
}

func TestGetProjects_MembersAndQueues(t *testing.T) {
	api := newFakeAPI(t)
	api.projects("default/TF")
	api.data("GET /api/v1/default/projects/TF", map[string]any{"key": "TF", "name": "Tasks"})
	api.data("GET /api/v1/default/projects/TF/members", []map[string]any{
		{"user_id": "u1", "display_name": "Ann Lee", "email": "ann@x.io", "role": "owner"},
	})
	api.data("GET /api/v1/default/projects/TF/queues", []map[string]any{
		{"id": "q1", "name": "Support", "queue_type": "support", "is_public": true, "default_priority": "high", "description": "Customer tickets"},
		{"id": "q2", "name": "Alerts", "queue_type": "alerts", "default_priority": "critical"},
	})
	text, isErr := runTool(t, handleGetProjects, map[string]any{"projects": []string{"TF"}, "include": []string{"members", "queues"}})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	for _, want := range []string{
		"- Ann Lee <ann@x.io> · owner", "- Support · support · public · default priority high", "  Customer tickets",
		"- Alerts · alerts · private · default priority critical",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("result lacks %q:\n%s", want, text)
		}
	}
}

func TestGetProjects_MembersMarkAgents(t *testing.T) {
	api := newFakeAPI(t)
	api.projects("default/TF")
	api.data("GET /api/v1/default/projects/TF", map[string]any{"key": "TF", "name": "Tasks"})
	api.data("GET /api/v1/default/projects/TF/members", []map[string]any{
		{"user_id": "u1", "display_name": "Ann Lee", "email": "ann@x.io", "role": "owner", "kind": "person"},
		{"user_id": "u2", "display_name": "Implementer", "email": "agent-a1@agents.weaver.local", "role": "member", "kind": "agent", "agent_icon": "wrench"},
	})
	text, isErr := runTool(t, handleGetProjects, map[string]any{"projects": []string{"TF"}, "include": []string{"members"}})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	for _, want := range []string{"- Ann Lee <ann@x.io> · owner\n", "- Implementer <agent-a1@agents.weaver.local> · member · agent\n"} {
		if !strings.Contains(text, want) {
			t.Errorf("result lacks %q:\n%s", want, text)
		}
	}
}

func TestGetProjects_FailuresAndBadArguments(t *testing.T) {
	api := newFakeAPI(t)
	api.projects("default/TF")
	api.data("GET /api/v1/default/projects/TF", map[string]any{"key": "TF", "name": "Tasks"})
	api.fails("GET /api/v1/default/projects/TF/members", http.StatusForbidden, "not a project admin")

	text, isErr := runTool(t, handleGetProjects, map[string]any{"projects": []string{"TF", "NOPE"}, "include": []string{"members"}})
	if isErr {
		t.Fatalf("one readable project: not an error result: %s", text)
	}
	for _, want := range []string{"## NOPE\n\nFAILED: no project NOPE", "### Members\n\nCould not be read: not a project admin"} {
		if !strings.Contains(text, want) {
			t.Errorf("result lacks %q:\n%s", want, text)
		}
	}
	if text, isErr := runTool(t, handleGetProjects, map[string]any{"projects": []string{"NOPE"}}); !isErr {
		t.Errorf("nothing readable: want an error result: %s", text)
	}
	for _, args := range []map[string]any{
		{"projects": []string{"TF"}, "include": []string{"everything"}},
		{"include": []string{"members"}},
	} {
		if text, isErr := runTool(t, handleGetProjects, args); !isErr {
			t.Errorf("%v: want an error result: %s", args, text)
		}
	}
}

func TestGetProjects_ManyLargeProjectsStayUnderTheLimit(t *testing.T) {
	api := newFakeAPI(t)
	refs := make([]string, 12)
	keys := make([]string, 12)
	for i := range refs {
		keys[i] = fmt.Sprintf("P%d", i+1)
		refs[i] = "default/" + keys[i]
	}
	api.projects(refs...)
	desc := strings.Repeat("word ", 80)
	api.onPrefix("GET", "/api/v1/default/projects/", func(w http.ResponseWriter, r *http.Request) {
		rest := strings.TrimPrefix(r.URL.Path, "/api/v1/default/projects/")
		key, section, _ := strings.Cut(rest, "/")
		switch section {
		case "":
			writeAPIData(w, map[string]any{"key": key, "name": key + " project"}, nil)
		case "milestones":
			var ms []map[string]any
			for i := 0; i < 150; i++ {
				ms = append(ms, map[string]any{"id": fmt.Sprintf("m%d", i), "name": fmt.Sprintf("Milestone %d", i), "status": "open", "description": desc})
			}
			writeAPIData(w, ms, nil)
		default:
			writeAPIData(w, []map[string]any{}, nil)
		}
	})
	text, isErr := runTool(t, handleGetProjects, map[string]any{"projects": keys})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	if len(text) > maxResultChars {
		t.Fatalf("result is %d bytes, over the %d limit", len(text), maxResultChars)
	}
	if !strings.Contains(text, "Left out") || !strings.Contains(text, "get_projects") {
		t.Errorf("result must say what it left out and how to get it:\n%s", text[len(text)-600:])
	}
	// Each project gets a share: none is crowded out by the first.
	for _, key := range keys {
		if !strings.Contains(text, "## "+key+": "+key+" project") {
			t.Errorf("%s is not shown:\n%s", key, text)
		}
	}
}

// include labels prints the labels that reach a project: the name a request
// takes (qualified for a repository's label), the scope, and any description.
// It is not a default section.
func TestGetProjects_LabelsListTheLabelsThatReachTheProject(t *testing.T) {
	api := newFakeAPI(t)
	api.projects("default/TF")
	api.data("GET /api/v1/default/projects/TF", map[string]any{"key": "TF", "name": "Tasks"})
	// labelResponse in api/internal/handler/label.go.
	api.data("GET /api/v1/default/projects/TF/labels", []map[string]any{
		{"id": "l1", "name": "bug", "color": "#ef4444", "description": "Something is broken", "scope": "global", "item_count": 3},
		{"id": "l2", "name": "ux", "color": "#3b82f6", "description": "", "scope": "project", "project_key": "TF", "item_count": 0},
		{"id": "l3", "name": "api", "color": "#22c55e", "description": "", "scope": "repository", "repository_id": "r1", "repository_name": "weaver", "item_count": 1},
	})
	text, isErr := runTool(t, handleGetProjects, map[string]any{"projects": []string{"TF"}, "include": []string{"labels"}})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	for _, want := range []string{"### Labels", "- bug · global\n  Something is broken\n", "- ux · project\n", "- weaver/api · repository\n"} {
		if !strings.Contains(text, want) {
			t.Errorf("result lacks %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "l1") || strings.Contains(text, "#ef4444") {
		t.Errorf("result prints an ID or a colour:\n%s", text)
	}

	api.data("GET /api/v1/default/projects/TF/workflows/statuses", []map[string]any{})
	api.data("GET /api/v1/default/projects/TF/milestones", []map[string]any{})
	api.data("GET /api/v1/default/projects/TF/repositories", []map[string]any{})
	before := len(api.sent("GET /api/v1/default/projects/TF/labels"))
	if text, _ := runTool(t, handleGetProjects, map[string]any{"projects": []string{"TF"}}); strings.Contains(text, "### Labels") {
		t.Errorf("labels is not a default section:\n%s", text)
	}
	if after := len(api.sent("GET /api/v1/default/projects/TF/labels")); after != before {
		t.Errorf("the default include read the labels")
	}
}

func TestGetProjects_ManyLabelsStayUnderTheLimit(t *testing.T) {
	api := newFakeAPI(t)
	api.projects("default/TF")
	api.data("GET /api/v1/default/projects/TF", map[string]any{"key": "TF", "name": "Tasks"})
	desc := strings.Repeat("word ", 60)
	var labels []map[string]any
	for i := 0; i < 2000; i++ {
		labels = append(labels, map[string]any{"id": fmt.Sprintf("l%d", i), "name": fmt.Sprintf("label-%d", i), "color": "#000000", "description": desc, "scope": "project"})
	}
	api.data("GET /api/v1/default/projects/TF/labels", labels)
	text, isErr := runTool(t, handleGetProjects, map[string]any{"projects": []string{"TF"}, "include": []string{"labels"}})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	if len(text) > maxResultChars {
		t.Fatalf("result is %d bytes, over the %d limit", len(text), maxResultChars)
	}
	if !strings.Contains(text, "- label-0 · project") || !strings.Contains(text, "Left out") || !strings.Contains(text, "get_projects") {
		t.Errorf("result must start the list and say what it left out:\n%s", text[len(text)-600:])
	}
}
