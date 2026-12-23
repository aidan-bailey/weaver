package handler

import (
	"context"
	"net/http"
	"testing"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/service"
)

// An agent user accepts no invite, of a project or of a namespace.

func acceptInviteAsAgent(t *testing.T, f *agentProjectFakes, namespaces *service.NamespaceService, invite *model.Invite) {
	t.Helper()
	invite.ID, invite.Code, invite.Role = uuid.New(), "code", model.ProjectRoleMember
	if err := f.invites.Create(context.Background(), invite); err != nil {
		t.Fatalf("creating invite: %v", err)
	}

	w := serveAs(agentAuth(f.agent.ID), NewInviteHandler(f.svc, namespaces).AcceptInvite, http.MethodPost,
		"/invites/{code}/accept", "/invites/code/accept", "")

	assertAgentRefusal(t, w, "agent_user_not_allowed")
	if invite.UseCount != 0 {
		t.Errorf("use count %d, want the invite unused", invite.UseCount)
	}
}

func TestInviteHandler_AcceptProjectInvite_AgentRefused(t *testing.T) {
	f := newAgentProjectFakes(t)

	acceptInviteAsAgent(t, f, nil, &model.Invite{ProjectID: &f.project.ID})

	if len(f.members.members) != 1 {
		t.Errorf("%d project members, want only the owner", len(f.members.members))
	}
}

func TestInviteHandler_AcceptNamespaceInvite_AgentRefused(t *testing.T) {
	f := newAgentProjectFakes(t)
	ns := newAgentNamespaceFakes(f.users, f.invites)

	acceptInviteAsAgent(t, f, ns.svc, &model.Invite{NamespaceID: &ns.namespace.ID})

	if len(ns.members.writes) != 0 {
		t.Errorf("namespace membership writes %v, want none", ns.members.writes)
	}
}
