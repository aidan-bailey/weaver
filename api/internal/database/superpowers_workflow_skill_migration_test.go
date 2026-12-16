package database_test

// Coverage: like TestDB_PlannerAgentMigration, this runs only under `make test-db`.

import (
	"context"
	"strings"
	"testing"

	"github.com/aidan-bailey/weaver/internal/database"
	"github.com/aidan-bailey/weaver/internal/database/dbtest"
)

// TestDB_SuperpowersWorkflowSkillMigration pins 000114. After the up
// migration there is one live global skill "superpowers-workflow" with no
// author, a version row, and a body under the 16,384-byte limit that names each
// stage, both documents and open_pull_request. With a live global skill of that
// name made before the migration, the migration succeeds and leaves that
// skill's body alone. The down migration removes only the skill the up made
// (the one with no author), with its version.
func TestDB_SuperpowersWorkflowSkillMigration(t *testing.T) {
	ctx := context.Background()

	t.Run("seeds the skill and the down migration removes it", func(t *testing.T) {
		db := dbtest.Open(t)
		if err := database.MigrateTo(ctx, db, 113); err != nil {
			t.Fatalf("migrating to 113: %v", err)
		}
		if err := database.MigrateTo(ctx, db, 114); err != nil {
			t.Fatalf("migrating to 114: %v", err)
		}

		var (
			id, description, body string
			current               int
			hasAuthor             bool
			live                  int
		)
		if err := db.QueryRow(`SELECT count(*) FROM assistant_skills
			WHERE scope = 'global' AND name = 'superpowers-workflow' AND deleted_at IS NULL`).Scan(&live); err != nil {
			t.Fatalf("counting the skill: %v", err)
		}
		if live != 1 {
			t.Fatalf("%d live global superpowers-workflow skills after the up migration, want 1", live)
		}
		if err := db.QueryRow(`SELECT id, description, body, current_version, created_by IS NOT NULL
			FROM assistant_skills WHERE scope = 'global' AND name = 'superpowers-workflow'`).
			Scan(&id, &description, &body, &current, &hasAuthor); err != nil {
			t.Fatalf("reading the skill: %v", err)
		}
		if hasAuthor {
			t.Error("the seeded skill has an author, want none")
		}
		if current != 1 {
			t.Errorf("current_version = %d, want 1", current)
		}
		if description == "" {
			t.Error("the seeded skill has no description")
		}
		if len(body) >= 16384 {
			t.Errorf("body is %d bytes, want under 16,384", len(body))
		}
		for _, want := range []string{"## Design", "## Plan", "## Execution", "## Review", "spec.md", "plan.md", "open_pull_request"} {
			if !strings.Contains(body, want) {
				t.Errorf("body lacks %q", want)
			}
		}

		var versions int
		var versionBody string
		if err := db.QueryRow(`SELECT count(*), coalesce(max(body), '') FROM assistant_skill_versions
			WHERE skill_id = $1 AND version = 1 AND name = 'superpowers-workflow'`, id).Scan(&versions, &versionBody); err != nil {
			t.Fatalf("reading the version row: %v", err)
		}
		if versions != 1 || versionBody != body {
			t.Errorf("version rows = %d, same body = %v; want one row holding the skill's body", versions, versionBody == body)
		}

		if err := database.MigrateTo(ctx, db, 113); err != nil {
			t.Fatalf("migrating back to 113: %v", err)
		}
		var skills, versionRows int
		if err := db.QueryRow(`SELECT
			(SELECT count(*) FROM assistant_skills WHERE name = 'superpowers-workflow'),
			(SELECT count(*) FROM assistant_skill_versions WHERE name = 'superpowers-workflow')`).Scan(&skills, &versionRows); err != nil {
			t.Fatalf("counting after the down migration: %v", err)
		}
		if skills != 0 || versionRows != 0 {
			t.Errorf("after the down migration %d skills and %d versions remain, want 0 and 0", skills, versionRows)
		}

		if err := database.MigrateTo(ctx, db, 114); err != nil {
			t.Fatalf("migrating to 114 again: %v", err)
		}
	})

	t.Run("leaves a live skill of that name alone", func(t *testing.T) {
		db := dbtest.Open(t)
		if err := database.MigrateTo(ctx, db, 113); err != nil {
			t.Fatalf("migrating to 113: %v", err)
		}

		var user, skill string
		if err := db.QueryRow(`INSERT INTO users (email, display_name) VALUES ('seed@example.com', 'Seed') RETURNING id`).Scan(&user); err != nil {
			t.Fatalf("inserting a user: %v", err)
		}
		if err := db.QueryRow(`INSERT INTO assistant_skills (scope, name, description, body, current_version, created_by)
			VALUES ('global', 'superpowers-workflow', 'mine', 'An admin wrote this.', 1, $1) RETURNING id`, user).Scan(&skill); err != nil {
			t.Fatalf("inserting the admin's skill: %v", err)
		}

		if err := database.MigrateTo(ctx, db, 114); err != nil {
			t.Fatalf("migrating to 114 over the admin's skill: %v", err)
		}
		assertAdminSkill := func(label string) {
			t.Helper()
			var n int
			var body string
			if err := db.QueryRow(`SELECT count(*), coalesce(max(body), '') FROM assistant_skills
				WHERE name = 'superpowers-workflow'`).Scan(&n, &body); err != nil {
				t.Fatalf("%s: reading the skill: %v", label, err)
			}
			if n != 1 || body != "An admin wrote this." {
				t.Errorf("%s: %d skills, body %q; want the admin's one skill untouched", label, n, body)
			}
			var versions int
			if err := db.QueryRow(`SELECT count(*) FROM assistant_skill_versions WHERE skill_id = $1`, skill).Scan(&versions); err != nil {
				t.Fatalf("%s: counting versions: %v", label, err)
			}
			if versions != 0 {
				t.Errorf("%s: %d version rows for the admin's skill, want the 0 the test made", label, versions)
			}
		}
		assertAdminSkill("after the up migration")

		if err := database.MigrateTo(ctx, db, 113); err != nil {
			t.Fatalf("migrating back to 113: %v", err)
		}
		assertAdminSkill("after the down migration")
	})
}
