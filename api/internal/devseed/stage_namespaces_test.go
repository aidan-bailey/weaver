package devseed

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

type mockSettingStore struct {
	values map[string]json.RawMessage
	setErr error
}

func (m *mockSettingStore) Set(_ context.Context, _ *model.AuthInfo, key string, value json.RawMessage) (*model.SystemSetting, error) {
	if m.setErr != nil {
		return nil, m.setErr
	}
	if m.values == nil {
		m.values = make(map[string]json.RawMessage)
	}
	m.values[key] = value
	return &model.SystemSetting{Key: key, Value: value}, nil
}

type mockNamespaceStore struct {
	bySlug      map[string]model.Namespace
	createCalls int
	createErr   error
	getErr      error
	updateErr   error
	listErr     error
}

func newMockNamespaceStore(initial ...model.Namespace) *mockNamespaceStore {
	m := &mockNamespaceStore{bySlug: make(map[string]model.Namespace)}
	for _, ns := range initial {
		m.bySlug[ns.Slug] = ns
	}
	return m
}

func (m *mockNamespaceStore) CreateNamespace(_ context.Context, _ *model.AuthInfo, slug, displayName string) (*model.Namespace, error) {
	m.createCalls++
	if m.createErr != nil {
		return nil, m.createErr
	}
	if _, exists := m.bySlug[slug]; exists {
		return nil, model.ErrAlreadyExists
	}
	ns := model.Namespace{
		ID:          uuid.New(),
		Slug:        slug,
		DisplayName: displayName,
		Icon:        "building2",
		Color:       "slate",
	}
	m.bySlug[slug] = ns
	return &ns, nil
}

func (m *mockNamespaceStore) UpdateNamespace(_ context.Context, _ *model.AuthInfo, slug string, newSlug, displayName, icon, color *string) (*model.Namespace, error) {
	if m.updateErr != nil {
		return nil, m.updateErr
	}
	ns, ok := m.bySlug[slug]
	if !ok {
		return nil, model.ErrNotFound
	}
	if newSlug != nil {
		ns.Slug = *newSlug
	}
	if displayName != nil {
		ns.DisplayName = *displayName
	}
	if icon != nil {
		ns.Icon = *icon
	}
	if color != nil {
		ns.Color = *color
	}
	m.bySlug[ns.Slug] = ns
	return &ns, nil
}

func (m *mockNamespaceStore) GetNamespace(_ context.Context, _ *model.AuthInfo, slug string) (*model.Namespace, error) {
	if m.getErr != nil {
		return nil, m.getErr
	}
	ns, ok := m.bySlug[slug]
	if !ok {
		return nil, model.ErrNotFound
	}
	return &ns, nil
}

func (m *mockNamespaceStore) ListUserNamespaces(_ context.Context, _ *model.AuthInfo) ([]model.Namespace, error) {
	if m.listErr != nil {
		return nil, m.listErr
	}
	out := make([]model.Namespace, 0, len(m.bySlug))
	for _, ns := range m.bySlug {
		out = append(out, ns)
	}
	return out, nil
}

func TestNamespacesStage_CreatesAndEnablesSetting(t *testing.T) {
	settings := &mockSettingStore{}
	nsStore := newMockNamespaceStore()
	stage := NewNamespacesStage(settings, nsStore)

	if stage.Name() != "namespaces" {
		t.Fatalf("unexpected stage name %q", stage.Name())
	}

	opts := DefaultOptions()
	opts.Namespaces = 2
	state := &State{
		Options:          opts,
		Rand:             newTestRNG(uint64(opts.Seed)),
		Actor:            testActor(),
		ReposByNamespace: make(map[uuid.UUID][]model.SourceRepo),
	}

	if err := stage.Run(context.Background(), state); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if string(settings.values[model.SettingNamespacesEnabled]) != "true" {
		t.Fatalf("expected namespaces_enabled=true, got %q", string(settings.values[model.SettingNamespacesEnabled]))
	}
	if len(state.Namespaces) != 2 {
		t.Fatalf("expected 2 namespaces in state, got %d", len(state.Namespaces))
	}
	for _, ns := range state.Namespaces {
		if !model.ValidNamespaceIcons[ns.Icon] || !model.ValidNamespaceColors[ns.Color] {
			t.Fatalf("expected valid icon/color on %+v", ns)
		}
	}
}

func TestNamespacesStage_IdempotentReuse(t *testing.T) {
	specs := PickNamespaceSpecs(newTestRNG(42), 2)
	existing := model.Namespace{
		ID:          uuid.New(),
		Slug:        specs[0].Slug,
		DisplayName: "Existing",
		Icon:        "globe",
		Color:       "blue",
	}

	settings := &mockSettingStore{}
	nsStore := newMockNamespaceStore(existing)
	stage := NewNamespacesStage(settings, nsStore)

	opts := DefaultOptions()
	opts.Namespaces = 2
	state := &State{
		Options:          opts,
		Rand:             newTestRNG(42),
		Actor:            testActor(),
		ReposByNamespace: make(map[uuid.UUID][]model.SourceRepo),
	}

	if err := stage.Run(context.Background(), state); err != nil {
		t.Fatalf("unexpected error on re-seed: %v", err)
	}
	if nsStore.createCalls != 1 {
		t.Fatalf("expected 1 CreateNamespace call (reusing existing), got %d", nsStore.createCalls)
	}
	if len(state.Namespaces) != 2 {
		t.Fatalf("expected 2 namespaces in state, got %d", len(state.Namespaces))
	}
	if state.Namespaces[0].ID != existing.ID {
		t.Fatalf("expected reused namespace ID %s, got %s", existing.ID, state.Namespaces[0].ID)
	}
}

func TestNamespacesStage_ZeroCount(t *testing.T) {
	settings := &mockSettingStore{}
	nsStore := newMockNamespaceStore()
	stage := NewNamespacesStage(settings, nsStore)

	opts := DefaultOptions()
	opts.Namespaces = 0
	state := &State{
		Options:          opts,
		Rand:             newTestRNG(42),
		Actor:            testActor(),
		ReposByNamespace: make(map[uuid.UUID][]model.SourceRepo),
	}

	if err := stage.Run(context.Background(), state); err != nil {
		t.Fatalf("unexpected error for zero count: %v", err)
	}
	if nsStore.createCalls != 0 || len(state.Namespaces) != 0 || len(settings.values) != 0 {
		t.Fatalf("expected no-op for zero namespaces")
	}
}

func TestNamespacesStage_ErrorWrapping(t *testing.T) {
	setBoom := errors.New("settings write failed")
	stage := NewNamespacesStage(&mockSettingStore{setErr: setBoom}, newMockNamespaceStore())
	state := &State{
		Options:          DefaultOptions(),
		Rand:             newTestRNG(42),
		Actor:            testActor(),
		ReposByNamespace: make(map[uuid.UUID][]model.SourceRepo),
	}
	if err := stage.Run(context.Background(), state); !errors.Is(err, setBoom) {
		t.Fatalf("expected wrapped setBoom error, got %v", err)
	}

	createBoom := errors.New("namespace insert failed")
	stage2 := NewNamespacesStage(&mockSettingStore{}, &mockNamespaceStore{
		bySlug:    make(map[string]model.Namespace),
		createErr: createBoom,
	})
	if err := stage2.Run(context.Background(), state); !errors.Is(err, createBoom) {
		t.Fatalf("expected wrapped createBoom error, got %v", err)
	}
}
