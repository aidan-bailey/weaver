package service

import (
	"context"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/model"
)

// publishItemCheckMark publishes one item_check.mark event naming the work
// items whose relations or parents changed, so the worker queues their checks,
// if item checks are on. It drops uuid.Nil and repeated IDs. Best-effort: a
// publish error is logged and not returned, so a write never fails for it.
func publishItemCheckMark(ctx context.Context, publisher EventPublisher, cache *FeatureFlagCache, ids ...uuid.UUID) {
	if publisher == nil || cache == nil {
		return
	}
	seen := make(map[uuid.UUID]bool, len(ids))
	distinct := make([]uuid.UUID, 0, len(ids))
	for _, id := range ids {
		if id == uuid.Nil || seen[id] {
			continue
		}
		seen[id] = true
		distinct = append(distinct, id)
	}
	if len(distinct) == 0 || !cache.isEnabled(ctx) {
		return
	}
	if err := publisher.Publish(model.SubjectItemCheckMark, model.ItemCheckMarkEvent{WorkItemIDs: distinct}); err != nil {
		log.Ctx(ctx).Warn().Err(err).
			Int("work_items", len(distinct)).
			Msg("failed to publish item_check.mark event")
	}
}

// SetItemCheckCache configures the feature flag cache for item checks.
func (s *WorkItemService) SetItemCheckCache(cache *FeatureFlagCache) { s.itemCheckCache = cache }
