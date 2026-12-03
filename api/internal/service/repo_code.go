package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/vcs/gitmirror"
)

// RepoCodeRepos loads source repositories; it reports model.ErrNotFound for a
// missing or deleted one.
type RepoCodeRepos interface {
	GetByID(ctx context.Context, id uuid.UUID) (*model.SourceRepo, error)
}

// RepoCodeNamespaceMembers looks up a user's membership of a namespace.
type RepoCodeNamespaceMembers interface {
	GetByNamespaceAndUser(ctx context.Context, namespaceID, userID uuid.UUID) (*model.NamespaceMember, error)
}

// RepoCodeProjectAccess reports whether a user reaches a repository through a
// project (see ProjectSourceRepoRepository.UserHasProjectAccess).
type RepoCodeProjectAccess interface {
	UserHasProjectAccess(ctx context.Context, userID, repoID uuid.UUID) (bool, error)
}

// RepoCodeMirrors reports the mirror status of repositories.
type RepoCodeMirrors interface {
	Statuses(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]model.SourceRepoMirror, error)
}

// RepoCodeReader reads a repository's bare git mirror (gitmirror.Reader).
type RepoCodeReader interface {
	Exists(repoID uuid.UUID) bool
	Refs(ctx context.Context, repoID uuid.UUID) (model.CodeRefList, error)
	Resolve(ctx context.Context, repoID uuid.UUID, ref string) (model.CodeRef, error)
	Tree(ctx context.Context, repoID uuid.UUID, commit, path string, recursive bool) (model.CodeTree, error)
	File(ctx context.Context, repoID uuid.UUID, commit, path string, rng model.CodeFileRange) (model.CodeFile, error)
	Search(ctx context.Context, repoID uuid.UUID, commit, query string, opts model.CodeSearchOptions) (model.CodeSearchResult, error)
}

// RepoCodeDeps are the collaborators of RepoCodeService. A nil Reader means
// mirroring is off.
type RepoCodeDeps struct {
	Repos            RepoCodeRepos
	NamespaceMembers RepoCodeNamespaceMembers
	ProjectAccess    RepoCodeProjectAccess
	Mirrors          RepoCodeMirrors
	Reader           RepoCodeReader
}

// RepoCodeService lets a caller read code in a repository's mirror. It
// decides who may read and whether the mirror is ready; the reader does the
// reading.
type RepoCodeService struct {
	repos   RepoCodeRepos
	members RepoCodeNamespaceMembers
	access  RepoCodeProjectAccess
	mirrors RepoCodeMirrors
	reader  RepoCodeReader
}

// NewRepoCodeService creates a RepoCodeService.
func NewRepoCodeService(d RepoCodeDeps) *RepoCodeService {
	return &RepoCodeService{
		repos:   d.Repos,
		members: d.NamespaceMembers,
		access:  d.ProjectAccess,
		mirrors: d.Mirrors,
		reader:  d.Reader,
	}
}

// RepoCodeBranches is a repository's branches and tags as of the last mirror
// sync. Truncated is set when the mirror has more refs than were listed.
type RepoCodeBranches struct {
	DefaultBranch string
	Branches      []model.CodeBranch
	Tags          []model.CodeBranch
	Truncated     bool
	SyncedAt      *time.Time
}

// RepoCodeAt says what a code read was served from: the ref's resolved name,
// its commit and when the mirror last synced successfully.
type RepoCodeAt struct {
	Ref, Commit string
	SyncedAt    *time.Time
}

// Branches lists the branches and tags of a repository's mirror and its default
// branch.
func (s *RepoCodeService) Branches(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID) (*RepoCodeBranches, error) {
	syncedAt, err := s.ready(ctx, info, repoID)
	if err != nil {
		return nil, err
	}
	refs, err := s.reader.Refs(ctx, repoID)
	if err != nil {
		return nil, mapRepoCodeError(fmt.Errorf("listing mirror refs: %w", err))
	}
	return &RepoCodeBranches{
		DefaultBranch: refs.DefaultBranch,
		Branches:      refs.Branches,
		Tags:          refs.Tags,
		Truncated:     refs.Truncated,
		SyncedAt:      syncedAt,
	}, nil
}

// Tree lists a directory of the repository at ref ("" is the default branch).
func (s *RepoCodeService) Tree(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID, ref, path string, recursive bool) (*RepoCodeAt, *model.CodeTree, error) {
	at, err := s.at(ctx, info, repoID, ref)
	if err != nil {
		return nil, nil, err
	}
	tree, err := s.reader.Tree(ctx, repoID, at.Commit, path, recursive)
	if err != nil {
		return nil, nil, mapRepoCodeError(fmt.Errorf("reading mirror tree: %w", err))
	}
	return at, &tree, nil
}

// File reads a file of the repository at ref ("" is the default branch).
func (s *RepoCodeService) File(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID, ref, path string, rng model.CodeFileRange) (*RepoCodeAt, *model.CodeFile, error) {
	if rng.StartLine < 0 || rng.EndLine < 0 || (rng.StartLine > 0 && rng.EndLine > 0 && rng.EndLine < rng.StartLine) {
		// Checked after access so a caller without it learns nothing.
		if _, err := s.visibleRepo(ctx, info, repoID); err != nil {
			return nil, nil, err
		}
		return nil, nil, model.NewKeyedError(model.ErrValidation, "invalid_line_range", "invalid line range", nil)
	}
	at, err := s.at(ctx, info, repoID, ref)
	if err != nil {
		return nil, nil, err
	}
	file, err := s.reader.File(ctx, repoID, at.Commit, path, rng)
	if err != nil {
		return nil, nil, mapRepoCodeError(fmt.Errorf("reading mirror file: %w", err))
	}
	return at, &file, nil
}

