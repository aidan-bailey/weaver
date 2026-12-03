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
