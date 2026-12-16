package handler

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/service"
)

type cihScope struct {
	scope *model.ProjectScope
	err   error
	calls []model.ScopeQuery
}

func (s *cihScope) ResolveScope(_ context.Context, _ *model.AuthInfo, q model.ScopeQuery) (*model.ProjectScope, error) {
	s.calls = append(s.calls, q)
	return s.scope, s.err
}

type cihRuns struct {
	repos      []model.CIRepo // by name, as the real query returns them
	runs       []model.GitHubCIRun
	jobs       []model.GitHubCIJob
	next       string
	listErr    error
	active     map[uuid.UUID][]int64
	gate       map[uuid.UUID][]model.GitHubCIRun
	scopeIDs   [][]uuid.UUID
	listCalls  int
	listF      model.GitHubCIRunFilter
	getRepo    uuid.UUID
	getRunID   int64
	scopeCalls int
}

func (r *cihRuns) ScopeRepos(_ context.Context, ids []uuid.UUID) ([]model.CIRepo, error) {
	r.scopeCalls++
	r.scopeIDs = append(r.scopeIDs, ids)
	return r.repos, nil
}

func (r *cihRuns) List(_ context.Context, _ []uuid.UUID, f model.GitHubCIRunFilter) ([]model.GitHubCIRun, string, error) {
	r.listCalls++
	r.listF = f
	return r.runs, r.next, r.listErr
}

func (r *cihRuns) Gate(context.Context, []model.CIRepo, map[uuid.UUID][]int64) (map[uuid.UUID][]model.GitHubCIRun, error) {
	return r.gate, nil
}

func (r *cihRuns) ActiveWorkflows(context.Context, []uuid.UUID) (map[uuid.UUID][]int64, error) {
	return r.active, nil
}

func (r *cihRuns) Get(_ context.Context, repoID uuid.UUID, runID int64) (*model.GitHubCIRun, error) {
	r.getRepo, r.getRunID = repoID, runID
	for i := range r.runs {
		if r.runs[i].RepositoryID == repoID && r.runs[i].RunID == runID {
			return &r.runs[i], nil
		}
	}
	return nil, model.ErrNotFound
}

func (r *cihRuns) ListJobs(context.Context, uuid.UUID) ([]model.GitHubCIJob, error) {
	return r.jobs, nil
}

type cihSyncs struct {
	states    map[uuid.UUID]model.CISyncState
	requested []uuid.UUID
	minAge    time.Duration
	calls     int
}

func (s *cihSyncs) States(context.Context, []uuid.UUID) (map[uuid.UUID]model.CISyncState, error) {
	return s.states, nil
}

func (s *cihSyncs) RequestSync(_ context.Context, ids []uuid.UUID, minAge time.Duration) (int64, error) {
	s.calls++
	s.requested, s.minAge = ids, minAge
	return int64(len(ids)), nil
}

type cihSettings struct{ enabled bool }

func (s *cihSettings) Effective(context.Context) (model.CISyncSettings, error) {
	return model.CISyncSettings{Enabled: s.enabled}, nil
}

const cihToken = "enc-token-do-not-leak"

type cihEnv struct {
	scope    *cihScope
	runs     *cihRuns
	syncs    *cihSyncs
	settings *cihSettings
	projects []uuid.UUID
	repoA    model.CIRepo
	repoB    model.CIRepo
	router   http.Handler
}

