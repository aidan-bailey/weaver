package workers

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/iotest"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/vcs"
	"github.com/aidan-bailey/weaver/internal/vcs/github"
)

// ciNow is the tasks' clock in these tests; ciT0 the newest run's creation.
var (
	ciNow = srFixedNow
	ciT0  = srFixedNow.Add(-10 * time.Minute)
)

type ciClaimArgs struct {
	staleBefore, activeStaleBefore, anonStaleBefore time.Time
	allowAnonymous                                  bool
	lease                                           time.Duration
}

type ciReplaceCall struct {
	runID int64
	jobs  int
	etag  string
	final bool
}

type ciUpsertJobsCall struct {
	runID int64
	jobs  int
}

type ciTouchCall struct {
	runID int64
	final bool
}

type ciSaveLogCall struct {
	jobID     int64
	state     string
	excerpt   *string
	truncated bool
}

// fakeCIStore records every call in events, in order, and answers from what
// the test set. Lists honour the limit they are given, as the queries' LIMIT
// does, and keep the order the test set (the queries' ORDER BY).
type fakeCIStore struct {
	mu        sync.Mutex
	claims    []*model.CISyncClaim
	claimArgs []ciClaimArgs
	events    []string

	upserted      [][]model.GitHubCIRun
	runsUnchanged bool // UpsertRuns reports no run inserted or changed
	upsertRunsErr error
	deleted       []int64

	belowFloor   []int64
	floorArgs    []time.Time
	floorChecked []time.Time // the checked-before cutoff of each ListUnfinishedBelowFloor
	floorLimit   int
	checked      []int64

	jobsTargets   []model.CIJobsTarget // unfinished and finished, each kind in the queries' order
	jobsLimits    [][2]int             // (unfinished, finished) limits of each ListJobsTargets
	replaced      []ciReplaceCall
	jobsUnchanged bool           // ReplaceJobs reports no job changed
	runGone       map[int64]bool // ReplaceJobs and TouchJobs answer ErrNotFound
	upsertedJobs  []ciUpsertJobsCall
	touched       []ciTouchCall

	logTargets []model.CILogTarget
	logLimit   int
	savedLogs  []ciSaveLogCall
	attempts   map[int64]int  // NoteLogAttempt counts; seeded from logTargets
	jobGone    map[int64]bool // SaveLog and NoteLogAttempt answer ErrNotFound

	backlog      model.CIBacklog
	backlogSince []time.Time

	results     []model.CISyncResult
	resultFor   []uuid.UUID
	recordErr   error
	pruneBefore []time.Time
	pruned      int64
	pruneErr    error
	claimErr    error
}

func newFakeCIStore(claims ...*model.CISyncClaim) *fakeCIStore {
	return &fakeCIStore{claims: claims, runGone: map[int64]bool{}, attempts: map[int64]int{}, jobGone: map[int64]bool{}}
}

func (s *fakeCIStore) note(event string) {
	s.events = append(s.events, event)
}

func (s *fakeCIStore) ClaimDue(_ context.Context, staleBefore, activeStaleBefore, anonStaleBefore time.Time, allowAnonymous bool, lease time.Duration) (*model.CISyncClaim, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.note("ClaimDue")
	s.claimArgs = append(s.claimArgs, ciClaimArgs{staleBefore, activeStaleBefore, anonStaleBefore, allowAnonymous, lease})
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

func (s *fakeCIStore) UpsertRuns(_ context.Context, _ uuid.UUID, runs []model.GitHubCIRun) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.note("UpsertRuns")
	if s.upsertRunsErr != nil {
		return 0, s.upsertRunsErr
	}
	s.upserted = append(s.upserted, runs)
	if s.runsUnchanged {
		return 0, nil
	}
	return len(runs), nil
}

func (s *fakeCIStore) DeleteRun(_ context.Context, _ uuid.UUID, runID int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.note("DeleteRun")
	s.deleted = append(s.deleted, runID)
	return nil
}

func (s *fakeCIStore) ListUnfinishedBelowFloor(_ context.Context, _ uuid.UUID, floor, checkedBefore time.Time, limit int) ([]int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.note("ListUnfinishedBelowFloor")
	s.floorArgs = append(s.floorArgs, floor)
	s.floorChecked = append(s.floorChecked, checkedBefore)
	s.floorLimit = limit
	return slices.Clone(s.belowFloor[:min(limit, len(s.belowFloor))]), nil
}

func (s *fakeCIStore) MarkChecked(_ context.Context, _ uuid.UUID, runID int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.note("MarkChecked")
	s.checked = append(s.checked, runID)
	return nil
}

func (s *fakeCIStore) ListJobsTargets(_ context.Context, _ uuid.UUID, unfinishedLimit, finishedLimit int) ([]model.CIJobsTarget, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.note("ListJobsTargets")
	s.jobsLimits = append(s.jobsLimits, [2]int{unfinishedLimit, finishedLimit})
	var unfinished, finished []model.CIJobsTarget
	for _, tg := range s.jobsTargets {
		if tg.Finished {
			finished = append(finished, tg)
		} else {
			unfinished = append(unfinished, tg)
		}
	}
	return slices.Concat(unfinished[:min(unfinishedLimit, len(unfinished))], finished[:min(finishedLimit, len(finished))]), nil
}

func (s *fakeCIStore) ReplaceJobs(_ context.Context, _ uuid.UUID, runID int64, jobs []model.GitHubCIJob, etag string, final bool) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.note("ReplaceJobs")
	if s.runGone[runID] {
		return false, model.ErrNotFound
	}
	s.replaced = append(s.replaced, ciReplaceCall{runID, len(jobs), etag, final})
	s.setTargetETag(runID, etag)
	return !s.jobsUnchanged, nil
}

func (s *fakeCIStore) UpsertJobs(_ context.Context, _ uuid.UUID, runID int64, jobs []model.GitHubCIJob) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.note("UpsertJobs")
	s.upsertedJobs = append(s.upsertedJobs, ciUpsertJobsCall{runID, len(jobs)})
	s.setTargetETag(runID, "") // as the store does: a partial read leaves no ETag
	return nil
}

// setTargetETag keeps a target's ETag as the store keeps jobs_etag, so a later
// sync sends what an earlier one saved.
func (s *fakeCIStore) setTargetETag(runID int64, etag string) {
	for i := range s.jobsTargets {
		if s.jobsTargets[i].RunID == runID {
			s.jobsTargets[i].ETag = etag
		}
	}
}

func (s *fakeCIStore) TouchJobs(_ context.Context, _ uuid.UUID, runID int64, final bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.note("TouchJobs")
	if s.runGone[runID] {
		return model.ErrNotFound
	}
	s.touched = append(s.touched, ciTouchCall{runID, final})
	return nil
}

func (s *fakeCIStore) ResetLogsForCredential(context.Context, uuid.UUID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.note("ResetLogsForCredential")
	return nil
}

func (s *fakeCIStore) MarkLogsNeedCredential(context.Context, uuid.UUID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.note("MarkLogsNeedCredential")
	return nil
}

func (s *fakeCIStore) ListLogTargets(_ context.Context, _ uuid.UUID, limit int) ([]model.CILogTarget, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.note("ListLogTargets")
	s.logLimit = limit
	return slices.Clone(s.logTargets[:min(limit, len(s.logTargets))]), nil
}

func (s *fakeCIStore) SaveLog(_ context.Context, _ uuid.UUID, jobID int64, state string, excerpt *string, truncated bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.note("SaveLog")
	if s.jobGone[jobID] {
		return model.ErrNotFound
	}
	s.savedLogs = append(s.savedLogs, ciSaveLogCall{jobID, state, excerpt, truncated})
	return nil
}

func (s *fakeCIStore) NoteLogAttempt(_ context.Context, _ uuid.UUID, jobID int64) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.note("NoteLogAttempt")
	if s.jobGone[jobID] {
		return 0, model.ErrNotFound
	}
	if _, ok := s.attempts[jobID]; !ok {
		for _, lt := range s.logTargets {
			if lt.JobID == jobID {
				s.attempts[jobID] = lt.Attempts
			}
		}
	}
	s.attempts[jobID]++
	return s.attempts[jobID], nil
}

func (s *fakeCIStore) Backlog(_ context.Context, _ uuid.UUID, activeSince time.Time) (model.CIBacklog, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.note("Backlog")
	s.backlogSince = append(s.backlogSince, activeSince)
	return s.backlog, nil
}

func (s *fakeCIStore) RecordResult(_ context.Context, repoID, _ uuid.UUID, res model.CISyncResult) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.note("RecordResult")
	if s.recordErr != nil {
		return s.recordErr
	}
	s.results = append(s.results, res)
	s.resultFor = append(s.resultFor, repoID)
	return nil
}

func (s *fakeCIStore) Prune(_ context.Context, updatedBefore time.Time) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.note("Prune")
	s.pruneBefore = append(s.pruneBefore, updatedBefore)
	return s.pruned, s.pruneErr
}

func (s *fakeCIStore) count(event string) int {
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

func (s *fakeCIStore) eventIndex(event string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Index(s.events, event)
}

func (s *fakeCIStore) singleResult(t *testing.T) model.CISyncResult {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.results) != 1 {
		t.Fatalf("recorded %d results, want 1: %+v", len(s.results), s.results)
	}
	return s.results[0]
}

type ciScripted[P any] struct {
	page P
	err  error
}

type ciListCall struct {
	branch, etag, token string
}

type ciJobsCall struct {
	runID int64
	page  int
	etag  string
}

type ciGetRun struct {
	run  model.GitHubCIRun
	rate github.RateInfo
	err  error
}

type ciLog struct {
	body func() io.Reader
	rate github.RateInfo
	err  error
}

// fakeCIClient pops scripted answers and records every request in seq, in
// order ("runs", "runs:<branch>", "workflows", "run:<id>", "jobs:<id>:<page>",
// "log:<id>"). An exhausted or missing script is an error, so a request the
// test did not expect fails the sync loudly.
type fakeCIClient struct {
	mu        sync.Mutex
	runs      []ciScripted[github.RunPage]
	workflows []ciScripted[github.WorkflowList]
	getRuns   map[int64]ciGetRun
	jobs      map[int64][]ciScripted[github.JobPage]
	logs      map[int64]ciLog

	seq        []string
	listCalls  []ciListCall
	jobsCalls  []ciJobsCall
	logsClosed int

	block   bool          // ListRuns waits for its context to end
	started chan struct{} // receives when a blocked ListRuns starts
}

