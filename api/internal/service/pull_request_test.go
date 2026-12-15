package service

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/vcs/gitmirror"
)

// prStore is an in-memory PullRequestStore: Create numbers per repository.
type prStore struct {
	prs        []*model.PullRequest
	createErr  error
	linkedItem uuid.UUID
	opened     *model.PullRequestEvent
	listF      model.PullRequestFilter
	listCalls  int
	listOut    []model.PullRequest
	listMore   bool
	items      []model.PullRequestItem
}

func (s *prStore) Create(_ context.Context, pr *model.PullRequest, sessionItemID uuid.UUID, opened *model.PullRequestEvent) error {
	if s.createErr != nil {
		return s.createErr
	}
	n := 0
	for _, p := range s.prs {
		if p.RepositoryID == pr.RepositoryID {
			n = max(n, p.Number)
		}
	}
	pr.Number = n + 1
	pr.CreatedAt = time.Now().UTC()
	pr.UpdatedAt = pr.CreatedAt
	cp := *pr
	cp.RepositoryName = "weaver"
	s.prs = append(s.prs, &cp)
	s.linkedItem, s.opened = sessionItemID, opened
	return nil
}

func (s *prStore) GetByNumber(_ context.Context, repoID uuid.UUID, number int) (*model.PullRequest, error) {
	for _, p := range s.prs {
		if p.RepositoryID == repoID && p.Number == number {
			cp := *p
			return &cp, nil
		}
	}
	return nil, model.ErrNotFound
}

func (s *prStore) OpenForSession(_ context.Context, sessionID uuid.UUID) (*model.PullRequest, error) {
	for _, p := range s.prs {
		if p.SessionID != nil && *p.SessionID == sessionID && p.State == model.PullRequestOpen {
			cp := *p
			return &cp, nil
		}
	}
	return nil, model.ErrNotFound
}

func (s *prStore) List(_ context.Context, f model.PullRequestFilter) ([]model.PullRequest, bool, error) {
	s.listCalls++
	s.listF = f
	return s.listOut, s.listMore, nil
}

func (s *prStore) Update(context.Context, uuid.UUID, *string, *string, *model.PullRequestEvent) error {
	return nil
}

func (s *prStore) SetState(context.Context, uuid.UUID, string, string, *uuid.UUID, *model.PullRequestEvent) (bool, error) {
	return false, nil
}

func (s *prStore) Items(context.Context, uuid.UUID) ([]model.PullRequestItem, error) {
	return s.items, nil
}

func (s *prStore) LinkItem(context.Context, uuid.UUID, uuid.UUID, *uuid.UUID, *model.PullRequestEvent) (bool, error) {
	return false, nil
}

func (s *prStore) UnlinkItem(context.Context, uuid.UUID, uuid.UUID, *model.PullRequestEvent) (bool, error) {
	return false, nil
}

func (s *prStore) Events(context.Context, uuid.UUID) ([]model.PullRequestEvent, error) {
	return nil, nil
}

type prSessions struct {
	rows map[uuid.UUID]*model.LoomSession
}

func (s *prSessions) GetByID(_ context.Context, id uuid.UUID) (*model.LoomSession, error) {
	row, ok := s.rows[id]
	if !ok {
		return nil, model.ErrNotFound
	}
	cp := *row
	return &cp, nil
}

func (s *prSessions) ListBranchedForItem(_ context.Context, itemID uuid.UUID) ([]model.LoomSession, error) {
	var out []model.LoomSession
	for _, row := range s.rows {
		if row.WorkItemID == itemID && row.Branch != nil && row.SourceRepositoryID != nil {
			out = append(out, *row)
		}
	}
	return out, nil
}

type prItems struct{ items map[uuid.UUID]*model.WorkItem }

func (i *prItems) GetByProjectAndNumber(_ context.Context, projectID uuid.UUID, n int) (*model.WorkItem, error) {
	for _, it := range i.items {
		if it.ProjectID == projectID && it.ItemNumber == n {
			return it, nil
		}
	}
	return nil, model.ErrNotFound
}

