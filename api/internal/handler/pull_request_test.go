package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/service"
	"github.com/aidan-bailey/weaver/internal/vcs"
	vcsgithub "github.com/aidan-bailey/weaver/internal/vcs/github"
	"github.com/aidan-bailey/weaver/internal/vcs/gitmirror"
)

// prhStore is an in-memory service.PullRequestStore.
type prhStore struct {
	prs      []*model.PullRequest
	listF    model.PullRequestFilter
	listOut  []model.PullRequest
	listMore bool
	items    []model.PullRequestItem
	itemsErr error // Items answers it, so a read of the linked items fails
	events   []*model.PullRequestEvent
}

func (s *prhStore) Create(_ context.Context, pr *model.PullRequest, sessionItemID uuid.UUID, _ *model.PullRequestEvent) error {
	pr.Number = len(s.prs) + 1
	pr.CreatedAt = time.Date(2026, 12, 15, 10, 0, 0, 0, time.FixedZone("x", 3600))
	pr.UpdatedAt = pr.CreatedAt
	cp := *pr
	cp.RepositoryName = "api"
	fullName := "acme/api"
	cp.RepositoryFullName = &fullName
	cp.RepositoryProvider = model.SourceRepoProviderGitHub
	name := "Mia"
	cp.AuthorName = &name
	s.prs = append(s.prs, &cp)
	s.items = []model.PullRequestItem{{WorkItemID: sessionItemID, ItemNumber: 7, DisplayID: "TEST-7", Title: "The item", Status: "open", SessionItem: true}}
	return nil
}

func (s *prhStore) GetByNumber(_ context.Context, repoID uuid.UUID, number int) (*model.PullRequest, error) {
	for _, p := range s.prs {
		if p.RepositoryID == repoID && p.Number == number {
			cp := *p
			return &cp, nil
		}
	}
	return nil, model.ErrNotFound
}

func (s *prhStore) OpenForSession(_ context.Context, id uuid.UUID) (*model.PullRequest, error) {
	for _, p := range s.prs {
		if p.SessionID != nil && *p.SessionID == id && p.State == model.PullRequestOpen {
			cp := *p
			return &cp, nil
		}
	}
	return nil, model.ErrNotFound
}

func (s *prhStore) ListForBranch(_ context.Context, repoID uuid.UUID, branch string) ([]model.PullRequest, error) {
	out := []model.PullRequest{}
	for i := len(s.prs) - 1; i >= 0; i-- {
		if p := s.prs[i]; p.RepositoryID == repoID && p.HeadBranch == branch {
			out = append(out, *p)
		}
	}
	return out, nil
}

func (s *prhStore) List(_ context.Context, f model.PullRequestFilter) ([]model.PullRequest, bool, error) {
	s.listF = f
	return s.listOut, s.listMore, nil
}

func (s *prhStore) find(id uuid.UUID) *model.PullRequest {
	for _, p := range s.prs {
		if p.ID == id {
			return p
		}
	}
	return nil
}

