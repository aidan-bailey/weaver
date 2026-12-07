package service

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

// factFixture builds a MemoryFactGraph piece by piece.
type factFixture struct {
	g *model.MemoryFactGraph
}

func newFactFixture() *factFixture {
	return &factFixture{g: &model.MemoryFactGraph{Versions: map[uuid.UUID]model.MemoryFactVersion{}}}
}

// file adds a live file with the given latest ingested version (0 for none)
// and returns the file and that version's ID.
func (x *factFixture) file(path string, latest int) (model.MemoryFactFile, uuid.UUID) {
	f := model.MemoryFactFile{FileID: uuid.New(), Path: path, CurrentVersionID: uuid.New()}
	var vid uuid.UUID
	if latest > 0 {
		vid = x.version(f, latest, true)
		f.LatestIngested = &model.MemoryFactVersion{ID: vid, FileID: f.FileID, Path: path, Version: latest, Live: true}
		f.Newest = &model.MemoryFactFileState{VersionID: vid, Version: latest, State: model.MemoryGraphIngested}
	}
	x.g.Files = append(x.g.Files, f)
	return f, vid
}

// version records a version of the file that facts may cite.
func (x *factFixture) version(f model.MemoryFactFile, n int, live bool) uuid.UUID {
	id := uuid.New()
	x.g.Versions[id] = model.MemoryFactVersion{ID: id, FileID: f.FileID, Path: f.Path, Version: n, Live: live}
	return id
}

func (x *factFixture) fact(text string, src, tgt uuid.UUID, invalidatedBy *uuid.UUID, sources ...uuid.UUID) uuid.UUID {
	id := uuid.New()
	x.g.Facts = append(x.g.Facts, model.MemoryFactRow{
		ID: id, Fact: text, SourceEntityID: src, TargetEntityID: tgt, InvalidatedBy: invalidatedBy, Sources: sources,
	})
	return id
}

func (x *factFixture) resolve(fact uuid.UUID, f model.MemoryFactFile, curation int) {
	x.g.Resolved = append(x.g.Resolved, model.MemoryResolvedPair{FactID: fact, FileID: f.FileID, CurationVersion: curation})
}

func factTexts(f *MemoryFileFacts) []string {
	out := []string{}
	for _, mf := range f.Facts {
		out = append(out, mf.Fact)
	}
	return out
}

func TestFactView_CurrentFactsFromLatestIngested(t *testing.T) {
	x := newFactFixture()
	a, v2 := x.file("a.md", 2)
	v1 := x.version(a, 1, true)
	e1, e2 := uuid.New(), uuid.New()
	x.fact("only in v1", e1, e2, nil, v1)
	x.fact("in both", e1, e2, nil, v1, v2)
	v := computeFactView(x.g)
	got := v.fileFacts("a.md")
	if want := []string{"in both"}; !reflect.DeepEqual(factTexts(got), want) {
		t.Errorf("facts = %v, want %v", factTexts(got), want)
	}
	if got.FromVersion != 2 || got.FromVersionID == nil || *got.FromVersionID != v2 {
		t.Errorf("from = %d %v, want v2", got.FromVersion, got.FromVersionID)
	}
	if len(got.Facts[0].Sources) != 2 || got.Facts[0].Sources[0].Version != 1 || got.Facts[0].Sources[1].Version != 2 {
		t.Errorf("sources = %+v, want v1 then v2", got.Facts[0].Sources)
	}
	if v.fileFacts("missing.md") != nil {
		t.Errorf("fileFacts of an unknown path is not nil")
	}
}

