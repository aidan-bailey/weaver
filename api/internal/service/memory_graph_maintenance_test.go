package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/graphiti"
	"github.com/aidan-bailey/weaver/internal/model"
)

func tombstoneFixture() (repo, file uuid.UUID, tomb model.MemoryGraphPending, store *mockMemoryGraphStore) {
	repo, file = vid(200), vid(100)
	tomb = model.MemoryGraphPending{VersionID: vid(9), FileID: file, Version: 3, Deleted: true}
	store = pendingStore(map[uuid.UUID][]model.MemoryGraphPending{repo: {tomb}}, repo)
	store.before = []model.MemoryEpisodeRef{
		{EpisodeID: "E1", VersionID: vid(1), FileID: file},
		{EpisodeID: "E2", VersionID: vid(2), FileID: file},
	}
	return repo, file, tomb, store
}

func TestProcessTombstone_RemovesOlderEpisodesThenApplies(t *testing.T) {
	repo, _, tomb, store := tombstoneFixture()
	g := healthyGraphiti()
	progress, err := newMemoryGraphTest(store, g).processTombstone(context.Background(), repo, 7, tomb)
	if err != nil || !progress {
		t.Fatalf("processTombstone = %v, %v, want progress and no error", progress, err)
	}
	if len(g.removed) != 2 || g.removed[0] != "E1" || g.removed[1] != "E2" {
		t.Errorf("removed = %v, want [E1 E2] in order", g.removed)
	}
	if len(store.removals) != 1 {
		t.Fatalf("removals = %+v, want one ApplyRemoval", store.removals)
	}
	a := store.removals[0]
	if a.RepoID != repo || a.Generation != 7 || a.TombstoneID != tomb.VersionID ||
		len(a.RemovedVersionIDs) != 2 || a.RemovedVersionIDs[0] != vid(1) || a.RemovedVersionIDs[1] != vid(2) {
		t.Errorf("removal = %+v, want repo, generation 7, the tombstone and [v1 v2]", a)
	}
}

func TestProcessTombstone_NoEarlierEpisodesStillApplies(t *testing.T) {
	repo, _, tomb, store := tombstoneFixture()
	store.before = nil
	progress, err := newMemoryGraphTest(store, healthyGraphiti()).processTombstone(context.Background(), repo, 1, tomb)
	if err != nil || !progress || len(store.removals) != 1 || len(store.removals[0].RemovedVersionIDs) != 0 {
		t.Errorf("processTombstone = %v, %v, removals = %+v, want an ApplyRemoval with nothing removed", progress, err, store.removals)
	}
}

func TestProcessTombstone_NotFoundCountsAsRemoved(t *testing.T) {
	repo, _, tomb, store := tombstoneFixture()
	g := healthyGraphiti()
	g.removeErr = map[string]error{"E1": graphiti.ErrEpisodeNotFound}
	progress, err := newMemoryGraphTest(store, g).processTombstone(context.Background(), repo, 1, tomb)
	if err != nil || !progress {
		t.Fatalf("processTombstone = %v, %v, want progress and no error", progress, err)
	}
	if len(g.removed) != 2 || len(store.removals) != 1 || len(store.removals[0].RemovedVersionIDs) != 2 {
		t.Errorf("removed = %v, removals = %+v, want both episodes removed and applied", g.removed, store.removals)
	}
}

func TestProcessTombstone_UnavailableRetries(t *testing.T) {
	repo, _, tomb, store := tombstoneFixture()
	g := healthyGraphiti()
	g.removeErr = map[string]error{"E2": graphiti.ErrUnavailable}
	progress, err := newMemoryGraphTest(store, g).processTombstone(context.Background(), repo, 1, tomb)
	if !progress || !errors.Is(err, errOutageRecorded) {
		t.Fatalf("processTombstone = %v, %v, want progress and errOutageRecorded", progress, err)
	}
	if len(store.retries) != 1 || store.retries[0].versionID != tomb.VersionID || store.retries[0].attempts != 1 {
		t.Errorf("retries = %+v, want MarkRetry on the tombstone", store.retries)
	}
	if len(store.removals) != 0 {
		t.Errorf("ApplyRemoval ran after a failed removal")
	}
}

