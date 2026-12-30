package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

const tok = "runner-token"

func fakeRunner(t *testing.T, h http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+tok {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		h(w, r)
	}))
	t.Cleanup(srv.Close)
	return NewClient(srv.URL+"/", tok)
}

func jsonError(w http.ResponseWriter, status int, code string) {
	w.WriteHeader(status)
	_, _ = fmt.Fprintf(w, `{"error":%q}`, code)
}

func TestClient_Status(t *testing.T) {
	c := fakeRunner(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/v1/status" {
			t.Errorf("%s %s", r.Method, r.URL.Path)
		}
		_, _ = io.WriteString(w, `{"signed_in":true,"version":"2.1.334","tool_sets":["assistant","reader"]}`)
	})
	st, err := c.Status(context.Background())
	if err != nil || !st.SignedIn || st.Version != "2.1.334" {
		t.Fatalf("%+v %v", st, err)
	}
	if want := []string{"assistant", "reader"}; !slices.Equal(st.ToolSets, want) {
		t.Fatalf("tool_sets %v, want %v", st.ToolSets, want)
	}
}

func TestClient_Live(t *testing.T) {
	u := uuid.New()
	c := fakeRunner(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprintf(w, `{"epoch":"e1","conversations":[{"conversation_id":%q,"last_seq":7,"turn_in_flight":true}]}`, u)
	})
	l, err := c.Live(context.Background())
	if err != nil || l.Epoch != "e1" || len(l.Conversations) != 1 || l.Conversations[0].ConversationID != u || l.Conversations[0].LastSeq != 7 {
		t.Fatalf("%+v %v", l, err)
	}
}

func TestClient_Line(t *testing.T) {
	conv, line := uuid.New(), uuid.New()
	answer := func(w http.ResponseWriter) {
		_, _ = io.WriteString(w, `{"epoch":"e1","last_seq":9,"state":"ended","after":4}`)
	}
	c := fakeRunner(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/v1/conversations/"+conv.String()+"/lines/"+line.String() {
			t.Errorf("%s %s", r.Method, r.URL.Path)
		}
		answer(w)
	})
	ans, err := c.Line(context.Background(), conv, line)
	if want := (LineAnswer{Epoch: "e1", LastSeq: 9, State: LineEnded, After: 4}); err != nil || ans != want {
		t.Fatalf("%+v %v, want %+v", ans, err, want)
	}
	// Whatever else comes back is an error, so it never reads as "never given".
	for name, bad := range map[string]func(w http.ResponseWriter){
		"no such route": func(w http.ResponseWriter) { http.Error(w, "404 page not found", http.StatusNotFound) },
		"in pain":       func(w http.ResponseWriter) { w.WriteHeader(http.StatusBadGateway) },
		"unreadable":    func(w http.ResponseWriter) { _, _ = io.WriteString(w, "nope") },
	} {
		answer = bad
		if _, err := c.Line(context.Background(), conv, line); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestClient_SendTurn(t *testing.T) {
	u := uuid.New()
	c := fakeRunner(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/conversations/"+u.String()+"/turns" {
			t.Errorf("%s %s", r.Method, r.URL.Path)
		}
		body, _ := io.ReadAll(r.Body)
		var raw map[string]json.RawMessage
		var req TurnRequest
		_ = json.Unmarshal(body, &raw)
		_ = json.Unmarshal(body, &req)
		switch req.Text {
		case "toolset":
			if string(raw["toolset"]) != `"reader"` {
				t.Errorf("toolset %s, want \"reader\"", raw["toolset"])
			}
			w.WriteHeader(http.StatusAccepted)
			_, _ = io.WriteString(w, `{"epoch":"e2","after":1}`)
		case "default toolset":
			if _, ok := raw["toolset"]; ok {
				t.Errorf("an empty tool set is sent as %s", raw["toolset"])
			}
			w.WriteHeader(http.StatusAccepted)
			_, _ = io.WriteString(w, `{"epoch":"e2","after":1}`)
		case "busy":
			jsonError(w, http.StatusConflict, "turn_in_flight")
		case "nokey":
			jsonError(w, http.StatusConflict, "key_required")
		default:
			w.WriteHeader(http.StatusAccepted)
			_, _ = io.WriteString(w, `{"epoch":"e2","after":41}`)
		}
	})
	acc, err := c.SendTurn(context.Background(), u, TurnRequest{Text: "hi", WeaverAPIKey: "k"})
	if err != nil || acc.Epoch != "e2" || acc.After != 41 {
		t.Fatalf("%+v %v", acc, err)
	}
	for _, req := range []TurnRequest{{Text: "toolset", ToolSet: "reader"}, {Text: "default toolset"}} {
		if _, err := c.SendTurn(context.Background(), u, req); err != nil {
			t.Fatalf("%q: %v", req.Text, err)
		}
	}
	if _, err := c.SendTurn(context.Background(), u, TurnRequest{Text: "busy"}); !errors.Is(err, ErrTurnInFlight) {
		t.Fatalf("busy: %v", err)
	}
	if _, err := c.SendTurn(context.Background(), u, TurnRequest{Text: "nokey"}); !errors.Is(err, ErrKeyRequired) {
		t.Fatalf("nokey: %v", err)
	}
}

