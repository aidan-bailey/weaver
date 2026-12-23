package handler

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"io"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/service"
	"github.com/aidan-bailey/weaver/internal/storage"
)

// --- Mock project type workflow repository ---

type mockTypeWorkflowRepo struct {
	mappings map[string]*model.ProjectTypeWorkflow

	getErr error // returned by GetByProjectAndType when set
}

func newMockTypeWorkflowRepo() *mockTypeWorkflowRepo {
	return &mockTypeWorkflowRepo{mappings: make(map[string]*model.ProjectTypeWorkflow)}
}

func (m *mockTypeWorkflowRepo) ListByProject(_ context.Context, projectID uuid.UUID) ([]model.ProjectTypeWorkflow, error) {
	var result []model.ProjectTypeWorkflow
	for _, tw := range m.mappings {
		if tw.ProjectID == projectID {
			result = append(result, *tw)
		}
	}
	return result, nil
}

func (m *mockTypeWorkflowRepo) GetByProjectAndType(_ context.Context, projectID uuid.UUID, workItemType string) (*model.ProjectTypeWorkflow, error) {
	if m.getErr != nil {
		return nil, m.getErr
	}
	key := projectID.String() + ":" + workItemType
	if tw, ok := m.mappings[key]; ok {
		return tw, nil
	}
	return nil, model.ErrNotFound
}

func (m *mockTypeWorkflowRepo) Upsert(_ context.Context, mapping *model.ProjectTypeWorkflow) error {
	now := time.Now()
	mapping.CreatedAt = now
	mapping.UpdatedAt = now
	key := mapping.ProjectID.String() + ":" + mapping.WorkItemType
	m.mappings[key] = mapping
	return nil
}

// --- Mock workflow repository ---

type mockWorkflowRepo struct {
	workflows map[uuid.UUID]*model.Workflow

	getByIDs int // calls to GetByID
}

func newMockWorkflowRepo() *mockWorkflowRepo {
	return &mockWorkflowRepo{workflows: make(map[uuid.UUID]*model.Workflow)}
}

func (m *mockWorkflowRepo) Create(_ context.Context, wf *model.Workflow) error {
	m.workflows[wf.ID] = wf
	return nil
}

func (m *mockWorkflowRepo) CreateWithActions(ctx context.Context, wf *model.Workflow, _ []model.TransitionAction) error {
	return m.Create(ctx, wf)
}

func (m *mockWorkflowRepo) GetByID(_ context.Context, id uuid.UUID) (*model.Workflow, error) {
	m.getByIDs++
	wf, ok := m.workflows[id]
	if !ok {
		return nil, model.ErrNotFound
	}
	return wf, nil
}

// List returns every workflow in the real query's order: is_default DESC, name.
func (m *mockWorkflowRepo) List(_ context.Context) ([]model.Workflow, error) {
	var result []model.Workflow
	for _, wf := range m.workflows {
		result = append(result, *wf)
	}
	slices.SortFunc(result, func(a, b model.Workflow) int {
		if a.IsDefault != b.IsDefault {
			if a.IsDefault {
				return -1
			}
			return 1
		}
		return cmp.Compare(a.Name, b.Name)
	})
	return result, nil
}

func (m *mockWorkflowRepo) Update(_ context.Context, wf *model.Workflow) error {
	if _, ok := m.workflows[wf.ID]; !ok {
		return model.ErrNotFound
	}
	m.workflows[wf.ID] = wf
	return nil
}

func (m *mockWorkflowRepo) GetDefaultByName(_ context.Context, name string) (*model.Workflow, error) {
	for _, wf := range m.workflows {
		if wf.Name == name && wf.IsDefault {
			return wf, nil
		}
	}
	return nil, model.ErrNotFound
}

func (m *mockWorkflowRepo) ValidateTransition(_ context.Context, workflowID uuid.UUID, fromStatus, toStatus string) (bool, error) {
	wf, ok := m.workflows[workflowID]
	if !ok {
		return false, model.ErrNotFound
	}
	for _, t := range wf.Transitions {
		if t.FromStatus == fromStatus && t.ToStatus == toStatus {
			return true, nil
		}
	}
	return false, nil
}

func (m *mockWorkflowRepo) GetInitialStatus(_ context.Context, workflowID uuid.UUID) (*model.WorkflowStatus, error) {
	wf, ok := m.workflows[workflowID]
	if !ok {
		return nil, model.ErrNotFound
	}
	for i := range wf.Statuses {
		if wf.Statuses[i].Position == 0 {
			return &wf.Statuses[i], nil
		}
	}
	return nil, model.ErrNotFound
}

func (m *mockWorkflowRepo) GetStatusCategory(_ context.Context, workflowID uuid.UUID, statusName string) (string, error) {
	wf, ok := m.workflows[workflowID]
	if !ok {
		return "", model.ErrNotFound
	}
	for _, s := range wf.Statuses {
		if s.Name == statusName {
			return s.Category, nil
		}
	}
	return "", model.ErrNotFound
}

func (m *mockWorkflowRepo) ListTransitions(_ context.Context, workflowID uuid.UUID) ([]model.WorkflowTransition, error) {
	wf, ok := m.workflows[workflowID]
	if !ok {
		return nil, model.ErrNotFound
	}
	return wf.Transitions, nil
}

func (m *mockWorkflowRepo) ListStatuses(_ context.Context, workflowID uuid.UUID) ([]model.WorkflowStatus, error) {
	wf, ok := m.workflows[workflowID]
	if !ok {
		return nil, model.ErrNotFound
	}
	return wf.Statuses, nil
}

func (m *mockWorkflowRepo) ListByProject(_ context.Context, projectID uuid.UUID) ([]model.Workflow, error) {
	var result []model.Workflow
	for _, wf := range m.workflows {
		if wf.ProjectID == nil || *wf.ProjectID == projectID {
			result = append(result, *wf)
		}
	}
	return result, nil
}

func (m *mockWorkflowRepo) ListProjectOnly(_ context.Context, projectID uuid.UUID) ([]model.Workflow, error) {
	var result []model.Workflow
	for _, wf := range m.workflows {
		if wf.ProjectID != nil && *wf.ProjectID == projectID {
			result = append(result, *wf)
		}
	}
	return result, nil
}

func (m *mockWorkflowRepo) ReplaceStatusesAndTransitions(_ context.Context, wf *model.Workflow) error {
	if _, ok := m.workflows[wf.ID]; !ok {
		return model.ErrNotFound
	}
	m.workflows[wf.ID] = wf
	return nil
}

func (m *mockWorkflowRepo) Delete(_ context.Context, id uuid.UUID) error {
	if _, ok := m.workflows[id]; !ok {
		return model.ErrNotFound
	}
	delete(m.workflows, id)
	return nil
}

func (m *mockWorkflowRepo) ListDefaultNames(_ context.Context) ([]string, error) {
	var names []string
	for _, wf := range m.workflows {
		if wf.IsDefault {
			names = append(names, wf.Name)
		}
	}
	return names, nil
}

func (m *mockWorkflowRepo) ListAllStatuses(_ context.Context) ([]model.WorkflowStatus, error) {
	seen := make(map[string]bool)
	var result []model.WorkflowStatus
	for _, wf := range m.workflows {
		if wf.IsDefault {
			for _, s := range wf.Statuses {
				if !seen[s.Name] {
					seen[s.Name] = true
					result = append(result, s)
				}
			}
		}
	}
	return result, nil
}

func (m *mockWorkflowRepo) IsInUse(_ context.Context, _ uuid.UUID) (bool, error) {
	return false, nil
}

// --- Mock work item repository ---

type mockWorkItemRepo struct {
	blockerSummaries map[uuid.UUID]model.BlockerSummary
	blockedChildren  map[uuid.UUID]bool // child IDs GetSubItemSummaries counts as blocked
	items            map[uuid.UUID]*model.WorkItem
	byProjectNum     map[string]*model.WorkItem
	counters         map[uuid.UUID]int
	projectKeys      map[uuid.UUID]string
	lastFilter       *model.WorkItemFilter
	categories       map[uuid.UUID]string // returned by CategoriesFor
	// labels, when set, fills each item's label fields on every read from the
	// store's attachments, as the real select list does.
	labels *fakeLabelStore
	// users stands in for ListSubItems' join on the assignee.
	users map[uuid.UUID]model.User
}

// fillLabels sets the item's LabelDetails and Labels from the label store.
func (m *mockWorkItemRepo) fillLabels(item *model.WorkItem) {
	if m.labels == nil {
		return
	}
	item.LabelDetails = m.labels.itemLabels(item.ID)
	item.Labels = make([]string, len(item.LabelDetails))
	for i, l := range item.LabelDetails {
		item.Labels[i] = l.QualifiedName()
	}
}

func newMockWorkItemRepo() *mockWorkItemRepo {
	return &mockWorkItemRepo{
		items:        make(map[uuid.UUID]*model.WorkItem),
		byProjectNum: make(map[string]*model.WorkItem),
		counters:     make(map[uuid.UUID]int),
		projectKeys:  make(map[uuid.UUID]string),
	}
}

func wiKey(projectID uuid.UUID, itemNumber int) string {
	return fmt.Sprintf("%s:%d", projectID, itemNumber)
}

func (m *mockWorkItemRepo) displayIDFor(item *model.WorkItem) string {
	if item.DisplayID != "" {
		return item.DisplayID
	}
	if key, ok := m.projectKeys[item.ProjectID]; ok && item.ItemNumber > 0 {
		return fmt.Sprintf("%s-%d", key, item.ItemNumber)
	}
	return ""
}

func (m *mockWorkItemRepo) statusCategory(status string) string {
	switch status {
	case "done":
		return model.CategoryDone
	case "cancelled":
		return model.CategoryCancelled
	case "in_progress":
		return model.CategoryInProgress
	default:
		return model.CategoryTodo
	}
}

func (m *mockWorkItemRepo) Create(_ context.Context, item *model.WorkItem) error {
	m.counters[item.ProjectID]++
	item.ItemNumber = m.counters[item.ProjectID]
	if key, ok := m.projectKeys[item.ProjectID]; ok {
		item.DisplayID = fmt.Sprintf("%s-%d", key, item.ItemNumber)
	}
	now := time.Now()
	item.CreatedAt = now
	item.UpdatedAt = now
	cp := *item
	m.items[item.ID] = &cp
	m.byProjectNum[wiKey(item.ProjectID, item.ItemNumber)] = &cp
	return nil
}

func (m *mockWorkItemRepo) GetByID(_ context.Context, id uuid.UUID) (*model.WorkItem, error) {
	item, ok := m.items[id]
	if !ok || item.DeletedAt != nil {
		return nil, model.ErrNotFound
	}
	cp := *item
	m.fillLabels(&cp)
	return &cp, nil
}

func (m *mockWorkItemRepo) GetByProjectAndNumber(_ context.Context, projectID uuid.UUID, itemNumber int) (*model.WorkItem, error) {
	key := wiKey(projectID, itemNumber)
	item, ok := m.byProjectNum[key]
	if !ok || item.DeletedAt != nil {
		return nil, model.ErrNotFound
	}
	cp := *item
	m.fillLabels(&cp)
	return &cp, nil
}

func (m *mockWorkItemRepo) List(_ context.Context, projectID uuid.UUID, filter *model.WorkItemFilter) (*model.WorkItemList, error) {
	m.lastFilter = filter
	var matched []model.WorkItem
	for _, item := range m.items {
		if item.DeletedAt != nil {
			continue
		}
		if len(filter.ProjectIDs) > 0 {
			if !slices.Contains(filter.ProjectIDs, item.ProjectID) {
				continue
			}
		} else if !filter.SkipProjectFilter && item.ProjectID != projectID {
			continue
		}
		if len(filter.ItemIDs) > 0 && !slices.Contains(filter.ItemIDs, item.ID) {
			continue
		}
		if len(filter.Types) > 0 && !strContains(filter.Types, item.Type) {
			continue
		}
		if len(filter.Statuses) > 0 && !strContains(filter.Statuses, item.Status) {
			continue
		}
		if filter.ReporterID != nil && item.ReporterID != *filter.ReporterID {
			continue
		}
		cp := *item
		m.fillLabels(&cp)
		matched = append(matched, cp)
	}

	total := len(matched)
	limit := filter.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 100 {
		limit = 100
	}

	hasMore := len(matched) > limit
	if hasMore {
		matched = matched[:limit]
	}

	var cursor string
	if len(matched) > 0 {
		cursor = matched[len(matched)-1].ID.String()
	}

	return &model.WorkItemList{
		Items:   matched,
		Cursor:  cursor,
		HasMore: hasMore,
		Total:   total,
	}, nil
}

func (m *mockWorkItemRepo) Update(_ context.Context, item *model.WorkItem) error {
	existing, ok := m.items[item.ID]
	if !ok || existing.DeletedAt != nil {
		return model.ErrNotFound
	}
	now := time.Now()
	item.UpdatedAt = now
	cp := *item
	m.items[item.ID] = &cp
	m.byProjectNum[wiKey(item.ProjectID, item.ItemNumber)] = &cp
	return nil
}

func (m *mockWorkItemRepo) Delete(_ context.Context, id uuid.UUID) error {
	item, ok := m.items[id]
	if !ok || item.DeletedAt != nil {
		return model.ErrNotFound
	}
	now := time.Now()
	item.DeletedAt = &now
	return nil
}

func (m *mockWorkItemRepo) TouchUpdatedAt(_ context.Context, id uuid.UUID) error {
	item, ok := m.items[id]
	if !ok {
		return model.ErrNotFound
	}
	item.UpdatedAt = time.Now()
	return nil
}

func (m *mockWorkItemRepo) sortedDirectChildren(parentID uuid.UUID) []*model.WorkItem {
	var children []*model.WorkItem
	for _, item := range m.items {
		if item.DeletedAt != nil {
			continue
		}
		if item.ParentID != nil && *item.ParentID == parentID {
			children = append(children, item)
		}
	}
	slices.SortFunc(children, func(a, b *model.WorkItem) int {
		if c := cmp.Compare(a.ParentPosition, b.ParentPosition); c != 0 {
			return c
		}
		return a.CreatedAt.Compare(b.CreatedAt)
	})
	return children
}

func (m *mockWorkItemRepo) ListSubItems(ctx context.Context, parentID uuid.UUID) ([]model.SubItemDetail, error) {
	children := m.sortedDirectChildren(parentID)
	items := make([]model.SubItemDetail, 0, len(children))
	childIDs := make([]uuid.UUID, 0, len(children))
	for _, c := range children {
		assignee := model.User{Kind: model.UserKindPerson}
		if c.AssigneeID != nil {
			if u, ok := m.users[*c.AssigneeID]; ok {
				assignee = u
			}
		}
		items = append(items, model.SubItemDetail{
			ID:             c.ID,
			ProjectID:      c.ProjectID,
			ProjectKey:     m.projectKeys[c.ProjectID],
			ItemNumber:     c.ItemNumber,
			DisplayID:      m.displayIDFor(c),
			Type:           c.Type,
			Title:          c.Title,
			Status:         c.Status,
			StatusCategory: m.statusCategory(c.Status),
			Priority:       c.Priority,
			AssigneeID:     c.AssigneeID,
			Position:       c.ParentPosition,

			AssigneeKind:      assignee.Kind,
			AssigneeAgentIcon: assignee.AgentIcon,
		})
		childIDs = append(childIDs, c.ID)
	}
	summaries, err := m.GetSubItemSummaries(ctx, childIDs)
	if err != nil {
		return nil, err
	}
	for i := range items {
		if s, ok := summaries[items[i].ID]; ok {
			sc := s
			items[i].SubItemSummary = &sc
		}
	}
	return items, nil
}

func (m *mockWorkItemRepo) GetBlockerSummaries(_ context.Context, itemIDs []uuid.UUID) (map[uuid.UUID]model.BlockerSummary, error) {
	out := make(map[uuid.UUID]model.BlockerSummary)
	for _, id := range itemIDs {
		if s, ok := m.blockerSummaries[id]; ok {
			out[id] = s
		}
	}
	return out, nil
}

func (m *mockWorkItemRepo) GetSubItemSummaries(_ context.Context, parentIDs []uuid.UUID) (map[uuid.UUID]model.SubItemSummary, error) {
	out := make(map[uuid.UUID]model.SubItemSummary)
	wanted := make(map[uuid.UUID]bool, len(parentIDs))
	for _, id := range parentIDs {
		wanted[id] = true
	}
	for _, item := range m.items {
		if item.DeletedAt != nil || item.ParentID == nil || !wanted[*item.ParentID] {
			continue
		}
		s := out[*item.ParentID]
		s.Total++
		cat := m.statusCategory(item.Status)
		if cat == model.CategoryDone || cat == model.CategoryCancelled {
			s.Completed++
		}
		if m.blockedChildren[item.ID] {
			s.Blocked++
		}
		out[*item.ParentID] = s
	}
	return out, nil
}

func (m *mockWorkItemRepo) CategoriesFor(_ context.Context, itemIDs []uuid.UUID) (map[uuid.UUID]string, error) {
	out := make(map[uuid.UUID]string)
	for _, id := range itemIDs {
		if c, ok := m.categories[id]; ok {
			out[id] = c
		}
	}
	return out, nil
}

