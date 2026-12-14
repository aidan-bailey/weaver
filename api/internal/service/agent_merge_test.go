package service

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/vcs/gitmirror"
)

type amSet struct {
	ID     uuid.UUID
	At     time.Time
	Commit string
}

// amFakeStore hands over its pending rows in the query's order and drops a
// merged row from them, as the query's merged_at IS NULL does.
type amFakeStore struct {
	pending      []model.PendingMerge
	pendingErr   error
	setErr       error
	attempts     []uuid.UUID // the session of every SetMerged call, failed or not
	endedAfter   time.Time
	pendingCalls int
	sets         []amSet
}

func (f *amFakeStore) PendingMerges(_ context.Context, endedAfter time.Time) ([]model.PendingMerge, error) {
	f.pendingCalls++
	f.endedAfter = endedAfter
	if f.pendingErr != nil {
		return nil, f.pendingErr
	}
	return slices.Clone(f.pending), nil
}

func (f *amFakeStore) SetMerged(_ context.Context, id uuid.UUID, at time.Time, commit string) error {
	f.attempts = append(f.attempts, id)
	if f.setErr != nil {
		return f.setErr
	}
	f.sets = append(f.sets, amSet{ID: id, At: at, Commit: commit})
	f.pending = slices.DeleteFunc(f.pending, func(p model.PendingMerge) bool { return p.SessionID == id })
	return nil
}

type amRead struct {
	Repo  uuid.UUID
	Ref   string
	Since time.Time
}

type amFakeMirror struct {
	missing map[uuid.UUID]bool
	lists   map[uuid.UUID]model.MergeCommitList
	errs    map[uuid.UUID]error
	reads   []amRead
	onRead  func()
}

func (f *amFakeMirror) Exists(repoID uuid.UUID) bool { return !f.missing[repoID] }

func (f *amFakeMirror) MergeCommits(_ context.Context, repoID uuid.UUID, ref string, since time.Time) (model.MergeCommitList, error) {
	f.reads = append(f.reads, amRead{Repo: repoID, Ref: ref, Since: since})
	if f.onRead != nil {
		f.onRead()
	}
	if err := f.errs[repoID]; err != nil {
		return model.MergeCommitList{}, err
	}
	return f.lists[repoID], nil
}

var amT = time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)

func amService(store *amFakeStore, mirror *amFakeMirror) *AgentMergeService {
	svc := NewAgentMergeService(store, mirror)
	svc.now = func() time.Time { return amT.Add(24 * time.Hour) }
	return svc
}

func amPending(repo uuid.UUID, branch string, started time.Time) model.PendingMerge {
	return model.PendingMerge{SessionID: uuid.New(), RepositoryID: repo, Branch: branch, StartedAt: started}
}

func TestAgentMerge_MatchSetsMergedAt(t *testing.T) {
	repo := uuid.New()
	p := amPending(repo, "aidanb/x", amT)
	store := &amFakeStore{pending: []model.PendingMerge{p}}
	mirror := &amFakeMirror{lists: map[uuid.UUID]model.MergeCommitList{
		repo: {Commits: []model.MergeCommit{{Hash: "h1", CommittedAt: amT.Add(time.Hour).In(time.FixedZone("x", 3600)), Subject: "[A-1] Merge branch 'aidanb/x'"}}},
	}}
	if err := amService(store, mirror).Advance(context.Background()); err != nil {
		t.Fatalf("Advance: %v", err)
	}
	want := []amSet{{ID: p.SessionID, At: amT.Add(time.Hour), Commit: "h1"}}
	if !slices.Equal(store.sets, want) {
		t.Fatalf("SetMerged calls = %v, want %v", store.sets, want)
	}
	if store.sets[0].At.Location() != time.UTC {
		t.Errorf("merged_at is in %v, want UTC", store.sets[0].At.Location())
	}
	if len(mirror.reads) != 1 || mirror.reads[0] != (amRead{Repo: repo, Ref: "", Since: amT}) {
		t.Errorf("reads = %v, want one on the default branch since %v", mirror.reads, amT)
	}
}

func TestAgentMerge_OneReadPerRepository(t *testing.T) {
	r1, r2 := uuid.New(), uuid.New()
	store := &amFakeStore{pending: []model.PendingMerge{
		amPending(r1, "a", amT),
		amPending(r1, "b", amT.Add(time.Hour)),
		amPending(r1, "c", amT.Add(2*time.Hour)),
		amPending(r2, "d", amT.Add(3*time.Hour)),
	}}
	mirror := &amFakeMirror{}
	if err := amService(store, mirror).Advance(context.Background()); err != nil {
		t.Fatalf("Advance: %v", err)
	}
	want := []amRead{{Repo: r1, Since: amT}, {Repo: r2, Since: amT.Add(3 * time.Hour)}}
	if !slices.Equal(mirror.reads, want) {
		t.Fatalf("reads = %v, want %v", mirror.reads, want)
	}
}

