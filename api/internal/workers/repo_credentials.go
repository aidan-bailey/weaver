package workers

import (
	"context"
	"errors"
	"fmt"

	"github.com/rs/zerolog"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/vcs"
)

// CredentialError is a credential failure with the error key the caller
// records (one of the SourceRepoErr* keys). Err keeps the vcs sentinel, so
// errors.Is classifies it.
type CredentialError struct {
	Key string
	Err error
}

func (e *CredentialError) Error() string { return e.Err.Error() }
func (e *CredentialError) Unwrap() error { return e.Err }

// RepoCredentials picks the token a repository is fetched with: its own
// token, else a token for the active GitHub App installation granted to its
// namespace that covers its owner, else none. Metadata sync and mirror sync
// share it, and each records failures on its own status.
type RepoCredentials struct {
	decryptor     repoTokenDecryptor
	logger        zerolog.Logger
	installations repoInstallationStore // nil unless the GitHub App is configured
	tokens        InstallationTokens
}

// NewRepoCredentials creates a RepoCredentials.
func NewRepoCredentials(decryptor repoTokenDecryptor, logger zerolog.Logger) *RepoCredentials {
	return &RepoCredentials{decryptor: decryptor, logger: logger}
}

// SetGitHubApp lets repositories without their own token use App
// installation tokens. Call it only when the App is configured.
func (c *RepoCredentials) SetGitHubApp(installations repoInstallationStore, tokens InstallationTokens) {
	c.installations = installations
	c.tokens = tokens
}

// Resolve returns the repository's token, or "" for anonymous access. A
// failure the caller should record comes back as a *CredentialError; any
// other error (an installation lookup failing) is transient.
func (c *RepoCredentials) Resolve(ctx context.Context, repo *model.SourceRepo) (string, error) {
	if repo.HasToken() {
		plain, err := c.decryptor.Decrypt(*repo.TokenEnc)
		if err != nil {
			return "", &CredentialError{Key: model.SourceRepoErrAuthFailed, Err: fmt.Errorf("%w: decrypting token: %v", vcs.ErrAuth, err)}
		}
		return plain, nil
	}
	if c.tokens == nil || repo.Provider != model.SourceRepoProviderGitHub {
		return "", nil
	}
	owner, ok := vcs.GitHubOwner(repo.URL)
	if !ok {
		return "", nil
	}
	inst, err := c.installations.FindActiveGrantedInstallation(ctx, repo.NamespaceID, owner)
	if errors.Is(err, model.ErrNotFound) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("finding github app installation for repository %s: %w", repo.ID, err)
	}

	token, err := c.tokens.Token(ctx, inst.InstallationID)
	if err == nil {
		return token, nil
	}
	key := model.SourceRepoErrFetchFailed
	switch {
	case errors.Is(err, vcs.ErrInstallationGone):
		key = model.SourceRepoErrAppUnavailable
		c.setInstallationStatus(ctx, inst, model.GitHubInstallationRemoved)
	case errors.Is(err, vcs.ErrInstallationSuspended):
		key = model.SourceRepoErrAppUnavailable
		c.setInstallationStatus(ctx, inst, model.GitHubInstallationSuspended)
	case errors.Is(err, vcs.ErrAppAuth):
		key = model.SourceRepoErrAppUnavailable
		c.logger.Error().Err(err).Msg("GitHub rejected the GitHub App's credentials; check GITHUB_APP_CLIENT_ID and the private key")
	case errors.Is(err, vcs.ErrRateLimited):
		key = model.SourceRepoErrRateLimited
	}
	return "", &CredentialError{Key: key, Err: fmt.Errorf("minting installation token for repository %s: %w", repo.ID, err)}
}

func (c *RepoCredentials) setInstallationStatus(ctx context.Context, inst *model.GitHubInstallation, status string) {
	if err := c.installations.SetStatus(ctx, inst.ID, status); err != nil {
		c.logger.Warn().Err(err).Int64("installation_id", inst.InstallationID).Msg("failed to record github app installation status")
	}
}