func newCIHEnv(t *testing.T) *cihEnv {
	t.Helper()
	token := cihToken
	full, branch := "acme/alpha", "main"
	mk := func(name string, fullName, defBranch *string) model.CIRepo {
		return model.CIRepo{
			Repo:          model.SourceRepo{ID: uuid.New(), Name: name, FullName: fullName, DefaultBranch: defBranch, TokenEnc: &token, Provider: model.SourceRepoProviderGitHub},
			NamespaceSlug: "acme", NamespaceName: "Acme Inc",
		}
	}
	e := &cihEnv{
		scope:    &cihScope{},
		runs:     &cihRuns{},
		syncs:    &cihSyncs{states: map[uuid.UUID]model.CISyncState{}},
		settings: &cihSettings{enabled: true},
		repoA:    mk("alpha", &full, &branch),
		repoB:    mk("beta", nil, nil),
	}
	e.projects = []uuid.UUID{uuid.New(), uuid.New()}
	e.scope.scope = &model.ProjectScope{Projects: []model.ScopedProject{{ProjectID: e.projects[0]}, {ProjectID: e.projects[1]}}}
	e.runs.repos = []model.CIRepo{e.repoA, e.repoB}
	h := NewGitHubCIHandler(service.NewGitHubCIService(service.GitHubCIDeps{
		Projects: e.scope, Runs: e.runs, Syncs: e.syncs, Settings: e.settings,
	}))
	r := chi.NewRouter()
	r.Get("/api/v1/"+PathCIRuns, h.List)
	r.Get("/api/v1/"+PathCIRuns+"/summary", h.Summary)
	r.Post("/api/v1/"+PathCIRuns+"/sync", h.Sync)
	r.Get("/api/v1/"+PathCIRuns+"/{repoId}/{runId}", h.Get)
	e.router = r
	return e
}

func (e *cihEnv) do(method, path string, authed bool) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "/api/v1/"+PathCIRuns+path, nil)
	if authed {
		req = req.WithContext(model.ContextWithAuthInfo(req.Context(),
			&model.AuthInfo{UserID: uuid.New(), Email: "u@test.com", GlobalRole: model.RoleUser}))
	}
	w := httptest.NewRecorder()
	e.router.ServeHTTP(w, req)
	return w
}

func (e *cihEnv) get(path string) *httptest.ResponseRecorder { return e.do(http.MethodGet, path, true) }

func cihRun(repo uuid.UUID, runID int64) model.GitHubCIRun {
	branch, conclusion, actor, avatar := "main", "failure", "amy", "https://a/amy.png"
	created := time.Date(2026, 1, 2, 3, 4, 5, 0, time.FixedZone("x", 3600))
	started := created.Add(time.Minute)
	read := created.Add(time.Hour)
	return model.GitHubCIRun{
		ID: uuid.New(), RepositoryID: repo, RunID: runID, WorkflowID: 5, Name: "CI", Title: "Fix the thing",
		RunNumber: 12, RunAttempt: 2, Event: "push", Status: "completed", Conclusion: &conclusion,
		HeadBranch: &branch, HeadSHA: "abc123", ActorLogin: &actor, ActorAvatarURL: &avatar,
		HTMLURL: "https://github.com/acme/alpha/actions/runs/1", GitHubCreatedAt: created,
		GitHubUpdatedAt: created.Add(2 * time.Hour), RunStartedAt: &started, JobsReadAt: &read,
		FailedJobs: []string{"build"},
	}
}

