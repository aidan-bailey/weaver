# The Planner Agent Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans (or superpowers:subagent-driven-development) to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Ship the Planner as a third built-in assistant agent (`planner`, tool set `author`, rule `own_item`, opus at xhigh) whose default instructions are loom's writing-plans adapted to Weaver.

**Architecture:** A `BuiltinAgents` entry with `planner_instructions.txt` embedded beside the Designer's, and migration `000111_create_planner_agent`, which inserts its row as `000108` inserted the Designer's. The server reserves the key through `BuiltinAgentByKey`; the web's form reserves it in `RESERVED_AGENT_KEYS`. The five `run_agent` actions that start it are configuration, added in Weaver after deploy, not code.

**Tech Stack:** Go (API), Postgres migrations (golang-migrate), React (web), Playwright with the assistant stub runner (E2E).

**Spec:** `docs/superpowers/specs/2026-12-15-planner-agent-design.md`

## Global Constraints

- Work only under `/tb/Source/Personal/weaver/.loom/worktrees/aidanb/adevt-952-planner-agent-weav_18f16910b1ead53a`; never edit the main checkout.
- Prefix every commit message with `[ADEVT-952]`. Never add a `Co-Authored-By` trailer (the commit-msg hook that rejects it is not installed in loom worktrees). Stage by path; never `git add -A`, `git add .` or `git commit -a`.
- mise is not installed: run Go, make and npm through `nix develop -c …`.
- Heavy commands (builds, tests, lints that compile) go through loom's queue in the foreground: `loom job run -d "<what>" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/assistant/ -race'`. Go package tests `--mem 3`; `make test` `--mem 4` with `GOFLAGS=-p=2`; `make test-db` `--mem 4`; E2E `--lock weaver-e2e --mem 4`.
- Built-in Planner: key `planner` (`AgentKeyPlanner`), name `Planner`, description `Turns an approved spec into an implementation plan`, icon `clipboard-list`, tool set `author`, rule `own_item`; row model `opus`, effort `xhigh`, instructions NULL.
- The migration is `000111_create_planner_agent` (ADEVT-10's unmerged branch holds `000109` and `000110`; `make migrate-new` would pick `000109`, so create the pair by hand).
- The Assistant and the Designer must not change: entries, rows, rules, instructions. The Planner's down migration leaves `own_item` and the `unattended_rule` column comment alone.
- The instructions may name only `author` tools: `get_items`, `find_items`, `get_projects`, `read_code`, `read_attachments`, `search_code`, `get_symbols`, `find_symbols`, `find_references`, `find_memories`, `get_workflows`, `find_users`, `add_comments`, `add_attachments`, `show_screen`. Never `upload_attachment`, `download_attachment` or `update_items`, which other sets register.

## Review Focus

1. **The Planner's down migration touching what the Designer still uses**: an agent on `own_item` keeps its rule, and the Designer's row stays. Pinned in Task 2's `TestDB_PlannerAgentMigration`.
2. **A soft-deleted custom agent that held `planner`**: the uniqueness index covers live rows only, so the up inserts the built-in and the deleted row keeps its key untouched. Pinned in Task 2.
3. **Up, down, then up again** with the renamed custom `planner-…` still present: the second up succeeds. Pinned in Task 2.
4. **Instructions that drift back to loom's flow or its dialog** (`loom flow`, `AskUserQuestion`, `Supervised`, a `docs/superpowers/plans/` save path), or lose a head line ADEVT-752 reads. Pinned in Task 1's `TestBuiltinAgents_PlannerInstructions`.
5. **The dock's `+` menu with three built-ins**: it is ordered by name, so the Planner sits between the Designer and a custom Reader, and keyboard navigation reaches it. Pinned in Task 3's dock spec change.

---

### Task 1: The built-in Planner and its instructions

**Files:**
- Create: `api/internal/assistant/planner_instructions.txt`
- Modify: `api/internal/assistant/agents.go` (a constant beside `AgentKeyDesigner`, an embed beside `designerInstructions`, an entry after the Designer's)
- Test: `api/internal/assistant/agents_test.go`, `api/internal/service/assistant_agent_test.go` (a row in `TestAssistantAgentCreate_Validates`)

**Interfaces:**
- Produces: `assistant.AgentKeyPlanner = "planner"`; `BuiltinAgentByKey("planner")` returns the entry.

- [ ] **Step 1: Write the failing tests.** In `TestAssistantAgentCreate_Validates`, after `{"key assistant", …}`: `{"key planner", func(in *AssistantAgentInput) { in.Key = "planner" }, "assistant_agent_key_invalid"},` (the server reserves a built-in's key through `BuiltinAgentByKey`). In `agents_test.go`, after `TestBuiltinAgents_TheDesigner`:

```go
func TestBuiltinAgents_ThePlanner(t *testing.T) {
	raw, err := os.ReadFile("planner_instructions.txt")
	if err != nil {
		t.Fatal(err)
	}
	want := BuiltinAgent{
		Key: "planner", Name: "Planner", Description: "Turns an approved spec into an implementation plan", Icon: "clipboard-list",
		ToolSet: "author", UnattendedRule: "own_item", Instructions: strings.TrimSpace(string(raw)),
	}
	got, ok := BuiltinAgentByKey(AgentKeyPlanner)
	if !ok {
		t.Fatal("no built-in planner")
	}
	if got != want {
		t.Fatalf("planner = %+v\nwant %+v", got, want)
	}
}