func (i *prItems) GetByID(_ context.Context, id uuid.UUID) (*model.WorkItem, error) {
	if it, ok := i.items[id]; ok {
		return it, nil
	}
	return nil, model.ErrNotFound
}

type prRepos struct {
	repos map[uuid.UUID]*model.SourceRepo
}

func (r *prRepos) GetByID(_ context.Context, id uuid.UUID) (*model.SourceRepo, error) {
	if repo, ok := r.repos[id]; ok {
		return repo, nil
	}
	return nil, model.ErrNotFound
}

type prProjectRepos struct{ assigned bool }

func (p *prProjectRepos) IsAssigned(context.Context, uuid.UUID, uuid.UUID) (bool, error) {
	return p.assigned, nil
}

type prItemEvents struct{ events []*model.WorkItemEvent }

func (e *prItemEvents) Create(_ context.Context, ev *model.WorkItemEvent) error {
	e.events = append(e.events, ev)
	return nil
}

type prMirrorSync struct{ ids []uuid.UUID }

func (m *prMirrorSync) RequestSync(_ context.Context, id uuid.UUID) (bool, error) {
	m.ids = append(m.ids, id)
	return true, nil
}

type prProjects struct{ project *model.Project }

func (p prProjects) GetByKey(_ context.Context, key string) (*model.Project, error) {
	if p.project.Key != key {
		return nil, model.ErrNotFound
	}
	return p.project, nil
}

type prMembers struct{ roles map[uuid.UUID]string }

func (m prMembers) GetByProjectAndUser(_ context.Context, projectID, userID uuid.UUID) (*model.ProjectMember, error) {
	role, ok := m.roles[userID]
	if !ok {
		return nil, model.ErrNotFound
	}
	return &model.ProjectMember{ProjectID: projectID, UserID: userID, Role: role}, nil
}

type prFixture struct {
	svc        *PullRequestService
	store      *prStore
	sessions   *prSessions
	items      *prItems
	repos      *prRepos
	projRepos  *prProjectRepos
	itemEvents *prItemEvents
	sync       *prMirrorSync
	mirror     *prMirror
	project    *model.Project
	repo       *model.SourceRepo
	item       *model.WorkItem
	session    *model.LoomSession
	member     *model.AuthInfo
	roleOf     map[string]*model.AuthInfo
}

const prSessionHead = "9999999999999999999999999999999999999999"

func newPRFixture(t *testing.T) *prFixture {
	t.Helper()
	main := "main"
	branch := "weaver/feature"
	sessHead := prSessionHead
	fx := &prFixture{
		store:      &prStore{},
		projRepos:  &prProjectRepos{assigned: true},
		itemEvents: &prItemEvents{},
		sync:       &prMirrorSync{},
		project:    &model.Project{ID: uuid.New(), Key: "PROJ"},
		repo:       &model.SourceRepo{ID: uuid.New(), Name: "weaver", DefaultBranch: &main},
		roleOf:     map[string]*model.AuthInfo{},
		mirror: &prMirror{
			defaultName: "main",
			refs:        map[string]string{"main": tipBase, branch: tipHead},
			mergeBase:   tipMerge,
		},
	}
	fx.item = &model.WorkItem{ID: uuid.New(), ProjectID: fx.project.ID, ItemNumber: 7}
	fx.session = &model.LoomSession{
		ID: uuid.New(), WorkItemID: fx.item.ID, SourceRepositoryID: &fx.repo.ID, Branch: &branch,
		CreatedAt: time.Now().UTC(),
	}
	fx.session.HeadCommit = &sessHead
	fx.sessions = &prSessions{rows: map[uuid.UUID]*model.LoomSession{fx.session.ID: fx.session}}
	fx.items = &prItems{items: map[uuid.UUID]*model.WorkItem{fx.item.ID: fx.item}}
	fx.repos = &prRepos{repos: map[uuid.UUID]*model.SourceRepo{fx.repo.ID: fx.repo}}

	roles := map[uuid.UUID]string{}
	for _, role := range []string{
		model.ProjectRoleOwner, model.ProjectRoleAdmin, model.ProjectRoleMember,
		model.ProjectRoleViewer, model.ProjectRoleCustomer,
	} {
		info := &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleUser}
		fx.roleOf[role] = info
		roles[info.UserID] = role
	}
	fx.member = fx.roleOf[model.ProjectRoleMember]
	fx.roleOf["non-member"] = &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleUser}
	fx.roleOf["global-admin"] = &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleAdmin}
	fx.roleOf["system-key"] = &model.AuthInfo{KeyType: model.KeyTypeSystem, KeyID: uuid.New(), KeyName: "ci", GlobalRole: model.RoleAdmin}
	fx.svc = NewPullRequestService(PullRequestDeps{
		PullRequests: fx.store, Sessions: fx.sessions, Projects: prProjects{project: fx.project},
		Members: prMembers{roles: roles}, Items: fx.items, Repos: fx.repos, ProjectRepos: fx.projRepos,
		ItemEvents: fx.itemEvents, MirrorSync: fx.sync, Mirror: fx.mirror,
	})
	return fx
}