func TestFactView_InvalidNeedsLiveInvalidator(t *testing.T) {
	for _, live := range []bool{true, false} {
		x := newFactFixture()
		_, va := x.file("a.md", 1)
		b, _ := x.file("b.md", 1)
		// The invalidating version is in a deleted file, or at or before its file's tombstone, when not live.
		inv := x.version(b, 1, live)
		e1, e2 := uuid.New(), uuid.New()
		x.fact("stale", e1, e2, &inv, va)
		v := computeFactView(x.g)
		f := v.fileFacts("a.md").Facts[0]
		if f.Valid == live {
			t.Errorf("live invalidator %v: Valid = %v", live, f.Valid)
		}
		if (f.InvalidatedBy != nil) != live {
			t.Errorf("live invalidator %v: InvalidatedBy = %+v", live, f.InvalidatedBy)
		}
		wantCount := 0
		if live {
			wantCount = 1
		}
		if got := v.invalidCount("a.md"); got != wantCount {
			t.Errorf("live invalidator %v: invalidCount = %d, want %d", live, got, wantCount)
		}
	}
	// An invalidator the graph does not know is not live either.
	x := newFactFixture()
	_, va := x.file("a.md", 1)
	ghost := uuid.New()
	x.fact("stale", uuid.New(), uuid.New(), &ghost, va)
	if !computeFactView(x.g).fileFacts("a.md").Facts[0].Valid {
		t.Errorf("a fact invalidated by an unknown version is invalid")
	}
}

func TestFactView_InvalidIsSticky(t *testing.T) {
	x := newFactFixture()
	_, va := x.file("a.md", 1)
	b, vb2 := x.file("b.md", 2)
	vb1 := x.version(b, 1, true)
	_ = vb2 // b's newer version no longer states the replacing line: no fact cites it
	e1, e2 := uuid.New(), uuid.New()
	x.fact("old claim", e1, e2, &vb1, va)
	v := computeFactView(x.g)
	f := v.fileFacts("a.md").Facts[0]
	if f.Valid || f.InvalidatedBy == nil || f.InvalidatedBy.Path != "b.md" || f.InvalidatedBy.Version != 1 {
		t.Errorf("fact = %+v, want invalid by b.md v1", f)
	}
	if v.invalidCount("a.md") != 1 || !v.allInvalid("a.md") {
		t.Errorf("invalidCount = %d, allInvalid = %v, want 1 and true", v.invalidCount("a.md"), v.allInvalid("a.md"))
	}
}

func TestFactView_ResolvedPairs(t *testing.T) {
	x := newFactFixture()
	a, va1 := x.file("a.md", 1)
	b, vb1 := x.file("b.md", 1)
	other, vo := x.file("c.md", 1)
	inv := x.version(other, 1, true)
	_ = vo
	fact := x.fact("dup", uuid.New(), uuid.New(), &inv, va1, vb1)
	// Curation rewrote A (version 2) for this fact, so it is settled for A only.
	x.resolve(fact, a, 2)
	v := computeFactView(x.g)
	if got := v.currentPaths(fact); !reflect.DeepEqual(got, []string{"b.md"}) {
		t.Errorf("currentPaths = %v, want [b.md]", got)
	}
	af, bf := v.fileFacts("a.md").Facts[0], v.fileFacts("b.md").Facts[0]
	if !af.Resolved || bf.Resolved {
		t.Errorf("resolved: a = %v, b = %v, want true and false", af.Resolved, bf.Resolved)
	}
	if v.invalidCount("a.md") != 0 || v.allInvalid("a.md") {
		t.Errorf("a: invalidCount = %d, allInvalid = %v; a resolved fact must not count", v.invalidCount("a.md"), v.allInvalid("a.md"))
	}
	if v.invalidCount("b.md") != 1 || !v.allInvalid("b.md") {
		t.Errorf("b: invalidCount = %d, allInvalid = %v, want 1 and true", v.invalidCount("b.md"), v.allInvalid("b.md"))
	}
	_ = b

	// A newer ingested version of A ends the resolution: version 3 was read after curation's version 2.
	x2 := newFactFixture()
	a2, _ := x2.file("a.md", 3)
	v3 := x2.g.Files[0].LatestIngested.ID
	other2, _ := x2.file("c.md", 1)
	inv2 := x2.version(other2, 1, true)
	fact2 := x2.fact("dup", uuid.New(), uuid.New(), &inv2, v3)
	x2.resolve(fact2, a2, 2)
	v2 := computeFactView(x2.g)
	if f := v2.fileFacts("a.md").Facts[0]; f.Resolved {
		t.Errorf("a fact read from a version newer than the curation is still resolved")
	}
	if got := v2.currentPaths(fact2); !reflect.DeepEqual(got, []string{"a.md"}) {
		t.Errorf("currentPaths = %v, want [a.md]", got)
	}
}

