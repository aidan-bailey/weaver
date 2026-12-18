// Package vcs normalizes source repository URLs and defines the interface for
// fetching repository metadata from a hosting provider.
package vcs

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/aidan-bailey/weaver/internal/model"
)

// Sentinel errors. A Provider returns ErrNotFound, ErrAuth or ErrRateLimited
// for outcomes that retrying immediately cannot change.
var (
	ErrInvalidURL  = errors.New("invalid repository URL")
	ErrNotFound    = errors.New("repository not found")
	ErrAuth        = errors.New("repository auth failed")
	ErrRateLimited = errors.New("provider rate limited")

	// ErrIssuesForbidden and ErrIssuesDisabled are what the issue reads return
	// when the credential cannot read issues or the repository has them off.
	ErrIssuesForbidden = errors.New("credential cannot read issues")
	ErrIssuesDisabled  = errors.New("issues are disabled for the repository")

	// ErrActionsForbidden is what the Actions reads return when the credential
	// cannot read Actions.
	ErrActionsForbidden = errors.New("credential cannot read actions")

	// The pull request sentinels are what the GitHub pulls client returns.
	// ErrPullsForbidden: the credential lacks the pull request permission.
	// ErrPullHeadMoved: a merge's sha no longer matches the branch's head.
	// ErrPullNotMergeable: GitHub refused a merge (405 or 422).
	// ErrPullRefused: GitHub refused to create or change a pull request (422).
	// ErrNoToken: the repository has no credential to call GitHub with.
	ErrPullsForbidden   = errors.New("credential cannot write pull requests")
	ErrPullHeadMoved    = errors.New("pull request head moved")
	ErrPullNotMergeable = errors.New("pull request is not mergeable")
	ErrPullRefused      = errors.New("github refused the pull request")
	ErrNoToken          = errors.New("repository has no credential")
)

// GitHub App sentinels. ErrInstallationGone and ErrInstallationSuspended mean
// GitHub no longer lets the App use an installation; ErrAppAuth means GitHub
// rejected the App's own credentials (private key, client ID or clock skew).
var (
	ErrInstallationGone      = errors.New("github app installation not found")
	ErrInstallationSuspended = errors.New("github app installation suspended")
	ErrAppAuth               = errors.New("github app authentication failed")
)

// Provider fetches metadata for repositories hosted by one provider.
type Provider interface {
	// Name returns the provider stored in source_repositories.provider.
	Name() string
	// Fetch returns metadata for the normalized repoURL. token may be empty.
	Fetch(ctx context.Context, repoURL, token string) (model.SourceRepoMetadata, error)
}

const githubHost = "github.com"

// Normalize returns the canonical https URL for raw and the provider hosting
// it. It accepts https/http/ssh URLs, scp-like "git@host:owner/repo", a bare
// "host/path", and GitHub shorthand "owner/repo" (see isGitHubShorthand). The
// host is lower-cased and loses "www."; a trailing "/" and ".git" are dropped.
// github.com URLs keep only "owner/repo", so links to /tree/main or /issues/4
// resolve to the repository.
func Normalize(raw string) (string, string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", "", ErrInvalidURL
	}
	if !strings.Contains(s, "://") {
		if at, colon := strings.Index(s, "@"), strings.Index(s, ":"); at >= 0 && colon > at {
			s = "ssh://" + s[:colon] + "/" + s[colon+1:]
		} else if isGitHubShorthand(s) {
			s = "https://" + githubHost + "/" + strings.Trim(s, "/")
		} else {
			s = "https://" + s
		}
	}

	u, err := url.Parse(s)
	if err != nil {
		return "", "", fmt.Errorf("%w: %v", ErrInvalidURL, err)
	}
	switch u.Scheme {
	case "https", "http", "ssh":
	default:
		return "", "", ErrInvalidURL
	}

	host := strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
	if host == "" {
		return "", "", ErrInvalidURL
	}
	if port := u.Port(); port != "" && u.Scheme != "ssh" {
		host += ":" + port
	}

	segments := splitPath(u.Path)
	if host == githubHost {
		if len(segments) < 2 {
			return "", "", ErrInvalidURL
		}
		segments = segments[:2]
	}
	if len(segments) == 0 {
		return "", "", ErrInvalidURL
	}
	last := len(segments) - 1
	segments[last] = strings.TrimSuffix(segments[last], ".git")
	if segments[last] == "" {
		return "", "", ErrInvalidURL
	}

	provider := model.SourceRepoProviderGeneric
	if host == githubHost {
		provider = model.SourceRepoProviderGitHub
	}
	return "https://" + host + "/" + strings.Join(segments, "/"), provider, nil
}

// DefaultName returns the display name for a normalized URL: its path
// without the leading slash ("owner/repo" on GitHub).
func DefaultName(normalized string) string {
	u, err := url.Parse(normalized)
	if err != nil {
		return normalized
	}
	return strings.Trim(u.Path, "/")
}

// isGitHubShorthand reports whether s (with no scheme) is "owner/repo": exactly
// two non-empty segments, the first of which cannot be a host because it has
// no "." or ":". So "acme/api" is GitHub, while "gitlab.com/acme" and
// "git.example.com/team/repo" keep their host.
// GitHubOwner returns the owner of a normalized github.com repository URL
// ("https://github.com/owner/repo"). ok is false for any other URL.
func GitHubOwner(normalized string) (string, bool) {
	u, err := url.Parse(normalized)
	if err != nil || strings.ToLower(u.Hostname()) != githubHost {
		return "", false
	}
	segments := splitPath(u.Path)
	if len(segments) != 2 {
		return "", false
	}
	return segments[0], true
}

func isGitHubShorthand(s string) bool {
	parts := strings.Split(strings.Trim(s, "/"), "/")
	return len(parts) == 2 && parts[0] != "" && parts[1] != "" && !strings.ContainsAny(parts[0], ".:@")
}

func splitPath(p string) []string {
	var out []string
	for _, seg := range strings.Split(p, "/") {
		if seg != "" {
			out = append(out, seg)
		}
	}
	return out
}
