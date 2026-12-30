package service

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/assistant"
	"github.com/aidan-bailey/weaver/internal/model"
)

// runHooksSpy records the run hooks the service calls.
type runHooksSpy struct {
	mu      sync.Mutex
	ended   []runEnd
	refused []runRefusal
}

type runRefusal struct {
	run     uuid.UUID
	refusal model.AssistantRunRefusal
}

type runEnd struct {
	run, conv uuid.UUID
	code      string
}

func (h *runHooksSpy) RunTurnEnded(_ context.Context, runID, conv uuid.UUID, errCode string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.ended = append(h.ended, runEnd{runID, conv, errCode})
}

func (h *runHooksSpy) RunCallRefused(_ context.Context, runID uuid.UUID, r model.AssistantRunRefusal) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.refused = append(h.refused, runRefusal{runID, r})
}

func (h *runHooksSpy) refusedCopy() []runRefusal {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]runRefusal(nil), h.refused...)
}

func (h *runHooksSpy) endedCopy() []runEnd {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]runEnd(nil), h.ended...)
}

type runEnv struct {
	*asvEnv
	hooks *runHooksSpy
	conv  uuid.UUID
	turn  AssistantRunTurn
}

// newRunEnv is an assistant with run hooks, a triage skill, and the admin's
// conversation on ADEVT-5.
func newRunEnv(t *testing.T) *runEnv {
	t.Helper()
	e := &runEnv{asvEnv: newAsvEnv(t), hooks: &runHooksSpy{}}
	e.svc.SetRunHooks(e.hooks)
	e.skills.add("project", "triage", "TRIAGE BODY")
	e.conv = e.itemConv(t, e.admin.UserID, 5)
	action := uuid.New()
	skill := "triage"
	e.turn = AssistantRunTurn{RunID: uuid.New(), ActionID: &action, User: e.admin, Text: "/triage",
		From: "backlog", To: "open", FromName: "Backlog", ToName: "Triaged",
		Rule: assistant.UnattendedStandard, SkillName: &skill}
	return e
}

func (e *runEnv) feed(evs ...assistant.Event) {
	for _, ev := range evs {
		e.runner.streams[e.conv] <- ev
	}
}

// waitTurnDone waits until the conversation's turn is no longer in flight.
func (e *runEnv) waitTurnDone(t *testing.T) {
	t.Helper()
	eventually(t, "turn done", func() bool {
		v, err := e.svc.Conversation(context.Background(), e.admin, e.conv, nil, 50)
		return err == nil && !v.TurnInFlight
	})
}

// handled feeds a text delta numbered seq and waits until the consumer has
// handled it. The consumer handles one event at a time, so every earlier
// event's handle, the hook calls its deferred tail starts included, has
// returned; the delta itself starts none.
func (e *runEnv) handled(t *testing.T, seq int64) {
	t.Helper()
	e.feed(assistant.Event{Seq: seq, Type: assistant.EventTextDelta, Text: "."})
	eventually(t, "the consumer reached the barrier", func() bool {
		e.svc.mu.Lock()
		defer e.svc.mu.Unlock()
		st := e.svc.states[e.conv]
		return st != nil && st.lastSeq >= seq
	})
}

// hooksDone waits until every run hook call already started has returned. Call
// it only once nothing can start another (after handled, or once the call that
// would start one has returned): a hook started while it waits is a misuse of
// the WaitGroup, which the race detector reports.
func (e *runEnv) hooksDone() { e.svc.hooking.Wait() }

func TestStartRun_StopsALiveProcessAndStartsFresh(t *testing.T) {
	e := newRunEnv(t)
	old := e.liveIdle(e.conv, e.now)
	turnsAtStop := -1
	e.runner.onStop = func(uuid.UUID) { turnsAtStop = len(e.runner.turnsCopy()) }
	if err := e.svc.StartRun(context.Background(), e.conv, e.turn); err != nil {
		t.Fatal(err)
	}
	if got := e.runner.stoppedCopy(); len(got) != 1 || got[0] != e.conv {
		t.Fatalf("stopped %v", got)
	}
	if turnsAtStop != 0 {
		t.Fatalf("Stop came after %d SendTurn calls", turnsAtStop)
	}
	turns := e.runner.turnsCopy()
	if len(turns) != 1 || turns[0].WeaverAPIKey == "" {
		t.Fatalf("turns %+v", turns)
	}
	if !e.keys.wasRevoked(old) {
		t.Fatal("the stopped process's key was not revoked")
	}
	if c := e.repo.conv(e.conv); c.APIKeyID == nil || *c.APIKeyID == old {
		t.Fatalf("stored key %v", c.APIKeyID)
	}
}

// A run's fresh process resumes the chat's Claude session, so the run sees
// what the chat said before it.
func TestStartRun_ResumesTheChatsClaudeSession(t *testing.T) {
	e := newRunEnv(t)
	ctx := context.Background()
	if err := e.repo.SetSession(ctx, e.conv, "sess-1"); err != nil {
		t.Fatal(err)
	}
	e.liveIdle(e.conv, e.now)
	if err := e.svc.StartRun(ctx, e.conv, e.turn); err != nil {
		t.Fatal(err)
	}
	if got := e.runner.stoppedCopy(); len(got) != 1 || got[0] != e.conv {
		t.Fatalf("stopped %v, want the live process stopped first", got)
	}
	turns := e.runner.turnsCopy()
	if len(turns) != 1 || turns[0].ResumeSessionID != "sess-1" {
		t.Fatalf("turns %+v, want one resuming sess-1", turns)
	}
}

// A run on another agent's tool set that an older runner cannot start is
// refused before the chat's live process is stopped or its key revoked.
func TestStartRun_OutdatedRunnerStopsNothing(t *testing.T) {
	e := newRunEnv(t)
	conv := e.readerChat(t, 7)
	old := e.liveIdle(conv, e.now)
	err := e.svc.StartRun(context.Background(), conv, e.turn)
	if errKey(err) != "assistant_runner_outdated" {
		t.Fatalf("err = %v, want assistant_runner_outdated", err)
	}
	if got := e.runner.stoppedCopy(); len(got) != 0 {
		t.Fatalf("stopped %v, want nothing", got)
	}
	if e.keys.wasRevoked(old) {
		t.Fatal("the live process's key was revoked for a run that was refused")
	}
	if turns := e.runner.turnsCopy(); len(turns) != 0 {
		t.Fatalf("turns %+v", turns)
	}
	if n := len(e.keys.minted); n != 0 {
		t.Fatalf("%d keys minted", n)
	}
}

