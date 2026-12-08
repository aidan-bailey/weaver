package service

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

// Fakes for the AssistantTag* interfaces, shared by the search and render tests.

type fakeTagStore struct {
	items       []model.TagItemHit
	milestones  []model.TagMilestoneHit
	memCounts   map[uuid.UUID]int
	gotItems    model.TagItemSearch
	gotMsQuery  string
	gotMsProjs  []uuid.UUID
	gotMsLimit  int
	itemCalls   int
	msCalls     int
	detail      *model.TagWorkItemDetail
	detailErr   error
	categories  map[uuid.UUID]map[string]int
	inProgress  []model.TagItemLine
	activity    []model.TagActivity
	activityErr error

	gotSince       time.Time
	gotActLimit    int
	gotProgLimit   int
	gotCatProjects []uuid.UUID
}

func (f *fakeTagStore) SearchWorkItems(_ context.Context, s model.TagItemSearch) ([]model.TagItemHit, error) {
	f.itemCalls++
	f.gotItems = s
	return f.items, nil
}

// SearchMilestones serves the milestones in the asked projects (as the SQL's
// project_id = ANY does) whose name starts with the query or a word of it; an
// empty query matches all.
func (f *fakeTagStore) SearchMilestones(_ context.Context, ids []uuid.UUID, query, _ string, _ uuid.UUID, limit int) ([]model.TagMilestoneHit, error) {
	f.msCalls++
	f.gotMsQuery, f.gotMsLimit, f.gotMsProjs = query, limit, ids
	var out []model.TagMilestoneHit
	for _, m := range f.milestones {
		if slices.Contains(ids, m.ProjectID) && (query == "" || tagWordPrefix(m.Name, strings.ToLower(query))) {
			out = append(out, m)
		}
	}
	return out, nil
}

func (f *fakeTagStore) WorkItemDetail(context.Context, uuid.UUID, int) (*model.TagWorkItemDetail, error) {
	return f.detail, f.detailErr
}

func (f *fakeTagStore) CategoryCounts(_ context.Context, ids []uuid.UUID) (map[uuid.UUID]map[string]int, error) {
	f.gotCatProjects = ids
	return f.categories, nil
}

func (f *fakeTagStore) InProgressItems(_ context.Context, _ uuid.UUID, limit int) ([]model.TagItemLine, error) {
	f.gotProgLimit = limit
	return f.inProgress, nil
}

func (f *fakeTagStore) ProjectActivity(_ context.Context, _ uuid.UUID, since time.Time, limit int) ([]model.TagActivity, error) {
	f.gotSince, f.gotActLimit = since, limit
	return f.activity, f.activityErr
}

func (f *fakeTagStore) MemoryFileCounts(_ context.Context, ids []uuid.UUID) (map[uuid.UUID]int, error) {
	out := map[uuid.UUID]int{}
	for _, id := range ids {
		if n, ok := f.memCounts[id]; ok {
			out[id] = n
		}
	}
	return out, nil
}

type fakeTagScope struct {
	scope *model.ProjectScope
	err   error
}

func (f fakeTagScope) ResolveScope(context.Context, *model.AuthInfo, model.ScopeQuery) (*model.ProjectScope, error) {
	return f.scope, f.err
}

type fakeTagNamespaces []model.Namespace

func (f fakeTagNamespaces) ListUserNamespaces(context.Context, *model.AuthInfo) ([]model.Namespace, error) {
	return f, nil
}

// fakeTagRepos serves its rows in pages of pageSize, keyed by the cursor.
type fakeTagRepos struct {
	rows     []model.ScopedSourceRepo
	pageSize int
	calls    int
}

func (f *fakeTagRepos) ListAcross(_ context.Context, _ *model.AuthInfo, _ *model.ProjectScope, _ []string, _ bool, cursor *uuid.UUID, limit int) ([]model.ScopedSourceRepo, bool, error) {
	f.calls++
	size := f.pageSize
	if size == 0 || size > limit {
		size = limit
	}
	start := 0
	if cursor != nil {
		for i, r := range f.rows {
			if r.Repo.ID == *cursor {
				start = i + 1
			}
		}
	}
	end := start + size
	if end >= len(f.rows) {
		return f.rows[start:], false, nil
	}
	return f.rows[start:end], true, nil
}