func TestFactView_ReplacedBySharesEntity(t *testing.T) {
	x := newFactFixture()
	_, va := x.file("a.md", 1)
	b, vb2 := x.file("b.md", 2)
	vb1 := x.version(b, 1, true)
	user, dbDev, dbWT, unrelated := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	old := x.fact("tests use the dev DB", user, dbDev, &vb2, va)
	x.fact("zeta: tests use a worktree DB", dbWT, user, nil, vb2) // shares the source entity (as target)
	x.fact("alpha: DB setup is per worktree", dbDev, unrelated, nil, vb2)
	x.fact("unrelated claim", unrelated, uuid.New(), nil, vb2)
	x.fact("shares an entity but from another version", user, dbWT, nil, vb1)
	x.fact("shares an entity but nothing sources it from vb2", user, dbWT, nil, va)
	v := computeFactView(x.g)
	var got MemoryFact
	for _, f := range v.fileFacts("a.md").Facts {
		if f.ID == old {
			got = f
		}
	}
	var texts []string
	for _, r := range got.ReplacedBy {
		texts = append(texts, r.Fact)
	}
	want := []string{"alpha: DB setup is per worktree", "zeta: tests use a worktree DB"}
	if !reflect.DeepEqual(texts, want) {
		t.Errorf("ReplacedBy = %v, want %v", texts, want)
	}
}

func TestFactView_AllInvalidNeedsAFact(t *testing.T) {
	x := newFactFixture()
	x.file("empty.md", 1)
	x.file("none.md", 0)
	v := computeFactView(x.g)
	for _, p := range []string{"empty.md", "none.md", "unknown.md"} {
		if v.allInvalid(p) || v.invalidCount(p) != 0 {
			t.Errorf("%s: allInvalid = %v, invalidCount = %d, want false and 0", p, v.allInvalid(p), v.invalidCount(p))
		}
	}

	y := newFactFixture()
	a, va := y.file("a.md", 1)
	b, _ := y.file("b.md", 1)
	inv := y.version(b, 1, true)
	f1 := y.fact("one", uuid.New(), uuid.New(), &inv, va)
	y.fact("two", uuid.New(), uuid.New(), &inv, va)
	if !computeFactView(y.g).allInvalid("a.md") {
		t.Errorf("all facts invalid: allInvalid = false")
	}
	y.fact("three", uuid.New(), uuid.New(), nil, va)
	if computeFactView(y.g).allInvalid("a.md") {
		t.Errorf("one valid fact: allInvalid = true")
	}
	// Every fact resolved leaves nothing current.
	z := newFactFixture()
	za, zva := z.file("a.md", 1)
	zb, _ := z.file("b.md", 1)
	zinv := z.version(zb, 1, true)
	zf := z.fact("one", uuid.New(), uuid.New(), &zinv, zva)
	z.resolve(zf, za, 2)
	if computeFactView(z.g).allInvalid("a.md") {
		t.Errorf("all facts resolved: allInvalid = true")
	}
	_, _ = a, f1
}

