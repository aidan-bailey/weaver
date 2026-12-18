package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/vcs"
	vcsgithub "github.com/aidan-bailey/weaver/internal/vcs/github"
)

// pgsHash is a full commit hash of one repeated character.
func pgsHash(c string) string { return strings.Repeat(c, 40) }

// pgsStore is PullRequestGitHubStore over a slice of rows: each write changes
// the row as the repository's query does, so a second run sees the first's
// writes.
type pgsStore struct {
	rows        []*model.PullRequest
	closedSince time.Time
	listErr     error

	merged     []pgsMerged
	mergedLost bool   // SetMerged answers false
	onMerged   func() // called once SetMerged has stored the merge

	opened     []pgsOpened
	openedErrs []error // SetGitHubOpened answers these first, one per call

	reads  int   // GetByNumber calls
	getErr error // GetByNumber answers it, when set

	errorsSet []pgsError
	setErr    error
	cleared   []uuid.UUID

	states    []pgsState
	stateErr  error // SetState answers it, when set
	records   []pgsRecord
	recordErr error // RecordGitHubState answers it, when set
	links     map[uuid.UUID][]model.PullRequestItem
}

type pgsState struct {
	id       uuid.UUID
	from, to string
	by       *uuid.UUID
	ev       *model.PullRequestEvent
}

type pgsRecord struct {
	id uuid.UUID
	u  model.PullRequestGitHubUpdate
}

type pgsMerged struct {
	id     uuid.UUID
	landed string
	at     time.Time
	ev     *model.PullRequestEvent
}

type pgsOpened struct {
	id     uuid.UUID
	number int
	url    string
	head   string
	ev     *model.PullRequestEvent
}

type pgsError struct {
	id     uuid.UUID
	key    string
	detail string
	head   *string
	next   *time.Time
}

func (s *pgsStore) row(id uuid.UUID) *model.PullRequest {
	for _, r := range s.rows {
		if r.ID == id {
			return r
		}
	}
	return nil
}

func (s *pgsStore) ListForGitHubSync(_ context.Context, repoID uuid.UUID, closedSince time.Time) ([]model.PullRequest, error) {
	s.closedSince = closedSince
	if s.listErr != nil {
		return nil, s.listErr
	}
	var out []model.PullRequest
	for _, r := range s.rows {
		if r.RepositoryID != repoID {
			continue
		}
		if r.State == model.PullRequestOpen ||
			(r.State == model.PullRequestClosed && r.GitHubNumber != nil && r.ClosedAt != nil && !r.ClosedAt.Before(closedSince)) {
			out = append(out, *r)
		}
	}
	// The query's ORDER BY pr.id.
	sort.Slice(out, func(i, j int) bool { return bytes.Compare(out[i].ID[:], out[j].ID[:]) < 0 })
	return out, nil
}

func (s *pgsStore) SetMerged(_ context.Context, id uuid.UUID, landed string, at time.Time, ev *model.PullRequestEvent) (bool, error) {
	s.merged = append(s.merged, pgsMerged{id, landed, at, ev})
	if s.mergedLost {
		return false, nil
	}
	r := s.row(id)
	r.State, r.LandedCommit, r.MergedAt = model.PullRequestMerged, &landed, &at
	if s.onMerged != nil {
		s.onMerged()
	}
	return true, nil
}

func (s *pgsStore) SetGitHubOpened(_ context.Context, id uuid.UUID, number int, url, head string, ev *model.PullRequestEvent) (bool, error) {
	if len(s.openedErrs) > 0 {
		err := s.openedErrs[0]
		s.openedErrs = s.openedErrs[1:]
		return false, err
	}
	r := s.row(id)
	if r.GitHubNumber != nil {
		return false, nil
	}
	if r.State != model.PullRequestOpen {
		return false, fmt.Errorf("storing: %w", model.ErrPullRequestNotOpen)
	}
	s.opened = append(s.opened, pgsOpened{id, number, url, head, ev})
	r.GitHubNumber, r.GitHubURL, r.GitHubHead = &number, &url, &head
	r.GitHubErrorKey, r.GitHubErrorDetail, r.GitHubErrorHead, r.GitHubAttempts, r.GitHubNextAttemptAt = nil, "", nil, 0, nil
	return true, nil
}

// GetByNumber answers a copy of the row, as the repository's read does.
func (s *pgsStore) GetByNumber(_ context.Context, repoID uuid.UUID, number int) (*model.PullRequest, error) {
	s.reads++
	if s.getErr != nil {
		return nil, s.getErr
	}
	for _, r := range s.rows {
		if r.RepositoryID == repoID && r.Number == number {
			c := *r
			return &c, nil
		}
	}
	return nil, model.ErrNotFound
}

func (s *pgsStore) SetGitHubError(_ context.Context, id uuid.UUID, key, detail string, head *string, next *time.Time) error {
	if s.setErr != nil {
		return s.setErr
	}
	s.errorsSet = append(s.errorsSet, pgsError{id, key, detail, head, next})
	r := s.row(id)
	r.GitHubErrorKey, r.GitHubErrorDetail, r.GitHubErrorHead, r.GitHubNextAttemptAt = &key, detail, head, next
	r.GitHubAttempts++
	return nil
}

// SetState moves the row as the repository's query does: only from from.
func (s *pgsStore) SetState(_ context.Context, id uuid.UUID, from, to string, by *uuid.UUID, ev *model.PullRequestEvent) (bool, error) {
	if s.stateErr != nil {
		return false, s.stateErr
	}
	r := s.row(id)
	if r.State != from {
		return false, nil
	}
	s.states = append(s.states, pgsState{id, from, to, by, ev})
	r.State = to
	if to == model.PullRequestClosed {
		at := time.Now().UTC()
		r.ClosedAt, r.ClosedBy = &at, by
	} else {
		r.ClosedAt, r.ClosedBy = nil, nil
	}
	return true, nil
}

// RecordGitHubState writes u as the repository's query does, and stamps the
// row's synced time.
func (s *pgsStore) RecordGitHubState(_ context.Context, id uuid.UUID, u model.PullRequestGitHubUpdate) error {
	if s.recordErr != nil {
		return s.recordErr
	}
	s.records = append(s.records, pgsRecord{id, u})
	r := s.row(id)
	if u.Head != nil {
		r.GitHubHead = u.Head
	}
	if u.UpdatedAt != nil {
		r.GitHubUpdatedAt = u.UpdatedAt
	}
	if u.MergeableRead {
		r.GitHubMergeable, r.GitHubMergeableState, r.GitHubCheckedBase = u.Mergeable, u.MergeableState, u.CheckedBase
	}
	now := time.Now().UTC()
	r.GitHubSyncedAt = &now
	return nil
}

func (s *pgsStore) Items(_ context.Context, prID uuid.UUID) ([]model.PullRequestItem, error) {
	return s.links[prID], nil
}

// recordsOf answers the RecordGitHubState calls for id, oldest first.
func (s *pgsStore) recordsOf(id uuid.UUID) []model.PullRequestGitHubUpdate {
	var out []model.PullRequestGitHubUpdate
	for _, r := range s.records {
		if r.id == id {
			out = append(out, r.u)
		}
	}
	return out
}

func (s *pgsStore) ClearGitHubError(_ context.Context, id uuid.UUID) error {
	s.cleared = append(s.cleared, id)
	r := s.row(id)
	r.GitHubErrorKey, r.GitHubErrorDetail, r.GitHubErrorHead, r.GitHubAttempts, r.GitHubNextAttemptAt = nil, "", nil, 0, nil
	return nil
}

// pgsSends is PullRequestSends: a relation per branch ("same" when unset) and
// the sends it was asked for.
type pgsSends struct {
	relation   map[string]string
	blocked    map[string]string
	relErr     map[string]error
	latest     map[string]*model.RepoSend
	latestErr  error
	requested  []model.PullRequest
	requestErr error
	requestNil bool // RequestForPullRequest answers (nil, nil), as for an active send
}

func (f *pgsSends) Relation(_ context.Context, _ *model.SourceRepo, branch string) (string, string, error) {
	if err := f.relErr[branch]; err != nil {
		return "", "", err
	}
	rel, ok := f.relation[branch]
	if !ok {
		rel = model.SendRelationSame
	}
	return rel, f.blocked[branch], nil
}

func (f *pgsSends) RequestForPullRequest(_ context.Context, _ *model.SourceRepo, pr *model.PullRequest) (*model.RepoSend, error) {
	if f.requestErr != nil {
		return nil, f.requestErr
	}
	f.requested = append(f.requested, *pr)
	if f.requestNil {
		return nil, nil
	}
	return &model.RepoSend{ID: uuid.New(), Branch: pr.HeadBranch, Commit: *pr.HeadCommit, State: model.RepoSendPending}, nil
}

func (f *pgsSends) LatestSend(_ context.Context, _ uuid.UUID, branch string) (*model.RepoSend, error) {
	if f.latestErr != nil {
		return nil, f.latestErr
	}
	return f.latest[branch], nil
}

// pgsMirror is PullRequestSyncMirror: the tips of each branch, and the merge
// base of a pair (a commit no test uses as a head when unset).
type pgsMirror struct {
	missing    bool
	tips       map[string][2]string
	mergeBases map[string]string // a+" "+b
	tipsErr    error
}

func (m *pgsMirror) Exists(uuid.UUID) bool { return !m.missing }

func (m *pgsMirror) BranchTips(_ context.Context, _ uuid.UUID, branch string) (string, string, error) {
	if m.tipsErr != nil {
		return "", "", m.tipsErr
	}
	t := m.tips[branch]
	return t[0], t[1], nil
}

func (m *pgsMirror) MergeBase(_ context.Context, _ uuid.UUID, a, b string) (string, error) {
	if mb, ok := m.mergeBases[a+" "+b]; ok {
		return mb, nil
	}
	return pgsHash("0"), nil
}

// pgsSession is PullRequestGitHubSession. ListOpenByHead answers lists in
// order, then open[branch]; Create answers createErrs in order, then a new
// pull request that the next list finds.
type pgsSession struct {
	lists      [][]model.GitHubPull
	open       map[string][]model.GitHubPull
	listErr    error
	listed     [][2]string
	createErrs []error
	created    []pgsCreate
	onList     func() // called at each ListOpenByHead, before it answers
	onCreate   func() // called at each Create, before it answers
	closed     []int  // the numbers Close was sent
	closeErr   error
	spent      func(requests int) bool
	nextNumber int

	feed      []model.GitHubPull // the change feed's rows
	feedETag  string             // the feed's ETag; "" or the ETag sent answers not modified
	feedErr   error
	feedETags []string // the ETag each feed read sent

	pulls  map[int]model.GitHubPull // what Get answers, by number; vcs.ErrNotFound for one missing
	getErr map[int]error
	got    []int       // the numbers Get was asked for
	onGet  func(n int) // called at each Get, before it answers
}

type pgsCreate struct{ title, head, base, body string }

// requests counts every request the session was sent; openRequests only
// the open step's (a close undoes one of its creates).
func (g *pgsSession) requests() int { return g.openRequests() + len(g.feedETags) + len(g.got) }

func (g *pgsSession) openRequests() int { return len(g.listed) + len(g.created) + len(g.closed) }

func (g *pgsSession) ListOpenByHead(_ context.Context, branch, base string) ([]model.GitHubPull, error) {
	g.listed = append(g.listed, [2]string{branch, base})
	if g.onList != nil {
		g.onList()
	}
	if g.listErr != nil {
		return nil, g.listErr
	}
	if len(g.lists) > 0 {
		l := g.lists[0]
		g.lists = g.lists[1:]
		return l, nil
	}
	return g.open[branch], nil
}

func (g *pgsSession) ListUpdated(ctx context.Context, etag string) ([]model.GitHubPull, string, bool, error) {
	g.feedETags = append(g.feedETags, etag)
	if err := ctx.Err(); err != nil {
		return nil, "", false, err
	}
	if g.feedErr != nil {
		return nil, "", false, g.feedErr
	}
	if g.feedETag == "" || g.feedETag == etag {
		return nil, etag, true, nil
	}
	return g.feed, g.feedETag, false, nil
}

func (g *pgsSession) Get(ctx context.Context, n int) (model.GitHubPull, error) {
	g.got = append(g.got, n)
	if g.onGet != nil {
		g.onGet(n)
	}
	if err := ctx.Err(); err != nil {
		return model.GitHubPull{}, err
	}
	if err := g.getErr[n]; err != nil {
		return model.GitHubPull{}, err
	}
	p, ok := g.pulls[n]
	if !ok {
		return model.GitHubPull{}, fmt.Errorf("get #%d: %w", n, vcs.ErrNotFound)
	}
	return p, nil
}

