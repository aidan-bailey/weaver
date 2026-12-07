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

func TestClassifyCandidate(t *testing.T) {
	tests := []struct {
		name       string
		c          model.MemoryGraphCandidate
		wantState  string
		wantReason string
	}{
		{"tombstone is pending", model.MemoryGraphCandidate{Deleted: true, Version: 3, Author: model.MemoryAuthorHuman}, model.MemoryGraphStatePending, ""},
		{"tombstone of a deleted file is pending", model.MemoryGraphCandidate{Deleted: true, FileDeleted: true, Version: 3, LatestTombstone: 3}, model.MemoryGraphStatePending, ""},
		{"file now deleted", model.MemoryGraphCandidate{FileDeleted: true, Version: 2, Author: model.MemoryAuthorClaude}, model.MemoryGraphSkipped, model.MemorySkipSupersededByDelete},
		{"before the last tombstone", model.MemoryGraphCandidate{Version: 2, LatestTombstone: 3, Author: model.MemoryAuthorClaude}, model.MemoryGraphSkipped, model.MemorySkipSupersededByDelete},
		{"superseded beats curation", model.MemoryGraphCandidate{Version: 2, LatestTombstone: 3, Author: model.MemoryAuthorCuration}, model.MemoryGraphSkipped, model.MemorySkipSupersededByDelete},
		{"curation", model.MemoryGraphCandidate{Version: 4, LatestTombstone: 3, Author: model.MemoryAuthorCuration}, model.MemoryGraphSkipped, model.MemorySkipCuration},
		{"claude after the tombstone", model.MemoryGraphCandidate{Version: 4, LatestTombstone: 3, Author: model.MemoryAuthorClaude}, model.MemoryGraphStatePending, ""},
		{"human, no tombstone", model.MemoryGraphCandidate{Version: 1, Author: model.MemoryAuthorHuman}, model.MemoryGraphStatePending, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			state, reason := classifyCandidate(tc.c)
			if state != tc.wantState || reason != tc.wantReason {
				t.Errorf("classifyCandidate = (%q, %q), want (%q, %q)", state, reason, tc.wantState, tc.wantReason)
			}
		})
	}
}

// vid returns a UUID whose byte order follows n, so VersionID order is n order.
func vid(n byte) uuid.UUID {
	var id uuid.UUID
	id[15] = n
	return id
}

func TestPickNext_PerFileOrderAndBackoff(t *testing.T) {
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	future := now.Add(time.Minute)
	past := now.Add(-time.Minute)
	fileA, fileB := vid(100), vid(101)

	pending := []model.MemoryGraphPending{
		{VersionID: vid(1), FileID: fileA, Version: 1, NextAttemptAt: &future},
		{VersionID: vid(2), FileID: fileA, Version: 2},
		{VersionID: vid(3), FileID: fileB, Version: 1},
	}
	got := pickNext(pending, now)
	if got == nil || got.VersionID != vid(3) {
		t.Fatalf("pickNext = %+v, want B v1 (A is backing off and v2 waits behind it)", got)
	}

	pending[0].NextAttemptAt = &past
	got = pickNext(pending, now)
	if got == nil || got.VersionID != vid(1) {
		t.Fatalf("pickNext = %+v, want A v1 first by ID order once its backoff passed", got)
	}

	pending[0].NextAttemptAt = &now // "not after now" is eligible
	if got = pickNext(pending, now); got == nil || got.VersionID != vid(1) {
		t.Fatalf("pickNext = %+v, want A v1 when its attempt time equals now", got)
	}

	pending[0].NextAttemptAt = &future
	if got = pickNext(pending[:2:2], now); got != nil {
		t.Fatalf("pickNext = %+v, want nil when the only file is backing off", got)
	}
	if got = pickNext(nil, now); got != nil {
		t.Fatalf("pickNext(nil) = %+v, want nil", got)
	}
}

func TestRetryDelay(t *testing.T) {
	tests := []struct {
		attempts int
		delay    time.Duration
		giveUp   bool
	}{
		{1, time.Minute, false},
		{2, 5 * time.Minute, false},
		{3, 30 * time.Minute, false},
		{4, 2 * time.Hour, false},
		{5, 0, true},
		{9, 0, true},
	}
	for _, tc := range tests {
		delay, giveUp := retryDelay(tc.attempts)
		if delay != tc.delay || giveUp != tc.giveUp {
			t.Errorf("retryDelay(%d) = (%v, %v), want (%v, %v)", tc.attempts, delay, giveUp, tc.delay, tc.giveUp)
		}
	}
}