func TestFactView_PanelOrderAndStates(t *testing.T) {
	x := newFactFixture()
	a, va := x.file("a.md", 1)
	b, _ := x.file("b.md", 1)
	inv := x.version(b, 1, true)
	e := func() uuid.UUID { return uuid.New() }
	x.fact("valid b", e(), e(), nil, va)
	x.fact("valid a", e(), e(), nil, va)
	x.fact("invalid z", e(), e(), &inv, va)
	x.fact("invalid y", e(), e(), &inv, va)
	res := x.fact("resolved a", e(), e(), &inv, va)
	x.resolve(res, a, 2)
	got := factTexts(computeFactView(x.g).fileFacts("a.md"))
	want := []string{"invalid y", "invalid z", "valid a", "valid b", "resolved a"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("order = %v, want %v", got, want)
	}

	errText := "graphiti said no"
	for _, c := range []struct {
		name   string
		newest *model.MemoryFactFileState
		state  string
		err    *string
	}{
		{"none", nil, "not_extracted", nil},
		{"pending", &model.MemoryFactFileState{State: model.MemoryGraphStatePending}, "extracting", nil},
		{"failed", &model.MemoryFactFileState{State: model.MemoryGraphFailed, LastError: &errText}, "failed", &errText},
		{"skipped", &model.MemoryFactFileState{State: model.MemoryGraphSkipped, SkipReason: model.MemorySkipTooLarge}, "too_large", nil},
		{"ingested", &model.MemoryFactFileState{State: model.MemoryGraphIngested}, "current", nil},
	} {
		y := newFactFixture()
		y.file("a.md", 0)
		y.g.Files[0].Newest = c.newest
		f := computeFactView(y.g).fileFacts("a.md")
		if f.State != c.state || !reflect.DeepEqual(f.Error, c.err) {
			t.Errorf("%s: state %q error %v, want %q %v", c.name, f.State, f.Error, c.state, c.err)
		}
		if f.FromVersionID != nil || f.FromVersion != 0 {
			t.Errorf("%s: from = %v %d with no ingested version", c.name, f.FromVersionID, f.FromVersion)
		}
	}
	// The failure of a newer version still shows the facts of the last extracted one.
	y := newFactFixture()
	_, vy := y.file("a.md", 1)
	y.g.Files[0].Newest = &model.MemoryFactFileState{VersionID: uuid.New(), Version: 2, State: model.MemoryGraphFailed, LastError: &errText}
	y.fact("kept", uuid.New(), uuid.New(), nil, vy)
	f := computeFactView(y.g).fileFacts("a.md")
	if f.State != "failed" || len(f.Facts) != 1 || f.FromVersion != 1 {
		t.Errorf("failed newer version: %+v", f)
	}
}

// memFacts is a MemoryFactStore of canned results.
type memFacts struct {
	graph  *model.MemoryFactGraph
	status *model.MemoryGraphRepoStatus
	// graphs, when it holds the repository, answers FactGraph instead of graph.
	graphs  map[uuid.UUID]*model.MemoryFactGraph
	retried int
	err     error
	// statusErr, when set, fails only RepoStatus; graphErr, only FactGraph.
	statusErr, graphErr error

	graphCalls, statusCalls, retryCalls, rebuildCalls int

	// Fact search: searchHits answers SearchFacts, which records its argument.
	searchHits  []model.MemoryFactSearchHit
	searchErr   error
	lastSearch  model.MemoryFactSearch
	searchCalls int

	// Proposals: proposals answers GetProposal by ID, open is OpenProposals'
	// answer, statusSets and dues record the writes.
	proposals    map[uuid.UUID]model.MemoryProposal
	open         []model.MemoryProposal
	statusSets   []statusSet
	statusSetErr error
	dues         []time.Time
	dueErr       error
}

type statusSet struct {
	id       uuid.UUID
	from, to string
	user     uuid.UUID
}

func (f *memFacts) GetProposal(_ context.Context, repoID, id uuid.UUID) (*model.MemoryProposal, error) {
	p, ok := f.proposals[id]
	if !ok || p.RepoID != repoID {
		return nil, model.ErrNotFound
	}
	return &p, f.err
}

func (f *memFacts) SetProposalStatus(_ context.Context, id uuid.UUID, from, to string, userID uuid.UUID) error {
	f.statusSets = append(f.statusSets, statusSet{id, from, to, userID})
	return f.statusSetErr
}

func (f *memFacts) OpenProposals(_ context.Context, _ uuid.UUID) ([]model.MemoryProposal, error) {
	return f.open, f.err
}

func (f *memFacts) SetCurationDue(_ context.Context, _ uuid.UUID, at time.Time) error {
	f.dues = append(f.dues, at)
	return f.dueErr
}

func (f *memFacts) RequestRebuild(_ context.Context, _ uuid.UUID) error {
	f.rebuildCalls++
	return f.err
}

func (f *memFacts) RetryFailed(_ context.Context, _ uuid.UUID) (int, error) {
	f.retryCalls++
	return f.retried, f.err
}

func (f *memFacts) RepoStatus(_ context.Context, _ uuid.UUID) (*model.MemoryGraphRepoStatus, error) {
	f.statusCalls++
	if f.statusErr != nil {
		return nil, f.statusErr
	}
	return f.status, f.err
}

