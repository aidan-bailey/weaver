// Package github fetches repository metadata from the GitHub REST API.
package github

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/vcs"
)

// DefaultBaseURL is the public GitHub REST API.
const DefaultBaseURL = "https://api.github.com"

const (
	apiVersion   = "2022-11-28"
	fetchTimeout = 10 * time.Second
	maxBodyBytes = 1 << 20
)

// Provider implements vcs.Provider for github.com.
type Provider struct {
	baseURL string
	client  *http.Client
}

// New returns a Provider calling the API at baseURL (DefaultBaseURL in
// production, an httptest server in tests). A nil client uses http.DefaultClient.
func New(baseURL string, client *http.Client) *Provider {
	if client == nil {
		client = http.DefaultClient
	}
	return &Provider{baseURL: strings.TrimRight(baseURL, "/"), client: client}
}

// Name returns model.SourceRepoProviderGitHub.
func (p *Provider) Name() string { return model.SourceRepoProviderGitHub }

type repoResponse struct {
	FullName        string  `json:"full_name"`
	Description     *string `json:"description"`
	DefaultBranch   string  `json:"default_branch"`
	Visibility      string  `json:"visibility"`
	Private         bool    `json:"private"`
	Archived        bool    `json:"archived"`
	StargazersCount int     `json:"stargazers_count"`
}

// Fetch calls GET /repos/{owner}/{repo}. A 404 is vcs.ErrNotFound (GitHub
// also answers 404 for a private repository requested without a token), a
// rate limit is vcs.ErrRateLimited, other 401/403s are vcs.ErrAuth, and
// anything else that fails is a transient error matching no sentinel.
func (p *Provider) Fetch(ctx context.Context, repoURL, token string) (model.SourceRepoMetadata, error) {
	owner, repo, err := ownerRepo(repoURL)
	if err != nil {
		return model.SourceRepoMetadata{}, err
	}

	ctx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()

	endpoint := fmt.Sprintf("%s/repos/%s/%s", p.baseURL, url.PathEscape(owner), url.PathEscape(repo))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return model.SourceRepoMetadata{}, fmt.Errorf("building github request: %w", err)
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", apiVersion)
	req.Header.Set("User-Agent", "Weaver")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	resp, err := p.client.Do(req)
	if err != nil {
		return model.SourceRepoMetadata{}, fmt.Errorf("calling github: %w", err)
	}
	defer resp.Body.Close()

	switch {
	case resp.StatusCode == http.StatusOK:
	case resp.StatusCode == http.StatusNotFound:
		return model.SourceRepoMetadata{}, vcs.ErrNotFound
	case resp.StatusCode == http.StatusTooManyRequests,
		resp.StatusCode == http.StatusForbidden && isRateLimited(resp.Header):
		return model.SourceRepoMetadata{}, vcs.ErrRateLimited
	case resp.StatusCode == http.StatusUnauthorized, resp.StatusCode == http.StatusForbidden:
		return model.SourceRepoMetadata{}, vcs.ErrAuth
	default:
		return model.SourceRepoMetadata{}, fmt.Errorf("github returned status %d", resp.StatusCode)
	}

	var body repoResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxBodyBytes)).Decode(&body); err != nil {
		return model.SourceRepoMetadata{}, fmt.Errorf("decoding github response: %w", err)
	}

	md := model.SourceRepoMetadata{
		FullName:      body.FullName,
		DefaultBranch: body.DefaultBranch,
		Visibility:    visibilityOf(body),
		Archived:      body.Archived,
		Stars:         body.StargazersCount,
	}
	if body.Description != nil {
		md.Description = *body.Description
	}
	return md, nil
}

func isRateLimited(h http.Header) bool {
	return h.Get("X-RateLimit-Remaining") == "0" || h.Get("Retry-After") != ""
}

// visibilityOf keeps the column's CHECK constraint satisfied: unknown values
// fall back to the private flag.
func visibilityOf(body repoResponse) string {
	switch body.Visibility {
	case "public", "private", "internal":
		return body.Visibility
	}
	if body.Private {
		return "private"
	}
	return "public"
}

func ownerRepo(repoURL string) (string, string, error) {
	u, err := url.Parse(repoURL)
	if err != nil {
		return "", "", fmt.Errorf("%w: %v", vcs.ErrInvalidURL, err)
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", "", vcs.ErrInvalidURL
	}
	return parts[0], parts[1], nil
}
