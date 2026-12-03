package repository

import (
	"strings"
	"testing"
)

// latestForProjectQuery runs only against Postgres, which no Go test here
// reaches. This pins the shape that keeps it in step with LatestForItem: one
// row per item, the active session first, then the newest, and deleted items
// left out.
func TestLatestForProjectQuery_Shape(t *testing.T) {
	for _, want := range []string{
		"DISTINCT ON (work_item_id)",
		"ORDER BY work_item_id, (ended_at IS NULL) DESC, created_at DESC",
		"project_id = $1 AND deleted_at IS NULL",
	} {
		if !strings.Contains(latestForProjectQuery, want) {
			t.Errorf("latestForProjectQuery lacks %q", want)
		}
	}
}