func (fx *prFixture) open(in OpenPullRequestInput) (*PullRequestDetail, error) {
	if in.SessionID == uuid.Nil {
		in.SessionID = fx.session.ID
	}
	if in.Title == "" {
		in.Title = "Add the feature"
	}
	return fx.svc.Open(context.Background(), fx.member, "PROJ", in)
}

// seed stores a pull request of the project for a fresh session, as another
// Open would have, and returns it.
func (fx *prFixture) seed(state string) *model.PullRequest {
	sid := uuid.New()
	pr := &model.PullRequest{
		ID: uuid.Must(uuid.NewV7()), RepositoryID: fx.repo.ID, ProjectID: fx.project.ID, SessionID: &sid,
		Number: len(fx.store.prs) + 1, State: state, Title: "seeded",
	}
	fx.store.prs = append(fx.store.prs, pr)
	return pr
}

func keyOf(t *testing.T, err error) string {
	t.Helper()
	key, _ := model.ErrorKey(err)
	return key
}

func TestPullRequestService_Open_Succeeds(t *testing.T) {
	fx := newPRFixture(t)
	d, err := fx.open(OpenPullRequestInput{Title: "  Add the feature  ", Description: "details"})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if d.Number != 1 || d.State != model.PullRequestOpen || d.Title != "Add the feature" || d.Description != "details" {
		t.Errorf("unexpected pull request: %+v", d.PullRequest)
	}
	if d.HeadBranch != "weaver/feature" || d.BaseBranch != "main" {
		t.Errorf("branches = %q -> %q", d.HeadBranch, d.BaseBranch)
	}
	if d.AuthorID == nil || *d.AuthorID != fx.member.UserID || d.ProjectID != fx.project.ID {
		t.Errorf("author/project = %v / %v", d.AuthorID, d.ProjectID)
	}
	if d.SessionID == nil || *d.SessionID != fx.session.ID {
		t.Errorf("session id = %v", d.SessionID)
	}
	if d.OpenedCommit == nil || *d.OpenedCommit != tipHead || d.HeadCommit == nil || *d.HeadCommit != tipHead {
		t.Errorf("opened/head = %v / %v, want %s", d.OpenedCommit, d.HeadCommit, tipHead)
	}
	if d.MergeBase == nil || *d.MergeBase != tipMerge {
		t.Errorf("merge base = %v, want %s", d.MergeBase, tipMerge)
	}
	if d.Session == nil || d.Session.ID != fx.session.ID {
		t.Errorf("detail session = %v", d.Session)
	}
	if fx.store.linkedItem != fx.item.ID {
		t.Errorf("session item linked = %v, want %v", fx.store.linkedItem, fx.item.ID)
	}
	if ev := fx.store.opened; ev == nil || ev.EventType != model.PullRequestEventOpened || ev.ActorID == nil || *ev.ActorID != fx.member.UserID {
		t.Errorf("opened event = %+v", ev)
	}
	if len(fx.itemEvents.events) != 1 {
		t.Fatalf("item events = %d, want 1", len(fx.itemEvents.events))
	}
	ev := fx.itemEvents.events[0]
	if ev.WorkItemID != fx.item.ID || ev.EventType != model.WorkItemEventPullRequestLinked || ev.Visibility != model.VisibilityInternal {
		t.Errorf("item event = %+v", ev)
	}
	want := map[string]any{
		"pull_request_id": d.ID.String(), "repository_id": fx.repo.ID.String(), "repository_name": "weaver", "number": 1,
	}
	for k, v := range want {
		if ev.Metadata[k] != v {
			t.Errorf("metadata[%s] = %v, want %v", k, ev.Metadata[k], v)
		}
	}
	if len(fx.sync.ids) != 1 || fx.sync.ids[0] != fx.repo.ID {
		t.Errorf("RequestSync calls = %v, want one for %v", fx.sync.ids, fx.repo.ID)
	}
}

