package repository

import (
	"strings"
	"testing"
)

// The item-check queries run only against Postgres; these tests pin the
// clauses their guarantees rest on, and the TestDB_ItemCheck_* tests run them.

func TestItemCheckMarkDueQuery_Shape(t *testing.T) {
	requireShape(t, "itemCheckMarkDueQuery", itemCheckMarkDueQuery, []string{
		"c.category IN ('todo', 'in_progress')", "ON CONFLICT (work_item_id)",
		"seq = item_check_queue.seq + 1", "LEAST(", "attempts = 0", "next_attempt_at = NULL",
		"first_change_at = COALESCE(item_check_queue.first_change_at, EXCLUDED.first_change_at)",
	})
}

func TestItemCheckClaimQuery_Shape(t *testing.T) {
	requireShape(t, "itemCheckClaimQuery", itemCheckClaimQuery, []string{
		"due_at <= $1", "leased_until IS NULL OR leased_until < $1",
		"next_attempt_at IS NULL OR next_attempt_at <= $1",
		"FOR UPDATE SKIP LOCKED", "ORDER BY due_at",
	})
}

func TestItemCheckNearestQuery_Shape(t *testing.T) {
	common := []string{"WITH c AS MATERIALIZED (", "<=>", "e.entity_type = 'work_item'", "wi.deleted_at IS NULL", "e.entity_id <> $1"}
	requireShape(t, "itemCheckNearestAnyQuery", itemCheckNearestAnyQuery, common)
	requireShape(t, "itemCheckNearestOpenQuery", itemCheckNearestOpenQuery,
		append([]string{"category IN ('todo', 'in_progress')"}, common...))
	if strings.Contains(itemCheckNearestAnyQuery, "work_item_categories") {
		t.Error("itemCheckNearestAnyQuery filters on the status category")
	}
}

// A mark that lands during a check bumps seq; Retry and GiveUp then leave what
// the mark set (attempts, next attempt, due and first-change times) alone.
func TestItemCheckRetryAndGiveUpQueries_Shape(t *testing.T) {
	guard := []string{"attempts = CASE WHEN seq = $2::bigint THEN $3::int ELSE attempts END", "leased_until = NULL", "last_error = "}
	requireShape(t, "itemCheckRetryQuery", itemCheckRetryQuery,
		append([]string{"next_attempt_at = CASE WHEN seq = $2::bigint THEN $4::timestamptz ELSE next_attempt_at END"}, guard...))
	requireShape(t, "itemCheckGiveUpQuery", itemCheckGiveUpQuery, append([]string{
		"due_at = CASE WHEN seq = $2::bigint THEN NULL ELSE due_at END",
		"first_change_at = CASE WHEN seq = $2::bigint THEN NULL ELSE first_change_at END",
	}, guard...))
}

func TestItemCheckItemsQueries_Shape(t *testing.T) {
	requireShape(t, "itemCheckItemsQuery", itemCheckItemsQuery, []string{
		"wi.deleted_at IS NULL", "p.deleted_at IS NULL", "ANY($1::uuid[])", "work_item_categories",
		"LEFT JOIN work_items par ON par.id = wi.parent_id AND par.deleted_at IS NULL",
		"LEFT JOIN projects pp ON pp.id = par.project_id AND pp.deleted_at IS NULL",
	})
	requireShape(t, "itemCheckRelationsQuery", itemCheckRelationsQuery, []string{
		"s.deleted_at IS NULL", "t.deleted_at IS NULL", "ANY($1::uuid[])", "ORDER BY r.created_at, r.id",
	})
	requireShape(t, "itemCheckCommentsQuery", itemCheckCommentsQuery, []string{
		"c.deleted_at IS NULL", "ORDER BY c.created_at", "ANY($1::uuid[])", "'Customer'",
	})
	if strings.Contains(itemCheckCommentsQuery, "visibility") {
		t.Error("itemCheckCommentsQuery filters on visibility; internal comments belong in the input")
	}
}

// hasOpenFindingsSQL is the list filter behind has_problems. It must agree with
// itemFindingShownQuery; TestDB_WorkItemList_HasProblemsAgreesWithCountOpen runs
// both against Postgres, and this pins the clauses that agreement rests on.
func TestHasOpenFindingsSQL_Shape(t *testing.T) {
	requireShape(t, "hasOpenFindingsSQL", hasOpenFindingsSQL, []string{
		"f.item_a_id = wi.id",
		"f.item_b_id = wi.id AND f.kind IN ('duplicate', 'overlap', 'conflict')",
		"f.dismissed_at IS NULL",
		"o.deleted_at IS NULL",
		"category IN ('todo', 'in_progress')",
	})
}
