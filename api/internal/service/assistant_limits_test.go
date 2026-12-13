package service

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/assistant"
	"github.com/aidan-bailey/weaver/internal/model"
)

// limitSettings is a settings store a test can change while the services read
// it (the assistant's background consumers may read settings too). It answers
// assistant_enabled true.
type limitSettings struct {
	mu     sync.Mutex
	values map[string]json.RawMessage
	errs   map[string]error
}

func newLimitSettings() *limitSettings {
	return &limitSettings{values: map[string]json.RawMessage{}, errs: map[string]error{}}
}

func (s *limitSettings) Get(_ context.Context, key string) (*model.SystemSetting, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.errs[key]; err != nil {
		return nil, err
	}
	if v, ok := s.values[key]; ok {
		return &model.SystemSetting{Key: key, Value: v}, nil
	}
	if key == model.SettingAssistantEnabled {
		return &model.SystemSetting{Key: key, Value: json.RawMessage(`true`)}, nil
	}
	return nil, model.ErrNotFound
}

func (s *limitSettings) set(key, value string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.values[key] = json.RawMessage(value)
}

func (s *limitSettings) clear(key string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.values, key)
}

func (s *limitSettings) fail(key string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.errs[key] = err
}

func TestAssistantLimitSetting(t *testing.T) {
	for _, key := range []string{model.SettingAssistantMaxChats, model.SettingAssistantRunConcurrency} {
		for _, tc := range []struct {
			raw  string
			want int
			ok   bool
		}{
			{"1", 1, true}, {"16", 16, true}, {" 7 ", 7, true},
			{"0", 0, false}, {"17", 0, false}, {"-1", 0, false}, {"3.5", 0, false}, {"4.0", 0, false},
			{`"4"`, 0, false}, {"null", 0, false}, {"true", 0, false}, {"{}", 0, false},
		} {
			n, isLimit, err := assistantLimitSetting(key, json.RawMessage(tc.raw))
			if !isLimit {
				t.Fatalf("%s: not taken for a limit", key)
			}
			if tc.ok {
				if err != nil || n != tc.want {
					t.Errorf("%s=%s: %d, %v; want %d", key, tc.raw, n, err, tc.want)
				}
				continue
			}
			if !errors.Is(err, model.ErrValidation) || errKey(err) != "assistant_limit_invalid" {
				t.Errorf("%s=%s: err = %v, want assistant_limit_invalid", key, tc.raw, err)
				continue
			}
			if _, p := model.ErrorKey(err); p["setting"] != key || p["min"] != "1" || p["max"] != "16" {
				t.Errorf("%s=%s: params %v", key, tc.raw, p)
			}
		}
	}
	if _, isLimit, err := assistantLimitSetting(model.SettingAssistantModel, json.RawMessage(`"opus"`)); isLimit || err != nil {
		t.Fatalf("another key: %v %v", isLimit, err)
	}
}

func TestRunConcurrencyDefault(t *testing.T) {
	for in, want := range map[int]int{0: 2, -3: 2, 1: 1, 5: 5} {
		if got := runConcurrencyDefault(in); got != want {
			t.Errorf("runConcurrencyDefault(%d) = %d, want %d", in, got, want)
		}
	}
}

// newLimitEnv is an assistant env whose settings a test can change between
// sends.
func newLimitEnv(t *testing.T) (*asvEnv, *limitSettings) {
	t.Helper()
	e := newAsvEnv(t)
	ls := newLimitSettings()
	e.svc.settings = ls
	return e, ls
}

// The chat limit is read on each send that needs a process: a change applies
// to the next send, with no new service.
func TestAssistantSend_CapReadsTheSettingOnEachSend(t *testing.T) {
	e, ls := newLimitEnv(t)
	u := e.admin.UserID
	base := e.now.Add(-time.Hour)
	a, b := e.itemConv(t, u, 1), e.itemConv(t, u, 2)
	e.liveIdle(a, base) // oldest idle
	e.liveIdle(b, base.Add(10*time.Minute))

	ls.set(model.SettingAssistantMaxChats, "2")
	c := e.itemConv(t, u, 3)
	if _, err := e.svc.Send(context.Background(), e.admin, c, "hi", nil); err != nil {
		t.Fatal(err)
	}
	if got := e.runner.stoppedCopy(); len(got) != 1 || got[0] != a {
		t.Fatalf("at 2: stopped %v, want only %v", got, a)
	}

	// Raised to 3: b and c stay live, and d joins them.
	ls.set(model.SettingAssistantMaxChats, "3")
	d := e.itemConv(t, u, 4)
	if _, err := e.svc.Send(context.Background(), e.admin, d, "hi", nil); err != nil {
		t.Fatal(err)
	}
	if got := e.runner.stoppedCopy(); len(got) != 1 {
		t.Fatalf("at 3: stopped %v, want still only %v", got, a)
	}
	if n := e.runner.liveCount(b, c, d); n != 3 {
		t.Fatalf("at 3: %d live chats, want 3", n)
	}
}

