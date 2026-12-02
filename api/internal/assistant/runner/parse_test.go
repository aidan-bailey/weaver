package runner

import (
	"bufio"
	"os"
	"strings"
	"testing"

	"github.com/aidan-bailey/weaver/internal/assistant"
)

func parseFixture(t *testing.T, name string) []assistant.Event {
	t.Helper()
	f, err := os.Open("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	p := &Parser{}
	var out []assistant.Event
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 4<<20)
	for sc.Scan() {
		out = append(out, p.Line(sc.Bytes())...)
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func types(evs []assistant.Event) []assistant.EventType {
	out := make([]assistant.EventType, len(evs))
	for i, e := range evs {
		out[i] = e.Type
	}
	return out
}

func TestParser_Text(t *testing.T) {
	evs := parseFixture(t, "turn_text.jsonl")
	if len(evs) == 0 || evs[0].Type != assistant.EventSession || evs[0].SessionID == "" {
		t.Fatalf("first event must be session with an id: %+v", evs)
	}
	var deltas strings.Builder
	var done []assistant.Event
	for _, e := range evs {
		switch e.Type {
		case assistant.EventTextDelta:
			deltas.WriteString(e.Text)
		case assistant.EventTextDone:
			done = append(done, e)
		}
	}
	if deltas.Len() == 0 {
		t.Fatal("no text deltas")
	}
	if len(done) != 1 || done[0].Text != deltas.String() {
		t.Fatalf("text_done %+v, deltas %q", done, deltas.String())
	}
	if last := evs[len(evs)-1]; last.Type != assistant.EventTurnDone {
		t.Fatalf("last event %s, want turn_done", last.Type)
	}
}

func TestParser_ToolRead(t *testing.T) {
	evs := parseFixture(t, "turn_tool_read.jsonl")
	var started, finished *assistant.Event
	for i := range evs {
		switch evs[i].Type {
		case assistant.EventToolStarted:
			started = &evs[i]
		case assistant.EventToolFinished:
			finished = &evs[i]
		}
	}
	if started == nil || finished == nil {
		t.Fatalf("missing tool events: %v", types(evs))
	}
	if started.Tool != "read_thing" || finished.Tool != "read_thing" || finished.IsError {
		t.Fatalf("started %+v finished %+v", started, finished)
	}
	if started.ToolUseID == "" || started.ToolUseID != finished.ToolUseID {
		t.Fatalf("tool use ids differ: %q %q", started.ToolUseID, finished.ToolUseID)
	}
	if !strings.HasPrefix(started.Summary, "read_thing") {
		t.Fatalf("summary %q", started.Summary)
	}
}

func TestParser_ToolDenied(t *testing.T) {
	evs := parseFixture(t, "turn_tool_denied.jsonl")
	for _, e := range evs {
		if e.Type == assistant.EventToolFinished {
			if !e.IsError || e.Tool != "write_thing" {
				t.Fatalf("denied tool_finished %+v", e)
			}
			return
		}
	}
	t.Fatalf("no tool_finished: %v", types(evs))
}

func TestParser_MultiTurnSessionOnce(t *testing.T) {
	evs := parseFixture(t, "turn_multi.jsonl")
	sessions, turns := 0, 0
	for _, e := range evs {
		switch e.Type {
		case assistant.EventSession:
			sessions++
		case assistant.EventTurnDone:
			turns++
		}
	}
	if sessions != 1 || turns != 3 {
		t.Fatalf("sessions %d (want 1), turns %d (want 3)", sessions, turns)
	}
}

func TestParser_NotSignedInFixture(t *testing.T) {
	evs := parseFixture(t, "turn_not_signed_in.jsonl")
	var errs []assistant.Event
	for _, e := range evs {
		if e.Type == assistant.EventTextDone {
			t.Fatalf("an error message must not become a reply: %+v", e)
		}
		if e.Type == assistant.EventError {
			errs = append(errs, e)
		}
	}
	if len(errs) != 1 || errs[0].Code != assistant.ErrCodeNotSignedIn {
		t.Fatalf("want one not_signed_in error, got %+v", errs)
	}
	if last := evs[len(evs)-1]; last.Type != assistant.EventTurnDone {
		t.Fatalf("last event %s", last.Type)
	}
}

func TestParser_ResultError(t *testing.T) {
	p := &Parser{}
	evs := p.Line([]byte(`{"type":"result","is_error":true,"result":"Not logged in · Please run /login"}`))
	if got := types(evs); len(got) != 2 || got[0] != assistant.EventError || got[1] != assistant.EventTurnDone {
		t.Fatalf("got %v", got)
	}
	if evs[0].Code != assistant.ErrCodeNotSignedIn {
		t.Fatalf("code %q", evs[0].Code)
	}
	// The next turn starts clean: a later successful result has no error.
	evs = p.Line([]byte(`{"type":"result","is_error":false,"result":"ok"}`))
	if got := types(evs); len(got) != 1 || got[0] != assistant.EventTurnDone {
		t.Fatalf("got %v", got)
	}
}

func TestParser_IgnoresUnknown(t *testing.T) {
	p := &Parser{}
	for _, l := range []string{``, `not json`, `{"type":"mystery"}`, `{"type":"system","subtype":"status"}`, `{"type":"rate_limit_event"}`, `{"type":"assistant"}`, `{"type":"user","message":{"content":"plain text"}}`} {
		if evs := p.Line([]byte(l)); len(evs) != 0 {
			t.Errorf("%q gave %v", l, types(evs))
		}
	}
}

func TestClassifyError(t *testing.T) {
	cases := map[string]string{
		"Not logged in · Please run /login": assistant.ErrCodeNotSignedIn,
		"Invalid API key":                   assistant.ErrCodeNotSignedIn,
		"OAuth token has expired":           assistant.ErrCodeNotSignedIn,
		"Claude usage limit reached":        assistant.ErrCodeUsageLimit,
		"API Error: 429 rate_limit_error":   assistant.ErrCodeUsageLimit,
		"something exploded":                assistant.ErrCodeTurnFailed,
		"":                                  assistant.ErrCodeTurnFailed,
	}
	for in, want := range cases {
		if got := ClassifyError(in); got != want {
			t.Errorf("ClassifyError(%q) = %q, want %q", in, got, want)
		}
	}
}
