package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

type srFakeLinks struct {
	catalog     *srFakeCatalog
	assignments *srFakeAssignments
	links       map[[2]uuid.UUID]model.WorkItemSourceRepo // {workItemID, repoID}
	linkManyErr error
	linkErr     error // returned by Link (not by LinkMany)
	unlinks     int   // calls to Unlink
	unlinkErrOn int   // when > 0, the unlinkErrOn-th Unlink (from 1) fails
	listErr     error // returned by ListByWorkItem
}

func newSRFakeLinks(c *srFakeCatalog, a *srFakeAssignments) *srFakeLinks {
	return &srFakeLinks{catalog: c, assignments: a, links: map[[2]uuid.UUID]model.WorkItemSourceRepo{}}
}

func (f *srFakeLinks) Link(_ context.Context, itemID, repoID, userID uuid.UUID) (bool, error) {
	if f.linkErr != nil {
		return false, f.linkErr
	}
	return f.insert(itemID, repoID, userID), nil
}

func (f *srFakeLinks) insert(itemID, repoID, userID uuid.UUID) bool {
	key := [2]uuid.UUID{itemID, repoID}
	if _, ok := f.links[key]; ok {
		return false
	}
	f.links[key] = model.WorkItemSourceRepo{LinkedBy: userID, LinkedAt: time.Now().UTC()}
	return true
}

func (f *srFakeLinks) LinkMany(_ context.Context, itemID uuid.UUID, repoIDs []uuid.UUID, userID uuid.UUID) error {
	if f.linkManyErr != nil {
		return f.linkManyErr
	}
	for _, id := range repoIDs {
		f.insert(itemID, id, userID)
	}
	return nil
}

func (f *srFakeLinks) Unlink(_ context.Context, itemID, repoID uuid.UUID) error {
	f.unlinks++
	if f.unlinkErrOn > 0 && f.unlinks == f.unlinkErrOn {
		return errors.New("unlink failed")
	}
	key := [2]uuid.UUID{itemID, repoID}
	if _, ok := f.links[key]; !ok {
		return model.ErrNotFound
	}
	delete(f.links, key)
	return nil
}

func (f *srFakeLinks) ListByWorkItem(_ context.Context, itemID, projectID uuid.UUID) ([]model.WorkItemSourceRepo, error) {
	if f.listErr != nil {
		return nil, f.listErr
	}
	var out []model.WorkItemSourceRepo
	for key, l := range f.links {
		repo, ok := f.catalog.repos[key[1]]
		if key[0] != itemID || !ok || f.catalog.deleted[key[1]] {
			continue
		}
		l.SourceRepo = *repo
		l.Assigned = f.assignments.pairs[[2]uuid.UUID{projectID, key[1]}]
		out = append(out, l)
	}
	return out, nil
}

func (f *srFakeLinks) ListSummariesByWorkItems(_ context.Context, workItemIDs []uuid.UUID) (map[uuid.UUID][]model.WorkItemRepoSummary, error) {
	wanted := make(map[uuid.UUID]bool, len(workItemIDs))
	for _, id := range workItemIDs {
		wanted[id] = true
	}
	out := make(map[uuid.UUID][]model.WorkItemRepoSummary)
	for key := range f.links {
		if !wanted[key[0]] {
			continue
		}
		repo, ok := f.catalog.repos[key[1]]
		if !ok || f.catalog.deleted[key[1]] {
			continue
		}
		out[key[0]] = append(out[key[0]], model.WorkItemRepoSummary{
			ID:       repo.ID,
			Name:     repo.Name,
			URL:      repo.URL,
			Provider: repo.Provider,
		})
	}
	return out, nil
}

type srItemEnv struct {
	s           *testWorkItemSetup
	catalog     *srFakeCatalog
	assignments *srFakeAssignments
	links       *srFakeLinks
	project     *model.Project
	owner       *model.AuthInfo
	repo        *model.SourceRepo
}

// newSRItemEnv wires source repositories into a work item service, with a
// project in a namespace and one repository assigned to it.
func newSRItemEnv(t *testing.T) *srItemEnv {
	t.Helper()
	e := &srItemEnv{s: newTestWorkItemSetup(), catalog: newSRFakeCatalog()}
	e.assignments = newSRFakeAssignments(e.catalog)
	e.links = newSRFakeLinks(e.catalog, e.assignments)
	WithSourceRepos(e.links, e.catalog, e.assignments)(e.s.svc)

	e.owner = userAuthInfo()
	e.project = setupProjectWithMember(t, e.s.projectRepo, e.s.memberRepo, e.owner, model.ProjectRoleOwner)
	nsID := uuid.New()
	e.project.NamespaceID = &nsID

	e.repo = &model.SourceRepo{ID: uuid.New(), NamespaceID: nsID, Name: "acme/api", URL: "https://github.com/acme/api",
		Provider: model.SourceRepoProviderGitHub, SyncStatus: model.SourceRepoSyncOK}
	e.catalog.Create(context.Background(), e.repo)
	e.assignments.Assign(context.Background(), e.project.ID, e.repo.ID)
	return e
}

