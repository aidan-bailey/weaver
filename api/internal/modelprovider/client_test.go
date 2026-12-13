package modelprovider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
)

const testKey = "sk-ant-test-1"

// recorded is one request the stub received.
type recorded struct {
	Method, Path string
	Header       http.Header
	Body         map[string]any
}

type stub struct {
	mu   sync.Mutex
	reqs []recorded
}

func (s *stub) requests() []recorded {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]recorded(nil), s.reqs...)
}

// serve starts a server that records each request and then runs h.
func serve(t *testing.T, h http.HandlerFunc) (*stub, *Client) {
	t.Helper()
	s := &stub{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		s.mu.Lock()
		s.reqs = append(s.reqs, recorded{Method: r.Method, Path: r.URL.Path, Header: r.Header.Clone(), Body: body})
		s.mu.Unlock()
		h(w, r)
	}))
	t.Cleanup(srv.Close)
	return s, New(Config{Model: "claude-haiku-5-5", BaseURL: srv.URL, APIKey: testKey}, option.WithMaxRetries(0))
}

func okMessage(text, stopReason string) string {
	t, _ := json.Marshal(text)
	return fmt.Sprintf(`{"id":"msg_1","type":"message","role":"assistant","model":"claude-haiku-5-5","content":[{"type":"text","text":%s}],"stop_reason":%q,"stop_sequence":null,"usage":{"input_tokens":12,"output_tokens":7}}`, t, stopReason)
}

func apiError(status int, typ, msg string) string {
	m, _ := json.Marshal(msg)
	return fmt.Sprintf(`{"type":"error","error":{"type":%q,"message":%s}}`, typ, m)
}

func answer(status int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}
}

var testSchema = map[string]any{
	"type":                 "object",
	"properties":           map[string]any{"findings": map[string]any{"type": "array", "items": map[string]any{"type": "string"}}},
	"required":             []any{"findings"},
	"additionalProperties": false,
}

func validRequest() Request {
	return Request{System: "SYS", User: "USR", Schema: testSchema, MaxTokens: 2048}
}

func TestClient_JSON(t *testing.T) {
	s, c := serve(t, answer(200, okMessage(`{"findings":[]}`, "end_turn")))
	got, usage, err := c.JSON(context.Background(), validRequest())
	if err != nil {
		t.Fatalf("JSON: %v", err)
	}
	if string(got) != `{"findings":[]}` {
		t.Errorf("result = %s", got)
	}
	if usage != (Usage{12, 7}) {
		t.Errorf("usage = %+v, want {12 7}", usage)
	}
	reqs := s.requests()
	if len(reqs) != 1 {
		t.Fatalf("%d requests, want 1", len(reqs))
	}
	r := reqs[0]
	if r.Method != http.MethodPost || r.Path != "/v1/messages" {
		t.Errorf("request = %s %s", r.Method, r.Path)
	}
	if r.Header.Get("x-api-key") != testKey {
		t.Errorf("x-api-key = %q", r.Header.Get("x-api-key"))
	}
	b := r.Body
	if b["model"] != "claude-haiku-5-5" || b["max_tokens"] != float64(2048) {
		t.Errorf("model/max_tokens = %v / %v", b["model"], b["max_tokens"])
	}
	sys := b["system"].([]any)[0].(map[string]any)
	if sys["text"] != "SYS" {
		t.Errorf("system = %v", sys)
	}
	m0 := b["messages"].([]any)[0].(map[string]any)
	if m0["role"] != "user" || m0["content"].([]any)[0].(map[string]any)["text"] != "USR" {
		t.Errorf("messages[0] = %v", m0)
	}
	format := b["output_config"].(map[string]any)["format"].(map[string]any)
	if format["type"] != "json_schema" {
		t.Errorf("format.type = %v", format["type"])
	}
	// Round-trip the schema through JSON so both sides hold the same types.
	var wantSchema map[string]any
	raw, _ := json.Marshal(testSchema)
	_ = json.Unmarshal(raw, &wantSchema)
	if !reflect.DeepEqual(format["schema"], wantSchema) {
		t.Errorf("format.schema = %v, want %v", format["schema"], wantSchema)
	}
}

func TestClient_JSON_OmitsEmptySystem(t *testing.T) {
	s, c := serve(t, answer(200, okMessage(`{}`, "end_turn")))
	req := validRequest()
	req.System = ""
	if _, _, err := c.JSON(context.Background(), req); err != nil {
		t.Fatalf("JSON: %v", err)
	}
	if _, has := s.requests()[0].Body["system"]; has {
		t.Error("the request carries a system field for an empty System")
	}
}