// Search greps the repository at ref ("" is the default branch).
func (s *RepoCodeService) Search(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID, ref, query string, opts model.CodeSearchOptions) (*RepoCodeAt, *model.CodeSearchResult, error) {
	at, err := s.at(ctx, info, repoID, ref)
	if err != nil {
		return nil, nil, err
	}
	res, err := s.reader.Search(ctx, repoID, at.Commit, query, opts)
	if err != nil {
		return nil, nil, mapRepoCodeError(fmt.Errorf("searching mirror: %w", err))
	}
	return at, &res, nil
}

// at checks access and readiness, then resolves ref to the commit every read
// uses, so a branch moving mid-request cannot split one response across two
// commits.
func (s *RepoCodeService) at(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID, ref string) (*RepoCodeAt, error) {
	syncedAt, err := s.ready(ctx, info, repoID)
	if err != nil {
		return nil, err
	}
	resolved, err := s.reader.Resolve(ctx, repoID, ref)
	if err != nil {
		return nil, mapRepoCodeError(fmt.Errorf("resolving ref: %w", err))
	}
	return &RepoCodeAt{Ref: resolved.Name, Commit: resolved.Commit, SyncedAt: syncedAt}, nil
}

// visibleRepo loads the repository and checks the caller may read it. A
// caller without access, a system key and a deleted repository all get
// model.ErrNotFound, so IDs reveal nothing.
func (s *RepoCodeService) visibleRepo(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID) (*model.SourceRepo, error) {
	repo, err := s.repos.GetByID(ctx, repoID)
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			// Bare, so no text tells a missing repository from a forbidden one.
			return nil, model.ErrNotFound
		}
		return nil, fmt.Errorf("loading source repository: %w", err)
	}
	if info.GlobalRole == model.RoleAdmin {
		return repo, nil
	}
	if info.IsSystemKey() {
		return nil, model.ErrNotFound
	}
	_, err = s.members.GetByNamespaceAndUser(ctx, repo.NamespaceID, info.UserID)
	if err == nil {
		return repo, nil
	}
	if !errors.Is(err, model.ErrNotFound) {
		return nil, fmt.Errorf("checking namespace membership: %w", err)
	}
	ok, err := s.access.UserHasProjectAccess(ctx, info.UserID, repoID)
	if err != nil {
		return nil, fmt.Errorf("checking project access: %w", err)
	}
	if !ok {
		return nil, model.ErrNotFound
	}
	return repo, nil
}

// ready checks access, then that the mirror can be read, and returns when it
// last synced. A mirror whose latest sync failed is still served from its last
// good sync.
func (s *RepoCodeService) ready(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID) (*time.Time, error) {
	if _, err := s.visibleRepo(ctx, info, repoID); err != nil {
		return nil, err
	}
	if s.reader == nil {
		return nil, model.NewKeyedError(model.ErrUnavailable, "mirror_unavailable", "repository mirroring is not available", nil)
	}
	statuses, err := s.mirrors.Statuses(ctx, []uuid.UUID{repoID})
	if err != nil {
		return nil, fmt.Errorf("loading mirror status: %w", err)
	}
	st, ok := statuses[repoID]
	if !ok || st.Status == model.MirrorStatusNone || st.Status == "" {
		return nil, model.NewKeyedError(model.ErrConflict, "repo_not_mirrored", "repository is not mirrored", nil)
	}
	if st.LastSyncedAt == nil || !s.reader.Exists(repoID) {
		return nil, errMirrorNotReady()
	}
	return st.LastSyncedAt, nil
}

func errMirrorNotReady() error {
	return model.NewKeyedError(model.ErrConflict, "mirror_not_ready", "the repository mirror is not ready yet", nil)
}

// mapRepoCodeError turns a reader sentinel into a keyed error. Anything else
// passes through for the handler to log as a 500.
func mapRepoCodeError(err error) error {
	switch {
	case errors.Is(err, gitmirror.ErrRefNotFound):
		return model.NewKeyedError(model.ErrNotFound, "ref_not_found", "branch or tag not found", nil)
	case errors.Is(err, gitmirror.ErrPathNotFound):
		return model.NewKeyedError(model.ErrNotFound, "path_not_found", "path not found in this ref", nil)
	case errors.Is(err, gitmirror.ErrInvalidRef):
		return model.NewKeyedError(model.ErrValidation, "invalid_ref", "invalid ref", nil)
	case errors.Is(err, gitmirror.ErrInvalidPath):
		return model.NewKeyedError(model.ErrValidation, "invalid_path", "invalid path", nil)
	case errors.Is(err, gitmirror.ErrInvalidQuery):
		msg := "invalid search query"
		if why := gitmirror.QueryReason(err); why != "" {
			msg += ": " + why
		}
		return model.NewKeyedError(model.ErrValidation, "invalid_query", msg, nil)
	case errors.Is(err, gitmirror.ErrFileTooLarge):
		return model.NewKeyedError(model.ErrValidation, "file_too_large", "file is too large to read", nil)
	case errors.Is(err, gitmirror.ErrBusy), errors.Is(err, gitmirror.ErrTimeout):
		return model.NewKeyedError(model.ErrUnavailable, "mirror_busy", "the repository mirror is busy, try again", nil)
	case errors.Is(err, gitmirror.ErrMirrorMissing):
		// The mirror vanished after the readiness check.
		return errMirrorNotReady()
	}
	return err
}
