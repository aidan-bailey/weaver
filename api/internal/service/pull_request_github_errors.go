package service

import (
	"errors"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/vcs"
	vcsgithub "github.com/aidan-bailey/weaver/internal/vcs/github"
)

// githubCallError maps an error from PullRequestGitHub to the keyed error a
// handler returns. GitHub's message (already cut and scrubbed by the client)
// travels as the detail param where the key has one. A credential that could
// not be resolved sent nothing, so it is a 409 with its own key
// (repo_app_unavailable, or repo_auth_failed for a token that no longer
// decrypts, which wraps vcs.ErrAuth). unconfirmedKey names the 503 for an
// outcome nobody knows: a timeout, a network error, a 5xx, or any error the
// client does not classify. Its message leaves the cause out, so the caller
// logs err.
func githubCallError(err error, unconfirmedKey string) error {
	detail := func() map[string]string {
		return map[string]string{"detail": vcsgithub.PullMessage(err)}
	}
	switch {
	case errors.Is(err, vcs.ErrPullNotMergeable):
		return model.NewKeyedError(model.ErrConflict, "pull_request_not_mergeable",
			"GitHub will not merge this pull request", detail())
	case errors.Is(err, vcs.ErrPullHeadMoved):
		return pullRequestHeadMoved()
	case errors.Is(err, vcs.ErrPullsForbidden):
		return model.NewKeyedError(model.ErrConflict, "pull_request_github_forbidden",
			"the repository's credential cannot write pull requests on GitHub", detail())
	case errors.Is(err, vcs.ErrPullRefused):
		return model.NewKeyedError(model.ErrConflict, "pull_request_github_refused",
			"GitHub refused the change", detail())
	case errors.Is(err, vcs.ErrNoToken):
		return sendRefusal(model.ErrConflict, model.SendErrNoCredential)
	case errors.Is(err, vcs.ErrInstallationGone), errors.Is(err, vcs.ErrInstallationSuspended), errors.Is(err, vcs.ErrAppAuth):
		// The App's installation token could not be had: nothing was sent.
		return model.NewKeyedError(model.ErrConflict, model.SourceRepoErrAppUnavailable,
			"the repository's GitHub App installation is unavailable", nil)
	case errors.Is(err, vcs.ErrAuth):
		return model.NewKeyedError(model.ErrConflict, model.SourceRepoErrAuthFailed,
			"GitHub refused the repository's credential", nil)
	case errors.Is(err, vcs.ErrNotFound):
		return model.NewKeyedError(model.ErrConflict, model.SourceRepoErrNotFound,
			"GitHub does not find the repository or the pull request", nil)
	case errors.Is(err, vcs.ErrRateLimited):
		return model.NewKeyedError(model.ErrUnavailable, model.SourceRepoErrRateLimited,
			"GitHub's rate limit was reached", nil)
	default:
		msg, ok := githubUnconfirmedMessages[unconfirmedKey]
		if !ok {
			msg = "GitHub did not answer"
		}
		return model.NewKeyedError(model.ErrUnavailable, unconfirmedKey, msg, nil)
	}
}

// githubWriteError is githubCallError for a PATCH of a pull request: the
// unconfirmed 503 says GitHub did not confirm the change, not that nothing
// was changed, since a timeout leaves it unknown whether GitHub took it.
func githubWriteError(err error) error {
	keyed := githubCallError(err, keyGitHubUnconfirmed)
	if key, _ := model.ErrorKey(keyed); key == keyGitHubUnconfirmed {
		return model.NewKeyedError(model.ErrUnavailable, keyGitHubUnconfirmed,
			"GitHub did not confirm the change, so whether it was made is unknown", nil)
	}
	return keyed
}

// githubUnconfirmedMessages are the English messages of the unconfirmed keys.
var githubUnconfirmedMessages = map[string]string{
	keyGitHubUnconfirmed: "GitHub did not answer; nothing was changed",
	keyMergeUnconfirmed:  "GitHub did not answer, so whether the merge went through is unknown",
}