func (m *mockWorkItemRepo) GetParentSummaries(_ context.Context, childIDs []uuid.UUID) (map[uuid.UUID]model.ParentSummary, error) {
	out := make(map[uuid.UUID]model.ParentSummary)
	for _, cid := range childIDs {
		c, ok := m.items[cid]
		if !ok || c.DeletedAt != nil || c.ParentID == nil {
			continue
		}
		p, ok := m.items[*c.ParentID]
		if !ok || p.DeletedAt != nil {
			continue
		}
		out[cid] = model.ParentSummary{
			ID:             p.ID,
			ProjectKey:     m.projectKeys[p.ProjectID],
			ItemNumber:     p.ItemNumber,
			DisplayID:      m.displayIDFor(p),
			Title:          p.Title,
			Status:         p.Status,
			StatusCategory: m.statusCategory(p.Status),
		}
	}
	return out, nil
}

func (m *mockWorkItemRepo) GetAncestorChain(_ context.Context, itemID uuid.UUID) ([]uuid.UUID, error) {
	var chain []uuid.UUID
	seen := make(map[uuid.UUID]bool)
	curID := &itemID
	for curID != nil && len(chain) < model.MaxSubItemDepth+2 {
		if seen[*curID] {
			break
		}
		item, ok := m.items[*curID]
		if !ok || item.DeletedAt != nil {
			break
		}
		seen[*curID] = true
		chain = append(chain, item.ID)
		curID = item.ParentID
	}
	return chain, nil
}

func (m *mockWorkItemRepo) GetMaxDescendantDepth(_ context.Context, itemID uuid.UUID) (int, error) {
	type node struct {
		id    uuid.UUID
		depth int
	}
	item, ok := m.items[itemID]
	if !ok || item.DeletedAt != nil {
		return 0, nil
	}
	seen := map[uuid.UUID]bool{itemID: true}
	queue := []node{{id: itemID, depth: 0}}
	maxDepth := 0
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		if cur.depth > maxDepth {
			maxDepth = cur.depth
		}
		if cur.depth >= 16 {
			continue
		}
		for _, cand := range m.items {
			if cand.DeletedAt != nil || cand.ParentID == nil || *cand.ParentID != cur.id || seen[cand.ID] {
				continue
			}
			seen[cand.ID] = true
			queue = append(queue, node{id: cand.ID, depth: cur.depth + 1})
		}
	}
	return maxDepth, nil
}

func (m *mockWorkItemRepo) CountIncompleteDescendants(_ context.Context, itemID uuid.UUID) (int, error) {
	item, ok := m.items[itemID]
	if !ok || item.DeletedAt != nil {
		return 0, nil
	}
	type node struct {
		id    uuid.UUID
		depth int
	}
	seen := map[uuid.UUID]bool{itemID: true}
	queue := []node{{id: itemID, depth: 0}}
	incomplete := 0
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		if cur.depth >= 16 {
			continue
		}
		for _, cand := range m.items {
			if cand.DeletedAt != nil || cand.ParentID == nil || *cand.ParentID != cur.id || seen[cand.ID] {
				continue
			}
			seen[cand.ID] = true
			cat := m.statusCategory(cand.Status)
			if cat != model.CategoryDone && cat != model.CategoryCancelled {
				incomplete++
			}
			queue = append(queue, node{id: cand.ID, depth: cur.depth + 1})
		}
	}
	return incomplete, nil
}

func (m *mockWorkItemRepo) NextSubItemPosition(_ context.Context, parentID uuid.UUID) (int, error) {
	children := m.sortedDirectChildren(parentID)
	if len(children) == 0 {
		return 0, nil
	}
	maxPos := children[0].ParentPosition
	for _, c := range children[1:] {
		if c.ParentPosition > maxPos {
			maxPos = c.ParentPosition
		}
	}
	return maxPos + 1, nil
}

func (m *mockWorkItemRepo) SetParent(_ context.Context, childID uuid.UUID, parentID *uuid.UUID, position int) error {
	item, ok := m.items[childID]
	if !ok || item.DeletedAt != nil {
		return model.ErrNotFound
	}
	item.ParentID = parentID
	item.ParentPosition = position
	item.UpdatedAt = time.Now()
	return nil
}

func (m *mockWorkItemRepo) ReorderSubItems(_ context.Context, parentID uuid.UUID, orderedIDs []uuid.UUID) error {
	children := m.sortedDirectChildren(parentID)
	allChildIDs := make([]uuid.UUID, len(children))
	for i, c := range children {
		allChildIDs[i] = c.ID
	}
	allSet := make(map[uuid.UUID]struct{}, len(allChildIDs))
	for _, id := range allChildIDs {
		allSet[id] = struct{}{}
	}
	filteredVisible := make([]uuid.UUID, 0, len(orderedIDs))
	visibleSet := make(map[uuid.UUID]struct{}, len(orderedIDs))
	for _, id := range orderedIDs {
		if _, ok := allSet[id]; !ok {
			continue
		}
		if _, seen := visibleSet[id]; seen {
			continue
		}
		visibleSet[id] = struct{}{}
		filteredVisible = append(filteredVisible, id)
	}
	merged := make([]uuid.UUID, len(allChildIDs))
	cursor := 0
	for i, id := range allChildIDs {
		if _, isVis := visibleSet[id]; isVis {
			merged[i] = filteredVisible[cursor]
			cursor++
		} else {
			merged[i] = id
		}
	}
	now := time.Now()
	for pos, id := range merged {
		if item, ok := m.items[id]; ok {
			item.ParentPosition = pos
			item.UpdatedAt = now
		}
	}
	return nil
}

func (m *mockWorkItemRepo) DetachDirectChildren(_ context.Context, parentID uuid.UUID) ([]model.WorkItem, error) {
	var detached []model.WorkItem
	now := time.Now()
	for _, item := range m.items {
		if item.DeletedAt != nil {
			continue
		}
		if item.ParentID != nil && *item.ParentID == parentID {
			item.ParentID = nil
			item.ParentPosition = 0
			item.UpdatedAt = now
			detached = append(detached, *item)
		}
	}
	return detached, nil
}

func (m *mockWorkItemRepo) DetachCrossProjectLinksForProject(_ context.Context, projectID uuid.UUID) ([]model.DetachedSubItemLink, error) {
	var links []model.DetachedSubItemLink
	now := time.Now()
	for _, item := range m.items {
		if item.DeletedAt != nil || item.ParentID == nil {
			continue
		}
		parent, ok := m.items[*item.ParentID]
		if !ok || parent.DeletedAt != nil || item.ProjectID == parent.ProjectID {
			continue
		}
		if item.ProjectID != projectID && parent.ProjectID != projectID {
			continue
		}
		links = append(links, model.DetachedSubItemLink{
			ChildID:         item.ID,
			ChildDisplayID:  m.displayIDFor(item),
			ChildTitle:      item.Title,
			ParentID:        parent.ID,
			ParentDisplayID: m.displayIDFor(parent),
			ParentTitle:     parent.Title,
		})
		item.ParentID = nil
		item.ParentPosition = 0
		item.UpdatedAt = now
	}
	return links, nil
}

func (m *mockWorkItemRepo) CreateWithParentDescriptionUpdate(
	ctx context.Context,
	child *model.WorkItem,
	parentID uuid.UUID,
	expectedOldDesc *string,
	rewriteFn func(displayID string) (string, error),
) (string, error) {
	parent, ok := m.items[parentID]
	if !ok || parent.DeletedAt != nil {
		return "", model.ErrNotFound
	}

	expectedStr := ""
	if expectedOldDesc != nil {
		expectedStr = *expectedOldDesc
	}
	currentStr := ""
	if parent.Description != nil {
		currentStr = *parent.Description
	}
	if currentStr != expectedStr {
		return "", model.NewKeyedError(model.ErrConflict, "description_changed",
			"description has changed since it was loaded", nil)
	}

	nextPos, err := m.NextSubItemPosition(ctx, parentID)
	if err != nil {
		return "", err
	}

	nextNum := m.counters[child.ProjectID] + 1
	displayID := ""
	if key, ok := m.projectKeys[child.ProjectID]; ok {
		displayID = fmt.Sprintf("%s-%d", key, nextNum)
	}

	newDesc, err := rewriteFn(displayID)
	if err != nil {
		return "", err
	}

	child.ParentPosition = nextPos
	child.ItemNumber = nextNum
	child.DisplayID = displayID
	m.counters[child.ProjectID] = nextNum
	now := time.Now()
	child.CreatedAt = now
	child.UpdatedAt = now
	cp := *child
	m.items[child.ID] = &cp
	m.byProjectNum[wiKey(child.ProjectID, child.ItemNumber)] = &cp

	descCopy := newDesc
	parent.Description = &descCopy
	parent.UpdatedAt = now
	return newDesc, nil
}

func strContains(slice []string, s string) bool {
	for _, v := range slice {
		if v == s {
			return true
		}
	}
	return false
}

// --- Mock work item event repository ---

type mockWorkItemEventRepo struct {
	events map[uuid.UUID][]model.WorkItemEvent
	// actors stands in for the list's join on users.
	actors map[uuid.UUID]model.User
}

func newMockWorkItemEventRepo() *mockWorkItemEventRepo {
	return &mockWorkItemEventRepo{
		events: make(map[uuid.UUID][]model.WorkItemEvent),
	}
}

func (m *mockWorkItemEventRepo) Create(_ context.Context, event *model.WorkItemEvent) error {
	event.CreatedAt = time.Now()
	m.events[event.WorkItemID] = append(m.events[event.WorkItemID], *event)
	return nil
}

func (m *mockWorkItemEventRepo) ListByWorkItem(_ context.Context, workItemID uuid.UUID) ([]model.WorkItemEvent, error) {
	return m.events[workItemID], nil
}

func (m *mockWorkItemEventRepo) ListByWorkItemFiltered(_ context.Context, workItemID uuid.UUID, visibility string) ([]model.WorkItemEventWithActor, error) {
	events := m.events[workItemID]
	var result []model.WorkItemEventWithActor
	for _, e := range events {
		if visibility != "" && e.Visibility != visibility {
			continue
		}
		row := model.WorkItemEventWithActor{WorkItemEvent: e}
		if e.ActorID != nil {
			if u, ok := m.actors[*e.ActorID]; ok {
				row.ActorDisplayName, row.ActorKind, row.ActorAgentIcon = &u.DisplayName, u.Kind, u.AgentIcon
			}
		}
		result = append(result, row)
	}
	return result, nil
}

// --- Mock comment repository ---

type mockCommentRepo struct {
	comments map[uuid.UUID]*model.Comment
	// agents stands in for the repository's join on assistant_agents: a
	// comment whose ViaAgentID is a key here reads back with ViaAgent set.
	agents map[uuid.UUID]*model.AssistantAgentRef
}

// withAgent returns the comment as a read shows it, ViaAgent filled in.
func (m *mockCommentRepo) withAgent(c *model.Comment) *model.Comment {
	if c.ViaAgentID == nil {
		return c
	}
	ref, ok := m.agents[*c.ViaAgentID]
	if !ok {
		return c
	}
	cp := *c
	cp.ViaAgent = ref
	return &cp
}

func newMockCommentRepo() *mockCommentRepo {
	return &mockCommentRepo{
		comments: make(map[uuid.UUID]*model.Comment),
		agents:   make(map[uuid.UUID]*model.AssistantAgentRef),
	}
}

func (m *mockCommentRepo) Create(_ context.Context, comment *model.Comment) error {
	now := time.Now()
	comment.CreatedAt = now
	comment.UpdatedAt = now
	m.comments[comment.ID] = comment
	return nil
}

func (m *mockCommentRepo) GetByID(_ context.Context, id uuid.UUID) (*model.Comment, error) {
	c, ok := m.comments[id]
	if !ok {
		return nil, model.ErrNotFound
	}
	return m.withAgent(c), nil
}

func (m *mockCommentRepo) ListByWorkItem(_ context.Context, workItemID uuid.UUID, visibility string) ([]model.Comment, error) {
	var result []model.Comment
	for _, c := range m.comments {
		if c.WorkItemID != workItemID {
			continue
		}
		if visibility != "" && c.Visibility != visibility {
			continue
		}
		result = append(result, *m.withAgent(c))
	}
	return result, nil
}

func (m *mockCommentRepo) ListInlineByWorkItem(_ context.Context, workItemID uuid.UUID) ([]model.Comment, error) {
	var result []model.Comment
	for _, c := range m.comments {
		if c.WorkItemID == workItemID && c.Anchor != nil {
			result = append(result, *m.withAgent(c))
		}
	}
	return result, nil
}

func (m *mockCommentRepo) Update(_ context.Context, comment *model.Comment) error {
	existing, ok := m.comments[comment.ID]
	if !ok {
		return model.ErrNotFound
	}
	existing.Body = comment.Body
	existing.EditCount++
	existing.UpdatedAt = time.Now()
	return nil
}

func (m *mockCommentRepo) UpdateAnchor(_ context.Context, commentID uuid.UUID, anchor *model.CommentAnchor) error {
	existing, ok := m.comments[commentID]
	if !ok {
		return model.ErrNotFound
	}
	existing.Anchor = anchor
	return nil
}

func (m *mockCommentRepo) Delete(_ context.Context, id uuid.UUID) error {
	if _, ok := m.comments[id]; !ok {
		return model.ErrNotFound
	}
	delete(m.comments, id)
	return nil
}

// --- Fake description revision repository ---

// fakeDescriptionRevisions keeps each item's description revisions in memory,
// numbered from 1 in the order they are created, so inline comments work.
type fakeDescriptionRevisions struct {
	byItem map[uuid.UUID][]model.DescriptionRevision // oldest first
}

func newFakeDescriptionRevisions() *fakeDescriptionRevisions {
	return &fakeDescriptionRevisions{byItem: make(map[uuid.UUID][]model.DescriptionRevision)}
}

func (f *fakeDescriptionRevisions) Create(_ context.Context, rev *model.DescriptionRevision) error {
	rev.RevisionNumber = len(f.byItem[rev.WorkItemID]) + 1
	rev.CreatedAt = time.Now()
	f.byItem[rev.WorkItemID] = append(f.byItem[rev.WorkItemID], *rev)
	return nil
}

func (f *fakeDescriptionRevisions) GetByID(_ context.Context, id uuid.UUID) (*model.DescriptionRevision, error) {
	for _, revs := range f.byItem {
		for i := range revs {
			if revs[i].ID == id {
				rev := revs[i]
				return &rev, nil
			}
		}
	}
	return nil, model.ErrNotFound
}

func (f *fakeDescriptionRevisions) GetLatest(_ context.Context, workItemID uuid.UUID) (*model.DescriptionRevision, error) {
	revs := f.byItem[workItemID]
	if len(revs) == 0 {
		return nil, model.ErrNotFound
	}
	rev := revs[len(revs)-1]
	return &rev, nil
}

// ListByWorkItem returns the newest revision first, as the query orders them.
func (f *fakeDescriptionRevisions) ListByWorkItem(_ context.Context, workItemID uuid.UUID) ([]model.DescriptionRevision, error) {
	revs := f.byItem[workItemID]
	out := make([]model.DescriptionRevision, 0, len(revs))
	for i := len(revs) - 1; i >= 0; i-- {
		out = append(out, revs[i])
	}
	return out, nil
}

// --- Mock relation repository ---

type mockRelationRepo struct {
	relations         map[uuid.UUID]*model.WorkItemRelation
	pathExists        bool
	pathDepthExceeded bool
	ends              map[uuid.UUID]model.RelationItem // item ID -> its end, for ListTouchingItems
	listTouchingErr   error
	openBlockers      map[uuid.UUID][]model.BlockerRef
	unblockedBy       map[uuid.UUID][]model.UnblockedItem
}

func newMockRelationRepo() *mockRelationRepo {
	return &mockRelationRepo{relations: make(map[uuid.UUID]*model.WorkItemRelation)}
}

func (m *mockRelationRepo) Create(_ context.Context, rel *model.WorkItemRelation) error {
	rel.CreatedAt = time.Now()
	// Mirror the table's UNIQUE (source_id, target_id, relation_type).
	for _, existing := range m.relations {
		if existing.SourceID == rel.SourceID && existing.TargetID == rel.TargetID && existing.RelationType == rel.RelationType {
			return fmt.Errorf("inserting work item relation: %w", model.ErrConflict)
		}
	}
	m.relations[rel.ID] = rel
	return nil
}

func (m *mockRelationRepo) GetByID(_ context.Context, id uuid.UUID) (*model.WorkItemRelation, error) {
	rel, ok := m.relations[id]
	if !ok {
		return nil, model.ErrNotFound
	}
	return rel, nil
}

func (m *mockRelationRepo) ListByWorkItem(_ context.Context, workItemID uuid.UUID) ([]model.WorkItemRelation, error) {
	var result []model.WorkItemRelation
	for _, rel := range m.relations {
		if rel.SourceID == workItemID || rel.TargetID == workItemID {
			result = append(result, *rel)
		}
	}
	return result, nil
}

func (m *mockRelationRepo) ListByWorkItemWithDetails(_ context.Context, workItemID uuid.UUID) ([]model.WorkItemRelationWithDetails, error) {
	var result []model.WorkItemRelationWithDetails
	for _, rel := range m.relations {
		if rel.SourceID == workItemID || rel.TargetID == workItemID {
			result = append(result, model.WorkItemRelationWithDetails{WorkItemRelation: *rel})
		}
	}
	return result, nil
}

