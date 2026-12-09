package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// wantJSONBody fails the test unless call's JSON body equals want.
func wantJSONBody(t *testing.T, call apiCall, want map[string]any) {
	t.Helper()
	got := bodyOf(t, call)
	// Round-trip want so its numbers and lists compare as decoded JSON.
	raw, _ := json.Marshal(want)
	var w map[string]any
	_ = json.Unmarshal(raw, &w)
	if !reflect.DeepEqual(got, w) {
		t.Errorf("%s %s body = %s, want %s", call.Method, call.Path, call.Body, raw)
	}
}

// onlyOne returns the single call to exactly route ("METHOD /path").
func onlyOne(t *testing.T, api *fakeAPI, route string) apiCall {
	t.Helper()
	var calls []apiCall
	for _, c := range api.sent(route) {
		if c.Method+" "+c.Path == route {
			calls = append(calls, c)
		}
	}
	if len(calls) != 1 {
		t.Fatalf("%d requests to %q, want 1; all: %v", len(calls), route, api.requests())
	}
	return calls[0]
}

// serveUsers answers the user search for each "id:email:name".
func serveUsers(api *fakeAPI, users ...string) {
	api.on("GET /api/v1/users", func(w http.ResponseWriter, r *http.Request) {
		var out []map[string]any
		for _, u := range users {
			parts := strings.SplitN(u, ":", 3)
			if strings.EqualFold(parts[1], r.URL.Query().Get("q")) {
				out = append(out, map[string]any{"id": parts[0], "email": parts[1], "display_name": parts[2]})
			}
		}
		writeAPIData(w, out, nil)
	})
}

func TestUpdateProject_CreatesThenAddsAMemberAndAMilestone(t *testing.T) {
	api := newFakeAPI(t)
	api.data("POST /api/v1/default/projects", map[string]any{"id": "p1", "key": "NP", "name": "New project"})
	serveUsers(api, "u1:ann@x.io:Ann Lee")
	api.data("GET /api/v1/default/projects/NP/members", []map[string]any{{"user_id": "me1", "role": "owner"}})
	api.data("POST /api/v1/default/projects/NP/members", map[string]any{"user_id": "u1", "role": "admin"})
	api.data("POST /api/v1/default/projects/NP/milestones", map[string]any{"id": "m1", "name": "v1"})

	text, isErr := runTool(t, handleUpdateProjectV2, map[string]any{
		"create":      map[string]any{"key": "NP", "name": "New project"},
		"description": "The plan.",
		"members":     []any{map[string]any{"user": "ann@x.io", "role": "admin"}},
		"milestones":  []any{map[string]any{"name": "v1", "due_date": "2027-01-31"}},
	})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	want := []string{
		"POST /api/v1/default/projects",
		"GET /api/v1/users?q=ann%40x.io",
		"GET /api/v1/default/projects/NP/members",
		"POST /api/v1/default/projects/NP/members",
		"POST /api/v1/default/projects/NP/milestones",
	}
	if got := api.requests(); !slices.Equal(got, want) {
		t.Errorf("requests = %v, want %v", got, want)
	}
	wantJSONBody(t, onlyOne(t, api, "POST /api/v1/default/projects"), map[string]any{"name": "New project", "key": "NP", "description": "The plan."})
	wantJSONBody(t, onlyOne(t, api, "POST /api/v1/default/projects/NP/members"), map[string]any{"user_id": "u1", "role": "admin"})
	wantJSONBody(t, onlyOne(t, api, "POST /api/v1/default/projects/NP/milestones"), map[string]any{"name": "v1", "due_date": "2027-01-31"})
	for _, w := range []string{"Done: 3 of 3", "created project default/NP", "added ann@x.io to default/NP as admin", "created milestone v1 in default/NP (id m1)"} {
		if !strings.Contains(text, w) {
			t.Errorf("result lacks %q:\n%s", w, text)
		}
	}
}

func TestUpdateProject_CreateNamespace(t *testing.T) {
	api := newFakeAPI(t)
	t.Setenv("WEAVER_NAMESPACE", "acme")
	api.data("POST /api/v1/acme/projects", map[string]any{"key": "NP", "name": "N"})
	api.data("POST /api/v1/team/projects", map[string]any{"key": "NP", "name": "N"})

	if text, isErr := runTool(t, handleUpdateProjectV2, map[string]any{"create": map[string]any{"key": "NP", "name": "N"}}); isErr || !strings.Contains(text, "acme/NP") {
		t.Errorf("WEAVER_NAMESPACE must be the default namespace: %s", text)
	}
	if text, isErr := runTool(t, handleUpdateProjectV2, map[string]any{"create": map[string]any{"namespace": "team", "key": "NP", "name": "N"}}); isErr || !strings.Contains(text, "team/NP") {
		t.Errorf("create.namespace must win: %s", text)
	}
}

