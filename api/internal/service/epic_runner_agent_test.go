package service

import (
	"os"
	"strings"
	"testing"

	"github.com/aidan-bailey/weaver/internal/assistant"
)

// The Epic Runner (ADEVT-1607) is an ordinary session agent that a migration
// seeds, so its row and its instructions are SQL that no Go code reads. These
// tests read the migration's source and hold it to the rules an admin's own
// session agent passes; the row a database ends up with is
// TestDB_EpicRunnerAgentMigration's, which runs only under make test-db.

const epicRunnerMigration = "../database/migrations/000122_seed_epic_runner_agent.up.sql"

// epicRunnerTag quotes the instructions in the migration.
const epicRunnerTag = "$epic_runner_instructions$"

// The seeded row's values.
const (
	epicRunnerID          = "4b052c12-8b56-4851-9b65-8617a9883aea"
	epicRunnerKey         = "epic-runner"
	epicRunnerName        = "Epic Runner"
	epicRunnerDescription = "Runs an epic you hold: triages its sub-items into batches, then designs, plans, builds and merges each batch"
	epicRunnerIcon        = "compass"
)

func epicRunnerSource(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile(epicRunnerMigration)
	if err != nil {
		t.Fatalf("reading %s: %v", epicRunnerMigration, err)
	}
	return string(raw)
}

// epicRunnerInstructions returns the text the migration writes between its two
// $epic_runner_instructions$ tags, and fails unless the file has exactly two.
func epicRunnerInstructions(t *testing.T) string {
	t.Helper()
	parts := strings.Split(epicRunnerSource(t), epicRunnerTag)
	if len(parts) != 3 {
		t.Fatalf("%s has no %s body: %d tags, want 2", epicRunnerMigration, epicRunnerTag, len(parts)-1)
	}
	return parts[1]
}

// The seeded instructions are ones the admin form would take for a session
// agent, name only tools a loom agent session has, and still say what the
// method turns on: each stage, the batch documents, the saved role text, the
// run log and the merge's two rules.
func TestEpicRunnerAgent_InstructionsFitASessionAgent(t *testing.T) {
	text := epicRunnerInstructions(t)

	if err := checkAgentInstructions(assistant.PlaceSession, text); err != nil {
		t.Errorf("the instructions (%d bytes) are not a session agent's: %v", len(text), err)
	}
	if strings.TrimSpace(text) != text {
		t.Error("the instructions start or end with white space")
	}
	checkPromptTools(t, loadToolSets(t), assistant.ToolSetAgent,
		[]promptText{{name: "the Epic Runner's instructions", text: text, named: true}})

	for _, want := range []string{
		"## Triage", "## The batch plan", "## Each batch",
		"**Design.**", "**Plan.**", "**Execution.**", "**Review and checks.**", "**Merge.**", "**Close-out.**",
		"batch-1-spec.md", "batch-1-plan.md", "epic-runner-role.md", `"Epic run"`,
		"[Instructions]", "--no-ff", "Never push the base",
		// The merge's guards: the checks ran on a tree that holds the base as
		// it is now, and a merge that stops on a conflict is undone.
		"merge-base --is-ancestor", "merge --abort",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the instructions lack %q", want)
		}
	}
}

// An admin who opens the seeded agent in the Agents form and saves it sends
// every field back through the service's rules, so each seeded value passes
// them as it stands.
func TestEpicRunnerAgent_RowPassesTheServicesRules(t *testing.T) {
	source := epicRunnerSource(t)
	for _, value := range []string{epicRunnerID, epicRunnerKey, epicRunnerName, epicRunnerDescription, epicRunnerIcon, assistant.PlaceSession, assistant.ToolSetAgent} {
		if literal := "'" + value + "'"; !strings.Contains(source, literal) {
			t.Errorf("%s lacks the literal %s", epicRunnerMigration, literal)
		}
	}

	if !assistantAgentKey.MatchString(epicRunnerKey) || reservedAgentKey(epicRunnerKey) {
		t.Errorf("the key %q is not one a custom agent may have", epicRunnerKey)
	}
	if got, err := agentLine(epicRunnerName, assistantAgentNameMax, errAssistantAgentNameInvalid); err != nil || got != epicRunnerName {
		t.Errorf("the name: agentLine = %q, %v; want it unchanged", got, err)
	}
	if got, err := agentLine(epicRunnerDescription, assistantAgentDescMax, errAssistantAgentDescriptionInvalid); err != nil || got != epicRunnerDescription {
		t.Errorf("the description: agentLine = %q, %v; want it unchanged", got, err)
	}
	if _, err := agentIcon(epicRunnerIcon); err != nil {
		t.Errorf("the icon %q: %v", epicRunnerIcon, err)
	}
	if _, err := agentToolSet(assistant.PlaceSession, assistant.ToolSetAgent); err != nil {
		t.Errorf("the tool set %q: %v", assistant.ToolSetAgent, err)
	}
}
