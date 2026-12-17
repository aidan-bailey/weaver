package database_test

// Coverage: like TestDB_SuperpowersWorkflowSkillMigration, this runs only under `make test-db`.

import (
	"context"
	"database/sql"
	"testing"

	"github.com/aidan-bailey/weaver/internal/database"
	"github.com/aidan-bailey/weaver/internal/database/dbtest"
)

const (
	epicRunnerVersion = 121
	epicRunnerPrev    = epicRunnerVersion - 1
	epicRunnerID      = "4b052c12-8b56-4851-9b65-8617a9883aea"
)

// TestDB_EpicRunnerAgentMigration pins 000121. The up migration seeds one
// ordinary session agent, epic-runner, under a fixed id, and skips when a live
// agent already holds the key. The down migration acts on the fixed id alone:
// it removes the row, or soft-deletes it when something references it, since
// those references have no delete action. A second up revives a soft-deleted
// seed, unless a live agent took the key meanwhile.
func TestDB_EpicRunnerAgentMigration(t *testing.T) {
	ctx := context.Background()

	open := func(t *testing.T) *sql.DB {
		t.Helper()
		db := dbtest.Open(t)
		if err := database.MigrateTo(ctx, db, epicRunnerPrev); err != nil {
			t.Fatalf("migrating to %d: %v", epicRunnerPrev, err)
		}
		return db
	}
	migrate := func(t *testing.T, db *sql.DB, version uint, label string) {
		t.Helper()
		if err := database.MigrateTo(ctx, db, version); err != nil {
			t.Fatalf("%s: migrating to %d: %v", label, version, err)
		}
	}
	scan := func(t *testing.T, db *sql.DB, query string, args ...any) string {
		t.Helper()
		var s string
		if err := db.QueryRow(query, args...).Scan(&s); err != nil {
			t.Fatalf("querying (%s): %v", query, err)
		}
		return s
	}
	// seedState is the row with the fixed id: "none", "live" or "deleted".
	seedState := func(t *testing.T, db *sql.DB) string {
		t.Helper()
		return scan(t, db, `SELECT coalesce(
			(SELECT CASE WHEN deleted_at IS NULL THEN 'live' ELSE 'deleted' END FROM assistant_agents WHERE id = $1),
			'none')`, epicRunnerID)
	}
	liveRunners := func(t *testing.T, db *sql.DB) string {
		t.Helper()
		return scan(t, db, `SELECT count(*) FROM assistant_agents WHERE key = 'epic-runner' AND deleted_at IS NULL`)
	}
	const adminAgent = `INSERT INTO assistant_agents (key, name, description, icon, instructions, tool_set, place)
		VALUES ('epic-runner', 'Mine', 'd', 'search', 'An admin wrote this.', 'agent', 'session') RETURNING id`
	// adminUntouched checks the admin's agent is live with its own text.
	adminUntouched := func(t *testing.T, db *sql.DB, id, label string) {
		t.Helper()
		if got := scan(t, db, `SELECT instructions || '|' || (deleted_at IS NULL)::text FROM assistant_agents WHERE id = $1`, id); got != "An admin wrote this.|true" {
			t.Errorf("%s: the admin's agent is %q, want it live with its own instructions", label, got)
		}
	}

	t.Run("seeds the agent, and the down migration removes it", func(t *testing.T) {
		db := open(t)
		migrate(t, db, epicRunnerVersion, "up")

		if n := liveRunners(t, db); n != "1" {
			t.Fatalf("%s live epic-runner agents after the up migration, want 1", n)
		}
		var (
			id, name, description, icon, place, toolSet, rule, instructions string
			builtin, launchUnset                                            bool
		)
		if err := db.QueryRow(`SELECT id, name, description, icon, place, tool_set, unattended_rule, instructions, builtin,
				model IS NULL AND effort IS NULL AND account IS NULL AND permission_mode IS NULL
			FROM assistant_agents WHERE key = 'epic-runner' AND deleted_at IS NULL`).
			Scan(&id, &name, &description, &icon, &place, &toolSet, &rule, &instructions, &builtin, &launchUnset); err != nil {
			t.Fatalf("reading the agent: %v", err)
		}
		if id != epicRunnerID {
			t.Errorf("id = %s, want the fixed %s", id, epicRunnerID)
		}
		if name != "Epic Runner" || icon != "compass" || place != "session" || toolSet != "agent" || rule != "off" {
			t.Errorf("name %q, icon %q, place %q, tool set %q, rule %q; want Epic Runner, compass, session, agent, off",
				name, icon, place, toolSet, rule)
		}
		if want := "Runs an epic you hold: triages its sub-items into batches, then designs, plans, builds and merges each batch"; description != want {
			t.Errorf("description = %q, want %q", description, want)
		}
		if builtin {
			t.Error("the seeded agent is a built-in, want an ordinary agent an admin can delete")
		}
		if !launchUnset {
			t.Error("the seeded agent sets a model, effort, account or permission mode, want all four unset")
		}
		if n := len(instructions); n == 0 || n > 16384 {
			t.Errorf("instructions are %d bytes, want 1 to 16,384", n)
		}

		migrate(t, db, epicRunnerPrev, "down")
		if got := seedState(t, db); got != "none" {
			t.Errorf("after the down migration the seeded row is %s, want none", got)
		}

		migrate(t, db, epicRunnerVersion, "up again")
		if got, n := seedState(t, db), liveRunners(t, db); got != "live" || n != "1" {
			t.Errorf("after the second up the seeded row is %s with %s live epic-runner agents, want live and 1", got, n)
		}
	})

	t.Run("leaves a live agent of that key alone", func(t *testing.T) {
		db := open(t)
		admin := scan(t, db, adminAgent)

		migrate(t, db, epicRunnerVersion, "up over the admin's agent")
		if got, n := seedState(t, db), liveRunners(t, db); got != "none" || n != "1" {
			t.Errorf("after the up migration the seeded row is %s with %s live epic-runner agents, want none and 1", got, n)
		}
		adminUntouched(t, db, admin, "after the up migration")

		migrate(t, db, epicRunnerPrev, "down")
		adminUntouched(t, db, admin, "after the down migration")
	})

	t.Run("a referenced agent is soft-deleted, then revived", func(t *testing.T) {
		db := open(t)
		migrate(t, db, epicRunnerVersion, "up")

		// A comment a session wrote as the agent: one of the references with no
		// delete action.
		user := scan(t, db, `INSERT INTO users (email, display_name) VALUES ('seed@example.com', 'Seed') RETURNING id`)
		project := scan(t, db, `INSERT INTO projects (name, key) VALUES ('P1', 'P1') RETURNING id`)
		item := scan(t, db, `INSERT INTO work_items (project_id, item_number, display_id, type, title, reporter_id)
			VALUES ($1, 1, 'P1-1', 'task', 'seed', $2) RETURNING id`, project, user)
		comment := scan(t, db, `INSERT INTO comments (id, work_item_id, author_id, body, via_agent_id)
			VALUES (gen_random_uuid(), $1, $2, 'via the runner', $3) RETURNING id`, item, user, epicRunnerID)

		migrate(t, db, epicRunnerPrev, "down with a reference")
		if got := seedState(t, db); got != "deleted" {
			t.Fatalf("after the down migration the referenced seed is %s, want deleted", got)
		}
		if got := scan(t, db, `SELECT via_agent_id FROM comments WHERE id = $1`, comment); got != epicRunnerID {
			t.Errorf("the comment's via_agent_id = %s, want it still the seed's", got)
		}

		migrate(t, db, epicRunnerVersion, "up over the soft-deleted seed")
		if got, n := seedState(t, db), liveRunners(t, db); got != "live" || n != "1" {
			t.Errorf("after the second up the seeded row is %s with %s live epic-runner agents, want live and 1", got, n)
		}

		// An admin takes the key while the seed is soft-deleted: the next up
		// must not revive the seed over it, which the unique index on live
		// keys would refuse.
		migrate(t, db, epicRunnerPrev, "down again")
		admin := scan(t, db, adminAgent)
		migrate(t, db, epicRunnerVersion, "up with the key taken")
		if got, n := seedState(t, db), liveRunners(t, db); got != "deleted" || n != "1" {
			t.Errorf("with the key taken the seeded row is %s with %s live epic-runner agents, want deleted and 1", got, n)
		}
		adminUntouched(t, db, admin, "with the key taken")
	})
}
