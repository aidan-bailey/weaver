package service

import "github.com/aidan-bailey/weaver/internal/model"

// An agent user is a project member and nothing more: it has no other project
// role, joins no namespace, accepts no invite, and creates no project or
// namespace.
var (
	errAgentRoleMemberOnly = model.NewKeyedError(model.ErrValidation, "agent_role_member_only",
		"An agent can only be a member.", nil)
	errAgentUserNotAllowed = model.NewKeyedError(model.ErrValidation, "agent_user_not_allowed",
		"An agent can't be used here.", nil)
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

// agentCallerNotAllowed refuses an agent user as the caller.
func agentCallerNotAllowed(info *model.AuthInfo) error {
	if info.IsAgent() {
		return errAgentUserNotAllowed
	}
	return nil
}
