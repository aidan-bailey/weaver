package service

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/vcs/gitmirror"
)

// GitKeys validates a user API key (*AuthService).
type GitKeys interface {
	ValidateAPIKey(ctx context.Context, key string) (*model.AuthInfo, error)
}

// GitMirror is the hosted copy of a repository as the git routes see it
// (*gitmirror.Server).
type GitMirror interface {
	Exists(repoID uuid.UUID) bool
	CheckLayout(repoID uuid.UUID) (bool, error)
	Writable(repoID uuid.UUID) bool
	Serve(ctx context.Context, req gitmirror.ServeRequest) error
}

// GitDeps are the collaborators of GitService. A nil Mirror means MIRROR_DIR
// is unset and Weaver hosts nothing.
type GitDeps struct {
	Keys             GitKeys
	Repos            RepoCodeRepos
	NamespaceMembers RepoCodeNamespaceMembers
	ProjectAccess    RepoWriteProjectAccess
	Mirrors          RepoCodeMirrors
	Mirror           GitMirror // a nil interface when MIRROR_DIR is unset
}

// GitError is an answer for a git client: plain text, never JSON.
type GitError struct {
	Status    int
	Message   string
	Challenge bool // send WWW-Authenticate: Basic realm="Weaver"
	BadKey    bool // a credential was presented and failed (the rate limiter counts it)
}

func (e *GitError) Error() string { return e.Message }

func gitErr(status int, msg string) *GitError {
	return &GitError{Status: status, Message: msg}
}

// errGitAuth is the one answer to every 401. It never says why: a header, a
// key or a decoded credential must not reach a message or a log line.
func errGitAuth(badKey bool) *GitError {
	return &GitError{Status: http.StatusUnauthorized, Message: "authentication required", Challenge: true, BadKey: badKey}
}

// GitService decides who may clone and push a repository over HTTP and
// whether Weaver's copy is ready. The mirror's server runs git; the handler
// speaks HTTP.
type GitService struct {
	keys    GitKeys
	repos   RepoCodeRepos
	members RepoCodeNamespaceMembers
	access  RepoWriteProjectAccess
	mirrors RepoCodeMirrors
	mirror  GitMirror
}

// NewGitService creates a GitService.
func NewGitService(d GitDeps) *GitService {
	return &GitService{
		keys:    d.Keys,
		repos:   d.Repos,
		members: d.NamespaceMembers,
		access:  d.ProjectAccess,
		mirrors: d.Mirrors,
		mirror:  d.Mirror,
	}
}

// Authenticate turns an Authorization header into the caller. It takes a user
// API key (wvk_) as the password of Basic auth, with any username, or as a
// Bearer token. A missing header, or a Basic one that holds no credential
// (not base64, no colon), is a 401 that does not count against the caller: no
// key was guessed. A credential that is not a valid key is a 401 with BadKey.
// A key lookup that failed is a 503 without either, since the key may be
// good. System keys and JWTs are not accepted.
func (s *GitService) Authenticate(ctx context.Context, authorization string) (*model.AuthInfo, error) {
	if strings.TrimSpace(authorization) == "" {
		return nil, errGitAuth(false)
	}
	scheme, value, _ := strings.Cut(strings.TrimSpace(authorization), " ")
	value = strings.TrimSpace(value)

	var key string
	switch {
	case strings.EqualFold(scheme, "Basic"):
		raw, err := base64.StdEncoding.DecodeString(value)
		if err != nil {
			return nil, errGitAuth(false)
		}
		_, password, ok := strings.Cut(string(raw), ":")
		if !ok {
			return nil, errGitAuth(false)
		}
		key = password
	case strings.EqualFold(scheme, "Bearer"):
		key = value
	default:
		return nil, errGitAuth(true)
	}

	if !strings.HasPrefix(key, "wvk_") {
		// Empty, a system key (wvks_), a JWT or anything else.
		return nil, errGitAuth(true)
	}
	info, err := s.keys.ValidateAPIKey(ctx, key)
	switch {
	case err == nil:
		return info, nil
	case errors.Is(err, model.ErrUnauthorized):
		// The key stays out of the log.
		log.Ctx(ctx).Debug().Err(err).Msg("git: API key rejected")
		return nil, errGitAuth(true)
	default:
		// The cause stays out of the answer; the key out of both.
		ev := log.Ctx(ctx).Error()
		if errors.Is(err, context.Canceled) {
			ev = log.Ctx(ctx).Debug() // the client went away: nothing failed
		}
		ev.Err(err).Msg("git: checking an API key failed")
		return nil, gitErr(http.StatusServiceUnavailable, "Weaver could not check the API key, try again")
	}
}

