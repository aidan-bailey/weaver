package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/assistant"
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
		In: StartAgentInput{QueuedStartID: e.row.QueuedStartID, TransitionPrompt: "Design it."}}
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

// keysAre asserts the stored row's pending keys, in order, and the keys
// revoked so far, in any order.
func (e *confirmEnv) keysAre(t *testing.T, pending, revoked []uuid.UUID) {
	t.Helper()
	if !slices.Equal(e.row.PendingKeyIDs, pending) {
		t.Errorf("pending keys %v, want %v", e.row.PendingKeyIDs, pending)
	}
	got, want := slices.Clone(e.keys.revoked), slices.Clone(revoked)
	sortKeys(got)
	sortKeys(want)
	if !slices.Equal(got, want) {
		t.Errorf("revoked %v, want %v", e.keys.revoked, revoked)
	}
}

func sortKeys(k []uuid.UUID) {
	slices.SortFunc(k, func(a, b uuid.UUID) int { return strings.Compare(a.String(), b.String()) })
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
	e.keysAre(t, nil, []uuid.UUID{e.k1})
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

// A retried create sends the model and effort the row stored at the first
// try, not those of an agent an admin has edited since.
func TestConfirmStart_CreatesAgainWithTheRowsModelAndEffort(t *testing.T) {
	e := newConfirmEnv(t)
	agent := qsSessionAgent("implementer") // model opus, effort high
	repo := newAagRepo(agent)
	d := e.deps(e.loom)
	d.Agents = NewAssistantAgentService(AssistantAgentDeps{Repo: repo}).In(assistant.PlaceSession)
	e.svc = NewAgentSessionService(d)
	opus, high := "opus", "high"
	e.row.AgentID, e.row.Model, e.row.Effort = &agent.ID, &opus, &high

	sonnet, low := "sonnet", "low"
	repo.rows[0].Model, repo.rows[0].Effort = &sonnet, &low
	create := e.create()
	create.In.Agent = "implementer"
	e.loom.createID = 12
	if adopted, err := e.svc.ConfirmStart(context.Background(), e.arg(), create); err != nil || !adopted {
		t.Fatalf("ConfirmStart = %v, %v; want adopted", adopted, err)
	}
	if len(e.loom.created) != 1 || e.loom.created[0].Model != "opus" || e.loom.created[0].Effort != "high" {
		t.Fatalf("created %+v, want one create carrying the row's opus and high", e.loom.created)
	}
	if e.row.Model == nil || *e.row.Model != "opus" || e.row.Effort == nil || *e.row.Effort != "high" {
		t.Fatalf("row model %v effort %v, want opus and high kept", e.row.Model, e.row.Effort)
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
	e.keysAre(t, nil, []uuid.UUID{e.k1, p1})
	if *e.row.APIKeyID != e.minted(t) {
		t.Errorf("key %v, want the new key", e.row.APIKeyID)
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
	p1 := uuid.New()
	e.row.PendingKeyIDs = []uuid.UUID{p1}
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
	e.keysAre(t, []uuid.UUID{p1}, []uuid.UUID{newKey})
	if len(e.loom.findCalls) != 2 {
		t.Errorf("lookups %d, want 2", len(e.loom.findCalls))
	}
}

func TestConfirmStart_409AndNothingFoundIsRejected(t *testing.T) {
	e := newConfirmEnv(t)
	e.loom.createErr = &loom.RejectedError{Status: 409, Message: "title taken"}
	adopted, err := e.svc.ConfirmStart(context.Background(), e.arg(), e.create())
	if adopted || asKey(err) != "loom_rejected" || errors.Is(err, errLookupFailed) {
		t.Fatalf("ConfirmStart = %v, %v (key %q); want a refused create, loom_rejected", adopted, err, asKey(err))
	}
	e.keysAre(t, nil, []uuid.UUID{e.minted(t)})
	if e.sessions.rows[e.row.ID] == nil || e.row.LoomSessionID != nil || len(e.sessions.deleted) != 0 {
		t.Fatalf("the row should stay for the caller to discard: %+v, deleted %v", e.sessions.rows[e.row.ID], e.sessions.deleted)
	}
}

func TestConfirmStart_409ThenLookupFails(t *testing.T) {
	e := newConfirmEnv(t)
	e.loom.createErr = &loom.RejectedError{Status: 409, Message: "title taken"}
	e.loom.onCreate = func() { e.loom.findErr = loom.ErrUnreachable }
	adopted, err := e.svc.ConfirmStart(context.Background(), e.arg(), e.create())
	if adopted || asKey(err) != "loom_unreachable" || !errors.Is(err, errLookupFailed) {
		t.Fatalf("ConfirmStart = %v, %v (key %q); want a failed lookup, loom_unreachable", adopted, err, asKey(err))
	}
	e.keysAre(t, nil, []uuid.UUID{e.minted(t)})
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
	e.keysAre(t, []uuid.UUID{newKey}, nil)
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
	e.keysAre(t, nil, []uuid.UUID{e.minted(t)})
	if e.row.APIKeyID == nil || *e.row.APIKeyID != e.k1 {
		t.Fatalf("key %v, want k1 kept", e.row.APIKeyID)
	}
}

func TestConfirmStart_RefusedCreate(t *testing.T) {
	e := newConfirmEnv(t)
	e.loom.createErr = &loom.RejectedError{Status: 400, Message: "bad account"}
	adopted, err := e.svc.ConfirmStart(context.Background(), e.arg(), e.create())
	if adopted || asKey(err) != "loom_rejected" || isStartUnconfirmed(err) || isStartNotSent(err) {
		t.Fatalf("ConfirmStart = %v, %v (key %q); want loom_rejected", adopted, err, asKey(err))
	}
	e.keysAre(t, nil, []uuid.UUID{e.minted(t)})
	if len(e.loom.findCalls) != 1 {
		t.Fatalf("lookups %d, want no second lookup", len(e.loom.findCalls))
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
		"not sent":     {loom.ErrNotSent, false, "loom_unreachable"},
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
			// Every failed lookup but an unsupported one is a failed try.
			if errors.Is(err, errLookupFailed) == c.unsupported {
				t.Fatalf("ConfirmStart = %v; lookup failed %v, want %v", err, errors.Is(err, errLookupFailed), !c.unsupported)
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
			if len(e.loom.killed) != 0 {
				t.Fatalf("killed %v", e.loom.killed)
			}
			if found {
				e.keysAre(t, nil, nil)
			} else {
				e.keysAre(t, []uuid.UUID{e.minted(t)}, nil)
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
	if *e.row.APIKeyID != e.k1 {
		t.Fatalf("key %v, want k1", e.row.APIKeyID)
	}
	e.keysAre(t, []uuid.UUID{e.minted(t)}, nil)
}

// The new key is on the row before loom can hold it, so a worker that dies
// mid-create leaves the next try's adopted session's key on the row.
func TestConfirmStart_NewKeyIsPendingWhileTheCreateIsSent(t *testing.T) {
	e := newConfirmEnv(t)
	p1 := uuid.New()
	e.row.PendingKeyIDs = []uuid.UUID{p1}
	var during []uuid.UUID
	e.loom.onCreate = func() { during = slices.Clone(e.row.PendingKeyIDs) }
	if _, err := e.svc.ConfirmStart(context.Background(), e.arg(), e.create()); err != nil {
		t.Fatal(err)
	}
	if want := []uuid.UUID{p1, e.minted(t)}; !slices.Equal(during, want) {
		t.Fatalf("pending keys during the create %v, want %v", during, want)
	}
}

func TestConfirmStart_RecordingTheKeyBeforeTheCreateFails(t *testing.T) {
	e := newConfirmEnv(t)
	e.sessions.addPendingErr = errors.New("db down")
	adopted, err := e.svc.ConfirmStart(context.Background(), e.arg(), e.create())
	if adopted || err == nil || isStartUnconfirmed(err) || isStartNotSent(err) {
		t.Fatalf("ConfirmStart = %v, %v; want the write's error", adopted, err)
	}
	if len(e.loom.created) != 0 {
		t.Fatalf("created %d, want no create sent", len(e.loom.created))
	}
	e.keysAre(t, nil, []uuid.UUID{e.minted(t)})
}

// Of several sessions in the window held by no row, the earliest created is
// adopted, the lower ID on a tie.
func TestConfirmStart_AdoptsTheEarliestCandidate(t *testing.T) {
	type cand struct {
		id  int64
		sec float64 // created, seconds after 12:00:00
	}
	for name, c := range map[string]struct {
		found []cand
		want  int64
	}{
		"earliest": {[]cand{{8, 9}, {6, 2}, {7, 4}}, 6},
		"tie":      {[]cand{{9, 2}, {6, 2}}, 6},
	} {
		t.Run(name, func(t *testing.T) {
			e := newConfirmEnv(t)
			for _, f := range c.found {
				e.loom.found = append(e.loom.found, loom.FoundSession{ID: f.id, CreatedAt: e.at(f.sec)})
			}
			if adopted, err := e.svc.ConfirmStart(context.Background(), e.arg(), nil); err != nil || !adopted {
				t.Fatalf("ConfirmStart = %v, %v", adopted, err)
			}
			if *e.row.LoomSessionID != c.want {
				t.Fatalf("adopted %d, want %d", *e.row.LoomSessionID, c.want)
			}
		})
	}
}

// --- server log entries ---

func TestConfirmStart_RecordsAdoptionAndFailure(t *testing.T) {
	e := newConfirmEnv(t)
	act := e.logged()
	e.loom.found = []loom.FoundSession{{ID: 9, CreatedAt: e.at(0)}}
	if adopted, err := e.svc.ConfirmStart(context.Background(), e.arg(), e.create()); err != nil || !adopted {
		t.Fatalf("ConfirmStart = %v, %v", adopted, err)
	}
	en := act.only(t, "session.start_confirmed")
	wantSessionEntry(t, en, "session.start_confirmed", model.ServerLogTriggerQueuedStart, model.ServerLogOutcomeOK, "", e.item.ID, &e.row.ID)
	wantSystemActor(t, en, e.row.StartedBy)

	// A lookup that fails is an error entry with loom's key and none of its text.
	f := newConfirmEnv(t)
	failLog := f.logged()
	f.loom.findErr = &loom.RejectedError{Status: 500, Message: "SECRET loom text"}
	if _, err := f.svc.ConfirmStart(context.Background(), f.arg(), f.create()); err == nil {
		t.Fatal("ConfirmStart succeeded")
	}
	got := failLog.only(t, "session.start_confirmed")
	if got.Outcome != model.ServerLogOutcomeError || got.ErrorKey != "loom_rejected" || got.Trigger != model.ServerLogTriggerQueuedStart {
		t.Fatalf("entry = %+v", got)
	}
	assertEntryHasNoText(t, got, "SECRET loom text")
}

// Neither adopted nor failed: loom has nothing and nothing was asked of it.
func TestConfirmStart_NothingFoundRecordsNothing(t *testing.T) {
	e := newConfirmEnv(t)
	act := e.logged()
	if adopted, err := e.svc.ConfirmStart(context.Background(), e.arg(), nil); err != nil || adopted {
		t.Fatalf("ConfirmStart = %v, %v", adopted, err)
	}
	if got := act.all(); len(got) != 0 {
		t.Fatalf("entries = %+v, want none", got)
	}
}

func TestConfirmStart_CreatedAgainIsAnAdoption(t *testing.T) {
	e := newConfirmEnv(t)
	act := e.logged()
	if adopted, err := e.svc.ConfirmStart(context.Background(), e.arg(), e.create()); err != nil || !adopted {
		t.Fatalf("ConfirmStart = %v, %v", adopted, err)
	}
	en := act.only(t, "session.start_confirmed")
	if en.Outcome != model.ServerLogOutcomeOK {
		t.Fatalf("entry = %+v", en)
	}
}

func TestDiscardUnconfirmed_RecordsTheDiscard(t *testing.T) {
	e := newConfirmEnv(t)
	act := e.logged()
	e.svc.DiscardUnconfirmed(context.Background(), e.arg())
	en := act.only(t, "session.start_discarded")
	wantSessionEntry(t, en, "session.start_discarded", model.ServerLogTriggerQueuedStart, model.ServerLogOutcomeOK, "", e.item.ID, &e.row.ID)
	wantSystemActor(t, en, e.row.StartedBy)
}

// continuing is create() for a start that continues the item's branch.
func (e *confirmEnv) continuing() *ConfirmCreate {
	c := e.create()
	c.In.ContinueBranch = true
	return c
}

// An adopted continuing start moves the branch's open pull request to the
// adopted row, as a start that loom answered does; one that doesn't continue
// moves nothing.
func TestConfirmStart_AdoptedContinuingStartMovesPullRequest(t *testing.T) {
	for _, on := range []bool{true, false} {
		t.Run(fmt.Sprint(on), func(t *testing.T) {
			e := newConfirmEnv(t)
			s1 := e.seedBranched(e.repo.ID, "agent/1", 2*time.Hour)
			pr := e.seedPull("agent/1", model.PullRequestOpen, 3, s1.ID, time.Hour)
			e.loom.found = []loom.FoundSession{{ID: 9, CreatedAt: e.at(0)}}
			create := e.create()
			create.In.ContinueBranch = on
			adopted, err := e.svc.ConfirmStart(context.Background(), e.arg(), create)
			if err != nil || !adopted {
				t.Fatalf("ConfirmStart = %v, %v; want adopted", adopted, err)
			}
			if len(e.loom.created) != 0 {
				t.Fatalf("created %d, want none: the session was found", len(e.loom.created))
			}
			if !on {
				if e.pulls.moveCalls != 0 {
					t.Fatalf("moves %v, want none", e.pulls.moves)
				}
				return
			}
			if len(e.pulls.moves) != 1 || e.pulls.moves[pr.ID] != e.row.ID {
				t.Fatalf("moves %v, want %s -> %s", e.pulls.moves, pr.ID, e.row.ID)
			}
		})
	}
}

// An adopted row whose branch is known and isn't the branch the pick would
// continue (a newer session of the item pushed another) takes no pull request:
// it would leave the pull request with a session on another branch.
func TestConfirmStart_AdoptedOnAnotherBranchMovesNothing(t *testing.T) {
	e := newConfirmEnv(t)
	newer := e.seedBranched(e.repo.ID, "agent/1", -time.Hour) // started after the row
	e.seedPull("agent/1", model.PullRequestOpen, 3, newer.ID, time.Minute)
	own := "agent/0"
	e.row.Branch = &own
	e.loom.found = []loom.FoundSession{{ID: 9, CreatedAt: e.at(0)}}
	adopted, err := e.svc.ConfirmStart(context.Background(), e.arg(), e.continuing())
	if err != nil || !adopted {
		t.Fatalf("ConfirmStart = %v, %v; want adopted", adopted, err)
	}
	if e.pulls.moveCalls != 0 {
		t.Fatalf("moves %v, want none: the row runs on agent/0", e.pulls.moves)
	}
}

// An adopted row with no repository has no branch to pick: it is adopted and
// nothing is asked of the pull requests.
func TestConfirmStart_AdoptedWithoutRepositoryMovesNothing(t *testing.T) {
	e := newConfirmEnv(t)
	s1 := e.seedBranched(e.repo.ID, "agent/1", 2*time.Hour)
	e.seedPull("agent/1", model.PullRequestOpen, 3, s1.ID, time.Hour)
	e.row.SourceRepositoryID = nil
	e.loom.found = []loom.FoundSession{{ID: 9, CreatedAt: e.at(0)}}
	adopted, err := e.svc.ConfirmStart(context.Background(), e.arg(), e.continuing())
	if err != nil || !adopted {
		t.Fatalf("ConfirmStart = %v, %v; want adopted", adopted, err)
	}
	if e.pulls.moveCalls != 0 {
		t.Fatalf("moves %v, want none: the row has no repository", e.pulls.moves)
	}
}

// A branch pick that fails after the adoption is logged, not returned: loom
// has the session, so the row keeps it and no pull request moves.
func TestConfirmStart_AdoptedStandsWhenTheBranchPickFails(t *testing.T) {
	boom := errors.New("boom")
	cases := map[string]func(e *confirmEnv){
		"sessions":      func(e *confirmEnv) { e.sessions.branchedErr = boom },
		"pull requests": func(e *confirmEnv) { e.pulls.listErr = boom },
	}
	for name, fail := range cases {
		t.Run(name, func(t *testing.T) {
			e := newConfirmEnv(t)
			s1 := e.seedBranched(e.repo.ID, "agent/1", 2*time.Hour)
			e.seedPull("agent/1", model.PullRequestOpen, 3, s1.ID, time.Hour)
			e.loom.found = []loom.FoundSession{{ID: 9, CreatedAt: e.at(0)}}
			fail(e)
			adopted, err := e.svc.ConfirmStart(context.Background(), e.arg(), e.continuing())
			if err != nil || !adopted {
				t.Fatalf("ConfirmStart = %v, %v; want adopted", adopted, err)
			}
			if got := e.row.LoomSessionID; got == nil || *got != 9 {
				t.Fatalf("stored loom session id %v, want 9", got)
			}
			if e.pulls.moveCalls != 0 {
				t.Fatalf("moves %v, want none", e.pulls.moves)
			}
		})
	}
}

// A lookup that only confirms (no create) moves nothing: it cannot tell
// whether the start continued.
func TestConfirmStart_AdoptedWithoutCreateMovesNothing(t *testing.T) {
	e := newConfirmEnv(t)
	s1 := e.seedBranched(e.repo.ID, "agent/1", 2*time.Hour)
	e.seedPull("agent/1", model.PullRequestOpen, 3, s1.ID, time.Hour)
	e.loom.found = []loom.FoundSession{{ID: 9, CreatedAt: e.at(0)}}
	if adopted, err := e.svc.ConfirmStart(context.Background(), e.arg(), nil); err != nil || !adopted {
		t.Fatalf("ConfirmStart = %v, %v; want adopted", adopted, err)
	}
	if e.pulls.moveCalls != 0 {
		t.Fatalf("moves %v, want none", e.pulls.moves)
	}
}

// A lookup-only create adopts a found session as a create does, moving the
// continued branch's pull request when the start continued it; with nothing
// found it creates nothing and mints no key.
func TestConfirmStart_LookupOnly(t *testing.T) {
	for _, on := range []bool{true, false} {
		t.Run(fmt.Sprint("found, continuing ", on), func(t *testing.T) {
			e := newConfirmEnv(t)
			s1 := e.seedBranched(e.repo.ID, "agent/1", 2*time.Hour)
			pr := e.seedPull("agent/1", model.PullRequestOpen, 3, s1.ID, time.Hour)
			e.loom.found = []loom.FoundSession{{ID: 9, CreatedAt: e.at(0)}}
			adopted, err := e.svc.ConfirmStart(context.Background(), e.arg(), lookupOnly(on))
			if err != nil || !adopted {
				t.Fatalf("ConfirmStart = %v, %v; want adopted", adopted, err)
			}
			if on && (len(e.pulls.moves) != 1 || e.pulls.moves[pr.ID] != e.row.ID) {
				t.Fatalf("moves %v, want %s -> %s", e.pulls.moves, pr.ID, e.row.ID)
			}
			if !on && e.pulls.moveCalls != 0 {
				t.Fatalf("moves %v, want none", e.pulls.moves)
			}
		})
	}
	t.Run("nothing found", func(t *testing.T) {
		e := newConfirmEnv(t)
		adopted, err := e.svc.ConfirmStart(context.Background(), e.arg(), lookupOnly(true))
		if err != nil || adopted {
			t.Fatalf("ConfirmStart = %v, %v; want not adopted, no error", adopted, err)
		}
		if len(e.loom.created) != 0 || len(e.keys.minted) != 0 || e.row.LoomSessionID != nil {
			t.Fatalf("created %d, minted %d, loom ID %v; want nothing", len(e.loom.created), len(e.keys.minted), e.row.LoomSessionID)
		}
	})
}

// A create sent again goes on the same branch the first would have, and moves
// the pull request once loom answers.
func TestConfirmStart_RetriedCreateSendsTheSameBranch(t *testing.T) {
	e := newConfirmEnv(t)
	s1 := e.seedBranched(e.repo.ID, "agent/1", 2*time.Hour)
	pr := e.seedPull("agent/1", model.PullRequestOpen, 3, s1.ID, time.Hour)
	e.loom.createID = 12
	adopted, err := e.svc.ConfirmStart(context.Background(), e.arg(), e.continuing())
	if err != nil || !adopted {
		t.Fatalf("ConfirmStart = %v, %v; want adopted", adopted, err)
	}
	if len(e.loom.created) != 1 || e.loom.created[len(e.loom.created)-1].Branch != "agent/1" {
		t.Fatalf("created %+v, want one on agent/1", e.loom.created)
	}
	if len(e.pulls.moves) != 1 || e.pulls.moves[pr.ID] != e.row.ID {
		t.Fatalf("moves %v, want %s -> %s", e.pulls.moves, pr.ID, e.row.ID)
	}
}

// A create loom refuses as a taken title, whose session is then found, is
// adopted; the pull request moves to it.
func TestConfirmStart_409AdoptedContinuingStartMovesPullRequest(t *testing.T) {
	e := newConfirmEnv(t)
	s1 := e.seedBranched(e.repo.ID, "agent/1", 2*time.Hour)
	pr := e.seedPull("agent/1", model.PullRequestOpen, 3, s1.ID, time.Hour)
	e.loom.createErr = &loom.RejectedError{Status: 409, Message: "title taken"}
	e.loom.onCreate = func() { e.loom.found = []loom.FoundSession{{ID: 9, CreatedAt: e.at(20)}} }
	adopted, err := e.svc.ConfirmStart(context.Background(), e.arg(), e.continuing())
	if err != nil || !adopted {
		t.Fatalf("ConfirmStart = %v, %v; want adopted", adopted, err)
	}
	if len(e.pulls.moves) != 1 || e.pulls.moves[pr.ID] != e.row.ID {
		t.Fatalf("moves %v, want %s -> %s", e.pulls.moves, pr.ID, e.row.ID)
	}
}

// A create loom never answered moves nothing: the pull request moves with the
// session a later try finds.
func TestConfirmStart_UnclearRetriedCreateMovesNothing(t *testing.T) {
	e := newConfirmEnv(t)
	s1 := e.seedBranched(e.repo.ID, "agent/1", 2*time.Hour)
	e.seedPull("agent/1", model.PullRequestOpen, 3, s1.ID, time.Hour)
	e.loom.createErr = loom.ErrUnreachable
	if _, err := e.svc.ConfirmStart(context.Background(), e.arg(), e.continuing()); !errors.Is(err, errStartUnconfirmed) {
		t.Fatalf("err = %v, want errStartUnconfirmed", err)
	}
	if e.pulls.moveCalls != 0 {
		t.Fatalf("moves %v, want none", e.pulls.moves)
	}
}
