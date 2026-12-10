package github

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/vcs"
)

const (
	// IssuesPerPage is the page size every list call asks for, GitHub's maximum.
	IssuesPerPage = 100

	issueBodyLimit = 32 << 20
	sinceLayout    = "2006-01-02T15:04:05Z"
)

// PageQuery selects one page of a list call.
type PageQuery struct {
	Since time.Time // zero: no since parameter
	Page  int       // below 2: the first page
	ETag  string    // sent as If-None-Match when set
}

// RateInfo is the quota GitHub reported on a response.
type RateInfo struct {
	Known     bool // both headers were present and parsed
	Remaining int
	Reset     time.Time
}

// IssuePage is one page of issues.
type IssuePage struct {
	Issues      []model.GitHubIssue // pull requests removed
	Rows        int                 // rows GitHub returned, pull requests included
	MaxUpdated  time.Time           // newest updated_at among all rows; zero when Rows is 0
	ETag        string
	NotModified bool
	Rate        RateInfo
}

// CommentPage is one page of issue comments.
type CommentPage struct {
	Comments    []model.GitHubIssueComment
	Rows        int
	MaxUpdated  time.Time
	ETag        string
	NotModified bool
	Rate        RateInfo
}

// IssueClient reads issues and comments from the GitHub REST API. It only
// sends GET requests.
type IssueClient struct {
	baseURL string
	client  *http.Client
}

// NewIssueClient returns a client calling the API at baseURL (DefaultBaseURL
// in production, an httptest server in tests). A nil client uses
// http.DefaultClient.
func NewIssueClient(baseURL string, client *http.Client) *IssueClient {
	if client == nil {
		client = http.DefaultClient
	}
	return &IssueClient{baseURL: strings.TrimRight(baseURL, "/"), client: client}
}

type issueUserJSON struct {
	Login     string `json:"login"`
	AvatarURL string `json:"avatar_url"`
}

type issueRowJSON struct {
	ID          int64            `json:"id"`
	Number      int              `json:"number"`
	Title       string           `json:"title"`
	Body        *string          `json:"body"`
	State       string           `json:"state"`
	StateReason *string          `json:"state_reason"`
	User        *issueUserJSON   `json:"user"`
	Labels      []labelJSON      `json:"labels"`
	Assignees   []*issueUserJSON `json:"assignees"`
	Milestone   *struct {
		Title string `json:"title"`
	} `json:"milestone"`
	Comments    int             `json:"comments"`
	HTMLURL     string          `json:"html_url"`
	CreatedAt   time.Time       `json:"created_at"`
	UpdatedAt   time.Time       `json:"updated_at"`
	ClosedAt    *time.Time      `json:"closed_at"`
	PullRequest json.RawMessage `json:"pull_request"`
}

type labelJSON struct {
	Name  string `json:"name"`
	Color string `json:"color"`
}

