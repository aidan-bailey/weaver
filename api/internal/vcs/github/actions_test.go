package github

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aidan-bailey/weaver/internal/vcs"
)

func newTestActionsClient(t *testing.T, h http.HandlerFunc) *ActionsClient {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return NewActionsClient(srv.URL, srv.Client(), srv.Client())
}

const runFixture = `{"id":4242,"name":"CI","display_title":"Fix the build","path":".github/workflows/ci.yml@refs/heads/main",
	"run_number":17,"run_attempt":2,"event":"push","status":"completed","conclusion":"failure","workflow_id":99,
	"head_branch":"main","head_sha":"abc123","html_url":"https://github.com/acme/api/actions/runs/4242",
	"created_at":"2026-12-10T08:00:00Z","updated_at":"2026-12-10T08:05:00Z","run_started_at":"2026-12-10T08:00:30Z",
	"actor":{"login":"octo","avatar_url":"https://a/1"}}`

func TestActionsClient_ListRuns(t *testing.T) {
	var path string
	var queries []url.Values
	c := newTestActionsClient(t, func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		queries = append(queries, r.URL.Query())
		w.Header().Set("ETag", `"e1"`)
		w.Header().Set("X-RateLimit-Remaining", "4000")
		w.Header().Set("X-RateLimit-Reset", "1800000000")
		writeJSON(w, `{"total_count":1,"workflow_runs":[`+runFixture+`]}`)
	})
	ctx := context.Background()
	page, err := c.ListRuns(ctx, testRepoURL, "tok", "", "")
	if err != nil {
		t.Fatalf("ListRuns: %v", err)
	}
	if path != "/repos/acme/api/actions/runs" {
		t.Errorf("path = %q", path)
	}
	if got := queries[0]["per_page"]; len(got) != 1 || got[0] != "100" {
		t.Errorf("per_page = %v", got)
	}
	if _, ok := queries[0]["branch"]; ok {
		t.Errorf("branch sent for an empty branch: %v", queries[0]["branch"])
	}
	if page.ETag != `"e1"` || page.NotModified || !page.Rate.Known || page.Rate.Remaining != 4000 {
		t.Errorf("page meta = %+v", page)
	}
	if len(page.Runs) != 1 {
		t.Fatalf("runs = %d", len(page.Runs))
	}
	r := page.Runs[0]
	if r.RunID != 4242 || r.WorkflowID != 99 || r.Name != "CI" || r.Title != "Fix the build" ||
		r.Path != ".github/workflows/ci.yml@refs/heads/main" || r.RunNumber != 17 || r.RunAttempt != 2 ||
		r.Event != "push" || r.Status != "completed" || r.HeadSHA != "abc123" ||
		r.HTMLURL != "https://github.com/acme/api/actions/runs/4242" {
		t.Errorf("run = %+v", r)
	}
	if r.Conclusion == nil || *r.Conclusion != "failure" {
		t.Errorf("conclusion = %v", r.Conclusion)
	}
	if r.HeadBranch == nil || *r.HeadBranch != "main" {
		t.Errorf("head branch = %v", r.HeadBranch)
	}
	if r.ActorLogin == nil || *r.ActorLogin != "octo" || r.ActorAvatarURL == nil || *r.ActorAvatarURL != "https://a/1" {
		t.Errorf("actor = %v %v", r.ActorLogin, r.ActorAvatarURL)
	}
	if want := time.Date(2026, 12, 10, 8, 0, 0, 0, time.UTC); !r.GitHubCreatedAt.Equal(want) {
		t.Errorf("created = %v", r.GitHubCreatedAt)
	}
	if want := time.Date(2026, 12, 10, 8, 5, 0, 0, time.UTC); !r.GitHubUpdatedAt.Equal(want) {
		t.Errorf("updated = %v", r.GitHubUpdatedAt)
	}
	if want := time.Date(2026, 12, 10, 8, 0, 30, 0, time.UTC); r.RunStartedAt == nil || !r.RunStartedAt.Equal(want) {
		t.Errorf("run started = %v", r.RunStartedAt)
	}
	if r.GitHubCreatedAt.Location() != time.UTC {
		t.Errorf("created is not UTC: %v", r.GitHubCreatedAt.Location())
	}
	if r.ID.String() != "00000000-0000-0000-0000-000000000000" || r.RepositoryID.String() != "00000000-0000-0000-0000-000000000000" ||
		r.JobsReadAt != nil || r.JobsWanted || r.JobsFinal {
		t.Errorf("fields the client leaves zero are set: %+v", r)
	}

	if _, err := c.ListRuns(ctx, testRepoURL, "tok", "main", ""); err != nil {
		t.Fatalf("ListRuns with branch: %v", err)
	}
	if got := queries[1]["branch"]; len(got) != 1 || got[0] != "main" {
		t.Errorf("branch = %v, want main", got)
	}
}

