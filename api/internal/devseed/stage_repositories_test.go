package devseed

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/service"
	"github.com/aidan-bailey/weaver/internal/vcs"
)

type mockSourceRepoStore struct {
	byNamespace map[string][]model.SourceRepo
	byProject   map[string][]model.SourceRepo
	createCalls int
	listErr     error
	createErr   error
	assignErr   error
	listProjErr error
}

func newMockSourceRepoStore() *mockSourceRepoStore {
	return &mockSourceRepoStore{
		byNamespace: make(map[string][]model.SourceRepo),
		byProject:   make(map[string][]model.SourceRepo),
	}
}

func (m *mockSourceRepoStore) ListNamespaceRepos(_ context.Context, _ *model.AuthInfo, slug string, includeArchived bool) ([]model.SourceRepo, error) {
	if m.listErr != nil {
		return nil, m.listErr
	}
	var out []model.SourceRepo
	for _, r := range m.byNamespace[slug] {
		if !includeArchived && r.Archived != nil && *r.Archived {
			continue
		}
		out = append(out, r)
	}
	return out, nil
}

func (m *mockSourceRepoStore) CreateNamespaceRepo(_ context.Context, _ *model.AuthInfo, slug string, input service.CreateSourceRepoInput) (*model.SourceRepo, error) {
	m.createCalls++
	if m.createErr != nil {
		return nil, m.createErr
	}
	normalized, provider, err := vcs.Normalize(input.URL)
	if err != nil {
		return nil, err
	}
	for _, existing := range m.byNamespace[slug] {
		if strings.EqualFold(existing.URL, normalized) {
			return nil, model.ErrAlreadyExists
		}
	}
	name := vcs.DefaultName(normalized)
	if input.Name != nil {
		name = *input.Name
	}
	repo := model.SourceRepo{
		ID:         uuid.New(),
		Name:       name,
		URL:        normalized,
		Provider:   provider,
		SyncStatus: model.SourceRepoSyncUnsupported,
	}
	m.byNamespace[slug] = append(m.byNamespace[slug], repo)
	return &repo, nil
}

func (m *mockSourceRepoStore) AssignProjectRepo(_ context.Context, _ *model.AuthInfo, projectKey string, repoID uuid.UUID) (*model.SourceRepo, bool, error) {
	if m.assignErr != nil {
		return nil, false, m.assignErr
	}
	for _, existing := range m.byProject[projectKey] {
		if existing.ID == repoID {
			return &existing, false, nil
		}
	}
	for _, repos := range m.byNamespace {
		for _, r := range repos {
			if r.ID == repoID {
				m.byProject[projectKey] = append(m.byProject[projectKey], r)
				return &r, true, nil
			}
		}
	}
	return nil, false, model.ErrNotFound
}

func (m *mockSourceRepoStore) ListProjectRepos(_ context.Context, _ *model.AuthInfo, projectKey string) ([]model.SourceRepo, error) {
	if m.listProjErr != nil {
		return nil, m.listProjErr
	}
	return append([]model.SourceRepo(nil), m.byProject[projectKey]...), nil
}

func TestRepositoriesStage_CreatesReposAndIdempotent(t *testing.T) {
	ns := model.Namespace{ID: uuid.New(), Slug: "acme", DisplayName: "Acme"}
	specs := PickRepoSpecs(newTestRNG(42), "acme", 2)
	existingRepo := model.SourceRepo{
		ID:          uuid.New(),
		NamespaceID: ns.ID,
		Name:        specs[0].Name,
		URL:         specs[0].URL,
		Provider:    model.SourceRepoProviderGeneric,
		SyncStatus:  model.SourceRepoSyncUnsupported,
	}

	repoStore := newMockSourceRepoStore()
	repoStore.byNamespace["acme"] = []model.SourceRepo{existingRepo}

	stage := NewRepositoriesStage(newMockNamespaceStore(ns), repoStore)
	if stage.Name() != "repositories" {
		t.Fatalf("unexpected stage name %q", stage.Name())
	}

	opts := DefaultOptions()
	opts.ReposPerNamespace = 2
	state := &State{
		Options:          opts,
		Rand:             newTestRNG(42),
		Actor:            testActor(),
		Namespaces:       []model.Namespace{ns},
		ReposByNamespace: make(map[uuid.UUID][]model.SourceRepo),
	}

	if err := stage.Run(context.Background(), state); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if repoStore.createCalls != 1 {
		t.Fatalf("expected 1 create call (reusing existing), got %d", repoStore.createCalls)
	}
	if len(state.ReposByNamespace[ns.ID]) != 2 {
		t.Fatalf("expected 2 repos in state, got %d", len(state.ReposByNamespace[ns.ID]))
	}
	if state.ReposByNamespace[ns.ID][0].ID != existingRepo.ID {
		t.Fatalf("expected reused repo ID %s, got %s", existingRepo.ID, state.ReposByNamespace[ns.ID][0].ID)
	}
}

