package repository

import (
	"strings"
	"testing"
)

// The query runs only against Postgres, which no Go test here reaches (see
// repo_mirror_test.go); this pins the clauses the visibility rule rests on.

func TestUserProjectAccessQuery_Shape(t *testing.T) {
	for _, want := range []string{
		"p.deleted_at IS NULL",
		"p.namespace_id = sr.namespace_id",
		"sr.deleted_at IS NULL",
		"pm.role <> 'customer'",
		"pm.user_id = $1",
		"psr.source_repository_id = $2",
	} {
		if !strings.Contains(userProjectAccessQuery, want) {
			t.Errorf("userProjectAccessQuery lacks %q", want)
		}
	}
}

func TestUserProjectWriteAccessQuery_ExcludesViewerAndCustomer(t *testing.T) {
	for _, want := range []string{
		"pm.role NOT IN ('customer', 'viewer')",
		"sr.deleted_at IS NULL",
		"p.deleted_at IS NULL AND p.namespace_id = sr.namespace_id",
		"pm.user_id = $1",
		"psr.source_repository_id = $2",
	} {
		if !strings.Contains(userProjectWriteAccessQuery, want) {
			t.Errorf("userProjectWriteAccessQuery lacks %q", want)
		}
	}
}

// TestHomeRepoQuery_Shape pins what makes a home repository usable: live, and
// in the project's current namespace. TestDB_HomeRepo_ClearedWithItsAssignment
// runs the query against Postgres.
func TestHomeRepoQuery_Shape(t *testing.T) {
	requireAll(t, "homeRepoQuery", homeRepoQuery,
		"sr.id = p.home_source_repository_id",
		"sr.deleted_at IS NULL",
		"sr.namespace_id = p.namespace_id",
		"p.deleted_at IS NULL",
	)
	requireAll(t, "setHomeRepoQuery", setHomeRepoQuery, "WHERE id = $1 AND deleted_at IS NULL")
	requireAll(t, "clearHomeRepoQuery", clearHomeRepoQuery, "home_source_repository_id = NULL", "WHERE home_source_repository_id = $1")
}

// TestLoomWorkspaceForProjectsQuery_Shape pins what makes a workspace usable:
// a live repository in a live project of the same namespace, with a non-empty
// workspace. The query is checked against Postgres with scripts/pg-scratch.sh.
func TestLoomWorkspaceForProjectsQuery_Shape(t *testing.T) {
	requireAll(t, "loomWorkspaceForProjectsQuery", loomWorkspaceForProjectsQuery,
		"psr.project_id = ANY($1::uuid[])",
		"sr.deleted_at IS NULL",
		"p.deleted_at IS NULL",
		"p.namespace_id = sr.namespace_id",
		"sr.loom_workspace <> ''",
		"LIMIT 1",
	)
}
