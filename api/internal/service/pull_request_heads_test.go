package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/vcs/gitmirror"
)

type headWrite struct {
	Update model.PullRequestHeadUpdate
	Event  *model.PullRequestEvent
}

type deletedWrite struct {
	ID    uuid.UUID
	Event *model.PullRequestEvent
}

type headsFakeStore struct {
	follow    []model.PullRequestFollow
	followErr error
	writeErr  error // returned by every write for the pull request failID
	failID    uuid.UUID
	heads     []headWrite
	deleted   []deletedWrite
	cleared   []clearWrite
	filled    []fillWrite
}

type fillWrite struct {
	ID        uuid.UUID
	Head      string
	MergeBase string
}

type clearWrite struct {
	ID   uuid.UUID
	Head string
}

func (f *headsFakeStore) OpenForFollow(context.Context) ([]model.PullRequestFollow, error) {
	if f.followErr != nil {
		return nil, f.followErr
	}
	return slices.Clone(f.follow), nil
}

func (f *headsFakeStore) RecordHead(_ context.Context, u model.PullRequestHeadUpdate, ev *model.PullRequestEvent) (bool, error) {
	f.heads = append(f.heads, headWrite{u, ev})
	if u.ID == f.failID {
		return false, f.writeErr
	}
	return true, nil
}

func (f *headsFakeStore) RecordBranchDeleted(_ context.Context, id uuid.UUID, ev *model.PullRequestEvent) (bool, error) {
	f.deleted = append(f.deleted, deletedWrite{id, ev})
	if id == f.failID {
		return false, f.writeErr
	}
	return true, nil
}

func (f *headsFakeStore) RecordMergeBase(_ context.Context, id uuid.UUID, head, mergeBase string) (bool, error) {
	f.filled = append(f.filled, fillWrite{id, head, mergeBase})
	if id == f.failID {
		return false, f.writeErr
	}
	return true, nil
}

func (f *headsFakeStore) ClearBranchDeleted(_ context.Context, id uuid.UUID, head string) (bool, error) {
	f.cleared = append(f.cleared, clearWrite{id, head})
	if id == f.failID {
		return false, f.writeErr
	}
	return true, nil
}

// headsFakeMirror answers per branch name. A branch without a tip is not
// found. onRead runs on every read; vanishOnMiss makes Exists answer false
// once a read has missed, as a mirror directory removed mid-run does.
type headsFakeMirror struct {
	missing      map[uuid.UUID]bool
	tips         map[string]string
	errs         map[string]error
	mergeBase    string
	reads        []string
	onRead       func()
	vanishOnMiss bool
	vanished     bool
}

func (m *headsFakeMirror) Exists(id uuid.UUID) bool {
	return !m.missing[id] && !m.vanished
}

func (m *headsFakeMirror) Resolve(_ context.Context, _ uuid.UUID, ref string) (model.CodeRef, error) {
	m.reads = append(m.reads, ref)
	if m.onRead != nil {
		m.onRead()
	}
	if err := m.errs[ref]; err != nil {
		return model.CodeRef{}, err
	}
	c, ok := m.tips[ref]
	if !ok {
		if m.vanishOnMiss {
			m.vanished = true
		}
		return model.CodeRef{}, fmt.Errorf("%w: %s", gitmirror.ErrRefNotFound, ref)
	}
	return model.CodeRef{Name: ref, Commit: c}, nil
}

func (m *headsFakeMirror) MergeBase(context.Context, uuid.UUID, string, string) (string, error) {
	return m.mergeBase, nil
}

func headsFollow(repo uuid.UUID, branch string, head *string) model.PullRequestFollow {
	return model.PullRequestFollow{ID: uuid.New(), RepositoryID: repo, HeadBranch: branch, BaseBranch: "main", HeadCommit: head}
}

func headsService(store PullRequestHeadsStore, mirror PullRequestMirror) *PullRequestHeadsService {
	return NewPullRequestHeadsService(store, mirror)
}

