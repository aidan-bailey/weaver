package main

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestLogTime_LogsAndEditsInMinutes(t *testing.T) {
	api := newFakeAPI(t)
	api.projects("default/TF")
	api.data("POST /api/v1/default/projects/TF/items/1/time-entries", map[string]any{"id": "e1", "duration_seconds": 5400})
	api.fails("POST /api/v1/default/projects/TF/items/2/time-entries", http.StatusBadRequest, "item is closed")
	api.data("PATCH /api/v1/default/projects/TF/items/1/time-entries/e7", map[string]any{"id": "e7"})
	api.data("PATCH /api/v1/default/projects/TF/items/1/time-entries/e8", map[string]any{"id": "e8"})

	before := time.Now()
	text, isErr := runTool(t, handleLogTimeBatch, map[string]any{
		"entries": []map[string]any{
			{"item": "TF-1", "minutes": 90, "description": "Review"},
			{"item": "TF-2", "minutes": 30},
		},
		"edits": []map[string]any{
			{"item": "TF-1", "entry_id": "e7", "minutes": 45, "description": ""},
			{"item": "TF-1", "entry_id": "e8", "started_at": "2026-12-01T09:00:00Z"},
		},
	})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	for _, want := range []string{
		"Done: 3 of 4", "- TF-1: logged 1h 30m (entry e1)", "- FAILED TF-2: item is closed",
		"- TF-1: entry e7 → 45m, description cleared", "- TF-1: entry e8 → started 2026-12-01T09:00:00Z",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("result lacks %q:\n%s", want, text)
		}
	}
	logged := bodyOf(t, callsTo(api, "POST /api/v1/default/projects/TF/items/1/time-entries")[0])
	if logged["duration_seconds"] != float64(5400) || logged["description"] != "Review" {
		t.Errorf("log body = %v", logged)
	}
	started, err := time.Parse(time.RFC3339, fmt.Sprint(logged["started_at"]))
	if want := before.Add(-90 * time.Minute); err != nil || started.Before(want.Add(-time.Minute)) || started.After(want.Add(time.Minute)) {
		t.Errorf("started_at = %v (%v), want about now minus 90 minutes", logged["started_at"], err)
	}
	e7 := bodyOf(t, callsTo(api, "PATCH /api/v1/default/projects/TF/items/1/time-entries/e7")[0])
	if d, ok := e7["description"]; !ok || d != "" || e7["duration_seconds"] != float64(2700) {
		t.Errorf("e7 edit = %v, want duration_seconds 2700 and description \"\"", e7)
	}
	e8 := bodyOf(t, callsTo(api, "PATCH /api/v1/default/projects/TF/items/1/time-entries/e8")[0])
	if _, ok := e8["description"]; ok || e8["started_at"] != "2026-12-01T09:00:00Z" || len(e8) != 1 {
		t.Errorf("e8 edit = %v, want started_at only", e8)
	}

	text, isErr = runTool(t, handleLogTimeBatch, map[string]any{"entries": []map[string]any{{"item": "TF-2", "minutes": 5}}})
	if !isErr {
		t.Errorf("nothing succeeded: want an error result: %s", text)
	}
}

func TestLogTime_RefusesBadBatchesBeforeAnyRequest(t *testing.T) {
	api := newFakeAPI(t)
	many := make([]map[string]any, maxTargets+1)
	for i := range many {
		many[i] = map[string]any{"item": "TF-1", "minutes": 5}
	}
	cases := []map[string]any{
		{},
		{"entries": []map[string]any{{"item": "TF-1", "minutes": 0}}},
		{"entries": []map[string]any{{"minutes": 5}}},
		{"edits": []map[string]any{{"item": "TF-1", "entry_id": "e1"}}},
		{"edits": []map[string]any{{"item": "TF-1", "entry_id": "e1", "minutes": 0}}},
		{"edits": []map[string]any{{"item": "TF-1", "minutes": 5}}},
		{"entries": many},
		{"entries": many[:200], "edits": []map[string]any{{"item": "TF-1", "entry_id": "e1", "minutes": 5}}},
	}
	for i, args := range cases {
		if text, isErr := runTool(t, handleLogTimeBatch, args); !isErr {
			t.Errorf("case %d: want an error result, got: %s", i, text)
		}
	}
	if reqs := api.requests(); len(reqs) != 0 {
		t.Errorf("a refused batch must make no request, made %v", reqs)
	}
}