func (c *fakeCIClient) ListRuns(ctx context.Context, _, token, branch, etag string) (github.RunPage, error) {
	c.mu.Lock()
	name := "runs"
	if branch != "" {
		name += ":" + branch
	}
	c.seq = append(c.seq, name)
	c.listCalls = append(c.listCalls, ciListCall{branch, etag, token})
	if c.block {
		c.mu.Unlock()
		if c.started != nil {
			c.started <- struct{}{}
		}
		<-ctx.Done()
		return github.RunPage{}, fmt.Errorf("listing CI runs: calling github: %w", ctx.Err())
	}
	defer c.mu.Unlock()
	if len(c.runs) == 0 {
		return github.RunPage{}, errors.New("runs script exhausted")
	}
	s := c.runs[0]
	c.runs = c.runs[1:]
	return s.page, s.err
}

func (c *fakeCIClient) GetRun(_ context.Context, _, _ string, runID int64) (model.GitHubCIRun, github.RateInfo, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.seq = append(c.seq, fmt.Sprintf("run:%d", runID))
	s, ok := c.getRuns[runID]
	if !ok {
		return model.GitHubCIRun{}, github.RateInfo{}, fmt.Errorf("no script for run %d", runID)
	}
	return s.run, s.rate, s.err
}

func (c *fakeCIClient) ListJobs(_ context.Context, _, _ string, runID int64, page int, etag string) (github.JobPage, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.seq = append(c.seq, fmt.Sprintf("jobs:%d:%d", runID, page))
	c.jobsCalls = append(c.jobsCalls, ciJobsCall{runID, page, etag})
	script := c.jobs[runID]
	if len(script) == 0 {
		return github.JobPage{}, fmt.Errorf("jobs script of run %d exhausted", runID)
	}
	s := script[0]
	c.jobs[runID] = script[1:]
	return s.page, s.err
}

func (c *fakeCIClient) ListWorkflows(context.Context, string, string) (github.WorkflowList, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.seq = append(c.seq, "workflows")
	if len(c.workflows) == 0 {
		return github.WorkflowList{}, errors.New("workflows script exhausted")
	}
	s := c.workflows[0]
	c.workflows = c.workflows[1:]
	return s.page, s.err
}

type ciTrackedBody struct {
	io.Reader
	c *fakeCIClient
}

func (b ciTrackedBody) Close() error {
	b.c.mu.Lock()
	defer b.c.mu.Unlock()
	b.c.logsClosed++
	return nil
}

func (c *fakeCIClient) JobLog(_ context.Context, _, _ string, jobID int64) (io.ReadCloser, github.RateInfo, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.seq = append(c.seq, fmt.Sprintf("log:%d", jobID))
	s, ok := c.logs[jobID]
	if !ok {
		return nil, github.RateInfo{}, fmt.Errorf("no script for the log of job %d", jobID)
	}
	if s.err != nil {
		return nil, github.RateInfo{}, s.err
	}
	return ciTrackedBody{s.body(), c}, s.rate, nil
}

func (c *fakeCIClient) sequence() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.seq)
}

func (c *fakeCIClient) requests() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.seq)
}

// ciRuns returns n finished runs with IDs from firstID, newest first, the
// newest created at ciT0 and each next one a minute earlier.
func ciRuns(firstID int64, n int) []model.GitHubCIRun {
	out := make([]model.GitHubCIRun, n)
	success := "success"
	for i := range out {
		created := ciT0.Add(-time.Duration(i) * time.Minute)
		out[i] = model.GitHubCIRun{
			RunID: firstID + int64(i), WorkflowID: 1, Status: "completed", Conclusion: &success, RunAttempt: 1,
			GitHubCreatedAt: created, GitHubUpdatedAt: created,
		}
	}
	return out
}

func ciRunPage(runs []model.GitHubCIRun, etag string) ciScripted[github.RunPage] {
	return ciScripted[github.RunPage]{page: github.RunPage{Runs: runs, ETag: etag}}
}

func ciRunsNotModified() ciScripted[github.RunPage] {
	return ciScripted[github.RunPage]{page: github.RunPage{NotModified: true}}
}

func ciRunsErr(err error) ciScripted[github.RunPage] {
	return ciScripted[github.RunPage]{err: fmt.Errorf("listing CI runs: %w", err)}
}

func ciWorkflows(complete bool, ids ...int64) ciScripted[github.WorkflowList] {
	return ciScripted[github.WorkflowList]{page: github.WorkflowList{ActiveIDs: ids, Complete: complete}}
}

// ciJobsPage is a page of n jobs of a run with total jobs.
func ciJobsPage(n, total int, etag string) ciScripted[github.JobPage] {
	jobs := make([]model.GitHubCIJob, n)
	for i := range jobs {
		jobs[i] = model.GitHubCIJob{JobID: int64(i + 1), Status: "completed", Steps: []model.GitHubCIStep{}}
	}
	return ciScripted[github.JobPage]{page: github.JobPage{Jobs: jobs, Total: total, ETag: etag}}
}

// ciJobsPages is every page of a run with total jobs; the first carries etag.
func ciJobsPages(total int, etag string) []ciScripted[github.JobPage] {
	var out []ciScripted[github.JobPage]
	for left := total; ; left -= github.ActionsPerPage {
		p := ciJobsPage(min(left, github.ActionsPerPage), total, "")
		if len(out) == 0 {
			p.page.ETag = etag
		}
		out = append(out, p)
		if left <= github.ActionsPerPage {
			return out
		}
	}
}

func ciJobsNotModified() ciScripted[github.JobPage] {
	return ciScripted[github.JobPage]{page: github.JobPage{NotModified: true}}
}

func ciStr(s string) *string { return &s }

// ciClaim is a claim of a repository whose default branch is defaultBranch
// (none when empty).
func ciClaim(p model.CISyncProgress, defaultBranch string) *model.CISyncClaim {
	repo := model.SourceRepo{ID: uuid.New(), URL: "https://github.com/acme/api", Provider: model.SourceRepoProviderGitHub}
	if defaultBranch != "" {
		repo.DefaultBranch = ciStr(defaultBranch)
	}
	return &model.CISyncClaim{Repo: repo, Token: uuid.New(), Progress: p}
}

// ciSeeded is claimed progress with nothing owed: the workflows read and the
// default branch "main" seeded.
func ciSeeded() model.CISyncProgress {
	return model.CISyncProgress{RunsETag: "e0", ActiveWorkflowIDs: []int64{7}, SeededBranch: ciStr("main")}
}

// The intervals newFakeCISettings starts with.
const (
	testCIInterval       = time.Minute
	testCIActiveInterval = 15 * time.Second
	testCIAnonInterval   = 30 * time.Minute
)

type fakeCISettings struct {
	mu  sync.Mutex
	s   model.CISyncSettings
	err error
}

func newFakeCISettings() *fakeCISettings {
	return &fakeCISettings{s: model.CISyncSettings{
		Enabled: true, Interval: testCIInterval, ActiveInterval: testCIActiveInterval, AnonInterval: testCIAnonInterval,
	}}
}

func (f *fakeCISettings) Effective(context.Context) (model.CISyncSettings, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.s, f.err
}

func (f *fakeCISettings) set(s model.CISyncSettings) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.s, f.err = s, nil
}

func (f *fakeCISettings) fail(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.err = err
}

func testCICfg() CISyncConfig {
	return CISyncConfig{Timeout: 2 * time.Minute, Concurrency: 1}
}

func newTestCITask(store ciSyncStore, client ciClient, creds credentialResolver, logger zerolog.Logger) *CISyncTask {
	t := NewCISyncTask(store, client, creds, newFakeCISettings(), testCICfg(), NewAnonGate(), logger)
	t.now = func() time.Time { return ciNow }
	return t
}

// runCITask runs one Run and waits for every sync it started.
func runCITask(t *testing.T, task *CISyncTask) {
	t.Helper()
	if err := task.Run(context.Background()); err != nil {
		t.Fatalf("Run: %v", err)
	}
	task.wait()
}

// runCISync runs a single claimed sync and returns the result it recorded.
func runCISync(t *testing.T, store *fakeCIStore, client *fakeCIClient, creds credentialResolver) model.CISyncResult {
	t.Helper()
	runCITask(t, newTestCITask(store, client, creds, zerolog.Nop()))
	return store.singleResult(t)
}

func assertCIOK(t *testing.T, res model.CISyncResult) {
	t.Helper()
	if res.Status != model.CISyncOK || res.ErrorKey != nil {
		t.Fatalf("result = %+v (key %v), want ok", res, deref(res.ErrorKey))
	}
}

func assertCIErrorKey(t *testing.T, res model.CISyncResult, key string) {
	t.Helper()
	if res.Status != model.CISyncError || res.ErrorKey == nil || *res.ErrorKey != key {
		t.Fatalf("result = %+v (key %v), want error %s", res, deref(res.ErrorKey), key)
	}
}

func deref(s *string) string {
	if s == nil {
		return "<nil>"
	}
	return *s
}

func assertSeq(t *testing.T, c *fakeCIClient, want ...string) {
	t.Helper()
	if got := c.sequence(); !slices.Equal(got, want) {
		t.Errorf("requests = %v, want %v", got, want)
	}
}

func TestCISync_FirstSync(t *testing.T) {
	t.Run("a short page covers every run", func(t *testing.T) {
		store := newFakeCIStore(ciClaim(model.CISyncProgress{}, "main"))
		client := &fakeCIClient{
			runs:      []ciScripted[github.RunPage]{ciRunPage(ciRuns(1, 3), "e1"), ciRunPage(ciRuns(101, 1), "")},
			workflows: []ciScripted[github.WorkflowList]{ciWorkflows(true, 11, 12)},
		}
		res := runCISync(t, store, client, fakeCreds{token: "t"})

		assertCIOK(t, res)
		assertSeq(t, client, "runs", "workflows", "runs:main")
		if want := []ciListCall{{"", "", "t"}, {"main", "", "t"}}; !slices.Equal(client.listCalls, want) {
			t.Errorf("list calls = %+v, want %+v", client.listCalls, want)
		}
		if len(store.upserted) != 2 || len(store.upserted[0]) != 3 || len(store.upserted[1]) != 1 {
			t.Errorf("upserted %d batches, want the list's 3 runs then the seed's 1", len(store.upserted))
		}
		p := res.Progress
		if p.RunsETag != "e1" || p.ListFloorAt != nil || !slices.Equal(p.ActiveWorkflowIDs, []int64{11, 12}) ||
			deref(p.SeededBranch) != "main" || p.Anonymous {
			t.Errorf("progress = %+v (seeded %s)", p, deref(p.SeededBranch))
		}
		if !res.Changed {
			t.Error("Changed = false after inserting runs")
		}
	})

	t.Run("a full page sets the floor to its oldest run", func(t *testing.T) {
		store := newFakeCIStore(ciClaim(model.CISyncProgress{SeededBranch: ciStr("main")}, "main"))
		client := &fakeCIClient{
			runs:      []ciScripted[github.RunPage]{ciRunPage(ciRuns(1, github.ActionsPerPage), "e1")},
			workflows: []ciScripted[github.WorkflowList]{ciWorkflows(true, 11)},
		}
		res := runCISync(t, store, client, fakeCreds{token: "t"})

		assertCIOK(t, res)
		oldest := ciT0.Add(-time.Duration(github.ActionsPerPage-1) * time.Minute)
		if res.Progress.ListFloorAt == nil || !res.Progress.ListFloorAt.Equal(oldest) {
			t.Errorf("ListFloorAt = %v, want the oldest run's creation %v", res.Progress.ListFloorAt, oldest)
		}
	})

	t.Run("no active workflow is stored as an empty list, not as never read", func(t *testing.T) {
		store := newFakeCIStore(ciClaim(model.CISyncProgress{}, ""))
		client := &fakeCIClient{
			runs:      []ciScripted[github.RunPage]{ciRunPage(nil, "e1")},
			workflows: []ciScripted[github.WorkflowList]{ciWorkflows(true)},
		}
		res := runCISync(t, store, client, fakeCreds{token: "t"})

		assertCIOK(t, res)
		if res.Progress.ActiveWorkflowIDs == nil || len(res.Progress.ActiveWorkflowIDs) != 0 {
			t.Errorf("ActiveWorkflowIDs = %#v, want an empty, non-nil list", res.Progress.ActiveWorkflowIDs)
		}
		if store.count("UpsertRuns") != 0 || res.Changed {
			t.Errorf("an empty page upserted %d times, Changed = %v", store.count("UpsertRuns"), res.Changed)
		}
	})
}