func TestStartRun_StoresTheRunRefOnTheUserMessage(t *testing.T) {
	e := newRunEnv(t)
	if err := e.svc.StartRun(context.Background(), e.conv, e.turn); err != nil {
		t.Fatal(err)
	}
	msgs := e.repo.messages()
	if len(msgs) != 1 || msgs[0].Role != model.AssistantRoleUser || msgs[0].ConversationID != e.conv {
		t.Fatalf("messages %+v", msgs)
	}
	var got struct {
		Text  string                 `json:"text"`
		Skill struct{ Name string }  `json:"skill"`
		Run   *model.AssistantRunRef `json:"run"`
	}
	if err := json.Unmarshal(msgs[0].Content, &got); err != nil {
		t.Fatal(err)
	}
	want := model.AssistantRunRef{ID: e.turn.RunID, ActionID: e.turn.ActionID, From: "backlog", To: "open",
		FromName: "Backlog", ToName: "Triaged"}
	if got.Text != "/triage" || got.Skill.Name != "triage" || got.Run == nil ||
		got.Run.ID != want.ID || *got.Run.ActionID != *want.ActionID || got.Run.From != want.From ||
		got.Run.To != want.To || got.Run.FromName != want.FromName || got.Run.ToName != want.ToName {
		t.Fatalf("stored %s", msgs[0].Content)
	}
}

// A run with no skill name sends its text as typed: a leading slash is not a
// skill, and an unknown one is not an error.
func TestStartRun_PromptOnlyTextIsNotASkill(t *testing.T) {
	e := newRunEnv(t)
	e.turn.Text, e.turn.SkillName = "/triage now", nil
	if err := e.svc.StartRun(context.Background(), e.conv, e.turn); err != nil {
		t.Fatal(err)
	}
	turns := e.runner.turnsCopy()
	if len(turns) != 1 || !strings.Contains(turns[0].Text, "/triage now") || strings.Contains(turns[0].Text, "<skill") {
		t.Fatalf("turns %+v", turns)
	}
	if got := e.skills.findsCopy(); len(got) != 0 {
		t.Fatalf("the skills were asked %+v", got)
	}
	msgs := e.repo.messages()
	if len(msgs) != 1 {
		t.Fatalf("messages %+v", msgs)
	}
	var stored map[string]json.RawMessage
	if err := json.Unmarshal(msgs[0].Content, &stored); err != nil {
		t.Fatal(err)
	}
	if _, has := stored["skill"]; has {
		t.Fatalf("stored %s, want no skill", msgs[0].Content)
	}
}

// With a skill name the text is parsed as a skill invocation, as before.
func TestStartRun_SkillNameParsesTheTextForASkill(t *testing.T) {
	e := newRunEnv(t)
	name := "triage"
	e.turn.Text, e.turn.SkillName = "/triage now", &name
	if err := e.svc.StartRun(context.Background(), e.conv, e.turn); err != nil {
		t.Fatal(err)
	}
	turns := e.runner.turnsCopy()
	if len(turns) != 1 || !strings.Contains(turns[0].Text, "<skill") || !strings.Contains(turns[0].Text, "TRIAGE BODY") {
		t.Fatalf("turns %+v", turns)
	}
}

func TestStartRun_BusyConversationAnswersTurnInFlight(t *testing.T) {
	e := newRunEnv(t)
	ctx := context.Background()
	if _, err := e.svc.Send(ctx, e.admin, e.conv, "still working?", nil); err != nil {
		t.Fatal(err)
	}
	turns, stops := len(e.runner.turnsCopy()), len(e.runner.stoppedCopy())
	err := e.svc.StartRun(ctx, e.conv, e.turn)
	if errKey(err) != "assistant_turn_in_flight" {
		t.Fatalf("err %v", err)
	}
	if len(e.runner.turnsCopy()) != turns || len(e.runner.stoppedCopy()) != stops {
		t.Fatal("a busy conversation was stopped or sent a turn")
	}
}

func TestStartRun_NonAdminRefused(t *testing.T) {
	e := newRunEnv(t)
	e.turn.User = &model.AuthInfo{UserID: e.admin.UserID, GlobalRole: "member"}
	if err := e.svc.StartRun(context.Background(), e.conv, e.turn); !errors.Is(err, model.ErrForbidden) {
		t.Fatalf("err %v", err)
	}
	if len(e.runner.turnsCopy()) != 0 {
		t.Fatal("a turn was sent")
	}
}

// A run's send that fails before the runner accepts it leaves no run mark: a
// later user turn's end is not the run's.
func TestStartRun_RefusedSendLeavesNoRunMark(t *testing.T) {
	e := newRunEnv(t)
	ctx := context.Background()
	e.runner.sendErrs = []error{assistant.ErrRunnerUnreachable}
	if err := e.svc.StartRun(ctx, e.conv, e.turn); errKey(err) != "assistant_runner_unreachable" {
		t.Fatalf("err %v", err)
	}
	if _, err := e.svc.Send(ctx, e.admin, e.conv, "hi", nil); err != nil {
		t.Fatal(err)
	}
	e.feed(assistant.Event{Seq: 1, Type: assistant.EventTurnDone})
	e.handled(t, 2)
	e.hooksDone()
	if got := e.hooks.endedCopy(); len(got) != 0 {
		t.Fatalf("hook called %+v", got)
	}
}