func TestPullRequestService_Open_BeforePush(t *testing.T) {
	fx := newPRFixture(t)
	delete(fx.mirror.refs, "weaver/feature")
	d, err := fx.open(OpenPullRequestInput{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if d.HeadCommit != nil || d.MergeBase != nil {
		t.Errorf("head/merge base = %v / %v, want nil", d.HeadCommit, d.MergeBase)
	}
	if d.OpenedCommit == nil || *d.OpenedCommit != prSessionHead {
		t.Errorf("opened commit = %v, want the session's head %s", d.OpenedCommit, prSessionHead)
	}
	if len(fx.sync.ids) != 1 {
		t.Errorf("RequestSync calls = %d, want 1", len(fx.sync.ids))
	}
}

func TestPullRequestService_Open_BaseFallsBackToCatalog(t *testing.T) {
	t.Run("nil mirror", func(t *testing.T) {
		fx := newPRFixture(t)
		fx.svc.mirror = nil
		d, err := fx.open(OpenPullRequestInput{})
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		if d.BaseBranch != "main" || d.HeadCommit != nil {
			t.Errorf("base/head = %q / %v", d.BaseBranch, d.HeadCommit)
		}
	})
	t.Run("mirror without a default branch", func(t *testing.T) {
		fx := newPRFixture(t)
		fx.mirror.defaultName = "trunk" // not in refs: Resolve("") fails
		other := "develop"
		fx.repo.DefaultBranch = &other
		d, err := fx.open(OpenPullRequestInput{})
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		if d.BaseBranch != "develop" {
			t.Errorf("base = %q, want develop", d.BaseBranch)
		}
	})
	t.Run("neither names one", func(t *testing.T) {
		fx := newPRFixture(t)
		fx.svc.mirror = nil
		fx.repo.DefaultBranch = nil
		_, err := fx.open(OpenPullRequestInput{})
		if !errors.Is(err, model.ErrConflict) || keyOf(t, err) != "pull_request_base_unknown" {
			t.Fatalf("err = %v, want 409 pull_request_base_unknown", err)
		}
	})
}

func TestPullRequestService_Open_Refusals(t *testing.T) {
	longTitle := strings.Repeat("t", model.MaxWorkItemTitleLen+1)
	longDesc := strings.Repeat("d", model.MaxWorkItemDescriptionLen+1)
	otherProjectItem := &model.WorkItem{ID: uuid.New(), ProjectID: uuid.New(), ItemNumber: 1}
	tests := []struct {
		name    string
		mutate  func(fx *prFixture)
		in      OpenPullRequestInput
		wantErr error
		wantKey string
	}{
		{name: "no branch", mutate: func(fx *prFixture) { fx.session.Branch = nil }, wantErr: model.ErrConflict, wantKey: "pull_request_no_branch"},
		{name: "no repository", mutate: func(fx *prFixture) { fx.session.SourceRepositoryID = nil }, wantErr: model.ErrConflict, wantKey: "pull_request_no_repository"},
		{name: "deleted repository", mutate: func(fx *prFixture) { delete(fx.repos.repos, fx.repo.ID) }, wantErr: model.ErrConflict, wantKey: "pull_request_no_repository"},
		{name: "unassigned repository", mutate: func(fx *prFixture) { fx.projRepos.assigned = false }, wantErr: model.ErrConflict, wantKey: "pull_request_no_repository"},
		{
			name: "already open",
			mutate: func(fx *prFixture) {
				pr := fx.seed(model.PullRequestOpen)
				pr.SessionID = &fx.session.ID
			},
			wantErr: model.ErrConflict, wantKey: "pull_request_already_open",
		},
		{name: "on base", mutate: func(fx *prFixture) { fx.mirror.mergeBase = tipHead }, wantErr: model.ErrConflict, wantKey: "pull_request_already_on_base"},
		{name: "blank title", in: OpenPullRequestInput{Title: " \t"}, wantErr: model.ErrValidation, wantKey: "pull_request_title_required"},
		{name: "title too long", in: OpenPullRequestInput{Title: longTitle}, wantErr: model.ErrValidation, wantKey: "pull_request_title_too_long"},
		{name: "description too long", in: OpenPullRequestInput{Description: longDesc}, wantErr: model.ErrValidation, wantKey: "pull_request_description_too_long"},
		{name: "item of another project", mutate: func(fx *prFixture) { fx.items.items[fx.item.ID] = otherProjectItem }, wantErr: model.ErrNotFound},
		{name: "unknown session", in: OpenPullRequestInput{SessionID: uuid.New()}, wantErr: model.ErrNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fx := newPRFixture(t)
			if tt.mutate != nil {
				tt.mutate(fx)
			}
			seeded := len(fx.store.prs)
			in := tt.in
			if in.Title == "" && tt.wantKey != "pull_request_title_required" {
				in.Title = "Add the feature"
			}
			_, err := fx.open(in)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
			if got := keyOf(t, err); got != tt.wantKey {
				t.Errorf("key = %q, want %q", got, tt.wantKey)
			}
			if len(fx.store.prs) != seeded || len(fx.itemEvents.events) != 0 || len(fx.sync.ids) != 0 {
				t.Errorf("a refused open left effects: prs=%d events=%d syncs=%d", len(fx.store.prs), len(fx.itemEvents.events), len(fx.sync.ids))
			}
		})
	}
}

func TestPullRequestService_Open_AlreadyOnBaseCarriesBase(t *testing.T) {
	fx := newPRFixture(t)
	fx.mirror.mergeBase = tipHead
	_, err := fx.open(OpenPullRequestInput{})
	_, params := model.ErrorKey(err)
	if params["base"] != "main" {
		t.Errorf("params = %v, want base=main", params)
	}
}

func TestPullRequestService_Open_RaceIsAlreadyOpen(t *testing.T) {
	fx := newPRFixture(t)
	fx.store.createErr = model.ErrAlreadyExists
	_, err := fx.open(OpenPullRequestInput{})
	if !errors.Is(err, model.ErrConflict) || keyOf(t, err) != "pull_request_already_open" {
		t.Fatalf("err = %v, want 409 pull_request_already_open", err)
	}
	if len(fx.itemEvents.events) != 0 || len(fx.sync.ids) != 0 {
		t.Errorf("a lost race left effects: events=%d syncs=%d", len(fx.itemEvents.events), len(fx.sync.ids))
	}
}

func TestPullRequestService_Roles(t *testing.T) {
	ctx := context.Background()
	type call struct {
		name string
		run  func(fx *prFixture, info *model.AuthInfo) error
		// write is true for a call only owners, admins and members may make.
		write bool
	}
	calls := []call{
		{"Open", func(fx *prFixture, info *model.AuthInfo) error {
			_, err := fx.svc.Open(ctx, info, "PROJ", OpenPullRequestInput{SessionID: fx.session.ID, Title: "t"})
			return err
		}, true},
		{"Get", func(fx *prFixture, info *model.AuthInfo) error {
			_, err := fx.svc.Get(ctx, info, "PROJ", fx.repo.ID, 1)
			return err
		}, false},
		{"List", func(fx *prFixture, info *model.AuthInfo) error {
			_, err := fx.svc.List(ctx, info, "PROJ", PullRequestListInput{})
			return err
		}, false},
	}
	callers := []struct {
		who   string
		write error // what a write answers
		read  error // what a read answers
	}{
		{who: model.ProjectRoleOwner},
		{who: model.ProjectRoleAdmin},
		{who: model.ProjectRoleMember},
		{who: "global-admin"},
		{who: model.ProjectRoleViewer, write: model.ErrForbidden},
		{who: model.ProjectRoleCustomer, write: model.ErrNotFound, read: model.ErrNotFound},
		{who: "non-member", write: model.ErrNotFound, read: model.ErrNotFound},
		{who: "system-key", write: model.ErrForbidden, read: model.ErrForbidden},
	}
	for _, c := range calls {
		for _, who := range callers {
			t.Run(c.name+"/"+who.who, func(t *testing.T) {
				fx := newPRFixture(t)
				fx.seed(model.PullRequestOpen) // number 1, for Get
				want := who.read
				if c.write {
					want = who.write
				}
				err := c.run(fx, fx.roleOf[who.who])
				if want == nil && err != nil {
					t.Fatalf("err = %v, want success", err)
				}
				if want != nil && !errors.Is(err, want) {
					t.Fatalf("err = %v, want %v", err, want)
				}
			})
		}
	}
}

func TestPullRequestService_Get_OtherProjectIsNotFound(t *testing.T) {
	fx := newPRFixture(t)
	pr := fx.seed(model.PullRequestOpen)
	pr.ProjectID = uuid.New()
	_, err := fx.svc.Get(context.Background(), fx.member, "PROJ", fx.repo.ID, pr.Number)
	if !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
	_, err = fx.svc.Get(context.Background(), fx.member, "PROJ", fx.repo.ID, 99)
	if !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("unknown number: err = %v, want ErrNotFound", err)
	}
}