// tagFixture is the scope the search tests share.
type tagFixture struct {
	svc                                   *AssistantTagService
	store                                 *fakeTagStore
	repos                                 *fakeTagRepos
	scope                                 fakeTagScope
	personalADEVT, acmeADEVT, personalWEB model.ScopedProject
	loom, weaver                          model.ScopedSourceRepo
}

func newTagFixture() *tagFixture {
	personal := uuid.New()
	acme := uuid.New()
	proj := func(nsID uuid.UUID, slug, name, key, pname string) model.ScopedProject {
		return model.ScopedProject{ProjectID: uuid.New(), ProjectKey: key, ProjectName: pname,
			NamespaceID: nsID, NamespaceSlug: slug, NamespaceName: name}
	}
	f := &tagFixture{store: &fakeTagStore{}}
	f.personalADEVT = proj(personal, "personal", "Personal", "ADEVT", "Agent dev")
	f.acmeADEVT = proj(acme, "acme", "Acme Corp", "ADEVT", "Acme dev")
	f.personalWEB = proj(personal, "personal", "Personal", "WEB", "Website")
	f.scope = fakeTagScope{scope: &model.ProjectScope{
		Projects: []model.ScopedProject{f.acmeADEVT, f.personalWEB, f.personalADEVT}}}
	name := func(s string) *string { return &s }
	f.loom = model.ScopedSourceRepo{
		Repo:          model.SourceRepo{ID: uuid.New(), Name: "loom", FullName: name("aidan/loom")},
		NamespaceSlug: "personal", LinkedProjectIDs: []uuid.UUID{f.personalADEVT.ProjectID}}
	f.weaver = model.ScopedSourceRepo{
		Repo:          model.SourceRepo{ID: uuid.New(), Name: "weaver", FullName: name("aidan/weaver")},
		NamespaceSlug: "personal"}
	f.repos = &fakeTagRepos{rows: []model.ScopedSourceRepo{f.loom, f.weaver}}
	f.store.memCounts = map[uuid.UUID]int{f.loom.Repo.ID: 3}
	f.svc = NewAssistantTagService(AssistantTagDeps{
		Store: f.store, Scope: f.scope, Repos: f.repos,
		Namespaces: fakeTagNamespaces{
			{ID: personal, Slug: "personal", DisplayName: "Personal"},
			{ID: acme, Slug: "acme", DisplayName: "Acme Corp"},
		},
	})
	return f
}

var tagCtx = model.AssistantTagContext{Namespace: "personal", ProjectKey: "ADEVT"}

func tagLabels(rs []model.AssistantTagResult) []string {
	out := make([]string, len(rs))
	for i, r := range rs {
		out[i] = r.Label
	}
	return out
}

func wantTagLabels(t *testing.T, got []model.AssistantTagResult, want ...string) {
	t.Helper()
	if g := strings.Join(tagLabels(got), " "); g != strings.Join(want, " ") {
		t.Fatalf("labels = %q, want %q", g, strings.Join(want, " "))
	}
}

func TestAssistantTagSearch_ItemsQualifiedAndRanked(t *testing.T) {
	f := newTagFixture()
	f.store.items = []model.TagItemHit{
		{ProjectID: f.personalADEVT.ProjectID, Number: 22, Title: "Agent @ tagging", Status: "In Progress"},
		{ProjectID: f.acmeADEVT.ProjectID, Number: 5, Title: "Other", Status: "Open"},
	}
	got, err := f.svc.Search(context.Background(), &model.AuthInfo{}, "ADEVT-", tagCtx)
	if err != nil {
		t.Fatal(err)
	}
	wantTagLabels(t, got, "@personal/ADEVT-22", "@acme/ADEVT-5")
	if gi := f.store.gotItems; gi.Pattern != "ADEVT-" || gi.Query != "ADEVT-" ||
		gi.ContextProject != f.personalADEVT.ProjectID || gi.Limit != 8 || len(gi.ProjectIDs) != 3 {
		t.Fatalf("store got %+v", gi)
	}
	first := got[0]
	if first.Path != "/personal/projects/ADEVT/items/22" || !strings.Contains(first.Subtitle, "In Progress") ||
		first.Title != "Agent @ tagging" || first.Ref.Number != 22 || first.Ref.Namespace != "personal" {
		t.Fatalf("first = %+v", first)
	}
}