// ListTouchingItems mirrors the real query's ORDER BY created_at, id, and its
// joins: a relation with an end missing from m.ends is left out.
func (m *mockRelationRepo) ListTouchingItems(_ context.Context, itemIDs []uuid.UUID) ([]model.RelationWithEnds, error) {
	if m.listTouchingErr != nil {
		return nil, m.listTouchingErr
	}
	result := []model.RelationWithEnds{}
	for _, rel := range m.relations {
		if !slices.Contains(itemIDs, rel.SourceID) && !slices.Contains(itemIDs, rel.TargetID) {
			continue
		}
		src, srcOK := m.ends[rel.SourceID]
		tgt, tgtOK := m.ends[rel.TargetID]
		if !srcOK || !tgtOK {
			continue
		}
		result = append(result, model.RelationWithEnds{WorkItemRelation: *rel, Source: src, Target: tgt})
	}
	slices.SortFunc(result, func(a, b model.RelationWithEnds) int {
		if c := a.CreatedAt.Compare(b.CreatedAt); c != 0 {
			return c
		}
		return bytes.Compare(a.ID[:], b.ID[:])
	})
	return result, nil
}

func (m *mockRelationRepo) Delete(_ context.Context, id uuid.UUID) error {
	if _, ok := m.relations[id]; !ok {
		return model.ErrNotFound
	}
	delete(m.relations, id)
	return nil
}

// blockingPair returns (blocker, blocked) for a blocking relation, ok=false otherwise.
func blockingPair(rel *model.WorkItemRelation) (uuid.UUID, uuid.UUID, bool) {
	switch rel.RelationType {
	case model.RelationBlocks:
		return rel.SourceID, rel.TargetID, true
	case model.RelationBlockedBy:
		return rel.TargetID, rel.SourceID, true
	}
	return uuid.Nil, uuid.Nil, false
}

func (m *mockRelationRepo) BlockingEdgeExists(_ context.Context, blockerID, blockedID uuid.UUID) (bool, error) {
	for _, rel := range m.relations {
		if b, d, ok := blockingPair(rel); ok && b == blockerID && d == blockedID {
			return true, nil
		}
	}
	return false, nil
}

func (m *mockRelationRepo) BlockingPathExists(_ context.Context, _, _ uuid.UUID, _ int) (bool, bool, error) {
	return m.pathExists, m.pathDepthExceeded, nil
}

func (m *mockRelationRepo) ListOpenBlockers(_ context.Context, blockedID uuid.UUID) ([]model.BlockerRef, error) {
	return m.openBlockers[blockedID], nil
}

func (m *mockRelationRepo) ListUnblockedBy(_ context.Context, blockerID uuid.UUID) ([]model.UnblockedItem, error) {
	return m.unblockedBy[blockerID], nil
}

// --- Mock queue repository ---

type mockQueueRepo struct {
	queues map[uuid.UUID]*model.Queue
}

func newMockQueueRepo() *mockQueueRepo {
	return &mockQueueRepo{queues: make(map[uuid.UUID]*model.Queue)}
}

func (m *mockQueueRepo) Create(_ context.Context, q *model.Queue) error {
	for _, other := range m.queues {
		if other.ID != q.ID && other.ProjectID == q.ProjectID && other.Name == q.Name {
			return model.ErrAlreadyExists
		}
	}
	now := time.Now()
	q.CreatedAt = now
	q.UpdatedAt = now
	m.queues[q.ID] = q
	return nil
}

func (m *mockQueueRepo) GetByID(_ context.Context, id uuid.UUID) (*model.Queue, error) {
	q, ok := m.queues[id]
	if !ok {
		return nil, model.ErrNotFound
	}
	return q, nil
}

func (m *mockQueueRepo) List(_ context.Context, projectID uuid.UUID) ([]model.Queue, error) {
	var result []model.Queue
	for _, q := range m.queues {
		if q.ProjectID == projectID {
			result = append(result, *q)
		}
	}
	return result, nil
}

func (m *mockQueueRepo) Update(_ context.Context, q *model.Queue) error {
	for _, other := range m.queues {
		if other.ID != q.ID && other.ProjectID == q.ProjectID && other.Name == q.Name {
			return model.ErrAlreadyExists
		}
	}
	if _, ok := m.queues[q.ID]; !ok {
		return model.ErrNotFound
	}
	q.UpdatedAt = time.Now()
	m.queues[q.ID] = q
	return nil
}

func (m *mockQueueRepo) Delete(_ context.Context, id uuid.UUID) error {
	if _, ok := m.queues[id]; !ok {
		return model.ErrNotFound
	}
	delete(m.queues, id)
	return nil
}

func (m *mockQueueRepo) GetPublicByProject(_ context.Context, projectID uuid.UUID) (*model.Queue, error) {
	for _, q := range m.queues {
		if q.ProjectID == projectID && q.IsPublic {
			return q, nil
		}
	}
	return nil, model.ErrNotFound
}

func (m *mockQueueRepo) CountPublicByProject(_ context.Context, projectID uuid.UUID) (int, error) {
	count := 0
	for _, q := range m.queues {
		if q.ProjectID == projectID && q.IsPublic {
			count++
		}
	}
	return count, nil
}

// --- Mock milestone repository ---

type mockMilestoneRepo struct {
	milestones map[uuid.UUID]*model.Milestone

	// recorded by ListWithProgressAcross
	acrossCalls int
	acrossIDs   []uuid.UUID
	acrossPage  model.MilestonePage
	// acrossHasMore makes ListWithProgressAcross report more rows.
	acrossHasMore bool
}

func newMockMilestoneRepo() *mockMilestoneRepo {
	return &mockMilestoneRepo{milestones: make(map[uuid.UUID]*model.Milestone)}
}

func (m *mockMilestoneRepo) Create(_ context.Context, ms *model.Milestone) error {
	now := time.Now()
	ms.CreatedAt = now
	ms.UpdatedAt = now
	m.milestones[ms.ID] = ms
	return nil
}

func (m *mockMilestoneRepo) GetByID(_ context.Context, id uuid.UUID) (*model.Milestone, error) {
	ms, ok := m.milestones[id]
	if !ok {
		return nil, model.ErrNotFound
	}
	return ms, nil
}

func (m *mockMilestoneRepo) GetByIDWithProgress(_ context.Context, id uuid.UUID) (*model.MilestoneWithProgress, error) {
	ms, ok := m.milestones[id]
	if !ok {
		return nil, model.ErrNotFound
	}
	return &model.MilestoneWithProgress{Milestone: *ms}, nil
}

func (m *mockMilestoneRepo) List(_ context.Context, projectID uuid.UUID) ([]model.Milestone, error) {
	var result []model.Milestone
	for _, ms := range m.milestones {
		if ms.ProjectID == projectID {
			result = append(result, *ms)
		}
	}
	return result, nil
}

func (m *mockMilestoneRepo) ListWithProgress(_ context.Context, projectID uuid.UUID) ([]model.MilestoneWithProgress, error) {
	var result []model.MilestoneWithProgress
	for _, ms := range m.milestones {
		if ms.ProjectID == projectID {
			result = append(result, model.MilestoneWithProgress{Milestone: *ms})
		}
	}
	return result, nil
}

// ListWithProgressAcross records its arguments and returns the stored milestones
// of the given projects whose status matches the page's.
func (m *mockMilestoneRepo) ListWithProgressAcross(_ context.Context, projectIDs []uuid.UUID, page model.MilestonePage) ([]model.MilestoneWithProgress, bool, error) {
	m.acrossCalls++
	m.acrossIDs = projectIDs
	m.acrossPage = page
	in := make(map[uuid.UUID]bool, len(projectIDs))
	for _, id := range projectIDs {
		in[id] = true
	}
	result := []model.MilestoneWithProgress{}
	for _, ms := range m.milestones {
		if in[ms.ProjectID] && (page.Status == "" || ms.Status == page.Status) {
			result = append(result, model.MilestoneWithProgress{Milestone: *ms})
		}
	}
	return result, m.acrossHasMore, nil
}

func (m *mockMilestoneRepo) Update(_ context.Context, ms *model.Milestone) error {
	if _, ok := m.milestones[ms.ID]; !ok {
		return model.ErrNotFound
	}
	ms.UpdatedAt = time.Now()
	m.milestones[ms.ID] = ms
	return nil
}

func (m *mockMilestoneRepo) Delete(_ context.Context, id uuid.UUID) error {
	if _, ok := m.milestones[id]; !ok {
		return model.ErrNotFound
	}
	delete(m.milestones, id)
	return nil
}

func (m *mockMilestoneRepo) Stats(_ context.Context, _ uuid.UUID) (*model.MilestoneStats, error) {
	return &model.MilestoneStats{
		ByType:     make(map[string]model.StatusCount),
		ByPriority: make(map[string]model.StatusCount),
		ByLabel:    make(map[string]int),
	}, nil
}

// --- Mock attachment repo ---

type mockAttachmentRepo struct {
	attachments map[uuid.UUID]*model.Attachment
}

func newMockAttachmentRepo() *mockAttachmentRepo {
	return &mockAttachmentRepo{attachments: make(map[uuid.UUID]*model.Attachment)}
}

func (m *mockAttachmentRepo) Create(_ context.Context, a *model.Attachment) error {
	a.CreatedAt = time.Now()
	m.attachments[a.ID] = a
	return nil
}

func (m *mockAttachmentRepo) GetByID(_ context.Context, id uuid.UUID) (*model.Attachment, error) {
	a, ok := m.attachments[id]
	if !ok {
		return nil, model.ErrNotFound
	}
	return a, nil
}

func (m *mockAttachmentRepo) ListByWorkItem(_ context.Context, workItemID uuid.UUID) ([]model.Attachment, error) {
	var result []model.Attachment
	for _, a := range m.attachments {
		if a.WorkItemID == workItemID {
			result = append(result, *a)
		}
	}
	return result, nil
}

func (m *mockAttachmentRepo) UpdateComment(_ context.Context, id uuid.UUID, comment string) error {
	a, ok := m.attachments[id]
	if !ok {
		return model.ErrNotFound
	}
	a.Comment = comment
	return nil
}

func (m *mockAttachmentRepo) Delete(_ context.Context, id uuid.UUID) error {
	if _, ok := m.attachments[id]; !ok {
		return model.ErrNotFound
	}
	delete(m.attachments, id)
	return nil
}

// --- Mock time entry repo ---

type mockTimeEntryRepo struct {
	entries map[uuid.UUID]*model.TimeEntry
}

func newMockTimeEntryRepo() *mockTimeEntryRepo {
	return &mockTimeEntryRepo{entries: make(map[uuid.UUID]*model.TimeEntry)}
}

func (m *mockTimeEntryRepo) Create(_ context.Context, entry *model.TimeEntry) error {
	now := time.Now()
	entry.CreatedAt = now
	entry.UpdatedAt = now
	m.entries[entry.ID] = entry
	return nil
}

func (m *mockTimeEntryRepo) GetByID(_ context.Context, id uuid.UUID) (*model.TimeEntry, error) {
	e, ok := m.entries[id]
	if !ok {
		return nil, model.ErrNotFound
	}
	return e, nil
}

func (m *mockTimeEntryRepo) ListByWorkItem(_ context.Context, workItemID uuid.UUID) ([]model.TimeEntry, error) {
	var result []model.TimeEntry
	for _, e := range m.entries {
		if e.WorkItemID == workItemID {
			result = append(result, *e)
		}
	}
	return result, nil
}

func (m *mockTimeEntryRepo) Update(_ context.Context, entry *model.TimeEntry) error {
	if _, ok := m.entries[entry.ID]; !ok {
		return model.ErrNotFound
	}
	entry.UpdatedAt = time.Now()
	m.entries[entry.ID] = entry
	return nil
}

func (m *mockTimeEntryRepo) Delete(_ context.Context, id uuid.UUID) error {
	if _, ok := m.entries[id]; !ok {
		return model.ErrNotFound
	}
	delete(m.entries, id)
	return nil
}

func (m *mockTimeEntryRepo) SumByWorkItem(_ context.Context, workItemID uuid.UUID) (int, error) {
	total := 0
	for _, e := range m.entries {
		if e.WorkItemID == workItemID {
			total += e.DurationSeconds
		}
	}
	return total, nil
}

// --- Mock watcher repo ---

type mockWatcherRepo struct {
	watchers map[uuid.UUID]*model.WorkItemWatcher
}

func newMockWatcherRepo() *mockWatcherRepo {
	return &mockWatcherRepo{watchers: make(map[uuid.UUID]*model.WorkItemWatcher)}
}

func (m *mockWatcherRepo) Create(_ context.Context, w *model.WorkItemWatcher) error {
	for _, existing := range m.watchers {
		if existing.WorkItemID == w.WorkItemID && existing.UserID == w.UserID {
			w.ID = existing.ID
			w.CreatedAt = existing.CreatedAt
			return nil
		}
	}
	w.CreatedAt = time.Now()
	m.watchers[w.ID] = w
	return nil
}

func (m *mockWatcherRepo) Delete(_ context.Context, workItemID, userID uuid.UUID) error {
	for id, w := range m.watchers {
		if w.WorkItemID == workItemID && w.UserID == userID {
			delete(m.watchers, id)
			return nil
		}
	}
	return model.ErrNotFound
}

func (m *mockWatcherRepo) ListByWorkItem(_ context.Context, workItemID uuid.UUID) ([]model.WorkItemWatcherWithUser, error) {
	var result []model.WorkItemWatcherWithUser
	for _, w := range m.watchers {
		if w.WorkItemID == workItemID {
			result = append(result, model.WorkItemWatcherWithUser{
				WorkItemWatcher: *w,
				DisplayName:     "Test User",
				Email:           "test@example.com",
				AddedByName:     "Test User",
			})
		}
	}
	return result, nil
}

func (m *mockWatcherRepo) CountByWorkItem(_ context.Context, workItemID uuid.UUID) (int, error) {
	count := 0
	for _, w := range m.watchers {
		if w.WorkItemID == workItemID {
			count++
		}
	}
	return count, nil
}

func (m *mockWatcherRepo) IsWatching(_ context.Context, workItemID, userID uuid.UUID) (bool, error) {
	for _, w := range m.watchers {
		if w.WorkItemID == workItemID && w.UserID == userID {
			return true, nil
		}
	}
	return false, nil
}

func (m *mockWatcherRepo) ListWatchedItemIDs(_ context.Context, userID uuid.UUID, _ *uuid.UUID) ([]uuid.UUID, error) {
	var result []uuid.UUID
	for _, w := range m.watchers {
		if w.UserID == userID {
			result = append(result, w.WorkItemID)
		}
	}
	return result, nil
}

func (m *mockWatcherRepo) RemoveByProjectID(_ context.Context, _ uuid.UUID) (int, error) {
	return 0, nil
}

// --- Mock storage ---

type mockStorage struct {
	objects map[string][]byte
}

func newMockStorage() *mockStorage {
	return &mockStorage{objects: make(map[string][]byte)}
}

// --- Mock SLA repo ---

type mockSLARepo struct {
	targets map[uuid.UUID]*model.SLAStatusTarget
	elapsed map[string]*model.SLAElapsed // key: "workItemID:statusName"

	listTargetsErr error // returned by ListTargetsByProjects when set
}

func newMockSLARepo() *mockSLARepo {
	return &mockSLARepo{
		targets: make(map[uuid.UUID]*model.SLAStatusTarget),
		elapsed: make(map[string]*model.SLAElapsed),
	}
}

func slaElapsedKey(workItemID uuid.UUID, statusName string) string {
	return workItemID.String() + ":" + statusName
}

func (m *mockSLARepo) ListTargetsByProject(_ context.Context, projectID uuid.UUID) ([]model.SLAStatusTarget, error) {
	var result []model.SLAStatusTarget
	for _, t := range m.targets {
		if t.ProjectID == projectID {
			result = append(result, *t)
		}
	}
	return result, nil
}
func (m *mockSLARepo) ListTargetsByProjects(_ context.Context, projectIDs []uuid.UUID) ([]model.SLAStatusTarget, error) {
	if m.listTargetsErr != nil {
		return nil, m.listTargetsErr
	}
	idSet := make(map[uuid.UUID]bool, len(projectIDs))
	for _, id := range projectIDs {
		idSet[id] = true
	}
	var result []model.SLAStatusTarget
	for _, t := range m.targets {
		if idSet[t.ProjectID] {
			result = append(result, *t)
		}
	}
	return result, nil
}

