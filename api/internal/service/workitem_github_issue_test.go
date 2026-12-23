package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

// The issue text the fakes hold, which no event may carry.
const (
	ghiTitle = "SECRET-TITLE login returns 500"
	ghiBody  = "SECRET-BODY stack trace"
	ghiLabel = "SECRET-LABEL"
)

// ghiFakeStore is the copied issues and the links to them.
type ghiFakeStore struct {
	catalog     *srFakeCatalog
	assignments *srFakeAssignments
	project     *model.Project
	issues      map[uuid.UUID]model.GitHubIssue
	links       map[[2]uuid.UUID]model.WorkItemGitHubIssue // {workItemID, issueID}
	lookups     int                                        // calls to GetByRepoAndNumber
	writes      int                                        // calls to Link, LinkMany and Unlink
	linkManyErr error
}

func (f *ghiFakeStore) GetByRepoAndNumber(_ context.Context, repoID uuid.UUID, number int) (*model.GitHubIssue, error) {
	f.lookups++
	for _, i := range f.issues {
		if i.SourceRepositoryID == repoID && i.Number == number {
			return &i, nil
		}
	}
	return nil, model.ErrNotFound
}

func (f *ghiFakeStore) insert(itemID, issueID, userID uuid.UUID) bool {
	key := [2]uuid.UUID{itemID, issueID}
	if _, ok := f.links[key]; ok {
		return false
	}
	f.links[key] = model.WorkItemGitHubIssue{LinkedBy: &userID, LinkedAt: time.Now().UTC()}
	return true
}

func (f *ghiFakeStore) Link(_ context.Context, itemID, issueID, userID uuid.UUID) (bool, error) {
	f.writes++
	return f.insert(itemID, issueID, userID), nil
}

func (f *ghiFakeStore) LinkMany(_ context.Context, itemID uuid.UUID, issueIDs []uuid.UUID, userID uuid.UUID) error {
	f.writes++
	if f.linkManyErr != nil {
		return f.linkManyErr
	}
	for _, id := range issueIDs {
		f.insert(itemID, id, userID)
	}
	return nil
}

func (f *ghiFakeStore) Unlink(_ context.Context, itemID, issueID uuid.UUID) error {
	f.writes++
	key := [2]uuid.UUID{itemID, issueID}
	if _, ok := f.links[key]; !ok {
		return model.ErrNotFound
	}
	delete(f.links, key)
	return nil
}

func (f *ghiFakeStore) ListByWorkItem(_ context.Context, itemID, projectID uuid.UUID) ([]model.WorkItemGitHubIssue, error) {
	var out []model.WorkItemGitHubIssue
	for key, l := range f.links {
		if key[0] != itemID {
			continue
		}
		issue := f.issues[key[1]]
		repo := f.catalog.repos[issue.SourceRepositoryID]
		l.Issue = issue
		l.Issue.Body = ""
		l.RepoName, l.RepoFullName = repo.Name, repo.FullName
		l.Assigned = f.assignments.pairs[[2]uuid.UUID{projectID, repo.ID}] &&
			f.project.NamespaceID != nil && *f.project.NamespaceID == repo.NamespaceID
		if !l.Assigned {
			l.Issue = model.GitHubIssue{ID: issue.ID, SourceRepositoryID: repo.ID, Number: issue.Number}
		}
		out = append(out, l)
	}
	slices.SortFunc(out, func(a, b model.WorkItemGitHubIssue) int {
		if c := strings.Compare(strings.ToLower(a.RepoName), strings.ToLower(b.RepoName)); c != 0 {
			return c
		}
		return a.Issue.Number - b.Issue.Number
	})
	return out, nil
}

type ghiEnv struct {
	*srItemEnv
	store *ghiFakeStore
	ref   model.GitHubIssueRef // issue #7 of the assigned repository
}

