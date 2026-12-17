# The Epic Runner (hands-on) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Seed an ordinary session agent, `epic-runner`, whose instructions make one hand-started loom session run an epic in batches.

**Architecture:** One migration inserts one `assistant_agents` row with a fixed id; its instructions are the text of `docs/superpowers/plans/2026-12-17-epic-runner-instructions.md`, copied byte for byte. No Go, web or MCP code changes: two tests pin the row and its text, and three docs describe it.

**Tech Stack:** Postgres migration (golang-migrate, embedded), Go tests (`testing`, `dbtest`), Markdown docs.

**Spec:** `docs/superpowers/specs/2026-12-17-epic-runner-design.md`

## Global Constraints

- Work only under this session's worktree. Never edit the main checkout.
- Prefix every commit message with `[ADEVT-1607]`. Never add a `Co-Authored-By` trailer: the hook that rejects it is not installed in loom worktrees, so nothing stops a wrong one.
- Stage and commit by path. Never `git add -A`, `git add .` or `git commit -a`.
- Run Go and make through a `make` target or `mise exec -- <cmd>`; on a host without mise, through `nix develop -c <cmd>`. Under loom, every build or test is a `loom job`, run in the foreground.
- The row's values, exactly: key `epic-runner`; name `Epic Runner`; description `Runs an epic you hold: triages its sub-items into batches, then designs, plans, builds and merges each batch`; icon `compass`; place `session`; tool set `agent`; unattended rule `off`; `builtin` false; `model`, `effort`, `account` and `permission_mode` NULL.
- The row's fixed id: `4b052c12-8b56-4851-9b65-8617a9883aea`.
- The instructions are `docs/superpowers/plans/2026-12-17-epic-runner-instructions.md`, byte for byte, without its final newline. Do not reword, reflow or shorten them. They must stay within `assistant.MaxSessionAgentInstructionsBytes` (16,384) and name only tools of the `agent` set in `mcp/toolset.json`: the bare word `delete` is a tool name of another set, so it must not appear.
- No change to the API, the web app, the MCP server or `api/internal/service/agent_prompt.tmpl`.
- Never edit a migration that is on `main`. Take the new migration's number from `make migrate-new`.

## Review Focus

1. **An install where an admin already made a live agent with the key `epic-runner`.** The upgrade must succeed and leave that agent alone, up and down. Test: Task 1, subtest "leaves a live agent of that key alone".
2. **A rollback after a session ran as the seeded agent.** Comments, sessions, queued starts and actions reference the row with no delete action, so a plain `DELETE` would abort the down migration. Test: Task 1, subtest "a referenced agent is soft-deleted, then revived".
3. **Upgrade, rollback, upgrade.** The second up meets the fixed id again, soft-deleted. It must not fail on the primary key, and must not revive the row over a live agent that took the key meanwhile (the partial unique index on live keys would abort startup). Test: Task 1, the same subtest's last steps.
4. **An admin opens the seeded row in the Agents form and saves it unchanged.** The form sends every field back through the service's rules, so each seeded value must pass them. Test: Task 1, `TestEpicRunnerAgent_RowPassesTheServicesRules`.
5. **Every Start dialog now shows "Run as".** The picker appears once any session agent exists, and until now none did on a fresh database. Test: Task 3, the two E2E specs that start sessions and list agents.

---

### Task 1: The migration and its tests

**Files:**
- Create: `api/internal/database/migrations/<N>_seed_epic_runner_agent.up.sql` and `.down.sql` (with `make migrate-new name=seed_epic_runner_agent`; `<N>` is `000121` unless `main` took it)
- Create: `api/internal/service/epic_runner_agent_test.go`
- Create: `api/internal/database/epic_runner_agent_migration_test.go`
- Read, do not change: `docs/superpowers/plans/2026-12-17-epic-runner-instructions.md`, `api/internal/service/prompt_tools_test.go`, `api/internal/database/superpowers_workflow_skill_migration_test.go`, `api/internal/database/planner_agent_migration_test.go`

