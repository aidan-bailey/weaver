package service

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

// ItemFindingsReader reads the open item-check findings an item shows, for an
// agent session's starting prompt. It answers with none while item checks are
// off, and without a query.
type ItemFindingsReader struct {
	store ItemFindingStore
	flag  *FeatureFlagCache
}

// NewItemFindingsReader returns a reader over store, gated by the
// feature_item_checks flag cache. Either may be nil: the reader then reads
// nothing.
func NewItemFindingsReader(store ItemFindingStore, flag *FeatureFlagCache) *ItemFindingsReader {
	return &ItemFindingsReader{store: store, flag: flag}
}

// OpenFindings lists the item's open findings (ListForItem with includeDismissed
// false) when the store and flag are set and the flag is on; otherwise an empty
// slice and no query.
func (r *ItemFindingsReader) OpenFindings(ctx context.Context, itemID uuid.UUID) ([]model.ItemFinding, error) {
	if r.store == nil || r.flag == nil || !r.flag.isEnabled(ctx) {
		return []model.ItemFinding{}, nil
	}
	findings, err := r.store.ListForItem(ctx, itemID, false)
	if err != nil {
		return nil, fmt.Errorf("listing open findings: %w", err)
	}
	return findings, nil
}
