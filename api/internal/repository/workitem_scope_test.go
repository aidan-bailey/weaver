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
