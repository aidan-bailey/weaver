package workers

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/vcs"
	"github.com/aidan-bailey/weaver/internal/vcs/github"
)

var (
	isT0 = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	isT1 = isT0.Add(time.Minute)
	isT2 = isT0.Add(2 * time.Minute)
	isT3 = isT0.Add(3 * time.Minute)
)

type issueClaimArgs struct {
	staleBefore, anonStaleBefore time.Time
	allowAnonymous               bool
	lease                        time.Duration
}

type issueSaved struct {
	repoID, token uuid.UUID
	p             model.IssueSyncProgress
}

type fakeIssueStore struct {
	mu         sync.Mutex
	claims     []*model.IssueSyncClaim
	claimArgs  []issueClaimArgs
	events     []string
	progress   []issueSaved
	results    []model.IssueSyncResult
	resultFor  []uuid.UUID
	upIssues   [][]model.GitHubIssue
	upComments [][]model.GitHubIssueComment
	drifted    []model.GitHubIssueDrift
	driftLimit int
	replaced   map[int][]model.GitHubIssueComment
	marked     []int

	pruned     int64
	pruneErr   error
	claimErr   error
	saveErr    error // returned by SaveProgress once saveOK saves have succeeded
	saveOK     int
	recordErr  error
	upsertErr  error
	replaceErr error
	markErr    error
}

func newFakeIssueStore(claims ...*model.IssueSyncClaim) *fakeIssueStore {
	return &fakeIssueStore{claims: claims, replaced: map[int][]model.GitHubIssueComment{}}
}

func (s *fakeIssueStore) ClaimDue(_ context.Context, staleBefore, anonStaleBefore time.Time, allowAnonymous bool, lease time.Duration) (*model.IssueSyncClaim, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.events = append(s.events, "ClaimDue")
	s.claimArgs = append(s.claimArgs, issueClaimArgs{staleBefore, anonStaleBefore, allowAnonymous, lease})
	if s.claimErr != nil {
		return nil, s.claimErr
	}
	if len(s.claims) == 0 {
		return nil, nil
	}
	c := s.claims[0]
	s.claims = s.claims[1:]
	return c, nil
}

func (s *fakeIssueStore) SaveProgress(_ context.Context, repoID, token uuid.UUID, p model.IssueSyncProgress) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.events = append(s.events, "SaveProgress")
	if s.saveErr != nil && len(s.progress) >= s.saveOK {
		return s.saveErr
	}
	s.progress = append(s.progress, issueSaved{repoID, token, p})
	return nil
}

func (s *fakeIssueStore) RecordResult(_ context.Context, repoID, _ uuid.UUID, res model.IssueSyncResult) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.events = append(s.events, "RecordResult")
	if s.recordErr != nil {
		return s.recordErr
	}
	s.results = append(s.results, res)
	s.resultFor = append(s.resultFor, repoID)
	return nil
}

func (s *fakeIssueStore) UpsertIssues(_ context.Context, _ uuid.UUID, issues []model.GitHubIssue) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.events = append(s.events, "UpsertIssues")
	if s.upsertErr != nil {
		return s.upsertErr
	}
	s.upIssues = append(s.upIssues, issues)
	return nil
}

func (s *fakeIssueStore) UpsertComments(_ context.Context, _ uuid.UUID, comments []model.GitHubIssueComment) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.events = append(s.events, "UpsertComments")
	s.upComments = append(s.upComments, comments)
	return len(comments), nil
}

func (s *fakeIssueStore) ListDriftedIssues(_ context.Context, _ uuid.UUID, limit int) ([]model.GitHubIssueDrift, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.events = append(s.events, "ListDriftedIssues")
	s.driftLimit = limit
	return s.drifted, nil
}

func (s *fakeIssueStore) ReplaceThread(_ context.Context, _ uuid.UUID, number int, comments []model.GitHubIssueComment) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.events = append(s.events, "ReplaceThread")
	if s.replaceErr != nil {
		return s.replaceErr
	}
	s.replaced[number] = comments
	return nil
}

func (s *fakeIssueStore) MarkThreadSynced(_ context.Context, _ uuid.UUID, number int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.events = append(s.events, "MarkThreadSynced")
	if s.markErr != nil {
		return s.markErr
	}
	s.marked = append(s.marked, number)
	return nil
}

func (s *fakeIssueStore) PruneDeleted(context.Context) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.events = append(s.events, "PruneDeleted")
	return s.pruned, s.pruneErr
}

func (s *fakeIssueStore) count(event string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, e := range s.events {
		if e == event {
			n++
		}
	}
	return n
}

func (s *fakeIssueStore) lastProgress(t *testing.T) model.IssueSyncProgress {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.progress) == 0 {
		t.Fatal("no progress was saved")
	}
	return s.progress[len(s.progress)-1].p
}

func (s *fakeIssueStore) lastClaimArgs() issueClaimArgs {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.claimArgs[len(s.claimArgs)-1]
}

func (s *fakeIssueStore) singleResult(t *testing.T) model.IssueSyncResult {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.results) != 1 {
		t.Fatalf("recorded %d results, want 1: %+v", len(s.results), s.results)
	}
	return s.results[0]
}

type issueQueryRecord struct {
	q     github.PageQuery
	token string
}

type issueScripted[P any] struct {
	page P
	err  error
}

// fakeIssueClient pops scripted answers per method and records every query
// and token. An exhausted script is an error, so a request the test did not
// expect fails the sync loudly.
type fakeIssueClient struct {
	mu       sync.Mutex
	issues   []issueScripted[github.IssuePage]
	comments []issueScripted[github.CommentPage]
	threads  map[int][]issueScripted[github.CommentPage]

	issueQs    []issueQueryRecord
	commentQs  []issueQueryRecord
	threadReqs []int // "number*1000+page" of each thread request
	threadTok  []string

	block   bool          // ListIssues waits for its context to end
	started chan struct{} // receives when a blocked ListIssues starts

	onIssues func() // runs at the start of every ListIssues, before it takes the lock
}

func (c *fakeIssueClient) ListIssues(ctx context.Context, _, token string, q github.PageQuery) (github.IssuePage, error) {
	if c.onIssues != nil {
		c.onIssues()
	}
	c.mu.Lock()
	c.issueQs = append(c.issueQs, issueQueryRecord{q, token})
	if c.block {
		c.mu.Unlock()
		if c.started != nil {
			c.started <- struct{}{}
		}
		<-ctx.Done()
		return github.IssuePage{}, fmt.Errorf("calling github: %w", ctx.Err())
	}
	defer c.mu.Unlock()
	if len(c.issues) == 0 {
		return github.IssuePage{}, errors.New("issue script exhausted")
	}
	s := c.issues[0]
	c.issues = c.issues[1:]
	return s.page, s.err
}

func (c *fakeIssueClient) ListRepoComments(_ context.Context, _, token string, q github.PageQuery) (github.CommentPage, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.commentQs = append(c.commentQs, issueQueryRecord{q, token})
	if len(c.comments) == 0 {
		return github.CommentPage{}, errors.New("comment script exhausted")
	}
	s := c.comments[0]
	c.comments = c.comments[1:]
	return s.page, s.err
}

func (c *fakeIssueClient) ListIssueComments(_ context.Context, _, token string, number, page int) (github.CommentPage, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.threadReqs = append(c.threadReqs, number*1000+page)
	c.threadTok = append(c.threadTok, token)
	script := c.threads[number]
	if len(script) == 0 {
		return github.CommentPage{}, errors.New("thread script exhausted")
	}
	s := script[0]
	c.threads[number] = script[1:]
	return s.page, s.err
}

func (c *fakeIssueClient) issueQueries() []issueQueryRecord {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]issueQueryRecord(nil), c.issueQs...)
}

func (c *fakeIssueClient) commentQueries() []issueQueryRecord {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]issueQueryRecord(nil), c.commentQs...)
}

func isIssuePage(rows int, maxUpdated time.Time) issueScripted[github.IssuePage] {
	return issueScripted[github.IssuePage]{page: github.IssuePage{Rows: rows, MaxUpdated: maxUpdated}}
}

func isIssueNotModified() issueScripted[github.IssuePage] {
	return issueScripted[github.IssuePage]{page: github.IssuePage{NotModified: true}}
}

func isCommentPage(rows int, maxUpdated time.Time) issueScripted[github.CommentPage] {
	return issueScripted[github.CommentPage]{page: github.CommentPage{Rows: rows, MaxUpdated: maxUpdated}}
}

func isCommentNotModified() issueScripted[github.CommentPage] {
	return issueScripted[github.CommentPage]{page: github.CommentPage{NotModified: true}}
}

func isComments(n int) []model.GitHubIssueComment {
	out := make([]model.GitHubIssueComment, n)
	for i := range out {
		out[i] = model.GitHubIssueComment{GitHubID: int64(i + 1)}
	}
	return out
}

// isDrift lists drifted issues whose GitHub thread fits one page.
func isDrift(numbers ...int) []model.GitHubIssueDrift {
	out := make([]model.GitHubIssueDrift, len(numbers))
	for i, n := range numbers {
		out[i] = model.GitHubIssueDrift{Number: n, CommentCount: 1}
	}
	return out
}

func issueClaim(p model.IssueSyncProgress) *model.IssueSyncClaim {
	return &model.IssueSyncClaim{
		Repo:     model.SourceRepo{ID: uuid.New(), URL: "https://github.com/acme/api"},
		Token:    uuid.New(),
		Progress: p,
	}
}

