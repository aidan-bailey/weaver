package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

type splitTestEnv struct {
	*srItemEnv
	repos     []*model.SourceRepo
	original  *model.WorkItem
	parent    *model.WorkItem
	milestone *model.Milestone
	assignee  *model.AuthInfo
}

// newSplitEnv builds on newSRItemEnv: n assigned repositories (the first is
// e.repo, "acme/api" with no full name; the others have a full name
// "acme/web<i>"), a parent epic, and an original task under it with copied
// fields set, linked to all n repositories.
func newSplitEnv(t *testing.T, n int) *splitTestEnv {
	t.Helper()
	ctx := context.Background()
	e := &splitTestEnv{srItemEnv: newSRItemEnv(t)}
	// The original's label has to exist: creating the original resolves its
	// label names like any request.
	e.s.withLabels(model.Label{Scope: model.LabelScopeProject, ProjectID: &e.project.ID, Name: "x", Color: "#64748b"})
	e.repos = []*model.SourceRepo{e.repo}
	for i := 1; i < n; i++ {
		full := fmt.Sprintf("acme/web%d", i)
		r := &model.SourceRepo{ID: uuid.New(), NamespaceID: e.repo.NamespaceID, Name: fmt.Sprintf("web%d", i), FullName: &full,
			URL: fmt.Sprintf("https://github.com/acme/web%d", i), Provider: model.SourceRepoProviderGitHub, SyncStatus: model.SourceRepoSyncOK}
		e.catalog.Create(ctx, r)
		e.assignments.Assign(ctx, e.project.ID, r.ID)
		e.repos = append(e.repos, r)
	}
	e.milestone = &model.Milestone{ID: uuid.New(), ProjectID: e.project.ID, Name: "M1", Status: "open"}
	if err := e.s.milestoneRepo.Create(ctx, e.milestone); err != nil {
		t.Fatal(err)
	}
	e.assignee = e.user(model.ProjectRoleMember)
	parent, err := e.s.svc.Create(ctx, e.owner, "TEST", CreateWorkItemInput{Type: "epic", Title: "Parent"})
	if err != nil {
		t.Fatalf("creating parent: %v", err)
	}
	e.parent = parent
	desc := "Do it."
	ids := make([]uuid.UUID, len(e.repos))
	for i, r := range e.repos {
		ids[i] = r.ID
	}
	e.original, err = e.s.svc.Create(ctx, e.owner, "TEST", CreateWorkItemInput{
		Type: "task", Title: "Do the thing", Description: &desc, Priority: "high", Labels: []string{"x"},
		MilestoneID: &e.milestone.ID, AssigneeID: &e.assignee.UserID, ParentID: &parent.ID, RepositoryIDs: ids,
	})
	if err != nil {
		t.Fatalf("creating original: %v", err)
	}
	return e
}

func (e *splitTestEnv) entries(titles ...string) []SplitEntry {
	out := make([]SplitEntry, len(e.repos))
	for i, r := range e.repos {
		out[i] = SplitEntry{SourceRepositoryID: r.ID}
		if i < len(titles) {
			out[i].Title = titles[i]
		}
	}
	return out
}

func (e *splitTestEnv) originalLinks(t *testing.T) int {
	t.Helper()
	links, err := e.links.ListByWorkItem(context.Background(), e.original.ID, e.project.ID)
	if err != nil {
		t.Fatal(err)
	}
	return len(links)
}

// liveItems counts the project's items that are not soft-deleted.
func (e *splitTestEnv) liveItems() int {
	n := 0
	for _, it := range e.s.itemRepo.items {
		if it.ProjectID == e.project.ID && it.DeletedAt == nil {
			n++
		}
	}
	return n
}

func splitKey(err error) string {
	k, _ := model.ErrorKey(err)
	return k
}