func TestPullRequestHeads_RecordsMovedTip(t *testing.T) {
	repo := uuid.New()
	pr := headsFollow(repo, "feat", strp("aaa"))
	store := &headsFakeStore{follow: []model.PullRequestFollow{pr}}
	mirror := &headsFakeMirror{tips: map[string]string{"feat": "bbb", "main": "base"}, mergeBase: "mmm"}
	if err := headsService(store, mirror).Advance(context.Background()); err != nil {
		t.Fatalf("Advance: %v", err)
	}
	if len(store.heads) != 1 {
		t.Fatalf("RecordHead calls = %d, want 1", len(store.heads))
	}
	w := store.heads[0]
	u := w.Update
	if u.ID != pr.ID || u.From == nil || *u.From != "aaa" || u.To != "bbb" || u.MergeBase == nil || *u.MergeBase != "mmm" {
		t.Errorf("update = %+v, want aaa -> bbb with merge base mmm", u)
	}
	ev := w.Event
	if ev == nil || ev.EventType != model.PullRequestEventPushed || ev.ActorID != nil || ev.PullRequestID != pr.ID || ev.ID == uuid.Nil {
		t.Fatalf("event = %+v, want a pushed event by no actor with an ID", ev)
	}
	if ev.Metadata["from"] != "aaa" || ev.Metadata["to"] != "bbb" || len(ev.Metadata) != 2 {
		t.Errorf("metadata = %v, want {from: aaa, to: bbb}", ev.Metadata)
	}
	if len(store.deleted) != 0 {
		t.Errorf("RecordBranchDeleted calls = %d, want none", len(store.deleted))
	}
}

func TestPullRequestHeads_FirstSightFillsHead(t *testing.T) {
	store := &headsFakeStore{follow: []model.PullRequestFollow{headsFollow(uuid.New(), "feat", nil)}}
	mirror := &headsFakeMirror{tips: map[string]string{"feat": "bbb", "main": "base"}, mergeBase: "mmm"}
	if err := headsService(store, mirror).Advance(context.Background()); err != nil {
		t.Fatalf("Advance: %v", err)
	}
	if len(store.heads) != 1 || store.heads[0].Update.From != nil || store.heads[0].Update.To != "bbb" {
		t.Fatalf("heads = %+v, want one write from nil to bbb", store.heads)
	}
	if v, ok := store.heads[0].Event.Metadata["from"]; !ok || v != nil {
		t.Errorf("metadata = %v, want from: null", store.heads[0].Event.Metadata)
	}
}

func TestPullRequestHeads_UnchangedTipWritesNothing(t *testing.T) {
	pr := headsFollow(uuid.New(), "feat", strp("bbb"))
	pr.MergeBase = strp("old")
	store := &headsFakeStore{follow: []model.PullRequestFollow{pr}}
	mirror := &headsFakeMirror{tips: map[string]string{"feat": "bbb", "main": "base"}, mergeBase: "mmm"}
	if err := headsService(store, mirror).Advance(context.Background()); err != nil {
		t.Fatalf("Advance: %v", err)
	}
	if len(store.heads) != 0 || len(store.deleted) != 0 || len(store.filled) != 0 {
		t.Errorf("writes = %+v / %+v / %+v, want none", store.heads, store.deleted, store.filled)
	}
}

// A pull request whose base was missing when its head was stored has no merge
// base; once the base is there, the worker fills it even though the head has
// not moved, with no event, so a later close shows the diff.
func TestPullRequestHeads_UnchangedTipFillsMissingMergeBase(t *testing.T) {
	pr := headsFollow(uuid.New(), "feat", strp("bbb"))
	store := &headsFakeStore{follow: []model.PullRequestFollow{pr}}
	mirror := &headsFakeMirror{tips: map[string]string{"feat": "bbb", "main": "base"}, mergeBase: "mmm"}
	if err := headsService(store, mirror).Advance(context.Background()); err != nil {
		t.Fatalf("Advance: %v", err)
	}
	if len(store.filled) != 1 || store.filled[0] != (fillWrite{pr.ID, "bbb", "mmm"}) {
		t.Errorf("filled = %+v, want merge base mmm stored against head bbb", store.filled)
	}
	if len(store.heads) != 0 || len(store.deleted) != 0 || len(store.cleared) != 0 {
		t.Errorf("writes = %+v / %+v / %+v, want only the fill", store.heads, store.deleted, store.cleared)
	}
}