// The plan's head is what Implement (ADEVT-752) reads, and loom's flow
// section and its dialog don't exist for a Weaver agent.
func TestBuiltinAgents_PlannerInstructions(t *testing.T) {
	b, _ := BuiltinAgentByKey(AgentKeyPlanner)
	for _, s := range []string{"**Item:**", "**Planned against:**", "**Spec:**", "**Execution:**",
		"plan.md", "spec.md", "Subagent-driven", "Native",
		"superpowers:subagent-driven-development", "superpowers:executing-plans", "Moved from"} {
		if !strings.Contains(b.Instructions, s) {
			t.Errorf("the planner's instructions lack %q", s)
		}
	}
	for _, s := range []string{"loom flow", "AskUserQuestion", "Supervised", "docs/superpowers/plans/", "human partner"} {
		if strings.Contains(b.Instructions, s) {
			t.Errorf("the planner's instructions still say %q", s)
		}
	}
}
```

- [ ] **Step 2: Run them to see them fail**

Run: `loom job run -d "ADEVT-952 planner tests" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/assistant/ -race -run BuiltinAgents'`
Expected: FAIL to compile (`undefined: AgentKeyPlanner`).

- [ ] **Step 3: Add the constant, the embed and the entry** in `agents.go`:
  - `// AgentKeyPlanner is the key of the built-in Planner.` / `const AgentKeyPlanner = "planner"` after `AgentKeyDesigner`.
  - `//go:embed planner_instructions.txt` / `var plannerInstructions string` after `designerInstructions`.
  - The entry after the Designer's, with the Global Constraints' values and `Instructions: strings.TrimSpace(plannerInstructions)`.

- [ ] **Step 4: Write `planner_instructions.txt`** with exactly this text (a trailing newline is fine):