func TestSplit_Success(t *testing.T) {
	ctx := context.Background()
	e := newSplitEnv(t, 2)

	items, err := e.s.svc.Split(ctx, e.owner, "TEST", e.original.ItemNumber, e.entries("API part", ""))
	if err != nil {
		t.Fatalf("Split: %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("got %d items", len(items))
	}
	wantTitles := []string{"API part", "Do the thing (acme/web1)"}
	wantDescs := []string{
		fmt.Sprintf("Split from TEST-%d for acme/api.\n\nDo it.", e.original.ItemNumber),
		fmt.Sprintf("Split from TEST-%d for acme/web1.\n\nDo it.", e.original.ItemNumber),
	}
	for i, it := range items {
		if it.Title != wantTitles[i] {
			t.Errorf("item %d title %q, want %q", i, it.Title, wantTitles[i])
		}
		if it.Description == nil || *it.Description != wantDescs[i] {
			t.Errorf("item %d description %v, want %q", i, it.Description, wantDescs[i])
		}
		if it.Type != "task" || it.Priority != "high" || len(it.Labels) != 1 || it.Labels[0] != "x" {
			t.Errorf("item %d fields not copied: type %q priority %q labels %v", i, it.Type, it.Priority, it.Labels)
		}
		if it.MilestoneID == nil || *it.MilestoneID != e.milestone.ID ||
			it.AssigneeID == nil || *it.AssigneeID != e.assignee.UserID ||
			// The returned copy's parent is shaped by hierarchy enrichment;
			// the stored row is what the split copied.
			e.s.itemRepo.items[it.ID].ParentID == nil || *e.s.itemRepo.items[it.ID].ParentID != e.parent.ID {
			t.Errorf("item %d milestone/assignee/parent not copied: %+v", i, it)
		}
		if len(it.Repositories) != 1 || it.Repositories[0].ID != e.repos[i].ID {
			t.Errorf("item %d repositories %+v, want only %s", i, it.Repositories, e.repos[i].Name)
		}
	}

	blocks := 0
	for _, rel := range e.s.relationRepo.relations {
		if rel.RelationType != model.RelationBlocks || rel.TargetID != e.original.ID {
			t.Errorf("unexpected relation %+v", rel)
			continue
		}
		if rel.SourceID != items[0].ID && rel.SourceID != items[1].ID {
			t.Errorf("relation source %s is not a new item", rel.SourceID)
		}
		blocks++
	}
	if blocks != 2 {
		t.Errorf("got %d blocks relations, want 2", blocks)
	}
	if n := e.originalLinks(t); n != 0 {
		t.Errorf("original keeps %d repository links, want 0", n)
	}
}

func TestSplit_CopiesLabelsPerRepository(t *testing.T) {
	ctx := context.Background()
	e := newSplitEnv(t, 2)
	// The labels that reach the project: one per scope that can reach an item
	// and one repository label for each linked repository. Repository labels
	// show as "<repository name>/<label name>".
	fake := e.s.withLabels(
		model.Label{Scope: model.LabelScopeProject, ProjectID: &e.project.ID, Name: "bug", Color: "#dc2626"},
		model.Label{Scope: model.LabelScopeNamespace, NamespaceID: e.project.NamespaceID, Name: "blocked", Color: "#ea580c"},
		model.Label{Scope: model.LabelScopeRepository, RepositoryID: &e.repos[0].ID, RepositoryName: e.repos[0].Name, Name: "api", Color: "#16a34a"},
		model.Label{Scope: model.LabelScopeRepository, RepositoryID: &e.repos[1].ID, RepositoryName: e.repos[1].Name, Name: "tests", Color: "#2563eb"},
	)
	ids := map[string]uuid.UUID{}
	for _, l := range fake.reach {
		ids[l.QualifiedName()] = l.ID
	}
	repoIDs := []uuid.UUID{e.repos[0].ID, e.repos[1].ID}
	orig, err := e.s.svc.Create(ctx, e.owner, "TEST", CreateWorkItemInput{
		Type: "task", Title: "Labelled",
		Labels:        []string{"bug", "blocked", ids[e.repos[0].Name+"/api"].String(), ids[e.repos[1].Name+"/tests"].String()},
		RepositoryIDs: repoIDs,
	})
	if err != nil {
		t.Fatalf("creating the labelled original: %v", err)
	}
	if len(orig.LabelDetails) != 4 {
		t.Fatalf("original carries %d labels, want 4: %v", len(orig.LabelDetails), orig.Labels)
	}

	items, err := e.s.svc.Split(ctx, e.owner, "TEST", orig.ItemNumber, e.entries())
	if err != nil {
		t.Fatalf("Split: %v", err)
	}
	want := [][]string{
		{"blocked", "bug", e.repos[0].Name + "/api"},
		{"blocked", "bug", e.repos[1].Name + "/tests"},
	}
	for i, it := range items {
		got := make([]string, len(it.LabelDetails))
		for j, l := range it.LabelDetails {
			got[j] = l.QualifiedName()
			if want := ids[l.QualifiedName()]; l.ID != want {
				t.Errorf("item %d label %q has id %s, want %s", i, got[j], l.ID, want)
			}
		}
		slices.Sort(got)
		slices.Sort(want[i])
		if !slices.Equal(got, want[i]) {
			t.Errorf("item %d labels = %v, want %v", i, got, want[i])
		}
	}
}

func TestSplit_Validation(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name    string
		setup   func(e *splitTestEnv) (*model.AuthInfo, int, []SplitEntry)
		key     string
		params  map[string]string
		wantErr error
	}{
		{"one repository", func(e *splitTestEnv) (*model.AuthInfo, int, []SplitEntry) {
			one, err := e.s.svc.Create(ctx, e.owner, "TEST", CreateWorkItemInput{Type: "task", Title: "One", RepositoryIDs: []uuid.UUID{e.repo.ID}})
			if err != nil {
				t.Fatal(err)
			}
			return e.owner, one.ItemNumber, []SplitEntry{{SourceRepositoryID: e.repo.ID}}
		}, "work_item_split_needs_repos", nil, model.ErrUnprocessable},
		{"missing repository", func(e *splitTestEnv) (*model.AuthInfo, int, []SplitEntry) {
			return e.owner, e.original.ItemNumber, e.entries()[:1]
		}, "work_item_split_repos_mismatch", nil, model.ErrValidation},
		{"extra repository", func(e *splitTestEnv) (*model.AuthInfo, int, []SplitEntry) {
			return e.owner, e.original.ItemNumber, append(e.entries(), SplitEntry{SourceRepositoryID: uuid.New()})
		}, "work_item_split_repos_mismatch", nil, model.ErrValidation},
		{"duplicated repository", func(e *splitTestEnv) (*model.AuthInfo, int, []SplitEntry) {
			return e.owner, e.original.ItemNumber, []SplitEntry{{SourceRepositoryID: e.repo.ID}, {SourceRepositoryID: e.repo.ID}}
		}, "work_item_split_repos_mismatch", nil, model.ErrValidation},
		{"unassigned repository", func(e *splitTestEnv) (*model.AuthInfo, int, []SplitEntry) {
			if err := e.assignments.Unassign(ctx, e.project.ID, e.repos[1].ID); err != nil {
				t.Fatal(err)
			}
			return e.owner, e.original.ItemNumber, e.entries()
		}, "work_item_split_repo_unassigned", map[string]string{"name": "acme/web1"}, model.ErrUnprocessable},
		{"title too long", func(e *splitTestEnv) (*model.AuthInfo, int, []SplitEntry) {
			return e.owner, e.original.ItemNumber, e.entries(strings.Repeat("a", model.MaxWorkItemTitleLen+1))
		}, "", nil, model.ErrValidation},
		{"viewer", func(e *splitTestEnv) (*model.AuthInfo, int, []SplitEntry) {
			return e.user(model.ProjectRoleViewer), e.original.ItemNumber, e.entries()
		}, "", nil, model.ErrForbidden},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newSplitEnv(t, 2)
			info, number, entries := tc.setup(e)
			items, relations, links := e.liveItems(), len(e.s.relationRepo.relations), len(e.links.links)
			_, err := e.s.svc.Split(ctx, info, "TEST", number, entries)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("got %v, want %v", err, tc.wantErr)
			}
			key, params := model.ErrorKey(err)
			if key != tc.key {
				t.Errorf("key %q, want %q", key, tc.key)
			}
			for k, v := range tc.params {
				if params[k] != v {
					t.Errorf("param %s = %q, want %q", k, params[k], v)
				}
			}
			if e.liveItems() != items || len(e.s.relationRepo.relations) != relations || len(e.links.links) != links {
				t.Errorf("a refused split must write nothing")
			}
		})
	}
}

