package runner

import (
	"bufio"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/aidan-bailey/weaver/internal/assistant"
)

const (
	lineOne = "11111111-1111-4111-8111-111111111111"
	lineTwo = "22222222-2222-4222-8222-222222222222"
)

// parseFixture is the events of a recorded stream, in order.
func parseFixture(t *testing.T, name string) []assistant.Event {
	t.Helper()
	var out []assistant.Event
	for _, o := range parseOutputs(t, name) {
		out = append(out, o.Events...)
	}
	return out
}

// parseOutputs is what one Parser makes of each line of a recorded stream.
func parseOutputs(t *testing.T, name string) []Output {
	t.Helper()
	f, err := os.Open("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	p := &Parser{}
	var out []Output
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 4<<20)
	for sc.Scan() {
		out = append(out, p.Line(sc.Bytes()))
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
	evs := p.Line([]byte(`{"type":"result","is_error":true,"result":"Not logged in · Please run /login"}`)).Events
	if got := types(evs); len(got) != 2 || got[0] != assistant.EventError || got[1] != assistant.EventTurnDone {
		t.Fatalf("got %v", got)
	}
	if evs[0].Code != assistant.ErrCodeNotSignedIn {
		t.Fatalf("code %q", evs[0].Code)
	}
	// The next turn starts clean: a later successful result has no error.
	evs = p.Line([]byte(`{"type":"result","is_error":false,"result":"ok"}`)).Events
	if got := types(evs); len(got) != 1 || got[0] != assistant.EventTurnDone {
		t.Fatalf("got %v", got)
	}
}

// An error the reply already reported silences its own result only: the next
// turn's failure is reported again.
func TestParser_TurnErrorResetsEachTurn(t *testing.T) {
	p := &Parser{}
	failed := []byte(`{"type":"result","is_error":true,"result":"Not logged in"}`)
	first := p.Line([]byte(`{"type":"assistant","error":"authentication_failed"}`)).Events
	first = append(first, p.Line(failed).Events...)
	want := []assistant.EventType{assistant.EventError, assistant.EventTurnDone}
	if got := types(first); !slices.Equal(got, want) {
		t.Fatalf("first turn %v, want %v", got, want)
	}
	if got := types(p.Line(failed).Events); !slices.Equal(got, want) {
		t.Fatalf("second turn %v, want %v", got, want)
	}
}

func TestParser_IgnoresUnknown(t *testing.T) {
	p := &Parser{}
	for _, l := range []string{``, `not json`, `{"type":"mystery"}`, `{"type":"system","subtype":"status"}`, `{"type":"rate_limit_event"}`, `{"type":"assistant"}`, `{"type":"control_response"}`, `{"type":"command_lifecycle"}`, `{"type":"user","message":{"content":"plain text"}}`} {
		if out := p.Line([]byte(l)); len(out.Events) != 0 || out.Line != nil || out.Control != nil || out.TurnEnd != nil {
			t.Errorf("%q gave %+v", l, out)
		}
	}
}

// turnsOf splits events into turns, each ending with its turn_done.
func turnsOf(evs []assistant.Event) [][]assistant.Event {
	var turns [][]assistant.Event
	start := 0
	for i, e := range evs {
		if e.Type == assistant.EventTurnDone {
			turns = append(turns, evs[start:i+1])
			start = i + 1
		}
	}
	return turns
}

// checkStoppedTurn checks that a turn ends with its cut text and a stopped
// turn_done, has one stopped text_done and reports no error.
func checkStoppedTurn(t *testing.T, turn []assistant.Event, text string) {
	t.Helper()
	if len(turn) < 2 {
		t.Fatalf("stopped turn too short: %+v", turn)
	}
	done, last := turn[len(turn)-2], turn[len(turn)-1]
	if done.Type != assistant.EventTextDone || !done.Stopped || done.Text != text {
		t.Fatalf("want a stopped text_done %q, got %+v", text, done)
	}
	if last.Type != assistant.EventTurnDone || !last.Stopped {
		t.Fatalf("want a stopped turn_done, got %+v", last)
	}
	stopped := 0
	for _, e := range turn {
		if e.Type == assistant.EventTextDone && e.Stopped {
			stopped++
		}
		if e.Type == assistant.EventError {
			t.Fatalf("a stopped turn is not an error: %+v", e)
		}
	}
	if stopped != 1 {
		t.Fatalf("stopped text_done count %d, want 1: %v", stopped, types(turn))
	}
}

// checkPlainTurn checks that nothing in a turn is marked stopped.
func checkPlainTurn(t *testing.T, turn []assistant.Event) {
	t.Helper()
	for _, e := range turn {
		if e.Stopped || e.Type == assistant.EventError {
			t.Fatalf("the turn after a stop must run as usual: %+v", e)
		}
	}
}

func TestParser_InterruptText(t *testing.T) {
	turns := turnsOf(parseFixture(t, "turn_interrupt_text.jsonl"))
	if len(turns) != 2 {
		t.Fatalf("turns %d, want 2", len(turns))
	}
	var deltas strings.Builder
	for _, e := range turns[0] {
		if e.Type == assistant.EventTextDelta {
			deltas.WriteString(e.Text)
		}
	}
	if deltas.Len() == 0 {
		t.Fatal("no text deltas")
	}
	checkStoppedTurn(t, turns[0], deltas.String())
	checkPlainTurn(t, turns[1])
}

func TestParser_InterruptTool(t *testing.T) {
	turns := turnsOf(parseFixture(t, "turn_interrupt_tool.jsonl"))
	if len(turns) != 2 {
		t.Fatalf("turns %d, want 2", len(turns))
	}
	checkStoppedTurn(t, turns[0], "")
	checkPlainTurn(t, turns[1])
}

func TestParser_InterruptBeforeText(t *testing.T) {
	turns := turnsOf(parseFixture(t, "turn_interrupt_before_text.jsonl"))
	if len(turns) != 2 {
		t.Fatalf("turns %d, want 2", len(turns))
	}
	checkStoppedTurn(t, turns[0], "")
	checkPlainTurn(t, turns[1])
}

// Each result starts the next turn clean: a turn stopped with no text of its
// own gets the empty text_done although the one before it had a cut text.
func TestParser_StoppedTextResetsEachTurn(t *testing.T) {
	p := &Parser{}
	first := p.Line([]byte(`{"type":"assistant","aborted":true,"message":{"content":[{"type":"text","text":"cut"}]}}`)).Events
	stop := []byte(`{"type":"result","is_error":true,"terminal_reason":"aborted_streaming"}`)
	checkStoppedTurn(t, append(first, p.Line(stop).Events...), "cut")
	checkStoppedTurn(t, p.Line(stop).Events, "")
}

// lineStates is the command_lifecycle lines of a stream, in order.
func lineStates(outs []Output) []LineState {
	var states []LineState
	for _, o := range outs {
		if o.Line != nil {
			states = append(states, *o.Line)
		}
	}
	return states
}

func turnEnds(outs []Output) []TurnEnd {
	var ends []TurnEnd
	for _, o := range outs {
		if o.TurnEnd != nil {
			ends = append(ends, *o.TurnEnd)
		}
	}
	return ends
}

func TestParser_LineStates(t *testing.T) {
	t.Run("a line joins the running turn", func(t *testing.T) {
		outs := parseOutputs(t, "turn_midturn_uuid.jsonl")
		want := []LineState{
			{lineOne, "queued"}, {lineOne, "started"}, {lineTwo, "queued"},
			{lineTwo, "started"}, {lineTwo, "completed"}, {lineOne, "completed"},
		}
		if got := lineStates(outs); !slices.Equal(got, want) {
			t.Fatalf("line states\n got %v\nwant %v", got, want)
		}
		ends := turnEnds(outs)
		if len(ends) != 1 || ends[0].Stopped || !slices.Equal(ends[0].Lines, []string{lineOne, lineTwo}) {
			t.Fatalf("turn ends %+v", ends)
		}
	})

	t.Run("cancel_queued drops the waiting line", func(t *testing.T) {
		outs := parseOutputs(t, "turn_interrupt_cancel_queued.jsonl")
		var states []string
		for _, s := range lineStates(outs) {
			if s.ID == lineTwo {
				states = append(states, s.State)
			}
		}
		if !slices.Equal(states, []string{"queued", "cancelled"}) {
			t.Fatalf("dropped line states %v", states)
		}
		var answers []ControlAnswer
		for _, o := range outs {
			if o.Control != nil {
				answers = append(answers, *o.Control)
			}
		}
		if len(answers) != 1 || answers[0].RequestID != "spike-1" || !answers[0].OK ||
			!slices.Equal(answers[0].Cancelled, []string{lineTwo}) {
			t.Fatalf("control answers %+v", answers)
		}
		if ends := turnEnds(outs); len(ends) != 2 || !ends[0].Stopped || ends[1].Stopped {
			t.Fatalf("turn ends %+v", ends)
		}
	})
}

func TestParser_ControlError(t *testing.T) {
	p := &Parser{}
	got := p.Line([]byte(`{"type":"control_response","response":{"subtype":"error","request_id":"r9","error":"no"}}`)).Control
	if got == nil || got.RequestID != "r9" || got.OK || got.Cancelled != nil {
		t.Fatalf("got %+v", got)
	}
}

// A turn that fails leaves its line cancelled, as a stopped one does: only
// terminal_reason tells them apart.
func TestParser_FailedTurnIsNotStopped(t *testing.T) {
	outs := parseOutputs(t, "turn_uuid_not_signed_in.jsonl")
	turns := turnsOf(parseFixture(t, "turn_uuid_not_signed_in.jsonl"))
	if len(turns) != 2 {
		t.Fatalf("turns %d, want 2", len(turns))
	}
	for i, turn := range turns {
		var errs []assistant.Event
		for _, e := range turn {
			if e.Type == assistant.EventError {
				errs = append(errs, e)
			}
		}
		if len(errs) != 1 || errs[0].Code != assistant.ErrCodeNotSignedIn {
			t.Fatalf("turn %d: want one not_signed_in error, got %+v", i, errs)
		}
		if last := turn[len(turn)-1]; last.Stopped {
			t.Fatalf("turn %d: a failed turn is not stopped: %+v", i, last)
		}
	}
	ends := turnEnds(outs)
	if len(ends) != 2 || ends[0].Stopped || !slices.Equal(ends[0].Lines, []string{lineOne}) {
		t.Fatalf("turn ends %+v", ends)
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