func (m *mockSLARepo) ListTargetsByProjectAndType(_ context.Context, projectID uuid.UUID, workItemType string, workflowID uuid.UUID) ([]model.SLAStatusTarget, error) {
	var result []model.SLAStatusTarget
	for _, t := range m.targets {
		if t.ProjectID == projectID && t.WorkItemType == workItemType && t.WorkflowID == workflowID {
			result = append(result, *t)
		}
	}
	return result, nil
}
func (m *mockSLARepo) GetTarget(_ context.Context, projectID uuid.UUID, workItemType string, workflowID uuid.UUID, statusName string, priority string) (*model.SLAStatusTarget, error) {
	for _, t := range m.targets {
		if t.ProjectID == projectID && t.WorkItemType == workItemType && t.WorkflowID == workflowID && t.StatusName == statusName && t.Priority == priority {
			return t, nil
		}
	}
	return nil, model.ErrNotFound
}
func (m *mockSLARepo) BulkUpsertTargets(_ context.Context, targets []model.SLAStatusTarget) ([]model.SLAStatusTarget, error) {
	now := time.Now()
	result := make([]model.SLAStatusTarget, len(targets))
	for i, t := range targets {
		t.CreatedAt = now
		t.UpdatedAt = now
		m.targets[t.ID] = &t
		result[i] = t
	}
	return result, nil
}
func (m *mockSLARepo) DeleteTarget(_ context.Context, id uuid.UUID) error {
	delete(m.targets, id)
	return nil
}
func (m *mockSLARepo) DeleteTargetsByTypeAndWorkflow(_ context.Context, projectID uuid.UUID, workItemType string, workflowID uuid.UUID) error {
	for id, t := range m.targets {
		if t.ProjectID == projectID && t.WorkItemType == workItemType && t.WorkflowID == workflowID {
			delete(m.targets, id)
		}
	}
	return nil
}
func (m *mockSLARepo) InitElapsedOnCreate(_ context.Context, workItemID uuid.UUID, statusName string, enteredAt time.Time) error {
	key := slaElapsedKey(workItemID, statusName)
	if _, exists := m.elapsed[key]; exists {
		return nil
	}
	m.elapsed[key] = &model.SLAElapsed{
		WorkItemID:     workItemID,
		StatusName:     statusName,
		ElapsedSeconds: 0,
		LastEnteredAt:  &enteredAt,
	}
	return nil
}
func (m *mockSLARepo) UpsertElapsedOnEnter(_ context.Context, workItemID uuid.UUID, statusName string, now time.Time) error {
	key := slaElapsedKey(workItemID, statusName)
	if e, exists := m.elapsed[key]; exists {
		e.LastEnteredAt = &now
	} else {
		m.elapsed[key] = &model.SLAElapsed{
			WorkItemID:     workItemID,
			StatusName:     statusName,
			ElapsedSeconds: 0,
			LastEnteredAt:  &now,
		}
	}
	return nil
}
func (m *mockSLARepo) UpdateElapsedOnLeave(_ context.Context, workItemID uuid.UUID, statusName string, now time.Time) error {
	key := slaElapsedKey(workItemID, statusName)
	e, exists := m.elapsed[key]
	if !exists || e.LastEnteredAt == nil {
		return nil
	}
	e.ElapsedSeconds += int(now.Sub(*e.LastEnteredAt).Seconds())
	e.LastEnteredAt = nil
	return nil
}
func (m *mockSLARepo) UpdateElapsedOnLeaveWithSeconds(_ context.Context, workItemID uuid.UUID, statusName string, additionalSeconds int) error {
	key := slaElapsedKey(workItemID, statusName)
	e, exists := m.elapsed[key]
	if !exists || e.LastEnteredAt == nil {
		return nil
	}
	e.ElapsedSeconds += additionalSeconds
	e.LastEnteredAt = nil
	return nil
}
func (m *mockSLARepo) GetElapsed(_ context.Context, workItemID uuid.UUID, statusName string) (*model.SLAElapsed, error) {
	key := slaElapsedKey(workItemID, statusName)
	e, exists := m.elapsed[key]
	if !exists {
		return nil, model.ErrNotFound
	}
	return e, nil
}
func (m *mockSLARepo) ListElapsedByWorkItemIDs(_ context.Context, ids []uuid.UUID) ([]model.SLAElapsed, error) {
	idSet := make(map[uuid.UUID]bool, len(ids))
	for _, id := range ids {
		idSet[id] = true
	}
	var result []model.SLAElapsed
	for _, e := range m.elapsed {
		if idSet[e.WorkItemID] {
			result = append(result, *e)
		}
	}
	return result, nil
}

func (m *mockStorage) Put(_ context.Context, key string, reader io.Reader, _ int64, contentType string) (*storage.ObjectInfo, error) {
	data, err := io.ReadAll(reader)
	if err != nil {
		return nil, err
	}
	m.objects[key] = data
	return &storage.ObjectInfo{Key: key, Size: int64(len(data)), ContentType: contentType}, nil
}

func (m *mockStorage) Get(_ context.Context, key string) (io.ReadCloser, *storage.ObjectInfo, error) {
	data, ok := m.objects[key]
	if !ok {
		return nil, nil, fmt.Errorf("object not found")
	}
	return io.NopCloser(bytes.NewReader(data)), &storage.ObjectInfo{Key: key, Size: int64(len(data))}, nil
}

func (m *mockStorage) Delete(_ context.Context, key string) error {
	delete(m.objects, key)
	return nil
}

// --- Test setup ---

func workItemTestSetup(t *testing.T) (*WorkItemHandler, *model.AuthInfo, string) {
	t.Helper()
	h, info, projectKey, _, _ := workItemTestSetupParts(t)
	return h, info, projectKey
}

// workItemTestSetupParts is workItemTestSetup, also handing back the workflow
// and project repos so callers can wire a workflow onto the test project.
func workItemTestSetupParts(t *testing.T) (*WorkItemHandler, *model.AuthInfo, string, *mockWorkflowRepo, *mockProjectRepo) {
	t.Helper()
	return workItemTestSetupWithItemRepoParts(t, newMockWorkItemRepo())
}

// workItemTestSetupWithItemRepo is workItemTestSetup over a caller-owned item
// repo, for tests that inspect what the handler passed down.
func workItemTestSetupWithItemRepo(t *testing.T, itemRepo *mockWorkItemRepo) (*WorkItemHandler, *model.AuthInfo, string) {
	t.Helper()
	h, info, key, _, _ := workItemTestSetupWithItemRepoParts(t, itemRepo)
	return h, info, key
}

// workItemTestSetupWithItemRepoParts is workItemTestSetupParts over a
// caller-owned item repo.
func workItemTestSetupWithItemRepoParts(t *testing.T, itemRepo *mockWorkItemRepo) (*WorkItemHandler, *model.AuthInfo, string, *mockWorkflowRepo, *mockProjectRepo) {
	t.Helper()
	env := newWorkItemTestEnv(t, itemRepo)
	return env.handler, env.info, env.projectKey, env.workflowRepo, env.projectRepo
}

// workItemTestEnv is the work item handler over in-memory repos, with every
// repo exposed for tests that arrange or inspect state below the service.
type workItemTestEnv struct {
	handler      *WorkItemHandler
	info         *model.AuthInfo
	projectKey   string
	projectID    uuid.UUID
	itemRepo     *mockWorkItemRepo
	relationRepo *mockRelationRepo
	projectRepo  *mockProjectRepo
	memberRepo   *mockProjectMemberRepo
	workflowRepo *mockWorkflowRepo
	watcherRepo  *mockWatcherRepo
	eventRepo    *mockWorkItemEventRepo
	commentRepo  *mockCommentRepo
	userRepo     *mockAdminUserRepo
	slaRepo      *mockSLARepo

	typeWorkflowRepo *mockTypeWorkflowRepo
}

// newWorkItemTestEnv builds a handler whose user owns project TEST.
func newWorkItemTestEnv(t *testing.T, itemRepo *mockWorkItemRepo) *workItemTestEnv {
	t.Helper()

	projectRepo := newMockProjectRepo()
	memberRepo := newMockProjectMemberRepo()
	eventRepo := newMockWorkItemEventRepo()
	commentRepo := newMockCommentRepo()
	relationRepo := newMockRelationRepo()

	workflowRepo := newMockWorkflowRepo()
	typeWorkflowRepo := newMockTypeWorkflowRepo()
	queueRepo := newMockQueueRepo()
	milestoneRepo := newMockMilestoneRepo()
	attachRepo := newMockAttachmentRepo()
	timeEntryRepo := newMockTimeEntryRepo()
	slaRepo := newMockSLARepo()
	store := newMockStorage()
	slaSvc := service.NewSLAService(slaRepo, projectRepo, memberRepo, workflowRepo)
	watcherRepo := newMockWatcherRepo()
	userRepo := newMockAdminUserRepo()
	svc := service.NewWorkItemService(
		service.WithWorkItemRepos(itemRepo, eventRepo, commentRepo, relationRepo, attachRepo, timeEntryRepo, watcherRepo),
		service.WithProjectContext(projectRepo, memberRepo, workflowRepo, typeWorkflowRepo, queueRepo, milestoneRepo, userRepo),
		service.WithSLA(slaRepo, slaSvc),
		service.WithStorage(store, 50*1024*1024),
		service.WithDescriptionRevisions(newFakeDescriptionRevisions()),
	)
	h := NewWorkItemHandler(svc, slaSvc, 50*1024*1024, "https://weaver.test")

	info := &model.AuthInfo{
		UserID:     uuid.New(),
		Email:      "user@test.com",
		GlobalRole: model.RoleUser,
	}

	// Create a project and add the user as owner
	project := &model.Project{ID: uuid.New(), Name: "Test Project", Key: "TEST"}
	projectRepo.Create(context.Background(), project)
	itemRepo.projectKeys[project.ID] = project.Key
	memberRepo.Add(context.Background(), &model.ProjectMember{
		ID:        uuid.New(),
		ProjectID: project.ID,
		UserID:    info.UserID,
		Role:      model.ProjectRoleOwner,
	})

	return &workItemTestEnv{
		handler:      h,
		info:         info,
		projectKey:   "TEST",
		projectID:    project.ID,
		itemRepo:     itemRepo,
		relationRepo: relationRepo,
		projectRepo:  projectRepo,
		memberRepo:   memberRepo,
		workflowRepo: workflowRepo,
		watcherRepo:  watcherRepo,
		eventRepo:    eventRepo,
		commentRepo:  commentRepo,
		userRepo:     userRepo,
		slaRepo:      slaRepo,

		typeWorkflowRepo: typeWorkflowRepo,
	}
}

// workItemTestSetupWithWorkflow is workItemTestSetup plus a project default
// workflow, needed by tests that exercise statuses at creation time.
func workItemTestSetupWithWorkflow(t *testing.T) (*WorkItemHandler, *model.AuthInfo, string) {
	t.Helper()

	h, info, projectKey, workflowRepo, projectRepo := workItemTestSetupParts(t)

	wf := &model.Workflow{
		ID:        uuid.New(),
		Name:      "Status Workflow",
		IsDefault: true,
		Statuses: []model.WorkflowStatus{
			{Name: "open", DisplayName: "Open", Category: model.CategoryTodo, Position: 0},
			{Name: "in_progress", DisplayName: "In Progress", Category: model.CategoryInProgress, Position: 1},
			{Name: "done", DisplayName: "Done", Category: model.CategoryDone, Position: 2},
		},
	}
	workflowRepo.Create(context.Background(), wf)

	project, err := projectRepo.GetByKey(context.Background(), projectKey)
	if err != nil {
		t.Fatalf("setup: getting project: %v", err)
	}
	project.DefaultWorkflowID = &wf.ID
	projectRepo.Update(context.Background(), project, nil)

	return h, info, projectKey
}

type workItemSLASetup struct {
	handler    *WorkItemHandler
	info       *model.AuthInfo
	projectKey string
	projectID  uuid.UUID
	slaRepo    *mockSLARepo
}

func workItemTestSetupWithSLA(t *testing.T) *workItemSLASetup {
	t.Helper()

	projectRepo := newMockProjectRepo()
	memberRepo := newMockProjectMemberRepo()
	itemRepo := newMockWorkItemRepo()
	eventRepo := newMockWorkItemEventRepo()
	commentRepo := newMockCommentRepo()
	relationRepo := newMockRelationRepo()

	workflowRepo := newMockWorkflowRepo()
	typeWorkflowRepo := newMockTypeWorkflowRepo()
	queueRepo := newMockQueueRepo()
	milestoneRepo := newMockMilestoneRepo()
	attachRepo := newMockAttachmentRepo()
	timeEntryRepo := newMockTimeEntryRepo()
	slaRepo := newMockSLARepo()
	store := newMockStorage()
	slaSvc := service.NewSLAService(slaRepo, projectRepo, memberRepo, workflowRepo)
	watcherRepo := newMockWatcherRepo()
	svc := service.NewWorkItemService(
		service.WithWorkItemRepos(itemRepo, eventRepo, commentRepo, relationRepo, attachRepo, timeEntryRepo, watcherRepo),
		service.WithProjectContext(projectRepo, memberRepo, workflowRepo, typeWorkflowRepo, queueRepo, milestoneRepo, newMockAdminUserRepo()),
		service.WithSLA(slaRepo, slaSvc),
		service.WithStorage(store, 50*1024*1024),
	)
	h := NewWorkItemHandler(svc, slaSvc, 50*1024*1024, "https://weaver.test")

	info := &model.AuthInfo{
		UserID:     uuid.New(),
		Email:      "user@test.com",
		GlobalRole: model.RoleUser,
	}

	project := &model.Project{ID: uuid.New(), Name: "Test Project", Key: "TEST"}
	projectRepo.Create(context.Background(), project)
	itemRepo.projectKeys[project.ID] = project.Key
	memberRepo.Add(context.Background(), &model.ProjectMember{
		ID:        uuid.New(),
		ProjectID: project.ID,
		UserID:    info.UserID,
		Role:      model.ProjectRoleOwner,
	})

	return &workItemSLASetup{
		handler:    h,
		info:       info,
		projectKey: "TEST",
		projectID:  project.ID,
		slaRepo:    slaRepo,
	}
}

func createTestWorkItem(t *testing.T, h *WorkItemHandler, info *model.AuthInfo, projectKey string) map[string]interface{} {
	t.Helper()
	body := `{"type":"task","title":"Test item","priority":"medium"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/default/projects/"+projectKey+"/items", bytes.NewBufferString(body))
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("projectKey", projectKey)
	ctx := context.WithValue(req.Context(), chi.RouteCtxKey, rctx)
	ctx = model.ContextWithAuthInfo(ctx, info)
	req = req.WithContext(ctx)
	w := httptest.NewRecorder()

	h.Create(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("setup: expected 201 creating work item, got %d: %s", w.Code, w.Body.String())
	}

	var resp map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &resp)
	return resp["data"].(map[string]interface{})
}

// --- Tests ---

func TestCreateWorkItem_Handler_WithStatus(t *testing.T) {
	h, info, projectKey := workItemTestSetupWithWorkflow(t)

	body := `{"type":"task","title":"Already underway","status":"in_progress"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/default/projects/TEST/items", bytes.NewBufferString(body))
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("projectKey", projectKey)
	ctx := context.WithValue(req.Context(), chi.RouteCtxKey, rctx)
	ctx = model.ContextWithAuthInfo(ctx, info)
	req = req.WithContext(ctx)
	w := httptest.NewRecorder()

	h.Create(w, req)

	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", w.Code, w.Body.String())
	}

	var resp map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &resp)
	data := resp["data"].(map[string]interface{})
	if data["status"] != "in_progress" {
		t.Fatalf("expected status 'in_progress', got %v", data["status"])
	}
}

func TestCreateWorkItem_Handler_RejectsClosedStatus(t *testing.T) {
	h, info, projectKey := workItemTestSetupWithWorkflow(t)

	body := `{"type":"task","title":"Born done","status":"done"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/default/projects/TEST/items", bytes.NewBufferString(body))
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("projectKey", projectKey)
	ctx := context.WithValue(req.Context(), chi.RouteCtxKey, rctx)
	ctx = model.ContextWithAuthInfo(ctx, info)
	req = req.WithContext(ctx)
	w := httptest.NewRecorder()

	h.Create(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for a done status, got %d: %s", w.Code, w.Body.String())
	}
}

func TestCreateWorkItem_Handler_Success(t *testing.T) {
	h, info, projectKey := workItemTestSetup(t)

	body := `{"type":"task","title":"Upgrade PostgreSQL","priority":"high"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/default/projects/TEST/items", bytes.NewBufferString(body))
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("projectKey", projectKey)
	ctx := context.WithValue(req.Context(), chi.RouteCtxKey, rctx)
	ctx = model.ContextWithAuthInfo(ctx, info)
	req = req.WithContext(ctx)
	w := httptest.NewRecorder()

	h.Create(w, req)

	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", w.Code, w.Body.String())
	}

	var resp map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &resp)
	data := resp["data"].(map[string]interface{})

	if data["title"] != "Upgrade PostgreSQL" {
		t.Fatalf("expected title 'Upgrade PostgreSQL', got %v", data["title"])
	}
	if data["type"] != "task" {
		t.Fatalf("expected type 'task', got %v", data["type"])
	}
	if data["display_id"] != "TEST-1" {
		t.Fatalf("expected display_id 'TEST-1', got %v", data["display_id"])
	}
	if data["priority"] != "high" {
		t.Fatalf("expected priority 'high', got %v", data["priority"])
	}
}