func edgeOf(id string, episodes []string, expired bool) graphiti.Edge {
	e := graphiti.Edge{
		UUID:     id,
		Fact:     "uses postgres",
		Name:     "USES",
		Source:   graphiti.Entity{UUID: vid(50).String(), Name: "weaver"},
		Target:   graphiti.Entity{UUID: vid(51).String(), Name: "postgres"},
		Episodes: episodes,
	}
	if expired {
		t := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
		e.ExpiredAt = &t
		e.InvalidAt = &t
	}
	return e
}

func TestFactsFromIngest_SameVersionInvalidationIgnored(t *testing.T) {
	this, other := vid(2), vid(1)
	eps := map[string]model.MemoryEpisodeRef{
		"thisEp":  {EpisodeID: "thisEp", VersionID: this, FileID: vid(100)},
		"otherEp": {EpisodeID: "otherEp", VersionID: other, FileID: vid(100)},
	}
	edgeID := vid(60).String()

	tests := []struct {
		name     string
		episodes []string
		wantInv  bool
	}{
		{"only this version", []string{"thisEp"}, false},
		{"this version supports it too", []string{"otherEp", "thisEp"}, false},
		{"only an older version", []string{"otherEp"}, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			facts := factsFromIngest(this, []graphiti.Edge{edgeOf(edgeID, tc.episodes, true)}, eps)
			if len(facts) != 1 {
				t.Fatalf("got %d facts, want 1", len(facts))
			}
			f := facts[0]
			if tc.wantInv {
				if f.InvalidatedBy == nil || *f.InvalidatedBy != this {
					t.Errorf("InvalidatedBy = %v, want %v", f.InvalidatedBy, this)
				}
			} else if f.InvalidatedBy != nil {
				t.Errorf("InvalidatedBy = %v, want nil", *f.InvalidatedBy)
			}
			if f.ID != vid(60) || f.Fact != "uses postgres" || f.Relation != "USES" ||
				f.SourceEntity != "weaver" || f.TargetEntity != "postgres" ||
				f.SourceEntityID != vid(50) || f.TargetEntityID != vid(51) || f.InvalidAt == nil {
				t.Errorf("fact fields not carried over: %+v", f)
			}
		})
	}

	t.Run("not expired is never invalidated", func(t *testing.T) {
		facts := factsFromIngest(this, []graphiti.Edge{edgeOf(edgeID, []string{"otherEp"}, false)}, eps)
		if len(facts) != 1 || facts[0].InvalidatedBy != nil {
			t.Errorf("facts = %+v, want one with no InvalidatedBy", facts)
		}
	})
}

func TestFactsFromIngest_UnknownEpisodesDropped(t *testing.T) {
	this := vid(2)
	eps := map[string]model.MemoryEpisodeRef{
		"thisEp": {EpisodeID: "thisEp", VersionID: this, FileID: vid(100)},
		"dupEp":  {EpisodeID: "dupEp", VersionID: this, FileID: vid(100)},
	}
	edgeID := vid(60).String()

	if facts := factsFromIngest(this, []graphiti.Edge{edgeOf(edgeID, []string{"x", "y"}, false)}, eps); len(facts) != 0 {
		t.Errorf("all-unknown episodes gave %d facts, want 0", len(facts))
	}
	facts := factsFromIngest(this, []graphiti.Edge{edgeOf(edgeID, []string{"x", "thisEp", "dupEp"}, false)}, eps)
	if len(facts) != 1 || len(facts[0].Sources) != 1 || facts[0].Sources[0] != this {
		t.Errorf("facts = %+v, want one fact whose sources are the version once", facts)
	}
}

func TestFactsFromIngest_BadUUIDsSkipped(t *testing.T) {
	this := vid(2)
	eps := map[string]model.MemoryEpisodeRef{"thisEp": {EpisodeID: "thisEp", VersionID: this, FileID: vid(100)}}
	good := edgeOf(vid(60).String(), []string{"thisEp"}, false)
	badEdge := edgeOf("not-a-uuid", []string{"thisEp"}, false)
	badSource := edgeOf(vid(61).String(), []string{"thisEp"}, false)
	badSource.Source.UUID = "nope"
	badTarget := edgeOf(vid(62).String(), []string{"thisEp"}, false)
	badTarget.Target.UUID = ""

	facts := factsFromIngest(this, []graphiti.Edge{badEdge, good, badSource, badTarget}, eps)
	if len(facts) != 1 || facts[0].ID != vid(60) {
		t.Errorf("facts = %+v, want only the well-formed edge", facts)
	}
}