// assertUndone checks a failed split left the original as it was: both links,
// no relations and no live new items.
func assertUndone(t *testing.T, e *splitTestEnv, itemsBefore int) {
	t.Helper()
	if n := e.originalLinks(t); n != len(e.repos) {
		t.Errorf("original has %d links, want %d", n, len(e.repos))
	}
	if n := len(e.s.relationRepo.relations); n != 0 {
		t.Errorf("%d relations left", n)
	}
	if n := e.liveItems(); n != itemsBefore {
		t.Errorf("%d live items, want %d", n, itemsBefore)
	}
}

func TestSplit_CompensatesCreateFailure(t *testing.T) {
	e := newSplitEnv(t, 2)
	before := e.liveItems()
	e.s.itemRepo.createErrOn = e.s.itemRepo.creates + 2
	_, err := e.s.svc.Split(context.Background(), e.owner, "TEST", e.original.ItemNumber, e.entries())
	if err == nil || !strings.Contains(err.Error(), "insert failed") || splitKey(err) == "work_item_split_incomplete" {
		t.Fatalf("got %v", err)
	}
	assertUndone(t, e, before)
}

func TestSplit_CompensatesLinkFailure(t *testing.T) {
	e := newSplitEnv(t, 2)
	before := e.liveItems()
	e.links.linkManyErr = errors.New("db down")
	_, err := e.s.svc.Split(context.Background(), e.owner, "TEST", e.original.ItemNumber, e.entries())
	if splitKey(err) != "work_item_split_link_failed" || !errors.Is(err, model.ErrConflict) {
		t.Fatalf("got %v", err)
	}
	assertUndone(t, e, before)
}