func (s *prhStore) Update(_ context.Context, id uuid.UUID, title, description *string, ev *model.PullRequestEvent) error {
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

func (s *prhStore) SetState(_ context.Context, id uuid.UUID, from, to string, _ *uuid.UUID, ev *model.PullRequestEvent) (bool, error) {
	p := s.find(id)
	if p == nil || p.State != from {
		return false, nil
	}
	p.State = to
	s.events = append(s.events, ev)
	return true, nil
}

// SetMerged merges an open or a closed row, like the repository, at mergedAt
// (the zero time stamps now).
func (s *prhStore) SetMerged(_ context.Context, id uuid.UUID, landedCommit string, mergedAt time.Time, ev *model.PullRequestEvent) (bool, error) {
	p := s.find(id)
	if p == nil || p.State == model.PullRequestMerged {
		return false, nil
	}
	if mergedAt.IsZero() {
		mergedAt = time.Now().UTC()
	}
	p.State, p.LandedCommit, p.MergedAt = model.PullRequestMerged, &landedCommit, &mergedAt
	p.ClosedAt, p.ClosedBy = nil, nil
	s.events = append(s.events, ev)
	return true, nil
}

// ClearGitHubError clears the GitHub error columns, like the repository.
func (s *prhStore) ClearGitHubError(_ context.Context, id uuid.UUID) error {
	p := s.find(id)
	if p == nil {
		return model.ErrNotFound
	}
	p.GitHubErrorKey, p.GitHubErrorDetail, p.GitHubAttempts, p.GitHubNextAttemptAt = nil, "", 0, nil
	return nil
}

func (s *prhStore) Items(context.Context, uuid.UUID) ([]model.PullRequestItem, error) {
	return s.items, s.itemsErr
}

func (s *prhStore) LinkItem(_ context.Context, _, workItemID uuid.UUID, _ *uuid.UUID, ev *model.PullRequestEvent) (bool, error) {
	for _, it := range s.items {
		if it.WorkItemID == workItemID {
			return false, nil
		}
	}
	s.items = append(s.items, model.PullRequestItem{WorkItemID: workItemID, ItemNumber: ev.Metadata["item_number"].(int), DisplayID: "TEST-9"})
	s.events = append(s.events, ev)
	return true, nil
}

func (s *prhStore) UnlinkItem(_ context.Context, _, workItemID uuid.UUID, ev *model.PullRequestEvent) (bool, error) {
	for i, it := range s.items {
		if it.WorkItemID == workItemID && !it.SessionItem {
			s.items = append(s.items[:i:i], s.items[i+1:]...)
			s.events = append(s.events, ev)
			return true, nil
		}
	}
	return false, nil
}

func (s *prhStore) Events(context.Context, uuid.UUID) ([]model.PullRequestEvent, error) {
	out := make([]model.PullRequestEvent, len(s.events))
	for i, ev := range s.events {
		out[i] = *ev
	}
	return out, nil
}

type prhSessions struct {
	rows  map[uuid.UUID]*model.LoomSession
	byKey map[uuid.UUID]uuid.UUID // API key ID -> session ID
}

func (s *prhSessions) ActiveByAPIKey(_ context.Context, keyID uuid.UUID) (*model.LoomSession, error) {
	if row, ok := s.rows[s.byKey[keyID]]; ok && row.EndedAt == nil {
		cp := *row
		return &cp, nil
	}
	return nil, model.ErrNotFound
}

func (s *prhSessions) GetByID(_ context.Context, id uuid.UUID) (*model.LoomSession, error) {
	if row, ok := s.rows[id]; ok {
		cp := *row
		return &cp, nil
	}
	return nil, model.ErrNotFound
}

func (s *prhSessions) ListBranchedForItem(_ context.Context, itemID uuid.UUID) ([]model.LoomSession, error) {
	var out []model.LoomSession
	for _, row := range s.rows {
		if row.WorkItemID == itemID && row.Branch != nil && row.SourceRepositoryID != nil {
			out = append(out, *row)
		}
	}
	return out, nil
}

type prhItems struct{ items []*model.WorkItem }

func (i *prhItems) GetByProjectAndNumber(_ context.Context, projectID uuid.UUID, n int) (*model.WorkItem, error) {
	for _, it := range i.items {
		if it.ProjectID == projectID && it.ItemNumber == n {
			return it, nil
		}
	}
	return nil, model.ErrNotFound
}

func (i *prhItems) GetByID(_ context.Context, id uuid.UUID) (*model.WorkItem, error) {
	for _, it := range i.items {
		if it.ID == id {
			return it, nil
		}
	}
	return nil, model.ErrNotFound
}

type prhRepos struct{ repo *model.SourceRepo }

func (r *prhRepos) GetByID(_ context.Context, id uuid.UUID) (*model.SourceRepo, error) {
	if r.repo != nil && r.repo.ID == id {
		return r.repo, nil
	}
	return nil, model.ErrNotFound
}

type prhAssigned struct{ ok bool }

func (a *prhAssigned) IsAssigned(context.Context, uuid.UUID, uuid.UUID) (bool, error) {
	return a.ok, nil
}

type prhItemEvents struct{ n int }

func (e *prhItemEvents) Create(context.Context, *model.WorkItemEvent) error { e.n++; return nil }

type prhMirrorSync struct{ n int }

func (m *prhMirrorSync) RequestSync(context.Context, uuid.UUID) (bool, error) {
	m.n++
	return true, nil
}

type prhMirror struct {
	refs      map[string]string
	mergeBase string
	resolve   error // answered instead of a ref, when set
}

func (m *prhMirror) Exists(uuid.UUID) bool { return true }

func (m *prhMirror) Resolve(_ context.Context, _ uuid.UUID, ref string) (model.CodeRef, error) {
	if m.resolve != nil {
		return model.CodeRef{}, m.resolve
	}
	if ref == "" {
		ref = "main"
	}
	c, ok := m.refs[ref]
	if !ok {
		return model.CodeRef{}, fmt.Errorf("%w: %s", gitmirror.ErrRefNotFound, ref)
	}
	return model.CodeRef{Name: ref, Commit: c}, nil
}

func (m *prhMirror) MergeBase(context.Context, uuid.UUID, string, string) (string, error) {
	return m.mergeBase, nil
}

const (
	prhHead  = "1111111111111111111111111111111111111111"
	prhBase  = "2222222222222222222222222222222222222222"
	prhMerge = "3333333333333333333333333333333333333333"
	// prhMergeCommit is the merge commit the env's GitHub answers a merge with.
	prhMergeCommit = "4444444444444444444444444444444444444444"
	prhToken       = "enc-token-do-not-leak"
)

// prhCode is a service.PullRequestCode that answers from fn.
type prhCode struct {
	fn func() (*service.RepoCodeCompare, error)
}

func (c *prhCode) Compare(context.Context, *model.AuthInfo, uuid.UUID, string, string) (*service.RepoCodeCompare, error) {
	return c.fn()
}

// prhMover is a service.PullRequestItemMover that records the status it was
// asked for and answers err, or warns.
type prhMover struct {
	statuses []string
	err      error
	warns    []model.WorkItemWarning
}

func (m *prhMover) UpdateWithWarnings(_ context.Context, _ *model.AuthInfo, _ string, _ int, in service.UpdateWorkItemInput) (*model.WorkItem, []model.WorkItemWarning, error) {
	m.statuses = append(m.statuses, *in.Status)
	if m.err != nil {
		return nil, nil, m.err
	}
	return &model.WorkItem{}, m.warns, nil
}

// prhWorkflows is a service.PullRequestItemWorkflows: every item runs on wf,
// or on none while wf is nil.
type prhWorkflows struct{ wf *model.Workflow }

func (w *prhWorkflows) For(context.Context, *model.Project, string) (*model.Workflow, error) {
	if w.wf == nil {
		return nil, model.ErrNotFound
	}
	return w.wf, nil
}

type prhEnv struct {
	mover    *prhMover
	workflow *prhWorkflows
	code     *prhCode
	store    *prhStore
	comments *prhComments
	sessions *prhSessions
	assigned *prhAssigned
	repos    *prhRepos
	mirror   *prhMirror
	members  *mockProjectMemberRepo
	project  *model.Project
	repo     *model.SourceRepo
	item     *model.WorkItem
	other    *model.WorkItem // item 9, not linked by Open
	session  *model.LoomSession
	github   *prhGitHub
	branches *prhBranches
	pullSync *prhPullSync
	router   http.Handler
}

// prhGitHub is the service's GitHub: Get answers pull (or getErr), Merge
// answers mergeSHA (or mergeErr), and each call is counted.
type prhGitHub struct {
	pull     model.GitHubPull
	getErr   error
	mergeSHA string
	mergeErr error
	gets     int
	merges   []string // the commit title of each merge
	patchErr error    // Patch's answer when set
	patches  []model.GitHubPullPatch
}

func (g *prhGitHub) Get(context.Context, *model.SourceRepo, int) (model.GitHubPull, error) {
	g.gets++
	return g.pull, g.getErr
}

func (g *prhGitHub) Merge(_ context.Context, _ *model.SourceRepo, _ int, _, commitTitle string) (string, error) {
	g.merges = append(g.merges, commitTitle)
	if g.mergeErr != nil {
		return "", g.mergeErr
	}
	return g.mergeSHA, nil
}

func (g *prhGitHub) Patch(_ context.Context, _ *model.SourceRepo, _ int, patch model.GitHubPullPatch) (model.GitHubPull, error) {
	g.patches = append(g.patches, patch)
	if g.patchErr != nil {
		return model.GitHubPull{}, g.patchErr
	}
	return g.pull, nil
}

// prhBranches answers relation for every branch, and records the pull
// requests whose send was requested.
type prhBranches struct {
	relation string
	sends    []uuid.UUID
}

func (b *prhBranches) Relation(context.Context, *model.SourceRepo, string) (string, string, error) {
	return b.relation, "", nil
}

func (b *prhBranches) RequestForPullRequest(_ context.Context, _ *model.SourceRepo, pr *model.PullRequest) (*model.RepoSend, error) {
	b.sends = append(b.sends, pr.ID)
	return &model.RepoSend{ID: uuid.New(), Branch: pr.HeadBranch, State: model.RepoSendPending}, nil
}

// prhPullSync counts the pull syncs requested.
type prhPullSync struct{ n int }

func (p *prhPullSync) RequestSync(context.Context, []uuid.UUID, time.Duration) (int64, error) {
	p.n++
	return 1, nil
}

func newPRHEnv(t *testing.T) *prhEnv { return newPRHEnvWith(t, nil) }

// newPRHEnvWith is newPRHEnv with adjust applied to the service's
// dependencies before the service is built.
func newPRHEnvWith(t *testing.T, adjust func(*service.PullRequestDeps)) *prhEnv {
	t.Helper()
	fullName := "acme/api"
	token := prhToken
	branchName := "main"
	branch := "weaver/feature"
	e := &prhEnv{
		store:    &prhStore{},
		comments: &prhComments{},
		assigned: &prhAssigned{ok: true},
		members:  newMockProjectMemberRepo(),
		project:  &model.Project{ID: uuid.New(), Key: "TEST", Name: "Test"},
		repo: &model.SourceRepo{ID: uuid.New(), Name: "api", URL: "https://github.com/acme/api", Provider: model.SourceRepoProviderGitHub,
			FullName: &fullName, TokenEnc: &token, DefaultBranch: &branchName},
		code:     &prhCode{},
		mover:    &prhMover{},
		workflow: &prhWorkflows{},
		mirror:   &prhMirror{refs: map[string]string{"main": prhBase, branch: prhHead}, mergeBase: prhMerge},
		github:   &prhGitHub{pull: model.GitHubPull{Number: 348, State: "open", HeadSHA: prhHead}, mergeSHA: prhMergeCommit},
		branches: &prhBranches{relation: model.SendRelationSame},
		pullSync: &prhPullSync{},
	}
	loomID := int64(42)
	e.item = &model.WorkItem{ID: uuid.New(), ProjectID: e.project.ID, ItemNumber: 7}
	e.other = &model.WorkItem{ID: uuid.New(), ProjectID: e.project.ID, ItemNumber: 9}
	e.session = &model.LoomSession{
		ID: uuid.New(), WorkItemID: e.item.ID, SourceRepositoryID: &e.repo.ID, Branch: &branch,
		LoomSessionID: &loomID, Title: "Agent session", Status: "running", CreatedAt: time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC),
	}
	e.sessions = &prhSessions{rows: map[uuid.UUID]*model.LoomSession{e.session.ID: e.session}, byKey: map[uuid.UUID]uuid.UUID{}}
	e.repos = &prhRepos{repo: e.repo}
	projects := newMockProjectRepo()
	if err := projects.Create(context.Background(), e.project); err != nil {
		t.Fatal(err)
	}
	deps := service.PullRequestDeps{
		PullRequests: e.store, Comments: e.comments, Sessions: e.sessions, Projects: projects, Members: e.members,
		Items: &prhItems{items: []*model.WorkItem{e.item, e.other}}, Repos: e.repos, ProjectRepos: e.assigned,
		ItemEvents: &prhItemEvents{}, MirrorSync: &prhMirrorSync{}, Mirror: e.mirror, Code: e.code,
		BaseURL:   "https://w.example",
		ItemMover: e.mover, ItemWorkflows: e.workflow,
		GitHub: e.github, Branches: e.branches, PullSync: e.pullSync,
	}
	if adjust != nil {
		adjust(&deps)
	}
	h := NewPullRequestHandler(service.NewPullRequestService(deps))
	r := chi.NewRouter()
	r.Post("/api/v1/user/"+PathAgentPullRequest, h.OpenForAgentSession)
	r.Route("/api/v1/{namespace}/projects/{projectKey}", func(r chi.Router) {
		r.Route("/"+PathPullRequests, func(r chi.Router) {
			r.Get("/", h.List)
			r.Post("/", h.Open)
			r.Route("/{repoId}/{number}", func(r chi.Router) {
				r.Get("/", h.Get)
				r.Patch("/", h.Update)
				r.Post("/close", h.Close)
				r.Post("/reopen", h.Reopen)
				r.Post("/merge", h.Merge)
				r.Post("/github/retry", h.RetryGitHub)
				r.Get("/events", h.Events)
				r.Get("/comments", h.ListComments)
				r.Post("/comments", h.CreateComment)
				r.Patch("/comments/{commentId}", h.UpdateComment)
				r.Delete("/comments/{commentId}", h.DeleteComment)
				r.Get("/compare", h.Compare)
				r.Post("/items", h.LinkItem)
				r.Delete("/items/{itemNumber}", h.UnlinkItem)
			})
		})
		r.Route("/"+PathItems+"/{itemNumber}", func(r chi.Router) {
			r.Get("/"+PathPullRequests, h.ListForItem)
			r.Get("/"+PathPullRequests+"/sessions", h.OpenableSessions)
		})
	})
	e.router = r
	return e
}

func (e *prhEnv) user(role string) *model.AuthInfo {
	info := &model.AuthInfo{UserID: uuid.New(), Email: "u@test.com", GlobalRole: model.RoleUser}
	if role != "" {
		_ = e.members.Add(context.Background(), &model.ProjectMember{ID: uuid.New(), ProjectID: e.project.ID, UserID: info.UserID, Role: role})
	}
	return info
}

// prhProjectRoute is the project route the env's request helpers post under.
const prhProjectRoute = "/api/v1/acme/projects/TEST"

func (e *prhEnv) do(method, path string, body any, info *model.AuthInfo) *httptest.ResponseRecorder {
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			panic(err)
		}
	}
	req := httptest.NewRequest(method, prhProjectRoute+path, &buf)
	if info != nil {
		req = req.WithContext(model.ContextWithAuthInfo(req.Context(), info))
	}
	w := httptest.NewRecorder()
	e.router.ServeHTTP(w, req)
	return w
}

// agentKey is a member's API key info for e.session, as the bot of a running
// agent session authenticates.
func (e *prhEnv) agentKey() *model.AuthInfo {
	info := e.user(model.ProjectRoleMember)
	info.KeyType, info.KeyID = model.KeyTypeUser, uuid.New()
	e.sessions.byKey[info.KeyID] = e.session.ID
	return info
}

// doAgent posts body to the agent pull request route as info.
func (e *prhEnv) doAgent(rawBody string, info *model.AuthInfo) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/v1/user/"+PathAgentPullRequest, strings.NewReader(rawBody))
	if info != nil {
		req = req.WithContext(model.ContextWithAuthInfo(req.Context(), info))
	}
	w := httptest.NewRecorder()
	e.router.ServeHTTP(w, req)
	return w
}