func testIssueCfg() IssueSyncConfig {
	return IssueSyncConfig{Timeout: 2 * time.Minute, Concurrency: 1}
}

// The intervals newFakeIssueSettings starts with.
const (
	testIssueInterval     = 5 * time.Minute
	testIssueAnonInterval = 30 * time.Minute
)

// fakeIssueSettings answers Effective with settings a test can change while
// syncs run in pool goroutines.
type fakeIssueSettings struct {
	mu    sync.Mutex
	s     model.IssueSyncSettings
	err   error
	calls int
}

// newFakeIssueSettings is issue sync on, with the test intervals.
func newFakeIssueSettings() *fakeIssueSettings {
	return &fakeIssueSettings{s: model.IssueSyncSettings{Enabled: true, Interval: testIssueInterval, AnonInterval: testIssueAnonInterval}}
}

func (f *fakeIssueSettings) Effective(context.Context) (model.IssueSyncSettings, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	return f.s, f.err
}

func (f *fakeIssueSettings) set(s model.IssueSyncSettings) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.s, f.err = s, nil
}

func (f *fakeIssueSettings) fail(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.err = err
}

func newTestIssueTask(store issueSyncStore, client issueClient, creds credentialResolver) *IssueSyncTask {
	t := NewIssueSyncTask(store, client, creds, newFakeIssueSettings(), testIssueCfg(), NewAnonGate(), zerolog.Nop())
	t.now = func() time.Time { return srFixedNow }
	return t
}

// runIssueSync runs one Run and waits for every sync it started.
func runIssueSync(t *testing.T, task *IssueSyncTask) {
	t.Helper()
	if err := task.Run(context.Background()); err != nil {
		t.Fatalf("Run: %v", err)
	}
	task.wait()
}

func sameTime(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Equal(*b)
}

func tp(t time.Time) *time.Time { return &t }

func assertProgress(t *testing.T, got, want model.IssueSyncProgress) {
	t.Helper()
	if !sameTime(got.IssuesCursor, want.IssuesCursor) || !sameTime(got.CommentsCursor, want.CommentsCursor) ||
		got.IssuesETag != want.IssuesETag || got.CommentsETag != want.CommentsETag ||
		got.CaughtUp != want.CaughtUp || got.Anonymous != want.Anonymous {
		show := func(p model.IssueSyncProgress) string {
			f := func(x *time.Time) string {
				if x == nil {
					return "nil"
				}
				return x.Format(time.RFC3339)
			}
			return fmt.Sprintf("{issues %s %q, comments %s %q, caughtUp %v, anon %v}",
				f(p.IssuesCursor), p.IssuesETag, f(p.CommentsCursor), p.CommentsETag, p.CaughtUp, p.Anonymous)
		}
		t.Errorf("progress = %s, want %s", show(got), show(want))
	}
}

func assertOK(t *testing.T, res model.IssueSyncResult) {
	t.Helper()
	if res.Status != model.IssueSyncOK || res.ErrorKey != nil {
		t.Fatalf("result = %+v, want ok", res)
	}
}

func assertErrorKey(t *testing.T, res model.IssueSyncResult, key string) {
	t.Helper()
	if res.Status != model.IssueSyncError || res.ErrorKey == nil || *res.ErrorKey != key {
		t.Fatalf("result = %+v, want error %s", res, key)
	}
}

func assertQuery(t *testing.T, got issueQueryRecord, since time.Time, page int) {
	t.Helper()
	if !got.q.Since.Equal(since) || got.q.Page != page {
		t.Errorf("query = {since %v page %d}, want {since %v page %d}", got.q.Since, got.q.Page, since, page)
	}
}

func TestIssueSync_FirstSyncCopiesIssuesThenComments(t *testing.T) {
	claim := issueClaim(model.IssueSyncProgress{})
	store := newFakeIssueStore(claim)
	client := &fakeIssueClient{
		issues: []issueScripted[github.IssuePage]{{page: github.IssuePage{
			Rows: 2, MaxUpdated: isT2, ETag: "i1",
			Issues: []model.GitHubIssue{{Number: 1}, {Number: 2}},
		}}},
		comments: []issueScripted[github.CommentPage]{{page: github.CommentPage{
			Rows: 1, MaxUpdated: isT1, ETag: "c1", Comments: isComments(1),
		}}},
	}
	task := newTestIssueTask(store, client, fakeCreds{token: "ghs_x"})
	runIssueSync(t, task)

	var order []string
	for _, e := range store.events {
		if e == "UpsertIssues" || e == "UpsertComments" {
			order = append(order, e)
		}
	}
	if strings.Join(order, ",") != "UpsertIssues,UpsertComments" {
		t.Errorf("upserts = %v, want issues then comments", order)
	}
	assertProgress(t, store.lastProgress(t), model.IssueSyncProgress{IssuesCursor: &isT2, CommentsCursor: &isT1, CaughtUp: true})
	assertOK(t, store.singleResult(t))
	if got := client.issueQueries(); len(got) != 1 || !got[0].q.Since.IsZero() || got[0].token != "ghs_x" {
		t.Errorf("issue queries = %+v, want one with a zero Since and the token", got)
	}
	if store.progress[0].repoID != claim.Repo.ID || store.progress[0].token != claim.Token {
		t.Error("progress was not saved under the claim's repository and lease token")
	}
	if store.resultFor[0] != claim.Repo.ID {
		t.Error("result recorded for the wrong repository")
	}
}

func TestIssueSync_FullPagesAdvanceTheCursorByTimestamp(t *testing.T) {
	store := newFakeIssueStore(issueClaim(model.IssueSyncProgress{}))
	client := &fakeIssueClient{
		issues:   []issueScripted[github.IssuePage]{isIssuePage(100, isT1), isIssuePage(100, isT2), isIssuePage(3, isT3)},
		comments: []issueScripted[github.CommentPage]{isCommentPage(0, time.Time{})},
	}
	runIssueSync(t, newTestIssueTask(store, client, fakeCreds{token: "t"}))

	qs := client.issueQueries()
	if len(qs) != 3 {
		t.Fatalf("issue queries = %d, want 3", len(qs))
	}
	assertQuery(t, qs[0], time.Time{}, 1)
	assertQuery(t, qs[1], isT1.Add(-time.Second), 1)
	assertQuery(t, qs[2], isT2.Add(-time.Second), 1)
	if got := store.lastProgress(t); !sameTime(got.IssuesCursor, &isT3) || !got.CaughtUp {
		t.Errorf("final progress = %+v, want cursor %v and caught up", got, isT3)
	}
	assertOK(t, store.singleResult(t))
}

func TestIssueSync_SameSecondBlockPagesByNumber(t *testing.T) {
	store := newFakeIssueStore(issueClaim(model.IssueSyncProgress{IssuesCursor: &isT0}))
	client := &fakeIssueClient{
		// The block at T0 ends on page 3, whose newest row moves the cursor to T1
		// while the page is still full: the next query must start over at page 1.
		issues: []issueScripted[github.IssuePage]{
			isIssuePage(100, isT0), isIssuePage(100, isT0), isIssuePage(100, isT1), isIssuePage(5, isT2),
		},
		comments: []issueScripted[github.CommentPage]{isCommentPage(0, time.Time{})},
	}
	runIssueSync(t, newTestIssueTask(store, client, fakeCreds{token: "t"}))

	qs := client.issueQueries()
	if len(qs) != 4 {
		t.Fatalf("issue queries = %d, want 4", len(qs))
	}
	for i, page := range []int{1, 2, 3} {
		assertQuery(t, qs[i], isT0.Add(-time.Second), page)
	}
	assertQuery(t, qs[3], isT1.Add(-time.Second), 1)
	if got := store.lastProgress(t); !sameTime(got.IssuesCursor, &isT2) {
		t.Errorf("final cursor = %v, want %v", got.IssuesCursor, isT2)
	}
	// One save per page, plus the closing save.
	if n := store.count("SaveProgress"); n < 4 {
		t.Errorf("progress saved %d times, want at least once per page", n)
	}
	assertOK(t, store.singleResult(t))
}

func TestIssueSync_BlockLargerThanBudgetIsAFailedSync(t *testing.T) {
	tests := []struct {
		name  string
		creds fakeCreds
		pages int
	}{
		{"token", fakeCreds{token: "t"}, issueSyncRequestBudget},
		{"anonymous", fakeCreds{}, issueSyncAnonRequestBudget},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			claim := issueClaim(model.IssueSyncProgress{IssuesCursor: &isT0})
			store := newFakeIssueStore(claim)
			client := &fakeIssueClient{}
			for i := 0; i < tt.pages; i++ {
				client.issues = append(client.issues, isIssuePage(100, isT0))
			}
			task := NewIssueSyncTask(store, client, tt.creds, newFakeIssueSettings(), testIssueCfg(), NewAnonGate(), zerolog.New(&buf))
			task.now = func() time.Time { return srFixedNow }
			runIssueSync(t, task)

			qs := client.issueQueries()
			if len(qs) != tt.pages {
				t.Fatalf("issue requests = %d, want %d", len(qs), tt.pages)
			}
			for i, q := range qs {
				assertQuery(t, q, isT0.Add(-time.Second), i+1)
			}
			if got := store.lastProgress(t); !sameTime(got.IssuesCursor, &isT0) || got.CaughtUp {
				t.Errorf("saved progress = %+v, want the cursor still at %v and not caught up", got, isT0)
			}
			if n := len(client.commentQueries()); n != 0 {
				t.Errorf("ListRepoComments called %d times, want 0", n)
			}
			assertErrorKey(t, store.singleResult(t), model.SourceRepoErrFetchFailed)
			if out := buf.String(); !strings.Contains(out, `"level":"warn"`) || !strings.Contains(out, "same timestamp") ||
				!strings.Contains(out, "issues") || !strings.Contains(out, claim.Repo.ID.String()) {
				t.Errorf("log = %s, want a warning naming the repository and the issues endpoint", out)
			}
		})
	}
}

