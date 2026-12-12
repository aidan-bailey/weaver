package service

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/loom"
	"github.com/aidan-bailey/weaver/internal/model"
)

// confirmEnv is newASEnv with a marked row for the item that loom never
// answered: created at 12:00:00.7, holding key k1, with no loom ID.
type confirmEnv struct {
	*asEnv
	row   *model.LoomSession // the stored row
	k1    uuid.UUID
	mover *model.AuthInfo
}

func newConfirmEnv(t *testing.T) *confirmEnv {
	t.Helper()
	e := &confirmEnv{asEnv: newASEnv(t), k1: uuid.New()}
	e.mover = e.starter(model.ProjectRoleMember)
	mark := uuid.New()
	e.row = &model.LoomSession{
		ID: uuid.New(), WorkItemID: e.item.ID, SourceRepositoryID: &e.repo.ID, LoomWorkspace: "weaver",
		Title: agentSessionTitle("PROJ-23", e.item.Title), APIKeyID: &e.k1, StartedBy: &e.mover.UserID,
		Status: model.LoomSessionStarting, QueuedStartID: &mark, CreatedAt: e.now.Add(700 * time.Millisecond),
	}
	e.sessions.rows[e.row.ID] = e.row
	return e
}

// arg is a copy of the stored row, as a caller that loaded it passes it.
func (e *confirmEnv) arg() *model.LoomSession {
	cp := *e.row
	cp.PendingKeyIDs = slices.Clone(e.row.PendingKeyIDs)
	return &cp
}

func (e *confirmEnv) create() *ConfirmCreate {
	return &ConfirmCreate{Info: e.mover, ProjectKey: "PROJ", ItemNumber: 23,
		In: StartAgentInput{QueuedStartID: e.row.QueuedStartID, TransitionPrompt: "Design it.", SkipStartProgress: true}}
}

func (e *confirmEnv) at(sec float64) time.Time {
	return e.now.Add(time.Duration(sec * float64(time.Second)))
}

func (e *confirmEnv) minted(t *testing.T) uuid.UUID {
	t.Helper()
	if len(e.keys.minted) != 1 {
		t.Fatalf("minted %d keys, want 1", len(e.keys.minted))
	}
	return e.keys.minted[0].ID
}

func TestConfirmStart_FoundIsAdopted(t *testing.T) {
	e := newConfirmEnv(t)
	e.loom.found = []loom.FoundSession{{ID: 9, CreatedAt: e.at(0)}} // loom truncated the time
	arg := e.arg()
	adopted, err := e.svc.ConfirmStart(context.Background(), arg, e.create())
	if err != nil || !adopted {
		t.Fatalf("ConfirmStart = %v, %v; want adopted", adopted, err)
	}
	if e.row.LoomSessionID == nil || *e.row.LoomSessionID != 9 || e.row.APIKeyID == nil || *e.row.APIKeyID != e.k1 {
		t.Fatalf("stored row loom ID %v key %v, want 9 and k1", e.row.LoomSessionID, e.row.APIKeyID)
	}
	if arg.LoomSessionID == nil || *arg.LoomSessionID != 9 {
		t.Errorf("the caller's row has loom ID %v, want 9", arg.LoomSessionID)
	}
	if len(e.loom.created) != 0 || len(e.loom.killed) != 0 || len(e.keys.revoked) != 0 || len(e.keys.minted) != 0 {
		t.Fatalf("created %d, killed %v, revoked %v, minted %d", len(e.loom.created), e.loom.killed, e.keys.revoked, len(e.keys.minted))
	}
}

func TestConfirmStart_IgnoresOlderAndHeldSessions(t *testing.T) {
	e := newConfirmEnv(t)
	e.seedRow(i64(5), e.now.Add(-time.Hour))
	e.loom.found = []loom.FoundSession{{ID: 4, CreatedAt: e.at(-2)}, {ID: 5, CreatedAt: e.at(5)}}
	adopted, err := e.svc.ConfirmStart(context.Background(), e.arg(), nil)
	if err != nil || adopted {
		t.Fatalf("ConfirmStart = %v, %v; want not adopted, no error", adopted, err)
	}
	if e.row.LoomSessionID != nil || len(e.loom.created) != 0 {
		t.Fatalf("loom ID %v, created %d", e.row.LoomSessionID, len(e.loom.created))
	}
}

