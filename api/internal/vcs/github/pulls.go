package github

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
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
	// pullWriteTimeout bounds a request that changes something on GitHub; a
	// merge can take longer than a read.
	pullWriteTimeout = 30 * time.Second

	// pullMessageLimit is the most characters of GitHub's message that are
	// stored or returned.
	pullMessageLimit = 500

	// pullErrorBodyLimit caps how much of an error body is read.
	pullErrorBodyLimit = 64 << 10

	// pullMergeMethod is the only merge method Weaver asks for.
	pullMergeMethod = "merge"
)

// PullError is an error answered by GitHub's pull request endpoints with
// GitHub's own words: Kind is the sentinel, Message is GitHub's message,
// scrubbed of the token and cut to 500 characters.
type PullError struct {
	Kind    error
	Message string
}

func (e *PullError) Error() string {
	if e.Message == "" {
		return e.Kind.Error()
	}
	return e.Kind.Error() + ": " + e.Message
}

func (e *PullError) Unwrap() error { return e.Kind }

// PullMessage returns the Message of the *PullError in err's chain, or "".
func PullMessage(err error) string {
	var pe *PullError
	if errors.As(err, &pe) {
		return pe.Message
	}
	return ""
}

// PullRefusal classifies a refused create by GitHub's message: "exists" when
// the head already has a pull request, "no_commits" when it has nothing to
// merge into the base, else "".
func PullRefusal(err error) string {
	if !errors.Is(err, vcs.ErrPullRefused) {
		return ""
	}
	msg := strings.ToLower(PullMessage(err))
	switch {
	case strings.Contains(msg, "already exists"):
		return "exists"
	case strings.Contains(msg, "no commits between"):
		return "no_commits"
	}
	return ""
}

// PullListQuery selects the pull requests a List call asks for. An empty field
// is not sent.
type PullListQuery struct {
	Head        string // "owner:branch"
	Base        string
	State       string // "open", "closed" or "all"
	UpdatedDesc bool   // newest update first
	PerPage     int
	ETag        string // sent as If-None-Match when set
}

// PullPage is one page of pull requests.
type PullPage struct {
	Pulls       []model.GitHubPull
	Rate        RateInfo
	ETag        string
	NotModified bool
}

// PullCreate is the body of a create.
type PullCreate struct{ Title, Head, Base, Body string }

// PullMerge is the body of a merge. SHA is the head the caller saw; GitHub
// answers 409 when the branch has moved on.
type PullMerge struct{ SHA, CommitTitle string }

// PullsClient reads and writes pull requests on the GitHub REST API. It is the
// only client that writes, and it sends exactly the requests of
// TestPullsClient_SendsOnlyListedRequests. It refuses an empty token before
// sending, so it never spends the anonymous quota.
type PullsClient struct {
	baseURL string
	client  *http.Client
}

// NewPullsClient returns a client calling the API at baseURL (DefaultBaseURL
// in production, an httptest server in tests). A nil client uses
// http.DefaultClient.
func NewPullsClient(baseURL string, client *http.Client) *PullsClient {
	if client == nil {
		client = http.DefaultClient
	}
	return &PullsClient{baseURL: strings.TrimRight(baseURL, "/"), client: client}
}

type pullJSON struct {
	Number         int        `json:"number"`
	HTMLURL        string     `json:"html_url"`
	Title          string     `json:"title"`
	State          string     `json:"state"`
	Merged         bool       `json:"merged"`
	MergedAt       *time.Time `json:"merged_at"`
	MergeCommitSHA *string    `json:"merge_commit_sha"`
	Mergeable      *bool      `json:"mergeable"`
	MergeableState string     `json:"mergeable_state"`
	UpdatedAt      time.Time  `json:"updated_at"`
	Head           struct {
		SHA string `json:"sha"`
		Ref string `json:"ref"`
	} `json:"head"`
	Base struct {
		Ref string `json:"ref"`
	} `json:"base"`
}

func (p pullJSON) model() model.GitHubPull {
	out := model.GitHubPull{
		Number:         p.Number,
		URL:            p.HTMLURL,
		Title:          p.Title,
		State:          p.State,
		Merged:         p.Merged || p.MergedAt != nil,
		HeadSHA:        p.Head.SHA,
		HeadRef:        p.Head.Ref,
		BaseRef:        p.Base.Ref,
		Mergeable:      p.Mergeable,
		MergeableState: p.MergeableState,
		UpdatedAt:      p.UpdatedAt.UTC(),
	}
	if p.MergedAt != nil {
		t := p.MergedAt.UTC()
		out.MergedAt = &t
	}
	if p.MergeCommitSHA != nil {
		out.MergeCommitSHA = *p.MergeCommitSHA
	}
	return out
}