// The merge-base guard: a head already on the base (or a base still missing)
// reports no merge base, and nothing is filled.
func TestPullRequestHeads_UnchangedTipFillsNoGuardedMergeBase(t *testing.T) {
	for name, mirror := range map[string]*headsFakeMirror{
		"on the base":  {tips: map[string]string{"feat": "bbb", "main": "base"}, mergeBase: "bbb"},
		"base missing": {tips: map[string]string{"feat": "bbb"}, mergeBase: "mmm"},
	} {
		t.Run(name, func(t *testing.T) {
			store := &headsFakeStore{follow: []model.PullRequestFollow{headsFollow(uuid.New(), "feat", strp("bbb"))}}
			if err := headsService(store, mirror).Advance(context.Background()); err != nil {
				t.Fatalf("Advance: %v", err)
			}
			if len(store.filled) != 0 || len(store.heads) != 0 {
				t.Errorf("writes = %+v / %+v, want none", store.filled, store.heads)
			}
		})
	}
}

// A deleted branch pushed again at its stored head clears the mark and fills a
// missing merge base in the same pass.
func TestPullRequestHeads_RepushedAtStoredHeadClearsMarkAndFillsMergeBase(t *testing.T) {
	at := time.Now()
	pr := headsFollow(uuid.New(), "feat", strp("bbb"))
	pr.BranchDeletedAt = &at
	store := &headsFakeStore{follow: []model.PullRequestFollow{pr}}
	mirror := &headsFakeMirror{tips: map[string]string{"feat": "bbb", "main": "base"}, mergeBase: "mmm"}
	if err := headsService(store, mirror).Advance(context.Background()); err != nil {
		t.Fatalf("Advance: %v", err)
	}
	if len(store.cleared) != 1 || len(store.filled) != 1 || store.filled[0].MergeBase != "mmm" {
		t.Errorf("cleared = %+v, filled = %+v; want one of each", store.cleared, store.filled)
	}
}

// A tip already on the base branch (merged) has no merge base to report, and
// the stored one is kept.
func TestPullRequestHeads_MergedTipKeepsMergeBase(t *testing.T) {
	store := &headsFakeStore{follow: []model.PullRequestFollow{headsFollow(uuid.New(), "feat", strp("aaa"))}}
	mirror := &headsFakeMirror{tips: map[string]string{"feat": "bbb", "main": "base"}, mergeBase: "bbb"}
	if err := headsService(store, mirror).Advance(context.Background()); err != nil {
		t.Fatalf("Advance: %v", err)
	}
	if len(store.heads) != 1 || store.heads[0].Update.MergeBase != nil || store.heads[0].Update.To != "bbb" {
		t.Fatalf("heads = %+v, want one write to bbb with no merge base", store.heads)
	}
}

func TestPullRequestHeads_BranchDeletedOnce(t *testing.T) {
	repo := uuid.New()
	at := time.Now()
	fresh := headsFollow(repo, "gone", strp("aaa"))
	already := headsFollow(repo, "gone-before", strp("aaa"))
	already.BranchDeletedAt = &at
	neverPushed := headsFollow(repo, "never", nil)
	store := &headsFakeStore{follow: []model.PullRequestFollow{fresh, already, neverPushed}}
	mirror := &headsFakeMirror{tips: map[string]string{"main": "base"}}
	if err := headsService(store, mirror).Advance(context.Background()); err != nil {
		t.Fatalf("Advance: %v", err)
	}
	if len(store.deleted) != 1 || store.deleted[0].ID != fresh.ID {
		t.Fatalf("deleted = %+v, want only the pull request whose pushed branch vanished", store.deleted)
	}
	ev := store.deleted[0].Event
	if ev == nil || ev.EventType != model.PullRequestEventBranchDeleted || ev.ActorID != nil || ev.PullRequestID != fresh.ID || ev.ID == uuid.Nil {
		t.Errorf("event = %+v, want a branch_deleted event by no actor", ev)
	}
	if len(store.heads) != 0 {
		t.Errorf("heads = %+v, want none", store.heads)
	}
}