func TestClient_JSON_SendsEffort(t *testing.T) {
	s, c := serve(t, answer(200, okMessage(`{}`, "end_turn")))
	req := validRequest()
	req.Effort = "low"
	if _, _, err := c.JSON(context.Background(), req); err != nil {
		t.Fatalf("JSON: %v", err)
	}
	oc := s.requests()[0].Body["output_config"].(map[string]any)
	if oc["effort"] != "low" {
		t.Errorf("output_config.effort = %v, want low", oc["effort"])
	}
	if _, has := oc["format"]; !has {
		t.Error("output_config.format is missing beside the effort")
	}
}

func TestClient_JSON_OmitsEmptyEffort(t *testing.T) {
	s, c := serve(t, answer(200, okMessage(`{}`, "end_turn")))
	req := validRequest()
	req.Effort = ""
	if _, _, err := c.JSON(context.Background(), req); err != nil {
		t.Fatalf("JSON: %v", err)
	}
	oc := s.requests()[0].Body["output_config"].(map[string]any)
	if _, has := oc["effort"]; has {
		t.Errorf("output_config carries an effort for an empty Effort: %v", oc["effort"])
	}
}

func TestClient_IgnoresEnvironment(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "sk-env")
	t.Setenv("ANTHROPIC_BASE_URL", "http://127.0.0.1:1")
	t.Setenv("ANTHROPIC_AUTH_TOKEN", "tok-env")
	s, c := serve(t, answer(200, okMessage(`{}`, "end_turn")))
	if _, _, err := c.JSON(context.Background(), validRequest()); err != nil {
		t.Fatalf("JSON: %v", err)
	}
	h := s.requests()[0].Header
	if h.Get("x-api-key") != testKey {
		t.Errorf("x-api-key = %q, want the configured key", h.Get("x-api-key"))
	}
	if h.Get("Authorization") != "" {
		t.Errorf("Authorization = %q, want none", h.Get("Authorization"))
	}
}

type recordingDoer struct{ url string }

func (d *recordingDoer) Do(r *http.Request) (*http.Response, error) {
	d.url = r.URL.String()
	return nil, errors.New("not sent")
}

func TestClient_DefaultBaseURL(t *testing.T) {
	d := &recordingDoer{}
	c := New(Config{Model: "claude-haiku-5-5", APIKey: testKey}, option.WithHTTPClient(d), option.WithMaxRetries(0))
	_, _, err := c.JSON(context.Background(), validRequest())
	var e *Error
	if !errors.As(err, &e) || e.Kind != KindUnavailable {
		t.Fatalf("err = %v, want an unavailable *Error", err)
	}
	if d.url != "https://api.anthropic.com/v1/messages" {
		t.Errorf("url = %q", d.url)
	}
}

// closeConn answers by closing the connection without a response.
func closeConn(w http.ResponseWriter, _ *http.Request) {
	conn, _, err := w.(http.Hijacker).Hijack()
	if err == nil {
		_ = conn.Close()
	}
}

var errorRows = []struct {
	name         string
	handler      http.HandlerFunc
	kind         Kind
	status       int
	providerSide bool
}{
	{"401", answer(401, apiError(401, "authentication_error", "invalid x-api-key")), KindKeyRejected, 401, true},
	{"403", answer(403, apiError(403, "permission_error", "not allowed")), KindKeyRejected, 403, true},
	{"402", answer(402, apiError(402, "billing_error", "billing problem")), KindBilling, 402, true},
	{"404", answer(404, apiError(404, "not_found_error", "model: nope")), KindNoSuchModel, 404, true},
	{"429", answer(429, apiError(429, "rate_limit_error", "slow down")), KindRateLimited, 429, true},
	{"500", answer(500, apiError(500, "api_error", "oops")), KindUnavailable, 500, true},
	{"529", answer(529, apiError(529, "overloaded_error", "overloaded")), KindUnavailable, 529, true},
	{"400", answer(400, apiError(400, "invalid_request_error", "bad schema")), KindBadRequest, 400, false},
	{"413", answer(413, apiError(413, "request_too_large", "too big")), KindBadRequest, 413, false},
	{"connection closed", closeConn, KindUnavailable, 0, true},
}

func TestClient_JSON_Errors(t *testing.T) {
	for _, row := range errorRows {
		t.Run(row.name, func(t *testing.T) {
			_, c := serve(t, row.handler)
			got, _, err := c.JSON(context.Background(), validRequest())
			var e *Error
			if !errors.As(err, &e) {
				t.Fatalf("err = %v, want an *Error", err)
			}
			if got != nil {
				t.Errorf("result = %s, want nil", got)
			}
			if e.Kind != row.kind || e.Status != row.status || e.ProviderLevel() != row.providerSide {
				t.Errorf("got kind %s status %d provider-level %v; want %s %d %v",
					e.Kind, e.Status, e.ProviderLevel(), row.kind, row.status, row.providerSide)
			}
		})
	}
}

func TestClient_JSON_Refused(t *testing.T) {
	_, c := serve(t, answer(200, okMessage("", "refusal")))
	_, _, err := c.JSON(context.Background(), validRequest())
	var e *Error
	if !errors.As(err, &e) || e.Kind != KindRefused || e.ProviderLevel() {
		t.Fatalf("err = %v, want a refused, not provider-level *Error", err)
	}
}

