package main

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func TestAddComments_AddsAndEditsAndAFailureDoesNotStopTheRest(t *testing.T) {
	api := newFakeAPI(t)
	api.projects("default/TF")
	api.data("POST /api/v1/default/projects/TF/items/1/comments", map[string]any{"id": "c1"})
	api.data("POST /api/v1/default/projects/TF/items/2/comments", map[string]any{"id": "c2"})
	api.fails("POST /api/v1/default/projects/TF/items/404/comments", http.StatusNotFound, "work item not found")
	api.data("PATCH /api/v1/default/projects/TF/items/1/comments/c9", map[string]any{"id": "c9"})

	text, isErr := runTool(t, handleAddComments, map[string]any{
		"comments": []map[string]any{
			{"item": "TF-1", "body": "Note", "internal": true},
			{"item": "TF-404", "body": "Lost"},
			{"item": "TF-2", "body": "Public note"},
		},
		"edits": []map[string]any{
			{"item": "TF-1", "comment_id": "c9", "body": "Fixed text"},
			{"item": "XX-1", "comment_id": "c1", "body": "x"},
		},
	})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	for _, want := range []string{
		"Done: 3 of 5", "- TF-1: added comment c1 (internal)", "- FAILED XX-1 comment c1: no project XX", "- FAILED TF-404: work item not found",
		"- TF-2: added comment c2", "- TF-1: edited comment c9",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("result lacks %q:\n%s", want, text)
		}
	}
	first := bodyOf(t, callsTo(api, "POST /api/v1/default/projects/TF/items/1/comments")[0])
	second := bodyOf(t, callsTo(api, "POST /api/v1/default/projects/TF/items/2/comments")[0])
	if first["visibility"] != "internal" || first["body"] != "Note" || second["visibility"] != "public" {
		t.Errorf("visibility: first %v, second %v", first, second)
	}
	if got := bodyOf(t, callsTo(api, "PATCH /api/v1/default/projects/TF/items/1/comments/c9")[0])["body"]; got != "Fixed text" {
		t.Errorf("edit sent body %v", got)
	}

	text, isErr = runTool(t, handleAddComments, map[string]any{"comments": []map[string]any{{"item": "TF-404", "body": "Lost"}}})
	if !isErr {
		t.Errorf("nothing succeeded: want an error result: %s", text)
	}
}

func TestAddComments_RefusesBadBatchesBeforeAnyRequest(t *testing.T) {
	api := newFakeAPI(t)
	many := make([]map[string]any, maxTargets+1)
	for i := range many {
		many[i] = map[string]any{"item": fmt.Sprintf("TF-%d", i+1), "body": "x"}
	}
	cases := []map[string]any{
		{},
		{"comments": []map[string]any{{"item": "TF-1"}}},
		{"comments": []map[string]any{{"item": "TF-1", "body": "  "}}},
		{"edits": []map[string]any{{"item": "TF-1", "body": "x"}}},
		{"comments": many},
		// 199 comments and 2 edits: the limit counts both lists.
		{"comments": many[:199], "edits": []map[string]any{
			{"item": "TF-1", "comment_id": "c1", "body": "x"}, {"item": "TF-1", "comment_id": "c2", "body": "x"},
		}},
	}
	for i, args := range cases {
		if text, isErr := runTool(t, handleAddComments, args); !isErr {
			t.Errorf("case %d: want an error result, got: %s", i, text)
		}
	}
	if reqs := api.requests(); len(reqs) != 0 {
		t.Errorf("a refused batch must make no request, made %v", reqs)
	}
}
