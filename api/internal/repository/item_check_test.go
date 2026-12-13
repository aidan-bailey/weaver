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
	common := []string{"<=>", "e.entity_type = 'work_item'", "wi.deleted_at IS NULL", "e.entity_id <> $1"}
	requireShape(t, "itemCheckNearestAnyQuery", itemCheckNearestAnyQuery, common)
	requireShape(t, "itemCheckNearestOpenQuery", itemCheckNearestOpenQuery,
		append([]string{"category IN ('todo', 'in_progress')"}, common...))
	if strings.Contains(itemCheckNearestAnyQuery, "work_item_categories") {
		t.Error("itemCheckNearestAnyQuery filters on the status category")
	}
}

func TestItemCheckItemsQueries_Shape(t *testing.T) {
	requireShape(t, "itemCheckItemsQuery", itemCheckItemsQuery, []string{
		"wi.deleted_at IS NULL", "p.deleted_at IS NULL", "ANY($1::uuid[])", "work_item_categories",
		"LEFT JOIN work_items par ON par.id = wi.parent_id AND par.deleted_at IS NULL",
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