func TestPullRequestService_Get_ReturnsItemsAndSession(t *testing.T) {
	fx := newPRFixture(t)
	pr := fx.seed(model.PullRequestOpen)
	pr.SessionID = &fx.session.ID
	fx.store.items = []model.PullRequestItem{{ItemNumber: 7, DisplayID: "PROJ-7", SessionItem: true}}
	d, err := fx.svc.Get(context.Background(), fx.member, "PROJ", fx.repo.ID, pr.Number)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if len(d.Items) != 1 || d.Session == nil || d.Session.ID != fx.session.ID {
		t.Errorf("items/session = %v / %v", d.Items, d.Session)
	}
	delete(fx.sessions.rows, fx.session.ID)
	d, err = fx.svc.Get(context.Background(), fx.member, "PROJ", fx.repo.ID, pr.Number)
	if err != nil || d.Session != nil {
		t.Errorf("after the session is gone: session = %v, err = %v; want nil, nil", d.Session, err)
	}
}

func TestPullRequestService_List_DefaultsToOpenAndCapsLimit(t *testing.T) {
	repoID := uuid.New()
	cursor := uuid.New()
	tests := []struct {
		name      string
		in        PullRequestListInput
		wantState string
		wantLimit int
	}{
		{"default state and limit", PullRequestListInput{}, model.PullRequestOpen, 25},
		{"all", PullRequestListInput{State: "all", Limit: 10}, "", 10},
		{"closed", PullRequestListInput{State: "closed"}, model.PullRequestClosed, 25},
		{"merged", PullRequestListInput{State: "merged"}, model.PullRequestMerged, 25},
		{"limit capped", PullRequestListInput{Limit: 500}, model.PullRequestOpen, 100},
		{"filters pass through", PullRequestListInput{RepositoryID: &repoID, Cursor: &cursor}, model.PullRequestOpen, 25},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fx := newPRFixture(t)
			fx.store.listOut = []model.PullRequest{{Number: 3}}
			fx.store.listMore = true
			page, err := fx.svc.List(context.Background(), fx.member, "PROJ", tt.in)
			if err != nil {
				t.Fatalf("List: %v", err)
			}
			f := fx.store.listF
			if f.State != tt.wantState || f.Limit != tt.wantLimit || f.ProjectID != fx.project.ID {
				t.Errorf("filter = %+v, want state %q limit %d", f, tt.wantState, tt.wantLimit)
			}
			if tt.in.RepositoryID != nil && (f.RepositoryID == nil || *f.RepositoryID != repoID || f.Cursor == nil || *f.Cursor != cursor) {
				t.Errorf("repository/cursor not passed: %+v", f)
			}
			if len(page.PullRequests) != 1 || !page.HasMore {
				t.Errorf("page = %+v", page)
			}
		})
	}

	t.Run("bogus state", func(t *testing.T) {
		fx := newPRFixture(t)
		_, err := fx.svc.List(context.Background(), fx.member, "PROJ", PullRequestListInput{State: "bogus"})
		if !errors.Is(err, model.ErrValidation) || keyOf(t, err) != "invalid_pull_request_state" {
			t.Fatalf("err = %v, want 400 invalid_pull_request_state", err)
		}
		if fx.store.listCalls != 0 {
			t.Error("the store was queried for an invalid state")
		}
	})
}

