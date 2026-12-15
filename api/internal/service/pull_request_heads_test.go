package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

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
	heads     []headWrite
	deleted   []deletedWrite
}

func (f *headsFakeStore) OpenForFollow(context.Context) ([]model.PullRequestFollow, error) {
	if f.followErr != nil {
		return nil, f.followErr
	}
	return slices.Clone(f.follow), nil
}

func (f *headsFakeStore) RecordHead(_ context.Context, u model.PullRequestHeadUpdate, ev *model.PullRequestEvent) (bool, error) {
	f.heads = append(f.heads, headWrite{u, ev})
	return true, nil
}

func (f *headsFakeStore) RecordBranchDeleted(_ context.Context, id uuid.UUID, ev *model.PullRequestEvent) (bool, error) {
	f.deleted = append(f.deleted, deletedWrite{id, ev})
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
	store := &headsFakeStore{follow: []model.PullRequestFollow{headsFollow(uuid.New(), "feat", strp("bbb"))}}
	mirror := &headsFakeMirror{tips: map[string]string{"feat": "bbb", "main": "base"}, mergeBase: "mmm"}
	if err := headsService(store, mirror).Advance(context.Background()); err != nil {
		t.Fatalf("Advance: %v", err)
	}
	if len(store.heads) != 0 || len(store.deleted) != 0 {
		t.Errorf("writes = %+v / %+v, want none", store.heads, store.deleted)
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

func TestPullRequestHeads_SkipsMissingMirrorAndErrors(t *testing.T) {
	absent, repo := uuid.New(), uuid.New()
	skipped := headsFollow(absent, "feat", strp("aaa"))
	broken := headsFollow(repo, "broken", strp("aaa"))
	busy := headsFollow(repo, "busy", strp("aaa"))
	fine := headsFollow(repo, "fine", strp("aaa"))
	store := &headsFakeStore{follow: []model.PullRequestFollow{skipped, broken, busy, fine}}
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
