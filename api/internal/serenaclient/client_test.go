package serenaclient

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/mark3labs/mcp-go/mcp"

	"github.com/aidan-bailey/weaver/internal/model"
)

const shapesPath = "pkg/shapes/shapes.go"

// newClientFor returns a Client of the fake supervisor, with its token.
func newClientFor(f *fakeSupervisor) *Client {
	return New(Options{URL: f.URL, Token: fakeToken})
}

// answerWith makes find_symbol (and only it) answer with text.
func answerWith(f *fakeSupervisor, text string) {
	f.answer = func(tool string, _ map[string]any) (*mcp.CallToolResult, bool) {
		if tool != "find_symbol" {
			return nil, false
		}
		return mcp.NewToolResultText(text), true
	}
}

// symbolJSON is one find_symbol entry. With withChild, it has one member.
func symbolJSON(namePath, path string, line int, withChild bool) string {
	s := fmt.Sprintf(`{"name_path": %q, "kind": "Function", "relative_path": %q, "body_location": {"start_line": %d, "end_line": %d}`,
		namePath, path, line, line)
	if withChild {
		s += fmt.Sprintf(`, "children": {"Method": [{"name": "m", "body_location": {"start_line": %d, "end_line": %d}}]}`, line, line)
	}
	return s + "}"
}

func symbolListJSON(n int, withChild bool) string {
	parts := make([]string, n)
	for i := range parts {
		parts[i] = symbolJSON(fmt.Sprintf("S%04d", i), "a.go", i, withChild)
	}
	return "[" + strings.Join(parts, ",") + "]"
}

func TestClient_SendsFixtureArguments(t *testing.T) {
	f := newFakeSupervisor(t)
	c := newClientFor(f)
	id := uuid.New()

	ov, err := c.Overview(context.Background(), id, shapesPath)
	noErr(t, err)
	isTrue(t, len(ov.Symbols) > 0, "overview has symbols")

	found, err := c.Find(context.Background(), id, model.CodeSymbolQuery{Name: "Total", Body: true})
	noErr(t, err)
	length(t, found.Symbols, 1)
	notNil(t, found.Symbols[0].Body, "the body was asked for")

	refs, err := c.References(context.Background(), id, "Circle", shapesPath)
	noErr(t, err)
	isTrue(t, len(refs.References) > 0, "references")
}

func TestClient_ResultsCarryTheCommit(t *testing.T) {
	f := newFakeSupervisor(t)
	c := newClientFor(f)
	id := uuid.New()

	ov, err := c.Overview(context.Background(), id, shapesPath)
	noErr(t, err)
	equal(t, fakeCommit, ov.Commit)
	equal(t, shapesPath, ov.Path)

	found, err := c.Find(context.Background(), id, model.CodeSymbolQuery{Name: "Total", Body: true})
	noErr(t, err)
	equal(t, fakeCommit, found.Commit)

	refs, err := c.References(context.Background(), id, "Circle", shapesPath)
	noErr(t, err)
	equal(t, fakeCommit, refs.Commit)
}

func TestClient_BadAnswerNamesTheTool(t *testing.T) {
	f := newFakeSupervisor(t)
	c := newClientFor(f)
	answerWith(f, "hello")

	_, err := c.Find(context.Background(), uuid.New(), model.CodeSymbolQuery{Name: "x"})
	errorIs(t, err, ErrBadAnswer)
	contains(t, err.Error(), "find_symbol")
	contains(t, err.Error(), "hello")

	answerWith(f, strings.Repeat("x", 2000))
	_, err = c.Find(context.Background(), uuid.New(), model.CodeSymbolQuery{Name: "x"})
	errorIs(t, err, ErrBadAnswer)
	contains(t, err.Error(), strings.Repeat("x", 500))
	isTrue(t, !strings.Contains(err.Error(), strings.Repeat("x", 501)), "cut to 500 bytes")
}