// Open checks that the caller may clone (push false) or push (push true) the
// repository with ID repoID, and that Weaver's copy is ready for it. The ID
// alone identifies the repository: the name in a clone URL is not checked, so
// renaming a repository breaks no checkout. An agent user's key may clone
// what its memberships let it read, and may not push. It returns a
// *GitError for every answer a git client should read; any other error is a
// failure of a dependency.
func (s *GitService) Open(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID, push bool) error {
	_, canWrite, err := resolveRepoWriteAccess(ctx, s.repos, s.members, s.access, info, repoID)
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return gitErr(http.StatusNotFound, "repository not found")
		}
		return fmt.Errorf("checking repository access: %w", err)
	}
	if push {
		// Before the key's and the write-access answers, so an agent is told
		// the same whatever they would have said.
		if info.IsAgent() {
			return gitErr(http.StatusForbidden, "an agent's key can't push to Weaver yet")
		}
		if !info.HasPermission(http.MethodPost) {
			return gitErr(http.StatusForbidden, "this API key is read-only")
		}
		if !canWrite {
			return gitErr(http.StatusForbidden, "you can read this repository but not push to it")
		}
	}
	if s.mirror == nil {
		return gitErr(http.StatusServiceUnavailable, "repository hosting is not available")
	}
	statuses, err := s.mirrors.Statuses(ctx, []uuid.UUID{repoID})
	if err != nil {
		return fmt.Errorf("loading mirror status: %w", err)
	}
	st, ok := statuses[repoID]
	if !ok || st.Status == model.MirrorStatusNone || st.Status == "" {
		return gitErr(http.StatusConflict, "this repository is not used by any project, so Weaver holds no copy of it")
	}
	if st.LastSyncedAt == nil || !s.mirror.Exists(repoID) {
		return gitErr(http.StatusConflict, "Weaver's copy is not ready yet")
	}
	if push {
		converted, err := s.mirror.CheckLayout(repoID)
		switch {
		case errors.Is(err, gitmirror.ErrUnknownLayout):
			// A newer Weaver may have written it; the sync fails on it
			// rather than converting, so it never becomes ready by itself.
			return gitErr(http.StatusConflict, "Weaver's copy is in a layout this version of Weaver does not know, so it cannot take pushes")
		case err != nil:
			return fmt.Errorf("checking the copy's layout: %w", err)
		case !converted:
			return gitErr(http.StatusConflict, "Weaver's copy is not ready for pushes yet; it converts at its next sync")
		}
		if !s.mirror.Writable(repoID) {
			return gitErr(http.StatusServiceUnavailable, "the API's mirror mount is read-only")
		}
	}
	return nil
}

// Serve runs the request's git service on the copy. A busy server is a 503
// GitError; any other error from the mirror passes through wrapped.
func (s *GitService) Serve(ctx context.Context, req gitmirror.ServeRequest) error {
	if s.mirror == nil {
		return gitErr(http.StatusServiceUnavailable, "repository hosting is not available")
	}
	err := s.mirror.Serve(ctx, req)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, gitmirror.ErrServeBusy):
		return gitErr(http.StatusServiceUnavailable, "Weaver's copy is busy, try again")
	default:
		return fmt.Errorf("serving git %s: %w", req.Service, err)
	}
}