func (f *memFacts) FactGraph(_ context.Context, repoID uuid.UUID) (*model.MemoryFactGraph, error) {
	f.graphCalls++
	if f.graphErr != nil {
		return nil, f.graphErr
	}
	if g, ok := f.graphs[repoID]; ok {
		return g, f.err
	}
	return f.graph, f.err
}

func (f *memFacts) SearchFacts(_ context.Context, s model.MemoryFactSearch) ([]model.MemoryFactSearchHit, error) {
	f.searchCalls++
	f.lastSearch = s
	return f.searchHits, f.searchErr
}

type memGraphStatus struct {
	up    bool
	calls int
}

func (g *memGraphStatus) Available(_ context.Context) bool {
	g.calls++
	return g.up
}

// newFactsEnv is newMemEnv with the fact store wired in.
func newFactsEnv(facts *memFacts, status *memGraphStatus) *memEnv {
	e := newMemEnv("")
	deps := MemoryDeps{
		Store: e.store, Repos: e.repos, NamespaceMembers: e.members, ProjectAccess: e.access, Users: e.users,
		Scope: e.scope, NamespaceIDs: e.nsIDs,
	}
	if facts != nil {
		deps.Facts = facts
		deps.GraphStatus = status
	}
	e.svc = NewMemoryService(deps)
	return e
}

func TestMemoryService_FactsDisabled(t *testing.T) {
	e := newFactsEnv(nil, nil)
	ctx := context.Background()
	_, err := e.svc.Facts(ctx, e.info, e.repoID, "a.md")
	if !errors.Is(err, model.ErrNotFound) || errKey(err) != "memory_facts_disabled" {
		t.Errorf("Facts err = %v, want memory_facts_disabled", err)
	}
	if _, err := e.svc.RetryFailedFacts(ctx, e.info, e.repoID); errKey(err) != "memory_facts_disabled" {
		t.Errorf("RetryFailedFacts err = %v, want memory_facts_disabled", err)
	}
	e.info.GlobalRole = model.RoleAdmin
	if err := e.svc.RequestFactsRebuild(ctx, e.info, e.repoID); errKey(err) != "memory_facts_disabled" {
		t.Errorf("RequestFactsRebuild err = %v, want memory_facts_disabled", err)
	}
}

func TestMemoryService_FactsChecksAccessFirst(t *testing.T) {
	e := newFactsEnv(&memFacts{graph: newFactFixture().g}, &memGraphStatus{})
	e.members.member, e.members.err = nil, model.ErrNotFound
	e.access.read = false
	if _, err := e.svc.Facts(context.Background(), e.info, e.repoID, "a.md"); !errors.Is(err, model.ErrNotFound) || errKey(err) != "" {
		t.Errorf("err = %v, want a bare not found for a caller with no access", err)
	}
}

func TestMemoryService_FactsOfAFile(t *testing.T) {
	x := newFactFixture()
	_, va := x.file("notes/a.md", 1)
	x.fact("a fact", uuid.New(), uuid.New(), nil, va)
	e := newFactsEnv(&memFacts{graph: x.g}, &memGraphStatus{})
	ctx := context.Background()
	got, err := e.svc.Facts(ctx, e.info, e.repoID, "notes/a.md")
	if err != nil || got.State != "current" || len(got.Facts) != 1 {
		t.Fatalf("Facts = %+v, %v", got, err)
	}
	if _, err := e.svc.Facts(ctx, e.info, e.repoID, "gone.md"); errKey(err) != "memory_file_not_found" {
		t.Errorf("a file that is not live: err = %v, want memory_file_not_found", err)
	}
	if _, err := e.svc.Facts(ctx, e.info, e.repoID, "../x.md"); !errors.Is(err, model.ErrValidation) {
		t.Errorf("a bad path: err = %v, want a validation error", err)
	}
	boom := errors.New("boom")
	e2 := newFactsEnv(&memFacts{err: boom}, &memGraphStatus{})
	if _, err := e2.svc.Facts(ctx, e2.info, e2.repoID, "a.md"); !errors.Is(err, boom) {
		t.Errorf("store error: err = %v, want boom wrapped", err)
	}
}