func TestActionsClient_ListRuns_NotModified(t *testing.T) {
	var inm, auth string
	c := newTestActionsClient(t, func(w http.ResponseWriter, r *http.Request) {
		inm, auth = r.Header.Get("If-None-Match"), r.Header.Get("Authorization")
		w.Header().Set("ETag", `"e1"`)
		w.WriteHeader(http.StatusNotModified)
	})
	page, err := c.ListRuns(context.Background(), testRepoURL, "tok", "", `"e1"`)
	if err != nil {
		t.Fatalf("ListRuns: %v", err)
	}
	if inm != `"e1"` {
		t.Errorf("If-None-Match = %q", inm)
	}
	if auth != "Bearer tok" {
		t.Errorf("Authorization = %q", auth)
	}
	if !page.NotModified || len(page.Runs) != 0 {
		t.Errorf("page = %+v", page)
	}
}

func TestActionsClient_NullableFields(t *testing.T) {
	c := newTestActionsClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/jobs"):
			writeJSON(w, `{"total_count":2,"jobs":[{"id":5,"run_id":7,"run_attempt":1,"name":"build","status":"queued",
				"conclusion":null,"started_at":null,"completed_at":null,"html_url":"https://x/j","steps":null},
				{"id":6,"run_id":7,"run_attempt":1,"name":"lint","status":"queued",
				"conclusion":null,"started_at":null,"completed_at":null,"html_url":"https://x/k"}]}`)
		default:
			writeJSON(w, `{"total_count":1,"workflow_runs":[{"id":1,"name":null,"display_title":"t","path":"p",
				"run_number":1,"event":"push","status":"queued","conclusion":null,"workflow_id":2,"head_branch":null,
				"head_sha":"s","html_url":"u","created_at":"2026-12-10T08:00:00Z","updated_at":"2026-12-10T08:00:00Z",
				"run_started_at":null,"actor":null}]}`)
		}
	})
	ctx := context.Background()
	page, err := c.ListRuns(ctx, testRepoURL, "", "", "")
	if err != nil {
		t.Fatalf("ListRuns: %v", err)
	}
	r := page.Runs[0]
	if r.Name != "" || r.HeadBranch != nil || r.ActorLogin != nil || r.ActorAvatarURL != nil || r.RunStartedAt != nil || r.Conclusion != nil {
		t.Errorf("run = %+v", r)
	}
	if r.RunAttempt != 1 {
		t.Errorf("a missing run_attempt reads as %d, want 1", r.RunAttempt)
	}
	jobs, err := c.ListJobs(ctx, testRepoURL, "", 7, 1, "")
	if err != nil {
		t.Fatalf("ListJobs: %v", err)
	}
	if len(jobs.Jobs) != 2 {
		t.Fatalf("jobs = %d, want 2", len(jobs.Jobs))
	}
	for i, how := range []string{"steps null", "steps absent"} {
		j := jobs.Jobs[i]
		if j.Conclusion != nil || j.StartedAt != nil || j.CompletedAt != nil {
			t.Errorf("%s: job = %+v", how, j)
		}
		if j.Steps == nil || len(j.Steps) != 0 {
			t.Errorf("%s: Steps = %#v, want an empty non-nil slice", how, j.Steps)
		}
		if b, err := json.Marshal(j.Steps); err != nil || string(b) != "[]" {
			t.Errorf("%s: Steps marshal to %s (%v), want []", how, b, err)
		}
	}
}