// issuePollThenShort scripts an issue poll of n requests from the cursor
// isT0: n-1 full pages that each move the cursor, then a short page.
func issuePollThenShort(n int) []issueScripted[github.IssuePage] {
	var script []issueScripted[github.IssuePage]
	for i := 1; i < n; i++ {
		script = append(script, isIssuePage(100, isT0.Add(time.Duration(i)*time.Second)))
	}
	return append(script, isIssuePage(1, isT3))
}

func TestIssueSync_CommentBlockLargerThanBudgetIsAFailedSync(t *testing.T) {
	// The comment loop spends what the issue poll left without moving its
	// cursor; with at least the budget less two requests, that is a stall.
	for _, issueRequests := range []int{1, 2} {
		t.Run(fmt.Sprintf("%d issue requests", issueRequests), func(t *testing.T) {
			var buf bytes.Buffer
			store := newFakeIssueStore(issueClaim(model.IssueSyncProgress{IssuesCursor: &isT0, CommentsCursor: &isT0}))
			client := &fakeIssueClient{issues: []issueScripted[github.IssuePage]{isIssueNotModified()}}
			if issueRequests > 1 {
				client.issues = issuePollThenShort(issueRequests)
			}
			for i := 0; i < issueSyncRequestBudget; i++ {
				client.comments = append(client.comments, isCommentPage(100, isT0))
			}
			task := NewIssueSyncTask(store, client, fakeCreds{token: "t"}, newFakeIssueSettings(), testIssueCfg(), NewAnonGate(), zerolog.New(&buf))
			runIssueSync(t, task)

			if n, want := len(client.commentQueries()), issueSyncRequestBudget-issueRequests; n != want {
				t.Errorf("comment requests = %d, want the %d the budget left", n, want)
			}
			assertErrorKey(t, store.singleResult(t), model.SourceRepoErrFetchFailed)
			if !strings.Contains(buf.String(), "comments") {
				t.Errorf("log = %s, want the comments endpoint named", buf.String())
			}
		})
	}
}

func TestIssueSync_OneRequestLeftOnABlockIsNotAStall(t *testing.T) {
	// The issue poll leaves the comment poll fewer than the budget less two
	// requests, all spent on a block at the comment cursor that never moves
	// it. A full budget might have got past, so the sync is not done but ok.
	for _, left := range []int{1, 5, issueSyncRequestBudget - 3} {
		t.Run(fmt.Sprintf("%d left", left), func(t *testing.T) {
			store := newFakeIssueStore(issueClaim(model.IssueSyncProgress{IssuesCursor: &isT0, CommentsCursor: &isT0}))
			client := &fakeIssueClient{issues: issuePollThenShort(issueSyncRequestBudget - left)}
			for i := 0; i < left; i++ {
				client.comments = append(client.comments, isCommentPage(100, isT0))
			}
			runIssueSync(t, newTestIssueTask(store, client, fakeCreds{token: "t"}))

			if n := len(client.commentQueries()); n != left {
				t.Fatalf("comment requests = %d, want %d", n, left)
			}
			if p := store.lastProgress(t); p.CaughtUp || !sameTime(p.CommentsCursor, &isT0) {
				t.Errorf("progress = %+v, want not caught up and the comment cursor still at %v", p, isT0)
			}
			assertOK(t, store.singleResult(t))
		})
	}
}

func TestIssueSync_NotModifiedCostsNothingMore(t *testing.T) {
	start := model.IssueSyncProgress{
		IssuesCursor: &isT2, CommentsCursor: &isT1, IssuesETag: "ie", CommentsETag: "ce", CaughtUp: true,
	}
	store := newFakeIssueStore(issueClaim(start))
	client := &fakeIssueClient{
		issues:   []issueScripted[github.IssuePage]{isIssueNotModified()},
		comments: []issueScripted[github.CommentPage]{isCommentNotModified()},
	}
	runIssueSync(t, newTestIssueTask(store, client, fakeCreds{token: "t"}))

	iq, cq := client.issueQueries(), client.commentQueries()
	if len(iq) != 1 || iq[0].q.ETag != "ie" || len(cq) != 1 || cq[0].q.ETag != "ce" {
		t.Fatalf("queries = %+v / %+v, want one each carrying its ETag", iq, cq)
	}
	assertQuery(t, iq[0], isT2.Add(-time.Second), 1)
	assertQuery(t, cq[0], isT1.Add(-time.Second), 1)
	if store.count("UpsertIssues")+store.count("UpsertComments") != 0 {
		t.Error("a NotModified poll wrote rows")
	}
	assertProgress(t, store.lastProgress(t), start)
	assertOK(t, store.singleResult(t))
}

func TestIssueSync_ETagSavedOnlyWhenCursorDidNotMove(t *testing.T) {
	tests := []struct {
		name     string
		start    model.IssueSyncProgress
		issues   []issueScripted[github.IssuePage]
		comments []issueScripted[github.CommentPage]
		check    func(p model.IssueSyncProgress) bool
	}{
		{
			name:     "issues advance",
			start:    model.IssueSyncProgress{IssuesCursor: &isT1, IssuesETag: "old"},
			issues:   []issueScripted[github.IssuePage]{{page: github.IssuePage{Rows: 3, MaxUpdated: isT2, ETag: "new"}}},
			comments: []issueScripted[github.CommentPage]{isCommentNotModified()},
			check:    func(p model.IssueSyncProgress) bool { return p.IssuesETag == "" && sameTime(p.IssuesCursor, &isT2) },
		},
		{
			name:     "issues stay",
			start:    model.IssueSyncProgress{IssuesCursor: &isT1, IssuesETag: "old"},
			issues:   []issueScripted[github.IssuePage]{{page: github.IssuePage{Rows: 3, MaxUpdated: isT1, ETag: "new"}}},
			comments: []issueScripted[github.CommentPage]{isCommentNotModified()},
			check:    func(p model.IssueSyncProgress) bool { return p.IssuesETag == "new" && sameTime(p.IssuesCursor, &isT1) },
		},
		{
			name:     "comments advance",
			start:    model.IssueSyncProgress{IssuesCursor: &isT1, CommentsCursor: &isT1, CommentsETag: "old"},
			issues:   []issueScripted[github.IssuePage]{isIssueNotModified()},
			comments: []issueScripted[github.CommentPage]{{page: github.CommentPage{Rows: 2, MaxUpdated: isT2, ETag: "new"}}},
			check:    func(p model.IssueSyncProgress) bool { return p.CommentsETag == "" && sameTime(p.CommentsCursor, &isT2) },
		},
		{
			name:     "comments stay",
			start:    model.IssueSyncProgress{IssuesCursor: &isT1, CommentsCursor: &isT1, CommentsETag: "old"},
			issues:   []issueScripted[github.IssuePage]{isIssueNotModified()},
			comments: []issueScripted[github.CommentPage]{{page: github.CommentPage{Rows: 2, MaxUpdated: isT1, ETag: "new"}}},
			check: func(p model.IssueSyncProgress) bool {
				return p.CommentsETag == "new" && sameTime(p.CommentsCursor, &isT1)
			},
		},
		{
			name:     "an empty first listing keeps its ETag",
			start:    model.IssueSyncProgress{},
			issues:   []issueScripted[github.IssuePage]{{page: github.IssuePage{ETag: "empty"}}},
			comments: []issueScripted[github.CommentPage]{isCommentNotModified()},
			check:    func(p model.IssueSyncProgress) bool { return p.IssuesETag == "empty" && p.IssuesCursor == nil },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := newFakeIssueStore(issueClaim(tt.start))
			client := &fakeIssueClient{issues: tt.issues, comments: tt.comments}
			runIssueSync(t, newTestIssueTask(store, client, fakeCreds{token: "t"}))
			if p := store.lastProgress(t); !tt.check(p) {
				t.Errorf("saved progress = %+v", p)
			}
			assertOK(t, store.singleResult(t))
		})
	}
}

func TestIssueSync_CommentsWaitForIssues(t *testing.T) {
	var script []issueScripted[github.IssuePage]
	for i := 1; i <= issueSyncRequestBudget; i++ {
		script = append(script, isIssuePage(100, isT0.Add(time.Duration(i)*time.Minute)))
	}
	store := newFakeIssueStore(issueClaim(model.IssueSyncProgress{}))
	client := &fakeIssueClient{issues: script}
	runIssueSync(t, newTestIssueTask(store, client, fakeCreds{token: "t"}))

	if n := len(client.commentQueries()); n != 0 {
		t.Errorf("ListRepoComments called %d times, want 0", n)
	}
	if n := len(client.issueQueries()); n != issueSyncRequestBudget {
		t.Errorf("issue requests = %d, want %d", n, issueSyncRequestBudget)
	}
	want := isT0.Add(time.Duration(issueSyncRequestBudget) * time.Minute)
	assertProgress(t, store.lastProgress(t), model.IssueSyncProgress{IssuesCursor: &want})
	assertOK(t, store.singleResult(t))
}