func TestSplit_CompensatesRelationFailure(t *testing.T) {
	e := newSplitEnv(t, 2)
	before := e.liveItems()
	boom := errors.New("relation insert failed")
	e.s.relationRepo.createErr = boom
	_, err := e.s.svc.Split(context.Background(), e.owner, "TEST", e.original.ItemNumber, e.entries())
	if !errors.Is(err, boom) {
		t.Fatalf("got %v", err)
	}
	assertUndone(t, e, before)
}

func TestSplit_CompensatesUnlinkFailure(t *testing.T) {
	e := newSplitEnv(t, 2)
	before := e.liveItems()
	e.links.unlinkErrOn = e.links.unlinks + 2
	_, err := e.s.svc.Split(context.Background(), e.owner, "TEST", e.original.ItemNumber, e.entries())
	if err == nil || !strings.Contains(err.Error(), "unlink failed") {
		t.Fatalf("got %v", err)
	}
	assertUndone(t, e, before)
}

func TestSplit_UndoFailureIsIncomplete(t *testing.T) {
	e := newSplitEnv(t, 2)
	e.links.unlinkErrOn = e.links.unlinks + 2
	e.links.linkErr = errors.New("relink failed")
	_, err := e.s.svc.Split(context.Background(), e.owner, "TEST", e.original.ItemNumber, e.entries())
	if splitKey(err) != "work_item_split_incomplete" || !errors.Is(err, model.ErrConflict) {
		t.Fatalf("got %v", err)
	}
}

func TestSplitTitle(t *testing.T) {
	if got := splitTitle("Fix it", "acme/api"); got != "Fix it (acme/api)" {
		t.Errorf("short: %q", got)
	}
	got := splitTitle(strings.Repeat("a", 498), "acme/api")
	if len(got) != model.MaxWorkItemTitleLen || !strings.HasSuffix(got, " (acme/api)") {
		t.Errorf("long ASCII: %d bytes, %q", len(got), got[len(got)-12:])
	}
	got = splitTitle(strings.Repeat("é", 300), "acme/api")
	if !utf8.ValidString(got) || len(got) > model.MaxWorkItemTitleLen || !strings.HasSuffix(got, " (acme/api)") {
		t.Errorf("multibyte: valid %v, %d bytes", utf8.ValidString(got), len(got))
	}
}

func TestSplitDescription(t *testing.T) {
	blank := "  \n"
	for _, orig := range []*string{nil, &blank} {
		if got := splitDescription("TEST-1", "acme/api", orig); got != "Split from TEST-1 for acme/api." {
			t.Errorf("empty original: %q", got)
		}
	}
	huge := strings.Repeat("é", model.MaxWorkItemDescriptionLen/2)
	got := splitDescription("TEST-1", "acme/api", &huge)
	if len(got) > model.MaxWorkItemDescriptionLen || !utf8.ValidString(got) || !strings.HasPrefix(got, "Split from TEST-1 for acme/api.\n\n") {
		t.Errorf("huge original: %d bytes, valid %v", len(got), utf8.ValidString(got))
	}
	// A split description is cut by bytes, which never exceeds the character
	// limit validateWorkItemDescription checks.
	cjk := strings.Repeat("漢", model.MaxWorkItemDescriptionLen)
	cut := splitDescription("TEST-1", "acme/api", &cjk)
	if err := validateWorkItemDescription(&cut); err != nil {
		t.Errorf("split of a description in 3-byte characters is refused: %v", err)
	}
}