// Lowering the limit stops no busy chat: the idle ones go, and the send is
// refused, naming the limit in force, while the busy ones keep it over.
func TestAssistantSend_LoweredCapStopsNoBusyChat(t *testing.T) {
	e, ls := newLimitEnv(t)
	u := e.admin.UserID
	base := e.now.Add(-time.Hour)
	busy1, busy2 := e.itemConv(t, u, 1), e.itemConv(t, u, 2)
	idle1, idle2 := e.itemConv(t, u, 3), e.itemConv(t, u, 4)
	for i, id := range []uuid.UUID{busy1, busy2, idle1, idle2} {
		e.liveIdle(id, base.Add(time.Duration(i)*time.Minute))
	}
	e.runner.inFlight[busy1] = true
	e.runner.inFlight[busy2] = true

	ls.set(model.SettingAssistantMaxChats, "1")
	conv := e.itemConv(t, u, 5)
	_, err := e.svc.Send(context.Background(), e.admin, conv, "hi", nil)
	if !errors.Is(err, model.ErrConflict) || errKey(err) != "assistant_too_many_chats" {
		t.Fatalf("got %v", err)
	}
	if _, p := model.ErrorKey(err); p["max"] != "1" {
		t.Fatalf("params %v, want max 1", p)
	}
	stopped := e.runner.stoppedCopy()
	for _, id := range stopped {
		if id == busy1 || id == busy2 {
			t.Fatalf("a busy chat was stopped: %v", stopped)
		}
	}
	if len(stopped) != 2 {
		t.Fatalf("stopped %v, want both idle chats", stopped)
	}
	if n := e.runner.liveCount(busy1, busy2); n != 2 {
		t.Fatalf("%d busy chats live, want 2", n)
	}
}

// A setting that can't be read, or no longer validates, leaves the default:
// it never stops a chat from starting.
func TestAssistantSend_BrokenCapSettingUsesTheDefault(t *testing.T) {
	for name, breakIt := range map[string]func(*limitSettings){
		"read error": func(ls *limitSettings) { ls.fail(model.SettingAssistantMaxChats, errors.New("db down")) },
		"invalid":    func(ls *limitSettings) { ls.set(model.SettingAssistantMaxChats, "99") },
		"cleared": func(ls *limitSettings) {
			ls.set(model.SettingAssistantMaxChats, "1")
			ls.clear(model.SettingAssistantMaxChats)
		},
	} {
		t.Run(name, func(t *testing.T) {
			e, ls := newLimitEnv(t)
			breakIt(ls)
			u := e.admin.UserID
			for i := 1; i <= 3; i++ {
				e.liveIdle(e.itemConv(t, u, i), e.now.Add(-time.Duration(i)*time.Minute))
			}
			if _, err := e.svc.Send(context.Background(), e.admin, e.itemConv(t, u, 4), "hi", nil); err != nil {
				t.Fatal(err)
			}
			if got := e.runner.stoppedCopy(); len(got) != 0 {
				t.Fatalf("stopped %v under the default of 4", got)
			}
		})
	}
}

func TestAssistant_StatusReportsTheLimits(t *testing.T) {
	e, ls := newLimitEnv(t)
	st, err := e.svc.Status(context.Background(), e.admin)
	if err != nil || st.MaxChatsSetting != 0 || st.RunConcurrencySetting != 0 ||
		st.MaxChatsDefault != 4 || st.RunConcurrencyDefault != 2 {
		t.Fatalf("unset: %+v %v", st, err)
	}

	ls.set(model.SettingAssistantMaxChats, "6")
	ls.set(model.SettingAssistantRunConcurrency, "3")
	e.svc.runDefault = 5 // as ASSISTANT_RUN_CONCURRENCY=5 would set it
	if st, err = e.svc.Status(context.Background(), e.admin); err != nil || st.MaxChatsSetting != 6 ||
		st.RunConcurrencySetting != 3 || st.RunConcurrencyDefault != 5 {
		t.Fatalf("set: %+v %v", st, err)
	}

	// A stored value that no longer validates reports as unset.
	ls.set(model.SettingAssistantMaxChats, "0")
	ls.fail(model.SettingAssistantRunConcurrency, errors.New("db down"))
	if st, err = e.svc.Status(context.Background(), e.admin); err != nil || st.MaxChatsSetting != 0 || st.RunConcurrencySetting != 0 {
		t.Fatalf("broken: %+v %v", st, err)
	}

	// The settings still show while the runner is down.
	ls.set(model.SettingAssistantMaxChats, "2")
	e.runner.mu.Lock()
	e.runner.statusErr = assistant.ErrRunnerUnreachable
	e.runner.mu.Unlock()
	if st, err = e.svc.Status(context.Background(), e.admin); err != nil || st.Reachable || st.MaxChatsSetting != 2 {
		t.Fatalf("unreachable: %+v %v", st, err)
	}
}