func TestCreateWorkItem_Handler_MissingTitle(t *testing.T) {
	h, info, projectKey := workItemTestSetup(t)

	body := `{"type":"task"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/default/projects/TEST/items", bytes.NewBufferString(body))
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("projectKey", projectKey)
	ctx := context.WithValue(req.Context(), chi.RouteCtxKey, rctx)
	ctx = model.ContextWithAuthInfo(ctx, info)
	req = req.WithContext(ctx)
	w := httptest.NewRecorder()

	h.Create(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d: %s", w.Code, w.Body.String())
	}
}

func TestCreateWorkItem_Handler_MissingType(t *testing.T) {
	h, info, projectKey := workItemTestSetup(t)

	body := `{"title":"Test"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/default/projects/TEST/items", bytes.NewBufferString(body))
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("projectKey", projectKey)
	ctx := context.WithValue(req.Context(), chi.RouteCtxKey, rctx)
	ctx = model.ContextWithAuthInfo(ctx, info)
	req = req.WithContext(ctx)
	w := httptest.NewRecorder()

	h.Create(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d: %s", w.Code, w.Body.String())
	}
}

func TestCreateWorkItem_Handler_InvalidBody(t *testing.T) {
	h, info, projectKey := workItemTestSetup(t)

	body := `not json`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/default/projects/TEST/items", bytes.NewBufferString(body))
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("projectKey", projectKey)
	ctx := context.WithValue(req.Context(), chi.RouteCtxKey, rctx)
	ctx = model.ContextWithAuthInfo(ctx, info)
	req = req.WithContext(ctx)
	w := httptest.NewRecorder()

	h.Create(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", w.Code)
	}
}

func TestCreateWorkItem_Handler_Unauthenticated(t *testing.T) {
	h, _, _ := workItemTestSetup(t)

	body := `{"type":"task","title":"Test"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/default/projects/TEST/items", bytes.NewBufferString(body))
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("projectKey", "TEST")
	req = req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rctx))
	w := httptest.NewRecorder()

	h.Create(w, req)

	if w.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", w.Code)
	}
}

func TestListWorkItems_Handler_Success(t *testing.T) {
	h, info, projectKey := workItemTestSetup(t)
	createTestWorkItem(t, h, info, projectKey)
	createTestWorkItem(t, h, info, projectKey)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/default/projects/TEST/items", nil)
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("projectKey", projectKey)
	ctx := context.WithValue(req.Context(), chi.RouteCtxKey, rctx)
	ctx = model.ContextWithAuthInfo(ctx, info)
	req = req.WithContext(ctx)
	w := httptest.NewRecorder()

	h.List(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}

	var resp map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &resp)
	data := resp["data"].([]interface{})
	if len(data) != 2 {
		t.Fatalf("expected 2 items, got %d", len(data))
	}

	meta := resp["meta"].(map[string]interface{})
	if meta["total"].(float64) != 2 {
		t.Fatalf("expected total 2, got %v", meta["total"])
	}
}

func TestListWorkItems_Handler_WithFilters(t *testing.T) {
	h, info, projectKey := workItemTestSetup(t)

	// Create a task
	createTestWorkItem(t, h, info, projectKey)

	// Create a bug
	body := `{"type":"bug","title":"A bug"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/default/projects/TEST/items", bytes.NewBufferString(body))
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("projectKey", projectKey)
	ctx := context.WithValue(req.Context(), chi.RouteCtxKey, rctx)
	ctx = model.ContextWithAuthInfo(ctx, info)
	req = req.WithContext(ctx)
	w := httptest.NewRecorder()
	h.Create(w, req)

	// List filtering by type=bug
	req = httptest.NewRequest(http.MethodGet, "/api/v1/default/projects/TEST/items?type=bug", nil)
	rctx = chi.NewRouteContext()
	rctx.URLParams.Add("projectKey", projectKey)
	ctx = context.WithValue(req.Context(), chi.RouteCtxKey, rctx)
	ctx = model.ContextWithAuthInfo(ctx, info)
	req = req.WithContext(ctx)
	w = httptest.NewRecorder()

	h.List(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}

	var resp map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &resp)
	data := resp["data"].([]interface{})
	if len(data) != 1 {
		t.Fatalf("expected 1 bug, got %d items", len(data))
	}
}

func TestGetWorkItem_Handler_Success(t *testing.T) {
	h, info, projectKey := workItemTestSetup(t)
	createTestWorkItem(t, h, info, projectKey)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/default/projects/TEST/items/1", nil)
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("projectKey", projectKey)
	rctx.URLParams.Add("itemNumber", "1")
	ctx := context.WithValue(req.Context(), chi.RouteCtxKey, rctx)
	ctx = model.ContextWithAuthInfo(ctx, info)
	req = req.WithContext(ctx)
	w := httptest.NewRecorder()

	h.Get(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}

	var resp map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &resp)
	data := resp["data"].(map[string]interface{})
	if data["display_id"] != "TEST-1" {
		t.Fatalf("expected display_id 'TEST-1', got %v", data["display_id"])
	}
}

func TestGetWorkItem_Handler_LabelDetailsNeverNull(t *testing.T) {
	h, info, projectKey := workItemTestSetup(t)
	createTestWorkItem(t, h, info, projectKey)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/default/projects/TEST/items/1", nil)
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("projectKey", projectKey)
	rctx.URLParams.Add("itemNumber", "1")
	req = req.WithContext(model.ContextWithAuthInfo(context.WithValue(req.Context(), chi.RouteCtxKey, rctx), info))
	w := httptest.NewRecorder()

	h.Get(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var resp struct {
		Data map[string]json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"labels", "label_details"} {
		if got := string(resp.Data[field]); got != "[]" {
			t.Errorf("%s = %s, want []", field, got)
		}
	}
}

func TestToWorkItemResponse_CopiesLabelDetails(t *testing.T) {
	repoID := uuid.New()
	item := &model.WorkItem{
		Labels: []string{"bug", "weaver/tests"},
		LabelDetails: []model.ItemLabel{
			{ID: uuid.New(), Name: "bug", Color: "#dc2626", Scope: model.LabelScopeGlobal},
			{ID: uuid.New(), Name: "tests", Color: "#16a34a", Scope: model.LabelScopeRepository, RepositoryID: &repoID, RepositoryName: "weaver"},
		},
	}
	resp := toWorkItemResponse(item, "TEST", "https://weaver.test", "default")
	if len(resp.LabelDetails) != 2 || resp.LabelDetails[1].QualifiedName() != "weaver/tests" || resp.Labels[1] != "weaver/tests" {
		t.Errorf("response labels = %v, details = %+v", resp.Labels, resp.LabelDetails)
	}
}

func TestGetWorkItem_Handler_ReturnsURL(t *testing.T) {
	tests := []struct {
		name      string
		namespace string // value of the {namespace} route param
		wantURL   string
	}{
		{
			name:      "default namespace maps to d segment",
			namespace: "default",
			wantURL:   "https://weaver.test/d/projects/TEST/items/1",
		},
		{
			name:      "custom namespace uses slug verbatim",
			namespace: "acme",
			wantURL:   "https://weaver.test/acme/projects/TEST/items/1",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, info, projectKey := workItemTestSetup(t)
			createTestWorkItem(t, h, info, projectKey)

			req := httptest.NewRequest(http.MethodGet, "/api/v1/"+tt.namespace+"/projects/TEST/items/1", nil)
			rctx := chi.NewRouteContext()
			rctx.URLParams.Add("namespace", tt.namespace)
			rctx.URLParams.Add("projectKey", projectKey)
			rctx.URLParams.Add("itemNumber", "1")
			ctx := context.WithValue(req.Context(), chi.RouteCtxKey, rctx)
			ctx = model.ContextWithAuthInfo(ctx, info)
			req = req.WithContext(ctx)
			w := httptest.NewRecorder()

			h.Get(w, req)

			if w.Code != http.StatusOK {
				t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
			}
			var resp map[string]interface{}
			json.Unmarshal(w.Body.Bytes(), &resp)
			data := resp["data"].(map[string]interface{})
			if data["url"] != tt.wantURL {
				t.Fatalf("expected url %q, got %v", tt.wantURL, data["url"])
			}
		})
	}
}

func TestGetWorkItem_Handler_NotFound(t *testing.T) {
	h, info, projectKey := workItemTestSetup(t)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/default/projects/TEST/items/999", nil)
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("projectKey", projectKey)
	rctx.URLParams.Add("itemNumber", "999")
	ctx := context.WithValue(req.Context(), chi.RouteCtxKey, rctx)
	ctx = model.ContextWithAuthInfo(ctx, info)
	req = req.WithContext(ctx)
	w := httptest.NewRecorder()

	h.Get(w, req)

	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", w.Code)
	}
}

func TestGetWorkItem_Handler_InvalidItemNumber(t *testing.T) {
	h, info, projectKey := workItemTestSetup(t)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/default/projects/TEST/items/abc", nil)
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("projectKey", projectKey)
	rctx.URLParams.Add("itemNumber", "abc")
	ctx := context.WithValue(req.Context(), chi.RouteCtxKey, rctx)
	ctx = model.ContextWithAuthInfo(ctx, info)
	req = req.WithContext(ctx)
	w := httptest.NewRecorder()

	h.Get(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", w.Code)
	}
}

// The description limit counts characters, as its message says: text in
// 3-byte characters fits at the limit instead of at a third of it.
func TestWorkItem_Handler_DescriptionLimitCountsCharacters(t *testing.T) {
	h, info, projectKey := workItemTestSetup(t)
	createTestWorkItem(t, h, info, projectKey)
	atLimit := strings.Repeat("漢", model.MaxWorkItemDescriptionLen)

	send := func(method, path, description string, serve http.HandlerFunc) *httptest.ResponseRecorder {
		t.Helper()
		payload, err := json.Marshal(map[string]any{"type": "task", "title": "Long text", "description": description})
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(method, path, bytes.NewReader(payload))
		rctx := chi.NewRouteContext()
		rctx.URLParams.Add("projectKey", projectKey)
		rctx.URLParams.Add("itemNumber", "1")
		ctx := context.WithValue(req.Context(), chi.RouteCtxKey, rctx)
		req = req.WithContext(model.ContextWithAuthInfo(ctx, info))
		w := httptest.NewRecorder()
		serve(w, req)
		return w
	}
	for _, tt := range []struct {
		name, method, path string
		serve              http.HandlerFunc
		okStatus           int
	}{
		{"create", http.MethodPost, "/api/v1/default/projects/TEST/items", h.Create, http.StatusCreated},
		{"update", http.MethodPatch, "/api/v1/default/projects/TEST/items/1", h.Update, http.StatusOK},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if w := send(tt.method, tt.path, atLimit, tt.serve); w.Code != tt.okStatus {
				t.Errorf("exactly the limit in 3-byte characters: status %d, want %d: %.200s", w.Code, tt.okStatus, w.Body.String())
			}
			if w := send(tt.method, tt.path, atLimit+"漢", tt.serve); w.Code != http.StatusBadRequest {
				t.Errorf("one character over: status %d, want 400: %.200s", w.Code, w.Body.String())
			}
		})
	}
}

func TestUpdateWorkItem_Handler_Success(t *testing.T) {
	h, info, projectKey := workItemTestSetup(t)
	createTestWorkItem(t, h, info, projectKey)

	body := `{"title":"Updated title","status":"in_progress"}`
	req := httptest.NewRequest(http.MethodPatch, "/api/v1/default/projects/TEST/items/1", bytes.NewBufferString(body))
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("projectKey", projectKey)
	rctx.URLParams.Add("itemNumber", "1")
	ctx := context.WithValue(req.Context(), chi.RouteCtxKey, rctx)
	ctx = model.ContextWithAuthInfo(ctx, info)
	req = req.WithContext(ctx)
	w := httptest.NewRecorder()

	h.Update(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}

	var resp map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &resp)
	data := resp["data"].(map[string]interface{})
	if data["title"] != "Updated title" {
		t.Fatalf("expected title 'Updated title', got %v", data["title"])
	}
	if data["status"] != "in_progress" {
		t.Fatalf("expected status 'in_progress', got %v", data["status"])
	}
}

// complexityCreate posts a create body and returns the recorder.
func complexityCreate(h *WorkItemHandler, info *model.AuthInfo, projectKey, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/v1/default/projects/"+projectKey+"/items", bytes.NewBufferString(body))
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("projectKey", projectKey)
	req = req.WithContext(model.ContextWithAuthInfo(context.WithValue(req.Context(), chi.RouteCtxKey, rctx), info))
	w := httptest.NewRecorder()
	h.Create(w, req)
	return w
}

// complexityPatch patches item 1 and returns the recorder.
func complexityPatch(h *WorkItemHandler, info *model.AuthInfo, projectKey, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPatch, "/api/v1/default/projects/"+projectKey+"/items/1", bytes.NewBufferString(body))
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("projectKey", projectKey)
	rctx.URLParams.Add("itemNumber", "1")
	req = req.WithContext(model.ContextWithAuthInfo(context.WithValue(req.Context(), chi.RouteCtxKey, rctx), info))
	w := httptest.NewRecorder()
	h.Update(w, req)
	return w
}

func responseData(t *testing.T, w *httptest.ResponseRecorder) map[string]interface{} {
	t.Helper()
	var resp map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decoding %s: %v", w.Body.String(), err)
	}
	data, _ := resp["data"].(map[string]interface{})
	return data
}

func TestCreateWorkItem_Handler_Complexity(t *testing.T) {
	t.Run("a level sets it", func(t *testing.T) {
		h, info, key := workItemTestSetup(t)
		w := complexityCreate(h, info, key, `{"type":"task","title":"x","complexity":"high"}`)
		if w.Code != http.StatusCreated {
			t.Fatalf("expected 201, got %d: %s", w.Code, w.Body.String())
		}
		if got := responseData(t, w)["complexity"]; got != "high" {
			t.Errorf("complexity = %v, want high", got)
		}
	})

	t.Run("a number is a 400 naming the levels, and nothing is created", func(t *testing.T) {
		repo := newMockWorkItemRepo()
		h, info, key := workItemTestSetupWithItemRepo(t, repo)
		w := complexityCreate(h, info, key, `{"type":"task","title":"x","complexity":3}`)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("expected 400, got %d: %s", w.Code, w.Body.String())
		}
		if !strings.Contains(w.Body.String(), "low, medium, high or xhigh") {
			t.Errorf("body %s does not name the levels", w.Body.String())
		}
		if len(repo.items) != 0 {
			t.Errorf("%d items were created", len(repo.items))
		}
	})

	t.Run("an unknown level is a keyed 400, and nothing is created", func(t *testing.T) {
		repo := newMockWorkItemRepo()
		h, info, key := workItemTestSetupWithItemRepo(t, repo)
		w := complexityCreate(h, info, key, `{"type":"task","title":"x","complexity":"extreme"}`)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("expected 400, got %d: %s", w.Code, w.Body.String())
		}
		if got := errorKeyOf(t, w); got != "complexity_invalid" {
			t.Errorf("error_key = %q, want complexity_invalid", got)
		}
		if len(repo.items) != 0 {
			t.Errorf("%d items were created", len(repo.items))
		}
	})

	t.Run("none, or null, leaves it unset", func(t *testing.T) {
		for _, body := range []string{`{"type":"task","title":"x"}`, `{"type":"task","title":"x","complexity":null}`} {
			h, info, key := workItemTestSetup(t)
			w := complexityCreate(h, info, key, body)
			if w.Code != http.StatusCreated {
				t.Fatalf("%s: expected 201, got %d: %s", body, w.Code, w.Body.String())
			}
			if _, has := responseData(t, w)["complexity"]; has {
				t.Errorf("%s: the response has a complexity key", body)
			}
		}
	})
}

func TestUpdateWorkItem_Handler_Complexity(t *testing.T) {
	setup := func(t *testing.T) (*WorkItemHandler, *model.AuthInfo, string) {
		h, info, key := workItemTestSetup(t)
		createTestWorkItem(t, h, info, key)
		return h, info, key
	}

	t.Run("a level sets it and null clears it", func(t *testing.T) {
		h, info, key := setup(t)
		w := complexityPatch(h, info, key, `{"complexity":"medium"}`)
		if w.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
		}
		if got := responseData(t, w)["complexity"]; got != "medium" {
			t.Errorf("complexity = %v, want medium", got)
		}
		w = complexityPatch(h, info, key, `{"complexity":null}`)
		if w.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
		}
		if _, has := responseData(t, w)["complexity"]; has {
			t.Errorf("the response still has a complexity key after null")
		}
	})

	t.Run("a number is a 400 and leaves the item unchanged", func(t *testing.T) {
		h, info, key := setup(t)
		if w := complexityPatch(h, info, key, `{"complexity":"low"}`); w.Code != http.StatusOK {
			t.Fatalf("setting low: %d: %s", w.Code, w.Body.String())
		}
		w := complexityPatch(h, info, key, `{"complexity":2}`)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("expected 400, got %d: %s", w.Code, w.Body.String())
		}
		if !strings.Contains(w.Body.String(), "low, medium, high or xhigh") {
			t.Errorf("body %s does not name the levels", w.Body.String())
		}
		// An unrelated patch reads the item back.
		w = complexityPatch(h, info, key, `{"title":"again"}`)
		if got := responseData(t, w)["complexity"]; got != "low" {
			t.Errorf("complexity = %v after a rejected patch, want low", got)
		}
	})

	t.Run("an unknown level is a keyed 400 that changes nothing and records no event", func(t *testing.T) {
		env := newWorkItemTestEnv(t, newMockWorkItemRepo())
		h, info, key := env.handler, env.info, env.projectKey
		createTestWorkItem(t, h, info, key)
		if w := complexityPatch(h, info, key, `{"complexity":"low"}`); w.Code != http.StatusOK {
			t.Fatalf("setting low: %d: %s", w.Code, w.Body.String())
		}
		events := func() int {
			n := 0
			for _, list := range env.eventRepo.events {
				n += len(list)
			}
			return n
		}
		before := events()

		w := complexityPatch(h, info, key, `{"complexity":"extreme"}`)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("expected 400, got %d: %s", w.Code, w.Body.String())
		}
		if got := errorKeyOf(t, w); got != "complexity_invalid" {
			t.Errorf("error_key = %q, want complexity_invalid", got)
		}
		if after := events(); after != before {
			t.Errorf("the rejected patch recorded %d events", after-before)
		}
		for _, item := range env.itemRepo.items {
			if item.Complexity == nil || *item.Complexity != "low" {
				t.Errorf("complexity = %v after a rejected patch, want low", item.Complexity)
			}
		}
	})
}