**Interfaces:**
- Consumes: `checkAgentInstructions(place, s string) error`, `agentLine(s string, limit int, refusal error) (string, error)`, `agentIcon(icon string) (string, error)`, `agentToolSet(place, name string) (string, error)`, `assistantAgentKey`, `reservedAgentKey(key string) bool`, `assistantAgentNameMax`, `assistantAgentDescMax` (all in `api/internal/service/assistant_agent.go`); `loadToolSets`, `checkPromptTools`, `promptText` (`api/internal/service/prompt_tools_test.go`); `database.MigrateTo(ctx, db, version)`, `dbtest.Open(t)`.
- Produces: the migration file name and number, which Task 2's docs cite; the test names `TestEpicRunnerAgent_InstructionsFitASessionAgent`, `TestEpicRunnerAgent_RowPassesTheServicesRules` and `TestDB_EpicRunnerAgentMigration`, which Task 2's docs cite.

- [ ] **Step 1: Create the empty migration pair**

Run: `make migrate-new name=seed_epic_runner_agent`
Expected: `Created migrations: 000121_seed_epic_runner_agent.{up,down}.sql` (use whatever number it prints everywhere below).

- [ ] **Step 2: Write the failing CI test, `api/internal/service/epic_runner_agent_test.go`**

Package `service`. It reads the up migration from `../database/migrations/<N>_seed_epic_runner_agent.up.sql` (a constant, as `toolSetSwitchMigration` is).

```go
// epicRunnerInstructions returns the text the migration writes between its two
// $epic_runner_instructions$ tags, and fails unless the file has exactly two.
func epicRunnerInstructions(t *testing.T) string

func TestEpicRunnerAgent_InstructionsFitASessionAgent(t *testing.T) {
	text := epicRunnerInstructions(t)
	// 1. checkAgentInstructions(assistant.PlaceSession, text) == nil
	// 2. strings.TrimSpace(text) == text
	// 3. checkPromptTools(t, loadToolSets(t), assistant.ToolSetAgent,
	//    []promptText{{name: "the Epic Runner's instructions", text: text, named: true}})
	// 4. the text contains each of:
	//    "## Triage", "## The batch plan", "## Each batch", "**Design.**", "**Plan.**",
	//    "**Execution.**", "**Review and checks.**", "**Merge.**", "**Close-out.**",
	//    "batch-1-spec.md", "batch-1-plan.md", "epic-runner-role.md", `"Epic run"`,
	//    "[Instructions]", "--no-ff", "Never push the base"
}

func TestEpicRunnerAgent_RowPassesTheServicesRules(t *testing.T) {
	// The seeded values, as constants of this test (Global Constraints).
	// 1. The migration's source contains each as a SQL literal: 'epic-runner',
	//    'Epic Runner', the description in quotes, 'compass', 'session', 'agent',
	//    and the fixed id.
	// 2. assistantAgentKey.MatchString(key) && !reservedAgentKey(key)
	// 3. agentLine(name, assistantAgentNameMax, ...) and
	//    agentLine(description, assistantAgentDescMax, ...) return the value unchanged
	// 4. agentIcon("compass") and agentToolSet(assistant.PlaceSession, "agent") succeed
}
```

- [ ] **Step 3: Run it to see it fail**

Run: `cd api && mise exec -- go test ./internal/service/ -run 'TestEpicRunnerAgent' -v`
Expected: FAIL, the migration "has no $epic_runner_instructions$ body" (the file is empty).

- [ ] **Step 4: Write the up migration**

A header comment in the style of `000115`: ADEVT-1607; an ordinary session agent, not a built-in; the fixed id is how the down finds it; migrations run once, so an admin's edit stays and a change to the shipped text needs a new migration; skipped when a live agent holds the key. Then exactly this statement, with the instructions file's bytes (minus its final newline) between the tags:

```sql
INSERT INTO assistant_agents (id, key, name, description, icon, instructions, tool_set, unattended_rule, builtin, place)
SELECT '4b052c12-8b56-4851-9b65-8617a9883aea', 'epic-runner', 'Epic Runner',
    'Runs an epic you hold: triages its sub-items into batches, then designs, plans, builds and merges each batch',
    'compass', $epic_runner_instructions$<the text>$epic_runner_instructions$, 'agent', 'off', false, 'session'
WHERE NOT EXISTS (
    SELECT 1 FROM assistant_agents WHERE key = 'epic-runner' AND deleted_at IS NULL
)
ON CONFLICT (id) DO UPDATE SET deleted_at = NULL, updated_at = now()
    WHERE assistant_agents.key = 'epic-runner';
```

Why each clause: `WHERE NOT EXISTS` skips the seed, and the revival, when a live agent holds the key. `ON CONFLICT (id)` is the second up after a down that soft-deleted the row: it revives the row as it was. Its `WHERE` keeps a soft-deleted row whose key an admin changed from coming back under a key that may be taken. Say this in SQL comments.

Write the file with a script that reads the instructions file, not by retyping the text.

- [ ] **Step 5: Write the down migration**

A header comment: only the row with the fixed id, so an admin's agent of this key, which the up skipped, survives a rollback; comments, sessions, queued starts and actions reference an agent with no delete action, so a referenced row is soft-deleted instead.

```sql
DO $$
BEGIN
    DELETE FROM assistant_agents WHERE id = '4b052c12-8b56-4851-9b65-8617a9883aea';
EXCEPTION WHEN foreign_key_violation THEN
    UPDATE assistant_agents SET deleted_at = now(), updated_at = now()
    WHERE id = '4b052c12-8b56-4851-9b65-8617a9883aea' AND deleted_at IS NULL;
END
$$;
```

- [ ] **Step 6: Check the migration carries the reviewed text, byte for byte**

Run (from the repo root, with the real number):

```bash
python3 -c "
import sys
sql = open('api/internal/database/migrations/000121_seed_epic_runner_agent.up.sql').read()
parts = sql.split('\$epic_runner_instructions\$')
want = open('docs/superpowers/plans/2026-12-17-epic-runner-instructions.md').read().rstrip('\n')
sys.exit(0 if len(parts) == 3 and parts[1] == want else 1)" && echo SAME
```

Expected: `SAME`. This is a one-time check, not a test: the migration is the text's home once it lands.

- [ ] **Step 7: Run the CI test to see it pass**

Run: `cd api && mise exec -- go test ./internal/service/ -run 'TestEpicRunnerAgent|TestPromptTools' -v -race`
Expected: PASS for both new tests and every `TestPromptTools_*`.

- [ ] **Step 8: Write the DB test, `api/internal/database/epic_runner_agent_migration_test.go`**

Package `database_test`, modelled on `superpowers_workflow_skill_migration_test.go`, with the same "runs only under `make test-db`" coverage comment. Constants `epicRunnerVersion = <N>`, `epicRunnerPrev = <N>-1`, `epicRunnerID = "4b052c12-8b56-4851-9b65-8617a9883aea"`. One test, `TestDB_EpicRunnerAgentMigration`, three subtests, each on its own `dbtest.Open(t)`:

1. **"seeds the agent, and the down migration removes it"**: migrate to prev, then up. Exactly one live row has key `epic-runner`; its id is `epicRunnerID`; name, description, icon, place, tool set and unattended rule are the Global Constraints' values; `builtin` is false; `model`, `effort`, `account` and `permission_mode` are NULL; `instructions` is non-empty and at most 16,384 bytes. Migrate to prev: no row has `epicRunnerID`. Migrate up again: one live row again.
2. **"leaves a live agent of that key alone"**: at prev, insert an admin's agent (`key 'epic-runner'`, `place 'session'`, `tool_set 'agent'`, `icon 'search'`, `instructions 'An admin wrote this.'`). Migrate up: it succeeds, the one `epic-runner` row still has the admin's instructions, and no row has `epicRunnerID`. Migrate to prev: the admin's row is still live and unchanged.
3. **"a referenced agent is soft-deleted, then revived"**: migrate up. Insert a user, a project, an item and a comment whose `via_agent_id` is `epicRunnerID` (the inserts of `planner_agent_migration_test.go` are the model). Migrate to prev: it succeeds, the row with `epicRunnerID` exists with `deleted_at` set, and the comment still references it. Migrate up: the row is live again and is the only live `epic-runner`. Migrate to prev again (soft-deleted again), insert an admin's live `epic-runner` as in subtest 2, migrate up: it succeeds, the seeded row stays soft-deleted and the admin's row is untouched.

Name any helper that runs a statement `runSQL`, as the neighbouring tests do.

- [ ] **Step 9: Run the DB test**

Run: `make test-db` (alone: not beside `make test` or an E2E run).
Expected: `TestDB_EpicRunnerAgentMigration` and its three subtests PASS; no other `TestDB_*` test fails.

- [ ] **Step 10: Commit**

```bash
git add api/internal/database/migrations/*_seed_epic_runner_agent.up.sql \
        api/internal/database/migrations/*_seed_epic_runner_agent.down.sql \
        api/internal/service/epic_runner_agent_test.go \
        api/internal/database/epic_runner_agent_migration_test.go
git commit -m "[ADEVT-1607] Seed the Epic Runner, an ordinary session agent that runs an epic in batches"
```

---

### Task 2: The docs

