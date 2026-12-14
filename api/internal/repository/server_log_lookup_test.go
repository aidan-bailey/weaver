package repository

import (
	"strings"
	"testing"
)

func TestServerLogLookupQueries_Shape(t *testing.T) {
	for name, q := range map[string]string{
		"serverLogKeyOwnersQuery":         serverLogKeyOwnersQuery,
		"serverLogItemsQuery":             serverLogItemsQuery,
		"serverLogProjectNamespacesQuery": serverLogProjectNamespacesQuery,
		"serverLogNamespacesBySlugQuery":  serverLogNamespacesBySlugQuery,
		"serverLogUserEmailsQuery":        serverLogUserEmailsQuery,
	} {
		if !strings.Contains(q, "ANY($1") {
			t.Errorf("%s does not take its IDs as ANY($1…)", name)
		}
	}
	for _, want := range []string{"pending_key_ids", "loom_sessions", "assistant_conversations", "UNION ALL"} {
		if !strings.Contains(serverLogKeyOwnersQuery, want) {
			t.Errorf("serverLogKeyOwnersQuery lacks %q", want)
		}
	}
	if !strings.Contains(serverLogItemsQuery, "p.key || '-' || w.item_number") {
		t.Errorf("serverLogItemsQuery does not build the display ID from the project key and item number")
	}
	// A log entry may name a deleted item or project.
	for name, q := range map[string]string{"items": serverLogItemsQuery, "project namespaces": serverLogProjectNamespacesQuery} {
		if strings.Contains(q, "deleted_at") {
			t.Errorf("the %s lookup filters on deleted_at; an entry may name a deleted row", name)
		}
	}
}