func (e *prhEnv) openBody(mut func(m map[string]any)) map[string]any {
	m := map[string]any{"session_id": e.session.ID.String(), "title": "Add the feature", "description": "details"}
	if mut != nil {
		mut(m)
	}
	return m
}

func TestPullRequestHandler_Open_201(t *testing.T) {
	e := newPRHEnv(t)
	w := e.do(http.MethodPost, "/pull-requests", e.openBody(nil), e.user(model.ProjectRoleMember))
	if w.Code != http.StatusCreated {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), prhToken) {
		t.Error("the response carries the repository's access token")
	}
	if e.pullSync.n != 1 {
		t.Errorf("pull syncs = %d, want 1: an open asks for one at once", e.pullSync.n)
	}
	data := decodeMap(t, w)["data"].(map[string]any)
	if data["number"] != float64(1) || data["state"] != "open" || data["title"] != "Add the feature" || data["description"] != "details" {
		t.Errorf("data = %v", data)
	}
	repo := data["repository"].(map[string]any)
	if repo["name"] != "api" || repo["full_name"] != "acme/api" || repo["id"] != e.repo.ID.String() {
		t.Errorf("repository = %v", repo)
	}
	items := data["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["session_item"] != true || items[0].(map[string]any)["display_id"] != "TEST-7" {
		t.Errorf("items = %v", items)
	}
	author := data["author"].(map[string]any)
	if author["display_name"] != "Mia" {
		t.Errorf("author = %v", author)
	}
	if data["head_branch"] != "weaver/feature" || data["base_branch"] != "main" || data["head_commit"] != prhHead || data["merge_base"] != prhMerge {
		t.Errorf("branches/commits = %v", data)
	}
	if got := data["created_at"]; got != "2026-12-15T09:00:00Z" {
		t.Errorf("created_at = %v, want UTC", got)
	}
}

func TestPullRequestHandler_Open_ErrorKeys(t *testing.T) {
	tests := []struct {
		name       string
		mutate     func(e *prhEnv, body map[string]any)
		wantStatus int
		wantKey    string
	}{
		{"no branch", func(e *prhEnv, _ map[string]any) { e.session.Branch = nil }, 409, "pull_request_no_branch"},
		{"no repository", func(e *prhEnv, _ map[string]any) { e.session.SourceRepositoryID = nil }, 409, "pull_request_no_repository"},
		{"deleted repository", func(e *prhEnv, _ map[string]any) { e.repos.repo = nil }, 409, "pull_request_no_repository"},
		{"unassigned repository", func(e *prhEnv, _ map[string]any) { e.assigned.ok = false }, 409, "pull_request_no_repository"},
		{"already open", func(e *prhEnv, _ map[string]any) {
			e.store.prs = append(e.store.prs, &model.PullRequest{SessionID: &e.session.ID, State: model.PullRequestOpen})
		}, 409, "pull_request_already_open"},
		{"on base", func(e *prhEnv, _ map[string]any) { e.mirror.mergeBase = prhHead }, 409, "pull_request_already_on_base"},
		{"base unknown", func(e *prhEnv, _ map[string]any) { e.mirror.refs = map[string]string{}; e.repo.DefaultBranch = nil }, 409, "pull_request_base_unknown"},
		{"blank title", func(_ *prhEnv, b map[string]any) { b["title"] = "  " }, 400, "pull_request_title_required"},
		{"title too long", func(_ *prhEnv, b map[string]any) { b["title"] = strings.Repeat("t", 501) }, 400, "pull_request_title_too_long"},
		{"description too long", func(_ *prhEnv, b map[string]any) { b["description"] = strings.Repeat("d", 100_001) }, 400, "pull_request_description_too_long"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newPRHEnv(t)
			body := e.openBody(nil)
			tt.mutate(e, body)
			w := e.do(http.MethodPost, "/pull-requests", body, e.user(model.ProjectRoleMember))
			if w.Code != tt.wantStatus {
				t.Fatalf("status %d, want %d: %s", w.Code, tt.wantStatus, w.Body.String())
			}
			errObj := decodeMap(t, w)["error"].(map[string]any)
			if errObj["error_key"] != tt.wantKey {
				t.Errorf("error_key = %v, want %s", errObj["error_key"], tt.wantKey)
			}
		})
	}
}

// The Open dialog's request for a session whose branch's open pull request
// another session holds (a continuing start moved it there) is the keyed 409
// naming that pull request, and stores nothing: one open pull request per
// repository and branch.
func TestPullRequestHandler_Open_BranchAlreadyOpenIs409(t *testing.T) {
	e := newPRHEnv(t)
	holder := uuid.New()
	e.store.prs = append(e.store.prs, &model.PullRequest{ID: uuid.New(), RepositoryID: e.repo.ID, Number: 5,
		SessionID: &holder, HeadBranch: *e.session.Branch, State: model.PullRequestOpen})
	w := e.do(http.MethodPost, "/pull-requests", e.openBody(nil), e.user(model.ProjectRoleMember))
	if w.Code != http.StatusConflict {
		t.Fatalf("status %d, want 409: %s", w.Code, w.Body.String())
	}
	errObj := decodeMap(t, w)["error"].(map[string]any)
	if errObj["error_key"] != "pull_request_already_open" {
		t.Errorf("error_key = %v, want pull_request_already_open", errObj["error_key"])
	}
	if params, _ := errObj["params"].(map[string]any); params["number"] != "5" {
		t.Errorf("params = %v, want number=5", errObj["params"])
	}
	if len(e.store.prs) != 1 {
		t.Errorf("%d pull requests stored, want the one seeded", len(e.store.prs))
	}
}

func TestPullRequestHandler_Open_MirrorBusyIs503(t *testing.T) {
	e := newPRHEnv(t)
	e.mirror.resolve = gitmirror.ErrBusy
	w := e.do(http.MethodPost, "/pull-requests", e.openBody(nil), e.user(model.ProjectRoleMember))
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("status %d, want 503: %s", w.Code, w.Body.String())
	}
	if k := decodeMap(t, w)["error"].(map[string]any)["error_key"]; k != "mirror_busy" {
		t.Errorf("error_key = %v, want mirror_busy", k)
	}
	if len(e.store.prs) != 0 {
		t.Error("a pull request was stored")
	}
}

func TestPullRequestHandler_Open_AlreadyOnBaseNamesBase(t *testing.T) {
	e := newPRHEnv(t)
	e.mirror.mergeBase = prhHead
	w := e.do(http.MethodPost, "/pull-requests", e.openBody(nil), e.user(model.ProjectRoleMember))
	errObj := decodeMap(t, w)["error"].(map[string]any)
	if params, _ := errObj["params"].(map[string]any); params["base"] != "main" {
		t.Errorf("params = %v, want base=main", errObj["params"])
	}
}

func TestPullRequestHandler_Open_BadRequests(t *testing.T) {
	e := newPRHEnv(t)
	member := e.user(model.ProjectRoleMember)
	if w := e.do(http.MethodPost, "/pull-requests", e.openBody(func(m map[string]any) { m["session_id"] = "nope" }), member); w.Code != http.StatusBadRequest {
		t.Errorf("bad session_id: status %d", w.Code)
	}
	req := httptest.NewRequest(http.MethodPost, prhProjectRoute+"/pull-requests", strings.NewReader("{"))
	req = req.WithContext(model.ContextWithAuthInfo(req.Context(), member))
	w := httptest.NewRecorder()
	e.router.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Errorf("bad body: status %d", w.Code)
	}
	if w := e.do(http.MethodPost, "/pull-requests", e.openBody(func(m map[string]any) { m["session_id"] = uuid.NewString() }), member); w.Code != http.StatusNotFound {
		t.Errorf("unknown session: status %d", w.Code)
	}
	if w := e.do(http.MethodPost, "/pull-requests", e.openBody(nil), nil); w.Code != http.StatusUnauthorized {
		t.Errorf("no auth: status %d", w.Code)
	}
}

func TestPullRequestHandler_Get_And_List(t *testing.T) {
	e := newPRHEnv(t)
	viewer := e.user(model.ProjectRoleViewer)
	e.session.HeadCommit = prhPtr(prhBase)
	if w := e.do(http.MethodPost, "/pull-requests", e.openBody(nil), e.user(model.ProjectRoleMember)); w.Code != http.StatusCreated {
		t.Fatalf("open: %d %s", w.Code, w.Body.String())
	}

	w := e.do(http.MethodGet, "/pull-requests/"+e.repo.ID.String()+"/1", nil, viewer)
	if w.Code != http.StatusOK {
		t.Fatalf("get: %d %s", w.Code, w.Body.String())
	}
	data := decodeMap(t, w)["data"].(map[string]any)
	session := data["session"].(map[string]any)
	if session["id"] != e.session.ID.String() || session["head"] != prhBase || session["status"] != "running" || session["title"] != "Agent session" {
		t.Errorf("session = %v", session)
	}

	// A list row has comment_count and no description, items or session.
	e.store.listOut = []model.PullRequest{{
		ID: uuid.New(), RepositoryID: e.repo.ID, RepositoryName: "api", Number: 1, State: "open", Title: "Row", CommentCount: 3,
		CreatedAt: time.Now(), UpdatedAt: time.Now(),
	}}
	e.store.listMore = true
	w = e.do(http.MethodGet, "/pull-requests?state=all&repository="+e.repo.ID.String()+"&limit=5", nil, viewer)
	if w.Code != http.StatusOK {
		t.Fatalf("list: %d %s", w.Code, w.Body.String())
	}
	body := decodeMap(t, w)
	rows := body["data"].([]any)
	row := rows[0].(map[string]any)
	if row["comment_count"] != float64(3) || row["title"] != "Row" {
		t.Errorf("row = %v", row)
	}
	for _, k := range []string{"description", "session", "items"} {
		if _, ok := row[k]; ok {
			t.Errorf("a list row carries %q", k)
		}
	}
	meta := body["meta"].(map[string]any)
	if meta["has_more"] != true || meta["cursor"] != e.store.listOut[0].ID.String() {
		t.Errorf("meta = %v", meta)
	}
	f := e.store.listF
	if f.State != "" || f.RepositoryID == nil || *f.RepositoryID != e.repo.ID || f.Limit != 5 || f.ProjectID != e.project.ID {
		t.Errorf("filter = %+v", f)
	}

	// The default lists the open ones.
	e.do(http.MethodGet, "/pull-requests", nil, viewer)
	if e.store.listF.State != model.PullRequestOpen {
		t.Errorf("default state = %q, want open", e.store.listF.State)
	}

	for _, tt := range []struct {
		name, path string
		want       int
	}{
		{"bad repository id", "/pull-requests/nope/1", http.StatusBadRequest},
		{"number zero", "/pull-requests/" + e.repo.ID.String() + "/0", http.StatusBadRequest},
		{"number not numeric", "/pull-requests/" + e.repo.ID.String() + "/x", http.StatusBadRequest},
		{"number past int32", "/pull-requests/" + e.repo.ID.String() + "/2147483648", http.StatusBadRequest},
		{"unknown number", "/pull-requests/" + e.repo.ID.String() + "/99", http.StatusNotFound},
		{"unknown repository", "/pull-requests/" + uuid.NewString() + "/1", http.StatusNotFound},
		{"bad state", "/pull-requests?state=bogus", http.StatusBadRequest},
		{"bad repository filter", "/pull-requests?repository=nope", http.StatusBadRequest},
		{"bad cursor", "/pull-requests?cursor=nope", http.StatusBadRequest},
		{"bad limit", "/pull-requests?limit=0", http.StatusBadRequest},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if w := e.do(http.MethodGet, tt.path, nil, viewer); w.Code != tt.want {
				t.Errorf("status %d, want %d: %s", w.Code, tt.want, w.Body.String())
			}
		})
	}
	w = e.do(http.MethodGet, "/pull-requests?state=bogus", nil, viewer)
	if k := decodeMap(t, w)["error"].(map[string]any)["error_key"]; k != "invalid_pull_request_state" {
		t.Errorf("error_key = %v", k)
	}
}

