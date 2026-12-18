package service

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/vcs"
	vcsgithub "github.com/aidan-bailey/weaver/internal/vcs/github"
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
	clearErr   error

	events         []*model.PullRequestEvent // every event a write recorded, oldest first
	setStateCalls  int
	setMergedCalls int
	mergeRace      bool
	closeRace      bool
	reads          int // GetByNumber calls
	stateErr       error
	updateErr      error // Update's answer when set
	stateRace      bool
	closedBy       *uuid.UUID
	onCreate       func(s *prStore) // runs in Create before createErr is answered
	branchErr      error            // returned by ListForBranch when set
	rereadErr      error            // returned by GetByNumber once SetMerged has been called, when set
}

func (s *prStore) Create(_ context.Context, pr *model.PullRequest, sessionItemID uuid.UUID, opened *model.PullRequestEvent) error {
	if s.onCreate != nil {
		s.onCreate(s)
	}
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
	s.reads++
	if s.rereadErr != nil && s.setMergedCalls > 0 {
		return nil, s.rereadErr
	}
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

// ListForBranch answers the repository's pull requests from branch, in every
// state, newest (last stored) first, as the repository does.
func (s *prStore) ListForBranch(_ context.Context, repoID uuid.UUID, branch string) ([]model.PullRequest, error) {
	if s.branchErr != nil {
		return nil, s.branchErr
	}
	out := []model.PullRequest{}
	for i := len(s.prs) - 1; i >= 0; i-- {
		if p := s.prs[i]; p.RepositoryID == repoID && p.HeadBranch == branch {
			out = append(out, *p)
		}
	}
	return out, nil
}

func (s *prStore) List(_ context.Context, f model.PullRequestFilter) ([]model.PullRequest, bool, error) {
	s.listCalls++
	s.listF = f
	return s.listOut, s.listMore, nil
}

func (s *prStore) find(id uuid.UUID) *model.PullRequest {
	for _, p := range s.prs {
		if p.ID == id {
			return p
		}
	}
	return nil
}

func (s *prStore) Update(_ context.Context, id uuid.UUID, title, description *string, ev *model.PullRequestEvent) error {
	if s.updateErr != nil {
		return s.updateErr
	}
	p := s.find(id)
	if p == nil {
		return model.ErrNotFound
	}
	if title != nil {
		p.Title = *title
	}
	if description != nil {
		p.Description = *description
	}
	s.events = append(s.events, ev)
	return nil
}

// SetState moves the row like the repository: false, no event, when it is not
// in from; stateErr is answered first when set; stateRace makes it answer false
// as if another request moved the row first.
func (s *prStore) SetState(_ context.Context, id uuid.UUID, from, to string, by *uuid.UUID, ev *model.PullRequestEvent) (bool, error) {
	s.setStateCalls++
	if s.stateErr != nil {
		return false, s.stateErr
	}
	p := s.find(id)
	if p == nil || p.State != from || s.stateRace {
		return false, nil
	}
	p.State = to
	s.closedBy = by
	s.events = append(s.events, ev)
	return true, nil
}

// SetMerged merges an open or a closed row, like the repository, at mergedAt
// (the zero time stamps now). mergeRace makes it merge the row as a
// concurrent Merge would, recording no ev, and answer false; closeRace closes
// the row first as a concurrent Close would, which the merge still records. A
// done context fails it with ctx.Err(), as a database call would.
func (s *prStore) SetMerged(ctx context.Context, id uuid.UUID, landedCommit string, mergedAt time.Time, ev *model.PullRequestEvent) (bool, error) {
	s.setMergedCalls++
	if err := ctx.Err(); err != nil {
		return false, err
	}
	p := s.find(id)
	if p == nil {
		return false, nil
	}
	if mergedAt.IsZero() {
		mergedAt = time.Now().UTC()
	}
	if s.mergeRace {
		p.State, p.LandedCommit, p.MergedAt = model.PullRequestMerged, &landedCommit, &mergedAt
		return false, nil
	}
	if s.closeRace {
		p.State = model.PullRequestClosed
	}
	if p.State == model.PullRequestMerged {
		return false, nil
	}
	p.State, p.LandedCommit, p.MergedAt = model.PullRequestMerged, &landedCommit, &mergedAt
	p.ClosedAt, p.ClosedBy = nil, nil
	s.events = append(s.events, ev)
	return true, nil
}

// ClearGitHubError clears the GitHub error columns, like the repository;
// clearErr is answered first when set.
func (s *prStore) ClearGitHubError(_ context.Context, id uuid.UUID) error {
	if s.clearErr != nil {
		return s.clearErr
	}
	p := s.find(id)
	if p == nil {
		return model.ErrNotFound
	}
	p.GitHubErrorKey, p.GitHubErrorDetail, p.GitHubAttempts, p.GitHubNextAttemptAt = nil, "", 0, nil
	return nil
}

func (s *prStore) Items(context.Context, uuid.UUID) ([]model.PullRequestItem, error) {
	return s.items, nil
}

func (s *prStore) LinkItem(_ context.Context, _, workItemID uuid.UUID, _ *uuid.UUID, ev *model.PullRequestEvent) (bool, error) {
	for _, it := range s.items {
		if it.WorkItemID == workItemID {
			return false, nil
		}
	}
	s.items = append(s.items, model.PullRequestItem{WorkItemID: workItemID})
	s.events = append(s.events, ev)
	return true, nil
}

// UnlinkItem answers false for no link and for the session's item, as the
// repository does.
func (s *prStore) UnlinkItem(_ context.Context, _, workItemID uuid.UUID, ev *model.PullRequestEvent) (bool, error) {
	for i, it := range s.items {
		if it.WorkItemID == workItemID && !it.SessionItem {
			s.items = append(s.items[:i:i], s.items[i+1:]...)
			s.events = append(s.events, ev)
			return true, nil
		}
	}
	return false, nil
}

func (s *prStore) Events(context.Context, uuid.UUID) ([]model.PullRequestEvent, error) {
	out := make([]model.PullRequestEvent, len(s.events))
	for i, ev := range s.events {
		out[i] = *ev
	}
	return out, nil
}

type prSessions struct {
	rows  map[uuid.UUID]*model.LoomSession
	byKey map[uuid.UUID]uuid.UUID // API key ID -> session ID
}

func (s *prSessions) ActiveByAPIKey(_ context.Context, keyID uuid.UUID) (*model.LoomSession, error) {
	row, ok := s.rows[s.byKey[keyID]]
	if !ok || row.EndedAt != nil {
		return nil, model.ErrNotFound
	}
	cp := *row
	return &cp, nil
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

type prItems struct {
	items  map[uuid.UUID]*model.WorkItem
	getErr error // returned by GetByID when set
}

func (i *prItems) GetByProjectAndNumber(_ context.Context, projectID uuid.UUID, n int) (*model.WorkItem, error) {
	for _, it := range i.items {
		if it.ProjectID == projectID && it.ItemNumber == n {
			return it, nil
		}
	}
	return nil, model.ErrNotFound
}

func (i *prItems) GetByID(_ context.Context, id uuid.UUID) (*model.WorkItem, error) {
	if i.getErr != nil {
		return nil, i.getErr
	}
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

type prProjects struct {
	project *model.Project
	slug    string // the project's namespace slug; "" resolves none
	nsErr   error  // ResolveNamespacesByIDs answers it, when set
}

func (p *prProjects) GetByID(_ context.Context, id uuid.UUID) (*model.Project, error) {
	if p.project.ID != id {
		return nil, model.ErrNotFound
	}
	return p.project, nil
}

func (p *prProjects) ResolveNamespacesByIDs(_ context.Context, ids []uuid.UUID) (map[uuid.UUID]model.ProjectNamespaceInfo, error) {
	if p.nsErr != nil {
		return nil, p.nsErr
	}
	out := map[uuid.UUID]model.ProjectNamespaceInfo{}
	for _, id := range ids {
		if id == p.project.ID && p.slug != "" {
			out[id] = model.ProjectNamespaceInfo{NamespaceSlug: p.slug}
		}
	}
	return out, nil
}

func (p *prProjects) GetByKey(_ context.Context, key string) (*model.Project, error) {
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
	comments   *prcStore
	sessions   *prSessions
	items      *prItems
	repos      *prRepos
	projRepos  *prProjectRepos
	itemEvents *prItemEvents
	sync       *prMirrorSync
	pullSync   *prPullSync // set by mergeFixture
	mirror     *prMirror
	project    *model.Project
	repo       *model.SourceRepo
	item       *model.WorkItem
	session    *model.LoomSession
	member     *model.AuthInfo
	roleOf     map[string]*model.AuthInfo
	projects   *prProjects
	bot        *model.AuthInfo // the key of fx.session, a member's
}

const prSessionHead = "9999999999999999999999999999999999999999"

func newPRFixture(t *testing.T) *prFixture {
	t.Helper()
	main := "main"
	branch := "weaver/feature"
	sessHead := prSessionHead
	fx := &prFixture{
		store:      &prStore{},
		comments:   &prcStore{},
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
	fx.sessions = &prSessions{
		rows:  map[uuid.UUID]*model.LoomSession{fx.session.ID: fx.session},
		byKey: map[uuid.UUID]uuid.UUID{},
	}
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
	fx.projects = &prProjects{project: fx.project}
	fx.bot = &model.AuthInfo{UserID: fx.member.UserID, KeyType: model.KeyTypeUser, KeyID: uuid.New(), GlobalRole: model.RoleUser}
	fx.sessions.byKey[fx.bot.KeyID] = fx.session.ID
	fx.svc = NewPullRequestService(PullRequestDeps{
		PullRequests: fx.store, Comments: fx.comments, Sessions: fx.sessions, Projects: fx.projects,
		BaseURL: "https://w.example",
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

// seedOnBranch stores an open pull request from the fixture session's branch
// that another session holds, as a continuing start leaves it: the pull
// request moved to the new session, and the old one is still listed.
func (fx *prFixture) seedOnBranch(number int) *model.PullRequest {
	pr := fx.seed(model.PullRequestOpen)
	pr.HeadBranch, pr.Number, pr.RepositoryName = *fx.session.Branch, number, "weaver"
	return pr
}

// One open pull request per repository and head branch: an open on a branch
// whose open pull request another session holds is refused, naming it.
func TestPullRequestService_Open_BranchAlreadyOpenIsRefused(t *testing.T) {
	fx := newPRFixture(t)
	fx.seedOnBranch(5)
	seeded := len(fx.store.prs)
	_, err := fx.open(OpenPullRequestInput{})
	if !errors.Is(err, model.ErrConflict) || keyOf(t, err) != "pull_request_already_open" {
		t.Fatalf("err = %v, want 409 pull_request_already_open", err)
	}
	if _, params := model.ErrorKey(err); params["number"] != "5" {
		t.Errorf("params = %v, want number=5", params)
	}
	if len(fx.store.prs) != seeded || len(fx.itemEvents.events) != 0 || len(fx.sync.ids) != 0 {
		t.Errorf("a refused open left effects: prs=%d events=%d syncs=%d", len(fx.store.prs), len(fx.itemEvents.events), len(fx.sync.ids))
	}
}

// Only an open pull request on the same repository's branch refuses an open.
func TestPullRequestService_Open_BranchWithoutAnOpenPullRequestOpens(t *testing.T) {
	cases := map[string]func(fx *prFixture){
		"closed on the branch":       func(fx *prFixture) { fx.seedOnBranch(5).State = model.PullRequestClosed },
		"merged on the branch":       func(fx *prFixture) { fx.seedOnBranch(5).State = model.PullRequestMerged },
		"open in another repository": func(fx *prFixture) { fx.seedOnBranch(5).RepositoryID = uuid.New() },
	}
	for name, seed := range cases {
		t.Run(name, func(t *testing.T) {
			fx := newPRFixture(t)
			seed(fx)
			if _, err := fx.open(OpenPullRequestInput{}); err != nil {
				t.Fatalf("Open: %v", err)
			}
		})
	}
}

// An open asks the worker's repository.pulls task to read the repository at
// once, so the GitHub pull request does not wait a whole interval; a failed
// request never fails the open, and a refused open requests nothing.
func TestPullRequestService_Open_RequestsAPullSync(t *testing.T) {
	opens := map[string]func(fx *prFixture) error{
		"Open": func(fx *prFixture) error { _, err := fx.open(OpenPullRequestInput{}); return err },
		"OpenForAgentSession": func(fx *prFixture) error {
			_, err := fx.openAsAgent("Add it")
			return err
		},
	}
	for name, open := range opens {
		t.Run(name, func(t *testing.T) {
			fx := newPRFixture(t)
			fx.pullSync = &prPullSync{}
			fx.svc.pullSync = fx.pullSync
			if err := open(fx); err != nil {
				t.Fatalf("open: %v", err)
			}
			if !reflect.DeepEqual(fx.pullSync.repoIDs, [][]uuid.UUID{{fx.repo.ID}}) || !reflect.DeepEqual(fx.pullSync.minAges, []time.Duration{0}) {
				t.Errorf("pull sync requests = %v (min ages %v), want one for %v at min age 0", fx.pullSync.repoIDs, fx.pullSync.minAges, fx.repo.ID)
			}
		})
	}

	t.Run("a failed request does not fail the open", func(t *testing.T) {
		fx := newPRFixture(t)
		fx.pullSync = &prPullSync{err: errors.New("database down")}
		fx.svc.pullSync = fx.pullSync
		if _, err := fx.open(OpenPullRequestInput{}); err != nil {
			t.Fatalf("Open: %v", err)
		}
		if len(fx.pullSync.repoIDs) != 1 {
			t.Errorf("pull sync requests = %v, want one", fx.pullSync.repoIDs)
		}
	})

	t.Run("a refused open requests none", func(t *testing.T) {
		fx := newPRFixture(t)
		fx.pullSync = &prPullSync{}
		fx.svc.pullSync = fx.pullSync
		fx.seedOnBranch(5)
		if _, err := fx.open(OpenPullRequestInput{}); err == nil {
			t.Fatal("Open succeeded on a branch with an open pull request")
		}
		if len(fx.pullSync.repoIDs) != 0 {
			t.Errorf("pull sync requests = %v, want none", fx.pullSync.repoIDs)
		}
	})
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
	calls = append(calls,
		call{"Update", func(fx *prFixture, info *model.AuthInfo) error {
			_, err := fx.svc.Update(ctx, info, "PROJ", fx.repo.ID, 1, UpdatePullRequestInput{Title: strPtr("new")})
			return err
		}, true},
		call{"Close", func(fx *prFixture, info *model.AuthInfo) error {
			_, err := fx.svc.Close(ctx, info, "PROJ", fx.repo.ID, 1)
			return err
		}, true},
		call{"Reopen", func(fx *prFixture, info *model.AuthInfo) error {
			_, err := fx.svc.Reopen(ctx, info, "PROJ", fx.repo.ID, 1)
			return err
		}, true},
		call{"LinkItem", func(fx *prFixture, info *model.AuthInfo) error {
			_, _, err := fx.svc.LinkItem(ctx, info, "PROJ", fx.repo.ID, 1, fx.item.ItemNumber)
			return err
		}, true},
		call{"ListComments", func(fx *prFixture, info *model.AuthInfo) error {
			_, err := fx.svc.ListComments(ctx, info, "PROJ", fx.repo.ID, 1)
			return err
		}, false},
		call{"CreateComment", func(fx *prFixture, info *model.AuthInfo) error {
			_, err := fx.svc.CreateComment(ctx, info, "PROJ", fx.repo.ID, 1, "a comment")
			return err
		}, true},
		call{"ListEvents", func(fx *prFixture, info *model.AuthInfo) error {
			_, err := fx.svc.ListEvents(ctx, info, "PROJ", fx.repo.ID, 1)
			return err
		}, false},
	)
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

func TestPullRequestService_Get_MayWriteFollowsTheCallersRole(t *testing.T) {
	fx := newPRFixture(t)
	pr := fx.seed(model.PullRequestOpen)
	for role, want := range map[string]bool{
		model.ProjectRoleOwner: true, model.ProjectRoleAdmin: true, model.ProjectRoleMember: true,
		model.ProjectRoleViewer: false, "global-admin": true,
	} {
		d, err := fx.svc.Get(context.Background(), fx.roleOf[role], "PROJ", fx.repo.ID, pr.Number)
		if err != nil {
			t.Fatalf("%s: Get: %v", role, err)
		}
		if d.MayWrite != want {
			t.Errorf("%s: MayWrite = %v, want %v", role, d.MayWrite, want)
		}
	}
}

func TestPullRequestService_RetryGitHub(t *testing.T) {
	ctx := context.Background()
	t.Run("clears the error, asks for a sync and answers the pull request", func(t *testing.T) {
		fx := newPRFixture(t)
		fx.pullSync = &prPullSync{}
		fx.svc.pullSync = fx.pullSync
		pr := fx.seed(model.PullRequestOpen)
		key := "pull_request_github_forbidden"
		pr.GitHubErrorKey, pr.GitHubErrorDetail, pr.GitHubAttempts = &key, "words", 2
		d, err := fx.svc.RetryGitHub(ctx, fx.member, "PROJ", fx.repo.ID, pr.Number)
		if err != nil {
			t.Fatalf("RetryGitHub: %v", err)
		}
		if d.GitHubErrorKey != nil || d.GitHubErrorDetail != "" || !d.MayWrite {
			t.Errorf("answer = error %v detail %q mayWrite %v", d.GitHubErrorKey, d.GitHubErrorDetail, d.MayWrite)
		}
		if pr.GitHubAttempts != 0 {
			t.Errorf("attempts = %d, want 0", pr.GitHubAttempts)
		}
		if len(fx.pullSync.repoIDs) != 1 || fx.pullSync.repoIDs[0][0] != fx.repo.ID {
			t.Errorf("pull syncs = %v, want one for the repository", fx.pullSync.repoIDs)
		}
	})

	t.Run("a viewer is refused and nothing changes", func(t *testing.T) {
		fx := newPRFixture(t)
		fx.pullSync = &prPullSync{}
		fx.svc.pullSync = fx.pullSync
		pr := fx.seed(model.PullRequestOpen)
		key := "pull_request_github_forbidden"
		pr.GitHubErrorKey = &key
		_, err := fx.svc.RetryGitHub(ctx, fx.roleOf[model.ProjectRoleViewer], "PROJ", fx.repo.ID, pr.Number)
		if !errors.Is(err, model.ErrForbidden) {
			t.Fatalf("err = %v, want ErrForbidden", err)
		}
		if pr.GitHubErrorKey == nil || len(fx.pullSync.repoIDs) != 0 {
			t.Errorf("a refused retry cleared the error or asked for a sync")
		}
	})

	t.Run("a store failure is wrapped, a vanished row is not found, and no sync is asked", func(t *testing.T) {
		fx := newPRFixture(t)
		fx.pullSync = &prPullSync{}
		fx.svc.pullSync = fx.pullSync
		pr := fx.seed(model.PullRequestOpen)
		boom := errors.New("boom")
		fx.store.clearErr = boom
		if _, err := fx.svc.RetryGitHub(ctx, fx.member, "PROJ", fx.repo.ID, pr.Number); !errors.Is(err, boom) {
			t.Errorf("err = %v, want the store's error wrapped", err)
		}
		fx.store.clearErr = model.ErrNotFound
		if _, err := fx.svc.RetryGitHub(ctx, fx.member, "PROJ", fx.repo.ID, pr.Number); !errors.Is(err, model.ErrNotFound) {
			t.Errorf("vanished row: err = %v, want ErrNotFound", err)
		}
		if len(fx.pullSync.repoIDs) != 0 {
			t.Errorf("pull syncs = %v, want none after a failed clear", fx.pullSync.repoIDs)
		}
	})

	t.Run("an open pull request's branch is sent again", func(t *testing.T) {
		fx, pr, _, br := mergeFixture(t)
		key := model.SendErrNoWriteAccess
		pr.GitHubErrorKey, pr.GitHubErrorHead = &key, pr.HeadCommit
		if _, err := fx.svc.RetryGitHub(ctx, fx.member, "PROJ", fx.repo.ID, pr.Number); err != nil {
			t.Fatalf("RetryGitHub: %v", err)
		}
		if len(br.sends) != 1 || br.sends[0].ID != pr.ID || br.sendRepos[0] != fx.repo.ID {
			t.Errorf("sends requested = %+v, want one for the pull request on its repository", br.sends)
		}
		if len(fx.pullSync.repoIDs) != 1 {
			t.Errorf("pull syncs = %v, want one", fx.pullSync.repoIDs)
		}
	})

	t.Run("a refused or failed send is not Try again's failure", func(t *testing.T) {
		for _, sendErr := range []error{
			sendRefusal(model.ErrConflict, model.SendErrNothingToSend),
			sendRefusal(model.ErrConflict, model.SendErrDiverged),
			errSendMirrorUnavailable(),
			errors.New("db down"),
		} {
			fx, pr, _, br := mergeFixture(t)
			br.requestErr = sendErr
			key := model.SendErrRefused
			pr.GitHubErrorKey = &key
			d, err := fx.svc.RetryGitHub(ctx, fx.member, "PROJ", fx.repo.ID, pr.Number)
			if err != nil || d == nil {
				t.Fatalf("%v: RetryGitHub = %v, want success", sendErr, err)
			}
			if len(br.sends) != 1 || len(fx.pullSync.repoIDs) != 1 || pr.GitHubErrorKey != nil {
				t.Errorf("%v: sends %d, pull syncs %v, key %v; want a send, a sync and the error cleared",
					sendErr, len(br.sends), fx.pullSync.repoIDs, pr.GitHubErrorKey)
			}
		}
	})

	t.Run("no send for a closed, merged or headless pull request, or without GitHub", func(t *testing.T) {
		for name, prep := range map[string]func(fx *prFixture, pr *model.PullRequest){
			"closed":    func(_ *prFixture, pr *model.PullRequest) { pr.State = model.PullRequestClosed },
			"merged":    func(_ *prFixture, pr *model.PullRequest) { pr.State = model.PullRequestMerged },
			"no head":   func(_ *prFixture, pr *model.PullRequest) { pr.HeadCommit = nil },
			"no GitHub": func(fx *prFixture, _ *model.PullRequest) { fx.svc.github = nil },
			"no mirror": func(fx *prFixture, _ *model.PullRequest) { fx.svc.mirror = nil },
			"no sends":  func(fx *prFixture, _ *model.PullRequest) { fx.svc.branches = nil },
			"repo is gone": func(fx *prFixture, _ *model.PullRequest) {
				fx.repos.repos = map[uuid.UUID]*model.SourceRepo{}
			},
		} {
			fx, pr, _, br := mergeFixture(t)
			prep(fx, pr)
			if _, err := fx.svc.RetryGitHub(ctx, fx.member, "PROJ", fx.repo.ID, pr.Number); err != nil {
				t.Fatalf("%s: RetryGitHub: %v", name, err)
			}
			if len(br.sends) != 0 {
				t.Errorf("%s: sends requested = %+v, want none", name, br.sends)
			}
			if len(fx.pullSync.repoIDs) != 1 {
				t.Errorf("%s: pull syncs = %v, want one", name, fx.pullSync.repoIDs)
			}
		}
	})

	t.Run("without a pull sync it still clears", func(t *testing.T) {
		fx := newPRFixture(t)
		pr := fx.seed(model.PullRequestOpen)
		key := "pull_request_github_forbidden"
		pr.GitHubErrorKey = &key
		if _, err := fx.svc.RetryGitHub(ctx, fx.member, "PROJ", fx.repo.ID, pr.Number); err != nil {
			t.Fatalf("RetryGitHub: %v", err)
		}
		if pr.GitHubErrorKey != nil {
			t.Error("the error was not cleared")
		}
	})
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

// A session whose branch has an open pull request another session holds (the
// one a continuing start moved it to) is listed with that pull request, so the
// Open dialog never offers it.
func TestPullRequestService_OpenableSessions_MarksBranchsOpenOne(t *testing.T) {
	fx := newPRFixture(t)
	later := &model.LoomSession{ID: uuid.New(), WorkItemID: fx.item.ID, SourceRepositoryID: &fx.repo.ID,
		Branch: fx.session.Branch, CreatedAt: fx.session.CreatedAt.Add(time.Hour)}
	fx.sessions.rows[later.ID] = later
	open := fx.seedOnBranch(6)
	open.SessionID = &later.ID

	got, err := fx.svc.OpenableSessions(context.Background(), fx.member, "PROJ", fx.item.ItemNumber)
	if err != nil {
		t.Fatalf("OpenableSessions: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d sessions, want 2: %+v", len(got), got)
	}
	for _, o := range got {
		if o.OpenPullRequest == nil || o.OpenPullRequest.Number != 6 {
			t.Errorf("session %s's open pull request = %+v, want number 6", o.Session.ID, o.OpenPullRequest)
		}
	}
}

// A branch check that can't read the branch's pull requests fails the call
// with the store's error wrapped, on each path that runs it, and nothing is
// opened, reopened or moved.
func TestPullRequestService_BranchCheckFailureIsReturned(t *testing.T) {
	ctx := context.Background()
	boom := errors.New("boom")
	cases := map[string]func(fx *prFixture) error{
		"Open": func(fx *prFixture) error {
			_, err := fx.open(OpenPullRequestInput{})
			return err
		},
		"OpenForAgentSession": func(fx *prFixture) error {
			_, err := fx.openAsAgent("T")
			return err
		},
		"Reopen": func(fx *prFixture) error {
			closed := fx.seedOwn()
			closed.State = model.PullRequestClosed
			_, err := fx.svc.Reopen(ctx, fx.member, "PROJ", fx.repo.ID, closed.Number)
			return err
		},
		"OpenableSessions": func(fx *prFixture) error {
			_, err := fx.svc.OpenableSessions(ctx, fx.member, "PROJ", fx.item.ItemNumber)
			return err
		},
	}
	for name, call := range cases {
		t.Run(name, func(t *testing.T) {
			fx := newPRFixture(t)
			held := fx.seedOnBranch(5)
			holder := *held.SessionID
			fx.store.branchErr = boom
			err := call(fx)
			if !errors.Is(err, boom) || !strings.Contains(err.Error(), "listing the branch's pull requests") {
				t.Fatalf("err = %v, want boom wrapped by the branch listing", err)
			}
			open := 0
			for _, p := range fx.store.prs {
				if p.State == model.PullRequestOpen {
					open++
				}
			}
			if open != 1 || fx.store.setStateCalls != 0 || len(fx.store.events) != 0 {
				t.Errorf("a failed check left effects: open=%d SetState calls=%d events=%d", open, fx.store.setStateCalls, len(fx.store.events))
			}
			if len(fx.itemEvents.events) != 0 || len(fx.sync.ids) != 0 {
				t.Errorf("a failed check left effects: item events=%d syncs=%d", len(fx.itemEvents.events), len(fx.sync.ids))
			}
			if p := fx.store.find(held.ID); p.SessionID == nil || *p.SessionID != holder {
				t.Errorf("the branch's pull request moved to %v", p.SessionID)
			}
		})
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

// seedOwn stores an open pull request of the fixture's session, with the
// session's item linked, as Open leaves it.
func (fx *prFixture) seedOwn() *model.PullRequest {
	pr := fx.seed(model.PullRequestOpen)
	pr.SessionID = &fx.session.ID
	pr.RepositoryName = "weaver"
	pr.Title, pr.Description = "Add the feature", "details"
	fx.store.items = []model.PullRequestItem{{WorkItemID: fx.item.ID, ItemNumber: fx.item.ItemNumber, SessionItem: true}}
	return pr
}

func TestPullRequestService_Open_BaseResolveBusy(t *testing.T) {
	for name, cause := range map[string]error{"busy": gitmirror.ErrBusy, "timeout": gitmirror.ErrTimeout} {
		t.Run(name, func(t *testing.T) {
			fx := newPRFixture(t)
			fx.repo.DefaultBranch = nil // no catalog fallback: "unknown" would be the wrong answer
			fx.mirror.errs = map[string]error{"main": cause}
			_, err := fx.open(OpenPullRequestInput{})
			if !errors.Is(err, model.ErrUnavailable) || keyOf(t, err) != "mirror_busy" {
				t.Fatalf("err = %v, want ErrUnavailable with key mirror_busy", err)
			}
			if len(fx.store.prs) != 0 || len(fx.itemEvents.events) != 0 {
				t.Error("a refused open left effects")
			}
		})
	}
}

func TestPullRequestService_Update(t *testing.T) {
	ctx := context.Background()
	prNumber := 1
	t.Run("title", func(t *testing.T) {
		fx := newPRFixture(t)
		fx.seedOwn()
		d, err := fx.svc.Update(ctx, fx.member, "PROJ", fx.repo.ID, prNumber, UpdatePullRequestInput{Title: strPtr("  New title ")})
		if err != nil {
			t.Fatalf("Update: %v", err)
		}
		if d.Title != "New title" || d.Description != "details" {
			t.Errorf("title/description = %q / %q", d.Title, d.Description)
		}
		if len(fx.store.events) != 1 {
			t.Fatalf("events = %d, want 1", len(fx.store.events))
		}
		ev := fx.store.events[0]
		if ev.EventType != model.PullRequestEventEdited || ev.ActorID == nil || *ev.ActorID != fx.member.UserID {
			t.Errorf("event = %+v", ev)
		}
		if got := ev.Metadata["fields"]; !reflect.DeepEqual(got, []string{"title"}) {
			t.Errorf("fields = %v", got)
		}
		if ev.Metadata["old_title"] != "Add the feature" {
			t.Errorf("old_title = %v", ev.Metadata["old_title"])
		}
		if ev.Metadata["new_title"] != "New title" {
			t.Errorf("new_title = %v", ev.Metadata["new_title"])
		}
	})
	t.Run("description only", func(t *testing.T) {
		fx := newPRFixture(t)
		fx.seedOwn()
		d, err := fx.svc.Update(ctx, fx.member, "PROJ", fx.repo.ID, prNumber, UpdatePullRequestInput{Description: strPtr("more")})
		if err != nil {
			t.Fatalf("Update: %v", err)
		}
		if d.Description != "more" || d.Title != "Add the feature" {
			t.Errorf("title/description = %q / %q", d.Title, d.Description)
		}
		ev := fx.store.events[0]
		if !reflect.DeepEqual(ev.Metadata, map[string]any{"fields": []string{"description"}}) {
			t.Errorf("metadata = %v", ev.Metadata)
		}
	})
	t.Run("both", func(t *testing.T) {
		fx := newPRFixture(t)
		fx.seedOwn()
		_, err := fx.svc.Update(ctx, fx.member, "PROJ", fx.repo.ID, prNumber, UpdatePullRequestInput{Title: strPtr("T2"), Description: strPtr("D2")})
		if err != nil {
			t.Fatalf("Update: %v", err)
		}
		if got := fx.store.events[0].Metadata["fields"]; !reflect.DeepEqual(got, []string{"title", "description"}) {
			t.Errorf("fields = %v", got)
		}
	})
	t.Run("nothing to change writes nothing", func(t *testing.T) {
		fx := newPRFixture(t)
		fx.seedOwn()
		for name, in := range map[string]UpdatePullRequestInput{
			"both nil":    {},
			"same values": {Title: strPtr(" Add the feature "), Description: strPtr("details")},
		} {
			d, err := fx.svc.Update(ctx, fx.member, "PROJ", fx.repo.ID, prNumber, in)
			if err != nil || d == nil || d.Title != "Add the feature" {
				t.Fatalf("%s: Update = %+v, %v", name, d, err)
			}
		}
		if len(fx.store.events) != 0 {
			t.Errorf("events = %d, want none", len(fx.store.events))
		}
	})
	t.Run("validation", func(t *testing.T) {
		tests := []struct {
			name string
			in   UpdatePullRequestInput
			key  string
		}{
			{"blank title", UpdatePullRequestInput{Title: strPtr(" ")}, "pull_request_title_required"},
			{"long title", UpdatePullRequestInput{Title: strPtr(strings.Repeat("t", model.MaxWorkItemTitleLen+1))}, "pull_request_title_too_long"},
			{"long description", UpdatePullRequestInput{Description: strPtr(strings.Repeat("d", model.MaxWorkItemDescriptionLen+1))}, "pull_request_description_too_long"},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				fx := newPRFixture(t)
				fx.seedOwn()
				_, err := fx.svc.Update(ctx, fx.member, "PROJ", fx.repo.ID, prNumber, tt.in)
				if !errors.Is(err, model.ErrValidation) || keyOf(t, err) != tt.key {
					t.Fatalf("err = %v, want 400 %s", err, tt.key)
				}
				if len(fx.store.events) != 0 {
					t.Error("a refused edit wrote an event")
				}
			})
		}
	})
	t.Run("viewer is forbidden", func(t *testing.T) {
		fx := newPRFixture(t)
		fx.seedOwn()
		_, err := fx.svc.Update(ctx, fx.roleOf[model.ProjectRoleViewer], "PROJ", fx.repo.ID, prNumber, UpdatePullRequestInput{Title: strPtr("x")})
		if !errors.Is(err, model.ErrForbidden) {
			t.Fatalf("err = %v, want ErrForbidden", err)
		}
	})
}

func TestPullRequestService_CloseReopen(t *testing.T) {
	ctx := context.Background()
	t.Run("close then reopen", func(t *testing.T) {
		fx := newPRFixture(t)
		fx.seedOwn()
		d, err := fx.svc.Close(ctx, fx.member, "PROJ", fx.repo.ID, 1)
		if err != nil || d.State != model.PullRequestClosed {
			t.Fatalf("Close = %+v, %v", d, err)
		}
		if fx.store.closedBy == nil || *fx.store.closedBy != fx.member.UserID {
			t.Errorf("closed by = %v", fx.store.closedBy)
		}
		if len(fx.store.events) != 1 || fx.store.events[0].EventType != model.PullRequestEventClosed {
			t.Fatalf("events = %+v", fx.store.events)
		}
		d, err = fx.svc.Close(ctx, fx.member, "PROJ", fx.repo.ID, 1)
		if err != nil || d.State != model.PullRequestClosed || len(fx.store.events) != 1 || fx.store.setStateCalls != 1 {
			t.Fatalf("second Close = %+v, %v; events %d, SetState calls %d", d, err, len(fx.store.events), fx.store.setStateCalls)
		}
		d, err = fx.svc.Reopen(ctx, fx.member, "PROJ", fx.repo.ID, 1)
		if err != nil || d.State != model.PullRequestOpen {
			t.Fatalf("Reopen = %+v, %v", d, err)
		}
		if len(fx.store.events) != 2 || fx.store.events[1].EventType != model.PullRequestEventReopened {
			t.Fatalf("events = %+v", fx.store.events)
		}
		d, err = fx.svc.Reopen(ctx, fx.member, "PROJ", fx.repo.ID, 1)
		if err != nil || d.State != model.PullRequestOpen || len(fx.store.events) != 2 || fx.store.setStateCalls != 2 {
			t.Fatalf("second Reopen = %+v, %v; events %d, SetState calls %d", d, err, len(fx.store.events), fx.store.setStateCalls)
		}
	})
	t.Run("merged is refused both ways", func(t *testing.T) {
		fx := newPRFixture(t)
		fx.seed(model.PullRequestMerged)
		for name, call := range map[string]func() (*PullRequestDetail, error){
			"Close":  func() (*PullRequestDetail, error) { return fx.svc.Close(ctx, fx.member, "PROJ", fx.repo.ID, 1) },
			"Reopen": func() (*PullRequestDetail, error) { return fx.svc.Reopen(ctx, fx.member, "PROJ", fx.repo.ID, 1) },
		} {
			_, err := call()
			if !errors.Is(err, model.ErrConflict) || keyOf(t, err) != "pull_request_merged" {
				t.Errorf("%s: err = %v, want 409 pull_request_merged", name, err)
			}
		}
		if fx.store.setStateCalls != 0 {
			t.Error("a merged pull request reached SetState")
		}
	})
	t.Run("reopen with the session's other open pull request", func(t *testing.T) {
		fx := newPRFixture(t)
		pr := fx.seed(model.PullRequestClosed)
		pr.SessionID = &fx.session.ID
		fx.store.stateErr = model.ErrAlreadyExists
		_, err := fx.svc.Reopen(ctx, fx.member, "PROJ", fx.repo.ID, 1)
		if !errors.Is(err, model.ErrConflict) || keyOf(t, err) != "pull_request_already_open" {
			t.Fatalf("err = %v, want 409 pull_request_already_open", err)
		}
	})
	t.Run("reopen on a branch with another open pull request", func(t *testing.T) {
		fx := newPRFixture(t)
		closed := fx.seedOnBranch(1)
		closed.State = model.PullRequestClosed
		fx.seedOnBranch(2)
		_, err := fx.svc.Reopen(ctx, fx.member, "PROJ", fx.repo.ID, 1)
		if !errors.Is(err, model.ErrConflict) || keyOf(t, err) != "pull_request_already_open" {
			t.Fatalf("err = %v, want 409 pull_request_already_open", err)
		}
		if _, params := model.ErrorKey(err); params["number"] != "2" {
			t.Errorf("params = %v, want number=2", params)
		}
		if fx.store.setStateCalls != 0 {
			t.Error("a refused reopen reached SetState")
		}
	})
	t.Run("a concurrent change answers the current detail", func(t *testing.T) {
		fx := newPRFixture(t)
		fx.seedOwn()
		fx.store.stateRace = true
		d, err := fx.svc.Close(ctx, fx.member, "PROJ", fx.repo.ID, 1)
		if err != nil || d == nil || d.State != model.PullRequestOpen {
			t.Fatalf("Close = %+v, %v; want the current (open) detail", d, err)
		}
	})
	t.Run("a viewer is forbidden", func(t *testing.T) {
		fx := newPRFixture(t)
		fx.seedOwn()
		if _, err := fx.svc.Close(ctx, fx.roleOf[model.ProjectRoleViewer], "PROJ", fx.repo.ID, 1); !errors.Is(err, model.ErrForbidden) {
			t.Fatalf("err = %v, want ErrForbidden", err)
		}
	})
}

func TestPullRequestService_Links(t *testing.T) {
	ctx := context.Background()
	newFx := func(t *testing.T) (*prFixture, *model.WorkItem) {
		fx := newPRFixture(t)
		fx.seedOwn()
		other := &model.WorkItem{ID: uuid.New(), ProjectID: fx.project.ID, ItemNumber: 9}
		fx.items.items[other.ID] = other
		return fx, other
	}
	t.Run("link and link again", func(t *testing.T) {
		fx, other := newFx(t)
		linked, pr, err := fx.svc.LinkItem(ctx, fx.member, "PROJ", fx.repo.ID, 1, 9)
		if err != nil || !linked {
			t.Fatalf("LinkItem = %v, %v; want true", linked, err)
		}
		if pr == nil || pr.RepositoryID != fx.repo.ID || pr.Number != 1 {
			t.Errorf("LinkItem's pull request = %+v, want repository %s number 1", pr, fx.repo.ID)
		}
		if len(fx.store.events) != 1 {
			t.Fatalf("events = %d, want 1", len(fx.store.events))
		}
		ev := fx.store.events[0]
		if ev.EventType != model.PullRequestEventItemLinked || ev.Metadata["work_item_id"] != other.ID.String() || ev.Metadata["item_number"] != 9 {
			t.Errorf("event = %+v", ev)
		}
		if len(fx.itemEvents.events) != 1 {
			t.Fatalf("item events = %d, want 1", len(fx.itemEvents.events))
		}
		ie := fx.itemEvents.events[0]
		if ie.WorkItemID != other.ID || ie.EventType != model.WorkItemEventPullRequestLinked || ie.Visibility != model.VisibilityInternal ||
			ie.Metadata["repository_name"] != "weaver" || ie.Metadata["number"] != 1 {
			t.Errorf("item event = %+v", ie)
		}
		linked, _, err = fx.svc.LinkItem(ctx, fx.member, "PROJ", fx.repo.ID, 1, 9)
		if err != nil || linked {
			t.Fatalf("second LinkItem = %v, %v; want false", linked, err)
		}
		if len(fx.store.events) != 1 || len(fx.itemEvents.events) != 1 {
			t.Errorf("a repeated link wrote events: %d / %d", len(fx.store.events), len(fx.itemEvents.events))
		}
	})
	t.Run("an item of another project", func(t *testing.T) {
		fx, _ := newFx(t)
		if _, _, err := fx.svc.LinkItem(ctx, fx.member, "PROJ", fx.repo.ID, 1, 99); !errors.Is(err, model.ErrNotFound) {
			t.Fatalf("LinkItem err = %v, want ErrNotFound", err)
		}
		if err := fx.svc.UnlinkItem(ctx, fx.member, "PROJ", fx.repo.ID, 1, 99); !errors.Is(err, model.ErrNotFound) {
			t.Fatalf("UnlinkItem err = %v, want ErrNotFound", err)
		}
	})
	t.Run("unlink", func(t *testing.T) {
		fx, other := newFx(t)
		if _, _, err := fx.svc.LinkItem(ctx, fx.member, "PROJ", fx.repo.ID, 1, 9); err != nil {
			t.Fatal(err)
		}
		if err := fx.svc.UnlinkItem(ctx, fx.member, "PROJ", fx.repo.ID, 1, 9); err != nil {
			t.Fatalf("UnlinkItem: %v", err)
		}
		last := fx.store.events[len(fx.store.events)-1]
		if last.EventType != model.PullRequestEventItemUnlinked || last.Metadata["item_number"] != 9 {
			t.Errorf("event = %+v", last)
		}
		ie := fx.itemEvents.events[len(fx.itemEvents.events)-1]
		if ie.WorkItemID != other.ID || ie.EventType != model.WorkItemEventPullRequestUnlinked {
			t.Errorf("item event = %+v", ie)
		}
		if err := fx.svc.UnlinkItem(ctx, fx.member, "PROJ", fx.repo.ID, 1, 9); !errors.Is(err, model.ErrNotFound) {
			t.Fatalf("second UnlinkItem err = %v, want ErrNotFound", err)
		}
	})
	t.Run("the session's item stays", func(t *testing.T) {
		fx, _ := newFx(t)
		err := fx.svc.UnlinkItem(ctx, fx.member, "PROJ", fx.repo.ID, 1, 7)
		if !errors.Is(err, model.ErrConflict) || keyOf(t, err) != "pull_request_session_item" {
			t.Fatalf("err = %v, want 409 pull_request_session_item", err)
		}
		if len(fx.store.events) != 0 || len(fx.itemEvents.events) != 0 {
			t.Error("a refused unlink wrote events")
		}
	})
	t.Run("an item that is not linked", func(t *testing.T) {
		fx, _ := newFx(t)
		if err := fx.svc.UnlinkItem(ctx, fx.member, "PROJ", fx.repo.ID, 1, 9); !errors.Is(err, model.ErrNotFound) {
			t.Fatalf("err = %v, want ErrNotFound", err)
		}
	})
	t.Run("a viewer is forbidden", func(t *testing.T) {
		fx, _ := newFx(t)
		viewer := fx.roleOf[model.ProjectRoleViewer]
		if _, _, err := fx.svc.LinkItem(ctx, viewer, "PROJ", fx.repo.ID, 1, 9); !errors.Is(err, model.ErrForbidden) {
			t.Errorf("LinkItem err = %v, want ErrForbidden", err)
		}
		if err := fx.svc.UnlinkItem(ctx, viewer, "PROJ", fx.repo.ID, 1, 7); !errors.Is(err, model.ErrForbidden) {
			t.Errorf("UnlinkItem err = %v, want ErrForbidden", err)
		}
	})
}

func TestPullRequestService_ListEvents(t *testing.T) {
	ctx := context.Background()
	fx := newPRFixture(t)
	fx.seedOwn()
	if _, err := fx.svc.Close(ctx, fx.member, "PROJ", fx.repo.ID, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := fx.svc.Reopen(ctx, fx.member, "PROJ", fx.repo.ID, 1); err != nil {
		t.Fatal(err)
	}
	events, err := fx.svc.ListEvents(ctx, fx.roleOf[model.ProjectRoleViewer], "PROJ", fx.repo.ID, 1)
	if err != nil {
		t.Fatalf("ListEvents: %v", err)
	}
	if len(events) != 2 || events[0].EventType != model.PullRequestEventClosed || events[1].EventType != model.PullRequestEventReopened {
		t.Errorf("events = %+v", events)
	}
	if _, err := fx.svc.ListEvents(ctx, fx.roleOf[model.ProjectRoleCustomer], "PROJ", fx.repo.ID, 1); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("customer err = %v, want ErrNotFound", err)
	}
	if _, err := fx.svc.ListEvents(ctx, fx.member, "PROJ", fx.repo.ID, 5); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("missing pull request err = %v, want ErrNotFound", err)
	}
}

func (fx *prFixture) openAsAgent(title string) (*AgentPullRequest, error) {
	return fx.svc.OpenForAgentSession(context.Background(), fx.bot, AgentPullRequestInput{Title: title})
}

func TestPullRequestService_OpenForAgentSession_Opens(t *testing.T) {
	fx := newPRFixture(t)
	res, err := fx.svc.OpenForAgentSession(context.Background(), fx.bot, AgentPullRequestInput{Title: "  Add it ", Description: "d"})
	if err != nil {
		t.Fatalf("OpenForAgentSession: %v", err)
	}
	d := res.Detail
	if res.AlreadyOpen {
		t.Error("AlreadyOpen = true, want false")
	}
	if d.AuthorID == nil || *d.AuthorID != fx.bot.UserID {
		t.Errorf("author = %v, want %v", d.AuthorID, fx.bot.UserID)
	}
	if d.SessionID == nil || *d.SessionID != fx.session.ID {
		t.Errorf("session = %v, want %v", d.SessionID, fx.session.ID)
	}
	if d.Title != "Add it" || d.Description != "d" {
		t.Errorf("title/description = %q / %q", d.Title, d.Description)
	}
	if want := "https://w.example/d/projects/PROJ/pull-requests/" + fx.repo.ID.String() + "/1"; res.URL != want {
		t.Errorf("URL = %q, want %q", res.URL, want)
	}
	if len(fx.itemEvents.events) != 1 || len(fx.sync.ids) != 1 {
		t.Errorf("item events / syncs = %d / %d, want 1 / 1", len(fx.itemEvents.events), len(fx.sync.ids))
	}
}

func TestPullRequestService_OpenForAgentSession_AlreadyOpenReturnsItUnchanged(t *testing.T) {
	fx := newPRFixture(t)
	kept := fx.seed(model.PullRequestOpen)
	kept.SessionID = &fx.session.ID
	rows := len(fx.store.prs)
	res, err := fx.openAsAgent("a different title")
	if err != nil {
		t.Fatalf("OpenForAgentSession: %v", err)
	}
	if !res.AlreadyOpen || res.Detail.Title != "seeded" || res.Detail.Number != kept.Number {
		t.Errorf("result = already_open %v, title %q, number %d; want the seeded pull request", res.AlreadyOpen, res.Detail.Title, res.Detail.Number)
	}
	if len(fx.store.prs) != rows || len(fx.itemEvents.events) != 0 || len(fx.sync.ids) != 0 {
		t.Errorf("an already-open answer left effects: prs=%d events=%d syncs=%d", len(fx.store.prs), len(fx.itemEvents.events), len(fx.sync.ids))
	}
	if res.URL == "" {
		t.Error("URL is empty, want the existing pull request's link")
	}
}

// A retry is answered the session's open pull request whatever the call would
// be refused for as a new open: a blank title, a branch or repository that no
// longer passes Open's checks.
func TestPullRequestService_OpenForAgentSession_AlreadyOpenAnswersBeforeOpensChecks(t *testing.T) {
	tests := []struct {
		name   string
		title  string
		mutate func(fx *prFixture)
	}{
		{name: "blank title", title: " "},
		{name: "no branch", title: "T", mutate: func(fx *prFixture) { fx.session.Branch = nil }},
		{name: "unassigned repository", title: "T", mutate: func(fx *prFixture) { fx.projRepos.assigned = false }},
		{name: "branch on base", title: "T", mutate: func(fx *prFixture) { fx.mirror.mergeBase = tipHead }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fx := newPRFixture(t)
			kept := fx.seed(model.PullRequestOpen)
			kept.SessionID = &fx.session.ID
			rows := len(fx.store.prs)
			if tt.mutate != nil {
				tt.mutate(fx)
			}
			res, err := fx.openAsAgent(tt.title)
			if err != nil {
				t.Fatalf("OpenForAgentSession: %v", err)
			}
			if !res.AlreadyOpen || res.Detail.Number != kept.Number || res.Detail.Title != "seeded" {
				t.Errorf("result = already_open %v, #%d %q; want the seeded pull request", res.AlreadyOpen, res.Detail.Number, res.Detail.Title)
			}
			if len(fx.store.prs) != rows || len(fx.itemEvents.events) != 0 || len(fx.sync.ids) != 0 {
				t.Errorf("an already-open answer left effects: prs=%d events=%d syncs=%d", len(fx.store.prs), len(fx.itemEvents.events), len(fx.sync.ids))
			}
		})
	}
}

// A caller without write access is refused before the already-open answer.
func TestPullRequestService_OpenForAgentSession_AlreadyOpenStillNeedsWriteAccess(t *testing.T) {
	fx := newPRFixture(t)
	kept := fx.seed(model.PullRequestOpen)
	kept.SessionID = &fx.session.ID
	fx.bot.UserID = fx.roleOf[model.ProjectRoleViewer].UserID
	if _, err := fx.openAsAgent("T"); !errors.Is(err, model.ErrForbidden) {
		t.Fatalf("err = %v, want ErrForbidden", err)
	}
}

func TestPullRequestService_OpenForAgentSession_LostRaceReturnsTheWinner(t *testing.T) {
	fx := newPRFixture(t)
	fx.store.createErr = model.ErrAlreadyExists
	_, err := fx.openAsAgent("T")
	if !errors.Is(err, model.ErrConflict) || keyOf(t, err) != "pull_request_already_open" {
		t.Fatalf("without a winner: err = %v, want 409 pull_request_already_open", err)
	}

	fx.store.onCreate = func(s *prStore) {
		sid := fx.session.ID
		s.prs = append(s.prs, &model.PullRequest{
			ID: uuid.Must(uuid.NewV7()), RepositoryID: fx.repo.ID, ProjectID: fx.project.ID, SessionID: &sid,
			Number: 4, State: model.PullRequestOpen, Title: "winner",
		})
	}
	res, err := fx.openAsAgent("T")
	if err != nil {
		t.Fatalf("with a winner: %v", err)
	}
	if !res.AlreadyOpen || res.Detail.Number != 4 || res.Detail.Title != "winner" {
		t.Errorf("result = already_open %v, #%d %q; want the winner's #4", res.AlreadyOpen, res.Detail.Number, res.Detail.Title)
	}
}

// A session with no open pull request of its own, on a branch that has one
// (the continuing start's move failed, or raced), is answered that one with
// AlreadyOpen: nothing is opened, and nothing moves.
func TestPullRequestService_OpenForAgentSession_BranchsOpenPullRequestIsReturned(t *testing.T) {
	fx := newPRFixture(t)
	kept := fx.seedOnBranch(5)
	holder := *kept.SessionID
	rows := len(fx.store.prs)
	res, err := fx.openAsAgent("T")
	if err != nil {
		t.Fatalf("OpenForAgentSession: %v", err)
	}
	if !res.AlreadyOpen || res.Detail.Number != 5 || res.Detail.Title != "seeded" {
		t.Errorf("result = already_open %v, #%d %q; want the branch's #5", res.AlreadyOpen, res.Detail.Number, res.Detail.Title)
	}
	if len(fx.store.prs) != rows || len(fx.itemEvents.events) != 0 || len(fx.sync.ids) != 0 {
		t.Errorf("an already-open answer left effects: prs=%d events=%d syncs=%d", len(fx.store.prs), len(fx.itemEvents.events), len(fx.sync.ids))
	}
	if p := fx.store.find(kept.ID); p.SessionID == nil || *p.SessionID != holder {
		t.Errorf("the pull request's session = %v, want %v: the agent path moves nothing", p.SessionID, holder)
	}
	if res.URL == "" {
		t.Error("URL is empty, want the existing pull request's link")
	}
}

func TestPullRequestService_OpenForAgentSession_NotASessionKey(t *testing.T) {
	ended := newPRFixture(t)
	now := time.Now().UTC()
	ended.session.EndedAt = &now

	tests := []struct {
		name string
		fx   *prFixture
		info func(fx *prFixture) *model.AuthInfo
	}{
		{"nil info", newPRFixture(t), func(*prFixture) *model.AuthInfo { return nil }},
		{"a login", newPRFixture(t), func(fx *prFixture) *model.AuthInfo { return fx.member }},
		{"a system key", newPRFixture(t), func(fx *prFixture) *model.AuthInfo { return fx.roleOf["system-key"] }},
		{"a key of no session", newPRFixture(t), func(fx *prFixture) *model.AuthInfo {
			return &model.AuthInfo{UserID: fx.member.UserID, KeyType: model.KeyTypeUser, KeyID: uuid.New()}
		}},
		{"a key of an ended session", ended, func(fx *prFixture) *model.AuthInfo { return fx.bot }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := tt.fx.svc.OpenForAgentSession(context.Background(), tt.info(tt.fx), AgentPullRequestInput{Title: "T"})
			if !errors.Is(err, model.ErrNotFound) || keyOf(t, err) != "agent_env_session_not_found" {
				t.Fatalf("err = %v, want 404 agent_env_session_not_found", err)
			}
			if len(tt.fx.store.prs) != 0 {
				t.Errorf("a refused open stored %d pull requests", len(tt.fx.store.prs))
			}
		})
	}
}

func TestPullRequestService_OpenForAgentSession_SharesOpensRefusals(t *testing.T) {
	tests := []struct {
		name    string
		title   string
		mutate  func(fx *prFixture)
		wantErr error
		wantKey string
	}{
		{name: "blank title", title: " ", wantErr: model.ErrValidation, wantKey: "pull_request_title_required"},
		{name: "no branch", mutate: func(fx *prFixture) { fx.session.Branch = nil }, wantErr: model.ErrConflict, wantKey: "pull_request_no_branch"},
		{name: "unassigned repository", mutate: func(fx *prFixture) { fx.projRepos.assigned = false }, wantErr: model.ErrConflict, wantKey: "pull_request_no_repository"},
		{name: "branch on base", mutate: func(fx *prFixture) { fx.mirror.mergeBase = tipHead }, wantErr: model.ErrConflict, wantKey: "pull_request_already_on_base"},
		{name: "viewer", mutate: func(fx *prFixture) {
			fx.bot.UserID = fx.roleOf[model.ProjectRoleViewer].UserID
		}, wantErr: model.ErrForbidden},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fx := newPRFixture(t)
			if tt.mutate != nil {
				tt.mutate(fx)
			}
			title := tt.title
			if title == "" {
				title = "T"
			}
			_, err := fx.openAsAgent(title)
			if !errors.Is(err, tt.wantErr) || keyOf(t, err) != tt.wantKey {
				t.Fatalf("err = %v (key %q), want %v (key %q)", err, keyOf(t, err), tt.wantErr, tt.wantKey)
			}
			if len(fx.store.prs) != 0 || len(fx.itemEvents.events) != 0 || len(fx.sync.ids) != 0 {
				t.Errorf("a refused open left effects: prs=%d events=%d syncs=%d", len(fx.store.prs), len(fx.itemEvents.events), len(fx.sync.ids))
			}
		})
	}
}

func TestPullRequestService_OpenForAgentSession_URLUsesTheNamespace(t *testing.T) {
	fx := newPRFixture(t)
	fx.projects.slug = "acme"
	res, err := fx.openAsAgent("T")
	if err != nil {
		t.Fatalf("OpenForAgentSession: %v", err)
	}
	if !strings.Contains(res.URL, "/acme/projects/PROJ/") {
		t.Errorf("URL = %q, want the acme namespace", res.URL)
	}

	fx = newPRFixture(t)
	fx.svc.baseURL = ""
	res, err = fx.openAsAgent("T")
	if err != nil {
		t.Fatalf("OpenForAgentSession without a base URL: %v", err)
	}
	if res.URL != "" {
		t.Errorf("URL = %q, want empty without a base URL", res.URL)
	}
}

func TestPullRequestService_OpenForAgentSession_NamespaceLookupFailureLeavesNoURL(t *testing.T) {
	fx := newPRFixture(t)
	fx.projects.slug = "acme"
	fx.projects.nsErr = errors.New("namespace lookup down")
	res, err := fx.openAsAgent("T")
	if err != nil {
		t.Fatalf("OpenForAgentSession: %v", err)
	}
	if res.URL != "" || res.AlreadyOpen || res.Detail == nil || res.Detail.Number != 1 {
		t.Errorf("result = URL %q, AlreadyOpen %v, detail %+v; want the pull request opened with no URL", res.URL, res.AlreadyOpen, res.Detail)
	}
	if len(fx.store.prs) != 1 {
		t.Errorf("stored %d pull requests, want 1", len(fx.store.prs))
	}
}

// ghStateFixture is mergeFixture's open pull request (GitHub's #348), with the
// fake GitHub noting how many SetState calls Weaver had made when a PATCH
// arrived, so a test can tell GitHub was written first.
func ghStateFixture(t *testing.T) (*prFixture, *model.PullRequest, *prGitHub, *int) {
	t.Helper()
	fx, pr, gh, _ := mergeFixture(t)
	atPatch := -1
	gh.onPatch = func() { atPatch = fx.store.setStateCalls }
	return fx, pr, gh, &atPatch
}

func TestPullRequestService_Close_PatchesGitHubFirst(t *testing.T) {
	// A cancelled context: the PATCH and the record must not depend on the request.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	fx, pr, gh, atPatch := ghStateFixture(t)
	d, err := fx.svc.Close(ctx, fx.member, "PROJ", fx.repo.ID, pr.Number)
	if err != nil || d.State != model.PullRequestClosed {
		t.Fatalf("Close = %+v, %v", d, err)
	}
	closed := "closed"
	want := []prGitHubPatch{{number: 348, patch: model.GitHubPullPatch{State: &closed}}}
	if !reflect.DeepEqual(gh.patchCalls, want) {
		t.Errorf("patches = %+v, want %+v", gh.patchCalls, want)
	}
	if *atPatch != 0 || fx.store.setStateCalls != 1 {
		t.Errorf("SetState calls at the PATCH = %d, after = %d; want 0 then 1", *atPatch, fx.store.setStateCalls)
	}
	if len(fx.store.events) != 1 || fx.store.events[0].EventType != model.PullRequestEventClosed {
		t.Fatalf("events = %+v", fx.store.events)
	}
	if got := fx.store.events[0].Metadata["via"]; got != "weaver" {
		t.Errorf("event via = %v, want weaver", got)
	}
	if len(fx.pullSync.repoIDs) != 0 {
		t.Errorf("pull syncs = %v, want none", fx.pullSync.repoIDs)
	}
}

func TestPullRequestService_Close_GitHubRefusalChangesNothing(t *testing.T) {
	ctx := context.Background()
	fx, pr, gh, _ := ghStateFixture(t)
	gh.patchErr = &vcsgithub.PullError{Kind: vcs.ErrPullRefused, Message: "Validation Failed"}
	_, err := fx.svc.Close(ctx, fx.member, "PROJ", fx.repo.ID, pr.Number)
	if !errors.Is(err, model.ErrConflict) || keyOf(t, err) != "pull_request_github_refused" {
		t.Fatalf("err = %v, want ErrConflict pull_request_github_refused", err)
	}
	if _, params := model.ErrorKey(err); params["detail"] != "Validation Failed" {
		t.Errorf("params = %v, want GitHub's message as detail", params)
	}
	if pr.State != model.PullRequestOpen || len(fx.store.events) != 0 || fx.store.setStateCalls != 0 {
		t.Errorf("state = %s, events = %d, SetState calls = %d; want nothing changed", pr.State, len(fx.store.events), fx.store.setStateCalls)
	}
}

func TestPullRequestService_Close_UnknownOutcomeChangesNothing(t *testing.T) {
	ctx := context.Background()
	fx, pr, gh, _ := ghStateFixture(t)
	gh.patchErr = errors.New("connection reset")
	_, err := fx.svc.Close(ctx, fx.member, "PROJ", fx.repo.ID, pr.Number)
	if !errors.Is(err, model.ErrUnavailable) || keyOf(t, err) != "pull_request_github_unconfirmed" {
		t.Fatalf("err = %v, want ErrUnavailable pull_request_github_unconfirmed", err)
	}
	if strings.Contains(err.Error(), "nothing was changed") || strings.Contains(err.Error(), "connection reset") {
		t.Errorf("message %q must say GitHub did not confirm and leave the cause out", err)
	}
	if pr.State != model.PullRequestOpen || len(fx.store.events) != 0 {
		t.Errorf("state = %s, events = %d; want nothing changed", pr.State, len(fx.store.events))
	}
	if !reflect.DeepEqual(fx.pullSync.repoIDs, [][]uuid.UUID{{fx.repo.ID}}) {
		t.Errorf("pull syncs = %v, want one for the repository", fx.pullSync.repoIDs)
	}
}

func TestPullRequestService_Close_GoneOnGitHubClosesWeaverAlone(t *testing.T) {
	ctx := context.Background()
	fx, pr, gh, _ := ghStateFixture(t)
	gh.patchErr = &vcsgithub.PullError{Kind: vcs.ErrNotFound, Message: "Not Found"}
	d, err := fx.svc.Close(ctx, fx.member, "PROJ", fx.repo.ID, pr.Number)
	if err != nil || d.State != model.PullRequestClosed {
		t.Fatalf("Close = %+v, %v; want closed in Weaver", d, err)
	}
	if len(fx.store.events) != 1 || fx.store.events[0].Metadata["via"] != "weaver" {
		t.Errorf("events = %+v", fx.store.events)
	}
	if len(fx.pullSync.repoIDs) != 0 {
		t.Errorf("pull syncs = %v, want none for a pull request that is gone", fx.pullSync.repoIDs)
	}
	// The same answer to a reopen or an edit is a refusal: nothing is gone for them.
	pr.State = model.PullRequestClosed
	if _, err := fx.svc.Reopen(ctx, fx.member, "PROJ", fx.repo.ID, pr.Number); keyOf(t, err) != model.SourceRepoErrNotFound {
		t.Errorf("Reopen err = %v, want key %s", err, model.SourceRepoErrNotFound)
	}
	if _, err := fx.svc.Update(ctx, fx.member, "PROJ", fx.repo.ID, pr.Number, UpdatePullRequestInput{Title: strPtr("Other")}); keyOf(t, err) != model.SourceRepoErrNotFound {
		t.Errorf("Update err = %v, want key %s", err, model.SourceRepoErrNotFound)
	}
	if pr.State != model.PullRequestClosed || pr.Title == "Other" {
		t.Errorf("a refused reopen or edit changed the row: %+v", pr)
	}
}

func TestPullRequestService_Reopen_PatchesGitHubFirst(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	fx, pr, gh, atPatch := ghStateFixture(t)
	pr.State = model.PullRequestClosed
	d, err := fx.svc.Reopen(ctx, fx.member, "PROJ", fx.repo.ID, pr.Number)
	if err != nil || d.State != model.PullRequestOpen {
		t.Fatalf("Reopen = %+v, %v", d, err)
	}
	open := "open"
	want := []prGitHubPatch{{number: 348, patch: model.GitHubPullPatch{State: &open}}}
	if !reflect.DeepEqual(gh.patchCalls, want) {
		t.Errorf("patches = %+v, want %+v", gh.patchCalls, want)
	}
	if *atPatch != 0 || fx.store.setStateCalls != 1 {
		t.Errorf("SetState calls at the PATCH = %d, after = %d; want 0 then 1", *atPatch, fx.store.setStateCalls)
	}
	if len(fx.store.events) != 1 || fx.store.events[0].EventType != model.PullRequestEventReopened || fx.store.events[0].Metadata["via"] != "weaver" {
		t.Fatalf("events = %+v", fx.store.events)
	}
}

func TestPullRequestService_Reopen_RefusalsComeBeforeGitHub(t *testing.T) {
	ctx := context.Background()
	t.Run("another open pull request on the branch", func(t *testing.T) {
		fx, pr, gh, _ := ghStateFixture(t)
		pr.State = model.PullRequestClosed
		other := fx.seedOnBranch(2)
		other.HeadBranch = pr.HeadBranch
		_, err := fx.svc.Reopen(ctx, fx.member, "PROJ", fx.repo.ID, pr.Number)
		if keyOf(t, err) != "pull_request_already_open" {
			t.Fatalf("err = %v, want pull_request_already_open", err)
		}
		if len(gh.patchCalls) != 0 {
			t.Errorf("patches = %+v, want none", gh.patchCalls)
		}
	})
	t.Run("GitHub refuses", func(t *testing.T) {
		fx, pr, gh, _ := ghStateFixture(t)
		pr.State = model.PullRequestClosed
		gh.patchErr = &vcsgithub.PullError{Kind: vcs.ErrPullRefused, Message: "head branch was deleted"}
		_, err := fx.svc.Reopen(ctx, fx.member, "PROJ", fx.repo.ID, pr.Number)
		if keyOf(t, err) != "pull_request_github_refused" || pr.State != model.PullRequestClosed || len(fx.store.events) != 0 {
			t.Fatalf("err = %v, state = %s, events = %d; want a refusal that changes nothing", err, pr.State, len(fx.store.events))
		}
	})
	t.Run("a viewer is refused before GitHub", func(t *testing.T) {
		fx, pr, gh, _ := ghStateFixture(t)
		_, err := fx.svc.Close(ctx, fx.roleOf[model.ProjectRoleViewer], "PROJ", fx.repo.ID, pr.Number)
		if !errors.Is(err, model.ErrForbidden) || len(gh.patchCalls) != 0 {
			t.Fatalf("err = %v, patches = %v", err, gh.patchCalls)
		}
	})
}

func TestPullRequestService_Update_PatchesTitleAndBody(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	live := context.Background()
	t.Run("only the changed fields", func(t *testing.T) {
		fx, pr, gh, _ := ghStateFixture(t)
		// pr.Title is "Add the feature" and its description "details".
		d, err := fx.svc.Update(ctx, fx.member, "PROJ", fx.repo.ID, pr.Number,
			UpdatePullRequestInput{Title: strPtr(" New title "), Description: strPtr("details")})
		if err != nil || d.Title != "New title" {
			t.Fatalf("Update = %+v, %v", d, err)
		}
		want := []prGitHubPatch{{number: 348, patch: model.GitHubPullPatch{Title: strPtr("New title")}}}
		if !reflect.DeepEqual(gh.patchCalls, want) {
			t.Errorf("patches = %+v, want only the title", gh.patchCalls)
		}
		d, err = fx.svc.Update(live, fx.member, "PROJ", fx.repo.ID, pr.Number, UpdatePullRequestInput{Description: strPtr("new text")})
		if err != nil || d.Description != "new text" {
			t.Fatalf("Update = %+v, %v", d, err)
		}
		if len(gh.patchCalls) != 2 || !reflect.DeepEqual(gh.patchCalls[1].patch, model.GitHubPullPatch{Body: strPtr("new text")}) {
			t.Errorf("patches = %+v, want the body second", gh.patchCalls)
		}
	})
	t.Run("an unchanged edit sends nothing", func(t *testing.T) {
		fx, pr, gh, _ := ghStateFixture(t)
		if _, err := fx.svc.Update(live, fx.member, "PROJ", fx.repo.ID, pr.Number,
			UpdatePullRequestInput{Title: strPtr(pr.Title), Description: strPtr(pr.Description)}); err != nil {
			t.Fatalf("Update: %v", err)
		}
		if len(gh.patchCalls) != 0 || len(fx.store.events) != 0 {
			t.Errorf("patches = %v, events = %d; want none", gh.patchCalls, len(fx.store.events))
		}
	})
	t.Run("a refusal saves nothing", func(t *testing.T) {
		fx, pr, gh, _ := ghStateFixture(t)
		gh.patchErr = &vcsgithub.PullError{Kind: vcs.ErrPullRefused, Message: "title is too long"}
		_, err := fx.svc.Update(live, fx.member, "PROJ", fx.repo.ID, pr.Number, UpdatePullRequestInput{Title: strPtr("Other")})
		if keyOf(t, err) != "pull_request_github_refused" {
			t.Fatalf("err = %v, want pull_request_github_refused", err)
		}
		if pr.Title != "Add the feature" || len(fx.store.events) != 0 {
			t.Errorf("title = %q, events = %d; want nothing saved", pr.Title, len(fx.store.events))
		}
	})
	t.Run("an unknown outcome saves nothing and asks for a sync", func(t *testing.T) {
		fx, pr, gh, _ := ghStateFixture(t)
		gh.patchErr = errors.New("timeout")
		_, err := fx.svc.Update(live, fx.member, "PROJ", fx.repo.ID, pr.Number, UpdatePullRequestInput{Title: strPtr("Other")})
		if !errors.Is(err, model.ErrUnavailable) || keyOf(t, err) != "pull_request_github_unconfirmed" {
			t.Fatalf("err = %v, want 503 pull_request_github_unconfirmed", err)
		}
		if pr.Title != "Add the feature" || len(fx.store.events) != 0 || len(fx.pullSync.repoIDs) != 1 {
			t.Errorf("title = %q, events = %d, syncs = %d", pr.Title, len(fx.store.events), len(fx.pullSync.repoIDs))
		}
	})
	t.Run("an invalid title never reaches GitHub", func(t *testing.T) {
		fx, pr, gh, _ := ghStateFixture(t)
		if _, err := fx.svc.Update(live, fx.member, "PROJ", fx.repo.ID, pr.Number, UpdatePullRequestInput{Title: strPtr("  ")}); err == nil {
			t.Fatal("a blank title was accepted")
		}
		if len(gh.patchCalls) != 0 {
			t.Errorf("patches = %+v, want none", gh.patchCalls)
		}
	})
}

func TestPullRequestService_StateAndEdit_WithoutAGitHubNumberStayLocal(t *testing.T) {
	ctx := context.Background()
	fx, pr, gh, _ := ghStateFixture(t)
	pr.GitHubNumber = nil
	if _, err := fx.svc.Close(ctx, fx.member, "PROJ", fx.repo.ID, pr.Number); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if _, err := fx.svc.Reopen(ctx, fx.member, "PROJ", fx.repo.ID, pr.Number); err != nil {
		t.Fatalf("Reopen: %v", err)
	}
	if _, err := fx.svc.Update(ctx, fx.member, "PROJ", fx.repo.ID, pr.Number, UpdatePullRequestInput{Title: strPtr("Other")}); err != nil {
		t.Fatalf("Update: %v", err)
	}
	if len(gh.patchCalls) != 0 || len(fx.pullSync.repoIDs) != 0 {
		t.Errorf("patches = %+v, pull syncs = %v; want none", gh.patchCalls, fx.pullSync.repoIDs)
	}
	if pr.State != model.PullRequestOpen || pr.Title != "Other" || len(fx.store.events) != 3 {
		t.Errorf("state = %s, title = %q, events = %d", pr.State, pr.Title, len(fx.store.events))
	}
}

func TestPullRequestService_FailedRecordAfterPatchRequestsPullSync(t *testing.T) {
	ctx := context.Background()
	boom := errors.New("database down")
	t.Run("close", func(t *testing.T) {
		fx, pr, gh, _ := ghStateFixture(t)
		fx.store.stateErr = boom
		_, err := fx.svc.Close(ctx, fx.member, "PROJ", fx.repo.ID, pr.Number)
		if !errors.Is(err, boom) || len(gh.patchCalls) != 1 {
			t.Fatalf("err = %v, patches = %d; want the store's error after one PATCH", err, len(gh.patchCalls))
		}
		if !reflect.DeepEqual(fx.pullSync.repoIDs, [][]uuid.UUID{{fx.repo.ID}}) {
			t.Errorf("pull syncs = %v, want one for the repository", fx.pullSync.repoIDs)
		}
	})
	t.Run("reopen lost the race for the session's open slot", func(t *testing.T) {
		fx, pr, _, _ := ghStateFixture(t)
		pr.State = model.PullRequestClosed
		fx.store.stateErr = model.ErrAlreadyExists
		_, err := fx.svc.Reopen(ctx, fx.member, "PROJ", fx.repo.ID, pr.Number)
		if keyOf(t, err) != "pull_request_already_open" || len(fx.pullSync.repoIDs) != 1 {
			t.Fatalf("err = %v, pull syncs = %d; want pull_request_already_open and one sync", err, len(fx.pullSync.repoIDs))
		}
	})
	t.Run("update", func(t *testing.T) {
		fx, pr, gh, _ := ghStateFixture(t)
		fx.store.updateErr = boom
		_, err := fx.svc.Update(ctx, fx.member, "PROJ", fx.repo.ID, pr.Number, UpdatePullRequestInput{Title: strPtr("Other")})
		if !errors.Is(err, boom) || len(gh.patchCalls) != 1 || len(fx.pullSync.repoIDs) != 1 {
			t.Fatalf("err = %v, patches = %d, pull syncs = %d", err, len(gh.patchCalls), len(fx.pullSync.repoIDs))
		}
	})
	t.Run("without a GitHub number there is nothing to reconcile", func(t *testing.T) {
		fx, pr, _, _ := ghStateFixture(t)
		pr.GitHubNumber = nil
		fx.store.stateErr = boom
		if _, err := fx.svc.Close(ctx, fx.member, "PROJ", fx.repo.ID, pr.Number); !errors.Is(err, boom) || len(fx.pullSync.repoIDs) != 0 {
			t.Fatalf("err = %v, pull syncs = %d", err, len(fx.pullSync.repoIDs))
		}
	})
}
