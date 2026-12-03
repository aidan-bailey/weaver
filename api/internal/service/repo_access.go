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