func TestAssistantTagSearch_EmptyQueryUsesContext(t *testing.T) {
	f := newTagFixture()
	f.store.items = []model.TagItemHit{{ProjectID: f.personalADEVT.ProjectID, Number: 9, Title: "Recent", Status: "Open"}}
	got, err := f.svc.Search(context.Background(), &model.AuthInfo{}, "  ", tagCtx)
	if err != nil {
		t.Fatal(err)
	}
	wantTagLabels(t, got, "@personal/ADEVT-9", "@personal/ADEVT", "@personal")
	if ids := f.store.gotItems.ProjectIDs; len(ids) != 1 || ids[0] != f.personalADEVT.ProjectID {
		t.Fatalf("ProjectIDs = %v", ids)
	}
	if f.store.msCalls != 0 {
		t.Fatal("empty query searched milestones")
	}
}

func TestAssistantTagSearch_ProjectsNamespacesPrefix(t *testing.T) {
	f := newTagFixture()
	got, err := f.svc.Search(context.Background(), &model.AuthInfo{}, "we", tagCtx)
	if err != nil {
		t.Fatal(err)
	}
	wantTagLabels(t, got, "@WEB", "@weaver")
	if got[0].Title != "Website" || got[0].Subtitle != "Personal" || got[0].Path != "/personal/projects/WEB" {
		t.Fatalf("project = %+v", got[0])
	}

	got, err = f.svc.Search(context.Background(), &model.AuthInfo{}, "Acme", tagCtx)
	if err != nil {
		t.Fatal(err)
	}
	wantTagLabels(t, got, "@acme/ADEVT", "@acme")
	if got[1].Title != "Acme Corp" || got[1].Ref.Namespace != "acme" {
		t.Fatalf("namespace = %+v", got[1])
	}
}

func TestAssistantTagSearch_ExactAndContextFirst(t *testing.T) {
	f := newTagFixture()
	got, err := f.svc.Search(context.Background(), &model.AuthInfo{}, "adevt", tagCtx)
	if err != nil {
		t.Fatal(err)
	}
	// Both keys match exactly; the context project comes first.
	wantTagLabels(t, got, "@personal/ADEVT", "@acme/ADEVT")
}

func TestAssistantTagSearch_Milestones(t *testing.T) {
	f := newTagFixture()
	due := time.Date(2026, 12, 31, 5, 0, 0, 0, time.UTC)
	ms := uuid.New()
	f.store.milestones = []model.TagMilestoneHit{
		{ID: ms, ProjectID: f.personalWEB.ProjectID, Name: "Launch", Status: "open", DueDate: &due},
		{ID: uuid.New(), ProjectID: f.personalWEB.ProjectID, Name: "Later", Status: "closed"},
	}
	got, err := f.svc.Search(context.Background(), &model.AuthInfo{}, "la", tagCtx)
	if err != nil {
		t.Fatal(err)
	}
	wantTagLabels(t, got, "@WEB:Launch", "@WEB:Later")
	if got[0].Subtitle != "WEB · open · due 2026-12-31" || got[1].Subtitle != "WEB · closed" ||
		got[0].Ref.MilestoneID != ms.String() || f.store.gotMsLimit != 5 {
		t.Fatalf("got %+v limit %d", got, f.store.gotMsLimit)
	}
}