// newGHIEnv is newSRItemEnv with issue links wired and issue #7 copied in the
// assigned repository.
func newGHIEnv(t *testing.T) *ghiEnv {
	t.Helper()
	e := &ghiEnv{srItemEnv: newSRItemEnv(t)}
	e.store = &ghiFakeStore{
		catalog: e.catalog, assignments: e.assignments, project: e.project,
		issues: map[uuid.UUID]model.GitHubIssue{},
		links:  map[[2]uuid.UUID]model.WorkItemGitHubIssue{},
	}
	WithGitHubIssues(e.store, e.store)(e.s.svc)
	e.ref = e.issue(e.repo.ID, 7)
	return e
}

func (e *ghiEnv) issue(repoID uuid.UUID, number int) model.GitHubIssueRef {
	id := uuid.New()
	e.store.issues[id] = model.GitHubIssue{
		ID: id, SourceRepositoryID: repoID, Number: number, Title: ghiTitle, Body: ghiBody, State: model.GitHubIssueStateOpen,
		Labels: []model.GitHubLabel{{Name: ghiLabel, Color: "ff0000"}},
	}
	return model.GitHubIssueRef{RepositoryID: repoID, Number: number}
}

func (e *ghiEnv) item(t *testing.T) *model.WorkItem {
	t.Helper()
	item, err := e.s.svc.Create(context.Background(), e.owner, "TEST", validCreateInput())
	if err != nil {
		t.Fatal(err)
	}
	return item
}

// issueEvents returns the item's events of one type.
func (e *ghiEnv) issueEvents(itemID uuid.UUID, eventType string) []model.WorkItemEvent {
	var out []model.WorkItemEvent
	for _, ev := range e.s.eventRepo.events[itemID] {
		if ev.EventType == eventType {
			out = append(out, ev)
		}
	}
	return out
}

func TestLinkItemIssue_LinksAndRecordsEvent(t *testing.T) {
	e := newGHIEnv(t)
	item := e.item(t)

	link, created, err := e.s.svc.LinkItemIssue(context.Background(), e.owner, "TEST", item.ItemNumber, e.ref)
	if err != nil || !created {
		t.Fatalf("link: created=%v err=%v", created, err)
	}
	if !link.Assigned || link.Issue.Number != 7 || link.Issue.Title != ghiTitle || link.RepoName != "acme/api" ||
		link.LinkedBy == nil || *link.LinkedBy != e.owner.UserID {
		t.Fatalf("link = %+v", link)
	}
	events := e.issueEvents(item.ID, model.WorkItemEventGitHubIssueLinked)
	if len(events) != 1 || events[0].Visibility != model.VisibilityInternal {
		t.Fatalf("events = %+v, want one internal github_issue_linked", events)
	}
}

func TestLinkItemIssue_TwiceIsNotAnError(t *testing.T) {
	e := newGHIEnv(t)
	item := e.item(t)
	for i, want := range []bool{true, false} {
		link, created, err := e.s.svc.LinkItemIssue(context.Background(), e.owner, "TEST", item.ItemNumber, e.ref)
		if err != nil || created != want || link == nil {
			t.Fatalf("link #%d: created=%v err=%v", i+1, created, err)
		}
	}
	if n := len(e.issueEvents(item.ID, model.WorkItemEventGitHubIssueLinked)); n != 1 {
		t.Fatalf("github_issue_linked events = %d, want 1", n)
	}
}

func TestLinkItemIssue_EventCarriesNoIssueText(t *testing.T) {
	e := newGHIEnv(t)
	item := e.item(t)
	info := *e.owner
	info.ViaAgent = &model.AssistantAgentRef{Key: "helper", Name: "Helper"}
	if _, _, err := e.s.svc.LinkItemIssue(context.Background(), &info, "TEST", item.ItemNumber, e.ref); err != nil {
		t.Fatal(err)
	}
	if err := e.s.svc.UnlinkItemIssue(context.Background(), &info, "TEST", item.ItemNumber, e.ref); err != nil {
		t.Fatal(err)
	}
	for _, eventType := range []string{model.WorkItemEventGitHubIssueLinked, model.WorkItemEventGitHubIssueUnlinked} {
		events := e.issueEvents(item.ID, eventType)
		if len(events) != 1 {
			t.Fatalf("%s events = %d, want 1", eventType, len(events))
		}
		md := events[0].Metadata
		var keys []string
		for k, v := range md {
			keys = append(keys, k)
			for _, text := range []string{ghiTitle, ghiBody, ghiLabel} {
				if strings.Contains(fmt.Sprint(v), text) {
					t.Errorf("%s: %s carries issue text: %v", eventType, k, v)
				}
			}
		}
		slices.Sort(keys)
		want := []string{"issue_number", "repository_id", "repository_name", "via_agent_key", "via_agent_name"}
		if !slices.Equal(keys, want) {
			t.Errorf("%s: metadata keys = %v, want %v", eventType, keys, want)
		}
		if md["repository_id"] != e.repo.ID.String() || md["repository_name"] != "acme/api" || md["issue_number"] != 7 {
			t.Errorf("%s: metadata = %v", eventType, md)
		}
	}
}