func (e *srItemEnv) user(role string) *model.AuthInfo {
	info := userAuthInfo()
	e.s.memberRepo.Add(context.Background(), &model.ProjectMember{ID: uuid.New(), ProjectID: e.project.ID, UserID: info.UserID, Role: role})
	return info
}

func countEvents(events []model.WorkItemEvent, eventType string) int {
	n := 0
	for _, ev := range events {
		if ev.EventType == eventType {
			n++
		}
	}
	return n
}

func TestLinkItemRepo_IdempotentAndRecordsOneEvent(t *testing.T) {
	e := newSRItemEnv(t)
	item, err := e.s.svc.Create(context.Background(), e.owner, "TEST", validCreateInput())
	if err != nil {
		t.Fatal(err)
	}

	link, created, err := e.s.svc.LinkItemRepo(context.Background(), e.owner, "TEST", item.ItemNumber, e.repo.ID)
	if err != nil || !created || !link.Assigned || link.ID != e.repo.ID {
		t.Fatalf("first link: %+v created=%v err=%v", link, created, err)
	}
	if _, created, err = e.s.svc.LinkItemRepo(context.Background(), e.owner, "TEST", item.ItemNumber, e.repo.ID); err != nil || created {
		t.Fatalf("second link: created=%v err=%v", created, err)
	}

	events := e.s.eventRepo.events[item.ID]
	if n := countEvents(events, model.WorkItemEventRepositoryLinked); n != 1 {
		t.Fatalf("repository_linked events = %d, want 1", n)
	}
	for _, ev := range events {
		if ev.EventType == model.WorkItemEventRepositoryLinked && ev.Metadata["repository_name"] != "acme/api" {
			t.Fatalf("metadata = %v", ev.Metadata)
		}
	}
}

func TestLinkItemRepo_Rejections(t *testing.T) {
	e := newSRItemEnv(t)
	item, _ := e.s.svc.Create(context.Background(), e.owner, "TEST", validCreateInput())

	unassigned := &model.SourceRepo{ID: uuid.New(), NamespaceID: *e.project.NamespaceID, Name: "b", URL: "https://github.com/a/b", Provider: model.SourceRepoProviderGitHub}
	e.catalog.Create(context.Background(), unassigned)
	_, _, err := e.s.svc.LinkItemRepo(context.Background(), e.owner, "TEST", item.ItemNumber, unassigned.ID)
	if srErrKey(err) != "repo_not_assigned_to_project" {
		t.Fatalf("unassigned: %v", err)
	}

	// A stale assignment to a repository of another namespace is rejected too.
	foreign := &model.SourceRepo{ID: uuid.New(), NamespaceID: uuid.New(), Name: "x", URL: "https://github.com/x/y", Provider: model.SourceRepoProviderGitHub}
	e.catalog.Create(context.Background(), foreign)
	e.assignments.Assign(context.Background(), e.project.ID, foreign.ID)
	if _, _, err := e.s.svc.LinkItemRepo(context.Background(), e.owner, "TEST", item.ItemNumber, foreign.ID); srErrKey(err) != "repo_not_assigned_to_project" {
		t.Fatalf("foreign: %v", err)
	}

	if _, _, err := e.s.svc.LinkItemRepo(context.Background(), e.user(model.ProjectRoleViewer), "TEST", item.ItemNumber, e.repo.ID); !errors.Is(err, model.ErrForbidden) {
		t.Fatalf("viewer: %v", err)
	}
}

func TestUnlinkItemRepo_AllowedAfterUnassign(t *testing.T) {
	e := newSRItemEnv(t)
	item, _ := e.s.svc.Create(context.Background(), e.owner, "TEST", validCreateInput())
	if _, _, err := e.s.svc.LinkItemRepo(context.Background(), e.owner, "TEST", item.ItemNumber, e.repo.ID); err != nil {
		t.Fatal(err)
	}
	e.assignments.Unassign(context.Background(), e.project.ID, e.repo.ID)

	links, err := e.s.svc.ListItemRepos(context.Background(), e.user(model.ProjectRoleViewer), "TEST", item.ItemNumber)
	if err != nil || len(links) != 1 || links[0].Assigned {
		t.Fatalf("viewer list after unassign: %+v, err %v", links, err)
	}
	if err := e.s.svc.UnlinkItemRepo(context.Background(), e.owner, "TEST", item.ItemNumber, e.repo.ID); err != nil {
		t.Fatalf("unlink: %v", err)
	}
	if n := countEvents(e.s.eventRepo.events[item.ID], model.WorkItemEventRepositoryUnlinked); n != 1 {
		t.Fatalf("repository_unlinked events = %d", n)
	}
	if err := e.s.svc.UnlinkItemRepo(context.Background(), e.owner, "TEST", item.ItemNumber, e.repo.ID); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("second unlink: %v", err)
	}
}