func TestAssistantTagSearch_RepositoriesAndMemories(t *testing.T) {
	f := newTagFixture()
	got, err := f.svc.Search(context.Background(), &model.AuthInfo{}, "lo", tagCtx)
	if err != nil {
		t.Fatal(err)
	}
	wantTagLabels(t, got, "@loom", "@loom:memories")
	repo, mem := got[0], got[1]
	wantPath := "/personal/projects/ADEVT/repositories/" + f.loom.Repo.ID.String()
	if repo.Path != wantPath || mem.Path != wantPath+"/memories" {
		t.Fatalf("paths = %q, %q", repo.Path, mem.Path)
	}
	if mem.Title != "Memories of loom" || mem.Subtitle != "3 files" || mem.Kind != model.AssistantTagMemories ||
		mem.Ref.RepositoryID != f.loom.Repo.ID.String() || repo.Kind != model.AssistantTagRepository {
		t.Fatalf("memories row = %+v", mem)
	}

	got, err = f.svc.Search(context.Background(), &model.AuthInfo{}, "weav", tagCtx)
	if err != nil {
		t.Fatal(err)
	}
	wantTagLabels(t, got, "@weaver")
	if got[0].Path != "" {
		t.Fatalf("unlinked repo path = %q", got[0].Path)
	}
}

func TestAssistantTagSearch_RepositoryPathFallsBackToFirstLinkedProject(t *testing.T) {
	f := newTagFixture()
	// Linked to two scope projects, neither the context project.
	f.weaver.LinkedProjectIDs = []uuid.UUID{f.personalWEB.ProjectID, f.acmeADEVT.ProjectID}
	f.repos.rows = []model.ScopedSourceRepo{f.loom, f.weaver}
	got, err := f.svc.Search(context.Background(), &model.AuthInfo{}, "weav", tagCtx)
	if err != nil {
		t.Fatal(err)
	}
	want := "/acme/projects/ADEVT/repositories/" + f.weaver.Repo.ID.String()
	if len(got) != 1 || got[0].Path != want {
		t.Fatalf("got %+v, want path %q", got, want)
	}
}

func TestAssistantTagSearch_AmbiguousRepoNameQualified(t *testing.T) {
	f := newTagFixture()
	twin := f.loom
	twin.Repo.ID = uuid.New()
	twin.NamespaceSlug = "acme"
	twin.LinkedProjectIDs = nil
	f.repos.rows = []model.ScopedSourceRepo{f.loom, twin}
	got, err := f.svc.Search(context.Background(), &model.AuthInfo{}, "loom", tagCtx)
	if err != nil {
		t.Fatal(err)
	}
	// The context-linked repo first; the other has no memory files.
	wantTagLabels(t, got, "@personal/loom", "@personal/loom:memories", "@acme/loom")
}

func TestAssistantTagSearch_VisibleReposPages(t *testing.T) {
	f := newTagFixture()
	f.repos.pageSize = 1
	got, err := f.svc.Search(context.Background(), &model.AuthInfo{}, "we", tagCtx)
	if err != nil {
		t.Fatal(err)
	}
	wantTagLabels(t, got, "@WEB", "@weaver")
	if f.repos.calls != 2 {
		t.Fatalf("ListAcross calls = %d, want 2", f.repos.calls)
	}
}

func TestAssistantTagSearch_QueryCut(t *testing.T) {
	f := newTagFixture()
	long := strings.Repeat("é", 100)
	if _, err := f.svc.Search(context.Background(), &model.AuthInfo{}, long, tagCtx); err != nil {
		t.Fatal(err)
	}
	if want := strings.Repeat("é", 64); f.store.gotItems.Query != want {
		t.Fatalf("query reached the store as %d runes", len([]rune(f.store.gotItems.Query)))
	}
}

func TestAssistantTagSearch_ScopeErrorWrapped(t *testing.T) {
	f := newTagFixture()
	boom := errors.New("boom")
	f.svc = NewAssistantTagService(AssistantTagDeps{
		Store: f.store, Scope: fakeTagScope{err: boom}, Repos: f.repos, Namespaces: fakeTagNamespaces{}})
	_, err := f.svc.Search(context.Background(), &model.AuthInfo{}, "x", tagCtx)
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
}