func TestPullRequestHandler_Get_OtherProjectIs404(t *testing.T) {
	e := newPRHEnv(t)
	e.store.prs = []*model.PullRequest{{ID: uuid.New(), RepositoryID: e.repo.ID, Number: 1, ProjectID: uuid.New()}}
	w := e.do(http.MethodGet, "/pull-requests/"+e.repo.ID.String()+"/1", nil, e.user(model.ProjectRoleOwner))
	if w.Code != http.StatusNotFound {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	if msg := decodeMap(t, w)["error"].(map[string]any)["message"]; msg != "not found" {
		t.Errorf("message = %v", msg)
	}
}

func TestPullRequestHandler_Roles(t *testing.T) {
	e := newPRHEnv(t)
	if w := e.do(http.MethodPost, "/pull-requests", e.openBody(nil), e.user(model.ProjectRoleViewer)); w.Code != http.StatusForbidden {
		t.Errorf("viewer open: status %d, want 403", w.Code)
	}
	if w := e.do(http.MethodGet, "/pull-requests/"+e.repo.ID.String()+"/1", nil, e.user("")); w.Code != http.StatusNotFound {
		t.Errorf("non-member get: status %d, want 404", w.Code)
	}
	if w := e.do(http.MethodGet, "/pull-requests", nil, e.user(model.ProjectRoleCustomer)); w.Code != http.StatusNotFound {
		t.Errorf("customer list: status %d, want 404", w.Code)
	}
	sys := &model.AuthInfo{UserID: uuid.New(), KeyType: model.KeyTypeSystem, GlobalRole: model.RoleAdmin}
	if w := e.do(http.MethodGet, "/pull-requests", nil, sys); w.Code != http.StatusForbidden {
		t.Errorf("system key list: status %d, want 403", w.Code)
	}
	admin := &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleAdmin}
	if w := e.do(http.MethodPost, "/pull-requests", e.openBody(nil), admin); w.Code != http.StatusCreated {
		t.Errorf("global admin open: status %d, want 201: %s", w.Code, w.Body.String())
	}
}

func TestPullRequestHandler_ItemRoutes(t *testing.T) {
	e := newPRHEnv(t)
	member := e.user(model.ProjectRoleMember)
	if w := e.do(http.MethodPost, "/pull-requests", e.openBody(nil), member); w.Code != http.StatusCreated {
		t.Fatalf("open: %d %s", w.Code, w.Body.String())
	}
	e.store.listOut = []model.PullRequest{{
		ID: uuid.New(), RepositoryID: e.repo.ID, RepositoryName: "api", Number: 1, State: "open", Title: "Linked", CommentCount: 1,
		CreatedAt: time.Now(), UpdatedAt: time.Now(),
	}}

	w := e.do(http.MethodGet, "/items/7/pull-requests", nil, e.user(model.ProjectRoleViewer))
	if w.Code != http.StatusOK {
		t.Fatalf("list for item: %d %s", w.Code, w.Body.String())
	}
	rows := decodeMap(t, w)["data"].([]any)
	if len(rows) != 1 || rows[0].(map[string]any)["title"] != "Linked" {
		t.Errorf("rows = %v", rows)
	}
	if e.store.listF.WorkItemID == nil || *e.store.listF.WorkItemID != e.item.ID {
		t.Errorf("filter = %+v", e.store.listF)
	}

	w = e.do(http.MethodGet, "/items/7/pull-requests/sessions", nil, e.user(model.ProjectRoleViewer))
	if w.Code != http.StatusOK {
		t.Fatalf("sessions: %d %s", w.Code, w.Body.String())
	}
	sessions := decodeMap(t, w)["data"].([]any)
	if len(sessions) != 1 {
		t.Fatalf("sessions = %v", sessions)
	}
	s := sessions[0].(map[string]any)
	repo := s["repository"].(map[string]any)
	open := s["open_pull_request"].(map[string]any)
	if s["id"] != e.session.ID.String() || s["branch"] != "weaver/feature" || s["title"] != "Agent session" ||
		repo["id"] != e.repo.ID.String() || repo["name"] != "api" ||
		open["repository_id"] != e.repo.ID.String() || open["number"] != float64(1) || s["ended_at"] != nil ||
		s["created_at"] != "2026-12-14T09:00:00Z" {
		t.Errorf("session = %v", s)
	}
	if strings.Contains(w.Body.String(), prhToken) {
		t.Error("the response carries the repository's access token")
	}

	for _, tt := range []struct {
		path string
		want int
	}{
		{"/items/999/pull-requests", http.StatusNotFound},
		{"/items/999/pull-requests/sessions", http.StatusNotFound},
		{"/items/x/pull-requests", http.StatusBadRequest},
		{"/items/x/pull-requests/sessions", http.StatusBadRequest},
	} {
		if w := e.do(http.MethodGet, tt.path, nil, member); w.Code != tt.want {
			t.Errorf("GET %s: status %d, want %d", tt.path, w.Code, tt.want)
		}
	}
	if w := e.do(http.MethodGet, "/items/7/pull-requests", nil, e.user("")); w.Code != http.StatusNotFound {
		t.Errorf("non-member: status %d, want 404", w.Code)
	}
}

func TestPullRequestHandler_OpenableSessions_NoOpenPullRequestIsNull(t *testing.T) {
	e := newPRHEnv(t)
	w := e.do(http.MethodGet, "/items/7/pull-requests/sessions", nil, e.user(model.ProjectRoleMember))
	s := decodeMap(t, w)["data"].([]any)[0].(map[string]any)
	if v, ok := s["open_pull_request"]; !ok || v != nil {
		t.Errorf("open_pull_request = %v (present %v), want null", v, ok)
	}
}

func TestHandlePullRequestError(t *testing.T) {
	tests := []struct {
		name       string
		err        error
		wantStatus int
		wantKey    string
		wantRetry  string
	}{
		{"unkeyed not found", fmt.Errorf("loading: %w", model.ErrNotFound), 404, "", ""},
		{"keyed not found", model.NewKeyedError(model.ErrNotFound, "pull_request_commits_gone", "gone", nil), 404, "pull_request_commits_gone", ""},
		{"forbidden", model.ErrForbidden, 403, "", ""},
		{"validation", model.NewKeyedError(model.ErrValidation, "k", "m", nil), 400, "k", ""},
		{"conflict", model.NewKeyedError(model.ErrConflict, "pull_request_merged", "m", nil), 409, "pull_request_merged", ""},
		{"already exists", model.ErrAlreadyExists, 409, "", ""},
		{"unavailable", model.NewKeyedError(model.ErrUnavailable, "mirror_busy", "busy", nil), 503, "mirror_busy", "10"},
		{"other", fmt.Errorf("boom"), 500, "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			handlePullRequestError(w, httptest.NewRequest(http.MethodGet, "/", nil), tt.err, "msg")
			if w.Code != tt.wantStatus {
				t.Fatalf("status %d, want %d", w.Code, tt.wantStatus)
			}
			errObj := decodeMap(t, w)["error"].(map[string]any)
			if key, _ := errObj["error_key"].(string); key != tt.wantKey {
				t.Errorf("error_key = %q, want %q", key, tt.wantKey)
			}
			if got := w.Header().Get("Retry-After"); got != tt.wantRetry {
				t.Errorf("Retry-After = %q, want %q", got, tt.wantRetry)
			}
			if tt.wantStatus == 500 && strings.Contains(w.Body.String(), "boom") {
				t.Error("a 500 leaks the error text")
			}
		})
	}
}

func prhPtr[T any](v T) *T { return &v }

// openedPullRequest opens the env's pull request as a member and returns the
// path of its routes.
func (e *prhEnv) openedPullRequest(t *testing.T) string {
	t.Helper()
	if w := e.do(http.MethodPost, "/pull-requests", e.openBody(nil), e.user(model.ProjectRoleMember)); w.Code != http.StatusCreated {
		t.Fatalf("open: %d %s", w.Code, w.Body.String())
	}
	// The open asked for a pull sync; count from zero what the test does next.
	e.pullSync.n = 0
	return "/pull-requests/" + e.repo.ID.String() + "/1"
}