func TestClient_AnswerAndStop(t *testing.T) {
	u := uuid.New()
	c := fakeRunner(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/approvals/ok"):
			var a ApprovalAnswer
			_ = json.NewDecoder(r.Body).Decode(&a)
			if !a.Allow || !a.ForChat {
				t.Errorf("answer %+v", a)
			}
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/approvals/gone"):
			jsonError(w, http.StatusConflict, "approval_gone")
		case r.Method == http.MethodDelete && r.URL.Path == "/v1/conversations/"+u.String():
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
	})
	if err := c.Answer(context.Background(), u, "ok", ApprovalAnswer{Allow: true, ForChat: true}); err != nil {
		t.Fatal(err)
	}
	if err := c.Answer(context.Background(), u, "gone", ApprovalAnswer{}); !errors.Is(err, ErrApprovalGone) {
		t.Fatalf("gone: %v", err)
	}
	if err := c.Stop(context.Background(), u); err != nil {
		t.Fatal(err)
	}
}

func TestClient_ErrorMapping(t *testing.T) {
	u := uuid.New()
	c := fakeRunner(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/status":
			w.WriteHeader(http.StatusBadGateway)
		case "/v1/conversations/" + u.String() + "/turns":
			jsonError(w, http.StatusBadRequest, "unknown_toolset")
		default:
			jsonError(w, http.StatusNotFound, "no_conversation")
		}
	})
	if _, err := c.Status(context.Background()); !errors.Is(err, ErrRunnerUnreachable) {
		t.Fatalf("5xx: %v", err)
	}
	if err := c.Events(context.Background(), u, 0, func(Event) error { return nil }); !errors.Is(err, ErrNoConversation) {
		t.Fatalf("404: %v", err)
	}
	if _, err := c.SendTurn(context.Background(), u, TurnRequest{Text: "x", ToolSet: "full"}); !errors.Is(err, ErrUnknownToolSet) {
		t.Fatalf("400 unknown_toolset: %v", err)
	}
	bad := NewClient(c.baseURL, "wrong")
	if _, err := bad.Status(context.Background()); !errors.Is(err, ErrRunnerUnauthorized) {
		t.Fatalf("401: %v", err)
	}
	down := NewClient("http://127.0.0.1:1", tok)
	if _, err := down.Live(context.Background()); !errors.Is(err, ErrRunnerUnreachable) {
		t.Fatalf("dial: %v", err)
	}
}

func TestClient_Events(t *testing.T) {
	u := uuid.New()
	c := fakeRunner(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/conversations/"+u.String()+"/events" || r.URL.Query().Get("after") != "4" {
			t.Errorf("%s ?%s", r.URL.Path, r.URL.RawQuery)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, ": ping\n\n")
		_, _ = io.WriteString(w, "id: 5\nevent: text_delta\ndata: {\"seq\":5,\"type\":\"text_delta\",\"text\":\"Hel\"}\n\n")
		_, _ = io.WriteString(w, ": ping\n\n")
		_, _ = io.WriteString(w, "id: 6\nevent: turn_done\ndata: {\"seq\":6,\"type\":\"turn_done\"}\n\n")
		_, _ = io.WriteString(w, "id: 7\nevent: process_exited\ndata: {\"seq\":7,\"type\":\"process_exited\"}\n\n")
	})
	var got []Event
	err := c.Events(context.Background(), u, 4, func(e Event) error {
		got = append(got, e)
		return nil
	})
	if err != nil {
		t.Fatalf("stream end should return nil, got %v", err)
	}
	if len(got) != 3 || got[0].Seq != 5 || got[0].Text != "Hel" || got[1].Type != EventTurnDone || got[2].Type != EventProcessExited {
		t.Fatalf("events %+v", got)
	}

	stop := errors.New("stop")
	got = nil
	err = c.Events(context.Background(), u, 4, func(e Event) error {
		got = append(got, e)
		return stop
	})
	if !errors.Is(err, stop) || len(got) != 1 {
		t.Fatalf("fn error should end the stream: %v, %d events", err, len(got))
	}
}

func TestClient_SendTurnAPIKeyMissing(t *testing.T) {
	c := fakeRunner(t, func(w http.ResponseWriter, _ *http.Request) {
		jsonError(w, http.StatusConflict, "api_key_missing")
	})
	if _, err := c.SendTurn(context.Background(), uuid.New(), TurnRequest{Text: "x", Auth: AuthAPIKey}); !errors.Is(err, ErrAPIKeyMissing) {
		t.Fatalf("err %v, want ErrAPIKeyMissing", err)
	}
}