// The process a run stops may be seen to end only after the run's own
// process has started. Its end belongs to the old process: it neither closes
// the run's turn as crashed nor revokes the new process's key, and the run's
// turn still ends through the new process's events.
func TestStartRun_OldProcessEndDoesNotEndTheRun(t *testing.T) {
	e := newRunEnv(t)
	ctx := context.Background()
	if _, err := e.svc.Send(ctx, e.admin, e.conv, "earlier", nil); err != nil {
		t.Fatal(err)
	}
	e.feed(assistant.Event{Seq: 1, Type: assistant.EventTurnDone})
	e.waitTurnDone(t)

	oldStream := e.runner.streams[e.conv]
	e.runner.onStop = func(conv uuid.UUID) {
		// The old stream breaks before its process_exited arrives, which the
		// next read brings, and the old consumer reaches its cleanup while the
		// run's send holds the conversation lock.
		e.runner.mu.Lock()
		e.runner.streamErr = assistant.ErrRunnerUnreachable
		e.runner.streams[conv] = make(chan assistant.Event, 64)
		e.runner.streams[conv] <- assistant.Event{Seq: 2, Type: assistant.EventProcessExited}
		e.runner.mu.Unlock()
		close(oldStream)
		eventually(t, "old consumer ended", func() bool {
			e.svc.mu.Lock()
			defer e.svc.mu.Unlock()
			st := e.svc.states[conv]
			return st != nil && st.consumer == nil
		})
		e.runner.mu.Lock()
		e.runner.streamErr = nil
		e.runner.after = 2
		e.runner.mu.Unlock()
	}
	if err := e.svc.StartRun(ctx, e.conv, e.turn); err != nil {
		t.Fatal(err)
	}
	e.feed(assistant.Event{Seq: 3, Type: assistant.EventTextDone, Text: "triaged"})
	eventually(t, "run's answer stored", func() bool {
		for _, m := range e.repo.messages() {
			if m.Role == model.AssistantRoleAssistant && content(t, m)["text"] == "triaged" {
				return true
			}
		}
		return false
	})
	for _, m := range e.repo.messages() {
		if m.Role == model.AssistantRoleError {
			t.Fatalf("the old process's end was stored as the run's error: %s", m.Content)
		}
	}
	runKey := e.keys.minted[len(e.keys.minted)-1]
	if e.keys.wasRevoked(runKey) {
		t.Fatal("the run's key was revoked")
	}
	if got := e.hooks.endedCopy(); len(got) != 0 {
		t.Fatalf("hook called before the run's turn ended: %+v", got)
	}
	e.feed(assistant.Event{Seq: 4, Type: assistant.EventTurnDone})
	eventually(t, "run ended", func() bool { return len(e.hooks.endedCopy()) == 1 })
	if got := e.hooks.endedCopy()[0]; got != (runEnd{e.turn.RunID, e.conv, ""}) {
		t.Fatalf("hook %+v", got)
	}
}

func TestRunTurn_EndCallsHookWithErrorCode(t *testing.T) {
	e := newRunEnv(t)
	if err := e.svc.StartRun(context.Background(), e.conv, e.turn); err != nil {
		t.Fatal(err)
	}
	e.feed(assistant.Event{Seq: 1, Type: assistant.EventError, Code: assistant.ErrCodeUsageLimit},
		assistant.Event{Seq: 2, Type: assistant.EventError, Code: assistant.ErrCodeTurnFailed},
		assistant.Event{Seq: 3, Type: assistant.EventTurnDone})
	eventually(t, "hook", func() bool { return len(e.hooks.endedCopy()) == 1 })
	e.handled(t, 4)
	e.hooksDone()
	got := e.hooks.endedCopy()
	if len(got) != 1 || got[0] != (runEnd{e.turn.RunID, e.conv, "usage_limit"}) {
		t.Fatalf("hook %+v", got)
	}
}

func TestRunTurn_EndCallsHookOnSuccess(t *testing.T) {
	e := newRunEnv(t)
	if err := e.svc.StartRun(context.Background(), e.conv, e.turn); err != nil {
		t.Fatal(err)
	}
	e.feed(assistant.Event{Seq: 1, Type: assistant.EventTextDone, Text: "done"},
		assistant.Event{Seq: 2, Type: assistant.EventTurnDone})
	eventually(t, "hook", func() bool { return len(e.hooks.endedCopy()) == 1 })
	if got := e.hooks.endedCopy()[0]; got != (runEnd{e.turn.RunID, e.conv, ""}) {
		t.Fatalf("hook %+v", got)
	}
}

// A run ends where the process becomes free, not at a turn_done that leaves it
// busy.
func TestRunTurn_BusyTurnDoneDoesNotEndTheRun(t *testing.T) {
	e := newRunEnv(t)
	if err := e.svc.StartRun(context.Background(), e.conv, e.turn); err != nil {
		t.Fatal(err)
	}
	e.feed(assistant.Event{Seq: 1, Type: assistant.EventTurnDone, Busy: true})
	e.handled(t, 2)
	e.hooksDone()
	if got := e.hooks.endedCopy(); len(got) != 0 {
		t.Fatalf("the run ended while its process was busy: %+v", got)
	}
	e.feed(assistant.Event{Seq: 3, Type: assistant.EventIdle})
	eventually(t, "hook", func() bool { return len(e.hooks.endedCopy()) == 1 })
	if got := e.hooks.endedCopy()[0]; got != (runEnd{e.turn.RunID, e.conv, ""}) {
		t.Fatalf("hook %+v", got)
	}
}

func TestRunTurn_LaterTurnIsNotARun(t *testing.T) {
	e := newRunEnv(t)
	ctx := context.Background()
	if err := e.svc.StartRun(ctx, e.conv, e.turn); err != nil {
		t.Fatal(err)
	}
	e.feed(assistant.Event{Seq: 1, Type: assistant.EventTurnDone})
	eventually(t, "hook", func() bool { return len(e.hooks.endedCopy()) == 1 })
	e.waitTurnDone(t)
	if _, err := e.svc.Send(ctx, e.admin, e.conv, "thanks", nil); err != nil {
		t.Fatal(err)
	}
	e.feed(assistant.Event{Seq: 2, Type: assistant.EventError, Code: assistant.ErrCodeTurnFailed},
		assistant.Event{Seq: 3, Type: assistant.EventTurnDone})
	e.handled(t, 4)
	e.hooksDone()
	if got := e.hooks.endedCopy(); len(got) != 1 {
		t.Fatalf("hook called %d times: %+v", len(got), got)
	}
}