func TestMemoryService_ListAddsStatusWhenEnabled(t *testing.T) {
	ctx := context.Background()
	x := newFactFixture()
	a, va := x.file("a.md", 1)
	b, _ := x.file("b.md", 1)
	inv := x.version(b, 1, true)
	x.fact("stale", uuid.New(), uuid.New(), &inv, va)
	_ = a
	facts := &memFacts{graph: x.g, status: &model.MemoryGraphRepoStatus{CaughtUp: true, Total: 9, Done: 7, Failed: 1, OpenProposals: 2}}
	gs := &memGraphStatus{up: true}
	e := newFactsEnv(facts, gs)
	e.store.current = []model.MemoryVersion{memFile("a.md", ""), memFile("b.md", "")}
	set, err := e.svc.List(ctx, e.info, e.repoID, false)
	if err != nil {
		t.Fatal(err)
	}
	if want := (&MemoryFactsStatus{Available: true, CaughtUp: true, VersionsTotal: 9, VersionsDone: 7, Failed: 1}); !reflect.DeepEqual(set.Facts, want) {
		t.Errorf("Facts = %+v, want %+v", set.Facts, want)
	}
	if want := map[string]int{"a.md": 1}; !reflect.DeepEqual(set.InvalidFacts, want) {
		t.Errorf("InvalidFacts = %v, want %v", set.InvalidFacts, want)
	}
	if set.OpenProposals != 2 || set.IndexSource != "ranked" {
		t.Errorf("OpenProposals = %d, IndexSource = %q", set.OpenProposals, set.IndexSource)
	}
	gs.up = false
	if set, _ = e.svc.List(ctx, e.info, e.repoID, false); set.Facts.Available {
		t.Errorf("Available = true after the probe failed")
	}

	// Graphiti switched off: no fact fields, and the probe's stale verdict is never read.
	off := &memGraphStatus{up: true}
	e = newFactsEnv(nil, off)
	e.store.current = []model.MemoryVersion{memFile("a.md", "")}
	set, err = e.svc.List(ctx, e.info, e.repoID, false)
	if err != nil {
		t.Fatal(err)
	}
	if set.Facts != nil || len(set.InvalidFacts) != 0 || set.IndexSource != "frontmatter" || set.OpenProposals != 0 || off.calls != 0 {
		t.Errorf("disabled set = %+v (probe calls %d)", set, off.calls)
	}
}

// A fault in the fact reads must not fail the list: Loom's launch fetch reads it.
func TestMemoryService_ListSurvivesFactsErrors(t *testing.T) {
	boom := errors.New("boom")
	ok := newFactFixture().g
	for _, c := range []struct {
		name  string
		facts *memFacts
	}{
		// RepoStatus succeeds and says caught up, so the ranked index is in reach: only FactGraph fails.
		{"FactGraph fails", &memFacts{graphErr: boom, status: &model.MemoryGraphRepoStatus{CaughtUp: true}}},
		{"RepoStatus fails", &memFacts{graph: ok, statusErr: boom}},
	} {
		e := newFactsEnv(c.facts, &memGraphStatus{up: true})
		e.store.current = []model.MemoryVersion{memFile("a.md", "")}
		set, err := e.svc.List(context.Background(), e.info, e.repoID, false)
		if err != nil {
			t.Errorf("%s: err = %v, want the list", c.name, err)
			continue
		}
		if len(set.Files) != 1 || set.Facts != nil || len(set.InvalidFacts) != 0 || set.OpenProposals != 0 || set.IndexSource != "frontmatter" {
			t.Errorf("%s: set = %+v, want the files with the fact fields degraded", c.name, set)
		}
		if c.name == "FactGraph fails" && c.facts.graphCalls != 1 {
			t.Errorf("%s: FactGraph called %d times, want 1", c.name, c.facts.graphCalls)
		}
	}
	// A failure of the existing list queries still fails the list.
	e := newFactsEnv(&memFacts{graph: ok, status: &model.MemoryGraphRepoStatus{}}, &memGraphStatus{})
	e.store.err = boom
	if _, err := e.svc.List(context.Background(), e.info, e.repoID, false); !errors.Is(err, boom) {
		t.Errorf("store error: err = %v, want boom wrapped", err)
	}
}