func TestPullRequestHandler_Update(t *testing.T) {
	e := newPRHEnv(t)
	path := e.openedPullRequest(t)
	member := e.user(model.ProjectRoleMember)

	w := e.do(http.MethodPatch, path, map[string]any{"title": "Renamed", "description": "new text"}, member)
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	data := decodeMap(t, w)["data"].(map[string]any)
	if data["title"] != "Renamed" || data["description"] != "new text" {
		t.Errorf("data = %v", data)
	}
	if len(e.store.events) != 1 || e.store.events[0].EventType != model.PullRequestEventEdited {
		t.Errorf("events = %+v", e.store.events)
	}

	// An empty object changes nothing and still answers the pull request.
	if w := e.do(http.MethodPatch, path, map[string]any{}, member); w.Code != http.StatusOK || len(e.store.events) != 1 {
		t.Errorf("empty patch: status %d, events %d", w.Code, len(e.store.events))
	}
	w = e.do(http.MethodPatch, path, map[string]any{"title": " "}, member)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("blank title: status %d", w.Code)
	}
	if k := decodeMap(t, w)["error"].(map[string]any)["error_key"]; k != "pull_request_title_required" {
		t.Errorf("error_key = %v", k)
	}
	req := httptest.NewRequest(http.MethodPatch, prhProjectRoute+path, strings.NewReader("{"))
	req = req.WithContext(model.ContextWithAuthInfo(req.Context(), member))
	rec := httptest.NewRecorder()
	e.router.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("bad body: status %d", rec.Code)
	}
}

func TestPullRequestHandler_CloseReopen(t *testing.T) {
	e := newPRHEnv(t)
	path := e.openedPullRequest(t)
	member := e.user(model.ProjectRoleMember)

	for _, step := range []struct{ route, state string }{
		{"/close", "closed"}, {"/close", "closed"}, {"/reopen", "open"}, {"/reopen", "open"},
	} {
		w := e.do(http.MethodPost, path+step.route, nil, member)
		if w.Code != http.StatusOK {
			t.Fatalf("POST %s: status %d: %s", step.route, w.Code, w.Body.String())
		}
		if got := decodeMap(t, w)["data"].(map[string]any)["state"]; got != step.state {
			t.Errorf("POST %s: state = %v, want %s", step.route, got, step.state)
		}
	}
	if len(e.store.events) != 2 {
		t.Errorf("events = %d, want 2 (the repeats record nothing)", len(e.store.events))
	}

	e.store.prs[0].State = model.PullRequestMerged
	for _, route := range []string{"/close", "/reopen"} {
		w := e.do(http.MethodPost, path+route, nil, member)
		if w.Code != http.StatusConflict {
			t.Fatalf("merged %s: status %d", route, w.Code)
		}
		if k := decodeMap(t, w)["error"].(map[string]any)["error_key"]; k != "pull_request_merged" {
			t.Errorf("merged %s: error_key = %v", route, k)
		}
	}
}

// onGitHub gives the env's one opened pull request GitHub's number 348, as the
// worker does once GitHub has created it.
func (e *prhEnv) onGitHub() {
	number := 348
	e.store.prs[0].GitHubNumber = &number
}

func TestPullRequestHandler_Close_GitHubRefused(t *testing.T) {
	e := newPRHEnv(t)
	path := e.openedPullRequest(t)
	e.onGitHub()
	e.github.patchErr = &vcsgithub.PullError{Kind: vcs.ErrPullRefused, Message: "Validation Failed"}
	w := e.do(http.MethodPost, path+"/close", nil, e.user(model.ProjectRoleMember))
	if w.Code != http.StatusConflict {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	errObj := decodeMap(t, w)["error"].(map[string]any)
	if errObj["error_key"] != "pull_request_github_refused" {
		t.Errorf("error = %v, want key pull_request_github_refused", errObj)
	}
	if !strings.Contains(w.Body.String(), "Validation Failed") {
		t.Errorf("body %s lacks GitHub's message", w.Body.String())
	}
	if e.store.prs[0].State != model.PullRequestOpen || len(e.store.events) != 0 {
		t.Errorf("state = %s, events = %d; want nothing changed", e.store.prs[0].State, len(e.store.events))
	}
}

func TestPullRequestHandler_Close_Unconfirmed(t *testing.T) {
	e := newPRHEnv(t)
	path := e.openedPullRequest(t)
	e.onGitHub()
	e.github.patchErr = errors.New("connection reset")
	w := e.do(http.MethodPost, path+"/close", nil, e.user(model.ProjectRoleMember))
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	if k := decodeMap(t, w)["error"].(map[string]any)["error_key"]; k != "pull_request_github_unconfirmed" {
		t.Errorf("error_key = %v, want pull_request_github_unconfirmed", k)
	}
	if e.store.prs[0].State != model.PullRequestOpen || e.pullSync.n != 1 {
		t.Errorf("state = %s, pull syncs = %d; want open and one sync", e.store.prs[0].State, e.pullSync.n)
	}
	// GitHub answers again: the same press goes through, patching state closed.
	e.github.patchErr = nil
	if w := e.do(http.MethodPost, path+"/close", nil, e.user(model.ProjectRoleMember)); w.Code != http.StatusOK {
		t.Fatalf("retry status %d: %s", w.Code, w.Body.String())
	}
	if len(e.github.patches) != 2 || e.github.patches[1].State == nil || *e.github.patches[1].State != "closed" {
		t.Errorf("patches = %+v", e.github.patches)
	}
}

func TestPullRequestHandler_Items(t *testing.T) {
	e := newPRHEnv(t)
	path := e.openedPullRequest(t)
	member := e.user(model.ProjectRoleMember)

	w := e.do(http.MethodPost, path+"/items", map[string]any{"item_number": 9}, member)
	if w.Code != http.StatusCreated {
		t.Fatalf("link: status %d: %s", w.Code, w.Body.String())
	}
	items := decodeMap(t, w)["data"].(map[string]any)["items"].([]any)
	if len(items) != 2 {
		t.Errorf("items = %v, want the session item and item 9", items)
	}
	if w := e.do(http.MethodPost, path+"/items", map[string]any{"item_number": 9}, member); w.Code != http.StatusOK {
		t.Errorf("link again: status %d, want 200", w.Code)
	}
	if w := e.do(http.MethodPost, path+"/items", map[string]any{"item_number": 99}, member); w.Code != http.StatusNotFound {
		t.Errorf("unknown item: status %d, want 404", w.Code)
	}
	for _, body := range []map[string]any{{}, {"item_number": 0}, {"item_number": "x"}} {
		if w := e.do(http.MethodPost, path+"/items", body, member); w.Code != http.StatusBadRequest {
			t.Errorf("body %v: status %d, want 400", body, w.Code)
		}
	}

	if w := e.do(http.MethodDelete, path+"/items/9", nil, member); w.Code != http.StatusNoContent {
		t.Fatalf("unlink: status %d: %s", w.Code, w.Body.String())
	}
	if w := e.do(http.MethodDelete, path+"/items/9", nil, member); w.Code != http.StatusNotFound {
		t.Errorf("unlink again: status %d, want 404", w.Code)
	}
	w = e.do(http.MethodDelete, path+"/items/7", nil, member)
	if w.Code != http.StatusConflict {
		t.Fatalf("unlink the session item: status %d", w.Code)
	}
	if k := decodeMap(t, w)["error"].(map[string]any)["error_key"]; k != "pull_request_session_item" {
		t.Errorf("error_key = %v", k)
	}
	if w := e.do(http.MethodDelete, path+"/items/x", nil, member); w.Code != http.StatusBadRequest {
		t.Errorf("bad item number: status %d, want 400", w.Code)
	}
}

// A link that is stored is answered as one even when the read after it
// fails: telling the caller it failed makes a retry answer "already linked".
func TestPullRequestHandler_LinkItem_FailedReReadStillAnswersTheLink(t *testing.T) {
	e := newPRHEnv(t)
	path := e.openedPullRequest(t)
	member := e.user(model.ProjectRoleMember)
	e.store.itemsErr = errors.New("items read failed")

	w := e.do(http.MethodPost, path+"/items", map[string]any{"item_number": 9}, member)
	if w.Code != http.StatusCreated {
		t.Fatalf("link: status %d, want 201: %s", w.Code, w.Body.String())
	}
	data := decodeMap(t, w)["data"].(map[string]any)
	if data["number"] != float64(1) || data["state"] != model.PullRequestOpen {
		t.Errorf("number/state = %v / %v, want the pull request held before the link", data["number"], data["state"])
	}
	if _, ok := data["items"].([]any); !ok {
		t.Errorf("items = %v, want a list", data["items"])
	}
	if len(e.store.items) != 2 {
		t.Errorf("stored items = %d, want the session item and item 9", len(e.store.items))
	}

	if w := e.do(http.MethodPost, path+"/items", map[string]any{"item_number": 9}, member); w.Code != http.StatusOK {
		t.Errorf("link again: status %d, want 200: %s", w.Code, w.Body.String())
	}
}

// The comment and description limits count characters, as their messages say:
// text in 3-byte characters fits at the limit instead of at a third of it.
func TestPullRequestHandler_LimitsCountCharacters(t *testing.T) {
	atLimit := strings.Repeat("漢", model.MaxWorkItemDescriptionLen)
	t.Run("comment", func(t *testing.T) {
		e := newPRHEnv(t)
		path := e.openedPullRequest(t)
		member := e.user(model.ProjectRoleMember)
		if w := e.do(http.MethodPost, path+"/comments", map[string]any{"body": atLimit}, member); w.Code != http.StatusCreated {
			t.Errorf("exactly the limit: status %d, want 201: %.200s", w.Code, w.Body.String())
		}
		w := e.do(http.MethodPost, path+"/comments", map[string]any{"body": atLimit + "漢"}, member)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("one character over: status %d, want 400: %.200s", w.Code, w.Body.String())
		}
		if k := decodeMap(t, w)["error"].(map[string]any)["error_key"]; k != "pull_request_comment_too_long" {
			t.Errorf("error_key = %v", k)
		}
	})
	t.Run("description on open", func(t *testing.T) {
		e := newPRHEnv(t)
		body := e.openBody(func(m map[string]any) { m["description"] = atLimit + "漢" })
		w := e.do(http.MethodPost, "/pull-requests", body, e.user(model.ProjectRoleMember))
		if w.Code != http.StatusBadRequest {
			t.Fatalf("one character over: status %d, want 400: %.200s", w.Code, w.Body.String())
		}
		if k := decodeMap(t, w)["error"].(map[string]any)["error_key"]; k != "pull_request_description_too_long" {
			t.Errorf("error_key = %v", k)
		}
		e = newPRHEnv(t)
		body = e.openBody(func(m map[string]any) { m["description"] = atLimit })
		if w := e.do(http.MethodPost, "/pull-requests", body, e.user(model.ProjectRoleMember)); w.Code != http.StatusCreated {
			t.Errorf("exactly the limit: status %d, want 201: %.200s", w.Code, w.Body.String())
		}
	})
}