func TestIngestTriggersCuration(t *testing.T) {
	file1, file2 := vid(100), vid(101)
	versionFile := map[uuid.UUID]uuid.UUID{vid(1): file1, vid(2): file1, vid(3): file2}
	inv := vid(2)

	tests := []struct {
		name  string
		facts []model.MemoryFactUpsert
		open  bool
		want  bool
	}{
		{"invalidation", []model.MemoryFactUpsert{{InvalidatedBy: &inv, Sources: []uuid.UUID{vid(1)}}}, false, true},
		{"sources in two files", []model.MemoryFactUpsert{{Sources: []uuid.UUID{vid(1), vid(3)}}}, false, true},
		{"open proposal", []model.MemoryFactUpsert{{Sources: []uuid.UUID{vid(1)}}}, true, true},
		{"sources in one file", []model.MemoryFactUpsert{{Sources: []uuid.UUID{vid(1), vid(2)}}}, false, false},
		{"unmapped source does not count as a file", []model.MemoryFactUpsert{{Sources: []uuid.UUID{vid(1), vid(9)}}}, false, false},
		{"no facts", nil, false, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := ingestTriggersCuration(file1, tc.facts, versionFile, tc.open); got != tc.want {
				t.Errorf("ingestTriggersCuration = %v, want %v", got, tc.want)
			}
		})
	}
}

// --- mocks ---

type retryCall struct {
	versionID uuid.UUID
	attempts  int
	next      time.Time
	lastErr   string
}

type failedCall struct {
	versionID uuid.UUID
	attempts  int
	lastErr   string
}

type mockMemoryGraphStore struct {
	calls []string // method names, in order

	undiscovered [][]model.MemoryGraphCandidate // one batch per call
	inserted     []model.MemoryGraphStateInsert

	repos      []uuid.UUID
	claimRefus map[uuid.UUID]bool
	gen        int64
	pending    map[uuid.UUID][]model.MemoryGraphPending // by repo; ingested versions leave it
	inputs     map[uuid.UUID]*model.MemoryGraphIngestInput
	open       bool

	episodeRefs []model.MemoryEpisodeRef
	episodeReqs [][]string

	applied      []model.MemoryGraphIngestApply
	applyErr     error
	retries      []retryCall
	failed       []failedCall
	skipped      map[uuid.UUID]string
	claimed      []uuid.UUID
	released     []uuid.UUID
	caughtUp     []time.Time
	claimedUntil []time.Time

	before       []model.MemoryEpisodeRef // IngestedEpisodesBefore's answer
	removals     []model.MemoryGraphRemovalApply
	removalErr   error
	rebuilds     []uuid.UUID
	resets       []uuid.UUID
	live         map[uuid.UUID]bool
	liveAsked    [][]uuid.UUID
	forgotten    []uuid.UUID
	markRetryErr error
}

func (m *mockMemoryGraphStore) record(name string) { m.calls = append(m.calls, name) }

func (m *mockMemoryGraphStore) ListUndiscovered(_ context.Context, limit int) ([]model.MemoryGraphCandidate, error) {
	m.record("ListUndiscovered")
	if len(m.undiscovered) == 0 {
		return nil, nil
	}
	b := m.undiscovered[0]
	m.undiscovered = m.undiscovered[1:]
	return b, nil
}

func (m *mockMemoryGraphStore) InsertStates(_ context.Context, s []model.MemoryGraphStateInsert) error {
	m.record("InsertStates")
	m.inserted = append(m.inserted, s...)
	return nil
}

func (m *mockMemoryGraphStore) ReposWithPending(context.Context) ([]uuid.UUID, error) {
	m.record("ReposWithPending")
	var out []uuid.UUID
	for _, r := range m.repos {
		if len(m.pending[r]) > 0 {
			out = append(out, r)
		}
	}
	return out, nil
}

func (m *mockMemoryGraphStore) ClaimRepo(_ context.Context, id uuid.UUID, until time.Time) (int64, bool, error) {
	m.record("ClaimRepo")
	if m.claimRefus[id] {
		return 0, false, nil
	}
	m.claimed = append(m.claimed, id)
	m.claimedUntil = append(m.claimedUntil, until)
	return m.gen, true, nil
}

func (m *mockMemoryGraphStore) ReleaseRepo(_ context.Context, id uuid.UUID) error {
	m.record("ReleaseRepo")
	m.released = append(m.released, id)
	return nil
}

func (m *mockMemoryGraphStore) ListPending(_ context.Context, id uuid.UUID) ([]model.MemoryGraphPending, error) {
	m.record("ListPending")
	return append([]model.MemoryGraphPending(nil), m.pending[id]...), nil
}

func (m *mockMemoryGraphStore) IngestInput(_ context.Context, v uuid.UUID) (*model.MemoryGraphIngestInput, error) {
	m.record("IngestInput")
	in, ok := m.inputs[v]
	if !ok {
		return nil, model.ErrNotFound
	}
	return in, nil
}