func TestDeleteWorkItem_Handler_Success(t *testing.T) {
	h, info, projectKey := workItemTestSetup(t)
	createTestWorkItem(t, h, info, projectKey)

	req := httptest.NewRequest(http.MethodDelete, "/api/v1/default/projects/TEST/items/1", nil)
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("projectKey", projectKey)
	rctx.URLParams.Add("itemNumber", "1")
	ctx := context.WithValue(req.Context(), chi.RouteCtxKey, rctx)
	ctx = model.ContextWithAuthInfo(ctx, info)
	req = req.WithContext(ctx)
	w := httptest.NewRecorder()

	h.Delete(w, req)

	if w.Code != http.StatusNoContent {
		t.Fatalf("expected 204, got %d: %s", w.Code, w.Body.String())
	}
}

func TestDeleteWorkItem_Handler_NotFound(t *testing.T) {
	h, info, projectKey := workItemTestSetup(t)

	req := httptest.NewRequest(http.MethodDelete, "/api/v1/default/projects/TEST/items/999", nil)
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("projectKey", projectKey)
	rctx.URLParams.Add("itemNumber", "999")
	ctx := context.WithValue(req.Context(), chi.RouteCtxKey, rctx)
	ctx = model.ContextWithAuthInfo(ctx, info)
	req = req.WithContext(ctx)
	w := httptest.NewRecorder()

	h.Delete(w, req)

	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", w.Code)
	}
}

// --- Comment Handler Tests ---

func TestCreateComment_Handler_Success(t *testing.T) {
	h, info, projectKey := workItemTestSetup(t)
	createTestWorkItem(t, h, info, projectKey)

	body := `{"body":"This is a comment","visibility":"internal"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/default/projects/TEST/items/1/comments", bytes.NewBufferString(body))
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("projectKey", projectKey)
	rctx.URLParams.Add("itemNumber", "1")
	ctx := context.WithValue(req.Context(), chi.RouteCtxKey, rctx)
	ctx = model.ContextWithAuthInfo(ctx, info)
	req = req.WithContext(ctx)
	w := httptest.NewRecorder()

	h.CreateComment(w, req)

	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", w.Code, w.Body.String())
	}

	var resp map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &resp)
	data := resp["data"].(map[string]interface{})
	if data["body"] != "This is a comment" {
		t.Fatalf("expected body 'This is a comment', got %v", data["body"])
	}
}

func TestCreateComment_Handler_EmptyBody(t *testing.T) {
	h, info, projectKey := workItemTestSetup(t)
	createTestWorkItem(t, h, info, projectKey)

	body := `{"body":""}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/default/projects/TEST/items/1/comments", bytes.NewBufferString(body))
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("projectKey", projectKey)
	rctx.URLParams.Add("itemNumber", "1")
	ctx := context.WithValue(req.Context(), chi.RouteCtxKey, rctx)
	ctx = model.ContextWithAuthInfo(ctx, info)
	req = req.WithContext(ctx)
	w := httptest.NewRecorder()

	h.CreateComment(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d: %s", w.Code, w.Body.String())
	}
}

func TestListComments_Handler_Success(t *testing.T) {
	h, info, projectKey := workItemTestSetup(t)
	createTestWorkItem(t, h, info, projectKey)

	// Create 2 comments
	for i := 0; i < 2; i++ {
		body := fmt.Sprintf(`{"body":"Comment %d"}`, i)
		req := httptest.NewRequest(http.MethodPost, "/api/v1/default/projects/TEST/items/1/comments", bytes.NewBufferString(body))
		rctx := chi.NewRouteContext()
		rctx.URLParams.Add("projectKey", projectKey)
		rctx.URLParams.Add("itemNumber", "1")
		ctx := context.WithValue(req.Context(), chi.RouteCtxKey, rctx)
		ctx = model.ContextWithAuthInfo(ctx, info)
		req = req.WithContext(ctx)
		w := httptest.NewRecorder()
		h.CreateComment(w, req)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/v1/default/projects/TEST/items/1/comments", nil)
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("projectKey", projectKey)
	rctx.URLParams.Add("itemNumber", "1")
	ctx := context.WithValue(req.Context(), chi.RouteCtxKey, rctx)
	ctx = model.ContextWithAuthInfo(ctx, info)
	req = req.WithContext(ctx)
	w := httptest.NewRecorder()

	h.ListComments(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}

	var resp map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &resp)
	data := resp["data"].([]interface{})
	if len(data) != 2 {
		t.Fatalf("expected 2 comments, got %d", len(data))
	}
}

func TestUpdateComment_Handler_Success(t *testing.T) {
	h, info, projectKey := workItemTestSetup(t)
	createTestWorkItem(t, h, info, projectKey)

	// Create a comment
	createBody := `{"body":"Original"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/default/projects/TEST/items/1/comments", bytes.NewBufferString(createBody))
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("projectKey", projectKey)
	rctx.URLParams.Add("itemNumber", "1")
	ctx := context.WithValue(req.Context(), chi.RouteCtxKey, rctx)
	ctx = model.ContextWithAuthInfo(ctx, info)
	req = req.WithContext(ctx)
	w := httptest.NewRecorder()
	h.CreateComment(w, req)

	var createResp map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &createResp)
	commentID := createResp["data"].(map[string]interface{})["id"].(string)

	// Update the comment
	updateBody := `{"body":"Updated"}`
	req = httptest.NewRequest(http.MethodPatch, "/api/v1/default/projects/TEST/items/1/comments/"+commentID, bytes.NewBufferString(updateBody))
	rctx = chi.NewRouteContext()
	rctx.URLParams.Add("projectKey", projectKey)
	rctx.URLParams.Add("itemNumber", "1")
	rctx.URLParams.Add("commentId", commentID)
	ctx = context.WithValue(req.Context(), chi.RouteCtxKey, rctx)
	ctx = model.ContextWithAuthInfo(ctx, info)
	req = req.WithContext(ctx)
	w = httptest.NewRecorder()

	h.UpdateComment(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}

	var updateResp map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &updateResp)
	data := updateResp["data"].(map[string]interface{})
	if data["body"] != "Updated" {
		t.Fatalf("expected body 'Updated', got %v", data["body"])
	}
}

func TestDeleteComment_Handler_Success(t *testing.T) {
	h, info, projectKey := workItemTestSetup(t)
	createTestWorkItem(t, h, info, projectKey)

	// Create a comment
	createBody := `{"body":"To delete"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/default/projects/TEST/items/1/comments", bytes.NewBufferString(createBody))
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("projectKey", projectKey)
	rctx.URLParams.Add("itemNumber", "1")
	ctx := context.WithValue(req.Context(), chi.RouteCtxKey, rctx)
	ctx = model.ContextWithAuthInfo(ctx, info)
	req = req.WithContext(ctx)
	w := httptest.NewRecorder()
	h.CreateComment(w, req)

	var createResp map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &createResp)
	commentID := createResp["data"].(map[string]interface{})["id"].(string)

	// Delete it
	req = httptest.NewRequest(http.MethodDelete, "/api/v1/default/projects/TEST/items/1/comments/"+commentID, nil)
	rctx = chi.NewRouteContext()
	rctx.URLParams.Add("projectKey", projectKey)
	rctx.URLParams.Add("itemNumber", "1")
	rctx.URLParams.Add("commentId", commentID)
	ctx = context.WithValue(req.Context(), chi.RouteCtxKey, rctx)
	ctx = model.ContextWithAuthInfo(ctx, info)
	req = req.WithContext(ctx)
	w = httptest.NewRecorder()

	h.DeleteComment(w, req)

	if w.Code != http.StatusNoContent {
		t.Fatalf("expected 204, got %d: %s", w.Code, w.Body.String())
	}
}

// --- Relation Handler Tests ---

func TestCreateRelation_Handler_Success(t *testing.T) {
	h, info, projectKey := workItemTestSetup(t)
	createTestWorkItem(t, h, info, projectKey) // item 1
	createTestWorkItem(t, h, info, projectKey) // item 2

	body := `{"target_display_id":"TEST-2","relation_type":"blocks"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/default/projects/TEST/items/1/relations", bytes.NewBufferString(body))
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("projectKey", projectKey)
	rctx.URLParams.Add("itemNumber", "1")
	ctx := context.WithValue(req.Context(), chi.RouteCtxKey, rctx)
	ctx = model.ContextWithAuthInfo(ctx, info)
	req = req.WithContext(ctx)
	w := httptest.NewRecorder()

	h.CreateRelation(w, req)

	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", w.Code, w.Body.String())
	}

	var resp map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &resp)
	data := resp["data"].(map[string]interface{})
	if data["relation_type"] != "blocks" {
		t.Fatalf("expected relation_type 'blocks', got %v", data["relation_type"])
	}
	if data["source_display_id"] != "TEST-1" {
		t.Fatalf("expected source_display_id 'TEST-1', got %v", data["source_display_id"])
	}
	if data["target_display_id"] != "TEST-2" {
		t.Fatalf("expected target_display_id 'TEST-2', got %v", data["target_display_id"])
	}
	if data["source_priority"] != "medium" {
		t.Fatalf("expected source_priority 'medium', got %v", data["source_priority"])
	}
	if data["target_priority"] != "medium" {
		t.Fatalf("expected target_priority 'medium', got %v", data["target_priority"])
	}
}

func TestCreateRelation_Handler_MissingFields(t *testing.T) {
	h, info, projectKey := workItemTestSetup(t)
	createTestWorkItem(t, h, info, projectKey)

	body := `{"relation_type":"blocks"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/default/projects/TEST/items/1/relations", bytes.NewBufferString(body))
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("projectKey", projectKey)
	rctx.URLParams.Add("itemNumber", "1")
	ctx := context.WithValue(req.Context(), chi.RouteCtxKey, rctx)
	ctx = model.ContextWithAuthInfo(ctx, info)
	req = req.WithContext(ctx)
	w := httptest.NewRecorder()

	h.CreateRelation(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d: %s", w.Code, w.Body.String())
	}
}

func TestListRelations_Handler_Success(t *testing.T) {
	h, info, projectKey := workItemTestSetup(t)
	createTestWorkItem(t, h, info, projectKey) // item 1
	createTestWorkItem(t, h, info, projectKey) // item 2

	// Create a relation
	body := `{"target_display_id":"TEST-2","relation_type":"blocks"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/default/projects/TEST/items/1/relations", bytes.NewBufferString(body))
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("projectKey", projectKey)
	rctx.URLParams.Add("itemNumber", "1")
	ctx := context.WithValue(req.Context(), chi.RouteCtxKey, rctx)
	ctx = model.ContextWithAuthInfo(ctx, info)
	req = req.WithContext(ctx)
	w := httptest.NewRecorder()
	h.CreateRelation(w, req)

	// List relations
	req = httptest.NewRequest(http.MethodGet, "/api/v1/default/projects/TEST/items/1/relations", nil)
	rctx = chi.NewRouteContext()
	rctx.URLParams.Add("projectKey", projectKey)
	rctx.URLParams.Add("itemNumber", "1")
	ctx = context.WithValue(req.Context(), chi.RouteCtxKey, rctx)
	ctx = model.ContextWithAuthInfo(ctx, info)
	req = req.WithContext(ctx)
	w = httptest.NewRecorder()

	h.ListRelations(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}

	var resp map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &resp)
	data := resp["data"].([]interface{})
	if len(data) != 1 {
		t.Fatalf("expected 1 relation, got %d", len(data))
	}

	// Verify status fields are present in the response
	rel := data[0].(map[string]interface{})
	if _, ok := rel["source_status"]; !ok {
		t.Error("expected source_status field in relation response")
	}
	if _, ok := rel["source_status_category"]; !ok {
		t.Error("expected source_status_category field in relation response")
	}
	if _, ok := rel["target_status"]; !ok {
		t.Error("expected target_status field in relation response")
	}
	if _, ok := rel["target_status_category"]; !ok {
		t.Error("expected target_status_category field in relation response")
	}

	// Verify priority fields are present in the response
	if _, ok := rel["source_priority"]; !ok {
		t.Error("expected source_priority field in relation response")
	}
	if _, ok := rel["target_priority"]; !ok {
		t.Error("expected target_priority field in relation response")
	}
}

func TestDeleteRelation_Handler_Success(t *testing.T) {
	h, info, projectKey := workItemTestSetup(t)
	createTestWorkItem(t, h, info, projectKey) // item 1
	createTestWorkItem(t, h, info, projectKey) // item 2

	// Create a relation
	body := `{"target_display_id":"TEST-2","relation_type":"blocks"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/default/projects/TEST/items/1/relations", bytes.NewBufferString(body))
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("projectKey", projectKey)
	rctx.URLParams.Add("itemNumber", "1")
	ctx := context.WithValue(req.Context(), chi.RouteCtxKey, rctx)
	ctx = model.ContextWithAuthInfo(ctx, info)
	req = req.WithContext(ctx)
	w := httptest.NewRecorder()
	h.CreateRelation(w, req)

	var createResp map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &createResp)
	relationID := createResp["data"].(map[string]interface{})["id"].(string)

	// Delete
	req = httptest.NewRequest(http.MethodDelete, "/api/v1/default/projects/TEST/items/1/relations/"+relationID, nil)
	rctx = chi.NewRouteContext()
	rctx.URLParams.Add("projectKey", projectKey)
	rctx.URLParams.Add("itemNumber", "1")
	rctx.URLParams.Add("relationId", relationID)
	ctx = context.WithValue(req.Context(), chi.RouteCtxKey, rctx)
	ctx = model.ContextWithAuthInfo(ctx, info)
	req = req.WithContext(ctx)
	w = httptest.NewRecorder()

	h.DeleteRelation(w, req)

	if w.Code != http.StatusNoContent {
		t.Fatalf("expected 204, got %d: %s", w.Code, w.Body.String())
	}
}

// --- Event Handler Tests ---

func TestListEvents_Handler_Success(t *testing.T) {
	h, info, projectKey := workItemTestSetup(t)
	createTestWorkItem(t, h, info, projectKey) // creates a "created" event

	req := httptest.NewRequest(http.MethodGet, "/api/v1/default/projects/TEST/items/1/events", nil)
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("projectKey", projectKey)
	rctx.URLParams.Add("itemNumber", "1")
	ctx := context.WithValue(req.Context(), chi.RouteCtxKey, rctx)
	ctx = model.ContextWithAuthInfo(ctx, info)
	req = req.WithContext(ctx)
	w := httptest.NewRecorder()

	h.ListEvents(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}

	var resp map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &resp)
	data := resp["data"].([]interface{})
	if len(data) < 1 {
		t.Fatal("expected at least 1 event")
	}
}

func TestListEvents_Handler_Unauthenticated(t *testing.T) {
	h, _, _ := workItemTestSetup(t)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/default/projects/TEST/items/1/events", nil)
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("projectKey", "TEST")
	rctx.URLParams.Add("itemNumber", "1")
	req = req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rctx))
	w := httptest.NewRecorder()

	h.ListEvents(w, req)

	if w.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", w.Code)
	}
}

// --- SLA enrichment tests ---

func addSLATarget(s *workItemSLASetup, workItemType, statusName, priority string, targetSeconds int) {
	s.slaRepo.targets[uuid.New()] = &model.SLAStatusTarget{
		ID:            uuid.New(),
		ProjectID:     s.projectID,
		WorkItemType:  workItemType,
		WorkflowID:    uuid.New(),
		StatusName:    statusName,
		Priority:      priority,
		TargetSeconds: targetSeconds,
		CalendarMode:  model.CalendarMode24x7,
	}
}