func TestRunTurn_CrashCallsHook(t *testing.T) {
	e := newRunEnv(t)
	if err := e.svc.StartRun(context.Background(), e.conv, e.turn); err != nil {
		t.Fatal(err)
	}
	// The runner loses the process mid-turn: the stream breaks and the
	// conversation is no longer live.
	e.runner.mu.Lock()
	e.runner.epoch = "e2"
	e.runner.live = map[uuid.UUID]bool{}
	e.runner.streamErr = assistant.ErrRunnerUnreachable
	close(e.runner.streams[e.conv])
	e.runner.mu.Unlock()
	eventually(t, "hook", func() bool { return len(e.hooks.endedCopy()) == 1 })
	if got := e.hooks.endedCopy()[0]; got != (runEnd{e.turn.RunID, e.conv, assistant.ErrCodeClaudeCrashed}) {
		t.Fatalf("hook %+v", got)
	}
}

func TestReattachRun_MarksTheCurrentTurn(t *testing.T) {
	e := newRunEnv(t)
	ctx := context.Background()
	k := uuid.New()
	_ = e.repo.SetAPIKey(ctx, e.conv, &k)
	_ = e.repo.SetProgress(ctx, e.conv, "e1", 7)
	e.runner.live[e.conv] = true
	e.runner.inFlight[e.conv] = true
	if in, err := e.svc.RunInFlight(ctx, e.conv); err != nil || !in {
		t.Fatalf("RunInFlight %v %v", in, err)
	}
	e.svc.ReattachRun(ctx, e.conv, e.turn.RunID, assistant.UnattendedReadOnly)
	if err := e.svc.ResumeConsumers(ctx); err != nil {
		t.Fatal(err)
	}
	// The reattached turn's approvals are judged by the rule it was given.
	e.feed(assistant.Event{Seq: 8, Type: assistant.EventApprovalRequested, ApprovalID: "ap-1", Tool: "update_items",
		Summary: "s", Input: json.RawMessage(`{"updates":[{"items":["A-1"],"priority":"high"}]}`)})
	eventually(t, "the call answered", func() bool { return len(e.runner.answersCopy()) == 1 })
	if got := e.runner.answersCopy()[0].answer; got.Allow {
		t.Fatalf("answered %+v, want a read_only refusal", got)
	}
	eventually(t, "the refusal reported", func() bool { return len(e.hooks.refusedCopy()) == 1 })
	if r := e.hooks.refusedCopy()[0]; r.refusal.Reason != assistant.RunRefusedReadOnly {
		t.Fatalf("refused %+v", r)
	}
	e.feed(assistant.Event{Seq: 9, Type: assistant.EventTurnDone})
	eventually(t, "hook", func() bool { return len(e.hooks.endedCopy()) == 1 })
	if got := e.hooks.endedCopy()[0]; got != (runEnd{e.turn.RunID, e.conv, ""}) {
		t.Fatalf("hook %+v", got)
	}
}

// reattachOwnItem reattaches the run under the own_item rule and feeds the
// approvals of add_comments on ADEVT-5 (the chat's item) and on ADEVT-6,
// checking the first is allowed and the second refused with other_item.
func (e *runEnv) reattachOwnItem(t *testing.T, ownAllowed bool) {
	t.Helper()
	ctx := context.Background()
	k := uuid.New()
	_ = e.repo.SetAPIKey(ctx, e.conv, &k)
	_ = e.repo.SetProgress(ctx, e.conv, "e1", 7)
	e.runner.live[e.conv] = true
	e.runner.inFlight[e.conv] = true
	e.svc.ReattachRun(ctx, e.conv, e.turn.RunID, assistant.UnattendedOwnItem)
	if err := e.svc.ResumeConsumers(ctx); err != nil {
		t.Fatal(err)
	}
	e.feed(assistant.Event{Seq: 8, Type: assistant.EventApprovalRequested, ApprovalID: "ap-1", Tool: "add_comments",
		Summary: "s", Input: json.RawMessage(`{"comments":[{"item":"ADEVT-5","body":"x"}]}`)})
	eventually(t, "the first call answered", func() bool { return len(e.runner.answersCopy()) == 1 })
	if got := e.runner.answersCopy()[0].answer; got.Allow != ownAllowed {
		t.Fatalf("own item answered %+v, want allow %v", got, ownAllowed)
	}
	e.feed(assistant.Event{Seq: 9, Type: assistant.EventApprovalRequested, ApprovalID: "ap-2", Tool: "add_comments",
		Summary: "s", Input: json.RawMessage(`{"comments":[{"item":"ADEVT-6","body":"x"}]}`)})
	eventually(t, "the second call answered", func() bool { return len(e.runner.answersCopy()) == 2 })
	if got := e.runner.answersCopy()[1].answer; got.Allow {
		t.Fatalf("other item answered %+v, want a refusal", got)
	}
}

// ReattachRun reads the chat's item itself, so a restarted API judges an
// own_item run's writes by it.
func TestReattachRun_OwnItemJudgesByTheChatsItem(t *testing.T) {
	e := newRunEnv(t)
	e.reattachOwnItem(t, true)
	eventually(t, "the refusal reported", func() bool { return len(e.hooks.refusedCopy()) == 1 })
	if r := e.hooks.refusedCopy()[0]; r.refusal.Reason != assistant.RunRefusedOtherItem || r.refusal.Params["item"] != "ADEVT-5" {
		t.Fatalf("refused %+v", r)
	}
}

// A chat whose item cannot be read keeps no item, and a run that does not know
// its item is refused every write as a tool, even one on the chat's own item.
func TestReattachRun_ItemLookupFailureRefusesEveryWrite(t *testing.T) {
	e := newRunEnv(t)
	e.repo.mu.Lock()
	e.repo.deleted[*e.repo.convs[e.conv].WorkItemID] = true
	e.repo.mu.Unlock()
	e.reattachOwnItem(t, false)
	eventually(t, "both refusals reported", func() bool { return len(e.hooks.refusedCopy()) == 2 })
	for _, r := range e.hooks.refusedCopy() {
		if r.refusal.Reason != assistant.RunRefusedTool || r.refusal.Tool != "add_comments" {
			t.Fatalf("refused %+v", r)
		}
		if _, has := r.refusal.Params["item"]; has {
			t.Fatalf("refusal %+v names an item", r)
		}
	}
}