func TestProcessTombstone_RejectedGivesUpAfterTooManyAttempts(t *testing.T) {
	repo, _, tomb, store := tombstoneFixture()
	tomb.Attempts = 4
	g := healthyGraphiti()
	g.removeErr = map[string]error{"E1": &graphiti.RejectedError{Status: 400, Key: "bad"}}
	progress, err := newMemoryGraphTest(store, g).processTombstone(context.Background(), repo, 1, tomb)
	if err != nil || !progress {
		t.Fatalf("processTombstone = %v, %v, want progress and no error", progress, err)
	}
	if len(store.failed) != 1 || store.failed[0].versionID != tomb.VersionID || len(store.removals) != 0 {
		t.Errorf("failed = %+v, removals = %+v, want MarkFailed on the tombstone only", store.failed, store.removals)
	}
}

func TestProcessTombstone_GenerationChangedDropsResult(t *testing.T) {
	repo, _, tomb, store := tombstoneFixture()
	store.removalErr = model.ErrMemoryGraphGenerationChanged
	progress, err := newMemoryGraphTest(store, healthyGraphiti()).processTombstone(context.Background(), repo, 1, tomb)
	if err != nil || progress {
		t.Errorf("processTombstone = %v, %v, want no progress and no error", progress, err)
	}
}

func TestProcessTombstone_StoreErrors(t *testing.T) {
	repo, _, tomb, store := tombstoneFixture()
	store.removalErr = errors.New("db down")
	progress, err := newMemoryGraphTest(store, healthyGraphiti()).processTombstone(context.Background(), repo, 1, tomb)
	if progress || !errors.Is(err, store.removalErr) {
		t.Errorf("processTombstone = %v, %v, want the store error and no progress", progress, err)
	}
}

func TestHandleRebuilds_DropsGroupThenResets(t *testing.T) {
	r1, r2 := vid(201), vid(202)
	store := &mockMemoryGraphStore{rebuilds: []uuid.UUID{r1, r2}, claimRefus: map[uuid.UUID]bool{r2: true}, gen: 1}
	g := healthyGraphiti()
	if err := newMemoryGraphTest(store, g).handleRebuilds(context.Background()); err != nil {
		t.Fatalf("handleRebuilds: %v", err)
	}
	if len(g.dropped) != 1 || g.dropped[0] != graphiti.GroupID(r1) {
		t.Errorf("dropped = %v, want only %s (r2's claim was refused)", g.dropped, graphiti.GroupID(r1))
	}
	if len(store.resets) != 1 || store.resets[0] != r1 {
		t.Errorf("resets = %v, want [r1]", store.resets)
	}
	// The lease is held across the drop and the reset.
	want := []string{"RebuildRequests", "ClaimRepo", "ResetRepo", "ReleaseRepo", "ClaimRepo"}
	if len(store.calls) != len(want) {
		t.Fatalf("calls = %v, want %v", store.calls, want)
	}
	for i := range want {
		if store.calls[i] != want[i] {
			t.Fatalf("calls = %v, want %v", store.calls, want)
		}
	}
}

func TestHandleRebuilds_DropFailureKeepsRequest(t *testing.T) {
	r1 := vid(201)
	store := &mockMemoryGraphStore{rebuilds: []uuid.UUID{r1}, gen: 1}
	g := healthyGraphiti()
	g.dropErr = graphiti.ErrUnavailable
	if err := newMemoryGraphTest(store, g).handleRebuilds(context.Background()); err != nil {
		t.Errorf("handleRebuilds = %v, want a failed rebuild logged, not returned", err)
	}
	if len(store.resets) != 0 {
		t.Errorf("ResetRepo ran after a failed drop: the request would be lost")
	}
	if len(store.released) != 1 {
		t.Errorf("released = %v, want the lease released", store.released)
	}
}