// A run is from a fork when its head_repository is another repository than
// its repository, or, for a pull request, when GitHub sends head_repository as
// null (the fork was deleted); a missing key is not a fork. ListRuns and
// GetRun decode the same row.
func TestActionsClient_FromFork(t *testing.T) {
	cases := []struct {
		name, fields string
		want         bool
	}{
		{"same repository", `"event":"push","repository":{"id":10},"head_repository":{"id":10}`, false},
		{"another repository", `"event":"pull_request","repository":{"id":10},"head_repository":{"id":11}`, true},
		{"another repository, pull_request_target", `"event":"pull_request_target","repository":{"id":10},"head_repository":{"id":11}`, true},
		{"head_repository null on a pull request", `"event":"pull_request","repository":{"id":10},"head_repository":null`, true},
		{"head_repository null on a pull_request_review", `"event":"pull_request_review","repository":{"id":10},"head_repository":null`, true},
		{"head_repository null on a push", `"event":"push","repository":{"id":10},"head_repository":null`, false},
		{"head_repository missing on a pull request", `"event":"pull_request","repository":{"id":10}`, false},
		{"head_repository without an id", `"event":"pull_request","repository":{"id":10},"head_repository":{}`, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			row := `{"id":1,"name":"CI","display_title":"t","path":"p","run_number":1,"status":"completed",
				"conclusion":"success","workflow_id":2,"head_branch":"main","head_sha":"s","html_url":"u",
				"created_at":"2026-12-10T08:00:00Z","updated_at":"2026-12-10T08:00:00Z",` + c.fields + `}`
			cl := newTestActionsClient(t, func(w http.ResponseWriter, r *http.Request) {
				if strings.HasSuffix(r.URL.Path, "/runs") {
					writeJSON(w, `{"total_count":1,"workflow_runs":[`+row+`]}`)
					return
				}
				writeJSON(w, row)
			})
			page, err := cl.ListRuns(context.Background(), testRepoURL, "", "", "")
			if err != nil {
				t.Fatalf("ListRuns: %v", err)
			}
			if got := page.Runs[0].FromFork; got != c.want {
				t.Errorf("ListRuns: FromFork = %v, want %v", got, c.want)
			}
			run, _, err := cl.GetRun(context.Background(), testRepoURL, "", 1)
			if err != nil {
				t.Fatalf("GetRun: %v", err)
			}
			if run.FromFork != c.want {
				t.Errorf("GetRun: FromFork = %v, want %v", run.FromFork, c.want)
			}
		})
	}
}

func TestActionsClient_GetRun(t *testing.T) {
	var path string
	c := newTestActionsClient(t, func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		w.Header().Set("X-RateLimit-Remaining", "10")
		w.Header().Set("X-RateLimit-Reset", "1800000000")
		writeJSON(w, runFixture)
	})
	run, rate, err := c.GetRun(context.Background(), testRepoURL, "tok", 4242)
	if err != nil {
		t.Fatalf("GetRun: %v", err)
	}
	if path != "/repos/acme/api/actions/runs/4242" {
		t.Errorf("path = %q", path)
	}
	if run.RunID != 4242 || run.Title != "Fix the build" || run.RunAttempt != 2 {
		t.Errorf("run = %+v", run)
	}
	if !rate.Known || rate.Remaining != 10 {
		t.Errorf("rate = %+v", rate)
	}
}