func TestLinkItemIssue_RepoNotAssigned(t *testing.T) {
	e := newGHIEnv(t)
	item := e.item(t)

	unassigned := &model.SourceRepo{ID: uuid.New(), NamespaceID: *e.project.NamespaceID, Name: "b", URL: "https://github.com/a/b", Provider: model.SourceRepoProviderGitHub}
	e.catalog.Create(context.Background(), unassigned)
	// An assignment left over from another namespace does not count either.
	foreign := &model.SourceRepo{ID: uuid.New(), NamespaceID: uuid.New(), Name: "x", URL: "https://github.com/x/y", Provider: model.SourceRepoProviderGitHub}
	e.catalog.Create(context.Background(), foreign)
	e.assignments.Assign(context.Background(), e.project.ID, foreign.ID)

	for name, repoID := range map[string]uuid.UUID{"unassigned": unassigned.ID, "other namespace": foreign.ID} {
		ref := e.issue(repoID, 1)
		_, _, err := e.s.svc.LinkItemIssue(context.Background(), e.owner, "TEST", item.ItemNumber, ref)
		if !errors.Is(err, model.ErrValidation) || srErrKey(err) != "issue_repo_not_in_project" {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	if e.store.lookups != 0 || e.store.writes != 0 {
		t.Errorf("lookups = %d, writes = %d; want none", e.store.lookups, e.store.writes)
	}
}

func TestLinkItemIssue_UnknownIssue(t *testing.T) {
	e := newGHIEnv(t)
	item := e.item(t)
	ref := model.GitHubIssueRef{RepositoryID: e.repo.ID, Number: 999}
	if _, _, err := e.s.svc.LinkItemIssue(context.Background(), e.owner, "TEST", item.ItemNumber, ref); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
	if e.store.writes != 0 {
		t.Fatalf("writes = %d", e.store.writes)
	}
}

func TestItemIssues_Access(t *testing.T) {
	systemKey := func(e *ghiEnv) *model.AuthInfo {
		// The user ID of the project's owner, as the key of an admin who made it has.
		return &model.AuthInfo{UserID: e.owner.UserID, GlobalRole: model.RoleUser, KeyType: model.KeyTypeSystem}
	}
	role := func(r string) func(*ghiEnv) *model.AuthInfo {
		return func(e *ghiEnv) *model.AuthInfo { return e.user(r) }
	}
	cases := []struct {
		name        string
		info        func(*ghiEnv) *model.AuthInfo
		read, write error
	}{
		{"system admin", func(*ghiEnv) *model.AuthInfo { return &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleAdmin} }, nil, nil},
		{"owner", role(model.ProjectRoleOwner), nil, nil},
		{"admin", role(model.ProjectRoleAdmin), nil, nil},
		{"member", role(model.ProjectRoleMember), nil, nil},
		{"viewer", role(model.ProjectRoleViewer), nil, model.ErrForbidden},
		{"customer", role(model.ProjectRoleCustomer), model.ErrNotFound, model.ErrNotFound},
		{"non-member", func(*ghiEnv) *model.AuthInfo { return userAuthInfo() }, model.ErrNotFound, model.ErrNotFound},
		{"system key", systemKey, model.ErrNotFound, model.ErrNotFound},
		{"admin's system key", func(e *ghiEnv) *model.AuthInfo {
			info := systemKey(e)
			info.GlobalRole = model.RoleAdmin
			return info
		}, model.ErrNotFound, model.ErrNotFound},
	}
	ctx := context.Background()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newGHIEnv(t)
			item := e.item(t)
			linked := e.issue(e.repo.ID, 8)
			if _, _, err := e.s.svc.LinkItemIssue(ctx, e.owner, "TEST", item.ItemNumber, linked); err != nil {
				t.Fatal(err)
			}
			info := tc.info(e)
			writes, events := e.store.writes, len(e.s.eventRepo.events[item.ID])

			links, err := e.s.svc.ListItemIssues(ctx, info, "TEST", item.ItemNumber)
			if !errors.Is(err, tc.read) || (tc.read == nil && len(links) != 1) || (tc.read != nil && links != nil) {
				t.Errorf("list: %v, %v; want %v", links, err, tc.read)
			}
			link, _, err := e.s.svc.LinkItemIssue(ctx, info, "TEST", item.ItemNumber, e.ref)
			if !errors.Is(err, tc.write) || (tc.write != nil && link != nil) {
				t.Errorf("link: %v; want %v", err, tc.write)
			}
			if err := e.s.svc.UnlinkItemIssue(ctx, info, "TEST", item.ItemNumber, linked); !errors.Is(err, tc.write) {
				t.Errorf("unlink: %v; want %v", err, tc.write)
			}
			if tc.write != nil && (e.store.writes != writes || len(e.s.eventRepo.events[item.ID]) != events) {
				t.Errorf("a refused caller wrote something: writes %d -> %d", writes, e.store.writes)
			}
		})
	}
}