// supervisorStatusCases are the statuses the supervisor answers with and what
// each becomes, whether it comes before the session opens or after.
var supervisorStatusCases = []struct {
	name   string
	code   int
	body   string
	state  string // the NotReadyError state, when it is one
	target error
}{
	{"not listed", 404, `{"error":"not found"}`, "not_listed", ErrNotReady},
	{"preparing", 503, `{"error":"preparing"}`, "preparing", ErrNotReady},
	{"starting", 503, `{"error":"starting"}`, "starting", ErrNotReady},
	{"error", 503, `{"error":"error"}`, "error", ErrNotReady},
	{"unsupported", 503, `{"error":"unsupported"}`, "", ErrUnsupported},
	{"another 503", 503, `{"error":"other"}`, "", ErrUnavailable},
	{"another 404", 404, `{"error":"somewhere else"}`, "", ErrUnavailable},
	{"bad gateway", 502, `{"error":"the code intelligence instance did not answer"}`, "", ErrUnavailable},
	{"unauthorized", 401, `{"error":"unauthorized"}`, "", ErrUnavailable},
	{"server error", 500, `oops`, "", ErrUnavailable},
}

// checkSupervisorStatus asserts err is what the case's status becomes.
func checkSupervisorStatus(t *testing.T, err error, state string, target error) {
	t.Helper()
	errorIs(t, err, target)
	if state != "" {
		var nr *NotReadyError
		asErr(t, err, &nr)
		equal(t, state, nr.State)
	}
}

func TestClient_SupervisorStatuses(t *testing.T) {
	for _, tt := range supervisorStatusCases {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeSupervisor(t)
			id := uuid.New()
			f.status[id] = statusAnswer{code: tt.code, body: tt.body}
			_, err := newClientFor(f).Overview(context.Background(), id, shapesPath)
			checkSupervisorStatus(t, err, tt.state, tt.target)
		})
	}
}

func TestClient_SupervisorStatusesOnTheToolCall(t *testing.T) {
	for _, tt := range supervisorStatusCases {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeSupervisor(t)
			id := uuid.New()
			f.callStatus = map[uuid.UUID]statusAnswer{id: {code: tt.code, body: tt.body}}
			c := newClientFor(f)
			_, err := c.Overview(context.Background(), id, shapesPath)
			checkSupervisorStatus(t, err, tt.state, tt.target)
			equal(t, 1, f.initializations(id))
			equal(t, 0, f.toolCallCount())

			// The failed call freed the slot: the next call reaches the supervisor.
			f.callStatus = nil
			_, err = c.Overview(context.Background(), id, shapesPath)
			noErr(t, err)
		})
	}
}

// A status on the DELETE comes after the answer was read, so the call keeps its
// result and frees the slot.
func TestClient_SupervisorStatusesOnTheDelete(t *testing.T) {
	for _, tt := range supervisorStatusCases {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeSupervisor(t)
			id := uuid.New()
			f.closeStatus = map[uuid.UUID]statusAnswer{id: {code: tt.code, body: tt.body}}
			c := newClientFor(f)
			_, err := c.Overview(context.Background(), id, shapesPath)
			noErr(t, err)
			for deadline := time.Now().Add(2 * time.Second); f.deleteCount(id) == 0 && time.Now().Before(deadline); {
				time.Sleep(10 * time.Millisecond)
			}
			equal(t, 1, f.deleteCount(id))

			_, err = c.Overview(context.Background(), id, shapesPath)
			noErr(t, err)
		})
	}
}

func TestClient_WrongToken(t *testing.T) {
	f := newFakeSupervisor(t)
	c := New(Options{URL: f.URL, Token: "wrong"})
	_, err := c.Overview(context.Background(), uuid.New(), shapesPath)
	errorIs(t, err, ErrUnavailable)
}

func TestClient_ConnectionRefused(t *testing.T) {
	f := newFakeSupervisor(t)
	url := f.URL
	f.Close()
	_, err := New(Options{URL: url, Token: fakeToken}).Overview(context.Background(), uuid.New(), shapesPath)
	errorIs(t, err, ErrUnavailable)
}

func TestClient_MissingCommitHeader(t *testing.T) {
	f := newFakeSupervisor(t)
	f.noCommit = true
	_, err := newClientFor(f).Overview(context.Background(), uuid.New(), shapesPath)
	errorIs(t, err, ErrUnavailable)
}

func TestClient_ToolErrorsAreClassified(t *testing.T) {
	f := newFakeSupervisor(t)
	c := newClientFor(f)
	id := uuid.New()

	_, err := c.References(context.Background(), id, "Nope", shapesPath)
	errorIs(t, err, ErrSymbolNotFound)

	_, err = c.References(context.Background(), id, "Area", shapesPath)
	errorIs(t, err, ErrAmbiguous)
	var amb *AmbiguousError
	asErr(t, err, &amb)
	isTrue(t, len(amb.Candidates) > 1, "candidates are named")
}