func TestCIHandler_List(t *testing.T) {
	e := newCIHEnv(t)
	run := cihRun(e.repoA.Repo.ID, 41234567890)
	pending := cihRun(e.repoA.Repo.ID, 7)
	pending.Status, pending.Conclusion, pending.JobsReadAt, pending.FailedJobs = "in_progress", nil, nil, []string{}
	e.runs.runs = []model.GitHubCIRun{run, pending}
	e.runs.next = "opaque-next"

	w := e.get("?namespace=acme,other&project=P1&repository=" + e.repoA.Repo.ID.String() +
		"&branch=main&state=failed&run_id=41234567890,7&cursor=opaque-prev&limit=25")
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	if len(e.scope.calls) != 1 || !slices.Equal(e.scope.calls[0].Namespaces, []string{"acme", "other"}) || !slices.Equal(e.scope.calls[0].Projects, []string{"P1"}) {
		t.Errorf("scope query = %+v", e.scope.calls)
	}
	if len(e.runs.scopeIDs) != 1 || !slices.Equal(e.runs.scopeIDs[0], e.projects) {
		t.Errorf("ScopeRepos got %v, want the scope's project IDs", e.runs.scopeIDs)
	}
	f := e.runs.listF
	if f.RepositoryID == nil || *f.RepositoryID != e.repoA.Repo.ID || f.Branch != "main" || f.State != "failed" ||
		!slices.Equal(f.RunIDs, []int64{41234567890, 7}) || f.Cursor != "opaque-prev" || f.Limit != 25 {
		t.Errorf("filter = %+v", f)
	}

	body := decodeMap(t, w)
	data := body["data"].([]any)
	if len(data) != 2 {
		t.Fatalf("got %d runs", len(data))
	}
	r0 := data[0].(map[string]any)
	repo := r0["repository"].(map[string]any)
	wantRepo := map[string]any{
		"id": e.repoA.Repo.ID.String(), "name": "alpha", "full_name": "acme/alpha", "default_branch": "main",
		"namespace_slug": "acme", "namespace_name": "Acme Inc",
	}
	if len(repo) != len(wantRepo) {
		t.Errorf("repository keys = %v", repo)
	}
	for k, v := range wantRepo {
		if repo[k] != v {
			t.Errorf("repository.%s = %v, want %v", k, repo[k], v)
		}
	}
	want := map[string]any{
		"run_id": float64(41234567890), "name": "CI", "title": "Fix the thing", "run_number": float64(12), "run_attempt": float64(2),
		"event": "push", "status": "completed", "conclusion": "failure", "state": "failed", "head_branch": "main",
		"head_sha": "abc123", "html_url": "https://github.com/acme/alpha/actions/runs/1",
		"created_at": "2026-01-02T02:04:05Z", "started_at": "2026-01-02T02:05:05Z", "updated_at": "2026-01-02T04:04:05Z",
		"jobs_read": true,
	}
	for k, v := range want {
		if r0[k] != v {
			t.Errorf("run.%s = %v, want %v", k, r0[k], v)
		}
	}
	actor := r0["actor"].(map[string]any)
	if actor["login"] != "amy" || actor["avatar_url"] != "https://a/amy.png" {
		t.Errorf("actor = %v", actor)
	}
	if fj := r0["failed_jobs"].([]any); len(fj) != 1 || fj[0] != "build" {
		t.Errorf("failed_jobs = %v", fj)
	}
	for _, k := range []string{"repository", "run_id", "name", "title", "run_number", "run_attempt", "event", "status", "conclusion", "state",
		"head_branch", "head_sha", "actor", "html_url", "created_at", "started_at", "updated_at", "failed_jobs", "jobs_read"} {
		if _, ok := r0[k]; !ok {
			t.Errorf("run has no %q", k)
		}
	}
	if len(r0) != 19 {
		t.Errorf("run has %d keys, want 19: %v", len(r0), r0)
	}
	r1 := data[1].(map[string]any)
	if r1["state"] != "running" || r1["jobs_read"] != false {
		t.Errorf("unfinished run: state %v, jobs_read %v", r1["state"], r1["jobs_read"])
	}
	meta := body["meta"].(map[string]any)
	if meta["cursor"] != "opaque-next" || meta["has_more"] != true {
		t.Errorf("meta = %v", meta)
	}

	e.runs.next = ""
	meta = decodeMap(t, e.get(""))["meta"].(map[string]any)
	if meta["cursor"] != "" || meta["has_more"] != false {
		t.Errorf("last page meta = %v", meta)
	}
}

