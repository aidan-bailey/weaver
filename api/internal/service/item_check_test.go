package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/modelprovider"
)

// --- Fakes ---

type icDeferCall struct {
	id   uuid.UUID
	next time.Time
}

type icRetryCall struct {
	id       uuid.UUID
	seq      int64
	attempts int
	next     time.Time
	lastErr  string
}

type icMarkCall struct {
	ids            []uuid.UUID
	now            time.Time
	delay, maxWait time.Duration
}

// fakeItemCheckStore is an in-memory ItemCheckStore; every call is recorded.
type fakeItemCheckStore struct {
	mu sync.Mutex

	due        []model.ItemCheckClaim // returned in order by Claim
	items      map[uuid.UUID]model.ItemCheckItem
	nearest    map[uuid.UUID][]uuid.UUID
	unembedded map[uuid.UUID]bool
	states     map[uuid.UUID]string
	comments   map[uuid.UUID]uuid.UUID
	partners   map[uuid.UUID][]uuid.UUID

	applyErr error
	// beforeCheckItems and afterRelease, when set, run outside the lock, so a
	// test can order the concurrent checks of one tick.
	beforeCheckItems func(ids []uuid.UUID)
	afterRelease     func(id uuid.UUID)
	markAllErr       error
	nearestErr       error
	onClaim          func(limit int)
	claimLims        []int

	marks    []icMarkCall
	markAll  []time.Time
	released []uuid.UUID
	deferred []icDeferCall
	// releasedDetached and deferredDetached record, per call, whether the
	// context it got was made with context.WithoutCancel: a settled row must
	// still be written when the tick's own context is cancelled.
	releasedDetached map[uuid.UUID]bool
	deferredDetached []bool
	retries          []icRetryCall
	giveUps          []icRetryCall
	applies          []model.ItemCheckApply
	markedChecked    []icRetryCall
	stopped          []uuid.UUID
	forgotten        []uuid.UUID
	calls            []string // ordered record of the item-state-changing calls
}

func newFakeItemCheckStore() *fakeItemCheckStore {
	return &fakeItemCheckStore{
		items:      map[uuid.UUID]model.ItemCheckItem{},
		nearest:    map[uuid.UUID][]uuid.UUID{},
		unembedded: map[uuid.UUID]bool{},
		states:     map[uuid.UUID]string{},
		comments:   map[uuid.UUID]uuid.UUID{},
		partners:   map[uuid.UUID][]uuid.UUID{},
	}
}

func (f *fakeItemCheckStore) MarkDue(_ context.Context, ids []uuid.UUID, now time.Time, delay, maxWait time.Duration) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.marks = append(f.marks, icMarkCall{append([]uuid.UUID(nil), ids...), now, delay, maxWait})
	f.calls = append(f.calls, "MarkDue")
	return nil
}

func (f *fakeItemCheckStore) Claim(_ context.Context, _, _ time.Time, limit int) ([]model.ItemCheckClaim, error) {
	f.mu.Lock()
	hook := f.onClaim
	f.claimLims = append(f.claimLims, limit)
	n := min(limit, len(f.due))
	out := append([]model.ItemCheckClaim(nil), f.due[:n]...)
	f.due = f.due[n:]
	f.mu.Unlock()
	if hook != nil {
		hook(limit)
	}
	return out, nil
}

// detached reports whether ctx can never be cancelled, which is what
// context.WithoutCancel gives. A context passed through from a cancellable
// parent is not, so a test that checks this runs the tick under one.
func detached(ctx context.Context) bool {
	return ctx.Done() == nil && ctx.Err() == nil
}

func (f *fakeItemCheckStore) Release(ctx context.Context, id uuid.UUID) error {
	f.mu.Lock()
	f.released = append(f.released, id)
	if f.releasedDetached == nil {
		f.releasedDetached = map[uuid.UUID]bool{}
	}
	f.releasedDetached[id] = detached(ctx)
	hook := f.afterRelease
	f.mu.Unlock()
	if hook != nil {
		hook(id)
	}
	return nil
}

func (f *fakeItemCheckStore) Defer(ctx context.Context, id uuid.UUID, next time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deferred = append(f.deferred, icDeferCall{id, next})
	f.deferredDetached = append(f.deferredDetached, detached(ctx))
	return nil
}

func (f *fakeItemCheckStore) Retry(_ context.Context, id uuid.UUID, seq int64, attempts int, next time.Time, lastErr string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.retries = append(f.retries, icRetryCall{id, seq, attempts, next, lastErr})
	return nil
}

func (f *fakeItemCheckStore) GiveUp(_ context.Context, id uuid.UUID, seq int64, attempts int, lastErr string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.giveUps = append(f.giveUps, icRetryCall{id, seq, attempts, time.Time{}, lastErr})
	return nil
}

func (f *fakeItemCheckStore) ItemState(_ context.Context, id uuid.UUID) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.states[id], nil
}

func (f *fakeItemCheckStore) CommentItem(_ context.Context, id uuid.UUID) (uuid.UUID, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	item, ok := f.comments[id]
	if !ok {
		return uuid.Nil, model.ErrNotFound
	}
	return item, nil
}

func (f *fakeItemCheckStore) Nearest(_ context.Context, id uuid.UUID, limit int, openOnly bool) ([]uuid.UUID, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, fmt.Sprintf("Nearest(%d,%t)", limit, openOnly))
	if f.nearestErr != nil {
		return nil, false, f.nearestErr
	}
	if f.unembedded[id] {
		return nil, false, nil
	}
	return append([]uuid.UUID(nil), f.nearest[id]...), true, nil
}

func (f *fakeItemCheckStore) CheckItems(_ context.Context, ids []uuid.UUID) ([]model.ItemCheckItem, error) {
	f.mu.Lock()
	hook := f.beforeCheckItems
	f.mu.Unlock()
	if hook != nil {
		hook(ids)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []model.ItemCheckItem
	for _, id := range ids {
		if it, ok := f.items[id]; ok {
			out = append(out, it)
		}
	}
	return out, nil
}

func (f *fakeItemCheckStore) ApplyCheck(_ context.Context, a model.ItemCheckApply) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.applyErr != nil {
		return f.applyErr
	}
	f.applies = append(f.applies, a)
	return nil
}

func (f *fakeItemCheckStore) MarkChecked(_ context.Context, id uuid.UUID, seq int64, _ time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.markedChecked = append(f.markedChecked, icRetryCall{id: id, seq: seq})
	return nil
}

func (f *fakeItemCheckStore) StopReporting(_ context.Context, id uuid.UUID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stopped = append(f.stopped, id)
	f.calls = append(f.calls, "StopReporting")
	return nil
}