// List returns one page of the repository's pull requests. On a failure the
// page holds only the rate GitHub reported.
func (c *PullsClient) List(ctx context.Context, repoURL, token string, q PullListQuery) (PullPage, error) {
	params := url.Values{}
	for k, v := range map[string]string{"head": q.Head, "base": q.Base, "state": q.State} {
		if v != "" {
			params.Set(k, v)
		}
	}
	if q.UpdatedDesc {
		params.Set("sort", "updated")
		params.Set("direction", "desc")
	}
	if q.PerPage > 0 {
		params.Set("per_page", strconv.Itoa(q.PerPage))
	}

	var rows []pullJSON
	res, err := c.do(ctx, http.MethodGet, repoURL, token, "pulls", params, q.ETag, nil, &rows)
	if err != nil {
		// The rate still counts, as Get's and Create's do: a caller keeping a
		// reserve sees the quota run low on a failed read too.
		return PullPage{Rate: res.rate}, err
	}
	page := PullPage{Rate: res.rate, ETag: res.etag, NotModified: res.notModified}
	for _, r := range rows {
		page.Pulls = append(page.Pulls, r.model())
	}
	return page, nil
}

// Get returns one pull request.
func (c *PullsClient) Get(ctx context.Context, repoURL, token string, number int) (model.GitHubPull, RateInfo, error) {
	return c.pull(ctx, http.MethodGet, repoURL, token, "pulls/"+strconv.Itoa(number), nil)
}

// Create opens a pull request from in.Head into in.Base.
func (c *PullsClient) Create(ctx context.Context, repoURL, token string, in PullCreate) (model.GitHubPull, RateInfo, error) {
	return c.pull(ctx, http.MethodPost, repoURL, token, "pulls", struct {
		Title string `json:"title"`
		Head  string `json:"head"`
		Base  string `json:"base"`
		Body  string `json:"body,omitempty"`
	}{in.Title, in.Head, in.Base, in.Body})
}

// Patch changes the fields of in that are set.
func (c *PullsClient) Patch(ctx context.Context, repoURL, token string, number int, in model.GitHubPullPatch) (model.GitHubPull, RateInfo, error) {
	return c.pull(ctx, http.MethodPatch, repoURL, token, "pulls/"+strconv.Itoa(number), struct {
		State *string `json:"state,omitempty"`
		Title *string `json:"title,omitempty"`
		Body  *string `json:"body,omitempty"`
	}{in.State, in.Title, in.Body})
}

// Merge merges the pull request with a merge commit, provided its head is
// still in.SHA, and returns the merge commit's sha.
func (c *PullsClient) Merge(ctx context.Context, repoURL, token string, number int, in PullMerge) (sha string, rate RateInfo, err error) {
	if in.SHA == "" {
		// Without the sha GitHub would merge whatever the head is now.
		return "", RateInfo{}, errors.New("merging a pull request needs the head sha")
	}
	var out struct {
		SHA string `json:"sha"`
	}
	res, err := c.do(ctx, http.MethodPut, repoURL, token, "pulls/"+strconv.Itoa(number)+"/merge", nil, "", struct {
		SHA         string `json:"sha"`
		MergeMethod string `json:"merge_method"`
		CommitTitle string `json:"commit_title,omitempty"`
	}{in.SHA, pullMergeMethod, in.CommitTitle}, &out)
	if err != nil {
		return "", res.rate, err
	}
	return out.SHA, res.rate, nil
}

func (c *PullsClient) pull(ctx context.Context, method, repoURL, token, suffix string, body any) (model.GitHubPull, RateInfo, error) {
	var out pullJSON
	res, err := c.do(ctx, method, repoURL, token, suffix, nil, "", body, &out)
	if err != nil {
		return model.GitHubPull{}, res.rate, err
	}
	return out.model(), res.rate, nil
}

