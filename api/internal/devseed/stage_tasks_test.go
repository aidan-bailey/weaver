package devseed

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/service"
)

type mockWorkItemStore struct {
	items       map[string][]model.WorkItem
	members     map[string][]model.ProjectMemberWithUser
	createCTXs  []uuid.UUID
	updatePaths map[int][]string
	listErr     error
	createErr   error
	updateErr   error
}

func newMockWorkItemStore() *mockWorkItemStore {
	return &mockWorkItemStore{
		items:       make(map[string][]model.WorkItem),
		updatePaths: make(map[int][]string),
	}
}

var taskWorkflowTransitions = map[string]map[string]bool{
	"backlog":     {"open": true, "in_progress": true, "cancelled": true},
	"open":        {"in_progress": true, "backlog": true, "cancelled": true},
	"in_progress": {"in_review": true, "backlog": true, "cancelled": true},
	"in_review":   {"done": true, "in_progress": true},
	"done":        {"backlog": true},
}

func (m *mockWorkItemStore) Create(ctx context.Context, info *model.AuthInfo, projectKey string, input service.CreateWorkItemInput) (*model.WorkItem, error) {
	m.createCTXs = append(m.createCTXs, model.NamespaceIDFromContext(ctx))
	if m.createErr != nil {
		return nil, m.createErr
	}
	if input.AssigneeID != nil && m.members != nil {
		role := ""
		for _, member := range m.members[projectKey] {
			if member.UserID == *input.AssigneeID {
				role = member.Role
				break
			}
		}
		if role == "" || role == model.ProjectRoleViewer || role == model.ProjectRoleCustomer {
			return nil, model.ErrValidation
		}
	}
	num := len(m.items[projectKey]) + 1
	var repos []model.WorkItemRepoSummary
	for _, id := range input.RepositoryIDs {
		repos = append(repos, model.WorkItemRepoSummary{ID: id})
	}
	item := model.WorkItem{
		ID:           uuid.New(),
		ItemNumber:   num,
		DisplayID:    projectKey,
		Type:         input.Type,
		Title:        input.Title,
		Description:  input.Description,
		Status:       "backlog",
		Priority:     input.Priority,
		AssigneeID:   input.AssigneeID,
		ReporterID:   info.UserID,
		Labels:       input.Labels,
		Repositories: repos,
	}
	m.items[projectKey] = append(m.items[projectKey], item)
	return &item, nil
}

func (m *mockWorkItemStore) List(_ context.Context, _ *model.AuthInfo, projectKey string, _ *model.WorkItemFilter) (*model.WorkItemList, error) {
	if m.listErr != nil {
		return nil, m.listErr
	}
	list := m.items[projectKey]
	return &model.WorkItemList{
		Items: append([]model.WorkItem(nil), list...),
		Total: len(list),
	}, nil
}

func (m *mockWorkItemStore) Update(_ context.Context, _ *model.AuthInfo, projectKey string, itemNumber int, input service.UpdateWorkItemInput) (*model.WorkItem, error) {
	if m.updateErr != nil {
		return nil, m.updateErr
	}
	list := m.items[projectKey]
	for i := range list {
		if list[i].ItemNumber == itemNumber {
			if input.Status != nil {
				if !taskWorkflowTransitions[list[i].Status][*input.Status] {
					return nil, model.ErrInvalidTransition
				}
				list[i].Status = *input.Status
				m.updatePaths[itemNumber] = append(m.updatePaths[itemNumber], *input.Status)
			}
			m.items[projectKey] = list
			return &list[i], nil
		}
	}
	return nil, model.ErrNotFound
}

