package main

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func relationJSON(id, source, kind, target string) map[string]any {
	return map[string]any{"id": id, "source_display_id": source, "relation_type": kind, "target_display_id": target}
}

func TestRelateItems_RemovesByTripleListingEachItemOnce(t *testing.T) {
	api := newFakeAPI(t)
	api.projects("default/TF", "other/OPS")
	api.data("GET /api/v1/default/projects/TF/items/1/relations", []map[string]any{
		relationJSON("r1", "TF-1", "blocks", "TF-2"),
		relationJSON("r2", "TF-1", "relates_to", "TF-3"),
		relationJSON("r3", "TF-5", "blocks", "TF-1"),
	})
	api.data("GET /api/v1/default/projects/TF/items/4/relations", []map[string]any{relationJSON("r4", "TF-4", "duplicates", "TF-1")})
	for _, route := range []string{"items/1/relations/r1", "items/1/relations/r2", "items/4/relations/r4"} {
		api.data("DELETE /api/v1/default/projects/TF/"+route, nil)
	}
	api.data("POST /api/v1/default/projects/TF/items/1/relations", relationJSON("r9", "TF-1", "blocks", "TF-6"))

	text, isErr := runTool(t, handleRelateItems, map[string]any{
		"remove": []map[string]any{
			{"from": "TF-1", "type": "blocks", "to": "TF-2"},
			{"from": "tf-1", "type": "RELATES_TO", "to": "TF-3"},
			{"from": "TF-1", "type": "blocks", "to": "TF-5"},
			{"from": "TF-4", "type": "duplicates", "to": "TF-1"},
			{"from": "TF-1", "type": "blocks", "to": "TF-2"},
		},
		"add": []map[string]any{
			{"from": "TF-1", "type": "blocks", "to": "TF-6"},
			{"from": "TF-1", "type": "relates_to", "to": "other/OPS-1"},
		},
	})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	if n := len(callsTo(api, "GET /api/v1/default/projects/TF/items/1/relations")); n != 1 {
		t.Errorf("listed TF-1's relations %d times, want once", n)
	}
	if n := len(callsTo(api, "GET /api/v1/default/projects/TF/items/4/relations")); n != 1 {
		t.Errorf("listed TF-4's relations %d times, want once", n)
	}
	if n := len(api.sent("DELETE ")); n != 3 {
		t.Errorf("made %d deletes, want 3 (r1, r2, r4); requests: %v", n, api.requests())
	}
	add := callsTo(api, "POST /api/v1/default/projects/TF/items/1/relations")
	if len(add) != 1 || bodyOf(t, add[0])["target_display_id"] != "TF-6" || bodyOf(t, add[0])["relation_type"] != "blocks" {
		t.Errorf("want one add, blocks TF-6; got %v", add)
	}
	for _, want := range []string{
		"Done: 4 of 7",
		"- removed TF-1 blocks TF-2", "- removed TF-1 relates_to TF-3", "- removed TF-4 duplicates TF-1",
		"no blocks relation from TF-1 to TF-5; between them: TF-5 blocks TF-1",
		"FAILED remove TF-1 blocks TF-2: no relation between TF-1 and TF-2",
		"- added TF-1 blocks TF-6",
		"OPS-1 is in namespace other",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("result lacks %q:\n%s", want, text)
		}
	}
}

func TestRelateItems_OneFailureDoesNotStopTheRest(t *testing.T) {
	api := newFakeAPI(t)
	api.projects("default/TF")
	api.fails("POST /api/v1/default/projects/TF/items/1/relations", http.StatusBadRequest, "would create a dependency cycle")
	api.data("POST /api/v1/default/projects/TF/items/2/relations", relationJSON("r1", "TF-2", "relates_to", "TF-3"))
	text, isErr := runTool(t, handleRelateItems, map[string]any{"add": []map[string]any{
		{"from": "TF-1", "type": "blocks", "to": "TF-2"},
		{"from": "TF-2", "type": "relates_to", "to": "TF-3"},
	}})
	if isErr || !strings.Contains(text, "Done: 1 of 2") || !strings.Contains(text, "FAILED add TF-1 blocks TF-2: would create a dependency cycle") {
		t.Errorf("want one failure beside one success, got %v:\n%s", isErr, text)
	}
	text, isErr = runTool(t, handleRelateItems, map[string]any{"add": []map[string]any{{"from": "TF-1", "type": "blocks", "to": "TF-2"}}})
	if !isErr {
		t.Errorf("nothing succeeded: want an error result: %s", text)
	}
}

func TestRelateItems_RefusesBadBatchesBeforeAnyRequest(t *testing.T) {
	api := newFakeAPI(t)
	many := make([]map[string]any, maxTargets+1)
	for i := range many {
		many[i] = map[string]any{"from": "TF-1", "type": "blocks", "to": fmt.Sprintf("TF-%d", i+2)}
	}
	cases := []map[string]any{
		{},
		{"add": []map[string]any{{"from": "TF-1", "type": "parent_of", "to": "TF-2"}}},
		{"remove": []map[string]any{{"from": "TF-1", "type": "blocks"}}},
		{"add": many},
		{"add": many[:100], "remove": many[100:]},
	}
	for i, args := range cases {
		if text, isErr := runTool(t, handleRelateItems, args); !isErr {
			t.Errorf("case %d: want an error result, got: %s", i, text)
		}
	}
	if reqs := api.requests(); len(reqs) != 0 {
		t.Errorf("a refused batch must make no request, made %v", reqs)
	}
}