**Files:**
- Modify: `docs/claude/assistant-agents.md` (a new `###` part after "Adding a built-in session agent", before the session agents' "Traps")
- Modify: `docs/claude/INDEX.md` (the `assistant-agents.md` row)
- Modify: `docs/ARCHITECTURE.md` (after the bullet "**The `superpowers-workflow` skill**")
- Modify: `RELEASE_NOTES.md` (`# Unreleased`: one bullet under `## New Features`, one under `## API and upgrade notes`)

**Interfaces:**
- Consumes: Task 1's migration name and number, and its three test names.
- Produces: nothing later tasks use.

- [ ] **Step 1: `docs/claude/assistant-agents.md`, a part headed `### Seeding an ordinary session agent`**

It says, in the guide's own style (rule, why, what breaks, enforced by):

- The model is the Epic Runner (`<N>_seed_epic_runner_agent`): a row with `builtin` false and a fixed id, no `BuiltinAgents` entry and no reserved key, so an admin can edit or delete it and nothing in code looks it up.
- The up skips when a live agent holds the key, and revives its own soft-deleted row only while that row still has the key. The down acts on the fixed id alone, deleting the row, or soft-deleting it when anything references it. **Enforced** by `TestDB_EpicRunnerAgentMigration`, which runs only under `make test-db`.
- The text is frozen by the migration: a change to the shipped text is a new migration that updates the row only where its instructions still equal the old text, so an admin's edit survives. **Convention.**
- The instructions must fit `MaxSessionAgentInstructionsBytes` and name only the `agent` set's tools; the bare word `delete` is another set's tool name. **Enforced** by `TestEpicRunnerAgent_InstructionsFitASessionAgent`.
- A role can differ from the frame's "How to work" steps and can't lift a line that begins "Never" (`agent_prompt.tmpl`). Those lines name the session's own item, so instructions that act on other items say so outright. **Convention** — a session that refuses to move a sub-item.
- Trap: the Start dialog shows "Run as" once any session agent exists, and a seeded one exists on every database, the E2E one included. **Convention** — a spec that asserts the dialog's fields by position or count.

Also extend the file's first heading and its **Symptom** line with seeding a session agent, and the `INDEX.md` row's description with "seeding an ordinary session agent by migration".

- [ ] **Step 2: `docs/ARCHITECTURE.md`, one bullet after the `superpowers-workflow` skill's**

"**The Epic Runner** (migration `<N>_seed_epic_runner_agent`)": an ordinary session agent, seeded once; a person starts it by hand on an epic they hold ("Run as"); one session and one branch; it triages the sub-items into batches, waits for approval of the batch plan and of each batch's design, builds each batch with subagents, merges it into the local base unpushed, and moves the batch's sub-items along Superpowers Workflow's statuses with its session key (which runs no transition actions); its instructions travel in the first prompt only, so it saves them on the epic as `epic-runner-role.md` and keeps a run log comment. It names the spec `docs/superpowers/specs/2026-12-17-epic-runner-design.md` and says the agent-user manager is ADEVT-1615's.

- [ ] **Step 3: `RELEASE_NOTES.md`**

- New Features: "**Epic Runner** — a session agent that runs an epic you hold…": what a person does (start a session on the epic and pick Epic Runner in "Run as"), what it does, where it waits for you (the batch plan, each batch's design), what it leaves on the items (`batch-N-spec.md`, `batch-N-plan.md`, a comment with the merged commits, Done), that it merges into the local default branch and never pushes it, that sub-items must be on Superpowers Workflow to be moved, and that an admin edits or deletes it on the Agents page.
- API and upgrade notes: "**Epic Runner on upgrade**": migration `<N>` seeds it, skipped when a live agent has the key `epic-runner`; every Start dialog gains "Run as" once it exists; rolling back removes it, or soft-deletes it when a session ran as it.

- [ ] **Step 4: Lint the docs**

Run: `make lint-docs`
Expected: PASS. (If it fails on a `.claude/` path, a scheduled-wakeup lock file is in the worktree: remove it and run again.)

- [ ] **Step 5: Commit**

```bash
git add docs/claude/assistant-agents.md docs/claude/INDEX.md docs/ARCHITECTURE.md RELEASE_NOTES.md
git commit -m "[ADEVT-1607] The agents guide, the architecture and the release notes describe the Epic Runner"
```

---

### Task 3: The gates on the merged tree

**Files:**
- Modify only what a gate shows broken. A spec under `test/e2e/tests/` that assumed no session agent exists is in scope; say which and why in the commit.

**Interfaces:**
- Consumes: Tasks 1 and 2, committed.
- Produces: the gate results the closing summary reports.

- [ ] **Step 1: Merge the local default branch**

Run: `git merge main`
Expected: no conflict. Then `ls api/internal/database/migrations | tail -4`: if `main` brought a migration with our number, rename our pair to the next number and change the number in both test files and the three docs, in one commit.

- [ ] **Step 2: The whole test suite**

Run: `make test`
Expected: PASS (`test-api`, `test-mcp`, `test-web`, `lint-docs`, `lint-ci`).

- [ ] **Step 3: The DB tests, after Step 2 has finished**

Run: `make test-db`
Expected: PASS.

- [ ] **Step 4: The two E2E specs a seeded session agent can reach**

In a private Docker stack, by the procedure of `docs/claude/e2e-one-spec-docker.md` (its own compose project name, torn down at the end; `--workers=2`): run the projects `admin-session-agents` (`tests/admin/session-agents.spec.ts`) and `admin-assistant-agents` (`tests/admin/assistant-agents.spec.ts`) with `--no-deps` after `--project=setup`.
Expected: both PASS. A failure that comes from the seeded agent (an extra row in the agents list, "Run as" present where a spec expected none) is fixed in the spec, never by changing the seed. A failure unrelated to the seed is reported, not fixed here.

- [ ] **Step 5: Commit whatever Steps 1 to 4 changed**

```bash
git add <the paths changed>
git commit -m "[ADEVT-1607] <what the gate showed and what changed>"
```

Skip the commit when nothing changed beyond the merge.
