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

// TestActiveForProjectQuery_Shape pins what the Agents page relies on: active
// sessions only, the project's undeleted items, sessions whose repository was
// deleted kept (LEFT JOIN), and newest first.
func TestActiveForProjectQuery_Shape(t *testing.T) {
	for _, want := range []string{
		"ls.ended_at IS NULL",
		"w.project_id = $1",
		"w.deleted_at IS NULL",
		"LEFT JOIN source_repositories sr ON sr.id = ls.source_repository_id AND sr.deleted_at IS NULL",
		"ORDER BY ls.created_at DESC",
	} {
		if !strings.Contains(activeForProjectQuery, want) {
			t.Errorf("activeForProjectQuery lacks %q", want)
		}
	}
}

// TestActiveAcrossQuery_Shape pins the cross-project Agents list: active
// sessions only, on undeleted items of the scoped projects, sessions whose
// repository was deleted kept (LEFT JOIN), newest first with a keyset cursor
// read from the cursor session's own row, and the project selected so each
// row maps back to its namespace.
func TestActiveAcrossQuery_Shape(t *testing.T) {
	for _, want := range []string{
		"ls.ended_at IS NULL",
		"w.project_id = ANY($1)",
		"w.deleted_at IS NULL",
		"LEFT JOIN source_repositories sr ON sr.id = ls.source_repository_id AND sr.deleted_at IS NULL",
		"ORDER BY ls.created_at DESC, ls.id DESC",
		"w.project_id,",
		"(ls.created_at, ls.id) < (",
		"LIMIT $3",
	} {
		if !strings.Contains(activeAcrossQuery, want) {
			t.Errorf("activeAcrossQuery lacks %q", want)
		}
	}
}