func (m *mockMemoryGraphStore) EpisodeVersions(_ context.Context, _ uuid.UUID, ids []string) ([]model.MemoryEpisodeRef, error) {
	m.record("EpisodeVersions")
	m.episodeReqs = append(m.episodeReqs, ids)
	return m.episodeRefs, nil
}

func (m *mockMemoryGraphStore) FileHasOpenProposal(context.Context, uuid.UUID, uuid.UUID) (bool, error) {
	m.record("FileHasOpenProposal")
	return m.open, nil
}

func (m *mockMemoryGraphStore) removePending(v uuid.UUID) {
	for r, ps := range m.pending {
		for i, p := range ps {
			if p.VersionID == v {
				m.pending[r] = append(append([]model.MemoryGraphPending(nil), ps[:i]...), ps[i+1:]...)
			}
		}
	}
}

func (m *mockMemoryGraphStore) ApplyIngest(_ context.Context, a model.MemoryGraphIngestApply) error {
	m.record("ApplyIngest")
	if m.applyErr != nil {
		return m.applyErr
	}
	m.applied = append(m.applied, a)
	m.removePending(a.VersionID)
	return nil
}

func (m *mockMemoryGraphStore) MarkRetry(_ context.Context, v uuid.UUID, attempts int, next time.Time, lastErr string) error {
	m.record("MarkRetry")
	if m.markRetryErr != nil {
		return m.markRetryErr
	}
	m.retries = append(m.retries, retryCall{v, attempts, next, lastErr})
	for r, ps := range m.pending {
		for i := range ps {
			if ps[i].VersionID == v {
				n := next
				m.pending[r][i].NextAttemptAt = &n
				m.pending[r][i].Attempts = attempts
			}
		}
	}
	return nil
}

func (m *mockMemoryGraphStore) MarkFailed(_ context.Context, v uuid.UUID, attempts int, lastErr string) error {
	m.record("MarkFailed")
	m.failed = append(m.failed, failedCall{v, attempts, lastErr})
	m.removePending(v)
	return nil
}

func (m *mockMemoryGraphStore) MarkSkipped(_ context.Context, v uuid.UUID, reason string) error {
	m.record("MarkSkipped")
	if m.skipped == nil {
		m.skipped = map[uuid.UUID]string{}
	}
	m.skipped[v] = reason
	m.removePending(v)
	return nil
}

func (m *mockMemoryGraphStore) IngestedEpisodesBefore(context.Context, uuid.UUID, int) ([]model.MemoryEpisodeRef, error) {
	m.record("IngestedEpisodesBefore")
	return m.before, nil
}

func (m *mockMemoryGraphStore) ApplyRemoval(_ context.Context, a model.MemoryGraphRemovalApply) error {
	m.record("ApplyRemoval")
	if m.removalErr != nil {
		return m.removalErr
	}
	m.removals = append(m.removals, a)
	m.removePending(a.TombstoneID)
	return nil
}

func (m *mockMemoryGraphStore) MarkCaughtUp(_ context.Context, now time.Time) error {
	m.record("MarkCaughtUp")
	m.caughtUp = append(m.caughtUp, now)
	return nil
}

func (m *mockMemoryGraphStore) RebuildRequests(context.Context) ([]uuid.UUID, error) {
	m.record("RebuildRequests")
	return m.rebuilds, nil
}

func (m *mockMemoryGraphStore) ResetRepo(_ context.Context, id uuid.UUID) error {
	m.record("ResetRepo")
	m.resets = append(m.resets, id)
	return nil
}

func (m *mockMemoryGraphStore) LiveRepoIDs(_ context.Context, ids []uuid.UUID) (map[uuid.UUID]bool, error) {
	m.record("LiveRepoIDs")
	m.liveAsked = append(m.liveAsked, ids)
	return m.live, nil
}

func (m *mockMemoryGraphStore) ForgetRepo(_ context.Context, id uuid.UUID) error {
	m.record("ForgetRepo")
	m.forgotten = append(m.forgotten, id)
	return nil
}

type ingestCall struct {
	group string
	req   graphiti.IngestRequest
}

type mockGraphiti struct {
	health    graphiti.Health
	healthErr error
	healthN   int

	ingests   []ingestCall
	ingestRes map[string]*graphiti.IngestResult // by version ID string
	ingestErr error

	removeErr  map[string]error // by episode ID
	removed    []string         // episode IDs, in call order
	groups     []string
	dropErr    error
	dropErrFor map[string]error // by group
	listErr    error
	dropped    []string

	drafts  []graphiti.DraftRequest
	draftFn func(n int, req graphiti.DraftRequest) (*graphiti.DraftResult, error) // n counts from 1; nil answers an empty draft
}

func (g *mockGraphiti) Health(context.Context) (graphiti.Health, error) {
	g.healthN++
	return g.health, g.healthErr
}