func TestClient_ResponseOverReadCap(t *testing.T) {
	f := newFakeSupervisor(t)
	answerWith(f, strings.Repeat("a", maxResponseBytes+1))
	_, err := newClientFor(f).Find(context.Background(), uuid.New(), model.CodeSymbolQuery{Name: "x"})
	errorIs(t, err, ErrTooLarge)
}

func TestClient_SerenaTooLongAnswer(t *testing.T) {
	f := newFakeSupervisor(t)
	answerWith(f, "The answer is too long (2000000 characters). Shortened result:\n[]")
	_, err := newClientFor(f).Find(context.Background(), uuid.New(), model.CodeSymbolQuery{Name: "x"})
	errorIs(t, err, ErrTooLarge)
}

func TestClient_OverviewCap(t *testing.T) {
	f := newFakeSupervisor(t)
	c := newClientFor(f)

	answerWith(f, symbolListJSON(600, true))
	got, err := c.Overview(context.Background(), uuid.New(), "a.go")
	noErr(t, err)
	length(t, got.Symbols, 500)
	isTrue(t, got.Truncated, "600 symbols with a member each pass 1000 entries")
	length(t, got.Symbols[499].Children, 1)

	answerWith(f, symbolListJSON(400, true))
	got, err = c.Overview(context.Background(), uuid.New(), "a.go")
	noErr(t, err)
	length(t, got.Symbols, 400)
	isTrue(t, !got.Truncated, "800 entries fit")
}

func TestCapEntries_CutsMembersPartWay(t *testing.T) {
	kids := []model.CodeSymbol{{Name: "a"}, {Name: "b"}, {Name: "c"}}
	in := []model.CodeSymbol{{Name: "S1", Children: kids}, {Name: "S2"}}

	out, truncated := capEntries(in, 3)
	isTrue(t, truncated, "the third entry is the second member")
	length(t, out, 1)
	length(t, out[0].Children, 2)

	out, truncated = capEntries(in, 5)
	isTrue(t, !truncated, "five entries are all there are")
	length(t, out, 2)
	length(t, out[0].Children, 3)

	out, truncated = capEntries(in, 4)
	isTrue(t, truncated, "S2 is left out")
	length(t, out, 1)
	length(t, out[0].Children, 3)
}

func TestClient_FindCaps(t *testing.T) {
	f := newFakeSupervisor(t)
	c := newClientFor(f)

	answerWith(f, symbolListJSON(150, false))
	got, err := c.Find(context.Background(), uuid.New(), model.CodeSymbolQuery{Name: "S", Substring: true})
	noErr(t, err)
	length(t, got.Symbols, MaxFindSymbols)
	isTrue(t, got.Truncated, "150 matches pass 100")

	var parts []string
	for i := 0; i < 4; i++ {
		body, _ := json.Marshal(strings.Repeat("b", 100<<10))
		parts = append(parts, fmt.Sprintf(`{"name_path": "B%d", "kind": "Function", "relative_path": "a.go", "body_location": {"start_line": %d, "end_line": %d}, "body": %s}`, i, i, i, body))
	}
	answerWith(f, "["+strings.Join(parts, ",")+"]")
	got, err = c.Find(context.Background(), uuid.New(), model.CodeSymbolQuery{Name: "B", Body: true, Substring: true})
	noErr(t, err)
	length(t, got.Symbols, 4)
	notNil(t, got.Symbols[0].Body, "first body")
	notNil(t, got.Symbols[1].Body, "second body")
	isNil(t, got.Symbols[2].Body, "third body is over the budget")
	isNil(t, got.Symbols[3].Body, "fourth body")
	isTrue(t, got.Truncated, "bodies were dropped")
}

func TestClient_ReferencesCap(t *testing.T) {
	f := newFakeSupervisor(t)
	var parts []string
	for i := 0; i < 250; i++ {
		parts = append(parts, fmt.Sprintf(`{"name_path": "f%03d", "body_location": {"start_line": %d, "end_line": %d}, "content_around_reference": "  >   %d:x"}`, i, i, i, i))
	}
	text := `{"a.go": {"Function": [` + strings.Join(parts, ",") + `]}}`
	f.answer = func(tool string, _ map[string]any) (*mcp.CallToolResult, bool) {
		return mcp.NewToolResultText(text), tool == "find_referencing_symbols"
	}
	got, err := newClientFor(f).References(context.Background(), uuid.New(), "X", "a.go")
	noErr(t, err)
	length(t, got.References, MaxReferences)
	isTrue(t, got.Truncated, "250 references pass 200")
}

