package repository

import (
	"strings"
	"testing"
)

func TestMilestonesAcrossQuery_Shape(t *testing.T) {
	for _, fragment := range []string{
		"m.project_id = ANY($1)",
		"ORDER BY COALESCE(m.due_date, '9999-12-31'::date), m.id",
		// the progress counts, as attachProgress computes them
		"COUNT(*) FILTER (WHERE wi.resolved_at IS NULL) AS open_count",
		"WHERE wi.milestone_id = m.id AND wi.deleted_at IS NULL",
		"te.deleted_at IS NULL",
	} {
		if !strings.Contains(milestonesAcrossQuery, fragment) {
			t.Errorf("milestonesAcrossQuery lacks %q", fragment)
		}
	}
}
