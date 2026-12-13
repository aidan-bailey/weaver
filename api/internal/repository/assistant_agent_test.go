package repository

import (
	"strings"
	"testing"
)

// The agent queries run against Postgres only in TestDB_AssistantAgents_* (make
// test-db). These pin what every caller relies on.

// TestAssistantAgentQueries_SkipDeleted pins that no read or write reaches a
// soft-deleted agent: its key is free for a new agent, and its chats must not
// resolve to it.
func TestAssistantAgentQueries_SkipDeleted(t *testing.T) {
	for name, q := range map[string]string{
		"listAssistantAgentsQuery":      listAssistantAgentsQuery,
		"getAssistantAgentByKeyQuery":   getAssistantAgentByKeyQuery,
		"getAssistantAgentByIDQuery":    getAssistantAgentByIDQuery,
		"updateAssistantAgentQuery":     updateAssistantAgentQuery,
		"softDeleteAssistantAgentQuery": softDeleteAssistantAgentQuery,
	} {
		if !strings.Contains(q, "deleted_at IS NULL") {
			t.Errorf("%s lacks deleted_at IS NULL: %s", name, q)
		}
	}
}

// TestAssistantAgentQueries_Shape pins the list order, that a soft delete never
// takes a built-in agent, and that Create never makes one.
func TestAssistantAgentQueries_Shape(t *testing.T) {
	if !strings.Contains(listAssistantAgentsQuery, "ORDER BY lower(name), id") {
		t.Errorf("listAssistantAgentsQuery is not ordered by lower(name), id: %s", listAssistantAgentsQuery)
	}
	if !strings.Contains(softDeleteAssistantAgentQuery, "NOT builtin") {
		t.Errorf("softDeleteAssistantAgentQuery lacks NOT builtin: %s", softDeleteAssistantAgentQuery)
	}
	if !strings.Contains(insertAssistantAgentQuery, "false") {
		t.Errorf("insertAssistantAgentQuery does not insert builtin = false: %s", insertAssistantAgentQuery)
	}
}
