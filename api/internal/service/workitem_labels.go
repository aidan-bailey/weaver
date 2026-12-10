package service

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

// ItemLabelStore is the label storage the work item service needs.
type ItemLabelStore interface {
	ListReachingProject(ctx context.Context, projectID uuid.UUID) ([]model.Label, error)
	// ChangeItemLabels removes the labels in remove and attaches those in add
	// in one transaction. by is the user recorded on new attachments, nil for none.
	ChangeItemLabels(ctx context.Context, itemID uuid.UUID, add, remove []uuid.UUID, by *uuid.UUID) error
}

// WorkItemLabelStore is the label storage the work item service is wired with:
// reads and writes of an item's labels, and the unlink that takes a
// repository's labels off the item in the same transaction.
type WorkItemLabelStore interface {
	ItemLabelStore
	ItemRepoLabelOps
}

// WithLabels wires the label store. Without it no label reaches any item: an
// empty label list is fine, any name is unknown, and unlinking a repository
// has no labels to take off.
func WithLabels(store WorkItemLabelStore) WorkItemServiceOption {
	return func(s *WorkItemService) { s.labels = store }
}

// itemReach returns the labels that reach an item of the project: those of
// the project's reach, less the repository labels of repositories the item is
// not linked to.
func (s *WorkItemService) itemReach(ctx context.Context, projectID uuid.UUID, linkedRepoIDs []uuid.UUID) ([]model.Label, error) {
	if s.labels == nil {
		return nil, nil
	}
	reach, err := s.labels.ListReachingProject(ctx, projectID)
	if err != nil {
		return nil, fmt.Errorf("listing labels reaching project: %w", err)
	}
	return filterItemReach(reach, linkedRepoIDs), nil
}

// existingItemReach is itemReach for an item that exists, with the
// repositories it is linked to.
func (s *WorkItemService) existingItemReach(ctx context.Context, item *model.WorkItem) ([]model.Label, error) {
	if s.labels == nil {
		return nil, nil
	}
	var linked []uuid.UUID
	if s.repoLinks != nil {
		links, err := s.repoLinks.ListByWorkItem(ctx, item.ID, item.ProjectID)
		if err != nil {
			return nil, fmt.Errorf("listing work item repositories: %w", err)
		}
		for _, l := range links {
			linked = append(linked, l.ID)
		}
	}
	return s.itemReach(ctx, item.ProjectID, linked)
}

func labelLimitError() error {
	return model.NewKeyedError(model.ErrValidation, "label_limit_exceeded",
		fmt.Sprintf("a work item can have at most %d labels", model.MaxWorkItemLabels),
		map[string]string{"max": strconv.Itoa(model.MaxWorkItemLabels)})
}

// labelActor is the user recorded on a new attachment: nobody for a system key.
func labelActor(info *model.AuthInfo) *uuid.UUID {
	if info == nil || info.IsSystemKey() {
		return nil
	}
	id := info.UserID
	return &id
}

// itemLabels converts labels to the form an item carries them in, in the
// order item reads list them.
func itemLabels(labels []model.Label) []model.ItemLabel {
	out := make([]model.ItemLabel, len(labels))
	for i, l := range labels {
		out[i] = l.ItemLabel()
	}
	sortItemLabels(out)
	return out
}

// sortItemLabels orders labels as the item queries do: non-repository labels
// first, then by repository name and label name without regard to case.
func sortItemLabels(labels []model.ItemLabel) {
	sort.SliceStable(labels, func(i, j int) bool {
		a, b := labels[i], labels[j]
		if ra, rb := a.Scope == model.LabelScopeRepository, b.Scope == model.LabelScopeRepository; ra != rb {
			return rb
		}
		if x, y := strings.ToLower(a.RepositoryName), strings.ToLower(b.RepositoryName); x != y {
			return x < y
		}
		return strings.ToLower(a.Name) < strings.ToLower(b.Name)
	})
}

func labelNames(labels []model.ItemLabel) []string {
	names := make([]string, len(labels))
	for i, l := range labels {
		names[i] = l.QualifiedName()
	}
	return names
}