func TestConfirmStart_UsesTheRowsTitleAndWorkspace(t *testing.T) {
	e := newConfirmEnv(t)
	e.row.LoomWorkspace = "weaver-old"
	e.item.Title = "Renamed since the move"
	if _, err := e.svc.ConfirmStart(context.Background(), e.arg(), e.create()); err != nil {
		t.Fatal(err)
	}
	want := [2]string{"weaver-old", "[PROJ-23] Fix login redirect"}
	if len(e.loom.findCalls) == 0 || e.loom.findCalls[0] != want {
		t.Fatalf("findCalls %v, want first %v", e.loom.findCalls, want)
	}
	if len(e.loom.created) != 1 || e.loom.created[0].Workspace != want[0] || e.loom.created[0].Title != want[1] {
		t.Fatalf("created %+v, want workspace and title %v", e.loom.created, want)
	}
	if e.row.Title != want[1] || e.row.LoomWorkspace != want[0] {
		t.Errorf("row title %q workspace %q changed", e.row.Title, e.row.LoomWorkspace)
	}
}

func TestConfirmStart_NotFoundCreatesAgainOnTheSameRow(t *testing.T) {
	e := newConfirmEnv(t)
	e.loom.createID = 12
	adopted, err := e.svc.ConfirmStart(context.Background(), e.arg(), e.create())
	if err != nil || !adopted {
		t.Fatalf("ConfirmStart = %v, %v; want adopted", adopted, err)
	}
	newKey := e.minted(t)
	if e.row.LoomSessionID == nil || *e.row.LoomSessionID != 12 || e.row.APIKeyID == nil || *e.row.APIKeyID != newKey {
		t.Fatalf("row loom ID %v key %v, want 12 and the new key %v", e.row.LoomSessionID, e.row.APIKeyID, newKey)
	}
	if !slices.Equal(e.keys.revoked, []uuid.UUID{e.k1}) {
		t.Fatalf("revoked %v, want only k1", e.keys.revoked)
	}
	n := 0
	for _, r := range e.sessions.rows {
		if r.WorkItemID == e.item.ID {
			n++
		}
	}
	if n != 1 || e.sessions.rows[e.row.ID] == nil {
		t.Fatalf("%d session rows for the item, want the one row", n)
	}
	if len(e.loom.created) != 1 || e.loom.created[0].MCPServers["weaver"].Env["WEAVER_API_KEY"] != "wvk_secret" {
		t.Fatalf("created %+v, want one create carrying the new key", e.loom.created)
	}
	if len(e.loom.killed) != 0 {
		t.Errorf("killed %v", e.loom.killed)
	}
}

// An answered create's key is the session's: every earlier key goes.
func TestConfirmStart_AnsweredCreateRevokesEveryEarlierKey(t *testing.T) {
	e := newConfirmEnv(t)
	p1 := uuid.New()
	e.row.PendingKeyIDs = []uuid.UUID{p1}
	if adopted, err := e.svc.ConfirmStart(context.Background(), e.arg(), e.create()); err != nil || !adopted {
		t.Fatalf("ConfirmStart = %v, %v", adopted, err)
	}
	if len(e.keys.revoked) != 2 || !slices.Contains(e.keys.revoked, e.k1) || !slices.Contains(e.keys.revoked, p1) {
		t.Fatalf("revoked %v, want k1 and %v", e.keys.revoked, p1)
	}
	if len(e.row.PendingKeyIDs) != 0 {
		t.Errorf("pending keys %v, want none", e.row.PendingKeyIDs)
	}
}

func TestConfirmStart_NotWantedNeverCreates(t *testing.T) {
	e := newConfirmEnv(t)
	adopted, err := e.svc.ConfirmStart(context.Background(), e.arg(), nil)
	if err != nil || adopted {
		t.Fatalf("ConfirmStart = %v, %v; want not adopted, no error", adopted, err)
	}
	if len(e.loom.created) != 0 || len(e.keys.minted) != 0 || len(e.keys.revoked) != 0 {
		t.Fatalf("created %d, minted %d, revoked %v", len(e.loom.created), len(e.keys.minted), e.keys.revoked)
	}
}