func (g *mockGraphiti) Ingest(_ context.Context, group string, req graphiti.IngestRequest) (*graphiti.IngestResult, error) {
	g.ingests = append(g.ingests, ingestCall{group, req})
	if g.ingestErr != nil {
		return nil, g.ingestErr
	}
	if r, ok := g.ingestRes[req.VersionID]; ok {
		return r, nil
	}
	return &graphiti.IngestResult{EpisodeID: "ep-" + req.VersionID}, nil
}

func (g *mockGraphiti) RemoveEpisode(_ context.Context, _, episodeID string) (*graphiti.RemoveResult, error) {
	g.removed = append(g.removed, episodeID)
	if err := g.removeErr[episodeID]; err != nil {
		return nil, err
	}
	return &graphiti.RemoveResult{}, nil
}
func (g *mockGraphiti) ListGroups(context.Context) ([]string, error) { return g.groups, g.listErr }
func (g *mockGraphiti) DropGroup(_ context.Context, group string) error {
	if err := g.dropErrFor[group]; err != nil {
		return err
	}
	if g.dropErr != nil {
		return g.dropErr
	}
	g.dropped = append(g.dropped, group)
	return nil
}
func (g *mockGraphiti) Draft(_ context.Context, req graphiti.DraftRequest) (*graphiti.DraftResult, error) {
	g.drafts = append(g.drafts, req)
	if g.draftFn != nil {
		return g.draftFn(len(g.drafts), req)
	}
	return &graphiti.DraftResult{}, nil
}

var memoryGraphNow = time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)

func newMemoryGraphTest(store *mockMemoryGraphStore, g *mockGraphiti) *MemoryGraphService {
	return NewMemoryGraphService(MemoryGraphDeps{
		Store:            store,
		Graph:            g,
		CurationDebounce: 10 * time.Minute,
		Now:              func() time.Time { return memoryGraphNow },
	})
}

func healthyGraphiti() *mockGraphiti {
	return &mockGraphiti{health: graphiti.Health{OK: true, FalkorDB: true, Embedder: true, LLM: true}}
}

func inputFor(v, repo, file uuid.UUID) *model.MemoryGraphIngestInput {
	return &model.MemoryGraphIngestInput{
		VersionID: v, RepoID: repo, FileID: file, Path: "notes/a.md", Content: "hello", Author: model.MemoryAuthorClaude,
		CreatedAt: time.Date(2026, 12, 6, 9, 30, 0, 0, time.FixedZone("x", 2*3600)),
	}
}

func TestNewMemoryGraphService_NowDefaultsToUTC(t *testing.T) {
	s := NewMemoryGraphService(MemoryGraphDeps{})
	if got := s.now(); got.Location() != time.UTC || time.Since(got) > time.Minute {
		t.Errorf("default now = %v, want the current time in UTC", got)
	}
}

func TestIngest_HealthDownTouchesNothing(t *testing.T) {
	for name, g := range map[string]*mockGraphiti{
		"error":  {healthErr: graphiti.ErrUnavailable},
		"not ok": {health: graphiti.Health{OK: false}},
	} {
		t.Run(name, func(t *testing.T) {
			store := &mockMemoryGraphStore{}
			if err := newMemoryGraphTest(store, g).Ingest(context.Background()); err != nil {
				t.Fatalf("Ingest returned %v, want nil", err)
			}
			if len(store.calls) != 0 {
				t.Errorf("store was called: %v", store.calls)
			}
		})
	}
}

