package repository

import (
	"strings"
	"testing"
)

// The agent join keeps a deleted agent, so a user it left behind keeps its
// icon.
func TestAgentJoin_KeepsDeletedAgents(t *testing.T) {
	if strings.Contains(agentJoin, "deleted_at") || !strings.HasPrefix(agentJoin, "LEFT JOIN assistant_agents") {
		t.Errorf("the agent join must be an unfiltered LEFT JOIN: %q", agentJoin)
	}
}

func TestUserQueries_JoinTheAgent(t *testing.T) {
	for name, q := range map[string]string{
		"by email": getUserByEmailQuery, "by id": getUserByIDQuery, "list": listUsersQuery, "search": searchUsersQuery,
	} {
		requireAll(t, name, q, agentJoin, "u.kind", "COALESCE(a.icon, '')", "a.deleted_at IS NOT NULL")
	}
}

// People and agents are two capped lists: an agent takes no person's place. An
// agent is found by part of its name or by its whole address. A namespace a user
// only works on a project in is named where the caller can see it, and no other.
func TestSearchUsersQuery_Shape(t *testing.T) {
	requireAll(t, "searchUsersQuery", searchUsersQuery,
		"pm2.user_id = $1", "u.kind = 'person'", "u.kind = 'agent'", "UNION ALL",
		"lower($2::text) = lower('%' || u.email || '%')", "ns.id IN (SELECT id FROM caller_namespaces)",
		"ORDER BY (u.kind = 'agent'), u.display_name ASC")
	if n := strings.Count(searchUsersQuery, "u.email ILIKE $2"); n != 1 {
		t.Errorf("the search matches part of an address %d times, want for people alone", n)
	}
	if n := strings.Count(searchUsersQuery, "LIMIT 20"); n != 2 {
		t.Errorf("the search has %d LIMIT 20, want one for people and one for agents", n)
	}
	if n := strings.Count(searchUsersQuery, "u.is_active = true"); n != 2 {
		t.Errorf("the search filters active users %d times, want for people and for agents", n)
	}
}
