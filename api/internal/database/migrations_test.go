package database

import (
	"errors"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/golang-migrate/migrate/v4/source"
	"github.com/golang-migrate/migrate/v4/source/iofs"
)

// Connect and Migrate need a running Postgres, which this package's tests do
// not start; these tests read the embedded migration files only.

func readMigration(t *testing.T, name string) string {
	t.Helper()
	b, err := migrationsFS.ReadFile("migrations/" + name)
	if err != nil {
		t.Fatalf("reading %s: %v", name, err)
	}
	return string(b)
}

// quoted returns every text a file quotes between tag pairs ($tag$...$tag$).
func quoted(t *testing.T, file, text, tag string) []string {
	t.Helper()
	parts := strings.Split(text, tag)
	if len(parts) < 3 || len(parts)%2 == 0 {
		t.Fatalf("%s: unbalanced %s quotes", file, tag)
	}
	var out []string
	for i := 1; i < len(parts); i += 2 {
		out = append(out, parts[i])
	}
	return out
}

// 000086 rewrites the /agentic-workflow skill only where its body is still the
// text 000079 seeded, and its down puts that text back. A comparison against a
// text that differs by one byte would match no install and leave every seeded
// skill naming tools that no longer exist, with no error.
func TestToolSetSwitch_SkillTextsMatchTheSeed(t *testing.T) {
	const seedFile, upFile, downFile = "000079_seed_agentic_workflow_skill.up.sql",
		"000086_mcp_tool_set_switch.up.sql", "000086_mcp_tool_set_switch.down.sql"
	seed := quoted(t, seedFile, readMigration(t, seedFile), "$body$")
	if len(seed) != 1 {
		t.Fatalf("%s seeds %d bodies, want 1", seedFile, len(seed))
	}
	up, down := readMigration(t, upFile), readMigration(t, downFile)

	upOld, downOld := quoted(t, upFile, up, "$old$"), quoted(t, downFile, down, "$old$")
	if len(upOld) != 1 || upOld[0] != seed[0] {
		t.Errorf("%s does not match on the exact text %s seeded", upFile, seedFile)
	}
	if len(downOld) != 1 || downOld[0] != seed[0] {
		t.Errorf("%s does not restore the exact text %s seeded", downFile, seedFile)
	}

	upNew, downNew := quoted(t, upFile, up, "$new$"), quoted(t, downFile, down, "$new$")
	if len(upNew) != 1 || upNew[0] == seed[0] {
		t.Fatalf("%s writes %d new bodies, or the seeded one", upFile, len(upNew))
	}
	if len(downNew) != 2 || downNew[0] != upNew[0] || downNew[1] != upNew[0] {
		t.Errorf("%s does not undo only the exact text %s wrote", downFile, upFile)
	}
	for _, old := range []string{"list_workflows", "get_workflow`"} {
		if strings.Contains(upNew[0], old) {
			t.Errorf("%s's new body still names %s", upFile, old)
		}
	}
	if !strings.Contains(up, "UPDATE assistant_conversations SET claude_session_id = NULL") {
		t.Errorf("%s does not clear the chats' Claude sessions", upFile)
	}
}

// golang-migrate refuses two migrations of one version when it opens the
// source, which Migrate does on every API start. Two branches that each took
// the next free number merge without a git conflict, so the merged API won't
// boot, and CI never runs make test-db, where it would show. This opens the
// embedded files the way newMigrator does; the second half proves the check
// still bites.
func TestMigrations_NoTwoShareAVersion(t *testing.T) {
	if _, err := iofs.New(migrationsFS, "migrations"); err != nil {
		t.Fatalf("opening the embedded migrations: %v; if two share a version, renumber the branch's own to the next free one", err)
	}

	dup := fstest.MapFS{}
	for _, name := range []string{"000001_a.up.sql", "000001_a.down.sql", "000001_b.up.sql", "000001_b.down.sql"} {
		dup["migrations/"+name] = &fstest.MapFile{Data: []byte("SELECT 1;")}
	}
	var dupErr source.ErrDuplicateMigration
	if _, err := iofs.New(dup, "migrations"); !errors.As(err, &dupErr) {
		t.Fatalf("two migrations of version 1: err = %v, want source.ErrDuplicateMigration", err)
	}
}

// golang-migrate pairs an up with its down by version; a missing half fails
// only when someone migrates that way.
func TestMigrations_EachUpHasADown(t *testing.T) {
	entries, err := migrationsFS.ReadDir("migrations")
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, e := range entries {
		names[e.Name()] = true
	}
	for name := range names {
		if base, ok := strings.CutSuffix(name, ".up.sql"); ok && !names[base+".down.sql"] {
			t.Errorf("%s has no down migration", name)
		}
	}
}