func TestConfirmStart_409ThenFoundAdoptsTheFirst(t *testing.T) {
	e := newConfirmEnv(t)
	e.loom.createErr = &loom.RejectedError{Status: 409, Message: "title taken"}
	e.loom.onCreate = func() { e.loom.found = []loom.FoundSession{{ID: 9, CreatedAt: e.at(20)}} }
	adopted, err := e.svc.ConfirmStart(context.Background(), e.arg(), e.create())
	if err != nil || !adopted {
		t.Fatalf("ConfirmStart = %v, %v; want adopted", adopted, err)
	}
	newKey := e.minted(t)
	if e.row.LoomSessionID == nil || *e.row.LoomSessionID != 9 || e.row.APIKeyID == nil || *e.row.APIKeyID != e.k1 {
		t.Fatalf("row loom ID %v key %v, want 9 and k1", e.row.LoomSessionID, e.row.APIKeyID)
	}
	if !slices.Equal(e.keys.revoked, []uuid.UUID{newKey}) {
		t.Fatalf("revoked %v, want only the new key", e.keys.revoked)
	}
	if len(e.loom.findCalls) != 2 {
		t.Errorf("lookups %d, want 2", len(e.loom.findCalls))
	}
}

func TestConfirmStart_409AndNothingFoundIsRejected(t *testing.T) {
	e := newConfirmEnv(t)
	e.loom.createErr = &loom.RejectedError{Status: 409, Message: "title taken"}
	adopted, err := e.svc.ConfirmStart(context.Background(), e.arg(), e.create())
	if adopted || asKey(err) != "loom_rejected" {
		t.Fatalf("ConfirmStart = %v, %v (key %q); want loom_rejected", adopted, err, asKey(err))
	}
	if !slices.Equal(e.keys.revoked, []uuid.UUID{e.minted(t)}) {
		t.Fatalf("revoked %v, want only the new key", e.keys.revoked)
	}
	if e.sessions.rows[e.row.ID] == nil || e.row.LoomSessionID != nil || len(e.sessions.deleted) != 0 {
		t.Fatalf("the row should stay for the caller to discard: %+v, deleted %v", e.sessions.rows[e.row.ID], e.sessions.deleted)
	}
}

func TestConfirmStart_409ThenLookupFails(t *testing.T) {
	e := newConfirmEnv(t)
	e.loom.createErr = &loom.RejectedError{Status: 409, Message: "title taken"}
	e.loom.onCreate = func() { e.loom.findErr = loom.ErrUnreachable }
	adopted, err := e.svc.ConfirmStart(context.Background(), e.arg(), e.create())
	if adopted || asKey(err) != "loom_unreachable" {
		t.Fatalf("ConfirmStart = %v, %v (key %q); want loom_unreachable", adopted, err, asKey(err))
	}
	if !slices.Equal(e.keys.revoked, []uuid.UUID{e.minted(t)}) {
		t.Fatalf("revoked %v, want only the new key", e.keys.revoked)
	}
}

func TestConfirmStart_SecondUnclearCreateKeepsBothKeys(t *testing.T) {
	e := newConfirmEnv(t)
	e.loom.createErr = loom.ErrUnreachable
	adopted, err := e.svc.ConfirmStart(context.Background(), e.arg(), e.create())
	if adopted || !isStartUnconfirmed(err) || isStartNotSent(err) || asKey(err) != "loom_unreachable" {
		t.Fatalf("ConfirmStart = %v, %v (key %q); want unconfirmed", adopted, err, asKey(err))
	}
	newKey := e.minted(t)
	if !slices.Equal(e.row.PendingKeyIDs, []uuid.UUID{newKey}) || e.row.APIKeyID == nil || *e.row.APIKeyID != e.k1 {
		t.Fatalf("pending %v key %v, want the new key pending and k1 kept", e.row.PendingKeyIDs, e.row.APIKeyID)
	}
	if len(e.keys.revoked) != 0 {
		t.Fatalf("revoked %v", e.keys.revoked)
	}
}

func TestConfirmStart_AdoptAfterTwoUnclearKeepsEveryKey(t *testing.T) {
	e := newConfirmEnv(t)
	p1 := uuid.New()
	e.row.PendingKeyIDs = []uuid.UUID{p1}
	e.loom.found = []loom.FoundSession{{ID: 9, CreatedAt: e.at(3)}}
	adopted, err := e.svc.ConfirmStart(context.Background(), e.arg(), e.create())
	if err != nil || !adopted {
		t.Fatalf("ConfirmStart = %v, %v; want adopted", adopted, err)
	}
	if len(e.keys.revoked) != 0 || !slices.Equal(e.row.PendingKeyIDs, []uuid.UUID{p1}) {
		t.Fatalf("revoked %v, pending %v; want nothing revoked and p1 kept", e.keys.revoked, e.row.PendingKeyIDs)
	}
	if err := e.svc.EndForItem(context.Background(), e.item.ID); err != nil {
		t.Fatal(err)
	}
	if len(e.keys.revoked) != 2 || !slices.Contains(e.keys.revoked, e.k1) || !slices.Contains(e.keys.revoked, p1) {
		t.Fatalf("revoked at end %v, want k1 and p1", e.keys.revoked)
	}
}