func TestCISync_NotModified(t *testing.T) {
	t.Run("nothing owed", func(t *testing.T) {
		store := newFakeCIStore(ciClaim(ciSeeded(), "main"))
		client := &fakeCIClient{runs: []ciScripted[github.RunPage]{ciRunsNotModified()}}
		res := runCISync(t, store, client, fakeCreds{token: "t"})

		assertCIOK(t, res)
		assertSeq(t, client, "runs")
		if client.listCalls[0].etag != "e0" {
			t.Errorf("list sent ETag %q, want the saved e0", client.listCalls[0].etag)
		}
		p := res.Progress
		if res.Changed || p.RunsETag != "e0" || !slices.Equal(p.ActiveWorkflowIDs, []int64{7}) || deref(p.SeededBranch) != "main" {
			t.Errorf("result = %+v, want the claimed progress and Changed false", res)
		}
		if n := store.count("ListUnfinishedBelowFloor"); n != 0 {
			t.Errorf("below-floor runs listed %d times without a floor", n)
		}
	})

	t.Run("the seed still runs when owed", func(t *testing.T) {
		p := ciSeeded()
		p.SeededBranch = ciStr("dev")
		store := newFakeCIStore(ciClaim(p, "main"))
		store.runsUnchanged = true
		client := &fakeCIClient{runs: []ciScripted[github.RunPage]{ciRunsNotModified(), ciRunPage(ciRuns(1, 2), "ignored")}}
		res := runCISync(t, store, client, fakeCreds{token: "t"})

		assertCIOK(t, res)
		assertSeq(t, client, "runs", "runs:main")
		if deref(res.Progress.SeededBranch) != "main" || res.Progress.RunsETag != "e0" {
			t.Errorf("progress = %+v, want seeded main and the list's ETag kept", res.Progress)
		}
		if res.Changed {
			t.Error("Changed = true, but no run was inserted or changed")
		}
	})
}

func TestCISync_Reseed(t *testing.T) {
	p := ciSeeded()
	p.SeededBranch = ciStr("master")
	store := newFakeCIStore(ciClaim(p, "main"))
	client := &fakeCIClient{
		runs:      []ciScripted[github.RunPage]{ciRunPage(ciRuns(1, 1), "e1"), ciRunPage(ciRuns(50, 1), "")},
		workflows: []ciScripted[github.WorkflowList]{ciWorkflows(true, 7)},
	}
	res := runCISync(t, store, client, fakeCreds{token: "t"})

	assertCIOK(t, res)
	assertSeq(t, client, "runs", "workflows", "runs:main")
	if deref(res.Progress.SeededBranch) != "main" {
		t.Errorf("SeededBranch = %s, want main", deref(res.Progress.SeededBranch))
	}
}

func TestCISync_NoDefaultBranch(t *testing.T) {
	for _, seeded := range []*string{nil, ciStr("main")} {
		p := ciSeeded()
		p.SeededBranch = seeded
		store := newFakeCIStore(ciClaim(p, ""))
		client := &fakeCIClient{
			runs:      []ciScripted[github.RunPage]{ciRunPage(ciRuns(1, 1), "e1")},
			workflows: []ciScripted[github.WorkflowList]{ciWorkflows(true, 7)},
		}
		res := runCISync(t, store, client, fakeCreds{token: "t"})

		assertCIOK(t, res)
		assertSeq(t, client, "runs", "workflows")
		if deref(res.Progress.SeededBranch) != deref(seeded) {
			t.Errorf("SeededBranch = %s, want the claimed %s", deref(res.Progress.SeededBranch), deref(seeded))
		}
	}
}

func TestCISync_WorkflowsIncomplete(t *testing.T) {
	for _, claimed := range [][]int64{nil, {1, 2}} {
		p := ciSeeded()
		p.ActiveWorkflowIDs = claimed
		store := newFakeCIStore(ciClaim(p, "main"))
		client := &fakeCIClient{
			runs:      []ciScripted[github.RunPage]{ciRunPage(ciRuns(1, 1), "e1")},
			workflows: []ciScripted[github.WorkflowList]{ciWorkflows(false, 3)},
		}
		res := runCISync(t, store, client, fakeCreds{token: "t"})

		assertCIOK(t, res)
		if !reflect.DeepEqual(res.Progress.ActiveWorkflowIDs, claimed) {
			t.Errorf("ActiveWorkflowIDs = %#v, want the claimed %#v", res.Progress.ActiveWorkflowIDs, claimed)
		}
	}
}

// The workflows are read on a sync whose list changed only when they were
// never read or were read more than 10 minutes ago: the list changes every
// active interval while a run is in flight, the workflows when someone edits
// a workflow file.
func TestCISync_WorkflowsReadAtMostEvery10Minutes(t *testing.T) {
	p := ciSeeded()
	p.WorkflowsReadAt = nil // never read, though IDs are stored
	claim := ciClaim(p, "main")
	client := &fakeCIClient{
		runs: []ciScripted[github.RunPage]{
			ciRunPage(ciRuns(1, 1), "e1"), ciRunPage(ciRuns(1, 2), "e2"), ciRunPage(ciRuns(1, 3), "e3"),
		},
		workflows: []ciScripted[github.WorkflowList]{ciWorkflows(true, 7), ciWorkflows(true, 7, 8)},
	}
	workflowReads := func() int {
		n := 0
		for _, r := range client.sequence() {
			if r == "workflows" {
				n++
			}
		}
		return n
	}
	for _, step := range []struct {
		after     time.Duration
		reads     int
		readAt    time.Duration
		workflows []int64
	}{
		{0, 1, 0, []int64{7}},                                  // never read: read
		{time.Minute, 1, 0, []int64{7}},                        // a minute later: not again
		{11 * time.Minute, 2, 11 * time.Minute, []int64{7, 8}}, // 11 minutes after the read: again
	} {
		store := newFakeCIStore(claim)
		task := newTestCITask(store, client, fakeCreds{token: "t"}, zerolog.Nop())
		now := ciNow.Add(step.after)
		task.now = func() time.Time { return now }
		runCITask(t, task)
		res := store.singleResult(t)
		assertCIOK(t, res)
		if got := workflowReads(); got != step.reads {
			t.Errorf("after the sync at +%v: %d workflows requests, want %d (requests %v)", step.after, got, step.reads, client.sequence())
		}
		if at := res.Progress.WorkflowsReadAt; at == nil || !at.Equal(ciNow.Add(step.readAt)) {
			t.Errorf("after the sync at +%v: WorkflowsReadAt = %v, want %v", step.after, at, ciNow.Add(step.readAt))
		}
		if !slices.Equal(res.Progress.ActiveWorkflowIDs, step.workflows) {
			t.Errorf("after the sync at +%v: ActiveWorkflowIDs = %v, want %v", step.after, res.Progress.ActiveWorkflowIDs, step.workflows)
		}
		claim = ciClaim(res.Progress, "main") // the next claim carries what this sync recorded
	}
}

func TestCISync_BelowFloor(t *testing.T) {
	floor := ciT0.Add(-time.Hour)
	p := ciSeeded()
	p.ListFloorAt = &floor
	store := newFakeCIStore(ciClaim(p, "main"))
	store.belowFloor = []int64{1, 2, 3, 4, 5, 6, 7}
	finished := ciRuns(2, 1)[0]
	unfinished := func(id int64) model.GitHubCIRun {
		r := ciRuns(id, 1)[0]
		r.Status, r.Conclusion = "in_progress", nil
		return r
	}
	client := &fakeCIClient{
		runs: []ciScripted[github.RunPage]{ciRunsNotModified()},
		getRuns: map[int64]ciGetRun{
			1: {err: fmt.Errorf("getting CI run 1: %w", vcs.ErrNotFound)},
			2: {run: finished},
			3: {run: unfinished(3)}, 4: {run: unfinished(4)}, 5: {run: unfinished(5)},
		},
	}
	res := runCISync(t, store, client, fakeCreds{token: "t"})

	assertCIOK(t, res)
	assertSeq(t, client, "runs", "run:1", "run:2", "run:3", "run:4", "run:5")
	if len(store.floorArgs) != 1 || !store.floorArgs[0].Equal(floor) || store.floorLimit != ciSyncBelowFloorLimit {
		t.Errorf("below-floor listed with %v limit %d, want floor %v limit %d", store.floorArgs, store.floorLimit, floor, ciSyncBelowFloorLimit)
	}
	// A run read alone in the last 10 minutes is not read again: a run stuck
	// for days costs one request per interval, not one per sync.
	if want := ciNow.Add(-ciSyncBelowFloorEvery); len(store.floorChecked) != 1 || !store.floorChecked[0].Equal(want) {
		t.Errorf("below-floor checked-before = %v, want now - %v (%v)", store.floorChecked, ciSyncBelowFloorEvery, want)
	}
	if !slices.Equal(store.deleted, []int64{1}) {
		t.Errorf("deleted = %v, want the run GitHub answered 404 for", store.deleted)
	}
	if !slices.Equal(store.checked, []int64{2, 3, 4, 5}) {
		t.Errorf("checked = %v, want every run read", store.checked)
	}
	if len(store.upserted) != 4 || store.upserted[0][0].RunID != 2 || store.upserted[0][0].Status != "completed" {
		t.Errorf("upserted = %+v, want each run read, the finished one first", store.upserted)
	}
	if !res.Changed {
		t.Error("Changed = false after deleting a run")
	}
}