func (g *pgsSession) Create(_ context.Context, title, head, base, body string) (model.GitHubPull, error) {
	g.created = append(g.created, pgsCreate{title, head, base, body})
	if g.onCreate != nil {
		g.onCreate()
	}
	if len(g.createErrs) > 0 {
		err := g.createErrs[0]
		g.createErrs = g.createErrs[1:]
		if err != nil {
			return model.GitHubPull{}, err
		}
	}
	if g.nextNumber == 0 {
		g.nextNumber = 40
	}
	g.nextNumber++
	p := model.GitHubPull{
		Number: g.nextNumber, URL: fmt.Sprintf("https://github.com/acme/api/pull/%d", g.nextNumber),
		State: "open", HeadRef: head, BaseRef: base, Title: title,
	}
	if g.open == nil {
		g.open = map[string][]model.GitHubPull{}
	}
	g.open[head] = append(g.open[head], p)
	return p, nil
}

func (g *pgsSession) Close(_ context.Context, n int) error {
	g.closed = append(g.closed, n)
	return g.closeErr
}

func (g *pgsSession) Spent() bool { return g.spent != nil && g.spent(g.requests()) }

// pgsFixture is a GitHub repository with one open pull request, feature into
// main, whose head GitHub has (relation same) and that has no GitHub pull
// request yet. GitHub's main is not an ancestor of the head.
type pgsFixture struct {
	repo       *model.SourceRepo
	store      *pgsStore
	sends      *pgsSends
	mirror     *pgsMirror
	gh         *pgsSession
	mirrorSync *prMirrorSync
	act        *fakeActivity
	now        time.Time
	pr         *model.PullRequest

	project   *model.Project
	items     *prItems
	mover     *prItemMover
	workflows *prItemWorkflows
}

func newPGSFixture() *pgsFixture {
	f := &pgsFixture{
		repo:       &model.SourceRepo{ID: uuid.New(), Provider: model.SourceRepoProviderGitHub, URL: "https://github.com/acme/api"},
		store:      &pgsStore{},
		sends:      &pgsSends{relation: map[string]string{}, blocked: map[string]string{}, relErr: map[string]error{}, latest: map[string]*model.RepoSend{}},
		mirror:     &pgsMirror{tips: map[string][2]string{"main": {pgsHash("b"), pgsHash("c")}}, mergeBases: map[string]string{}},
		gh:         &pgsSession{},
		mirrorSync: &prMirrorSync{},
		act:        &fakeActivity{},
		now:        time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC),
		project:    &model.Project{ID: uuid.New(), Key: "PROJ"},
		items:      &prItems{items: map[uuid.UUID]*model.WorkItem{}},
		mover:      &prItemMover{},
		workflows: &prItemWorkflows{byType: map[string]*model.Workflow{
			"task": {Name: "Task flow", MergedStatus: strPtr("done")},
		}},
	}
	f.pr = f.addPR("feature", pgsHash("a"))
	return f
}

// linkItem stores PROJ-<number>, a task in status, linked to pr.
func (f *pgsFixture) linkItem(pr *model.PullRequest, number int, status string) *model.WorkItem {
	it := &model.WorkItem{
		ID: uuid.New(), ProjectID: f.project.ID, ItemNumber: number, DisplayID: fmt.Sprintf("PROJ-%d", number),
		Type: "task", Status: status,
	}
	f.items.items[it.ID] = it
	if f.store.links == nil {
		f.store.links = map[uuid.UUID][]model.PullRequestItem{}
	}
	f.store.links[pr.ID] = append(f.store.links[pr.ID], model.PullRequestItem{WorkItemID: it.ID, ItemNumber: number, DisplayID: it.DisplayID})
	return it
}

// addPR adds an open pull request of the repository from branch into main at
// head, and answers the stored row.
func (f *pgsFixture) addPR(branch, head string) *model.PullRequest {
	author := uuid.New()
	h := head
	f.store.rows = append(f.store.rows, &model.PullRequest{
		ID: uuid.Must(uuid.NewV7()), RepositoryID: f.repo.ID, ProjectID: uuid.New(), Number: len(f.store.rows) + 1,
		HeadBranch: branch, BaseBranch: "main", Title: "Fix the " + branch, Description: "Body of " + branch,
		AuthorID: &author, State: model.PullRequestOpen, HeadCommit: &h,
	})
	return f.store.rows[len(f.store.rows)-1]
}

// stored is the current row of id.
func (f *pgsFixture) stored(id uuid.UUID) *model.PullRequest { return f.store.row(id) }

func (f *pgsFixture) svc() *PullRequestGitHubService {
	return NewPullRequestGitHubService(PullRequestGitHubDeps{
		PullRequests: f.store, Sends: f.sends, Mirror: f.mirror, MirrorSync: f.mirrorSync,
		Items: f.items, Projects: &prProjects{project: f.project}, ItemMover: f.mover, ItemWorkflows: f.workflows,
		Log: f.act, Now: func() time.Time { return f.now },
	})
}

func (f *pgsFixture) sync(t *testing.T) {
	t.Helper()
	etag, err := f.svc().SyncRepository(context.Background(), f.repo, f.gh, "etag-1")
	if err != nil {
		t.Fatalf("SyncRepository: %v", err)
	}
	if etag != "etag-1" {
		t.Errorf("etag = %q, want the one given", etag)
	}
}

// storeError sets a stored GitHub error on id as an earlier run would have.
func (f *pgsFixture) storeError(id uuid.UUID, key, head string, attempts int, next *time.Time) {
	r := f.store.row(id)
	k, h := key, head
	r.GitHubErrorKey, r.GitHubErrorHead, r.GitHubAttempts, r.GitHubNextAttemptAt = &k, &h, attempts, next
}

// wantNoGitHub fails when the session was sent a request.
func (f *pgsFixture) wantNoGitHub(t *testing.T) {
	t.Helper()
	if n := f.gh.openRequests(); n != 0 {
		t.Errorf("GitHub requests = %d (lists %v, creates %+v), want none", n, f.gh.listed, f.gh.created)
	}
}

// wantError fails unless the last stored error of id is key at the stored head.
func (f *pgsFixture) wantError(t *testing.T, id uuid.UUID, key string) pgsError {
	t.Helper()
	var last *pgsError
	for i := range f.store.errorsSet {
		if f.store.errorsSet[i].id == id {
			last = &f.store.errorsSet[i]
		}
	}
	if last == nil {
		t.Fatalf("no error stored on %v, want %s", id, key)
	}
	if last.key != key {
		t.Errorf("stored key = %q, want %q", last.key, key)
	}
	head := f.stored(id).HeadCommit
	if last.head == nil || head == nil || *last.head != *head {
		t.Errorf("stored error head = %v, want the stored head %v", last.head, head)
	}
	return *last
}

func pgsRefusal(msg string) error {
	return &vcsgithub.PullError{Kind: vcs.ErrPullRefused, Message: msg}
}

func TestPullSync_ListsOpenAndRecentlyClosed(t *testing.T) {
	f := newPGSFixture()
	f.sync(t)
	if want := f.now.Add(-model.PullSyncClosedWindow); !f.store.closedSince.Equal(want) {
		t.Errorf("closedSince = %v, want %v", f.store.closedSince, want)
	}
}

func TestPullSync_Open_RequestsASendWhenGitHubLacksTheHead(t *testing.T) {
	for _, rel := range []string{model.SendRelationNew, model.SendRelationAhead} {
		t.Run(rel, func(t *testing.T) {
			f := newPGSFixture()
			f.sends.relation["feature"] = rel
			f.sync(t)
			if len(f.sends.requested) != 1 || f.sends.requested[0].ID != f.pr.ID {
				t.Fatalf("sends requested = %+v, want one for the pull request", f.sends.requested)
			}
			f.wantNoGitHub(t)
			if len(f.store.errorsSet) != 0 || len(f.store.opened) != 0 {
				t.Errorf("errors %+v, opened %+v; want neither", f.store.errorsSet, f.store.opened)
			}
		})
	}
	t.Run("a stored error of an older head is cleared", func(t *testing.T) {
		f := newPGSFixture()
		f.sends.relation["feature"] = model.SendRelationAhead
		f.storeError(f.pr.ID, model.SendErrNoWriteAccess, pgsHash("9"), 1, nil)
		f.sync(t)
		if len(f.sends.requested) != 1 || len(f.store.cleared) != 1 || f.stored(f.pr.ID).GitHubErrorKey != nil {
			t.Errorf("requested %d, cleared %v, key %v; want one send and the error cleared",
				len(f.sends.requested), f.store.cleared, f.stored(f.pr.ID).GitHubErrorKey)
		}
	})
	t.Run("a refusal for a moved branch waits quietly", func(t *testing.T) {
		f := newPGSFixture()
		f.sends.relation["feature"] = model.SendRelationAhead
		f.sends.requestErr = sendRefusal(model.ErrConflict, model.SendErrBranchMoved)
		f.sync(t)
		if len(f.store.errorsSet) != 0 {
			t.Errorf("errors stored = %+v, want none", f.store.errorsSet)
		}
	})
	t.Run("a refusal a person must cure is stored", func(t *testing.T) {
		f := newPGSFixture()
		f.sends.relation["feature"] = model.SendRelationAhead
		f.sends.requestErr = sendRefusal(model.ErrConflict, model.SendErrNoCredential)
		f.sync(t)
		e := f.wantError(t, f.pr.ID, model.SendErrNoCredential)
		if e.next != nil {
			t.Errorf("next attempt = %v, want none", e.next)
		}
	})
	t.Run("another failure of the request fails the sync", func(t *testing.T) {
		f := newPGSFixture()
		f.sends.relation["feature"] = model.SendRelationAhead
		boom := errors.New("db down")
		f.sends.requestErr = boom
		if _, err := f.svc().SyncRepository(context.Background(), f.repo, f.gh, ""); !errors.Is(err, boom) {
			t.Errorf("err = %v, want the request's error", err)
		}
	})
}

func TestPullSync_Open_WaitsWhileASendIsActiveOrBehind(t *testing.T) {
	cases := map[string]func(f *pgsFixture){
		"a pending send": func(f *pgsFixture) {
			f.sends.relation["feature"] = model.SendRelationAhead
			f.sends.blocked["feature"] = model.SendErrInProgress
		},
		"behind": func(f *pgsFixture) { f.sends.relation["feature"] = model.SendRelationBehind },
		"a send already active when requested": func(f *pgsFixture) {
			f.sends.relation["feature"] = model.SendRelationAhead
			f.sends.requestNil = true
		},
		"the branch is not in the mirror": func(f *pgsFixture) { f.sends.relation["feature"] = "" },
		"the copy is not synced": func(f *pgsFixture) {
			f.sends.relation["feature"] = ""
			f.sends.blocked["feature"] = model.SendErrNotSynced
		},
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			f := newPGSFixture()
			setup(f)
			f.sync(t)
			f.wantNoGitHub(t)
			if len(f.store.errorsSet) != 0 || len(f.store.opened) != 0 {
				t.Errorf("errors %+v, opened %+v; want neither", f.store.errorsSet, f.store.opened)
			}
		})
	}
	t.Run("an active send clears an older failure", func(t *testing.T) {
		f := newPGSFixture()
		f.sends.relation["feature"] = model.SendRelationAhead
		f.sends.blocked["feature"] = model.SendErrInProgress
		f.storeError(f.pr.ID, model.SendErrRefused, pgsHash("9"), 1, nil)
		f.sync(t)
		if f.stored(f.pr.ID).GitHubErrorKey != nil {
			t.Errorf("stored key = %v, want it cleared", *f.stored(f.pr.ID).GitHubErrorKey)
		}
	})
	t.Run("no stored head is skipped", func(t *testing.T) {
		f := newPGSFixture()
		f.pr.HeadCommit = nil
		f.sends.relation["feature"] = model.SendRelationAhead
		f.sync(t)
		if len(f.sends.requested) != 0 || len(f.store.errorsSet) != 0 {
			t.Errorf("requested %+v, errors %+v; want nothing", f.sends.requested, f.store.errorsSet)
		}
		f.wantNoGitHub(t)
	})
	t.Run("no copy of the repository does nothing", func(t *testing.T) {
		f := newPGSFixture()
		f.mirror.missing = true
		f.sync(t)
		f.wantNoGitHub(t)
		if len(f.store.errorsSet) != 0 {
			t.Errorf("errors = %+v, want none", f.store.errorsSet)
		}
	})
}

