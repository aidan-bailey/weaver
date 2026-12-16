package github

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/vcs"
)

// ActionsClient reads GitHub Actions runs, jobs and workflows from the GitHub
// REST API. It only sends GET requests.
type ActionsClient struct {
	getter
	logClient *http.Client
}

const (
	// ActionsPerPage is the page size the Actions list calls (runs, jobs,
	// workflows) ask for, GitHub's maximum. It is the issues page size's own
	// value, not a shared one, so that either can change alone.
	ActionsPerPage = 100

	// logTimeout bounds a job log download, which streams more than a JSON page.
	logTimeout = 60 * time.Second
)

// NewActionsClient returns a client calling the API at baseURL (DefaultBaseURL
// in production, an httptest server in tests). client carries the JSON calls
// and logClient the log download from GitHub's storage host. A nil client uses
// http.DefaultClient, a nil logClient one with a 60 s timeout.
func NewActionsClient(baseURL string, client, logClient *http.Client) *ActionsClient {
	if client == nil {
		client = http.DefaultClient
	}
	if logClient == nil {
		logClient = &http.Client{Timeout: logTimeout}
	}
	return &ActionsClient{
		getter: getter{
			baseURL:   strings.TrimRight(baseURL, "/"),
			client:    client,
			forbidden: vcs.ErrActionsForbidden,
			gone:      vcs.ErrNotFound,
		},
		logClient: logClient,
	}
}

// RunPage is the newest page of CI runs.
type RunPage struct {
	Runs        []model.GitHubCIRun
	ETag        string
	NotModified bool
	Rate        RateInfo
}

// JobPage is one page of a run's jobs. Total is GitHub's total_count.
type JobPage struct {
	Jobs        []model.GitHubCIJob
	Total       int
	ETag        string
	NotModified bool
	Rate        RateInfo
}

// WorkflowList holds the IDs of a repository's active GitHub workflows.
// Complete is false when the repository has more workflows than one page.
type WorkflowList struct {
	ActiveIDs []int64
	Complete  bool
	Rate      RateInfo
}

