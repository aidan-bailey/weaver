package runner

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aidan-bailey/weaver/internal/assistant"
)

const testToken = "runner-token"

func newServerHarness(t *testing.T, heartbeat time.Duration, writeTimeout time.Duration) (*harness, *httptest.Server) {
	t.Helper()
	return newServerHarnessWith(t, heartbeat, writeTimeout, nil)
}

func newServerHarnessWith(t *testing.T, heartbeat time.Duration, writeTimeout time.Duration, mut func(*Config)) (*harness, *httptest.Server) {
	t.Helper()
	h := newHarness(t, mut)
	status := func(context.Context) assistant.Status { return assistant.Status{SignedIn: true, Version: "9.9.9"} }
	srv := httptest.NewUnstartedServer(NewServer(h.m, testToken, heartbeat, status))
	srv.Config.WriteTimeout = writeTimeout
	srv.Start()
	t.Cleanup(srv.Close)
	return h, srv
}

func do(t *testing.T, srv *httptest.Server, method, path, token, body string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(method, srv.URL+path, bytes.NewBufferString(body))
	if err != nil {
		t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = resp.Body.Close() })
	return resp
}

func errorBody(t *testing.T, resp *http.Response) string {
	t.Helper()
	var e struct {
		Error string `json:"error"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&e)
	return e.Error
}

func turnBody(text, key string) string {
	b, _ := json.Marshal(assistant.TurnRequest{Text: text, SystemPrompt: "p", WeaverAPIKey: key})
	return string(b)
}

type sseFrame struct {
	id, event, data string
	comment         bool
}

func readFrame(t *testing.T, r *bufio.Reader) sseFrame {
	t.Helper()
	var f sseFrame
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			t.Fatalf("reading stream: %v", err)
		}
		line = strings.TrimRight(line, "\n")
		switch {
		case line == "":
			if f.comment || f.event != "" {
				return f
			}
		case strings.HasPrefix(line, ":"):
			f.comment = true
		case strings.HasPrefix(line, "id: "):
			f.id = strings.TrimPrefix(line, "id: ")
		case strings.HasPrefix(line, "event: "):
			f.event = strings.TrimPrefix(line, "event: ")
		case strings.HasPrefix(line, "data: "):
			f.data = strings.TrimPrefix(line, "data: ")
		}
	}
}

func waitIdle(t *testing.T, h *harness) int64 {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		live := h.m.Live()
		if len(live.Conversations) == 1 && !live.Conversations[0].TurnInFlight && live.Conversations[0].LastSeq > 0 {
			return live.Conversations[0].LastSeq
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("turn never finished")
	return 0
}

func TestServer_Auth(t *testing.T) {
	h, srv := newServerHarness(t, time.Second, 0)
	u := h.conv.String()
	routes := [][2]string{
		{"GET", "/v1/status"}, {"GET", "/v1/conversations"},
		{"POST", "/v1/conversations/" + u + "/turns"}, {"GET", "/v1/conversations/" + u + "/events"},
		{"POST", "/v1/conversations/" + u + "/approvals/x"}, {"DELETE", "/v1/conversations/" + u},
		{"POST", "/v1/conversations/" + u + "/interrupt"},
	}
	for _, rt := range routes {
		for _, tok := range []string{"", "wrong"} {
			if resp := do(t, srv, rt[0], rt[1], tok, "{}"); resp.StatusCode != http.StatusUnauthorized {
				t.Errorf("%s %s with token %q: %d", rt[0], rt[1], tok, resp.StatusCode)
			}
		}
	}
}

func TestServer_StatusAndLive(t *testing.T) {
	h, srv := newServerHarness(t, time.Second, 0)
	var st assistant.Status
	_ = json.NewDecoder(do(t, srv, "GET", "/v1/status", testToken, "").Body).Decode(&st)
	if !st.SignedIn || st.Version != "9.9.9" || st.Model != "opus" || st.Effort != "medium" {
		t.Fatalf("status %+v", st)
	}
	var live assistant.LiveList
	_ = json.NewDecoder(do(t, srv, "GET", "/v1/conversations", testToken, "").Body).Decode(&live)
	if live.Epoch != h.m.Epoch() || live.Conversations == nil || len(live.Conversations) != 0 {
		t.Fatalf("live %+v", live)
	}
}

func TestServer_TurnAndEvents(t *testing.T) {
	h, srv := newServerHarness(t, time.Second, 0)
	resp := do(t, srv, "POST", "/v1/conversations/"+h.conv.String()+"/turns", testToken, turnBody("hello", "wvk_1"))
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("turn: %d", resp.StatusCode)
	}
	var acc assistant.TurnAccepted
	_ = json.NewDecoder(resp.Body).Decode(&acc)
	if acc.Epoch != h.m.Epoch() || acc.After != 0 {
		t.Fatalf("accepted %+v", acc)
	}
	stream := do(t, srv, "GET", "/v1/conversations/"+h.conv.String()+"/events?after=0", testToken, "")
	if stream.StatusCode != http.StatusOK || !strings.HasPrefix(stream.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("stream: %d %s", stream.StatusCode, stream.Header.Get("Content-Type"))
	}
	r := bufio.NewReader(stream.Body)
	var got []string
	for len(got) == 0 || got[len(got)-1] != string(assistant.EventTurnDone) {
		f := readFrame(t, r)
		if f.comment {
			continue
		}
		var ev assistant.Event
		if err := json.Unmarshal([]byte(f.data), &ev); err != nil {
			t.Fatal(err)
		}
		if f.event != string(ev.Type) || f.id != jsonInt(ev.Seq) {
			t.Fatalf("frame id/event %q/%q vs event %+v", f.id, f.event, ev)
		}
		got = append(got, f.event)
	}
	if !slices.Equal(got[:2], []string{string(assistant.EventLine), string(assistant.EventSession)}) {
		t.Fatalf("events %v", got)
	}
}

func jsonInt(n int64) string {
	b, _ := json.Marshal(n)
	return string(b)
}

func TestServer_TurnInFlight(t *testing.T) {
	h, srv := newServerHarness(t, time.Second, 0)
	path := "/v1/conversations/" + h.conv.String() + "/turns"
	if resp := do(t, srv, "POST", path, testToken, turnBody("slow", "wvk_1")); resp.StatusCode != http.StatusAccepted {
		t.Fatalf("first turn %d", resp.StatusCode)
	}
	resp := do(t, srv, "POST", path, testToken, turnBody("again", ""))
	if resp.StatusCode != http.StatusConflict || errorBody(t, resp) != "turn_in_flight" {
		t.Fatalf("second turn %d", resp.StatusCode)
	}
}

func TestServer_KeyRequiredAndBadBody(t *testing.T) {
	h, srv := newServerHarness(t, time.Second, 0)
	path := "/v1/conversations/" + h.conv.String() + "/turns"
	resp := do(t, srv, "POST", path, testToken, turnBody("hello", ""))
	if resp.StatusCode != http.StatusConflict || errorBody(t, resp) != "key_required" {
		t.Fatalf("no key: %d", resp.StatusCode)
	}
	if resp := do(t, srv, "POST", path, testToken, "{nope"); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("bad body: %d", resp.StatusCode)
	}
	if resp := do(t, srv, "POST", "/v1/conversations/not-a-uuid/turns", testToken, turnBody("x", "k")); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("bad conversation id: %d", resp.StatusCode)
	}
}

// The model and effort become claude's argv, so the turn route refuses a bad
// value itself rather than trusting the API to have checked it.
func TestServer_TurnRejectsBadModelSettings(t *testing.T) {
	h, srv := newServerHarness(t, time.Second, 0)
	path := "/v1/conversations/" + h.conv.String() + "/turns"
	body := func(model, effort string) string {
		b, _ := json.Marshal(assistant.TurnRequest{Text: "x", WeaverAPIKey: "k", Model: model, Effort: effort})
		return string(b)
	}
	for _, tc := range []struct{ model, effort, want string }{
		{"-rm", "", "bad_model"},
		{"--dangerously-skip-permissions", "high", "bad_model"},
		{"opus", "turbo", "bad_effort"},
		{"", "HIGH", "bad_effort"},
	} {
		resp := do(t, srv, "POST", path, testToken, body(tc.model, tc.effort))
		if resp.StatusCode != http.StatusBadRequest || errorBody(t, resp) != tc.want {
			t.Fatalf("model %q effort %q: %d, want 400 %s", tc.model, tc.effort, resp.StatusCode, tc.want)
		}
	}
	if st := h.starts(t); len(st) != 0 {
		t.Fatalf("a refused turn started claude: %v", st)
	}
}

// The auth value picks the credential, so the turn route refuses anything but
// the two values itself.
func TestServer_TurnRejectsBadAuth(t *testing.T) {
	h, srv := newServerHarness(t, time.Second, 0)
	path := "/v1/conversations/" + h.conv.String() + "/turns"
	for _, auth := range []string{"key", "API_KEY", " subscription"} {
		b, _ := json.Marshal(assistant.TurnRequest{Text: "x", WeaverAPIKey: "k", Auth: auth})
		resp := do(t, srv, "POST", path, testToken, string(b))
		if resp.StatusCode != http.StatusBadRequest || errorBody(t, resp) != "bad_auth" {
			t.Fatalf("auth %q: %d, want 400 bad_auth", auth, resp.StatusCode)
		}
	}
	if st := h.starts(t); len(st) != 0 {
		t.Fatalf("a refused turn started claude: %v", st)
	}
}

func TestServer_TurnAPIKeyMissing(t *testing.T) {
	h, srv := newServerHarness(t, time.Second, 0)
	b, _ := json.Marshal(assistant.TurnRequest{Text: "x", WeaverAPIKey: "k", Auth: assistant.AuthAPIKey})
	resp := do(t, srv, "POST", "/v1/conversations/"+h.conv.String()+"/turns", testToken, string(b))
	if resp.StatusCode != http.StatusConflict || errorBody(t, resp) != "api_key_missing" {
		t.Fatalf("%d, want 409 api_key_missing", resp.StatusCode)
	}
}

func TestServer_StatusReportsAPIKeySet(t *testing.T) {
	for _, key := range []string{"", "sk-ant-secret"} {
		_, srv := newServerHarnessWith(t, time.Second, 0, func(c *Config) { c.APIKey = key })
		b, err := io.ReadAll(do(t, srv, "GET", "/v1/status", testToken, "").Body)
		if err != nil {
			t.Fatal(err)
		}
		var st assistant.Status
		if err := json.Unmarshal(b, &st); err != nil {
			t.Fatal(err)
		}
		if st.APIKeySet != (key != "") || !strings.Contains(string(b), `"api_key_set"`) {
			t.Fatalf("key %q: status %s", key, b)
		}
		if key != "" && strings.Contains(string(b), key) {
			t.Fatalf("the status carries the key: %s", b)
		}
	}
}

func TestServer_NoConversation(t *testing.T) {
	h, srv := newServerHarness(t, time.Second, 0)
	resp := do(t, srv, "GET", "/v1/conversations/"+h.conv.String()+"/events", testToken, "")
	if resp.StatusCode != http.StatusNotFound || errorBody(t, resp) != "no_conversation" {
		t.Fatalf("got %d", resp.StatusCode)
	}
}

func TestServer_EventsHeartbeat(t *testing.T) {
	h, srv := newServerHarness(t, 20*time.Millisecond, 0)
	do(t, srv, "POST", "/v1/conversations/"+h.conv.String()+"/turns", testToken, turnBody("hello", "wvk_1"))
	last := waitIdle(t, h)
	stream := do(t, srv, "GET", "/v1/conversations/"+h.conv.String()+"/events?after="+jsonInt(last), testToken, "")
	if f := readFrame(t, bufio.NewReader(stream.Body)); !f.comment {
		t.Fatalf("first frame should be a ping, got %+v", f)
	}
}

func TestServer_EventsClearsWriteDeadline(t *testing.T) {
	h, srv := newServerHarness(t, 20*time.Millisecond, 100*time.Millisecond)
	do(t, srv, "POST", "/v1/conversations/"+h.conv.String()+"/turns", testToken, turnBody("hello", "wvk_1"))
	last := waitIdle(t, h)
	stream := do(t, srv, "GET", "/v1/conversations/"+h.conv.String()+"/events?after="+jsonInt(last), testToken, "")
	r := bufio.NewReader(stream.Body)
	start := time.Now()
	for time.Since(start) < 300*time.Millisecond {
		if f := readFrame(t, r); !f.comment {
			t.Fatalf("unexpected frame %+v", f)
		}
	}
}

func TestServer_ApprovalGoneAndDelete(t *testing.T) {
	h, srv := newServerHarness(t, time.Second, 0)
	u := h.conv.String()
	resp := do(t, srv, "POST", "/v1/conversations/"+u+"/approvals/nope", testToken, `{"allow":true}`)
	if resp.StatusCode != http.StatusConflict || errorBody(t, resp) != "approval_gone" {
		t.Fatalf("approval: %d", resp.StatusCode)
	}
	for i := 0; i < 2; i++ {
		if resp := do(t, srv, "DELETE", "/v1/conversations/"+u, testToken, ""); resp.StatusCode != http.StatusNoContent {
			t.Fatalf("delete %d: %d", i, resp.StatusCode)
		}
	}
}

func TestServer_ApprovalAnswered(t *testing.T) {
	h, srv := newServerHarness(t, time.Second, 0)
	u := h.conv.String()
	do(t, srv, "POST", "/v1/conversations/"+u+"/turns", testToken, turnBody("write it", "wvk_1"))
	r := h.record(t, 0)
	req := lastOf(r.waitFor(t, assistant.EventApprovalRequested, 1), assistant.EventApprovalRequested)
	resp := do(t, srv, "POST", "/v1/conversations/"+u+"/approvals/"+req.ApprovalID, testToken, `{"allow":true,"for_chat":false}`)
	if resp.StatusCode != http.StatusNoContent {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("answer: %d %s", resp.StatusCode, b)
	}
	r.waitFor(t, assistant.EventTurnDone, 1)
}

func TestServer_StatusReportsContext7KeySet(t *testing.T) {
	for _, key := range []string{"", "ctx7sk-secret"} {
		_, srv := newServerHarnessWith(t, time.Second, 0, func(c *Config) { c.Context7Key = key })
		b, err := io.ReadAll(do(t, srv, "GET", "/v1/status", testToken, "").Body)
		if err != nil {
			t.Fatal(err)
		}
		var st assistant.Status
		if err := json.Unmarshal(b, &st); err != nil {
			t.Fatal(err)
		}
		if st.Context7KeySet != (key != "") || !strings.Contains(string(b), `"context7_key_set"`) {
			t.Fatalf("key %q: status %s", key, b)
		}
		if key != "" && strings.Contains(string(b), key) {
			t.Fatalf("the status carries the key: %s", b)
		}
	}
}

// "full" is a set of mcp/toolset.json the runner never starts: the turn route
// refuses any name it has no set for, before a process starts.
func TestServer_TurnRejectsUnknownToolSet(t *testing.T) {
	h, srv := newServerHarness(t, time.Second, 0)
	resp := do(t, srv, "POST", "/v1/conversations/"+h.conv.String()+"/turns", testToken,
		`{"text":"hi","weaver_api_key":"k","toolset":"full"}`)
	if resp.StatusCode != http.StatusBadRequest || errorBody(t, resp) != "unknown_toolset" {
		t.Fatalf("%d, want 400 unknown_toolset", resp.StatusCode)
	}
	if st := h.starts(t); len(st) != 0 {
		t.Fatalf("a refused turn started claude: %v", st)
	}
}

func TestServer_StatusListsToolSets(t *testing.T) {
	_, srv := newServerHarness(t, time.Second, 0)
	var st assistant.Status
	if err := json.NewDecoder(do(t, srv, "GET", "/v1/status", testToken, "").Body).Decode(&st); err != nil {
		t.Fatal(err)
	}
	if want := []string{assistant.ToolSetAssistant, assistant.ToolSetReader, assistant.ToolSetAuthor}; !slices.Equal(st.ToolSets, want) {
		t.Fatalf("tool_sets %v, want %v", st.ToolSets, want)
	}
}

// A steer with no process is the API's cue that the chat has ended.
func TestServer_SteerNoConversation(t *testing.T) {
	h, srv := newServerHarness(t, time.Second, 0)
	resp := do(t, srv, "POST", "/v1/conversations/"+h.conv.String()+"/turns", testToken,
		`{"text":"hi","weaver_api_key":"k","line_id":"`+lineOne+`","steer":true}`)
	if resp.StatusCode != http.StatusNotFound || errorBody(t, resp) != "no_conversation" {
		t.Fatalf("%d, want 404 no_conversation", resp.StatusCode)
	}
	if st := h.starts(t); len(st) != 0 {
		t.Fatalf("a steer started claude: %v", st)
	}
}

func TestServer_StatusSteer(t *testing.T) {
	_, srv := newServerHarness(t, time.Second, 0)
	for _, path := range []string{"/v1/status", "/v1/conversations"} {
		b, err := io.ReadAll(do(t, srv, "GET", path, testToken, "").Body)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(b), `"steer":true`) {
			t.Fatalf("%s does not say steer: %s", path, b)
		}
	}
}

func TestServer_Line(t *testing.T) {
	h, srv := newServerHarness(t, time.Second, 0)
	path := "/v1/conversations/" + h.conv.String() + "/lines/"
	get := func(path string, status int) string {
		t.Helper()
		resp := do(t, srv, "GET", path, testToken, "")
		b, err := io.ReadAll(resp.Body)
		if err != nil || resp.StatusCode != status {
			t.Fatalf("%s: %d %s %v, want %d", path, resp.StatusCode, b, err, status)
		}
		return strings.TrimSpace(string(b))
	}
	if got, want := get(path+lineOne, http.StatusOK), `{"epoch":"`+h.m.Epoch()+`","last_seq":0,"state":"","after":0}`; got != want {
		t.Fatalf("a line never given: %s, want %s", got, want)
	}
	h.sendLine(t, lineOne, "hello", false)
	last := waitIdle(t, h)
	want := fmt.Sprintf(`{"epoch":%q,"last_seq":%d,"state":"ended","after":0}`, h.m.Epoch(), last)
	if got := get(path+lineOne, http.StatusOK); got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
	// A send of a line the chat has says the same.
	resp := do(t, srv, "POST", "/v1/conversations/"+h.conv.String()+"/turns", testToken, `{"text":"hello","line_id":"`+lineOne+`"}`)
	b, _ := io.ReadAll(resp.Body)
	if got := strings.TrimSpace(string(b)); resp.StatusCode != http.StatusAccepted || got != want {
		t.Fatalf("sent again: %d %s, want %s", resp.StatusCode, got, want)
	}
	if got := get(path+"x", http.StatusBadRequest); got != `{"error":"bad_line"}` {
		t.Fatalf("got %s", got)
	}
}

func TestServer_Interrupt(t *testing.T) {
	h, srv := newServerHarness(t, time.Second, 0)
	path := "/v1/conversations/" + h.conv.String() + "/interrupt"
	interrupt := func(body string) string {
		t.Helper()
		resp := do(t, srv, "POST", path, testToken, body)
		b, err := io.ReadAll(resp.Body)
		if err != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("%d %s %v", resp.StatusCode, b, err)
		}
		return strings.TrimSpace(string(b))
	}
	if got := interrupt(`{"cancel_queued":false}`); got != `{"interrupted":false}` {
		t.Fatalf("nothing running: %s", got)
	}
	h.sendLine(t, lineOne, "hold", false)
	r := h.record(t, 0)
	r.waitFor(t, assistant.EventToolStarted, 1)
	h.sendLine(t, lineTwo, "also", true)
	if got, want := interrupt(`{"cancel_queued":true}`), `{"interrupted":true,"cancelled":["`+lineTwo+`"]}`; got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
	for _, tc := range []struct{ path, want string }{{path, "bad_body"}, {"/v1/conversations/x/interrupt", "bad_conversation"}} {
		resp := do(t, srv, "POST", tc.path, testToken, "{nope")
		if resp.StatusCode != http.StatusBadRequest || errorBody(t, resp) != tc.want {
			t.Fatalf("%s: %d, want 400 %s", tc.path, resp.StatusCode, tc.want)
		}
	}
}

// Claude Code reports a line by its uuid, and what it does with another id is
// not known: a line it never reports would leave the chat busy.
func TestServer_TurnRejectsBadLineID(t *testing.T) {
	h, srv := newServerHarness(t, time.Second, 0)
	for _, id := range []string{"line-1", "{" + lineOne + "}", "urn:uuid:" + lineOne, strings.ReplaceAll(lineOne, "-", "")} {
		b, _ := json.Marshal(assistant.TurnRequest{Text: "x", WeaverAPIKey: "k", LineID: id})
		resp := do(t, srv, "POST", "/v1/conversations/"+h.conv.String()+"/turns", testToken, string(b))
		if resp.StatusCode != http.StatusBadRequest || errorBody(t, resp) != "bad_body" {
			t.Fatalf("line_id %q: %d, want 400 bad_body", id, resp.StatusCode)
		}
	}
	if st := h.starts(t); len(st) != 0 {
		t.Fatalf("a refused turn started claude: %v", st)
	}
}