func TestIssueSync_ReconcilesDriftedThreads(t *testing.T) {
	store := newFakeIssueStore(issueClaim(model.IssueSyncProgress{IssuesCursor: &isT1, CommentsCursor: &isT1}))
	store.drifted = []model.GitHubIssueDrift{{Number: 7, CommentCount: 102}}
	client := &fakeIssueClient{
		issues:   []issueScripted[github.IssuePage]{isIssueNotModified()},
		comments: []issueScripted[github.CommentPage]{isCommentNotModified()},
		threads: map[int][]issueScripted[github.CommentPage]{7: {
			{page: github.CommentPage{Rows: 100, Comments: isComments(100)}},
			{page: github.CommentPage{Rows: 2, Comments: isComments(2)}},
		}},
	}
	runIssueSync(t, newTestIssueTask(store, client, fakeCreds{token: "t"}))

	if got := len(store.replaced[7]); got != 102 {
		t.Errorf("ReplaceThread(7) got %d comments, want 102", got)
	}
	if fmt.Sprint(client.threadReqs) != "[7001 7002]" {
		t.Errorf("thread requests = %v, want pages 1 and 2 of issue 7", client.threadReqs)
	}
	if store.driftLimit != issueSyncReconcileLimit {
		t.Errorf("ListDriftedIssues limit = %d, want %d", store.driftLimit, issueSyncReconcileLimit)
	}
	if !store.lastProgress(t).CaughtUp {
		t.Error("CaughtUp = false after reconciling")
	}
	assertOK(t, store.singleResult(t))
}

func TestIssueSync_PartialThreadIsNotReplaced(t *testing.T) {
	// Two requests go to the issue and comment polls. GitHub's count for issue
	// 7 says one page, but its thread runs past the 28 requests left, so it
	// cannot be read whole: the stored thread stays, the reconcile goes on to
	// the next issue, and with the budget spent it sends nothing more.
	store := newFakeIssueStore(issueClaim(model.IssueSyncProgress{IssuesCursor: &isT1, CommentsCursor: &isT1}))
	store.drifted = isDrift(7, 8)
	var thread []issueScripted[github.CommentPage]
	for i := 0; i < issueSyncRequestBudget; i++ {
		thread = append(thread, issueScripted[github.CommentPage]{page: github.CommentPage{Rows: 100, Comments: isComments(1)}})
	}
	client := &fakeIssueClient{
		issues:   []issueScripted[github.IssuePage]{isIssueNotModified()},
		comments: []issueScripted[github.CommentPage]{isCommentNotModified()},
		threads:  map[int][]issueScripted[github.CommentPage]{7: thread},
	}
	runIssueSync(t, newTestIssueTask(store, client, fakeCreds{token: "t"}))

	if len(client.threadReqs) != issueSyncRequestBudget-2 {
		t.Errorf("thread requests = %d, want the %d the budget left", len(client.threadReqs), issueSyncRequestBudget-2)
	}
	for _, req := range client.threadReqs {
		if req/1000 != 7 {
			t.Errorf("thread requests = %v, want only issue 7's: the budget is spent", client.threadReqs)
			break
		}
	}
	if store.count("ReplaceThread")+store.count("MarkThreadSynced") != 0 {
		t.Error("a thread read only in part was replaced or marked")
	}
	if !store.lastProgress(t).CaughtUp {
		t.Error("CaughtUp = false, though both polls reached their end")
	}
	assertOK(t, store.singleResult(t))
}

func TestIssueSync_OversizedThreadIsMarkedAndSkipped(t *testing.T) {
	tests := []struct {
		name     string
		creds    fakeCreds
		comments int // one more page than the budget less the two polls
	}{
		{"token", fakeCreds{token: "t"}, (issueSyncRequestBudget-2)*100 + 1},
		{"anonymous", fakeCreds{}, (issueSyncAnonRequestBudget-2)*100 + 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			claim := issueClaim(model.IssueSyncProgress{IssuesCursor: &isT1, CommentsCursor: &isT1})
			store := newFakeIssueStore(claim)
			store.drifted = []model.GitHubIssueDrift{{Number: 7, CommentCount: tt.comments}, {Number: 8, CommentCount: 2}}
			client := &fakeIssueClient{
				issues:   []issueScripted[github.IssuePage]{isIssueNotModified()},
				comments: []issueScripted[github.CommentPage]{isCommentNotModified()},
				threads: map[int][]issueScripted[github.CommentPage]{
					8: {{page: github.CommentPage{Rows: 2, Comments: isComments(2)}}},
				},
			}
			task := NewIssueSyncTask(store, client, tt.creds, newFakeIssueSettings(), testIssueCfg(), NewAnonGate(), zerolog.New(&buf))
			task.now = func() time.Time { return srFixedNow }
			runIssueSync(t, task)

			if fmt.Sprint(client.threadReqs) != "[8001]" {
				t.Errorf("thread requests = %v, want issue 8 only: issue 7 can never be read within one sync", client.threadReqs)
			}
			if fmt.Sprint(store.marked) != "[7]" {
				t.Errorf("MarkThreadSynced calls = %v, want [7]", store.marked)
			}
			if _, ok := store.replaced[7]; ok {
				t.Error("the oversized thread was replaced")
			}
			if got := len(store.replaced[8]); got != 2 {
				t.Errorf("ReplaceThread(8) got %d comments, want 2", got)
			}
			assertOK(t, store.singleResult(t))
			out := buf.String()
			if !strings.Contains(out, `"level":"warn"`) || !strings.Contains(out, claim.Repo.ID.String()) ||
				!strings.Contains(out, `"issue_number":7`) || !strings.Contains(out, fmt.Sprintf(`"comment_count":%d`, tt.comments)) {
				t.Errorf("log = %s, want a warning with the repository id, issue number and comment count", out)
			}
		})
	}
}

func TestIssueSync_ThreadTooBigForTheBudgetLeftIsSkipped(t *testing.T) {
	// The issue poll takes 6 requests and the comment poll 1, leaving 23.
	// Issue 7 needs 25 pages: it fits a whole sync but not this one, so it is
	// left for the next sync and the smaller issue 8 behind it is replaced.
	var script []issueScripted[github.IssuePage]
	for i := 1; i <= 5; i++ {
		script = append(script, isIssuePage(100, isT1.Add(time.Duration(i)*time.Second)))
	}
	script = append(script, isIssuePage(3, isT2))
	store := newFakeIssueStore(issueClaim(model.IssueSyncProgress{IssuesCursor: &isT1, CommentsCursor: &isT1}))
	store.drifted = []model.GitHubIssueDrift{{Number: 7, CommentCount: 2500}, {Number: 8, CommentCount: 1}}
	client := &fakeIssueClient{
		issues:   script,
		comments: []issueScripted[github.CommentPage]{isCommentNotModified()},
		threads: map[int][]issueScripted[github.CommentPage]{
			8: {{page: github.CommentPage{Rows: 1, Comments: isComments(1)}}},
		},
	}
	runIssueSync(t, newTestIssueTask(store, client, fakeCreds{token: "t"}))

	if fmt.Sprint(client.threadReqs) != "[8001]" {
		t.Errorf("thread requests = %v, want issue 8 only", client.threadReqs)
	}
	if len(store.marked) != 0 {
		t.Errorf("MarkThreadSynced calls = %v, want none: issue 7 fits a later sync", store.marked)
	}
	if got := len(store.replaced[8]); got != 1 {
		t.Errorf("ReplaceThread(8) got %d comments, want 1", got)
	}
	assertOK(t, store.singleResult(t))
}

func TestIssueSync_LostLeaseStopsTheSync(t *testing.T) {
	store := newFakeIssueStore(issueClaim(model.IssueSyncProgress{}))
	store.saveErr = model.ErrNotFound // the very first save fails
	client := &fakeIssueClient{
		issues: []issueScripted[github.IssuePage]{isIssuePage(100, isT1), isIssuePage(100, isT2)},
	}
	runIssueSync(t, newTestIssueTask(store, client, fakeCreds{token: "t"}))

	if n := len(client.issueQueries()); n != 1 {
		t.Errorf("issue requests = %d, want 1", n)
	}
	if n := len(client.commentQueries()); n != 0 {
		t.Errorf("comment requests = %d, want 0", n)
	}
	if n := store.count("RecordResult"); n != 0 {
		t.Errorf("RecordResult called %d times after the lease was lost", n)
	}
}

func TestIssueSync_FailedSaveIsAFailedSync(t *testing.T) {
	store := newFakeIssueStore(issueClaim(model.IssueSyncProgress{}))
	store.saveErr = errors.New("db down")
	client := &fakeIssueClient{issues: []issueScripted[github.IssuePage]{isIssuePage(100, isT1), isIssuePage(100, isT2)}}
	runIssueSync(t, newTestIssueTask(store, client, fakeCreds{token: "t"}))

	if n := len(client.issueQueries()); n != 1 {
		t.Errorf("issue requests = %d, want 1", n)
	}
	assertErrorKey(t, store.singleResult(t), model.SourceRepoErrFetchFailed)
}

func TestIssueSync_FailedUpsertIsAFailedSync(t *testing.T) {
	store := newFakeIssueStore(issueClaim(model.IssueSyncProgress{}))
	store.upsertErr = errors.New("db down")
	client := &fakeIssueClient{issues: []issueScripted[github.IssuePage]{{page: github.IssuePage{
		Rows: 1, MaxUpdated: isT1, Issues: []model.GitHubIssue{{Number: 1}},
	}}}}
	runIssueSync(t, newTestIssueTask(store, client, fakeCreds{token: "t"}))

	assertErrorKey(t, store.singleResult(t), model.SourceRepoErrFetchFailed)
	if store.count("SaveProgress") != 0 {
		t.Error("progress moved past a page that was not stored")
	}
}