func TestMemoryService_RebuildNeedsSystemAdmin(t *testing.T) {
	ctx := context.Background()
	facts := &memFacts{}
	e := newFactsEnv(facts, &memGraphStatus{})
	if err := e.svc.RequestFactsRebuild(ctx, e.info, e.repoID); !errors.Is(err, model.ErrForbidden) {
		t.Errorf("a namespace member: err = %v, want forbidden", err)
	}
	if facts.rebuildCalls != 0 {
		t.Errorf("rebuild requested %d times for a non-admin", facts.rebuildCalls)
	}
	e.info.GlobalRole = model.RoleAdmin
	if err := e.svc.RequestFactsRebuild(ctx, e.info, e.repoID); err != nil || facts.rebuildCalls != 1 {
		t.Errorf("admin: err = %v, rebuild calls %d, want nil and 1", err, facts.rebuildCalls)
	}
	// The repository must exist.
	e.repos.repo, e.repos.err = nil, model.ErrNotFound
	if err := e.svc.RequestFactsRebuild(ctx, e.info, e.repoID); !errors.Is(err, model.ErrNotFound) || facts.rebuildCalls != 1 {
		t.Errorf("unknown repo: err = %v, rebuild calls %d, want not found and 1", err, facts.rebuildCalls)
	}
}

func TestMemoryService_RetryNeedsWrite(t *testing.T) {
	ctx := context.Background()
	facts := &memFacts{retried: 4}
	e := newFactsEnv(facts, &memGraphStatus{})
	e.asProjectMember(false)
	if _, err := e.svc.RetryFailedFacts(ctx, e.info, e.repoID); errKey(err) != "memory_write_forbidden" {
		t.Errorf("viewer: err = %v, want memory_write_forbidden", err)
	}
	if facts.retryCalls != 0 {
		t.Errorf("retried %d times for a viewer", facts.retryCalls)
	}
	e.asProjectMember(true)
	if n, err := e.svc.RetryFailedFacts(ctx, e.info, e.repoID); err != nil || n != 4 {
		t.Errorf("member: n = %d, err = %v, want 4", n, err)
	}
}

type settingGetter struct {
	value string
	err   error
	key   string
}

func (s *settingGetter) Get(_ context.Context, key string) (*model.SystemSetting, error) {
	s.key = key
	if s.err != nil {
		return nil, s.err
	}
	return &model.SystemSetting{Key: key, Value: json.RawMessage(s.value)}, nil
}

func TestSettingGraphStatus(t *testing.T) {
	for _, c := range []struct {
		name string
		s    *settingGetter
		want bool
	}{
		{"true", &settingGetter{value: "true"}, true},
		{"false", &settingGetter{value: "false"}, false},
		{"missing", &settingGetter{err: model.ErrNotFound}, false},
		{"error", &settingGetter{err: errors.New("db down")}, false},
		{"not a bool", &settingGetter{value: `"yes"`}, false},
	} {
		if got := NewSettingGraphStatus(c.s).Available(context.Background()); got != c.want {
			t.Errorf("%s: Available = %v, want %v", c.name, got, c.want)
		}
		if c.s.key != model.SettingGraphitiAvailable {
			t.Errorf("%s: read key %q", c.name, c.s.key)
		}
	}
}

func TestFactView_StatusOfCurrentValidFact(t *testing.T) {
	x := newFactFixture()
	_, v1 := x.file("a.md", 1)
	e1, e2 := uuid.New(), uuid.New()
	id := x.fact("x", e1, e2, nil, v1)
	got, ok := computeFactView(x.g).status(id)
	if !ok {
		t.Fatalf("status ok = false, want true")
	}
	if !got.Fact.Valid || got.Fact.Resolved {
		t.Errorf("Valid = %v, Resolved = %v, want true and false", got.Fact.Valid, got.Fact.Resolved)
	}
	if want := []string{"a.md"}; !reflect.DeepEqual(got.CurrentIn, want) {
		t.Errorf("CurrentIn = %v, want %v", got.CurrentIn, want)
	}
	if want := []MemoryFactSource{{Path: "a.md", Version: 1, VersionID: v1}}; !reflect.DeepEqual(got.Fact.Sources, want) {
		t.Errorf("Sources = %+v, want %+v", got.Fact.Sources, want)
	}
}