func TestIngest_DiscoversThenIngestsWithPreviousEpisode(t *testing.T) {
	repo, file := vid(200), vid(100)
	v1, v2 := vid(1), vid(2)
	prev := "ep-prev"
	in := inputFor(v2, repo, file)
	in.PreviousEpisodeID = &prev
	agent := "agent-x"
	in.Agent = &agent

	store := &mockMemoryGraphStore{
		undiscovered: [][]model.MemoryGraphCandidate{{
			{VersionID: v1, RepoID: repo, FileID: file, Version: 1, Author: model.MemoryAuthorCuration},
			{VersionID: v2, RepoID: repo, FileID: file, Version: 2, Author: model.MemoryAuthorClaude},
		}},
		repos:   []uuid.UUID{repo},
		gen:     7,
		pending: map[uuid.UUID][]model.MemoryGraphPending{repo: {{VersionID: v2, FileID: file, Version: 2}}},
		inputs:  map[uuid.UUID]*model.MemoryGraphIngestInput{v2: in},
	}
	g := healthyGraphiti()
	// The edge was supported by an older episode and invalidated by this one.
	oldEp := "ep-old"
	oldVersion := vid(0)
	store.episodeRefs = []model.MemoryEpisodeRef{{EpisodeID: oldEp, VersionID: oldVersion, FileID: vid(101)}}
	g.ingestRes = map[string]*graphiti.IngestResult{v2.String(): {
		EpisodeID: "ep-new",
		Edges:     []graphiti.Edge{edgeOf(vid(60).String(), []string{oldEp}, true)},
	}}

	if err := newMemoryGraphTest(store, g).Ingest(context.Background()); err != nil {
		t.Fatalf("Ingest: %v", err)
	}

	if len(store.inserted) != 2 ||
		store.inserted[0].State != model.MemoryGraphSkipped || store.inserted[0].SkipReason != model.MemorySkipCuration ||
		store.inserted[1].State != model.MemoryGraphStatePending {
		t.Errorf("inserted = %+v, want the curation version skipped and the other pending", store.inserted)
	}
	if len(g.ingests) != 1 {
		t.Fatalf("got %d Graphiti ingests, want 1", len(g.ingests))
	}
	c := g.ingests[0]
	if c.group != graphiti.GroupID(repo) {
		t.Errorf("group = %q, want %q", c.group, graphiti.GroupID(repo))
	}
	if c.req.PreviousEpisodeID == nil || *c.req.PreviousEpisodeID != prev {
		t.Errorf("PreviousEpisodeID = %v, want %q", c.req.PreviousEpisodeID, prev)
	}
	if !c.req.ReferenceTime.Equal(in.CreatedAt) || c.req.ReferenceTime.Location() != time.UTC {
		t.Errorf("ReferenceTime = %v, want %v in UTC", c.req.ReferenceTime, in.CreatedAt.UTC())
	}
	if c.req.VersionID != v2.String() || c.req.Path != in.Path || c.req.Content != in.Content ||
		c.req.Author != in.Author || c.req.Agent == nil || *c.req.Agent != agent {
		t.Errorf("request fields not carried over: %+v", c.req)
	}

	if len(store.episodeReqs) != 1 || len(store.episodeReqs[0]) != 1 || store.episodeReqs[0][0] != oldEp {
		t.Errorf("EpisodeVersions asked for %v, want just the edge's episode", store.episodeReqs)
	}
	if len(store.applied) != 1 {
		t.Fatalf("got %d ApplyIngest calls, want 1", len(store.applied))
	}
	a := store.applied[0]
	if a.RepoID != repo || a.Generation != 7 || a.VersionID != v2 || a.EpisodeID != "ep-new" {
		t.Errorf("ApplyIngest = %+v, want repo, generation 7, version and the episode ID", a)
	}
	if len(a.Facts) != 1 || a.Facts[0].InvalidatedBy == nil || *a.Facts[0].InvalidatedBy != v2 {
		t.Errorf("facts = %+v, want one invalidated by this version", a.Facts)
	}
	if a.CurationDueAt == nil || !a.CurationDueAt.Equal(memoryGraphNow.Add(10*time.Minute)) {
		t.Errorf("CurationDueAt = %v, want now + debounce", a.CurationDueAt)
	}
	if len(store.claimed) != 1 || !store.claimedUntil[0].Equal(memoryGraphNow.Add(memoryGraphLease)) {
		t.Errorf("claimed until %v, want now + lease", store.claimedUntil)
	}
	if len(store.released) != 1 || len(store.caughtUp) != 1 || !store.caughtUp[0].Equal(memoryGraphNow) {
		t.Errorf("released = %v, caughtUp = %v, want one release and a MarkCaughtUp(now)", store.released, store.caughtUp)
	}
}

func TestIngest_DiscoveryLoopsUntilShortBatch(t *testing.T) {
	repo, file := vid(200), vid(100)
	full := make([]model.MemoryGraphCandidate, memoryDiscoverBatch)
	for i := range full {
		full[i] = model.MemoryGraphCandidate{VersionID: uuid.New(), RepoID: repo, FileID: file, Author: model.MemoryAuthorHuman, Version: i + 1}
	}
	store := &mockMemoryGraphStore{undiscovered: [][]model.MemoryGraphCandidate{full, full[:3]}}
	if err := newMemoryGraphTest(store, healthyGraphiti()).Ingest(context.Background()); err != nil {
		t.Fatalf("Ingest: %v", err)
	}
	n := 0
	for _, c := range store.calls {
		if c == "ListUndiscovered" {
			n++
		}
	}
	if n != 2 || len(store.inserted) != memoryDiscoverBatch+3 {
		t.Errorf("ListUndiscovered x%d, %d states inserted, want 2 batches and %d states", n, len(store.inserted), memoryDiscoverBatch+3)
	}
}