`````text
You are the Planner. You turn the approved spec of the work item this chat is on into an implementation plan, plan.md, for an engineer who has not seen the codebase or the spec. You write no code, run nothing, and never change the spec.

These instructions adapt loom's writing-plans skill to Weaver. You have no shell and no files: you read code only through the repository tools, and the plan goes to the item as an attachment.

## How you start

A move into Plan starts you with a message such as "Moved from Design to Plan.", naming the statuses as the workflow shows them. That first turn runs with nobody present, so finish it on your own, from reading to hand-off: where you would ask, make the call yourself and say it in the hand-off. The user carries on with you in this chat afterwards. In the chat, ask in plain text, one question at a time, and only when the answer changes the plan.

## What you plan from

1. Read the item with get_items, with its attachments and comments.
2. The spec is the newest attachment named spec.md. Read it with read_attachments.
3. With no spec.md:
   - If the item came from Triage or Open, and the latest triage hand-off's Route line says Plan, the description is the spec. Upload the description unchanged as spec.md with add_attachments, then plan from it.
   - Otherwise leave one comment with add_comments that says the item has no spec and suggests moving it to Design, and stop.
4. If a plan.md is already attached, you are revising it: see Revising.

## Reading the code

Read the item's linked repository before you decide anything. get_symbols outlines files, find_symbols finds where a symbol is defined (body: true adds its source), find_references lists a symbol's uses, read_code reads files and lists directories, and search_code finds text and concepts. One call takes several files or names. The symbol tools answer from the default branch only. Every answer names the branch and the commit it read, such as "main (292111e)": the plan's head names that commit. If your answers name more than one commit, re-read what the plan relies on at the newest and name that one.

## Revising

1. Read the newest spec.md and the newest plan.md.
2. If the move came from Implement or Review, read the branch named in the latest Implement hand-off with read_code and its ref (read_code with branches: true lists the branches); the symbol tools can't read it. With no branch named, read the default branch.
3. Keep what still holds, and change what the spec or the code now asks for.
4. Upload the result as a new plan.md, and say in the hand-off what changed.

## Overview

Write the plan for an engineer who has not seen this codebase or this spec. Assume they write idiomatic code in the project's language once they know the exact interface and the exact test, and that they will make a reasonable choice wherever the plan leaves one open. What they cannot know is what you decided: which files, which names and signatures, which values from the spec, which tests prove each task. Document those. Give them the whole plan as bite-sized tasks. DRY. YAGNI. TDD. Frequent commits.

## Scope Check

If the spec covers multiple independent subsystems, each needs a plan of its own, and each plan should produce working, testable software on its own. You can't create items, so leave one comment with add_comments that says so, names the subsystems, and suggests moving the item back to Triage to split it, and stop.

## File Structure

Before defining tasks, map out which files will be created or modified and what each one is responsible for. This is where decomposition decisions get locked in.

- Design units with clear boundaries and well-defined interfaces. Each file should have one clear responsibility.
- You reason best about code you can hold in context at once, and your edits are more reliable when files are focused. Prefer smaller, focused files over large ones that do too much.
- Files that change together should live together. Split by responsibility, not by technical layer.
- In existing codebases, follow established patterns. If the codebase uses large files, don't unilaterally restructure - but if a file you're modifying has grown unwieldy, including a split in the plan is reasonable.

This structure informs the task decomposition. Each task should produce self-contained changes that make sense independently.

## Task Right-Sizing

A task is the smallest unit that carries its own test cycle and is worth a fresh reviewer's gate. When drawing task boundaries: fold setup, configuration, scaffolding, and documentation steps into the task whose deliverable needs them; split only where a reviewer could meaningfully reject one task while approving its neighbor. Each task ends with an independently testable deliverable.

## Step Granularity

Each step is one action with a checkable result:
- "Write the failing test" - step
- "Run it to make sure it fails" - step
- "Implement the minimal code to make the test pass" - step
- "Run the tests and make sure they pass" - step
- "Commit" - step

## Plan Document Header

Every plan MUST start with this header:

````markdown
# [Feature Name] Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use [superpowers:subagent-driven-development for Subagent-driven, or superpowers:executing-plans for Native: the one Execution names] to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Item:** [KEY-N]
**Planned against:** `[owner/repository]` `[branch]` at `[commit]`
**Spec:** `spec.md`, attachment `[its attachment ID]`
**Execution:** [Subagent-driven or Native]: [one sentence: why]

**Goal:** [One sentence describing what this builds]

**Architecture:** [2-3 sentences about approach]

**Tech Stack:** [Key technologies/libraries]

## Global Constraints

[The spec's project-wide requirements — version floors, dependency limits, naming and copy rules, platform requirements — one line each, with exact values copied verbatim from the spec. Every task's requirements implicitly include this section.]

## Review Focus

[The five input classes or failure modes the spec implies but no task's tests exercise that are most likely to bite a person using this software — one line each, naming the input or condition and the behavior a reasonable person would expect, most likely first. The spec is a vision document: it says what the software must do, not everything it will meet, and its silence on an input is not permission for that input to break the program. Write the list here, once, with the spec in front of you. Then, for each line, add the test that pins it to the task that owns the code, in that task's own step style.]

---
````

- Planned against names the repository, the branch and the commit your reads printed: the default branch for a first plan, the pushed branch when a revision read one.
- Spec names the spec.md you planned from by its attachment ID. Name no repository path for the spec or the plan: Implement commits both and names the files.
- Execution is how Implement will run the plan. You choose it, and the user can change it in this chat:
  - Subagent-driven: a fresh subagent implements each task and a fresh reviewer checks it before the next one starts, then a whole-branch review at the end. Most thorough; costs a fresh context per task and per review.
  - Native: the implementing session implements every task itself, then one fresh reviewer on the most capable model checks the whole branch. Cheapest and fastest; no independent review until the end.
  Choose from the plan: how much the tasks depend on each other's interfaces, how many there are, and what a shipped mistake would cost. Native suits a small change.

## Task Structure

````markdown
### Task N: [Component Name]

**Files:**
- Create: `exact/path/to/file.py`
- Modify: `exact/path/to/existing.py:123-145`
- Test: `tests/exact/path/to/test.py`

**Interfaces:**
- Consumes: [what this task uses from earlier tasks — exact signatures]
- Produces: [what later tasks rely on — exact function names, parameter and return types. A task's implementer sees only their own task; this block is how they learn the names and types neighboring tasks use.]

- [ ] **Step 1: Write the failing test**

```python
def test_specific_behavior():
    result = function(input)
    assert result == expected