func TestClient_FindOrderIsStable(t *testing.T) {
	f := newFakeSupervisor(t)
	answerWith(f, "["+strings.Join([]string{
		symbolJSON("Z", "b.go", 3, false),
		symbolJSON("Y", "a.go", 3, false),
		symbolJSON("X", "a.go", 3, false),
	}, ",")+"]")
	got, err := newClientFor(f).Find(context.Background(), uuid.New(), model.CodeSymbolQuery{Name: "x", Substring: true})
	noErr(t, err)
	var order []string
	for _, s := range got.Symbols {
		order = append(order, s.Path+":"+s.NamePath)
	}
	equal(t, []string{"a.go:X", "a.go:Y", "b.go:Z"}, order)
}

func TestClient_ClosesTheSession(t *testing.T) {
	f := newFakeSupervisor(t)
	id := uuid.New()
	_, err := newClientFor(f).Overview(context.Background(), id, shapesPath)
	noErr(t, err)
	equal(t, 1, f.initializations(id))
	for deadline := time.Now().Add(2 * time.Second); f.deleteCount(id) == 0 && time.Now().Before(deadline); {
		time.Sleep(10 * time.Millisecond)
	}
	equal(t, 1, f.deleteCount(id))
}

func TestClient_DeadlineBeforeTheCall(t *testing.T) {
	f := newFakeSupervisor(t)
	// The supervisor does not answer until the client gives up.
	f.hook = func(_ http.ResponseWriter, r *http.Request) bool {
		// The server notices a closed connection only once it has read the body.
		_, _ = io.Copy(io.Discard, r.Body)
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
		return false
	}
	c := New(Options{URL: f.URL, Token: fakeToken, Deadline: 200 * time.Millisecond})

	start := time.Now()
	_, err := c.Overview(context.Background(), uuid.New(), shapesPath)
	errorIs(t, err, ErrBusy)
	isTrue(t, time.Since(start) < time.Second, "the deadline ends the call")
	equal(t, 0, f.toolCallCount())
}

func TestClient_DeadlineAfterTheSessionOpens(t *testing.T) {
	f := newFakeSupervisor(t)
	c := New(Options{URL: f.URL, Token: fakeToken, Deadline: 100 * time.Millisecond})
	// The deadline passes between the session opening and the tool call.
	c.afterInitialize = func() { time.Sleep(300 * time.Millisecond) }
	id := uuid.New()

	_, err := c.Overview(context.Background(), id, shapesPath)
	errorIs(t, err, ErrBusy)
	isTrue(t, !errors.Is(err, ErrWarming), "no tool call was sent, so none is held")
	time.Sleep(100 * time.Millisecond)
	equal(t, 0, f.toolCallCount())

	// The slot is free: the next call is not turned away as warming.
	c.afterInitialize = nil
	_, err = c.Overview(context.Background(), id, shapesPath)
	noErr(t, err)
}

func TestClient_CallerCancelsBeforeTheCall(t *testing.T) {
	f := newFakeSupervisor(t)
	c := newClientFor(f)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// The caller goes away between the session opening and the tool call.
	c.afterInitialize = cancel
	id := uuid.New()

	err := callOverview(c, ctx, id)
	errorIs(t, err, ErrBusy)
	errorIs(t, err, context.Canceled)
	isTrue(t, !errors.Is(err, ErrWarming), "no tool call was sent, so none is held")
	equal(t, 0, f.toolCallCount())

	// The slot is free: the next call is not turned away as warming.
	c.afterInitialize = nil
	noErr(t, callOverview(c, context.Background(), id))
	equal(t, 1, f.toolCallCount())
}

func TestClient_DeadlineDuringTheCall(t *testing.T) {
	f := newFakeSupervisor(t)
	f.block = make(chan struct{})
	t.Cleanup(func() { close(f.block) })
	c := New(Options{URL: f.URL, Token: fakeToken, Deadline: 200 * time.Millisecond})

	_, err := c.Overview(context.Background(), uuid.New(), shapesPath)
	errorIs(t, err, ErrWarming)
	isTrue(t, !errors.Is(err, ErrBusy), "the tool call had been sent")
	equal(t, 1, f.toolCallCount())
}