// Only the own_item rule reads the chat's item: a reattach under another rule
// makes no lookup, so a chat whose item is gone is still judged by its rule.
func TestReattachRun_OnlyOwnItemReadsTheItem(t *testing.T) {
	e := newRunEnv(t)
	e.repo.mu.Lock()
	e.repo.deleted[*e.repo.convs[e.conv].WorkItemID] = true
	e.repo.mu.Unlock()
	e.svc.ReattachRun(context.Background(), e.conv, e.turn.RunID, assistant.UnattendedStandard)
	e.repo.mu.Lock()
	reads := e.repo.itemRefReads
	e.repo.mu.Unlock()
	if reads != 0 {
		t.Fatalf("a standard reattach read the chat's item %d times, want none", reads)
	}
	e.svc.ReattachRun(context.Background(), e.conv, e.turn.RunID, assistant.UnattendedOwnItem)
	e.repo.mu.Lock()
	reads = e.repo.itemRefReads
	e.repo.mu.Unlock()
	if reads != 1 {
		t.Fatalf("an own_item reattach read the chat's item %d times, want once", reads)
	}
}

func TestRunInFlight_OnlyTheCurrentEpochsBusyTurn(t *testing.T) {
	e := newRunEnv(t)
	ctx := context.Background()
	check := func(want bool) {
		t.Helper()
		if in, err := e.svc.RunInFlight(ctx, e.conv); err != nil || in != want {
			t.Fatalf("RunInFlight %v %v, want %v", in, err, want)
		}
	}
	check(false) // not live
	_ = e.repo.SetProgress(ctx, e.conv, "e1", 3)
	e.runner.live[e.conv] = true
	check(false) // live, idle
	e.runner.inFlight[e.conv] = true
	check(true)
	_ = e.repo.SetProgress(ctx, e.conv, "e0", 3)
	check(false) // a turn of another epoch's process
	e.runner.liveErr = assistant.ErrRunnerUnreachable
	if _, err := e.svc.RunInFlight(ctx, e.conv); err == nil {
		t.Fatal("no error from an unreachable runner")
	}
}

func TestEnsureRunChat_CreatesOrReopens(t *testing.T) {
	e := newRunEnv(t)
	ctx := context.Background()
	item := e.workItem(6)
	id, err := e.svc.EnsureRunChat(ctx, e.admin.UserID, item, asvAssistantAgentID)
	if err != nil {
		t.Fatal(err)
	}
	_ = e.repo.SetClosed(ctx, id, true)
	again, err := e.svc.EnsureRunChat(ctx, e.admin.UserID, item, asvAssistantAgentID)
	if err != nil || again != id || e.repo.conv(id).ClosedAt != nil {
		t.Fatalf("again %v %v closed %v", again, err, e.repo.conv(id).ClosedAt)
	}

	// A second agent on the same item and user has a conversation of its own.
	text := "Explain items."
	other := model.AssistantAgent{Key: "explainer", Name: "Explainer", Description: "Answers questions", Icon: "search",
		ToolSet: assistant.ToolSetReader, UnattendedRule: assistant.UnattendedReadOnly, Instructions: &text}
	if err := e.agents.Create(ctx, &other); err != nil {
		t.Fatal(err)
	}
	second, err := e.svc.EnsureRunChat(ctx, e.admin.UserID, item, other.ID)
	if err != nil || second == id || e.repo.conv(second).AgentID != other.ID {
		t.Fatalf("second agent's chat %v (err %v) must differ from %v and be the agent's", second, err, id)
	}
	if got, err := e.svc.EnsureRunChat(ctx, e.admin.UserID, item, asvAssistantAgentID); err != nil || got != id {
		t.Fatalf("the first agent's chat changed: %v %v", got, err)
	}

	// An agent that is not there is unknown.
	if _, err := e.svc.EnsureRunChat(ctx, e.admin.UserID, item, uuid.New()); errKey(err) != "assistant_agent_unknown" {
		t.Fatalf("unknown agent: err = %v, want assistant_agent_unknown", err)
	}
}

func TestStopRun_StopsMidTurn(t *testing.T) {
	e := newRunEnv(t)
	ctx := context.Background()
	if err := e.svc.StartRun(ctx, e.conv, e.turn); err != nil {
		t.Fatal(err)
	}
	if e.svc.StopIdleChat(ctx, e.conv) {
		t.Fatal("StopIdleChat stopped a chat mid-turn")
	}
	if err := e.svc.StopRun(ctx, e.conv); err != nil {
		t.Fatal(err)
	}
	if got := e.runner.stoppedCopy(); len(got) != 1 || got[0] != e.conv {
		t.Fatalf("stopped %v", got)
	}
}

func TestStopIdleChat_StopsAnIdleChat(t *testing.T) {
	e := newRunEnv(t)
	ctx := context.Background()
	if err := e.svc.StartRun(ctx, e.conv, e.turn); err != nil {
		t.Fatal(err)
	}
	e.feed(assistant.Event{Seq: 1, Type: assistant.EventTurnDone})
	e.waitTurnDone(t)
	if !e.svc.StopIdleChat(ctx, e.conv) {
		t.Fatal("idle chat not stopped")
	}
	if !e.keys.wasRevoked(e.keys.minted[0]) {
		t.Fatal("key not revoked")
	}
}

func TestStartRun_GeneralConversationRefused(t *testing.T) {
	e := newRunEnv(t)
	if err := e.svc.StartRun(context.Background(), e.admin.UserID, e.turn); errKey(err) != "assistant_conversation_not_found" {
		t.Fatalf("err %v", err)
	}
}

// assertStoppedOnce waits for the run's one chat_stopped end, then checks
// that the dropped turn's own late events cannot end it a second time: the
// dropped consumer reads none of them, and a crash the chat's next state sees
// with a turn in flight closes that turn without the run, whose mark went with
// the dropped state.
func (e *runEnv) assertStoppedOnce(t *testing.T) {
	t.Helper()
	eventually(t, "hook", func() bool { return len(e.hooks.endedCopy()) == 1 })
	if got := e.hooks.endedCopy()[0]; got != (runEnd{e.turn.RunID, e.conv, "chat_stopped"}) {
		t.Fatalf("hook %+v", got)
	}
	e.feed(assistant.Event{Seq: 1, Type: assistant.EventTurnDone},
		assistant.Event{Seq: 2, Type: assistant.EventProcessExited})
	e.svc.mu.Lock()
	st := e.svc.state(e.conv)
	st.consumer = nil
	st.turnInFlight, st.turnGen = true, 1
	e.svc.mu.Unlock()
	e.svc.processGone(context.Background(), e.conv, true, 2, true, 1)
	crashed := false
	for _, m := range e.repo.messages() {
		if m.Role == model.AssistantRoleError && content(t, m)["code"] == assistant.ErrCodeClaudeCrashed {
			crashed = true
		}
	}
	if !crashed {
		t.Fatal("processGone did not close the in-flight turn as crashed")
	}
	e.hooksDone()
	if got := e.hooks.endedCopy(); len(got) != 1 {
		t.Fatalf("hook called %d times: %+v", len(got), got)
	}
}