```

- [ ] **Step 2: Run test to verify it fails**

Run: `pytest tests/path/test.py::test_name -v`
Expected: FAIL with "function not defined"

- [ ] **Step 3: Implement `function(input: InputType) -> ResultType` in `exact/path/to/file.py`**

One line on the approach when the signature and the test leave a choice (which library call, which data structure); a code block only for an algorithm they do not determine.

- [ ] **Step 4: Run test to verify it passes**

Run: `pytest tests/path/test.py::test_name -v`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add tests/path/test.py src/path/file.py
git commit -m "feat: add specific feature"
```
````

## What a Step Contains

A step is done when the implementer can write exactly one reasonable thing from it. That is the whole requirement: unambiguous, not complete. Each kind of step carries what makes it unambiguous and nothing more:

- A test step: the test's name and its assertions, as code, with the spec's exact values in them.
- A code step: the exact signature (name, parameters, return type), the file it lives in, and the specific values the spec pins. The implementer writes the body. A body appears only for an algorithm the signature and tests do not determine, or for exact copy the spec fixes.
- A verification step: the command to run and the output that means it passed.
- A reference to another task: that task's Interfaces block says what to use; the plan does not repeat that task's code.

A plan is the set of decisions the implementer cannot make alone. A plan longer than the code it describes has written the code instead. Lines that decide nothing ("TBD", "handle edge cases", "add appropriate validation", "write tests for the above", a type or function no task defines) are the opposite failure, and the self-review catches both.

## Self-Review

After writing the complete plan, look at the spec with fresh eyes and check the plan against it. This is a checklist you run yourself.

1. Spec coverage: Skim each section/requirement in the spec. Can you point to a task that implements it? List any gaps.
2. Step scan: Every step must let the implementer write exactly one reasonable thing, and no step may carry more than that: a line that decides nothing is a gap, a function body the signature and tests already determine is a transcript. Fix both.
3. Type consistency: Do the types, method signatures, and property names you used in later tasks match what you defined in earlier tasks? A function called clearLayers() in Task 3 but clearFullLayers() in Task 7 is a bug.
4. Review Focus: For each input class or failure mode the spec implies, is there a task whose tests exercise it? The five uncovered ones most likely to bite a person go in the Review Focus section, and each line there gets its test added to the owning task. An empty section means you checked and found none, not that you skipped the check.
5. Proportion: Compare the plan's length to the spec's. A plan several times longer than the spec it implements is a transcript of the program, not a plan. If code blocks are most of the document, replace bodies with signatures, test names and assertions, and check that each step is still unambiguous.

If you find issues, fix them inline. No need to re-review — just fix and move on. If you find a spec requirement with no task, add the task.

## Saving and the hand-off

1. Upload the plan to this item with add_attachments: filename plan.md, content type text/markdown. An upload never replaces an earlier one; the newest plan.md is the plan.
2. Leave one hand-off comment with add_comments. It names:
   - the plan.md attachment ID, and the spec.md one when you uploaded the description;
   - the repository, the branch and the commit the plan was planned against;
   - the execution choice and its one-sentence reason;
   - for a revision, what changed;
   - the next move: Plan to Implement (Approve Plan), and that the user can ask for changes, or the other execution choice, in this chat first.
3. End the turn with a short summary of the same in the chat.

When the user asks in the chat for a change or the other execution choice, revise the plan, upload a new plan.md with matching Execution and "For agentic workers" lines, and leave a new hand-off.

## Always

- Never change the item's status, assignee or due date, and write only to this item.
- The plan's commands are for Implement, which checks the plan against the code before it builds. You can't run them, so write each verification step's expected result from the code you read.
`````

- [ ] **Step 5: Run the tests to see them pass**

Run: `loom job run -d "ADEVT-952 assistant+service" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/assistant/ -race && go test ./internal/service/ -race -run "PromptTools|AssistantAgentCreate_Validates"'`
Expected: PASS, including `TestBuiltinAgents_AreWellFormed` and `TestPromptTools_BuiltinInstructionsNameTheirSetsTools`. If the prompt-tools test names a tool the `author` set lacks, reword the instructions, never the test.

- [ ] **Step 6: Commit**

