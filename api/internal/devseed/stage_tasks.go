package devseed

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/service"
)

// WorkItemStore provides work item creation, listing, and status transition operations.
type WorkItemStore interface {
	Create(ctx context.Context, info *model.AuthInfo, projectKey string, input service.CreateWorkItemInput) (*model.WorkItem, error)
	List(ctx context.Context, info *model.AuthInfo, projectKey string, filter *model.WorkItemFilter) (*model.WorkItemList, error)
	Update(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, input service.UpdateWorkItemInput) (*model.WorkItem, error)
}

var taskTransitionPaths = map[string][]string{
	"open":        {"open"},
	"in_progress": {"in_progress"},
	"done":        {"in_progress", "in_review", "done"},
}

// TasksStage seeds work items into each target project and advances a subset across workflow statuses.
type TasksStage struct {
	namespaces NamespaceStore
	projects   ProjectStore
	repos      SourceRepoStore
	items      WorkItemStore
}

// NewTasksStage creates a TasksStage with the given stores.
func NewTasksStage(namespaces NamespaceStore, projects ProjectStore, repos SourceRepoStore, items WorkItemStore) *TasksStage {
	return &TasksStage{
		namespaces: namespaces,
		projects:   projects,
		repos:      repos,
		items:      items,
	}
}

// Name returns the stage identifier.
func (s *TasksStage) Name() string { return "tasks" }

// Run idempotently tops up each target project to TasksPerProject work items.
func (s *TasksStage) Run(ctx context.Context, state *State) error {
	target := state.Options.TasksPerProject
	if target == 0 {
		return nil
	}

	projects, err := s.resolveProjects(ctx, state)
	if err != nil {
		return err
	}

	for _, sp := range projects {
		nsCtx := model.ContextWithNamespaceID(ctx, sp.Namespace.ID)
		existing, err := s.items.List(nsCtx, state.Actor, sp.Project.Key, &model.WorkItemFilter{Limit: 1})
		if err != nil {
			return fmt.Errorf("listing work items for project %q: %w", sp.Project.Key, err)
		}

		assigneeID, err := s.resolveAssignee(nsCtx, state.Actor, sp.Project.Key)
		if err != nil {
			return err
		}

		for i := existing.Total; i < target; i++ {
			spec := PickWorkItemSpec(state.Rand, sp.Project.Key, i)
			desc := spec.Description
			// No Labels: an item's labels are label records now, and a name
			// that is not one is refused. spec.Labels is not applied until the
			// seed creates its own label pool.
			input := service.CreateWorkItemInput{
				Type:        spec.Type,
				Title:       spec.Title,
				Description: &desc,
				Priority:    spec.Priority,
				Visibility:  model.VisibilityInternal,
			}
			if i%2 == 0 && assigneeID != nil {
				id := *assigneeID
				input.AssigneeID = &id
			}
			if len(sp.RepoIDs) > 0 && i%2 == 0 {
				input.RepositoryIDs = []uuid.UUID{sp.RepoIDs[i%len(sp.RepoIDs)]}
			}

			created, err := s.items.Create(nsCtx, state.Actor, sp.Project.Key, input)
			if err != nil {
				return fmt.Errorf("creating work item in project %q: %w", sp.Project.Key, err)
			}

			item := created
			if item.Status != spec.TargetStatus {
				for _, nextStatus := range taskTransitionPaths[spec.TargetStatus] {
					status := nextStatus
					updated, err := s.items.Update(nsCtx, state.Actor, sp.Project.Key, item.ItemNumber, service.UpdateWorkItemInput{
						Status: &status,
					})
					if err != nil {
						return fmt.Errorf("transitioning %s-%d to %q: %w", sp.Project.Key, item.ItemNumber, nextStatus, err)
					}
					item = updated
				}
			}
			state.WorkItems = append(state.WorkItems, *item)
		}
	}

	return nil
}

func (s *TasksStage) resolveProjects(ctx context.Context, state *State) ([]SeededProject, error) {
	if len(state.Projects) > 0 {
		return state.Projects, nil
	}

	namespaces := state.Namespaces
	if len(namespaces) == 0 {
		var err error
		namespaces, err = resolveTargetNamespaces(ctx, s.namespaces, state.Actor)
		if err != nil {
			return nil, err
		}
	}

	var projects []SeededProject
	for _, ns := range namespaces {
		nsCtx := model.ContextWithNamespaceID(ctx, ns.ID)
		nsProjects, err := s.projects.List(nsCtx, state.Actor)
		if err != nil {
			return nil, fmt.Errorf("listing projects for namespace %q: %w", ns.Slug, err)
		}
		for _, proj := range nsProjects {
			var repoIDs []uuid.UUID
			if s.repos != nil {
				assigned, err := s.repos.ListProjectRepos(nsCtx, state.Actor, proj.Key)
				if err != nil {
					return nil, fmt.Errorf("listing repositories for project %q: %w", proj.Key, err)
				}
				for _, r := range assigned {
					repoIDs = append(repoIDs, r.ID)
				}
			}
			projects = append(projects, SeededProject{
				Namespace: ns,
				Project:   proj,
				RepoIDs:   repoIDs,
			})
		}
	}
	if len(projects) == 0 {
		return nil, errors.New("no projects found to seed tasks; run the projects stage first")
	}
	return projects, nil
}

func (s *TasksStage) resolveAssignee(ctx context.Context, actor *model.AuthInfo, projectKey string) (*uuid.UUID, error) {
	if s.projects == nil {
		return nil, nil
	}
	members, _, err := s.projects.ListMembers(ctx, actor, projectKey)
	if err != nil {
		return nil, fmt.Errorf("listing members for project %q: %w", projectKey, err)
	}
	var fallback *uuid.UUID
	for _, m := range members {
		switch m.Role {
		case model.ProjectRoleOwner, model.ProjectRoleAdmin, model.ProjectRoleMember:
			if m.UserID == actor.UserID {
				id := m.UserID
				return &id, nil
			}
			if fallback == nil {
				id := m.UserID
				fallback = &id
			}
		}
	}
	return fallback, nil
}