func TestCreate_WithRepositoryIDsLinksThem(t *testing.T) {
	e := newSRItemEnv(t)
	input := validCreateInput()
	input.RepositoryIDs = []uuid.UUID{e.repo.ID, e.repo.ID} // duplicates collapse
	item, err := e.s.svc.Create(context.Background(), e.owner, "TEST", input)
	if err != nil {
		t.Fatal(err)
	}
	links, _ := e.s.svc.ListItemRepos(context.Background(), e.owner, "TEST", item.ItemNumber)
	if len(links) != 1 {
		t.Fatalf("links = %d", len(links))
	}
	if n := countEvents(e.s.eventRepo.events[item.ID], model.WorkItemEventRepositoryLinked); n != 1 {
		t.Fatalf("repository_linked events = %d", n)
	}
}

func TestCreate_WithUnassignedRepositoryRejectedBeforeInsert(t *testing.T) {
	e := newSRItemEnv(t)
	input := validCreateInput()
	input.RepositoryIDs = []uuid.UUID{uuid.New()}
	if _, err := e.s.svc.Create(context.Background(), e.owner, "TEST", input); srErrKey(err) != "repo_not_assigned_to_project" {
		t.Fatalf("error = %v", err)
	}
	item, err := e.s.svc.Create(context.Background(), e.owner, "TEST", validCreateInput())
	if err != nil || item.ItemNumber != 1 {
		t.Fatalf("rejected create must not consume an item number: number=%d err=%v", item.ItemNumber, err)
	}
}

func TestCreate_LinkFailureKeepsItem(t *testing.T) {
	e := newSRItemEnv(t)
	e.links.linkManyErr = errors.New("db down")
	input := validCreateInput()
	input.RepositoryIDs = []uuid.UUID{e.repo.ID}
	item, err := e.s.svc.Create(context.Background(), e.owner, "TEST", input)
	if err != nil || item == nil {
		t.Fatalf("create must succeed when only linking fails: %v", err)
	}
	if n := countEvents(e.s.eventRepo.events[item.ID], model.WorkItemEventRepositoryLinked); n != 0 {
		t.Fatalf("no link event may be recorded for a failed link, got %d", n)
	}
}

func TestList_AttachesRepoSummaries(t *testing.T) {
	e := newSRItemEnv(t)
	input := validCreateInput()
	input.RepositoryIDs = []uuid.UUID{e.repo.ID}
	withRepo, err := e.s.svc.Create(context.Background(), e.owner, "TEST", input)
	if err != nil {
		t.Fatal(err)
	}
	withoutRepo, err := e.s.svc.Create(context.Background(), e.owner, "TEST", validCreateInput())
	if err != nil {
		t.Fatal(err)
	}

	list, err := e.s.svc.List(context.Background(), e.owner, "TEST", &model.WorkItemFilter{})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	byID := make(map[uuid.UUID]model.WorkItem, len(list.Items))
	for _, it := range list.Items {
		byID[it.ID] = it
	}
	if got := byID[withRepo.ID].Repositories; len(got) != 1 || got[0].ID != e.repo.ID || got[0].Name != e.repo.Name {
		t.Fatalf("expected repo summary on linked item, got %+v", got)
	}
	if got := byID[withoutRepo.ID].Repositories; len(got) != 0 {
		t.Fatalf("expected no repo summaries on unlinked item, got %+v", got)
	}
}

func TestUnlinkItemRepo_RecordsStrippedLabels(t *testing.T) {
	e := newSRItemEnv(t)
	labels := e.s.withLabels()
	item, _ := e.s.svc.Create(context.Background(), e.owner, "TEST", validCreateInput())
	if _, _, err := e.s.svc.LinkItemRepo(context.Background(), e.owner, "TEST", item.ItemNumber, e.repo.ID); err != nil {
		t.Fatal(err)
	}
	repoID := e.repo.ID
	labels.stripped = []model.StrippedLabel{{
		WorkItemID: item.ID, ProjectID: e.project.ID,
		Label: model.ItemLabel{ID: uuid.New(), Name: "api", Color: "#64748b", Scope: model.LabelScopeRepository, RepositoryID: &repoID, RepositoryName: "acme/api"},
	}}

	// A failing unlink writes no event and leaves the link.
	labels.unlinkErr = errors.New("boom")
	if err := e.s.svc.UnlinkItemRepo(context.Background(), e.owner, "TEST", item.ItemNumber, e.repo.ID); err == nil {
		t.Fatalf("an unlink that failed reported success")
	}
	if n := len(e.links.links); n != 1 || countEvents(e.s.eventRepo.events[item.ID], model.WorkItemEventUnlabeled) != 0 {
		t.Errorf("a failed unlink left %d links and %+v", n, e.s.eventRepo.events[item.ID])
	}

	labels.unlinkErr = nil
	if err := e.s.svc.UnlinkItemRepo(context.Background(), e.owner, "TEST", item.ItemNumber, e.repo.ID); err != nil {
		t.Fatalf("unlink: %v", err)
	}
	events := e.s.eventRepo.events[item.ID]
	if countEvents(events, model.WorkItemEventRepositoryUnlinked) != 1 || countEvents(events, model.WorkItemEventUnlabeled) != 1 {
		t.Errorf("events = %+v, want one repository_unlinked and one unlabeled", events)
	}
	if n := len(e.links.links); n != 0 {
		t.Errorf("%d links remain", n)
	}
}
