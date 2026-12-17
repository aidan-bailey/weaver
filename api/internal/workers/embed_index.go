package workers

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog"

	"github.com/aidan-bailey/weaver/internal/model"
)

// embedIndexer is the minimal interface for the indexer service.
type embedIndexer interface {
	IndexEntity(ctx context.Context, entityType string, entityID uuid.UUID, projectID *uuid.UUID) error
	DeleteEmbedding(ctx context.Context, entityType string, entityID uuid.UUID) error
	BackfillAll(ctx context.Context) (int64, error)
}

// featureFlagChecker reads system settings to check feature flags.
type featureFlagChecker interface {
	Get(ctx context.Context, key string) (*model.SystemSetting, error)
}

// isSemanticSearchEnabled checks the feature flag from system settings.
func isSemanticSearchEnabled(ctx context.Context, settings featureFlagChecker) bool {
	setting, err := settings.Get(ctx, model.SettingFeatureSemanticSearch)
	if err != nil {
		return false
	}
	var enabled bool
	if err := json.Unmarshal(setting.Value, &enabled); err != nil {
		return false
	}
	return enabled
}

// EmbedIndexTask processes embed.index events to generate embeddings.
type EmbedIndexTask struct {
	indexer  embedIndexer
	settings featureFlagChecker
	logger   zerolog.Logger
	marker   itemCheckMarker // nil: no item checks
}

// NewEmbedIndexTask creates a new EmbedIndexTask.
func NewEmbedIndexTask(indexer embedIndexer, settings featureFlagChecker, logger zerolog.Logger) *EmbedIndexTask {
	return &EmbedIndexTask{indexer: indexer, settings: settings, logger: logger}
}

// SetItemChecks makes the task tell m about each work item and comment it
// indexes, so their item checks are queued once the embedding is current.
func (t *EmbedIndexTask) SetItemChecks(m itemCheckMarker) { t.marker = m }

// Name returns the task name used as the NATS subject suffix.
func (t *EmbedIndexTask) Name() string { return "embed.index" }

// Execute processes an embed index event.
func (t *EmbedIndexTask) Execute(ctx context.Context, payload []byte) error {
	if !isSemanticSearchEnabled(ctx, t.settings) {
		return nil // Feature disabled — silently discard
	}

	var evt model.EmbedIndexEvent
	if err := json.Unmarshal(payload, &evt); err != nil {
		t.logger.Error().Err(err).Msg("invalid embed index event payload")
		return nil // Bad payload — no point retrying
	}

	if err := t.indexer.IndexEntity(ctx, evt.EntityType, evt.EntityID, evt.ProjectID); err != nil {
		return err // Retryable error
	}
	// Indexing and marking are both safe to repeat, so a marker error redelivers.
	if err := markItemChecks(ctx, t.marker, evt.EntityType, evt.EntityID); err != nil {
		return err
	}

	t.logger.Debug().
		Str("entity_type", evt.EntityType).
		Str("entity_id", evt.EntityID.String()).
		Msg("embedding indexed")
	return nil
}

// EmbedDeleteTask processes embed.delete events to remove embeddings.
type EmbedDeleteTask struct {
	indexer  embedIndexer
	settings featureFlagChecker
	logger   zerolog.Logger
	marker   itemCheckMarker // nil: no item checks
}

// NewEmbedDeleteTask creates a new EmbedDeleteTask.
func NewEmbedDeleteTask(indexer embedIndexer, settings featureFlagChecker, logger zerolog.Logger) *EmbedDeleteTask {
	return &EmbedDeleteTask{indexer: indexer, settings: settings, logger: logger}
}

// SetItemChecks makes the task tell m about each work item and comment whose
// embedding it deletes, so the checks that named them are queued again.
func (t *EmbedDeleteTask) SetItemChecks(m itemCheckMarker) { t.marker = m }

// Name returns the task name used as the NATS subject suffix.
func (t *EmbedDeleteTask) Name() string { return "embed.delete" }

// Execute processes an embed delete event.
func (t *EmbedDeleteTask) Execute(ctx context.Context, payload []byte) error {
	if !isSemanticSearchEnabled(ctx, t.settings) {
		return nil
	}

	var evt model.EmbedDeleteEvent
	if err := json.Unmarshal(payload, &evt); err != nil {
		t.logger.Error().Err(err).Msg("invalid embed delete event payload")
		return nil
	}

	if err := t.indexer.DeleteEmbedding(ctx, evt.EntityType, evt.EntityID); err != nil {
		return err
	}
	if err := markItemChecks(ctx, t.marker, evt.EntityType, evt.EntityID); err != nil {
		return err
	}

	t.logger.Debug().
		Str("entity_type", evt.EntityType).
		Str("entity_id", evt.EntityID.String()).
		Msg("embedding deleted")
	return nil
}

// EmbedBackfillTask processes embed.backfill events to index all existing entities.
type EmbedBackfillTask struct {
	indexer  embedIndexer
	settings featureFlagChecker
	logger   zerolog.Logger
	marker   itemCheckMarker // nil: no item checks

	// markBackoff is the wait before each retry of the marker; one more
	// attempt than it has entries is made.
	markBackoff []time.Duration
}

// embedBackfillMarkBackoff is how long the backfill task waits between its
// attempts to queue the item checks: a failed mark must not redo the backfill.
var embedBackfillMarkBackoff = []time.Duration{200 * time.Millisecond, time.Second}

// NewEmbedBackfillTask creates a new EmbedBackfillTask.
func NewEmbedBackfillTask(indexer embedIndexer, settings featureFlagChecker, logger zerolog.Logger) *EmbedBackfillTask {
	return &EmbedBackfillTask{indexer: indexer, settings: settings, logger: logger, markBackoff: embedBackfillMarkBackoff}
}

// SetItemChecks makes the task tell m when the backfill has finished, so every
// open item is queued for a check against the rebuilt embeddings.
func (t *EmbedBackfillTask) SetItemChecks(m itemCheckMarker) { t.marker = m }

// Name returns the task name used as the NATS subject suffix.
func (t *EmbedBackfillTask) Name() string { return "embed.backfill" }

// Execute runs the full backfill process.
func (t *EmbedBackfillTask) Execute(ctx context.Context, _ []byte) error {
	if !isSemanticSearchEnabled(ctx, t.settings) {
		return nil
	}

	t.logger.Info().Msg("starting embedding backfill")

	total, err := t.indexer.BackfillAll(ctx)
	if err != nil {
		t.logger.Error().Err(err).Msg("embedding backfill failed")
		return err
	}

	t.logger.Info().Int64("total_indexed", total).Msg("embedding backfill completed")
	if t.marker != nil {
		return t.markRebuilt(ctx)
	}
	return nil
}

// markRebuilt queues the item checks once the backfill is done. A failure is
// retried in place, because the redelivery that follows a returned error
// embeds every item again; the error is returned once the attempts are spent,
// as the last resort, since backfilling and marking are both safe to repeat.
func (t *EmbedBackfillTask) markRebuilt(ctx context.Context) error {
	for attempt := 0; ; attempt++ {
		err := t.marker.EmbeddingsRebuilt(ctx)
		if err == nil || attempt >= len(t.markBackoff) {
			return err
		}
		t.logger.Warn().Err(err).Int("attempt", attempt+1).Msg("queueing item checks after the embedding backfill failed; retrying")
		wait := time.NewTimer(t.markBackoff[attempt])
		select {
		case <-ctx.Done():
			wait.Stop()
			return err
		case <-wait.C:
		}
	}
}