func TestClient_Interrupt(t *testing.T) {
	u := uuid.New()
	answer := func(w http.ResponseWriter) { _, _ = io.WriteString(w, `{"interrupted":true,"cancelled":["l2"]}`) }
	var bodies []string
	c := fakeRunner(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/conversations/"+u.String()+"/interrupt" {
			t.Errorf("%s %s", r.Method, r.URL.Path)
		}
		b, _ := io.ReadAll(r.Body)
		bodies = append(bodies, string(b))
		answer(w)
	})
	res, err := c.Interrupt(context.Background(), u, true)
	if err != nil || !res.Interrupted || res.Killed || !slices.Equal(res.Cancelled, []string{"l2"}) {
		t.Fatalf("%+v %v", res, err)
	}
	if _, err := c.Interrupt(context.Background(), u, false); err != nil {
		t.Fatal(err)
	}
	if want := []string{`{"cancel_queued":true}`, `{"cancel_queued":false}`}; !slices.Equal(bodies, want) {
		t.Fatalf("bodies %q, want %q", bodies, want)
	}

	// A runner with no such route answers as chi does; its own errors are JSON.
	cases := map[string]struct {
		answer func(w http.ResponseWriter)
		want   error
	}{
		"no such route":     {func(w http.ResponseWriter) { http.Error(w, "404 page not found", http.StatusNotFound) }, ErrSteerUnsupported},
		"no such method":    {func(w http.ResponseWriter) { w.WriteHeader(http.StatusMethodNotAllowed) }, ErrSteerUnsupported},
		"the runner's 404":  {func(w http.ResponseWriter) { jsonError(w, http.StatusNotFound, "no_conversation") }, ErrNoConversation},
		"an unknown code":   {func(w http.ResponseWriter) { jsonError(w, http.StatusNotFound, "else") }, nil},
		"another status":    {func(w http.ResponseWriter) { http.Error(w, "no", http.StatusBadRequest) }, nil},
		"a runner in pain":  {func(w http.ResponseWriter) { w.WriteHeader(http.StatusBadGateway) }, ErrRunnerUnreachable},
		"a refused token":   {func(w http.ResponseWriter) { w.WriteHeader(http.StatusUnauthorized) }, ErrRunnerUnauthorized},
		"an unreadable 200": {func(w http.ResponseWriter) { _, _ = io.WriteString(w, "nope") }, nil},
	}
	for name, tc := range cases {
		answer = tc.answer
		_, err := c.Interrupt(context.Background(), u, false)
		if err == nil || (tc.want != nil && !errors.Is(err, tc.want)) || (tc.want == nil && errors.Is(err, ErrSteerUnsupported)) {
			t.Errorf("%s: %v, want %v", name, err, tc.want)
		}
	}
	if c.interrupts.Timeout != 30*time.Second {
		t.Fatalf("timeout %v: the runner may take 20 s to stop a turn", c.interrupts.Timeout)
	}
}

// A steer to a chat whose process is gone.
func TestClient_SendTurnNoConversation(t *testing.T) {
	c := fakeRunner(t, func(w http.ResponseWriter, _ *http.Request) {
		jsonError(w, http.StatusNotFound, "no_conversation")
	})
	if _, err := c.SendTurn(context.Background(), uuid.New(), TurnRequest{Text: "x", Steer: true}); !errors.Is(err, ErrNoConversation) {
		t.Fatalf("err %v, want ErrNoConversation", err)
	}
}

func TestAnswered(t *testing.T) {
	for _, tc := range []struct {
		status int
		body   string
		want   bool
	}{
		{http.StatusNotFound, `{"error":"no_conversation"}`, true},
		{http.StatusConflict, `{"error":"turn_in_flight"}`, true},
		{http.StatusUnauthorized, "", true},
		{http.StatusBadRequest, `{"error":"bad_body"}`, true},
		{http.StatusTooManyRequests, "", true},
		{http.StatusInternalServerError, `{"error":"internal"}`, false},
		{http.StatusAccepted, "cut o", false}, // done, and the answer lost
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(tc.status)
			_, _ = w.Write([]byte(tc.body))
		}))
		_, err := NewClient(srv.URL, "t").SendTurn(context.Background(), uuid.New(), TurnRequest{})
		srv.Close()
		if err == nil || Answered(fmt.Errorf("sending: %w", err)) != tc.want {
			t.Errorf("%d %s: %v, want answered %v", tc.status, tc.body, err, tc.want)
		}
	}
	for _, err := range []error{nil, ErrRunnerUnreachable, context.DeadlineExceeded} {
		if Answered(err) {
			t.Errorf("%v is no answer", err)
		}
	}
}

func TestIsRefusal(t *testing.T) {
	for status, want := range map[int]bool{
		http.StatusBadRequest: true, http.StatusRequestEntityTooLarge: true,
		http.StatusRequestTimeout: false, http.StatusTooManyRequests: false, http.StatusUnauthorized: false,
		http.StatusServiceUnavailable: false,
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status) }))
		_, err := NewClient(srv.URL, "t").SendTurn(context.Background(), uuid.New(), TurnRequest{})
		srv.Close()
		if err == nil || IsRefusal(fmt.Errorf("sending: %w", err)) != want {
			t.Errorf("%d: %v, want refusal %v", status, err, want)
		}
	}
	for _, err := range []error{nil, ErrRunnerUnreachable, ErrTurnInFlight, ErrNoConversation, context.DeadlineExceeded} {
		if IsRefusal(err) {
			t.Errorf("%v is no refusal", err)
		}
	}
}