func tagSearch(t *testing.T, f *tagFixture, q string) []model.AssistantTagResult {
	t.Helper()
	got, err := f.svc.Search(context.Background(), &model.AuthInfo{}, q, tagCtx)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestAssistantTagSearch_NamespacePrefixRestrictsAndIsRemoved(t *testing.T) {
	f := newTagFixture()
	got := tagSearch(t, f, "personal/ADEVT")
	wantTagLabels(t, got, "@personal/ADEVT")
	if gi := f.store.gotItems; gi.Query != "ADEVT" || gi.Pattern != "ADEVT" || len(gi.ProjectIDs) != 2 ||
		slices.Contains(gi.ProjectIDs, f.acmeADEVT.ProjectID) {
		t.Fatalf("items searched with %+v", gi)
	}

	// Case-insensitive on the slug, and the rest is matched as a normal query.
	wantTagLabels(t, tagSearch(t, f, "PERSONAL/we"), "@WEB", "@weaver")

	// Repositories outside the namespace are left out.
	twin := f.loom
	twin.Repo.ID, twin.Repo.Name, twin.NamespaceSlug = uuid.New(), "loomx", "acme"
	twin.LinkedProjectIDs = nil
	f.repos.rows = []model.ScopedSourceRepo{f.loom, twin}
	wantTagLabels(t, tagSearch(t, f, "acme/lo"), "@loomx")
	wantTagLabels(t, tagSearch(t, f, "personal/lo"), "@loom", "@loom:memories")
}

func TestAssistantTagSearch_NamespaceOnlyListsItsEntities(t *testing.T) {
	f := newTagFixture()
	f.store.items = []model.TagItemHit{{ProjectID: f.acmeADEVT.ProjectID, Number: 5, Title: "Other", Status: "Open"}}
	got := tagSearch(t, f, "acme/")
	wantTagLabels(t, got, "@acme/ADEVT-5", "@acme/ADEVT", "@acme")
	if gi := f.store.gotItems; gi.Query != "" || len(gi.ProjectIDs) != 1 || gi.ProjectIDs[0] != f.acmeADEVT.ProjectID {
		t.Fatalf("items searched with %+v", gi)
	}
}

func TestAssistantTagSearch_UnknownNamespacePrefixMatchesAsBefore(t *testing.T) {
	f := newTagFixture()
	// "aidan" is no namespace slug: the query is the repositories' full-name prefix.
	wantTagLabels(t, tagSearch(t, f, "aidan/wea"), "@weaver")
	if f.store.gotItems.Query != "aidan/wea" {
		t.Fatalf("items query = %q", f.store.gotItems.Query)
	}
	wantTagLabels(t, tagSearch(t, f, "nope/ADEVT"))
}

func milestonesFixture(f *tagFixture) {
	due := time.Date(2027, 1, 15, 0, 0, 0, 0, time.UTC)
	f.store.milestones = []model.TagMilestoneHit{
		{ID: uuid.New(), ProjectID: f.personalADEVT.ProjectID, Name: "Release Sprint", Status: "open"},
		{ID: uuid.New(), ProjectID: f.personalADEVT.ProjectID, Name: "Sprint 3", Status: "open", DueDate: &due},
		{ID: uuid.New(), ProjectID: f.personalADEVT.ProjectID, Name: "Sprint 2", Status: "closed"},
		{ID: uuid.New(), ProjectID: f.acmeADEVT.ProjectID, Name: "Sprint 1", Status: "open"},
		{ID: uuid.New(), ProjectID: f.personalWEB.ProjectID, Name: "Sprint web", Status: "open"},
	}
}

func TestAssistantTagSearch_ProjectKeyColonPrefixFindsMilestones(t *testing.T) {
	f := newTagFixture()
	milestonesFixture(f)
	got := tagSearch(t, f, "ADEVT:Spr")
	wantTagLabels(t, got, "@personal/ADEVT:Sprint 3", "@personal/ADEVT:Sprint 2", "@acme/ADEVT:Sprint 1")
	if f.store.gotMsQuery != "Spr" || len(f.store.gotMsProjs) != 2 ||
		slices.Contains(f.store.gotMsProjs, f.personalWEB.ProjectID) {
		t.Fatalf("milestones searched with %q in %v", f.store.gotMsQuery, f.store.gotMsProjs)
	}
	if got[0].Kind != model.AssistantTagMilestone || got[0].Ref.ProjectKey != "ADEVT" || got[0].Ref.Namespace != "personal" ||
		got[0].Subtitle != "ADEVT · open · due 2027-01-15" {
		t.Fatalf("row = %+v", got[0])
	}

	// An exact label ranks first, case-insensitively.
	wantTagLabels(t, tagSearch(t, f, "adevt:sprint 1"), "@acme/ADEVT:Sprint 1")
	got = tagSearch(t, f, "ADEVT:Sprint 2")
	wantTagLabels(t, got, "@personal/ADEVT:Sprint 2")

	// The namespace prefix narrows to one project.
	wantTagLabels(t, tagSearch(t, f, "acme/ADEVT:S"), "@acme/ADEVT:Sprint 1")
}

func TestAssistantTagSearch_ExactMilestoneLabelRanksFirst(t *testing.T) {
	f := newTagFixture()
	f.store.milestones = []model.TagMilestoneHit{
		{ID: uuid.New(), ProjectID: f.personalADEVT.ProjectID, Name: "Sprint 22", Status: "open"},
		{ID: uuid.New(), ProjectID: f.personalADEVT.ProjectID, Name: "Sprint 2", Status: "open"},
	}
	wantTagLabels(t, tagSearch(t, f, "personal/ADEVT:Sprint 2"), "@personal/ADEVT:Sprint 2", "@personal/ADEVT:Sprint 22")
}

func TestAssistantTagSearch_ProjectKeyColonAloneListsItsMilestones(t *testing.T) {
	f := newTagFixture()
	milestonesFixture(f)
	got := tagSearch(t, f, "ADEVT:")
	// All of ADEVT's milestones, capped at five, none from WEB.
	wantTagLabels(t, got, "@personal/ADEVT:Release Sprint", "@personal/ADEVT:Sprint 3", "@personal/ADEVT:Sprint 2", "@acme/ADEVT:Sprint 1")
	if f.store.gotMsQuery != "" {
		t.Fatalf("label search query = %q", f.store.gotMsQuery)
	}
	wantTagLabels(t, tagSearch(t, f, "NOPE:Sprint"))
}

func TestAssistantTagSearch_RepoColonPrefixFindsMemories(t *testing.T) {
	f := newTagFixture()
	got := tagSearch(t, f, "loom:mem")
	wantTagLabels(t, got, "@loom:memories")
	if got[0].Kind != model.AssistantTagMemories || got[0].Ref.RepositoryID != f.loom.Repo.ID.String() ||
		got[0].Subtitle != "3 files" || got[0].Path == "" {
		t.Fatalf("row = %+v", got[0])
	}
	wantTagLabels(t, tagSearch(t, f, "loom:"), "@loom:memories")
	wantTagLabels(t, tagSearch(t, f, "aidan/loom:MEM"), "@loom:memories") // by full name
	wantTagLabels(t, tagSearch(t, f, "loom:x"))                           // not a prefix of "memories"
	wantTagLabels(t, tagSearch(t, f, "weaver:mem"))                       // no memory files
}

func TestAssistantTagSearch_QualifiedMemoriesLabel(t *testing.T) {
	f := newTagFixture()
	wantTagLabels(t, tagSearch(t, f, "personal/loom:memories"), "@loom:memories")
	wantTagLabels(t, tagSearch(t, f, "acme/loom:memories"))

	// With two repositories of that name the label is qualified, and still typeable.
	twin := f.loom
	twin.Repo.ID = uuid.New()
	twin.NamespaceSlug = "acme"
	twin.LinkedProjectIDs = nil
	f.repos.rows = []model.ScopedSourceRepo{f.loom, twin}
	f.store.memCounts[twin.Repo.ID] = 1
	wantTagLabels(t, tagSearch(t, f, "personal/loom:memories"), "@personal/loom:memories")
	wantTagLabels(t, tagSearch(t, f, "loom:memories"), "@personal/loom:memories", "@acme/loom:memories")
}