func TestCISync_Jobs(t *testing.T) {
	t.Run("each kind of read", func(t *testing.T) {
		store := newFakeCIStore(ciClaim(ciSeeded(), "main"))
		store.jobsTargets = []model.CIJobsTarget{
			{RunID: 1, ETag: "j1"},
			{RunID: 2, Finished: true},
			{RunID: 3, ETag: "j3", Finished: true},
			{RunID: 4, Finished: true},
			{RunID: 5, Finished: true},
		}
		client := &fakeCIClient{
			runs: []ciScripted[github.RunPage]{ciRunsNotModified()},
			jobs: map[int64][]ciScripted[github.JobPage]{
				1: {ciJobsPage(2, 2, "n1")},
				2: {ciJobsPage(0, 0, "n2")},
				3: {ciJobsNotModified()},
				4: {{err: fmt.Errorf("listing jobs of CI run 4: %w", vcs.ErrNotFound)}},
				5: ciJobsPages(250, "n5"),
			},
		}
		res := runCISync(t, store, client, fakeCreds{token: "t"})

		assertCIOK(t, res)
		wantCalls := []ciJobsCall{{1, 1, "j1"}, {2, 1, ""}, {3, 1, "j3"}, {4, 1, ""}, {5, 1, ""}, {5, 2, ""}, {5, 3, ""}}
		if !slices.Equal(client.jobsCalls, wantCalls) {
			t.Errorf("jobs calls = %+v, want %+v", client.jobsCalls, wantCalls)
		}
		// Run 5 took three pages: page 1's ETag does not cover pages 2 and 3, so none is kept.
		wantReplaced := []ciReplaceCall{{1, 2, "n1", false}, {2, 0, "n2", true}, {5, 250, "", true}}
		if !slices.Equal(store.replaced, wantReplaced) {
			t.Errorf("replaced = %+v, want %+v", store.replaced, wantReplaced)
		}
		if want := []ciTouchCall{{3, true}}; !slices.Equal(store.touched, want) {
			t.Errorf("touched = %+v, want %+v", store.touched, want)
		}
		if !slices.Equal(store.deleted, []int64{4}) {
			t.Errorf("deleted = %v, want run 4", store.deleted)
		}
		if len(store.upsertedJobs) != 0 {
			t.Errorf("UpsertJobs called for a whole read: %+v", store.upsertedJobs)
		}
		if !res.Changed {
			t.Error("Changed = false after replacing jobs")
		}
	})

	t.Run("a run removed mid-sync is skipped", func(t *testing.T) {
		store := newFakeCIStore(ciClaim(ciSeeded(), "main"))
		store.jobsTargets = []model.CIJobsTarget{{RunID: 1, Finished: true}, {RunID: 2, Finished: true}, {RunID: 3, ETag: "j3"}}
		store.runGone = map[int64]bool{1: true, 3: true}
		store.jobsUnchanged = true
		client := &fakeCIClient{
			runs: []ciScripted[github.RunPage]{ciRunsNotModified()},
			jobs: map[int64][]ciScripted[github.JobPage]{
				1: {ciJobsPage(1, 1, "")}, 2: {ciJobsPage(1, 1, "")}, 3: {ciJobsNotModified()},
			},
		}
		res := runCISync(t, store, client, fakeCreds{token: "t"})

		assertCIOK(t, res)
		if want := []ciReplaceCall{{2, 1, "", true}}; !slices.Equal(store.replaced, want) {
			t.Errorf("replaced = %+v, want %+v", store.replaced, want)
		}
		if res.Changed {
			t.Error("Changed = true, but no job changed")
		}
	})
}

func TestCISync_JobsETagCoversTheWholeRead(t *testing.T) {
	// Two syncs of one repository. Run 1 reads in one page, so its ETag is kept
	// and the next sync's read is answered 304. Run 5 reads in three pages and
	// once had a one-page ETag ("old"): its whole read keeps no ETag, so the
	// next sync asks unconditionally and reads every page again, and a change
	// on page 2 or 3 is never hidden behind a 304 on page 1.
	store := newFakeCIStore(ciClaim(ciSeeded(), "main"), ciClaim(ciSeeded(), "main"))
	store.jobsTargets = []model.CIJobsTarget{{RunID: 1}, {RunID: 5, ETag: "old"}}
	client := &fakeCIClient{
		runs: []ciScripted[github.RunPage]{ciRunsNotModified(), ciRunsNotModified()},
		jobs: map[int64][]ciScripted[github.JobPage]{
			1: {ciJobsPage(2, 2, "n1"), ciJobsNotModified()},
			5: slices.Concat(ciJobsPages(250, "n5"), ciJobsPages(250, "n5b")),
		},
	}
	runCITask(t, newTestCITask(store, client, fakeCreds{token: "t"}, zerolog.Nop()))

	if len(store.results) != 2 {
		t.Fatalf("recorded %d results, want 2", len(store.results))
	}
	want := []ciJobsCall{
		{1, 1, ""}, {5, 1, "old"}, {5, 2, ""}, {5, 3, ""}, // first sync
		{1, 1, "n1"}, {5, 1, ""}, {5, 2, ""}, {5, 3, ""}, // second sync
	}
	if !slices.Equal(client.jobsCalls, want) {
		t.Errorf("jobs calls = %+v, want %+v", client.jobsCalls, want)
	}
	wantReplaced := []ciReplaceCall{{1, 2, "n1", false}, {5, 250, "", false}, {5, 250, "", false}}
	if !slices.Equal(store.replaced, wantReplaced) {
		t.Errorf("replaced = %+v, want %+v", store.replaced, wantReplaced)
	}
	if want := []ciTouchCall{{1, false}}; !slices.Equal(store.touched, want) {
		t.Errorf("touched = %+v, want the one-page run's 304 %+v", store.touched, want)
	}
}

func TestCISync_JobsBudget(t *testing.T) {
	t.Run("forty finished targets", func(t *testing.T) {
		store := newFakeCIStore(ciClaim(ciSeeded(), "main"))
		store.backlog = model.CIBacklog{JobsOwed: true} // what the store answers after this sync
		client := &fakeCIClient{runs: []ciScripted[github.RunPage]{ciRunsNotModified()}, jobs: map[int64][]ciScripted[github.JobPage]{}}
		for id := int64(1); id <= 40; id++ {
			store.jobsTargets = append(store.jobsTargets, model.CIJobsTarget{RunID: id, Finished: true})
			client.jobs[id] = []ciScripted[github.JobPage]{ciJobsPage(1, 1, "")}
		}
		res := runCISync(t, store, client, fakeCreds{token: "t"})

		assertCIOK(t, res)
		if n := client.requests(); n != ciSyncRequestBudget {
			t.Errorf("sent %d requests, want the budget %d", n, ciSyncRequestBudget)
		}
		if len(store.replaced) != ciSyncRequestBudget-1 {
			t.Errorf("replaced %d runs' jobs, want %d", len(store.replaced), ciSyncRequestBudget-1)
		}
		if res.Progress.CaughtUp {
			t.Error("CaughtUp = true, but finished runs still owe their jobs")
		}
	})

	t.Run("a read cut after page 1 of 3", func(t *testing.T) {
		store := newFakeCIStore(ciClaim(ciSeeded(), "main"))
		store.backlog = model.CIBacklog{JobsOwed: true}
		client := &fakeCIClient{runs: []ciScripted[github.RunPage]{ciRunsNotModified()}, jobs: map[int64][]ciScripted[github.JobPage]{}}
		for id := int64(1); id <= ciSyncRequestBudget-2; id++ {
			store.jobsTargets = append(store.jobsTargets, model.CIJobsTarget{RunID: id, Finished: true})
			client.jobs[id] = []ciScripted[github.JobPage]{ciJobsPage(1, 1, "")}
		}
		store.jobsTargets = append(store.jobsTargets, model.CIJobsTarget{RunID: 99, Finished: true})
		client.jobs[99] = ciJobsPages(250, "n99")
		res := runCISync(t, store, client, fakeCreds{token: "t"})

		assertCIOK(t, res)
		if n := client.requests(); n != ciSyncRequestBudget {
			t.Errorf("sent %d requests, want the budget %d", n, ciSyncRequestBudget)
		}
		if want := []ciUpsertJobsCall{{99, 100}}; !slices.Equal(store.upsertedJobs, want) {
			t.Errorf("upserted jobs = %+v, want %+v", store.upsertedJobs, want)
		}
		for _, r := range store.replaced {
			if r.runID == 99 {
				t.Errorf("a read the budget cut short replaced the jobs: %+v", r)
			}
		}
		if res.Progress.CaughtUp {
			t.Error("CaughtUp = true, but run 99 still owes its jobs")
		}
	})
}

func TestCISync_JobsOversized(t *testing.T) {
	for _, finished := range []bool{true, false} {
		var buf bytes.Buffer
		store := newFakeCIStore(ciClaim(ciSeeded(), "main"))
		store.jobsTargets = []model.CIJobsTarget{{RunID: 9, Finished: finished}}
		client := &fakeCIClient{
			runs: []ciScripted[github.RunPage]{ciRunsNotModified()},
			jobs: map[int64][]ciScripted[github.JobPage]{9: ciJobsPages(3000, "n9")},
		}
		runCITask(t, newTestCITask(store, client, fakeCreds{token: "t"}, zerolog.New(&buf)))
		res := store.singleResult(t)

		assertCIOK(t, res)
		pages := ciSyncRequestBudget - 2
		if want := []ciReplaceCall{{9, pages * github.ActionsPerPage, "", true}}; !slices.Equal(store.replaced, want) {
			t.Errorf("finished=%v: replaced = %+v, want %+v", finished, store.replaced, want)
		}
		if len(client.jobsCalls) != pages {
			t.Errorf("finished=%v: read %d pages, want %d", finished, len(client.jobsCalls), pages)
		}
		if out := buf.String(); !strings.Contains(out, `"level":"warn"`) || !strings.Contains(out, `"run_id":9`) {
			t.Errorf("log = %s, want a warning naming the run", out)
		}
	}
}