func TestCIHandler_ListLimitClamp(t *testing.T) {
	e := newCIHEnv(t)
	if w := e.get("?limit=5000"); w.Code != http.StatusOK {
		t.Fatalf("status %d", w.Code)
	}
	if e.runs.listF.Limit != model.MaxCIRunPageLimit {
		t.Errorf("limit = %d, want clamped to %d", e.runs.listF.Limit, model.MaxCIRunPageLimit)
	}
	e.get("")
	if e.runs.listF.Limit != 0 {
		t.Errorf("a missing limit reaches the repository as %d, want 0 (its default)", e.runs.listF.Limit)
	}
}

func TestCIHandler_ListValidation(t *testing.T) {
	e := newCIHEnv(t)
	ids := make([]string, 21)
	for i := range ids {
		ids[i] = strconv.Itoa(i + 1)
	}
	e.runs.listErr = nil
	cases := map[string]string{
		"bad state":        "?state=bogus",
		"other state":      "?state=other",
		"bad repository":   "?repository=notauuid",
		"bad run id":       "?run_id=1,x",
		"zero run id":      "?run_id=0",
		"negative run id":  "?run_id=-3",
		"huge run id":      "?run_id=9007199254740992",
		"too many run ids": "?run_id=" + strings.Join(ids, ","),
		"zero limit":       "?limit=0",
		"limit text":       "?limit=abc",
	}
	for name, q := range cases {
		if w := e.get(q); w.Code != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400: %s", name, w.Code, w.Body.String())
		}
	}
	if e.runs.listCalls != 0 {
		t.Errorf("an invalid request reached the repository %d times", e.runs.listCalls)
	}
	if w := e.get("?run_id=" + strings.Join(ids[:20], ",")); w.Code != http.StatusOK {
		t.Errorf("20 run IDs: status %d, want 200", w.Code)
	}

	// A cursor only the repository can judge: its ErrValidation, unkeyed as
	// decodeCIRunCursor returns it, is a 400 with the fixed message the other
	// lists send, not the service's wrap text.
	e.runs.listErr = fmt.Errorf("%w: invalid cursor", model.ErrValidation)
	w := e.get("?cursor=garbage")
	if w.Code != http.StatusBadRequest {
		t.Fatalf("bad cursor: status %d, want 400: %s", w.Code, w.Body.String())
	}
	if e := decodeMap(t, w)["error"].(map[string]any); e["code"] != CodeValidationError || e["message"] != "invalid cursor parameter" {
		t.Errorf("bad cursor: error = %v, want %s with message %q", e, CodeValidationError, "invalid cursor parameter")
	}
}

func TestCIHandler_ListOutsideScope(t *testing.T) {
	e := newCIHEnv(t)
	w := e.get("?repository=" + uuid.NewString())
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	body := decodeMap(t, w)
	if data, ok := body["data"].([]any); !ok || len(data) != 0 {
		t.Errorf("data = %v, want []", body["data"])
	}
	if e.runs.listCalls != 0 {
		t.Error("a repository outside the scope reached the run query")
	}

	e.scope.scope = &model.ProjectScope{}
	scopeCalls := e.runs.scopeCalls
	w = e.get("")
	if body = decodeMap(t, w); w.Code != http.StatusOK || len(body["data"].([]any)) != 0 || body["meta"].(map[string]any)["has_more"] != false {
		t.Errorf("empty scope: status %d, body %s", w.Code, w.Body.String())
	}
	if e.runs.scopeCalls != scopeCalls || e.runs.listCalls != 0 {
		t.Error("an empty scope still queried repositories or runs")
	}
}

func TestCIHandler_ScopeErrors(t *testing.T) {
	e := newCIHEnv(t)
	e.scope.err = model.NewKeyedError(model.ErrValidation, "ambiguous_project", "ambiguous", nil)
	if w := e.get(""); w.Code != http.StatusBadRequest {
		t.Errorf("validation from scope: status %d, want 400", w.Code)
	}
	e.scope.err = errors.New("db down")
	if w := e.get(""); w.Code != http.StatusInternalServerError {
		t.Errorf("failure from scope: status %d, want 500", w.Code)
	}
}