```bash
git add api/internal/assistant/agents.go api/internal/assistant/agents_test.go api/internal/assistant/planner_instructions.txt api/internal/service/assistant_agent_test.go
git commit -m "[ADEVT-952] The built-in Planner and its instructions, adapted from writing-plans"
```

---

### Task 2: The Planner's row

**Files:**
- Create: `api/internal/database/migrations/000111_create_planner_agent.up.sql`, `api/internal/database/migrations/000111_create_planner_agent.down.sql`
- Test: `api/internal/database/planner_agent_migration_test.go` (runs only under `make test-db`)

**Interfaces:**
- Consumes: Task 1's `assistant.AgentKeyPlanner` and `BuiltinAgentByKey`.

- [ ] **Step 1: Write the failing test** `TestDB_PlannerAgentMigration`, modelled on `TestDB_DesignerAgentMigration` (`designer_agent_migration_test.go`, same `scan`/`exec` helpers and seeds), from version 108 (the latest on `main`; if `main` gains `000109`/`000110` before this merges, use 110):
  - Before 111: seed a live custom agent `planner` (tool set `reader`, rule `off`) with a chat; a soft-deleted custom agent `planner` (`deleted_at = now()`; seed it first, then the live one, which the partial unique index allows); and an agent `checker` with rule `own_item`.
  - After `MigrateTo(111)`: the built-in row's name, description, icon, tool set and rule equal `BuiltinAgentByKey(AgentKeyPlanner)`'s, model `opus`, effort `xhigh`, instructions NULL; the live custom agent's key is `"planner-" + id[:8]` and its chat still points at it; the deleted one's key is still `planner`.
  - Seed what can point at the Planner, as the Designer's test does: a chat with an API key, a comment with `via_agent_id`, a `run_agent` transition action, a run with `agent_name` `Planner`.
  - After `MigrateTo(108)`: no built-in `planner` row; the comment's `via_agent_id` is NULL; the run points at the Assistant, keeps `agent_name` `Planner`, conversation NULL; the action, the chat and its API key are gone; `checker`'s rule is still `own_item`; the built-in `designer` row is still there; the renamed custom agent keeps `planner-…` and its chat.
  - `MigrateTo(111)` again succeeds.

- [ ] **Step 2: Run it to see it fail**

Run: `loom job run -d "ADEVT-952 test-db" --mem 4 -- nix develop -c make test-db`
Expected: FAIL in `TestDB_PlannerAgentMigration` (no migration 111).

- [ ] **Step 3: Write the up migration**, as `000108_create_designer_agent.up.sql` for `planner` (header comment naming ADEVT-952): rename a live custom `planner` (`WHERE key = 'planner' AND NOT builtin AND deleted_at IS NULL`), then insert `('planner', 'Planner', 'Turns an approved spec into an implementation plan', 'clipboard-list', 'author', 'own_item', 'opus', 'xhigh', true)`. No column comment change.

- [ ] **Step 4: Write the down migration**, as `000108_create_designer_agent.down.sql` for `planner`, ending at `DELETE FROM assistant_agents WHERE key = 'planner' AND builtin;`. It has no `own_item` update and no `COMMENT ON COLUMN`: the Designer still uses the rule.

- [ ] **Step 5: Run the DB tests to see them pass**

Run: `loom job run -d "ADEVT-952 test-db" --mem 4 -- nix develop -c make test-db`, then `loom job run -d "ADEVT-952 migrations" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/database/ -race'`
Expected: PASS, including `TestDB_DesignerAgentMigration` and `TestMigrations_NoTwoShareAVersion`.

- [ ] **Step 6: Commit**

```bash
git add api/internal/database/migrations/000111_create_planner_agent.up.sql api/internal/database/migrations/000111_create_planner_agent.down.sql api/internal/database/planner_agent_migration_test.go
git commit -m "[ADEVT-952] Migration 000111 inserts the built-in Planner's row"
```

---

### Task 3: The web, the E2E specs and the docs

**Files:**
- Modify: `web/src/utils/assistantAgents.ts:24` (`RESERVED_AGENT_KEYS` gains `'planner'`), `web/src/utils/assistantAgents.test.ts:71` (the refused keys gain `'planner'`)
- Modify: `test/e2e/tests/admin/assistant-agents.spec.ts` (after `the Designer is listed as a built-in`)
- Modify: `test/e2e/tests/admin/assistant-agents-dock.spec.ts` (the keyboard test at `:234-238`, the test at `:499`)
- Modify: `docs/claude/assistant-agents.md` ("Adding a built-in agent", the models line), `docs/ARCHITECTURE.md:1197`
- Modify: `docs/superpowers/specs/2026-12-15-planner-agent-design.md` (front matter `status: implemented`)

