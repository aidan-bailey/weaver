package devseed

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/service"
	"github.com/aidan-bailey/weaver/internal/vcs"
)

// SourceRepoStore provides namespace repository catalog and project assignment operations.
type SourceRepoStore interface {
	ListNamespaceRepos(ctx context.Context, info *model.AuthInfo, slug string, includeArchived bool) ([]model.SourceRepo, error)
	CreateNamespaceRepo(ctx context.Context, info *model.AuthInfo, slug string, input service.CreateSourceRepoInput) (*model.SourceRepo, error)
	AssignProjectRepo(ctx context.Context, info *model.AuthInfo, projectKey string, repoID uuid.UUID) (*model.SourceRepo, bool, error)
	ListProjectRepos(ctx context.Context, info *model.AuthInfo, projectKey string) ([]model.SourceRepo, error)
}

// RepositoriesStage seeds generic source repositories into each target namespace.
type RepositoriesStage struct {
	namespaces NamespaceStore
	repos      SourceRepoStore
}

// NewRepositoriesStage creates a RepositoriesStage with the given stores.
func NewRepositoriesStage(namespaces NamespaceStore, repos SourceRepoStore) *RepositoriesStage {
	return &RepositoriesStage{
		namespaces: namespaces,
		repos:      repos,
	}
}

// Name returns the stage identifier.
func (s *RepositoriesStage) Name() string { return "repositories" }

// Run idempotently ensures each target namespace has at least ReposPerNamespace repositories.
func (s *RepositoriesStage) Run(ctx context.Context, state *State) error {
	target := state.Options.ReposPerNamespace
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
		existing, err := s.repos.ListNamespaceRepos(ctx, state.Actor, ns.Slug, true)
		if err != nil {
			return fmt.Errorf("listing repositories for namespace %q: %w", ns.Slug, err)
		}

		byURL := make(map[string]bool, len(existing))
		nsRepos := make([]model.SourceRepo, 0, max(target, len(existing)))
		for _, r := range existing {
			byURL[canonicalRepoURL(r.URL)] = true
			if r.Archived == nil || !*r.Archived {
				nsRepos = append(nsRepos, r)
			}
		}

		if len(nsRepos) < target {
			specs := PickRepoSpecs(state.Rand, ns.Slug, target+len(existing))
			for _, spec := range specs {
				if len(nsRepos) >= target {
					break
				}
				key := canonicalRepoURL(spec.URL)
				if byURL[key] {
					continue
				}
				name := spec.Name
				created, err := s.repos.CreateNamespaceRepo(ctx, state.Actor, ns.Slug, service.CreateSourceRepoInput{
					URL:  spec.URL,
					Name: &name,
				})
				if err != nil {
					if errors.Is(err, model.ErrAlreadyExists) {
						byURL[key] = true
						continue
					}
					return fmt.Errorf("creating repository %q in namespace %q: %w", spec.URL, ns.Slug, err)
				}
				byURL[canonicalRepoURL(created.URL)] = true
				nsRepos = append(nsRepos, *created)
			}
		}

		state.ReposByNamespace[ns.ID] = nsRepos
	}

	return nil
}

func canonicalRepoURL(raw string) string {
	if norm, _, err := vcs.Normalize(raw); err == nil {
		return strings.ToLower(norm)
	}
	return strings.ToLower(strings.TrimSuffix(strings.TrimSpace(raw), ".git"))
}
