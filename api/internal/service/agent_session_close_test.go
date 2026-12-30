package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog"

	"github.com/aidan-bailey/weaver/internal/loom"
	"github.com/aidan-bailey/weaver/internal/model"
)

const closeLoomID = 7001 // what the fake loom's Create returns

// closingRow starts a session for the item and puts it in a close at step.
func (e *asEnv) closingRow(t *testing.T, step string) *model.LoomSession {
	t.Helper()
	row := e.sessions.rows[e.start(t).ID]
	at := e.now
	row.CloseRequestedAt, row.CloseStep = &at, &step
	if step == model.LoomCloseStepKilling {
		row.ArchivedAt = &at // the killing step is only reached once archived
	}
	e.loom.states[closeLoomID] = loom.SessionState{Status: "Paused"}
	e.loom.raw[closeLoomID] = `{"id":7001,"remote_url":"https://loom.example/s/7001"}`
	return row
}

func rejected(status int) error { return &loom.RejectedError{Status: status, Message: "no"} }

func (e *asEnv) sync(t *testing.T) {
	t.Helper()
	if err := e.svc.Sync(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func (e *asEnv) advance(t *testing.T) {
	t.Helper()
	if err := e.svc.AdvanceCloses(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func strVal(p *string) string {
	if p == nil {
		return "<nil>"
	}
	return *p
}

func turn(n int) json.RawMessage { return json.RawMessage(`{"n":` + strconv.Itoa(n) + `}`) }

func page(earlier *int64, ns ...int) loom.ChatPage {
	p := loom.ChatPage{Turns: []json.RawMessage{}, Earlier: earlier}
	for _, n := range ns {
		p.Turns = append(p.Turns, turn(n))
	}
	return p
}

// --- Close and Copy now ---

func TestAgentClose_Roles(t *testing.T) {
	ctx := context.Background()
	e := newASEnv(t)
	row := e.sessions.rows[e.start(t).ID]
	if _, err := e.svc.Close(ctx, e.user(model.ProjectRoleViewer), "PROJ", 23, AgentCloseOptions{}); !errors.Is(err, model.ErrForbidden) {
		t.Fatalf("viewer: %v", err)
	}
	member := e.user(model.ProjectRoleMember)
	view, err := e.svc.Close(ctx, member, "PROJ", 23, AgentCloseOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if strVal(row.CloseStep) != "wrapping_up" || row.CloseRequestedBy == nil || *row.CloseRequestedBy != member.UserID {
		t.Errorf("stored row: step %s by %v", strVal(row.CloseStep), row.CloseRequestedBy)
	}
	if !view.Session.Closing() || strVal(view.Session.CloseStep) != "wrapping_up" || *view.Session.CloseRequestedBy != member.UserID {
		t.Errorf("view: %+v", view.Session)
	}
}

// A person's Close never carries a final prompt.
func TestAgentClose_PassesNoClosePrompt(t *testing.T) {
	e := newASEnv(t)
	e.start(t)
	if _, err := e.svc.Close(context.Background(), e.user(model.ProjectRoleMember), "PROJ", 23, AgentCloseOptions{}); err != nil {
		t.Fatal(err)
	}
	if len(e.sessions.requestClosePrompts) != 1 || e.sessions.requestClosePrompts[0] != nil {
		t.Errorf("RequestClose prompts %v, want [nil]", e.sessions.requestClosePrompts)
	}
}

// A close that skips the wrap-up writes the skip with the close request and
// shows it on the returned session.
func TestAgentClose_SkipWrapUpReachesTheRow(t *testing.T) {
	e := newASEnv(t)
	row := e.sessions.rows[e.start(t).ID]
	view, err := e.svc.Close(context.Background(), e.user(model.ProjectRoleMember), "PROJ", 23, AgentCloseOptions{SkipWrapUp: true})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(e.sessions.requestCloseSkips, []bool{true}) {
		t.Errorf("RequestClose skips = %v, want [true]", e.sessions.requestCloseSkips)
	}
	if !row.CloseSkipWrapUp || !view.Session.CloseSkipWrapUp {
		t.Errorf("close_skip_wrap_up: stored %v, view %v; want both true", row.CloseSkipWrapUp, view.Session.CloseSkipWrapUp)
	}
}

// Closing a session that is already closing never requests a second close. At
// wrapping_up the skip joins the close through SetCloseSkipWrapUp; at any other
// step, or without the skip, the row comes back as it is.
func TestAgentClose_SkipOnAClosingSession(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name      string
		step      string
		skip      bool
		wantCalls int
		wantFlag  bool
	}{
		{"skip at wrapping_up", model.LoomCloseStepWrappingUp, true, 1, true},
		{"skip at pausing", model.LoomCloseStepPausing, true, 0, false},
		{"no skip at wrapping_up", model.LoomCloseStepWrappingUp, false, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newASEnv(t)
			row := e.sessions.rows[e.start(t).ID]
			member := e.user(model.ProjectRoleMember)
			if _, err := e.svc.Close(ctx, member, "PROJ", 23, AgentCloseOptions{}); err != nil {
				t.Fatal(err)
			}
			step := tc.step
			row.CloseStep = &step
			view, err := e.svc.Close(ctx, member, "PROJ", 23, AgentCloseOptions{SkipWrapUp: tc.skip})
			if err != nil {
				t.Fatal(err)
			}
			if e.sessions.requestCloseCalls != 1 {
				t.Errorf("RequestClose called %d times, want 1 (the first close)", e.sessions.requestCloseCalls)
			}
			if e.sessions.setSkipWrapUpCalls != tc.wantCalls {
				t.Errorf("SetCloseSkipWrapUp called %d times, want %d", e.sessions.setSkipWrapUpCalls, tc.wantCalls)
			}
			if view.Session.CloseSkipWrapUp != tc.wantFlag || row.CloseSkipWrapUp != tc.wantFlag {
				t.Errorf("close_skip_wrap_up: view %v, stored %v; want %v", view.Session.CloseSkipWrapUp, row.CloseSkipWrapUp, tc.wantFlag)
			}
			if strVal(view.Session.CloseStep) != tc.step {
				t.Errorf("view step %q, want %q", strVal(view.Session.CloseStep), tc.step)
			}
		})
	}
}

func TestAgentClose_Idempotent(t *testing.T) {
	ctx := context.Background()
	e := newASEnv(t)
	e.start(t)
	member := e.user(model.ProjectRoleMember)
	first, err := e.svc.Close(ctx, member, "PROJ", 23, AgentCloseOptions{})
	if err != nil {
		t.Fatal(err)
	}
	second, err := e.svc.Close(ctx, member, "PROJ", 23, AgentCloseOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if e.sessions.requestCloseCalls != 1 {
		t.Errorf("RequestClose called %d times, want 1", e.sessions.requestCloseCalls)
	}
	if first.Session.ID != second.Session.ID || strVal(second.Session.CloseStep) != "wrapping_up" {
		t.Errorf("views differ: %+v vs %+v", first.Session, second.Session)
	}
}

func TestAgentClose_RetryAfterFailure(t *testing.T) {
	e := newASEnv(t)
	row := e.sessions.rows[e.start(t).ID]
	failed, key := model.LoomCloseStepFailed, "loom_chats_unreadable"
	row.CloseStep, row.CloseError, row.CloseSkipWrapUp = &failed, &key, true
	view, err := e.svc.Close(context.Background(), e.user(model.ProjectRoleMember), "PROJ", 23, AgentCloseOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if strVal(row.CloseStep) != "wrapping_up" || row.CloseError != nil || row.CloseRequestedAt == nil {
		t.Errorf("row: step %s error %v requested %v", strVal(row.CloseStep), row.CloseError, row.CloseRequestedAt)
	}
	if row.CloseSkipWrapUp || view.Session.CloseSkipWrapUp {
		t.Errorf("a retry must start with the wrap-up skip cleared: stored %v view %v", row.CloseSkipWrapUp, view.Session.CloseSkipWrapUp)
	}
}

func TestAgentClose_NotConfiguredAndNoSession(t *testing.T) {
	ctx := context.Background()
	e := newASEnv(t)
	row := e.sessions.rows[e.start(t).ID]
	member := e.user(model.ProjectRoleMember)
	if _, err := NewAgentSessionService(e.deps(nil)).Close(ctx, member, "PROJ", 23, AgentCloseOptions{}); asKey(err) != "loom_not_configured" {
		t.Errorf("disabled: %v", err)
	}
	ended := e.now
	row.EndedAt = &ended
	if _, err := e.svc.Close(ctx, member, "PROJ", 23, AgentCloseOptions{}); asKey(err) != "agent_session_gone" {
		t.Errorf("ended: %v", err)
	}
	if e.sessions.requestCloseCalls != 0 {
		t.Error("RequestClose must not be called")
	}
	if _, err := e.svc.Close(ctx, member, "PROJ", 99, AgentCloseOptions{}); err == nil {
		t.Error("an unknown item must fail")
	}
}

func TestAgentCopyNow(t *testing.T) {
	ctx := context.Background()
	e := newASEnv(t)
	member := e.user(model.ProjectRoleMember)
	row := e.sessions.rows[e.start(t).ID]
	if _, err := e.svc.CopyNow(ctx, member, "PROJ", 23); asKey(err) != "agent_session_not_closing" {
		t.Errorf("not closing: %v", err)
	}
	if _, err := e.svc.CopyNow(ctx, e.user(model.ProjectRoleViewer), "PROJ", 23); !errors.Is(err, model.ErrForbidden) {
		t.Errorf("viewer: %v", err)
	}
	at, step := e.now, model.LoomCloseStepCopying
	row.CloseRequestedAt, row.CloseStep = &at, &step
	view, err := e.svc.CopyNow(ctx, member, "PROJ", 23)
	if err != nil || row.CloseSkipJobs || view.Session.CloseSkipJobs {
		t.Errorf("copying must be unchanged: %v, skip %v", err, row.CloseSkipJobs)
	}
	step = model.LoomCloseStepWaitingJobs
	view, err = e.svc.CopyNow(ctx, member, "PROJ", 23)
	if err != nil || !row.CloseSkipJobs || !view.Session.CloseSkipJobs {
		t.Errorf("waiting_jobs: %v, skip %v", err, row.CloseSkipJobs)
	}
}

func TestAgentSkipWrapUp(t *testing.T) {
	ctx := context.Background()
	e := newASEnv(t)
	member := e.user(model.ProjectRoleMember)
	row := e.sessions.rows[e.start(t).ID]
	if _, err := e.svc.SkipWrapUp(ctx, member, "PROJ", 23); asKey(err) != "agent_session_not_closing" {
		t.Errorf("not closing: %v", err)
	}
	if _, err := e.svc.SkipWrapUp(ctx, e.user(model.ProjectRoleViewer), "PROJ", 23); !errors.Is(err, model.ErrForbidden) {
		t.Errorf("viewer: %v", err)
	}
	at, step := e.now, model.LoomCloseStepWrappingUp
	row.CloseRequestedAt, row.CloseStep = &at, &step
	view, err := e.svc.SkipWrapUp(ctx, member, "PROJ", 23)
	if err != nil || !row.CloseSkipWrapUp || !view.Session.CloseSkipWrapUp {
		t.Errorf("wrapping_up: %v, skip %v", err, row.CloseSkipWrapUp)
	}
	// Already set: no second store call, still returned.
	e.sessions.setSkipWrapUpErr = errors.New("must not be called")
	if view, err = e.svc.SkipWrapUp(ctx, member, "PROJ", 23); err != nil || !view.Session.CloseSkipWrapUp {
		t.Errorf("already skipped: %v", err)
	}
}

func TestAgentSkipWrapUp_PastStepUnchanged(t *testing.T) {
	e := newASEnv(t)
	row := e.closingRow(t, model.LoomCloseStepCopying)
	e.sessions.setSkipWrapUpErr = errors.New("must not be called")
	view, err := e.svc.SkipWrapUp(context.Background(), e.user(model.ProjectRoleMember), "PROJ", 23)
	if err != nil || row.CloseSkipWrapUp || view.Session.CloseSkipWrapUp {
		t.Errorf("copying must be unchanged: %v, skip %v", err, row.CloseSkipWrapUp)
	}
}

// --- the step machine ---

func TestAgentClose_HappyPathOneRun(t *testing.T) {
	e := newASEnv(t)
	row := e.closingRow(t, model.LoomCloseStepPausing)
	keyID := *row.APIKeyID
	e.loom.sessions = []loom.SessionState{{Status: "Running"}, {Status: "Paused"}}
	e.loom.chats = loom.Chats{
		Conversations: []loom.ChatConversation{{ID: "c1", Entrypoint: "cli", Current: true, Started: "2026-11-30T10:00:00Z", Bytes: 100}},
		Agents:        []loom.ChatAgent{{ID: "a1", Conversation: "c1", Type: "Explore", Description: "look", Bytes: 50}},
	}
	two := int64(2)
	e.loom.pages = map[string][]loom.ChatPage{
		"c1|":   {page(&two, 3, 4), page(nil, 1, 2)},
		"c1|a1": {page(nil, 5)},
	}
	e.loom.archive, e.loom.archiveSize = []byte("ZIP"), 3

	e.advance(t)

	if row.EndedAt == nil || strVal(row.CloseStep) != "closed" || row.CloseError != nil || row.APIKeyID != nil {
		t.Fatalf("row: ended %v step %s error %s", row.EndedAt, strVal(row.CloseStep), strVal(row.CloseError))
	}
	if len(e.keys.revoked) != 1 || e.keys.revoked[0] != keyID {
		t.Errorf("revoked %v, want the agent key", e.keys.revoked)
	}
	idx := map[string]int{}
	for i, c := range e.loom.calls {
		if _, ok := idx[c]; !ok {
			idx[c] = i
		}
	}
	if !(idx["pause"] < idx["chats"] && idx["chats"] < idx["turns"] && idx["turns"] < idx["archive"] && idx["archive"] < idx["kill"]) {
		t.Errorf("call order: %v", e.loom.calls)
	}
	if len(e.chats.rows) != 2 {
		t.Errorf("%d chats stored, want 2", len(e.chats.rows))
	}
	if string(e.store.objs[archiveKey(row.ID, "chats.zip")]) != "ZIP" || row.ArchiveZipKey == nil || *row.ArchiveZipBytes != 3 || row.ArchivedAt == nil {
		t.Errorf("zip: %+v", row)
	}
	if got := string(e.store.objs[archiveKey(row.ID, "session.json")]); got != e.loom.raw[closeLoomID] {
		t.Errorf("session.json = %q", got)
	}
	if e.store.types[archiveKey(row.ID, "session.json")] != "application/json" {
		t.Error("session.json content type")
	}
}

func TestAgentClose_PauseRetriedOn503And409(t *testing.T) {
	cases := map[string]struct {
		pauseErr error
		sessions []loom.SessionState
	}{
		"503":              {pauseErr: loom.ErrNotFinished},
		"409":              {pauseErr: rejected(409)},
		"400":              {pauseErr: rejected(400)},
		"still not paused": {sessions: []loom.SessionState{{Status: "Running"}, {Status: "Running"}}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			e := newASEnv(t)
			row := e.closingRow(t, model.LoomCloseStepPausing)
			e.loom.states[closeLoomID] = loom.SessionState{Status: "Running"}
			e.loom.pauseErr, e.loom.sessions = c.pauseErr, c.sessions
			e.advance(t)
			if strVal(row.CloseStep) != "pausing" || row.CloseError != nil || row.CloseRequestedAt == nil || row.EndedAt != nil {
				t.Errorf("row: step %s error %s requested %v", strVal(row.CloseStep), strVal(row.CloseError), row.CloseRequestedAt)
			}
			if e.loom.called("chats") != 0 || e.loom.called("kill") != 0 {
				t.Errorf("calls: %v", e.loom.calls)
			}
		})
	}
}

func TestAgentClose_PauseClearsAnEarlierError(t *testing.T) {
	e := newASEnv(t)
	row := e.closingRow(t, model.LoomCloseStepPausing)
	e.loom.states[closeLoomID] = loom.SessionState{Status: "Running"}
	e.loom.pauseErr = loom.ErrUnreachable
	e.advance(t)
	if strVal(row.CloseError) != "loom_unreachable" || strVal(row.CloseStep) != "pausing" {
		t.Fatalf("after an unreachable pause: step %s error %s", strVal(row.CloseStep), strVal(row.CloseError))
	}
	e.loom.pauseErr = loom.ErrNotFinished
	e.advance(t)
	if row.CloseError != nil {
		t.Errorf("a retry that only waits must forget the error, got %s", strVal(row.CloseError))
	}
}

func TestAgentClose_TransientLoomErrors(t *testing.T) {
	cases := map[string]struct {
		step string
		set  func(e *asEnv)
		want string
	}{
		"pause unauthorized": {model.LoomCloseStepPausing, func(e *asEnv) {
			e.loom.states[closeLoomID] = loom.SessionState{Status: "Running"}
			e.loom.pauseErr = loom.ErrUnauthorized
		}, "loom_unauthorized"},
		"chats unreachable":   {model.LoomCloseStepCopying, func(e *asEnv) { e.loom.chatsErr = loom.ErrUnreachable }, "loom_unreachable"},
		"chats rejected 400":  {model.LoomCloseStepCopying, func(e *asEnv) { e.loom.chatsErr = rejected(400) }, "loom_rejected"},
		"archive unreachable": {model.LoomCloseStepArchiving, func(e *asEnv) { e.loom.archiveErr = loom.ErrUnreachable }, "loom_unreachable"},
		"kill unreachable":    {model.LoomCloseStepKilling, func(e *asEnv) { e.loom.killErr = loom.ErrUnreachable }, "loom_unreachable"},
		"kill rejected":       {model.LoomCloseStepKilling, func(e *asEnv) { e.loom.killErr = rejected(409) }, "loom_rejected"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			e := newASEnv(t)
			row := e.closingRow(t, c.step)
			c.set(e)
			e.advance(t)
			if strVal(row.CloseError) != c.want || strVal(row.CloseStep) != c.step || row.EndedAt != nil || row.CloseRequestedAt == nil {
				t.Errorf("step %s error %s ended %v", strVal(row.CloseStep), strVal(row.CloseError), row.EndedAt)
			}
		})
	}
}

func TestAgentClose_WaitsForJobsUntilCopyNow(t *testing.T) {
	e := newASEnv(t)
	row := e.closingRow(t, model.LoomCloseStepPausing)
	e.loom.states[closeLoomID] = loom.SessionState{Status: "Paused", LiveJobs: 2}
	e.loom.archiveErr = rejected(409)
	e.advance(t)
	if strVal(row.CloseStep) != "waiting_jobs" || e.loom.called("chats") != 0 || e.loom.called("pause") != 0 {
		t.Fatalf("step %s calls %v", strVal(row.CloseStep), e.loom.calls)
	}
	if len(e.store.objs) != 0 {
		t.Errorf("nothing may be stored while jobs run: %v", e.store.puts)
	}
	if _, err := e.svc.CopyNow(context.Background(), e.user(model.ProjectRoleMember), "PROJ", 23); err != nil {
		t.Fatal(err)
	}
	e.advance(t)
	if e.loom.called("chats") != 1 || row.EndedAt == nil {
		t.Errorf("after Copy now: calls %v ended %v", e.loom.calls, row.EndedAt)
	}
}

func TestAgentClose_CopyStitchesPagesOldestFirst(t *testing.T) {
	e := newASEnv(t)
	row := e.closingRow(t, model.LoomCloseStepCopying)
	e.loom.chats = loom.Chats{Conversations: []loom.ChatConversation{
		{ID: "c 1", Entrypoint: "cli", Current: true, Started: "2026-11-30T10:00:00.5Z", Updated: "bogus", Bytes: 77}}}
	two := int64(2)
	e.loom.pages = map[string][]loom.ChatPage{"c 1|": {page(&two, 30, 40), page(nil, 10, 20)}}
	e.loom.archive, e.loom.archiveSize = []byte("ZIP"), 3

	e.advance(t)

	if got := strings.Join(e.loom.turnsCalls, ","); got != "c 1||,c 1||2" {
		t.Errorf("ChatTurns calls: %s", got)
	}
	key := archiveKey(row.ID, "conversations/c%201.json")
	var f struct {
		Conversation string            `json:"conversation"`
		Agent        *string           `json:"agent"`
		RemoteURL    string            `json:"remote_url"`
		Turns        []json.RawMessage `json:"turns"`
	}
	if err := json.Unmarshal(e.store.objs[key], &f); err != nil {
		t.Fatalf("stored file under %q: %v (keys %v)", key, err, e.store.puts)
	}
	var got []string
	for _, tr := range f.Turns {
		got = append(got, string(tr))
	}
	if strings.Join(got, "") != `{"n":10}{"n":20}{"n":30}{"n":40}` {
		t.Errorf("turns: %v", got)
	}
	if f.Conversation != "c 1" || f.Agent != nil || f.RemoteURL != "https://loom.example/s/7001" {
		t.Errorf("file header: %+v", f)
	}
	if e.store.types[key] != "application/json" {
		t.Errorf("content type %q", e.store.types[key])
	}
	if len(e.chats.rows) != 1 {
		t.Fatalf("rows: %+v", e.chats.rows)
	}
	c := e.chats.rows[0]
	if c.Kind != "conversation" || c.TurnCount != 4 || c.LoomBytes != 77 || c.StorageKey != key || !c.IsCurrent ||
		strVal(c.Entrypoint) != "cli" || c.ConversationID != "c 1" {
		t.Errorf("chat row: %+v", c)
	}
	if c.StartedAt == nil || !c.StartedAt.Equal(time.Date(2026, 11, 30, 10, 0, 0, 500_000_000, time.UTC)) || c.UpdatedAtLoom != nil {
		t.Errorf("times: started %v updated %v", c.StartedAt, c.UpdatedAtLoom)
	}
}

func TestAgentClose_CopyResumesSkippingStoredChats(t *testing.T) {
	e := newASEnv(t)
	row := e.closingRow(t, model.LoomCloseStepCopying)
	e.loom.chats = loom.Chats{
		Conversations: []loom.ChatConversation{{ID: "c1", Bytes: 10}, {ID: "c2", Bytes: 20}},
		Agents:        []loom.ChatAgent{{ID: "a1", Conversation: "c1", Bytes: 5}},
	}
	e.chats.rows = []model.LoomSessionChat{
		{ID: uuid.New(), LoomSessionRowID: row.ID, Kind: "conversation", LoomChatID: "c1", LoomBytes: 10, TurnCount: 1},
		{ID: uuid.New(), LoomSessionRowID: row.ID, Kind: "conversation", LoomChatID: "c2", LoomBytes: 15, TurnCount: 1},
		{ID: uuid.New(), LoomSessionRowID: row.ID, Kind: "agent", LoomChatID: "a1", LoomBytes: 5, TurnCount: 1},
		{ID: uuid.New(), LoomSessionRowID: uuid.New(), Kind: "conversation", LoomChatID: "c1", LoomBytes: 0},
	}
	e.loom.archive, e.loom.archiveSize = []byte("ZIP"), 3
	e.advance(t)
	if got := strings.Join(e.loom.turnsCalls, ","); got != "c2||" {
		t.Errorf("only the changed chat is re-copied, got %s", got)
	}
	if e.chats.rows[1].LoomBytes != 20 {
		t.Errorf("c2 row not updated: %+v", e.chats.rows[1])
	}
}

func TestAgentClose_SkipsMissingAgents(t *testing.T) {
	e := newASEnv(t)
	row := e.closingRow(t, model.LoomCloseStepCopying)
	e.loom.chats = loom.Chats{Agents: []loom.ChatAgent{{ID: "a1", Conversation: "c1", Missing: true, Bytes: 5}}}
	e.loom.archiveErr = rejected(409)
	e.advance(t)
	if e.loom.called("turns") != 0 || len(e.chats.rows) != 0 {
		t.Errorf("turns %d rows %v", e.loom.called("turns"), e.chats.rows)
	}
	if row.EndedAt == nil {
		t.Error("the close must go on")
	}
}

func TestAgentClose_AgentFileAndRow(t *testing.T) {
	e := newASEnv(t)
	row := e.closingRow(t, model.LoomCloseStepCopying)
	e.loom.chats = loom.Chats{Agents: []loom.ChatAgent{{ID: "a/1", Conversation: "../c", Type: "Explore", Description: "look", Started: "2026-11-30T10:00:00Z", Bytes: 5}}}
	e.loom.pages = map[string][]loom.ChatPage{"../c|a/1": {page(nil, 7)}}
	e.loom.archive, e.loom.archiveSize = []byte("ZIP"), 3
	e.advance(t)
	key := archiveKey(row.ID, "agents/..%2Fc/a%2F1.json")
	var f chatFile
	if err := json.Unmarshal(e.store.objs[key], &f); err != nil {
		t.Fatalf("file under %q: %v (keys %v)", key, err, e.store.puts)
	}
	if f.Conversation != "../c" || f.Agent == nil || *f.Agent != "a/1" || len(f.Turns) != 1 {
		t.Errorf("file: %+v", f)
	}
	c := e.chats.rows[0]
	if c.Kind != "agent" || c.ConversationID != "../c" || strVal(c.AgentType) != "Explore" || strVal(c.Description) != "look" || c.IsCurrent {
		t.Errorf("row: %+v", c)
	}
}

func TestAgentClose_CopyStorageFailureKeepsStep(t *testing.T) {
	e := newASEnv(t)
	row := e.closingRow(t, model.LoomCloseStepCopying)
	e.loom.chats = loom.Chats{Conversations: []loom.ChatConversation{{ID: "c1", Bytes: 1}}}
	e.store.putErr = func(string) error { return errors.New("disk full") }
	e.advance(t)
	if strVal(row.CloseStep) != "copying" || strVal(row.CloseError) != "archive_storage_failed" || len(e.chats.rows) != 0 {
		t.Errorf("step %s error %s rows %v", strVal(row.CloseStep), strVal(row.CloseError), e.chats.rows)
	}
}

func TestAgentClose_SessionObjectStorageFailureKeepsStep(t *testing.T) {
	e := newASEnv(t)
	row := e.closingRow(t, model.LoomCloseStepWaitingJobs)
	e.store.putErr = func(string) error { return errors.New("disk full") }
	e.advance(t)
	if strVal(row.CloseStep) != "waiting_jobs" || strVal(row.CloseError) != "archive_storage_failed" || e.loom.called("chats") != 0 {
		t.Errorf("step %s error %s", strVal(row.CloseStep), strVal(row.CloseError))
	}
}

func TestAgentClose_StepStoreFailureStopsTheRun(t *testing.T) {
	e := newASEnv(t)
	row := e.closingRow(t, model.LoomCloseStepWaitingJobs)
	e.sessions.setCloseStepErr = errors.New("db down")
	e.advance(t)
	if strVal(row.CloseStep) != "waiting_jobs" || e.loom.called("chats") != 0 {
		t.Errorf("step %s calls %v", strVal(row.CloseStep), e.loom.calls)
	}
}

// The temp-file and Seek failure branches of closeArchiving need filesystem
// fault injection and are not covered.

func TestAgentClose_StoreErrorBranches(t *testing.T) {
	ctx := context.Background()
	t.Run("RequestClose", func(t *testing.T) {
		e := newASEnv(t)
		e.start(t)
		e.sessions.requestCloseErr = errors.New("db down")
		if _, err := e.svc.Close(ctx, e.user(model.ProjectRoleMember), "PROJ", 23, AgentCloseOptions{}); err == nil || errors.Is(err, model.ErrNotFound) {
			t.Errorf("err %v, want the wrapped store error", err)
		}
	})
	t.Run("RequestClose on a row that just ended", func(t *testing.T) {
		e := newASEnv(t)
		e.start(t)
		e.sessions.requestCloseErr = model.ErrNotFound
		if _, err := e.svc.Close(ctx, e.user(model.ProjectRoleMember), "PROJ", 23, AgentCloseOptions{}); asKey(err) != "agent_session_gone" {
			t.Errorf("err %v", err)
		}
	})
	t.Run("CopyNow", func(t *testing.T) {
		e := newASEnv(t)
		row := e.closingRow(t, model.LoomCloseStepWaitingJobs)
		e.sessions.setSkipJobsErr = errors.New("db down")
		if _, err := e.svc.CopyNow(ctx, e.user(model.ProjectRoleMember), "PROJ", 23); err == nil || row.CloseSkipJobs {
			t.Errorf("err %v skip %v", err, row.CloseSkipJobs)
		}
	})
	t.Run("SkipWrapUp", func(t *testing.T) {
		e := newASEnv(t)
		row := e.closingRow(t, model.LoomCloseStepWrappingUp)
		e.sessions.setSkipWrapUpErr = errors.New("db down")
		if _, err := e.svc.SkipWrapUp(ctx, e.user(model.ProjectRoleMember), "PROJ", 23); err == nil || row.CloseSkipWrapUp {
			t.Errorf("err %v skip %v", err, row.CloseSkipWrapUp)
		}
	})
	t.Run("ChatTurns", func(t *testing.T) {
		e := newASEnv(t)
		row := e.closingRow(t, model.LoomCloseStepCopying)
		e.loom.chats = loom.Chats{Conversations: []loom.ChatConversation{{ID: "c1", Bytes: 1}}}
		e.loom.turnsErr = loom.ErrUnreachable
		e.advance(t)
		if strVal(row.CloseStep) != "copying" || strVal(row.CloseError) != "loom_unreachable" || len(e.chats.rows) != 0 {
			t.Errorf("step %s error %s", strVal(row.CloseStep), strVal(row.CloseError))
		}
	})
	t.Run("Upsert", func(t *testing.T) {
		e := newASEnv(t)
		row := e.closingRow(t, model.LoomCloseStepCopying)
		e.loom.chats = loom.Chats{Conversations: []loom.ChatConversation{{ID: "c1", Bytes: 1}}}
		e.chats.upsertErr = errors.New("db down")
		e.advance(t)
		if strVal(row.CloseStep) != "copying" || strVal(row.CloseError) != "archive_storage_failed" {
			t.Errorf("step %s error %s", strVal(row.CloseStep), strVal(row.CloseError))
		}
	})
	t.Run("ListBySession while copying", func(t *testing.T) {
		e := newASEnv(t)
		row := e.closingRow(t, model.LoomCloseStepCopying)
		e.chats.listErr = errors.New("db down")
		e.advance(t)
		if strVal(row.CloseStep) != "copying" || strVal(row.CloseError) != "archive_storage_failed" || e.loom.called("turns") != 0 {
			t.Errorf("step %s error %s", strVal(row.CloseStep), strVal(row.CloseError))
		}
	})
	t.Run("ListBySession on archive 409", func(t *testing.T) {
		e := newASEnv(t)
		row := e.closingRow(t, model.LoomCloseStepArchiving)
		e.loom.archiveErr = rejected(409)
		e.chats.listErr = errors.New("db down")
		e.advance(t)
		if strVal(row.CloseStep) != "archiving" || strVal(row.CloseError) != "archive_storage_failed" || row.ArchivedAt != nil {
			t.Errorf("step %s error %s archived %v", strVal(row.CloseStep), strVal(row.CloseError), row.ArchivedAt)
		}
	})
}

func TestAgentClose_ChatsUnreadableFails(t *testing.T) {
	e := newASEnv(t)
	row := e.closingRow(t, model.LoomCloseStepCopying)
	e.loom.chatsErr = rejected(409)
	e.advance(t)
	if strVal(row.CloseStep) != "failed" || strVal(row.CloseError) != "loom_chats_unreadable" || row.CloseRequestedAt != nil || row.EndedAt != nil {
		t.Errorf("row: step %s error %s requested %v", strVal(row.CloseStep), strVal(row.CloseError), row.CloseRequestedAt)
	}
	if e.loom.called("kill") != 0 || e.loom.called("archive") != 0 {
		t.Errorf("calls: %v", e.loom.calls)
	}
	e.advance(t) // an ordinary active row again: refreshed, not advanced
	if e.loom.called("chats") != 1 {
		t.Errorf("a failed close must not be retried by sync: %v", e.loom.calls)
	}
}

func TestAgentClose_ArchiveBusyStays(t *testing.T) {
	e := newASEnv(t)
	row := e.closingRow(t, model.LoomCloseStepArchiving)
	e.loom.archiveErr = loom.ErrArchiveBusy
	e.advance(t)
	if strVal(row.CloseStep) != "archiving" || strVal(row.CloseError) != "loom_archive_busy" || e.loom.called("kill") != 0 {
		t.Errorf("step %s error %s calls %v", strVal(row.CloseStep), strVal(row.CloseError), e.loom.calls)
	}
}

// loom answers 409 for any failure to export the archive, so with chats
// already copied it must not be taken for "no chats": the session is kept.
func TestAgentClose_Archive409WithChatsStays(t *testing.T) {
	e := newASEnv(t)
	row := e.closingRow(t, model.LoomCloseStepArchiving)
	e.chats.rows = []model.LoomSessionChat{{ID: uuid.New(), LoomSessionRowID: row.ID, Kind: "conversation", LoomChatID: "c1", LoomBytes: 1}}
	e.loom.archiveErr = rejected(409)
	e.advance(t)
	if strVal(row.CloseStep) != "archiving" || strVal(row.CloseError) != "loom_archive_unreadable" || row.ArchivedAt != nil || row.EndedAt != nil {
		t.Errorf("row: step %s error %s archived %v", strVal(row.CloseStep), strVal(row.CloseError), row.ArchivedAt)
	}
	if e.loom.called("kill") != 0 {
		t.Errorf("loom must not be killed: %v", e.loom.calls)
	}
}

func TestAgentClose_NoChatsNoZip(t *testing.T) {
	e := newASEnv(t)
	row := e.closingRow(t, model.LoomCloseStepArchiving)
	e.loom.archiveErr = rejected(409)
	e.advance(t)
	if row.EndedAt == nil || strVal(row.CloseStep) != "closed" || row.ArchiveZipKey != nil || row.ArchiveZipBytes != nil || row.ArchivedAt == nil {
		t.Errorf("row: %+v", row)
	}
	if _, ok := e.store.objs[archiveKey(row.ID, "chats.zip")]; ok || e.loom.called("kill") != 1 {
		t.Errorf("stored %v calls %v", e.store.puts, e.loom.calls)
	}
}

func TestAgentClose_ArchiveWithoutLength(t *testing.T) {
	e := newASEnv(t)
	row := e.closingRow(t, model.LoomCloseStepArchiving)
	e.loom.archive, e.loom.archiveSize = []byte("a zip of unknown length"), -1
	e.advance(t)
	key := archiveKey(row.ID, "chats.zip")
	if string(e.store.objs[key]) != "a zip of unknown length" || e.store.types[key] != "application/zip" {
		t.Errorf("stored %q (%s)", e.store.objs[key], e.store.types[key])
	}
	if row.ArchiveZipBytes == nil || *row.ArchiveZipBytes != int64(len("a zip of unknown length")) || strVal(row.ArchiveZipKey) != key {
		t.Errorf("row: key %s bytes %v", strVal(row.ArchiveZipKey), row.ArchiveZipBytes)
	}
	if row.EndedAt == nil {
		t.Error("must be killed after")
	}
}

func TestAgentClose_NeverKillsBeforeArchived(t *testing.T) {
	e := newASEnv(t)
	row := e.closingRow(t, model.LoomCloseStepArchiving)
	e.loom.archive, e.loom.archiveSize = []byte("ZIP"), 3
	e.store.putErr = func(key string) error {
		if strings.HasSuffix(key, "chats.zip") {
			return errors.New("bucket gone")
		}
		return nil
	}
	e.advance(t)
	if strVal(row.CloseError) != "archive_storage_failed" || strVal(row.CloseStep) != "archiving" || row.ArchivedAt != nil {
		t.Errorf("step %s error %s archived %v", strVal(row.CloseStep), strVal(row.CloseError), row.ArchivedAt)
	}
	if e.loom.called("kill") != 0 {
		t.Error("loom must not be killed before the zip is stored")
	}
}

func TestAgentClose_KillingWithoutArchivedGoesBack(t *testing.T) {
	e := newASEnv(t)
	row := e.closingRow(t, model.LoomCloseStepKilling)
	row.ArchivedAt = nil
	e.advance(t)
	if strVal(row.CloseStep) != "archiving" || row.EndedAt != nil || e.loom.called("kill") != 0 {
		t.Errorf("step %s ended %v calls %v", strVal(row.CloseStep), row.EndedAt, e.loom.calls)
	}
}

func TestAgentClose_ResumedInLoomGoesBackToPausing(t *testing.T) {
	for _, step := range []string{model.LoomCloseStepWaitingJobs, model.LoomCloseStepCopying} {
		e := newASEnv(t)
		row := e.closingRow(t, step)
		e.loom.states[closeLoomID] = loom.SessionState{Status: "Running"}
		e.advance(t)
		if strVal(row.CloseStep) != "pausing" || e.loom.called("chats") != 0 || len(e.store.puts) != 0 || row.EndedAt != nil {
			t.Errorf("%s: step %s calls %v puts %v", step, strVal(row.CloseStep), e.loom.calls, e.store.puts)
		}
	}
}

// closeGone leaves the final step to the store, which knows archived_at
// better than a row read earlier in the run.
func TestAgentClose_GoneUsesTheStoredArchivedAt(t *testing.T) {
	e := newASEnv(t)
	row := e.closingRow(t, model.LoomCloseStepArchiving)
	at := e.now
	row.ArchivedAt = &at // archived since the caller read its copy
	stale := *row
	stale.ArchivedAt = nil
	if err := e.svc.closeGone(context.Background(), &stale); err != nil {
		t.Fatal(err)
	}
	if strVal(row.CloseStep) != "closed" || row.CloseError != nil || row.EndedAt == nil {
		t.Errorf("stored row: step %s error %s", strVal(row.CloseStep), strVal(row.CloseError))
	}
}

// The read just before the kill is the last loom gives: a pushed head first
// seen there is stored and requests the mirror sync, which most likely carries
// the session's final commit.
func TestAgentClose_ReadBeforeTheKillRequestsAMirrorSyncOnANewPushedHead(t *testing.T) {
	e := newASEnv(t)
	row := e.closingRow(t, model.LoomCloseStepKilling)
	// The run's own read sees no push; only the read before the kill does.
	e.loom.sessions = []loom.SessionState{
		{Status: "Paused"},
		{Status: "Paused", Whereabouts: model.LoomWhereaboutsRead{Push: &model.LoomPushRead{Head: "p1"}}},
	}
	e.advance(t)
	if len(e.loom.sessions) != 0 {
		t.Fatalf("%d queued loom reads were never made", len(e.loom.sessions))
	}
	if !reflect.DeepEqual(e.mirrors.calls, []uuid.UUID{e.repo.ID}) {
		t.Fatalf("mirror syncs %v, want exactly one for %s", e.mirrors.calls, e.repo.ID)
	}
	if got := strVal(row.LoomPushHead); got != "p1" {
		t.Errorf("stored pushed head %s, want p1", got)
	}
	if e.loom.called("kill") != 1 || row.EndedAt == nil || strVal(row.CloseStep) != "closed" {
		t.Errorf("kills %d, ended %v, step %s; want the session killed and closed", e.loom.called("kill"), row.EndedAt, strVal(row.CloseStep))
	}
}

func TestAgentClose_KillNotFoundCountsAsDone(t *testing.T) {
	e := newASEnv(t)
	row := e.closingRow(t, model.LoomCloseStepKilling)
	e.loom.killErr = loom.ErrNotFound
	e.advance(t)
	if row.EndedAt == nil || strVal(row.CloseStep) != "closed" || row.CloseError != nil {
		t.Errorf("row: step %s error %s", strVal(row.CloseStep), strVal(row.CloseError))
	}
}

func TestAgentClose_KillNotFinishedStays(t *testing.T) {
	e := newASEnv(t)
	row := e.closingRow(t, model.LoomCloseStepKilling)
	e.loom.killErr = loom.ErrNotFinished
	e.advance(t)
	if row.EndedAt != nil || strVal(row.CloseStep) != "killing" || row.CloseError != nil {
		t.Errorf("row: step %s error %s", strVal(row.CloseStep), strVal(row.CloseError))
	}
}

func TestAgentClose_GoneDuringRefresh(t *testing.T) {
	for _, archived := range []bool{true, false} {
		e := newASEnv(t)
		row := e.closingRow(t, model.LoomCloseStepKilling)
		row.ArchivedAt = nil
		if archived {
			at := e.now
			row.ArchivedAt = &at
		}
		keyID := *row.APIKeyID
		e.loom.sessionErr[closeLoomID] = loom.ErrNotFound
		e.sync(t)
		if row.EndedAt == nil || len(e.keys.revoked) != 1 || e.keys.revoked[0] != keyID {
			t.Fatalf("archived=%v: ended %v revoked %v", archived, row.EndedAt, e.keys.revoked)
		}
		wantStep, wantErr := "closed", "<nil>"
		if !archived {
			wantStep, wantErr = "failed", "agent_session_gone"
		}
		if strVal(row.CloseStep) != wantStep || strVal(row.CloseError) != wantErr {
			t.Errorf("archived=%v: step %s error %s, want %s %s", archived, strVal(row.CloseStep), strVal(row.CloseError), wantStep, wantErr)
		}
	}
}

func TestAgentClose_GoneWhileAdvancing(t *testing.T) {
	e := newASEnv(t)
	row := e.closingRow(t, model.LoomCloseStepCopying)
	e.loom.chatsErr = loom.ErrNotFound
	e.advance(t)
	if row.EndedAt == nil || strVal(row.CloseStep) != "failed" || strVal(row.CloseError) != "agent_session_gone" {
		t.Errorf("row: step %s error %s", strVal(row.CloseStep), strVal(row.CloseError))
	}
}

func TestAgentClose_GoneOnGet(t *testing.T) {
	e := newASEnv(t)
	row := e.closingRow(t, model.LoomCloseStepCopying)
	e.loom.sessionErr[closeLoomID] = loom.ErrNotFound
	view, err := e.svc.Get(context.Background(), e.user(model.ProjectRoleViewer), "PROJ", 23)
	if err != nil {
		t.Fatal(err)
	}
	if row.EndedAt == nil || strVal(row.CloseStep) != "failed" || strVal(row.CloseError) != "agent_session_gone" {
		t.Errorf("row: step %s error %s", strVal(row.CloseStep), strVal(row.CloseError))
	}
	if view.Session.EndedAt == nil {
		t.Error("the view must show the ended row")
	}
}

func TestAgentClose_GoneOnRelay(t *testing.T) {
	e := newASEnv(t)
	row := e.closingRow(t, model.LoomCloseStepCopying)
	e.loom.sessionErr[closeLoomID] = loom.ErrNotFound
	_, err := e.svc.Turns(context.Background(), e.user(model.ProjectRoleViewer), "PROJ", 23, url.Values{})
	if asKey(err) != "agent_session_gone" {
		t.Fatalf("err %v", err)
	}
	if strVal(row.CloseStep) != "failed" || strVal(row.CloseError) != "agent_session_gone" {
		t.Errorf("a closing row must not be plainly ended: step %s error %s", strVal(row.CloseStep), strVal(row.CloseError))
	}
}

func TestAgentClose_SendAndAnswerRefusedWhileClosing(t *testing.T) {
	ctx := context.Background()
	e := newASEnv(t)
	e.closingRow(t, model.LoomCloseStepCopying)
	member := e.user(model.ProjectRoleMember)
	if _, err := e.svc.Send(ctx, member, "PROJ", 23, AgentSend{Text: "hi"}); asKey(err) != "agent_session_closing" {
		t.Errorf("Send: %v", err)
	}
	if err := e.svc.Answer(ctx, member, "PROJ", 23, "ask1", json.RawMessage(`{}`)); asKey(err) != "agent_session_closing" {
		t.Errorf("Answer: %v", err)
	}
	if len(e.loom.sent) != 0 || len(e.loom.answered) != 0 {
		t.Errorf("loom was called: %v %v", e.loom.sent, e.loom.answered)
	}
	if _, err := e.svc.Send(ctx, member, "PROJ", 23, AgentSend{}); !errors.Is(err, model.ErrConflict) {
		t.Error("the error must be a conflict")
	}
}

func TestAgentClose_EndForItemLeavesClosingRow(t *testing.T) {
	e := newASEnv(t)
	row := e.closingRow(t, model.LoomCloseStepCopying)
	if err := e.svc.EndForItem(context.Background(), e.item.ID); err != nil {
		t.Fatal(err)
	}
	if row.EndedAt != nil || len(e.keys.revoked) != 0 {
		t.Errorf("ended %v revoked %v", row.EndedAt, e.keys.revoked)
	}
}

func TestAgentClose_BudgetStopsAndNextRunResumes(t *testing.T) {
	e := newASEnv(t)
	row := e.closingRow(t, model.LoomCloseStepCopying)
	e.loom.chats = loom.Chats{Conversations: []loom.ChatConversation{{ID: "c1", Bytes: 1}, {ID: "c2", Bytes: 2}}}
	e.loom.onTurns = func() { e.now = e.now.Add(3 * time.Minute) }
	e.loom.archive, e.loom.archiveSize = []byte("ZIP"), 3

	e.advance(t)
	if got := strings.Join(e.loom.turnsCalls, ","); got != "c1||" || len(e.chats.rows) != 1 {
		t.Fatalf("first run: turns %s, %d rows", got, len(e.chats.rows))
	}
	if strVal(row.CloseStep) != "copying" || row.EndedAt != nil || row.CloseError != nil {
		t.Fatalf("first run left step %s error %s", strVal(row.CloseStep), strVal(row.CloseError))
	}

	e.advance(t)
	if got := strings.Join(e.loom.turnsCalls, ","); got != "c1||,c2||" || len(e.chats.rows) != 2 {
		t.Errorf("second run: turns %s, %d rows", got, len(e.chats.rows))
	}
	if row.EndedAt == nil || strVal(row.CloseStep) != "closed" {
		t.Errorf("second run: step %s", strVal(row.CloseStep))
	}
}

func TestAgentClose_BudgetStopsStartingRows(t *testing.T) {
	e := newASEnv(t)
	first := e.closingRow(t, model.LoomCloseStepCopying)
	first.CreatedAt = e.now.Add(-2 * time.Hour)
	// A second closing row for another item, behind the first in ListActive order.
	other := e.seedRow(i64(closeLoomID+1), e.now.Add(-time.Hour))
	at, step := e.now, model.LoomCloseStepPausing
	other.CloseRequestedAt, other.CloseStep = &at, &step
	e.loom.states[closeLoomID+1] = loom.SessionState{Status: "Paused"}
	e.loom.chats = loom.Chats{Conversations: []loom.ChatConversation{{ID: "c1", Bytes: 1}}}
	e.loom.onTurns = func() { e.now = e.now.Add(3 * time.Minute) }
	e.loom.archive, e.loom.archiveSize = []byte("ZIP"), 3
	e.advance(t)
	if first.EndedAt == nil {
		t.Fatal("the first row should finish")
	}
	if strVal(other.CloseStep) != "pausing" {
		t.Errorf("the second row must wait for the next run, got step %s", strVal(other.CloseStep))
	}
}

func TestAgentAdvanceCloses_UnreachableStops(t *testing.T) {
	e := newASEnv(t)
	row := e.closingRow(t, model.LoomCloseStepPausing)
	e.loom.states[closeLoomID] = loom.SessionState{Status: "Running"}
	e.loom.sessionErr[closeLoomID] = loom.ErrUnreachable
	e.advance(t)
	if e.loom.called("pause") != 0 || strVal(row.CloseError) != "loom_unreachable" || strVal(row.CloseStep) != "pausing" || row.EndedAt != nil {
		t.Errorf("calls %v close error %s step %s", e.loom.calls, strVal(row.CloseError), strVal(row.CloseStep))
	}
}

func TestAgentAdvanceCloses_GoneEndsTheClose(t *testing.T) {
	e := newASEnv(t)
	row := e.closingRow(t, model.LoomCloseStepCopying)
	e.loom.sessionErr[closeLoomID] = loom.ErrNotFound
	e.advance(t)
	if row.EndedAt == nil || strVal(row.CloseStep) != "failed" || strVal(row.CloseError) != "agent_session_gone" || len(e.keys.revoked) != 1 {
		t.Errorf("row: step %s error %s revoked %v", strVal(row.CloseStep), strVal(row.CloseError), e.keys.revoked)
	}
}

// The close stores the usage it read before the kill ends the row, which then
// keeps that figure.
func TestAgentClose_StoresUsageOnKillingRun(t *testing.T) {
	e := newASEnv(t)
	row := e.closingRow(t, model.LoomCloseStepKilling)
	e.loom.states[closeLoomID] = loom.SessionState{Status: "Paused", Usage: testUsage(2)}

	e.advance(t)

	if strVal(row.CloseStep) != "closed" || row.EndedAt == nil {
		t.Fatalf("step %s ended %v, want closed and ended", strVal(row.CloseStep), row.EndedAt)
	}
	if !reflect.DeepEqual(row.Usage, testUsage(2)) {
		t.Fatalf("usage %+v, want %+v stored before the kill ended the row", row.Usage, testUsage(2))
	}
}

// The close stores the whereabouts the first read answered before it advances the step.
func TestAgentClose_StoresWhereaboutsBeforeAdvancing(t *testing.T) {
	e := newASEnv(t)
	row := e.closingRow(t, model.LoomCloseStepPausing)
	// Only the first read (AdvanceCloses' own, before the step runs) carries the count; the
	// pause step's read after it answers empty whereabouts, so it cannot supply the stored values.
	e.loom.sessions = []loom.SessionState{
		{Status: "Running", Whereabouts: model.LoomWhereaboutsRead{Head: "h1", Ahead: intp(0)}},
		{Status: "Paused"},
	}

	e.advance(t)

	if strVal(row.HeadCommit) != "h1" {
		t.Fatalf("head %s, want h1", strVal(row.HeadCommit))
	}
	if a := row.UsableAhead(); a == nil || *a != 0 {
		t.Fatalf("usable ahead %v, want 0", a)
	}
}

// The close reads loom once more right before the kill, so the head it stores is the
// last one loom had.
func TestAgentClose_ReadsBeforeKill(t *testing.T) {
	e := newASEnv(t)
	row := e.closingRow(t, model.LoomCloseStepKilling)
	e.loom.sessions = []loom.SessionState{
		{Status: "Paused", Whereabouts: model.LoomWhereaboutsRead{Head: "h1"}},
		{Status: "Paused", Whereabouts: model.LoomWhereaboutsRead{Head: "h2"}},
	}

	e.advance(t)

	if strVal(row.CloseStep) != "closed" || row.EndedAt == nil || strVal(row.HeadCommit) != "h2" {
		t.Fatalf("step %s ended %v head %s, want closed, ended and h2", strVal(row.CloseStep), row.EndedAt, strVal(row.HeadCommit))
	}
	k := slices.Index(e.loom.calls, "kill")
	if k < 1 || e.loom.calls[k-1] != "session" {
		t.Fatalf("calls %v, want a session read just before the kill", e.loom.calls)
	}
}

// With merge tracking on, the close's reads store the branch too: AdvanceCloses' own read
// first, and the write-once rule skips the pre-kill read's.
func TestAgentClose_StoresBranchOnceWhenTrackingMerges(t *testing.T) {
	e := newASEnv(t)
	e.trackMerges()
	row := e.closingRow(t, model.LoomCloseStepKilling)
	e.loom.sessions = []loom.SessionState{{Status: "Paused", Branch: "agent/7"}, {Status: "Paused", Branch: "agent/other"}}

	e.advance(t)

	if !reflect.DeepEqual(e.sessions.setBranchCalls, []string{"agent/7"}) || strVal(row.Branch) != "agent/7" {
		t.Fatalf("SetBranch calls %v branch %s, want one call storing agent/7", e.sessions.setBranchCalls, strVal(row.Branch))
	}
}

// The read just before the kill stores a branch the earlier reads lacked.
func TestAgentClose_PreKillReadStoresBranch(t *testing.T) {
	e := newASEnv(t)
	e.trackMerges()
	row := e.closingRow(t, model.LoomCloseStepKilling)
	e.loom.sessions = []loom.SessionState{{Status: "Paused"}, {Status: "Paused", Branch: "agent/7"}}

	e.advance(t)

	if strVal(row.CloseStep) != "closed" || strVal(row.Branch) != "agent/7" {
		t.Fatalf("step %s branch %s, want closed and agent/7", strVal(row.CloseStep), strVal(row.Branch))
	}
}

func TestAgentClose_KillsWhenThePreKillReadFails(t *testing.T) {
	e := newASEnv(t)
	row := e.closingRow(t, model.LoomCloseStepKilling)
	e.loom.sessionErrs = []error{nil, loom.ErrUnreachable}

	e.advance(t)

	if len(e.loom.killed) != 1 || strVal(row.CloseStep) != "closed" {
		t.Fatalf("killed %v step %s, want one kill and closed", e.loom.killed, strVal(row.CloseStep))
	}
}

// A pre-kill read answering not found is not a reason to skip the kill: the
// kill's own not-found settles a session loom no longer has, and the close ends.
func TestAgentClose_KillsWhenThePreKillReadAnswersNotFound(t *testing.T) {
	e := newASEnv(t)
	row := e.closingRow(t, model.LoomCloseStepKilling)
	e.loom.sessionErrs = []error{nil, loom.ErrNotFound}

	e.advance(t)

	if len(e.loom.killed) != 1 || strVal(row.CloseStep) != "closed" || row.EndedAt == nil {
		t.Fatalf("killed %v step %s ended %v, want one kill and closed", e.loom.killed, strVal(row.CloseStep), row.EndedAt)
	}
}

// A failed pre-kill read is logged at warn level with the row's id, so a close
// that killed with stale branch facts can be traced.
func TestAgentClose_PreKillReadFailureLogsAWarningWithTheRow(t *testing.T) {
	for name, readErr := range map[string]error{"unreachable": loom.ErrUnreachable, "not found": loom.ErrNotFound} {
		t.Run(name, func(t *testing.T) {
			e := newASEnv(t)
			row := e.closingRow(t, model.LoomCloseStepKilling)
			e.loom.sessionErrs = []error{nil, readErr}
			var logs bytes.Buffer
			ctx := zerolog.New(&logs).WithContext(context.Background())

			if err := e.svc.AdvanceCloses(ctx); err != nil {
				t.Fatal(err)
			}

			var warned []string
			for _, line := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
				if strings.Contains(line, "reading loom before the kill failed") {
					warned = append(warned, line)
				}
			}
			if len(warned) != 1 {
				t.Fatalf("log lines about the pre-kill read = %d, want 1; log: %s", len(warned), logs.String())
			}
			for _, want := range []string{`"level":"warn"`, `"loom_session_row":"` + row.ID.String() + `"`} {
				if !strings.Contains(warned[0], want) {
					t.Errorf("log line %s lacks %s", warned[0], want)
				}
			}
		})
	}
}

// Sync only refreshes: a closing row stays where it is, and loom is not asked
// to pause or copy anything.
func TestAgentSync_DoesNotAdvanceCloses(t *testing.T) {
	e := newASEnv(t)
	row := e.closingRow(t, model.LoomCloseStepPausing)
	e.loom.states[closeLoomID] = loom.SessionState{Status: "Running"}
	e.sync(t)
	if e.loom.called("pause") != 0 || e.loom.called("chats") != 0 || e.loom.called("kill") != 0 || strVal(row.CloseStep) != "pausing" {
		t.Errorf("step %s calls %v", strVal(row.CloseStep), e.loom.calls)
	}
}

func TestAgentClose_NoStorageLeavesClosesWaiting(t *testing.T) {
	e := newASEnv(t)
	row := e.closingRow(t, model.LoomCloseStepWaitingJobs)
	d := e.deps(e.loom)
	d.Storage, d.Chats = nil, nil
	if err := NewAgentSessionService(d).AdvanceCloses(context.Background()); err != nil {
		t.Fatal(err)
	}
	if strVal(row.CloseStep) != "waiting_jobs" || e.loom.called("chats") != 0 {
		t.Errorf("step %s calls %v", strVal(row.CloseStep), e.loom.calls)
	}
}

func TestAgentClose_PlainRowsAreNotAdvanced(t *testing.T) {
	e := newASEnv(t)
	row := e.sessions.rows[e.start(t).ID]
	e.loom.states[closeLoomID] = loom.SessionState{Status: "Running"}
	e.advance(t)
	if row.CloseStep != nil || e.loom.called("pause") != 0 {
		t.Errorf("step %v calls %v", row.CloseStep, e.loom.calls)
	}
}

func TestArchiveKey(t *testing.T) {
	id := uuid.New()
	if got, want := archiveKey(id, "agents/c/a b.json"), "loom-archives/"+id.String()+"/agents/c/a b.json"; got != want {
		t.Errorf("archiveKey = %q, want %q", got, want)
	}
	if got, want := conversationKey(id, "../x"), "loom-archives/"+id.String()+"/conversations/..%2Fx.json"; got != want {
		t.Errorf("conversationKey = %q, want %q", got, want)
	}
	if got, want := agentChatKey(id, "c/1", "a b"), "loom-archives/"+id.String()+"/agents/c%2F1/a%20b.json"; got != want {
		t.Errorf("agentChatKey = %q, want %q", got, want)
	}
}

// --- the output hold ---

// fakeOutputHold answers HasPendingForSession with a fixed result.
type fakeOutputHold struct {
	pending bool
	err     error
	asked   []uuid.UUID
}

func (f *fakeOutputHold) HasPendingForSession(_ context.Context, rowID uuid.UUID) (bool, error) {
	f.asked = append(f.asked, rowID)
	return f.pending, f.err
}

// holdEnv is a closing session in the pausing step, in loom status loomStatus,
// with the hold set to hold (nil leaves SetOutputHold uncalled).
func holdEnv(t *testing.T, loomStatus string, hold *fakeOutputHold) (*asEnv, *model.LoomSession) {
	t.Helper()
	e := newASEnv(t)
	row := e.closingRow(t, model.LoomCloseStepPausing)
	e.loom.states[closeLoomID] = loom.SessionState{Status: loomStatus}
	if hold != nil {
		e.svc.SetOutputHold(hold)
	}
	return e, row
}

func TestAgentClose_PausingHoldsForPendingOutputWhileReady(t *testing.T) {
	hold := &fakeOutputHold{pending: true}
	e, row := holdEnv(t, "Ready", hold)
	e.advance(t)
	if e.loom.called("pause") != 0 {
		t.Errorf("paused a session with a pending output: %v", e.loom.calls)
	}
	if strVal(row.CloseStep) != "pausing" || row.EndedAt != nil || row.CloseError != nil {
		t.Errorf("row: step %s error %s", strVal(row.CloseStep), strVal(row.CloseError))
	}
	if len(hold.asked) != 1 || hold.asked[0] != row.ID {
		t.Errorf("hold asked about %v, want the row once", hold.asked)
	}
}

func TestAgentClose_PausingNoHoldWhenRunning(t *testing.T) {
	e, _ := holdEnv(t, "Running", &fakeOutputHold{pending: true})
	e.loom.sessions = []loom.SessionState{{Status: "Running"}, {Status: "Paused"}}
	e.advance(t)
	if e.loom.called("pause") != 1 {
		t.Errorf("calls: %v", e.loom.calls)
	}
}

func TestAgentClose_PausingNoHoldWithoutPending(t *testing.T) {
	e, _ := holdEnv(t, "Ready", &fakeOutputHold{})
	e.loom.sessions = []loom.SessionState{{Status: "Ready"}, {Status: "Paused"}}
	e.advance(t)
	if e.loom.called("pause") != 1 {
		t.Errorf("calls: %v", e.loom.calls)
	}
}

func TestAgentClose_PausingNoHoldUnset(t *testing.T) {
	e, _ := holdEnv(t, "Ready", nil)
	e.loom.sessions = []loom.SessionState{{Status: "Ready"}, {Status: "Paused"}}
	e.advance(t)
	if e.loom.called("pause") != 1 {
		t.Errorf("calls: %v", e.loom.calls)
	}
}

func TestAgentClose_PausingNoHoldPastCap(t *testing.T) {
	e, row := holdEnv(t, "Ready", &fakeOutputHold{pending: true})
	e.loom.sessions = []loom.SessionState{{Status: "Ready"}, {Status: "Paused"}}
	e.now = row.CloseRequestedAt.Add(wrapUpBudget(row) + agentOutputHoldGrace)
	e.advance(t)
	if e.loom.called("pause") != 1 {
		t.Errorf("calls: %v", e.loom.calls)
	}
}

func TestAgentClose_PausingHoldsJustBeforeCap(t *testing.T) {
	e, row := holdEnv(t, "Ready", &fakeOutputHold{pending: true})
	e.now = row.CloseRequestedAt.Add(wrapUpBudget(row) + agentOutputHoldGrace - time.Second)
	e.advance(t)
	if e.loom.called("pause") != 0 {
		t.Errorf("calls: %v", e.loom.calls)
	}
}

func TestAgentClose_PausingNoHoldOnLookupError(t *testing.T) {
	e, _ := holdEnv(t, "Ready", &fakeOutputHold{pending: true, err: errors.New("db down")})
	e.loom.sessions = []loom.SessionState{{Status: "Ready"}, {Status: "Paused"}}
	e.advance(t)
	if e.loom.called("pause") != 1 {
		t.Errorf("calls: %v", e.loom.calls)
	}
}

// --- server log entries ---

func TestAgentSession_RecordsCloseRequested(t *testing.T) {
	e := newASEnv(t)
	act := e.logged()
	row := e.start(t)
	member := e.starter(model.ProjectRoleMember)
	if _, err := e.svc.Close(context.Background(), member, "PROJ", 23, AgentCloseOptions{}); err != nil {
		t.Fatal(err)
	}
	en := act.only(t, "session.close_requested")
	wantSessionEntry(t, en, "session.close_requested", model.ServerLogTriggerRequest, model.ServerLogOutcomeOK, "", e.item.ID, &row.ID)
	if en.ActorType != model.ServerLogActorUser || en.UserID == nil || *en.UserID != member.UserID {
		t.Fatalf("actor = %s %v, want the requester", en.ActorType, en.UserID)
	}
	// A close already under way is returned as it is: no second request.
	if _, err := e.svc.Close(context.Background(), member, "PROJ", 23, AgentCloseOptions{}); err != nil {
		t.Fatal(err)
	}
	if n := len(act.named("session.close_requested")); n != 1 {
		t.Fatalf("%d entries after a repeat, want 1", n)
	}
}

func TestAgentSession_CloseRequestRefusedRecordsNothing(t *testing.T) {
	e := newASEnv(t)
	act := e.logged()
	e.start(t)
	e.sessions.requestCloseErr = errors.New("db down")
	if _, err := e.svc.Close(context.Background(), e.starter(model.ProjectRoleMember), "PROJ", 23, AgentCloseOptions{}); err == nil {
		t.Fatal("Close succeeded")
	}
	if got := act.named("session.close_requested"); len(got) != 0 {
		t.Fatalf("entries = %+v, want none", got)
	}
}

// One flow passes through every step: each one moved to is an entry, in order,
// and the last act is session.close.closed.
func TestAgentSession_RecordsEachCloseStep(t *testing.T) {
	e := newASEnv(t)
	row := e.closingRow(t, model.LoomCloseStepWrappingUp)
	act := e.logged()
	by := uuid.New()
	row.CloseRequestedBy, row.CloseSkipWrapUp = &by, true
	e.loom.sessions = []loom.SessionState{{Status: "Running"}, {Status: "Paused"}}
	e.loom.archive, e.loom.archiveSize = []byte("ZIP"), 3
	e.loom.chats = loom.Chats{Conversations: []loom.ChatConversation{{ID: "c1", Entrypoint: "cli", Current: true, Started: "2026-11-30T10:00:00Z", Bytes: 100}}}
	e.loom.pages = map[string][]loom.ChatPage{"c1|": {page(nil, 1, 2)}}
	e.advance(t)
	if row.EndedAt == nil || strVal(row.CloseStep) != "closed" {
		t.Fatalf("row: ended %v step %s", row.EndedAt, strVal(row.CloseStep))
	}

	var names []string
	for _, en := range act.all() {
		names = append(names, en.Name)
		wantSessionEntry(t, en, en.Name, model.ServerLogTriggerSchedule, model.ServerLogOutcomeOK, "", e.item.ID, &row.ID)
		wantSystemActor(t, en, &by)
	}
	want := []string{
		"session.close.pausing", "session.close.waiting_jobs", "session.close.copying",
		"session.close.archiving", "session.close.killing", "session.close.closed",
	}
	if !reflect.DeepEqual(names, want) {
		t.Fatalf("entries = %v, want %v", names, want)
	}
}

// A wait that only forgets an earlier error stores the step it is already in:
// that is no step moved to.
func TestAgentSession_ClearingACloseErrorIsNoStep(t *testing.T) {
	e := newASEnv(t)
	row := e.closingRow(t, model.LoomCloseStepPausing)
	e.loom.states[closeLoomID] = loom.SessionState{Status: "Running"}
	e.loom.pauseErr = loom.ErrUnreachable
	act := e.logged()
	e.advance(t)
	e.loom.pauseErr = loom.ErrNotFinished
	e.advance(t)
	if row.CloseError != nil {
		t.Fatalf("the error was not forgotten: %s", strVal(row.CloseError))
	}
	for _, en := range act.all() {
		if strings.HasPrefix(en.Name, "session.close.") && en.Name != "session.close.stalled" {
			t.Fatalf("entry %+v, want only the stall", en)
		}
	}
}

// A close that cannot get on is one entry, not one every run, until the error
// changes or clears.
func TestAgentSession_StalledCloseRecordedOnce(t *testing.T) {
	e := newASEnv(t)
	row := e.closingRow(t, model.LoomCloseStepPausing)
	by := uuid.New()
	row.CloseRequestedBy = &by
	e.loom.states[closeLoomID] = loom.SessionState{Status: "Running"}
	e.loom.pauseErr = loom.ErrUnreachable
	act := e.logged()

	e.advance(t)
	e.advance(t)
	e.advance(t)
	en := act.only(t, "session.close.stalled")
	wantSessionEntry(t, en, "session.close.stalled", model.ServerLogTriggerSchedule, model.ServerLogOutcomeError, "loom_unreachable", e.item.ID, &row.ID)
	wantSystemActor(t, en, &by)

	// The error changing is a new stall.
	e.loom.pauseErr = loom.ErrUnauthorized
	e.advance(t)
	e.advance(t)
	got := act.named("session.close.stalled")
	if len(got) != 2 || got[1].ErrorKey != "loom_unauthorized" {
		t.Fatalf("entries = %+v, want a second for the changed error", got)
	}

	// A wait forgets the error, so the same error afterwards is a new stall.
	e.loom.pauseErr = loom.ErrNotFinished
	e.advance(t)
	e.loom.pauseErr = loom.ErrUnauthorized
	e.advance(t)
	if n := len(act.named("session.close.stalled")); n != 3 {
		t.Fatalf("%d stalls, want 3", n)
	}
}

// Loom unreachable for the whole run stalls every closing session once.
func TestAgentSession_StalledWhenLoomCannotBeRead(t *testing.T) {
	e := newASEnv(t)
	row := e.closingRow(t, model.LoomCloseStepCopying)
	e.loom.sessionErr[closeLoomID] = loom.ErrUnreachable
	act := e.logged()
	e.advance(t)
	e.advance(t)
	en := act.only(t, "session.close.stalled")
	wantSessionEntry(t, en, "session.close.stalled", model.ServerLogTriggerSchedule, model.ServerLogOutcomeError, "loom_unreachable", e.item.ID, &row.ID)
}

func TestAgentSession_StalledStoredErrorFailureRecordsNothing(t *testing.T) {
	e := newASEnv(t)
	e.closingRow(t, model.LoomCloseStepCopying)
	e.loom.sessionErr[closeLoomID] = loom.ErrUnreachable
	e.sessions.setCloseErrorErr = errors.New("db down")
	act := e.logged()
	e.advance(t)
	if got := act.all(); len(got) != 0 {
		t.Fatalf("entries = %+v, want none: the error was not stored", got)
	}
}

func TestAgentSession_RecordsFailedClose(t *testing.T) {
	e := newASEnv(t)
	row := e.closingRow(t, model.LoomCloseStepCopying)
	e.loom.chatsErr = rejected(409)
	act := e.logged()
	e.advance(t)
	en := act.only(t, "session.close.failed")
	wantSessionEntry(t, en, "session.close.failed", model.ServerLogTriggerSchedule, model.ServerLogOutcomeError, "loom_chats_unreadable", e.item.ID, &row.ID)
	if got := act.named("session.close.closed"); len(got) != 0 {
		t.Fatalf("closed entries = %+v", got)
	}
}

// endClose is the one place a close ends, so a failed end is recorded there too.
func TestAgentSession_EndCloseFailedRecordsTheStoredError(t *testing.T) {
	e := newASEnv(t)
	row := e.closingRow(t, model.LoomCloseStepKilling)
	act := e.logged()
	key := "agent_session_gone"
	if err := e.svc.endClose(context.Background(), row, model.LoomCloseStepFailed, &key); err != nil {
		t.Fatal(err)
	}
	en := act.only(t, "session.close.failed")
	wantSessionEntry(t, en, "session.close.failed", model.ServerLogTriggerSchedule, model.ServerLogOutcomeError, key, e.item.ID, &row.ID)
	if err := e.svc.endClose(context.Background(), row, model.LoomCloseStepFailed, &key); err != nil || len(act.all()) != 1 {
		t.Fatalf("ending an ended row: %v, entries %+v", err, act.all())
	}
}

// The stored archive decides whether a gone close ended closed or failed; the
// entry says which in its step, never the error text.
func TestAgentSession_GoneRecordsTheCloseStepItEndedIn(t *testing.T) {
	for _, archived := range []bool{true, false} {
		e := newASEnv(t)
		row := e.closingRow(t, model.LoomCloseStepKilling)
		row.ArchivedAt = nil
		if archived {
			at := e.now
			row.ArchivedAt = &at
		}
		e.loom.sessionErr[closeLoomID] = loom.ErrNotFound
		act := e.logged()
		e.sync(t)
		en := act.only(t, "session.gone")
		want := map[bool]string{true: "closed", false: "failed"}[archived]
		if en.Metadata["close_step"] != want {
			t.Errorf("archived=%v: metadata = %+v, want close_step %s", archived, en.Metadata, want)
		}
	}
}

// --- the documents' last copy ---

// closingWithDesign puts a session in the copying step with one design flow.
func (e *asEnv) closingWithDesign(t *testing.T) *model.LoomSession {
	t.Helper()
	row := e.closingRow(t, model.LoomCloseStepCopying)
	e.loom.raw[closeLoomID] = flowsRaw(flowJSON(docSpec, docSpec, "A", "design", stamp1))
	e.loom.archive, e.loom.archiveSize = []byte("ZIP"), 3
	return row
}

func TestAgentClose_CopyTakesALastCopyOfTheDocuments(t *testing.T) {
	e := newASEnv(t)
	row := e.closingWithDesign(t)
	body := `{"text":"# Design"}`
	e.loom.docs[docSpec+"|spec"] = body
	e.advance(t)
	key := documentKey(row.ID, model.LoomDocumentDesign, docSpec)
	if len(e.docs.rows) != 1 || e.docs.rows[0].StorageKey != key || string(e.store.objs[key]) != body {
		t.Errorf("document: rows %+v, object %q", e.docs.rows, e.store.objs[key])
	}
	if strVal(row.CloseStep) == model.LoomCloseStepCopying || row.CloseError != nil {
		t.Errorf("close stuck: step %s error %s", strVal(row.CloseStep), strVal(row.CloseError))
	}
}

// Loom's 409 covers states that pass, so the close asks for a document the
// worker's run was refused, whatever the service remembers.
func TestAgentClose_ReadsADocumentTheWorkerRememberedAsRefused(t *testing.T) {
	e := newASEnv(t)
	row := e.closingWithDesign(t)
	e.loom.docErrs[docSpec+"|spec"] = &loom.RejectedError{Status: 409, Message: "the session is Loading"}
	e.svc.copyDocuments(context.Background(), row, json.RawMessage(e.loom.raw[closeLoomID]), e.now.Add(time.Hour), false)
	if len(e.loom.docCalls) != 1 || len(e.docs.rows) != 0 {
		t.Fatalf("the worker's run: calls %v, rows %d", e.loom.docCalls, len(e.docs.rows))
	}
	delete(e.loom.docErrs, docSpec+"|spec")
	body := `{"text":"# Design"}`
	e.loom.docs[docSpec+"|spec"] = body
	e.advance(t)
	key := documentKey(row.ID, model.LoomDocumentDesign, docSpec)
	if len(e.docs.rows) != 1 || string(e.store.objs[key]) != body {
		t.Errorf("the close skipped the remembered document: rows %+v, object %q", e.docs.rows, e.store.objs[key])
	}
}

func TestAgentClose_ADocumentRefusalNeverHoldsTheClose(t *testing.T) {
	e := newASEnv(t)
	row := e.closingWithDesign(t)
	e.loom.docErrs[docSpec+"|spec"] = &loom.RejectedError{Status: 409, Message: "the session is Recoverable"}
	e.advance(t)
	if len(e.docs.rows) != 0 || row.CloseError != nil || strVal(row.CloseStep) == model.LoomCloseStepCopying {
		t.Errorf("rows %d, error %s, step %s", len(e.docs.rows), strVal(row.CloseError), strVal(row.CloseStep))
	}
}

func TestAgentClose_AnUnreachableDocumentReadNeverHoldsTheClose(t *testing.T) {
	e := newASEnv(t)
	row := e.closingWithDesign(t)
	e.loom.docErrs[docSpec+"|spec"] = loom.ErrUnreachable
	e.advance(t)
	if len(e.docs.rows) != 0 || row.CloseError != nil || strVal(row.CloseStep) == model.LoomCloseStepCopying {
		t.Errorf("rows %d, error %s, step %s", len(e.docs.rows), strVal(row.CloseError), strVal(row.CloseStep))
	}
}

// Every close view carries the session's pull request (withPullRequest):
// Close's two returns here, CopyNow's and SkipWrapUp's below.
func TestAgentSessionService_Close_CarriesThePullRequest(t *testing.T) {
	e := newASEnv(t)
	row := e.start(t)
	e.pulls.bySession[row.ID] = &model.PullRequest{Number: 9, State: model.PullRequestOpen}
	member := e.user(model.ProjectRoleMember)

	view, err := e.svc.Close(context.Background(), member, "PROJ", 23, AgentCloseOptions{})
	if err != nil || view.PullRequest == nil || view.PullRequest.Number != 9 {
		t.Fatalf("close view %+v, %v", view, err)
	}
	// The same session already closing takes the other return.
	view, err = e.svc.Close(context.Background(), member, "PROJ", 23, AgentCloseOptions{})
	if err != nil || view.PullRequest == nil || view.PullRequest.Number != 9 {
		t.Fatalf("repeated close view %+v, %v", view, err)
	}
}

func TestAgentCopyNowAndSkipWrapUp_CarryThePullRequest(t *testing.T) {
	ctx := context.Background()
	e := newASEnv(t)
	member := e.user(model.ProjectRoleMember)
	row := e.sessions.rows[e.start(t).ID]
	e.pulls.bySession[row.ID] = &model.PullRequest{Number: 9, State: model.PullRequestOpen}

	at, step := e.now, model.LoomCloseStepWaitingJobs
	row.CloseRequestedAt, row.CloseStep = &at, &step
	view, err := e.svc.CopyNow(ctx, member, "PROJ", 23)
	if err != nil || view.PullRequest == nil || view.PullRequest.Number != 9 {
		t.Fatalf("copy now view %+v, %v", view, err)
	}

	step = model.LoomCloseStepWrappingUp
	view, err = e.svc.SkipWrapUp(ctx, member, "PROJ", 23)
	if err != nil || view.PullRequest == nil || view.PullRequest.Number != 9 {
		t.Fatalf("skip wrap-up view %+v, %v", view, err)
	}
}