func TestUpdateProject_FailedCreateSkipsTheRest(t *testing.T) {
	api := newFakeAPI(t)
	api.fails("POST /api/v1/default/projects", http.StatusConflict, "project key already exists")

	text, isErr := runTool(t, handleUpdateProjectV2, map[string]any{
		"create":     map[string]any{"key": "NP", "name": "New project"},
		"members":    []any{map[string]any{"user": "ann@x.io"}},
		"milestones": []any{map[string]any{"name": "v1"}},
		"queues":     []any{map[string]any{"name": "Support", "queue_type": "support"}},
	})
	if !isErr {
		t.Errorf("nothing succeeded: want an error result:\n%s", text)
	}
	for _, w := range []string{"FAILED create project default/NP: project key already exists", "SKIPPED member ann@x.io", "SKIPPED milestone v1", "SKIPPED queue Support"} {
		if !strings.Contains(text, w) {
			t.Errorf("result lacks %q:\n%s", w, text)
		}
	}
	if got := api.requests(); len(got) != 1 {
		t.Errorf("want only the create request, got %v", got)
	}
}

func TestUpdateProject_MemberAlreadyPresentGetsARoleChange(t *testing.T) {
	api := newFakeAPI(t)
	api.projects("default/TF")
	serveUsers(api, "u1:ann@x.io:Ann Lee", "u2:bo@x.io:Bo", "u3:cy@x.io:Cy")
	api.data("GET /api/v1/default/projects/TF/members", []map[string]any{
		{"user_id": "u1", "role": "member"}, {"user_id": "u3", "role": "member"},
	})
	api.data("PATCH /api/v1/default/projects/TF/members/u1", map[string]any{"user_id": "u1", "role": "admin"})
	api.data("POST /api/v1/default/projects/TF/members", map[string]any{"user_id": "u2", "role": "member"})
	api.on("DELETE /api/v1/default/projects/TF/members/u3", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })

	text, isErr := runTool(t, handleUpdateProjectV2, map[string]any{
		"project": "TF",
		"members": []any{
			map[string]any{"user": "ann@x.io", "role": "admin"},
			map[string]any{"user": "bo@x.io"},
			map[string]any{"user": "cy@x.io", "remove": true},
			map[string]any{"user": "ann@x.io", "role": "admin"},
		},
	})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	wantJSONBody(t, onlyOne(t, api, "PATCH /api/v1/default/projects/TF/members/u1"), map[string]any{"role": "admin"})
	wantJSONBody(t, onlyOne(t, api, "POST /api/v1/default/projects/TF/members"), map[string]any{"user_id": "u2", "role": "member"})
	onlyOne(t, api, "DELETE /api/v1/default/projects/TF/members/u3")
	onlyOne(t, api, "GET /api/v1/default/projects/TF/members") // read once
	for _, w := range []string{"Done: 4 of 4", "ann@x.io: role member → admin in TF", "added bo@x.io to TF as member", "removed cy@x.io from TF", "ann@x.io is already a member of TF as admin; nothing changed"} {
		if !strings.Contains(text, w) {
			t.Errorf("result lacks %q:\n%s", w, text)
		}
	}
}

