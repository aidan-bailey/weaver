package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/mark3labs/mcp-go/mcp"
)

func TestFindUsers_WithoutQueryTellsWhoYouAre(t *testing.T) {
	api := newFakeAPI(t)
	api.data("GET /api/v1/auth/me", map[string]any{"id": "u1", "email": "ann@x.io", "display_name": "Ann Lee", "global_role": "admin"})
	text, isErr := runTool(t, handleFindUsers, map[string]any{})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	want := "You are Ann Lee <ann@x.io>, role admin, on the Weaver instance at " + api.srv.URL
	if !strings.Contains(text, want) {
		t.Errorf("result lacks %q:\n%s", want, text)
	}
}

func TestFindUsers_QueryPrintsEmailsNotIDs(t *testing.T) {
	api := newFakeAPI(t)
	api.data("GET /api/v1/auth/me", map[string]any{"id": "me1", "email": "zed@x.io", "display_name": "Zed"})
	api.data("GET /api/v1/users", []map[string]any{
		{"id": "u1", "email": "ann@x.io", "display_name": "Ann Lee"},
		{"id": "0198f1a0-eeee-7000-8000-000000000001", "email": "", "display_name": "Ghost"},
	})
	text, isErr := runTool(t, handleFindUsers, map[string]any{"query": " ann "})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	if q := api.sent("GET /api/v1/users")[0].Query; q != "q=ann" {
		t.Errorf("query = %q, want q=ann", q)
	}
	for _, want := range []string{`Users matching "ann" (2):`, "- Ann Lee <ann@x.io>", "- Ghost (user id 0198f1a0-eeee-7000-8000-000000000001)"} {
		if !strings.Contains(text, want) {
			t.Errorf("result lacks %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "u1") {
		t.Errorf("result prints an ID where an email identifies the user:\n%s", text)
	}
}

// The API's search leaves out the caller (repository.UserRepository.Search),
// so "who is Ann" asked by Ann would find nobody.
func TestFindUsers_QueryFindsYouToo(t *testing.T) {
	api := newFakeAPI(t)
	api.data("GET /api/v1/auth/me", map[string]any{"id": "me1", "email": "ann@x.io", "display_name": "Ann Lee"})
	api.data("GET /api/v1/users", []map[string]any{{"id": "u2", "email": "annette@x.io", "display_name": "Annette"}})
	text, isErr := runTool(t, handleFindUsers, map[string]any{"query": "ANN"})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	for _, want := range []string{`Users matching "ANN" (2):`, "- Ann Lee <ann@x.io> (you)\n", "- Annette <annette@x.io>\n"} {
		if !strings.Contains(text, want) {
			t.Errorf("result lacks %q:\n%s", want, text)
		}
	}
	if text, isErr := runTool(t, handleFindUsers, map[string]any{"query": "a"}); !isErr || !strings.Contains(text, "at least 2 characters") {
		t.Errorf("a one-character query: want an error result, got %v: %s", isErr, text)
	}
	if n := len(api.sent("GET /api/v1/users")); n != 1 {
		t.Errorf("a one-character query was sent to the API: %d searches", n)
	}
}

func TestFindUsers_NoMatchAndErrors(t *testing.T) {
	api := newFakeAPI(t)
	api.data("GET /api/v1/auth/me", map[string]any{"id": "me1", "email": "ann@x.io", "display_name": "Ann Lee"})
	api.data("GET /api/v1/users", []map[string]any{})
	if text, isErr := runTool(t, handleFindUsers, map[string]any{"query": "zed"}); isErr || !strings.Contains(text, `No user matches "zed"`) {
		t.Errorf("want a no-match message, got %v: %s", isErr, text)
	}
	api.fails("GET /api/v1/users", http.StatusInternalServerError, "boom")
	if text, isErr := runTool(t, handleFindUsers, map[string]any{"query": "zed"}); !isErr || !strings.Contains(text, "boom") {
		t.Errorf("want the API's error, got %v: %s", isErr, text)
	}
	api.fails("GET /api/v1/auth/me", http.StatusUnauthorized, "invalid API key")
	if text, isErr := runTool(t, handleFindUsers, map[string]any{}); !isErr || !strings.Contains(text, "invalid API key") {
		t.Errorf("want the API's error, got %v: %s", isErr, text)
	}
}

// The search lists agents beside people (the API's "kind"); a name can be both,
// so each agent line says so.
func TestFindUsers_MarksAgents(t *testing.T) {
	api := newFakeAPI(t)
	api.data("GET /api/v1/auth/me", map[string]any{"id": "me1", "email": "zed@x.io", "display_name": "Zed", "kind": "person"})
	api.data("GET /api/v1/users", []map[string]any{
		{"id": "u1", "email": "imogen@x.io", "display_name": "Imogen", "kind": "person"},
		{"id": "u2", "email": "agent-a1@agents.weaver.local", "display_name": "Implementer", "kind": "agent", "agent_icon": "wrench"},
	})
	text, isErr := runTool(t, handleFindUsers, map[string]any{"query": "im"})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	for _, want := range []string{"- Imogen <imogen@x.io>\n", "- Implementer <agent-a1@agents.weaver.local> (agent)\n"} {
		if !strings.Contains(text, want) {
			t.Errorf("result lacks %q:\n%s", want, text)
		}
	}
}

// The four read tools' definitions are valid JSON Schema objects and stay
// small. Each has its own cap, a little over its size when the cap was set
// (noted beside it), so a tool that grows shows here and not only in the
// whole set's budget (TestToolDefinitions_FitTheSizeTarget).
func TestReadToolDefinitions_ValidAndSmall(t *testing.T) {
	for _, tc := range []struct {
		tool mcp.Tool
		max  int
	}{
		{findItemsTool(setFull), 2400},      // 2,335
		{findItemsTool(setAssistant), 2750}, // 2,704
		{getProjectsTool(setFull), 600},     // 549
		{findUsersTool(setFull), 300},       // 265
		{getWorkflowsTool(setFull), 400},    // 363
	} {
		tool := tc.tool
		var schema struct {
			Type string `json:"type"`
		}
		if err := json.Unmarshal(tool.RawInputSchema, &schema); err != nil || schema.Type != "object" {
			t.Errorf("%s: schema is not a JSON object schema: %v", tool.Name, err)
		}
		size := len(tool.Name) + len(tool.Description) + len(tool.RawInputSchema)
		t.Logf("%s: %d bytes", tool.Name, size)
		if size > tc.max {
			t.Errorf("%s: definition is %d bytes; keep it under %d", tool.Name, size, tc.max)
		}
	}
}
