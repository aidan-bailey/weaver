package service

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/graphiti"
	"github.com/aidan-bailey/weaver/internal/model"
)

func TestDetectIssues_InvalidAndDuplicate(t *testing.T) {
	x := newFactFixture()
	_, va := x.file("a.md", 1)
	b, vb := x.file("b.md", 1)
	_, vc := x.file("c.md", 1)
	e1, e2 := uuid.New(), uuid.New()

	// A fact current in file a that file c's version invalidated.
	inv := x.fact("old claim", e1, e2, &vc, va)
	// A valid fact stated in both a and b.
	dup := x.fact("stated twice", e1, e2, nil, va, vb)
	// An invalid fact whose pair was resolved by a curation: no issue.
	resolved := x.fact("settled", e1, e2, &vc, vb)
	x.resolve(resolved, b, 2)

	v := computeFactView(x.g)
	got := detectIssues(v, x.g)

	wantInvalid := fmt.Sprintf("invalid:%s:%s", inv, vc)
	ids := []string{va.String(), vb.String()}
	sort.Strings(ids)
	wantDup := fmt.Sprintf("duplicate:%s:%s", dup, strings.Join(ids, ","))
	want := []curationIssue{
		{Key: wantInvalid, Kind: "invalid", FactID: inv, Paths: []string{"a.md"}},
		{Key: wantDup, Kind: "duplicate", FactID: dup, Paths: []string{"a.md", "b.md"}},
	}
	sort.Slice(want, func(i, j int) bool { return want[i].Key < want[j].Key })
	if !reflect.DeepEqual(got, want) {
		t.Errorf("issues = %+v\nwant     %+v", got, want)
	}
}

func TestDetectIssues_StickyInvalidStillIssue(t *testing.T) {
	// The invalidating version's file moved on, but the fact is still stated in
	// a's latest ingested version: it stays an issue until resolved.
	x := newFactFixture()
	_, va := x.file("a.md", 1)
	b, vb2 := x.file("b.md", 2)
	vb1 := x.version(b, 1, true)
	_ = vb2
	f := x.fact("old claim", uuid.New(), uuid.New(), &vb1, va)
	got := detectIssues(computeFactView(x.g), x.g)
	if len(got) != 1 || got[0].FactID != f || got[0].Kind != "invalid" || got[0].Key != fmt.Sprintf("invalid:%s:%s", f, vb1) {
		t.Errorf("issues = %+v, want one invalid issue for the fact", got)
	}
}

func TestGroupIssues_BySortedPaths(t *testing.T) {
	is := func(key string, paths ...string) curationIssue {
		return curationIssue{Key: key, Kind: "invalid", Paths: paths}
	}
	got := groupIssues([]curationIssue{
		is("d", "b.md", "a.md"),
		is("c", "c.md"),
		is("b", "a.md", "b.md"),
		is("a", "c.md"),
	})
	var keys [][]string
	for _, g := range got {
		var ks []string
		for _, i := range g {
			ks = append(ks, i.Key)
		}
		keys = append(keys, ks)
	}
	// Groups by first key: {a, c} (c.md) then {b, d} (a.md, b.md).
	if want := [][]string{{"a", "c"}, {"b", "d"}}; !reflect.DeepEqual(keys, want) {
		t.Errorf("groups = %v, want %v", keys, want)
	}
	if len(groupIssues(nil)) != 0 {
		t.Errorf("no issues made a group")
	}
}

func memVersion(path, content string) model.MemoryVersion {
	return model.MemoryVersion{ID: uuid.New(), FileID: uuid.New(), Path: path, Version: 3, Content: &content}
}