func TestPullSync_Open_CreatesWhenGitHubHasTheHead(t *testing.T) {
	f := newPGSFixture()
	f.sync(t)
	if len(f.gh.listed) != 1 || f.gh.listed[0] != [2]string{"feature", "main"} {
		t.Errorf("listed = %v, want feature into main once", f.gh.listed)
	}
	want := pgsCreate{"Fix the feature", "feature", "main", "Body of feature"}
	if len(f.gh.created) != 1 || f.gh.created[0] != want {
		t.Fatalf("created = %+v, want %+v", f.gh.created, want)
	}
	if len(f.store.opened) != 1 {
		t.Fatalf("opened = %+v, want one", f.store.opened)
	}
	o := f.store.opened[0]
	if o.id != f.pr.ID || o.number != 41 || o.url != "https://github.com/acme/api/pull/41" || o.head != pgsHash("a") {
		t.Errorf("opened = %+v", o)
	}
	if o.ev == nil || o.ev.EventType != model.PullRequestEventGitHubOpened || o.ev.ActorID != nil ||
		o.ev.Metadata["number"] != 41 || o.ev.Metadata["adopted"] != false || o.ev.ID == uuid.Nil {
		t.Errorf("event = %+v", o.ev)
	}
	e := f.act.only(t, "pull_request.github_open")
	if e.Trigger != model.ServerLogTriggerSchedule || e.Outcome != model.ServerLogOutcomeOK ||
		e.ActorType != model.ServerLogActorSystem || e.ProjectID == nil || *e.ProjectID != f.pr.ProjectID {
		t.Errorf("entry = %+v", e)
	}
	if e.Metadata["pull_request_id"] != f.pr.ID.String() || e.Metadata["number"] != 41 || e.Metadata["adopted"] != false {
		t.Errorf("entry metadata = %+v", e.Metadata)
	}
	if len(f.sends.requested) != 0 {
		t.Errorf("sends requested = %+v, want none", f.sends.requested)
	}
}

func TestPullSync_Open_AdoptsAnOpenGitHubPullRequest(t *testing.T) {
	f := newPGSFixture()
	f.gh.open = map[string][]model.GitHubPull{"feature": {{Number: 348, URL: "https://github.com/acme/api/pull/348", HeadSHA: pgsHash("a")}}}
	f.sync(t)
	if len(f.gh.created) != 0 {
		t.Errorf("created = %+v, want none", f.gh.created)
	}
	if len(f.store.opened) != 1 || f.store.opened[0].number != 348 || f.store.opened[0].ev.Metadata["adopted"] != true {
		t.Fatalf("opened = %+v, want #348 adopted", f.store.opened)
	}
	if e := f.act.only(t, "pull_request.github_open"); e.Metadata["adopted"] != true {
		t.Errorf("entry metadata = %+v", e.Metadata)
	}
}

func TestPullSync_Open_AdoptingANumberAnotherPullRequestHolds(t *testing.T) {
	f := newPGSFixture()
	f.gh.open = map[string][]model.GitHubPull{"feature": {{Number: 348, URL: "u"}}}
	f.store.openedErrs = []error{fmt.Errorf("storing: %w", model.ErrAlreadyExists)}
	f.sync(t)
	e := f.wantError(t, f.pr.ID, "pull_request_github_refused")
	if e.detail != "GitHub pull request #348 already belongs to another pull request here" || e.next != nil {
		t.Errorf("stored = %+v", e)
	}
	if got := f.act.only(t, "pull_request.github_open"); got.ErrorKey != "pull_request_github_refused" {
		t.Errorf("entry = %+v", got)
	}
}

func TestPullSync_Open_CreateRepeatedAfterACrash(t *testing.T) {
	f := newPGSFixture()
	boom := errors.New("connection reset")
	f.store.openedErrs = []error{boom}
	if _, err := f.svc().SyncRepository(context.Background(), f.repo, f.gh, ""); !errors.Is(err, boom) {
		t.Fatalf("first run: err = %v, want the store's", err)
	}
	f.sync(t)
	if len(f.gh.created) != 1 {
		t.Errorf("creates = %d, want 1 in all", len(f.gh.created))
	}
	if len(f.store.opened) != 1 || f.store.opened[0].number != 41 || f.store.opened[0].ev.Metadata["adopted"] != true {
		t.Errorf("opened = %+v, want #41 adopted", f.store.opened)
	}
}

func TestPullSync_Open_ExistsRefusalListsAgain(t *testing.T) {
	f := newPGSFixture()
	f.gh.lists = [][]model.GitHubPull{nil, {{Number: 77, URL: "https://github.com/acme/api/pull/77"}}}
	f.gh.createErrs = []error{pgsRefusal("A pull request already exists for acme:feature.")}
	f.sync(t)
	if len(f.gh.listed) != 2 || len(f.gh.created) != 1 {
		t.Errorf("lists %d, creates %d; want 2 and 1", len(f.gh.listed), len(f.gh.created))
	}
	if len(f.store.opened) != 1 || f.store.opened[0].number != 77 || f.store.opened[0].ev.Metadata["adopted"] != true {
		t.Errorf("opened = %+v, want #77 adopted", f.store.opened)
	}
	t.Run("not found again", func(t *testing.T) {
		f := newPGSFixture()
		f.gh.createErrs = []error{pgsRefusal("A pull request already exists for acme:feature.")}
		f.gh.lists = [][]model.GitHubPull{nil, nil}
		f.sync(t)
		e := f.wantError(t, f.pr.ID, "pull_request_github_refused")
		if e.detail != "A pull request already exists for acme:feature." {
			t.Errorf("detail = %q", e.detail)
		}
	})
}

// A pull request closed in Weaver after the run listed it is read again
// before the create: no GitHub pull request is made for it.
func TestPullSync_Open_ClosedBeforeTheCreateIsNotCreated(t *testing.T) {
	f := newPGSFixture()
	f.gh.onList = func() { f.closeInWeaver(f.stored(f.pr.ID)) }
	f.sync(t)
	if len(f.gh.created) != 0 || len(f.gh.closed) != 0 {
		t.Errorf("created %+v, closed %v; want neither", f.gh.created, f.gh.closed)
	}
	if got := f.stored(f.pr.ID); got.State != model.PullRequestClosed || got.GitHubNumber != nil || got.GitHubErrorKey != nil {
		t.Errorf("row = state %s, number %v, error %v; want closed, unnumbered, no error", got.State, got.GitHubNumber, got.GitHubErrorKey)
	}
	if f.store.reads != 1 {
		t.Errorf("reads before the create = %d, want 1", f.store.reads)
	}

	t.Run("an adopted pull request is not closed on GitHub", func(t *testing.T) {
		f := newPGSFixture()
		f.gh.open = map[string][]model.GitHubPull{"feature": {{Number: 348, URL: "u"}}}
		f.gh.onList = func() { f.closeInWeaver(f.stored(f.pr.ID)) }
		f.sync(t)
		if len(f.gh.closed) != 0 || len(f.store.opened) != 0 {
			t.Errorf("closed %v, opened %+v; want neither: someone else made #348", f.gh.closed, f.store.opened)
		}
		if got := f.stored(f.pr.ID); got.GitHubNumber != nil || got.GitHubErrorKey != nil {
			t.Errorf("row = number %v, error %v; want neither", got.GitHubNumber, got.GitHubErrorKey)
		}
	})
	t.Run("a failed read is an error and creates nothing", func(t *testing.T) {
		f := newPGSFixture()
		f.store.getErr = errors.New("db down")
		if _, err := f.svc().SyncRepository(context.Background(), f.repo, f.gh, ""); !errors.Is(err, f.store.getErr) {
			t.Errorf("err = %v, want the read's", err)
		}
		if len(f.gh.created) != 0 {
			t.Errorf("created = %+v, want none", f.gh.created)
		}
	})
}

// A pull request closed in Weaver while GitHub creates its pull request: the
// store refuses the number, the created pull request is closed on GitHub, and
// the next run leaves the closed one closed.
func TestPullSync_Open_ClosedDuringTheCreateClosesTheGitHubPullRequest(t *testing.T) {
	f := newPGSFixture()
	f.gh.onCreate = func() { f.closeInWeaver(f.stored(f.pr.ID)) }
	f.sync(t)
	if len(f.gh.created) != 1 || len(f.gh.closed) != 1 || f.gh.closed[0] != 41 {
		t.Fatalf("created %+v, closed %v; want #41 created then closed", f.gh.created, f.gh.closed)
	}
	if got := f.stored(f.pr.ID); got.State != model.PullRequestClosed || got.GitHubNumber != nil || got.GitHubErrorKey != nil {
		t.Errorf("row = state %s, number %v, error %v; want closed, unnumbered, no error", got.State, got.GitHubNumber, got.GitHubErrorKey)
	}
	if len(f.store.opened) != 0 || len(f.store.errorsSet) != 0 {
		t.Errorf("opened %+v, errors %+v; want nothing stored", f.store.opened, f.store.errorsSet)
	}

	// The next run, with GitHub's feed showing #41 open, reopens nothing.
	f.gh.onCreate = nil
	f.gh.feed = []model.GitHubPull{{Number: 41, State: "open", HeadRef: "feature", BaseRef: "main", HeadSHA: pgsHash("a"), UpdatedAt: f.now}}
	f.gh.feedETag = "etag-2"
	if _, err := f.svc().SyncRepository(context.Background(), f.repo, f.gh, "etag-1"); err != nil {
		t.Fatalf("second run: %v", err)
	}
	if len(f.store.states) != 0 || f.stored(f.pr.ID).State != model.PullRequestClosed {
		t.Errorf("states = %+v, row %s; want the Close kept", f.store.states, f.stored(f.pr.ID).State)
	}
	if len(f.gh.created) != 1 {
		t.Errorf("creates = %d, want still 1", len(f.gh.created))
	}

	t.Run("a failed close is logged and fails nothing", func(t *testing.T) {
		f := newPGSFixture()
		f.gh.onCreate = func() { f.closeInWeaver(f.stored(f.pr.ID)) }
		f.gh.closeErr = fmt.Errorf("patching: %w", vcs.ErrRateLimited)
		var buf bytes.Buffer
		ctx := zerolog.New(&buf).WithContext(context.Background())
		if _, err := f.svc().SyncRepository(ctx, f.repo, f.gh, ""); err != nil {
			t.Fatalf("SyncRepository = %v, want no error", err)
		}
		out := buf.String()
		if strings.Count(out, `"level":"warn"`) != 1 || !strings.Contains(out, f.repo.ID.String()) ||
			!strings.Contains(out, `"github_number":41`) {
			t.Errorf("log = %s, want one warning naming the repository and #41", out)
		}
		if got := f.stored(f.pr.ID); got.GitHubNumber != nil || got.GitHubErrorKey != nil {
			t.Errorf("row = number %v, error %v; want neither", got.GitHubNumber, got.GitHubErrorKey)
		}
	})
}

// landed makes the fixture's head an ancestor of GitHub's main, for a branch
// that once had commits of its own (a merge base is stored).
func (f *pgsFixture) landed() {
	f.mirror.mergeBases[pgsHash("a")+" "+pgsHash("c")] = pgsHash("a")
	mb := pgsHash("5")
	f.pr.MergeBase = &mb
}

func TestPullSync_Open_HeadAlreadyOnGitHubsBaseIsMerged(t *testing.T) {
	f := newPGSFixture()
	f.landed()
	f.storeError(f.pr.ID, model.SendErrNoWriteAccess, pgsHash("a"), 1, nil)
	f.sync(t)
	f.wantNoGitHub(t)
	if len(f.store.merged) != 1 {
		t.Fatalf("merged = %+v, want one", f.store.merged)
	}
	m := f.store.merged[0]
	if m.id != f.pr.ID || m.landed != pgsHash("a") || !m.at.Equal(f.now) {
		t.Errorf("merged = %+v", m)
	}
	want := map[string]any{"commit": pgsHash("a"), "head": pgsHash("a"), "base": "main", "via": "github"}
	if m.ev == nil || m.ev.EventType != model.PullRequestEventMerged || m.ev.ActorID != nil || fmt.Sprint(m.ev.Metadata) != fmt.Sprint(want) {
		t.Errorf("event = %+v, want merged %v with no actor", m.ev, want)
	}
	if len(f.mirrorSync.ids) != 1 || f.mirrorSync.ids[0] != f.repo.ID {
		t.Errorf("mirror syncs = %v, want the repository", f.mirrorSync.ids)
	}
	if len(f.sends.requested) != 0 {
		t.Errorf("sends requested = %+v", f.sends.requested)
	}
	t.Run("a lost race still asks for the mirror", func(t *testing.T) {
		f := newPGSFixture()
		f.landed()
		f.store.mergedLost = true
		f.sync(t)
		if len(f.mirrorSync.ids) != 1 {
			t.Errorf("mirror syncs = %v", f.mirrorSync.ids)
		}
	})
	t.Run("a branch that never left its base is not merged", func(t *testing.T) {
		f := newPGSFixture()
		f.landed()
		f.pr.MergeBase = nil
		f.gh.createErrs = []error{pgsRefusal("No commits between main and feature")}
		f.sync(t)
		if len(f.store.merged) != 0 || len(f.mirrorSync.ids) != 0 {
			t.Errorf("merged %+v, mirror syncs %v; want neither", f.store.merged, f.mirrorSync.ids)
		}
		if len(f.gh.created) != 1 {
			t.Errorf("creates = %d, want the steps run on", len(f.gh.created))
		}
		f.wantError(t, f.pr.ID, "pull_request_nothing_to_merge")
	})
}