func TestIssueSync_FailedReconcileIsAFailedSync(t *testing.T) {
	for _, name := range []string{"replace", "thread request"} {
		t.Run(name, func(t *testing.T) {
			store := newFakeIssueStore(issueClaim(model.IssueSyncProgress{IssuesCursor: &isT1, CommentsCursor: &isT1}))
			store.drifted = isDrift(7)
			client := &fakeIssueClient{
				issues:   []issueScripted[github.IssuePage]{isIssueNotModified()},
				comments: []issueScripted[github.CommentPage]{isCommentNotModified()},
				threads:  map[int][]issueScripted[github.CommentPage]{7: {{page: github.CommentPage{Rows: 1}}}},
			}
			if name == "replace" {
				store.replaceErr = errors.New("db down")
			} else {
				client.threads[7] = []issueScripted[github.CommentPage]{{err: vcs.ErrRateLimited}}
			}
			runIssueSync(t, newTestIssueTask(store, client, fakeCreds{token: "t"}))
			res := store.singleResult(t)
			want := model.SourceRepoErrFetchFailed
			if name == "thread request" {
				want = model.SourceRepoErrRateLimited
			}
			assertErrorKey(t, res, want)
			// Both polls reached their end before the reconcile failed.
			if !store.lastProgress(t).CaughtUp {
				t.Error("CaughtUp = false after both polls reached their end")
			}
		})
	}
}

func TestIssueSync_MissingThreadIsMarkedAndSkipped(t *testing.T) {
	// GitHub answers 404 for a thread it never had and 410 (which the client
	// maps to ErrIssuesDisabled) for the comments of a deleted issue.
	for name, gone := range map[string]error{"not found": vcs.ErrNotFound, "gone": vcs.ErrIssuesDisabled} {
		t.Run(name, func(t *testing.T) { testMissingThreadIsMarkedAndSkipped(t, gone) })
	}
}

func testMissingThreadIsMarkedAndSkipped(t *testing.T, gone error) {
	var buf bytes.Buffer
	claim := issueClaim(model.IssueSyncProgress{IssuesCursor: &isT1, CommentsCursor: &isT1})
	store := newFakeIssueStore(claim)
	store.drifted = isDrift(7, 9)
	client := &fakeIssueClient{
		issues:   []issueScripted[github.IssuePage]{isIssueNotModified()},
		comments: []issueScripted[github.CommentPage]{isCommentNotModified()},
		threads: map[int][]issueScripted[github.CommentPage]{
			7: {{err: fmt.Errorf("listing comments of issue 7: %w", gone)}},
			9: {{page: github.CommentPage{Rows: 1, Comments: isComments(1)}}},
		},
	}
	task := NewIssueSyncTask(store, client, fakeCreds{token: "t"}, newFakeIssueSettings(), testIssueCfg(), NewAnonGate(), zerolog.New(&buf))
	task.now = func() time.Time { return srFixedNow }
	runIssueSync(t, task)

	if fmt.Sprint(store.marked) != "[7]" {
		t.Errorf("MarkThreadSynced calls = %v, want [7]", store.marked)
	}
	if _, ok := store.replaced[7]; ok {
		t.Error("ReplaceThread ran for the missing thread")
	}
	if got := len(store.replaced[9]); got != 1 {
		t.Errorf("ReplaceThread(9) got %d comments, want 1", got)
	}
	if fmt.Sprint(client.threadReqs) != "[7001 9001]" {
		t.Errorf("thread requests = %v, want issue 7 then issue 9", client.threadReqs)
	}
	if !store.lastProgress(t).CaughtUp {
		t.Error("CaughtUp = false")
	}
	assertOK(t, store.singleResult(t))
	if !strings.Contains(buf.String(), claim.Repo.ID.String()) || !strings.Contains(buf.String(), `"issue_number":7`) ||
		!strings.Contains(buf.String(), `"level":"info"`) || strings.Contains(buf.String(), `"level":"warn"`) {
		t.Errorf("log = %s, want an info line with the repository id and issue number", buf.String())
	}
}

func TestIssueSync_MissingThreadStillCostsBudget(t *testing.T) {
	store := newFakeIssueStore(issueClaim(model.IssueSyncProgress{IssuesCursor: &isT1, CommentsCursor: &isT1}))
	for i := 1; i <= 30; i++ {
		store.drifted = append(store.drifted, isDrift(i)...)
	}
	client := &fakeIssueClient{
		issues:   []issueScripted[github.IssuePage]{isIssueNotModified()},
		comments: []issueScripted[github.CommentPage]{isCommentNotModified()},
		threads:  map[int][]issueScripted[github.CommentPage]{},
	}
	for i := 1; i <= 30; i++ {
		client.threads[i] = []issueScripted[github.CommentPage]{{err: vcs.ErrNotFound}}
	}
	runIssueSync(t, newTestIssueTask(store, client, fakeCreds{token: "t"}))

	if got, want := len(client.threadReqs), issueSyncRequestBudget-2; got != want {
		t.Errorf("thread requests = %d, want %d (the budget less the two polls)", got, want)
	}
	if len(store.marked) != issueSyncRequestBudget-2 {
		t.Errorf("marked %d threads, want one per missing thread requested", len(store.marked))
	}
	assertOK(t, store.singleResult(t))
}

func TestIssueSync_MarkThreadFailureIsAFailedSync(t *testing.T) {
	store := newFakeIssueStore(issueClaim(model.IssueSyncProgress{IssuesCursor: &isT1, CommentsCursor: &isT1}))
	store.drifted = isDrift(7)
	store.markErr = errors.New("db down")
	client := &fakeIssueClient{
		issues:   []issueScripted[github.IssuePage]{isIssueNotModified()},
		comments: []issueScripted[github.CommentPage]{isCommentNotModified()},
		threads:  map[int][]issueScripted[github.CommentPage]{7: {{err: vcs.ErrNotFound}}},
	}
	runIssueSync(t, newTestIssueTask(store, client, fakeCreds{token: "t"}))
	assertErrorKey(t, store.singleResult(t), model.SourceRepoErrFetchFailed)
}

func TestIssueSync_ErrorKeys(t *testing.T) {
	tests := []struct {
		name  string
		creds fakeCreds
		err   error
		want  string
	}{
		{"credential", fakeCreds{err: &CredentialError{Key: "repo_app_unavailable", Err: vcs.ErrInstallationGone}}, nil, "repo_app_unavailable"},
		{"credential lookup", fakeCreds{err: errors.New("db down")}, nil, model.SourceRepoErrFetchFailed},
		{"not found", fakeCreds{token: "t"}, fmt.Errorf("listing issues: %w", vcs.ErrNotFound), model.SourceRepoErrNotFound},
		{"forbidden", fakeCreds{token: "t"}, fmt.Errorf("listing issues: %w", vcs.ErrIssuesForbidden), model.SourceRepoErrIssuesForbidden},
		{"disabled", fakeCreds{token: "t"}, fmt.Errorf("listing issues: %w", vcs.ErrIssuesDisabled), model.SourceRepoErrIssuesDisabled},
		{"auth", fakeCreds{token: "t"}, fmt.Errorf("listing issues: %w", vcs.ErrAuth), model.SourceRepoErrAuthFailed},
		{"rate limited", fakeCreds{token: "t"}, fmt.Errorf("listing issues: %w", vcs.ErrRateLimited), model.SourceRepoErrRateLimited},
		{"other", fakeCreds{token: "t"}, errors.New("github returned status 502"), model.SourceRepoErrFetchFailed},
		{"deadline", fakeCreds{token: "t"}, fmt.Errorf("calling github: %w", context.DeadlineExceeded), model.SourceRepoErrFetchFailed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := newFakeIssueStore(issueClaim(model.IssueSyncProgress{}))
			client := &fakeIssueClient{issues: []issueScripted[github.IssuePage]{{err: tt.err}}}
			runIssueSync(t, newTestIssueTask(store, client, tt.creds))
			assertErrorKey(t, store.singleResult(t), tt.want)
			if tt.creds.err != nil && len(client.issueQueries()) != 0 {
				t.Error("a request was sent without a credential decision")
			}
		})
	}
}

func TestIssueSync_FailureKeepsEarlierProgress(t *testing.T) {
	store := newFakeIssueStore(issueClaim(model.IssueSyncProgress{}))
	client := &fakeIssueClient{
		issues:   []issueScripted[github.IssuePage]{isIssuePage(5, isT2)},
		comments: []issueScripted[github.CommentPage]{{err: vcs.ErrIssuesForbidden}},
	}
	runIssueSync(t, newTestIssueTask(store, client, fakeCreds{token: "t"}))

	assertProgress(t, store.lastProgress(t), model.IssueSyncProgress{IssuesCursor: &isT2})
	assertErrorKey(t, store.singleResult(t), model.SourceRepoErrIssuesForbidden)
	var writes []string
	for _, e := range store.events {
		if e == "SaveProgress" || e == "RecordResult" {
			writes = append(writes, e)
		}
	}
	if strings.Join(writes, ",") != "SaveProgress,RecordResult" {
		t.Errorf("writes = %v, want one progress save (before the failure) then the result", writes)
	}
}