func TestHandleRebuilds_FailureDoesNotStopOtherRebuilds(t *testing.T) {
	r1, r2 := vid(201), vid(202)
	store := &mockMemoryGraphStore{rebuilds: []uuid.UUID{r1, r2}, gen: 1}
	g := healthyGraphiti()
	g.dropErrFor = map[string]error{graphiti.GroupID(r1): &graphiti.RejectedError{Status: 400, Key: "bad"}}
	if err := newMemoryGraphTest(store, g).handleRebuilds(context.Background()); err != nil {
		t.Fatalf("handleRebuilds: %v", err)
	}
	if len(store.resets) != 1 || store.resets[0] != r2 {
		t.Errorf("resets = %v, want only r2 reset after r1's drop failed", store.resets)
	}
}

func TestIngest_FailingRebuildDoesNotStallOtherRepositories(t *testing.T) {
	a, b := vid(201), vid(202)
	store := pendingStore(map[uuid.UUID][]model.MemoryGraphPending{
		b: {{VersionID: vid(2), FileID: vid(102), Version: 1}},
	}, a, b)
	store.rebuilds = []uuid.UUID{a}
	g := healthyGraphiti()
	g.dropErrFor = map[string]error{graphiti.GroupID(a): graphiti.ErrUnavailable}
	if err := newMemoryGraphTest(store, g).Ingest(context.Background()); err != nil {
		t.Fatalf("Ingest = %v, want a failing rebuild not to fail the tick", err)
	}
	if len(g.ingests) != 1 || g.ingests[0].req.VersionID != vid(2).String() {
		t.Errorf("ingests = %+v, want repository b's version ingested despite a's failed rebuild", g.ingests)
	}
	if len(store.resets) != 0 {
		t.Errorf("resets = %v, want a's request kept", store.resets)
	}
}

func TestIngest_FailingSweepDoesNotStallIngest(t *testing.T) {
	repo := vid(201)
	store := pendingStore(map[uuid.UUID][]model.MemoryGraphPending{
		repo: {{VersionID: vid(1), FileID: vid(101), Version: 1}},
	}, repo)
	g := healthyGraphiti()
	g.listErr = &graphiti.RejectedError{Status: 400, Key: "bad"}
	if err := newMemoryGraphTest(store, g).Ingest(context.Background()); err != nil {
		t.Fatalf("Ingest = %v, want a failing sweep not to fail the tick", err)
	}
	if len(g.ingests) != 1 {
		t.Errorf("ingests = %d, want the version ingested despite the sweep failing", len(g.ingests))
	}
}

func TestSweepOrphans_DropsDeletedAndMissingRepos(t *testing.T) {
	live, deleted, missing := vid(201), vid(202), vid(203)
	store := &mockMemoryGraphStore{live: map[uuid.UUID]bool{live: true}}
	g := healthyGraphiti()
	g.groups = []string{graphiti.GroupID(live), graphiti.GroupID(deleted), "not-a-group", graphiti.GroupID(missing)}
	now := memoryGraphNow
	s := NewMemoryGraphService(MemoryGraphDeps{Store: store, Graph: g, Now: func() time.Time { return now }})

	if err := s.sweepOrphansIfDue(context.Background()); err != nil {
		t.Fatalf("sweepOrphansIfDue: %v", err)
	}
	if len(g.dropped) != 2 || g.dropped[0] != graphiti.GroupID(deleted) || g.dropped[1] != graphiti.GroupID(missing) {
		t.Errorf("dropped = %v, want the deleted and the missing repository's groups", g.dropped)
	}
	if len(store.forgotten) != 2 || store.forgotten[0] != deleted || store.forgotten[1] != missing {
		t.Errorf("forgotten = %v, want [deleted missing]", store.forgotten)
	}
	if len(store.liveAsked) != 1 || len(store.liveAsked[0]) != 3 {
		t.Errorf("LiveRepoIDs asked %v, want the three parseable groups", store.liveAsked)
	}

	// Within the hour nothing more happens; after it the sweep runs again.
	g.dropped, store.calls = nil, nil
	now = now.Add(memoryOrphanSweepEvery - time.Second)
	if err := s.sweepOrphansIfDue(context.Background()); err != nil || len(store.calls) != 0 {
		t.Errorf("second sweep within the hour: err = %v, calls = %v, want none", err, store.calls)
	}
	now = now.Add(time.Second)
	if err := s.sweepOrphansIfDue(context.Background()); err != nil || len(store.liveAsked) != 2 {
		t.Errorf("sweep after the hour: err = %v, LiveRepoIDs calls = %d, want it to run", err, len(store.liveAsked))
	}
}