// diffItemLabels returns the labels of final that current lacks and the
// labels of current that final lacks.
func diffItemLabels(current, final []model.ItemLabel) (add, remove []model.ItemLabel) {
	has := make(map[uuid.UUID]bool, len(current))
	for _, l := range current {
		has[l.ID] = true
	}
	want := make(map[uuid.UUID]bool, len(final))
	for _, l := range final {
		want[l.ID] = true
		if !has[l.ID] {
			add = append(add, l)
		}
	}
	for _, l := range current {
		if !want[l.ID] {
			remove = append(remove, l)
		}
	}
	return add, remove
}

func labelIDs(labels []model.ItemLabel) []uuid.UUID {
	ids := make([]uuid.UUID, len(labels))
	for i, l := range labels {
		ids[i] = l.ID
	}
	return ids
}

// labelEventMetadata is the metadata of a labeled or unlabeled event.
func labelEventMetadata(l model.ItemLabel) map[string]interface{} {
	md := map[string]interface{}{
		"label_id":    l.ID.String(),
		"label_name":  l.Name,
		"label_color": l.Color,
		"label_scope": l.Scope,
	}
	if l.Scope == model.LabelScopeRepository && l.RepositoryID != nil {
		md["repository_id"] = l.RepositoryID.String()
		md["repository_name"] = l.RepositoryName
	}
	return md
}

func (s *WorkItemService) recordLabelEvent(ctx context.Context, itemID uuid.UUID, info *model.AuthInfo, eventType string, l model.ItemLabel) {
	s.recordEventWithMetadata(ctx, itemID, info, eventType, model.VisibilityInternal, labelEventMetadata(l))
}

// reachAndCurrent is reach plus the labels the item carries now, so a label
// on the item can always be named, even once it no longer reaches the item.
func reachAndCurrent(reach []model.Label, current []model.ItemLabel) []model.Label {
	out := append([]model.Label(nil), reach...)
	have := make(map[uuid.UUID]bool, len(reach))
	for _, l := range reach {
		have[l.ID] = true
	}
	for _, c := range current {
		if have[c.ID] {
			continue
		}
		out = append(out, model.Label{
			ID: c.ID, Scope: c.Scope, Name: c.Name, Color: c.Color, Description: c.Description,
			RepositoryID: c.RepositoryID, RepositoryName: c.RepositoryName,
		})
	}
	return out
}

// pendingLabels is a change to an item's labels that has been resolved and
// checked and is waiting to be written.
type pendingLabels struct {
	final       []model.ItemLabel // the whole new set, in item-read order
	add, remove []model.ItemLabel
}

// planLabels diffs the item's current labels against the set they should
// become. It returns nil when nothing changes.
func planLabels(item *model.WorkItem, final []model.ItemLabel) *pendingLabels {
	sortItemLabels(final)
	add, remove := diffItemLabels(item.LabelDetails, final)
	if len(add) == 0 && len(remove) == 0 {
		return nil
	}
	return &pendingLabels{final: final, add: add, remove: remove}
}

// applyLabels writes the change, records one unlabeled event per removed label
// and one labeled event per added one, and sets the item's label fields. It
// returns the old and new qualified names joined for a watcher notification.
func (s *WorkItemService) applyLabels(ctx context.Context, info *model.AuthInfo, item *model.WorkItem, p *pendingLabels) (oldNames, newNames string, err error) {
	oldNames = strings.Join(item.Labels, ", ")
	// A label the item carries is always removable, so a change can get here
	// with no store wired (itemReach then offers nothing to add).
	if s.labels == nil {
		return "", "", fmt.Errorf("changing work item labels: no label store configured")
	}
	if err := s.labels.ChangeItemLabels(ctx, item.ID, labelIDs(p.add), labelIDs(p.remove), labelActor(info)); err != nil {
		return "", "", fmt.Errorf("changing work item labels: %w", err)
	}
	for _, l := range p.remove {
		s.recordLabelEvent(ctx, item.ID, info, model.WorkItemEventUnlabeled, l)
	}
	for _, l := range p.add {
		s.recordLabelEvent(ctx, item.ID, info, model.WorkItemEventLabeled, l)
	}
	item.LabelDetails = p.final
	item.Labels = labelNames(p.final)
	return oldNames, strings.Join(item.Labels, ", "), nil
}