func TestConfirmStart_CreateNeverConnected(t *testing.T) {
	e := newConfirmEnv(t)
	e.loom.createErr = loom.ErrNotSent
	adopted, err := e.svc.ConfirmStart(context.Background(), e.arg(), e.create())
	if adopted || !isStartNotSent(err) || isStartUnconfirmed(err) || asKey(err) != "loom_unreachable" {
		t.Fatalf("ConfirmStart = %v, %v (key %q); want not sent", adopted, err, asKey(err))
	}
	if !slices.Equal(e.keys.revoked, []uuid.UUID{e.minted(t)}) {
		t.Fatalf("revoked %v, want only the new key", e.keys.revoked)
	}
	if e.row.APIKeyID == nil || *e.row.APIKeyID != e.k1 || len(e.row.PendingKeyIDs) != 0 {
		t.Fatalf("key %v pending %v, want k1 kept and nothing pending", e.row.APIKeyID, e.row.PendingKeyIDs)
	}
}

func TestConfirmStart_RefusedCreate(t *testing.T) {
	e := newConfirmEnv(t)
	e.loom.createErr = &loom.RejectedError{Status: 400, Message: "bad account"}
	adopted, err := e.svc.ConfirmStart(context.Background(), e.arg(), e.create())
	if adopted || asKey(err) != "loom_rejected" || isStartUnconfirmed(err) || isStartNotSent(err) {
		t.Fatalf("ConfirmStart = %v, %v (key %q); want loom_rejected", adopted, err, asKey(err))
	}
	if !slices.Equal(e.keys.revoked, []uuid.UUID{e.minted(t)}) || len(e.loom.findCalls) != 1 {
		t.Fatalf("revoked %v, lookups %d; want the new key revoked and no second lookup", e.keys.revoked, len(e.loom.findCalls))
	}
}

func TestConfirmStart_FailedCheckDoesNotCreate(t *testing.T) {
	e := newConfirmEnv(t)
	other := uuid.New()
	e.item.AssigneeID = &other
	adopted, err := e.svc.ConfirmStart(context.Background(), e.arg(), e.create())
	if adopted || asKey(err) != "agent_not_assignee" {
		t.Fatalf("ConfirmStart = %v, %v (key %q); want agent_not_assignee", adopted, err, asKey(err))
	}
	if len(e.loom.created) != 0 || len(e.keys.minted) != 0 || len(e.keys.revoked) != 0 {
		t.Fatalf("created %d, minted %d, revoked %v", len(e.loom.created), len(e.keys.minted), e.keys.revoked)
	}
}

func TestConfirmStart_MintFails(t *testing.T) {
	e := newConfirmEnv(t)
	e.keys.mintErr = errors.New("db down")
	adopted, err := e.svc.ConfirmStart(context.Background(), e.arg(), e.create())
	if adopted || err == nil || isStartUnconfirmed(err) || isStartNotSent(err) {
		t.Fatalf("ConfirmStart = %v, %v; want the mint's error", adopted, err)
	}
	if len(e.loom.created) != 0 || e.sessions.rows[e.row.ID] == nil {
		t.Fatalf("created %d; row %v", len(e.loom.created), e.sessions.rows[e.row.ID])
	}
}

func TestConfirmStart_LookupErrors(t *testing.T) {
	for name, c := range map[string]struct {
		err         error
		unsupported bool
		key         string
	}{
		"unsupported":  {loom.ErrLookupUnsupported, true, "loom_unreachable"},
		"unreachable":  {loom.ErrUnreachable, false, "loom_unreachable"},
		"unauthorized": {loom.ErrUnauthorized, false, "loom_unauthorized"},
		"rejected":     {&loom.RejectedError{Status: 400, Message: "x"}, false, "loom_rejected"},
	} {
		t.Run(name, func(t *testing.T) {
			e := newConfirmEnv(t)
			e.loom.findErr = c.err
			adopted, err := e.svc.ConfirmStart(context.Background(), e.arg(), e.create())
			if adopted || errors.Is(err, errLookupUnsupported) != c.unsupported || asKey(err) != c.key {
				t.Fatalf("ConfirmStart = %v, %v (key %q); want unsupported %v, key %q", adopted, err, asKey(err), c.unsupported, c.key)
			}
			if len(e.loom.created) != 0 || len(e.keys.minted) != 0 {
				t.Fatalf("created %d, minted %d", len(e.loom.created), len(e.keys.minted))
			}
		})
	}
}

