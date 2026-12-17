package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2/option"

	"github.com/aidan-bailey/weaver/internal/attention"
	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/modelprovider"
)

type attentionSettings struct{ value json.RawMessage }

func (s attentionSettings) Get(_ context.Context, key string) (*model.SystemSetting, error) {
	if s.value == nil {
		return nil, model.ErrNotFound
	}
	return &model.SystemSetting{Key: key, Value: s.value}, nil
}

type attentionDecryptor struct{}

func (attentionDecryptor) Decrypt(string) (string, error) { return "sk-test", nil }

const attentionModel = "claude-haiku-5-5"

func attentionSettingsFor(baseURL string) attentionSettings {
	v, _ := json.Marshal(model.ModelProviderConfig{Provider: "anthropic", Model: attentionModel, BaseURL: baseURL, APIKey: "ciphertext"})
	return attentionSettings{value: v}
}

func attentionMessage(text string) string {
	t, _ := json.Marshal(text)
	return `{"id":"msg_1","type":"message","role":"assistant","model":"` + attentionModel + `","content":[{"type":"text","text":` + string(t) + `}],"stop_reason":"end_turn","stop_sequence":null,"usage":{"input_tokens":12,"output_tokens":3}}`
}

// attentionServer records each request body and answers through h.
type attentionServer struct {
	mu     sync.Mutex
	bodies []map[string]any
}

func (s *attentionServer) requests() []map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]map[string]any(nil), s.bodies...)
}

func newAttentionServer(t *testing.T, h func(w http.ResponseWriter, body map[string]any)) (*attentionServer, *AttentionJudge) {
	t.Helper()
	s := &attentionServer{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		s.mu.Lock()
		s.bodies = append(s.bodies, body)
		s.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		h(w, body)
	}))
	t.Cleanup(srv.Close)
	return s, NewAttentionJudge(attentionSettingsFor(srv.URL), attentionDecryptor{}, option.WithMaxRetries(0))
}

func attentionReply(verdict, gist string) func(http.ResponseWriter, map[string]any) {
	return func(w http.ResponseWriter, _ map[string]any) {
		b, _ := json.Marshal(map[string]string{"verdict": verdict, "gist": gist})
		_, _ = io.WriteString(w, attentionMessage(string(b)))
	}
}

func hasEffort(body map[string]any) bool {
	oc, _ := body["output_config"].(map[string]any)
	_, ok := oc["effort"]
	return ok
}

var attentionTurn = attention.Turn{ItemDisplayID: "ADEVT-1", ItemTitle: "A task", From: attention.FromPerson, Prompt: "do it", Reply: "choose A or B"}

func TestAttentionJudge_ReturnsTheAnswer(t *testing.T) {
	s, j := newAttentionServer(t, attentionReply("needs_you", "choose A or B"))
	got, usage, err := j.Judge(context.Background(), attentionTurn)
	if err != nil {
		t.Fatalf("Judge: %v", err)
	}
	if got != (attention.Answer{Verdict: "needs_you", Gist: "choose A or B"}) {
		t.Errorf("answer = %+v", got)
	}
	if usage != (modelprovider.Usage{InputTokens: 12, OutputTokens: 3}) {
		t.Errorf("usage = %+v, want the response's 12 in, 3 out", usage)
	}
	reqs := s.requests()
	if len(reqs) != 1 {
		t.Fatalf("%d requests, want 1", len(reqs))
	}
	b := reqs[0]
	if sys := b["system"].([]any)[0].(map[string]any)["text"]; sys != attention.SystemPrompt {
		t.Errorf("system = %v", sys)
	}
	oc := b["output_config"].(map[string]any)
	if oc["effort"] != "low" {
		t.Errorf("effort = %v, want low", oc["effort"])
	}
	schema, _ := json.Marshal(oc["format"].(map[string]any)["schema"])
	want, _ := json.Marshal(attention.Schema())
	if string(schema) != string(want) {
		t.Errorf("schema = %s, want %s", schema, want)
	}
	text := b["messages"].([]any)[0].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	var user attention.Request
	if err := json.Unmarshal([]byte(text), &user); err != nil {
		t.Fatalf("user message is not the request JSON: %v", err)
	}
	if user.LastMessage != "choose A or B" {
		t.Errorf("last_message = %q", user.LastMessage)
	}
}

func TestAttentionJudge_NotConfigured(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { calls.Add(1) }))
	defer srv.Close()
	j := NewAttentionJudge(attentionSettings{}, attentionDecryptor{}, option.WithBaseURL(srv.URL))
	_, _, err := j.Judge(context.Background(), attentionTurn)
	if !errors.Is(err, modelprovider.ErrNotConfigured) {
		t.Fatalf("err = %v, want ErrNotConfigured", err)
	}
	if calls.Load() != 0 {
		t.Errorf("%d requests, want none", calls.Load())
	}
}

func TestAttentionJudge_BadAnswerIsAnError(t *testing.T) {
	_, j := newAttentionServer(t, attentionReply("waiting", "x"))
	if _, _, err := j.Judge(context.Background(), attentionTurn); err == nil {
		t.Fatal("want an error for an unknown verdict")
	}
}

// rejectEffort answers 400 to a body with effort and a verdict to one without.
func rejectEffort(w http.ResponseWriter, body map[string]any) {
	if hasEffort(body) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `{"type":"error","error":{"type":"invalid_request_error","message":"effort is not supported"}}`)
		return
	}
	attentionReply("done", "finished")(w, body)
}

