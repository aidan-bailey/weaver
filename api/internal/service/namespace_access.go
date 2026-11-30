package service

import (
	"context"
	"errors"
	"fmt"

	"github.com/aidan-bailey/weaver/internal/model"
)

// resolveNamespace resolves slug and checks the caller is a namespace member
// holding one of roles (any role when none are given). System admins pass.
func resolveNamespace(ctx context.Context, namespaces SourceRepoNamespaceLookup, members SourceRepoNamespaceMembers,
	info *model.AuthInfo, slug string, roles ...string) (*model.Namespace, error) {
	ns, err := namespaces.GetBySlug(ctx, slug)
	if err != nil {
		return nil, fmt.Errorf("resolving namespace: %w", err)
	}
	if info.GlobalRole == model.RoleAdmin {
		return ns, nil
	}
	member, err := members.GetByNamespaceAndUser(ctx, ns.ID, info.UserID)
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return nil, model.ErrNotFound
		}
		return nil, fmt.Errorf("checking namespace membership: %w", err)
	}
	if !hasRole(member.Role, roles) {
		return nil, model.ErrForbidden
	}
	return ns, nil
}