func TestTasksStage_CreatesAndTransitionsItemsWithRepos(t *testing.T) {
	ns := model.Namespace{ID: uuid.New(), Slug: "acme"}
	repoID := uuid.New()
	proj := model.Project{ID: uuid.New(), Name: "Core", Key: "CORE", NamespaceID: &ns.ID}
	actor := testActor()

	projStore := newMockProjectStore()
	projStore.members[proj.Key] = []model.ProjectMemberWithUser{{
		ProjectMember: model.ProjectMember{ID: uuid.New(), ProjectID: proj.ID, UserID: actor.UserID, Role: model.ProjectRoleOwner},
		Email:         actor.Email,
	}}
	itemStore := newMockWorkItemStore()
	stage := NewTasksStage(newMockNamespaceStore(ns), projStore, newMockSourceRepoStore(), itemStore)
	if stage.Name() != "tasks" {
		t.Fatalf("unexpected stage name %q", stage.Name())
	}

	opts := DefaultOptions()
	opts.TasksPerProject = 8
	state := &State{
		Options: opts,
		Rand:    newTestRNG(42),
		Actor:   actor,
		Projects: []SeededProject{{
			Namespace: ns,
			Project:   proj,
			RepoIDs:   []uuid.UUID{repoID},
		}},
		ReposByNamespace: make(map[uuid.UUID][]model.SourceRepo),
	}

	if err := stage.Run(context.Background(), state); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(state.WorkItems) != 8 {
		t.Fatalf("expected 8 work items created, got %d", len(state.WorkItems))
	}
	for i, nsID := range itemStore.createCTXs {
		if nsID != ns.ID {
			t.Fatalf("Create call %d had namespace ID %s, want %s", i, nsID, ns.ID)
		}
	}

	statuses := make(map[string]int)
	var linkedRepos, assignedCount int
	for _, it := range state.WorkItems {
		statuses[it.Status]++
		if len(it.Repositories) > 0 {
			linkedRepos++
		}
		if it.AssigneeID != nil && *it.AssigneeID == actor.UserID {
			assignedCount++
		}
	}
	if statuses["backlog"] == 0 || statuses["open"] == 0 || statuses["in_progress"] == 0 || statuses["done"] == 0 {
		t.Fatalf("expected distribution across backlog/open/in_progress/done, got %v", statuses)
	}
	if linkedRepos == 0 {
		t.Fatal("expected at least one work item linked to a project repo")
	}
	for _, it := range state.WorkItems {
		if len(it.Labels) == 0 {
			t.Fatalf("item %d has no labels", it.ItemNumber)
		}
		for _, name := range it.Labels {
			if !slices.Contains(workItemLabelPool, name) {
				t.Fatalf("item %d label %q is not in the seeded pool", it.ItemNumber, name)
			}
		}
	}
	if assignedCount == 0 {
		t.Fatal("expected at least one work item assigned to actor")
	}
}

func TestTasksStage_IdempotentTopUp(t *testing.T) {
	ns := model.Namespace{ID: uuid.New(), Slug: "acme"}
	proj := model.Project{ID: uuid.New(), Name: "Core", Key: "CORE", NamespaceID: &ns.ID}

	itemStore := newMockWorkItemStore()
	for range 3 {
		itemStore.items["CORE"] = append(itemStore.items["CORE"], model.WorkItem{ID: uuid.New()})
	}

	stage := NewTasksStage(newMockNamespaceStore(ns), newMockProjectStore(), newMockSourceRepoStore(), itemStore)
	opts := DefaultOptions()
	opts.TasksPerProject = 8
	state := &State{
		Options:          opts,
		Rand:             newTestRNG(42),
		Actor:            testActor(),
		Projects:         []SeededProject{{Namespace: ns, Project: proj}},
		ReposByNamespace: make(map[uuid.UUID][]model.SourceRepo),
	}

	if err := stage.Run(context.Background(), state); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(state.WorkItems) != 5 {
		t.Fatalf("expected 5 topped-up items (8-3), got %d", len(state.WorkItems))
	}

	// Second run when already at target creates 0 new items.
	state.WorkItems = nil
	if err := stage.Run(context.Background(), state); err != nil {
		t.Fatalf("unexpected error on second run: %v", err)
	}
	if len(state.WorkItems) != 0 {
		t.Fatalf("expected 0 items created on idempotent re-run, got %d", len(state.WorkItems))
	}
}

func TestTasksStage_StandaloneFallback(t *testing.T) {
	ns := model.Namespace{ID: uuid.New(), Slug: "nova", IsDefault: false}
	proj := model.Project{ID: uuid.New(), Name: "Nova Core", Key: "NOVA", NamespaceID: &ns.ID}
	repo := model.SourceRepo{ID: uuid.New(), NamespaceID: ns.ID, Name: "Nova API"}

	nsStore := newMockNamespaceStore(ns)
	projStore := newMockProjectStore()
	projStore.byNamespace[ns.ID] = []model.Project{proj}
	repoStore := newMockSourceRepoStore()
	repoStore.byProject[proj.Key] = []model.SourceRepo{repo}
	itemStore := newMockWorkItemStore()

	stage := NewTasksStage(nsStore, projStore, repoStore, itemStore)
	opts := DefaultOptions()
	opts.TasksPerProject = 4
	state := &State{
		Options:          opts,
		Rand:             newTestRNG(42),
		Actor:            testActor(),
		ReposByNamespace: make(map[uuid.UUID][]model.SourceRepo),
	}

	if err := stage.Run(context.Background(), state); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(state.WorkItems) != 4 {
		t.Fatalf("expected 4 items seeded via standalone fallback, got %d", len(state.WorkItems))
	}

	// Error when no projects exist anywhere.
	emptyProjStore := newMockProjectStore()
	errStage := NewTasksStage(nsStore, emptyProjStore, repoStore, newMockWorkItemStore())
	emptyState := &State{
		Options:          opts,
		Rand:             newTestRNG(42),
		Actor:            testActor(),
		ReposByNamespace: make(map[uuid.UUID][]model.SourceRepo),
	}
	if err := errStage.Run(context.Background(), emptyState); err == nil {
		t.Fatal("expected error when no projects exist in standalone tasks run")
	}
}

