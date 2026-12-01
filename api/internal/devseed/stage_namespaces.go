package devseed

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"

	"github.com/aidan-bailey/weaver/internal/model"
)

// SettingStore updates system settings needed for seeding.
type SettingStore interface {
	Set(ctx context.Context, info *model.AuthInfo, key string, value json.RawMessage) (*model.SystemSetting, error)
}

// NamespaceStore provides namespace creation and lookup operations.
type NamespaceStore interface {
	CreateNamespace(ctx context.Context, info *model.AuthInfo, slug, displayName string) (*model.Namespace, error)
	UpdateNamespace(ctx context.Context, info *model.AuthInfo, slug string, newSlug, displayName, icon, color *string) (*model.Namespace, error)
	GetNamespace(ctx context.Context, info *model.AuthInfo, slug string) (*model.Namespace, error)
	ListUserNamespaces(ctx context.Context, info *model.AuthInfo) ([]model.Namespace, error)
}

// NamespacesStage enables namespaces and ensures sample namespaces exist.
type NamespacesStage struct {
	settings   SettingStore
	namespaces NamespaceStore
}

// NewNamespacesStage creates a NamespacesStage with the given stores.
func NewNamespacesStage(settings SettingStore, namespaces NamespaceStore) *NamespacesStage {
	return &NamespacesStage{
		settings:   settings,
		namespaces: namespaces,
	}
}

// Name returns the stage identifier.
func (s *NamespacesStage) Name() string { return "namespaces" }

// Run enables the namespaces feature flag and idempotently seeds sample namespaces.
func (s *NamespacesStage) Run(ctx context.Context, state *State) error {
	if state.Options.Namespaces == 0 {
		return nil
	}

	if _, err := s.settings.Set(ctx, state.Actor, model.SettingNamespacesEnabled, json.RawMessage("true")); err != nil {
		return fmt.Errorf("enabling namespaces setting: %w", err)
	}

	specs := PickNamespaceSpecs(state.Rand, state.Options.Namespaces)
	for _, spec := range specs {
		existing, err := s.namespaces.GetNamespace(ctx, state.Actor, spec.Slug)
		if err == nil && existing != nil {
			state.Namespaces = append(state.Namespaces, *existing)
			continue
		}
		if err != nil && !errors.Is(err, model.ErrNotFound) {
			return fmt.Errorf("looking up namespace %q: %w", spec.Slug, err)
		}

		created, err := s.namespaces.CreateNamespace(ctx, state.Actor, spec.Slug, spec.DisplayName)
		if err != nil {
			return fmt.Errorf("creating namespace %q: %w", spec.Slug, err)
		}

		icon := spec.Icon
		color := spec.Color
		updated, err := s.namespaces.UpdateNamespace(ctx, state.Actor, created.Slug, nil, nil, &icon, &color)
		if err != nil {
			return fmt.Errorf("styling namespace %q: %w", spec.Slug, err)
		}
		state.Namespaces = append(state.Namespaces, *updated)
	}

	return nil
}

// resolveTargetNamespaces returns namespaces to seed when running downstream stages
// standalone, preferring non-default namespaces when present.
func resolveTargetNamespaces(ctx context.Context, store NamespaceStore, actor *model.AuthInfo) ([]model.Namespace, error) {
	all, err := store.ListUserNamespaces(ctx, actor)
	if err != nil {
		return nil, fmt.Errorf("listing namespaces: %w", err)
	}
	var nonDefault []model.Namespace
	for _, ns := range all {
		if !ns.IsDefault {
			nonDefault = append(nonDefault, ns)
		}
	}
	target := all
	if len(nonDefault) > 0 {
		target = nonDefault
	}
	sort.Slice(target, func(i, j int) bool { return target[i].Slug < target[j].Slug })
	return target, nil
}