func TestPullRequestService_ListForItem(t *testing.T) {
	fx := newPRFixture(t)
	fx.store.listOut = []model.PullRequest{{Number: 1}}
	got, err := fx.svc.ListForItem(context.Background(), fx.member, "PROJ", fx.item.ItemNumber)
	if err != nil || len(got) != 1 {
		t.Fatalf("ListForItem = %v, %v", got, err)
	}
	f := fx.store.listF
	if f.WorkItemID == nil || *f.WorkItemID != fx.item.ID || f.ProjectID != fx.project.ID || f.State != "" {
		t.Errorf("filter = %+v", f)
	}
	if _, err := fx.svc.ListForItem(context.Background(), fx.member, "PROJ", 404); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("unknown item: err = %v, want ErrNotFound", err)
	}
	if _, err := fx.svc.ListForItem(context.Background(), fx.roleOf[model.ProjectRoleCustomer], "PROJ", fx.item.ItemNumber); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("customer: err = %v, want ErrNotFound", err)
	}
}

func TestPullRequestService_OpenableSessions_MarksOpenOne(t *testing.T) {
	fx := newPRFixture(t)
	branch2 := "weaver/second"
	second := &model.LoomSession{ID: uuid.New(), WorkItemID: fx.item.ID, SourceRepositoryID: &fx.repo.ID, Branch: &branch2}
	noBranch := &model.LoomSession{ID: uuid.New(), WorkItemID: fx.item.ID, SourceRepositoryID: &fx.repo.ID}
	goneRepo := uuid.New()
	deleted := &model.LoomSession{ID: uuid.New(), WorkItemID: fx.item.ID, SourceRepositoryID: &goneRepo, Branch: &branch2}
	for _, s := range []*model.LoomSession{second, noBranch, deleted} {
		fx.sessions.rows[s.ID] = s
	}
	open := fx.seed(model.PullRequestOpen)
	open.SessionID = &second.ID
	open.Number = 4

	got, err := fx.svc.OpenableSessions(context.Background(), fx.member, "PROJ", fx.item.ItemNumber)
	if err != nil {
		t.Fatalf("OpenableSessions: %v", err)
	}
	byID := map[uuid.UUID]OpenableSession{}
	for _, o := range got {
		byID[o.Session.ID] = o
	}
	if len(got) != 2 {
		t.Fatalf("got %d sessions, want 2 (the branchless and the deleted-repository ones are dropped): %+v", len(got), got)
	}
	if o := byID[fx.session.ID]; o.OpenPullRequest != nil || o.RepositoryName != "weaver" {
		t.Errorf("first session = %+v", o)
	}
	if o := byID[second.ID]; o.OpenPullRequest == nil || o.OpenPullRequest.Number != 4 {
		t.Errorf("second session's open pull request = %+v, want number 4", o.OpenPullRequest)
	}
}

