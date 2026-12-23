package service

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

// UserReader loads a user by id (*repository.UserRepository). A service that
// puts a user somewhere by id reads the user to refuse an agent.
type UserReader interface {
	GetByID(ctx context.Context, id uuid.UUID) (*model.User, error)
}

// An agent user is a project member and nothing more: it has no other project
// role, joins no namespace, accepts no invite, and creates no project or
// namespace. It can't be put on a team, on call, on an escalation level, on an
// item's watchers or as a queue's default assignee, nor, yet, assigned an item.
var (
	errAgentRoleMemberOnly = model.NewKeyedError(model.ErrValidation, "agent_role_member_only",
		"An agent can only be a member.", nil)
	errAgentUserNotAllowed = model.NewKeyedError(model.ErrValidation, "agent_user_not_allowed",
		"An agent can't be used here.", nil)
	errAgentNotAssignable = model.NewKeyedError(model.ErrValidation, "agent_not_assignable",
		"Items can't be assigned to agents yet.", nil)
)

// agentProjectRole refuses giving u a project role it can't hold.
func agentProjectRole(u *model.User, role string) error {
	if u.IsAgent() && role != model.ProjectRoleMember {
		return errAgentRoleMemberOnly
	}
	return nil
}

// agentNotAllowed refuses an agent user as the target of a change.
func agentNotAllowed(u *model.User) error {
	if u.IsAgent() {
		return errAgentUserNotAllowed
	}
	return nil
}

// agentNotAssignable refuses an agent user as an item's assignee.
func agentNotAssignable(u *model.User) error {
	if u.IsAgent() {
		return errAgentNotAssignable
	}
	return nil
}

// refuseByID reads the user id names and applies rule to it. An id that names
// no user passes, for the caller to answer as it does any unknown user. A read
// that fails is returned, so nothing is written for a user that may be an
// agent.
func refuseByID(ctx context.Context, users UserReader, id uuid.UUID, rule func(*model.User) error) error {
	u, err := users.GetByID(ctx, id)
	if errors.Is(err, model.ErrNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("reading user %s: %w", id, err)
	}
	return rule(u)
}

// agentCallerNotAllowed refuses an agent user as the caller.
func agentCallerNotAllowed(info *model.AuthInfo) error {
	if info.IsAgent() {
		return errAgentUserNotAllowed
	}
	return nil
}