// ChangeLabels adds and removes labels on an item, each entry an id or a name
// resolved among the labels that reach the item. The new set is the current
// one less remove, plus add; adding a label the item has and removing one it
// lacks change nothing.
func (s *WorkItemService) ChangeLabels(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, add, remove []string) (*model.WorkItem, error) {
	project, err := s.projects.GetByKey(ctx, projectKey)
	if err != nil {
		return nil, err
	}
	if err := s.requireRole(ctx, info, project.ID,
		model.ProjectRoleOwner, model.ProjectRoleAdmin, model.ProjectRoleMember); err != nil {
		return nil, err
	}
	item, err := s.items.GetByProjectAndNumber(ctx, project.ID, itemNumber)
	if err != nil {
		return nil, err
	}

	reach, err := s.existingItemReach(ctx, item)
	if err != nil {
		return nil, err
	}
	// Removal may name a label the item carries though it no longer reaches
	// it; adding resolves against reach only.
	removing, err := resolveLabelEntries(remove, reachAndCurrent(reach, item.LabelDetails))
	if err != nil {
		return nil, err
	}
	adding, err := resolveLabelEntries(add, reach)
	if err != nil {
		return nil, err
	}

	dropped := make(map[uuid.UUID]bool, len(removing))
	for _, l := range removing {
		dropped[l.ID] = true
	}
	final := make([]model.ItemLabel, 0, len(item.LabelDetails)+len(adding))
	have := make(map[uuid.UUID]bool, len(item.LabelDetails))
	for _, l := range item.LabelDetails {
		if !dropped[l.ID] {
			final = append(final, l)
			have[l.ID] = true
		}
	}
	for _, l := range itemLabels(adding) {
		if !have[l.ID] {
			final = append(final, l)
			have[l.ID] = true
		}
	}
	if len(final) > model.MaxWorkItemLabels {
		return nil, labelLimitError()
	}

	if plan := planLabels(item, final); plan != nil {
		oldNames, newNames, err := s.applyLabels(ctx, info, item, plan)
		if err != nil {
			return nil, err
		}
		_ = s.items.TouchUpdatedAt(ctx, item.ID)
		s.publishWatcherNotification(ctx, project.Key, project.ID, item, info.UserID, "field_change", "labels", oldNames, newNames, "")
		publishEmbedIndex(ctx, s.publisher, s.embedCache, model.EntityTypeWorkItem, item.ID, &project.ID)
	}

	updated, err := s.items.GetByProjectAndNumber(ctx, project.ID, itemNumber)
	if err != nil {
		return nil, fmt.Errorf("fetching updated work item: %w", err)
	}
	enriched := []model.WorkItem{*updated}
	s.enrichWorkItemsWithHierarchy(ctx, info, enriched)
	return &enriched[0], nil
}

// RecordLabelsStripped writes the unlabeled event for each label a change in
// reach took off an item, then queues one re-index per affected item.
func (s *WorkItemService) RecordLabelsStripped(ctx context.Context, info *model.AuthInfo, stripped []model.StrippedLabel) {
	var order []model.StrippedLabel // the first entry of each item
	seen := map[uuid.UUID]bool{}
	for _, e := range stripped {
		s.recordLabelEvent(ctx, e.WorkItemID, info, model.WorkItemEventUnlabeled, e.Label)
		if !seen[e.WorkItemID] {
			seen[e.WorkItemID] = true
			order = append(order, e)
		}
	}
	for _, e := range order {
		projectID := e.ProjectID
		publishEmbedIndex(ctx, s.publisher, s.embedCache, model.EntityTypeWorkItem, e.WorkItemID, &projectID)
	}
}