func TestCreateWorkItem_SLAEnriched(t *testing.T) {
	s := workItemTestSetupWithSLA(t)

	// Set up SLA target for task+open (initial status)
	addSLATarget(s, "task", "open", model.PriorityMedium, 3600)

	body := `{"type":"task","title":"SLA Test","priority":"medium"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/default/projects/TEST/items", bytes.NewBufferString(body))
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("projectKey", s.projectKey)
	ctx := context.WithValue(req.Context(), chi.RouteCtxKey, rctx)
	ctx = model.ContextWithAuthInfo(ctx, s.info)
	req = req.WithContext(ctx)
	w := httptest.NewRecorder()

	s.handler.Create(w, req)

	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", w.Code, w.Body.String())
	}

	var resp map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &resp)
	data := resp["data"].(map[string]interface{})

	sla, ok := data["sla"]
	if !ok || sla == nil {
		t.Fatal("expected sla field in response, got nil")
	}

	slaMap := sla.(map[string]interface{})
	if slaMap["target_seconds"].(float64) != 3600 {
		t.Fatalf("expected target_seconds 3600, got %v", slaMap["target_seconds"])
	}
	if slaMap["status"].(string) != "on_track" {
		t.Fatalf("expected status on_track, got %v", slaMap["status"])
	}
}

func TestCreateWorkItem_NoSLATarget(t *testing.T) {
	s := workItemTestSetupWithSLA(t)

	// No SLA targets configured

	body := `{"type":"task","title":"No SLA","priority":"medium"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/default/projects/TEST/items", bytes.NewBufferString(body))
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("projectKey", s.projectKey)
	ctx := context.WithValue(req.Context(), chi.RouteCtxKey, rctx)
	ctx = model.ContextWithAuthInfo(ctx, s.info)
	req = req.WithContext(ctx)
	w := httptest.NewRecorder()

	s.handler.Create(w, req)

	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", w.Code, w.Body.String())
	}

	var resp map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &resp)
	data := resp["data"].(map[string]interface{})

	// sla should be absent (omitempty) or nil
	if sla, ok := data["sla"]; ok && sla != nil {
		t.Fatalf("expected no sla field, got %v", sla)
	}
}

func TestListWorkItems_SLAEnriched(t *testing.T) {
	s := workItemTestSetupWithSLA(t)

	// Set up SLA target for task+open
	addSLATarget(s, "task", "open", model.PriorityMedium, 7200)

	// Create two items
	createTestWorkItem(t, s.handler, s.info, s.projectKey)
	createTestWorkItem(t, s.handler, s.info, s.projectKey)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/default/projects/TEST/items", nil)
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("projectKey", s.projectKey)
	ctx := context.WithValue(req.Context(), chi.RouteCtxKey, rctx)
	ctx = model.ContextWithAuthInfo(ctx, s.info)
	req = req.WithContext(ctx)
	w := httptest.NewRecorder()

	s.handler.List(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}

	var resp map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &resp)
	data := resp["data"].([]interface{})

	if len(data) != 2 {
		t.Fatalf("expected 2 items, got %d", len(data))
	}

	// Both items should have SLA info
	for i, raw := range data {
		item := raw.(map[string]interface{})
		sla, ok := item["sla"]
		if !ok || sla == nil {
			t.Fatalf("item %d: expected sla field, got nil", i)
		}
		slaMap := sla.(map[string]interface{})
		if slaMap["target_seconds"].(float64) != 7200 {
			t.Fatalf("item %d: expected target_seconds 7200, got %v", i, slaMap["target_seconds"])
		}
	}
}

func TestGetWorkItem_SLAEnriched(t *testing.T) {
	s := workItemTestSetupWithSLA(t)

	addSLATarget(s, "task", "open", model.PriorityMedium, 1800)

	// Create an item
	created := createTestWorkItem(t, s.handler, s.info, s.projectKey)
	itemNum := int(created["item_number"].(float64))

	req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/v1/default/projects/TEST/items/%d", itemNum), nil)
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("projectKey", s.projectKey)
	rctx.URLParams.Add("itemNumber", strconv.Itoa(itemNum))
	ctx := context.WithValue(req.Context(), chi.RouteCtxKey, rctx)
	ctx = model.ContextWithAuthInfo(ctx, s.info)
	req = req.WithContext(ctx)
	w := httptest.NewRecorder()

	s.handler.Get(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}

	var resp map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &resp)
	data := resp["data"].(map[string]interface{})

	sla, ok := data["sla"]
	if !ok || sla == nil {
		t.Fatal("expected sla field in get response")
	}
	slaMap := sla.(map[string]interface{})
	if slaMap["target_seconds"].(float64) != 1800 {
		t.Fatalf("expected target_seconds 1800, got %v", slaMap["target_seconds"])
	}
	if slaMap["status"].(string) != "on_track" {
		t.Fatalf("expected on_track, got %v", slaMap["status"])
	}
}

func TestUpdateWorkItem_SLAEnriched(t *testing.T) {
	s := workItemTestSetupWithSLA(t)

	addSLATarget(s, "task", "open", model.PriorityMedium, 3600)

	created := createTestWorkItem(t, s.handler, s.info, s.projectKey)
	itemNum := int(created["item_number"].(float64))

	body := `{"title":"Updated Title"}`
	req := httptest.NewRequest(http.MethodPatch, fmt.Sprintf("/api/v1/default/projects/TEST/items/%d", itemNum), bytes.NewBufferString(body))
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("projectKey", s.projectKey)
	rctx.URLParams.Add("itemNumber", strconv.Itoa(itemNum))
	ctx := context.WithValue(req.Context(), chi.RouteCtxKey, rctx)
	ctx = model.ContextWithAuthInfo(ctx, s.info)
	req = req.WithContext(ctx)
	w := httptest.NewRecorder()

	s.handler.Update(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}

	var resp map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &resp)
	data := resp["data"].(map[string]interface{})

	if data["title"] != "Updated Title" {
		t.Fatalf("expected updated title, got %v", data["title"])
	}

	sla, ok := data["sla"]
	if !ok || sla == nil {
		t.Fatal("expected sla field in update response")
	}
	slaMap := sla.(map[string]interface{})
	if slaMap["target_seconds"].(float64) != 3600 {
		t.Fatalf("expected target_seconds 3600, got %v", slaMap["target_seconds"])
	}
}

func TestListWorkItems_MixedSLA(t *testing.T) {
	s := workItemTestSetupWithSLA(t)

	// Only set SLA for bug type, not task
	addSLATarget(s, "bug", "open", model.PriorityHigh, 3600)

	// Create a task (no SLA)
	createTestWorkItem(t, s.handler, s.info, s.projectKey)

	// Create a bug (has SLA)
	body := `{"type":"bug","title":"Bug with SLA","priority":"high"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/default/projects/TEST/items", bytes.NewBufferString(body))
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("projectKey", s.projectKey)
	ctx := context.WithValue(req.Context(), chi.RouteCtxKey, rctx)
	ctx = model.ContextWithAuthInfo(ctx, s.info)
	req = req.WithContext(ctx)
	w := httptest.NewRecorder()
	s.handler.Create(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", w.Code, w.Body.String())
	}

	// List all items
	req = httptest.NewRequest(http.MethodGet, "/api/v1/default/projects/TEST/items", nil)
	rctx = chi.NewRouteContext()
	rctx.URLParams.Add("projectKey", s.projectKey)
	ctx = context.WithValue(req.Context(), chi.RouteCtxKey, rctx)
	ctx = model.ContextWithAuthInfo(ctx, s.info)
	req = req.WithContext(ctx)
	w = httptest.NewRecorder()

	s.handler.List(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}

	var resp map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &resp)
	data := resp["data"].([]interface{})

	if len(data) != 2 {
		t.Fatalf("expected 2 items, got %d", len(data))
	}

	// Check that bug has SLA and task does not
	hasSLA := 0
	noSLA := 0
	for _, raw := range data {
		item := raw.(map[string]interface{})
		if sla, ok := item["sla"]; ok && sla != nil {
			hasSLA++
		} else {
			noSLA++
		}
	}
	if hasSLA != 1 {
		t.Fatalf("expected 1 item with SLA, got %d", hasSLA)
	}
	if noSLA != 1 {
		t.Fatalf("expected 1 item without SLA, got %d", noSLA)
	}
}

func TestListWorkItems_PerPrioritySLA(t *testing.T) {
	s := workItemTestSetupWithSLA(t)

	// Set different SLA targets for different priorities of the same type
	addSLATarget(s, "task", "open", model.PriorityMedium, 7200) // 2h for medium
	addSLATarget(s, "task", "open", model.PriorityHigh, 3600)   // 1h for high

	// Create a medium-priority task
	createTestWorkItem(t, s.handler, s.info, s.projectKey)

	// Create a high-priority task
	body := `{"type":"task","title":"High priority task","priority":"high"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/default/projects/TEST/items", bytes.NewBufferString(body))
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("projectKey", s.projectKey)
	ctx := context.WithValue(req.Context(), chi.RouteCtxKey, rctx)
	ctx = model.ContextWithAuthInfo(ctx, s.info)
	req = req.WithContext(ctx)
	w := httptest.NewRecorder()
	s.handler.Create(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", w.Code, w.Body.String())
	}

	// List all items
	req = httptest.NewRequest(http.MethodGet, "/api/v1/default/projects/TEST/items", nil)
	rctx = chi.NewRouteContext()
	rctx.URLParams.Add("projectKey", s.projectKey)
	ctx = context.WithValue(req.Context(), chi.RouteCtxKey, rctx)
	ctx = model.ContextWithAuthInfo(ctx, s.info)
	req = req.WithContext(ctx)
	w = httptest.NewRecorder()

	s.handler.List(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}

	var resp map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &resp)
	data := resp["data"].([]interface{})

	if len(data) != 2 {
		t.Fatalf("expected 2 items, got %d", len(data))
	}

	// Both items should have SLA, but with different target_seconds
	targets := map[float64]bool{}
	for _, raw := range data {
		item := raw.(map[string]interface{})
		sla, ok := item["sla"]
		if !ok || sla == nil {
			t.Fatal("expected sla field on all items")
		}
		slaMap := sla.(map[string]interface{})
		targets[slaMap["target_seconds"].(float64)] = true
	}
	if !targets[3600] || !targets[7200] {
		t.Fatalf("expected targets 3600 and 7200, got %v", targets)
	}
}

func TestListWorkItems_NoPrioritySLAMismatch(t *testing.T) {
	s := workItemTestSetupWithSLA(t)

	// Only set SLA for critical priority
	addSLATarget(s, "task", "open", model.PriorityCritical, 1800)

	// Create a medium-priority task — should NOT match the critical SLA target
	createTestWorkItem(t, s.handler, s.info, s.projectKey)

	// List items
	req := httptest.NewRequest(http.MethodGet, "/api/v1/default/projects/TEST/items", nil)
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("projectKey", s.projectKey)
	ctx := context.WithValue(req.Context(), chi.RouteCtxKey, rctx)
	ctx = model.ContextWithAuthInfo(ctx, s.info)
	req = req.WithContext(ctx)
	w := httptest.NewRecorder()

	s.handler.List(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}

	var resp map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &resp)
	data := resp["data"].([]interface{})

	if len(data) != 1 {
		t.Fatalf("expected 1 item, got %d", len(data))
	}

	item := data[0].(map[string]interface{})
	sla, ok := item["sla"]
	if ok && sla != nil {
		t.Fatal("expected no SLA for medium-priority item when only critical SLA is configured")
	}
}

// --- Time entry handler tests ---

func TestCreateTimeEntry_Handler_Success(t *testing.T) {
	h, info, projectKey := workItemTestSetup(t)
	createTestWorkItem(t, h, info, projectKey)

	body := `{"started_at":"2025-01-15T10:00:00Z","duration_seconds":3600,"description":"worked on stuff"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/default/projects/TEST/items/1/time-entries", bytes.NewBufferString(body))
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("projectKey", projectKey)
	rctx.URLParams.Add("itemNumber", "1")
	ctx := context.WithValue(req.Context(), chi.RouteCtxKey, rctx)
	ctx = model.ContextWithAuthInfo(ctx, info)
	req = req.WithContext(ctx)
	w := httptest.NewRecorder()

	h.CreateTimeEntry(w, req)

	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", w.Code, w.Body.String())
	}

	var resp map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &resp)
	data := resp["data"].(map[string]interface{})
	if data["duration_seconds"].(float64) != 3600 {
		t.Fatalf("expected duration 3600, got %v", data["duration_seconds"])
	}
	if data["description"] != "worked on stuff" {
		t.Fatalf("expected description, got %v", data["description"])
	}
}

func TestCreateTimeEntry_Handler_InvalidDuration(t *testing.T) {
	h, info, projectKey := workItemTestSetup(t)
	createTestWorkItem(t, h, info, projectKey)

	body := `{"started_at":"2025-01-15T10:00:00Z","duration_seconds":0}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/default/projects/TEST/items/1/time-entries", bytes.NewBufferString(body))
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("projectKey", projectKey)
	rctx.URLParams.Add("itemNumber", "1")
	ctx := context.WithValue(req.Context(), chi.RouteCtxKey, rctx)
	ctx = model.ContextWithAuthInfo(ctx, info)
	req = req.WithContext(ctx)
	w := httptest.NewRecorder()

	h.CreateTimeEntry(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d: %s", w.Code, w.Body.String())
	}
}

func TestListTimeEntries_Handler_Success(t *testing.T) {
	h, info, projectKey := workItemTestSetup(t)
	createTestWorkItem(t, h, info, projectKey)

	// Create a time entry first
	body := `{"started_at":"2025-01-15T10:00:00Z","duration_seconds":1800}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/default/projects/TEST/items/1/time-entries", bytes.NewBufferString(body))
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("projectKey", projectKey)
	rctx.URLParams.Add("itemNumber", "1")
	ctx := context.WithValue(req.Context(), chi.RouteCtxKey, rctx)
	ctx = model.ContextWithAuthInfo(ctx, info)
	req = req.WithContext(ctx)
	w := httptest.NewRecorder()
	h.CreateTimeEntry(w, req)

	// List
	req = httptest.NewRequest(http.MethodGet, "/api/v1/default/projects/TEST/items/1/time-entries", nil)
	rctx = chi.NewRouteContext()
	rctx.URLParams.Add("projectKey", projectKey)
	rctx.URLParams.Add("itemNumber", "1")
	ctx = context.WithValue(req.Context(), chi.RouteCtxKey, rctx)
	ctx = model.ContextWithAuthInfo(ctx, info)
	req = req.WithContext(ctx)
	w = httptest.NewRecorder()

	h.ListTimeEntries(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}

	var resp map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &resp)
	data := resp["data"].(map[string]interface{})
	entries := data["entries"].([]interface{})
	if len(entries) != 1 {
		t.Fatalf("expected 1 entry, got %d", len(entries))
	}
	if data["total_logged_seconds"].(float64) != 1800 {
		t.Fatalf("expected total 1800, got %v", data["total_logged_seconds"])
	}
}

func TestDeleteTimeEntry_Handler_Success(t *testing.T) {
	h, info, projectKey := workItemTestSetup(t)
	createTestWorkItem(t, h, info, projectKey)

	// Create a time entry
	body := `{"started_at":"2025-01-15T10:00:00Z","duration_seconds":3600}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/default/projects/TEST/items/1/time-entries", bytes.NewBufferString(body))
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("projectKey", projectKey)
	rctx.URLParams.Add("itemNumber", "1")
	ctx := context.WithValue(req.Context(), chi.RouteCtxKey, rctx)
	ctx = model.ContextWithAuthInfo(ctx, info)
	req = req.WithContext(ctx)
	w := httptest.NewRecorder()
	h.CreateTimeEntry(w, req)

	var createResp map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &createResp)
	entryID := createResp["data"].(map[string]interface{})["id"].(string)

	// Delete
	req = httptest.NewRequest(http.MethodDelete, "/api/v1/default/projects/TEST/items/1/time-entries/"+entryID, nil)
	rctx = chi.NewRouteContext()
	rctx.URLParams.Add("projectKey", projectKey)
	rctx.URLParams.Add("itemNumber", "1")
	rctx.URLParams.Add("timeEntryId", entryID)
	ctx = context.WithValue(req.Context(), chi.RouteCtxKey, rctx)
	ctx = model.ContextWithAuthInfo(ctx, info)
	req = req.WithContext(ctx)
	w = httptest.NewRecorder()

	h.DeleteTimeEntry(w, req)

	if w.Code != http.StatusNoContent {
		t.Fatalf("expected 204, got %d: %s", w.Code, w.Body.String())
	}
}

// --- Label filters ---

func listWithQuery(t *testing.T, query string) (*mockWorkItemRepo, *httptest.ResponseRecorder) {
	t.Helper()
	itemRepo := newMockWorkItemRepo()
	h, info, projectKey := workItemTestSetupWithItemRepo(t, itemRepo)
	w := httptest.NewRecorder()
	h.List(w, srRequest(http.MethodGet, "/?"+query, "", info, map[string]string{"projectKey": projectKey}))
	return itemRepo, w
}

// listWithItemChecks is listWithQuery with the item checks feature on, which
// the has_problems filter needs to reach the repository.
func listWithItemChecks(t *testing.T, query string) (*mockWorkItemRepo, *httptest.ResponseRecorder) {
	t.Helper()
	itemRepo := newMockWorkItemRepo()
	env := newWorkItemTestEnv(t, itemRepo)
	env.handler.items.SetItemFindings(&findingStoreFake{})
	env.handler.items.SetItemCheckCache(service.NewFeatureFlagCache(model.SettingFeatureItemChecks, time.Hour, findingFlags(true)))
	w := httptest.NewRecorder()
	env.handler.List(w, srRequest(http.MethodGet, "/?"+query, "", env.info, map[string]string{"projectKey": env.projectKey}))
	return itemRepo, w
}