func TestConfirmStart_HeldCheckFails(t *testing.T) {
	e := newConfirmEnv(t)
	e.loom.found = []loom.FoundSession{{ID: 9, CreatedAt: e.at(1)}}
	e.sessions.heldErr = errors.New("db down")
	adopted, err := e.svc.ConfirmStart(context.Background(), e.arg(), e.create())
	if adopted || err == nil || len(e.loom.created) != 0 || e.row.LoomSessionID != nil {
		t.Fatalf("ConfirmStart = %v, %v; created %d, loom ID %v", adopted, err, len(e.loom.created), e.row.LoomSessionID)
	}
}

func TestConfirmStart_LoomNotConfigured(t *testing.T) {
	e := newConfirmEnv(t)
	svc := NewAgentSessionService(e.deps(nil))
	if _, err := svc.ConfirmStart(context.Background(), e.arg(), nil); asKey(err) != "loom_not_configured" {
		t.Fatalf("got %v (key %q)", err, asKey(err))
	}
}

func TestDiscardUnconfirmed(t *testing.T) {
	e := newConfirmEnv(t)
	p1 := uuid.New()
	e.row.PendingKeyIDs = []uuid.UUID{p1}
	e.svc.DiscardUnconfirmed(context.Background(), e.arg())
	if len(e.keys.revoked) != 2 || !slices.Contains(e.keys.revoked, e.k1) || !slices.Contains(e.keys.revoked, p1) {
		t.Fatalf("revoked %v, want k1 and p1", e.keys.revoked)
	}
	if _, ok := e.sessions.rows[e.row.ID]; ok {
		t.Fatal("the row is still there")
	}
	if len(e.loom.killed) != 0 {
		t.Errorf("killed %v", e.loom.killed)
	}
}

// A session loom has but the row failed to record is looked up again on the
// next try, so the error says unconfirmed and no key is revoked.
func TestConfirmStart_RecordingTheIDFails(t *testing.T) {
	for name, found := range map[string]bool{"found": true, "created": false} {
		t.Run(name, func(t *testing.T) {
			e := newConfirmEnv(t)
			if found {
				e.loom.found = []loom.FoundSession{{ID: 9, CreatedAt: e.at(1)}}
			}
			e.sessions.setLoomErr = errors.New("db down")
			adopted, err := e.svc.ConfirmStart(context.Background(), e.arg(), e.create())
			if adopted || !isStartUnconfirmed(err) {
				t.Fatalf("ConfirmStart = %v, %v; want unconfirmed", adopted, err)
			}
			if len(e.keys.revoked) != 0 || len(e.loom.killed) != 0 {
				t.Fatalf("revoked %v, killed %v", e.keys.revoked, e.loom.killed)
			}
			if !found && !slices.Equal(e.row.PendingKeyIDs, []uuid.UUID{e.minted(t)}) {
				t.Fatalf("pending %v, want the new key", e.row.PendingKeyIDs)
			}
		})
	}
}

// An answered create whose key can't be recorded still adopts the session and
// keeps every key, revoked when it ends.
func TestConfirmStart_RecordingTheNewKeyFails(t *testing.T) {
	e := newConfirmEnv(t)
	e.sessions.setKeyErr = errors.New("db down")
	adopted, err := e.svc.ConfirmStart(context.Background(), e.arg(), e.create())
	if err != nil || !adopted {
		t.Fatalf("ConfirmStart = %v, %v; want adopted", adopted, err)
	}
	if len(e.keys.revoked) != 0 || *e.row.APIKeyID != e.k1 || !slices.Equal(e.row.PendingKeyIDs, []uuid.UUID{e.minted(t)}) {
		t.Fatalf("revoked %v, key %v, pending %v", e.keys.revoked, e.row.APIKeyID, e.row.PendingKeyIDs)
	}
}