func TestIssueSync_AnonymousBudgetAndReserve(t *testing.T) {
	t.Run("budget", func(t *testing.T) {
		var script []issueScripted[github.IssuePage]
		for i := 1; i <= 20; i++ {
			script = append(script, isIssuePage(100, isT0.Add(time.Duration(i)*time.Minute)))
		}
		store := newFakeIssueStore(issueClaim(model.IssueSyncProgress{}))
		client := &fakeIssueClient{issues: script}
		runIssueSync(t, newTestIssueTask(store, client, fakeCreds{}))

		qs := client.issueQueries()
		if len(qs) != issueSyncAnonRequestBudget {
			t.Fatalf("requests = %d, want %d", len(qs), issueSyncAnonRequestBudget)
		}
		for _, q := range qs {
			if q.token != "" {
				t.Fatalf("an anonymous sync sent a token %q", q.token)
			}
		}
		if p := store.lastProgress(t); !p.Anonymous || p.CaughtUp {
			t.Errorf("progress = %+v, want anonymous and not caught up", p)
		}
		assertOK(t, store.singleResult(t))
	})

	t.Run("reserve", func(t *testing.T) {
		reset := time.Unix(srFixedNow.Add(10*time.Minute).Unix(), 0) // local zone, as the client returns it
		page := func(remaining int, at time.Time) issueScripted[github.IssuePage] {
			p := isIssuePage(100, at)
			p.page.Rate = github.RateInfo{Known: true, Remaining: remaining, Reset: reset}
			return p
		}
		store := newFakeIssueStore(issueClaim(model.IssueSyncProgress{}))
		client := &fakeIssueClient{issues: []issueScripted[github.IssuePage]{page(25, isT1), page(19, isT2), page(18, isT3)}}
		task := newTestIssueTask(store, client, fakeCreds{})
		runIssueSync(t, task)

		if n := len(client.issueQueries()); n != 2 {
			t.Fatalf("requests = %d, want 2: the sync stops after the response that left 19", n)
		}
		assertProgress(t, store.lastProgress(t), model.IssueSyncProgress{IssuesCursor: &isT2, Anonymous: true})
		assertOK(t, store.singleResult(t))

		if store.lastClaimArgs().allowAnonymous {
			t.Error("ClaimDue allowed anonymous repositories right after the gate closed")
		}
		task.now = func() time.Time { return reset.Add(-time.Second) }
		runIssueSync(t, task)
		if store.lastClaimArgs().allowAnonymous {
			t.Error("ClaimDue allowed anonymous repositories before the quota reset")
		}
		task.now = func() time.Time { return reset }
		runIssueSync(t, task)
		if !store.lastClaimArgs().allowAnonymous {
			t.Error("ClaimDue still blocked anonymous repositories once the quota reset")
		}
	})
}

func TestIssueSync_AnonymousRateLimitBlocksForAnHour(t *testing.T) {
	store := newFakeIssueStore(issueClaim(model.IssueSyncProgress{}))
	client := &fakeIssueClient{issues: []issueScripted[github.IssuePage]{{err: fmt.Errorf("listing issues: %w", vcs.ErrRateLimited)}}}
	task := newTestIssueTask(store, client, fakeCreds{})
	runIssueSync(t, task)

	assertErrorKey(t, store.singleResult(t), model.SourceRepoErrRateLimited)
	if store.lastClaimArgs().allowAnonymous {
		t.Error("ClaimDue allowed anonymous repositories right after a rate limit")
	}
	task.now = func() time.Time { return srFixedNow.Add(59 * time.Minute) }
	runIssueSync(t, task)
	if store.lastClaimArgs().allowAnonymous {
		t.Error("ClaimDue allowed anonymous repositories 59 minutes after a rate limit")
	}
	task.now = func() time.Time { return srFixedNow.Add(61 * time.Minute) }
	runIssueSync(t, task)
	if !store.lastClaimArgs().allowAnonymous {
		t.Error("ClaimDue still blocked anonymous repositories after an hour")
	}
}

func TestIssueSync_TokenRateLimitLeavesTheGateOpen(t *testing.T) {
	store := newFakeIssueStore(issueClaim(model.IssueSyncProgress{}))
	client := &fakeIssueClient{issues: []issueScripted[github.IssuePage]{{err: vcs.ErrRateLimited}}}
	runIssueSync(t, newTestIssueTask(store, client, fakeCreds{token: "t"}))

	assertErrorKey(t, store.singleResult(t), model.SourceRepoErrRateLimited)
	if !store.lastClaimArgs().allowAnonymous {
		t.Error("a rate-limited token request closed the anonymous gate")
	}
}

func TestIssueSync_ClosedGateAtStartRecordsRateLimited(t *testing.T) {
	var buf bytes.Buffer
	claim := issueClaim(model.IssueSyncProgress{IssuesCursor: &isT1, CaughtUp: true})
	store := newFakeIssueStore(claim)
	client := &fakeIssueClient{}
	task := NewIssueSyncTask(store, client, fakeCreds{}, newFakeIssueSettings(), testIssueCfg(), NewAnonGate(), zerolog.New(&buf))
	task.now = func() time.Time { return srFixedNow }
	task.gate.Block(srFixedNow.Add(10 * time.Minute))
	runIssueSync(t, task)

	if n := len(client.issueQueries()); n != 0 {
		t.Errorf("%d requests were sent through a closed gate", n)
	}
	assertProgress(t, store.lastProgress(t), model.IssueSyncProgress{IssuesCursor: &isT1, CaughtUp: true, Anonymous: true})
	assertErrorKey(t, store.singleResult(t), model.SourceRepoErrRateLimited)
	if !strings.Contains(buf.String(), "without a credential") {
		t.Errorf("log = %s, want the error to say requests without a credential are paused", buf.String())
	}
}

func TestIssueSync_TokenRequestsIgnoreTheGate(t *testing.T) {
	// A response to a token request that shows the quota nearly spent stops
	// this sync by the credential reserve, but never closes the anonymous gate,
	// which guards a different quota.
	low := github.RateInfo{Known: true, Remaining: 1, Reset: srFixedNow.Add(time.Hour)}
	store := newFakeIssueStore(issueClaim(model.IssueSyncProgress{}))
	client := &fakeIssueClient{
		issues: []issueScripted[github.IssuePage]{
			withIssueRate(isIssuePage(100, isT1), low), withIssueRate(isIssuePage(1, isT2), low),
		},
	}
	task := newTestIssueTask(store, client, fakeCreds{token: "t"})
	runIssueSync(t, task)

	if n := len(client.issueQueries()); n != 1 {
		t.Errorf("issue requests = %d, want 1: the reserve stops the sync", n)
	}
	assertErrorKey(t, store.singleResult(t), model.SourceRepoErrRateLimited)
	if !store.lastClaimArgs().allowAnonymous || task.gate.Closed(srFixedNow) {
		t.Error("a token request closed the anonymous gate")
	}
}

func withIssueRate(p issueScripted[github.IssuePage], rate github.RateInfo) issueScripted[github.IssuePage] {
	p.page.Rate = rate
	return p
}

func withCommentRate(p issueScripted[github.CommentPage], rate github.RateInfo) issueScripted[github.CommentPage] {
	p.page.Rate = rate
	return p
}

func tokenRate(remaining int) github.RateInfo {
	return github.RateInfo{Known: true, Remaining: remaining, Reset: srFixedNow.Add(30 * time.Minute)}
}

