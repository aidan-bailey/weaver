package service

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

// memEmbedder is a MemoryQueryEmbedder of a canned answer. It records each
// call's text and the deadline of the context it got.
type memEmbedder struct {
	vec   []float32
	err   error
	texts []string
	// deadlines holds each call's context deadline; started is when the
	// first call began.
	deadlines []time.Time
	hasDL     []bool
	started   time.Time
}

func (m *memEmbedder) Embed(ctx context.Context, text string) ([]float32, error) {
	if len(m.texts) == 0 {
		m.started = time.Now()
	}
	m.texts = append(m.texts, text)
	dl, ok := ctx.Deadline()
	m.deadlines, m.hasDL = append(m.deadlines, dl), append(m.hasDL, ok)
	return m.vec, m.err
}

func vec768() []float32 {
	v := make([]float32, model.MemoryEmbeddingDim)
	for i := range v {
		v[i] = float32(i) / 1000
	}
	return v
}

const testEmbeddingModel = "nomic-embed-text"

// newFactSearchEnv is a facts env whose service embeds queries with emb
// (nil: no embedder), where the status says the repository is caught up.
func newFactSearchEnv(facts *memFacts, emb *memEmbedder) *memEnv {
	if facts.status == nil {
		facts.status = &model.MemoryGraphRepoStatus{CaughtUp: true, Total: 1}
	}
	e := newFactsEnv(facts, &memGraphStatus{up: true})
	deps := MemoryDeps{
		Store: e.store, Repos: e.repos, NamespaceMembers: e.members, ProjectAccess: e.access, Users: e.users,
		Scope: e.scope, NamespaceIDs: e.nsIDs, Facts: facts, GraphStatus: &memGraphStatus{up: true},
		EmbeddingModel: testEmbeddingModel,
	}
	if emb != nil {
		deps.Embedder = emb
	}
	e.svc = NewMemoryService(deps)
	return e
}