func TestAttentionJudge_RetriesWithoutEffortOnBadRequest(t *testing.T) {
	s, j := newAttentionServer(t, rejectEffort)
	got, usage, err := j.Judge(context.Background(), attentionTurn)
	if err != nil {
		t.Fatalf("Judge: %v", err)
	}
	if got.Verdict != "done" {
		t.Errorf("answer = %+v", got)
	}
	if usage != (modelprovider.Usage{InputTokens: 12, OutputTokens: 3}) {
		t.Errorf("usage = %+v, want the retry's", usage)
	}
	reqs := s.requests()
	if len(reqs) != 2 || !hasEffort(reqs[0]) || hasEffort(reqs[1]) {
		t.Fatalf("requests = %v, want one with effort then one without", reqs)
	}
	if _, _, err := j.Judge(context.Background(), attentionTurn); err != nil {
		t.Fatalf("second Judge: %v", err)
	}
	reqs = s.requests()
	if len(reqs) != 3 || hasEffort(reqs[2]) {
		t.Errorf("after the model is marked, want one more request without effort; got %d requests", len(reqs))
	}
}

func TestAttentionJudge_NoRetryWhenNoEffortWasSent(t *testing.T) {
	s, j := newAttentionServer(t, func(w http.ResponseWriter, _ map[string]any) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `{"type":"error","error":{"type":"invalid_request_error","message":"too large"}}`)
	})
	j.noEffort[attentionModel] = true
	_, _, err := j.Judge(context.Background(), attentionTurn)
	var perr *modelprovider.Error
	if !errors.As(err, &perr) || perr.Kind != modelprovider.KindBadRequest {
		t.Fatalf("err = %v, want a bad request error", err)
	}
	if n := len(s.requests()); n != 1 {
		t.Errorf("%d requests, want 1", n)
	}
}

func TestAttentionJudge_NoRetryOnOtherKinds(t *testing.T) {
	s, j := newAttentionServer(t, func(w http.ResponseWriter, _ map[string]any) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"type":"error","error":{"type":"authentication_error","message":"bad key"}}`)
	})
	if _, _, err := j.Judge(context.Background(), attentionTurn); err == nil {
		t.Fatal("want an error")
	}
	if n := len(s.requests()); n != 1 {
		t.Errorf("%d requests, want 1", n)
	}
	if j.noEffort[attentionModel] {
		t.Error("a 401 must not mark the model as refusing effort")
	}
}

func TestAttentionJudge_AtMostThreeAtOnce(t *testing.T) {
	var inFlight, peak atomic.Int32
	release := make(chan struct{})
	_, j := newAttentionServer(t, func(w http.ResponseWriter, body map[string]any) {
		n := inFlight.Add(1)
		for {
			p := peak.Load()
			if n <= p || peak.CompareAndSwap(p, n) {
				break
			}
		}
		<-release
		inFlight.Add(-1)
		attentionReply("done", "ok")(w, body)
	})
	var wg sync.WaitGroup
	errs := make(chan error, 4)
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _, err := j.Judge(context.Background(), attentionTurn)
			errs <- err
		}()
	}
	// Wait until three calls are in the server, then give a fourth the chance to
	// get through if the limit were missing.
	deadline := time.Now().Add(5 * time.Second)
	for inFlight.Load() < 3 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(100 * time.Millisecond)
	if p := peak.Load(); p != 3 {
		t.Errorf("peak in flight = %d, want 3", p)
	}
	close(release)
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Errorf("Judge: %v", err)
		}
	}
	if p := peak.Load(); p > 3 {
		t.Errorf("peak in flight = %d, want at most 3", p)
	}
}

func TestAttentionJudge_TimesOut(t *testing.T) {
	block := make(chan struct{})
	_, j := newAttentionServer(t, func(http.ResponseWriter, map[string]any) { <-block })
	t.Cleanup(func() { close(block) })
	j.timeout = 50 * time.Millisecond
	start := time.Now()
	_, _, err := j.Judge(context.Background(), attentionTurn)
	if err == nil {
		t.Fatal("want a timeout error")
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v, want the deadline", err)
	}
	if d := time.Since(start); d > time.Second {
		t.Errorf("took %v", d)
	}
}

func TestAttentionJudge_SlotWaitCountsAgainstTheTimeout(t *testing.T) {
	_, j := newAttentionServer(t, attentionReply("done", "ok"))
	for range attentionSlots {
		j.slots <- struct{}{}
	}
	j.timeout = 50 * time.Millisecond
	start := time.Now()
	_, _, err := j.Judge(context.Background(), attentionTurn)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want the deadline", err)
	}
	if d := time.Since(start); d > time.Second {
		t.Errorf("took %v", d)
	}
}

func TestJudgeErrorKind(t *testing.T) {
	_, badAnswer := attention.ParseAnswer([]byte(`{"verdict":"waiting"}`))
	cases := []struct {
		name string
		err  error
		want string
	}{
		{"provider kind", fmt.Errorf("judging a chat turn: %w", &modelprovider.Error{Kind: modelprovider.KindRateLimited}), "rate_limited"},
		{"provider error without a kind", &modelprovider.Error{Status: 500}, ""},
		{"provider kind wins over a deadline", fmt.Errorf("%w: %w", context.DeadlineExceeded, &modelprovider.Error{Kind: modelprovider.KindUnavailable}), "unavailable"},
		{"slot wait timed out", fmt.Errorf("waiting to judge a chat turn: %w", context.DeadlineExceeded), "timeout"},
		{"answer not a verdict", fmt.Errorf("judging a chat turn: %w", badAnswer), "bad_answer"},
		{"cancelled", fmt.Errorf("waiting to judge a chat turn: %w", context.Canceled), "other"},
		{"anything else", errors.New("loading the model provider: boom"), "other"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := judgeErrorKind(tc.err); got != tc.want {
				t.Fatalf("judgeErrorKind = %q, want %q", got, tc.want)
			}
		})
	}
}