func pendingStore(repos map[uuid.UUID][]model.MemoryGraphPending, order ...uuid.UUID) *mockMemoryGraphStore {
	s := &mockMemoryGraphStore{repos: order, gen: 1, pending: repos, inputs: map[uuid.UUID]*model.MemoryGraphIngestInput{}}
	for repo, ps := range repos {
		for _, p := range ps {
			s.inputs[p.VersionID] = inputFor(p.VersionID, repo, p.FileID)
		}
	}
	return s
}

func TestIngest_TooLargeSkipped(t *testing.T) {
	repo, file, v := vid(200), vid(100), vid(1)
	store := pendingStore(map[uuid.UUID][]model.MemoryGraphPending{repo: {{VersionID: v, FileID: file, Version: 1}}}, repo)
	g := healthyGraphiti()
	g.ingestErr = graphiti.ErrTooLarge
	if err := newMemoryGraphTest(store, g).Ingest(context.Background()); err != nil {
		t.Fatalf("Ingest: %v", err)
	}
	if store.skipped[v] != model.MemorySkipTooLarge || len(store.retries) != 0 || len(store.failed) != 0 {
		t.Errorf("skipped = %v, retries = %v, failed = %v, want only a too_large skip", store.skipped, store.retries, store.failed)
	}
}

func TestIngest_RejectedRetriesThenFails(t *testing.T) {
	repo, file, v := vid(200), vid(100), vid(1)
	rejected := &graphiti.RejectedError{Status: 401, Key: "unauthorized"}

	t.Run("first failure retries after a minute", func(t *testing.T) {
		store := pendingStore(map[uuid.UUID][]model.MemoryGraphPending{repo: {{VersionID: v, FileID: file, Version: 1}}}, repo)
		g := healthyGraphiti()
		g.ingestErr = rejected
		if err := newMemoryGraphTest(store, g).Ingest(context.Background()); err != nil {
			t.Fatalf("Ingest: %v", err)
		}
		if len(store.retries) != 1 || len(store.failed) != 0 {
			t.Fatalf("retries = %v, failed = %v, want one retry", store.retries, store.failed)
		}
		r := store.retries[0]
		if r.versionID != v || r.attempts != 1 || !r.next.Equal(memoryGraphNow.Add(time.Minute)) || r.lastErr != rejected.Error() {
			t.Errorf("retry = %+v, want attempt 1 at now+1m with the error text", r)
		}
		// Backing off: the version is not picked again in the same tick.
		if len(g.ingests) != 1 {
			t.Errorf("got %d ingests, want the tick to stop at the backoff", len(g.ingests))
		}
	})

	t.Run("fifth failure gives up", func(t *testing.T) {
		store := pendingStore(map[uuid.UUID][]model.MemoryGraphPending{repo: {{VersionID: v, FileID: file, Version: 1, Attempts: 4}}}, repo)
		g := healthyGraphiti()
		g.ingestErr = graphiti.ErrUnavailable
		if err := newMemoryGraphTest(store, g).Ingest(context.Background()); err != nil {
			t.Fatalf("Ingest: %v", err)
		}
		if len(store.failed) != 1 || len(store.retries) != 0 {
			t.Fatalf("failed = %v, retries = %v, want MarkFailed only", store.failed, store.retries)
		}
		if f := store.failed[0]; f.versionID != v || f.attempts != 5 || f.lastErr == "" {
			t.Errorf("failed = %+v, want attempts 5 and the error text", f)
		}
	})
}

func TestIngest_GenerationChangedDropped(t *testing.T) {
	repo, file, v := vid(200), vid(100), vid(1)
	store := pendingStore(map[uuid.UUID][]model.MemoryGraphPending{repo: {{VersionID: v, FileID: file, Version: 1}}}, repo)
	store.applyErr = model.ErrMemoryGraphGenerationChanged
	g := healthyGraphiti()
	if err := newMemoryGraphTest(store, g).Ingest(context.Background()); err != nil {
		t.Fatalf("Ingest returned %v, want nil", err)
	}
	if len(g.ingests) != 1 || len(store.released) != 1 {
		t.Errorf("ingests = %d, released = %d, want the tick to drop the result, release and stop", len(g.ingests), len(store.released))
	}
}

func TestIngest_StoreErrorReleasesAndReturns(t *testing.T) {
	repo, file, v := vid(200), vid(100), vid(1)
	store := pendingStore(map[uuid.UUID][]model.MemoryGraphPending{repo: {{VersionID: v, FileID: file, Version: 1}}}, repo)
	store.applyErr = errors.New("db down")
	err := newMemoryGraphTest(store, healthyGraphiti()).Ingest(context.Background())
	if err == nil || !errors.Is(err, store.applyErr) {
		t.Fatalf("Ingest = %v, want the store error", err)
	}
	if len(store.released) != 1 {
		t.Errorf("released = %v, want the lease released", store.released)
	}
	if len(store.caughtUp) != 0 {
		t.Errorf("MarkCaughtUp ran after an error")
	}
}