// The busy pull request comes last: a busy mirror ends its repository's run
// (TestPullRequestHeads_BusyMirrorSkipsRepository), while another error only
// costs the one pull request.
func TestPullRequestHeads_SkipsMissingMirrorAndErrors(t *testing.T) {
	absent, repo := uuid.New(), uuid.New()
	skipped := headsFollow(absent, "feat", strp("aaa"))
	broken := headsFollow(repo, "broken", strp("aaa"))
	busy := headsFollow(repo, "busy", strp("aaa"))
	fine := headsFollow(repo, "fine", strp("aaa"))
	store := &headsFakeStore{follow: []model.PullRequestFollow{skipped, broken, fine, busy}}
	mirror := &headsFakeMirror{
		missing: map[uuid.UUID]bool{absent: true},
		tips:    map[string]string{"fine": "bbb", "main": "base"},
		errs:    map[string]error{"broken": errors.New("boom"), "busy": gitmirror.ErrBusy},
	}
	if err := headsService(store, mirror).Advance(context.Background()); err != nil {
		t.Fatalf("Advance: %v", err)
	}
	if slices.Contains(mirror.reads, "feat") {
		t.Errorf("reads = %v, want the missing mirror never read", mirror.reads)
	}
	if len(store.heads) != 1 || store.heads[0].Update.ID != fine.ID || len(store.deleted) != 0 {
		t.Errorf("heads = %+v, deleted = %+v, want only the healthy pull request written", store.heads, store.deleted)
	}
}

func TestPullRequestHeads_NilMirrorDoesNothing(t *testing.T) {
	store := &headsFakeStore{follow: []model.PullRequestFollow{headsFollow(uuid.New(), "feat", strp("aaa"))}}
	if err := headsService(store, nil).Advance(context.Background()); err != nil {
		t.Fatalf("Advance: %v", err)
	}
	if len(store.heads) != 0 || len(store.deleted) != 0 {
		t.Errorf("writes = %+v / %+v, want none", store.heads, store.deleted)
	}
}

// A mirror directory that vanishes mid-run is not a deleted branch.
func TestPullRequestHeads_MirrorVanishingIsNotBranchDeleted(t *testing.T) {
	repo := uuid.New()
	a := headsFollow(repo, "a", strp("aaa"))
	b := headsFollow(repo, "b", strp("aaa"))
	store := &headsFakeStore{follow: []model.PullRequestFollow{a, b}}
	mirror := &headsFakeMirror{tips: map[string]string{"main": "base"}, vanishOnMiss: true}
	if err := headsService(store, mirror).Advance(context.Background()); err != nil {
		t.Fatalf("Advance: %v", err)
	}
	if len(store.deleted) != 0 || len(store.heads) != 0 {
		t.Errorf("writes = %+v / %+v, want none", store.heads, store.deleted)
	}
	if len(mirror.reads) != 1 {
		t.Errorf("reads = %v, want the repository's run to stop after the first miss", mirror.reads)
	}
}

func TestPullRequestHeads_StopsAtBudget(t *testing.T) {
	r1, r2 := uuid.New(), uuid.New()
	store := &headsFakeStore{follow: []model.PullRequestFollow{headsFollow(r1, "one", nil), headsFollow(r2, "two", nil)}}
	mirror := &headsFakeMirror{tips: map[string]string{"one": "x", "two": "y", "main": "base"}}
	svc := headsService(store, mirror)
	clock := svc.now()
	svc.now = func() time.Time { return clock }
	mirror.onRead = func() { clock = clock.Add(pullRequestHeadsBudget) }
	if err := svc.Advance(context.Background()); err != nil {
		t.Fatalf("Advance: %v", err)
	}
	if slices.Contains(mirror.reads, "two") || !slices.Contains(mirror.reads, "one") {
		t.Fatalf("reads = %v, want only the first repository", mirror.reads)
	}
}

func TestPullRequestHeads_StopsWhenContextEnds(t *testing.T) {
	store := &headsFakeStore{follow: []model.PullRequestFollow{headsFollow(uuid.New(), "feat", nil)}}
	mirror := &headsFakeMirror{tips: map[string]string{"feat": "x"}}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := headsService(store, mirror).Advance(ctx); err != nil {
		t.Fatalf("Advance: %v", err)
	}
	if len(mirror.reads) != 0 {
		t.Errorf("reads = %v, want none", mirror.reads)
	}
}

func TestPullRequestHeads_ListErrorReturned(t *testing.T) {
	boom := errors.New("db down")
	err := headsService(&headsFakeStore{followErr: boom}, &headsFakeMirror{}).Advance(context.Background())
	if !errors.Is(err, boom) {
		t.Fatalf("Advance = %v, want an error wrapping %v", err, boom)
	}
}