func TestUpdateProject_FieldsMilestonesAndQueues(t *testing.T) {
	api := newFakeAPI(t)
	api.projects("default/TF")
	api.data("PATCH /api/v1/default/projects/TF", map[string]any{"key": "TF", "name": "Renamed"})
	api.data("GET /api/v1/default/projects/TF/milestones", []map[string]any{{"id": "m1", "name": "v1"}})
	api.data("PATCH /api/v1/default/projects/TF/milestones/m1", map[string]any{"id": "m1", "name": "v1"})
	api.on("POST /api/v1/default/projects/TF/milestones", func(w http.ResponseWriter, r *http.Request) {
		if body, _ := io.ReadAll(r.Body); strings.Contains(string(body), `"v2"`) {
			writeAPIError(w, http.StatusBadRequest, "invalid due date")
			return
		}
		writeAPIData(w, map[string]any{"id": "m3", "name": "v3"}, nil)
	})
	api.data("PATCH /api/v1/default/projects/TF/milestones/m3", map[string]any{"id": "m3", "status": "closed"})
	api.data("GET /api/v1/default/projects/TF/queues", []map[string]any{{"id": "q1", "name": "Support"}})
	api.data("PATCH /api/v1/default/projects/TF/queues/q1", map[string]any{"id": "q1", "name": "Support"})
	api.data("POST /api/v1/default/projects/TF/queues", map[string]any{"id": "q2", "name": "Alerts"})

	text, isErr := runTool(t, handleUpdateProjectV2, map[string]any{
		"project":     "TF",
		"name":        "Renamed",
		"description": "",
		"milestones": []any{
			map[string]any{"milestone": "V1", "due_date": "none", "description": "", "status": "closed"},
			map[string]any{"name": "v2", "due_date": "soon"},
			map[string]any{"name": "v3", "status": "closed"},
		},
		"queues": []any{
			map[string]any{"queue": "support", "is_public": true, "default_priority": "high", "name": "Help"},
			map[string]any{"name": "Alerts", "queue_type": "alerts", "is_public": true},
		},
	})
	if isErr {
		t.Fatalf("one failure among six: not an error result:\n%s", text)
	}
	wantJSONBody(t, onlyOne(t, api, "PATCH /api/v1/default/projects/TF"), map[string]any{"name": "Renamed", "description": ""})
	wantJSONBody(t, onlyOne(t, api, "PATCH /api/v1/default/projects/TF/milestones/m1"), map[string]any{"due_date": nil, "description": nil, "status": "closed"})
	wantJSONBody(t, onlyOne(t, api, "PATCH /api/v1/default/projects/TF/milestones/m3"), map[string]any{"status": "closed"})
	wantJSONBody(t, onlyOne(t, api, "PATCH /api/v1/default/projects/TF/queues/q1"), map[string]any{"name": "Help", "is_public": true, "default_priority": "high"})
	wantJSONBody(t, onlyOne(t, api, "POST /api/v1/default/projects/TF/queues"), map[string]any{"name": "Alerts", "queue_type": "alerts", "is_public": true})
	for _, w := range []string{
		"Done: 5 of 6", "project TF: name → Renamed, description cleared", "milestone v1 in TF: description cleared, due date cleared, status → closed",
		"FAILED milestone v2: invalid due date", "created milestone v3 in TF (id m3), closed", "queue Support in TF: name → Help, public → true, default priority → high",
		"created queue Alerts (alerts) in TF (id q2)",
	} {
		if !strings.Contains(text, w) {
			t.Errorf("result lacks %q:\n%s", w, text)
		}
	}
}

func TestUpdateProject_UnknownProjectIsAnError(t *testing.T) {
	api := newFakeAPI(t)
	api.projects("default/TF")
	text, isErr := runTool(t, handleUpdateProjectV2, map[string]any{"project": "ZZ", "name": "X"})
	if !isErr || !strings.Contains(text, "no project ZZ") {
		t.Errorf("want an error naming the project, got %v: %s", isErr, text)
	}
}

func TestUpdateProject_RefusesMalformedCallsBeforeAnyRequest(t *testing.T) {
	api := newFakeAPI(t)
	many := make([]any, maxTargets+1)
	for i := range many {
		many[i] = map[string]any{"user": fmt.Sprintf("u%d@x.io", i), "role": "member"}
	}
	cases := map[string]map[string]any{
		"neither project nor create":   {"name": "X"},
		"both project and create":      {"project": "TF", "create": map[string]any{"key": "NP", "name": "N"}},
		"create without key":           {"create": map[string]any{"name": "N"}},
		"create with top-level name":   {"create": map[string]any{"key": "NP", "name": "N"}, "name": "Other"},
		"empty name":                   {"project": "TF", "name": " "},
		"nothing to do":                {"project": "TF"},
		"member without user":          {"project": "TF", "members": []any{map[string]any{"role": "admin"}}},
		"member role and remove":       {"project": "TF", "members": []any{map[string]any{"user": "a@x.io", "role": "admin", "remove": true}}},
		"member empty role":            {"project": "TF", "members": []any{map[string]any{"user": "a@x.io", "role": ""}}},
		"milestone create sans name":   {"project": "TF", "milestones": []any{map[string]any{"due_date": "2027-01-01"}}},
		"milestone change nothing":     {"project": "TF", "milestones": []any{map[string]any{"milestone": "v1"}}},
		"milestone empty reference":    {"project": "TF", "milestones": []any{map[string]any{"milestone": "", "name": "v2"}}},
		"milestone bad status":         {"project": "TF", "milestones": []any{map[string]any{"milestone": "v1", "status": "done"}}},
		"queue create sans queue_type": {"project": "TF", "queues": []any{map[string]any{"name": "Q"}}},
		"queue empty name":             {"project": "TF", "queues": []any{map[string]any{"queue": "Q", "name": ""}}},
		"members not a list":           {"project": "TF", "members": "ann"},
		"over the target limit":        {"project": "TF", "members": many},
	}
	for name, args := range cases {
		if text, isErr := runTool(t, handleUpdateProjectV2, args); !isErr {
			t.Errorf("%s: want a refusal, got %s", name, text)
		}
	}
	if got := api.requests(); len(got) != 0 {
		t.Errorf("malformed calls made requests: %v", got)
	}
}