func TestPullSync_Open_NothingToMerge(t *testing.T) {
	f := newPGSFixture()
	f.gh.createErrs = []error{pgsRefusal("No commits between main and feature")}
	f.sync(t)
	e := f.wantError(t, f.pr.ID, "pull_request_nothing_to_merge")
	if e.next != nil {
		t.Errorf("next attempt = %v, want none (a person must cure it)", e.next)
	}
}

func TestPullSync_Open_BaseNotOnGitHub(t *testing.T) {
	f := newPGSFixture()
	f.mirror.tips["main"] = [2]string{pgsHash("b"), ""}
	f.sync(t)
	f.wantNoGitHub(t)
	e := f.wantError(t, f.pr.ID, "pull_request_base_not_on_github")
	if e.next != nil || e.detail != "" {
		t.Errorf("stored = %+v", e)
	}
	t.Run("the branch is sent first", func(t *testing.T) {
		f := newPGSFixture()
		f.mirror.tips["main"] = [2]string{pgsHash("b"), ""}
		f.sends.relation["feature"] = model.SendRelationNew
		f.sync(t)
		if len(f.sends.requested) != 1 || len(f.store.errorsSet) != 0 {
			t.Errorf("requested %d, errors %+v; want a send and no error yet", len(f.sends.requested), f.store.errorsSet)
		}
	})
}

func TestPullSync_Open_Diverged(t *testing.T) {
	f := newPGSFixture()
	f.sends.relation["feature"] = model.SendRelationDiverged
	f.sync(t)
	f.wantNoGitHub(t)
	if len(f.sends.requested) != 0 {
		t.Errorf("sends requested = %+v", f.sends.requested)
	}
	if e := f.wantError(t, f.pr.ID, model.SendErrDiverged); e.next != nil {
		t.Errorf("next attempt = %v", e.next)
	}
}

func TestPullSync_Open_ProviderUnsupported(t *testing.T) {
	f := newPGSFixture()
	f.sends.relation["feature"] = ""
	f.sends.blocked["feature"] = model.SendErrProviderUnsupported
	f.sync(t)
	f.wantNoGitHub(t)
	f.wantError(t, f.pr.ID, model.SendErrProviderUnsupported)
}

func TestPullSync_Open_FailedSendIsReadNotRepeated(t *testing.T) {
	f := newPGSFixture()
	f.sends.relation["feature"] = model.SendRelationAhead
	key := model.SendErrNoWriteAccess
	f.sends.latest["feature"] = &model.RepoSend{
		Branch: "feature", Commit: pgsHash("a"), State: model.RepoSendFailed, ErrorKey: &key,
		Detail: "Permission to acme/api denied", RequestedAt: f.now.Add(-time.Minute),
	}
	f.sync(t)
	if len(f.sends.requested) != 0 {
		t.Errorf("sends requested = %+v, want none", f.sends.requested)
	}
	e := f.wantError(t, f.pr.ID, model.SendErrNoWriteAccess)
	if e.detail != "Permission to acme/api denied" || e.next != nil {
		t.Errorf("stored = %+v", e)
	}
	// The next run waits for a person.
	f.sync(t)
	if len(f.sends.requested) != 0 || len(f.store.errorsSet) != 1 {
		t.Errorf("second run: requested %d, errors %d; want 0 and 1", len(f.sends.requested), len(f.store.errorsSet))
	}

	t.Run("a failed send of another commit is not this head's", func(t *testing.T) {
		f := newPGSFixture()
		f.sends.relation["feature"] = model.SendRelationAhead
		f.sends.latest["feature"] = &model.RepoSend{Commit: pgsHash("9"), State: model.RepoSendFailed, ErrorKey: &key}
		f.sync(t)
		if len(f.sends.requested) != 1 || len(f.store.errorsSet) != 0 {
			t.Errorf("requested %d, errors %+v; want a send", len(f.sends.requested), f.store.errorsSet)
		}
	})
}

func TestPullSync_Open_PersonCureWaitsForANewHeadOrTryAgain(t *testing.T) {
	stored := func() *pgsFixture {
		f := newPGSFixture()
		f.storeError(f.pr.ID, "pull_request_github_forbidden", pgsHash("a"), 1, nil)
		return f
	}
	f := stored()
	f.sync(t)
	f.wantNoGitHub(t)
	if len(f.store.errorsSet) != 0 || len(f.store.cleared) != 0 {
		t.Errorf("errors %+v, cleared %v; want the row left alone", f.store.errorsSet, f.store.cleared)
	}

	t.Run("the head moved", func(t *testing.T) {
		f := stored()
		h := pgsHash("e")
		f.pr.HeadCommit = &h
		f.sync(t)
		if len(f.gh.created) != 1 || len(f.store.opened) != 1 {
			t.Errorf("creates %d, opened %d; want the step run again", len(f.gh.created), len(f.store.opened))
		}
	})
	t.Run("Try again", func(t *testing.T) {
		f := stored()
		if err := f.store.ClearGitHubError(context.Background(), f.pr.ID); err != nil {
			t.Fatal(err)
		}
		f.sync(t)
		if len(f.gh.created) != 1 || len(f.store.opened) != 1 {
			t.Errorf("creates %d, opened %d; want the step run again", len(f.gh.created), len(f.store.opened))
		}
	})
}

func TestPullSync_Open_SendFailureCuredElsewhereIsCleared(t *testing.T) {
	for _, key := range []string{model.SendErrNoWriteAccess, model.SendErrNoCredential} {
		t.Run(key, func(t *testing.T) {
			f := newPGSFixture()
			f.storeError(f.pr.ID, key, pgsHash("a"), 1, nil)
			// GitHub has the head: a Send pressed by hand went through.
			f.sync(t)
			if len(f.store.cleared) != 1 || len(f.store.opened) != 1 {
				t.Errorf("cleared %v, opened %d; want the error cleared and the pull request created", f.store.cleared, len(f.store.opened))
			}
		})
	}
	t.Run("not while GitHub still lacks the head", func(t *testing.T) {
		f := newPGSFixture()
		f.sends.relation["feature"] = model.SendRelationAhead
		f.storeError(f.pr.ID, model.SendErrNoWriteAccess, pgsHash("a"), 1, nil)
		f.sync(t)
		if len(f.store.cleared) != 0 || len(f.sends.requested) != 0 {
			t.Errorf("cleared %v, requested %d; want the row left alone", f.store.cleared, len(f.sends.requested))
		}
	})
	t.Run("not another step's failure", func(t *testing.T) {
		f := newPGSFixture()
		f.storeError(f.pr.ID, "pull_request_github_forbidden", pgsHash("a"), 1, nil)
		f.sync(t)
		if len(f.store.cleared) != 0 {
			t.Errorf("cleared %v, want the row left alone", f.store.cleared)
		}
	})
}

func TestPullSync_Open_KeyedRefusalSkipsThePullRequest(t *testing.T) {
	t.Run("reading the relation", func(t *testing.T) {
		f := newPGSFixture()
		second := f.addPR("b2", pgsHash("a"))
		f.sends.relErr["feature"] = errSendMirrorUnavailable()
		f.sync(t)
		if len(f.store.opened) != 1 || f.store.opened[0].id != second.ID || len(f.store.errorsSet) != 0 {
			t.Errorf("opened %+v, errors %+v; want only the second created and nothing stored", f.store.opened, f.store.errorsSet)
		}
	})
	t.Run("requesting the send", func(t *testing.T) {
		f := newPGSFixture()
		f.sends.relation["feature"] = model.SendRelationAhead
		f.sends.requestErr = model.NewKeyedError(model.ErrValidation, "invalid_ref", "invalid ref", nil)
		f.sync(t)
		if len(f.store.errorsSet) != 0 || len(f.store.cleared) != 0 {
			t.Errorf("errors %+v, cleared %v; want nothing stored", f.store.errorsSet, f.store.cleared)
		}
	})
}

func TestPullSync_Open_GitHubFailureKeys(t *testing.T) {
	tests := []struct {
		err        error
		key        string
		detail     string
		personCure bool
	}{
		{&vcsgithub.PullError{Kind: vcs.ErrPullsForbidden, Message: "pull_requests=write"}, "pull_request_github_forbidden", "pull_requests=write", true},
		{pgsRefusal("Validation Failed: base invalid"), "pull_request_github_refused", "Validation Failed: base invalid", true},
		{fmt.Errorf("x: %w", vcs.ErrAuth), model.SourceRepoErrAuthFailed, "", true},
		{fmt.Errorf("x: %w", vcs.ErrNotFound), model.SourceRepoErrNotFound, "", true},
		{fmt.Errorf("x: %w", vcs.ErrNoToken), model.SendErrNoCredential, "", true},
		{fmt.Errorf("x: %w", vcs.ErrInstallationGone), model.SourceRepoErrAppUnavailable, "", true},
		{fmt.Errorf("x: %w", vcs.ErrRateLimited), model.SourceRepoErrRateLimited, "", false},
		{errors.New("502 bad gateway"), model.SourceRepoErrFetchFailed, "", false},
		{fmt.Errorf("request: %w", context.DeadlineExceeded), model.SourceRepoErrFetchFailed, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.key+" from "+tt.err.Error(), func(t *testing.T) {
			f := newPGSFixture()
			f.gh.createErrs = []error{tt.err}
			f.sync(t)
			e := f.wantError(t, f.pr.ID, tt.key)
			if e.detail != tt.detail {
				t.Errorf("detail = %q, want %q", e.detail, tt.detail)
			}
			if tt.personCure != (e.next == nil) {
				t.Errorf("next attempt = %v; person must cure: %v", e.next, tt.personCure)
			}
			if got := f.act.only(t, "pull_request.github_open"); got.Outcome != model.ServerLogOutcomeError || got.ErrorKey != tt.key {
				t.Errorf("entry = %+v", got)
			}
		})
	}
	t.Run("a failed list is stored too", func(t *testing.T) {
		f := newPGSFixture()
		f.gh.listErr = fmt.Errorf("x: %w", vcs.ErrAuth)
		f.sync(t)
		f.wantError(t, f.pr.ID, model.SourceRepoErrAuthFailed)
		if len(f.gh.created) != 0 {
			t.Errorf("created = %+v", f.gh.created)
		}
	})
}

func TestPullSync_Open_CancelledStoresNothing(t *testing.T) {
	f := newPGSFixture()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	f.gh.createErrs = []error{fmt.Errorf("post: %w", context.Canceled)}
	if _, err := f.svc().SyncRepository(ctx, f.repo, f.gh, ""); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled", err)
	}
	if len(f.store.errorsSet) != 0 {
		t.Errorf("errors stored = %+v, want none", f.store.errorsSet)
	}
}

