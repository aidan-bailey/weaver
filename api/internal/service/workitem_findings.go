package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/model"
)

// ItemFindingStore is what the work item service reads and changes of the
// findings item checks store.
type ItemFindingStore interface {
	ListForItem(ctx context.Context, itemID uuid.UUID, includeDismissed bool) ([]model.ItemFinding, error)
	GetForItem(ctx context.Context, itemID, findingID uuid.UUID) (*model.ItemFinding, error)
	CountOpen(ctx context.Context, itemIDs []uuid.UUID) (map[uuid.UUID]int, error)
	Dismiss(ctx context.Context, findingID uuid.UUID, userID *uuid.UUID, now time.Time) (bool, error)
	Restore(ctx context.Context, findingID uuid.UUID) (model.FindingRestoreResult, error)
}

// SetItemFindings configures the store of item check findings. The findings
// API and the open count on items stay off until it, and the item-checks
// feature flag cache, are set and the flag is on.
func (s *WorkItemService) SetItemFindings(store ItemFindingStore) { s.findings = store }

// itemChecksOn reports whether findings are served: a store, the flag cache
// and the feature_item_checks flag on.
func (s *WorkItemService) itemChecksOn(ctx context.Context) bool {
	return s.findings != nil && s.itemCheckCache != nil && s.itemCheckCache.isEnabled(ctx)
}

// ListFindings lists the findings the item shows, open ones first; dismissed
// ones only with includeDismissed. It is empty (not nil) with the feature off.
func (s *WorkItemService) ListFindings(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, includeDismissed bool) ([]model.ItemFinding, error) {
	project, err := s.projects.GetByKey(ctx, projectKey)
	if err != nil {
		return nil, err
	}
	if err := s.requireMembership(ctx, info, project.ID); err != nil {
		return nil, err
	}
	item, err := s.items.GetByProjectAndNumber(ctx, project.ID, itemNumber)
	if err != nil {
		return nil, err
	}
	if !s.itemChecksOn(ctx) {
		return []model.ItemFinding{}, nil
	}
	findings, err := s.findings.ListForItem(ctx, item.ID, includeDismissed)
	if err != nil {
		return nil, fmt.Errorf("listing findings: %w", err)
	}
	if findings == nil {
		findings = []model.ItemFinding{}
	}
	return findings, nil
}

// DismissFinding dismisses a finding the item shows, as the caller. A finding
// that is already dismissed is left as it is and records no event.
func (s *WorkItemService) DismissFinding(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, findingID uuid.UUID) error {
	return s.changeFinding(ctx, info, projectKey, itemNumber, findingID, "finding_dismissed",
		func(ctx context.Context) (bool, map[string]interface{}, error) {
			var by *uuid.UUID
			if !info.IsSystemKey() {
				uid := info.UserID
				by = &uid
			}
			changed, err := s.findings.Dismiss(ctx, findingID, by, time.Now().UTC())
			return changed, nil, err
		})
}

// RestoreFinding restores a dismissed finding the item shows. A dismissed
// finding nobody reports is deleted instead, and its event carries "removed":
// true. A finding that is not dismissed is left as it is and records no event.
func (s *WorkItemService) RestoreFinding(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, findingID uuid.UUID) error {
	return s.changeFinding(ctx, info, projectKey, itemNumber, findingID, "finding_restored",
		func(ctx context.Context) (bool, map[string]interface{}, error) {
			result, err := s.findings.Restore(ctx, findingID)
			if err != nil {
				return false, nil, err
			}
			switch result {
			case model.FindingRestored:
				return true, nil, nil
			case model.FindingRestoreRemoved:
				return true, map[string]interface{}{"removed": true}, nil
			}
			return false, nil, nil
		})
}

// changeFinding is what dismiss and restore share: the role check, the
// feature check, the finding lookup through the item, the change, and, when
// the change did something, the item's event, with any metadata the change
// adds.
func (s *WorkItemService) changeFinding(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, findingID uuid.UUID, eventType string, change func(context.Context) (bool, map[string]interface{}, error)) error {
	project, err := s.projects.GetByKey(ctx, projectKey)
	if err != nil {
		return err
	}
	if err := s.requireRole(ctx, info, project.ID,
		model.ProjectRoleOwner, model.ProjectRoleAdmin, model.ProjectRoleMember); err != nil {
		return err
	}
	item, err := s.items.GetByProjectAndNumber(ctx, project.ID, itemNumber)
	if err != nil {
		return err
	}
	if !s.itemChecksOn(ctx) {
		return model.ErrNotFound
	}
	finding, err := s.findings.GetForItem(ctx, item.ID, findingID)
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return model.ErrNotFound
		}
		return fmt.Errorf("reading finding: %w", err)
	}
	changed, extra, err := change(ctx)
	if err != nil {
		return fmt.Errorf("changing finding: %w", err)
	}
	if !changed {
		return nil
	}
	// The other item's display ID; a self_stale finding names the item itself.
	other := finding.Other.DisplayID
	if other == "" {
		other = fmt.Sprintf("%s-%d", finding.Other.ProjectKey, finding.Other.ItemNumber)
	}
	metadata := map[string]interface{}{
		"finding_id": finding.ID.String(),
		"kind":       finding.Kind,
		"other":      other,
	}
	for k, v := range extra {
		metadata[k] = v
	}
	s.recordEventWithMetadata(ctx, item.ID, info, eventType, model.VisibilityInternal, metadata)
	return nil
}

// fillOpenFindingsCounts sets OpenFindingsCount on items from one CountOpen
// query, when item checks are on. An error is logged and leaves the counts at
// zero, so a read never fails for it.
func (s *WorkItemService) fillOpenFindingsCounts(ctx context.Context, items []model.WorkItem) {
	if len(items) == 0 || !s.itemChecksOn(ctx) {
		return
	}
	ids := make([]uuid.UUID, len(items))
	for i := range items {
		ids[i] = items[i].ID
	}
	counts, err := s.findings.CountOpen(ctx, ids)
	if err != nil {
		log.Ctx(ctx).Warn().Err(err).Msg("failed to count open findings")
		return
	}
	for i := range items {
		items[i].OpenFindingsCount = counts[items[i].ID]
	}
}
