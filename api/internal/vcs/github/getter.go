package github

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/aidan-bailey/weaver/internal/vcs"
)

// jsonBodyLimit caps the JSON a single response may decode.
const jsonBodyLimit = 32 << 20

type getResult struct {
	etag        string
	notModified bool
	rate        RateInfo
}

// getter sends GET requests to the repository endpoints of GitHub's REST API
// and maps the status. The two errors are what a client answers for the two
// statuses whose meaning differs between its endpoints: a 403 that is not a
// rate limit (forbidden) and a 410 (gone).
type getter struct {
	baseURL   string
	client    *http.Client
	forbidden error
	gone      error
}

// get sends one GET to /repos/{owner}/{repo}/{suffix}, maps the status and
// decodes a 200 body into out.
func (g getter) get(ctx context.Context, repoURL, token, suffix string, params url.Values, etag string, out any) (getResult, error) {
	owner, repo, err := ownerRepo(repoURL)
	if err != nil {
		return getResult{}, err
	}

	ctx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()

	endpoint := fmt.Sprintf("%s/repos/%s/%s/%s?%s", g.baseURL, url.PathEscape(owner), url.PathEscape(repo), suffix, params.Encode())
	req, err := g.newRequest(ctx, endpoint, token)
	if err != nil {
		return getResult{}, err
	}
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}

	resp, err := g.client.Do(req)
	if err != nil {
		return getResult{}, fmt.Errorf("calling github: %w", err)
	}
	defer resp.Body.Close()

	res := getResult{etag: resp.Header.Get("ETag"), rate: rateOf(resp.Header)}
	if resp.StatusCode == http.StatusNotModified {
		res.notModified = true
		return res, nil
	}
	if err := g.statusError(resp); err != nil {
		return getResult{}, err
	}

	if err := json.NewDecoder(io.LimitReader(resp.Body, jsonBodyLimit)).Decode(out); err != nil {
		return getResult{}, fmt.Errorf("decoding github response: %w", err)
	}
	return res, nil
}

// newRequest builds a GET to a GitHub API URL carrying the credential.
func (g getter) newRequest(ctx context.Context, endpoint, token string) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("building github request: %w", err)
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", apiVersion)
	req.Header.Set("User-Agent", "Weaver")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	return req, nil
}

// statusError maps a response's status to the error a client answers with,
// or nil for a 200.
func (g getter) statusError(resp *http.Response) error {
	switch {
	case resp.StatusCode == http.StatusOK:
		return nil
	case resp.StatusCode == http.StatusNotFound:
		return vcs.ErrNotFound
	case resp.StatusCode == http.StatusGone:
		return g.gone
	case resp.StatusCode == http.StatusTooManyRequests,
		resp.StatusCode == http.StatusForbidden && isRateLimited(resp.Header):
		return vcs.ErrRateLimited
	case resp.StatusCode == http.StatusUnauthorized:
		return vcs.ErrAuth
	case resp.StatusCode == http.StatusForbidden:
		return g.forbidden
	default:
		return fmt.Errorf("github returned status %d", resp.StatusCode)
	}
}

func rateOf(h http.Header) RateInfo {
	remaining, err1 := strconv.Atoi(h.Get("X-RateLimit-Remaining"))
	reset, err2 := strconv.ParseInt(h.Get("X-RateLimit-Reset"), 10, 64)
	if err1 != nil || err2 != nil {
		return RateInfo{}
	}
	return RateInfo{Known: true, Remaining: remaining, Reset: time.Unix(reset, 0)}
}