func TestPullRequestService_OpenableSessions_Roles(t *testing.T) {
	fx := newPRFixture(t)
	if _, err := fx.svc.OpenableSessions(context.Background(), fx.roleOf[model.ProjectRoleViewer], "PROJ", fx.item.ItemNumber); err != nil {
		t.Errorf("viewer: %v", err)
	}
	if _, err := fx.svc.OpenableSessions(context.Background(), fx.roleOf["system-key"], "PROJ", fx.item.ItemNumber); !errors.Is(err, model.ErrForbidden) {
		t.Errorf("system key: err = %v, want ErrForbidden", err)
	}
	if _, err := fx.svc.OpenableSessions(context.Background(), fx.roleOf["non-member"], "PROJ", fx.item.ItemNumber); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("non-member: err = %v, want ErrNotFound", err)
	}
}

// A mirror error that is not "missing" reaches the caller rather than being
// read as a branch that was never pushed.
func TestPullRequestService_Open_MirrorFailureIsAnError(t *testing.T) {
	fx := newPRFixture(t)
	boom := errors.New("git exploded")
	fx.mirror.errs = map[string]error{"weaver/feature": boom}
	if _, err := fx.open(OpenPullRequestInput{}); !errors.Is(err, boom) {
		t.Fatalf("err = %v, want %v", err, boom)
	}
	if len(fx.store.prs) != 0 {
		t.Error("a pull request was stored")
	}
}

