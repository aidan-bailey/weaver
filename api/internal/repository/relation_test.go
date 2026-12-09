package repository

import (
	"strings"
	"testing"
)

// These queries run only against Postgres, which no Go test here reaches; the
// E2E suite (test/e2e/tests/workitems/dependencies-api.spec.ts) proves their
// results. This test pins the shape each must keep: both link spellings come
// from the blocking_edges view, and "open" means not done or cancelled.
func TestBlockingQueries_ReadTheViews(t *testing.T) {
	queries := map[string]string{
		"blockingEdgeExists": blockingEdgeExistsQuery,
		"blockingPath":       blockingPathExistsQuery,
		"listOpenBlockers":   listOpenBlockersQuery,
		"listUnblockedBy":    listUnblockedByQuery,
		"blockerSummaries":   blockerSummariesQuery,
		"subItemSummaries":   subItemSummariesQuery,
	}
	for name, q := range queries {
		if !strings.Contains(q, "blocking_edges") {
			t.Errorf("%s: does not read blocking_edges", name)
		}
	}

	for name, q := range map[string]string{
		"listOpenBlockers": listOpenBlockersQuery,
		"listUnblockedBy":  listUnblockedByQuery,
		"blockerSummaries": blockerSummariesQuery,
		"subItemSummaries": subItemSummariesQuery,
	} {
		if !strings.Contains(q, "NOT IN ('done', 'cancelled')") {
			t.Errorf("%s: missing the open-category check", name)
		}
		if !strings.Contains(q, "work_item_categories") {
			t.Errorf("%s: does not read work_item_categories", name)
		}
	}

	if !strings.Contains(blockingPathExistsQuery, "WITH RECURSIVE") {
		t.Error("blockingPath: not a recursive walk")
	}
	if strings.Contains(blockingPathExistsQuery, "UNION ALL") || !strings.Contains(blockingPathExistsQuery, "UNION") {
		t.Error("blockingPath: must use UNION, not UNION ALL, so existing cycles terminate")
	}
	if strings.Contains(blockingPathExistsQuery, "category") {
		t.Error("blockingPath: must walk every edge whatever the items' status")
	}

	for _, want := range []string{"sw.deleted_at IS NULL", "tw.deleted_at IS NULL", "sp.deleted_at IS NULL", "tp.deleted_at IS NULL"} {
		if !strings.Contains(relationsWithDetailsQuery, want) {
			t.Errorf("relationsWithDetails: missing %q, so deleted blockers show on the item page", want)
		}
	}

	// The progress rollup must not change: total and completed keep their
	// exact expressions.
	for _, want := range []string{
		"COUNT(*)::int",
		"COUNT(*) FILTER (WHERE ws.category IN ('done', 'cancelled'))::int",
	} {
		if !strings.Contains(subItemSummariesQuery, want) {
			t.Errorf("subItemSummaries: progress expression %q changed", want)
		}
	}
}

// The query runs only against Postgres; test/e2e/tests/workitems/graph-view.spec.ts proves its results.
func TestRelationsTouchingItemsQuery_Shape(t *testing.T) {
	requireAll(t, "relationsTouchingItems", relationsTouchingItemsQuery,
		"r.source_id = ANY($1)", "r.target_id = ANY($1)",
		"sw.deleted_at IS NULL", "tw.deleted_at IS NULL",
		"sp.deleted_at IS NULL", "tp.deleted_at IS NULL",
		"COALESCE(sn.slug, 'default')", "COALESCE(tn.slug, 'default')",
		"work_item_categories",
		"ORDER BY r.created_at ASC, r.id ASC",
	)
}