func TestClient_JSON_BadOutput(t *testing.T) {
	emptyContent := `{"id":"msg_1","type":"message","role":"assistant","model":"claude-haiku-5-5","content":[],"stop_reason":"end_turn","stop_sequence":null,"usage":{"input_tokens":12,"output_tokens":7}}`
	for name, body := range map[string]string{
		"cut off":    okMessage(`{"findings":[`, "max_tokens"),
		"not JSON":   okMessage("Here you go", "end_turn"),
		"no content": emptyContent,
	} {
		t.Run(name, func(t *testing.T) {
			_, c := serve(t, answer(200, body))
			got, _, err := c.JSON(context.Background(), validRequest())
			var e *Error
			if !errors.As(err, &e) || e.Kind != KindBadOutput || e.ProviderLevel() {
				t.Fatalf("err = %v, want a bad_output, not provider-level *Error", err)
			}
			if got != nil {
				t.Errorf("result = %s, want nil", got)
			}
		})
	}
}

func TestClient_JSON_ContextCancelled(t *testing.T) {
	_, c := serve(t, answer(200, okMessage(`{}`, "end_turn")))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, _, err := c.JSON(ctx, validRequest())
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if errors.As(err, new(*Error)) {
		t.Error("a cancelled context must not be an *Error")
	}
}

func TestClient_JSON_RequestTimeoutIsUnavailable(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-release }))
	// Cleanups run last-in first-out: release the handler before srv.Close waits for it.
	t.Cleanup(srv.Close)
	t.Cleanup(func() { close(release) })
	c := New(Config{Model: "claude-haiku-5-5", BaseURL: srv.URL, APIKey: testKey},
		option.WithMaxRetries(0), option.WithRequestTimeout(50*time.Millisecond))
	_, _, err := c.JSON(context.Background(), validRequest())
	var e *Error
	if !errors.As(err, &e) || e.Kind != KindUnavailable || e.Status != 0 {
		t.Fatalf("err = %v, want an unavailable *Error with no status", err)
	}
}

func TestClient_ErrorsNeverCarryTheKey(t *testing.T) {
	for _, row := range errorRows {
		t.Run(row.name, func(t *testing.T) {
			_, c := serve(t, row.handler)
			_, _, err := c.JSON(context.Background(), validRequest())
			if err == nil {
				t.Fatal("no error")
			}
			if s := fmt.Sprintf("%v %+v", err, err); strings.Contains(s, testKey) {
				t.Errorf("error text carries the key: %s", s)
			}
			// The SDK's error holds the request, and the key is in its headers.
			if errors.As(err, new(*anthropic.Error)) {
				t.Errorf("err = %v wraps the SDK's *anthropic.Error, which holds the request and its key header", err)
			}
		})
	}

	t.Run("long message is cut", func(t *testing.T) {
		_, c := serve(t, answer(401, apiError(401, "authentication_error", strings.Repeat("é", 1000))))
		_, _, err := c.JSON(context.Background(), validRequest())
		var e *Error
		if !errors.As(err, &e) {
			t.Fatalf("err = %v", err)
		}
		if len(e.Message) > 300 || !strings.HasPrefix(e.Message, "é") {
			t.Errorf("Message is %d bytes: %q", len(e.Message), e.Message)
		}
	})

	t.Run("echoed key is redacted", func(t *testing.T) {
		_, c := serve(t, answer(401, apiError(401, "authentication_error", "bad key "+testKey)))
		_, _, err := c.JSON(context.Background(), validRequest())
		if err == nil || strings.Contains(err.Error(), testKey) {
			t.Errorf("err = %v, want one without the key", err)
		}
	})
}

func TestClient_JSON_RequestValidation(t *testing.T) {
	cases := map[string]func(*Request){
		"empty user":    func(r *Request) { r.User = "" },
		"nil schema":    func(r *Request) { r.Schema = nil },
		"zero tokens":   func(r *Request) { r.MaxTokens = 0 },
		"negative size": func(r *Request) { r.MaxTokens = -1 },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			s, c := serve(t, answer(200, okMessage(`{}`, "end_turn")))
			req := validRequest()
			mutate(&req)
			_, _, err := c.JSON(context.Background(), req)
			if err == nil {
				t.Fatal("no error")
			}
			if errors.As(err, new(*Error)) {
				t.Errorf("err = %v, want a plain error, not an *Error", err)
			}
			if n := len(s.requests()); n != 0 {
				t.Errorf("%d requests sent, want none", n)
			}
		})
	}
}

func TestError_Error(t *testing.T) {
	e := &Error{Kind: KindBilling, Status: 402, Message: "no credit"}
	if got, want := e.Error(), "model provider: billing (402): no credit"; got != want {
		t.Errorf("Error() = %q, want %q", got, want)
	}
}
