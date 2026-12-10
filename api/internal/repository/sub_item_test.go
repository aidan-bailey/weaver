package repository

import (
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

func TestComputeReorderedPositions_PreservesHiddenChildrenSlots(t *testing.T) {
	a, b, c, hidden := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	// DB order: [a, hidden, b, c]; caller can only see [a, b, c] and drags c to top -> [c, a, b]
	got := ComputeReorderedPositions([]uuid.UUID{a, hidden, b, c}, []uuid.UUID{c, a, b})
	want := []uuid.UUID{c, hidden, a, b}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestComputeReorderedPositions_AllVisible(t *testing.T) {
	a, b, c := uuid.New(), uuid.New(), uuid.New()
	got := ComputeReorderedPositions([]uuid.UUID{a, b, c}, []uuid.UUID{b, c, a})
	want := []uuid.UUID{b, c, a}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestComputeReorderedPositions_UnknownIDIgnoredSafely(t *testing.T) {
	a, b, c, hidden, unknown := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	got := ComputeReorderedPositions([]uuid.UUID{a, hidden, b, c}, []uuid.UUID{c, unknown, a, b})
	want := []uuid.UUID{c, hidden, a, b}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestComputeReorderedPositions_DuplicateVisibleIDIgnoredSafely(t *testing.T) {
	a, b, c, hidden := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	got := ComputeReorderedPositions([]uuid.UUID{a, hidden, b, c}, []uuid.UUID{c, c, a, b})
	want := []uuid.UUID{c, hidden, a, b}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestComputeReorderedPositions_Empty(t *testing.T) {
	got := ComputeReorderedPositions(nil, []uuid.UUID{uuid.New()})
	if len(got) != 0 {
		t.Fatalf("got %v, want empty", got)
	}
}

func TestBuildWorkItemListFilter_HasParentAndHasSubItems(t *testing.T) {
	projectID := uuid.New()
	boolPtr := func(v bool) *bool { return &v }

	t.Run("has_parent true", func(t *testing.T) {
		qb := buildWorkItemListFilter(projectID, &model.WorkItemFilter{
			HasParent: boolPtr(true),
		})
		where := qb.whereClause()
		if !strings.Contains(where, "EXISTS (") {
			t.Fatalf("expected EXISTS subquery in %q", where)
		}
		if strings.Contains(where, "NOT EXISTS (") {
			t.Fatalf("did not expect NOT EXISTS in %q", where)
		}
		if !strings.Contains(where, "pw.deleted_at IS NULL") || !strings.Contains(where, "pp.deleted_at IS NULL") {
			t.Fatalf("expected deleted_at IS NULL on parent work_items and projects in %q", where)
		}
		if !strings.Contains(where, "pw.id = wi.parent_id") {
			t.Fatalf("expected correlation pw.id = wi.parent_id in %q", where)
		}
	})

	t.Run("has_parent false", func(t *testing.T) {
		qb := buildWorkItemListFilter(projectID, &model.WorkItemFilter{
			HasParent: boolPtr(false),
		})
		where := qb.whereClause()
		if !strings.Contains(where, "NOT EXISTS (") {
			t.Fatalf("expected NOT EXISTS subquery in %q", where)
		}
		if !strings.Contains(where, "pw.deleted_at IS NULL") || !strings.Contains(where, "pp.deleted_at IS NULL") {
			t.Fatalf("expected deleted_at IS NULL on parent work_items and projects in %q", where)
		}
	})

	t.Run("has_sub_items true", func(t *testing.T) {
		qb := buildWorkItemListFilter(projectID, &model.WorkItemFilter{
			HasSubItems: boolPtr(true),
		})
		where := qb.whereClause()
		if !strings.Contains(where, "EXISTS (") {
			t.Fatalf("expected EXISTS subquery in %q", where)
		}
		if strings.Contains(where, "NOT EXISTS (") {
			t.Fatalf("did not expect NOT EXISTS in %q", where)
		}
		if !strings.Contains(where, "cw.deleted_at IS NULL") || !strings.Contains(where, "cp.deleted_at IS NULL") {
			t.Fatalf("expected deleted_at IS NULL on child work_items and projects in %q", where)
		}
		if !strings.Contains(where, "cw.parent_id = wi.id") {
			t.Fatalf("expected correlation cw.parent_id = wi.id in %q", where)
		}
	})

	t.Run("has_sub_items false", func(t *testing.T) {
		qb := buildWorkItemListFilter(projectID, &model.WorkItemFilter{
			HasSubItems: boolPtr(false),
		})
		where := qb.whereClause()
		if !strings.Contains(where, "NOT EXISTS (") {
			t.Fatalf("expected NOT EXISTS subquery in %q", where)
		}
		if !strings.Contains(where, "cw.deleted_at IS NULL") || !strings.Contains(where, "cp.deleted_at IS NULL") {
			t.Fatalf("expected deleted_at IS NULL on child work_items and projects in %q", where)
		}
	})
}

func TestWorkItemSelectColumnsMatchesScanArgs(t *testing.T) {
	// Count the select list's columns: commas inside a subquery or function
	// call (the label_details column) do not separate columns.
	ncols, depth := 1, 0
	for _, c := range workItemSelectColumns {
		switch c {
		case '(':
			depth++
		case ')':
			depth--
		case ',':
			if depth == 0 {
				ncols++
			}
		}
	}
	var item model.WorkItem
	var scan workItemScanCols
	args := scan.scanArgs(&item)
	if ncols != len(args) {
		t.Fatalf("workItemSelectColumns has %d columns, scanArgs has %d destinations", ncols, len(args))
	}
	if !strings.Contains(workItemSelectColumns, "wi.parent_position") {
		t.Fatalf("expected wi.parent_position in workItemSelectColumns")
	}
}

func TestBuildWorkItemListFilter_Dependency(t *testing.T) {
	projectID := uuid.New()

	t.Run("blocked", func(t *testing.T) {
		where := buildWorkItemListFilter(projectID, &model.WorkItemFilter{Dependency: model.DependencyBlocked}).whereClause()
		for _, want := range []string{"blocking_edges", "be.blocked_id = wi.id", "NOT IN ('done', 'cancelled')", "sc.work_item_id = wi.id"} {
			if !strings.Contains(where, want) {
				t.Fatalf("expected %q in %q", want, where)
			}
		}
		if strings.Contains(where, "NOT EXISTS") {
			t.Fatalf("blocked must not negate the open-blocker check: %q", where)
		}
	})

	t.Run("ready", func(t *testing.T) {
		where := buildWorkItemListFilter(projectID, &model.WorkItemFilter{Dependency: model.DependencyReady}).whereClause()
		for _, want := range []string{"sc.category = 'todo'", "NOT EXISTS (SELECT 1 FROM blocking_edges"} {
			if !strings.Contains(where, want) {
				t.Fatalf("expected %q in %q", want, where)
			}
		}
	})

	t.Run("unset", func(t *testing.T) {
		where := buildWorkItemListFilter(projectID, &model.WorkItemFilter{}).whereClause()
		if strings.Contains(where, "blocking_edges") {
			t.Fatalf("no dependency filter expected in %q", where)
		}
	})
}