func TestSweepOrphans_DropFailureKeepsRepoRow(t *testing.T) {
	gone := vid(202)
	store := &mockMemoryGraphStore{live: map[uuid.UUID]bool{}}
	g := healthyGraphiti()
	g.groups = []string{graphiti.GroupID(gone)}
	g.dropErr = graphiti.ErrUnavailable
	if err := newMemoryGraphTest(store, g).sweepOrphansIfDue(context.Background()); err != nil {
		t.Fatalf("sweepOrphansIfDue: %v", err)
	}
	if len(store.forgotten) != 0 {
		t.Errorf("forgotten = %v, want the repository kept until its group is dropped", store.forgotten)
	}
}

func TestSweepOrphans_NoGroupsSkipsLiveCheck(t *testing.T) {
	store := &mockMemoryGraphStore{}
	g := healthyGraphiti()
	g.groups = []string{"junk"}
	if err := newMemoryGraphTest(store, g).sweepOrphansIfDue(context.Background()); err != nil || len(store.liveAsked) != 0 {
		t.Errorf("err = %v, LiveRepoIDs calls = %d, want no call without a repository group", err, len(store.liveAsked))
	}
}

func TestSupersededByTombstone(t *testing.T) {
	f1, f2 := vid(101), vid(102)
	pending := []model.MemoryGraphPending{
		{VersionID: vid(1), FileID: f1, Version: 1},
		{VersionID: vid(2), FileID: f1, Version: 2},
		{VersionID: vid(3), FileID: f1, Version: 3, Deleted: true},
		{VersionID: vid(4), FileID: f1, Version: 4}, // created again after the delete
		{VersionID: vid(5), FileID: f2, Version: 1},
	}
	got := supersededByTombstone(pending)
	if len(got) != 2 || got[0] != vid(1) || got[1] != vid(2) {
		t.Errorf("supersededByTombstone = %v, want [v1 v2]", got)
	}
	if got := supersededByTombstone(pending[3:]); len(got) != 0 {
		t.Errorf("without a tombstone got %v, want none", got)
	}
}

func TestIngest_SupersedesVersionsBeforeATombstone(t *testing.T) {
	repo, file := vid(200), vid(100)
	store := pendingStore(map[uuid.UUID][]model.MemoryGraphPending{repo: {
		{VersionID: vid(1), FileID: file, Version: 1},
		{VersionID: vid(2), FileID: file, Version: 2},
		{VersionID: vid(3), FileID: file, Version: 3, Deleted: true},
		{VersionID: vid(4), FileID: file, Version: 4},
	}}, repo)
	g := healthyGraphiti()
	if err := newMemoryGraphTest(store, g).Ingest(context.Background()); err != nil {
		t.Fatalf("Ingest: %v", err)
	}
	if store.skipped[vid(1)] != model.MemorySkipSupersededByDelete || store.skipped[vid(2)] != model.MemorySkipSupersededByDelete || len(store.skipped) != 2 {
		t.Errorf("skipped = %v, want v1 and v2 superseded by the delete", store.skipped)
	}
	// Only the version created after the tombstone is sent to Graphiti.
	if len(g.ingests) != 1 || g.ingests[0].req.VersionID != vid(4).String() {
		t.Errorf("ingests = %+v, want only v4", g.ingests)
	}
	if len(store.removals) != 1 || store.removals[0].TombstoneID != vid(3) {
		t.Errorf("removals = %+v, want the tombstone applied", store.removals)
	}
}

