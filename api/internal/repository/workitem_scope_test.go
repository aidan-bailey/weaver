package repository

import (
	"strconv"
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

// The work_items.labels column is gone (migration 86): Create, the sub-item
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

func TestBuildWorkItemListFilter_Labels(t *testing.T) {
	a := uuid.New()
	const exists = "EXISTS (SELECT 1 FROM work_item_labels"

	qb := buildWorkItemListFilter(uuid.New(), &model.WorkItemFilter{
		LabelsAll: model.LabelFilterList{IDs: []uuid.UUID{a}, Names: []string{"x"}},
	})
	where := qb.whereClause()
	if n := strings.Count(where, exists); n != 2 {
		t.Errorf("LabelsAll: %d label EXISTS conditions, want 2: %s", n, where)
	}
	if strings.Contains(where, "NOT "+exists) {
		t.Errorf("LabelsAll: must not be negated: %s", where)
	}
	requirePlaceholdersMatchArgs(t, qb)

	qb = buildWorkItemListFilter(uuid.New(), &model.WorkItemFilter{
		LabelsAny: model.LabelFilterList{IDs: []uuid.UUID{a}, Names: []string{"x", "y"}},
	})
	where = qb.whereClause()
	if n := strings.Count(where, exists); n != 1 {
		t.Errorf("LabelsAny: %d label EXISTS conditions, want 1: %s", n, where)
	}
	if !strings.Contains(where, "fl.id = ANY(") || !strings.Contains(where, "lower(fl.name) = ANY(") {
		t.Errorf("LabelsAny: want ANY( matches on id and name: %s", where)
	}
	requirePlaceholdersMatchArgs(t, qb)

	qb = buildWorkItemListFilter(uuid.New(), &model.WorkItemFilter{
		LabelsNone: model.LabelFilterList{Names: []string{"x"}},
	})
	where = qb.whereClause()
	if n := strings.Count(where, "NOT "+exists); n != 1 || strings.Count(where, exists) != 1 {
		t.Errorf("LabelsNone: want one NOT EXISTS label condition: %s", where)
	}
	requirePlaceholdersMatchArgs(t, qb)

	// A filter with no label lists adds nothing.
	where = buildWorkItemListFilter(uuid.New(), &model.WorkItemFilter{}).whereClause()
	if strings.Contains(where, "work_item_labels") {
		t.Errorf("empty filter touches work_item_labels: %s", where)
	}
}

// Every name and id reaches the query as a bound argument, never as SQL text.
func TestBuildWorkItemListFilter_LabelNamesAreBound(t *testing.T) {
	qb := buildWorkItemListFilter(uuid.New(), &model.WorkItemFilter{
		LabelsAll: model.LabelFilterList{Names: []string{"a'; DROP TABLE labels; --"}},
	})
	if strings.Contains(qb.whereClause(), "DROP") {
		t.Errorf("a label name reached the SQL text: %s", qb.whereClause())
	}
	if len(qb.args) != 3 { // project_id, then the name twice
		t.Errorf("args = %v, want project id and the name twice", qb.args)
	}
}

func requirePlaceholdersMatchArgs(t *testing.T, qb *queryBuilder) {
	t.Helper()
	where := qb.whereClause()
	max := 0
	for i := 1; i <= len(qb.args)+1; i++ {
		if strings.Contains(where, "$"+strconv.Itoa(i)) {
			max = i
		}
	}
	if max != len(qb.args) {
		t.Errorf("highest placeholder $%d, but %d args: %s", max, len(qb.args), where)
	}
	if strings.Contains(where, "?") {
		t.Errorf("unreplaced ? in %s", where)
	}
}
