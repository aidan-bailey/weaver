package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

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
	mergedLost bool // SetMerged answers false

	opened     []pgsOpened
	openedErrs []error // SetGitHubOpened answers these first, one per call

	errorsSet []pgsError
	setErr    error
	cleared   []uuid.UUID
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
	s.opened = append(s.opened, pgsOpened{id, number, url, head, ev})
	r.GitHubNumber, r.GitHubURL, r.GitHubHead = &number, &url, &head
	r.GitHubErrorKey, r.GitHubErrorDetail, r.GitHubErrorHead, r.GitHubAttempts, r.GitHubNextAttemptAt = nil, "", nil, 0, nil
	return true, nil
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
	spent      func(requests int) bool
	nextNumber int
}

type pgsCreate struct{ title, head, base, body string }

func (g *pgsSession) requests() int { return len(g.listed) + len(g.created) }

func (g *pgsSession) ListOpenByHead(_ context.Context, branch, base string) ([]model.GitHubPull, error) {
	g.listed = append(g.listed, [2]string{branch, base})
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

func (g *pgsSession) ListUpdated(context.Context, string) ([]model.GitHubPull, string, bool, error) {
	return nil, "", false, errors.New("the mirror step is not built yet")
}

func (g *pgsSession) Get(context.Context, int) (model.GitHubPull, error) {
	return model.GitHubPull{}, errors.New("the mirror step is not built yet")
}

func (g *pgsSession) Create(_ context.Context, title, head, base, body string) (model.GitHubPull, error) {
	g.created = append(g.created, pgsCreate{title, head, base, body})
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
	}
	f.pr = f.addPR("feature", pgsHash("a"))
	return f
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
	if n := f.gh.requests(); n != 0 {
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

func TestPullSync_NoCredential(t *testing.T) {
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

	if err := f.svc().NoCredential(context.Background(), f.repo); err != nil {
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
	t.Run("the list fails", func(t *testing.T) {
		f := newPGSFixture()
		f.store.listErr = errors.New("db down")
		if err := f.svc().NoCredential(context.Background(), f.repo); !errors.Is(err, f.store.listErr) {
			t.Errorf("err = %v", err)
		}
	})
	t.Run("the store fails", func(t *testing.T) {
		f := newPGSFixture()
		f.store.setErr = errors.New("db down")
		if err := f.svc().NoCredential(context.Background(), f.repo); !errors.Is(err, f.store.setErr) {
			t.Errorf("err = %v", err)
		}
	})
}
