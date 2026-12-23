package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/service"
)

// "none" is the server log's marker for entries without a namespace (the
// system log's namespace filter), so no namespace may take it as its slug.
func TestNamespaceHandler_Create_NoneSlugReserved(t *testing.T) {
	settings := newMockSystemSettingRepo()
	settings.settings[model.SettingNamespacesEnabled] = &model.SystemSetting{
		Key: model.SettingNamespacesEnabled, Value: []byte(`true`),
	}
	// The slug checks run before any namespace, member or user lookup, so
	// those repositories are left nil.
	svc := service.NewNamespaceService(nil, nil, nil, nil, nil, settings, nil, nil)
	r := chi.NewRouter()
	r.Post("/api/v1/namespaces", NewNamespaceHandler(svc, "").Create)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/namespaces",
		bytes.NewBufferString(`{"slug":"none","display_name":"None"}`))
	req = req.WithContext(model.ContextWithAuthInfo(req.Context(),
		&model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleAdmin}))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	var body struct {
		Error struct {
			Code     string `json:"code"`
			ErrorKey string `json:"error_key"`
		} `json:"error"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("body %q is not JSON: %v", w.Body.String(), err)
	}
	if w.Code != http.StatusBadRequest || body.Error.Code != CodeValidationError || body.Error.ErrorKey != "namespace_slug_reserved" {
		t.Errorf("POST slug none: %d %s, want 400 %s namespace_slug_reserved", w.Code, w.Body.String(), CodeValidationError)
	}
}

// agentNamespaces holds one namespace and records the ones created.
type agentNamespaces struct {
	service.NamespaceRepository
	namespace *model.Namespace
	created   []string
}

func (f *agentNamespaces) GetByID(_ context.Context, id uuid.UUID) (*model.Namespace, error) {
	if id != f.namespace.ID {
		return nil, model.ErrNotFound
	}
	return f.namespace, nil
}

func (f *agentNamespaces) GetBySlug(_ context.Context, slug string) (*model.Namespace, error) {
	if slug != f.namespace.Slug {
		return nil, model.ErrNotFound
	}
	return f.namespace, nil
}

func (f *agentNamespaces) Create(_ context.Context, ns *model.Namespace) error {
	f.created = append(f.created, ns.Slug)
	return nil
}

// agentNamespaceMembers records every membership write.
type agentNamespaceMembers struct {
	service.NamespaceMemberRepository
	roles  map[uuid.UUID]string
	writes []string
}

func (f *agentNamespaceMembers) GetByNamespaceAndUser(_ context.Context, namespaceID, userID uuid.UUID) (*model.NamespaceMember, error) {
	role, ok := f.roles[userID]
	if !ok {
		return nil, model.ErrNotFound
	}
	return &model.NamespaceMember{NamespaceID: namespaceID, UserID: userID, Role: role}, nil
}

func (f *agentNamespaceMembers) Add(_ context.Context, m *model.NamespaceMember) error {
	f.writes = append(f.writes, "add "+m.Role)
	return nil
}

func (f *agentNamespaceMembers) UpdateRole(_ context.Context, _, _ uuid.UUID, role string) error {
	f.writes = append(f.writes, "update "+role)
	return nil
}

func (f *agentNamespaceMembers) CountOwnedByUser(context.Context, uuid.UUID) (int, error) {
	return 0, nil
}

// agentNamespaceUsers reads the users of a mockUserRepo for the namespace service.
type agentNamespaceUsers struct{ *mockUserRepo }

func (agentNamespaceUsers) ListAll(context.Context) ([]model.User, error) { return nil, nil }

type agentNamespaceFakes struct {
	svc        *service.NamespaceService
	namespaces *agentNamespaces
	members    *agentNamespaceMembers
	namespace  *model.Namespace
}

func newAgentNamespaceFakes(users *mockUserRepo, invites service.InviteRepository) *agentNamespaceFakes {
	settings := newMockSystemSettingRepo()
	settings.settings[model.SettingNamespacesEnabled] = &model.SystemSetting{
		Key: model.SettingNamespacesEnabled, Value: []byte(`true`),
	}
	namespace := &model.Namespace{ID: uuid.New(), Slug: "team", DisplayName: "Team"}
	f := &agentNamespaceFakes{
		namespaces: &agentNamespaces{namespace: namespace},
		members:    &agentNamespaceMembers{roles: map[uuid.UUID]string{}},
		namespace:  namespace,
	}
	f.svc = service.NewNamespaceService(f.namespaces, f.members, nil, nil, agentNamespaceUsers{users},
		settings, noopUserSettingRepo{}, invites)
	return f
}

// agentNamespaceSetup is a namespace, an admin who manages it and an agent user.
func agentNamespaceSetup(t *testing.T) (*agentNamespaceFakes, *model.AuthInfo, *model.User) {
	t.Helper()
	users := newMockUserRepo()
	agent := &model.User{ID: uuid.New(), Email: model.AgentUserEmail(uuid.New()), Kind: model.UserKindAgent, IsActive: true}
	if err := users.Create(context.Background(), agent); err != nil {
		t.Fatalf("creating user: %v", err)
	}
	admin := &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleAdmin, Kind: model.UserKindPerson}
	return newAgentNamespaceFakes(users, nil), admin, agent
}

func TestNamespaceHandler_Create_AgentRefused(t *testing.T) {
	f, _, agent := agentNamespaceSetup(t)

	w := serveAs(agentAuth(agent.ID), NewNamespaceHandler(f.svc, "").Create, http.MethodPost,
		"/namespaces", "/namespaces", `{"slug":"mine","display_name":"Mine"}`)

	assertAgentRefusal(t, w, "agent_user_not_allowed")
	if len(f.namespaces.created) != 0 || len(f.members.writes) != 0 {
		t.Errorf("created %v, membership writes %v, want none", f.namespaces.created, f.members.writes)
	}
}

func TestNamespaceHandler_AddMember_AgentRefused(t *testing.T) {
	// Owner too: the refusal comes before the target's namespace limit is read.
	for _, role := range []string{model.NamespaceRoleMember, model.NamespaceRoleOwner} {
		t.Run(role, func(t *testing.T) {
			f, admin, agent := agentNamespaceSetup(t)

			w := serveAs(admin, NewNamespaceHandler(f.svc, "").AddMember, http.MethodPost,
				"/namespaces/{slug}/members", "/namespaces/team/members",
				`{"user_id":"`+agent.ID.String()+`","role":"`+role+`"}`)

			assertAgentRefusal(t, w, "agent_user_not_allowed")
			if len(f.members.writes) != 0 {
				t.Errorf("membership writes %v, want none", f.members.writes)
			}
		})
	}
}

func TestNamespaceHandler_UpdateMemberRole_AgentRefused(t *testing.T) {
	f, admin, agent := agentNamespaceSetup(t)
	f.members.roles[agent.ID] = model.NamespaceRoleMember

	w := serveAs(admin, NewNamespaceHandler(f.svc, "").UpdateMemberRole, http.MethodPut,
		"/namespaces/{slug}/members/{userId}", "/namespaces/team/members/"+agent.ID.String(),
		`{"role":"admin"}`)

	assertAgentRefusal(t, w, "agent_user_not_allowed")
	if len(f.members.writes) != 0 {
		t.Errorf("membership writes %v, want none", f.members.writes)
	}
}
