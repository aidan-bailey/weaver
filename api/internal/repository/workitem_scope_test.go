package repository

import (
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

func TestBuildWorkItemListFilter_ProjectIDsAndCategories(t *testing.T) {
	a, b := uuid.New(), uuid.New()
	qb := buildWorkItemListFilter(uuid.Nil, &model.WorkItemFilter{
		ProjectIDs:       []uuid.UUID{a, b},
		StatusCategories: []string{"todo", "in_progress"},
	})
	where := qb.whereClause()

	if !strings.Contains(where, "project_id = ANY(") {
		t.Errorf("where = %q, want project_id = ANY(", where)
	}
	if strings.Contains(where, "project_id = $") {
		t.Errorf("where = %q, must not hold a single-project condition", where)
	}
	if !strings.Contains(where, "EXISTS (SELECT 1 FROM work_item_categories sc") {
		t.Errorf("where = %q, want a work_item_categories EXISTS", where)
	}
	if !strings.Contains(where, "sc.category = ANY(") {
		t.Errorf("where = %q, want sc.category = ANY(", where)
	}
	if !strings.Contains(where, "deleted_at IS NULL") {
		t.Errorf("where = %q, want deleted_at IS NULL", where)
	}
}

func TestBuildWorkItemListFilter_SingleProjectUnchanged(t *testing.T) {
	qb := buildWorkItemListFilter(uuid.New(), &model.WorkItemFilter{})
	where := qb.whereClause()

	if !strings.Contains(where, "project_id = $1") {
		t.Errorf("where = %q, want project_id = $1", where)
	}
	if strings.Contains(where, "work_item_categories") {
		t.Errorf("where = %q, must not filter by category", where)
	}
}

func TestWorkItemSelectColumns_LabelsFromJoinTable(t *testing.T) {
	if !strings.Contains(workItemSelectColumns, "work_item_labels") {
		t.Errorf("workItemSelectColumns does not read work_item_labels:\n%s", workItemSelectColumns)
	}
	if strings.Contains(workItemSelectColumns, "wi.labels") {
		t.Errorf("workItemSelectColumns still selects wi.labels:\n%s", workItemSelectColumns)
	}
}

// The work_items.labels column is gone (migration 85): Create, the sub-item
// insert (CreateWithParentDescriptionUpdate) and Update must not name it.
func TestWorkItemInsertQueries_NoLabelsColumn(t *testing.T) {
	if strings.Contains(insertWorkItemQuery, "labels") {
		t.Errorf("insertWorkItemQuery mentions labels:\n%s", insertWorkItemQuery)
	}
	if got := strings.Count(insertWorkItemQuery, "$"); got != 22 {
		t.Errorf("insertWorkItemQuery has %d placeholders, want 22", got)
	}
}

func TestWorkItemUpdateQuery_NoLabelsColumn(t *testing.T) {
	if strings.Contains(updateWorkItemQuery, "labels") {
		t.Errorf("updateWorkItemQuery mentions labels:\n%s", updateWorkItemQuery)
	}
}

func TestBuildWorkItemListFilter_NoLabelsCondition(t *testing.T) {
	where := buildWorkItemListFilter(uuid.New(), &model.WorkItemFilter{}).whereClause()
	if strings.Contains(where, "labels") {
		t.Errorf("where = %q, must not read the dropped labels column", where)
	}
}

func TestMilestoneStatsLabelQuery_ReadsLabelRecords(t *testing.T) {
	for _, want := range []string{"work_item_labels", "deleted_at IS NULL"} {
		if !strings.Contains(milestoneLabelCountsQuery, want) {
			t.Errorf("milestoneLabelCountsQuery lacks %q:\n%s", want, milestoneLabelCountsQuery)
		}
	}
	if strings.Contains(milestoneLabelCountsQuery, "wi.labels") || strings.Contains(milestoneLabelCountsQuery, "unnest") {
		t.Errorf("milestoneLabelCountsQuery still unnests wi.labels:\n%s", milestoneLabelCountsQuery)
	}
}
