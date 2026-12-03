package repository

import (
	"strings"
	"testing"
)

func TestScopeQueries_Shape(t *testing.T) {
	for _, want := range []string{
		"JOIN project_members pm ON pm.project_id = p.id AND pm.user_id = $1 AND pm.role <> 'customer'",
		"JOIN namespaces ns ON ns.id = p.namespace_id",
		"p.deleted_at IS NULL",
	} {
		if !strings.Contains(scopeMemberQuery, want) {
			t.Errorf("scopeMemberQuery lacks %q", want)
		}
	}
	for _, want := range []string{
		"LEFT JOIN project_members pm ON pm.project_id = p.id AND pm.user_id = $1",
		"p.deleted_at IS NULL",
	} {
		if !strings.Contains(scopeAllQuery, want) {
			t.Errorf("scopeAllQuery lacks %q", want)
		}
	}
	if strings.Contains(scopeAllQuery, "'customer'") {
		t.Error("scopeAllQuery must not exclude customers: admins see every project")
	}
}