func TestRepositoriesStage_StandaloneFallback(t *testing.T) {
	defNS := model.Namespace{ID: uuid.New(), Slug: "default", IsDefault: true}
	customNS := model.Namespace{ID: uuid.New(), Slug: "nova", IsDefault: false}

	nsStore := newMockNamespaceStore(defNS, customNS)
	repoStore := newMockSourceRepoStore()
	stage := NewRepositoriesStage(nsStore, repoStore)

	opts := DefaultOptions()
	opts.ReposPerNamespace = 2
	state := &State{
		Options:          opts,
		Rand:             newTestRNG(42),
		Actor:            testActor(),
		ReposByNamespace: make(map[uuid.UUID][]model.SourceRepo),
	}

	if err := stage.Run(context.Background(), state); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(repoStore.byNamespace["default"]) != 0 {
		t.Fatalf("expected default namespace skipped when non-default exists")
	}
	if len(state.ReposByNamespace[customNS.ID]) != 2 {
		t.Fatalf("expected 2 repos seeded into nova, got %d", len(state.ReposByNamespace[customNS.ID]))
	}
}

func TestRepositoriesStage_ZeroCount(t *testing.T) {
	ns := model.Namespace{ID: uuid.New(), Slug: "acme"}
	repoStore := newMockSourceRepoStore()
	stage := NewRepositoriesStage(newMockNamespaceStore(ns), repoStore)

	opts := DefaultOptions()
	opts.ReposPerNamespace = 0
	state := &State{
		Options:          opts,
		Rand:             newTestRNG(42),
		Actor:            testActor(),
		Namespaces:       []model.Namespace{ns},
		ReposByNamespace: make(map[uuid.UUID][]model.SourceRepo),
	}

	if err := stage.Run(context.Background(), state); err != nil {
		t.Fatalf("unexpected error for zero count: %v", err)
	}
	if repoStore.createCalls != 0 {
		t.Fatalf("expected no repo creates for zero count")
	}
}

func TestRepositoriesStage_ErrorWrapping(t *testing.T) {
	ns := model.Namespace{ID: uuid.New(), Slug: "acme"}
	state := &State{
		Options:          DefaultOptions(),
		Rand:             newTestRNG(42),
		Actor:            testActor(),
		Namespaces:       []model.Namespace{ns},
		ReposByNamespace: make(map[uuid.UUID][]model.SourceRepo),
	}

	listBoom := errors.New("list failed")
	stage1 := NewRepositoriesStage(newMockNamespaceStore(ns), &mockSourceRepoStore{listErr: listBoom})
	if err := stage1.Run(context.Background(), state); !errors.Is(err, listBoom) {
		t.Fatalf("expected wrapped listBoom, got %v", err)
	}

	createBoom := errors.New("create failed")
	stage2 := NewRepositoriesStage(newMockNamespaceStore(ns), &mockSourceRepoStore{
		byNamespace: make(map[string][]model.SourceRepo),
		createErr:   createBoom,
	})
	if err := stage2.Run(context.Background(), state); !errors.Is(err, createBoom) {
		t.Fatalf("expected wrapped createBoom, got %v", err)
	}
}

func TestRepositoriesStage_TopUpNormalizedAndArchived(t *testing.T) {
	ns := model.Namespace{ID: uuid.New(), Slug: "acme"}
	specs := PickRepoSpecs(newTestRNG(42), "acme", 2)
	archived := true
	norm0, _, _ := vcs.Normalize(specs[0].URL)
	norm1, _, _ := vcs.Normalize(specs[1].URL)

	repoStore := newMockSourceRepoStore()
	repoStore.byNamespace["acme"] = []model.SourceRepo{
		{
			ID:          uuid.New(),
			NamespaceID: ns.ID,
			Name:        specs[0].Name,
			URL:         norm0,
			Provider:    model.SourceRepoProviderGeneric,
			SyncStatus:  model.SourceRepoSyncUnsupported,
		},
		{
			ID:          uuid.New(),
			NamespaceID: ns.ID,
			Name:        specs[1].Name,
			URL:         norm1,
			Archived:    &archived,
			Provider:    model.SourceRepoProviderGeneric,
			SyncStatus:  model.SourceRepoSyncUnsupported,
		},
	}

	stage := NewRepositoriesStage(newMockNamespaceStore(ns), repoStore)
	opts := DefaultOptions()
	opts.ReposPerNamespace = 2
	state := &State{
		Options:          opts,
		Rand:             newTestRNG(42),
		Actor:            testActor(),
		Namespaces:       []model.Namespace{ns},
		ReposByNamespace: make(map[uuid.UUID][]model.SourceRepo),
	}

	if err := stage.Run(context.Background(), state); err != nil {
		t.Fatalf("expected top-up with normalized + archived repos to succeed, got %v", err)
	}
	if len(state.ReposByNamespace[ns.ID]) != 2 {
		t.Fatalf("expected 2 non-archived repos in state, got %d", len(state.ReposByNamespace[ns.ID]))
	}
}
