package devseed

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

// ProjectStore provides project creation, listing, and member lookup operations.
type ProjectStore interface {
	Create(ctx context.Context, info *model.AuthInfo, name, key string, description *string, defaultWorkflowID *uuid.UUID) (*model.Project, error)
	List(ctx context.Context, info *model.AuthInfo) ([]model.Project, error)
	ListMembers(ctx context.Context, info *model.AuthInfo, projectKey string) ([]model.ProjectMemberWithUser, int, error)
}

// ProjectsStage seeds projects per namespace and assigns namespace repositories to them.
type ProjectsStage struct {
	namespaces NamespaceStore
	projects   ProjectStore
	repos      SourceRepoStore
}

// NewProjectsStage creates a ProjectsStage with the given stores.
func NewProjectsStage(namespaces NamespaceStore, projects ProjectStore, repos SourceRepoStore) *ProjectsStage {
	return &ProjectsStage{
		namespaces: namespaces,
		projects:   projects,
		repos:      repos,
	}
}

// Name returns the stage identifier.
func (s *ProjectsStage) Name() string { return "projects" }

// Run idempotently creates projects in each target namespace and assigns up to two repositories per project.
func (s *ProjectsStage) Run(ctx context.Context, state *State) error {
	target := state.Options.ProjectsPerNamespace
	if target == 0 {
		return nil
	}

	namespaces := state.Namespaces
	if len(namespaces) == 0 {
		var err error
		namespaces, err = resolveTargetNamespaces(ctx, s.namespaces, state.Actor)
		if err != nil {
			return err
		}
	}
	if len(namespaces) == 0 {
		return nil
	}

	for _, ns := range namespaces {
		nsCtx := model.ContextWithNamespaceID(ctx, ns.ID)

		existing, err := s.projects.List(nsCtx, state.Actor)
		if err != nil {
			return fmt.Errorf("listing projects in namespace %q: %w", ns.Slug, err)
		}

		usedKeys := make(map[string]bool, len(existing))
		nsProjects := make([]model.Project, 0, max(target, len(existing)))
		for _, p := range existing {
			usedKeys[p.Key] = true
			nsProjects = append(nsProjects, p)
		}

		if len(nsProjects) < target {
			specs := PickProjectSpecs(state.Rand, ns.Slug, target-len(nsProjects), usedKeys)
			for _, spec := range specs {
				desc := spec.Description
				created, err := s.projects.Create(nsCtx, state.Actor, spec.Name, spec.Key, &desc, nil)
				if err != nil {
					return fmt.Errorf("creating project %q in namespace %q: %w", spec.Key, ns.Slug, err)
				}
				nsProjects = append(nsProjects, *created)
			}
		}

		nsRepos, ok := state.ReposByNamespace[ns.ID]
		if !ok && s.repos != nil {
			loaded, err := s.repos.ListNamespaceRepos(ctx, state.Actor, ns.Slug, false)
			if err != nil {
				return fmt.Errorf("listing repositories for namespace %q: %w", ns.Slug, err)
			}
			nsRepos = loaded
			state.ReposByNamespace[ns.ID] = loaded
		}

		for _, proj := range nsProjects {
			var assignedIDs []uuid.UUID
			limit := min(2, len(nsRepos))
			for i := range limit {
				if _, _, err := s.repos.AssignProjectRepo(nsCtx, state.Actor, proj.Key, nsRepos[i].ID); err != nil {
					return fmt.Errorf("assigning repo %s to project %q: %w", nsRepos[i].ID, proj.Key, err)
				}
				assignedIDs = append(assignedIDs, nsRepos[i].ID)
			}
			state.Projects = append(state.Projects, SeededProject{
				Namespace: ns,
				Project:   proj,
				RepoIDs:   assignedIDs,
			})
		}
	}

	return nil
}
