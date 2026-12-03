package repository

import (
	"strings"
	"testing"
)

// The cross-project SLA queries take every project in one array parameter, so
// a global list never queries once per project.
func TestBatchedSLAQueries_Shape(t *testing.T) {
	for name, tc := range map[string]struct {
		query string
		want  []string
	}{
		"listSLATargetsByProjectsQuery": {listSLATargetsByProjectsQuery, []string{
			"FROM sla_status_targets WHERE project_id = ANY($1)",
			"ORDER BY work_item_type, status_name, priority",
		}},
		"projectBusinessHoursQuery": {projectBusinessHoursQuery, []string{
			"FROM projects WHERE id = ANY($1)",
			"deleted_at IS NULL",
			"business_hours",
		}},
	} {
		for _, want := range tc.want {
			if !strings.Contains(tc.query, want) {
				t.Errorf("%s lacks %q", name, want)
			}
		}
	}
}

// The batched target query returns the columns and order of the per-project one.
func TestListSLATargetsByProjects_MatchesPerProjectColumnsAndOrder(t *testing.T) {
	if !strings.Contains(listSLATargetsByProjectQuery, slaTargetColumns) ||
		!strings.Contains(listSLATargetsByProjectsQuery, slaTargetColumns) {
		t.Error("both target queries must select slaTargetColumns")
	}
	const order = "ORDER BY work_item_type, status_name, priority"
	if !strings.HasSuffix(listSLATargetsByProjectQuery, order) || !strings.HasSuffix(listSLATargetsByProjectsQuery, order) {
		t.Errorf("both target queries must end with %q", order)
	}
}
