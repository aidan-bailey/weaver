package database_test

// Coverage: like TestDB_LabelsMigration, this runs only under `make test-db`.

import (
	"context"
	"errors"
	"testing"

	"github.com/lib/pq"

	"github.com/aidan-bailey/weaver/internal/database"
	"github.com/aidan-bailey/weaver/internal/database/dbtest"
)

// TestDB_AgentUsersMigration pins 000128. The up migration makes every user a
// person and lets the database hold both halves of the rule that an agent user,
// and only an agent user, names an agent. The down migration removes the agent
// users and their memberships, since the schema before it can't tell them from
// people.
func TestDB_AgentUsersMigration(t *testing.T) {
	const version, previous = 128, 127
	ctx := context.Background()
	db := dbtest.Open(t)

	migrate := func(v uint) {
		t.Helper()
		if err := database.MigrateTo(ctx, db, v); err != nil {
			t.Fatalf("migrating to %d: %v", v, err)
		}
	}
	scan := func(query string, args ...any) string {
		t.Helper()
		var s string
		if err := db.QueryRow(query, args...).Scan(&s); err != nil {
			t.Fatalf("querying (%s): %v", query, err)
		}
		return s
	}
	refused := func(what, constraint, query string, args ...any) {
		t.Helper()
		_, err := db.ExecContext(ctx, query, args...)
		var pqErr *pq.Error
		if !errors.As(err, &pqErr) || pqErr.Constraint != constraint {
			t.Errorf("%s: error = %v, want a violation of %s", what, err, constraint)
		}
	}

	migrate(previous)
	person := scan(`INSERT INTO users (email, display_name) VALUES ('seed@example.com', 'Seed') RETURNING id`)
	agent := scan(`INSERT INTO assistant_agents (key, name, description, icon, instructions, tool_set, place)
		VALUES ('builder', 'Builder', 'Builds', 'hammer', 'Build.', 'agent', 'session') RETURNING id`)
	project := scan(`INSERT INTO projects (name, key) VALUES ('P', 'P') RETURNING id`)
	scan(`INSERT INTO project_members (project_id, user_id, role) VALUES ($1, $2, 'owner') RETURNING id`, project, person)

	migrate(version)
	if got := scan(`SELECT kind || ' ' || coalesce(agent_id::text, 'null') FROM users WHERE id = $1`, person); got != "person null" {
		t.Errorf("existing user after up = %q, want %q", got, "person null")
	}

	refused("an agent user with no agent", "users_agent_kind_check",
		`INSERT INTO users (email, display_name, kind) VALUES ('a@example.com', 'A', 'agent')`)
	refused("a person with an agent", "users_agent_kind_check",
		`INSERT INTO users (email, display_name, agent_id) VALUES ('b@example.com', 'B', $1)`, agent)
	refused("an unknown kind", "users_kind_check",
		`INSERT INTO users (email, display_name, kind) VALUES ('c@example.com', 'C', 'robot')`)

	agentUser := scan(`INSERT INTO users (email, display_name, kind, agent_id)
		VALUES ('agent@agents.weaver.local', 'Builder', 'agent', $1) RETURNING id`, agent)
	refused("a second user for one agent", "uq_users_agent_id",
		`INSERT INTO users (email, display_name, kind, agent_id) VALUES ('d@example.com', 'D', 'agent', $1)`, agent)
	scan(`INSERT INTO project_members (project_id, user_id, role) VALUES ($1, $2, 'member') RETURNING id`, project, agentUser)

	migrate(previous)
	if got := scan(`SELECT string_agg(id::text, ',') FROM users`); got != person {
		t.Errorf("users after down = %q, want only the person %q", got, person)
	}
	if got := scan(`SELECT string_agg(user_id::text, ',') FROM project_members`); got != person {
		t.Errorf("project members after down = %q, want only the person %q", got, person)
	}
	if n := scan(`SELECT count(*) FROM information_schema.columns WHERE table_name = 'users' AND column_name IN ('kind', 'agent_id')`); n != "0" {
		t.Errorf("%s of users.kind and users.agent_id still exist after the down migration", n)
	}

	migrate(version)
}