func TestCIHandler_Summary(t *testing.T) {
	e := newCIHEnv(t)
	synced := time.Date(2026, 1, 2, 3, 4, 5, 0, time.FixedZone("x", 3600))
	changed := synced.Add(time.Minute)
	errKey := "github_rate_limited"
	e.syncs.states[e.repoA.Repo.ID] = model.CISyncState{
		Status: model.CISyncError, ErrorKey: &errKey, LastSyncedAt: &synced, ChangedAt: &changed,
		CaughtUp: true, Anonymous: true, Active: true,
	}
	e.runs.gate = map[uuid.UUID][]model.GitHubCIRun{e.repoA.Repo.ID: {cihRun(e.repoA.Repo.ID, 1)}}

	w := e.get("/summary?repository=" + e.repoA.Repo.ID.String())
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	data := decodeMap(t, w)["data"].(map[string]any)
	repos := data["repositories"].([]any)
	if len(repos) != 1 || data["sync_enabled"] != true {
		t.Fatalf("data = %v", data)
	}
	a := repos[0].(map[string]any)
	if a["repository"].(map[string]any)["name"] != "alpha" {
		t.Errorf("repository = %v", a["repository"])
	}
	sync := a["sync"].(map[string]any)
	wantSync := map[string]any{
		"status": "error", "error": "github_rate_limited", "caught_up": true, "anonymous": true, "active": true,
		"last_synced_at": "2026-01-02T02:04:05Z", "changed_at": "2026-01-02T02:05:05Z",
	}
	if len(sync) != len(wantSync) {
		t.Errorf("sync keys = %v", sync)
	}
	for k, v := range wantSync {
		if sync[k] != v {
			t.Errorf("sync.%s = %v, want %v", k, sync[k], v)
		}
	}
	if gate := a["gate"].([]any); len(gate) != 1 || gate[0].(map[string]any)["state"] != "failed" {
		t.Errorf("gate = %v", a["gate"])
	}

	// Every repository in name order; one with no sync row is pending, and
	// sync_enabled follows the settings.
	e.settings.enabled = false
	data = decodeMap(t, e.get("/summary"))["data"].(map[string]any)
	repos = data["repositories"].([]any)
	if len(repos) != 2 || data["sync_enabled"] != false {
		t.Fatalf("data = %v", data)
	}
	b := repos[1].(map[string]any)
	if b["repository"].(map[string]any)["name"] != "beta" || repos[0].(map[string]any)["repository"].(map[string]any)["name"] != "alpha" {
		t.Error("repositories are not in name order")
	}
	bs := b["sync"].(map[string]any)
	if bs["status"] != "pending" || bs["error"] != nil || bs["last_synced_at"] != nil || bs["changed_at"] != nil || bs["caught_up"] != false {
		t.Errorf("a repository never synced reads %v", bs)
	}

	if w := e.get("/summary?repository=" + uuid.NewString()); w.Code != http.StatusNotFound {
		t.Errorf("repository outside the scope: status %d, want 404", w.Code)
	}
	if w := e.get("/summary?repository=nope"); w.Code != http.StatusBadRequest {
		t.Errorf("malformed repository: status %d, want 400", w.Code)
	}
}

func TestCIHandler_SummaryGateEmptyWithoutDefaultBranch(t *testing.T) {
	e := newCIHEnv(t)
	e.runs.repos = []model.CIRepo{e.repoB} // no default branch; the fake gate has no entry for it
	w := e.get("/summary")
	if w.Code != http.StatusOK {
		t.Fatalf("status %d", w.Code)
	}
	if !strings.Contains(w.Body.String(), `"gate":[]`) {
		t.Errorf("gate is not an empty array: %s", w.Body.String())
	}
}