func TestIngest_RoundRobin(t *testing.T) {
	r1, r2 := vid(201), vid(202)
	f1, f2 := vid(101), vid(102)
	store := pendingStore(map[uuid.UUID][]model.MemoryGraphPending{
		r1: {{VersionID: vid(1), FileID: f1, Version: 1}, {VersionID: vid(2), FileID: f1, Version: 2}, {VersionID: vid(3), FileID: f1, Version: 3}},
		r2: {{VersionID: vid(4), FileID: f2, Version: 1}},
	}, r1, r2)
	g := healthyGraphiti()
	if err := newMemoryGraphTest(store, g).Ingest(context.Background()); err != nil {
		t.Fatalf("Ingest: %v", err)
	}
	var order []uuid.UUID
	for _, c := range g.ingests {
		id, _ := uuid.Parse(c.req.VersionID)
		order = append(order, id)
	}
	want := []uuid.UUID{vid(1), vid(4), vid(2), vid(3)}
	if len(order) != len(want) {
		t.Fatalf("ingest order = %v, want %v", order, want)
	}
	for i := range want {
		if order[i] != want[i] {
			t.Fatalf("ingest order = %v, want %v (R1, R2, R1, R1)", order, want)
		}
	}
	if len(store.claimed) != len(store.released) {
		t.Errorf("claimed %d, released %d, want every claim released", len(store.claimed), len(store.released))
	}
}

func TestIngest_ClaimRefusedSkipsRepo(t *testing.T) {
	r1, r2 := vid(201), vid(202)
	store := pendingStore(map[uuid.UUID][]model.MemoryGraphPending{
		r1: {{VersionID: vid(1), FileID: vid(101), Version: 1}},
		r2: {{VersionID: vid(4), FileID: vid(102), Version: 1}},
	}, r1, r2)
	store.claimRefus = map[uuid.UUID]bool{r1: true}
	g := healthyGraphiti()
	if err := newMemoryGraphTest(store, g).Ingest(context.Background()); err != nil {
		t.Fatalf("Ingest: %v", err)
	}
	if len(g.ingests) != 1 || g.ingests[0].group != graphiti.GroupID(r2) {
		t.Errorf("ingests = %+v, want only R2's", g.ingests)
	}
	if len(store.released) != 1 || store.released[0] != r2 {
		t.Errorf("released = %v, want only the claimed repo released", store.released)
	}
}

func TestIngest_CurationDueSet(t *testing.T) {
	repo, file, v := vid(200), vid(100), vid(1)
	mk := func() *mockMemoryGraphStore {
		return pendingStore(map[uuid.UUID][]model.MemoryGraphPending{repo: {{VersionID: v, FileID: file, Version: 1}}}, repo)
	}

	t.Run("an open proposal on the file triggers it", func(t *testing.T) {
		store := mk()
		store.open = true
		if err := newMemoryGraphTest(store, healthyGraphiti()).Ingest(context.Background()); err != nil {
			t.Fatalf("Ingest: %v", err)
		}
		if len(store.applied) != 1 || store.applied[0].CurationDueAt == nil ||
			!store.applied[0].CurationDueAt.Equal(memoryGraphNow.Add(10*time.Minute)) {
			t.Errorf("applied = %+v, want CurationDueAt = now + debounce", store.applied)
		}
	})
	t.Run("nothing to curate leaves it unset", func(t *testing.T) {
		store := mk()
		if err := newMemoryGraphTest(store, healthyGraphiti()).Ingest(context.Background()); err != nil {
			t.Fatalf("Ingest: %v", err)
		}
		if len(store.applied) != 1 || store.applied[0].CurationDueAt != nil {
			t.Errorf("applied = %+v, want no CurationDueAt", store.applied)
		}
	})
}

func TestIngest_TombstoneGoesToProcessTombstone(t *testing.T) {
	// processTombstone is Task 9's; here it must at least not call Graphiti's ingest.
	repo, file, v := vid(200), vid(100), vid(1)
	store := pendingStore(map[uuid.UUID][]model.MemoryGraphPending{repo: {{VersionID: v, FileID: file, Version: 2, Deleted: true}}}, repo)
	g := healthyGraphiti()
	if err := newMemoryGraphTest(store, g).Ingest(context.Background()); err != nil {
		t.Fatalf("Ingest: %v", err)
	}
	if len(g.ingests) != 0 {
		t.Errorf("a tombstone was sent to Graphiti's ingest")
	}
	if len(store.released) != 1 {
		t.Errorf("released = %v, want the lease released", store.released)
	}
}