func TestAgentMerge_SubjectMustNameTheBranchInQuotes(t *testing.T) {
	repo := uuid.New()
	store := &amFakeStore{pending: []model.PendingMerge{amPending(repo, "aidanb/x", amT)}}
	mirror := &amFakeMirror{lists: map[uuid.UUID]model.MergeCommitList{repo: {Commits: []model.MergeCommit{
		{Hash: "h1", CommittedAt: amT.Add(time.Hour), Subject: "Merge branch 'main' into aidanb/x"},
		{Hash: "h2", CommittedAt: amT.Add(time.Hour), Subject: "Merge branch 'aidanb/x-2'"},
		{Hash: "h3", CommittedAt: amT.Add(time.Hour), Subject: "Merge branch aidanb/x"},
	}}}}
	if err := amService(store, mirror).Advance(context.Background()); err != nil {
		t.Fatalf("Advance: %v", err)
	}
	if len(store.sets) != 0 {
		t.Fatalf("SetMerged calls = %v, want none", store.sets)
	}
}

func TestAgentMerge_MergeBeforeSessionBeganSetsNothing(t *testing.T) {
	repo := uuid.New()
	store := &amFakeStore{pending: []model.PendingMerge{amPending(repo, "aidanb/x", amT)}}
	mirror := &amFakeMirror{lists: map[uuid.UUID]model.MergeCommitList{repo: {Commits: []model.MergeCommit{
		{Hash: "h1", CommittedAt: amT, Subject: "Merge branch 'aidanb/x'"},
		{Hash: "h2", CommittedAt: amT.Add(-time.Minute), Subject: "Merge branch 'aidanb/x'"},
	}}}}
	if err := amService(store, mirror).Advance(context.Background()); err != nil {
		t.Fatalf("Advance: %v", err)
	}
	if len(store.sets) != 0 {
		t.Fatalf("SetMerged calls = %v, want none", store.sets)
	}
}

func TestAgentMerge_NoMirrorSetsNothing(t *testing.T) {
	repo := uuid.New()
	store := &amFakeStore{pending: []model.PendingMerge{amPending(repo, "aidanb/x", amT)}}
	mirror := &amFakeMirror{missing: map[uuid.UUID]bool{repo: true}, lists: map[uuid.UUID]model.MergeCommitList{repo: {Commits: []model.MergeCommit{
		{Hash: "h1", CommittedAt: amT.Add(time.Hour), Subject: "Merge branch 'aidanb/x'"},
	}}}}
	if err := amService(store, mirror).Advance(context.Background()); err != nil {
		t.Fatalf("Advance: %v", err)
	}
	if len(mirror.reads) != 0 || len(store.sets) != 0 {
		t.Fatalf("reads = %v, sets = %v, want neither", mirror.reads, store.sets)
	}
}

func TestAgentMerge_MirrorGoneMidRunIsQuiet(t *testing.T) {
	for _, e := range []error{gitmirror.ErrMirrorMissing, gitmirror.ErrRefNotFound} {
		repo := uuid.New()
		store := &amFakeStore{pending: []model.PendingMerge{amPending(repo, "aidanb/x", amT)}}
		mirror := &amFakeMirror{errs: map[uuid.UUID]error{repo: e}}
		if err := amService(store, mirror).Advance(context.Background()); err != nil {
			t.Fatalf("Advance with %v: %v", e, err)
		}
		if len(store.sets) != 0 {
			t.Errorf("with %v: SetMerged calls = %v, want none", e, store.sets)
		}
	}
}

func TestAgentMerge_WindowIs30Days(t *testing.T) {
	store := &amFakeStore{}
	svc := amService(store, &amFakeMirror{})
	if err := svc.Advance(context.Background()); err != nil {
		t.Fatalf("Advance: %v", err)
	}
	want := svc.now().Add(-30 * 24 * time.Hour)
	if !store.endedAfter.Equal(want) {
		t.Fatalf("endedAfter = %v, want %v", store.endedAfter, want)
	}
}

func TestAgentMerge_KeepsFirstMergeAndRerunWritesNothing(t *testing.T) {
	repo := uuid.New()
	p := amPending(repo, "aidanb/x", amT)
	store := &amFakeStore{pending: []model.PendingMerge{p}}
	mirror := &amFakeMirror{lists: map[uuid.UUID]model.MergeCommitList{repo: {Commits: []model.MergeCommit{
		{Hash: "late", CommittedAt: amT.Add(3 * time.Hour), Subject: "Merge branch 'aidanb/x'"},
		{Hash: "early", CommittedAt: amT.Add(time.Hour), Subject: "Merge branch 'aidanb/x'"},
	}}}}
	svc := amService(store, mirror)
	for range 2 {
		if err := svc.Advance(context.Background()); err != nil {
			t.Fatalf("Advance: %v", err)
		}
	}
	want := []amSet{{ID: p.SessionID, At: amT.Add(time.Hour), Commit: "early"}}
	if !slices.Equal(store.sets, want) {
		t.Fatalf("SetMerged calls = %v, want %v", store.sets, want)
	}
}