// A busy or timed-out mirror ends the repository's run: its other pull
// requests would only wait out the same timeout. The next repository is read.
func TestPullRequestHeads_BusyMirrorSkipsRepository(t *testing.T) {
	r1, r2 := uuid.New(), uuid.New()
	for name, cause := range map[string]error{"busy": gitmirror.ErrBusy, "timeout": gitmirror.ErrTimeout} {
		t.Run(name, func(t *testing.T) {
			second := headsFollow(r2, "c1", strp("aaa"))
			store := &headsFakeStore{follow: []model.PullRequestFollow{
				headsFollow(r1, "b1", strp("aaa")), headsFollow(r1, "b2", strp("aaa")), second,
			}}
			mirror := &headsFakeMirror{
				tips: map[string]string{"c1": "ccc", "main": "base"},
				errs: map[string]error{"b1": cause},
			}
			if err := headsService(store, mirror).Advance(context.Background()); err != nil {
				t.Fatalf("Advance: %v", err)
			}
			if slices.Contains(mirror.reads, "b2") || !slices.Contains(mirror.reads, "b1") || !slices.Contains(mirror.reads, "c1") {
				t.Errorf("reads = %v, want b1 read, b2 never read, c1 read", mirror.reads)
			}
			if len(store.heads) != 1 || store.heads[0].Update.ID != second.ID {
				t.Errorf("heads = %+v, want only the second repository's pull request written", store.heads)
			}
		})
	}
}

func TestPullRequestHeads_StopsAtBudgetWithinRepository(t *testing.T) {
	repo := uuid.New()
	store := &headsFakeStore{follow: []model.PullRequestFollow{headsFollow(repo, "one", nil), headsFollow(repo, "two", nil)}}
	mirror := &headsFakeMirror{tips: map[string]string{"one": "x", "two": "y", "main": "base"}}
	svc := headsService(store, mirror)
	clock := svc.now()
	svc.now = func() time.Time { return clock }
	mirror.onRead = func() { clock = clock.Add(pullRequestHeadsBudget) }
	if err := svc.Advance(context.Background()); err != nil {
		t.Fatalf("Advance: %v", err)
	}
	if !slices.Contains(mirror.reads, "one") || slices.Contains(mirror.reads, "two") {
		t.Errorf("reads = %v, want the first pull request read and the second not", mirror.reads)
	}
}

// A branch deleted and pushed again at the commit stored before keeps its head;
// only the mark is stale, and no pushed event is due.
func TestPullRequestHeads_RepushedAtStoredHeadClearsMark(t *testing.T) {
	at := time.Now()
	pr := headsFollow(uuid.New(), "feat", strp("bbb"))
	pr.BranchDeletedAt = &at
	pr.MergeBase = strp("old")
	store := &headsFakeStore{follow: []model.PullRequestFollow{pr}}
	mirror := &headsFakeMirror{tips: map[string]string{"feat": "bbb", "main": "base"}, mergeBase: "mmm"}
	if err := headsService(store, mirror).Advance(context.Background()); err != nil {
		t.Fatalf("Advance: %v", err)
	}
	if len(store.cleared) != 1 || store.cleared[0].ID != pr.ID || store.cleared[0].Head != "bbb" {
		t.Errorf("cleared = %+v, want the mark cleared against head bbb", store.cleared)
	}
	if len(store.heads) != 0 || len(store.deleted) != 0 || len(store.filled) != 0 {
		t.Errorf("writes = %+v / %+v / %+v, want none besides the clear", store.heads, store.deleted, store.filled)
	}
}