func TestUnlinkItemIssue(t *testing.T) {
	for name, unassign := range map[string]bool{"assigned": false, "unassigned": true} {
		t.Run(name, func(t *testing.T) {
			e := newGHIEnv(t)
			item := e.item(t)
			ctx := context.Background()
			if _, _, err := e.s.svc.LinkItemIssue(ctx, e.owner, "TEST", item.ItemNumber, e.ref); err != nil {
				t.Fatal(err)
			}
			if unassign {
				e.assignments.Unassign(ctx, e.project.ID, e.repo.ID)
				links, err := e.s.svc.ListItemIssues(ctx, e.owner, "TEST", item.ItemNumber)
				if err != nil || len(links) != 1 || links[0].Assigned || links[0].Issue.Title != "" {
					t.Fatalf("list after unassign: %+v, %v", links, err)
				}
			}
			if err := e.s.svc.UnlinkItemIssue(ctx, e.owner, "TEST", item.ItemNumber, e.ref); err != nil {
				t.Fatalf("unlink: %v", err)
			}
			events := e.issueEvents(item.ID, model.WorkItemEventGitHubIssueUnlinked)
			if len(events) != 1 || events[0].Visibility != model.VisibilityInternal || events[0].Metadata["repository_name"] != "acme/api" {
				t.Fatalf("events = %+v", events)
			}
			if err := e.s.svc.UnlinkItemIssue(ctx, e.owner, "TEST", item.ItemNumber, e.ref); !errors.Is(err, model.ErrNotFound) {
				t.Fatalf("second unlink: %v", err)
			}
			if n := len(e.issueEvents(item.ID, model.WorkItemEventGitHubIssueUnlinked)); n != 1 {
				t.Fatalf("github_issue_unlinked events = %d, want 1", n)
			}
		})
	}
}