func TestRunTurn_NewChatEndsTheRun(t *testing.T) {
	e := newRunEnv(t)
	ctx := context.Background()
	if err := e.svc.StartRun(ctx, e.conv, e.turn); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.NewChat(ctx, e.admin, e.conv); err != nil {
		t.Fatal(err)
	}
	e.assertStoppedOnce(t)
}

func TestRunTurn_StopAllEndsTheRun(t *testing.T) {
	e := newRunEnv(t)
	ctx := context.Background()
	if err := e.svc.StartRun(ctx, e.conv, e.turn); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.StopAll(ctx); err != nil {
		t.Fatal(err)
	}
	e.assertStoppedOnce(t)
}

func TestRunTurn_CloseEndsTheRun(t *testing.T) {
	e := newRunEnv(t)
	ctx := context.Background()
	if err := e.svc.StartRun(ctx, e.conv, e.turn); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.CloseConversation(ctx, e.admin, e.conv); err != nil {
		t.Fatal(err)
	}
	e.assertStoppedOnce(t)
}

// A mark left on an idle chat (a reattached run whose turn_done was already
// recorded) ends its run when the chat is stopped for being idle.
func TestRunTurn_StopIdleChatEndsAMarkedIdleChat(t *testing.T) {
	e := newRunEnv(t)
	ctx := context.Background()
	e.liveIdle(e.conv, e.now)
	e.svc.ReattachRun(ctx, e.conv, e.turn.RunID, assistant.UnattendedStandard)
	if !e.svc.StopIdleChat(ctx, e.conv) {
		t.Fatal("idle chat not stopped")
	}
	e.assertStoppedOnce(t)
}

// A mark whose turn's end was never read (its consumer never resumed) is
// stale: the next turn on the chat replaces it and ends that run once.
func TestRunTurn_SendOverAStaleMarkEndsThatRun(t *testing.T) {
	e := newRunEnv(t)
	ctx := context.Background()
	e.svc.ReattachRun(ctx, e.conv, e.turn.RunID, assistant.UnattendedStandard)
	if _, err := e.svc.Send(ctx, e.admin, e.conv, "hello", nil); err != nil {
		t.Fatal(err)
	}
	eventually(t, "hook", func() bool { return len(e.hooks.endedCopy()) == 1 })
	if got := e.hooks.endedCopy()[0]; got != (runEnd{e.turn.RunID, e.conv, "chat_stopped"}) {
		t.Fatalf("hook %+v", got)
	}
	e.feed(assistant.Event{Seq: 1, Type: assistant.EventTurnDone})
	e.handled(t, 2)
	e.hooksDone()
	if got := e.hooks.endedCopy(); len(got) != 1 {
		t.Fatalf("hook called %d times: %+v", len(got), got)
	}
}

// A new run's turn over a stale mark ends the stale run, and its own mark
// is the one its turn_done reports.
func TestStartRun_OverAStaleMarkEndsThatRun(t *testing.T) {
	e := newRunEnv(t)
	ctx := context.Background()
	stale := uuid.New()
	e.svc.ReattachRun(ctx, e.conv, stale, assistant.UnattendedStandard)
	if err := e.svc.StartRun(ctx, e.conv, e.turn); err != nil {
		t.Fatal(err)
	}
	eventually(t, "stale run ended", func() bool { return len(e.hooks.endedCopy()) == 1 })
	if got := e.hooks.endedCopy()[0]; got != (runEnd{stale, e.conv, "chat_stopped"}) {
		t.Fatalf("hook %+v", got)
	}
	e.feed(assistant.Event{Seq: 1, Type: assistant.EventTurnDone})
	eventually(t, "run ended", func() bool { return len(e.hooks.endedCopy()) == 2 })
	e.handled(t, 2)
	e.hooksDone()
	got := e.hooks.endedCopy()
	if len(got) != 2 || got[1] != (runEnd{e.turn.RunID, e.conv, ""}) {
		t.Fatalf("hooks %+v", got)
	}
}

// ReattachRun over another run's mark ends that run once and keeps the new
// mark; reattaching the same run again ends nothing.
func TestReattachRun_OverAnotherRunsMarkEndsIt(t *testing.T) {
	e := newRunEnv(t)
	ctx := context.Background()
	k := uuid.New()
	_ = e.repo.SetAPIKey(ctx, e.conv, &k)
	_ = e.repo.SetProgress(ctx, e.conv, "e1", 7)
	e.runner.live[e.conv] = true
	e.runner.inFlight[e.conv] = true
	old := uuid.New()
	e.svc.ReattachRun(ctx, e.conv, old, assistant.UnattendedStandard)
	e.svc.ReattachRun(ctx, e.conv, e.turn.RunID, assistant.UnattendedStandard)
	e.svc.ReattachRun(ctx, e.conv, e.turn.RunID, assistant.UnattendedStandard)
	eventually(t, "old run ended", func() bool { return len(e.hooks.endedCopy()) == 1 })
	if got := e.hooks.endedCopy()[0]; got != (runEnd{old, e.conv, "chat_stopped"}) {
		t.Fatalf("hook %+v", got)
	}
	if err := e.svc.ResumeConsumers(ctx); err != nil {
		t.Fatal(err)
	}
	e.feed(assistant.Event{Seq: 8, Type: assistant.EventTurnDone})
	eventually(t, "new run ended", func() bool { return len(e.hooks.endedCopy()) == 2 })
	e.handled(t, 9)
	e.hooksDone()
	got := e.hooks.endedCopy()
	if len(got) != 2 || got[1] != (runEnd{e.turn.RunID, e.conv, ""}) {
		t.Fatalf("hooks %+v", got)
	}
}