func TestPullSync_Open_BackoffEndsAtAnHour(t *testing.T) {
	f := newPGSFixture()
	f.gh.createErrs = []error{errors.New("boom")}
	f.sync(t)
	e := f.wantError(t, f.pr.ID, model.SourceRepoErrFetchFailed)
	if e.next == nil || !e.next.Equal(f.now.Add(time.Minute)) {
		t.Errorf("next attempt = %v, want a minute on", e.next)
	}
	// Nothing is tried before that time.
	f.now = f.now.Add(59 * time.Second)
	f.sync(t)
	if len(f.gh.created) != 1 || len(f.gh.listed) != 1 || len(f.store.errorsSet) != 1 {
		t.Errorf("before the next attempt: lists %d, creates %d, errors %d; want 1, 1, 1",
			len(f.gh.listed), len(f.gh.created), len(f.store.errorsSet))
	}

	for _, tt := range []struct {
		attempt int
		want    time.Duration
	}{{2, 5 * time.Minute}, {3, 30 * time.Minute}, {4, time.Hour}, {9, time.Hour}} {
		t.Run(fmt.Sprintf("attempt %d", tt.attempt), func(t *testing.T) {
			f := newPGSFixture()
			due := f.now
			f.storeError(f.pr.ID, model.SourceRepoErrFetchFailed, pgsHash("a"), tt.attempt-1, &due)
			f.gh.createErrs = []error{errors.New("boom")}
			f.sync(t)
			e := f.wantError(t, f.pr.ID, model.SourceRepoErrFetchFailed)
			if e.next == nil || !e.next.Equal(f.now.Add(tt.want)) {
				t.Errorf("next attempt = %v, want %v on", e.next, tt.want)
			}
			if got := f.stored(f.pr.ID).GitHubAttempts; got != tt.attempt {
				t.Errorf("attempts = %d, want %d", got, tt.attempt)
			}
		})
	}

	t.Run("a new head starts the count again", func(t *testing.T) {
		f := newPGSFixture()
		later := f.now.Add(time.Hour)
		f.storeError(f.pr.ID, model.SourceRepoErrFetchFailed, pgsHash("9"), 5, &later)
		f.gh.createErrs = []error{errors.New("boom")}
		f.sync(t)
		e := f.wantError(t, f.pr.ID, model.SourceRepoErrFetchFailed)
		if e.next == nil || !e.next.Equal(f.now.Add(time.Minute)) {
			t.Errorf("next attempt = %v, want a minute on", e.next)
		}
		if got := f.stored(f.pr.ID).GitHubAttempts; got != 1 {
			t.Errorf("attempts = %d, want 1", got)
		}
	})
	t.Run("a rate limit", func(t *testing.T) {
		f := newPGSFixture()
		f.gh.createErrs = []error{fmt.Errorf("x: %w", vcs.ErrRateLimited)}
		f.sync(t)
		if e := f.wantError(t, f.pr.ID, model.SourceRepoErrRateLimited); e.next == nil || !e.next.Equal(f.now.Add(time.Minute)) {
			t.Errorf("next attempt = %v", e.next)
		}
	})
	for _, key := range []string{model.SendErrTimeout, model.SendErrFailed} {
		t.Run("a failed send's "+key, func(t *testing.T) {
			f := newPGSFixture()
			f.sends.relation["feature"] = model.SendRelationAhead
			k := key
			f.sends.latest["feature"] = &model.RepoSend{Commit: pgsHash("a"), State: model.RepoSendFailed, ErrorKey: &k,
				Detail: "timed out", RequestedAt: f.now.Add(-time.Minute)}
			f.sync(t)
			e := f.wantError(t, f.pr.ID, key)
			if e.detail != "timed out" || e.next == nil || !e.next.Equal(f.now.Add(time.Minute)) {
				t.Errorf("stored = %+v", e)
			}
			if len(f.sends.requested) != 0 {
				t.Fatalf("sends requested = %d, want none yet", len(f.sends.requested))
			}

			// Once due, the branch is sent again, and the error stays while the
			// send runs, so the back-off keeps counting.
			f.now = f.now.Add(time.Minute)
			f.sync(t)
			if len(f.sends.requested) != 1 || len(f.store.cleared) != 0 {
				t.Fatalf("requested %d, cleared %v; want one send and the error kept", len(f.sends.requested), f.store.cleared)
			}
			f.sends.blocked["feature"] = model.SendErrInProgress
			f.sync(t)
			if len(f.store.cleared) != 0 {
				t.Errorf("cleared %v while the retry runs; want the error kept", f.store.cleared)
			}

			// That send fails too: it is read as the second attempt.
			f.sends.blocked["feature"] = ""
			f.sends.latest["feature"] = &model.RepoSend{Commit: pgsHash("a"), State: model.RepoSendFailed, ErrorKey: &k, RequestedAt: f.now}
			f.now = f.now.Add(time.Minute)
			f.sync(t)
			if len(f.sends.requested) != 1 {
				t.Errorf("sends requested = %d, want still 1", len(f.sends.requested))
			}
			if got := f.stored(f.pr.ID); got.GitHubAttempts != 2 || got.GitHubNextAttemptAt == nil || !got.GitHubNextAttemptAt.Equal(f.now.Add(5*time.Minute)) {
				t.Errorf("attempts %d, next %v; want 2 and five minutes on", got.GitHubAttempts, got.GitHubNextAttemptAt)
			}

			// Once GitHub has the head, the send's failure is cleared.
			f.now = f.now.Add(5 * time.Minute)
			f.sends.relation["feature"] = model.SendRelationSame
			f.sync(t)
			if len(f.store.cleared) != 1 || len(f.store.opened) != 1 {
				t.Errorf("cleared %v, opened %d; want the error cleared and the pull request created", f.store.cleared, len(f.store.opened))
			}
		})
	}
}

func TestPullSync_Open_CreatesAreCapped(t *testing.T) {
	f := newPGSFixture()
	for _, b := range []string{"b2", "b3", "b4", "b5"} {
		f.addPR(b, pgsHash("a"))
	}
	f.sync(t)
	if len(f.gh.created) != 3 || len(f.store.opened) != 3 {
		t.Errorf("creates %d, opened %d; want 3", len(f.gh.created), len(f.store.opened))
	}
	if len(f.store.errorsSet) != 0 {
		t.Errorf("errors stored = %+v, want none", f.store.errorsSet)
	}
	f.sync(t)
	if len(f.gh.created) != 5 || len(f.store.opened) != 5 {
		t.Errorf("after the second run: creates %d, opened %d; want 5", len(f.gh.created), len(f.store.opened))
	}
	t.Run("adoptions are not counted", func(t *testing.T) {
		f := newPGSFixture()
		f.gh.open = map[string][]model.GitHubPull{}
		for i, b := range []string{"b2", "b3", "b4", "b5"} {
			f.addPR(b, pgsHash("a"))
			if i < 2 {
				f.gh.open[b] = []model.GitHubPull{{Number: 100 + i, URL: "u"}}
			}
		}
		f.sync(t)
		if len(f.gh.created) != 3 || len(f.store.opened) != 5 {
			t.Errorf("creates %d, opened %d; want 3 and 5", len(f.gh.created), len(f.store.opened))
		}
	})
}

func TestPullSync_Open_StopsWhenSpent(t *testing.T) {
	f := newPGSFixture()
	f.gh.spent = func(int) bool { return true }
	f.sync(t)
	f.wantNoGitHub(t)
	if len(f.store.errorsSet) != 0 {
		t.Errorf("errors = %+v, want none", f.store.errorsSet)
	}
	t.Run("spent after the list", func(t *testing.T) {
		f := newPGSFixture()
		f.gh.spent = func(n int) bool { return n >= 1 }
		f.sync(t)
		if len(f.gh.listed) != 1 || len(f.gh.created) != 0 || len(f.store.errorsSet) != 0 {
			t.Errorf("lists %d, creates %d, errors %+v; want 1, 0, none", len(f.gh.listed), len(f.gh.created), f.store.errorsSet)
		}
	})
	t.Run("spent before listing again", func(t *testing.T) {
		f := newPGSFixture()
		f.gh.createErrs = []error{pgsRefusal("A pull request already exists for acme:feature.")}
		f.gh.spent = func(n int) bool { return n >= 2 }
		f.sync(t)
		if len(f.gh.listed) != 1 || len(f.store.errorsSet) != 0 {
			t.Errorf("lists %d, errors %+v; want 1 and none", len(f.gh.listed), f.store.errorsSet)
		}
	})
}

func TestPullSync_Update_SendsANewHead(t *testing.T) {
	withNumber := func() *pgsFixture {
		f := newPGSFixture()
		n, u := 7, "https://github.com/acme/api/pull/7"
		f.pr.GitHubNumber, f.pr.GitHubURL = &n, &u
		return f
	}
	f := withNumber()
	f.sends.relation["feature"] = model.SendRelationAhead
	f.sync(t)
	if len(f.sends.requested) != 1 || f.sends.requested[0].ID != f.pr.ID {
		t.Errorf("sends requested = %+v, want one", f.sends.requested)
	}
	f.wantNoGitHub(t)

	t.Run("new: a branch GitHub deleted is not pushed back", func(t *testing.T) {
		f := withNumber()
		f.sends.relation["feature"] = model.SendRelationNew
		f.sync(t)
		if len(f.sends.requested) != 0 || len(f.store.errorsSet) != 0 {
			t.Errorf("requested %+v, errors %+v; want neither", f.sends.requested, f.store.errorsSet)
		}
		f.wantNoGitHub(t)
	})
	t.Run("same", func(t *testing.T) {
		f := withNumber()
		f.sync(t)
		if len(f.sends.requested) != 0 || len(f.store.opened) != 0 {
			t.Errorf("requested %+v, opened %+v; want neither", f.sends.requested, f.store.opened)
		}
		f.wantNoGitHub(t)
	})
	t.Run("a failed send is read", func(t *testing.T) {
		f := withNumber()
		f.sends.relation["feature"] = model.SendRelationAhead
		k := model.SendErrBranchProtected
		f.sends.latest["feature"] = &model.RepoSend{Commit: pgsHash("a"), State: model.RepoSendFailed, ErrorKey: &k, Detail: "protected"}
		f.sync(t)
		if len(f.sends.requested) != 0 {
			t.Errorf("sends requested = %+v", f.sends.requested)
		}
		f.wantError(t, f.pr.ID, model.SendErrBranchProtected)
		f.sync(t)
		if len(f.store.errorsSet) != 1 {
			t.Errorf("errors stored = %d, want the row left alone", len(f.store.errorsSet))
		}
	})
	t.Run("a closed pull request is not sent", func(t *testing.T) {
		f := withNumber()
		f.sends.relation["feature"] = model.SendRelationAhead
		closedAt := f.now.Add(-time.Hour)
		f.pr.State, f.pr.ClosedAt = model.PullRequestClosed, &closedAt
		f.sync(t)
		if len(f.sends.requested) != 0 {
			t.Errorf("sends requested = %+v", f.sends.requested)
		}
	})
}

func TestPullSync_StepErrorsDoNotStopTheOthers(t *testing.T) {
	f := newPGSFixture()
	second := f.addPR("b2", pgsHash("a"))
	boom := errors.New("reading refs")
	f.sends.relErr["feature"] = boom
	_, err := f.svc().SyncRepository(context.Background(), f.repo, f.gh, "")
	if !errors.Is(err, boom) {
		t.Errorf("err = %v, want the relation's error", err)
	}
	if len(f.store.opened) != 1 || f.store.opened[0].id != second.ID {
		t.Errorf("opened = %+v, want the second pull request", f.store.opened)
	}
}

func TestPullSync_StoreFailures(t *testing.T) {
	t.Run("the list", func(t *testing.T) {
		f := newPGSFixture()
		f.store.listErr = errors.New("db down")
		if _, err := f.svc().SyncRepository(context.Background(), f.repo, f.gh, "e"); err == nil {
			t.Error("want an error")
		}
	})
	t.Run("an error that cannot be stored", func(t *testing.T) {
		f := newPGSFixture()
		f.sends.relation["feature"] = model.SendRelationDiverged
		f.store.setErr = errors.New("db down")
		if _, err := f.svc().SyncRepository(context.Background(), f.repo, f.gh, "e"); !errors.Is(err, f.store.setErr) {
			t.Errorf("err = %v", err)
		}
	})
	t.Run("the base's tips", func(t *testing.T) {
		f := newPGSFixture()
		f.mirror.tipsErr = errors.New("git died")
		if _, err := f.svc().SyncRepository(context.Background(), f.repo, f.gh, "e"); !errors.Is(err, f.mirror.tipsErr) {
			t.Errorf("err = %v", err)
		}
	})
	t.Run("the latest send", func(t *testing.T) {
		f := newPGSFixture()
		f.sends.relation["feature"] = model.SendRelationAhead
		f.sends.latestErr = errors.New("db down")
		if _, err := f.svc().SyncRepository(context.Background(), f.repo, f.gh, "e"); !errors.Is(err, f.sends.latestErr) {
			t.Errorf("err = %v", err)
		}
	})
}