func TestIngest_SupersedeAloneCountsAsProgress(t *testing.T) {
	// A round whose only work is a supersede (the tombstone is backing off)
	// must not end the loop before the tombstone is looked at again.
	repo, file := vid(200), vid(100)
	later := memoryGraphNow.Add(time.Hour)
	store := pendingStore(map[uuid.UUID][]model.MemoryGraphPending{repo: {
		{VersionID: vid(1), FileID: file, Version: 1},
		{VersionID: vid(3), FileID: file, Version: 3, Deleted: true, NextAttemptAt: &later},
	}}, repo)
	if err := newMemoryGraphTest(store, healthyGraphiti()).Ingest(context.Background()); err != nil {
		t.Fatalf("Ingest: %v", err)
	}
	if store.skipped[vid(1)] != model.MemorySkipSupersededByDelete {
		t.Errorf("skipped = %v, want v1 superseded", store.skipped)
	}
	if len(store.removals) != 0 {
		t.Errorf("a backing-off tombstone was processed")
	}
}

func TestIngest_OutageEndsTheRoundLoop(t *testing.T) {
	for name, build := range map[string]func() (*mockMemoryGraphStore, *mockGraphiti){
		"ingest": func() (*mockMemoryGraphStore, *mockGraphiti) {
			g := healthyGraphiti()
			g.ingestErr = graphiti.ErrUnavailable
			return pendingStore(map[uuid.UUID][]model.MemoryGraphPending{
				vid(201): {{VersionID: vid(1), FileID: vid(101), Version: 1}},
				vid(202): {{VersionID: vid(2), FileID: vid(102), Version: 1}},
			}, vid(201), vid(202)), g
		},
		"tombstone": func() (*mockMemoryGraphStore, *mockGraphiti) {
			g := healthyGraphiti()
			g.removeErr = map[string]error{"E1": graphiti.ErrUnavailable}
			s := pendingStore(map[uuid.UUID][]model.MemoryGraphPending{
				vid(201): {{VersionID: vid(1), FileID: vid(101), Version: 2, Deleted: true}},
				vid(202): {{VersionID: vid(2), FileID: vid(102), Version: 2, Deleted: true}},
			}, vid(201), vid(202))
			s.before = []model.MemoryEpisodeRef{{EpisodeID: "E1", VersionID: vid(9), FileID: vid(101)}}
			return s, g
		},
	} {
		t.Run(name, func(t *testing.T) {
			store, g := build()
			if err := newMemoryGraphTest(store, g).Ingest(context.Background()); err != nil {
				t.Fatalf("Ingest = %v, want an outage to end the tick quietly", err)
			}
			if len(store.retries) != 1 {
				t.Errorf("retries = %+v, want one attempt burned, not one per pending version", store.retries)
			}
			if len(store.claimed) != 1 || len(store.claimed) != len(store.released) {
				t.Errorf("claimed %v, released %v, want one repository touched and released", store.claimed, store.released)
			}
			if len(store.caughtUp) != 1 {
				t.Errorf("caughtUp = %v, want MarkCaughtUp still called", store.caughtUp)
			}
		})
	}
}

func TestIngest_UnrecordedFailureIsNotProgress(t *testing.T) {
	repo, file, v := vid(200), vid(100), vid(1)
	store := pendingStore(map[uuid.UUID][]model.MemoryGraphPending{repo: {{VersionID: v, FileID: file, Version: 1}}}, repo)
	store.markRetryErr = errors.New("db down")
	g := healthyGraphiti()
	g.ingestErr = &graphiti.RejectedError{Status: 400, Key: "bad"}
	err := newMemoryGraphTest(store, g).Ingest(context.Background())
	if !errors.Is(err, store.markRetryErr) {
		t.Fatalf("Ingest = %v, want the store error", err)
	}
	if len(g.ingests) != 1 {
		t.Errorf("got %d ingests, want the unrecorded failure not picked again", len(g.ingests))
	}
}