func TestValidateDraft(t *testing.T) {
	const doc = "---\nname: Alpha\ndescription: d\n---\nbody\n"
	base := map[string]model.MemoryVersion{
		"a.md":     memVersion("a.md", doc),
		"plain.md": memVersion("plain.md", "no frontmatter\n"),
	}
	tests := []struct {
		name    string
		files   []graphiti.DraftFile
		wantErr bool
		want    []string // paths kept
	}{
		{"unknown path", []graphiti.DraftFile{{Path: "zzz.md", Content: "x"}}, true, nil},
		{"too big", []graphiti.DraftFile{{Path: "a.md", Content: "---\nname: Alpha\n---\n" + strings.Repeat("x", MemoryMaxContentBytes)}}, true, nil},
		{"name changed", []graphiti.DraftFile{{Path: "a.md", Content: "---\nname: Beta\n---\nbody\n"}}, true, nil},
		{"frontmatter dropped", []graphiti.DraftFile{{Path: "a.md", Content: "body only\n"}}, true, nil},
		{"frontmatter unclosed", []graphiti.DraftFile{{Path: "a.md", Content: "---\nname: Alpha\nbody\n"}}, true, nil},
		{"same path twice", []graphiti.DraftFile{
			{Path: "a.md", Content: "---\nname: Alpha\n---\nnew\n"}, {Path: "a.md", Content: "---\nname: Alpha\n---\nnewer\n"}}, true, nil},
		{"identical dropped", []graphiti.DraftFile{{Path: "a.md", Content: doc}}, false, []string{}},
		{"ok", []graphiti.DraftFile{
			{Path: "a.md", Content: "---\nname: Alpha\ndescription: d\n---\nfixed\n"},
			{Path: "plain.md", Content: "fixed plain\n"}}, false, []string{"a.md", "plain.md"}},
		{"nothing drafted", nil, false, []string{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := validateDraft(base, &graphiti.DraftResult{Files: tt.files})
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if tt.wantErr {
				return
			}
			if got == nil {
				t.Fatalf("got nil, want an empty slice")
			}
			paths := []string{}
			for _, f := range got {
				paths = append(paths, f.Path)
				b := base[f.Path]
				if f.FileID != b.FileID || f.BaseVersionID != b.ID || f.BaseVersion != b.Version {
					t.Errorf("file %+v does not carry the base's identity %+v", f, b)
				}
			}
			if !reflect.DeepEqual(paths, tt.want) {
				t.Errorf("paths = %v, want %v", paths, tt.want)
			}
		})
	}
}

func TestProposalStale(t *testing.T) {
	cur := memVersion("a.md", "x")
	p := model.MemoryProposal{Files: []model.MemoryProposalFile{{Path: "a.md", BaseVersionID: cur.ID}}}
	if proposalStale(p, map[string]model.MemoryVersion{"a.md": cur}) {
		t.Errorf("base is current, proposal is stale")
	}
	newer := cur
	newer.ID = uuid.New()
	if !proposalStale(p, map[string]model.MemoryVersion{"a.md": newer}) {
		t.Errorf("a newer version, proposal is not stale")
	}
	if !proposalStale(p, map[string]model.MemoryVersion{}) {
		t.Errorf("file deleted, proposal is not stale")
	}
}

// mockCurationStore records what Curate writes.
type mockCurationStore struct {
	graphs   map[uuid.UUID]*model.MemoryFactGraph
	due      []uuid.UUID
	open     map[uuid.UUID][]model.MemoryProposal
	rejected map[uuid.UUID][]string

	created    []model.MemoryProposal
	superseded []uuid.UUID
	cleared    []uuid.UUID
	clearedAt  []time.Time
	createErr  error

	// failures stands in for the repository's consecutive-failure counter:
	// RecordCurationFailure raises it, ResetCurationFailures zeroes it.
	failures map[uuid.UUID]int
	resets   []uuid.UUID
	deferred map[uuid.UUID]time.Time
}

func (m *mockCurationStore) FactGraph(_ context.Context, id uuid.UUID) (*model.MemoryFactGraph, error) {
	return m.graphs[id], nil
}
func (m *mockCurationStore) DueCurationRepos(context.Context, time.Time) ([]uuid.UUID, error) {
	return m.due, nil
}
func (m *mockCurationStore) ClearCurationDue(_ context.Context, id uuid.UUID, startedAt time.Time) error {
	m.cleared = append(m.cleared, id)
	m.clearedAt = append(m.clearedAt, startedAt)
	return nil
}
func (m *mockCurationStore) RecordCurationFailure(_ context.Context, id uuid.UUID, _ time.Time) (int, error) {
	if m.failures == nil {
		m.failures = map[uuid.UUID]int{}
	}
	m.failures[id]++
	return m.failures[id], nil
}
func (m *mockCurationStore) ResetCurationFailures(_ context.Context, id uuid.UUID) error {
	m.resets = append(m.resets, id)
	delete(m.failures, id)
	return nil
}
func (m *mockCurationStore) DeferCuration(_ context.Context, id uuid.UUID, _ time.Time, at time.Time) error {
	if m.deferred == nil {
		m.deferred = map[uuid.UUID]time.Time{}
	}
	m.deferred[id] = at
	return nil
}
func (m *mockCurationStore) OpenProposals(_ context.Context, id uuid.UUID) ([]model.MemoryProposal, error) {
	return m.open[id], nil
}
func (m *mockCurationStore) RejectedIssueKeys(_ context.Context, id uuid.UUID) ([]string, error) {
	return m.rejected[id], nil
}
func (m *mockCurationStore) CreateProposal(_ context.Context, p model.MemoryProposal) error {
	if m.createErr != nil {
		return m.createErr
	}
	m.created = append(m.created, p)
	return nil
}
func (m *mockCurationStore) SupersedeProposals(_ context.Context, ids []uuid.UUID) error {
	m.superseded = append(m.superseded, ids...)
	return nil
}