func TestAgentMerge_OneRepositoryFailingKeepsTheOthers(t *testing.T) {
	r1, r2 := uuid.New(), uuid.New()
	p2 := amPending(r2, "aidanb/x", amT)
	store := &amFakeStore{pending: []model.PendingMerge{amPending(r1, "aidanb/y", amT), p2}}
	mirror := &amFakeMirror{
		errs: map[uuid.UUID]error{r1: errors.New("git exploded")},
		lists: map[uuid.UUID]model.MergeCommitList{r2: {Commits: []model.MergeCommit{
			{Hash: "h2", CommittedAt: amT.Add(time.Hour), Subject: "Merge branch 'aidanb/x'"},
		}}},
	}
	if err := amService(store, mirror).Advance(context.Background()); err != nil {
		t.Fatalf("Advance: %v", err)
	}
	if len(mirror.reads) != 2 {
		t.Errorf("reads = %v, want both repositories read", mirror.reads)
	}
	want := []amSet{{ID: p2.SessionID, At: amT.Add(time.Hour), Commit: "h2"}}
	if !slices.Equal(store.sets, want) {
		t.Fatalf("SetMerged calls = %v, want %v", store.sets, want)
	}
}

func TestAgentMerge_SetMergedErrorKeepsTheLoopGoing(t *testing.T) {
	repo := uuid.New()
	pa, pb := amPending(repo, "a", amT), amPending(repo, "b", amT)
	store := &amFakeStore{setErr: errors.New("db down"), pending: []model.PendingMerge{pa, pb}}
	mirror := &amFakeMirror{lists: map[uuid.UUID]model.MergeCommitList{repo: {Commits: []model.MergeCommit{
		{Hash: "hb", CommittedAt: amT.Add(2 * time.Hour), Subject: "Merge branch 'b'"},
		{Hash: "ha", CommittedAt: amT.Add(time.Hour), Subject: "Merge branch 'a'"},
	}}}}
	if err := amService(store, mirror).Advance(context.Background()); err != nil {
		t.Fatalf("Advance: %v", err)
	}
	if want := []uuid.UUID{pa.SessionID, pb.SessionID}; !slices.Equal(store.attempts, want) {
		t.Fatalf("SetMerged attempts = %v, want both sessions tried, in order: %v", store.attempts, want)
	}
}

func TestAgentMerge_TruncatedListStillMatchesWhatWasRead(t *testing.T) {
	repo := uuid.New()
	p := amPending(repo, "aidanb/x", amT)
	store := &amFakeStore{pending: []model.PendingMerge{p}}
	mirror := &amFakeMirror{lists: map[uuid.UUID]model.MergeCommitList{repo: {Truncated: true, Commits: []model.MergeCommit{
		{Hash: "h1", CommittedAt: amT.Add(time.Hour), Subject: "Merge branch 'aidanb/x'"},
	}}}}
	if err := amService(store, mirror).Advance(context.Background()); err != nil {
		t.Fatalf("Advance: %v", err)
	}
	if len(store.sets) != 1 || store.sets[0].Commit != "h1" {
		t.Fatalf("SetMerged calls = %v, want one for h1", store.sets)
	}
}

func TestAgentMerge_StopsAtBudget(t *testing.T) {
	r1, r2 := uuid.New(), uuid.New()
	store := &amFakeStore{pending: []model.PendingMerge{amPending(r1, "a", amT), amPending(r2, "b", amT)}}
	mirror := &amFakeMirror{}
	svc := amService(store, mirror)
	clock := svc.now()
	svc.now = func() time.Time { return clock }
	mirror.onRead = func() { clock = clock.Add(agentMergeBudget) }
	if err := svc.Advance(context.Background()); err != nil {
		t.Fatalf("Advance: %v", err)
	}
	if len(mirror.reads) != 1 || mirror.reads[0].Repo != r1 {
		t.Fatalf("reads = %v, want only the first repository", mirror.reads)
	}
}

func TestAgentMerge_StopsWhenContextEnds(t *testing.T) {
	store := &amFakeStore{pending: []model.PendingMerge{amPending(uuid.New(), "a", amT)}}
	mirror := &amFakeMirror{}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := amService(store, mirror).Advance(ctx); err != nil {
		t.Fatalf("Advance: %v", err)
	}
	if len(mirror.reads) != 0 {
		t.Fatalf("reads = %v, want none", mirror.reads)
	}
}

func TestAgentMerge_PendingListErrorReturned(t *testing.T) {
	boom := errors.New("db down")
	err := amService(&amFakeStore{pendingErr: boom}, &amFakeMirror{}).Advance(context.Background())
	if !errors.Is(err, boom) {
		t.Fatalf("Advance = %v, want an error wrapping %v", err, boom)
	}
}

func TestNewAgentMergeService_ClockIsUTCNow(t *testing.T) {
	got := NewAgentMergeService(&amFakeStore{}, &amFakeMirror{}).now()
	if got.Location() != time.UTC || time.Since(got) > time.Minute {
		t.Fatalf("now() = %v, want the current time in UTC", got)
	}
}