func TestIssueSync_TokenReserve(t *testing.T) {
	low, atReserve := tokenRate(issueSyncTokenReserve-1), tokenRate(issueSyncTokenReserve)

	t.Run("a low quota stops a sync with work left", func(t *testing.T) {
		var buf bytes.Buffer
		claim := issueClaim(model.IssueSyncProgress{})
		store := newFakeIssueStore(claim)
		client := &fakeIssueClient{
			issues: []issueScripted[github.IssuePage]{withIssueRate(isIssuePage(100, isT1), low), isIssuePage(1, isT2)},
		}
		task := NewIssueSyncTask(store, client, fakeCreds{token: "t"}, newFakeIssueSettings(), testIssueCfg(), NewAnonGate(), zerolog.New(&buf))
		task.now = func() time.Time { return srFixedNow }
		runIssueSync(t, task)

		if n, m := len(client.issueQueries()), len(client.commentQueries()); n != 1 || m != 0 {
			t.Errorf("requests = %d issue, %d comment; want exactly one", n, m)
		}
		assertProgress(t, store.lastProgress(t), model.IssueSyncProgress{IssuesCursor: &isT1})
		assertErrorKey(t, store.singleResult(t), model.SourceRepoErrRateLimited)
		out := buf.String()
		if !strings.Contains(out, `"level":"warn"`) || !strings.Contains(out, claim.Repo.ID.String()) ||
			!strings.Contains(out, fmt.Sprintf(`"rate_remaining":%d`, issueSyncTokenReserve-1)) ||
			!strings.Contains(out, low.Reset.UTC().Format(time.RFC3339)) {
			t.Errorf("log = %s, want a warning with the repository id, the remaining quota and the reset time", out)
		}
	})

	t.Run("a quota at the reserve continues", func(t *testing.T) {
		store := newFakeIssueStore(issueClaim(model.IssueSyncProgress{}))
		client := &fakeIssueClient{
			issues: []issueScripted[github.IssuePage]{
				withIssueRate(isIssuePage(100, isT1), atReserve), withIssueRate(isIssuePage(1, isT2), atReserve),
			},
			comments: []issueScripted[github.CommentPage]{withCommentRate(isCommentPage(1, isT1), atReserve)},
		}
		runIssueSync(t, newTestIssueTask(store, client, fakeCreds{token: "t"}))

		if n, m := len(client.issueQueries()), len(client.commentQueries()); n != 2 || m != 1 {
			t.Errorf("requests = %d issue, %d comment; want 2 and 1", n, m)
		}
		if !store.lastProgress(t).CaughtUp {
			t.Error("the sync did not finish")
		}
		assertOK(t, store.singleResult(t))
	})

	t.Run("low NotModified polls finish ok", func(t *testing.T) {
		start := model.IssueSyncProgress{IssuesCursor: &isT2, CommentsCursor: &isT1, IssuesETag: "ie", CommentsETag: "ce", CaughtUp: true}
		store := newFakeIssueStore(issueClaim(start))
		client := &fakeIssueClient{
			issues:   []issueScripted[github.IssuePage]{withIssueRate(isIssueNotModified(), tokenRate(10))},
			comments: []issueScripted[github.CommentPage]{withCommentRate(isCommentNotModified(), tokenRate(10))},
		}
		runIssueSync(t, newTestIssueTask(store, client, fakeCreds{token: "t"}))

		if n, m := len(client.issueQueries()), len(client.commentQueries()); n != 1 || m != 1 {
			t.Errorf("requests = %d issue, %d comment; want one poll each", n, m)
		}
		assertProgress(t, store.lastProgress(t), start)
		assertOK(t, store.singleResult(t))
	})

	t.Run("a low 304 lets the next poll go, and its low 200 stops the sync", func(t *testing.T) {
		store := newFakeIssueStore(issueClaim(model.IssueSyncProgress{IssuesCursor: &isT1, CommentsCursor: &isT1, IssuesETag: "ie"}))
		client := &fakeIssueClient{
			issues: []issueScripted[github.IssuePage]{withIssueRate(isIssueNotModified(), tokenRate(10))},
			comments: []issueScripted[github.CommentPage]{
				withCommentRate(isCommentPage(100, isT2), tokenRate(9)), isCommentPage(1, isT3),
			},
		}
		runIssueSync(t, newTestIssueTask(store, client, fakeCreds{token: "t"}))

		if n, m := len(client.issueQueries()), len(client.commentQueries()); n != 1 || m != 1 {
			t.Errorf("requests = %d issue, %d comment; want exactly one each", n, m)
		}
		assertProgress(t, store.lastProgress(t), model.IssueSyncProgress{IssuesCursor: &isT1, CommentsCursor: &isT2, IssuesETag: "ie"})
		assertErrorKey(t, store.singleResult(t), model.SourceRepoErrRateLimited)
	})

	t.Run("a low final comment page with nothing to reconcile finishes ok", func(t *testing.T) {
		store := newFakeIssueStore(issueClaim(model.IssueSyncProgress{IssuesCursor: &isT1, CommentsCursor: &isT1}))
		client := &fakeIssueClient{
			issues:   []issueScripted[github.IssuePage]{isIssueNotModified()},
			comments: []issueScripted[github.CommentPage]{withCommentRate(isCommentPage(2, isT2), low)},
		}
		runIssueSync(t, newTestIssueTask(store, client, fakeCreds{token: "t"}))

		if p := store.lastProgress(t); !p.CaughtUp || !sameTime(p.CommentsCursor, &isT2) {
			t.Errorf("progress = %+v, want caught up at %v", p, isT2)
		}
		assertOK(t, store.singleResult(t))
	})

	t.Run("a low quota stops the reconcile before the next thread", func(t *testing.T) {
		store := newFakeIssueStore(issueClaim(model.IssueSyncProgress{IssuesCursor: &isT1, CommentsCursor: &isT1}))
		store.drifted = isDrift(7, 8)
		client := &fakeIssueClient{
			issues:   []issueScripted[github.IssuePage]{isIssueNotModified()},
			comments: []issueScripted[github.CommentPage]{isCommentNotModified()},
			threads: map[int][]issueScripted[github.CommentPage]{
				7: {withCommentRate(issueScripted[github.CommentPage]{page: github.CommentPage{Rows: 1, Comments: isComments(1)}}, low)},
				8: {{page: github.CommentPage{Rows: 1, Comments: isComments(1)}}},
			},
		}
		runIssueSync(t, newTestIssueTask(store, client, fakeCreds{token: "t"}))

		if fmt.Sprint(client.threadReqs) != "[7001]" {
			t.Errorf("thread requests = %v, want issue 7 only", client.threadReqs)
		}
		if _, ok := store.replaced[7]; !ok {
			t.Error("issue 7's complete thread was not replaced")
		}
		if !store.lastProgress(t).CaughtUp {
			t.Error("CaughtUp = false: a hold-back must not change it")
		}
		assertErrorKey(t, store.singleResult(t), model.SourceRepoErrRateLimited)
	})

	t.Run("a low quota on the last thread finishes ok", func(t *testing.T) {
		store := newFakeIssueStore(issueClaim(model.IssueSyncProgress{IssuesCursor: &isT1, CommentsCursor: &isT1}))
		store.drifted = isDrift(7)
		client := &fakeIssueClient{
			issues:   []issueScripted[github.IssuePage]{isIssueNotModified()},
			comments: []issueScripted[github.CommentPage]{isCommentNotModified()},
			threads: map[int][]issueScripted[github.CommentPage]{
				7: {withCommentRate(issueScripted[github.CommentPage]{page: github.CommentPage{Rows: 1, Comments: isComments(1)}}, low)},
			},
		}
		runIssueSync(t, newTestIssueTask(store, client, fakeCreds{token: "t"}))

		if _, ok := store.replaced[7]; !ok {
			t.Error("issue 7's thread was not replaced")
		}
		assertOK(t, store.singleResult(t))
	})

	t.Run("a block stopped by the reserve is not a stall", func(t *testing.T) {
		// The last request of the budget both ends the loop and shows a low
		// quota: the reserve, not the block, is what the sync reports.
		store := newFakeIssueStore(issueClaim(model.IssueSyncProgress{IssuesCursor: &isT0}))
		client := &fakeIssueClient{}
		for i := 1; i < issueSyncRequestBudget; i++ {
			client.issues = append(client.issues, isIssuePage(100, isT0))
		}
		client.issues = append(client.issues, withIssueRate(isIssuePage(100, isT0), low))
		runIssueSync(t, newTestIssueTask(store, client, fakeCreds{token: "t"}))

		if n := len(client.issueQueries()); n != issueSyncRequestBudget {
			t.Fatalf("issue requests = %d, want %d", n, issueSyncRequestBudget)
		}
		assertErrorKey(t, store.singleResult(t), model.SourceRepoErrRateLimited)
	})
}

func TestIssueSync_ClaimArguments(t *testing.T) {
	store := newFakeIssueStore()
	task := newTestIssueTask(store, &fakeIssueClient{}, fakeCreds{})
	runIssueSync(t, task)

	got := store.lastClaimArgs()
	cfg := testIssueCfg()
	if !got.staleBefore.Equal(srFixedNow.Add(-testIssueInterval)) || !got.anonStaleBefore.Equal(srFixedNow.Add(-testIssueAnonInterval)) {
		t.Errorf("ClaimDue cutoffs = %v / %v", got.staleBefore, got.anonStaleBefore)
	}
	if got.lease != cfg.Timeout+time.Minute || !got.allowAnonymous {
		t.Errorf("ClaimDue lease = %v, allowAnonymous = %v", got.lease, got.allowAnonymous)
	}
}

func TestIssueSync_FinishedSyncClaimsNextDue(t *testing.T) {
	a, b, c := issueClaim(model.IssueSyncProgress{}), issueClaim(model.IssueSyncProgress{}), issueClaim(model.IssueSyncProgress{})
	store := newFakeIssueStore(a, b, c)
	client := &fakeIssueClient{}
	for i := 0; i < 3; i++ {
		client.issues = append(client.issues, isIssueNotModified())
		client.comments = append(client.comments, isCommentNotModified())
	}
	runIssueSync(t, newTestIssueTask(store, client, fakeCreds{token: "t"}))

	store.mu.Lock()
	defer store.mu.Unlock()
	if len(store.resultFor) != 3 || store.resultFor[0] != a.Repo.ID || store.resultFor[1] != b.Repo.ID || store.resultFor[2] != c.Repo.ID {
		t.Errorf("synced %v, want the three claims in order", store.resultFor)
	}
}

func TestIssueSync_RunDoesNotWaitAndShutdownCancels(t *testing.T) {
	var buf bytes.Buffer
	store := newFakeIssueStore(issueClaim(model.IssueSyncProgress{}))
	client := &fakeIssueClient{block: true, started: make(chan struct{}, 1)}
	task := NewIssueSyncTask(store, client, fakeCreds{token: "t"}, newFakeIssueSettings(), testIssueCfg(), NewAnonGate(), zerolog.New(&buf))
	task.now = func() time.Time { return srFixedNow }

	done := make(chan error, 1)
	go func() { done <- task.Run(context.Background()) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run blocked on an in-flight sync")
	}
	<-client.started

	stopped := make(chan struct{})
	go func() { task.Shutdown(); close(stopped) }()
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("Shutdown did not cancel the in-flight sync")
	}
	if n := store.count("RecordResult") + store.count("SaveProgress"); n != 0 {
		t.Errorf("a sync cancelled by shutdown wrote %d times", n)
	}
	if out := buf.String(); strings.Contains(out, `"level":"warn"`) || !strings.Contains(out, "cancelled by shutdown") {
		t.Errorf("log = %s, want only the shutdown line, no failure warning", out)
	}
	claims := store.count("ClaimDue")
	if err := task.Run(context.Background()); err != nil || store.count("ClaimDue") != claims {
		t.Errorf("Run after Shutdown: err=%v, claims %d -> %d, want none", err, claims, store.count("ClaimDue"))
	}
}