// A store write that fails is logged and the run goes on with the next pull request.
func TestPullRequestHeads_WriteFailureIsLoggedAndSkipped(t *testing.T) {
	at := time.Now()
	repo := uuid.New()
	moved := headsFollow(repo, "moved", strp("aaa"))
	gone := headsFollow(repo, "gone", strp("aaa"))
	repushed := headsFollow(repo, "repushed", strp("aaa"))
	repushed.BranchDeletedAt = &at
	unfilled := headsFollow(repo, "unfilled", strp("aaa"))
	next := headsFollow(repo, "next", strp("aaa"))
	for name, failing := range map[string]model.PullRequestFollow{"head": moved, "branch deleted": gone, "clear": repushed, "fill": unfilled} {
		t.Run(name, func(t *testing.T) {
			store := &headsFakeStore{
				follow:   []model.PullRequestFollow{failing, next},
				failID:   failing.ID,
				writeErr: errors.New("db down"),
			}
			mirror := &headsFakeMirror{
				tips:      map[string]string{"moved": "bbb", "repushed": "aaa", "unfilled": "aaa", "next": "ccc", "main": "base"},
				mergeBase: "mmm",
			}
			var buf bytes.Buffer
			ctx := zerolog.New(&buf).WithContext(context.Background())
			if err := headsService(store, mirror).Advance(ctx); err != nil {
				t.Fatalf("Advance: %v", err)
			}
			if !strings.Contains(buf.String(), "db down") || !strings.Contains(buf.String(), failing.ID.String()) {
				t.Errorf("log = %q, want the failed write logged with the pull request", buf.String())
			}
			if len(store.heads) == 0 || store.heads[len(store.heads)-1].Update.ID != next.ID {
				t.Errorf("heads = %+v, want the next pull request still written", store.heads)
			}
		})
	}
}

// A recorded head move asks the worker's repository.pulls task to read the
// repository at once, so the new head reaches GitHub without waiting a whole
// interval: one request per run, naming each repository with a move once. An
// unchanged head, or a move whose write failed, requests none, and a failed
// request is logged.
func TestPullRequestHeads_NewHeadRequestsAPullSync(t *testing.T) {
	movedRepo, stillRepo, failedRepo := uuid.New(), uuid.New(), uuid.New()
	moved := headsFollow(movedRepo, "moved", strp("aaa"))
	movedToo := headsFollow(movedRepo, "moved-too", nil)
	still := headsFollow(stillRepo, "still", strp("aaa"))
	still.MergeBase = strp("mmm")
	failed := headsFollow(failedRepo, "failed", strp("aaa"))
	mirror := func() *headsFakeMirror {
		return &headsFakeMirror{
			tips:      map[string]string{"moved": "bbb", "moved-too": "ccc", "still": "aaa", "failed": "ddd", "main": "base"},
			mergeBase: "mmm",
		}
	}
	store := &headsFakeStore{
		follow:   []model.PullRequestFollow{moved, movedToo, still, failed},
		failID:   failed.ID,
		writeErr: errors.New("db down"),
	}
	pulls := &prPullSync{}
	svc := headsService(store, mirror())
	svc.SetPullSync(pulls)
	if err := svc.Advance(context.Background()); err != nil {
		t.Fatalf("Advance: %v", err)
	}
	if !slices.Equal(pulls.minAges, []time.Duration{0}) || len(pulls.repoIDs) != 1 || !slices.Equal(pulls.repoIDs[0], []uuid.UUID{movedRepo}) {
		t.Errorf("pull sync requests = %v (min ages %v), want one for %v at min age 0", pulls.repoIDs, pulls.minAges, movedRepo)
	}

	t.Run("nothing moved requests none", func(t *testing.T) {
		pulls := &prPullSync{}
		svc := headsService(&headsFakeStore{follow: []model.PullRequestFollow{still}}, mirror())
		svc.SetPullSync(pulls)
		if err := svc.Advance(context.Background()); err != nil {
			t.Fatalf("Advance: %v", err)
		}
		if len(pulls.repoIDs) != 0 {
			t.Errorf("pull sync requests = %v, want none", pulls.repoIDs)
		}
	})

	t.Run("a failed request is logged", func(t *testing.T) {
		pulls := &prPullSync{err: errors.New("pull sync down")}
		svc := headsService(&headsFakeStore{follow: []model.PullRequestFollow{moved}}, mirror())
		svc.SetPullSync(pulls)
		var buf bytes.Buffer
		ctx := zerolog.New(&buf).WithContext(context.Background())
		if err := svc.Advance(ctx); err != nil {
			t.Fatalf("Advance: %v, want the failed request only logged", err)
		}
		if !strings.Contains(buf.String(), "pull sync down") {
			t.Errorf("log = %q, want the failed request logged", buf.String())
		}
	})
}
