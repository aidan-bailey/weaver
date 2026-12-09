package main

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func serveSplittable(api *fakeAPI) {
	api.projects("default/TF")
	api.data("GET /api/v1/default/projects/TF/items/1/repositories", []map[string]any{
		{"id": "repo1", "name": "weaver", "full_name": "acme/weaver"}, {"id": "repo2", "name": "loom"},
	})
}

func TestSplitItem_OneItemPerRepositoryWithTitles(t *testing.T) {
	api := newFakeAPI(t)
	serveSplittable(api)
	api.data("POST /api/v1/default/projects/TF/items/1/split", map[string]any{"items": []map[string]any{
		itemJSON("TF", 2, map[string]any{"title": "Weaver part", "url": "https://weaver.test/TF-2"}),
		itemJSON("TF", 3, map[string]any{"title": "Item 1 (loom)"}),
	}})

	text, isErr := runTool(t, handleSplitItem, map[string]any{"item": "TF-1", "titles": map[string]any{"acme/weaver": "Weaver part"}})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	got := fmt.Sprint(bodyOf(t, callsTo(api, "POST /api/v1/default/projects/TF/items/1/split")[0])["items"])
	if got != "[map[source_repository_id:repo1 title:Weaver part] map[source_repository_id:repo2]]" {
		t.Errorf("split body items = %s", got)
	}
	for _, want := range []string{
		"Done: 2 of 2", `- TF-2 "Weaver part" (acme/weaver) blocks TF-1 https://weaver.test/TF-2`,
		`- TF-3 "Item 1 (loom)" (loom) blocks TF-1`,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("result lacks %q:\n%s", want, text)
		}
	}
}

func TestSplitItem_RefusesATitleForAnUnlinkedRepository(t *testing.T) {
	api := newFakeAPI(t)
	serveSplittable(api)
	text, isErr := runTool(t, handleSplitItem, map[string]any{"item": "TF-1", "titles": map[string]any{"nope": "X"}})
	if !isErr || !strings.Contains(text, "titles name nope") || !strings.Contains(text, "acme/weaver, loom") {
		t.Errorf("want an error naming the linked repositories, got %v: %s", isErr, text)
	}
	if n := len(api.sent("POST ")); n != 0 {
		t.Errorf("made %d POST requests, want none", n)
	}
}

func TestSplitItem_Failures(t *testing.T) {
	api := newFakeAPI(t)
	serveSplittable(api)
	api.fails("POST /api/v1/default/projects/TF/items/1/split", http.StatusBadRequest, "an item needs two repositories to split")
	if text, isErr := runTool(t, handleSplitItem, map[string]any{"item": "TF-1"}); !isErr || !strings.Contains(text, "needs two repositories") {
		t.Errorf("want the API's error, got %v: %s", isErr, text)
	}
	api.fails("GET /api/v1/default/projects/TF/items/9/repositories", http.StatusNotFound, "work item not found")
	if text, isErr := runTool(t, handleSplitItem, map[string]any{"item": "TF-9"}); !isErr || !strings.Contains(text, "work item not found") {
		t.Errorf("want the listing error, got %v: %s", isErr, text)
	}
	if text, isErr := runTool(t, handleSplitItem, map[string]any{"item": "TF"}); !isErr || !strings.Contains(text, "invalid item reference") {
		t.Errorf("want a reference error, got %v: %s", isErr, text)
	}
	before := len(api.requests())
	if text, isErr := runTool(t, handleSplitItem, map[string]any{}); !isErr {
		t.Errorf("no item: want an error result, got %s", text)
	}
	if len(api.requests()) != before {
		t.Errorf("a call with no item must make no request")
	}
}
