# Assistant agents, item 5: `run_agent` and the unattended rules. Implementation plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A move can run any assistant agent whose unattended rule allows it, with a skill, a prompt or both, in the mover's chat with that agent on the item, and the run is judged by that agent's rule (`off`, `read_only`, `standard`) as recorded when it started.

**Architecture:** `run_agent` replaces `run_assistant_skill` as the fourth transition action type. An action stores its agent's row id (`agent_id`) and reads the key back through a join; a run stores the agent's id and name when queued and its rule's name when it turns `running`. `DecideUnattended` takes the rule's name. The run mark on a chat's state carries that name, so `handle` judges each approval by it, and `ReattachRun` gets it from the run's row after a restart. A save under the old type name becomes `run_agent` naming the Assistant, unless that would re-point an action that names another agent.

**Tech Stack:** Go (chi, `database/sql` with lib/pq, zerolog) in `api/`; the `mcp/` Go module; React, TanStack Query, i18next and Vitest in `web/`; Playwright against the stub runner in `test/e2e/`.

**Spec:** `docs/superpowers/specs/2026-12-13-assistant-agents-groundwork-design.md`, section 8 (and section 1's two refusals). **Epic plan:** `docs/superpowers/plans/2026-12-13-assistant-agents-groundwork.md`, "Item 5" and "The names the items share". This plan keeps the epic's names: `model.TransitionActionRunAgent`, `TransitionAction.Agent *string` / `AgentID *uuid.UUID`, `TransitionActionTypeRule.AgentRequired`, `TransitionActionOptions.Agents`, `DecideUnattended(rule, tool, input)`, `RunRefusedReadOnly`, `EnsureRunChat(ctx, user, workItemID, agentID)`, `AssistantRunTurn.Rule` / `SkillName`, and `AssistantRun.AgentID` / `UnattendedRule` / `SkillName *string`. It adds `AssistantRun.AgentName` (the failure note names the agent, and a run keeps its own copy of what it shows).

## Global Constraints

- **The type.** `run_agent` carries `agent` (a key, required), `skill_name` (optional) and `prompt` (optional), with at least one of skill and prompt. Session policy `item_chat` only, no context fields, never `post_output_as_comment`. `agent` on any other type is refused.
- **The alias.** A create that says `run_assistant_skill` is saved as `run_agent` naming the Assistant and logs a warning. So is an update, unless the stored action is `run_agent` naming another agent: that update is refused with 400. `run_assistant_skill` together with `agent` is refused with 400. An update that sends no type is an ordinary partial update. **Reads always say `run_agent`.**
- **The rules.** `off`: no action may name the agent, and a queued run of it fails at start. `read_only`: the tool set's no-ask tools run as always, and every call that asks is refused with reason `read_only`. `standard`: exactly today's `DecideUnattended`. An unknown or empty rule name refuses everything.
- **A run is judged by the rule its agent had when it started**, written on the run's row as it turns `running`; `ReattachRun` reads it from there.
- **Checks.** Saving: the agent exists (`transition_action_agent_unknown`) and its rule isn't `off` (`transition_action_agent_not_unattended`). A move and a run's start check the same two and fail the action or the run with those keys. A prompt that renders to nothing, with no skill, fails the move's action with `transition_action_prompt_empty`.
- **A prompt-only run's text is never parsed for a skill**: it bypasses `parseSkillInvocation`, it is not escaped.
- **The wait** for "another run of the same mover" is per chat (item, user, agent).
- **In use.** Deleting an agent, or turning a custom agent's rule `off`, is refused while any transition action (disabled ones too) names it: `assistant_agent_in_use` (409) with `count`.
- **References use the agent's row id.** `workflow_transition_actions.agent_id` and `assistant_runs.agent_id` point at `assistant_agents(id)`.
- **Error keys** (snake_case, all new, each as `errors.<key>` in all nine locales `en ar de es fr ja ko pt zh`): `assistant_agent_in_use` (param `count`), `transition_action_agent_unknown` (param `agent`), `transition_action_agent_not_unattended` (param `agent`), `transition_action_agent_required`, `transition_action_agent_unsupported` (param `type`), `transition_action_run_needs_skill_or_prompt`, `transition_action_type_deprecated_conflict`, `transition_action_prompt_empty`. Keep `errors.transition_action_skill_required` and `admin.workflowActions.types.run_assistant_skill`: old events and warnings still name them.
- **Migration** `000103_run_agent` (the next free number on this branch; renumber when merging if `main` took it).
- **Toolchain on this machine:** `mise` is not installed. Run Go, make and npm through `nix develop -c …` from the worktree root.
- **Heavy commands go through loom's queue, in the foreground, with an explicit `--mem`.** Go package tests: `loom job run -d "<what>" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/<pkg>/... -race'`. DB tests: `loom job run -d "test-db" --mem 3 -- nix develop -c make test-db`. MCP: `loom job run -d "test-mcp" --mem 3 -- nix develop -c make test-mcp`. Web: `loom job run -d "web checks" --mem 4 -- nix develop -c sh -c 'cd web && npm run lint && npm run typecheck && npx vitest run'`. E2E: `--lock weaver-e2e --mem 4` with `--workers=2` (guide: `docs/claude/e2e-one-spec-docker.md`). `gofmt`, `git` and searches run directly.
- **New and changed SQL** goes through `scripts/pg-scratch.sh` with `PREPARE` (`docs/claude/checking-sql-against-postgres.md`).
- **Commits:** prefix `[ADEVT-919]`; stage by path (`git add <paths>`, never `-a`, `-A` or `.`). **No `Co-Authored-By` trailer**: it is a repo rule, and the commit-msg hook that rejects one is not installed in loom worktrees.
- **Edit only under this worktree:** `/tb/Source/Personal/weaver/.loom/worktrees/aidanb/adevt-919-agents-the-run_age_18f12940be12416f`. Never the main checkout.
- **Budgets:** `api/CLAUDE.md` is at 19,996 of 20,000 bytes: reword in place, never grow it. New rules go in `docs/claude/assistant-agents.md` or `docs/claude/assistant-unattended-runs.md`. The MCP tool definitions must stay under `maxDefinitionBytes` (`mcp/server_test.go`): trim before adding a property.
- **Tests at the entry point:** a behaviour a request can trigger gets a handler test that sends that request. Each Go package stays at 80% coverage or better.
- If an existing test breaks because of a task's change, update its assertions, keeping what it checks, and say which in the task's report.

## Review Focus

1. **The old name aimed at another agent's action.** A PATCH that says `run_assistant_skill` on an action naming any agent but the Assistant is refused with 400 `transition_action_type_deprecated_conflict`, and the stored action is unchanged. Task 3, `TestTransitionActionUpdate_AliasNeverRepointsAnAgent`.
2. **A prompt-only run whose text starts with `/`** (`/triage now`) is sent as typed. No skill is looked up and no `<skill` block is sent, so it can't answer `assistant_skill_unknown`. Task 1, `TestStartRun_PromptOnlyTextIsNotASkill`; Task 5, `TestAssistantRun_PromptOnlyTextIsNotASkill`.
3. **An agent turned `off` or deleted between queue and start** (its action deleted first, so the in-use refusal no longer holds). The run fails at start with the agent key and a failure note, and no chat is opened. Task 5, `TestAssistantRun_AgentTurnedOffFailsAtStart`.
4. **A run reattached after a restart, whose agent's rule changed meanwhile**, is judged by the rule on its row. A run with no recorded rule is judged by none: everything is refused. Task 5, `TestAssistantRunRecover_ReattachesWithTheRecordedRule`; Task 1, `TestDecideUnattended_UnknownRuleRefusesEverything`.
5. **A stored action whose agent was soft-deleted, its key then taken by a new agent.** A PATCH that sends no `agent` resolves the stored agent by its id, answers `transition_action_agent_unknown`, and never re-points to the new agent. Task 3, `TestTransitionActionUpdate_KeptAgentResolvedByID`.

---

## File map

| File | Responsibility | Task |
|---|---|---|
| `api/internal/assistant/unattended.go` (+ test) | the three rules | 1 |
| `api/internal/service/assistant_run_turn.go`, `assistant.go` (`send`, `handle`) (+ `assistant_run_turn_test.go`) | the run mark's rule; a prompt-only run's text sent as typed | 1 |
| `api/internal/database/migrations/000103_run_agent.{up,down}.sql`, `api/internal/database/run_agent_migration_test.go` | the agent on actions and runs; the type checks; old rows moved | 2 |
| `api/internal/model/transition_action.go`, `assistant_run.go` | the new fields and constants | 2 |
| `api/internal/repository/transition_action.go`, `assistant_run.go` (+ tests, `run_agent_db_test.go`) | the queries | 2 |
| `api/internal/service/transition_action.go`, `agent_session_transition.go`, `api/internal/handler/transition_action.go`, `api/cmd/server/main.go` (+ tests) | saving an action, the alias, the options | 3 |
| `api/internal/service/assistant_agent.go`, `api/internal/handler/assistant_agent_test.go` (+ service test) | the in-use refusals | 4 |
| `api/internal/service/transition_trigger.go`, `assistant_run.go`, `assistant_run_turn.go` (`EnsureRunChat`), `api/cmd/server/main.go` (+ tests, `api/internal/handler/workitem_trigger_test.go`) | queueing and starting a run | 5 |
| `mcp/workflow_actions.go`, `mcp/tool_save_transition_actions.go` (+ tests) | `agent` in the two tools | 6 |
| `web/src/api/transitionActionTypes.ts`, `transitionActions.ts`, `web/src/hooks/useTransitionActions.ts`, `web/src/utils/transitionActions.ts`, `transitionActionApproval.ts` (+ tests), `web/src/components/transitionActions/*`, `web/src/components/assistant/TransitionActionApproval.tsx`, `ApprovalCard.tsx`, `web/src/i18n/*.json` | the form, the row, the card, the refusal line | 7 |
| `test/e2e/stubs/assistant/server.mjs`, `test/e2e/lib/api.ts`, `test/e2e/playwright.config.ts`, `test/e2e/tests/admin/assistant-runs.spec.ts`, `test/e2e/tests/admin/assistant-agent-runs.spec.ts` (new) | end to end | 8 |
| `docs/claude/assistant-unattended-runs.md`, `docs/claude/assistant-agents.md`, `docs/claude/INDEX.md`, `docs/ARCHITECTURE.md`, `api/CLAUDE.md`, `mcp/CLAUDE.md`, `test/e2e/CLAUDE.md`, `RELEASE_NOTES.md` | docs and rules | 9 |

---

### Task 1: The rules, and the run mark that carries one

**Files:**
- Modify: `api/internal/assistant/unattended.go`, `api/internal/assistant/unattended_test.go`
- Modify: `api/internal/service/assistant_run_turn.go`, `api/internal/service/assistant.go` (`send` ~855, `handle` ~2121), `api/internal/service/assistant_run.go` (the two callers), `api/internal/service/assistant_run_turn_test.go`, `api/internal/service/assistant_run_test.go` (`runChatsMock.ReattachRun`), `api/internal/handler/workitem_trigger_test.go` (`skillRunChats.ReattachRun`)

**Interfaces:**
- Consumes: `assistant.UnattendedOff`, `UnattendedReadOnly`, `UnattendedStandard`, `assistant.ToolSets`.
- Produces:
  - `const RunRefusedReadOnly = "read_only"` (params: `tool`), a reason like the other `RunRefused*`.
  - `func DecideUnattended(rule, tool string, input json.RawMessage) UnattendedDecision`.
  - `AssistantRunTurn` gains `Rule string` (the rule the run is judged by) and `SkillName *string` (nil: the text is sent as typed, never parsed for a skill).
  - `assistantRunMark` gains `rule string` and `plain bool`.
  - `func (s *AssistantService) ReattachRun(conv, runID uuid.UUID, rule string)`; `AssistantRunChats.ReattachRun` changes to match.

- [ ] **Step 1: Write the failing rule tests** in `unattended_test.go`. Every existing call becomes `DecideUnattended(UnattendedStandard, tool, input)`, unchanged otherwise. Add:

```go
func TestDecideUnattended_ReadOnlyRefusesEveryCall(t *testing.T) {
	for _, tool := range []string{"update_items", "create_items", "add_comments", "split_item", "relate_items", "delete", "query-docs"} {
		got := DecideUnattended(UnattendedReadOnly, tool, json.RawMessage(`{"comments":[{"item":"A-1","body":"x"}]}`))
		if got.Allow || got.Reason != RunRefusedReadOnly || got.Params["tool"] != tool {
			t.Errorf("%s: got %+v, want a %q refusal naming the tool", tool, got, RunRefusedReadOnly)
		}
		if !strings.Contains(got.Message(), tool) || !strings.HasSuffix(got.Message(), "Leave this change to a person and say so in your hand-off.") {
			t.Errorf("%s: Message() = %q, want it to name the tool and end with the hand-off sentence", tool, got.Message())
		}
	}
}

func TestDecideUnattended_UnknownRuleRefusesEverything(t *testing.T) {
	for _, rule := range []string{UnattendedOff, "", "Standard", "designer"} {
		got := DecideUnattended(rule, "split_item", json.RawMessage(`{}`)) // split_item is allowed under standard
		if got.Allow || got.Reason != RunRefusedTool {
			t.Errorf("rule %q: got %+v, want a %q refusal", rule, got, RunRefusedTool)
		}
	}
}
```

`TestDecideUnattended_ClassifiesEveryAssistantWriteTool` keeps its name and covers every set: for each `ToolSet` in `ToolSets`, every tool of kind `ToolWrite` or `ToolDelete` has a row in `unattendedTools`, and every row of `unattendedTools` is a write or delete tool of at least one set in `ToolSets`. It reads the Go table: `toolsets_test.go` already holds the table equal to `mcp/toolset.json`, so the JSON read here goes. Its failure message names the set. The two field tests stay as they are, since a tool's schema is the same in every set.

- [ ] **Step 2: Write the failing service tests** in `assistant_run_turn_test.go`, beside `TestRunApproval_RefusedCallAnsweredWithReason`, using its harness:
  - `TestRunApproval_ReadOnlyRefusesAWriteTheStandardRuleAllows`: a run started with `Rule: assistant.UnattendedReadOnly` asks for `update_items` with `{"updates":[{"items":["A-1"],"priority":"high"}]}`. The runner gets `Allow: false`. The stored approval has `auto: true` and `reason: "read_only"`. The hook gets a refusal `{Tool: "update_items", Reason: "read_only"}`. The same call under `UnattendedStandard` is allowed.
  - `TestStartRun_PromptOnlyTextIsNotASkill`: `StartRun` with `Text: "/triage now"` and `SkillName: nil` sends one turn. Its text contains `/triage now` and no `<skill`. The skills fake is never asked (no `assistant_skill_unknown`), and the stored user message has no `skill`. With `SkillName` pointing at `"triage"` and the skill in the fake, the turn carries the skill block, as today.
  - `TestReattachRun_MarksTheCurrentTurn` passes a rule, and the reattached turn's approval is judged by it: under `read_only`, an `update_items` approval is refused.

- [ ] **Step 3: Run the tests and watch them fail to compile or fail**

Run: `loom job run -d "assistant + service tests" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/assistant/... ./internal/service/... -race -run "DecideUnattended|RunApproval|StartRun|ReattachRun"'`. Expected: build errors on the new signature.

- [ ] **Step 4: Implement.**
  - `DecideUnattended(rule, …)`: `standard` runs today's body, moved unchanged into `decideStandard(tool, input)`. `read_only` returns `refuseUnattended(RunRefusedReadOnly, "tool", tool)`. Anything else returns `refuseUnattended(RunRefusedTool, "tool", tool)`.
  - `Message()` for `RunRefusedReadOnly` is `fmt.Sprintf("This run's agent may only read, so it may not use %s.%s", d.Params["tool"], handOff)`.
  - `StartRun` sets `run.rule = t.Rule` and `run.plain = t.SkillName == nil`. `send` calls `invokedSkill` only when `run == nil || !run.plain`; otherwise `request, skill = text, nil`. `handle` calls `assistant.DecideUnattended(r.rule, ev.Tool, ev.Input)`. `ReattachRun` stores `rule` on the mark it builds, and on the existing mark when the run is the same.
  - Callers, keeping today's behaviour until Task 5: `startQueued` passes `Rule: assistant.UnattendedStandard` and `SkillName: &name` (name is the run's skill), and `Recover` passes `assistant.UnattendedStandard`. Update the two mocks' `ReattachRun` signatures.

- [ ] **Step 5: Run the tests and see them pass.** Same command, then the whole of both packages (drop `-run`). Expected: PASS.

- [ ] **Step 6: Commit**

```bash
git add api/internal/assistant/unattended.go api/internal/assistant/unattended_test.go api/internal/service/assistant_run_turn.go api/internal/service/assistant.go api/internal/service/assistant_run.go api/internal/service/assistant_run_turn_test.go api/internal/service/assistant_run_test.go api/internal/handler/workitem_trigger_test.go
git commit -m "[ADEVT-919] DecideUnattended takes the rule's name; a run's mark carries its rule and plain text"
```

---

### Task 2: The schema and its queries

**Files:**
- Create: `api/internal/database/migrations/000103_run_agent.up.sql`, `000103_run_agent.down.sql`, `api/internal/database/run_agent_migration_test.go`, `api/internal/repository/run_agent_db_test.go`
- Modify: `api/internal/model/transition_action.go`, `api/internal/model/assistant_run.go`, `api/internal/repository/transition_action.go`, `api/internal/repository/assistant_run.go`, their `_test.go` files (query-text pins), and the compile fixes in `api/internal/service/assistant_run.go` and its test

**Interfaces:**
- Consumes: `assistant_agents` (migration `000097`).
- Produces:
  - `model.TransitionActionRunAgent = "run_agent"`. `TransitionActionRunAssistantSkill` stays, documented as the deprecated alias accepted on saves.
  - `TransitionAction.Agent *string` (`json:"agent"`, the key, read through the join) and `AgentID *uuid.UUID` (`json:"-"`).
  - `model.AssistantRun` gains `AgentID uuid.UUID`, `AgentName string` and `UnattendedRule string` ("" until it starts). `SkillName` becomes `*string`.
  - `func (r *TransitionActionRepository) CountByAgent(ctx context.Context, agentID uuid.UUID) (int, error)` counts every action naming the agent, disabled ones too. `TransitionActionRepository` (the service interface) gains it.
  - `AssistantRunStore.MarkRunning(ctx context.Context, id, conversationID uuid.UUID, rule string, at time.Time) (bool, error)`.

- [ ] **Step 1: Write the migration.**

Up, in this order:
1. `workflow_transition_actions` gains `agent_id UUID REFERENCES assistant_agents(id)`.
2. Drop `workflow_transition_actions_type_policy` and `workflow_transition_actions_action_type_check`.
3. Move the stored rows: `UPDATE … SET action_type = 'run_agent', agent_id = (SELECT id FROM assistant_agents WHERE key = 'assistant' AND builtin) WHERE action_type = 'run_assistant_skill'`.
4. Re-add the type check with `'run_agent'` in place of `'run_assistant_skill'`.
5. Re-add the combination check: the three session types as in `000092` plus `AND agent_id IS NULL`, and
   `(action_type = 'run_agent' AND session_policy = 'item_chat' AND agent_id IS NOT NULL AND (skill_name IS NOT NULL OR prompt IS NOT NULL) AND NOT post_output_as_comment AND context_fields = '{}')`.
6. `CREATE INDEX idx_workflow_transition_actions_agent ON workflow_transition_actions (agent_id) WHERE agent_id IS NOT NULL`.
7. `assistant_runs` gains `agent_id` (backfilled with the Assistant's id, then `NOT NULL`) and `agent_name TEXT` (backfilled with the Assistant's name, then `NOT NULL`). It also gains `unattended_rule TEXT`, set to `'standard'` on every row not `queued` (those ran under today's list). `skill_name` drops `NOT NULL`.

Comment each block with why, in the style of `000092`/`000097`.

Down: delete what the old shape can't hold: actions of type `run_agent` with no skill or naming another agent than the Assistant, and runs with no skill or of another agent. Then reverse each step: `skill_name SET NOT NULL`, drop the three run columns, drop the index, restore `000092`'s two checks with `run_agent` rows renamed back to `run_assistant_skill`, and drop `agent_id`.

- [ ] **Step 2: Write the migration test** `TestDB_RunAgentMigration` (`make test-db` only; header comment as in `via_agent_migration_test.go`). At version 102, seed:
  - a `run_assistant_skill` action;
  - a `start_session` action;
  - a queued run and a done run of the skill action.

  Migrate to 103 and assert:
  - the skill action is `run_agent` with `agent_id` the Assistant's, and its skill and prompt are kept;
  - the session action has `agent_id` NULL;
  - both runs carry the Assistant's id and name;
  - the done run's `unattended_rule` is `standard` and the queued run's is NULL;
  - inserting a `run_agent` row with no agent, or with neither skill nor prompt, or a `start_session` row with an agent, each fails the check.

  Then insert a prompt-only `run_agent` action of the Assistant and a skill action of a custom agent, and migrate down to 102. Assert:
  - the original skill action is `run_assistant_skill` again;
  - the two new actions are gone;
  - the session action is untouched;
  - the columns are gone.

  Migrate to 103 again.

- [ ] **Step 3: Write the failing repository tests.**
  - Query-text pins in `transition_action_test.go` and `assistant_run_test.go`, in the style of their neighbours.
  - `TestDB_RunAgentQueries` in `run_agent_db_test.go`:
    - an action created with `AgentID` reads back with `Agent` set to the agent's key through every read (`ListByTransition`, `GetByID`, `ActionsFor`);
    - a soft-deleted agent's action still reads its key;
    - `CountByAgent` counts a disabled action too;
    - a run enqueued with `SkillName` nil reads back nil, with its `AgentID` and `AgentName`;
    - `MarkRunning(…, "read_only", …)` stores the rule, and `ListRunning` returns it.

- [ ] **Step 4: Implement the model fields and the repositories.**
  - The action selects gain `a.agent_id, ag.key` from `workflow_transition_actions a LEFT JOIN assistant_agents ag ON ag.id = a.agent_id`, with no `deleted_at` filter: a deleted agent's action still shows what it names. Insert and update write `agent_id`.
  - The run columns gain `agent_id, agent_name, unattended_rule`. `Enqueue` writes the first two and a nullable skill. `MarkRunning` sets `unattended_rule = $rule`.
  - In the service, make only the compile fixes: `MarkRunning` gets `assistant.UnattendedStandard`, `Enqueue` sets `SkillName: &name`, and the readers of `r.SkillName` dereference it. Task 5 does the rest.

- [ ] **Step 5: Check every new or changed query** with `scripts/pg-scratch.sh` and `PREPARE`, per `docs/claude/checking-sql-against-postgres.md`. Expected: each `PREPARE` succeeds.

- [ ] **Step 6: Run the tests.** `loom job run -d "repository + service tests" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/repository/... ./internal/service/... ./internal/database/... -race'`, then `loom job run -d "test-db" --mem 3 -- nix develop -c make test-db`. Expected: PASS.

- [ ] **Step 7: Commit** the migration, the model, both repositories, the tests and the service compile fixes, by path: `[ADEVT-919] Migration 000103: actions and runs name their agent; run_assistant_skill rows become run_agent`.

---

### Task 3: Saving a `run_agent` action, and the alias

**Files:**
- Modify: `api/internal/service/transition_action.go`, `api/internal/service/transition_action_test.go`, `api/internal/service/agent_session_transition.go` (the guard at ~126 names `TransitionActionRunAgent`), `api/internal/handler/transition_action.go`, `api/internal/handler/transition_action_test.go`, `api/cmd/server/main.go`, `api/internal/model/transition_action.go` (the options types), `web/src/i18n/*.json` (this task's error keys)

**Interfaces:**
- Consumes: `TransitionAction.Agent` / `AgentID`, `CountByAgent` (Task 2); `ResolvedAgent` with `.ID`, `.Key`, `.Name` and `.Rule`; `AssistantAgentService.ResolveByKey`, `ResolveByID`, `ListResolved`.
- Produces:
  - `type TransitionActionAgents interface { ResolveByKey(ctx, key string) (*ResolvedAgent, error); ResolveByID(ctx, id uuid.UUID) (*ResolvedAgent, error); ListResolved(ctx) ([]ResolvedAgent, error) }` and `func (s *TransitionActionService) SetAgents(a TransitionActionAgents)`. With none set, a `run_agent` save answers `transition_action_agent_unknown`.
  - `CreateTransitionActionInput.Agent *string` and `UpdateTransitionActionInput.Agent *string`. The request DTOs gain `agent`, and `transitionActionResponse` gains `Agent *string json:"agent"`, null for the other types.
  - `TransitionActionTypeRule.AgentRequired bool json:"agent_required"`, true for `run_agent`. `SkillRequired` stays in the JSON, now always false.
  - `TransitionActionOptions.Agents []TransitionActionAgentOption json:"agents"`, with `type TransitionActionAgentOption struct { Key, Name, UnattendedRule string }` (JSON `key`, `name`, `unattended_rule`). These are the agents whose rule isn't `off`, in `ListResolved`'s order.

- [ ] **Step 1: Write the failing handler tests** in `api/internal/handler/transition_action_test.go`.
  - `newTransitionActionEnv` calls `SetAgents` with an in-file fake that holds three agents: `assistant` (built in, `standard`), `reader-bot` (`read_only`) and `parked` (`off`). `ResolveByID` finds them by id, and a deleted agent answers `assistant_agent_unknown`.
  - `TestTransitionActionHandler_CreateRunAgent`, a table:
    - `{"action_type":"run_agent","agent":"reader-bot","skill_name":"triage"}` → 201, with `action_type` `run_agent`, `agent` `reader-bot`, `session_policy` `item_chat` and `post_output_as_comment` false;
    - prompt only (`"prompt":"Look at {{title}}"`) → 201;
    - neither skill nor prompt → 400 `transition_action_run_needs_skill_or_prompt`;
    - no agent → 400 `transition_action_agent_required`;
    - `"agent":"nobody"` → 400 `transition_action_agent_unknown` with params `{"agent":"nobody"}`;
    - `"agent":"parked"` → 400 `transition_action_agent_not_unattended`;
    - `start_session` with an agent → 400 `transition_action_agent_unsupported`.
  - `TestTransitionActionHandler_AliasOnCreate`: `{"action_type":"run_assistant_skill","skill_name":"triage"}` → 201, reading back `action_type` `run_agent` and `agent` `assistant`. A list read says `run_agent` too.
  - `TestTransitionActionHandler_AliasWithAgentRefused`: the alias plus `"agent":"assistant"`, on create and on update → 400 `transition_action_type_deprecated_conflict`.
  - `TestTransitionActionUpdate_AliasNeverRepointsAnAgent` (Review Focus 1): create a `run_agent` action of `reader-bot`, then PATCH `{"action_type":"run_assistant_skill"}` → 400 `transition_action_type_deprecated_conflict`; a GET shows it still names `reader-bot`. The same PATCH on an action naming the Assistant, and on a `start_session` action sent with `session_policy: item_chat`, `skill_name: "triage"` and `context_fields: []`, → 200 naming the Assistant.
  - `TestTransitionActionHandler_PatchWithoutTypeIsPartial`: `{"prompt":"x"}` on a `run_agent` action keeps its agent and skill. `{"agent":"assistant"}` re-points it, and `{"agent":"parked"}` → 400 `transition_action_agent_not_unattended`.
  - `TestTransitionActionUpdate_KeptAgentResolvedByID` (Review Focus 5): the fake soft-deletes `reader-bot`'s row and adds a new live agent with the same key. A PATCH `{"enabled":false}` on the old action → 400 `transition_action_agent_unknown`, and the stored `AgentID` is unchanged.
  - A type change away from `run_agent` (to `end_session`) clears the agent and the skill.
  - `TestTransitionActionHandler_Options` (update): the fourth type is `run_agent` with `agent_required: true`, and `agents` lists `assistant` and `reader-bot` (not `parked`), each with its `name` and `unattended_rule`.
  - The existing skill tests (`CreateSkillAction`, `UpdateSkillAction`) move to `run_agent` bodies, keeping what they check.

- [ ] **Step 2: Run them and watch them fail.** `loom job run -d "handler + service tests" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/handler/... ./internal/service/... -race -run "TransitionAction"'`.

- [ ] **Step 3: Implement** in `transition_action.go`:
  - **The alias first.** In `Create` and `Update`, a request whose type is `run_assistant_skill` is refused with `transition_action_type_deprecated_conflict` when it sends `agent`. In `Update` it is also refused when the stored action is `run_agent` and its `Agent` isn't `assistant.AgentKeyAssistant`: that key is reserved, so no other row can hold it. Otherwise the type becomes `run_agent` with the agent `assistant`, and `log.Ctx(ctx).Warn()` names the action and says to use `run_agent`. The refusal's English text says the old type always means the Assistant, so name the agent with `run_agent`.
  - **`Update`'s merge.** A type change away from `run_agent` clears the skill unless `SkillName` is sent, and the agent unless `Agent` is sent, as the skill is cleared today. An `Agent` that is sent sets the key and clears `AgentID`, so it is resolved again.
  - **`normalizeAndValidate`'s static checks.** A blank `Agent` is stored as nil. `validateTransitionActionSkill` becomes `validateTransitionActionRun`, with these checks:
    - agent required on `run_agent`, and refused on any other type;
    - a skill or a prompt on `run_agent`;
    - the skill name pattern when there is a skill;
    - no context fields and no post on `run_agent`.
  - **The agent check, after the static ones.** `resolveActionAgent(ctx, a)` uses `ResolveByID(*a.AgentID)` when `a.AgentID` is set and `ResolveByKey(*a.Agent)` otherwise. A resolve error keyed `assistant_agent_unknown` or `assistant_toolset_unknown` → `transition_action_agent_unknown` (ErrValidation, params `agent`: the key). Any other resolve error is wrapped. A rule of `off` → `transition_action_agent_not_unattended`. On success it sets `a.AgentID` and `a.Agent` from the resolved agent.
  - **`Create`'s posting rule.** The no-post default keys on `run_agent` (today's `skill` local).
  - **The type tables.** `defaultSessionPolicy`, `allowedSessionPolicies`, `transitionActionTypeOrder` and `promptRequired` name `run_agent`. `run_assistant_skill` is not in them: it never reaches `normalizeAndValidate`.
  - **`Options`.** It reads `ListResolved` for `Agents`; with no agents set, `Agents` is empty.
  - **The handler** passes `agent` through and returns it.
  - **`main.go`** calls `transitionActionService.SetAgents(assistantAgents)` once `assistantAgents` exists.
  - **The guard** in `agent_session_transition.go` names `TransitionActionRunAgent`.

- [ ] **Step 4: Add this task's error keys to all nine locale files.** The keys are `transition_action_agent_unknown`, `transition_action_agent_not_unattended`, `transition_action_agent_required`, `transition_action_agent_unsupported`, `transition_action_run_needs_skill_or_prompt` and `transition_action_type_deprecated_conflict`. English text:
  - `"There is no assistant agent {{agent}}."`
  - `"The agent {{agent}} can't run from a move: its unattended rule is off."`
  - `"A run agent action needs an agent."`
  - `"A {{type}} action doesn't run an agent."`
  - `"A run agent action needs a skill, a prompt, or both."`
  - `"The old type run_assistant_skill always runs the Assistant. Use run_agent to name another agent."`

  Translate the rest; keep each `{{…}}`.

- [ ] **Step 5: Run the tests and see them pass**: the Step 2 command without `-run`, plus `cd web && npx vitest run src/i18n`. Expected: PASS.

- [ ] **Step 6: Commit** by path: `[ADEVT-919] Save run_agent actions; run_assistant_skill saves as run_agent naming the Assistant`.

---

### Task 4: An agent an action names can't be deleted or turned off

**Files:**
- Modify: `api/internal/service/assistant_agent.go`, `api/internal/service/assistant_agent_test.go`, `api/internal/handler/assistant_agent_test.go`, `api/cmd/server/main.go`, `web/src/i18n/*.json`

**Interfaces:**
- Consumes: `CountByAgent` (Task 2).
- Produces: `AssistantAgentDeps.Actions AgentActionCounter`, with `type AgentActionCounter interface { CountByAgent(ctx context.Context, agentID uuid.UUID) (int, error) }`. With nil, nothing is counted. `main.go` passes the `TransitionActionRepository`: build it once as `transitionActionRepo` and use it at both call sites.

- [ ] **Step 1: Write the failing handler test** `TestAssistantAgentHandler_InUseRefusals`, against the env of `TestAssistantAgentHandler_Refusals` with a counter fake reporting 2 for a custom agent:
  - `DELETE` → 409 `assistant_agent_in_use`, with `error_params.count` `"2"`, and the agent is still there;
  - `PATCH {"unattended_rule":"off"}` → 409, same key;
  - `PATCH {"unattended_rule":"read_only"}` → 200;
  - with the count at 0, both succeed.

  An agent already `off` that is patched to `off` is not counted. A counter error → 500, and nothing changes.

- [ ] **Step 2: Run and watch it fail** (`-run "AssistantAgent"` over `./internal/handler/... ./internal/service/...`).

- [ ] **Step 3: Implement.**
  - `errAssistantAgentInUse(n int)` returns `model.NewKeyedError(model.ErrConflict, "assistant_agent_in_use", "<n> transition actions run this agent: change or delete them first", {"count": n})`.
  - `Delete` checks after the built-in check and before `SoftDelete`. `Update` checks when a custom agent's rule changes to `off`.
  - Add a comment: an action created between the count and the write is caught by the run's own checks at queue and start.
  - Add `errors.assistant_agent_in_use` to all nine locales. English: `"Transition actions run this agent ({{count}}). Change or delete them first."`

- [ ] **Step 4: Run and see it pass.** Same command without `-run`.

- [ ] **Step 5: Commit** by path: `[ADEVT-919] Refuse deleting an agent, or turning it off, while an action names it`.

---

### Task 5: Queueing and starting a run of an agent

**Files:**
- Modify: `api/internal/service/transition_trigger.go`, `api/internal/service/assistant_run.go`, `api/internal/service/assistant_run_turn.go` (`EnsureRunChat`), `api/cmd/server/main.go`, `api/internal/service/transition_trigger_test.go`, `api/internal/service/assistant_run_test.go`, `api/internal/service/assistant_run_turn_test.go`, `api/internal/service/assistant_agent_test.go` (its `EnsureRunChat` call), `api/internal/handler/workitem_trigger_test.go`, `api/internal/handler/assistant_test.go` (its `EnsureRunChat` call), `web/src/i18n/*.json` (`errors.transition_action_prompt_empty`)

**Interfaces:**
- Consumes: everything Tasks 1–3 produce.
- Produces:
  - `AssistantRunDeps.Agents AssistantRunAgents`, with `type AssistantRunAgents interface { ResolveByID(ctx context.Context, id uuid.UUID) (*ResolvedAgent, error) }`.
  - `func (s *AssistantService) EnsureRunChat(ctx context.Context, user, workItemID, agentID uuid.UUID) (uuid.UUID, error)`: the agent must be live (`agentByID`). `AssistantRunChats.EnsureRunChat` matches.
  - `runChatKey{item, user, agent uuid.UUID}`.

- [ ] **Step 1: Write the failing tests.**

`assistant_run_test.go` (fakes: an agents fake keyed by id, in the run env):
- `TestAssistantRunEnqueue_QueuesAMessageWithTheSkill` keeps its check: `/stub skill extra`. The run carries the action's `AgentID` and the agent's `Name`.
- `TestAssistantRunEnqueue_PromptOnly`: an action with no skill and `Extra: "  /triage now "` queues `Message` `"/triage now"`, with `SkillName` nil and no skill lookup.
- `TestAssistantRunEnqueue_AgentRefusals`, a table:
  - action with nil `AgentID` → `transition_action_agent_unknown`;
  - agent deleted (fake answers `assistant_agent_unknown`) → `transition_action_agent_unknown` with params `{"agent": <the action's key>}`;
  - rule `off` → `transition_action_agent_not_unattended`;
  - no skill and `Extra` blank → `transition_action_prompt_empty`.

  Nothing is enqueued in any case.
- `TestAssistantRun_AgentTurnedOffFailsAtStart` (Review Focus 3): a queued run whose agent now resolves with rule `off` ends failed with `transition_action_agent_not_unattended` (params `agent`: the run's `AgentName`). A deleted agent ends failed with `transition_action_agent_unknown`. In both cases the failure note is posted, and `EnsureRunChat`, `MarkRunning` and `StartRun` are never called.
- `TestAssistantRun_StartRecordsTheRuleAndSendsIt`: a queued run of a `read_only` agent is marked running with `"read_only"`, `EnsureRunChat` gets the run's `AgentID`, and `StartRun` gets `Rule: "read_only"` and the run's `SkillName`.
- `TestAssistantRun_TwoAgentsOnOneItemDontWait`: with agent A's run on item X by user U running, a queued run of agent B on X by U starts in the same pass. A second queued run of A on X by U still waits (as `TestAssistantRunPass_BusyChatStaysQueuedAndLaterRunsStart` checks today).
- `TestAssistantRun_PromptOnlyTextIsNotASkill`: a queued prompt-only run whose message is `/nope go` starts with `SkillName` nil and no skill lookup. No `assistant_skill_unknown` failure follows.
- `TestAssistantRunRecover_ReattachesWithTheRecordedRule` (Review Focus 4): a running run whose row says `read_only` is reattached with `"read_only"`, even though the agents fake now says `standard`.
- `TestAssistantRunEnded_SentencesByReasonAndCode` gains cases:
  - `transition_action_agent_unknown` → `"the agent <name> no longer exists"`;
  - `transition_action_agent_not_unattended` → `"the agent <name> can no longer run from a move (its unattended rule is off)"`.
- `TestAssistantRunEnded_FailedLeavesNoteAndEvent`, for the note's opening:
  - a skill run's note starts ``"**`/<skill>` failed.** Moving this item from <from> to <to> ran `/<skill>` in the mover's <agent name> chat on this item, and it failed: "``;
  - a prompt-only run's note starts `"**The <agent name> run failed.** Moving this item from <from> to <to> started a run in the mover's <agent name> chat on this item, and it failed: "`.

  The event's `action_type` is `run_agent`, and the server log entry's name is `transition.run_agent`.

`transition_trigger_test.go`: the skill-action tests use `run_agent` actions. A `run_agent` action goes to `Enqueue` and never to `ApplyTransitionAction`, and an `Enqueue` error keyed `transition_action_agent_not_unattended` becomes the move's warning reason.

`assistant_run_turn_test.go`: `TestEnsureRunChat_CreatesOrReopens` passes an agent id, and a second agent on the same item and user gets its own conversation. An unknown agent answers `assistant_agent_unknown`.

- [ ] **Step 2: Run and watch them fail** (`-run "AssistantRun|TransitionTrigger|EnsureRunChat|WorkItemUpdate"` over `./internal/service/... ./internal/handler/...`).

- [ ] **Step 3: Implement.**
  - **The trigger.** It branches on `TransitionActionRunAgent`; `enqueueSkill` becomes `enqueueRun`, with the comments reworded.
  - **`Enqueue`,** after the availability and admin checks:
    1. Resolve the action's agent by `AgentID` and refuse as the tests say.
    2. With a skill, find it and build `/<skill>[ <extra>]` as today.
    3. Without one, use `strings.TrimSpace(extra)`, refusing an empty one.
    4. Run the 16 KiB check on either message.
    5. The run gets `AgentID`, `AgentName` and `SkillName`.
  - **`startQueued`** resolves the run's agent right after the mover and item checks, and before the skill and chat. An unknown agent or one turned `off` ends the run with `endQueued(…, failed, key, {"agent": r.AgentName}, true)`; any other resolve error is logged and leaves the run queued. It looks up the skill only when `r.SkillName != nil`. Then `EnsureRunChat(ctx, user.ID, r.WorkItemID, r.AgentID)`, `MarkRunning(ctx, r.ID, conv, agent.Rule, now)`, and `StartRun` with `Rule: agent.Rule, SkillName: r.SkillName`.
  - **`Pass`** keys its busy set by `runChatKey{r.WorkItemID, r.UserID, r.AgentID}`.
  - **`Recover`** passes `r.UnattendedRule`.
  - **Notes and log entries:**
    - `failureSentence` gets the two new cases, and `assistant_skill_unknown` dereferences the skill;
    - `postFailureComment` writes the two openings;
    - `recordFailureEvent` and `recordFailureEntry` name `TransitionActionRunAgent`;
    - `runEntry` metadata keeps `skill` only when there is one and adds `agent_id`.
  - **`main.go`** passes `Agents: assistantAgents` to the run service.
  - **The comments** that say `run_assistant_skill` in `assistant_run.go`, `model/assistant_run.go`, `config/assistant.go` and `main.go` say `run_agent`.
  - Add `errors.transition_action_prompt_empty` to all nine locales. English: `"The action's prompt came out empty for this item, and it names no skill, so there was nothing to send."`

- [ ] **Step 4: Run the whole of `./internal/service/...`, `./internal/handler/...` and `./cmd/...`.** Expected: PASS.

- [ ] **Step 5: Commit** by path: `[ADEVT-919] A move queues and starts a run of its action's agent, judged by the rule recorded at start`.

---

### Task 6: MCP: `agent` in `save_transition_actions` and `get_workflows`

**Files:**
- Modify: `mcp/workflow_actions.go`, `mcp/tool_save_transition_actions.go`, `mcp/tool_save_transition_actions_test.go`, `mcp/tool_get_workflows_test.go`

**Interfaces:**
- Consumes: the action's `agent` and the options' `agent_required` and `agents` (Task 3).
- Produces: `TransitionAction.Agent *string` and `TransitionActionTypeRule.AgentRequired bool` in `mcp/workflow_actions.go`, and `TransitionActionOptions` gains `Agents []struct{Key, Name, UnattendedRule string}` (JSON `key`, `name`, `unattended_rule`).

- [ ] **Step 1: See the headroom first**: `loom job run -d "mcp size" --mem 3 -- nix develop -c sh -c 'cd mcp && go test -run TestToolDefinitions_FitTheSizeTarget -v .'`. Note each set's bytes against `maxDefinitionBytes`. Trim the `save_transition_actions` description before adding anything.

- [ ] **Step 2: Write the failing tests.**
  - `TestSaveTransitionActions_CreatesARunAgentAction`, replacing `CreatesASkillAction`: arguments `{action_type: "run_agent", agent: "designer", prompt: "Design {{title}}"}` send exactly those keys, and the text says `created action a9 (run_agent)`. A non-string `agent` → `agent must be a string`, with no request sent.
  - `TestGetWorkflows_ByNameReadsTransitionsActionsAndTheRulesOnce`: the fixtures say `run_agent` with `agent_required: true`, the action has `agent: "assistant"` and `skill_name: "triage"`, and `agents` lists `{assistant, Assistant, standard}` and `{designer, Designer, read_only}`. The text holds:
    - `run_agent: item_chat (prompt optional) (agent required)`;
    - `Action <id>: run_agent, agent assistant, skill /triage`;
    - `Agents a move may run: assistant (Assistant, standard), designer (Designer, read_only)`.

    A prompt-only action prints `agent designer` with no skill part.

- [ ] **Step 3: Implement.**
  - `actionBody` copies `agent` as a string.
  - `formatTransitionAction` prints `agent <key>` and, with a skill, `, skill /<name>` in place of the session-policy part.
  - The rules printer adds ` (agent required)` and the agents line.
  - The schema gains `"agent":{"type":"string","description":"Agent key, for run_agent"}`.
  - The description's type sentence becomes: run_agent runs agent (a key from get_workflows) unattended in the mover's chat with it on the item, with skill_name (shared, no slash), the prompt, or both. Word it shorter if the budget needs.

- [ ] **Step 4: Run** `loom job run -d "test-mcp" --mem 3 -- nix develop -c make test-mcp`. Expected: PASS, the size test included.

- [ ] **Step 5: Commit** by path: `[ADEVT-919] MCP: save_transition_actions and get_workflows carry agent`.

---

### Task 7: Web: the form, the row, the approval card and the `read_only` line

**Files:**
- Modify: `web/src/api/transitionActionTypes.ts`, `web/src/api/transitionActions.ts`, `web/src/hooks/useTransitionActions.ts`, `web/src/utils/transitionActions.ts`, `web/src/utils/transitionActions.test.ts`, `web/src/utils/transitionActionApproval.ts`, `web/src/utils/transitionActionApproval.test.ts`, `web/src/components/transitionActions/TransitionActionFormModal.tsx`, `PromptEditor.tsx`, `TransitionActionRow.tsx`, `TransitionActionsSection.tsx`, `web/src/components/assistant/TransitionActionApproval.tsx`, `ApprovalCard.tsx`, `web/src/i18n/*.json`

**Interfaces:**
- Consumes: the action's `agent`, `GET /api/v1/admin/workflows/transition-action-options` with its `agents` (Task 3), and the `read_only` reason (Task 1).
- Produces:
  - `TransitionActionType` becomes `'start_session' | 'prompt_session' | 'end_session' | 'run_agent'`.
  - `TransitionAction.agent: string | null` and `TransitionActionInput.agent?: string | null`.
  - `interface TransitionActionAgentOption { key: string; name: string; unattended_rule: string }` and `interface TransitionActionOptions { agents: TransitionActionAgentOption[] }`, typing only what the web reads.
  - `getTransitionActionOptions()` in `api/transitionActions.ts`, and `useTransitionActionOptions()` in `hooks/useTransitionActions.ts` with query key `['transition-action-options']`.
  - In `utils/transitionActions.ts`:
    - `skillNameError(type, name)`: blank is allowed on `run_agent`, and a bad name is still refused.
    - `agentError(type, agent): string | null` → `'errors.transition_action_agent_required'`.
    - `runContentError(type, skill, prompt): string | null` → `'errors.transition_action_run_needs_skill_or_prompt'` when both are blank.

- [ ] **Step 1: Write the failing Vitest cases.**
  - `transitionActions.test.ts`:
    - `ACTION_TYPES` ends with `run_agent`, its policies are `['item_chat']`, and `usesSession('run_agent')` and `promptRequired('run_agent')` are false;
    - `skillNameError('run_agent', '')` is null, and `skillNameError('run_agent', 'Bad/')` is `admin.workflowActions.skillNameInvalid`;
    - `agentError('run_agent', ' ')` is the required key, and `agentError('start_session', '')` is null;
    - `runContentError('run_agent', '', '  ')` is the key, with either part present it is null, and on any other type it is null.
  - `transitionActionApproval.test.ts`:
    - an `agent` string is parsed on a create and an update, and `agent: null` is kept;
    - a non-string `agent` (5, true, [], {}) makes the parse null;
    - `patchSettings` puts `agent` right after `action_type`, then `skill_name`.

- [ ] **Step 2: Run** `cd web && npx vitest run src/utils/transitionActions.test.ts src/utils/transitionActionApproval.test.ts` (through the queue, per Global Constraints). Expected: FAIL.

- [ ] **Step 3: Implement.**
  - **The type tables.** `ACTION_TYPES`, `POLICIES_BY_TYPE`, `DEFAULT_POLICY`, `promptRequired` and `usesSession` name `run_agent` in place of `run_assistant_skill`.
  - **The form state** gains `agent: string`. A new action defaults it to `ASSISTANT_AGENT_KEY`, and an edit takes `action.agent ?? ASSISTANT_AGENT_KEY`. `sameState` compares it.
  - **The fields of a `run_agent` action:**
    - an Agent `<Select requiredMarker>` of `useTransitionActionOptions().data?.agents`, by name, plus the action's own agent by key if the list lacks it, with help `admin.workflowActions.agentHelp`;
    - the Skill input, labelled `admin.workflowActions.skillOptional`;
    - the prompt, labelled `admin.workflowActions.promptOptional`, with help `admin.workflowActions.runPromptHelp`.
  - **Saving** is blocked while `agentError`, `skillNameError`, `runContentError` or `promptError` reports. The `runContentError` text shows under the prompt after the first save attempt. The body sends `agent: isRun ? form.agent : null`.
  - **The row** takes `agentName?: string`. For `run_agent` it shows a badge with the agent's name, and `/<skill>` only when there is a skill. `TransitionActionsSection` reads `useTransitionActionOptions()` once and passes each row its name, falling back to the key.
  - **The approval card**:
    - `parseFields` reads `agent` as string or null;
    - `SETTING_FIELDS` is `action_type, agent, skill_name, …`;
    - `FIELD_LABEL_KEY.agent` is `'assistant.actionCard.agent'`;
    - `settingValue` shows the key in mono, or `none`;
    - the create block shows an Agent row when `f.agent`.
  - **`ApprovalCard`**: `AUTO_REASONS` gains `'read_only'`.
  - **i18n**, in all nine locales:
    - add `admin.workflowActions.types.run_agent` ("Run agent");
    - add `admin.workflowActions.typeHelp.run_agent`: "Runs an assistant agent unattended as the person who moves the item, in their chat with that agent on the item: a shared skill (named without a slash), a prompt, or both. What it may change follows the agent's unattended rule, and only a system admin's move can run it.";
    - add `admin.workflowActions.agent` ("Agent");
    - add `admin.workflowActions.agentHelp`: "Agents whose unattended rule is off aren't listed.";
    - add `admin.workflowActions.skillOptional` ("Skill (optional)");
    - add `admin.workflowActions.runPromptHelp`: "Sent after the skill when there is one; without a skill it is the whole message.";
    - add `assistant.actionCard.agent` ("Agent");
    - add `assistant.autoApproval.reasons.read_only`: "this agent may only read, so it may not use {{tool}}";
    - remove `admin.workflowActions.typeHelp.run_assistant_skill`, `skillNameRequired` and `skillExtraPrompt`, which nothing reads any more.

- [ ] **Step 4: Run the web checks**: `loom job run -d "web checks" --mem 4 -- nix develop -c sh -c 'cd web && npm run lint && npm run typecheck && npx vitest run'`. Expected: PASS, the `i18n completeness` suite included.

- [ ] **Step 5: Commit** by path: `[ADEVT-919] Web: the run_agent form, row and approval card, and the read_only refusal line`.

---

### Task 8: End to end

**Files:**
- Modify: `test/e2e/stubs/assistant/server.mjs`, `test/e2e/lib/api.ts`, `test/e2e/playwright.config.ts`, `test/e2e/tests/admin/assistant-runs.spec.ts`
- Create: `test/e2e/tests/admin/assistant-agent-runs.spec.ts`

**Interfaces:**
- Consumes: everything above; `createAssistantAgent` and `deleteAssistantAgent` (`test/e2e/lib/api.ts`); `stubTurns` (`test/e2e/lib/assistant.ts`).
- Produces:
  - `updateAssistantAgent(request: APIRequestContext, token: string, key: string, patch: Partial<AssistantAgentInput>): Promise<void>`, which PATCHes `/api/v1/admin/assistant-agents/{key}`.
  - `updateTransitionAction(request, adminToken, workflowId, transitionId, actionId, patch): Promise<TransitionAction>`.
  - The E2E `TransitionAction` type says `run_agent` and has `agent: string | null`.
  - The stub's `stub-run-prompt` script.

- [ ] **Step 1: The stub.** In `playTurn`, a turn with no skill block whose person's text starts with `stub-run-prompt` plays `runTurn`, the same four approvals as `stub-run`. Document it in the header comment beside the skill scripts.

- [ ] **Step 2: The project.** Add `admin-assistant-agent-runs`, matching `/tests\/admin\/assistant-agent-runs\.spec\.ts$/`, `fullyParallel: false`, depending on `admin-assistant-agents-dock`. Add it to `admin`'s `testIgnore` and to `chromium-setup`'s dependencies. Its comment says why: an agent is global, so a spec that makes one runs alone, after the dock spec that counts agents.

- [ ] **Step 3: `assistant-agent-runs.spec.ts`** (serial; `beforeAll` mirrors `assistant-runs.spec.ts`: an admin, the assistant on, a workflow with backlog → open, a project).
  - **Setup.** Make an agent `run-checker` ("Run checker", tool set `assistant`, rule `read_only`) and a `run_agent` action naming it with prompt `stub-run-prompt check {{display_id}}`. `afterAll` deletes the action, then the agent.
  - **`a move runs a second agent in its own chat, and read_only refuses its writes`.** Move an assigned item to Triaged in the UI. Poll `stubTurns` for a turn whose text has `stub-run-prompt check` and no `<skill`. Then check:
    - the item's priority is unchanged and it has no "Stub run hand-off." comment;
    - in the dock the item shows a "Run checker" tab beside the Assistant's (find the tab selectors in `assistant-agents-dock.spec.ts`);
    - its chat shows the run badge and four refused rows, two reading "Refused: this agent may only read, so it may not use update_items".
  - **`under standard the same run's writes land`.** `updateAssistantAgent(…, {unattended_rule: 'standard'})`, then move a new item. Its priority becomes `high`, and the hand-off comment carries `via_agent` `{key: 'run-checker', name: 'Run checker'}`.
  - **`an agent an action names can't be turned off or deleted`.** `PATCH {unattended_rule:'off'}` and `DELETE` both answer 409 with `error_key` `assistant_agent_in_use`.

- [ ] **Step 4: `assistant-runs.spec.ts`.**
  - `setUpMove` keeps creating with `run_assistant_skill` (the alias) and asserts the answer's `action_type` is `run_agent` and `agent` is `assistant`.
  - The activity text becomes `action 1 (Run agent) failed …`.
  - The failure-note check still matches ``**`/stub-run-fail` failed.**`` and "it failed: the assistant reported an error (turn_failed).".

- [ ] **Step 5: Run the two specs**, per `docs/claude/e2e-one-spec-docker.md`: `loom job run -d "e2e run_agent" --lock weaver-e2e --mem 4 -- <the guide's command for assistant-runs.spec.ts and assistant-agent-runs.spec.ts, with --workers=2>`. Expected: every test passes. Then run `assistant-agents-dock.spec.ts` and `transition-actions.spec.ts`, which share the code, the same way.

- [ ] **Step 6: Commit** by path: `[ADEVT-919] E2E: a move runs a second agent under read_only and standard; the alias reads back as run_agent`.

---

### Task 9: Docs and the reworded rules

**Files:**
- Modify: `docs/claude/assistant-unattended-runs.md`, `docs/claude/assistant-agents.md`, `docs/claude/INDEX.md`, `docs/ARCHITECTURE.md`, `api/CLAUDE.md`, `mcp/CLAUDE.md`, `test/e2e/CLAUDE.md`, `RELEASE_NOTES.md`

- [ ] **Step 1: `docs/claude/assistant-unattended-runs.md`.**
  - The symptom names a `run_agent` action.
  - The rule names the three rules, the rule recorded on the run, and that an unknown name refuses everything.
  - The lifecycle adds the agent checks at queue and start, the wait per chat, and the prompt-only bypass of `parseSkillInvocation`.
  - The specs line is fixed: `stub-run` asks four approvals, and `stub-run-prompt` starts the same run from a prompt.

- [ ] **Step 2: `docs/claude/assistant-agents.md`.**
  - A new section, "Adding an unattended rule": the constant in `UnattendedRules` (`api/internal/assistant/agents.go`), a case in `DecideUnattended`, and a new refusal reason's `RunRefused*` constant with `AUTO_REASONS` (`web/src/components/assistant/ApprovalCard.tsx`) and `assistant.autoApproval.reasons.<reason>` in every locale. Nothing compiles between them.
  - The trap that an agent an action names can't be deleted or turned off, and why the runs check again.
  - Line 31 names both agent projects.
  - `docs/claude/INDEX.md`'s line names `run_agent`.

- [ ] **Step 3: `docs/ARCHITECTURE.md`.**
  - The AI assistant section's "Unattended runs" bullet: the agent, the rule on the run, `read_only`, and the per-chat wait.
  - "Transition actions": `run_agent`, `agent_id`, the alias and the read shape.
  - The closing line about the MCP tools and the card.

- [ ] **Step 4: The rules.**
  - In `api/CLAUDE.md`, the `DecideUnattended` rule says "each new write/delete tool of a runner tool set" in place of "assistant-set", in no more bytes. Check with `wc -c api/CLAUDE.md` (≤ 20,000).
  - `mcp/CLAUDE.md` line 7 likewise, if it says "assistant set".
  - In `test/e2e/CLAUDE.md`, the `assistant_enabled` rule's project list gains `admin-assistant-agent-runs`, and the agent rule names both projects.

- [ ] **Step 5: `RELEASE_NOTES.md`.** One entry in the style of ADEVT-918's: a move can run any agent whose rule allows it, with a skill, a prompt or both; `run_assistant_skill` still saves, as `run_agent` naming the Assistant.

- [ ] **Step 6: Run** `loom job run -d "lint-docs" --mem 3 -- nix develop -c make lint-docs`. Expected: PASS.

- [ ] **Step 7: Commit** by path: `[ADEVT-919] Docs: run_agent, the unattended rules and the agent-run E2E project`.

---

## Final gates

`loom job run -d "make test" --mem 4 -- nix develop -c sh -c 'GOFLAGS=-p=2 make test'`, `make test-db` (as above), and the Task 8 E2E specs. The spec's `status` stays `approved`: ADEVT-917 (the admin page) has not landed, and the item that lands last sets it.