// do sends one request to /repos/{owner}/{repo}/{suffix} and decodes a
// successful body into out. A 304 answers notModified with nothing decoded.
func (c *PullsClient) do(ctx context.Context, method, repoURL, token, suffix string, params url.Values, etag string, body, out any) (getResult, error) {
	if token == "" {
		return getResult{}, vcs.ErrNoToken
	}
	owner, repo, err := ownerRepo(repoURL)
	if err != nil {
		return getResult{}, err
	}

	timeout := fetchTimeout
	if method != http.MethodGet {
		timeout = pullWriteTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var payload io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return getResult{}, fmt.Errorf("encoding github request: %w", err)
		}
		payload = bytes.NewReader(b)
	}
	endpoint := fmt.Sprintf("%s/repos/%s/%s/%s", c.baseURL, url.PathEscape(owner), url.PathEscape(repo), suffix)
	if len(params) > 0 {
		endpoint += "?" + params.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, payload)
	if err != nil {
		return getResult{}, fmt.Errorf("building github request: %w", err)
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", apiVersion)
	req.Header.Set("User-Agent", "Weaver")
	req.Header.Set("Authorization", "Bearer "+token)
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}

	client := c.client
	if method != http.MethodGet {
		// Go would turn a followed 301, 302 or 303 into a GET, which GitHub
		// answers 200 for a renamed repository: a write that never happened
		// would read as one that did. A redirect on a write is an error.
		writer := *c.client
		writer.CheckRedirect = noRedirects
		client = &writer
	}
	resp, err := client.Do(req)
	if err != nil {
		return getResult{}, fmt.Errorf("calling github: %w", err)
	}
	defer resp.Body.Close()

	res := getResult{etag: resp.Header.Get("ETag"), rate: rateOf(resp.Header)}
	if resp.StatusCode == http.StatusNotModified && etag != "" {
		res.notModified = true
		return res, nil
	}
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		return res, pullStatusError(method, suffix, token, resp)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, jsonBodyLimit)).Decode(out); err != nil {
		return res, fmt.Errorf("decoding github response: %w", err)
	}
	return res, nil
}

// pullStatusError maps a response that is not a success to an error. A 404
// and a 410 both say the pull request or repository is gone. A merge
// answers 405 and 422 for a pull request GitHub will not merge and 409 for a
// head that moved; a create or patch answers 422 for a request it refuses.
func pullStatusError(method, suffix, token string, resp *http.Response) error {
	isMerge := method == http.MethodPut && strings.HasSuffix(suffix, "/merge")
	switch status := resp.StatusCode; {
	case status == http.StatusUnauthorized:
		return vcs.ErrAuth
	case status == http.StatusNotFound, status == http.StatusGone:
		return vcs.ErrNotFound
	case status == http.StatusTooManyRequests,
		status == http.StatusForbidden && isRateLimited(resp.Header):
		return vcs.ErrRateLimited
	case status == http.StatusForbidden:
		msg := resp.Header.Get("X-Accepted-GitHub-Permissions")
		if msg == "" {
			msg = errorMessage(resp, token)
		}
		return &PullError{Kind: vcs.ErrPullsForbidden, Message: boundMessage(msg, token)}
	case isMerge && status == http.StatusConflict:
		return &PullError{Kind: vcs.ErrPullHeadMoved, Message: errorMessage(resp, token)}
	case isMerge && (status == http.StatusMethodNotAllowed || status == http.StatusUnprocessableEntity):
		return &PullError{Kind: vcs.ErrPullNotMergeable, Message: errorMessage(resp, token)}
	case !isMerge && method != http.MethodGet && status == http.StatusUnprocessableEntity:
		return &PullError{Kind: vcs.ErrPullRefused, Message: errorMessage(resp, token)}
	default:
		return fmt.Errorf("github returned status %d", status)
	}
}

// errorMessage reads GitHub's message and the first of its errors from an
// error body, as "message: first error" when both are there.
func errorMessage(resp *http.Response, token string) string {
	var body struct {
		Message string `json:"message"`
		Errors  []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, pullErrorBodyLimit)).Decode(&body); err != nil {
		return ""
	}
	msg := body.Message
	if len(body.Errors) > 0 && body.Errors[0].Message != "" {
		if msg != "" {
			msg += ": "
		}
		msg += body.Errors[0].Message
	}
	return boundMessage(msg, token)
}

// boundMessage removes the token from s, then cuts the result to 500
// characters. The token goes first so a cut cannot leave a piece of it.
func boundMessage(s, token string) string {
	s = scrub(s, token)
	if r := []rune(s); len(r) > pullMessageLimit {
		return string(r[:pullMessageLimit])
	}
	return s
}

func scrub(s, token string) string {
	if token == "" {
		return s
	}
	return strings.ReplaceAll(s, token, "***")
}
