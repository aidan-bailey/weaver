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

// TestNeedsYouForUserQuery_Shape pins what the Feed's Need yous rely on: active
// sessions only, on the user's assigned, undeleted items in undeleted projects
// they are a member of (any role that can read), only the sessions waiting on
// them (needs-you, or done and awaiting review), the namespace joined in, the
// repository kept when deleted (LEFT JOIN), and needs-you first, newest first.
// Go tests never reach Postgres, so the Feed's E2E runs this SQL for real.
func TestNeedsYouForUserQuery_Shape(t *testing.T) {
	for _, want := range []string{
		"ls.ended_at IS NULL",
		"w.assignee_id = $1",
		"JOIN project_members pm ON pm.project_id = p.id AND pm.user_id = $1",
		"pm.role IN ('owner', 'admin', 'member', 'viewer')",
		"w.deleted_at IS NULL",
		"p.deleted_at IS NULL",
		"JOIN namespaces ns ON ns.id = p.namespace_id",
		"LEFT JOIN source_repositories sr ON sr.id = ls.source_repository_id AND sr.deleted_at IS NULL",
		"(ls.session_group = 'needs_you' OR (ls.session_group = 'your_turn' AND ls.verdict = 'done'))",
		"ORDER BY (ls.session_group = 'needs_you') DESC, ls.created_at DESC",
	} {
		if !strings.Contains(needsYouForUserQuery, want) {
			t.Errorf("needsYouForUserQuery lacks %q", want)
		}
	}
}