func TestActionsClient_ListJobs(t *testing.T) {
	var path string
	var queries []url.Values
	var inms []string
	c := newTestActionsClient(t, func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		queries = append(queries, r.URL.Query())
		inms = append(inms, r.Header.Get("If-None-Match"))
		w.Header().Set("ETag", `"j1"`)
		writeJSON(w, `{"total_count":101,"jobs":[{"id":55,"run_id":7,"run_attempt":2,"name":"test","status":"completed",
			"conclusion":"failure","started_at":"2026-12-10T08:01:00Z","completed_at":"2026-12-10T08:04:00Z",
			"html_url":"https://github.com/acme/api/actions/runs/7/job/55",
			"steps":[{"name":"Set up job","status":"completed","conclusion":"success","number":1,
				"started_at":"2026-12-10T08:01:00Z","completed_at":"2026-12-10T08:01:05Z"},
				{"name":"Run tests","status":"completed","conclusion":"failure","number":2,
				"started_at":"2026-12-10T08:01:05Z","completed_at":"2026-12-10T08:04:00Z"}]}]}`)
	})
	ctx := context.Background()
	page, err := c.ListJobs(ctx, testRepoURL, "tok", 7, 1, `"j0"`)
	if err != nil {
		t.Fatalf("ListJobs: %v", err)
	}
	if path != "/repos/acme/api/actions/runs/7/jobs" {
		t.Errorf("path = %q", path)
	}
	q := queries[0]
	if q.Get("filter") != "latest" || q.Get("per_page") != "100" {
		t.Errorf("query = %v", q)
	}
	if got := q.Get("page"); got != "1" {
		t.Errorf("page = %q, want 1", got)
	}
	if inms[0] != `"j0"` {
		t.Errorf("page 1 If-None-Match = %q", inms[0])
	}
	if page.Total != 101 || page.ETag != `"j1"` || len(page.Jobs) != 1 {
		t.Fatalf("page = %+v", page)
	}
	j := page.Jobs[0]
	if j.JobID != 55 || j.RunAttempt != 2 || j.Name != "test" || j.Status != "completed" ||
		j.Conclusion == nil || *j.Conclusion != "failure" || j.StartedAt == nil || j.CompletedAt == nil ||
		j.HTMLURL != "https://github.com/acme/api/actions/runs/7/job/55" {
		t.Errorf("job = %+v", j)
	}
	if j.LogState != "" || j.LogExcerpt != nil || j.LogAttempts != 0 {
		t.Errorf("log fields set: %+v", j)
	}
	if len(j.Steps) != 2 || j.Steps[1].Number != 2 || j.Steps[1].Name != "Run tests" ||
		j.Steps[1].Conclusion == nil || *j.Steps[1].Conclusion != "failure" ||
		j.Steps[1].StartedAt == nil || j.Steps[1].CompletedAt == nil {
		t.Errorf("steps = %+v", j.Steps)
	}

	if _, err := c.ListJobs(ctx, testRepoURL, "tok", 7, 2, `"ignored"`); err != nil {
		t.Fatalf("ListJobs page 2: %v", err)
	}
	if got := queries[1].Get("page"); got != "2" {
		t.Errorf("page = %q, want 2", got)
	}
	if inms[1] != "" {
		t.Errorf("page 2 sent If-None-Match %q", inms[1])
	}
}

func TestActionsClient_ListWorkflows(t *testing.T) {
	var path string
	var query url.Values
	total := "2"
	c := newTestActionsClient(t, func(w http.ResponseWriter, r *http.Request) {
		path, query = r.URL.Path, r.URL.Query()
		writeJSON(w, `{"total_count":`+total+`,"workflows":[
			{"id":1,"name":"CI","path":".github/workflows/ci.yml","state":"active"},
			{"id":2,"name":"Old","path":".github/workflows/old.yml","state":"disabled_manually"}]}`)
	})
	ctx := context.Background()
	wl, err := c.ListWorkflows(ctx, testRepoURL, "tok")
	if err != nil {
		t.Fatalf("ListWorkflows: %v", err)
	}
	if path != "/repos/acme/api/actions/workflows" {
		t.Errorf("path = %q", path)
	}
	if got := query["per_page"]; len(got) != 1 || got[0] != "100" {
		t.Errorf("per_page = %v", got)
	}
	if len(wl.ActiveIDs) != 1 || wl.ActiveIDs[0] != 1 || !wl.Complete {
		t.Errorf("list = %+v", wl)
	}

	total = "101"
	wl, err = c.ListWorkflows(ctx, testRepoURL, "tok")
	if err != nil {
		t.Fatalf("ListWorkflows: %v", err)
	}
	if wl.Complete {
		t.Errorf("Complete is true for total_count 101")
	}
}