func TestFactView_StatusOfHistoricalFact(t *testing.T) {
	x := newFactFixture()
	a, _ := x.file("a.md", 2)
	v1 := x.version(a, 1, true)
	e1, e2 := uuid.New(), uuid.New()
	id := x.fact("old", e1, e2, nil, v1)
	got, ok := computeFactView(x.g).status(id)
	if !ok {
		t.Fatalf("status ok = false, want true")
	}
	if !got.Fact.Valid {
		t.Errorf("Valid = false, want true")
	}
	if got.CurrentIn == nil || len(got.CurrentIn) != 0 {
		t.Errorf("CurrentIn = %#v, want non-nil and empty", got.CurrentIn)
	}
	if want := []MemoryFactSource{{Path: "a.md", Version: 1, VersionID: v1}}; !reflect.DeepEqual(got.Fact.Sources, want) {
		t.Errorf("Sources = %+v, want %+v", got.Fact.Sources, want)
	}
}

func TestFactView_StatusOfInvalidFactNamesReplacement(t *testing.T) {
	x := newFactFixture()
	_, va := x.file("a.md", 1)
	_, vb := x.file("b.md", 1)
	e1, e2 := uuid.New(), uuid.New()
	old := x.fact("db: dev", e1, e2, &vb, va)
	x.fact("db: worktree", e1, uuid.New(), nil, vb)
	got, ok := computeFactView(x.g).status(old)
	if !ok {
		t.Fatalf("status ok = false, want true")
	}
	if got.Fact.Valid {
		t.Errorf("Valid = true, want false")
	}
	if want := (&MemoryFactSource{Path: "b.md", Version: 1, VersionID: vb}); !reflect.DeepEqual(got.Fact.InvalidatedBy, want) {
		t.Errorf("InvalidatedBy = %+v, want %+v", got.Fact.InvalidatedBy, want)
	}
	var texts []string
	for _, r := range got.Fact.ReplacedBy {
		texts = append(texts, r.Fact)
	}
	if want := []string{"db: worktree"}; !reflect.DeepEqual(texts, want) {
		t.Errorf("replacements = %v, want %v", texts, want)
	}
	if want := []string{"a.md"}; !reflect.DeepEqual(got.CurrentIn, want) {
		t.Errorf("CurrentIn = %v, want %v", got.CurrentIn, want)
	}
}

func TestFactView_StatusIgnoresDeletedInvalidator(t *testing.T) {
	x := newFactFixture()
	_, va := x.file("a.md", 1)
	b, _ := x.file("b.md", 1)
	vb := x.version(b, 1, false)
	id := x.fact("db: dev", uuid.New(), uuid.New(), &vb, va)
	got, ok := computeFactView(x.g).status(id)
	if !ok {
		t.Fatalf("status ok = false, want true")
	}
	if !got.Fact.Valid || got.Fact.InvalidatedBy != nil {
		t.Errorf("Valid = %v, InvalidatedBy = %+v, want true and nil", got.Fact.Valid, got.Fact.InvalidatedBy)
	}
}

func TestFactView_StatusOfResolvedFactIsHistorical(t *testing.T) {
	x := newFactFixture()
	a, v2 := x.file("a.md", 2)
	id := x.fact("x", uuid.New(), uuid.New(), nil, v2)
	x.resolve(id, a, 3)
	got, ok := computeFactView(x.g).status(id)
	if !ok {
		t.Fatalf("status ok = false, want true")
	}
	if got.CurrentIn == nil || len(got.CurrentIn) != 0 {
		t.Errorf("CurrentIn = %#v, want non-nil and empty", got.CurrentIn)
	}
	if got.Fact.Resolved {
		t.Errorf("Resolved = true, want always false")
	}
}

func TestFactView_StatusUnknownFact(t *testing.T) {
	x := newFactFixture()
	x.file("a.md", 1)
	if _, ok := computeFactView(x.g).status(uuid.New()); ok {
		t.Errorf("status of an unknown fact: ok = true, want false")
	}
}