func TestRepoDisplayName(t *testing.T) {
	empty, full := "", "acme/api"
	for _, tc := range []struct {
		full *string
		want string
	}{{nil, "api"}, {&empty, "api"}, {&full, "acme/api"}} {
		if got := repoDisplayName(&model.SourceRepo{Name: "api", FullName: tc.full}); got != tc.want {
			t.Errorf("full %v: %q, want %q", tc.full, got, tc.want)
		}
	}
}

// A client that disconnects mid-split must not leave items behind: the writes
// run to completion (or are undone) whatever the request context does.
func TestSplit_FinishesAfterClientCancels(t *testing.T) {
	e := newSplitEnv(t, 2)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	e.s.itemRepo.afterCreate = cancel
	e.s.itemRepo.honorCtx = true
	items, err := e.s.svc.Split(ctx, e.owner, "TEST", e.original.ItemNumber, e.entries())
	if err != nil {
		t.Fatalf("Split after cancel: %v", err)
	}
	if len(items) != 2 || e.originalLinks(t) != 0 || len(e.s.relationRepo.relations) != 2 {
		t.Fatalf("items %d, original links %d, relations %d", len(items), e.originalLinks(t), len(e.s.relationRepo.relations))
	}
}

// Fields the create path re-checks are dropped when they no longer hold,
// rather than failing the split: it is the only way past the start block.
func TestSplit_DropsStaleAssignee(t *testing.T) {
	e := newSplitEnv(t, 2)
	viewer := e.user(model.ProjectRoleViewer)
	e.s.itemRepo.items[e.original.ID].AssigneeID = &viewer.UserID
	items, err := e.s.svc.Split(context.Background(), e.owner, "TEST", e.original.ItemNumber, e.entries())
	if err != nil {
		t.Fatalf("Split: %v", err)
	}
	for _, it := range items {
		if it.AssigneeID != nil {
			t.Errorf("%d kept assignee %s", it.ItemNumber, *it.AssigneeID)
		}
	}
}

func TestSplit_CopiesComplexity(t *testing.T) {
	e := newSplitEnv(t, 2)
	e.s.itemRepo.items[e.original.ID].Complexity = ptr(model.ComplexityMedium)
	items, err := e.s.svc.Split(context.Background(), e.owner, "TEST", e.original.ItemNumber, e.entries())
	if err != nil {
		t.Fatalf("Split: %v", err)
	}
	if len(items) == 0 {
		t.Fatal("Split made no items")
	}
	for _, it := range items {
		if it.Complexity == nil || *it.Complexity != model.ComplexityMedium {
			t.Errorf("%d complexity = %v, want medium", it.ItemNumber, it.Complexity)
		}
	}
}

func TestSplit_DropsParentCallerCannotWrite(t *testing.T) {
	ctx := context.Background()
	e := newSplitEnv(t, 2)
	other := &model.Project{ID: uuid.New(), Key: "OTHER", Name: "Other", NamespaceID: e.project.NamespaceID}
	e.s.projectRepo.Create(ctx, other)
	parent := &model.WorkItem{ID: uuid.New(), ProjectID: other.ID, Type: "epic", Title: "Elsewhere", Status: "open"}
	if err := e.s.itemRepo.Create(ctx, parent); err != nil {
		t.Fatal(err)
	}
	e.s.itemRepo.items[e.original.ID].ParentID = &parent.ID
	items, err := e.s.svc.Split(ctx, e.owner, "TEST", e.original.ItemNumber, e.entries())
	if err != nil {
		t.Fatalf("Split: %v", err)
	}
	for _, it := range items {
		if p := e.s.itemRepo.items[it.ID].ParentID; p != nil {
			t.Errorf("%d kept parent %s in a project the caller can't write to", it.ItemNumber, *p)
		}
	}
}