func TestNewAssistantService_RunDefaultFromDeps(t *testing.T) {
	if s := NewAssistantService(AssistantDeps{}); s.runDefault != 2 {
		t.Fatalf("zero: runDefault = %d, want 2", s.runDefault)
	}
	if s := NewAssistantService(AssistantDeps{RunConcurrency: 7}); s.runDefault != 7 {
		t.Fatalf("7: runDefault = %d, want 7", s.runDefault)
	}
}

// newLimitRunEnv is a run service env with the default limit def and
// settings a test can change between passes.
func newLimitRunEnv(t *testing.T, def int) (*runSvcEnv, *limitSettings) {
	t.Helper()
	e := newRunSvcEnv(t, def)
	ls := newLimitSettings()
	e.svc.settings = ls
	return e, ls
}

// The run limit is read on each dispatcher pass.
func TestAssistantRunPass_ReadsTheLimitOnEachPass(t *testing.T) {
	e, ls := newLimitRunEnv(t, 1)
	ls.set(model.SettingAssistantRunConcurrency, "3")
	for i := 0; i < 5; i++ {
		e.queue(t)
	}
	e.svc.Pass(context.Background())
	if len(e.chats.started) != 3 {
		t.Fatalf("at 3: started %d runs, want 3", len(e.chats.started))
	}

	// Cleared: back to the default of 1, which the one running run fills.
	ls.clear(model.SettingAssistantRunConcurrency)
	start := e.now.Add(-time.Minute)
	e.store.running = []model.AssistantRun{{ID: uuid.New(), WorkItemID: uuid.New(), UserID: uuid.New(), StartedAt: &start}}
	e.chats.started = nil
	e.svc.Pass(context.Background())
	if len(e.chats.started) != 0 {
		t.Fatalf("cleared: started %d runs, want 0", len(e.chats.started))
	}
}

// Lowering the run limit ends no running run: those over it finish, and no
// new run starts meanwhile.
func TestAssistantRunPass_LoweredLimitStopsNothing(t *testing.T) {
	e, ls := newLimitRunEnv(t, 4)
	start := e.now.Add(-time.Minute)
	for i := 0; i < 3; i++ {
		e.store.running = append(e.store.running,
			model.AssistantRun{ID: uuid.New(), WorkItemID: uuid.New(), UserID: uuid.New(), StartedAt: &start})
	}
	e.queue(t)
	ls.set(model.SettingAssistantRunConcurrency, "1")
	e.svc.Pass(context.Background())
	if len(e.chats.started) != 0 || len(e.chats.stopped) != 0 || len(e.endedRuns()) != 0 || len(e.store.events) != 0 {
		t.Fatalf("a lowered limit touched a run: started %d, stopped %v, ended %+v, events %v",
			len(e.chats.started), e.chats.stopped, e.endedRuns(), e.store.events)
	}
}

// A run setting that can't be read, or no longer validates, leaves the
// service's default.
func TestAssistantRunPass_BrokenLimitUsesTheDefault(t *testing.T) {
	for name, breakIt := range map[string]func(*limitSettings){
		"read error": func(ls *limitSettings) { ls.fail(model.SettingAssistantRunConcurrency, errors.New("db down")) },
		"invalid":    func(ls *limitSettings) { ls.set(model.SettingAssistantRunConcurrency, `"lots"`) },
	} {
		t.Run(name, func(t *testing.T) {
			e, ls := newLimitRunEnv(t, 2)
			breakIt(ls)
			for i := 0; i < 4; i++ {
				e.queue(t)
			}
			e.svc.Pass(context.Background())
			if len(e.chats.started) != 2 {
				t.Fatalf("started %d runs, want the default 2", len(e.chats.started))
			}
		})
	}
}
