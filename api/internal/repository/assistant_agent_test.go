package repository

import (
	"context"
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

// TestAssistantAgentQueries_PlaceColumns pins the place, account and
// permission mode columns: every read lists them, the insert writes them, and
// the update writes account and permission mode but never the place (an agent
// does not change place).
func TestAssistantAgentQueries_PlaceColumns(t *testing.T) {
	if !strings.Contains(assistantAgentColumns, "place, account, permission_mode, created_at, updated_at, deleted_at") {
		t.Errorf("assistantAgentColumns lacks place, account, permission_mode before the timestamps: %s", assistantAgentColumns)
	}
	if !strings.Contains(insertAssistantAgentQuery, "place, account, permission_mode") {
		t.Errorf("insertAssistantAgentQuery does not insert place, account, permission_mode: %s", insertAssistantAgentQuery)
	}
	set := updateAssistantAgentQuery[strings.Index(updateAssistantAgentQuery, "SET"):strings.Index(updateAssistantAgentQuery, "WHERE")]
	for _, col := range []string{"account =", "permission_mode ="} {
		if !strings.Contains(set, col) {
			t.Errorf("updateAssistantAgentQuery's SET lacks %q: %s", col, set)
		}
	}
	if strings.Contains(set, "place") {
		t.Errorf("updateAssistantAgentQuery's SET writes place: %s", set)
	}
}

// TestRefsByIDQuery_HasNoDeletedFilter pins that the refs read reaches a
// soft-deleted agent: a session that ran as an agent later deleted still names
// it. It reads one query for all ids.
func TestRefsByIDQuery_HasNoDeletedFilter(t *testing.T) {
	if strings.Contains(refsByIDQuery, "deleted_at") {
		t.Errorf("refsByIDQuery filters on deleted_at: %s", refsByIDQuery)
	}
	if !strings.Contains(refsByIDQuery, "WHERE id = ANY($1)") {
		t.Errorf("refsByIDQuery does not read by id = ANY($1): %s", refsByIDQuery)
	}
}

// TestRefsByID_EmptyIDsRunsNoQuery pins that an empty id list answers an empty
// map without touching the database (the repository has none here, so a query
// would panic).
func TestRefsByID_EmptyIDsRunsNoQuery(t *testing.T) {
	got, err := (&AssistantAgentRepository{}).RefsByID(context.Background(), nil)
	if err != nil || got == nil || len(got) != 0 {
		t.Errorf("RefsByID(nil) = %v, %v; want an empty map and no error", got, err)
	}
}