func TestActionsClient_StatusMapping(t *testing.T) {
	tests := []struct {
		name    string
		status  int
		headers map[string]string
		want    error // nil: an error that is none of the sentinels
	}{
		{"404", 404, nil, vcs.ErrNotFound},
		{"401", 401, nil, vcs.ErrAuth},
		{"429", 429, nil, vcs.ErrRateLimited},
		{"403 rate limited", 403, map[string]string{"X-RateLimit-Remaining": "0"}, vcs.ErrRateLimited},
		{"403 other", 403, nil, vcs.ErrActionsForbidden},
		{"410", 410, nil, vcs.ErrNotFound},
		{"500", 500, nil, nil},
	}
	sentinels := []error{vcs.ErrNotFound, vcs.ErrAuth, vcs.ErrRateLimited, vcs.ErrActionsForbidden, vcs.ErrIssuesForbidden, vcs.ErrIssuesDisabled}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c := newTestActionsClient(t, func(w http.ResponseWriter, r *http.Request) {
				for k, v := range tc.headers {
					w.Header().Set(k, v)
				}
				w.WriteHeader(tc.status)
			})
			_, err := c.ListRuns(context.Background(), testRepoURL, "tok", "", "")
			if err == nil {
				t.Fatal("no error")
			}
			if tc.want != nil {
				if !errors.Is(err, tc.want) {
					t.Errorf("err = %v, want %v", err, tc.want)
				}
				return
			}
			for _, s := range sentinels {
				if errors.Is(err, s) {
					t.Errorf("err = %v matches %v", err, s)
				}
			}
		})
	}
}

func TestActionsClient_InvalidURLMakesNoRequest(t *testing.T) {
	var mu sync.Mutex
	hits := 0
	c := newTestActionsClient(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits++
		mu.Unlock()
		writeJSON(w, `{}`)
	})
	_, err := c.ListRuns(context.Background(), "https://github.com/acme", "", "", "")
	if !errors.Is(err, vcs.ErrInvalidURL) {
		t.Errorf("err = %v, want ErrInvalidURL", err)
	}
	if hits != 0 {
		t.Errorf("requests = %d, want 0", hits)
	}
}

func TestActionsClient_OnlySendsGET(t *testing.T) {
	var mu sync.Mutex
	var methods []string
	c := newTestActionsClient(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		methods = append(methods, r.Method)
		mu.Unlock()
		switch {
		case strings.HasSuffix(r.URL.Path, "/logs"):
			http.Redirect(w, r, "http://"+r.Host+"/storage/log", http.StatusFound)
		case strings.HasPrefix(r.URL.Path, "/storage/"):
			_, _ = io.WriteString(w, "log")
		case strings.HasSuffix(r.URL.Path, "/jobs"):
			writeJSON(w, `{"total_count":0,"jobs":[]}`)
		case strings.HasSuffix(r.URL.Path, "/workflows"):
			writeJSON(w, `{"total_count":0,"workflows":[]}`)
		case strings.HasSuffix(r.URL.Path, "/runs"):
			writeJSON(w, `{"total_count":0,"workflow_runs":[]}`)
		default:
			writeJSON(w, runFixture)
		}
	})
	ctx := context.Background()
	if _, err := c.ListRuns(ctx, testRepoURL, "t", "", ""); err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.GetRun(ctx, testRepoURL, "t", 1); err != nil {
		t.Fatal(err)
	}
	if _, err := c.ListJobs(ctx, testRepoURL, "t", 1, 1, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := c.ListWorkflows(ctx, testRepoURL, "t"); err != nil {
		t.Fatal(err)
	}
	rc, _, err := c.JobLog(ctx, testRepoURL, "t", 1)
	if err != nil {
		t.Fatal(err)
	}
	_ = rc.Close()
	if len(methods) != 6 { // the four calls, and both hops of the log download
		t.Fatalf("requests = %v", methods)
	}
	for _, m := range methods {
		if m != http.MethodGet {
			t.Errorf("method = %s, want GET", m)
		}
	}
}