func TestPullRequestHandler_Events(t *testing.T) {
	e := newPRHEnv(t)
	path := e.openedPullRequest(t)
	member := e.user(model.ProjectRoleMember)
	actor := uuid.New()
	name := "Mia"
	t0 := time.Date(2026, 12, 15, 10, 0, 0, 0, time.FixedZone("x", 3600))
	e.store.events = []*model.PullRequestEvent{
		{ID: uuid.New(), EventType: model.PullRequestEventOpened, ActorID: &actor, ActorName: &name, CreatedAt: t0},
		{ID: uuid.New(), EventType: model.PullRequestEventPushed, Metadata: map[string]any{"head": prhHead}, CreatedAt: t0.Add(time.Hour)},
	}
	w := e.do(http.MethodGet, path+"/events", nil, e.user(model.ProjectRoleViewer))
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	events := decodeMap(t, w)["data"].([]any)
	if len(events) != 2 {
		t.Fatalf("events = %v", events)
	}
	first, second := events[0].(map[string]any), events[1].(map[string]any)
	if first["event_type"] != "opened" || first["created_at"] != "2026-12-15T09:00:00Z" ||
		first["actor"].(map[string]any)["display_name"] != "Mia" {
		t.Errorf("first = %v", first)
	}
	if second["event_type"] != "pushed" || second["actor"] != nil || second["metadata"].(map[string]any)["head"] != prhHead {
		t.Errorf("second = %v", second)
	}
	if first["metadata"] == nil {
		t.Error("an event without metadata answers null instead of {}")
	}
	if w := e.do(http.MethodGet, path+"/events", nil, member); w.Code != http.StatusOK {
		t.Errorf("member: status %d", w.Code)
	}
	if w := e.do(http.MethodGet, "/pull-requests/"+e.repo.ID.String()+"/9/events", nil, member); w.Code != http.StatusNotFound {
		t.Errorf("unknown number: status %d, want 404", w.Code)
	}
}

func TestPullRequestHandler_WritesRefuseAViewer(t *testing.T) {
	e := newPRHEnv(t)
	path := e.openedPullRequest(t)
	viewer := e.user(model.ProjectRoleViewer)
	for _, tt := range []struct {
		method, route string
		body          any
	}{
		{http.MethodPatch, "", map[string]any{"title": "x"}},
		{http.MethodPost, "/close", nil},
		{http.MethodPost, "/reopen", nil},
		{http.MethodPost, "/merge", map[string]any{"head": prhHead}},
		{http.MethodPost, "/items", map[string]any{"item_number": 9}},
		{http.MethodDelete, "/items/9", nil},
	} {
		if w := e.do(tt.method, path+tt.route, tt.body, viewer); w.Code != http.StatusForbidden {
			t.Errorf("%s %s: status %d, want 403", tt.method, tt.route, w.Code)
		}
		if w := e.do(tt.method, path+tt.route, tt.body, nil); w.Code != http.StatusUnauthorized {
			t.Errorf("%s %s without auth: status %d, want 401", tt.method, tt.route, w.Code)
		}
	}
	if len(e.store.events) != 0 {
		t.Errorf("a refused write recorded %d events", len(e.store.events))
	}
}

// prhComments is an in-memory service.PullRequestCommentStore.
type prhComments struct {
	rows    []*model.PullRequestComment
	deleted map[uuid.UUID]bool
}

func (s *prhComments) Create(_ context.Context, c *model.PullRequestComment) error {
	c.CreatedAt = time.Date(2026, 12, 15, 10, 0, 0, 0, time.FixedZone("x", 3600))
	c.UpdatedAt = c.CreatedAt
	cp := *c
	name := "Mia"
	cp.AuthorName = &name
	s.rows = append(s.rows, &cp)
	return nil
}

func (s *prhComments) List(_ context.Context, prID uuid.UUID) ([]model.PullRequestComment, error) {
	out := []model.PullRequestComment{}
	for _, c := range s.rows {
		if c.PullRequestID == prID && !s.deleted[c.ID] {
			out = append(out, *c)
		}
	}
	return out, nil
}

func (s *prhComments) find(prID, id uuid.UUID) *model.PullRequestComment {
	for _, c := range s.rows {
		if c.PullRequestID == prID && c.ID == id && !s.deleted[id] {
			return c
		}
	}
	return nil
}

func (s *prhComments) Get(_ context.Context, prID, id uuid.UUID) (*model.PullRequestComment, error) {
	c := s.find(prID, id)
	if c == nil {
		return nil, model.ErrNotFound
	}
	cp := *c
	return &cp, nil
}

func (s *prhComments) Update(_ context.Context, id uuid.UUID, body string) error {
	for _, c := range s.rows {
		if c.ID == id && !s.deleted[id] {
			c.Body, c.EditCount = body, c.EditCount+1
			return nil
		}
	}
	return model.ErrNotFound
}

func (s *prhComments) SoftDelete(_ context.Context, id uuid.UUID) error {
	if !s.has(id) {
		return model.ErrNotFound
	}
	if s.deleted == nil {
		s.deleted = map[uuid.UUID]bool{}
	}
	s.deleted[id] = true
	return nil
}

func (s *prhComments) has(id uuid.UUID) bool {
	for _, c := range s.rows {
		if c.ID == id && !s.deleted[id] {
			return true
		}
	}
	return false
}

func TestPullRequestHandler_Comments(t *testing.T) {
	e := newPRHEnv(t)
	path := e.openedPullRequest(t)
	member, viewer := e.user(model.ProjectRoleMember), e.user(model.ProjectRoleViewer)
	other := e.user(model.ProjectRoleMember)
	owner := e.user(model.ProjectRoleOwner)

	create := func(body string, info *model.AuthInfo) map[string]any {
		t.Helper()
		w := e.do(http.MethodPost, path+"/comments", map[string]any{"body": body}, info)
		if w.Code != http.StatusCreated {
			t.Fatalf("create %q: status %d, body %s", body, w.Code, w.Body)
		}
		return decodeData(t, w)
	}
	first := create("first", member)
	if first["body"] != "first" || first["edit_count"] != float64(0) || first["created_at"] != "2026-12-15T09:00:00Z" {
		t.Errorf("created comment = %v; want the body, no edits and a UTC time", first)
	}
	author, _ := first["author"].(map[string]any)
	if author == nil || author["id"] != member.UserID.String() || author["display_name"] != "Mia" {
		t.Errorf("created comment's author = %v; want the caller", first["author"])
	}
	for _, field := range []string{"id", "author", "body", "edit_count", "created_at", "updated_at"} {
		if _, ok := first[field]; !ok {
			t.Errorf("comment response lacks %q: %v", field, first)
		}
	}
	second := create("second", other)

	w := e.do(http.MethodGet, path+"/comments", nil, viewer)
	if w.Code != http.StatusOK {
		t.Fatalf("list: status %d, body %s", w.Code, w.Body)
	}
	var list struct{ Data []map[string]any }
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil || len(list.Data) != 2 ||
		list.Data[0]["id"] != first["id"] || list.Data[1]["id"] != second["id"] {
		t.Errorf("list = %s; want first then second", w.Body)
	}

	commentPath := path + "/comments/" + first["id"].(string)
	w = e.do(http.MethodPatch, commentPath, map[string]any{"body": "first, edited"}, member)
	if w.Code != http.StatusOK {
		t.Fatalf("patch: status %d, body %s", w.Code, w.Body)
	}
	if got := decodeData(t, w); got["body"] != "first, edited" || got["edit_count"] != float64(1) {
		t.Errorf("patched comment = %v; want the new body and one edit", got)
	}
	if w := e.do(http.MethodPatch, commentPath, map[string]any{"body": "mine"}, other); w.Code != http.StatusForbidden {
		t.Errorf("another member's patch: status %d, want 403", w.Code)
	}
	if w := e.do(http.MethodPatch, commentPath, map[string]any{"body": " "}, member); w.Code != http.StatusBadRequest ||
		!strings.Contains(w.Body.String(), "pull_request_comment_required") {
		t.Errorf("blank patch: status %d, body %s; want 400 pull_request_comment_required", w.Code, w.Body)
	}

	if w := e.do(http.MethodDelete, commentPath, nil, other); w.Code != http.StatusForbidden {
		t.Errorf("a stranger's delete: status %d, want 403", w.Code)
	}
	if w := e.do(http.MethodDelete, commentPath, nil, owner); w.Code != http.StatusNoContent {
		t.Errorf("the owner's delete: status %d, want 204", w.Code)
	}
	if w := e.do(http.MethodDelete, commentPath, nil, owner); w.Code != http.StatusNotFound {
		t.Errorf("deleting twice: status %d, want 404", w.Code)
	}
	w = e.do(http.MethodGet, path+"/comments", nil, member)
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil || len(list.Data) != 1 || list.Data[0]["id"] != second["id"] {
		t.Errorf("list after a delete = %s; want only the second comment", w.Body)
	}
	if len(e.store.events) != 0 {
		t.Errorf("comments recorded %d pull request events", len(e.store.events))
	}
}