func TestCISync_JobsOversizedCutShort(t *testing.T) {
	// 28 one-page runs leave one request: run 99, more than a whole budget can
	// read, is cut after its page 1 and still stored as final, without page
	// 1's ETag, which does not cover the pages it never read.
	store := newFakeCIStore(ciClaim(ciSeeded(), "main"))
	client := &fakeCIClient{runs: []ciScripted[github.RunPage]{ciRunsNotModified()}}
	ciUnfinishedTargets(store, client, 1, ciSyncRequestBudget-2, true)
	store.jobsTargets = append(store.jobsTargets, model.CIJobsTarget{RunID: 99, ETag: "old", Finished: true})
	client.jobs[99] = ciJobsPages(3000, "n99")
	res := runCISync(t, store, client, fakeCreds{token: "t"})

	assertCIOK(t, res)
	pages := 1
	last := store.replaced[len(store.replaced)-1]
	if want := (ciReplaceCall{99, pages * github.ActionsPerPage, "", true}); last != want {
		t.Errorf("run 99 replaced %+v, want %+v", last, want)
	}
	if len(store.upsertedJobs) != 0 {
		t.Errorf("an oversized run cut short was upserted: %+v", store.upsertedJobs)
	}
}

// ciLogText is a job log: one line per step, each stamped inside its step.
const ciLogText = "2026-12-16T10:00:05.0000000Z setup ok\n" +
	"2026-12-16T10:00:15.0000000Z boom in step 2\n" +
	"2026-12-16T10:00:25.0000000Z between steps\n" +
	"2026-12-16T10:00:35.0000000Z slow step 3\n" +
	"2026-12-16T10:00:55.0000000Z step 4 output\n"

// ciLogSteps are the steps of ciLogText's job: a success, a failure, a
// timeout, and a failure with no end time.
func ciLogSteps() []model.GitHubCIStep {
	at := func(sec int) *time.Time {
		t := time.Date(2026, 12, 16, 10, 0, sec, 0, time.UTC)
		return &t
	}
	success, failure, timedOut := "success", "failure", "timed_out"
	return []model.GitHubCIStep{
		{Number: 1, Status: "completed", Conclusion: &success, StartedAt: at(0), CompletedAt: at(10)},
		{Number: 2, Status: "completed", Conclusion: &failure, StartedAt: at(10), CompletedAt: at(20)},
		{Number: 3, Status: "completed", Conclusion: &timedOut, StartedAt: at(30), CompletedAt: at(40)},
		{Number: 4, Status: "completed", Conclusion: &failure, StartedAt: at(50)},
	}
}

func ciLogBody(text string) func() io.Reader {
	return func() io.Reader { return strings.NewReader(text) }
}

// ciRepeatReader repeats line for ever; wrap it in a LimitReader.
type ciRepeatReader struct {
	line []byte
	pos  int
}

func (r *ciRepeatReader) Read(p []byte) (int, error) {
	n := 0
	for n < len(p) {
		c := copy(p[n:], r.line[r.pos:])
		n += c
		r.pos = (r.pos + c) % len(r.line)
	}
	return n, nil
}

func ciTooLargeBody() io.Reader {
	line := []byte(strings.Repeat("x", 1023) + "\n")
	return io.LimitReader(&ciRepeatReader{line: line}, github.CILogMaxBytes+4096)
}

// ciLogSync runs a sync with a credential whose only work is the logs.
func ciLogSync(t *testing.T, targets []model.CILogTarget, logs map[int64]ciLog) (*fakeCIStore, *fakeCIClient, model.CISyncResult, string) {
	t.Helper()
	var buf bytes.Buffer
	store := newFakeCIStore(ciClaim(ciSeeded(), "main"))
	store.logTargets = targets
	client := &fakeCIClient{runs: []ciScripted[github.RunPage]{ciRunsNotModified()}, logs: logs}
	runCITask(t, newTestCITask(store, client, fakeCreds{token: "t"}, zerolog.New(&buf)))
	return store, client, store.singleResult(t), buf.String()
}

func TestCISync_Logs(t *testing.T) {
	t.Run("three downloads, each outcome stored", func(t *testing.T) {
		var targets []model.CILogTarget
		for id := int64(1); id <= 5; id++ {
			targets = append(targets, model.CILogTarget{JobID: id, Steps: ciLogSteps()})
		}
		store, client, res, _ := ciLogSync(t, targets, map[int64]ciLog{
			1: {body: ciLogBody(ciLogText)},
			2: {err: fmt.Errorf("downloading: %w", vcs.ErrNotFound)},
			3: {body: ciTooLargeBody},
		})

		assertCIOK(t, res)
		assertSeq(t, client, "runs", "log:1", "log:2", "log:3")
		if store.logLimit != ciSyncLogLimit {
			t.Errorf("log targets listed with limit %d, want %d", store.logLimit, ciSyncLogLimit)
		}
		if len(store.savedLogs) != 3 {
			t.Fatalf("saved %d logs, want 3: %+v", len(store.savedLogs), store.savedLogs)
		}
		got := store.savedLogs[0]
		if got.jobID != 1 || got.state != model.CILogStored || deref(got.excerpt) != "boom in step 2\nslow step 3" || got.truncated {
			t.Errorf("job 1 saved %+v (excerpt %q), want stored with the failed and timed-out steps' lines", got, deref(got.excerpt))
		}
		if got := store.savedLogs[1]; got.jobID != 2 || got.state != model.CILogGone || got.excerpt != nil {
			t.Errorf("job 2 saved %+v, want gone", got)
		}
		if got := store.savedLogs[2]; got.jobID != 3 || got.state != model.CILogTooLarge || got.excerpt != nil {
			t.Errorf("job 3 saved %+v, want too_large", got)
		}
		if client.logsClosed != 2 {
			t.Errorf("closed %d log bodies, want 2", client.logsClosed)
		}
		if !res.Changed {
			t.Error("Changed = false after saving logs")
		}
	})

	t.Run("a transient failure counts an attempt and logs no URL", func(t *testing.T) {
		store, _, res, out := ciLogSync(t, []model.CILogTarget{{JobID: 4}}, map[int64]ciLog{
			4: {err: errors.New(`downloading job log: Get "https://storage.example/log?sig=SECRET": connection reset`)},
		})

		assertCIOK(t, res)
		if store.attempts[4] != 1 || len(store.savedLogs) != 0 {
			t.Errorf("attempts = %d, saved = %+v; want one attempt and the log left pending", store.attempts[4], store.savedLogs)
		}
		if strings.Contains(out, "SECRET") || !strings.Contains(out, `"job_id":4`) {
			t.Errorf("log = %s, want a line naming the job and never the download's error text", out)
		}
		if res.Changed {
			t.Error("Changed = true, but no log state moved")
		}
	})

	t.Run("a body that fails mid-read is transient", func(t *testing.T) {
		store, _, res, _ := ciLogSync(t, []model.CILogTarget{{JobID: 4}}, map[int64]ciLog{
			4: {body: func() io.Reader { return iotest.ErrReader(errors.New("connection reset")) }},
		})

		assertCIOK(t, res)
		if store.attempts[4] != 1 || len(store.savedLogs) != 0 {
			t.Errorf("attempts = %d, saved = %+v; want one attempt", store.attempts[4], store.savedLogs)
		}
	})

	t.Run("the last attempt gives up", func(t *testing.T) {
		store, _, res, _ := ciLogSync(t, []model.CILogTarget{{JobID: 5, Attempts: ciSyncLogAttempts - 1}}, map[int64]ciLog{
			5: {err: errors.New("downloading job log: connection reset")},
		})

		assertCIOK(t, res)
		if want := []ciSaveLogCall{{5, model.CILogGone, nil, false}}; !slices.Equal(store.savedLogs, want) {
			t.Errorf("saved = %+v, want %+v", store.savedLogs, want)
		}
	})

	t.Run("a job removed mid-sync is skipped", func(t *testing.T) {
		var targets []model.CILogTarget
		for id := int64(1); id <= 3; id++ {
			targets = append(targets, model.CILogTarget{JobID: id})
		}
		store := newFakeCIStore(ciClaim(ciSeeded(), "main"))
		store.logTargets = targets
		store.jobGone = map[int64]bool{1: true, 2: true}
		client := &fakeCIClient{runs: []ciScripted[github.RunPage]{ciRunsNotModified()}, logs: map[int64]ciLog{
			1: {body: ciLogBody(ciLogText)},
			2: {err: errors.New("connection reset")},
			3: {body: ciLogBody(ciLogText)},
		}}
		res := runCISync(t, store, client, fakeCreds{token: "t"})

		assertCIOK(t, res)
		if len(store.savedLogs) != 1 || store.savedLogs[0].jobID != 3 {
			t.Errorf("saved = %+v, want only job 3", store.savedLogs)
		}
	})

	for _, tt := range []struct {
		name string
		err  error
		key  string
	}{
		{"a rate limit ends the sync", vcs.ErrRateLimited, model.SourceRepoErrRateLimited},
		{"an auth failure ends the sync", vcs.ErrAuth, model.SourceRepoErrAuthFailed},
	} {
		t.Run(tt.name, func(t *testing.T) {
			store, client, res, out := ciLogSync(t, []model.CILogTarget{{JobID: 1}, {JobID: 2}}, map[int64]ciLog{
				1: {err: fmt.Errorf("downloading https://storage.example/?sig=SECRET: %w", tt.err)},
			})

			assertCIErrorKey(t, res, tt.key)
			assertSeq(t, client, "runs", "log:1")
			if store.count("NoteLogAttempt") != 0 || len(store.savedLogs) != 0 {
				t.Errorf("a %v counted an attempt or saved a log", tt.err)
			}
			if strings.Contains(out, "SECRET") {
				t.Errorf("log = %s, want no download error text", out)
			}
		})
	}
}

func TestCISync_LogsWithoutCredential(t *testing.T) {
	store := newFakeCIStore(ciClaim(ciSeeded(), "main"))
	store.logTargets = []model.CILogTarget{{JobID: 1}}
	client := &fakeCIClient{runs: []ciScripted[github.RunPage]{ciRunsNotModified()}, logs: map[int64]ciLog{1: {body: ciLogBody(ciLogText)}}}
	res := runCISync(t, store, client, fakeCreds{})

	assertCIOK(t, res)
	assertSeq(t, client, "runs")
	if store.count("MarkLogsNeedCredential") != 1 || store.count("ListLogTargets") != 0 || store.count("ResetLogsForCredential") != 0 {
		t.Errorf("events = %v, want pending logs marked as needing a credential and nothing listed", store.events)
	}
	if !res.Progress.Anonymous {
		t.Error("Anonymous = false for a sync without a credential")
	}
}