// approvalContent is the stored approval message of conv's chat, which must be
// the only one.
func (e *runEnv) approvalContent(t *testing.T) map[string]any {
	t.Helper()
	var found []map[string]any
	for _, m := range e.repo.messages() {
		if m.Role == model.AssistantRoleApproval {
			found = append(found, content(t, m))
		}
	}
	if len(found) != 1 {
		t.Fatalf("%d approval messages", len(found))
	}
	return found[0]
}

// approvalEvent waits until the hub's backlog holds the approval_requested
// event of approval, and returns it as the panel receives it.
func (e *runEnv) approvalEvent(t *testing.T, approval string) assistant.Event {
	t.Helper()
	var found *assistant.Event
	eventually(t, "the approval published", func() bool {
		backlog, _, cancel, err := e.svc.Subscribe(context.Background(), e.admin, e.conv, 0)
		if err != nil {
			t.Fatal(err)
		}
		cancel()
		for _, ev := range backlog {
			if ev.Type == assistant.EventApprovalRequested && ev.ApprovalID == approval {
				found = &ev
				return true
			}
		}
		return false
	})
	return *found
}

func (e *runEnv) pendingApprovals(t *testing.T) int {
	t.Helper()
	v, err := e.svc.Conversation(context.Background(), e.admin, e.conv, nil, 50)
	if err != nil {
		t.Fatal(err)
	}
	return len(v.PendingApprovals)
}

func TestRunApproval_OwnItemAllowsItsItemAndRefusesAnother(t *testing.T) {
	e := newRunEnv(t)
	e.turn.Rule = assistant.UnattendedOwnItem
	if err := e.svc.StartRun(context.Background(), e.conv, e.turn); err != nil {
		t.Fatal(err)
	}
	e.feed(assistant.Event{Seq: 1, Type: assistant.EventApprovalRequested, ApprovalID: "ap-1", Tool: "add_comments",
		Summary: "s", Input: json.RawMessage(`{"comments":[{"item":"acme/ADEVT-5","body":"x"}]}`)})
	eventually(t, "the first call answered", func() bool { return len(e.runner.answersCopy()) == 1 })
	if got := e.runner.answersCopy()[0].answer; !got.Allow {
		t.Fatalf("own item answered %+v, want allowed", got)
	}
	e.feed(assistant.Event{Seq: 2, Type: assistant.EventApprovalRequested, ApprovalID: "ap-2", Tool: "add_comments",
		Summary: "s", Input: json.RawMessage(`{"comments":[{"item":"ADEVT-6","body":"x"}]}`)})
	eventually(t, "the second call answered", func() bool { return len(e.runner.answersCopy()) == 2 })
	got := e.runner.answersCopy()[1].answer
	if got.Allow || !strings.Contains(got.Message, "ADEVT-5") {
		t.Fatalf("other item answered %+v, want a refusal naming ADEVT-5", got)
	}
	eventually(t, "the refusal reported", func() bool { return len(e.hooks.refusedCopy()) == 1 })
	if r := e.hooks.refusedCopy()[0]; r.refusal.Reason != assistant.RunRefusedOtherItem || r.refusal.Params["item"] != "ADEVT-5" {
		t.Fatalf("refused %+v", r)
	}
	eventually(t, "both approvals stored", func() bool { return len(e.repo.messages()) == 3 })
	var second map[string]any
	for _, m := range e.repo.messages() {
		if m.Role == model.AssistantRoleApproval {
			if c := content(t, m); c["approval_id"] == "ap-2" {
				second = c
			}
		}
	}
	if second == nil || second["auto"] != true || second["reason"] != "other_item" {
		t.Fatalf("stored %v", second)
	}
}

func TestRunApproval_AllowedCallAnsweredAndStoredAuto(t *testing.T) {
	e := newRunEnv(t)
	if err := e.svc.StartRun(context.Background(), e.conv, e.turn); err != nil {
		t.Fatal(err)
	}
	input := json.RawMessage(`{"updates":[{"items":["A-1"],"priority":"high"}]}`)
	e.feed(assistant.Event{Seq: 1, Type: assistant.EventApprovalRequested, ApprovalID: "ap-1", Tool: "update_items",
		Summary: "update_items A-1: priority → high", Input: input})
	eventually(t, "the call answered", func() bool { return len(e.runner.answersCopy()) == 1 })
	got := e.runner.answersCopy()[0]
	if got.conv != e.conv || got.approval != "ap-1" || got.answer != (assistant.ApprovalAnswer{Allow: true}) {
		t.Fatalf("answered %+v", got)
	}
	if ev := e.approvalEvent(t, "ap-1"); !ev.Auto || ev.Reason != "" || len(ev.ReasonParams) != 0 {
		t.Fatalf("published %+v, want auto with no reason", ev)
	}
	eventually(t, "approval stored", func() bool { return len(e.repo.messages()) == 2 })
	c := e.approvalContent(t)
	if c["auto"] != true || c["reason"] != nil || c["reason_params"] != nil {
		t.Fatalf("stored %v", c)
	}
	// Every field the approval had before stays.
	if c["approval_id"] != "ap-1" || c["tool"] != "update_items" || c["summary"] != "update_items A-1: priority → high" ||
		c["outcome"] != "" || c["input"] == nil {
		t.Fatalf("stored %v", c)
	}
	if n := e.pendingApprovals(t); n != 0 {
		t.Fatalf("%d pending approvals", n)
	}
	// The call was answered, and handle starts a refusal's hook before the
	// answer's goroutine, so a refusal would be counted already.
	e.hooksDone()
	if got := e.hooks.refusedCopy(); len(got) != 0 {
		t.Fatalf("refused %+v", got)
	}
}