func (f *fakeItemCheckStore) ForgetItem(_ context.Context, id uuid.UUID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.forgotten = append(f.forgotten, id)
	f.calls = append(f.calls, "ForgetItem")
	return nil
}

func (f *fakeItemCheckStore) MarkAllOpenDue(_ context.Context, now time.Time) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.markAll = append(f.markAll, now)
	f.calls = append(f.calls, "MarkAllOpenDue")
	return 3, f.markAllErr
}

func (f *fakeItemCheckStore) FindingPartners(_ context.Context, id uuid.UUID) ([]uuid.UUID, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, "FindingPartners")
	return append([]uuid.UUID(nil), f.partners[id]...), nil
}

// fakeItemCheckModel answers from fn, and counts calls and concurrency.
type fakeItemCheckModel struct {
	mu       sync.Mutex
	fn       func(n int) (json.RawMessage, modelprovider.Usage, error)
	block    chan struct{} // when set, a call waits until it is closed or its ctx ends
	started  chan struct{} // when set, receives once per call as it starts
	reqs     []modelprovider.Request
	calls    int
	inFlight int
	peak     int
}

func (m *fakeItemCheckModel) JSON(ctx context.Context, req modelprovider.Request) (json.RawMessage, modelprovider.Usage, error) {
	m.mu.Lock()
	m.calls++
	n := m.calls
	m.reqs = append(m.reqs, req)
	m.inFlight++
	m.peak = max(m.peak, m.inFlight)
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		m.inFlight--
		m.mu.Unlock()
	}()
	if m.started != nil {
		m.started <- struct{}{}
	}
	if m.block != nil {
		select {
		case <-m.block:
		case <-ctx.Done():
			return nil, modelprovider.Usage{}, fmt.Errorf("calling the model provider: %w", ctx.Err())
		}
	}
	if m.fn == nil {
		return json.RawMessage(`{"findings":[]}`), modelprovider.Usage{InputTokens: 10, OutputTokens: 2}, nil
	}
	return m.fn(n)
}

func (m *fakeItemCheckModel) callCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.calls
}

// --- Harness ---

var icNow = time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)

type icHarness struct {
	store    *fakeItemCheckStore
	model    *fakeItemCheckModel
	settings *mockSystemSettingRepo
	svc      *ItemCheckService
	factory  func(ctx context.Context) (ItemCheckModel, string, error)
}

func newICHarness(t *testing.T) *icHarness {
	t.Helper()
	h := &icHarness{store: newFakeItemCheckStore(), model: &fakeItemCheckModel{}, settings: newMockSystemSettingRepo()}
	h.settings.settings[model.SettingFeatureItemChecks] = &model.SystemSetting{Key: model.SettingFeatureItemChecks, Value: json.RawMessage(`true`)}
	h.factory = func(context.Context) (ItemCheckModel, string, error) { return h.model, "test-model", nil }
	h.svc = NewItemCheckService(ItemCheckDeps{
		Store:    h.store,
		Settings: h.settings,
		Model:    func(ctx context.Context) (ItemCheckModel, string, error) { return h.factory(ctx) },
		Now:      func() time.Time { return icNow },
	})
	return h
}

func (h *icHarness) switchOff() {
	h.settings.settings[model.SettingFeatureItemChecks] = &model.SystemSetting{Key: model.SettingFeatureItemChecks, Value: json.RawMessage(`false`)}
}

func (h *icHarness) setPause(t *testing.T, p model.ItemChecksPause) {
	t.Helper()
	raw, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	h.settings.settings[model.SettingItemChecksStatus] = &model.SystemSetting{Key: model.SettingItemChecksStatus, Value: raw}
}

