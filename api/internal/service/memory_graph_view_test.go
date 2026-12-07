package service

import (
	"context"
	"errors"
	"sort"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

func graphFactByID(t *testing.T, g *MemoryGraph, id uuid.UUID) MemoryGraphFact {
	t.Helper()
	for _, f := range g.Facts {
		if f.ID == id {
			return f
		}
	}
	t.Fatalf("fact %v not in the graph", id)
	return MemoryGraphFact{}
}

func TestBuildMemoryGraph_StatusMatchesFactView(t *testing.T) {
	x := newFactFixture()
	fa, va2 := x.file("a.md", 2)
	va1 := x.version(fa, 1, true)
	fb, vb := x.file("b.md", 1)
	deadB := x.version(fb, 2, false)
	e1, e2 := uuid.New(), uuid.New()
	current := x.fact("current", e1, e2, nil, va2)
	older := x.fact("older", e1, e2, nil, va1)
	invalid := x.fact("invalid", e1, e2, &vb, va2)
	deletedInv := x.fact("deleted invalidator", e1, e2, &deadB, va2)
	resolved := x.fact("resolved", e1, e2, nil, va2)
	x.resolve(resolved, fa, 3)

	g := buildMemoryGraph(x.g)

	if f := graphFactByID(t, g, current); len(f.CurrentIn) != 1 || f.CurrentIn[0] != "a.md" || !f.Valid {
		t.Errorf("current = %+v, want current in a.md and valid", f)
	}
	if f := graphFactByID(t, g, older); f.CurrentIn == nil || len(f.CurrentIn) != 0 || !f.Valid {
		t.Errorf("older = %+v, want a non-nil empty CurrentIn and valid", f)
	}
	if f := graphFactByID(t, g, invalid); f.Valid || f.InvalidatedBy == nil || f.InvalidatedBy.Path != "b.md" {
		t.Errorf("invalid = %+v, want invalid by b.md", f)
	}
	if f := graphFactByID(t, g, deletedInv); !f.Valid || f.InvalidatedBy != nil {
		t.Errorf("deletedInv = %+v, want valid with no invalidator", f)
	}
	if f := graphFactByID(t, g, resolved); f.CurrentIn == nil || len(f.CurrentIn) != 0 {
		t.Errorf("resolved CurrentIn = %v, want empty", f.CurrentIn)
	}
	for _, f := range g.Facts {
		if f.Resolved {
			t.Errorf("fact %q has Resolved set", f.Fact)
		}
	}
	for _, ff := range computeFactView(x.g).fileFacts("a.md").Facts {
		if ff.Resolved {
			continue // the panel lists it, but it is no longer current in a.md
		}
		got := graphFactByID(t, g, ff.ID)
		if len(got.CurrentIn) == 0 || got.CurrentIn[0] != "a.md" {
			t.Errorf("fact %q is current in a.md but CurrentIn = %v", ff.Fact, got.CurrentIn)
		}
		if got.Valid != ff.Valid {
			t.Errorf("fact %q: Valid = %v, the facts panel says %v", ff.Fact, got.Valid, ff.Valid)
		}
	}
}

func TestBuildMemoryGraph_EntitiesNamedByNewestFact(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	x := newFactFixture()
	e, other := uuid.New(), uuid.New()
	x.fact("one", e, other, nil)
	x.fact("two", other, e, nil)
	x.g.Facts[0].SourceEntity, x.g.Facts[0].TargetEntity, x.g.Facts[0].UpdatedAt = "Postgres", "Other", t0
	x.g.Facts[1].SourceEntity, x.g.Facts[1].TargetEntity, x.g.Facts[1].UpdatedAt = "Other", "PostgreSQL", t0.Add(time.Hour)

	g := buildMemoryGraph(x.g)
	if len(g.Entities) != 2 {
		t.Fatalf("entities = %+v, want 2", g.Entities)
	}
	for _, en := range g.Entities {
		if en.ID == e && en.Name != "PostgreSQL" {
			t.Errorf("entity name = %q, want PostgreSQL", en.Name)
		}
	}
}

func TestBuildMemoryGraph_EntityNameTieBreaksOnFactID(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	x := newFactFixture()
	e, other := uuid.New(), uuid.New()
	id1 := x.fact("one", e, other, nil)
	id2 := x.fact("two", e, other, nil)
	x.g.Facts[0].SourceEntity, x.g.Facts[0].TargetEntity, x.g.Facts[0].UpdatedAt = "First", "O", t0
	x.g.Facts[1].SourceEntity, x.g.Facts[1].TargetEntity, x.g.Facts[1].UpdatedAt = "Second", "O", t0
	want := "First"
	if id2.String() > id1.String() {
		want = "Second"
	}
	for i := 0; i < 20; i++ {
		x.g.Facts[0], x.g.Facts[1] = x.g.Facts[1], x.g.Facts[0]
		g := buildMemoryGraph(x.g)
		for _, en := range g.Entities {
			if en.ID == e && en.Name != want {
				t.Fatalf("call %d: name = %q, want %q", i, en.Name, want)
			}
		}
	}
}

func TestBuildMemoryGraph_CarriesEdgeFields(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	t1 := t0.Add(time.Hour)
	x := newFactFixture()
	s, tg := uuid.New(), uuid.New()
	id := x.fact("uses", s, tg, nil)
	x.g.Facts[0].Relation = "USES"
	x.g.Facts[0].ValidAt, x.g.Facts[0].InvalidAt = &t0, &t1
	loop := uuid.New()
	x.fact("self", loop, loop, nil)

	g := buildMemoryGraph(x.g)
	f := graphFactByID(t, g, id)
	if f.Relation != "USES" || f.SourceEntityID != s || f.TargetEntityID != tg {
		t.Errorf("fact = %+v, want USES between s and tg", f)
	}
	if f.ValidAt == nil || !f.ValidAt.Equal(t0) || f.InvalidAt == nil || !f.InvalidAt.Equal(t1) {
		t.Errorf("times = %v, %v, want %v, %v", f.ValidAt, f.InvalidAt, t0, t1)
	}
	if len(g.Entities) != 3 {
		t.Errorf("entities = %+v, want 3 (a self-loop adds one)", g.Entities)
	}
}

func TestBuildMemoryGraph_SortedAndNeverNil(t *testing.T) {
	empty := buildMemoryGraph(newFactFixture().g)
	if empty.Entities == nil || empty.Facts == nil || len(empty.Entities) != 0 || len(empty.Facts) != 0 {
		t.Errorf("empty graph = %+v, want non-nil empty slices", empty)
	}

	x := newFactFixture()
	for i, names := range [][2]string{{"Zed", "Alpha"}, {"Alpha", "Mid"}, {"Same", "Same2"}, {"Same", "Same2"}} {
		x.fact("f", uuid.New(), uuid.New(), nil)
		x.g.Facts[i].SourceEntity, x.g.Facts[i].TargetEntity = names[0], names[1]
	}
	g := buildMemoryGraph(x.g)
	if !sort.SliceIsSorted(g.Entities, func(i, j int) bool {
		a, b := g.Entities[i], g.Entities[j]
		if a.Name != b.Name {
			return a.Name < b.Name
		}
		return a.ID.String() < b.ID.String()
	}) {
		t.Errorf("entities not sorted by name then ID: %+v", g.Entities)
	}
	if !sort.SliceIsSorted(g.Facts, func(i, j int) bool { return g.Facts[i].ID.String() < g.Facts[j].ID.String() }) {
		t.Errorf("facts not sorted by ID")
	}
	if len(g.Entities) != 8 || len(g.Facts) != 4 {
		t.Errorf("got %d entities and %d facts, want 8 and 4", len(g.Entities), len(g.Facts))
	}
}

func TestBuildMemoryGraph_ExtractingWhileANewestVersionIsPending(t *testing.T) {
	x := newFactFixture()
	if buildMemoryGraph(x.g).Extracting {
		t.Errorf("a graph with no files is extracting")
	}
	x.file("ingested.md", 2)
	failed, _ := x.file("failed.md", 1)
	x.g.Files[len(x.g.Files)-1].Newest = &model.MemoryFactFileState{VersionID: failed.CurrentVersionID, Version: 2, State: model.MemoryGraphFailed}
	skipped, _ := x.file("skipped.md", 0)
	x.g.Files[len(x.g.Files)-1].Newest = &model.MemoryFactFileState{VersionID: skipped.CurrentVersionID, Version: 1, State: model.MemoryGraphSkipped}
	x.file("never.md", 0)
	if buildMemoryGraph(x.g).Extracting {
		t.Errorf("Extracting with no pending newest version")
	}

	pending, _ := x.file("pending.md", 1)
	x.g.Files[len(x.g.Files)-1].Newest = &model.MemoryFactFileState{VersionID: pending.CurrentVersionID, Version: 2, State: model.MemoryGraphStatePending}
	if !buildMemoryGraph(x.g).Extracting {
		t.Errorf("not Extracting while pending.md's newest version is pending")
	}
}

func TestMemoryService_GraphDisabled(t *testing.T) {
	e := newFactsEnv(nil, nil)
	_, err := e.svc.Graph(context.Background(), e.info, e.repoID)
	if !errors.Is(err, model.ErrNotFound) || errKey(err) != "memory_facts_disabled" {
		t.Errorf("Graph err = %v, want memory_facts_disabled", err)
	}
}

func TestMemoryService_GraphChecksAccessFirst(t *testing.T) {
	e := newFactsEnv(&memFacts{graph: newFactFixture().g}, &memGraphStatus{})
	e.members.member, e.members.err = nil, model.ErrNotFound
	e.access.read = false
	if _, err := e.svc.Graph(context.Background(), e.info, e.repoID); !errors.Is(err, model.ErrNotFound) || errKey(err) != "" {
		t.Errorf("err = %v, want a bare not found for a caller with no access", err)
	}
}

func TestMemoryService_GraphStoreError(t *testing.T) {
	boom := errors.New("boom")
	e := newFactsEnv(&memFacts{err: boom}, &memGraphStatus{})
	if _, err := e.svc.Graph(context.Background(), e.info, e.repoID); !errors.Is(err, boom) {
		t.Errorf("err = %v, want boom wrapped", err)
	}
}

func TestMemoryService_GraphOfFacts(t *testing.T) {
	x := newFactFixture()
	_, va := x.file("a.md", 1)
	x.fact("a fact", uuid.New(), uuid.New(), nil, va)
	e := newFactsEnv(&memFacts{graph: x.g}, &memGraphStatus{})
	g, err := e.svc.Graph(context.Background(), e.info, e.repoID)
	if err != nil || len(g.Facts) != 1 || len(g.Entities) != 2 {
		t.Fatalf("Graph = %+v, %v", g, err)
	}
}