func TestPullRequestHandler_Comments_Refusals(t *testing.T) {
	e := newPRHEnv(t)
	path := e.openedPullRequest(t)
	member, viewer := e.user(model.ProjectRoleMember), e.user(model.ProjectRoleViewer)
	outsider, customer := e.user(""), e.user(model.ProjectRoleCustomer)
	body := map[string]any{"body": "hello"}
	someComment := "/comments/" + uuid.NewString()

	if w := e.do(http.MethodPost, path+"/comments", body, viewer); w.Code != http.StatusForbidden {
		t.Errorf("a viewer's create: status %d, want 403", w.Code)
	}
	for _, tt := range []struct {
		method, route string
		body          any
	}{
		{http.MethodGet, "/comments", nil},
		{http.MethodPost, "/comments", body},
		{http.MethodPatch, someComment, body},
		{http.MethodDelete, someComment, nil},
	} {
		if w := e.do(tt.method, path+tt.route, tt.body, nil); w.Code != http.StatusUnauthorized {
			t.Errorf("%s %s without auth: status %d, want 401", tt.method, tt.route, w.Code)
		}
		for who, info := range map[string]*model.AuthInfo{"an outsider": outsider, "a customer": customer} {
			if w := e.do(tt.method, path+tt.route, tt.body, info); w.Code != http.StatusNotFound {
				t.Errorf("%s %s by %s: status %d, want 404", tt.method, tt.route, who, w.Code)
			}
		}
	}

	// A comment that does not exist, a malformed ID, a missing or wrong body.
	if w := e.do(http.MethodPatch, path+someComment, body, member); w.Code != http.StatusNotFound {
		t.Errorf("patch of an unknown comment: status %d, want 404", w.Code)
	}
	if w := e.do(http.MethodDelete, path+someComment, nil, member); w.Code != http.StatusNotFound {
		t.Errorf("delete of an unknown comment: status %d, want 404", w.Code)
	}
	if w := e.do(http.MethodPatch, path+"/comments/not-a-uuid", body, member); w.Code != http.StatusBadRequest {
		t.Errorf("patch with a malformed ID: status %d, want 400", w.Code)
	}
	if w := e.do(http.MethodDelete, path+"/comments/not-a-uuid", nil, member); w.Code != http.StatusBadRequest {
		t.Errorf("delete with a malformed ID: status %d, want 400", w.Code)
	}
	for _, b := range []any{nil, map[string]any{"body": ""}, map[string]any{"body": strings.Repeat("a", model.MaxWorkItemDescriptionLen+1)}} {
		if w := e.do(http.MethodPost, path+"/comments", b, member); w.Code != http.StatusBadRequest {
			t.Errorf("create with body %v: status %d, want 400", b != nil, w.Code)
		}
	}
	if w := e.do(http.MethodGet, "/pull-requests/"+uuid.NewString()+"/1/comments", nil, member); w.Code != http.StatusNotFound {
		t.Errorf("list on an unknown repository: status %d, want 404", w.Code)
	}
	if len(e.comments.rows) != 0 {
		t.Errorf("a refused write stored %d comments", len(e.comments.rows))
	}
}

func TestPullRequestHandler_Compare_LandedInBase(t *testing.T) {
	ok := func() (*service.RepoCodeCompare, error) {
		return &service.RepoCodeCompare{
			Base:      service.RepoCodeRev{Ref: "main", Commit: prhBase},
			Head:      service.RepoCodeRev{Commit: prhHead},
			MergeBase: prhMerge,
		}, nil
	}
	t.Run("open is null", func(t *testing.T) {
		e := newPRHEnv(t)
		path := e.openedPullRequest(t)
		e.code.fn = ok
		w := e.do(http.MethodGet, path+"/compare", nil, e.user(model.ProjectRoleViewer))
		if w.Code != http.StatusOK {
			t.Fatalf("status %d: %s", w.Code, w.Body.String())
		}
		data := decodeMap(t, w)["data"].(map[string]any)
		v, present := data["landed_in_base"]
		if !present || v != nil {
			t.Errorf("landed_in_base = %v (present %v), want a null key", v, present)
		}
	})
	// A merged pull request's landed commit is on the mirror's base branch
	// when the two's merge base is that commit: pushed. Any other merge base
	// means Merge's local land has not been pushed there.
	for _, tt := range []struct {
		name      string
		mergeBase string
		want      bool
	}{
		{"merged and pushed", prhHead, true},
		{"merged, not pushed", prhMerge, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			e := newPRHEnv(t)
			path := e.openedPullRequest(t)
			e.code.fn = ok
			landed := prhHead
			e.store.prs[0].State = model.PullRequestMerged
			e.store.prs[0].LandedCommit = &landed
			e.mirror.mergeBase = tt.mergeBase
			w := e.do(http.MethodGet, path+"/compare", nil, e.user(model.ProjectRoleViewer))
			if w.Code != http.StatusOK {
				t.Fatalf("status %d: %s", w.Code, w.Body.String())
			}
			if v, present := decodeMap(t, w)["data"].(map[string]any)["landed_in_base"]; !present || v != tt.want {
				t.Errorf("landed_in_base = %v (present %v), want %v", v, present, tt.want)
			}
		})
	}
}

func TestPullRequestHandler_Compare(t *testing.T) {
	at := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	synced := at.Add(time.Hour)
	ok := func() (*service.RepoCodeCompare, error) {
		return &service.RepoCodeCompare{
			Base:      service.RepoCodeRev{Ref: "main", Commit: prhBase},
			Head:      service.RepoCodeRev{Commit: prhHead},
			MergeBase: prhMerge,
			Commits: model.CodeCommitList{Commits: []model.CodeCommit{
				{Hash: prhHead, Author: "Ada", AuthoredAt: at, Subject: "work"},
			}},
			Diff: model.CodeDiff{Files: []model.CodeDiffFile{
				{Path: "a.go", Status: model.CodeDiffModified, Added: 2, Hunks: []model.CodeDiffHunk{{Header: "@@ -1 +1,2 @@", Lines: []string{"+x"}}}},
			}},
			SyncedAt: &synced,
		}, nil
	}

	t.Run("200", func(t *testing.T) {
		e := newPRHEnv(t)
		path := e.openedPullRequest(t)
		e.code.fn = ok
		w := e.do(http.MethodGet, path+"/compare", nil, e.user(model.ProjectRoleViewer))
		if w.Code != http.StatusOK {
			t.Fatalf("status %d: %s", w.Code, w.Body.String())
		}
		data := decodeMap(t, w)["data"].(map[string]any)
		if data["merge_base"] != prhMerge || data["already_in_base"] != false {
			t.Errorf("merge_base = %v, already_in_base = %v", data["merge_base"], data["already_in_base"])
		}
		commits := data["commits"].([]any)
		if len(commits) != 1 || commits[0].(map[string]any)["hash"] != prhHead || commits[0].(map[string]any)["authored_at"] != "2026-12-15T10:00:00Z" {
			t.Errorf("commits = %v", commits)
		}
		files := data["files"].([]any)
		if len(files) != 1 || files[0].(map[string]any)["path"] != "a.go" {
			t.Errorf("files = %v", files)
		}
		if data["base"].(map[string]any)["ref"] != "main" || data["synced_at"] != "2026-12-15T11:00:00Z" {
			t.Errorf("base = %v, synced_at = %v", data["base"], data["synced_at"])
		}
	})

	t.Run("already in base", func(t *testing.T) {
		e := newPRHEnv(t)
		path := e.openedPullRequest(t)
		e.code.fn = func() (*service.RepoCodeCompare, error) {
			res, _ := ok()
			res.MergeBase = prhHead
			return res, nil
		}
		e.store.prs[0].MergeBase = nil
		w := e.do(http.MethodGet, path+"/compare", nil, e.user(model.ProjectRoleMember))
		if w.Code != http.StatusOK {
			t.Fatalf("status %d: %s", w.Code, w.Body.String())
		}
		if v := decodeMap(t, w)["data"].(map[string]any)["already_in_base"]; v != true {
			t.Errorf("already_in_base = %v, want true", v)
		}
	})

	t.Run("not in mirror", func(t *testing.T) {
		e := newPRHEnv(t)
		path := e.openedPullRequest(t)
		e.store.prs[0].HeadCommit = nil
		e.code.fn = func() (*service.RepoCodeCompare, error) { t.Fatal("compared"); return nil, nil }
		w := e.do(http.MethodGet, path+"/compare", nil, e.user(model.ProjectRoleMember))
		if w.Code != http.StatusConflict {
			t.Fatalf("status %d, want 409: %s", w.Code, w.Body.String())
		}
		if k := decodeMap(t, w)["error"].(map[string]any)["error_key"]; k != "pull_request_not_in_mirror" {
			t.Errorf("error_key = %v", k)
		}
	})

	t.Run("commits gone", func(t *testing.T) {
		e := newPRHEnv(t)
		path := e.openedPullRequest(t)
		e.code.fn = func() (*service.RepoCodeCompare, error) {
			return nil, model.NewKeyedError(model.ErrNotFound, "ref_not_found", "gone", map[string]string{"revision": "head"})
		}
		w := e.do(http.MethodGet, path+"/compare", nil, e.user(model.ProjectRoleMember))
		if w.Code != http.StatusNotFound {
			t.Fatalf("status %d, want 404: %s", w.Code, w.Body.String())
		}
		if k := decodeMap(t, w)["error"].(map[string]any)["error_key"]; k != "pull_request_commits_gone" {
			t.Errorf("error_key = %v", k)
		}
	})

	t.Run("mirror busy", func(t *testing.T) {
		e := newPRHEnv(t)
		path := e.openedPullRequest(t)
		e.code.fn = func() (*service.RepoCodeCompare, error) {
			return nil, model.NewKeyedError(model.ErrUnavailable, "mirror_busy", "busy", nil)
		}
		w := e.do(http.MethodGet, path+"/compare", nil, e.user(model.ProjectRoleMember))
		if w.Code != http.StatusServiceUnavailable || w.Header().Get("Retry-After") != "10" {
			t.Fatalf("status %d, Retry-After %q; want 503 and 10: %s", w.Code, w.Header().Get("Retry-After"), w.Body.String())
		}
	})

	t.Run("customer and anonymous", func(t *testing.T) {
		e := newPRHEnv(t)
		path := e.openedPullRequest(t)
		e.code.fn = ok
		if w := e.do(http.MethodGet, path+"/compare", nil, e.user(model.ProjectRoleCustomer)); w.Code == http.StatusOK {
			t.Errorf("customer: status %d, want a refusal", w.Code)
		}
		if w := e.do(http.MethodGet, path+"/compare", nil, nil); w.Code != http.StatusUnauthorized {
			t.Errorf("anonymous: status %d, want 401", w.Code)
		}
	})
}