func TestPullSync_CredentialFailed(t *testing.T) {
	f := newPGSFixture()
	withNumber := f.addPR("b2", pgsHash("b"))
	n := 7
	withNumber.GitHubNumber = &n
	already := f.addPR("b3", pgsHash("c"))
	f.storeError(already.ID, model.SendErrNoCredential, pgsHash("c"), 1, nil)
	noHead := f.addPR("b4", "")
	noHead.HeadCommit = nil
	closed := f.addPR("b5", pgsHash("d"))
	closed.State = model.PullRequestClosed

	if err := f.svc().CredentialFailed(context.Background(), f.repo, model.SendErrNoCredential); err != nil {
		t.Fatal(err)
	}
	byID := map[uuid.UUID]pgsError{}
	for _, e := range f.store.errorsSet {
		byID[e.id] = e
	}
	if len(f.store.errorsSet) != 2 {
		t.Errorf("errors stored = %+v, want two", f.store.errorsSet)
	}
	if e, ok := byID[f.pr.ID]; !ok || e.key != model.SendErrNoCredential || e.head == nil || *e.head != pgsHash("a") || e.next != nil {
		t.Errorf("first pull request: %+v", e)
	}
	if e, ok := byID[noHead.ID]; !ok || e.key != model.SendErrNoCredential || e.head != nil {
		t.Errorf("pull request without a head: %+v", e)
	}
	if got := f.stored(withNumber.ID); got.GitHubErrorKey != nil || got.GitHubNumber == nil || *got.GitHubNumber != 7 {
		t.Errorf("pull request with a number: key %v, number %v", got.GitHubErrorKey, got.GitHubNumber)
	}
	t.Run("an App that is unavailable", func(t *testing.T) {
		f := newPGSFixture()
		f.storeError(f.pr.ID, model.SendErrNoCredential, pgsHash("a"), 1, nil)
		if err := f.svc().CredentialFailed(context.Background(), f.repo, model.SourceRepoErrAppUnavailable); err != nil {
			t.Fatal(err)
		}
		if e := f.wantError(t, f.pr.ID, model.SourceRepoErrAppUnavailable); e.next != nil {
			t.Errorf("next attempt = %v, want none: a person must cure it", e.next)
		}
	})
	t.Run("the list fails", func(t *testing.T) {
		f := newPGSFixture()
		f.store.listErr = errors.New("db down")
		if err := f.svc().CredentialFailed(context.Background(), f.repo, model.SendErrNoCredential); !errors.Is(err, f.store.listErr) {
			t.Errorf("err = %v", err)
		}
	})
	t.Run("the store fails", func(t *testing.T) {
		f := newPGSFixture()
		f.store.setErr = errors.New("db down")
		if err := f.svc().CredentialFailed(context.Background(), f.repo, model.SendErrNoCredential); !errors.Is(err, f.store.setErr) {
			t.Errorf("err = %v", err)
		}
	})
}

// onGitHub gives pr GitHub pull request number, last read an hour ago at its
// head, with its mergeability read against GitHub's main (pgsHash("c")).
func (f *pgsFixture) onGitHub(pr *model.PullRequest, number int) {
	n, url, head := number, fmt.Sprintf("https://github.com/acme/api/pull/%d", number), *pr.HeadCommit
	mergeable, state, base := true, "clean", pgsHash("c")
	updated, synced := f.now.Add(-time.Hour), f.now.Add(-time.Hour)
	pr.GitHubNumber, pr.GitHubURL, pr.GitHubHead = &n, &url, &head
	pr.GitHubMergeable, pr.GitHubMergeableState, pr.GitHubCheckedBase = &mergeable, &state, &base
	pr.GitHubUpdatedAt, pr.GitHubSyncedAt = &updated, &synced
}

// closeInWeaver closes pr ten minutes ago.
func (f *pgsFixture) closeInWeaver(pr *model.PullRequest) {
	at := f.now.Add(-10 * time.Minute)
	pr.State, pr.ClosedAt = model.PullRequestClosed, &at
}

// feedRow is GitHub's row of pr in state, changed a minute ago at pr's GitHub
// head.
func (f *pgsFixture) feedRow(pr *model.PullRequest, state string) model.GitHubPull {
	return model.GitHubPull{
		Number: *pr.GitHubNumber, State: state, HeadSHA: *pr.GitHubHead,
		MergeableState: "unknown", UpdatedAt: f.now.Add(-time.Minute),
	}
}

// mergedRow is GitHub's row of pr merged two minutes ago at pgsHash("m").
func (f *pgsFixture) mergedRow(pr *model.PullRequest) model.GitHubPull {
	p := f.feedRow(pr, "closed")
	at := f.now.Add(-2 * time.Minute)
	p.Merged, p.MergedAt, p.MergeCommitSHA = true, &at, pgsHash("m")
	return p
}

// feedOf makes the change feed answer rows, fresh under etag-2.
func (f *pgsFixture) feedOf(rows ...model.GitHubPull) {
	f.gh.feed, f.gh.feedETag = rows, "etag-2"
}

// syncETag runs one sync from etag-1 and answers the ETag it gives back.
func (f *pgsFixture) syncETag(t *testing.T) string {
	t.Helper()
	etag, err := f.svc().SyncRepository(context.Background(), f.repo, f.gh, "etag-1")
	if err != nil {
		t.Fatalf("SyncRepository: %v", err)
	}
	return etag
}

// wantSystemMove fails unless the mover was called once, for item number, as
// the system merge actor without the transition's actions, with one
// schedule entry by the system key for item.
func (f *pgsFixture) wantSystemMove(t *testing.T, item *model.WorkItem) {
	t.Helper()
	if len(f.mover.calls) != 1 {
		t.Fatalf("mover calls = %+v, want one", f.mover.calls)
	}
	c := f.mover.calls[0]
	if !reflect.DeepEqual(c.info, systemMergeActor()) || c.projectKey != "PROJ" || c.number != item.ItemNumber {
		t.Errorf("call = info %+v key %q number %d; want the system merge actor, PROJ, %d", c.info, c.projectKey, c.number, item.ItemNumber)
	}
	if want := (UpdateWorkItemInput{Status: strPtr("done")}); !reflect.DeepEqual(c.input, want) {
		t.Errorf("input = %+v, want only the status, without the transition's actions", c.input)
	}
	e := f.act.only(t, "pull_request.item_move")
	if e.Trigger != model.ServerLogTriggerSchedule || e.ActorType != model.ServerLogActorSystemKey ||
		e.KeyName != "github-pull-requests" || e.Outcome != model.ServerLogOutcomeOK ||
		e.WorkItemID == nil || *e.WorkItemID != item.ID {
		t.Errorf("entry = %+v, want a schedule entry by the system key for the item", e)
	}
}

// wantEvent fails unless ev is eventType with metadata want and no actor.
func wantEvent(t *testing.T, ev *model.PullRequestEvent, eventType string, want map[string]any) {
	t.Helper()
	if ev == nil || ev.EventType != eventType || ev.ActorID != nil || fmt.Sprint(ev.Metadata) != fmt.Sprint(want) {
		t.Errorf("event = %+v, want %s %v with no actor", ev, eventType, want)
	}
}

func TestPullSync_Open_HeadAlreadyOnGitHubsBaseMovesItems(t *testing.T) {
	f := newPGSFixture()
	f.landed()
	item := f.linkItem(f.pr, 7, "review")
	f.sync(t)
	f.wantSystemMove(t, item)
	t.Run("a lost race moves nothing", func(t *testing.T) {
		f := newPGSFixture()
		f.landed()
		f.linkItem(f.pr, 7, "review")
		f.store.mergedLost = true
		f.sync(t)
		if len(f.mover.calls) != 0 || len(f.act.named("pull_request.item_move")) != 0 {
			t.Errorf("mover calls %+v, entries %+v; want none", f.mover.calls, f.act.all())
		}
	})
}

func TestPullSync_Mirror_MergedOnGitHub(t *testing.T) {
	f := newPGSFixture()
	f.onGitHub(f.pr, 41)
	item := f.linkItem(f.pr, 7, "review")
	row := f.mergedRow(f.pr)
	f.feedOf(row)
	if etag := f.syncETag(t); etag != "etag-2" {
		t.Errorf("etag = %q, want the feed's", etag)
	}
	if len(f.store.merged) != 1 {
		t.Fatalf("merged = %+v, want one", f.store.merged)
	}
	m := f.store.merged[0]
	if m.id != f.pr.ID || m.landed != pgsHash("m") || !m.at.Equal(*row.MergedAt) {
		t.Errorf("merged = %+v, want GitHub's merge commit and time", m)
	}
	wantEvent(t, m.ev, model.PullRequestEventMerged,
		map[string]any{"commit": pgsHash("m"), "head": pgsHash("a"), "base": "main", "via": "github"})
	if len(f.mirrorSync.ids) != 1 || f.mirrorSync.ids[0] != f.repo.ID {
		t.Errorf("mirror syncs = %v, want the repository", f.mirrorSync.ids)
	}
	f.wantSystemMove(t, item)
	recs := f.store.recordsOf(f.pr.ID)
	if len(recs) != 1 || recs[0].UpdatedAt == nil || !recs[0].UpdatedAt.Equal(row.UpdatedAt) ||
		recs[0].Head == nil || *recs[0].Head != pgsHash("a") || recs[0].MergeableRead {
		t.Errorf("records = %+v, want GitHub's head and updated_at, mergeability untouched", recs)
	}
	if len(f.gh.got) != 0 {
		t.Errorf("single reads = %v, want none for a merged pull request", f.gh.got)
	}

	t.Run("without merged_at the merge is stamped now", func(t *testing.T) {
		f := newPGSFixture()
		f.onGitHub(f.pr, 41)
		row := f.mergedRow(f.pr)
		row.MergedAt = nil
		f.feedOf(row)
		f.syncETag(t)
		if len(f.store.merged) != 1 || !f.store.merged[0].at.IsZero() {
			t.Errorf("merged = %+v, want one at the zero time", f.store.merged)
		}
	})
	t.Run("without a merge commit it waits for a later run", func(t *testing.T) {
		f := newPGSFixture()
		f.onGitHub(f.pr, 41)
		f.linkItem(f.pr, 7, "review")
		row := f.mergedRow(f.pr)
		row.MergeCommitSHA = ""
		f.feedOf(row)
		etag := f.syncETag(t)
		if len(f.store.merged) != 0 || len(f.store.records) != 0 || len(f.mover.calls) != 0 {
			t.Fatalf("merged %+v, records %+v, moves %+v; want nothing stored", f.store.merged, f.store.records, f.mover.calls)
		}
		if etag != "etag-1" {
			t.Errorf("etag = %q, want the stored one kept while a row waits", etag)
		}
		// GitHub fills the merge commit in under the same ETag: only the
		// kept ETag reads the row again.
		row.MergeCommitSHA = pgsHash("m")
		f.feedOf(row)
		if _, err := f.svc().SyncRepository(context.Background(), f.repo, f.gh, etag); err != nil {
			t.Fatal(err)
		}
		if len(f.store.merged) != 1 || f.store.merged[0].landed != pgsHash("m") || len(f.mover.calls) != 1 {
			t.Errorf("merged %+v, moves %d; want the merge on the next run", f.store.merged, len(f.mover.calls))
		}
	})
}

func TestPullSync_Mirror_LostRaceMovesNothing(t *testing.T) {
	f := newPGSFixture()
	f.onGitHub(f.pr, 41)
	f.linkItem(f.pr, 7, "review")
	f.store.mergedLost = true
	f.feedOf(f.mergedRow(f.pr))
	f.syncETag(t)
	if len(f.store.merged) != 1 {
		t.Fatalf("merged = %+v, want the one attempt", f.store.merged)
	}
	if len(f.mover.calls) != 0 || len(f.act.named("pull_request.item_move")) != 0 {
		t.Errorf("mover calls %+v, entries %+v; want none", f.mover.calls, f.act.all())
	}
	if len(f.mirrorSync.ids) != 1 {
		t.Errorf("mirror syncs = %v, want one still", f.mirrorSync.ids)
	}
}

func TestPullSync_Mirror_MergedWhileClosedInWeaver(t *testing.T) {
	f := newPGSFixture()
	f.onGitHub(f.pr, 41)
	f.closeInWeaver(f.pr)
	item := f.linkItem(f.pr, 7, "review")
	f.feedOf(f.mergedRow(f.pr))
	f.syncETag(t)
	if len(f.store.merged) != 1 || f.stored(f.pr.ID).State != model.PullRequestMerged {
		t.Fatalf("merged = %+v, state %q; want the closed pull request merged", f.store.merged, f.stored(f.pr.ID).State)
	}
	if len(f.store.states) != 0 {
		t.Errorf("state changes = %+v, want none", f.store.states)
	}
	f.wantSystemMove(t, item)
}