type runRowJSON struct {
	ID           int64      `json:"id"`
	Name         *string    `json:"name"`
	DisplayTitle *string    `json:"display_title"`
	Path         string     `json:"path"`
	RunNumber    int        `json:"run_number"`
	RunAttempt   int        `json:"run_attempt"`
	Event        string     `json:"event"`
	Status       string     `json:"status"`
	Conclusion   *string    `json:"conclusion"`
	WorkflowID   int64      `json:"workflow_id"`
	HeadBranch   *string    `json:"head_branch"`
	HeadSHA      string     `json:"head_sha"`
	HTMLURL      string     `json:"html_url"`
	CreatedAt    time.Time  `json:"created_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
	RunStartedAt *time.Time `json:"run_started_at"`
	Actor        *struct {
		Login     string `json:"login"`
		AvatarURL string `json:"avatar_url"`
	} `json:"actor"`
	Repository *struct {
		ID *int64 `json:"id"`
	} `json:"repository"`
	// HeadRepository stays raw so a missing key (nil) and JSON null differ.
	HeadRepository json.RawMessage `json:"head_repository"`
}

// fromFork reports whether the run came from a fork: head_repository names
// another repository than repository, or is null on a pull request event (a
// deleted fork). A missing head_repository, or one without an ID, is not a
// fork, and neither is a null one on any other event.
func (r runRowJSON) fromFork() bool {
	if len(r.HeadRepository) == 0 {
		return false
	}
	if bytes.Equal(bytes.TrimSpace(r.HeadRepository), []byte("null")) {
		return strings.HasPrefix(r.Event, "pull_request")
	}
	var head struct {
		ID *int64 `json:"id"`
	}
	if err := json.Unmarshal(r.HeadRepository, &head); err != nil || head.ID == nil {
		return false
	}
	return r.Repository == nil || r.Repository.ID == nil || *head.ID != *r.Repository.ID
}

type jobRowJSON struct {
	ID          int64         `json:"id"`
	RunAttempt  int           `json:"run_attempt"`
	Name        string        `json:"name"`
	Status      string        `json:"status"`
	Conclusion  *string       `json:"conclusion"`
	StartedAt   *time.Time    `json:"started_at"`
	CompletedAt *time.Time    `json:"completed_at"`
	HTMLURL     string        `json:"html_url"`
	Steps       []stepRowJSON `json:"steps"`
}

type stepRowJSON struct {
	Number      int        `json:"number"`
	Name        string     `json:"name"`
	Status      string     `json:"status"`
	Conclusion  *string    `json:"conclusion"`
	StartedAt   *time.Time `json:"started_at"`
	CompletedAt *time.Time `json:"completed_at"`
}

// ListRuns calls GET /repos/{owner}/{repo}/actions/runs for the newest runs,
// of one branch or, when branch is empty, of every branch.
func (c *ActionsClient) ListRuns(ctx context.Context, repoURL, token, branch, etag string) (RunPage, error) {
	params := url.Values{"per_page": {strconv.Itoa(ActionsPerPage)}}
	if branch != "" {
		params.Set("branch", branch)
	}
	var body struct {
		Runs []runRowJSON `json:"workflow_runs"`
	}
	res, err := c.get(ctx, repoURL, token, "actions/runs", params, etag, &body)
	if err != nil {
		return RunPage{}, fmt.Errorf("listing CI runs: %w", err)
	}
	page := RunPage{ETag: res.etag, NotModified: res.notModified, Rate: res.rate}
	for _, r := range body.Runs {
		page.Runs = append(page.Runs, r.toRun())
	}
	return page, nil
}

// GetRun calls GET /repos/{owner}/{repo}/actions/runs/{runID}.
func (c *ActionsClient) GetRun(ctx context.Context, repoURL, token string, runID int64) (model.GitHubCIRun, RateInfo, error) {
	var row runRowJSON
	res, err := c.get(ctx, repoURL, token, fmt.Sprintf("actions/runs/%d", runID), url.Values{}, "", &row)
	if err != nil {
		return model.GitHubCIRun{}, RateInfo{}, fmt.Errorf("getting CI run %d: %w", runID, err)
	}
	return row.toRun(), res.rate, nil
}

// ListJobs calls GET /repos/{owner}/{repo}/actions/runs/{runID}/jobs for the
// jobs of the run's latest attempt. The etag is sent for the first page only.
func (c *ActionsClient) ListJobs(ctx context.Context, repoURL, token string, runID int64, page int, etag string) (JobPage, error) {
	params := url.Values{"per_page": {strconv.Itoa(ActionsPerPage)}, "filter": {"latest"}}
	params.Set("page", strconv.Itoa(max(page, 1)))
	if page >= 2 {
		etag = ""
	}
	var body struct {
		Total int          `json:"total_count"`
		Jobs  []jobRowJSON `json:"jobs"`
	}
	res, err := c.get(ctx, repoURL, token, fmt.Sprintf("actions/runs/%d/jobs", runID), params, etag, &body)
	if err != nil {
		return JobPage{}, fmt.Errorf("listing jobs of CI run %d: %w", runID, err)
	}
	out := JobPage{Total: body.Total, ETag: res.etag, NotModified: res.notModified, Rate: res.rate}
	for _, j := range body.Jobs {
		out.Jobs = append(out.Jobs, j.toJob())
	}
	return out, nil
}

// ListWorkflows calls GET /repos/{owner}/{repo}/actions/workflows and keeps
// the IDs of the active ones.
func (c *ActionsClient) ListWorkflows(ctx context.Context, repoURL, token string) (WorkflowList, error) {
	params := url.Values{"per_page": {strconv.Itoa(ActionsPerPage)}}
	var body struct {
		Total     int `json:"total_count"`
		Workflows []struct {
			ID    int64  `json:"id"`
			State string `json:"state"`
		} `json:"workflows"`
	}
	res, err := c.get(ctx, repoURL, token, "actions/workflows", params, "", &body)
	if err != nil {
		return WorkflowList{}, fmt.Errorf("listing workflows: %w", err)
	}
	out := WorkflowList{Complete: body.Total <= ActionsPerPage, Rate: res.rate}
	for _, w := range body.Workflows {
		if w.State == "active" {
			out.ActiveIDs = append(out.ActiveIDs, w.ID)
		}
	}
	return out, nil
}

func utcPtr(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}

func (r runRowJSON) toRun() model.GitHubCIRun {
	run := model.GitHubCIRun{
		RunID:           r.ID,
		WorkflowID:      r.WorkflowID,
		Path:            clean(r.Path),
		RunNumber:       r.RunNumber,
		RunAttempt:      r.RunAttempt,
		Event:           clean(r.Event),
		Status:          clean(r.Status),
		Conclusion:      cleanPtr(r.Conclusion),
		HeadBranch:      cleanPtr(r.HeadBranch),
		HeadSHA:         clean(r.HeadSHA),
		HTMLURL:         clean(r.HTMLURL),
		GitHubCreatedAt: r.CreatedAt.UTC(),
		GitHubUpdatedAt: r.UpdatedAt.UTC(),
		RunStartedAt:    utcPtr(r.RunStartedAt),
		FromFork:        r.fromFork(),
	}
	if run.RunAttempt < 1 {
		run.RunAttempt = 1
	}
	if r.Name != nil {
		run.Name = clean(*r.Name)
	}
	if r.DisplayTitle != nil {
		run.Title = clean(*r.DisplayTitle)
	}
	if r.Actor != nil {
		login, avatar := clean(r.Actor.Login), clean(r.Actor.AvatarURL)
		run.ActorLogin, run.ActorAvatarURL = &login, &avatar
	}
	return run
}

func (j jobRowJSON) toJob() model.GitHubCIJob {
	job := model.GitHubCIJob{
		JobID:       j.ID,
		RunAttempt:  j.RunAttempt,
		Name:        clean(j.Name),
		Status:      clean(j.Status),
		Conclusion:  cleanPtr(j.Conclusion),
		StartedAt:   utcPtr(j.StartedAt),
		CompletedAt: utcPtr(j.CompletedAt),
		HTMLURL:     clean(j.HTMLURL),
		Steps:       []model.GitHubCIStep{}, // stored as JSONB: [] rather than null
	}
	if job.RunAttempt < 1 {
		job.RunAttempt = 1
	}
	for _, s := range j.Steps {
		job.Steps = append(job.Steps, model.GitHubCIStep{
			Number:      s.Number,
			Name:        clean(s.Name),
			Status:      clean(s.Status),
			Conclusion:  cleanPtr(s.Conclusion),
			StartedAt:   utcPtr(s.StartedAt),
			CompletedAt: utcPtr(s.CompletedAt),
		})
	}
	return job
}