func TestPullRequestHandler_OpenForAgentSession_201ThenAlreadyOpen200(t *testing.T) {
	e := newPRHEnv(t)
	key := e.agentKey()
	const body = `{"title":"T","description":"D"}`

	w := e.doAgent(body, key)
	if w.Code != http.StatusCreated {
		t.Fatalf("first: status %d, want 201: %s", w.Code, w.Body.String())
	}
	data := decodeMap(t, w)["data"].(map[string]any)
	if data["number"] != float64(1) || data["already_open"] != false {
		t.Errorf("first: number/already_open = %v / %v", data["number"], data["already_open"])
	}
	if url, _ := data["url"].(string); !strings.HasSuffix(url, "/pull-requests/"+e.repo.ID.String()+"/1") || !strings.HasPrefix(url, "https://w.example/") {
		t.Errorf("first: url = %q", data["url"])
	}
	if got := data["author"].(map[string]any)["id"]; got != key.UserID.String() {
		t.Errorf("first: author id = %v, want the key's user %v", got, key.UserID)
	}
	if data["title"] != "T" || data["description"] != "D" {
		t.Errorf("first: title/description = %v / %v", data["title"], data["description"])
	}

	w = e.doAgent(`{"title":"another","description":""}`, key)
	if w.Code != http.StatusOK {
		t.Fatalf("second: status %d, want 200: %s", w.Code, w.Body.String())
	}
	data = decodeMap(t, w)["data"].(map[string]any)
	if data["already_open"] != true || data["number"] != float64(1) || data["title"] != "T" {
		t.Errorf("second: already_open/number/title = %v / %v / %v", data["already_open"], data["number"], data["title"])
	}

	// A retry is answered the open pull request before a new one's checks: a
	// blank title and a branch that has since landed on the base refuse nothing.
	e.mirror.mergeBase = prhHead
	w = e.doAgent(`{"title":" "}`, key)
	if w.Code != http.StatusOK {
		t.Fatalf("retry with a blank title on a landed branch: status %d, want 200: %s", w.Code, w.Body.String())
	}
	data = decodeMap(t, w)["data"].(map[string]any)
	if data["already_open"] != true || data["number"] != float64(1) {
		t.Errorf("retry: already_open/number = %v / %v", data["already_open"], data["number"])
	}
}

func TestPullRequestHandler_OpenForAgentSession_Refusals(t *testing.T) {
	const notSession = "agent_env_session_not_found"
	tests := []struct {
		name    string
		body    string                          // "" sends a valid body
		setup   func(e *prhEnv) *model.AuthInfo // nil info sends no auth info
		status  int
		wantKey string // "" when the status carries no key
	}{
		{name: "no auth info", setup: func(*prhEnv) *model.AuthInfo { return nil }, status: http.StatusUnauthorized},
		{name: "login, not a key", setup: func(e *prhEnv) *model.AuthInfo { return e.user(model.ProjectRoleMember) }, status: http.StatusNotFound, wantKey: notSession},
		{name: "unmapped key", setup: func(e *prhEnv) *model.AuthInfo {
			info := e.user(model.ProjectRoleMember)
			info.KeyType, info.KeyID = model.KeyTypeUser, uuid.New()
			return info
		}, status: http.StatusNotFound, wantKey: notSession},
		{name: "system key", setup: func(e *prhEnv) *model.AuthInfo {
			info := e.agentKey()
			info.KeyType = model.KeyTypeSystem
			return info
		}, status: http.StatusNotFound, wantKey: notSession},
		{name: "ended session's key", setup: func(e *prhEnv) *model.AuthInfo {
			info := e.agentKey()
			ended := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
			e.session.EndedAt = &ended
			return info
		}, status: http.StatusNotFound, wantKey: notSession},
		// The caller is resolved before the body is read, so a caller that is
		// not a live session's key gets the same 404 whatever it sends.
		{name: "login with a malformed body", body: "{", setup: func(e *prhEnv) *model.AuthInfo { return e.user(model.ProjectRoleMember) }, status: http.StatusNotFound, wantKey: notSession},
		{name: "system key with a malformed body", body: "{", setup: func(e *prhEnv) *model.AuthInfo {
			info := e.agentKey()
			info.KeyType = model.KeyTypeSystem
			return info
		}, status: http.StatusNotFound, wantKey: notSession},
		{name: "ended session's key with a malformed body", body: "{", setup: func(e *prhEnv) *model.AuthInfo {
			info := e.agentKey()
			ended := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
			e.session.EndedAt = &ended
			return info
		}, status: http.StatusNotFound, wantKey: notSession},
		{name: "live session with a malformed body", body: "{", setup: func(e *prhEnv) *model.AuthInfo { return e.agentKey() }, status: http.StatusBadRequest},
		{name: "session without a branch", setup: func(e *prhEnv) *model.AuthInfo {
			info := e.agentKey()
			e.session.Branch = nil
			return info
		}, status: http.StatusConflict, wantKey: "pull_request_no_branch"},
		{name: "branch already on the base", setup: func(e *prhEnv) *model.AuthInfo {
			info := e.agentKey()
			e.mirror.mergeBase = prhHead
			return info
		}, status: http.StatusConflict, wantKey: "pull_request_already_on_base"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newPRHEnv(t)
			body := tt.body
			if body == "" {
				body = `{"title":"T"}`
			}
			w := e.doAgent(body, tt.setup(e))
			if w.Code != tt.status {
				t.Fatalf("status %d, want %d: %s", w.Code, tt.status, w.Body.String())
			}
			if tt.wantKey == "" {
				return
			}
			if k := decodeMap(t, w)["error"].(map[string]any)["error_key"]; k != tt.wantKey {
				t.Errorf("error_key = %v, want %s", k, tt.wantKey)
			}
			if len(e.store.prs) != 0 {
				t.Errorf("a refused open stored %d pull requests", len(e.store.prs))
			}
		})
	}
}

func TestPullRequestHandler_OpenForAgentSession_BadBodyIs400(t *testing.T) {
	e := newPRHEnv(t)
	w := e.doAgent("{", e.agentKey())
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status %d, want 400: %s", w.Code, w.Body.String())
	}
}

// A pull request's author, its events' actors and its comments' authors say
// their kind.
func TestPullRequestHandler_MarksAgentAuthors(t *testing.T) {
	e := newPRHEnv(t)
	member := e.user(model.ProjectRoleMember)
	if w := e.do(http.MethodPost, "/pull-requests", e.openBody(nil), member); w.Code != http.StatusCreated {
		t.Fatalf("open: %d %s", w.Code, w.Body.String())
	}
	base := "/pull-requests/" + e.repo.ID.String() + "/1"
	if w := e.do(http.MethodPost, base+"/comments", map[string]any{"body": "Looks right"}, member); w.Code != http.StatusCreated {
		t.Fatalf("comment: %d %s", w.Code, w.Body.String())
	}
	e.store.events = append(e.store.events, &model.PullRequestEvent{
		ID: uuid.New(), PullRequestID: e.store.prs[0].ID, ActorID: &member.UserID, EventType: model.PullRequestEventEdited,
	})
	get := func(path string) *httptest.ResponseRecorder {
		t.Helper()
		w := e.do(http.MethodGet, path, nil, member)
		if w.Code != http.StatusOK {
			t.Fatalf("GET %s: %d %s", path, w.Code, w.Body.String())
		}
		return w
	}
	check := func(kind, icon string) {
		t.Helper()
		pr := decodeDataAs[map[string]any](t, get(base))
		requireUserMark(t, pr["author"].(map[string]any), "", kind, icon)
		for _, path := range []string{base + "/events", base + "/comments"} {
			rows := decodeDataAs[[]map[string]any](t, get(path))
			if len(rows) == 0 {
				t.Fatalf("GET %s answered nothing", path)
			}
			field := "actor"
			if strings.HasSuffix(path, "/comments") {
				field = "author"
			}
			requireUserMark(t, rows[0][field].(map[string]any), "", kind, icon)
		}
	}

	// A user the join says nothing about reads as a person.
	check("person", "")

	e.store.prs[0].AuthorKind, e.store.prs[0].AuthorAgentIcon = model.UserKindAgent, "wrench"
	for _, ev := range e.store.events {
		ev.ActorKind, ev.ActorAgentIcon = model.UserKindAgent, "wrench"
	}
	e.comments.rows[0].AuthorKind, e.comments.rows[0].AuthorAgentIcon = model.UserKindAgent, "wrench"
	check("agent", "wrench")
}