type commentRowJSON struct {
	ID        int64          `json:"id"`
	User      *issueUserJSON `json:"user"`
	Body      *string        `json:"body"`
	HTMLURL   string         `json:"html_url"`
	IssueURL  string         `json:"issue_url"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
}

// ListIssues calls GET /repos/{owner}/{repo}/issues, oldest update first.
// Pull requests are counted in Rows and MaxUpdated but left out of Issues.
func (c *IssueClient) ListIssues(ctx context.Context, repoURL, token string, q PageQuery) (IssuePage, error) {
	params := url.Values{"state": {"all"}, "sort": {"updated"}, "direction": {"asc"}}
	addPaging(params, q)
	var rows []issueRowJSON
	res, err := c.get(ctx, repoURL, token, "issues", params, q.ETag, &rows)
	if err != nil {
		return IssuePage{}, fmt.Errorf("listing issues: %w", err)
	}
	page := IssuePage{ETag: res.etag, NotModified: res.notModified, Rate: res.rate, Rows: len(rows)}
	for _, r := range rows {
		page.MaxUpdated = newer(page.MaxUpdated, r.UpdatedAt)
		if len(r.PullRequest) > 0 && string(r.PullRequest) != "null" {
			continue
		}
		page.Issues = append(page.Issues, r.toIssue())
	}
	return page, nil
}

// ListRepoComments calls GET /repos/{owner}/{repo}/issues/comments, oldest
// update first. A comment whose issue_url does not end in a positive issue
// number is counted in Rows and left out of Comments.
func (c *IssueClient) ListRepoComments(ctx context.Context, repoURL, token string, q PageQuery) (CommentPage, error) {
	params := url.Values{"sort": {"updated"}, "direction": {"asc"}}
	addPaging(params, q)
	var rows []commentRowJSON
	res, err := c.get(ctx, repoURL, token, "issues/comments", params, q.ETag, &rows)
	if err != nil {
		return CommentPage{}, fmt.Errorf("listing repository comments: %w", err)
	}
	page := CommentPage{ETag: res.etag, NotModified: res.notModified, Rate: res.rate, Rows: len(rows)}
	for _, r := range rows {
		page.MaxUpdated = newer(page.MaxUpdated, r.UpdatedAt)
		n, err := strconv.Atoi(r.IssueURL[strings.LastIndex(r.IssueURL, "/")+1:])
		if err != nil || n < 1 {
			continue
		}
		page.Comments = append(page.Comments, r.toComment(n))
	}
	return page, nil
}

// ListIssueComments calls GET /repos/{owner}/{repo}/issues/{number}/comments.
// Every returned comment gets IssueNumber = number.
func (c *IssueClient) ListIssueComments(ctx context.Context, repoURL, token string, number, page int) (CommentPage, error) {
	params := url.Values{"per_page": {strconv.Itoa(IssuesPerPage)}, "page": {strconv.Itoa(max(page, 1))}}
	var rows []commentRowJSON
	res, err := c.get(ctx, repoURL, token, fmt.Sprintf("issues/%d/comments", number), params, "", &rows)
	if err != nil {
		return CommentPage{}, fmt.Errorf("listing comments of issue %d: %w", number, err)
	}
	out := CommentPage{ETag: res.etag, NotModified: res.notModified, Rate: res.rate, Rows: len(rows)}
	for _, r := range rows {
		out.MaxUpdated = newer(out.MaxUpdated, r.UpdatedAt)
		out.Comments = append(out.Comments, r.toComment(number))
	}
	return out, nil
}

func addPaging(params url.Values, q PageQuery) {
	params.Set("per_page", strconv.Itoa(IssuesPerPage))
	if !q.Since.IsZero() {
		params.Set("since", q.Since.UTC().Format(sinceLayout))
	}
	if q.Page >= 2 {
		params.Set("page", strconv.Itoa(q.Page))
	}
}

type getResult struct {
	etag        string
	notModified bool
	rate        RateInfo
}

// get sends one GET to /repos/{owner}/{repo}/{suffix}, maps the status and
// decodes a 200 body into out.
func (c *IssueClient) get(ctx context.Context, repoURL, token, suffix string, params url.Values, etag string, out any) (getResult, error) {
	owner, repo, err := ownerRepo(repoURL)
	if err != nil {
		return getResult{}, err
	}

	ctx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()

	endpoint := fmt.Sprintf("%s/repos/%s/%s/%s?%s", c.baseURL, url.PathEscape(owner), url.PathEscape(repo), suffix, params.Encode())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return getResult{}, fmt.Errorf("building github request: %w", err)
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", apiVersion)
	req.Header.Set("User-Agent", "Weaver")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}

	resp, err := c.client.Do(req)
	if err != nil {
		return getResult{}, fmt.Errorf("calling github: %w", err)
	}
	defer resp.Body.Close()

	res := getResult{etag: resp.Header.Get("ETag"), rate: rateOf(resp.Header)}
	switch {
	case resp.StatusCode == http.StatusOK:
	case resp.StatusCode == http.StatusNotModified:
		res.notModified = true
		return res, nil
	case resp.StatusCode == http.StatusNotFound:
		return getResult{}, vcs.ErrNotFound
	case resp.StatusCode == http.StatusGone:
		return getResult{}, vcs.ErrIssuesDisabled
	case resp.StatusCode == http.StatusTooManyRequests,
		resp.StatusCode == http.StatusForbidden && isRateLimited(resp.Header):
		return getResult{}, vcs.ErrRateLimited
	case resp.StatusCode == http.StatusUnauthorized:
		return getResult{}, vcs.ErrAuth
	case resp.StatusCode == http.StatusForbidden:
		return getResult{}, vcs.ErrIssuesForbidden
	default:
		return getResult{}, fmt.Errorf("github returned status %d", resp.StatusCode)
	}

	if err := json.NewDecoder(io.LimitReader(resp.Body, issueBodyLimit)).Decode(out); err != nil {
		return getResult{}, fmt.Errorf("decoding github response: %w", err)
	}
	return res, nil
}

func rateOf(h http.Header) RateInfo {
	remaining, err1 := strconv.Atoi(h.Get("X-RateLimit-Remaining"))
	reset, err2 := strconv.ParseInt(h.Get("X-RateLimit-Reset"), 10, 64)
	if err1 != nil || err2 != nil {
		return RateInfo{}
	}
	return RateInfo{Known: true, Remaining: remaining, Reset: time.Unix(reset, 0)}
}

func newer(cur, t time.Time) time.Time {
	if t.After(cur) {
		return t.UTC()
	}
	return cur
}

// clean removes NUL characters, which Postgres TEXT rejects.
func clean(s string) string { return strings.ReplaceAll(s, "\x00", "") }

func cleanPtr(s *string) *string {
	if s == nil {
		return nil
	}
	v := clean(*s)
	return &v
}

func (u *issueUserJSON) model() model.GitHubIssueUser {
	if u == nil {
		return model.GitHubIssueUser{}
	}
	return model.GitHubIssueUser{Login: clean(u.Login), AvatarURL: clean(u.AvatarURL)}
}

func (r issueRowJSON) toIssue() model.GitHubIssue {
	is := model.GitHubIssue{
		GitHubID:        r.ID,
		Number:          r.Number,
		Title:           clean(r.Title),
		State:           clean(r.State),
		StateReason:     cleanPtr(r.StateReason),
		Author:          r.User.model(),
		CommentCount:    r.Comments,
		HTMLURL:         clean(r.HTMLURL),
		GitHubCreatedAt: r.CreatedAt.UTC(),
		GitHubUpdatedAt: r.UpdatedAt.UTC(),
	}
	if r.Body != nil {
		is.Body = clean(*r.Body)
	}
	if r.Milestone != nil {
		title := clean(r.Milestone.Title)
		is.MilestoneTitle = &title
	}
	if r.ClosedAt != nil {
		t := r.ClosedAt.UTC()
		is.ClosedAt = &t
	}
	for _, l := range r.Labels {
		is.Labels = append(is.Labels, model.GitHubLabel{Name: clean(l.Name), Color: clean(l.Color)})
	}
	for _, a := range r.Assignees {
		if a != nil {
			is.Assignees = append(is.Assignees, a.model())
		}
	}
	return is
}

func (r commentRowJSON) toComment(issueNumber int) model.GitHubIssueComment {
	cm := model.GitHubIssueComment{
		IssueNumber:     issueNumber,
		GitHubID:        r.ID,
		Author:          r.User.model(),
		HTMLURL:         clean(r.HTMLURL),
		GitHubCreatedAt: r.CreatedAt.UTC(),
		GitHubUpdatedAt: r.UpdatedAt.UTC(),
	}
	if r.Body != nil {
		cm.Body = clean(*r.Body)
	}
	return cm
}
