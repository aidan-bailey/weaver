package github

import (
	"context"
	"fmt"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/vcs"
)

// TokenResolver finds the credential a repository's GitHub calls carry: its
// own token, or an installation token of the GitHub App. It answers "" when
// the repository has none.
type TokenResolver interface {
	Resolve(ctx context.Context, repo *model.SourceRepo) (string, error)
}

// RepoPulls calls PullsClient for a repository, resolving its credential
// first, so the API's services hand it a repository and nothing else.
type RepoPulls struct {
	client *PullsClient
	tokens TokenResolver
}

// NewRepoPulls returns an adapter over client that gets each call's credential
// from tokens.
func NewRepoPulls(client *PullsClient, tokens TokenResolver) *RepoPulls {
	return &RepoPulls{client: client, tokens: tokens}
}

// Get reads one pull request.
func (p *RepoPulls) Get(ctx context.Context, repo *model.SourceRepo, number int) (model.GitHubPull, error) {
	token, err := p.token(ctx, repo)
	if err != nil {
		return model.GitHubPull{}, err
	}
	pull, _, err := p.client.Get(ctx, repo.URL, token, number)
	return pull, err
}

// Merge merges a pull request whose head is still sha with a merge commit
// titled commitTitle, and returns the merge commit's sha.
func (p *RepoPulls) Merge(ctx context.Context, repo *model.SourceRepo, number int, sha, commitTitle string) (string, error) {
	token, err := p.token(ctx, repo)
	if err != nil {
		return "", err
	}
	merged, _, err := p.client.Merge(ctx, repo.URL, token, number, PullMerge{SHA: sha, CommitTitle: commitTitle})
	return merged, err
}

// Patch closes, reopens or retitles a pull request.
func (p *RepoPulls) Patch(ctx context.Context, repo *model.SourceRepo, number int, patch model.GitHubPullPatch) (model.GitHubPull, error) {
	token, err := p.token(ctx, repo)
	if err != nil {
		return model.GitHubPull{}, err
	}
	pull, _, err := p.client.Patch(ctx, repo.URL, token, number, patch)
	return pull, err
}

func (p *RepoPulls) token(ctx context.Context, repo *model.SourceRepo) (string, error) {
	token, err := p.tokens.Resolve(ctx, repo)
	if err != nil {
		return "", fmt.Errorf("resolving the repository credential: %w", err)
	}
	if token == "" {
		return "", vcs.ErrNoToken
	}
	return token, nil
}