func TestCIHandler_Get(t *testing.T) {
	e := newCIHEnv(t)
	run := cihRun(e.repoA.Repo.ID, 41234567890)
	e.runs.runs = []model.GitHubCIRun{run}
	conclusion, stepConclusion := "failure", "success"
	start := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	excerpt := "boom"
	e.runs.jobs = []model.GitHubCIJob{{
		ID: uuid.New(), JobID: 98765432109, Name: "build", Status: "completed", Conclusion: &conclusion,
		StartedAt: &start, CompletedAt: &start, HTMLURL: "https://github.com/acme/alpha/actions/runs/1/job/9",
		Steps: []model.GitHubCIStep{
			{Number: 1, Name: "checkout", Status: "completed", Conclusion: &stepConclusion, StartedAt: &start, CompletedAt: &start},
			{Number: 2, Name: "test", Status: "completed", Conclusion: &conclusion},
		},
		LogState: model.CILogStored, LogExcerpt: &excerpt, LogTruncated: true,
	}}

	w := e.get("/" + e.repoA.Repo.ID.String() + "/41234567890")
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	if e.runs.getRunID != 41234567890 {
		t.Errorf("the service got run ID %d", e.runs.getRunID)
	}
	if len(e.scope.calls) != 1 || len(e.scope.calls[0].Namespaces) != 0 || len(e.scope.calls[0].Projects) != 0 {
		t.Errorf("Get must resolve the whole scope, got %+v", e.scope.calls)
	}
	data := decodeMap(t, w)["data"].(map[string]any)
	if data["run_id"] != float64(41234567890) || data["state"] != "failed" || data["repository"].(map[string]any)["name"] != "alpha" {
		t.Errorf("run = %v", data)
	}
	jobs := data["jobs"].([]any)
	if len(jobs) != 1 {
		t.Fatalf("jobs = %v", jobs)
	}
	j := jobs[0].(map[string]any)
	wantJob := map[string]any{
		"job_id": float64(98765432109), "name": "build", "status": "completed", "conclusion": "failure", "state": "failed",
		"started_at": "2026-01-02T03:04:05Z", "completed_at": "2026-01-02T03:04:05Z",
		"html_url": "https://github.com/acme/alpha/actions/runs/1/job/9",
	}
	for k, v := range wantJob {
		if j[k] != v {
			t.Errorf("job.%s = %v, want %v", k, j[k], v)
		}
	}
	if len(j) != len(wantJob)+2 { // steps and log
		t.Errorf("job keys = %v", j)
	}
	log := j["log"].(map[string]any)
	if log["state"] != "stored" || log["excerpt"] != "boom" || log["truncated"] != true || len(log) != 3 {
		t.Errorf("log = %v", log)
	}
	steps := j["steps"].([]any)
	if len(steps) != 2 {
		t.Fatalf("steps = %v", steps)
	}
	s0, s1 := steps[0].(map[string]any), steps[1].(map[string]any)
	if s0["state"] != "succeeded" || s0["number"] != float64(1) || s0["name"] != "checkout" || s0["status"] != "completed" || s0["conclusion"] != "success" {
		t.Errorf("step 1 = %v", s0)
	}
	if s1["state"] != "failed" || s1["started_at"] != nil || s1["completed_at"] != nil {
		t.Errorf("step 2 = %v", s1)
	}

	// A repository no project in scope uses and an unknown run answer alike.
	outside := e.get("/" + uuid.NewString() + "/41234567890")
	unknown := e.get("/" + e.repoA.Repo.ID.String() + "/5")
	if outside.Code != http.StatusNotFound || unknown.Code != http.StatusNotFound {
		t.Fatalf("outside %d, unknown %d, want 404 both", outside.Code, unknown.Code)
	}
	if outside.Body.String() != unknown.Body.String() {
		t.Errorf("404 bodies differ: %q vs %q", outside.Body.String(), unknown.Body.String())
	}
	for _, id := range []string{"0", "abc", "9007199254740992", "-1", "1.5"} {
		if w := e.get("/" + e.repoA.Repo.ID.String() + "/" + id); w.Code != http.StatusBadRequest {
			t.Errorf("run ID %q: status %d, want 400", id, w.Code)
		}
	}
	if w := e.get("/notauuid/1"); w.Code != http.StatusBadRequest {
		t.Errorf("bad repository ID: status %d, want 400", w.Code)
	}
	if w := e.get("/" + e.repoA.Repo.ID.String() + "/9007199254740991"); w.Code != http.StatusNotFound {
		t.Errorf("the largest safe run ID: status %d, want 404 (valid, unknown)", w.Code)
	}
}