func TestPullSync_Mirror_ClosedOnGitHub(t *testing.T) {
	f := newPGSFixture()
	f.onGitHub(f.pr, 41)
	f.linkItem(f.pr, 7, "review")
	row := f.feedRow(f.pr, "closed")
	f.feedOf(row)
	f.syncETag(t)
	if len(f.store.states) != 1 {
		t.Fatalf("state changes = %+v, want one", f.store.states)
	}
	st := f.store.states[0]
	if st.id != f.pr.ID || st.from != model.PullRequestOpen || st.to != model.PullRequestClosed || st.by != nil {
		t.Errorf("state change = %+v, want open to closed by no one", st)
	}
	wantEvent(t, st.ev, model.PullRequestEventClosed, map[string]any{"via": "github"})
	if len(f.store.merged) != 0 || len(f.mover.calls) != 0 || len(f.gh.got) != 0 {
		t.Errorf("merged %+v, moves %+v, single reads %v; want none", f.store.merged, f.mover.calls, f.gh.got)
	}
	if recs := f.store.recordsOf(f.pr.ID); len(recs) != 1 || !recs[0].UpdatedAt.Equal(row.UpdatedAt) {
		t.Errorf("records = %+v, want GitHub's updated_at", recs)
	}
	t.Run("a pull request closed in both changes nothing but the read", func(t *testing.T) {
		f := newPGSFixture()
		f.onGitHub(f.pr, 41)
		f.closeInWeaver(f.pr)
		f.feedOf(f.feedRow(f.pr, "closed"))
		f.syncETag(t)
		if len(f.store.states) != 0 || len(f.store.recordsOf(f.pr.ID)) != 1 {
			t.Errorf("states %+v, records %+v; want only the read", f.store.states, f.store.records)
		}
	})
}

func TestPullSync_Mirror_ReopenedOnGitHub(t *testing.T) {
	f := newPGSFixture()
	f.onGitHub(f.pr, 41)
	f.closeInWeaver(f.pr)
	f.feedOf(f.feedRow(f.pr, "open"))
	f.syncETag(t)
	if len(f.store.states) != 1 {
		t.Fatalf("state changes = %+v, want one", f.store.states)
	}
	st := f.store.states[0]
	if st.from != model.PullRequestClosed || st.to != model.PullRequestOpen || st.by != nil {
		t.Errorf("state change = %+v, want closed to open by no one", st)
	}
	wantEvent(t, st.ev, model.PullRequestEventReopened, map[string]any{"via": "github"})
	if f.stored(f.pr.ID).State != model.PullRequestOpen || len(f.store.errorsSet) != 0 {
		t.Errorf("state %q, errors %+v; want open with none", f.stored(f.pr.ID).State, f.store.errorsSet)
	}

	t.Run("the session has another open pull request", func(t *testing.T) {
		f := newPGSFixture()
		f.onGitHub(f.pr, 41)
		f.closeInWeaver(f.pr)
		row := f.feedRow(f.pr, "open")
		f.feedOf(row)
		f.store.stateErr = fmt.Errorf("setting pull request state: %w", model.ErrAlreadyExists)
		f.syncETag(t)
		if f.stored(f.pr.ID).State != model.PullRequestClosed {
			t.Errorf("state = %q, want closed", f.stored(f.pr.ID).State)
		}
		f.wantError(t, f.pr.ID, "pull_request_reopen_blocked")
		if recs := f.store.recordsOf(f.pr.ID); len(recs) != 1 || !recs[0].UpdatedAt.Equal(row.UpdatedAt) {
			t.Errorf("records = %+v, want the read stored, so the row is not applied again", recs)
		}
	})
	t.Run("the branch has another open pull request", func(t *testing.T) {
		f := newPGSFixture()
		f.onGitHub(f.pr, 41)
		f.closeInWeaver(f.pr)
		other := f.addPR("feature", pgsHash("b"))
		f.onGitHub(other, 42)
		f.feedOf(f.feedRow(f.pr, "open"))
		f.syncETag(t)
		if len(f.store.states) != 0 || f.stored(f.pr.ID).State != model.PullRequestClosed {
			t.Errorf("state changes %+v, state %q; want it left closed", f.store.states, f.stored(f.pr.ID).State)
		}
		f.wantError(t, f.pr.ID, "pull_request_reopen_blocked")
	})
	t.Run("a reopen forgets an earlier block", func(t *testing.T) {
		f := newPGSFixture()
		f.onGitHub(f.pr, 41)
		f.closeInWeaver(f.pr)
		f.storeError(f.pr.ID, "pull_request_reopen_blocked", pgsHash("a"), 1, nil)
		f.feedOf(f.feedRow(f.pr, "open"))
		f.syncETag(t)
		if got := f.stored(f.pr.ID); got.State != model.PullRequestOpen || got.GitHubErrorKey != nil {
			t.Errorf("state %q, key %v; want open with the block forgotten", got.State, got.GitHubErrorKey)
		}
	})
	t.Run("a failed reopen is returned", func(t *testing.T) {
		f := newPGSFixture()
		f.onGitHub(f.pr, 41)
		f.closeInWeaver(f.pr)
		f.feedOf(f.feedRow(f.pr, "open"))
		f.store.stateErr = errors.New("db down")
		etag, err := f.svc().SyncRepository(context.Background(), f.repo, f.gh, "etag-1")
		if !errors.Is(err, f.store.stateErr) || etag != "etag-1" {
			t.Errorf("etag %q, err %v; want the stored ETag and the error", etag, err)
		}
	})
}

func TestPullSync_Mirror_OlderRowsAreSkipped(t *testing.T) {
	for name, ago := range map[string]time.Duration{"as old": time.Hour, "older": 2 * time.Hour} {
		t.Run(name, func(t *testing.T) {
			f := newPGSFixture()
			f.onGitHub(f.pr, 41)
			row := f.feedRow(f.pr, "closed")
			row.UpdatedAt = f.now.Add(-ago)
			unknown := model.GitHubPull{Number: 99, State: "closed", UpdatedAt: f.now}
			f.feedOf(row, unknown)
			f.syncETag(t)
			if len(f.store.states) != 0 || len(f.store.records) != 0 || f.stored(f.pr.ID).State != model.PullRequestOpen {
				t.Errorf("states %+v, records %+v; want nothing applied", f.store.states, f.store.records)
			}
		})
	}
	t.Run("a pull request never read is applied", func(t *testing.T) {
		f := newPGSFixture()
		f.onGitHub(f.pr, 41)
		f.pr.GitHubUpdatedAt = nil
		f.feedOf(f.feedRow(f.pr, "closed"))
		f.syncETag(t)
		if len(f.store.states) != 1 {
			t.Errorf("states = %+v, want the close", f.store.states)
		}
	})
}

func TestPullSync_Mirror_ETag(t *testing.T) {
	f := newPGSFixture()
	f.onGitHub(f.pr, 41)
	f.gh.feed = []model.GitHubPull{f.feedRow(f.pr, "closed")} // not modified: never read
	f.sync(t)
	if len(f.gh.feedETags) != 1 || f.gh.feedETags[0] != "etag-1" {
		t.Errorf("ETags sent = %v, want the stored one", f.gh.feedETags)
	}
	if len(f.store.states) != 0 || len(f.store.records) != 0 {
		t.Errorf("states %+v, records %+v; want nothing applied while not modified", f.store.states, f.store.records)
	}
	f.gh.feedETag = "etag-2"
	if etag := f.syncETag(t); etag != "etag-2" || len(f.store.states) != 1 {
		t.Errorf("etag %q, states %+v; want the new ETag and the close", etag, f.store.states)
	}

	t.Run("a failed store keeps the stored ETag", func(t *testing.T) {
		f := newPGSFixture()
		f.onGitHub(f.pr, 41)
		f.feedOf(f.feedRow(f.pr, "open"))
		f.store.recordErr = errors.New("db down")
		etag, err := f.svc().SyncRepository(context.Background(), f.repo, f.gh, "etag-1")
		if !errors.Is(err, f.store.recordErr) || etag != "etag-1" {
			t.Errorf("etag %q, err %v; want the stored ETag and the error", etag, err)
		}
	})
	t.Run("a failed feed keeps the stored ETag and reads nothing more", func(t *testing.T) {
		f := newPGSFixture()
		f.onGitHub(f.pr, 41)
		f.pr.GitHubMergeable = nil
		f.gh.feedErr = fmt.Errorf("list: %w", vcs.ErrAuth)
		etag, err := f.svc().SyncRepository(context.Background(), f.repo, f.gh, "etag-1")
		if !errors.Is(err, vcs.ErrAuth) || etag != "etag-1" {
			t.Errorf("etag %q, err %v; want the stored ETag and the feed's error", etag, err)
		}
		if len(f.gh.got) != 0 || len(f.store.errorsSet) != 0 {
			t.Errorf("single reads %v, errors %+v; want none", f.gh.got, f.store.errorsSet)
		}
	})
	t.Run("a spent session reads nothing", func(t *testing.T) {
		f := newPGSFixture()
		f.onGitHub(f.pr, 41)
		f.pr.GitHubMergeable = nil
		f.gh.spent = func(int) bool { return true }
		f.sync(t)
		if len(f.gh.feedETags) != 0 || len(f.gh.got) != 0 {
			t.Errorf("feed reads %v, single reads %v; want none", f.gh.feedETags, f.gh.got)
		}
	})
	t.Run("a cancelled run stores nothing", func(t *testing.T) {
		f := newPGSFixture()
		f.onGitHub(f.pr, 41)
		f.feedOf(f.feedRow(f.pr, "closed"))
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		etag, err := f.svc().SyncRepository(ctx, f.repo, f.gh, "etag-1")
		if !errors.Is(err, context.Canceled) || etag != "etag-1" {
			t.Errorf("etag %q, err %v; want the stored ETag and context.Canceled", etag, err)
		}
		if len(f.store.states) != 0 || len(f.store.records) != 0 {
			t.Errorf("states %+v, records %+v; want nothing stored", f.store.states, f.store.records)
		}
	})
}

func TestPullSync_Mirror_StaleMergeabilityIsReadAgain(t *testing.T) {
	// answer makes GitHub's single read of 41 answer it open at head, not
	// mergeable.
	answer := func(f *pgsFixture, head string, mergeable *bool) {
		f.gh.pulls = map[int]model.GitHubPull{41: {
			Number: 41, State: "open", HeadSHA: head, Mergeable: mergeable, MergeableState: "dirty",
			UpdatedAt: f.now.Add(-time.Minute),
		}}
	}
	no := false
	t.Run("a new head on GitHub", func(t *testing.T) {
		f := newPGSFixture()
		f.onGitHub(f.pr, 41)
		row := f.feedRow(f.pr, "open")
		row.HeadSHA = pgsHash("e")
		f.feedOf(row)
		answer(f, pgsHash("e"), &no)
		f.syncETag(t)
		if len(f.gh.got) != 1 || f.gh.got[0] != 41 {
			t.Fatalf("single reads = %v, want 41 once", f.gh.got)
		}
		recs := f.store.recordsOf(f.pr.ID)
		last := recs[len(recs)-1]
		if !last.MergeableRead || last.Mergeable == nil || *last.Mergeable || last.MergeableState == nil ||
			*last.MergeableState != "dirty" || last.CheckedBase == nil || *last.CheckedBase != pgsHash("c") ||
			last.Head == nil || *last.Head != pgsHash("e") {
			t.Errorf("last record = %+v, want the read's mergeability, its state, GitHub's base tip and the head", last)
		}
	})
	t.Run("GitHub's base moved", func(t *testing.T) {
		f := newPGSFixture()
		f.onGitHub(f.pr, 41)
		old := pgsHash("9")
		f.pr.GitHubCheckedBase = &old
		answer(f, pgsHash("a"), &no)
		f.sync(t)
		if len(f.gh.got) != 1 {
			t.Errorf("single reads = %v, want one", f.gh.got)
		}
	})
	t.Run("never read", func(t *testing.T) {
		f := newPGSFixture()
		f.onGitHub(f.pr, 41)
		f.pr.GitHubMergeable = nil
		answer(f, pgsHash("a"), &no)
		f.sync(t)
		if len(f.gh.got) != 1 {
			t.Errorf("single reads = %v, want one", f.gh.got)
		}
	})
	t.Run("fresh", func(t *testing.T) {
		f := newPGSFixture()
		f.onGitHub(f.pr, 41)
		f.sync(t)
		if len(f.gh.got) != 0 {
			t.Errorf("single reads = %v, want none", f.gh.got)
		}
	})
	t.Run("a null answer is stored and read again next run", func(t *testing.T) {
		f := newPGSFixture()
		f.onGitHub(f.pr, 41)
		f.pr.GitHubMergeable = nil
		answer(f, pgsHash("a"), nil)
		f.sync(t)
		got := f.stored(f.pr.ID)
		if got.GitHubMergeable != nil || got.GitHubCheckedBase == nil || *got.GitHubCheckedBase != pgsHash("c") {
			t.Errorf("stored mergeable %v, checked base %v; want null at GitHub's base tip", got.GitHubMergeable, got.GitHubCheckedBase)
		}
		f.sync(t)
		if len(f.gh.got) != 2 {
			t.Errorf("single reads = %v, want one per run", f.gh.got)
		}
	})
	t.Run("a merge read singly is recorded", func(t *testing.T) {
		f := newPGSFixture()
		f.onGitHub(f.pr, 41)
		f.pr.GitHubMergeable = nil
		item := f.linkItem(f.pr, 7, "review")
		f.gh.pulls = map[int]model.GitHubPull{41: f.mergedRow(f.pr)}
		f.sync(t)
		if len(f.store.merged) != 1 || f.store.merged[0].landed != pgsHash("m") {
			t.Fatalf("merged = %+v, want GitHub's merge", f.store.merged)
		}
		f.wantSystemMove(t, item)
	})
	t.Run("a close read singly is recorded", func(t *testing.T) {
		f := newPGSFixture()
		f.onGitHub(f.pr, 41)
		f.pr.GitHubMergeable = nil
		f.gh.pulls = map[int]model.GitHubPull{41: f.feedRow(f.pr, "closed")}
		f.sync(t)
		if len(f.store.states) != 1 || f.store.states[0].to != model.PullRequestClosed {
			t.Errorf("states = %+v, want the close", f.store.states)
		}
	})
	t.Run("a failed read is skipped", func(t *testing.T) {
		f := newPGSFixture()
		f.onGitHub(f.pr, 41)
		f.pr.GitHubMergeable = nil
		other := f.addPR("b2", pgsHash("b"))
		f.onGitHub(other, 42)
		other.GitHubMergeable = nil
		f.gh.getErr = map[int]error{41: errors.New("boom")}
		f.gh.pulls = map[int]model.GitHubPull{42: {Number: 42, State: "open", HeadSHA: pgsHash("b"), Mergeable: &no}}
		f.sync(t)
		if len(f.gh.got) != 2 {
			t.Errorf("single reads = %v, want both", f.gh.got)
		}
		if len(f.store.recordsOf(f.pr.ID)) != 0 || len(f.store.recordsOf(other.ID)) != 1 {
			t.Errorf("records = %+v, want only the second's", f.store.records)
		}
	})
	t.Run("a cancelled read stores nothing", func(t *testing.T) {
		f := newPGSFixture()
		f.onGitHub(f.pr, 41)
		f.pr.GitHubMergeable = nil
		answer(f, pgsHash("a"), &no)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		f.gh.onGet = func(int) { cancel() }
		_, err := f.svc().SyncRepository(ctx, f.repo, f.gh, "etag-1")
		if !errors.Is(err, context.Canceled) || len(f.store.records) != 0 {
			t.Errorf("err %v, records %+v; want context.Canceled and nothing stored", err, f.store.records)
		}
	})
}