func TestCISync_LogsAfterCredential(t *testing.T) {
	store := newFakeCIStore(ciClaim(ciSeeded(), "main"))
	client := &fakeCIClient{runs: []ciScripted[github.RunPage]{ciRunsNotModified()}}
	res := runCISync(t, store, client, fakeCreds{token: "t"})

	assertCIOK(t, res)
	reset, list := store.eventIndex("ResetLogsForCredential"), store.eventIndex("ListLogTargets")
	if reset < 0 || list < 0 || reset > list || store.count("MarkLogsNeedCredential") != 0 {
		t.Errorf("events = %v, want needs_credential logs reset before the targets are listed", store.events)
	}
}

func TestCISync_CaughtUpAndActive(t *testing.T) {
	for _, tt := range []struct {
		name            string
		backlog         model.CIBacklog
		caughtUp, activ bool
	}{
		{"jobs owed", model.CIBacklog{JobsOwed: true}, false, false},
		{"logs pending", model.CIBacklog{LogsPending: true}, false, false},
		{"neither", model.CIBacklog{}, true, false},
		{"active", model.CIBacklog{Active: true}, true, true},
		{"active with jobs owed", model.CIBacklog{Active: true, JobsOwed: true}, false, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			p := ciSeeded()
			p.CaughtUp, p.Active = !tt.caughtUp, !tt.activ // the claim's values must not survive
			store := newFakeCIStore(ciClaim(p, "main"))
			store.backlog = tt.backlog
			client := &fakeCIClient{runs: []ciScripted[github.RunPage]{ciRunsNotModified()}}
			res := runCISync(t, store, client, fakeCreds{token: "t"})

			assertCIOK(t, res)
			if res.Progress.CaughtUp != tt.caughtUp || res.Progress.Active != tt.activ {
				t.Errorf("caught up %v, active %v; want %v, %v", res.Progress.CaughtUp, res.Progress.Active, tt.caughtUp, tt.activ)
			}
			if len(store.backlogSince) != 1 || !store.backlogSince[0].Equal(ciNow.Add(-ciSyncActiveWindow)) {
				t.Errorf("Backlog asked with %v, want now - %v", store.backlogSince, ciSyncActiveWindow)
			}
		})
	}
}

func TestCISync_CredentialReserve(t *testing.T) {
	low := github.RateInfo{Known: true, Remaining: ciSyncTokenReserve - 1, Reset: ciNow.Add(time.Hour)}

	t.Run("with work left the sync fails as rate limited and keeps its progress", func(t *testing.T) {
		store := newFakeCIStore(ciClaim(ciSeeded(), "main"))
		store.jobsTargets = []model.CIJobsTarget{{RunID: 1, Finished: true}}
		store.backlog = model.CIBacklog{JobsOwed: true}
		page := ciRunPage(ciRuns(1, 3), "e1")
		page.page.Rate = low
		client := &fakeCIClient{runs: []ciScripted[github.RunPage]{page}}
		task := newTestCITask(store, client, fakeCreds{token: "t"}, zerolog.Nop())
		runCITask(t, task)
		res := store.singleResult(t)

		assertCIErrorKey(t, res, model.SourceRepoErrRateLimited)
		assertSeq(t, client, "runs")
		p := res.Progress
		if p.RunsETag != "e1" || !slices.Equal(p.ActiveWorkflowIDs, []int64{7}) || p.CaughtUp || !res.Changed {
			t.Errorf("result = %+v, want the list's progress saved and the workflows as claimed", res)
		}
		if task.gate.Closed(ciNow) {
			t.Error("a credential's low quota closed the anonymous gate")
		}
	})

	t.Run("with nothing left the sync is ok", func(t *testing.T) {
		store := newFakeCIStore(ciClaim(ciSeeded(), "main"))
		store.jobsTargets = []model.CIJobsTarget{{RunID: 1, Finished: true}}
		jobs := ciJobsPage(1, 1, "")
		jobs.page.Rate = low
		client := &fakeCIClient{
			runs: []ciScripted[github.RunPage]{ciRunsNotModified()},
			jobs: map[int64][]ciScripted[github.JobPage]{1: {jobs}},
		}
		res := runCISync(t, store, client, fakeCreds{token: "t"})

		assertCIOK(t, res)
		if !res.Progress.CaughtUp {
			t.Error("CaughtUp = false, but nothing was left to do")
		}
	})

	t.Run("a 304 never counts", func(t *testing.T) {
		store := newFakeCIStore(ciClaim(ciSeeded(), "main"))
		store.jobsTargets = []model.CIJobsTarget{{RunID: 1}}
		notModified := ciRunsNotModified()
		notModified.page.Rate = low
		client := &fakeCIClient{
			runs: []ciScripted[github.RunPage]{notModified},
			jobs: map[int64][]ciScripted[github.JobPage]{1: {ciJobsPage(1, 1, "")}},
		}
		res := runCISync(t, store, client, fakeCreds{token: "t"})

		assertCIOK(t, res)
		assertSeq(t, client, "runs", "jobs:1:1")
	})
}

// ciUnfinishedTargets adds n unfinished runs from firstID whose jobs read in one page.
func ciUnfinishedTargets(store *fakeCIStore, client *fakeCIClient, firstID int64, n int, finished bool) {
	if client.jobs == nil {
		client.jobs = map[int64][]ciScripted[github.JobPage]{}
	}
	for id := firstID; id < firstID+int64(n); id++ {
		store.jobsTargets = append(store.jobsTargets, model.CIJobsTarget{RunID: id, Finished: finished})
		client.jobs[id] = []ciScripted[github.JobPage]{ciJobsPage(1, 1, "")}
	}
}

func TestCISync_ManyUnfinishedRunsDoNotHotLoop(t *testing.T) {
	store := newFakeCIStore(ciClaim(ciSeeded(), "main"))
	store.backlog = model.CIBacklog{Active: true} // the unfinished runs are recent; nothing that ends is owed
	client := &fakeCIClient{runs: []ciScripted[github.RunPage]{ciRunsNotModified()}}
	ciUnfinishedTargets(store, client, 1, 40, false)
	res := runCISync(t, store, client, fakeCreds{token: "t"})

	assertCIOK(t, res)
	if n := len(client.jobsCalls); n != ciSyncUnfinishedJobsLimit {
		t.Errorf("read the jobs of %d unfinished runs, want the cap %d", n, ciSyncUnfinishedJobsLimit)
	}
	if want := [][2]int{{ciSyncUnfinishedJobsLimit, ciSyncRequestBudget - 1}}; !slices.Equal(store.jobsLimits, want) {
		t.Errorf("ListJobsTargets limits = %v, want %v", store.jobsLimits, want)
	}
	// The claim makes a repository due before its interval only while its last
	// sync with a credential did not fail and has not caught up. Caught up and
	// ok, this one waits out its active interval.
	if !res.Progress.CaughtUp || !res.Progress.Active {
		t.Errorf("progress = %+v, want caught up and active: unfinished runs are polling, not backlog", res.Progress)
	}
}

func TestCISync_UnfinishedDoNotStarveBacklog(t *testing.T) {
	store := newFakeCIStore(ciClaim(ciSeeded(), "main"))
	client := &fakeCIClient{runs: []ciScripted[github.RunPage]{ciRunsNotModified()}, logs: map[int64]ciLog{}}
	ciUnfinishedTargets(store, client, 1, 40, false)
	ciUnfinishedTargets(store, client, 101, 4, true)
	for id := int64(1001); id <= 1002; id++ {
		store.logTargets = append(store.logTargets, model.CILogTarget{JobID: id})
		client.logs[id] = ciLog{body: ciLogBody(ciLogText)}
	}
	res := runCISync(t, store, client, fakeCreds{token: "t"})

	assertCIOK(t, res)
	var finished []int64
	for _, r := range store.replaced {
		if r.runID > 100 && r.final {
			finished = append(finished, r.runID)
		}
	}
	if !slices.Equal(finished, []int64{101, 102, 103, 104}) {
		t.Errorf("finished runs read whole = %v, want all four", finished)
	}
	if len(store.savedLogs) != 2 {
		t.Errorf("saved %d logs, want both pending ones", len(store.savedLogs))
	}
	if n := client.requests(); n != 1+ciSyncUnfinishedJobsLimit+4+2 {
		t.Errorf("sent %d requests, want the list, %d unfinished, 4 finished and 2 logs", n, ciSyncUnfinishedJobsLimit)
	}
}

func TestCISync_LogsKeepTheirShareOfTheBudget(t *testing.T) {
	store := newFakeCIStore(ciClaim(ciSeeded(), "main"))
	store.backlog = model.CIBacklog{JobsOwed: true}
	client := &fakeCIClient{runs: []ciScripted[github.RunPage]{ciRunsNotModified()}, logs: map[int64]ciLog{}}
	ciUnfinishedTargets(store, client, 1, 40, true)
	for id := int64(1001); id <= 1002; id++ {
		store.logTargets = append(store.logTargets, model.CILogTarget{JobID: id})
		client.logs[id] = ciLog{body: ciLogBody(ciLogText)}
	}
	res := runCISync(t, store, client, fakeCreds{token: "t"})

	assertCIOK(t, res)
	if len(store.savedLogs) != 2 {
		t.Errorf("saved %d logs, want both pending ones: the jobs step must leave them their requests", len(store.savedLogs))
	}
	if n := client.requests(); n != ciSyncRequestBudget {
		t.Errorf("sent %d requests, want the whole budget %d", n, ciSyncRequestBudget)
	}
	if want := [][2]int{{ciSyncUnfinishedJobsLimit, ciSyncRequestBudget - 1 - 2}}; !slices.Equal(store.jobsLimits, want) {
		t.Errorf("ListJobsTargets limits = %v, want %v", store.jobsLimits, want)
	}
}