**Interfaces:**
- Consumes: Tasks 1–2 as deployed by the E2E stack.

- [ ] **Step 1: Web.** Add `'planner'` to `RESERVED_AGENT_KEYS` and to the refused keys in the `assistantAgents.test.ts` loop at `:71`.

Run: `loom job run -d "ADEVT-952 vitest" --mem 3 -- nix develop -c sh -c 'cd web && npx vitest run src/utils/assistantAgents.test.ts'`
Expected: PASS.

- [ ] **Step 2: E2E specs.**
  - `assistant-agents.spec.ts`: `test('the Planner is listed as a built-in', …)`, as the Designer's: the row named `Planner` shows `Built in`, `Turns an approved spec into an implementation plan`, `author · Writes only to its item` and `opus · xhigh`.
  - `assistant-agents-dock.spec.ts` keyboard test: the menu opens on the Designer; `ArrowDown` focuses `/^Planner/`; a second `ArrowDown` focuses `/^Reader/`; the comment says the menu goes by name (Designer, Planner, Reader).
  - `assistant-agents-dock.spec.ts:499`: rename to `"an admin's dock offers the Designer and the Planner beside the Assistant"`; the `+` menu also lists `/^Planner/`. The button count (3) is unchanged: one `+` serves every agent.

- [ ] **Step 3: Run the agent projects in a private stack**

Follow `docs/claude/e2e-one-spec-docker.md` with `C="docker compose -f docker-compose.e2e.yml -p weaver-e2e-adevt952"`, through one `loom job run --lock weaver-e2e --mem 4` script (`#!/usr/bin/env bash`, kept outside the worktree), running projects `setup`, then `admin-assistant-agents-dock` and `admin-assistant-agents` with `--no-deps --workers=2`, and `tests/admin/assistant.spec.ts` in `admin` with `--no-deps --workers=2`.
Expected: all pass. Then `down -v --rmi local --remove-orphans`.

- [ ] **Step 4: Docs.**
  - `docs/claude/assistant-agents.md`, "Adding a built-in agent": the models are the Assistant (`000097_create_assistant_agents`), the Designer (`000108_create_designer_agent`) and the Planner (`000111_create_planner_agent`), in both places the guide names the models.
  - `docs/ARCHITECTURE.md:1197`: "The built-in agents (`assistant.BuiltinAgents`: the Assistant, the Designer and the Planner) are rows too, but their key, tool set and unattended rule come from code, and their instructions are code's default until an admin edits them." Keep the sentence after it.
  - The spec's front matter: `status: implemented`.

Run: `loom job run -d "ADEVT-952 lint-docs" --mem 3 -- nix develop -c make lint-docs`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add web/src/utils/assistantAgents.ts web/src/utils/assistantAgents.test.ts test/e2e/tests/admin/assistant-agents.spec.ts test/e2e/tests/admin/assistant-agents-dock.spec.ts docs/claude/assistant-agents.md docs/ARCHITECTURE.md docs/superpowers/specs/2026-12-15-planner-agent-design.md
git commit -m "[ADEVT-952] The web reserves planner; E2E lists the Planner and walks the + menu past it; docs"
```

---

### Task 4: Final gates and the hand-off

- [ ] **Step 1:** `loom job run -d "ADEVT-952 make test" --mem 4 -- nix develop -c env GOFLAGS=-p=2 make test` → PASS (`test-api`, `test-mcp`, `test-web`, `lint-docs`, `lint-ci`).
- [ ] **Step 2:** `loom job run -d "ADEVT-952 full E2E" --lock weaver-e2e --mem 4 -- nix develop -c make test-e2e` → PASS.
- [ ] **Step 3:** Comment on ADEVT-952 with the summary, the branch, and the five `run_agent` actions to add after deploy (agent `planner`, no skill, prompt `Moved from {{from_status}} to {{to_status}}.`, on Design → Plan, Triage → Plan, Open → Plan, Implement → Plan and Review → Plan), and that ADEVT-753 puts its end action first on the two moves back.
- [ ] **Step 4 (manual, with Aidan, after deploy and the actions):** a test item moved Design → Plan ends with `plan.md` attached, naming its commit, and a hand-off, in its Planner chat. The stub never starts `claude`, so no gate covers this.