func TestTasksStage_ZeroCount(t *testing.T) {
	itemStore := newMockWorkItemStore()
	stage := NewTasksStage(newMockNamespaceStore(), newMockProjectStore(), newMockSourceRepoStore(), itemStore)

	opts := DefaultOptions()
	opts.TasksPerProject = 0
	state := &State{
		Options:          opts,
		Rand:             newTestRNG(42),
		Actor:            testActor(),
		ReposByNamespace: make(map[uuid.UUID][]model.SourceRepo),
	}

	if err := stage.Run(context.Background(), state); err != nil {
		t.Fatalf("unexpected error for zero count: %v", err)
	}
	if len(itemStore.createCTXs) != 0 {
		t.Fatalf("expected no creates for zero count")
	}
}

func TestTasksStage_ErrorWrapping(t *testing.T) {
	ns := model.Namespace{ID: uuid.New(), Slug: "acme"}
	proj := model.Project{ID: uuid.New(), Key: "CORE", NamespaceID: &ns.ID}
	state := &State{
		Options:          DefaultOptions(),
		Rand:             newTestRNG(42),
		Actor:            testActor(),
		Projects:         []SeededProject{{Namespace: ns, Project: proj}},
		ReposByNamespace: make(map[uuid.UUID][]model.SourceRepo),
	}

	listBoom := errors.New("list items failed")
	s1 := NewTasksStage(newMockNamespaceStore(ns), newMockProjectStore(), newMockSourceRepoStore(), &mockWorkItemStore{listErr: listBoom})
	if err := s1.Run(context.Background(), state); !errors.Is(err, listBoom) {
		t.Fatalf("expected wrapped listBoom, got %v", err)
	}
}

func TestTasksStage_PreExistingProjectNonMemberActor(t *testing.T) {
	ns := model.Namespace{ID: uuid.New(), Slug: "acme"}
	proj := model.Project{ID: uuid.New(), Name: "User Owned", Key: "USER", NamespaceID: &ns.ID}
	otherOwnerID := uuid.New()

	projStore := newMockProjectStore()
	projStore.byNamespace[ns.ID] = []model.Project{proj}
	projStore.members[proj.Key] = []model.ProjectMemberWithUser{
		{
			ProjectMember: model.ProjectMember{
				ID:        uuid.New(),
				ProjectID: proj.ID,
				UserID:    otherOwnerID,
				Role:      model.ProjectRoleOwner,
			},
			Email: "owner@weaver.local",
		},
	}

	itemStore := newMockWorkItemStore()
	itemStore.members = projStore.members

	stage := NewTasksStage(newMockNamespaceStore(ns), projStore, newMockSourceRepoStore(), itemStore)
	opts := DefaultOptions()
	opts.TasksPerProject = 4
	state := &State{
		Options:          opts,
		Rand:             newTestRNG(42),
		Actor:            testActor(), // admin not a member of proj
		Projects:         []SeededProject{{Namespace: ns, Project: proj}},
		ReposByNamespace: make(map[uuid.UUID][]model.SourceRepo),
	}

	if err := stage.Run(context.Background(), state); err != nil {
		t.Fatalf("expected non-member admin actor to seed without validation error, got %v", err)
	}
	if len(state.WorkItems) != 4 {
		t.Fatalf("expected 4 items created, got %d", len(state.WorkItems))
	}
	if state.WorkItems[0].AssigneeID == nil || *state.WorkItems[0].AssigneeID != otherOwnerID {
		t.Fatalf("expected assignee fallback to project owner %s, got %v", otherOwnerID, state.WorkItems[0].AssigneeID)
	}
}