func TestCreate_WithGitHubIssues(t *testing.T) {
	e := newGHIEnv(t)
	other := e.issue(e.repo.ID, 8)
	input := validCreateInput()
	input.GitHubIssues = []model.GitHubIssueRef{e.ref, other, e.ref} // duplicates collapse
	item, err := e.s.svc.Create(context.Background(), e.owner, "TEST", input)
	if err != nil {
		t.Fatal(err)
	}
	links, err := e.s.svc.ListItemIssues(context.Background(), e.owner, "TEST", item.ItemNumber)
	if err != nil || len(links) != 2 {
		t.Fatalf("links = %+v, %v", links, err)
	}
	if n := len(e.issueEvents(item.ID, model.WorkItemEventGitHubIssueLinked)); n != 2 {
		t.Fatalf("github_issue_linked events = %d, want 2", n)
	}
	events := e.s.eventRepo.events[item.ID]
	if events[0].EventType != "created" {
		t.Fatalf("first event = %s; the links come after the insert", events[0].EventType)
	}

	// The cap counts distinct issues.
	refs := make([]model.GitHubIssueRef, 0, model.MaxGitHubIssuesOnCreate+1)
	for i := range model.MaxGitHubIssuesOnCreate {
		refs = append(refs, e.issue(e.repo.ID, 100+i))
	}
	input.GitHubIssues = append(refs, refs[0])
	if _, err := e.s.svc.Create(context.Background(), e.owner, "TEST", input); err != nil {
		t.Fatalf("create with %d distinct issues: %v", model.MaxGitHubIssuesOnCreate, err)
	}
}

func TestCreate_GitHubIssuesRejectedBeforeInsert(t *testing.T) {
	e := newGHIEnv(t)
	unassigned := &model.SourceRepo{ID: uuid.New(), NamespaceID: *e.project.NamespaceID, Name: "b", URL: "https://github.com/a/b", Provider: model.SourceRepoProviderGitHub}
	e.catalog.Create(context.Background(), unassigned)
	tooMany := make([]model.GitHubIssueRef, 0, model.MaxGitHubIssuesOnCreate+1)
	for i := range model.MaxGitHubIssuesOnCreate + 1 {
		tooMany = append(tooMany, e.issue(e.repo.ID, 100+i))
	}
	systemKey := &model.AuthInfo{UserID: e.owner.UserID, GlobalRole: model.RoleUser, KeyType: model.KeyTypeSystem}

	cases := []struct {
		name string
		info *model.AuthInfo
		refs []model.GitHubIssueRef
		want error
		key  string
	}{
		{"not assigned", e.owner, []model.GitHubIssueRef{e.ref, e.issue(unassigned.ID, 1)}, model.ErrValidation, "issue_repo_not_in_project"},
		{"unknown", e.owner, []model.GitHubIssueRef{{RepositoryID: e.repo.ID, Number: 999}}, model.ErrValidation, "issue_not_found"},
		{"too many", e.owner, tooMany, model.ErrValidation, "issue_links_too_many"},
		{"system key", systemKey, []model.GitHubIssueRef{e.ref}, model.ErrForbidden, ""},
	}
	for _, tc := range cases {
		input := validCreateInput()
		input.GitHubIssues = tc.refs
		_, err := e.s.svc.Create(context.Background(), tc.info, "TEST", input)
		if !errors.Is(err, tc.want) || srErrKey(err) != tc.key {
			t.Errorf("%s: err = %v (key %q)", tc.name, err, srErrKey(err))
		}
		if _, params := model.ErrorKey(err); tc.key == "issue_links_too_many" && params["max"] != "20" {
			t.Errorf("%s: params = %v", tc.name, params)
		}
	}
	item := e.item(t)
	if item.ItemNumber != 1 || e.store.writes != 0 {
		t.Errorf("a rejected create wrote something: next number %d, link writes %d", item.ItemNumber, e.store.writes)
	}

	// A system key that names no issue creates as before.
	if _, err := e.s.svc.Create(context.Background(), systemKey, "TEST", validCreateInput()); err != nil {
		t.Errorf("system key without github_issues: %v", err)
	}
}

func TestCreate_LinkFailureKeepsTheItem(t *testing.T) {
	e := newGHIEnv(t)
	e.store.linkManyErr = errors.New("db down")
	input := validCreateInput()
	input.GitHubIssues = []model.GitHubIssueRef{e.ref}
	item, err := e.s.svc.Create(context.Background(), e.owner, "TEST", input)
	if err != nil || item == nil {
		t.Fatalf("create must succeed when only linking fails: %v", err)
	}
	if n := len(e.issueEvents(item.ID, model.WorkItemEventGitHubIssueLinked)); n != 0 {
		t.Fatalf("no link event may be recorded for a failed link, got %d", n)
	}
}
