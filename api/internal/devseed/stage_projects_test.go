package devseed

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

type mockProjectStore struct {
	byNamespace map[uuid.UUID][]model.Project
	members     map[string][]model.ProjectMemberWithUser
	createCTXs  []uuid.UUID
	createCalls int
	listErr     error
	createErr   error
	membersErr  error
}

func newMockProjectStore() *mockProjectStore {
	return &mockProjectStore{
		byNamespace: make(map[uuid.UUID][]model.Project),
		members:     make(map[string][]model.ProjectMemberWithUser),
	}
}

func (m *mockProjectStore) Create(ctx context.Context, info *model.AuthInfo, name, key string, description *string, defaultWorkflowID *uuid.UUID) (*model.Project, error) {
	m.createCalls++
	nsID := model.NamespaceIDFromContext(ctx)
	m.createCTXs = append(m.createCTXs, nsID)
	if m.createErr != nil {
		return nil, m.createErr
	}
	for _, existing := range m.byNamespace[nsID] {
		if existing.Key == key {
			return nil, model.ErrAlreadyExists
		}
	}
	var nsPtr *uuid.UUID
	if nsID != uuid.Nil {
		nsPtr = &nsID
	}
	p := model.Project{
		ID:                uuid.New(),
		Name:              name,
		Key:               key,
		Description:       description,
		NamespaceID:       nsPtr,
		DefaultWorkflowID: defaultWorkflowID,
	}
	m.byNamespace[nsID] = append(m.byNamespace[nsID], p)
	if info != nil {
		m.members[key] = append(m.members[key], model.ProjectMemberWithUser{
			ProjectMember: model.ProjectMember{
				ID:        uuid.New(),
				ProjectID: p.ID,
				UserID:    info.UserID,
				Role:      model.ProjectRoleOwner,
			},
			Email: info.Email,
		})
	}
	return &p, nil
}

func (m *mockProjectStore) ListMembers(_ context.Context, _ *model.AuthInfo, projectKey string) ([]model.ProjectMemberWithUser, int, error) {
	if m.membersErr != nil {
		return nil, 0, m.membersErr
	}
	list := m.members[projectKey]
	return append([]model.ProjectMemberWithUser(nil), list...), len(list), nil
}

func (m *mockProjectStore) List(ctx context.Context, _ *model.AuthInfo) ([]model.Project, error) {
	if m.listErr != nil {
		return nil, m.listErr
	}
	nsID := model.NamespaceIDFromContext(ctx)
	if nsID == uuid.Nil {
		var all []model.Project
		for _, list := range m.byNamespace {
			all = append(all, list...)
		}
		return all, nil
	}
	return append([]model.Project(nil), m.byNamespace[nsID]...), nil
}

type nsAwareRepoStore struct {
	*mockSourceRepoStore
	assignNSIDs []uuid.UUID
}

func (s *nsAwareRepoStore) AssignProjectRepo(ctx context.Context, info *model.AuthInfo, projectKey string, repoID uuid.UUID) (*model.SourceRepo, bool, error) {
	s.assignNSIDs = append(s.assignNSIDs, model.NamespaceIDFromContext(ctx))
	return s.mockSourceRepoStore.AssignProjectRepo(ctx, info, projectKey, repoID)
}

func TestProjectsStage_CreatesProjectsInNamespaceContextAndAssignsRepos(t *testing.T) {
	ns := model.Namespace{ID: uuid.New(), Slug: "acme", DisplayName: "Acme"}
	repo1 := model.SourceRepo{ID: uuid.New(), NamespaceID: ns.ID, Name: "Core API"}
	repo2 := model.SourceRepo{ID: uuid.New(), NamespaceID: ns.ID, Name: "Web App"}
	repo3 := model.SourceRepo{ID: uuid.New(), NamespaceID: ns.ID, Name: "Docs"}

	projStore := newMockProjectStore()
	repoStore := &nsAwareRepoStore{mockSourceRepoStore: newMockSourceRepoStore()}
	repoStore.byNamespace[ns.Slug] = []model.SourceRepo{repo1, repo2, repo3}

	stage := NewProjectsStage(newMockNamespaceStore(ns), projStore, repoStore)
	if stage.Name() != "projects" {
		t.Fatalf("unexpected stage name %q", stage.Name())
	}

	opts := DefaultOptions()
	opts.ProjectsPerNamespace = 2
	state := &State{
		Options:    opts,
		Rand:       newTestRNG(42),
		Actor:      testActor(),
		Namespaces: []model.Namespace{ns},
		ReposByNamespace: map[uuid.UUID][]model.SourceRepo{
			ns.ID: {repo1, repo2, repo3},
		},
	}

	if err := stage.Run(context.Background(), state); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(state.Projects) != 2 {
		t.Fatalf("expected 2 seeded projects, got %d", len(state.Projects))
	}
	for i, nsID := range projStore.createCTXs {
		if nsID != ns.ID {
			t.Fatalf("Create call %d had namespace ID %s, want %s", i, nsID, ns.ID)
		}
	}
	if len(repoStore.assignNSIDs) == 0 {
		t.Fatal("expected AssignProjectRepo to be called")
	}
	for i, nsID := range repoStore.assignNSIDs {
		if nsID != ns.ID {
			t.Fatalf("AssignProjectRepo call %d had namespace ID %s, want %s", i, nsID, ns.ID)
		}
	}
	for _, sp := range state.Projects {
		if len(sp.RepoIDs) != 2 {
			t.Fatalf("expected up to 2 assigned repos per project, got %d", len(sp.RepoIDs))
		}
	}
}