func TestCISync_AnonymousGate(t *testing.T) {
	newTask := func(store *fakeCIStore, client *fakeCIClient, gate *AnonGate) *CISyncTask {
		task := NewCISyncTask(store, client, fakeCreds{}, newFakeCISettings(), testCICfg(), gate, zerolog.Nop())
		task.now = func() time.Time { return ciNow }
		return task
	}

	t.Run("a low anonymous quota closes the gate both tasks share", func(t *testing.T) {
		gate := NewAnonGate()
		reset := ciNow.Add(20 * time.Minute)
		page := ciRunPage(ciRuns(1, 1), "e1")
		page.page.Rate = github.RateInfo{Known: true, Remaining: ciSyncAnonReserve - 1, Reset: reset}
		store := newFakeCIStore(ciClaim(model.CISyncProgress{}, "main"))
		client := &fakeCIClient{runs: []ciScripted[github.RunPage]{page}}
		task := newTask(store, client, gate)
		runCITask(t, task)
		res := store.singleResult(t)

		assertCIOK(t, res)
		assertSeq(t, client, "runs")
		if !res.Progress.Anonymous || !res.Progress.CaughtUp {
			t.Errorf("progress = %+v, want anonymous and caught up: nothing that ends is owed", res.Progress)
		}
		if !gate.Closed(ciNow) || gate.Closed(reset) {
			t.Error("the gate is not closed until the quota's reset")
		}

		issueStore := newFakeIssueStore()
		issueTask := NewIssueSyncTask(issueStore, &fakeIssueClient{}, fakeCreds{}, newFakeIssueSettings(), testIssueCfg(), gate, zerolog.Nop())
		issueTask.now = func() time.Time { return ciNow }
		runIssueSync(t, issueTask)
		if issueStore.lastClaimArgs().allowAnonymous {
			t.Error("issue sync claimed anonymous repositories through the gate CI sync closed")
		}

		runCITask(t, task)
		store.mu.Lock()
		defer store.mu.Unlock()
		if args := store.claimArgs[len(store.claimArgs)-1]; args.allowAnonymous {
			t.Error("CI sync claimed anonymous repositories through a closed gate")
		}
	})

	t.Run("an anonymous rate limit closes it for an hour", func(t *testing.T) {
		gate := NewAnonGate()
		store := newFakeCIStore(ciClaim(model.CISyncProgress{}, "main"))
		client := &fakeCIClient{runs: []ciScripted[github.RunPage]{ciRunsErr(vcs.ErrRateLimited)}}
		runCITask(t, newTask(store, client, gate))

		assertCIErrorKey(t, store.singleResult(t), model.SourceRepoErrRateLimited)
		if !gate.Closed(ciNow.Add(59*time.Minute)) || gate.Closed(ciNow.Add(time.Hour)) {
			t.Error("the gate is not closed for an hour")
		}
	})

	t.Run("a closed gate sends nothing", func(t *testing.T) {
		gate := NewAnonGate()
		gate.Block(ciNow.Add(10 * time.Minute))
		store := newFakeCIStore(ciClaim(model.CISyncProgress{}, "main"))
		client := &fakeCIClient{}
		runCITask(t, newTask(store, client, gate))
		res := store.singleResult(t)

		assertCIErrorKey(t, res, model.SourceRepoErrRateLimited)
		if n := client.requests(); n != 0 {
			t.Errorf("%d requests were sent through a closed gate", n)
		}
		if !res.Progress.Anonymous {
			t.Error("Anonymous = false for a sync without a credential")
		}
	})

	t.Run("a sync with a credential ignores it", func(t *testing.T) {
		gate := NewAnonGate()
		gate.Block(ciNow.Add(10 * time.Minute))
		store := newFakeCIStore(ciClaim(ciSeeded(), "main"))
		client := &fakeCIClient{runs: []ciScripted[github.RunPage]{ciRunsNotModified()}}
		task := NewCISyncTask(store, client, fakeCreds{token: "t"}, newFakeCISettings(), testCICfg(), gate, zerolog.Nop())
		task.now = func() time.Time { return ciNow }
		runCITask(t, task)

		assertCIOK(t, store.singleResult(t))
		assertSeq(t, client, "runs")
	})
}

func TestCISync_AnonymousBudget(t *testing.T) {
	store := newFakeCIStore(ciClaim(ciSeeded(), "main"))
	client := &fakeCIClient{runs: []ciScripted[github.RunPage]{ciRunsNotModified()}, jobs: map[int64][]ciScripted[github.JobPage]{}}
	for id := int64(1); id <= 10; id++ {
		store.jobsTargets = append(store.jobsTargets, model.CIJobsTarget{RunID: id})
		client.jobs[id] = []ciScripted[github.JobPage]{ciJobsPage(1, 1, "")}
	}
	res := runCISync(t, store, client, fakeCreds{})

	assertCIOK(t, res)
	if n := client.requests(); n != ciSyncAnonRequestBudget {
		t.Errorf("sent %d requests without a credential, want %d", n, ciSyncAnonRequestBudget)
	}
}

func TestCISync_ErrorKeys(t *testing.T) {
	for _, tt := range []struct {
		name  string
		creds fakeCreds
		list  error
		key   string
	}{
		{"actions forbidden", fakeCreds{token: "t"}, vcs.ErrActionsForbidden, model.SourceRepoErrActionsForbidden},
		{"not found", fakeCreds{token: "t"}, vcs.ErrNotFound, model.SourceRepoErrNotFound},
		{"auth", fakeCreds{token: "t"}, vcs.ErrAuth, model.SourceRepoErrAuthFailed},
		{"rate limited", fakeCreds{token: "t"}, vcs.ErrRateLimited, model.SourceRepoErrRateLimited},
		{"anything else", fakeCreds{token: "t"}, errors.New("boom"), model.SourceRepoErrFetchFailed},
		{"credential", fakeCreds{err: &CredentialError{Key: model.SourceRepoErrAppUnavailable, Err: vcs.ErrAuth}}, nil, model.SourceRepoErrAppUnavailable},
		{"credential lookup", fakeCreds{err: errors.New("database down")}, nil, model.SourceRepoErrFetchFailed},
	} {
		t.Run(tt.name, func(t *testing.T) {
			store := newFakeCIStore(ciClaim(ciSeeded(), "main"))
			client := &fakeCIClient{}
			if tt.list != nil {
				client.runs = []ciScripted[github.RunPage]{ciRunsErr(tt.list)}
			}
			res := runCISync(t, store, client, tt.creds)

			assertCIErrorKey(t, res, tt.key)
			if p := res.Progress; p.RunsETag != "e0" || !slices.Equal(p.ActiveWorkflowIDs, []int64{7}) || deref(p.SeededBranch) != "main" {
				t.Errorf("progress = %+v, want the claimed progress kept", p)
			}
		})
	}

	if got := model.SourceRepoErrActionsForbidden; got != "repo_actions_forbidden" {
		t.Errorf("SourceRepoErrActionsForbidden = %q", got)
	}
}

func TestCISync_ErrorKeepsOnlyAppliedProgress(t *testing.T) {
	t.Run("a failed seed keeps the list's progress", func(t *testing.T) {
		store := newFakeCIStore(ciClaim(model.CISyncProgress{RunsETag: "e0", SeededBranch: ciStr("master")}, "main"))
		client := &fakeCIClient{
			runs:      []ciScripted[github.RunPage]{ciRunPage(ciRuns(1, github.ActionsPerPage), "e1"), ciRunsErr(errors.New("boom"))},
			workflows: []ciScripted[github.WorkflowList]{ciWorkflows(true, 4)},
		}
		res := runCISync(t, store, client, fakeCreds{token: "t"})

		assertCIErrorKey(t, res, model.SourceRepoErrFetchFailed)
		p := res.Progress
		if p.RunsETag != "e1" || p.ListFloorAt == nil || !slices.Equal(p.ActiveWorkflowIDs, []int64{4}) || deref(p.SeededBranch) != "master" {
			t.Errorf("progress = %+v (seeded %s), want the list and workflows applied and the seed as claimed", p, deref(p.SeededBranch))
		}
		if !res.Changed {
			t.Error("Changed = false, but the list's runs were stored")
		}
	})

	t.Run("a failed workflows read keeps the claimed workflows", func(t *testing.T) {
		store := newFakeCIStore(ciClaim(ciSeeded(), "main"))
		client := &fakeCIClient{
			runs:      []ciScripted[github.RunPage]{ciRunPage(ciRuns(1, 1), "e1")},
			workflows: []ciScripted[github.WorkflowList]{{err: fmt.Errorf("listing workflows: %w", vcs.ErrActionsForbidden)}},
		}
		res := runCISync(t, store, client, fakeCreds{token: "t"})

		assertCIErrorKey(t, res, model.SourceRepoErrActionsForbidden)
		if p := res.Progress; p.RunsETag != "e1" || !slices.Equal(p.ActiveWorkflowIDs, []int64{7}) {
			t.Errorf("progress = %+v", p)
		}
	})

	t.Run("a failed store write keeps the claimed ETag", func(t *testing.T) {
		store := newFakeCIStore(ciClaim(ciSeeded(), "main"))
		store.upsertRunsErr = errors.New("database down")
		client := &fakeCIClient{runs: []ciScripted[github.RunPage]{ciRunPage(ciRuns(1, 1), "e1")}}
		res := runCISync(t, store, client, fakeCreds{token: "t"})

		assertCIErrorKey(t, res, model.SourceRepoErrFetchFailed)
		if res.Progress.RunsETag != "e0" {
			t.Errorf("RunsETag = %q, want the claimed e0: the page's runs were not stored", res.Progress.RunsETag)
		}
	})
}

func TestCISync_LeaseLost(t *testing.T) {
	t.Run("a lost lease at record is not an error", func(t *testing.T) {
		var buf bytes.Buffer
		store := newFakeCIStore(ciClaim(ciSeeded(), "main"))
		store.recordErr = model.ErrNotFound
		client := &fakeCIClient{runs: []ciScripted[github.RunPage]{ciRunsNotModified()}}
		runCITask(t, newTestCITask(store, client, fakeCreds{token: "t"}, zerolog.New(&buf)))

		if store.events[len(store.events)-2] != "RecordResult" || store.count("RecordResult") != 1 {
			t.Errorf("events = %v, want RecordResult once and then only the next claim", store.events)
		}
		if out := buf.String(); strings.Contains(out, `"level":"error"`) || !strings.Contains(out, "lease was lost") {
			t.Errorf("log = %s, want an info line about the lost lease and no error", out)
		}
	})

	t.Run("a shutdown mid-sync records nothing", func(t *testing.T) {
		var buf bytes.Buffer
		store := newFakeCIStore(ciClaim(ciSeeded(), "main"))
		client := &fakeCIClient{block: true, started: make(chan struct{}, 1)}
		task := newTestCITask(store, client, fakeCreds{token: "t"}, zerolog.New(&buf))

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
		if n := store.count("RecordResult"); n != 0 {
			t.Errorf("a sync cancelled by shutdown recorded %d results", n)
		}
		if out := buf.String(); strings.Contains(out, `"level":"warn"`) || !strings.Contains(out, "cancelled by shutdown") {
			t.Errorf("log = %s, want only the shutdown line", out)
		}
		claims := store.count("ClaimDue")
		if err := task.Run(context.Background()); err != nil || store.count("ClaimDue") != claims {
			t.Errorf("Run after Shutdown: err=%v, claims %d -> %d, want none", err, claims, store.count("ClaimDue"))
		}
	})
}

func TestCISync_TimeoutStillRecords(t *testing.T) {
	store := newFakeCIStore(ciClaim(ciSeeded(), "main"))
	client := &fakeCIClient{block: true}
	cfg := testCICfg()
	cfg.Timeout = 20 * time.Millisecond
	task := NewCISyncTask(store, client, fakeCreds{token: "t"}, newFakeCISettings(), cfg, NewAnonGate(), zerolog.Nop())
	runCITask(t, task)

	assertCIErrorKey(t, store.singleResult(t), model.SourceRepoErrFetchFailed)
}