// ErrMirrorMissing from the mirror (the directory vanished) reads as not pushed.
func TestPullRequestService_Open_MirrorDirGoneIsBeforePush(t *testing.T) {
	fx := newPRFixture(t)
	fx.mirror.errs = map[string]error{"weaver/feature": gitmirror.ErrMirrorMissing}
	d, err := fx.open(OpenPullRequestInput{})
	if err != nil || d.HeadCommit != nil {
		t.Fatalf("Open = %+v, %v; want success without a head", d, err)
	}
}

// A busy or timed-out mirror during Open is the keyed 503, never a 500, and
// nothing is stored.
func TestPullRequestService_Open_MirrorBusy(t *testing.T) {
	for name, cause := range map[string]error{"busy": gitmirror.ErrBusy, "timeout": gitmirror.ErrTimeout} {
		t.Run(name, func(t *testing.T) {
			for where, mutate := range map[string]func(fx *prFixture){
				"head":       func(fx *prFixture) { fx.mirror.errs = map[string]error{"weaver/feature": cause} },
				"base":       func(fx *prFixture) { fx.mirror.errs = map[string]error{"main": cause} },
				"merge base": func(fx *prFixture) { fx.mirror.mergeBaseErr = cause },
			} {
				t.Run(where, func(t *testing.T) {
					fx := newPRFixture(t)
					mutate(fx)
					_, err := fx.open(OpenPullRequestInput{})
					if !errors.Is(err, model.ErrUnavailable) || keyOf(t, err) != "mirror_busy" {
						t.Fatalf("err = %v, want ErrUnavailable with key mirror_busy", err)
					}
					if len(fx.store.prs) != 0 || len(fx.itemEvents.events) != 0 {
						t.Error("a refused open left effects")
					}
				})
			}
		})
	}
}