func TestProjectsStage_IdempotentReuse(t *testing.T) {
	ns := model.Namespace{ID: uuid.New(), Slug: "acme"}
	repo := model.SourceRepo{ID: uuid.New(), NamespaceID: ns.ID, Name: "Core API"}
	existing1 := model.Project{ID: uuid.New(), Name: "Existing One", Key: "EX1", NamespaceID: &ns.ID}
	existing2 := model.Project{ID: uuid.New(), Name: "Existing Two", Key: "EX2", NamespaceID: &ns.ID}

	projStore := newMockProjectStore()
	projStore.byNamespace[ns.ID] = []model.Project{existing1, existing2}
	repoStore := newMockSourceRepoStore()
	repoStore.byNamespace[ns.Slug] = []model.SourceRepo{repo}

	stage := NewProjectsStage(newMockNamespaceStore(ns), projStore, repoStore)
	opts := DefaultOptions()
	opts.ProjectsPerNamespace = 2
	state := &State{
		Options:    opts,
		Rand:       newTestRNG(42),
		Actor:      testActor(),
		Namespaces: []model.Namespace{ns},
		ReposByNamespace: map[uuid.UUID][]model.SourceRepo{
			ns.ID: {repo},
		},
	}

	if err := stage.Run(context.Background(), state); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if projStore.createCalls != 0 {
		t.Fatalf("expected 0 Create calls when projects already exist, got %d", projStore.createCalls)
	}
	if len(state.Projects) != 2 {
		t.Fatalf("expected 2 projects in state, got %d", len(state.Projects))
	}
	if len(state.Projects[0].RepoIDs) != 1 || state.Projects[0].RepoIDs[0] != repo.ID {
		t.Fatalf("expected repo assigned to reused project, got %+v", state.Projects[0].RepoIDs)
	}
}

func TestProjectsStage_StandaloneFallback(t *testing.T) {
	ns := model.Namespace{ID: uuid.New(), Slug: "nova", IsDefault: false}
	repo := model.SourceRepo{ID: uuid.New(), NamespaceID: ns.ID, Name: "Nova API"}

	nsStore := newMockNamespaceStore(ns)
	projStore := newMockProjectStore()
	repoStore := newMockSourceRepoStore()
	repoStore.byNamespace[ns.Slug] = []model.SourceRepo{repo}

	stage := NewProjectsStage(nsStore, projStore, repoStore)
	opts := DefaultOptions()
	opts.ProjectsPerNamespace = 1
	state := &State{
		Options:          opts,
		Rand:             newTestRNG(42),
		Actor:            testActor(),
		ReposByNamespace: make(map[uuid.UUID][]model.SourceRepo),
	}

	if err := stage.Run(context.Background(), state); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(state.Projects) != 1 || state.Projects[0].Namespace.ID != ns.ID {
		t.Fatalf("expected 1 project seeded in nova, got %+v", state.Projects)
	}
	if len(state.Projects[0].RepoIDs) != 1 || state.Projects[0].RepoIDs[0] != repo.ID {
		t.Fatalf("expected repo loaded via ListNamespaceRepos and assigned, got %+v", state.Projects[0].RepoIDs)
	}
}

func TestProjectsStage_ZeroCount(t *testing.T) {
	projStore := newMockProjectStore()
	stage := NewProjectsStage(newMockNamespaceStore(), projStore, newMockSourceRepoStore())

	opts := DefaultOptions()
	opts.ProjectsPerNamespace = 0
	state := &State{
		Options:          opts,
		Rand:             newTestRNG(42),
		Actor:            testActor(),
		ReposByNamespace: make(map[uuid.UUID][]model.SourceRepo),
	}

	if err := stage.Run(context.Background(), state); err != nil {
		t.Fatalf("unexpected error for zero count: %v", err)
	}
	if projStore.createCalls != 0 {
		t.Fatalf("expected no Create calls for zero count")
	}
}

func TestProjectsStage_ErrorWrapping(t *testing.T) {
	ns := model.Namespace{ID: uuid.New(), Slug: "acme"}
	state := &State{
		Options:          DefaultOptions(),
		Rand:             newTestRNG(42),
		Actor:            testActor(),
		Namespaces:       []model.Namespace{ns},
		ReposByNamespace: make(map[uuid.UUID][]model.SourceRepo),
	}

	listBoom := errors.New("list projects failed")
	stage1 := NewProjectsStage(newMockNamespaceStore(ns), &mockProjectStore{listErr: listBoom}, newMockSourceRepoStore())
	if err := stage1.Run(context.Background(), state); !errors.Is(err, listBoom) {
		t.Fatalf("expected wrapped listBoom, got %v", err)
	}
}