func TestCIHandler_BigRunID(t *testing.T) {
	e := newCIHEnv(t)
	e.runs.runs = []model.GitHubCIRun{cihRun(e.repoA.Repo.ID, 41234567890)}
	w := e.get("/" + e.repoA.Repo.ID.String() + "/41234567890")
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	if e.runs.getRunID != 41234567890 {
		t.Errorf("run ID reached the service as %d", e.runs.getRunID)
	}
	if !strings.Contains(w.Body.String(), `"run_id":41234567890,`) {
		t.Errorf("run_id is not a JSON number: %s", w.Body.String())
	}
}

func TestCIHandler_RunWithNullsSerialises(t *testing.T) {
	e := newCIHEnv(t)
	run := model.GitHubCIRun{
		ID: uuid.New(), RepositoryID: e.repoB.Repo.ID, RunID: 3, Name: "CI", Status: "queued",
		GitHubCreatedAt: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC), GitHubUpdatedAt: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
	}
	e.runs.runs = []model.GitHubCIRun{run}
	e.runs.jobs = []model.GitHubCIJob{{JobID: 1, Name: "j", Status: "queued", LogState: model.CILogNone}}

	list := decodeMap(t, e.get(""))["data"].([]any)[0].(map[string]any)
	detail := decodeMap(t, e.get("/"+e.repoB.Repo.ID.String()+"/3"))["data"].(map[string]any)
	for name, r := range map[string]map[string]any{"list": list, "detail": detail} {
		for _, k := range []string{"conclusion", "head_branch", "actor", "started_at"} {
			if v, ok := r[k]; !ok || v != nil {
				t.Errorf("%s: %s = %v (present %v), want null", name, k, v, ok)
			}
		}
		if fj, ok := r["failed_jobs"].([]any); !ok || len(fj) != 0 {
			t.Errorf("%s: failed_jobs = %v, want []", name, r["failed_jobs"])
		}
		if r["state"] != "running" || r["jobs_read"] != false {
			t.Errorf("%s: state %v, jobs_read %v", name, r["state"], r["jobs_read"])
		}
		repo := r["repository"].(map[string]any)
		if v, ok := repo["full_name"]; !ok || v != nil {
			t.Errorf("%s: full_name = %v, want null", name, v)
		}
		if v, ok := repo["default_branch"]; !ok || v != nil {
			t.Errorf("%s: default_branch = %v, want null", name, v)
		}
	}
	j := detail["jobs"].([]any)[0].(map[string]any)
	if steps, ok := j["steps"].([]any); !ok || len(steps) != 0 {
		t.Errorf("steps = %v, want []", j["steps"])
	}
	for _, k := range []string{"conclusion", "started_at", "completed_at"} {
		if v, ok := j[k]; !ok || v != nil {
			t.Errorf("job.%s = %v (present %v), want null", k, v, ok)
		}
	}
	if lg := j["log"].(map[string]any); lg["excerpt"] != nil || lg["state"] != "none" || lg["truncated"] != false {
		t.Errorf("log = %v", lg)
	}

	// An actor with a login but no avatar keeps a null avatar.
	login := "bot"
	e.runs.runs[0].ActorLogin = &login
	actor := decodeMap(t, e.get(""))["data"].([]any)[0].(map[string]any)["actor"].(map[string]any)
	if actor["login"] != "bot" || actor["avatar_url"] != nil {
		t.Errorf("actor = %v", actor)
	}
}

