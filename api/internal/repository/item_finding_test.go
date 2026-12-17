package repository

import (
	"strings"
	"testing"
)

// The finding queries run only against Postgres; these tests pin the clauses
// their guarantees rest on, and the TestDB_ItemFindings_* tests run them.

// A check's report must not undo a user's dismissal: the upsert leaves
// dismissed_at, dismissed_by and the other side's mark alone.
func TestItemFindingUpsertQuery_Shape(t *testing.T) {
	requireShape(t, "itemFindingUpsertQuery", itemFindingUpsertQuery, []string{"ON CONFLICT (kind, item_a_id, item_b_id)"})
	if strings.Contains(itemFindingUpsertQuery, "dismissed_at =") {
		t.Error("itemFindingUpsertQuery sets dismissed_at: a new report would undo a dismissal")
	}
	if strings.Contains(itemFindingUpsertQuery, "dismissed_by =") {
		t.Error("itemFindingUpsertQuery sets dismissed_by: a new report would undo a dismissal")
	}
}

// A finding nobody reports is deleted, unless a user dismissed it: the
// dismissal stays so the same report does not come back.
func TestItemFindingOrphanDeleteQuery_Shape(t *testing.T) {
	requireShape(t, "itemFindingOrphanDeleteQuery", itemFindingOrphanDeleteQuery,
		[]string{"NOT reported_by_a", "NOT reported_by_b", "dismissed_at IS NULL"})
}

// The three reads share the shown-item rules: the showing item is open, the
// other item is live, and only both-ways kinds show on the b item.
func TestItemFindingShownQuery_Shape(t *testing.T) {
	requireShape(t, "itemFindingShownQuery", itemFindingShownQuery,
		[]string{"category IN ('todo', 'in_progress')", "o.deleted_at IS NULL", "'duplicate', 'overlap', 'conflict'"})
	for name, q := range map[string]string{
		"itemFindingListQuery": itemFindingListQuery, "itemFindingGetQuery": itemFindingGetQuery, "itemFindingCountQuery": itemFindingCountQuery,
	} {
		requireShape(t, name, q, []string{itemFindingShownQuery})
	}
}

// The lock selects only the queue row's own columns: a join would be read
// before the wait, and stale after it.
func TestItemCheckLockQuery_Shape(t *testing.T) {
	requireShape(t, "itemCheckLockQuery", itemCheckLockQuery, []string{"FOR UPDATE"})
	if strings.Contains(itemCheckLockQuery, "JOIN") {
		t.Error("itemCheckLockQuery joins another table")
	}
}

// Restore clears a dismissal only while some item reports the finding, then
// deletes a dismissed finding nobody reports; the clearing runs first, so a
// check's report that lands between the two is not deleted.
func TestItemFindingRestoreQueries_Shape(t *testing.T) {
	requireShape(t, "itemFindingRestoreQuery", itemFindingRestoreQuery,
		[]string{"SET dismissed_at = NULL, dismissed_by = NULL", "dismissed_at IS NOT NULL", "(reported_by_a OR reported_by_b)"})
	requireShape(t, "itemFindingRestoreDeleteQuery", itemFindingRestoreDeleteQuery,
		[]string{"DELETE FROM item_findings", "dismissed_at IS NOT NULL", "NOT reported_by_a", "NOT reported_by_b"})
}

// The backfill locks the queue rows in item order, as the first statement of
// its transaction, so it holds no finding row while it waits for a check.
func TestItemCheckBackfillLockQuery_Shape(t *testing.T) {
	requireShape(t, "itemCheckBackfillLockQuery", itemCheckBackfillLockQuery,
		[]string{"FROM item_check_queue", "ORDER BY work_item_id FOR UPDATE"})
}

// The unmark, the sweep and a forget lock the item's findings first, in the
// order ApplyCheck upserts them: item a, item b, then kind compared bytewise.
// Two transactions that lock shared rows in different orders deadlock only
// when their statements interleave just so, which no test can arrange
// deterministically, so the order is pinned here; the TestDB_ItemFindings_*
// tests run the statements that take it.
func TestItemFindingLockQuery_Shape(t *testing.T) {
	requireShape(t, "itemFindingLockQuery", itemFindingLockQuery,
		[]string{"item_a_id = $1::uuid OR item_b_id = $1::uuid", `ORDER BY item_a_id, item_b_id, kind COLLATE "C" FOR UPDATE`})
}