func TestMemoryFactSearch_OffWithoutGraphiti(t *testing.T) {
	e := newMemEnv("")
	res, err := e.svc.Search(context.Background(), e.info, "x", &e.repoID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if res.Facts.Mode != MemoryFactModeOff || res.Facts.Hits == nil || len(res.Facts.Hits) != 0 {
		t.Errorf("Facts = %#v, want mode off and non-nil empty hits", res.Facts)
	}
}

func TestMemoryFactSearch_CatchingUpForOneRepo(t *testing.T) {
	facts := &memFacts{status: &model.MemoryGraphRepoStatus{CaughtUp: false, Total: 3}}
	emb := &memEmbedder{vec: vec768()}
	e := newFactSearchEnv(facts, emb)
	res, err := e.svc.Search(context.Background(), e.info, "x", &e.repoID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if res.Facts.Mode != MemoryFactModeCatchingUp || res.Facts.Hits == nil || len(res.Facts.Hits) != 0 {
		t.Errorf("Facts = %#v, want catching_up and no hits", res.Facts)
	}
	if facts.searchCalls != 0 || len(emb.texts) != 0 {
		t.Errorf("searchCalls = %d, embed calls = %d, want 0 and 0", facts.searchCalls, len(emb.texts))
	}
}

func TestMemoryFactSearch_EmptyRepoIsNotCatchingUp(t *testing.T) {
	facts := &memFacts{status: &model.MemoryGraphRepoStatus{CaughtUp: false, Total: 0}}
	e := newFactSearchEnv(facts, &memEmbedder{vec: vec768()})
	res, err := e.svc.Search(context.Background(), e.info, "x", &e.repoID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if res.Facts.Mode != MemoryFactModeHybrid || facts.searchCalls != 1 {
		t.Errorf("mode = %q, searchCalls = %d, want hybrid and 1", res.Facts.Mode, facts.searchCalls)
	}
}

func TestMemoryFactSearch_HybridPassesVectorAndScope(t *testing.T) {
	facts := &memFacts{}
	emb := &memEmbedder{vec: vec768()}
	e := newFactSearchEnv(facts, emb)
	p1, p2, n1 := uuid.New(), uuid.New(), uuid.New()
	e.scope.scope = &model.ProjectScope{Projects: []model.ScopedProject{{ProjectID: p1}, {ProjectID: p2}}}
	e.nsIDs.ids = []uuid.UUID{n1}
	res, err := e.svc.Search(context.Background(), e.info, "rollback", nil, 7)
	if err != nil {
		t.Fatal(err)
	}
	got, files := facts.lastSearch, e.store.lastSearch
	if res.Facts.Mode != MemoryFactModeHybrid {
		t.Errorf("mode = %q, want hybrid", res.Facts.Mode)
	}
	if !reflect.DeepEqual(got.Vector, vec768()) || got.Model != "nomic-embed-text" || got.Pool != 51 || got.MinSimilarity != 0.5 || got.Limit != 8 {
		t.Errorf("search = vector len %d, model %q, pool %d, min %v, limit %d", len(got.Vector), got.Model, got.Pool, got.MinSimilarity, got.Limit)
	}
	if got.Query != files.Query || got.Query != "rollback" || got.RepoID != nil || got.All != files.All ||
		!reflect.DeepEqual(got.ProjectIDs, files.ProjectIDs) || !reflect.DeepEqual(got.NamespaceIDs, files.NamespaceIDs) {
		t.Errorf("fact search scope = %+v, file search = %+v, want the same", got.MemorySearch, files)
	}
	if len(emb.texts) != 1 || emb.texts[0] != "rollback" {
		t.Errorf("embedded %v, want [rollback]", emb.texts)
	}
}

func TestMemoryFactSearch_KeywordWhenEmbedFails(t *testing.T) {
	facts := &memFacts{}
	e := newFactSearchEnv(facts, &memEmbedder{err: errors.New("ollama down")})
	res, err := e.svc.Search(context.Background(), e.info, "x", &e.repoID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if res.Facts.Mode != MemoryFactModeKeyword || facts.searchCalls != 1 || facts.lastSearch.Vector != nil {
		t.Errorf("mode = %q, searchCalls = %d, vector = %v, want keyword, 1 and nil", res.Facts.Mode, facts.searchCalls, facts.lastSearch.Vector)
	}
}

func TestMemoryFactSearch_KeywordWithoutEmbedder(t *testing.T) {
	facts := &memFacts{}
	e := newFactSearchEnv(facts, nil)
	res, err := e.svc.Search(context.Background(), e.info, "x", &e.repoID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if res.Facts.Mode != MemoryFactModeKeyword || facts.lastSearch.Vector != nil {
		t.Errorf("mode = %q, vector = %v, want keyword and nil", res.Facts.Mode, facts.lastSearch.Vector)
	}
}

func TestMemoryFactSearch_WrongDimensionIsKeyword(t *testing.T) {
	facts := &memFacts{}
	e := newFactSearchEnv(facts, &memEmbedder{vec: make([]float32, 1024)})
	res, err := e.svc.Search(context.Background(), e.info, "x", &e.repoID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if res.Facts.Mode != MemoryFactModeKeyword || facts.lastSearch.Vector != nil {
		t.Errorf("mode = %q, vector len %d, want keyword and nil", res.Facts.Mode, len(facts.lastSearch.Vector))
	}
}

func TestMemoryFactSearch_EmbedHasTimeout(t *testing.T) {
	emb := &memEmbedder{vec: vec768()}
	e := newFactSearchEnv(&memFacts{}, emb)
	if _, err := e.svc.Search(context.Background(), e.info, "x", &e.repoID, 0); err != nil {
		t.Fatal(err)
	}
	if len(emb.hasDL) != 1 || !emb.hasDL[0] {
		t.Fatalf("embed context has no deadline: %v", emb.hasDL)
	}
	if late := emb.deadlines[0].Sub(emb.started); late > 2*time.Second {
		t.Errorf("deadline is %v after the call started, want at most 2s", late)
	}
}

// statusFixture is a graph with an invalid fact, its replacement and a valid one.
func statusFixture() (g *model.MemoryFactGraph, invalid, replacement, valid uuid.UUID) {
	x := newFactFixture()
	_, va := x.file("a.md", 1)
	_, vb := x.file("b.md", 1)
	e1 := uuid.New()
	invalid = x.fact("db: dev", e1, uuid.New(), &vb, va)
	replacement = x.fact("db: worktree", e1, uuid.New(), nil, vb)
	valid = x.fact("deploys go through the queue", uuid.New(), uuid.New(), nil, va)
	return x.g, invalid, replacement, valid
}

func hitOf(repoID, factID uuid.UUID) model.MemoryFactSearchHit {
	return model.MemoryFactSearchHit{FactID: factID, RepoID: repoID, RepoName: "weaver", NamespaceSlug: "aidan"}
}

func TestMemoryFactSearch_StatusFromGraph(t *testing.T) {
	g, invalid, _, valid := statusFixture()
	facts := &memFacts{graph: g}
	e := newFactSearchEnv(facts, &memEmbedder{vec: vec768()})
	facts.searchHits = []model.MemoryFactSearchHit{hitOf(e.repoID, invalid), hitOf(e.repoID, valid)}
	res, err := e.svc.Search(context.Background(), e.info, "db", &e.repoID, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Facts.Hits) != 2 {
		t.Fatalf("hits = %d, want 2", len(res.Facts.Hits))
	}
	h := res.Facts.Hits[0]
	if h.Fact.ID != invalid || h.Fact.Valid || len(h.Fact.ReplacedBy) != 1 || h.Fact.ReplacedBy[0].Fact != "db: worktree" {
		t.Errorf("hit 0 fact = %+v, want the invalid fact replaced by db: worktree", h.Fact)
	}
	if h.RepoName != "weaver" || h.NamespaceSlug != "aidan" || h.RepoID != e.repoID || h.CurrentIn == nil {
		t.Errorf("hit 0 = %+v, want repo weaver, slug aidan, non-nil CurrentIn", h)
	}
	if res.Facts.Hits[1].Fact.ID != valid || !res.Facts.Hits[1].Fact.Valid {
		t.Errorf("hit 1 = %+v, want the valid fact, order kept", res.Facts.Hits[1])
	}
}

func TestMemoryFactSearch_DropsFactMissingFromGraph(t *testing.T) {
	g, _, _, valid := statusFixture()
	facts := &memFacts{graph: g}
	e := newFactSearchEnv(facts, &memEmbedder{vec: vec768()})
	facts.searchHits = []model.MemoryFactSearchHit{hitOf(e.repoID, uuid.New()), hitOf(e.repoID, valid)}
	res, err := e.svc.Search(context.Background(), e.info, "x", &e.repoID, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Facts.Hits) != 1 || res.Facts.Hits[0].Fact.ID != valid || res.Facts.Truncated {
		t.Errorf("Facts = %+v, want only the known fact, not truncated", res.Facts)
	}
}

func TestMemoryFactSearch_TruncatedAtLimit(t *testing.T) {
	g, invalid, replacement, valid := statusFixture()
	facts := &memFacts{graph: g}
	e := newFactSearchEnv(facts, &memEmbedder{vec: vec768()})
	facts.searchHits = []model.MemoryFactSearchHit{hitOf(e.repoID, invalid), hitOf(e.repoID, replacement), hitOf(e.repoID, valid)}
	res, err := e.svc.Search(context.Background(), e.info, "x", &e.repoID, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Facts.Hits) != 2 || !res.Facts.Truncated {
		t.Errorf("hits = %d, truncated = %v, want 2 and true", len(res.Facts.Hits), res.Facts.Truncated)
	}
}

func TestMemoryFactSearch_OneGraphReadPerRepo(t *testing.T) {
	g1, a1, b1, _ := statusFixture()
	g2, a2, _, _ := statusFixture()
	repo1, repo2 := uuid.New(), uuid.New()
	facts := &memFacts{graphs: map[uuid.UUID]*model.MemoryFactGraph{repo1: g1, repo2: g2}}
	e := newFactSearchEnv(facts, &memEmbedder{vec: vec768()})
	e.info.GlobalRole = model.RoleAdmin
	e.scope.scope = &model.ProjectScope{AllProjects: true}
	facts.searchHits = []model.MemoryFactSearchHit{hitOf(repo1, a1), hitOf(repo2, a2), hitOf(repo1, b1)}
	res, err := e.svc.Search(context.Background(), e.info, "x", nil, 10)
	if err != nil {
		t.Fatal(err)
	}
	if facts.graphCalls != 2 || len(res.Facts.Hits) != 3 {
		t.Errorf("graphCalls = %d, hits = %d, want 2 and 3", facts.graphCalls, len(res.Facts.Hits))
	}
}

func TestMemoryFactSearch_EmptyScopeSearchesNothing(t *testing.T) {
	facts := &memFacts{}
	emb := &memEmbedder{vec: vec768()}
	e := newFactSearchEnv(facts, emb)
	e.info = &model.AuthInfo{UserID: uuid.New(), KeyType: model.KeyTypeSystem}
	res, err := e.svc.Search(context.Background(), e.info, "x", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	if res.Facts.Mode != MemoryFactModeHybrid || res.Facts.Hits == nil || len(res.Facts.Hits) != 0 {
		t.Errorf("Facts = %#v, want hybrid and non-nil empty hits", res.Facts)
	}
	if facts.searchCalls != 0 || len(emb.texts) != 0 {
		t.Errorf("searchCalls = %d, embed calls = %d, want 0 and 0", facts.searchCalls, len(emb.texts))
	}

	// A user with no namespaces and no projects also searches nothing.
	e.info = &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleUser}
	res, err = e.svc.Search(context.Background(), e.info, "x", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	if res.Facts.Mode != MemoryFactModeHybrid || facts.searchCalls != 0 || len(emb.texts) != 0 {
		t.Errorf("no-scope user: mode = %q, searchCalls = %d, embed calls = %d, want hybrid, 0, 0", res.Facts.Mode, facts.searchCalls, len(emb.texts))
	}
}

func TestMemoryFactSearch_EmptyScopeWithoutGraphitiIsOff(t *testing.T) {
	e := newMemEnv("")
	e.info = &model.AuthInfo{UserID: uuid.New(), KeyType: model.KeyTypeSystem}
	res, err := e.svc.Search(context.Background(), e.info, "x", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	if res.Facts.Mode != MemoryFactModeOff || res.Facts.Hits == nil {
		t.Errorf("Facts = %#v, want off with non-nil hits", res.Facts)
	}
}

func TestMemoryFactSearch_StoreErrorsKeepFileHits(t *testing.T) {
	boom := errors.New("boom")
	g, _, _, valid := statusFixture()
	cases := map[string]func(f *memFacts){
		"SearchFacts": func(f *memFacts) { f.searchErr = boom },
		"FactGraph":   func(f *memFacts) { f.graphErr = boom },
		"RepoStatus":  func(f *memFacts) { f.statusErr = boom },
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			facts := &memFacts{graph: g}
			e := newFactSearchEnv(facts, &memEmbedder{vec: vec768()})
			facts.searchHits = []model.MemoryFactSearchHit{hitOf(e.repoID, valid)}
			fileHits := []model.MemorySearchHit{{Version: model.MemoryVersion{Path: "a.md", Version: 1}, Snippet: "s"}}
			e.store.searchHits = fileHits
			setup(facts)
			res, err := e.svc.Search(context.Background(), e.info, "x", &e.repoID, 0)
			if err != nil {
				t.Fatalf("err = %v, want none: the file hits survive", err)
			}
			if !reflect.DeepEqual(res.Hits, fileHits) {
				t.Errorf("Hits = %#v, want the file hits %#v", res.Hits, fileHits)
			}
			if res.Facts.Mode != MemoryFactModeOff || res.Facts.Hits == nil || len(res.Facts.Hits) != 0 || res.Facts.Truncated {
				t.Errorf("Facts = %#v, want mode off and non-nil empty hits", res.Facts)
			}
		})
	}
}