func TestCIHandler_Sync(t *testing.T) {
	e := newCIHEnv(t)
	w := e.do(http.MethodPost, "/sync?namespace=acme&project=P1", true)
	if w.Code != http.StatusAccepted {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	if q := decodeMap(t, w)["data"].(map[string]any)["queued"]; q != float64(2) {
		t.Errorf("queued = %v", q)
	}
	if !slices.Equal(e.syncs.requested, []uuid.UUID{e.repoA.Repo.ID, e.repoB.Repo.ID}) || e.syncs.minAge != 10*time.Second {
		t.Errorf("requested %v with min age %v", e.syncs.requested, e.syncs.minAge)
	}
	if len(e.scope.calls) != 1 || !slices.Equal(e.scope.calls[0].Namespaces, []string{"acme"}) || !slices.Equal(e.scope.calls[0].Projects, []string{"P1"}) {
		t.Errorf("scope query = %+v", e.scope.calls)
	}

	e.scope.scope = &model.ProjectScope{}
	w = e.do(http.MethodPost, "/sync", true)
	if w.Code != http.StatusAccepted || decodeMap(t, w)["data"].(map[string]any)["queued"] != float64(0) {
		t.Errorf("empty scope: status %d, body %s", w.Code, w.Body.String())
	}
	if e.syncs.calls != 1 {
		t.Errorf("RequestSync ran %d times, want only for the first call", e.syncs.calls)
	}
}

func TestCIHandler_Sync_OffQueuesNothing(t *testing.T) {
	e := newCIHEnv(t)
	e.settings.enabled = false
	w := e.do(http.MethodPost, "/sync", true)
	if w.Code != http.StatusAccepted {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	if q := decodeMap(t, w)["data"].(map[string]any)["queued"]; q != float64(0) {
		t.Errorf("queued = %v, want 0 while CI sync is off", q)
	}
	if e.syncs.calls != 0 {
		t.Errorf("RequestSync ran %d times, want none while CI sync is off", e.syncs.calls)
	}
}

func TestCIHandler_Unauthenticated(t *testing.T) {
	e := newCIHEnv(t)
	id := e.repoA.Repo.ID.String()
	for _, c := range []struct{ method, path string }{
		{http.MethodGet, ""},
		{http.MethodGet, "/summary"},
		{http.MethodPost, "/sync"},
		{http.MethodGet, "/" + id + "/1"},
	} {
		if w := e.do(c.method, c.path, false); w.Code != http.StatusUnauthorized {
			t.Errorf("%s %s: status %d, want 401", c.method, c.path, w.Code)
		}
	}
	if len(e.scope.calls) != 0 {
		t.Error("an unauthenticated request resolved a scope")
	}
}

func TestCIHandler_NeverEncodesSourceRepo(t *testing.T) {
	e := newCIHEnv(t)
	e.runs.runs = []model.GitHubCIRun{cihRun(e.repoA.Repo.ID, 1)}
	e.runs.gate = map[uuid.UUID][]model.GitHubCIRun{e.repoA.Repo.ID: e.runs.runs}
	id := e.repoA.Repo.ID.String()
	for _, c := range []struct{ method, path string }{
		{http.MethodGet, ""},
		{http.MethodGet, "/summary"},
		{http.MethodPost, "/sync"},
		{http.MethodGet, "/" + id + "/1"},
	} {
		w := e.do(c.method, c.path, true)
		if w.Code >= 300 {
			t.Fatalf("%s %s: status %d", c.method, c.path, w.Code)
		}
		body := strings.ToLower(w.Body.String())
		if strings.Contains(body, cihToken) || strings.Contains(body, "token") {
			t.Errorf("%s %s leaks a token: %s", c.method, c.path, w.Body.String())
		}
	}
}