type mockCurrentFiles struct {
	files map[uuid.UUID][]model.MemoryVersion
}

func (m *mockCurrentFiles) ListCurrent(_ context.Context, id uuid.UUID) ([]model.MemoryVersion, error) {
	return m.files[id], nil
}

const curationDoc = "---\nname: %s\n---\nbody %s\n"

// curationRepo builds a repository with n files, each holding one invalid fact
// (so n groups, one per file), and the current files that go with them.
type curationRepo struct {
	id      uuid.UUID
	x       *factFixture
	current []model.MemoryVersion
	keys    []string // the issue keys, one per file, in file order
}

func newCurationRepo(n int) *curationRepo {
	r := &curationRepo{id: uuid.New(), x: newFactFixture()}
	_, inv := r.x.file("zinv.md", 1) // holds the invalidating version
	for i := 0; i < n; i++ {
		path := fmt.Sprintf("f%d.md", i)
		f, v := r.x.file(path, 1)
		fact := r.x.fact(fmt.Sprintf("claim %d", i), uuid.New(), uuid.New(), &inv, v)
		r.keys = append(r.keys, fmt.Sprintf("invalid:%s:%s", fact, inv))
		r.current = append(r.current, model.MemoryVersion{
			ID: f.CurrentVersionID, FileID: f.FileID, Path: path, Version: 1,
			Content: ptr(fmt.Sprintf(curationDoc, path, path)),
		})
	}
	return r
}

// fixesAll drafts a changed body for every file it is sent.
func fixesAll(_ int, req graphiti.DraftRequest) (*graphiti.DraftResult, error) {
	res := &graphiti.DraftResult{Reason: "fixed"}
	for _, f := range req.Files {
		res.Files = append(res.Files, graphiti.DraftFile{Path: f.Path, Content: strings.Replace(f.Content, "body", "fixed body", 1)})
	}
	return res, nil
}

func newCurationTest(r *curationRepo, g *mockGraphiti) (*MemoryCurationService, *mockCurationStore) {
	g.health = graphiti.Health{OK: true}
	store := &mockCurationStore{
		graphs:   map[uuid.UUID]*model.MemoryFactGraph{r.id: r.x.g},
		due:      []uuid.UUID{r.id},
		open:     map[uuid.UUID][]model.MemoryProposal{},
		rejected: map[uuid.UUID][]string{},
	}
	files := &mockCurrentFiles{files: map[uuid.UUID][]model.MemoryVersion{r.id: r.current}}
	return NewMemoryCurationService(MemoryCurationDeps{
		Store: store, Files: files, Graph: g, Now: func() time.Time { return memoryGraphNow },
	}), store
}