func TestPullSync_Mirror_MergeabilityReadsAreCapped(t *testing.T) {
	f := newPGSFixture()
	f.onGitHub(f.pr, 41) // fresh: not read
	for i := 0; i < 15; i++ {
		pr := f.addPR(fmt.Sprintf("b%d", i), pgsHash("a"))
		f.onGitHub(pr, 100+i)
		pr.GitHubMergeable = nil
		// Minutes ago, a permutation of 1..15.
		at := f.now.Add(-time.Duration((i*7)%15+1) * time.Minute)
		pr.GitHubSyncedAt = &at
	}
	f.stored(f.store.rows[4].ID).GitHubSyncedAt = nil // b3, number 103: never read
	f.sync(t)
	want := []int{103, 102, 104, 106, 108, 110, 112, 114, 101, 105}
	if !reflect.DeepEqual(f.gh.got, want) {
		t.Errorf("single reads = %v, want %v (never read, then least recently read)", f.gh.got, want)
	}
	t.Run("they stop when the session is spent", func(t *testing.T) {
		f := newPGSFixture()
		f.onGitHub(f.pr, 41)
		f.pr.GitHubMergeable = nil
		other := f.addPR("b2", pgsHash("b"))
		f.onGitHub(other, 42)
		other.GitHubMergeable = nil
		f.gh.spent = func(n int) bool { return n >= 2 } // the feed and one read
		f.sync(t)
		if len(f.gh.got) != 1 {
			t.Errorf("single reads = %v, want one", f.gh.got)
		}
	})
}

func TestPullSync_Mirror_MovesSurviveACancelAfterTheMerge(t *testing.T) {
	run := func(t *testing.T, f *pgsFixture) {
		t.Helper()
		item := f.linkItem(f.pr, 7, "review")
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		f.store.onMerged = cancel
		etag, err := f.svc().SyncRepository(ctx, f.repo, f.gh, "etag-1")
		if !errors.Is(err, context.Canceled) || etag != "etag-1" {
			t.Errorf("etag %q, err %v; want the stored ETag and context.Canceled", etag, err)
		}
		f.wantSystemMove(t, item)
		if c := f.mover.calls[0]; c.ctxErr != nil {
			t.Errorf("the move ran on a done context: %v", c.ctxErr)
		}
		if len(f.mirrorSync.ids) != 1 {
			t.Errorf("mirror syncs = %v, want one", f.mirrorSync.ids)
		}
		if len(f.store.records) != 0 || len(f.store.errorsSet) != 0 {
			t.Errorf("records %+v, errors %+v; want nothing more stored", f.store.records, f.store.errorsSet)
		}
	}
	t.Run("a merge read from GitHub", func(t *testing.T) {
		f := newPGSFixture()
		f.onGitHub(f.pr, 41)
		f.feedOf(f.mergedRow(f.pr))
		run(t, f)
	})
	t.Run("a head already on GitHub's base", func(t *testing.T) {
		f := newPGSFixture()
		f.landed()
		f.addPR("b2", pgsHash("a")) // after f.pr: the run stops before it
		run(t, f)
		if len(f.store.opened) != 0 || len(f.gh.created) != 0 {
			t.Errorf("opened %+v, created %+v; want the run stopped", f.store.opened, f.gh.created)
		}
	})
}

func TestPullSync_Mirror_OpenOnBothSidesForgetsAReopenBlock(t *testing.T) {
	f := newPGSFixture()
	f.onGitHub(f.pr, 41)
	f.storeError(f.pr.ID, "pull_request_reopen_blocked", pgsHash("a"), 1, nil)
	f.feedOf(f.feedRow(f.pr, "open"))
	f.syncETag(t)
	if got := f.stored(f.pr.ID); got.GitHubErrorKey != nil || len(f.store.cleared) != 1 {
		t.Errorf("key %v, cleared %v; want the block forgotten", got.GitHubErrorKey, f.store.cleared)
	}
	t.Run("another stored error stays", func(t *testing.T) {
		f := newPGSFixture()
		f.onGitHub(f.pr, 41)
		f.storeError(f.pr.ID, model.SourceRepoErrFetchFailed, pgsHash("a"), 1, nil)
		f.feedOf(f.feedRow(f.pr, "open"))
		f.syncETag(t)
		if got := f.stored(f.pr.ID); got.GitHubErrorKey == nil || len(f.store.cleared) != 0 {
			t.Errorf("key %v, cleared %v; want it kept", got.GitHubErrorKey, f.store.cleared)
		}
	})
}

// A new head the feed reports leaves the stored mergeability NULL when no
// single read follows in the run, so the next run reads it.
func TestPullSync_Mirror_NewHeadWithoutAReadLeavesMergeabilityNull(t *testing.T) {
	f := newPGSFixture()
	f.onGitHub(f.pr, 41)
	row := f.feedRow(f.pr, "open")
	row.HeadSHA = pgsHash("e")
	f.feedOf(row)
	f.gh.spent = func(n int) bool { return n >= 1 } // spent once the feed is read
	f.syncETag(t)
	if len(f.gh.got) != 0 {
		t.Fatalf("single reads = %v, want none", f.gh.got)
	}
	got := f.stored(f.pr.ID)
	if got.GitHubHead == nil || *got.GitHubHead != pgsHash("e") ||
		got.GitHubMergeable != nil || got.GitHubMergeableState != nil || got.GitHubCheckedBase != nil {
		t.Errorf("stored head %v, mergeable %v, state %v, checked base %v; want the new head and NULL mergeability",
			got.GitHubHead, got.GitHubMergeable, got.GitHubMergeableState, got.GitHubCheckedBase)
	}
	f.gh.spent = nil
	f.gh.pulls = map[int]model.GitHubPull{41: {Number: 41, State: "open", HeadSHA: pgsHash("e")}}
	f.syncETag(t)
	if len(f.gh.got) != 1 {
		t.Errorf("single reads on the next run = %v, want one", f.gh.got)
	}
}

func TestPullSync_Mirror_LogsEachAppliedChange(t *testing.T) {
	// wantEntry fails unless the one mirror entry is change for pr, with
	// errorKey ("" for ok).
	wantEntry := func(t *testing.T, f *pgsFixture, change, errorKey string) {
		t.Helper()
		e := f.act.only(t, "pull_request.github_mirror")
		outcome := model.ServerLogOutcomeOK
		if errorKey != "" {
			outcome = model.ServerLogOutcomeError
		}
		if e.Kind != model.ServerLogKindAction || e.Trigger != model.ServerLogTriggerSchedule ||
			e.ActorType != model.ServerLogActorSystem || e.Outcome != outcome || e.ErrorKey != errorKey {
			t.Errorf("entry = %+v, want a schedule action by the system, outcome %s %q", e, outcome, errorKey)
		}
		if e.ProjectID == nil || *e.ProjectID != f.pr.ProjectID || e.Metadata["change"] != change ||
			e.Metadata["pull_request_id"] != f.pr.ID.String() || e.Metadata["repository_id"] != f.repo.ID.String() {
			t.Errorf("entry ids = %+v %v", e.ProjectID, e.Metadata)
		}
		if f.pr.GitHubNumber != nil && e.Metadata["number"] != *f.pr.GitHubNumber {
			t.Errorf("entry number = %v, want %d", e.Metadata["number"], *f.pr.GitHubNumber)
		}
	}
	t.Run("merged", func(t *testing.T) {
		f := newPGSFixture()
		f.onGitHub(f.pr, 41)
		f.feedOf(f.mergedRow(f.pr))
		f.syncETag(t)
		wantEntry(t, f, "merged", "")
	})
	t.Run("a lost race logs nothing", func(t *testing.T) {
		f := newPGSFixture()
		f.onGitHub(f.pr, 41)
		f.store.mergedLost = true
		f.feedOf(f.mergedRow(f.pr))
		f.syncETag(t)
		if got := f.act.named("pull_request.github_mirror"); len(got) != 0 {
			t.Errorf("entries = %+v, want none", got)
		}
	})
	t.Run("a head already on GitHub's base", func(t *testing.T) {
		f := newPGSFixture()
		f.landed()
		f.sync(t)
		wantEntry(t, f, "merged", "")
	})
	t.Run("closed", func(t *testing.T) {
		f := newPGSFixture()
		f.onGitHub(f.pr, 41)
		f.feedOf(f.feedRow(f.pr, "closed"))
		f.syncETag(t)
		wantEntry(t, f, "closed", "")
	})
	t.Run("reopened", func(t *testing.T) {
		f := newPGSFixture()
		f.onGitHub(f.pr, 41)
		f.closeInWeaver(f.pr)
		f.feedOf(f.feedRow(f.pr, "open"))
		f.syncETag(t)
		wantEntry(t, f, "reopened", "")
	})
	t.Run("reopen blocked", func(t *testing.T) {
		f := newPGSFixture()
		f.onGitHub(f.pr, 41)
		f.closeInWeaver(f.pr)
		f.store.stateErr = model.ErrAlreadyExists
		f.feedOf(f.feedRow(f.pr, "open"))
		f.syncETag(t)
		wantEntry(t, f, "reopened", "pull_request_reopen_blocked")
	})
	t.Run("a row that changes nothing logs nothing", func(t *testing.T) {
		f := newPGSFixture()
		f.onGitHub(f.pr, 41)
		closed := f.addPR("b2", pgsHash("b"))
		f.onGitHub(closed, 42)
		f.closeInWeaver(closed)
		older := f.addPR("b3", pgsHash("c"))
		f.onGitHub(older, 43)
		stale := f.feedRow(older, "closed")
		stale.UpdatedAt = f.now.Add(-2 * time.Hour)
		f.feedOf(f.feedRow(f.pr, "open"), f.feedRow(closed, "closed"), stale)
		f.syncETag(t)
		if got := f.act.named("pull_request.github_mirror"); len(got) != 0 {
			t.Errorf("entries = %+v, want none", got)
		}
	})
}
