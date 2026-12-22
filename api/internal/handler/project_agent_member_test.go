package handler

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/service"
)

// An agent user is a project member and nothing more.

// agentProjectFakes is a project with a person as its owner, and an agent user
// who is not yet a member of it.
type agentProjectFakes struct {
	svc      *service.ProjectService
	projects *mockProjectRepo
	members  *mockProjectMemberRepo
	users    *mockUserRepo
	invites  *mockProjectInviteRepo
	project  *model.Project
	owner    *model.AuthInfo
	agent    *model.User
}

func newAgentProjectFakes(t *testing.T) *agentProjectFakes {
	t.Helper()
	f := &agentProjectFakes{
		projects: newMockProjectRepo(),
		members:  newMockProjectMemberRepo(),
		users:    newMockUserRepo(),
		invites:  newMockProjectInviteRepo(),
	}
	f.svc = service.NewProjectService(f.projects, f.members, f.users, newMockWorkflowRepo(), newMockTypeWorkflowRepo(),
		newMockSystemSettingRepo(), f.invites, noopInboxRepo{}, noopWatcherRepo{}, noopUserSettingRepo{})

	owner := &model.User{ID: uuid.New(), Email: "owner@test.com", DisplayName: "Owner", Kind: model.UserKindPerson, IsActive: true}
	f.agent = &model.User{ID: uuid.New(), Email: model.AgentUserEmail(uuid.New()), DisplayName: "Agent", Kind: model.UserKindAgent, IsActive: true}
	for _, u := range []*model.User{owner, f.agent} {
		if err := f.users.Create(context.Background(), u); err != nil {
			t.Fatalf("creating user: %v", err)
		}
	}
	f.owner = &model.AuthInfo{UserID: owner.ID, GlobalRole: model.RoleUser, Kind: model.UserKindPerson}

	f.project = &model.Project{ID: uuid.New(), Key: "TEST", Name: "Test"}
	if err := f.projects.Create(context.Background(), f.project); err != nil {
		t.Fatalf("creating project: %v", err)
	}
	f.addMember(t, owner.ID, model.ProjectRoleOwner)
	return f
}

func (f *agentProjectFakes) addMember(t *testing.T, userID uuid.UUID, role string) {
	t.Helper()
	err := f.members.Add(context.Background(), &model.ProjectMember{ID: uuid.New(), ProjectID: f.project.ID, UserID: userID, Role: role})
	if err != nil {
		t.Fatalf("adding member: %v", err)
	}
}

// agentAuth is the caller an agent user's credential would make.
func agentAuth(userID uuid.UUID) *model.AuthInfo {
	return &model.AuthInfo{UserID: userID, GlobalRole: model.RoleUser, Kind: model.UserKindAgent}
}

// serveAs sends one request from caller to a chi router that mounts h at pattern.
func serveAs(caller *model.AuthInfo, h http.HandlerFunc, method, pattern, path, body string) *httptest.ResponseRecorder {
	r := chi.NewRouter()
	r.Method(method, pattern, h)
	req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
	req = req.WithContext(model.ContextWithAuthInfo(req.Context(), caller))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func assertAgentRefusal(t *testing.T, w *httptest.ResponseRecorder, key string) {
	t.Helper()
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status %d: %s, want 400", w.Code, w.Body.String())
	}
	if got := errorKeyOf(t, w); got != key {
		t.Errorf("error_key %q, want %q (body %s)", got, key, w.Body.String())
	}
}

func TestProjectHandler_AddMember_AgentAsAdminRefused(t *testing.T) {
	f := newAgentProjectFakes(t)

	w := serveAs(f.owner, NewProjectHandler(f.svc, "").AddMember, http.MethodPost,
		"/projects/{projectKey}/members", "/projects/TEST/members",
		`{"user_id":"`+f.agent.ID.String()+`","role":"admin"}`)

	assertAgentRefusal(t, w, "agent_role_member_only")
	if _, ok := f.members.members[pmKey(f.project.ID, f.agent.ID)]; ok {
		t.Error("the agent was added to the project")
	}
}

func TestProjectHandler_AddMember_AgentAsMember(t *testing.T) {
	f := newAgentProjectFakes(t)

	w := serveAs(f.owner, NewProjectHandler(f.svc, "").AddMember, http.MethodPost,
		"/projects/{projectKey}/members", "/projects/TEST/members",
		`{"user_id":"`+f.agent.ID.String()+`","role":"member"}`)

	if w.Code != http.StatusCreated {
		t.Fatalf("status %d: %s, want 201", w.Code, w.Body.String())
	}
	m, ok := f.members.members[pmKey(f.project.ID, f.agent.ID)]
	if !ok || m.Role != model.ProjectRoleMember {
		t.Errorf("membership %+v, want the agent as member", m)
	}
}

func TestProjectHandler_UpdateMemberRole_AgentToAdminRefused(t *testing.T) {
	f := newAgentProjectFakes(t)
	f.addMember(t, f.agent.ID, model.ProjectRoleMember)

	w := serveAs(f.owner, NewProjectHandler(f.svc, "").UpdateMemberRole, http.MethodPatch,
		"/projects/{projectKey}/members/{userId}", "/projects/TEST/members/"+f.agent.ID.String(),
		`{"role":"admin"}`)

	assertAgentRefusal(t, w, "agent_role_member_only")
	if role := f.members.members[pmKey(f.project.ID, f.agent.ID)].Role; role != model.ProjectRoleMember {
		t.Errorf("role %q, want it unchanged", role)
	}
}

func TestProjectHandler_Create_AgentRefused(t *testing.T) {
	f := newAgentProjectFakes(t)

	w := serveAs(agentAuth(f.agent.ID), NewProjectHandler(f.svc, "").Create, http.MethodPost,
		"/projects", "/projects", `{"name":"Mine","key":"MINE"}`)

	assertAgentRefusal(t, w, "agent_user_not_allowed")
	if len(f.projects.projects) != 1 || len(f.members.members) != 1 {
		t.Errorf("%d projects and %d members, want nothing written", len(f.projects.projects), len(f.members.members))
	}
}

// addAgentMember puts an agent user in users and makes it a member of the project.
func addAgentMember(t *testing.T, users *mockAdminUserRepo, members *mockProjectMemberRepo, projectID uuid.UUID) *model.User {
	t.Helper()
	agent := addTestAgentUser(users, true)
	err := members.Add(context.Background(), &model.ProjectMember{
		ID: uuid.New(), ProjectID: projectID, UserID: agent.ID, Role: model.ProjectRoleMember,
	})
	if err != nil {
		t.Fatalf("adding agent member: %v", err)
	}
	return agent
}