func TestCurate_DraftsAndStoresProposal(t *testing.T) {
	r := newCurationRepo(1)
	g := &mockGraphiti{draftFn: fixesAll}
	s, store := newCurationTest(r, g)
	if err := s.Curate(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(g.drafts) != 1 {
		t.Fatalf("drafts = %d, want 1", len(g.drafts))
	}
	req := g.drafts[0]
	if len(req.Files) != 1 || req.Files[0].Path != "f0.md" || req.Files[0].Content != *r.current[0].Content {
		t.Errorf("request files = %+v", req.Files)
	}
	if len(req.Issues) != 1 || req.Issues[0].Kind != "invalid" || req.Issues[0].Facts[0].Fact != "claim 0" || req.Issues[0].Facts[0].ReplacedBy == nil {
		t.Errorf("request issues = %+v", req.Issues)
	}
	if len(store.created) != 1 {
		t.Fatalf("proposals = %d, want 1", len(store.created))
	}
	p := store.created[0]
	if p.Status != model.MemoryProposalOpen || p.RepoID != r.id || p.Reason != "fixed" || p.ID.Version() != 7 ||
		!reflect.DeepEqual(p.IssueKeys, r.keys) || len(p.FactIDs) != 1 || !p.CreatedAt.Equal(memoryGraphNow) {
		t.Errorf("proposal = %+v", p)
	}
	if len(p.Files) != 1 || p.Files[0].Path != "f0.md" || p.Files[0].BaseVersionID != r.current[0].ID ||
		p.Files[0].BaseVersion != 1 || p.Files[0].FileID != r.current[0].FileID ||
		!strings.Contains(p.Files[0].ProposedContent, "fixed body") {
		t.Errorf("proposal files = %+v", p.Files)
	}
}

func TestCurate_SkipsCoveredAndRejectedKeys(t *testing.T) {
	r := newCurationRepo(3)
	g := &mockGraphiti{draftFn: fixesAll}
	s, store := newCurationTest(r, g)
	store.open[r.id] = []model.MemoryProposal{{
		ID: uuid.New(), Status: model.MemoryProposalOpen, IssueKeys: []string{r.keys[0]},
		Files: []model.MemoryProposalFile{{Path: "f0.md", BaseVersionID: r.current[0].ID}},
	}}
	store.rejected[r.id] = []string{r.keys[1]}
	if err := s.Curate(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(g.drafts) != 1 || g.drafts[0].Files[0].Path != "f2.md" {
		t.Errorf("drafts = %+v, want one for f2.md", g.drafts)
	}
	if len(store.superseded) != 0 {
		t.Errorf("superseded %v, want none", store.superseded)
	}
}

func TestCurate_SupersedesStaleThenRedrafts(t *testing.T) {
	r := newCurationRepo(1)
	g := &mockGraphiti{draftFn: fixesAll}
	s, store := newCurationTest(r, g)
	stale := model.MemoryProposal{
		ID: uuid.New(), Status: model.MemoryProposalOpen, IssueKeys: []string{r.keys[0]},
		Files: []model.MemoryProposalFile{{Path: "f0.md", BaseVersionID: uuid.New()}}, // not the current version
	}
	store.open[r.id] = []model.MemoryProposal{stale}
	if err := s.Curate(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(store.superseded, []uuid.UUID{stale.ID}) {
		t.Errorf("superseded = %v, want [%s]", store.superseded, stale.ID)
	}
	if len(g.drafts) != 1 || len(store.created) != 1 {
		t.Errorf("drafts = %d, created = %d, want 1 and 1", len(g.drafts), len(store.created))
	}
}

func TestCurate_CapsDraftsPerRepo(t *testing.T) {
	r := newCurationRepo(7)
	g := &mockGraphiti{draftFn: fixesAll}
	s, store := newCurationTest(r, g)
	if err := s.Curate(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(g.drafts) != memoryDraftsPerRepo || len(store.created) != memoryDraftsPerRepo {
		t.Errorf("drafts = %d, created = %d, want %d", len(g.drafts), len(store.created), memoryDraftsPerRepo)
	}
}

func TestCurate_DraftErrorDoesNotStopOthers(t *testing.T) {
	r := newCurationRepo(3)
	g := &mockGraphiti{draftFn: func(n int, req graphiti.DraftRequest) (*graphiti.DraftResult, error) {
		switch n {
		case 1:
			return nil, &graphiti.RejectedError{Status: 422, Key: "bad_request"}
		case 2: // a draft that renames the file fails validation
			return &graphiti.DraftResult{Files: []graphiti.DraftFile{{Path: req.Files[0].Path, Content: "---\nname: Other\n---\nx\n"}}}, nil
		}
		return fixesAll(n, req)
	}}
	s, store := newCurationTest(r, g)
	if err := s.Curate(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(g.drafts) != 3 || len(store.created) != 1 {
		t.Errorf("drafts = %d, created = %d, want 3 and 1", len(g.drafts), len(store.created))
	}
	if !reflect.DeepEqual(store.cleared, []uuid.UUID{r.id}) {
		t.Errorf("cleared = %v, want the repository", store.cleared)
	}
}

func unavailableDraft(int, graphiti.DraftRequest) (*graphiti.DraftResult, error) {
	return nil, fmt.Errorf("%w: POST /proposals/draft: boom", graphiti.ErrUnavailable)
}

// A draft that fails after a passing health check defers that repository only:
// the run goes on to the next one, and the failed repository's due time is the
// backoff, which ClearCurationDue (set before the run started) cannot wipe.
func TestCurate_DraftUnavailableDefersOnlyThatRepository(t *testing.T) {
	r1, r2 := newCurationRepo(3), newCurationRepo(1)
	g := &mockGraphiti{draftFn: func(n int, req graphiti.DraftRequest) (*graphiti.DraftResult, error) {
		if n == 1 {
			return unavailableDraft(n, req)
		}
		return fixesAll(n, req)
	}}
	s, store := newCurationTest(r1, g)
	store.due = []uuid.UUID{r1.id, r2.id}
	store.graphs[r2.id] = r2.x.g
	s.files = &mockCurrentFiles{files: map[uuid.UUID][]model.MemoryVersion{r1.id: r1.current, r2.id: r2.current}}
	if err := s.Curate(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(g.drafts) != 2 {
		t.Errorf("drafts = %d, want 2: r1 stops at its failed draft and r2 is still curated", len(g.drafts))
	}
	if len(store.created) != 1 {
		t.Errorf("created = %d, want r2's proposal", len(store.created))
	}
	if !reflect.DeepEqual(store.cleared, []uuid.UUID{r2.id}) {
		t.Errorf("cleared = %v, want only r2: r1 stays due", store.cleared)
	}
	if got, want := store.deferred[r1.id], memoryGraphNow.Add(10*time.Minute); !got.Equal(want) {
		t.Errorf("r1 deferred to %v, want %v", got, want)
	}
	if _, ok := store.deferred[r2.id]; ok {
		t.Errorf("r2 was deferred though its draft succeeded")
	}
}

// Backoff is 10 minutes after the first consecutive failure, 30 after the
// second and 2 hours from the third on.
func TestCurate_DraftUnavailableBacksOff(t *testing.T) {
	r := newCurationRepo(1)
	g := &mockGraphiti{draftFn: unavailableDraft}
	s, store := newCurationTest(r, g)
	for i, want := range []time.Duration{10 * time.Minute, 30 * time.Minute, 2 * time.Hour, 2 * time.Hour, 2 * time.Hour} {
		if err := s.Curate(context.Background()); err != nil {
			t.Fatal(err)
		}
		if got := store.deferred[r.id]; !got.Equal(memoryGraphNow.Add(want)) {
			t.Errorf("failure %d: deferred to %v, want now+%v", i+1, got, want)
		}
	}
	if len(store.cleared) != 0 {
		t.Errorf("cleared = %v, want none", store.cleared)
	}
}

// A draft that comes back, with a proposal or with nothing to change, resets
// the count, so the next failure starts the backoff over.
func TestCurate_DraftSuccessResetsBackoff(t *testing.T) {
	for name, ok := range map[string]func(int, graphiti.DraftRequest) (*graphiti.DraftResult, error){
		"proposal stored": fixesAll,
		"nothing to change": func(int, graphiti.DraftRequest) (*graphiti.DraftResult, error) {
			return &graphiti.DraftResult{}, nil
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := newCurationRepo(1)
			g := &mockGraphiti{draftFn: func(n int, req graphiti.DraftRequest) (*graphiti.DraftResult, error) {
				if n == 3 {
					return ok(n, req)
				}
				return unavailableDraft(n, req)
			}}
			s, store := newCurationTest(r, g)
			for i := 0; i < 3; i++ { // fail, fail, succeed
				if err := s.Curate(context.Background()); err != nil {
					t.Fatal(err)
				}
			}
			if got := store.failures[r.id]; got != 0 {
				t.Fatalf("failures = %d after a success, want 0", got)
			}
			if err := s.Curate(context.Background()); err != nil { // fail again
				t.Fatal(err)
			}
			if got, want := store.deferred[r.id], memoryGraphNow.Add(10*time.Minute); !got.Equal(want) {
				t.Errorf("deferred to %v, want %v: the count restarts after a success", got, want)
			}
		})
	}
}

// A repository whose ingest rescheduled curation during the run keeps that
// due time: the store reports no failure then, and nothing is deferred.
func TestCurate_DraftUnavailableDefersNothingWhenRescheduled(t *testing.T) {
	r := newCurationRepo(1)
	g := &mockGraphiti{draftFn: unavailableDraft}
	s, store := newCurationTest(r, g)
	s.store = &rescheduledStore{mockCurationStore: store}
	if err := s.Curate(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(store.deferred) != 0 || len(store.cleared) != 0 {
		t.Errorf("deferred %v cleared %v, want neither", store.deferred, store.cleared)
	}
}

// rescheduledStore answers RecordCurationFailure as the real one does when
// the due time is no longer one the run started with.
type rescheduledStore struct{ *mockCurationStore }

func (rescheduledStore) RecordCurationFailure(context.Context, uuid.UUID, time.Time) (int, error) {
	return 0, nil
}

func TestCurate_SkipsWhileGraphitiDown(t *testing.T) {
	for name, down := range map[string]func(*mockGraphiti){
		"error":     func(g *mockGraphiti) { g.healthErr = errors.New("dial tcp: refused") },
		"unhealthy": func(g *mockGraphiti) { g.health = graphiti.Health{OK: false} },
	} {
		t.Run(name, func(t *testing.T) {
			r := newCurationRepo(1)
			g := &mockGraphiti{draftFn: fixesAll}
			s, store := newCurationTest(r, g)
			down(g)
			if err := s.Curate(context.Background()); err != nil {
				t.Fatal(err)
			}
			if len(g.drafts) != 0 || len(store.cleared) != 0 || len(store.created) != 0 || len(store.superseded) != 0 ||
				len(store.failures) != 0 || len(store.deferred) != 0 || len(store.resets) != 0 {
				t.Errorf("curation touched things: drafts %d cleared %v created %d superseded %v failures %v deferred %v resets %v",
					len(g.drafts), store.cleared, len(store.created), store.superseded, store.failures, store.deferred, store.resets)
			}
		})
	}
}

func TestCurate_EmptyDraftStoresNothing(t *testing.T) {
	r := newCurationRepo(1)
	g := &mockGraphiti{} // answers an empty draft
	s, store := newCurationTest(r, g)
	if err := s.Curate(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(g.drafts) != 1 || len(store.created) != 0 {
		t.Errorf("drafts = %d, created = %d, want 1 and 0", len(g.drafts), len(store.created))
	}
}

func TestCurate_ClearsDue(t *testing.T) {
	r := newCurationRepo(0) // nothing to fix
	g := &mockGraphiti{draftFn: fixesAll}
	s, store := newCurationTest(r, g)
	if err := s.Curate(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(store.cleared, []uuid.UUID{r.id}) || len(g.drafts) != 0 {
		t.Errorf("cleared = %v, drafts = %d, want the repository cleared with no drafts", store.cleared, len(g.drafts))
	}
}

func TestCurate_MissingFileSkipsGroupAndContinues(t *testing.T) {
	r1, r2 := newCurationRepo(1), newCurationRepo(1)
	g := &mockGraphiti{draftFn: fixesAll}
	s, store := newCurationTest(r1, g)
	store.due = []uuid.UUID{r1.id, r2.id}
	store.graphs[r2.id] = r2.x.g
	s.files = &mockCurrentFiles{files: map[uuid.UUID][]model.MemoryVersion{r2.id: r2.current}} // r1's files read as none
	// r1 has no current files: its draft is skipped as a failed group, and r2 still runs.
	if err := s.Curate(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(store.created) != 1 || store.created[0].RepoID != r2.id {
		t.Errorf("created = %+v, want one for r2", store.created)
	}
}

func TestCurate_ClearsDueWithRunStart(t *testing.T) {
	r := newCurationRepo(1)
	g := &mockGraphiti{draftFn: fixesAll}
	s, store := newCurationTest(r, g)
	if err := s.Curate(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(store.clearedAt) != 1 || !store.clearedAt[0].Equal(memoryGraphNow) {
		t.Errorf("cleared at %v, want the run's start %v", store.clearedAt, memoryGraphNow)
	}
}

func TestCurate_CapWithProgressLeavesDue(t *testing.T) {
	r := newCurationRepo(7)
	g := &mockGraphiti{draftFn: func(n int, req graphiti.DraftRequest) (*graphiti.DraftResult, error) {
		if n == 3 { // one stored proposal is progress enough
			return fixesAll(n, req)
		}
		return &graphiti.DraftResult{}, nil
	}}
	s, store := newCurationTest(r, g)
	if err := s.Curate(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(g.drafts) != memoryDraftsPerRepo || len(store.created) != 1 {
		t.Fatalf("drafts = %d, created = %d, want %d and 1", len(g.drafts), len(store.created), memoryDraftsPerRepo)
	}
	if len(store.cleared) != 0 {
		t.Errorf("cleared = %v, want the repository left due for the next batch", store.cleared)
	}
}

func TestCurate_CapWithoutProgressClearsDue(t *testing.T) {
	r := newCurationRepo(7)
	g := &mockGraphiti{} // every draft comes back empty
	s, store := newCurationTest(r, g)
	if err := s.Curate(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(g.drafts) != memoryDraftsPerRepo || len(store.created) != 0 {
		t.Fatalf("drafts = %d, created = %d, want %d and 0", len(g.drafts), len(store.created), memoryDraftsPerRepo)
	}
	if !reflect.DeepEqual(store.cleared, []uuid.UUID{r.id}) {
		t.Errorf("cleared = %v, want the repository, or it redrafts the same groups every run", store.cleared)
	}
}

func TestCurate_NoCapClearsDueAfterStoring(t *testing.T) {
	r := newCurationRepo(memoryDraftsPerRepo) // exactly the cap: nothing cut off
	g := &mockGraphiti{draftFn: fixesAll}
	s, store := newCurationTest(r, g)
	if err := s.Curate(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(store.created) != memoryDraftsPerRepo || !reflect.DeepEqual(store.cleared, []uuid.UUID{r.id}) {
		t.Errorf("created = %d, cleared = %v, want %d and the repository", len(store.created), store.cleared, memoryDraftsPerRepo)
	}
}

func TestCurate_DraftOutsideRequestStoresNothing(t *testing.T) {
	r := newCurationRepo(2) // f0.md and f1.md are both live; each group names one
	g := &mockGraphiti{draftFn: func(n int, req graphiti.DraftRequest) (*graphiti.DraftResult, error) {
		res, _ := fixesAll(n, req)
		if n == 1 { // also rewrites the other live file, which the request never named
			other := r.current[1]
			if req.Files[0].Path == "f1.md" {
				other = r.current[0]
			}
			res.Files = append(res.Files, graphiti.DraftFile{Path: other.Path, Content: strings.Replace(*other.Content, "body", "fixed body", 1)})
		}
		return res, nil
	}}
	s, store := newCurationTest(r, g)
	if err := s.Curate(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(g.drafts) != 2 || len(store.created) != 1 {
		t.Fatalf("drafts = %d, created = %d, want 2 and 1: the overreaching draft is refused", len(g.drafts), len(store.created))
	}
	if len(store.created[0].Files) != 1 {
		t.Errorf("stored files = %+v, want only the file its request named", store.created[0].Files)
	}
}

func TestCurate_StoreErrorKeepsDueAndContinuesWithNextRepo(t *testing.T) {
	r1, r2 := newCurationRepo(1), newCurationRepo(1)
	g := &mockGraphiti{draftFn: fixesAll}
	s, store := newCurationTest(r1, g)
	store.due = []uuid.UUID{r1.id, r2.id}
	store.graphs[r2.id] = r2.x.g
	s.files = &mockCurrentFiles{files: map[uuid.UUID][]model.MemoryVersion{r1.id: r1.current, r2.id: r2.current}}
	store.createErr = errors.New("connection reset")
	err := s.Curate(context.Background())
	if err == nil || !strings.Contains(err.Error(), "storing proposal") || !strings.Contains(err.Error(), "connection reset") {
		t.Errorf("err = %v, want the store failure returned", err)
	}
	if len(g.drafts) != 2 {
		t.Errorf("drafts = %d, want 2: the next repository still runs", len(g.drafts))
	}
	if len(store.cleared) != 0 {
		t.Errorf("cleared = %v, want none: the drafts are lost unless the repositories stay due", store.cleared)
	}
}