func TestCISync_DisabledStillPrunes(t *testing.T) {
	t.Run("switched off", func(t *testing.T) {
		var buf bytes.Buffer
		store := newFakeCIStore(ciClaim(ciSeeded(), "main"))
		store.pruned = 3
		task := newTestCITask(store, &fakeCIClient{}, fakeCreds{token: "t"}, zerolog.New(&buf))
		settings := newFakeCISettings()
		settings.set(model.CISyncSettings{Enabled: false, Interval: testCIInterval, ActiveInterval: testCIActiveInterval, AnonInterval: testCIAnonInterval})
		task.settings = settings
		runCITask(t, task)

		if len(store.pruneBefore) != 1 || !store.pruneBefore[0].Equal(ciNow.Add(-ciSyncRetention)) {
			t.Errorf("Prune called with %v, want once with now - %v", store.pruneBefore, ciSyncRetention)
		}
		if n := store.count("ClaimDue"); n != 0 {
			t.Errorf("ClaimDue called %d times while off", n)
		}
		if !strings.Contains(buf.String(), `"runs_removed":3`) {
			t.Errorf("log = %s, want the pruned count", buf.String())
		}
	})

	t.Run("a settings error claims nothing", func(t *testing.T) {
		boom := errors.New("settings unavailable")
		store := newFakeCIStore(ciClaim(ciSeeded(), "main"))
		task := newTestCITask(store, &fakeCIClient{}, fakeCreds{token: "t"}, zerolog.Nop())
		settings := newFakeCISettings()
		settings.fail(boom)
		task.settings = settings

		err := task.Run(context.Background())
		task.wait()
		if !errors.Is(err, boom) {
			t.Fatalf("Run error = %v, want one wrapping the settings error", err)
		}
		if n := store.count("ClaimDue"); n != 0 {
			t.Errorf("ClaimDue called %d times", n)
		}
	})

	t.Run("at most once every 10 minutes per task", func(t *testing.T) {
		// The task runs every poll interval and the prune scans the runs
		// table, so most runs skip it.
		store := newFakeCIStore()
		task := newTestCITask(store, &fakeCIClient{}, fakeCreds{token: "t"}, zerolog.Nop())
		var want []time.Time
		for _, step := range []struct {
			after  time.Duration
			prunes bool
		}{
			{0, true},
			{5 * time.Second, false},
			{ciSyncPruneEvery - time.Second, false},
			{ciSyncPruneEvery, true},
			{ciSyncPruneEvery + time.Minute, false},
			{2*ciSyncPruneEvery + time.Second, true},
		} {
			now := ciNow.Add(step.after)
			task.now = func() time.Time { return now }
			runCITask(t, task)
			if step.prunes {
				want = append(want, now.Add(-ciSyncRetention))
			}
			if !slices.EqualFunc(store.pruneBefore, want, time.Time.Equal) {
				t.Fatalf("after the run at +%v: Prune called with %v, want %v", step.after, store.pruneBefore, want)
			}
		}
	})

	t.Run("a prune error is returned and the claim goes on", func(t *testing.T) {
		boom := errors.New("prune failed")
		store := newFakeCIStore()
		store.pruneErr = boom
		task := newTestCITask(store, &fakeCIClient{}, fakeCreds{token: "t"}, zerolog.Nop())

		err := task.Run(context.Background())
		task.wait()
		if !errors.Is(err, boom) || store.count("ClaimDue") != 1 {
			t.Errorf("Run error = %v, claims %d; want the prune error and one claim", err, store.count("ClaimDue"))
		}
	})

	t.Run("a claim error is returned", func(t *testing.T) {
		boom := errors.New("claim failed")
		store := newFakeCIStore()
		store.claimErr = boom
		task := newTestCITask(store, &fakeCIClient{}, fakeCreds{token: "t"}, zerolog.Nop())

		err := task.Run(context.Background())
		task.wait()
		if !errors.Is(err, boom) {
			t.Errorf("Run error = %v, want the claim error", err)
		}
	})
}

func TestCISync_ClaimUsesSettings(t *testing.T) {
	store := newFakeCIStore()
	task := newTestCITask(store, &fakeCIClient{}, fakeCreds{token: "t"}, zerolog.Nop())
	settings := newFakeCISettings()
	task.settings = settings
	runCITask(t, task)
	settings.set(model.CISyncSettings{Enabled: true, Interval: 2 * time.Minute, ActiveInterval: 30 * time.Second, AnonInterval: time.Hour})
	runCITask(t, task)

	store.mu.Lock()
	defer store.mu.Unlock()
	if len(store.claimArgs) != 2 {
		t.Fatalf("ClaimDue called %d times, want 2", len(store.claimArgs))
	}
	for i, want := range []struct{ interval, active, anon time.Duration }{
		{testCIInterval, testCIActiveInterval, testCIAnonInterval},
		{2 * time.Minute, 30 * time.Second, time.Hour},
	} {
		got := store.claimArgs[i]
		if !got.staleBefore.Equal(ciNow.Add(-want.interval)) || !got.activeStaleBefore.Equal(ciNow.Add(-want.active)) ||
			!got.anonStaleBefore.Equal(ciNow.Add(-want.anon)) {
			t.Errorf("claim %d cutoffs = %v / %v / %v", i+1, got.staleBefore, got.activeStaleBefore, got.anonStaleBefore)
		}
		if got.lease != testCICfg().Timeout+time.Minute || !got.allowAnonymous {
			t.Errorf("claim %d lease = %v, allowAnonymous = %v", i+1, got.lease, got.allowAnonymous)
		}
	}
}

func TestCISync_FinishedSyncClaimsNextDue(t *testing.T) {
	a, b, c := ciClaim(ciSeeded(), "main"), ciClaim(ciSeeded(), "main"), ciClaim(ciSeeded(), "main")
	store := newFakeCIStore(a, b, c)
	client := &fakeCIClient{runs: []ciScripted[github.RunPage]{ciRunsNotModified(), ciRunsNotModified(), ciRunsNotModified()}}
	runCITask(t, newTestCITask(store, client, fakeCreds{token: "t"}, zerolog.Nop()))

	store.mu.Lock()
	defer store.mu.Unlock()
	if !slices.Equal(store.resultFor, []uuid.UUID{a.Repo.ID, b.Repo.ID, c.Repo.ID}) {
		t.Errorf("synced %v, want the three claims in order", store.resultFor)
	}
}

func TestCISync_RunDoesNotBlock(t *testing.T) {
	store := newFakeCIStore(ciClaim(ciSeeded(), "main"))
	client := &fakeCIClient{block: true, started: make(chan struct{}, 4)}
	cfg := testCICfg()
	cfg.Concurrency = 2
	task := NewCISyncTask(store, client, fakeCreds{token: "t"}, newFakeCISettings(), cfg, NewAnonGate(), zerolog.Nop())
	task.now = func() time.Time { return ciNow }
	defer task.Shutdown()

	runReturns := func() {
		t.Helper()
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
	}
	runReturns()
	<-client.started
	if n := store.count("ClaimDue"); n != 2 {
		t.Fatalf("first Run claimed %d times, want 2 (one sync, then nothing due)", n)
	}

	store.mu.Lock()
	store.claims = append(store.claims, ciClaim(ciSeeded(), "main"), ciClaim(ciSeeded(), "main"))
	store.mu.Unlock()
	runReturns()
	<-client.started
	if n := store.count("ClaimDue"); n != 3 {
		t.Errorf("second Run claimed %d more times, want 1: only one slot was free", n-2)
	}
	store.mu.Lock()
	left := len(store.claims)
	store.mu.Unlock()
	if left != 1 {
		t.Errorf("%d claims left, want 1", left)
	}
}

func TestNewCISyncTask_ConcurrencyAtLeastOne(t *testing.T) {
	cfg := testCICfg()
	cfg.Concurrency = 0
	if task := NewCISyncTask(newFakeCIStore(), &fakeCIClient{}, fakeCreds{}, newFakeCISettings(), cfg, NewAnonGate(), zerolog.Nop()); cap(task.slots) != 1 {
		t.Errorf("slots = %d, want 1", cap(task.slots))
	}
}

// Neither a log download's error, whose text can carry the storage host's
// signed URL, nor a failed sync's error ever puts that URL or the credential
// into the worker's log.
func TestCISync_SignedURLAndTokenNeverLogged(t *testing.T) {
	const token, sig = "ghs_ci_secret_token", "sig=SIGNED_SECRET"
	leaky := fmt.Errorf(`downloading job log: Get "https://storage.example/blob/secret-path?%s": %s refused: %w`, sig, token, errors.New("EOF"))
	assertClean := func(t *testing.T, log string) {
		t.Helper()
		if log == "" {
			t.Fatal("nothing was logged, want a failure line")
		}
		for _, secret := range []string{token, "SIGNED_SECRET", "sig=", "secret-path"} {
			if strings.Contains(log, secret) {
				t.Errorf("log holds %q: %s", secret, log)
			}
		}
	}

	t.Run("a log download error", func(t *testing.T) {
		var buf bytes.Buffer
		store := newFakeCIStore(ciClaim(ciSeeded(), "main"))
		store.logTargets = []model.CILogTarget{{JobID: 1, Steps: ciLogSteps()}}
		store.attempts[1] = ciSyncLogAttempts - 1 // this failure is the last: the log is given up as gone
		client := &fakeCIClient{runs: []ciScripted[github.RunPage]{ciRunsNotModified()}, logs: map[int64]ciLog{1: {err: leaky}}}
		runCITask(t, newTestCITask(store, client, fakeCreds{token: token}, zerolog.New(&buf).Level(zerolog.DebugLevel)))

		assertCIOK(t, store.singleResult(t))
		if len(store.savedLogs) != 1 || store.savedLogs[0].state != model.CILogGone {
			t.Errorf("saved logs = %+v, want job 1 gone", store.savedLogs)
		}
		assertClean(t, buf.String())
	})

	t.Run("a failed sync", func(t *testing.T) {
		var buf bytes.Buffer
		store := newFakeCIStore(ciClaim(ciSeeded(), "main"))
		client := &fakeCIClient{runs: []ciScripted[github.RunPage]{ciRunsErr(errors.New("github returned status 502"))}}
		runCITask(t, newTestCITask(store, client, fakeCreds{token: token}, zerolog.New(&buf).Level(zerolog.DebugLevel)))

		assertCIErrorKey(t, store.singleResult(t), model.SourceRepoErrFetchFailed)
		assertClean(t, buf.String())
	})
}