func (h *icHarness) pause(t *testing.T) *model.ItemChecksPause {
	t.Helper()
	p, err := readItemChecksPause(context.Background(), h.settings)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

var icNumber = 100

// addItem registers an item with the given category and returns it.
func (h *icHarness) addItem(category string, comments int) model.ItemCheckItem {
	icNumber++
	it := model.ItemCheckItem{
		ID: uuid.New(), ProjectID: uuid.New(), Number: icNumber, DisplayID: fmt.Sprintf("T-%d", icNumber),
		Type: "task", Title: fmt.Sprintf("Item %d", icNumber), Description: "desc", Status: "Todo", Category: category,
		CreatedAt: icNow.Add(-time.Hour),
	}
	for i := 0; i < comments; i++ {
		it.Comments = append(it.Comments, model.ItemCheckComment{Author: "a", CreatedAt: icNow.Add(-time.Minute), Body: "note"})
	}
	h.store.items[it.ID] = it
	return it
}

// addDue queues a fresh open subject with the given candidates and claim.
func (h *icHarness) addDue(candidates int, comments int, claim model.ItemCheckClaim) (model.ItemCheckItem, []model.ItemCheckItem) {
	subject := h.addItem(model.CategoryTodo, comments)
	var cands []model.ItemCheckItem
	for i := 0; i < candidates; i++ {
		c := h.addItem(model.CategoryDone, 0)
		cands = append(cands, c)
		h.store.nearest[subject.ID] = append(h.store.nearest[subject.ID], c.ID)
	}
	claim.WorkItemID = subject.ID
	if claim.Seq == 0 {
		claim.Seq = 7
	}
	h.store.due = append(h.store.due, claim)
	return subject, cands
}

func providerErr(kind modelprovider.Kind) error {
	return &modelprovider.Error{Kind: kind, Status: 500, Message: "msg for " + string(kind)}
}

// --- Advance ---

func TestItemCheck_Advance_SwitchOff(t *testing.T) {
	h := newICHarness(t)
	h.switchOff()
	h.addDue(1, 0, model.ItemCheckClaim{})
	if err := h.svc.Advance(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(h.store.claimLims) != 0 || h.model.callCount() != 0 {
		t.Fatalf("claims %v, model calls %d; want none", h.store.claimLims, h.model.callCount())
	}
}

func TestItemCheck_Advance_AppliesFindings(t *testing.T) {
	h := newICHarness(t)
	subject, cands := h.addDue(2, 0, model.ItemCheckClaim{Seq: 42})
	h.model.fn = func(int) (json.RawMessage, modelprovider.Usage, error) {
		ans := fmt.Sprintf(`{"findings":[{"other":%d,"kind":"duplicate","item_statement":"s","other_statement":"o","explanation":"same","confidence":"high"}]}`, cands[1].Number)
		return json.RawMessage(ans), modelprovider.Usage{InputTokens: 5, OutputTokens: 3}, nil
	}
	if err := h.svc.Advance(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(h.store.applies) != 1 {
		t.Fatalf("applies = %d, want 1", len(h.store.applies))
	}
	a := h.store.applies[0]
	user := buildItemCheckUserMessage(subject, cands)
	wantHash := itemCheckInputHash(itemCheckSystemPrompt, "test-model", user)
	if a.SubjectID != subject.ID || a.Seq != 42 || a.InputHash != wantHash || !a.Now.Equal(icNow) {
		t.Fatalf("apply = %+v; want subject %s, seq 42, hash %s", a, subject.ID, wantHash)
	}
	if len(a.Findings) != 1 || a.Findings[0].Kind != model.FindingDuplicate || a.Findings[0].OtherID != cands[1].ID {
		t.Fatalf("findings = %+v", a.Findings)
	}
	req := h.model.reqs[0]
	if req.System != itemCheckSystemPrompt || req.User != user || req.MaxTokens != 16000 || !reflect.DeepEqual(req.Schema, itemCheckSchema()) {
		t.Fatalf("request does not carry the prompt, input, schema and 16000 tokens: %+v", req)
	}
}

func TestItemCheck_Advance_UnchangedInputMakesNoCall(t *testing.T) {
	h := newICHarness(t)
	subject, cands := h.addDue(1, 0, model.ItemCheckClaim{Seq: 9})
	h.store.due[0].InputHash = itemCheckInputHash(itemCheckSystemPrompt, "test-model", buildItemCheckUserMessage(subject, cands))
	if err := h.svc.Advance(context.Background()); err != nil {
		t.Fatal(err)
	}
	if h.model.callCount() != 0 || len(h.store.applies) != 0 {
		t.Fatalf("model calls %d, applies %d; want none", h.model.callCount(), len(h.store.applies))
	}
	if len(h.store.markedChecked) != 1 || h.store.markedChecked[0].id != subject.ID || h.store.markedChecked[0].seq != 9 {
		t.Fatalf("MarkChecked calls = %+v", h.store.markedChecked)
	}
}

func TestItemCheck_Advance_NoCandidatesNoComments(t *testing.T) {
	h := newICHarness(t)
	subject, _ := h.addDue(0, 0, model.ItemCheckClaim{})
	if err := h.svc.Advance(context.Background()); err != nil {
		t.Fatal(err)
	}
	if h.model.callCount() != 0 {
		t.Fatalf("model calls = %d, want 0", h.model.callCount())
	}
	if len(h.store.applies) != 1 || h.store.applies[0].SubjectID != subject.ID || len(h.store.applies[0].Findings) != 0 || h.store.applies[0].InputHash == "" {
		t.Fatalf("applies = %+v; want one empty apply with a hash", h.store.applies)
	}
}

func TestItemCheck_Advance_NoCandidatesButComments(t *testing.T) {
	h := newICHarness(t)
	h.addDue(0, 2, model.ItemCheckClaim{})
	if err := h.svc.Advance(context.Background()); err != nil {
		t.Fatal(err)
	}
	if h.model.callCount() != 1 || len(h.store.applies) != 1 {
		t.Fatalf("model calls %d, applies %d; want 1 and 1", h.model.callCount(), len(h.store.applies))
	}
}

func TestItemCheck_Advance_NoEmbeddingDefers(t *testing.T) {
	h := newICHarness(t)
	subject, _ := h.addDue(1, 0, model.ItemCheckClaim{})
	h.store.unembedded[subject.ID] = true
	if err := h.svc.Advance(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(h.store.deferred) != 1 || h.store.deferred[0].id != subject.ID || !h.store.deferred[0].next.Equal(icNow.Add(5*time.Minute)) {
		t.Fatalf("deferred = %+v, want now+5m", h.store.deferred)
	}
	if len(h.store.retries) != 0 || h.model.callCount() != 0 {
		t.Fatalf("retries %d, model calls %d; want none", len(h.store.retries), h.model.callCount())
	}
}

func TestItemCheck_Advance_ClosedSubjectStopsReporting(t *testing.T) {
	h := newICHarness(t)
	subject := h.addItem(model.CategoryDone, 0)
	h.store.due = []model.ItemCheckClaim{{WorkItemID: subject.ID, Seq: 1}}
	if err := h.svc.Advance(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(h.store.stopped, []uuid.UUID{subject.ID}) || h.model.callCount() != 0 {
		t.Fatalf("stopped %v, model calls %d", h.store.stopped, h.model.callCount())
	}
}

func TestItemCheck_Advance_GoneSubjectIsForgotten(t *testing.T) {
	h := newICHarness(t)
	id := uuid.New()
	h.store.due = []model.ItemCheckClaim{{WorkItemID: id, Seq: 1}}
	if err := h.svc.Advance(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(h.store.forgotten, []uuid.UUID{id}) || h.model.callCount() != 0 {
		t.Fatalf("forgotten %v, model calls %d", h.store.forgotten, h.model.callCount())
	}
}

func TestItemCheck_Advance_BadOutputSpendsAttempt(t *testing.T) {
	waits := []time.Duration{time.Minute, 5 * time.Minute, 30 * time.Minute, 2 * time.Hour}
	causes := map[string]func() (json.RawMessage, modelprovider.Usage, error){
		"bad_output": func() (json.RawMessage, modelprovider.Usage, error) {
			return nil, modelprovider.Usage{}, providerErr(modelprovider.KindBadOutput)
		},
		"refused": func() (json.RawMessage, modelprovider.Usage, error) {
			return nil, modelprovider.Usage{}, providerErr(modelprovider.KindRefused)
		},
		"bad_request": func() (json.RawMessage, modelprovider.Usage, error) {
			return nil, modelprovider.Usage{}, providerErr(modelprovider.KindBadRequest)
		},
		"empty object": func() (json.RawMessage, modelprovider.Usage, error) {
			return json.RawMessage(`{}`), modelprovider.Usage{}, nil
		},
	}
	for name, cause := range causes {
		for attempts := 0; attempts <= 4; attempts++ {
			t.Run(fmt.Sprintf("%s/attempts %d", name, attempts), func(t *testing.T) {
				h := newICHarness(t)
				subject, _ := h.addDue(1, 0, model.ItemCheckClaim{Seq: 11, Attempts: attempts})
				h.model.fn = func(int) (json.RawMessage, modelprovider.Usage, error) { return cause() }
				if err := h.svc.Advance(context.Background()); err != nil {
					t.Fatal(err)
				}
				if len(h.store.applies) != 0 || h.pause(t) != nil {
					t.Fatalf("applies %d, pause %+v; want neither", len(h.store.applies), h.pause(t))
				}
				if attempts == 4 {
					if len(h.store.giveUps) != 1 || len(h.store.retries) != 0 {
						t.Fatalf("giveUps %v, retries %v", h.store.giveUps, h.store.retries)
					}
					g := h.store.giveUps[0]
					if g.id != subject.ID || g.seq != 11 || g.attempts != 5 || g.lastErr == "" {
						t.Fatalf("giveUp = %+v", g)
					}
					return
				}
				if len(h.store.retries) != 1 || len(h.store.giveUps) != 0 {
					t.Fatalf("retries %v, giveUps %v", h.store.retries, h.store.giveUps)
				}
				r := h.store.retries[0]
				if r.id != subject.ID || r.seq != 11 || r.attempts != attempts+1 || !r.next.Equal(icNow.Add(waits[attempts])) || r.lastErr == "" {
					t.Fatalf("retry = %+v; want attempts %d after %v", r, attempts+1, waits[attempts])
				}
			})
		}
	}
}

func TestItemCheck_Advance_LastErrorIsCut(t *testing.T) {
	h := newICHarness(t)
	h.addDue(1, 0, model.ItemCheckClaim{})
	long := make([]rune, 900)
	for i := range long {
		long[i] = 'é'
	}
	h.model.fn = func(int) (json.RawMessage, modelprovider.Usage, error) {
		return nil, modelprovider.Usage{}, &modelprovider.Error{Kind: modelprovider.KindBadOutput, Message: string(long)}
	}
	if err := h.svc.Advance(context.Background()); err != nil {
		t.Fatal(err)
	}
	if n := len([]rune(h.store.retries[0].lastErr)); n != 500 {
		t.Fatalf("last_error is %d runes, want 500", n)
	}
}

func TestItemCheck_Advance_ProviderFailurePauses(t *testing.T) {
	for _, kind := range []modelprovider.Kind{
		modelprovider.KindKeyRejected, modelprovider.KindBilling, modelprovider.KindNoSuchModel,
		modelprovider.KindRateLimited, modelprovider.KindUnavailable,
	} {
		t.Run(string(kind), func(t *testing.T) {
			h := newICHarness(t)
			claimed := map[uuid.UUID]bool{}
			for i := 0; i < 8; i++ {
				s, _ := h.addDue(1, 0, model.ItemCheckClaim{})
				claimed[s.ID] = true
			}
			// The first call fails; the other calls wait for it, so none of
			// them can have succeeded first.
			failed := make(chan struct{})
			h.model.fn = func(n int) (json.RawMessage, modelprovider.Usage, error) {
				if n == 1 {
					defer close(failed)
					return nil, modelprovider.Usage{}, providerErr(kind)
				}
				<-failed
				return json.RawMessage(`{"findings":[]}`), modelprovider.Usage{}, nil
			}
			if err := h.svc.Advance(context.Background()); err != nil {
				t.Fatal(err)
			}
			if len(h.store.retries) != 0 || len(h.store.giveUps) != 0 {
				t.Fatalf("retries %v, giveUps %v; want none", h.store.retries, h.store.giveUps)
			}
			if len(h.store.claimLims) != 1 {
				t.Fatalf("claims %v; want the tick to end after the first", h.store.claimLims)
			}
			settled := map[uuid.UUID]bool{}
			for _, id := range h.store.released {
				settled[id] = true
			}
			for _, a := range h.store.applies {
				settled[a.SubjectID] = true
			}
			if len(h.store.due) != 4 {
				t.Fatalf("%d rows left unclaimed, want 4", len(h.store.due))
			}
			if len(settled) != 4 {
				t.Fatalf("%d of the 4 claimed rows were released or applied", len(settled))
			}
			p := h.pause(t)
			want := model.ItemChecksPause{Reason: string(kind), Message: "msg for " + string(kind), Since: icNow, RetryAt: icNow.Add(2 * time.Minute)}
			if p == nil || !pauseEqual(*p, want) {
				t.Fatalf("pause = %+v, want %+v", p, want)
			}
		})
	}
}

func TestItemCheck_Advance_ProviderFailureReleasesRowsNotYetCalling(t *testing.T) {
	h := newICHarness(t)
	subjects := map[uuid.UUID]bool{}
	var first uuid.UUID
	for i := 0; i < 4; i++ {
		subject, _ := h.addDue(1, 0, model.ItemCheckClaim{})
		subjects[subject.ID] = true
		if i == 0 {
			first = subject.ID
		}
	}
	// Row `first` calls the model and fails at the provider level. The other
	// three rows are held at their first store read until `first` has recorded
	// the failure and released its own row (which happens after the failure is
	// recorded), so each of them reaches its call with the provider known to be
	// down and must be released without calling it.
	failed := make(chan struct{})
	var once sync.Once
	h.store.beforeCheckItems = func(ids []uuid.UUID) {
		if len(ids) == 1 && subjects[ids[0]] && ids[0] != first {
			<-failed
		}
	}
	h.store.afterRelease = func(id uuid.UUID) {
		if id == first {
			once.Do(func() { close(failed) })
		}
	}
	h.model.fn = func(int) (json.RawMessage, modelprovider.Usage, error) {
		return nil, modelprovider.Usage{}, providerErr(modelprovider.KindUnavailable)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := h.svc.Advance(ctx); err != nil {
		t.Fatal(err)
	}
	if n := h.model.callCount(); n != 1 {
		t.Fatalf("model calls = %d, want exactly the first row's", n)
	}
	released := map[uuid.UUID]bool{}
	for _, id := range h.store.released {
		released[id] = true
	}
	if len(h.store.released) != 4 || len(released) != 4 {
		t.Fatalf("released %v, want each of the 4 rows once", h.store.released)
	}
	if len(h.store.retries) != 0 || len(h.store.giveUps) != 0 || len(h.store.deferred) != 0 {
		t.Fatalf("an attempt was spent or a row deferred: retries %+v, give-ups %+v, deferred %+v", h.store.retries, h.store.giveUps, h.store.deferred)
	}
	if p := h.pause(t); p == nil || p.Reason != "unavailable" {
		t.Fatalf("pause = %+v, want unavailable", p)
	}
	if !h.store.releasedDetached[first] {
		t.Fatal("the row whose call failed was released with the tick's own context")
	}
}

// factoryFailurePauses runs a tick whose model factory fails with ferr and
// returns the pause it leaves.
func factoryFailurePauses(t *testing.T, ferr error) *model.ItemChecksPause {
	t.Helper()
	h := newICHarness(t)
	h.addDue(1, 0, model.ItemCheckClaim{})
	h.factory = func(context.Context) (ItemCheckModel, string, error) { return nil, "", ferr }
	if err := h.svc.Advance(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(h.store.claimLims) != 0 {
		t.Fatalf("claims %v; want none", h.store.claimLims)
	}
	return h.pause(t)
}

func TestItemCheck_Advance_NotConfiguredPauses(t *testing.T) {
	p := factoryFailurePauses(t, fmt.Errorf("reading the setting: %w", modelprovider.ErrNotConfigured))
	want := model.ItemChecksPause{Reason: "not_configured", Message: "No model provider is configured.", Since: icNow, RetryAt: icNow.Add(2 * time.Minute)}
	if p == nil || !pauseEqual(*p, want) {
		t.Fatalf("pause = %+v, want %+v", p, want)
	}
}

func TestItemCheck_Advance_KeyUnreadablePauses(t *testing.T) {
	p := factoryFailurePauses(t, fmt.Errorf("reading the key: %w", modelprovider.ErrKeyUnreadable))
	want := model.ItemChecksPause{Reason: "key_unreadable", Message: "The stored model provider key cannot be decrypted.", Since: icNow, RetryAt: icNow.Add(2 * time.Minute)}
	if p == nil || !pauseEqual(*p, want) {
		t.Fatalf("pause = %+v, want %+v", p, want)
	}
}

func TestItemCheck_Advance_FactoryErrorIsReturned(t *testing.T) {
	h := newICHarness(t)
	boom := errors.New("boom")
	h.factory = func(context.Context) (ItemCheckModel, string, error) { return nil, "", boom }
	if err := h.svc.Advance(context.Background()); !errors.Is(err, boom) {
		t.Fatalf("err = %v, want boom", err)
	}
	if h.pause(t) != nil {
		t.Fatal("a factory error must not pause")
	}
}

func TestItemCheck_Advance_PausedWaitsForRetryAt(t *testing.T) {
	h := newICHarness(t)
	h.addDue(1, 0, model.ItemCheckClaim{})
	h.setPause(t, model.ItemChecksPause{Reason: "billing", Since: icNow.Add(-time.Minute), RetryAt: icNow.Add(time.Second)})
	if err := h.svc.Advance(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(h.store.claimLims) != 0 || h.model.callCount() != 0 {
		t.Fatalf("claims %v, calls %d; want none", h.store.claimLims, h.model.callCount())
	}
}

func TestItemCheck_Advance_PausedProbesWithOne(t *testing.T) {
	h := newICHarness(t)
	for i := 0; i < 6; i++ {
		h.addDue(1, 0, model.ItemCheckClaim{})
	}
	h.setPause(t, model.ItemChecksPause{Reason: "billing", Since: icNow.Add(-time.Hour), RetryAt: icNow})
	// Stop after the second claim so the test sees the limit change.
	h.store.onClaim = func(int) {
		if len(h.store.claimLims) == 2 {
			h.switchOff()
		}
	}
	if err := h.svc.Advance(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(h.store.claimLims, []int{1, 4}) {
		t.Fatalf("claim limits = %v, want [1 4]", h.store.claimLims)
	}
	if h.pause(t) != nil {
		t.Fatal("the pause should be cleared once a probe succeeds")
	}
}

func TestItemCheck_Advance_PausedWithNothingDueClears(t *testing.T) {
	h := newICHarness(t)
	h.setPause(t, model.ItemChecksPause{Reason: "billing", Since: icNow.Add(-time.Hour), RetryAt: icNow.Add(-time.Second)})
	if err := h.svc.Advance(context.Background()); err != nil {
		t.Fatal(err)
	}
	if h.pause(t) != nil {
		t.Fatal("a probing tick with nothing due should clear the pause")
	}
}

func TestItemCheck_Advance_ProbeWithoutModelCallKeepsPause(t *testing.T) {
	h := newICHarness(t)
	closed := h.addItem(model.CategoryDone, 0)
	h.store.due = []model.ItemCheckClaim{{WorkItemID: closed.ID, Seq: 1}}
	h.setPause(t, model.ItemChecksPause{Reason: "billing", Since: icNow.Add(-time.Hour), RetryAt: icNow})
	var limits []int
	h.store.onClaim = func(limit int) { limits = append(limits, limit) }
	if err := h.svc.Advance(context.Background()); err != nil {
		t.Fatal(err)
	}
	// The closed row made no call, so the probe goes on with one row; the
	// empty second claim then clears the pause.
	if !reflect.DeepEqual(limits, []int{1, 1}) {
		t.Fatalf("claim limits = %v, want [1 1]", limits)
	}
	if h.pause(t) != nil {
		t.Fatal("the empty claim should have cleared the pause")
	}
}

func TestItemCheck_Advance_ProbeFailureOtherThanProviderKeepsPause(t *testing.T) {
	h := newICHarness(t)
	for i := 0; i < 2; i++ {
		h.addDue(1, 0, model.ItemCheckClaim{})
	}
	before := model.ItemChecksPause{Reason: "billing", Message: "m", Since: icNow.Add(-time.Hour), RetryAt: icNow}
	h.setPause(t, before)
	h.model.fn = func(int) (json.RawMessage, modelprovider.Usage, error) {
		return nil, modelprovider.Usage{}, providerErr(modelprovider.KindBadOutput)
	}
	var limits []int
	var storedAtEmptyClaim string
	h.store.onClaim = func(limit int) {
		limits = append(limits, limit)
		if len(limits) == 3 {
			// The third claim is the empty one, before the pause is cleared.
			storedAtEmptyClaim = string(h.settings.settings[model.SettingItemChecksStatus].Value)
		}
	}
	if err := h.svc.Advance(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(h.store.retries) != 2 {
		t.Fatalf("retries = %d, want 2", len(h.store.retries))
	}
	// Both rows probed one at a time; the pause is only cleared by the empty claim.
	if !reflect.DeepEqual(limits, []int{1, 1, 1}) {
		t.Fatalf("claim limits = %v, want [1 1 1]", limits)
	}
	// A failure that is not the provider's leaves the stored pause as it was.
	wantRaw, err := json.Marshal(before)
	if err != nil {
		t.Fatal(err)
	}
	if storedAtEmptyClaim != string(wantRaw) {
		t.Fatalf("stored pause before the empty claim = %s, want %s unchanged", storedAtEmptyClaim, wantRaw)
	}
}

func TestItemCheck_Advance_PauseKeepsSince(t *testing.T) {
	h := newICHarness(t)
	h.addDue(1, 0, model.ItemCheckClaim{})
	since := icNow.Add(-3 * time.Hour)
	h.setPause(t, model.ItemChecksPause{Reason: "billing", Message: "old", Since: since, RetryAt: icNow})
	h.model.fn = func(int) (json.RawMessage, modelprovider.Usage, error) {
		return nil, modelprovider.Usage{}, providerErr(modelprovider.KindRateLimited)
	}
	if err := h.svc.Advance(context.Background()); err != nil {
		t.Fatal(err)
	}
	p := h.pause(t)
	if p == nil || !p.Since.Equal(since) || p.Reason != "rate_limited" || !p.RetryAt.Equal(icNow.Add(2*time.Minute)) {
		t.Fatalf("pause = %+v; want since kept, reason rate_limited, retry_at now+2m", p)
	}
}

func TestItemCheck_Advance_AtMostFourAtOnce(t *testing.T) {
	h := newICHarness(t)
	for i := 0; i < 12; i++ {
		h.addDue(1, 0, model.ItemCheckClaim{})
	}
	h.model.block = make(chan struct{})
	h.model.started = make(chan struct{}, 12)
	done := make(chan error, 1)
	go func() { done <- h.svc.Advance(context.Background()) }()
	for i := 0; i < 4; i++ {
		<-h.model.started
	}
	close(h.model.block)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if h.model.peak != 4 || h.model.callCount() != 12 {
		t.Fatalf("peak %d, calls %d; want 4 and 12", h.model.peak, h.model.callCount())
	}
}

func TestItemCheck_Advance_CallDeadlineCountsAsUnavailable(t *testing.T) {
	h := newICHarness(t)
	h.addDue(1, 0, model.ItemCheckClaim{Attempts: 2})
	h.model.fn = func(int) (json.RawMessage, modelprovider.Usage, error) {
		return nil, modelprovider.Usage{}, fmt.Errorf("calling the model provider: %w", context.DeadlineExceeded)
	}
	if err := h.svc.Advance(context.Background()); err != nil {
		t.Fatal(err)
	}
	p := h.pause(t)
	if p == nil || p.Reason != "unavailable" || p.Message == "" {
		t.Fatalf("pause = %+v, want unavailable", p)
	}
	if len(h.store.retries) != 0 || len(h.store.giveUps) != 0 || len(h.store.released) != 1 {
		t.Fatalf("retries %d, giveUps %d, released %d; want 0, 0, 1", len(h.store.retries), len(h.store.giveUps), len(h.store.released))
	}
}

func TestItemCheck_Advance_ShutdownReleases(t *testing.T) {
	h := newICHarness(t)
	h.addDue(1, 0, model.ItemCheckClaim{})
	h.model.block = make(chan struct{})
	h.model.started = make(chan struct{}, 1)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- h.svc.Advance(ctx) }()
	<-h.model.started
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if len(h.store.released) != 1 || len(h.store.retries) != 0 || len(h.store.giveUps) != 0 || h.pause(t) != nil {
		t.Fatalf("released %d, retries %d, giveUps %d, pause %+v", len(h.store.released), len(h.store.retries), len(h.store.giveUps), h.pause(t))
	}
	if !h.store.releasedDetached[h.store.released[0]] {
		t.Fatal("the row was released with the cancelled tick's context; the release would fail")
	}
}

func TestItemCheck_Advance_StopsWhenSwitchedOffMidTick(t *testing.T) {
	h := newICHarness(t)
	for i := 0; i < 8; i++ {
		h.addDue(1, 0, model.ItemCheckClaim{})
	}
	h.store.onClaim = func(int) { h.switchOff() }
	if err := h.svc.Advance(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(h.store.claimLims) != 1 {
		t.Fatalf("claims = %v; want exactly one", h.store.claimLims)
	}
	if len(h.store.applies) != 4 {
		t.Fatalf("applies = %d; the claimed checks should finish", len(h.store.applies))
	}
}

func TestItemCheck_Advance_StoreErrorBeforeACallDefers(t *testing.T) {
	cases := map[string]func(h *icHarness) (model.ItemCheckClaim, error){
		"Nearest": func(h *icHarness) (model.ItemCheckClaim, error) {
			h.store.nearestErr = errors.New("db down")
			return model.ItemCheckClaim{}, h.store.nearestErr
		},
		"ApplyCheck without a call": func(h *icHarness) (model.ItemCheckClaim, error) {
			h.store.applyErr = errors.New("db down")
			return model.ItemCheckClaim{}, h.store.applyErr
		},
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			h := newICHarness(t)
			candidates := 1
			if name == "ApplyCheck without a call" {
				candidates = 0 // no candidates, no comments: the apply makes no model call
			}
			subject, _ := h.addDue(candidates, 0, model.ItemCheckClaim{Attempts: 2})
			_, want := setup(h)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			err := h.svc.Advance(ctx)
			if err == nil || !errors.Is(err, want) {
				t.Fatalf("err = %v, want the store error", err)
			}
			if h.model.callCount() != 0 {
				t.Fatalf("model calls = %d, want none", h.model.callCount())
			}
			if len(h.store.deferred) != 1 || h.store.deferred[0].id != subject.ID || !h.store.deferred[0].next.Equal(icNow.Add(time.Minute)) {
				t.Fatalf("deferred = %+v, want now+1m", h.store.deferred)
			}
			if !h.store.deferredDetached[0] {
				t.Fatal("the row was deferred with the tick's own context")
			}
			if len(h.store.retries) != 0 || len(h.store.giveUps) != 0 {
				t.Fatalf("an attempt was spent: retries %+v, give-ups %+v", h.store.retries, h.store.giveUps)
			}
		})
	}
}

func TestItemCheck_Advance_StoreErrorAfterACallSpendsAnAttempt(t *testing.T) {
	t.Run("retries after the backoff", func(t *testing.T) {
		h := newICHarness(t)
		subject, _ := h.addDue(1, 0, model.ItemCheckClaim{Seq: 42, Attempts: 1})
		h.store.applyErr = errors.New("db down")
		err := h.svc.Advance(context.Background())
		if err == nil || !errors.Is(err, h.store.applyErr) {
			t.Fatalf("err = %v, want the store error", err)
		}
		if h.model.callCount() != 1 {
			t.Fatalf("model calls = %d, want 1", h.model.callCount())
		}
		if len(h.store.deferred) != 0 {
			t.Fatalf("deferred = %+v, want none: the row spends an attempt instead", h.store.deferred)
		}
		if len(h.store.retries) != 1 || len(h.store.giveUps) != 0 {
			t.Fatalf("retries %+v, give-ups %+v; want one retry", h.store.retries, h.store.giveUps)
		}
		r := h.store.retries[0]
		if r.id != subject.ID || r.seq != 42 || r.attempts != 2 || !r.next.Equal(icNow.Add(5*time.Minute)) || !strings.Contains(r.lastErr, "db down") {
			t.Fatalf("retry = %+v; want seq 42, attempt 2, now+5m and the store error as last_error", r)
		}
	})
	t.Run("gives up on the fifth failure", func(t *testing.T) {
		h := newICHarness(t)
		subject, _ := h.addDue(1, 0, model.ItemCheckClaim{Seq: 3, Attempts: 4})
		h.store.applyErr = errors.New("db down")
		if err := h.svc.Advance(context.Background()); !errors.Is(err, h.store.applyErr) {
			t.Fatalf("err = %v, want the store error", err)
		}
		if len(h.store.giveUps) != 1 || h.store.giveUps[0].id != subject.ID || h.store.giveUps[0].seq != 3 || h.store.giveUps[0].attempts != 5 || len(h.store.retries) != 0 || len(h.store.deferred) != 0 {
			t.Fatalf("give-ups %+v, retries %+v, deferred %+v", h.store.giveUps, h.store.retries, h.store.deferred)
		}
	})
}

func TestItemCheck_Advance_StoresNoNULFromTheModel(t *testing.T) {
	h := newICHarness(t)
	_, cands := h.addDue(1, 0, model.ItemCheckClaim{})
	h.model.fn = func(int) (json.RawMessage, modelprovider.Usage, error) {
		ans := fmt.Sprintf(`{"findings":[{"other":%d,"kind":"stale","item_statement":"a\u0000b","other_statement":"c\u0000","explanation":"\u0000why","confidence":"high"}]}`, cands[0].Number)
		return json.RawMessage(ans), modelprovider.Usage{}, nil
	}
	if err := h.svc.Advance(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(h.store.applies) != 1 || len(h.store.applies[0].Findings) != 1 {
		t.Fatalf("applies = %+v", h.store.applies)
	}
	f := h.store.applies[0].Findings[0]
	if f.SubjectStatement != "ab" || f.OtherStatement != "c" || f.Explanation != "why" {
		t.Fatalf("stored %q, %q, %q; want the text without NUL", f.SubjectStatement, f.OtherStatement, f.Explanation)
	}
}

// --- Marking ---

func TestItemCheck_ItemChanged_Open(t *testing.T) {
	h := newICHarness(t)
	item, near1, near2, partner := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	h.store.states[item] = model.ItemCheckStateOpen
	h.store.nearest[item] = []uuid.UUID{near1, near2}
	h.store.partners[item] = []uuid.UUID{near2, partner}
	if err := h.svc.ItemChanged(context.Background(), item); err != nil {
		t.Fatal(err)
	}
	if len(h.store.marks) != 1 {
		t.Fatalf("marks = %+v, want one call", h.store.marks)
	}
	m := h.store.marks[0]
	if !reflect.DeepEqual(m.ids, []uuid.UUID{item, near1, near2, partner}) {
		t.Fatalf("marked %v", m.ids)
	}
	if m.delay != DefaultItemCheckDelay || m.maxWait != 10*time.Minute || !m.now.Equal(icNow) {
		t.Fatalf("mark = %+v", m)
	}
}

func TestItemCheck_ItemChanged_UnknownStateIsAnError(t *testing.T) {
	h := newICHarness(t)
	item := uuid.New()
	h.store.states[item] = "archived"
	err := h.svc.ItemChanged(context.Background(), item)
	if err == nil || !strings.Contains(err.Error(), `"archived"`) {
		t.Fatalf("err = %v, want one naming the unknown state", err)
	}
	if len(h.store.marks) != 0 || len(h.store.stopped) != 0 || len(h.store.forgotten) != 0 {
		t.Fatalf("an unknown state changed the queue: marks %v, stopped %v, forgotten %v", h.store.marks, h.store.stopped, h.store.forgotten)
	}
}

func TestItemCheck_ItemChanged_UsesConfiguredDelay(t *testing.T) {
	h := newICHarness(t)
	h.svc = NewItemCheckService(ItemCheckDeps{Store: h.store, Settings: h.settings, Model: h.svc.factory, Delay: 5 * time.Second, Now: func() time.Time { return icNow }})
	item := uuid.New()
	h.store.states[item] = model.ItemCheckStateOpen
	if err := h.svc.ItemChanged(context.Background(), item); err != nil {
		t.Fatal(err)
	}
	if h.store.marks[0].delay != 5*time.Second {
		t.Fatalf("delay = %v", h.store.marks[0].delay)
	}
}

func TestItemCheck_ItemChanged_Closed(t *testing.T) {
	h := newICHarness(t)
	item, near, partner := uuid.New(), uuid.New(), uuid.New()
	h.store.states[item] = model.ItemCheckStateClosed
	h.store.nearest[item] = []uuid.UUID{near}
	h.store.partners[item] = []uuid.UUID{partner}
	if err := h.svc.ItemChanged(context.Background(), item); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(h.store.stopped, []uuid.UUID{item}) {
		t.Fatalf("stopped = %v", h.store.stopped)
	}
	if len(h.store.marks) != 1 || !reflect.DeepEqual(h.store.marks[0].ids, []uuid.UUID{near, partner}) {
		t.Fatalf("marks = %+v; want the neighbour and partner, not the item", h.store.marks)
	}
	if got := h.store.calls[len(h.store.calls)-2:]; !reflect.DeepEqual(got, []string{"StopReporting", "MarkDue"}) {
		t.Fatalf("calls = %v", h.store.calls)
	}
}

func TestItemCheck_ItemChanged_Gone(t *testing.T) {
	h := newICHarness(t)
	item, partner := uuid.New(), uuid.New()
	h.store.states[item] = model.ItemCheckStateGone
	h.store.partners[item] = []uuid.UUID{partner}
	if err := h.svc.ItemChanged(context.Background(), item); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(h.store.calls, []string{"FindingPartners", "ForgetItem", "MarkDue"}) {
		t.Fatalf("calls = %v; want partners read before the forget, then the mark", h.store.calls)
	}
	if !reflect.DeepEqual(h.store.marks[0].ids, []uuid.UUID{partner}) {
		t.Fatalf("marked %v", h.store.marks[0].ids)
	}
}

func TestItemCheck_ItemChanged_GoneWithNoPartnersMarksNothing(t *testing.T) {
	h := newICHarness(t)
	item := uuid.New()
	h.store.states[item] = model.ItemCheckStateGone
	if err := h.svc.ItemChanged(context.Background(), item); err != nil {
		t.Fatal(err)
	}
	if len(h.store.marks) != 0 || len(h.store.forgotten) != 1 {
		t.Fatalf("marks %v, forgotten %v", h.store.marks, h.store.forgotten)
	}
}

func TestItemCheck_ItemChanged_SwitchOff(t *testing.T) {
	h := newICHarness(t)
	h.switchOff()
	item := uuid.New()
	h.store.states[item] = model.ItemCheckStateGone
	if err := h.svc.ItemChanged(context.Background(), item); err != nil {
		t.Fatal(err)
	}
	if len(h.store.calls) != 0 || len(h.store.marks) != 0 {
		t.Fatalf("store calls %v, marks %v; want none", h.store.calls, h.store.marks)
	}
}

func TestItemCheck_CommentChanged(t *testing.T) {
	h := newICHarness(t)
	item, comment := uuid.New(), uuid.New()
	h.store.states[item] = model.ItemCheckStateOpen
	h.store.comments[comment] = item
	if err := h.svc.CommentChanged(context.Background(), comment); err != nil {
		t.Fatal(err)
	}
	if len(h.store.marks) != 1 || h.store.marks[0].ids[0] != item {
		t.Fatalf("marks = %+v", h.store.marks)
	}
	if err := h.svc.CommentChanged(context.Background(), uuid.New()); err != nil {
		t.Fatalf("an unknown comment returned %v, want nil", err)
	}
	h.switchOff()
	h.store.marks = nil
	if err := h.svc.CommentChanged(context.Background(), comment); err != nil || len(h.store.marks) != 0 {
		t.Fatalf("switched off: err %v, marks %v", err, h.store.marks)
	}
}

func TestItemCheck_EmbeddingsRebuilt(t *testing.T) {
	ctx := context.Background()

	t.Run("switch off: no store call", func(t *testing.T) {
		h := newICHarness(t)
		h.switchOff()
		if err := h.svc.EmbeddingsRebuilt(ctx); err != nil {
			t.Fatal(err)
		}
		if len(h.store.calls) != 0 || len(h.store.markAll) != 0 {
			t.Fatalf("store calls %v, MarkAllOpenDue %v; want none", h.store.calls, h.store.markAll)
		}
	})

	t.Run("switch on: one MarkAllOpenDue with now", func(t *testing.T) {
		h := newICHarness(t)
		if err := h.svc.EmbeddingsRebuilt(ctx); err != nil {
			t.Fatal(err)
		}
		if len(h.store.markAll) != 1 || !h.store.markAll[0].Equal(icNow) {
			t.Fatalf("MarkAllOpenDue calls = %v, want one at %v", h.store.markAll, icNow)
		}
	})

	t.Run("a store error is returned", func(t *testing.T) {
		h := newICHarness(t)
		boom := errors.New("db down")
		h.store.markAllErr = boom
		if err := h.svc.EmbeddingsRebuilt(ctx); !errors.Is(err, boom) {
			t.Fatalf("EmbeddingsRebuilt = %v, want the store's error", err)
		}
	})
}

func TestItemCheck_MarkDue(t *testing.T) {
	h := newICHarness(t)
	ids := []uuid.UUID{uuid.New(), uuid.New()}
	if err := h.svc.MarkDue(context.Background(), ids); err != nil {
		t.Fatal(err)
	}
	if len(h.store.marks) != 1 || !reflect.DeepEqual(h.store.marks[0].ids, ids) || h.store.marks[0].maxWait != 10*time.Minute {
		t.Fatalf("marks = %+v", h.store.marks)
	}
	h.store.marks = nil
	if err := h.svc.MarkDue(context.Background(), nil); err != nil || len(h.store.marks) != 0 {
		t.Fatalf("empty list: err %v, marks %v", err, h.store.marks)
	}
	h.switchOff()
	if err := h.svc.MarkDue(context.Background(), ids); err != nil || len(h.store.marks) != 0 {
		t.Fatalf("switched off: err %v, marks %v", err, h.store.marks)
	}
}

// --- The pause setting ---

func TestItemChecksPause_ReadAndClear(t *testing.T) {
	ctx := context.Background()
	settings := newMockSystemSettingRepo()
	if p, err := readItemChecksPause(ctx, settings); p != nil || err != nil {
		t.Fatalf("absent: %+v, %v; want nil, nil", p, err)
	}
	if err := clearItemChecksPause(ctx, settings); err != nil {
		t.Fatalf("clearing an absent pause: %v", err)
	}
	want := model.ItemChecksPause{Reason: "billing", Message: "m", Since: icNow, RetryAt: icNow.Add(time.Minute)}
	if err := writeItemChecksPause(ctx, settings, want); err != nil {
		t.Fatal(err)
	}
	if got, err := readItemChecksPause(ctx, settings); err != nil || got == nil || !pauseEqual(*got, want) {
		t.Fatalf("round trip: %+v, %v", got, err)
	}
	if err := clearItemChecksPause(ctx, settings); err != nil {
		t.Fatal(err)
	}
	if got, _ := readItemChecksPause(ctx, settings); got != nil {
		t.Fatalf("after clear: %+v", got)
	}
	settings.settings[model.SettingItemChecksStatus] = &model.SystemSetting{Key: model.SettingItemChecksStatus, Value: json.RawMessage(`"junk"`)}
	if got, err := readItemChecksPause(ctx, settings); got != nil || err != nil {
		t.Fatalf("unparsable: %+v, %v; want nil, nil", got, err)
	}
}

func TestItemChecksEnabled(t *testing.T) {
	ctx := context.Background()
	settings := newMockSystemSettingRepo()
	if itemChecksEnabled(ctx, settings) {
		t.Fatal("absent should be off")
	}
	for raw, want := range map[string]bool{`true`: true, `false`: false, `"yes"`: false} {
		settings.settings[model.SettingFeatureItemChecks] = &model.SystemSetting{Key: model.SettingFeatureItemChecks, Value: json.RawMessage(raw)}
		if got := itemChecksEnabled(ctx, settings); got != want {
			t.Fatalf("%s: got %t", raw, got)
		}
	}
}

// pauseEqual compares two pauses, their times by instant.
func pauseEqual(a, b model.ItemChecksPause) bool {
	return a.Reason == b.Reason && a.Message == b.Message && a.Since.Equal(b.Since) && a.RetryAt.Equal(b.RetryAt)
}