func TestIssueSyncTask_OffClaimsNothing(t *testing.T) {
	store := newFakeIssueStore(issueClaim(model.IssueSyncProgress{}))
	settings := newFakeIssueSettings()
	settings.set(model.IssueSyncSettings{Enabled: false, Interval: testIssueInterval, AnonInterval: testIssueAnonInterval})
	task := NewIssueSyncTask(store, &fakeIssueClient{}, fakeCreds{token: "t"}, settings, testIssueCfg(), NewAnonGate(), zerolog.Nop())

	if err := task.Run(context.Background()); err != nil {
		t.Fatalf("Run: %v", err)
	}
	task.wait()
	if n := store.count("PruneDeleted"); n != 1 {
		t.Errorf("PruneDeleted called %d times, want 1: pruning goes on while sync is off", n)
	}
	if n := store.count("ClaimDue"); n != 0 {
		t.Errorf("ClaimDue called %d times, want 0", n)
	}
}

func TestIssueSyncTask_SettingsErrorClaimsNothing(t *testing.T) {
	boom := errors.New("settings unavailable")
	store := newFakeIssueStore(issueClaim(model.IssueSyncProgress{}))
	settings := newFakeIssueSettings()
	settings.fail(boom)
	task := NewIssueSyncTask(store, &fakeIssueClient{}, fakeCreds{token: "t"}, settings, testIssueCfg(), NewAnonGate(), zerolog.Nop())

	err := task.Run(context.Background())
	task.wait()
	if !errors.Is(err, boom) {
		t.Fatalf("Run error = %v, want one wrapping the settings error", err)
	}
	if n := store.count("ClaimDue"); n != 0 {
		t.Errorf("ClaimDue called %d times, want 0", n)
	}
}

func TestIssueSyncTask_IntervalChangeAppliesToTheNextClaim(t *testing.T) {
	store := newFakeIssueStore()
	settings := newFakeIssueSettings()
	task := NewIssueSyncTask(store, &fakeIssueClient{}, fakeCreds{}, settings, testIssueCfg(), NewAnonGate(), zerolog.Nop())
	task.now = func() time.Time { return srFixedNow }

	settings.set(model.IssueSyncSettings{Enabled: true, Interval: 10 * time.Minute, AnonInterval: 60 * time.Minute})
	runIssueSync(t, task)
	settings.set(model.IssueSyncSettings{Enabled: true, Interval: time.Minute, AnonInterval: 2 * time.Minute})
	runIssueSync(t, task)

	store.mu.Lock()
	defer store.mu.Unlock()
	if len(store.claimArgs) != 2 {
		t.Fatalf("ClaimDue called %d times, want 2", len(store.claimArgs))
	}
	for i, want := range []struct{ interval, anon time.Duration }{{10 * time.Minute, 60 * time.Minute}, {time.Minute, 2 * time.Minute}} {
		got := store.claimArgs[i]
		if !got.staleBefore.Equal(srFixedNow.Add(-want.interval)) || !got.anonStaleBefore.Equal(srFixedNow.Add(-want.anon)) {
			t.Errorf("claim %d cutoffs = %v / %v, want now-%v / now-%v", i+1, got.staleBefore, got.anonStaleBefore, want.interval, want.anon)
		}
	}
}

func TestIssueSyncTask_TurnedOffWhileSyncing(t *testing.T) {
	store := newFakeIssueStore(issueClaim(model.IssueSyncProgress{}), issueClaim(model.IssueSyncProgress{}))
	settings := newFakeIssueSettings()
	client := &fakeIssueClient{
		issues:   []issueScripted[github.IssuePage]{isIssueNotModified()},
		comments: []issueScripted[github.CommentPage]{isCommentNotModified()},
	}
	client.onIssues = func() {
		settings.set(model.IssueSyncSettings{Enabled: false, Interval: testIssueInterval, AnonInterval: testIssueAnonInterval})
	}
	runIssueSync(t, NewIssueSyncTask(store, client, fakeCreds{token: "t"}, settings, testIssueCfg(), NewAnonGate(), zerolog.Nop()))

	assertOK(t, store.singleResult(t)) // the sync under way finished and recorded its result
	if n := store.count("ClaimDue"); n != 1 {
		t.Errorf("ClaimDue called %d times, want 1: the pool goroutine must not claim the next repository once sync is off", n)
	}
}

func TestIssueSync_TimeoutIsFetchFailed(t *testing.T) {
	store := newFakeIssueStore(issueClaim(model.IssueSyncProgress{}))
	client := &fakeIssueClient{block: true}
	cfg := testIssueCfg()
	cfg.Timeout = 20 * time.Millisecond
	task := NewIssueSyncTask(store, client, fakeCreds{token: "t"}, newFakeIssueSettings(), cfg, NewAnonGate(), zerolog.Nop())
	runIssueSync(t, task)

	assertErrorKey(t, store.singleResult(t), model.SourceRepoErrFetchFailed)
}

func TestIssueSync_RunPrunesFirst(t *testing.T) {
	var buf bytes.Buffer
	store := newFakeIssueStore()
	store.pruned = 42
	task := NewIssueSyncTask(store, &fakeIssueClient{}, fakeCreds{}, newFakeIssueSettings(), testIssueCfg(), NewAnonGate(), zerolog.New(&buf))
	runIssueSync(t, task)

	if len(store.events) < 2 || store.events[0] != "PruneDeleted" || store.events[1] != "ClaimDue" {
		t.Errorf("events = %v, want PruneDeleted before ClaimDue", store.events)
	}
	if !strings.Contains(buf.String(), `"issues_removed":42`) {
		t.Errorf("log = %s, want the removed count", buf.String())
	}
}

func TestIssueSync_RunReportsErrors(t *testing.T) {
	boom := errors.New("db down")
	store := newFakeIssueStore(issueClaim(model.IssueSyncProgress{}))
	store.pruneErr = boom
	client := &fakeIssueClient{
		issues:   []issueScripted[github.IssuePage]{isIssueNotModified()},
		comments: []issueScripted[github.CommentPage]{isCommentNotModified()},
	}
	task := newTestIssueTask(store, client, fakeCreds{token: "t"})
	err := task.Run(context.Background())
	task.wait()
	if err == nil || !strings.Contains(err.Error(), "pruning") {
		t.Fatalf("Run error = %v, want the prune failure", err)
	}
	assertOK(t, store.singleResult(t)) // a prune failure does not stop the syncs

	store = newFakeIssueStore()
	store.claimErr = boom
	err = newTestIssueTask(store, &fakeIssueClient{}, fakeCreds{}).Run(context.Background())
	if err == nil || !strings.Contains(err.Error(), "claiming due issue sync") {
		t.Fatalf("Run error = %v, want the claim failure", err)
	}
}

func TestIssueSync_StaleResultIsDropped(t *testing.T) {
	var buf bytes.Buffer
	store := newFakeIssueStore(issueClaim(model.IssueSyncProgress{}))
	store.recordErr = model.ErrNotFound
	client := &fakeIssueClient{
		issues:   []issueScripted[github.IssuePage]{isIssueNotModified()},
		comments: []issueScripted[github.CommentPage]{isCommentNotModified()},
	}
	task := NewIssueSyncTask(store, client, fakeCreds{token: "t"}, newFakeIssueSettings(), testIssueCfg(), NewAnonGate(), zerolog.New(&buf))
	runIssueSync(t, task)
	if !strings.Contains(buf.String(), "lease") || strings.Contains(buf.String(), `"level":"error"`) {
		t.Errorf("log = %s, want an info line about the lost lease and no error", buf.String())
	}

	buf.Reset()
	store = newFakeIssueStore(issueClaim(model.IssueSyncProgress{}))
	store.recordErr = errors.New("db down")
	client = &fakeIssueClient{
		issues:   []issueScripted[github.IssuePage]{isIssueNotModified()},
		comments: []issueScripted[github.CommentPage]{isCommentNotModified()},
	}
	task = NewIssueSyncTask(store, client, fakeCreds{token: "t"}, newFakeIssueSettings(), testIssueCfg(), NewAnonGate(), zerolog.New(&buf))
	runIssueSync(t, task)
	if !strings.Contains(buf.String(), "recording issue sync result failed") {
		t.Errorf("log = %s, want the record failure logged", buf.String())
	}
}

func TestNewIssueSyncTask_ConcurrencyAtLeastOne(t *testing.T) {
	cfg := testIssueCfg()
	cfg.Concurrency = 0
	if task := NewIssueSyncTask(newFakeIssueStore(), &fakeIssueClient{}, fakeCreds{}, newFakeIssueSettings(), cfg, NewAnonGate(), zerolog.Nop()); cap(task.slots) != 1 {
		t.Errorf("slots = %d, want 1", cap(task.slots))
	}
}

func TestIssueSync_TokenNeverLogged(t *testing.T) {
	var buf bytes.Buffer
	store := newFakeIssueStore(issueClaim(model.IssueSyncProgress{}))
	client := &fakeIssueClient{issues: []issueScripted[github.IssuePage]{{err: errors.New("github returned status 502")}}}
	task := NewIssueSyncTask(store, client, fakeCreds{token: "ghs_secret"}, newFakeIssueSettings(), testIssueCfg(), NewAnonGate(), zerolog.New(&buf).Level(zerolog.DebugLevel))
	runIssueSync(t, task)
	if buf.Len() == 0 || strings.Contains(buf.String(), "ghs_secret") {
		t.Errorf("log = %q, want a failure line without the token", buf.String())
	}
}
