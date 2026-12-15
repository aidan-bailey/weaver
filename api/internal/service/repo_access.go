package service

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

// repoReach says how a caller reaches a source repository.
type repoReach int

const (
	reachAdmin     repoReach = iota + 1 // a system admin
	reachNamespace                      // a member of the repository's namespace
	reachProject                        // a non-customer member of a project it is assigned to
)

// resolveRepoAccess loads the repository and checks the caller may read it:
// a system admin, a member of its namespace, or a member in any role but
// customer of a project it is assigned to. A caller without access, a system
// key and a deleted repository all get a bare model.ErrNotFound, so IDs
// reveal nothing. The reach tells callers with stricter rules (memory writes)
// which arm let the caller in.
func resolveRepoAccess(ctx context.Context, repos RepoCodeRepos, members RepoCodeNamespaceMembers, access RepoCodeProjectAccess, info *model.AuthInfo, repoID uuid.UUID) (*model.SourceRepo, repoReach, error) {
	repo, err := repos.GetByID(ctx, repoID)
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			// Bare, so no text tells a missing repository from a forbidden one.
			return nil, 0, model.ErrNotFound
		}
		return nil, 0, fmt.Errorf("loading source repository: %w", err)
	}
	if info.GlobalRole == model.RoleAdmin {
		return repo, reachAdmin, nil
	}
	if info.IsSystemKey() {
		return nil, 0, model.ErrNotFound
	}
	_, err = members.GetByNamespaceAndUser(ctx, repo.NamespaceID, info.UserID)
	if err == nil {
		return repo, reachNamespace, nil
	}
	if !errors.Is(err, model.ErrNotFound) {
		return nil, 0, fmt.Errorf("checking namespace membership: %w", err)
	}
	ok, err := access.UserHasProjectAccess(ctx, info.UserID, repoID)
	if err != nil {
		return nil, 0, fmt.Errorf("checking project access: %w", err)
	}
	if !ok {
		return nil, 0, model.ErrNotFound
	}
	return repo, reachProject, nil
}

// RepoWriteProjectAccess is RepoCodeProjectAccess plus the write check: it
// reports whether a user reaches a repository through a project, to read and
// to write (*repository.ProjectSourceRepoRepository).
type RepoWriteProjectAccess interface {
	UserHasProjectAccess(ctx context.Context, userID, repoID uuid.UUID) (bool, error)
	UserHasProjectWriteAccess(ctx context.Context, userID, repoID uuid.UUID) (bool, error)
}

// resolveRepoWriteAccess returns the repository when the caller may read it
// (see resolveRepoAccess), and whether they may also write it: a system admin,
// a namespace member, or a project owner, admin or member. A project viewer
// reads but does not write, and gets the repository, false and no error. It is
// the one rule behind who may change a repository's memories and who may push.
func resolveRepoWriteAccess(ctx context.Context, repos RepoCodeRepos, members RepoCodeNamespaceMembers, access RepoWriteProjectAccess, info *model.AuthInfo, repoID uuid.UUID) (*model.SourceRepo, bool, error) {
	repo, reach, err := resolveRepoAccess(ctx, repos, members, access, info, repoID)
	if err != nil {
		return nil, false, err
	}
	if reach != reachProject {
		return repo, true, nil
	}
	ok, err := access.UserHasProjectWriteAccess(ctx, info.UserID, repoID)
	if err != nil {
		return nil, false, fmt.Errorf("checking project write access: %w", err)
	}
	return repo, ok, nil
}
