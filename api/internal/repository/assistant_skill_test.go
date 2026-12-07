package repository

import (
	"strings"
	"testing"
)

// Go tests never reach Postgres, so these pin the shape of the assistant
// skill SQL; test/e2e/tests/projects/assistant-skills.spec.ts runs it for real.

func TestListSkillsByScopeQuery_Shape(t *testing.T) {
	requireAll(t, "listSkillsByScopeQuery", listSkillsByScopeQuery,
		"s.deleted_at IS NULL",
		"s.scope = $1",
		"s.scope_id IS NOT DISTINCT FROM $2",
		"ORDER BY s.name",
		"LEFT JOIN assistant_skill_versions cv ON cv.skill_id = s.id AND cv.version = s.current_version",
	)
}

func TestListSkillsForContextQuery_Shape(t *testing.T) {
	requireAll(t, "listSkillsForContextQuery", listSkillsForContextQuery,
		"s.deleted_at IS NULL",
		"s.scope = 'global'",
		"(s.scope = 'namespace' AND s.scope_id = $1)",
		"(s.scope = 'project' AND s.scope_id = $2)",
		"(s.scope = 'user' AND s.scope_id = $3)",
	)
}

// TestLockSkillQuery_Shape pins api/CLAUDE.md's FOR UPDATE rule: the locking
// statement reads only the skill row, never a joined version.
func TestLockSkillQuery_Shape(t *testing.T) {
	requireAll(t, "lockSkillQuery", lockSkillQuery, "FOR UPDATE", "deleted_at IS NULL")
	if strings.Contains(lockSkillQuery, "JOIN") {
		t.Error("lockSkillQuery joins; a locking statement must select only the locked row's columns")
	}
}

func TestListSkillVersionsQuery_Shape(t *testing.T) {
	requireAll(t, "listSkillVersionsQuery", listSkillVersionsQuery,
		"WHERE v.skill_id = $1",
		"ORDER BY v.version DESC",
	)
	if strings.Contains(listSkillVersionsQuery, "v.body") {
		t.Error("listSkillVersionsQuery selects v.body; a history list carries no bodies")
	}
}

// TestGetSkillVersionQuery_Shape: a deleted skill's versions stay readable, so
// the query has no deleted_at filter.
func TestGetSkillVersionQuery_Shape(t *testing.T) {
	requireAll(t, "getSkillVersionQuery", getSkillVersionQuery, "v.skill_id = $1 AND v.version = $2")
	if strings.Contains(getSkillVersionQuery, "deleted_at") {
		t.Error("getSkillVersionQuery filters on deleted_at; versions of a deleted skill must stay readable")
	}
}

func TestSoftDeleteSkillQuery_Shape(t *testing.T) {
	requireAll(t, "softDeleteSkillQuery", softDeleteSkillQuery,
		"SET deleted_at = now(), deleted_by = $2",
		"WHERE id = $1 AND deleted_at IS NULL",
	)
}