func TestListWorkItems_ComplexityFilter(t *testing.T) {
	t.Run("levels and the none sentinel", func(t *testing.T) {
		itemRepo, w := listWithQuery(t, "complexity=low,+none,high")
		if w.Code != http.StatusOK {
			t.Fatalf("status %d: %s", w.Code, w.Body.String())
		}
		f := itemRepo.lastFilter
		if f == nil || !slices.Equal(f.Complexities, []string{"low", "high"}) || !f.ComplexityNone {
			t.Errorf("filter = %+v, want Complexities [low high] and ComplexityNone", f)
		}
	})
	t.Run("rejects an unknown level", func(t *testing.T) {
		itemRepo, w := listWithQuery(t, "complexity=extreme")
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "invalid complexity parameter") {
			t.Errorf("status %d, body %s, want 400 invalid complexity parameter", w.Code, w.Body.String())
		}
		if itemRepo.lastFilter != nil {
			t.Error("the request reached the repository")
		}
	})
	t.Run("sorts by complexity", func(t *testing.T) {
		itemRepo, w := listWithQuery(t, "sort=complexity&order=asc")
		if w.Code != http.StatusOK {
			t.Fatalf("status %d: %s", w.Code, w.Body.String())
		}
		if itemRepo.lastFilter == nil || itemRepo.lastFilter.Sort != "complexity" {
			t.Errorf("filter = %+v, want Sort complexity", itemRepo.lastFilter)
		}
	})
}

func TestListWorkItems_HasProblemsFilter(t *testing.T) {
	for query, want := range map[string]bool{"has_problems=true": true, "has_problems=false": false, "": false} {
		t.Run("accepts "+query, func(t *testing.T) {
			itemRepo, w := listWithItemChecks(t, query)
			if w.Code != http.StatusOK {
				t.Fatalf("status %d: %s", w.Code, w.Body.String())
			}
			if itemRepo.lastFilter == nil || itemRepo.lastFilter.HasProblems != want {
				t.Errorf("filter = %+v, want HasProblems %v", itemRepo.lastFilter, want)
			}
		})
	}
	for _, v := range []string{"1", "yes"} {
		t.Run("rejects "+v, func(t *testing.T) {
			itemRepo, w := listWithItemChecks(t, "has_problems="+v)
			if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "invalid has_problems parameter") {
				t.Errorf("status %d, body %s, want 400 invalid has_problems parameter", w.Code, w.Body.String())
			}
			if itemRepo.lastFilter != nil {
				t.Error("the request reached the repository")
			}
		})
	}
}

func TestListWorkItems_LabelFilters(t *testing.T) {
	id := uuid.New()
	itemRepo, w := listWithQuery(t, "labels_all="+id.String()+",+Bug+,,&labels_any=Weaver/API&labels_none=wontfix,%20")
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	f := itemRepo.lastFilter
	if f == nil {
		t.Fatal("repo List not called")
	}
	if got := f.LabelsAll; len(got.IDs) != 1 || got.IDs[0] != id || !slices.Equal(got.Names, []string{"Bug"}) {
		t.Errorf("LabelsAll = %+v, want id %s and [Bug] (names as typed)", got, id)
	}
	if got := f.LabelsAny; len(got.IDs) != 0 || !slices.Equal(got.Names, []string{"Weaver/API"}) {
		t.Errorf("LabelsAny = %+v, want [Weaver/API]", got)
	}
	if got := f.LabelsNone; len(got.IDs) != 0 || !slices.Equal(got.Names, []string{"wontfix"}) {
		t.Errorf("LabelsNone = %+v, want [wontfix]", got)
	}
}

func TestListWorkItems_NoLabelFiltersLeavesListsEmpty(t *testing.T) {
	itemRepo, w := listWithQuery(t, "labels_all=,+,")
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	f := itemRepo.lastFilter
	if !f.LabelsAll.Empty() || !f.LabelsAny.Empty() || !f.LabelsNone.Empty() {
		t.Errorf("filter = %+v, want empty label lists", f)
	}
}

func TestListWorkItems_LabelAlias(t *testing.T) {
	itemRepo, w := listWithQuery(t, "label=a,b")
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	if got := itemRepo.lastFilter.LabelsAll.Names; !slices.Equal(got, []string{"a", "b"}) {
		t.Errorf("LabelsAll.Names = %v, want [a b]", got)
	}

	_, w = listWithQuery(t, "label=a&labels_all=b")
	if w.Code != http.StatusBadRequest {
		t.Fatalf("both params: status %d, want 400: %s", w.Code, w.Body.String())
	}
	if !bytes.Contains(w.Body.Bytes(), []byte("cannot use both 'label' and 'labels_all' parameters")) {
		t.Errorf("body = %s, want the both-params message", w.Body.String())
	}
}

func TestListWorkItems_LabelFilterTooLong(t *testing.T) {
	names := func(n int) string {
		parts := make([]string, n)
		for i := range parts {
			parts[i] = "l" + strconv.Itoa(i)
		}
		return strings.Join(parts, ",")
	}
	for _, param := range []string{"labels_all", "labels_any", "labels_none", "label"} {
		_, w := listWithQuery(t, param+"="+names(maxLabelFilterEntries+1))
		if w.Code != http.StatusBadRequest {
			t.Errorf("%s with %d entries: status %d, want 400", param, maxLabelFilterEntries+1, w.Code)
		} else if !bytes.Contains(w.Body.Bytes(), []byte("too many labels in filter (max 50)")) {
			t.Errorf("%s: body = %s, want the cap message", param, w.Body.String())
		}
	}
	itemRepo, w := listWithQuery(t, "labels_all="+names(maxLabelFilterEntries))
	if w.Code != http.StatusOK {
		t.Fatalf("exactly %d entries: status %d: %s", maxLabelFilterEntries, w.Code, w.Body.String())
	}
	if n := len(itemRepo.lastFilter.LabelsAll.Names); n != maxLabelFilterEntries {
		t.Errorf("names = %d, want %d", n, maxLabelFilterEntries)
	}
}

func TestParseLabelFilterList(t *testing.T) {
	id := uuid.New()
	got, msg := parseLabelFilterList(" Bug , " + id.String() + ",,ÜNÏ ,50%_off")
	if msg != "" {
		t.Fatalf("message = %q", msg)
	}
	if len(got.IDs) != 1 || got.IDs[0] != id {
		t.Errorf("IDs = %v, want [%s]", got.IDs, id)
	}
	// Names go to the query as typed; Postgres lower-cases both sides.
	if want := []string{"Bug", "ÜNÏ", "50%_off"}; !slices.Equal(got.Names, want) {
		t.Errorf("Names = %v, want %v", got.Names, want)
	}
}

// Only the canonical 36-character form is an id; any other spelling of a UUID
// is a name, as the item write paths and the web app treat it.
func TestParseLabelFilterList_OnlyCanonicalIDs(t *testing.T) {
	id := uuid.New()
	hex := strings.ReplaceAll(id.String(), "-", "")
	got, msg := parseLabelFilterList(hex + ",{" + id.String() + "},urn:uuid:" + id.String() + "," + strings.ToUpper(id.String()))
	if msg != "" {
		t.Fatalf("message = %q", msg)
	}
	if len(got.IDs) != 1 || got.IDs[0] != id {
		t.Errorf("IDs = %v, want only the upper-case canonical [%s]", got.IDs, id)
	}
	if want := []string{hex, "{" + id.String() + "}", "urn:uuid:" + id.String()}; !slices.Equal(got.Names, want) {
		t.Errorf("Names = %v, want %v", got.Names, want)
	}
}

func TestGlobalItems_LabelFilters(t *testing.T) {
	e := newGlobalTestEnv(t)
	id := uuid.New()
	w := e.get(t, "?labels_all="+id.String()+",Bug&labels_any=weaver/api&labels_none=wontfix", true)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", w.Code, w.Body.String())
	}
	f := e.itemRepo.lastFilter
	if len(f.LabelsAll.IDs) != 1 || f.LabelsAll.IDs[0] != id || !slices.Equal(f.LabelsAll.Names, []string{"Bug"}) ||
		!slices.Equal(f.LabelsAny.Names, []string{"weaver/api"}) || !slices.Equal(f.LabelsNone.Names, []string{"wontfix"}) {
		t.Errorf("filter = %+v / %+v / %+v", f.LabelsAll, f.LabelsAny, f.LabelsNone)
	}

	w = e.get(t, "?label=a,b", true)
	if w.Code != http.StatusOK || !slices.Equal(e.itemRepo.lastFilter.LabelsAll.Names, []string{"a", "b"}) {
		t.Errorf("alias: status %d, LabelsAll = %+v", w.Code, e.itemRepo.lastFilter.LabelsAll)
	}
	if w = e.get(t, "?label=a&labels_all=b", true); w.Code != http.StatusBadRequest {
		t.Errorf("both params: status %d, want 400", w.Code)
	}
	if w = e.get(t, "?labels_none="+strings.Repeat("x,", maxLabelFilterEntries+1)+"y", true); w.Code != http.StatusBadRequest {
		t.Errorf("too many: status %d, want 400", w.Code)
	}
}

// --- Agent users ---

// serveItem sends one request from the env's user to a route under project
// TEST's items.
func (e *workItemTestEnv) serveItem(h http.HandlerFunc, method, suffix, path, body string) *httptest.ResponseRecorder {
	return serveAs(e.info, h, method, "/projects/{projectKey}/items"+suffix, "/projects/TEST/items"+path, body)
}

// createPlainItem creates an item with no assignee and no watchers.
func (e *workItemTestEnv) createPlainItem(t *testing.T) *model.WorkItem {
	t.Helper()
	w := e.serveItem(e.handler.Create, http.MethodPost, "", "", `{"type":"task","title":"Item"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("setup: %d %s", w.Code, w.Body.String())
	}
	item, err := e.itemRepo.GetByProjectAndNumber(context.Background(), e.projectID, 1)
	if err != nil {
		t.Fatalf("setup: %v", err)
	}
	return item
}

func TestCreateItem_AgentAssignee_Refused(t *testing.T) {
	env := newWorkItemTestEnv(t, newMockWorkItemRepo())
	agent := addAgentMember(t, env.userRepo, env.memberRepo, env.projectID)

	w := env.serveItem(env.handler.Create, http.MethodPost, "", "",
		`{"type":"task","title":"Item","assignee_id":"`+agent.ID.String()+`"}`)

	assertAgentRefusal(t, w, "agent_not_assignable")
	if len(env.itemRepo.items) != 0 {
		t.Errorf("stored %d items, want none", len(env.itemRepo.items))
	}
}

// An agent that is not a member gets the answer any non-member gets.
func TestCreateItem_NonMemberAgentAssignee_AnsweredAsNonMember(t *testing.T) {
	env := newWorkItemTestEnv(t, newMockWorkItemRepo())
	agent := addTestAgentUser(env.userRepo, true)

	w := env.serveItem(env.handler.Create, http.MethodPost, "", "",
		`{"type":"task","title":"Item","assignee_id":"`+agent.ID.String()+`"}`)

	assertAgentRefusal(t, w, "")
}

func TestUpdateItem_AgentAssignee_Refused(t *testing.T) {
	env := newWorkItemTestEnv(t, newMockWorkItemRepo())
	agent := addAgentMember(t, env.userRepo, env.memberRepo, env.projectID)
	item := env.createPlainItem(t)
	events := len(env.eventRepo.events[item.ID])

	w := env.serveItem(env.handler.Update, http.MethodPatch, "/{itemNumber}", "/1", `{"assignee_id":"`+agent.ID.String()+`"}`)

	assertAgentRefusal(t, w, "agent_not_assignable")
	if got := env.itemRepo.items[item.ID].AssigneeID; got != nil {
		t.Errorf("assignee %s, want none", got)
	}
	if got := len(env.eventRepo.events[item.ID]); got != events {
		t.Errorf("recorded %d events, want %d", got, events)
	}
}

func TestUpdateItem_PersonAssignee_Unchanged(t *testing.T) {
	env := newWorkItemTestEnv(t, newMockWorkItemRepo())
	person := addTestUser(env.userRepo, model.RoleUser, true)
	person.Kind = model.UserKindPerson
	if err := env.memberRepo.Add(context.Background(), &model.ProjectMember{
		ID: uuid.New(), ProjectID: env.projectID, UserID: person.ID, Role: model.ProjectRoleMember,
	}); err != nil {
		t.Fatalf("adding member: %v", err)
	}
	item := env.createPlainItem(t)

	w := env.serveItem(env.handler.Update, http.MethodPatch, "/{itemNumber}", "/1", `{"assignee_id":"`+person.ID.String()+`"}`)

	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s, want 200", w.Code, w.Body.String())
	}
	if got := env.itemRepo.items[item.ID].AssigneeID; got == nil || *got != person.ID {
		t.Errorf("assignee %v, want %s", got, person.ID)
	}
}

func TestCreateItem_AgentWatcher_Refused(t *testing.T) {
	env := newWorkItemTestEnv(t, newMockWorkItemRepo())
	agent := addAgentMember(t, env.userRepo, env.memberRepo, env.projectID)

	w := env.serveItem(env.handler.Create, http.MethodPost, "", "",
		`{"type":"task","title":"Item","watcher_ids":["`+agent.ID.String()+`"]}`)

	assertAgentRefusal(t, w, "agent_user_not_allowed")
	if len(env.itemRepo.items) != 0 || len(env.watcherRepo.watchers) != 0 {
		t.Errorf("stored %d items and %d watchers, want none", len(env.itemRepo.items), len(env.watcherRepo.watchers))
	}
}

func TestAddWatcher_Agent_Refused(t *testing.T) {
	env := newWorkItemTestEnv(t, newMockWorkItemRepo())
	agent := addAgentMember(t, env.userRepo, env.memberRepo, env.projectID)
	env.createPlainItem(t)

	w := env.serveItem(env.handler.AddWatcher, http.MethodPost, "/{itemNumber}/watchers", "/1/watchers",
		`{"user_id":"`+agent.ID.String()+`"}`)

	assertAgentRefusal(t, w, "agent_user_not_allowed")
	if len(env.watcherRepo.watchers) != 0 {
		t.Errorf("stored %d watchers, want none", len(env.watcherRepo.watchers))
	}
}

// An agent can't toggle its own watch, on or off.
func TestToggleWatch_AgentCaller_Refused(t *testing.T) {
	env := newWorkItemTestEnv(t, newMockWorkItemRepo())
	agent := addAgentMember(t, env.userRepo, env.memberRepo, env.projectID)
	item := env.createPlainItem(t)
	events := len(env.eventRepo.events[item.ID])
	toggle := func() *httptest.ResponseRecorder {
		return serveAs(agentAuth(agent.ID), env.handler.ToggleWatch, http.MethodPost,
			"/projects/{projectKey}/items/{itemNumber}/watch", "/projects/TEST/items/1/watch", "")
	}

	assertAgentRefusal(t, toggle(), "agent_user_not_allowed")
	if len(env.watcherRepo.watchers) != 0 {
		t.Errorf("stored %d watchers, want none", len(env.watcherRepo.watchers))
	}

	watch := &model.WorkItemWatcher{ID: uuid.New(), WorkItemID: item.ID, UserID: agent.ID, AddedBy: agent.ID}
	if err := env.watcherRepo.Create(context.Background(), watch); err != nil {
		t.Fatalf("seeding watcher: %v", err)
	}
	assertAgentRefusal(t, toggle(), "agent_user_not_allowed")
	if len(env.watcherRepo.watchers) != 1 {
		t.Errorf("stored %d watchers, want the seeded one kept", len(env.watcherRepo.watchers))
	}
	if got := len(env.eventRepo.events[item.ID]); got != events {
		t.Errorf("recorded %d events, want %d", got, events)
	}
}

// An item's events name an agent actor as an agent, and its reporter does too.
func TestWorkItemHandlers_MarkAgentActorAndReporter(t *testing.T) {
	env := newWorkItemTestEnv(t, newMockWorkItemRepo())
	createTestWorkItem(t, env.handler, env.info, env.projectKey)

	get := func(serve http.HandlerFunc) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/api/v1/default/projects/TEST/items/1", nil)
		rctx := chi.NewRouteContext()
		rctx.URLParams.Add("projectKey", env.projectKey)
		rctx.URLParams.Add("itemNumber", "1")
		req = req.WithContext(model.ContextWithAuthInfo(context.WithValue(req.Context(), chi.RouteCtxKey, rctx), env.info))
		w := httptest.NewRecorder()
		serve(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
		}
		return w
	}
	mark := func(kind, icon string) {
		t.Helper()
		events := decodeDataAs[[]map[string]any](t, get(env.handler.ListEvents))
		if len(events) == 0 {
			t.Fatal("expected the created event")
		}
		requireUserMark(t, events[0]["actor"].(map[string]any), "", kind, icon)
		requireUserMark(t, decodeDataAs[map[string]any](t, get(env.handler.Get)), "reporter_", kind, icon)
	}

	// A user the join says nothing about reads as a person.
	mark("person", "")

	env.eventRepo.actors = map[uuid.UUID]model.User{env.info.UserID: {DisplayName: "Builder", Kind: model.UserKindAgent, AgentIcon: "wrench"}}
	for _, item := range env.itemRepo.byProjectNum {
		item.ReporterKind, item.ReporterAgentIcon = model.UserKindAgent, "wrench"
	}
	mark("agent", "wrench")
}
