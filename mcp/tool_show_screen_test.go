package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// screenReply is the fake's answer to POST /api/v1/assistant/screens: the data
// of the API's AssistantScreenCreated (api/internal/model/assistant_screen.go),
// which has no html.
func screenReply() map[string]any {
	return map[string]any{
		"id": "0190a000-0000-7000-8000-000000000001", "number": 3, "title": "Layouts",
		"bytes": 20, "created_at": "2026-12-15T10:00:00Z",
	}
}

func TestShowScreen_PostsAndNamesTheNumber(t *testing.T) {
	api := newFakeAPI(t)
	api.on("POST /api/v1/assistant/screens", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusCreated)
		writeAPIData(w, screenReply(), nil)
	})

	text, isErr := runTool(t, handleShowScreen, map[string]any{"title": "Layouts", "html": `<h2>Pick one</h2>`})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	want := `Showed screen 3 ("Layouts") beside the chat. The user's clicks on it reach you with their next message.`
	if text != want {
		t.Errorf("result = %q, want %q", text, want)
	}
	calls := api.sent("POST /api/v1/assistant/screens")
	if len(calls) != 1 {
		t.Fatalf("made %d requests, want 1: %v", len(calls), api.requests())
	}
	got := bodyOf(t, calls[0])
	if len(got) != 2 || got["title"] != "Layouts" || got["html"] != "<h2>Pick one</h2>" {
		t.Errorf("body = %s", calls[0].Body)
	}
}

func TestShowScreen_RefusesBeforeAnyRequest(t *testing.T) {
	cases := []struct {
		name string
		args map[string]any
		want string
	}{
		{"missing title", map[string]any{"html": "<p>x</p>"}, "title"},
		{"blank title", map[string]any{"title": "  \t ", "html": "<p>x</p>"}, "title"},
		{"title of control characters", map[string]any{"title": "\x01 \x7f", "html": "<p>x</p>"}, "title"},
		{"81-rune title", map[string]any{"title": strings.Repeat("é", 81), "html": "<p>x</p>"}, "title"},
		{"empty html", map[string]any{"title": "T", "html": ""}, "html"},
		{"html over the cap", map[string]any{"title": "T", "html": strings.Repeat("a", 262145)}, "html"},
		{"unknown key", map[string]any{"title": "T", "html": "<p>x</p>", "chat": "other"}, `"chat"`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			api := newFakeAPI(t)
			text, isErr := runTool(t, handleShowScreen, tc.args)
			if !isErr || !strings.Contains(text, tc.want) {
				t.Errorf("want an error naming %s, got %v: %.200s", tc.want, isErr, text)
			}
			if n := len(api.requests()); n != 0 {
				t.Errorf("made %d requests, want none", n)
			}
		})
	}
}

func TestShowScreen_AcceptsTheLimits(t *testing.T) {
	api := newFakeAPI(t)
	api.on("POST /api/v1/assistant/screens", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusCreated)
		writeAPIData(w, screenReply(), nil)
	})
	text, isErr := runTool(t, handleShowScreen, map[string]any{"title": strings.Repeat("é", 80), "html": strings.Repeat("a", 262144)})
	if isErr {
		t.Fatalf("error result: %.200s", text)
	}
}

// The title is cleaned as the API cleans it (model.NormalizeScreenTitle)
// before its length is checked, so control characters neither count toward
// the cap nor reach the API.
func TestShowScreen_CleansTheTitleBeforeCountingIt(t *testing.T) {
	api := newFakeAPI(t)
	api.on("POST /api/v1/assistant/screens", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusCreated)
		writeAPIData(w, screenReply(), nil)
	})
	clean := strings.Repeat("é", 80)
	text, isErr := runTool(t, handleShowScreen, map[string]any{"title": " \x01" + clean + "\n", "html": "<p>x</p>"})
	if isErr {
		t.Fatalf("error result: %.200s", text)
	}
	calls := api.sent("POST /api/v1/assistant/screens")
	if len(calls) != 1 {
		t.Fatalf("made %d requests, want 1: %v", len(calls), api.requests())
	}
	if got := bodyOf(t, calls[0])["title"]; got != clean {
		t.Errorf("sent title %q, want it without the control characters", got)
	}
}

func TestShowScreen_PrintsATitleWithQuotesAsWritten(t *testing.T) {
	api := newFakeAPI(t)
	api.on("POST /api/v1/assistant/screens", func(w http.ResponseWriter, _ *http.Request) {
		reply := screenReply()
		reply["title"] = `Say "hi"`
		w.WriteHeader(http.StatusCreated)
		writeAPIData(w, reply, nil)
	})
	text, isErr := runTool(t, handleShowScreen, map[string]any{"title": `Say "hi"`, "html": "<p>x</p>"})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	if want := `Showed screen 3 ("Say "hi"") beside the chat.`; !strings.HasPrefix(text, want) {
		t.Errorf("result = %q, want it to start %q", text, want)
	}
}

func TestShowScreen_PassesTheAPIError(t *testing.T) {
	api := newFakeAPI(t)
	api.on("POST /api/v1/assistant/screens", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{
			"code": "forbidden", "error_key": "assistant_screens_no_chat", "message": "screens need a chat's own key",
		}})
	})
	text, isErr := runTool(t, handleShowScreen, map[string]any{"title": "T", "html": "<p>x</p>"})
	if !isErr || !strings.Contains(text, "assistant_screens_no_chat") || !strings.Contains(text, "HTTP 403") {
		t.Errorf("want the API's error with its key, got %v: %s", isErr, text)
	}
}