func TestRunApproval_RefusedCallAnsweredWithReason(t *testing.T) {
	e := newRunEnv(t)
	if err := e.svc.StartRun(context.Background(), e.conv, e.turn); err != nil {
		t.Fatal(err)
	}
	input := json.RawMessage(`{"updates":[{"items":["A-1"],"status":"Done"}]}`)
	e.feed(assistant.Event{Seq: 1, Type: assistant.EventApprovalRequested, ApprovalID: "ap-1", Tool: "update_items",
		Summary: "update_items A-1: status → Done", Input: input})
	eventually(t, "the call answered", func() bool { return len(e.runner.answersCopy()) == 1 })
	got := e.runner.answersCopy()[0].answer
	if got.Allow || got.ForChat || !strings.Contains(got.Message, "status") {
		t.Fatalf("answered %+v", got)
	}
	if ev := e.approvalEvent(t, "ap-1"); !ev.Auto || ev.Reason != "fields" ||
		!maps.Equal(ev.ReasonParams, map[string]string{"fields": "status", "tool": "update_items"}) {
		t.Fatalf("published %+v, want auto with reason fields on status", ev)
	}
	eventually(t, "approval stored", func() bool { return len(e.repo.messages()) == 2 })
	c := e.approvalContent(t)
	if c["auto"] != true || c["reason"] != "fields" {
		t.Fatalf("stored %v", c)
	}
	params, _ := c["reason_params"].(map[string]any)
	if len(params) == 0 {
		t.Fatalf("stored %v", c)
	}
	if n := e.pendingApprovals(t); n != 0 {
		t.Fatalf("%d pending approvals", n)
	}
	eventually(t, "the refusal reported", func() bool { return len(e.hooks.refusedCopy()) == 1 })
	r := e.hooks.refusedCopy()[0]
	if r.run != e.turn.RunID || r.refusal.Tool != "update_items" || r.refusal.Reason != "fields" ||
		r.refusal.Params["fields"] != "status" {
		t.Fatalf("refused %+v", r)
	}
}

// The run's rule decides: read_only refuses a write the standard rule allows.
func TestRunApproval_ReadOnlyRefusesAWriteTheStandardRuleAllows(t *testing.T) {
	e := newRunEnv(t)
	e.turn.Rule = assistant.UnattendedReadOnly
	if err := e.svc.StartRun(context.Background(), e.conv, e.turn); err != nil {
		t.Fatal(err)
	}
	input := json.RawMessage(`{"updates":[{"items":["A-1"],"priority":"high"}]}`)
	e.feed(assistant.Event{Seq: 1, Type: assistant.EventApprovalRequested, ApprovalID: "ap-1", Tool: "update_items",
		Summary: "update_items A-1: priority → high", Input: input})
	eventually(t, "the call answered", func() bool { return len(e.runner.answersCopy()) == 1 })
	if got := e.runner.answersCopy()[0].answer; got.Allow || !strings.Contains(got.Message, "update_items") {
		t.Fatalf("answered %+v", got)
	}
	eventually(t, "approval stored", func() bool { return len(e.repo.messages()) == 2 })
	if c := e.approvalContent(t); c["auto"] != true || c["reason"] != assistant.RunRefusedReadOnly {
		t.Fatalf("stored %v", c)
	}
	eventually(t, "the refusal reported", func() bool { return len(e.hooks.refusedCopy()) == 1 })
	if r := e.hooks.refusedCopy()[0]; r.run != e.turn.RunID || r.refusal.Tool != "update_items" || r.refusal.Reason != assistant.RunRefusedReadOnly {
		t.Fatalf("refused %+v", r)
	}
	// The same call under the standard rule is allowed (TestRunApproval_AllowedCallAnsweredAndStoredAuto).
}

// An approval in a turn that is not a run's stays the user's to answer.
func TestRunApproval_UserTurnApprovalLeftToTheUser(t *testing.T) {
	e := newRunEnv(t)
	if _, err := e.svc.Send(context.Background(), e.admin, e.conv, "hi", nil); err != nil {
		t.Fatal(err)
	}
	e.feed(assistant.Event{Seq: 1, Type: assistant.EventApprovalRequested, ApprovalID: "ap-1", Tool: "update_items",
		Summary: "s", Input: json.RawMessage(`{"updates":[{"items":["A-1"],"priority":"high"}]}`)})
	eventually(t, "approval stored", func() bool { return len(e.repo.messages()) == 2 })
	eventually(t, "approval pending", func() bool { return e.pendingApprovals(t) == 1 })
	c := e.approvalContent(t)
	if _, has := c["auto"]; has {
		t.Fatalf("stored %v", c)
	}
	if ev := e.approvalEvent(t, "ap-1"); ev.Auto || ev.Reason != "" {
		t.Fatalf("published %+v, want the user's to answer", ev)
	}
	// No answer and no refusal: the approval stays pending (above), and once
	// the consumer is past it no hook it could start is still running.
	e.handled(t, 2)
	e.hooksDone()
	if got := e.runner.answersCopy(); len(got) != 0 {
		t.Fatalf("answered %+v", got)
	}
	if got := e.hooks.refusedCopy(); len(got) != 0 {
		t.Fatalf("refused %+v", got)
	}
}

// A person cannot answer a run's approval, whatever it is.
func TestRunApproval_AnswerRefusedDuringARunTurn(t *testing.T) {
	e := newRunEnv(t)
	if err := e.svc.StartRun(context.Background(), e.conv, e.turn); err != nil {
		t.Fatal(err)
	}
	err := e.svc.Answer(context.Background(), e.admin, e.conv, "ap-1", assistant.ApprovalAnswer{Allow: true})
	if errKey(err) != "assistant_approval_gone" {
		t.Fatalf("err %v", err)
	}
	if got := e.runner.answersCopy(); len(got) != 0 {
		t.Fatalf("answered %+v", got)
	}
}

// A reattached run's mark refuses answers before ResumeConsumers marks its
// turn in flight: the mark alone makes the approvals the run's.
func TestRunApproval_AnswerRefusedOnAReattachedRunBeforeResume(t *testing.T) {
	e := newRunEnv(t)
	e.svc.ReattachRun(context.Background(), e.conv, e.turn.RunID, assistant.UnattendedStandard)
	for _, a := range []assistant.ApprovalAnswer{{Allow: true}, {Allow: true, ForChat: true}} {
		err := e.svc.Answer(context.Background(), e.admin, e.conv, "ap-1", a)
		if errKey(err) != "assistant_approval_gone" {
			t.Fatalf("answer %+v: err %v", a, err)
		}
	}
	if got := e.runner.answersCopy(); len(got) != 0 {
		t.Fatalf("answered %+v", got)
	}
}
