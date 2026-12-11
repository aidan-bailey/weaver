# Transition Action That Runs an Assistant Skill Unattended: Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A `run_assistant_skill` transition action that queues a run of a named assistant skill.
The run executes in the mover's assistant chat on the item, with nobody in the chat, and a fixed
rule decides its tool calls.

**Architecture:** The trigger engine only enqueues a row in `assistant_runs`.
`AssistantRunService`, a dispatcher goroutine in the API, starts queued runs up to a cap through
a new run entry point on `AssistantService`. That entry point sends `/<skill> <text>` on a fresh
process and marks the conversation's state as belonging to the run. The API's event consumer
answers each approval request in that turn from `assistant.DecideUnattended`. When the turn
ends, a callback closes the run, stops the process, and leaves a comment and an activity entry if
the run failed.

**Tech Stack:** Go (chi, database/sql, Postgres migrations), React + TypeScript + i18next,
Vitest, Playwright, and a Node stub of the assistant runner.

**Spec:** `docs/superpowers/specs/2026-12-11-transition-action-assistant-skill-design.md`. Read
it before any task: this plan argues from it.

## Global Constraints

- **Commits:**
  - Every commit message starts with `[ADEVT-774]`.
  - Never add a `Co-Authored-By` trailer (`.githooks/commit-msg` rejects it).
  - Stage by path (`git add <paths>`), never `git add -A` or `git add .`.
- **Edit only files under**
  `/tb/Source/Personal/weaver/.loom/worktrees/aidanb/adevt-774-transition-action-t_18f031753f2cef98`.
- **Running tools:**
  - mise is not installed on this machine. Run Go, npm and make through `nix develop -c`.
  - Run every build, test, lint or typecheck through loom's queue, as a foreground Bash call that
    waits for the result: `loom job run -d "<what>" --mem 3 -- nix develop -c sh -c '<cmd>'`.
  - Use `--mem 4` and `GOFLAGS=-p=2` for `make test`.
  - Use `--lock weaver-e2e --mem 4` for E2E.
- **Errors and copy:**
  - Every user-facing service error is `model.NewKeyedError(sentinel, "<key>", "<english>", params)`.
  - Every new `errors.<key>` goes into `web/src/i18n/en.json` and all 8 other locale files, in the
    web tasks (Tasks 10 and 11).
- **Times are UTC.** `assistant_runs.id` and every new item event ID are UUIDv7
  (`uuid.Must(uuid.NewV7())`).
- **New SQL queries** are pinned by a query-shape test and run once through `scripts/pg-scratch.sh`
  with `PREPARE` (`docs/claude/checking-sql-against-postgres.md`).
- **Shared types:**
  - Change `assistant.Event` together with `web/src/api/assistantTypes.ts` and
    `test/e2e/stubs/assistant/server.mjs`.
  - Change `allowedSessionPolicies` together with `mcp/workflow_actions.go` and
    `web/src/utils/transitionActions.ts`.
- **The fixed values from the spec:**
  - The action type is `run_assistant_skill` and its session policy is `item_chat`.
  - The cap is `ASSISTANT_RUN_CONCURRENCY` (default 2, at least 1) and the run timeout is
    `ASSISTANT_RUN_TIMEOUT` (default 30m).
  - The dispatcher passes every 10 s and is also woken on demand.
  - A run's message must fit `assistantMaxText` (16 KiB).
  - A skill name must match `^[a-z0-9][a-z0-9-]{0,63}$` (`assistantSkillNamePattern`), and only
    shared skills are allowed (no `/me:`).

## Review Focus

These are inputs the spec implies that are easy to miss. Each has a test in the task named.

1. **Moving many items at once.** Every move queues a run, and at most the cap run at the same
   time. Test: `TestAssistantRunPass_StartsNoMoreThanTheCap` (Task 6).
2. **The mover chats in the item's chat while its run is queued or running.**
   - Their turn is never interrupted: the run stays queued, and runs queued behind it still start.
   - A click on a run's approval card is refused.
   - Tests: `TestAssistantRunPass_BusyChatStaysQueuedAndLaterRunsStart` (Task 6) and
     `TestAssistantAnswer_RefusedDuringARunTurn` (Task 5).
3. **One call mixing allowed and forbidden fields.** For example, one `update_items` whose second
   update sets `status`. The whole call is refused, and the refusal names the forbidden fields.
   Test: `TestDecideUnattended_MixedCallRefusedNamingFields` (Task 1).
4. **The item moved back into the target status while its run is running.** A second run is
   queued and starts after the first one's turn ends. Test:
   `TestAssistantRunEnqueue_QueuesBehindARunningRun` (Task 6).
5. **The assistant switched off with runs queued.** Each queued run fails at its turn with a note.
   None hangs, and none blocks the next. Test: `TestAssistantRunPass_AssistantOffFailsQueuedRuns`
   (Task 6).

---

### Task 1: The unattended approval rule

**Files:**
- Create: `api/internal/assistant/unattended.go`
- Test: `api/internal/assistant/unattended_test.go`

**Interfaces:**
- Produces:
  - `type UnattendedDecision struct { Allow bool; Reason string; Params map[string]string }`
  - `func DecideUnattended(tool string, input json.RawMessage) UnattendedDecision`, where `tool`
    is the short name and `input` is nil when the runner left it out.
  - `func (d UnattendedDecision) Message() string`: the English deny text for the model, `""` when
    allowed.
  - Reason constants, which are also i18n suffixes under `assistant.autoApproval.reasons.`:
    - `RunRefusedFields = "fields"`, with params `tool` and `fields` (comma-separated, sorted);
    - `RunRefusedUnknownField = "unknown_field"`, with params `tool` and `field`;
    - `RunRefusedCommentEdit = "comment_edit"`, with no params;
    - `RunRefusedTool = "tool"`, with param `tool`;
    - `RunRefusedInput = "input"`, with param `tool`.

The table (the spec's section 5):

| Tool | Decision |
|---|---|
| `update_items` | Input `{"updates":[…]}`. The allowed fields per update are `items`, `title`, `type`, `priority`, `description`, `labels`, `add_labels`, `remove_labels`, `milestone`, `queue`, `estimate_minutes`, `parent`, `add_repositories`, `remove_repositories`, `sub_item_order`, `inbox` and `inbox_position`. The forbidden fields are `status`, `assignee` and `due_date`. |
| `create_items` | Input `{"items":[…]}`. The allowed fields per item are `project`, `title`, `type`, `priority`, `description`, `labels`, `milestone`, `queue`, `parent`, `repositories`, `relations` and `ref`. The forbidden fields are the same three. |
| `split_item`, `relate_items` | Allowed whatever the input. |
| `add_comments` | Allowed when `edits` is absent or an empty array. Allowed top-level keys: `comments`, `edits`. |
| Any other tool | `RunRefusedTool`. |

Precedence:
1. Input that is nil, empty or not a JSON object is `RunRefusedInput`. This doesn't apply to
   `split_item` or `relate_items`, which never inspect their input.
2. Forbidden fields are collected across every element and reported together as
   `RunRefusedFields`.
3. Otherwise, the first unknown field is reported as `RunRefusedUnknownField`.

- [ ] **Step 1: Write the failing tests** in `unattended_test.go`. Make them table-driven, one row
  per table entry above, plus:
  - `TestDecideUnattended_MixedCallRefusedNamingFields`:
    - `{"updates":[{"items":["A-1"],"priority":"high"},{"items":["A-2"],"status":"done","assignee":"me"}]}`
      gives `Allow == false`, `Reason == "fields"` and
      `Params == {"tool":"update_items","fields":"assignee, status"}`;
    - `Message()` contains `"status"` and `"assignee"`.
  - `TestDecideUnattended_UnknownFieldRefused`: `{"updates":[{"items":["A-1"],"colour":"red"}]}`
    gives `Reason == "unknown_field"` and `Params["field"] == "colour"`.
  - `TestDecideUnattended_CommentEditsRefused`: `{"comments":[{"item":"A-1","body":"x"}]}` is
    allowed; `{"edits":[{"item":"A-1","comment_id":"c","body":"x"}]}` gives
    `Reason == "comment_edit"`.
  - `TestDecideUnattended_MissingInputRefused`: `DecideUnattended("update_items", nil).Reason == "input"`.
  - `TestDecideUnattended_OtherToolsRefused`: `log_time`, `update_project`,
    `save_transition_actions`, `delete` and `query-docs` each give `Reason == "tool"`.
  - `TestDecideUnattended_ClassifiesEveryAssistantWriteTool` reads `../../../mcp/toolset.json`, as
    `runner/toolset_test.go` does. Every tool of kind `write` or `delete` in the `assistant` set
    must be named in a package-level `unattendedTools` map, whose value says allowed, refused or
    inspected. This makes a new tool fail the test.
  - `TestDecideUnattended_ClassifiesEveryUpdateItemsField` and
    `TestDecideUnattended_ClassifiesEveryCreateItemsField` read `../../../mcp/tool_update_items.go`
    and `../../../mcp/tool_create_items.go`:
    - collect each property that starts a line, with the regexp `(?m)^"([a-z_]+)":\{`;
    - assert each is in the allowed or forbidden list;
    - for `create_items`, ignore the relation's nested `target`.
- [ ] **Step 2: Run the tests and confirm they fail.** Command:
  `loom job run -d "assistant unattended tests" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/assistant/ -race -run TestDecideUnattended'`.
  Expected: FAIL (undefined `DecideUnattended`).
- [ ] **Step 3: Implement `DecideUnattended` and `Message`** in `unattended.go`.
  - Decode into `map[string]json.RawMessage`, then into `[]map[string]json.RawMessage` for the
    element arrays.
  - `Message` words each reason in one sentence. Each sentence ends with "Leave this change to a
    person and say so in your hand-off."
- [ ] **Step 4: Run the tests again.** Same command. Expected: PASS.
- [ ] **Step 5: Commit.**
  `git add api/internal/assistant/unattended.go api/internal/assistant/unattended_test.go && git commit -m "[ADEVT-774] Unattended approval rule for assistant runs"`

---

### Task 2: The `run_assistant_skill` action type

**Files:**
- Create: `api/internal/database/migrations/000092_transition_action_assistant_skill.up.sql` and
  its `.down.sql`
- Modify:
  - `api/internal/model/transition_action.go`
  - `api/internal/service/transition_action.go`
  - `api/internal/repository/transition_action.go`
  - `api/internal/handler/transition_action.go`
- Test:
  - `api/internal/service/transition_action_test.go`
  - `api/internal/handler/transition_action_test.go`
  - `api/internal/repository/transition_action_test.go`

**Interfaces:**
- Produces:
  - `model.TransitionActionRunAssistantSkill = "run_assistant_skill"`.
  - `model.SessionPolicyItemChat = "item_chat"`.
  - `model.TransitionAction.SkillName *string`, JSON `skill_name`, always present (`null` for the
    other types).
  - `model.TransitionActionTypeRule.SkillRequired bool`, JSON `skill_required`.
  - `CreateTransitionActionInput.SkillName *string` and `UpdateTransitionActionInput.SkillName *string`.
    In an update, `""` clears it.
  - New error keys, all `model.ErrValidation`:
    - `transition_action_skill_required`;
    - `transition_action_skill_invalid`, with param `skill`;
    - `transition_action_skill_unsupported`, with param `type`;
    - `transition_action_context_fields_unsupported`, with param `type`;
    - `transition_action_post_output_unsupported`, with param `type`.

Migration `000092` up:
- add `skill_name TEXT`;
- drop and re-add the inline checks `workflow_transition_actions_action_type_check` and
  `workflow_transition_actions_session_policy_check` with the new values. Confirm both names on a
  scratch database first, with `\d workflow_transition_actions`;
- drop and re-add `workflow_transition_actions_type_policy`:
  - the three existing arms each gain `AND skill_name IS NULL`;
  - a new arm reads
    `(action_type = 'run_assistant_skill' AND session_policy = 'item_chat' AND skill_name IS NOT NULL AND NOT post_output_as_comment AND context_fields = '{}')`.

The down migration first runs `DELETE FROM workflow_transition_actions WHERE action_type = 'run_assistant_skill'`,
then restores the 000074 checks and drops the column.

- [ ] **Step 1: Write the failing service tests.** In `TestTransitionAction_ValidCombinations`,
  creating `{ActionType: "run_assistant_skill", SkillName: ptr("triage")}` with no policy and no
  `PostOutputAsComment` stores:
  - `SessionPolicy == "item_chat"`;
  - `PostOutputAsComment == false`, even though no other action on the transition posts;
  - `Prompt == nil` (accepted).

  Add `TestTransitionAction_SkillValidation` cases:
  - a skill action with no skill gives `transition_action_skill_required`;
  - `"Triage"` and `"me:triage"` give `transition_action_skill_invalid`;
  - `context_fields: ["title"]` gives `transition_action_context_fields_unsupported`;
  - `post_output_as_comment: true` gives `transition_action_post_output_unsupported`;
  - a `start_session` with a skill name gives `transition_action_skill_unsupported`;
  - an update that changes a skill action's type to `start_session` without sending `skill_name`
    clears the skill and succeeds once a prompt is given.

  Extend `TestTransitionActionTypeOrder_CoversEveryType` (passes once the map gains the type) and
  `TestTransitionAction_Options`: the last rule is
  `{Type: "run_assistant_skill", SessionPolicies: ["item_chat"], PromptRequired: false, SkillRequired: true}`,
  and every other rule has `SkillRequired == false`.
- [ ] **Step 2: Write the failing handler test.** `TestTransitionActionHandler_CreateSkillAction`
  sends `POST …/actions` with `{"action_type":"run_assistant_skill","skill_name":"triage"}` as an
  admin, through a chi router. It asserts a 201, and a body `data` with `skill_name == "triage"`,
  `session_policy == "item_chat"` and `post_output_as_comment == false`.
- [ ] **Step 3: Write the failing repository test.** Extend the query-shape test: the select
  columns, insert and update contain `skill_name`.
- [ ] **Step 4: Run the tests and confirm they fail.** Command:
  `loom job run -d "transition action tests" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/service/ ./internal/handler/ ./internal/repository/ -race -run "TransitionAction"'`.
  Expected: FAIL.
- [ ] **Step 5: Implement.**
  - **Model:** the constants and fields above.
  - **Service:**
    - `allowedSessionPolicies[run_assistant_skill] = {item_chat}`;
    - append the type to `transitionActionTypeOrder`;
    - `defaultSessionPolicy` returns `item_chat` for the type;
    - `promptRequired` is false for the type;
    - `isSessionPolicy` accepts `item_chat`;
    - `Options` sets `SkillRequired`.
  - **Create** defaults the post-output flag to `false` for this type instead of `!taken`.
  - **Update merge:** a type change away from the skill type, with no `SkillName` in the input,
    sets `SkillName = nil`.
  - **`normalizeAndValidate`** stores a blank skill as nil, then checks the five errors above,
    reusing `assistantSkillNamePattern` from `assistant_skill.go`.
  - **Repository:** add the column to `transitionActionColumns`, the insert and update queries
    and args, and scan it through `sql.NullString`.
  - **Handler:** add `SkillName *string` with JSON `skill_name` to the create and update request
    structs and to the response, passed through.
- [ ] **Step 6: Check the migration and queries on a scratch database.**
  - Run `scripts/pg-scratch.sh` (guide: `docs/claude/checking-sql-against-postgres.md`) and apply
    up to `000092`.
  - `PREPARE` the insert and update.
  - Confirm that a row with `action_type='run_assistant_skill', session_policy='item_chat', skill_name='triage'`
    inserts, and that the same row with `post_output_as_comment = true` is rejected.
  - Apply the down migration and confirm it succeeds.
- [ ] **Step 7: Run the tests again.** Same command as Step 4. Expected: PASS.
- [ ] **Step 8: Commit.** Stage the migration pair, the four source files and the three test
  files, then:
  `git commit -m "[ADEVT-774] run_assistant_skill transition action type"`

---

### Task 3: The `assistant_runs` table and its repository

**Files:**
- Create:
  - `api/internal/database/migrations/000093_create_assistant_runs.up.sql` and its `.down.sql`
  - `api/internal/model/assistant_run.go`
  - `api/internal/repository/assistant_run.go`
  - `api/internal/repository/assistant_run_test.go`
- Modify:
  - `api/internal/repository/assistant.go`: add `GetItemRefByWorkItem`.
  - `api/internal/model/assistant.go`: add `AssistantRunRef`.

**Interfaces:**
- Produces (model):
  - The states: `AssistantRunQueued = "queued"`, `AssistantRunRunning = "running"`,
    `AssistantRunDone = "done"`, `AssistantRunFailed = "failed"`,
    `AssistantRunCancelled = "cancelled"`.
  - The outcomes: `AssistantRunOutcomeQueued = "queued"` and
    `AssistantRunOutcomeAlreadyQueued = "already_queued"`.
  - `type AssistantRunRefusal struct { Tool string \`json:"tool"\`; Reason string \`json:"reason"\`; Params map[string]string \`json:"params,omitempty"\` }`
  - `type AssistantRun struct`, with the fields:
    - `ID`, `WorkItemID`, `UserID` (`uuid.UUID`);
    - `ActionID *uuid.UUID`; `ActionNumber int` (1-based); `ConversationID *uuid.UUID`;
    - `FromStatus`, `ToStatus`, `FromName`, `ToName`, `SkillName`, `Message`, `State` (`string`);
    - `Reason *string`; `ReasonParams map[string]string`; `Refused []AssistantRunRefusal`;
    - `CreatedAt`, `UpdatedAt` (`time.Time`); `StartedAt`, `FinishedAt` (`*time.Time`).
  - `type AssistantRunRef struct { ID uuid.UUID \`json:"id"\`; ActionID *uuid.UUID \`json:"action_id,omitempty"\`; From, To, FromName, ToName string }`,
    with JSON `from`, `to`, `from_name`, `to_name`. It is stored on the run's user message.
- Produces (`*repository.AssistantRunRepository`, `NewAssistantRunRepository(db *sql.DB)`):
  - `Enqueue(ctx, r *model.AssistantRun) (bool, error)` inserts as `queued`. It returns false when
    the unique queued index already holds the `(work_item_id, action_id)` pair: use
    `ON CONFLICT (work_item_id, action_id) WHERE state = 'queued' DO NOTHING`.
  - `GetByID(ctx, id uuid.UUID) (*model.AssistantRun, error)` returns `model.ErrNotFound` when the
    row is missing.
  - `ListQueued(ctx, limit int) ([]model.AssistantRun, error)`: `ORDER BY created_at, id`.
  - `ListRunning(ctx) ([]model.AssistantRun, error)`: `ORDER BY started_at, id`.
  - `MarkRunning(ctx, id, conversationID uuid.UUID, at time.Time) (bool, error)`: only `WHERE state = 'queued'`.
  - `Requeue(ctx, id uuid.UUID) error`: running back to queued, with `started_at = NULL`, only
    `WHERE state = 'running'`.
    - It returns `model.ErrConflict` when the unique queued index refuses it (Postgres code
      `23505`): a newer move has queued the same action for the item meanwhile.
  - `EndQueued(ctx, id uuid.UUID, state, reason string, params map[string]string, at time.Time) (bool, error)`:
    only `WHERE state = 'queued'`.
  - `EndRunning(ctx, id uuid.UUID, state, reason string, params map[string]string, at time.Time) (bool, error)`:
    only `WHERE state = 'running'`; a `reason` of `""` stores NULL.
  - `AddRefusal(ctx, id uuid.UUID, r model.AssistantRunRefusal) error`: `refused = refused || $2::jsonb`.
- Produces (`*repository.AssistantRepository`):
  - `GetItemRefByWorkItem(ctx, workItemID uuid.UUID) (*model.AssistantItemRef, error)`: the same
    columns as `GetItemRef`, joined from `work_items` by ID. It returns `model.ErrNotFound` for a
    soft-deleted item or project.

Table `assistant_runs` (the spec's section 3):

| Column | Type and constraints |
|---|---|
| `id` | `UUID PRIMARY KEY` |
| `action_id` | `UUID REFERENCES workflow_transition_actions(id) ON DELETE SET NULL` |
| `action_number` | `INTEGER NOT NULL` |
| `work_item_id` | `UUID NOT NULL REFERENCES work_items(id) ON DELETE CASCADE` |
| `user_id` | `UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE` |
| `conversation_id` | `UUID REFERENCES assistant_conversations(id) ON DELETE SET NULL` |
| `from_status`, `to_status`, `from_name`, `to_name`, `skill_name`, `message` | `TEXT NOT NULL` |
| `state` | `TEXT NOT NULL DEFAULT 'queued'`, `CHECK (state IN ('queued','running','done','failed','cancelled'))` |
| `reason` | `TEXT` |
| `reason_params` | `JSONB` |
| `refused` | `JSONB NOT NULL DEFAULT '[]'` |
| `created_at`, `updated_at` | `TIMESTAMPTZ NOT NULL DEFAULT now()` |
| `started_at`, `finished_at` | `TIMESTAMPTZ` |

Indexes:
- `UNIQUE (work_item_id, action_id) WHERE state = 'queued'`;
- `(created_at) WHERE state = 'queued'`;
- `(started_at) WHERE state = 'running'`.

- [ ] **Step 1: Write the failing query-shape test.** `TestAssistantRunQueries_Shape`, after
  `TestTransitionRunQueries_Shape`:
  - the enqueue query contains `ON CONFLICT (work_item_id, action_id) WHERE state = 'queued' DO NOTHING`;
  - the list-queued query contains `WHERE state = 'queued'`, `ORDER BY created_at, id` and `LIMIT $1`;
  - the mark-running query contains `WHERE id = $1 AND state = 'queued'`;
  - the end-queued, end-running and requeue queries each contain their `AND state = '<from>'` guard;
  - the add-refusal query contains `refused || `.

  Add `TestGetItemRefByWorkItemQuery_FiltersDeleted`: the query contains `deleted_at IS NULL` for
  both `wi` and `p`.
- [ ] **Step 2: Run the tests and confirm they fail.** Command:
  `loom job run -d "assistant run repo tests" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/repository/ -race -run "AssistantRun|ItemRefByWorkItem"'`.
  Expected: FAIL.
- [ ] **Step 3: Implement** the migration, the model file, the repository, and the new query on
  `AssistantRepository`. Follow `transition_action_run.go`'s scanner and `exec` helper.
- [ ] **Step 4: Check every new query on a scratch database.**
  - Apply up to `000093` and `PREPARE` each query.
  - Enqueue the same `(item, action)` twice. The second returns no row.
  - `MarkRunning` the first, then enqueue again. A new row is inserted (a run behind a running one).
  - `Requeue` the first while the second is queued. It answers `model.ErrConflict`.
- [ ] **Step 5: Run the tests again.** Same command as Step 2. Expected: PASS.
- [ ] **Step 6: Commit.**
  `git commit -m "[ADEVT-774] assistant_runs table and repository"`, with the files staged by path.

---

### Task 4: Run turns in `AssistantService`

**Files:**
- Create:
  - `api/internal/service/assistant_run_turn.go`
  - `api/internal/service/assistant_run_turn_test.go`
- Modify:
  - `api/internal/service/assistant.go`:
    - split `Send` into a validating `Send` and an internal `send(ctx, info, c *assistantConv, text string, pc *model.AssistantPageContext, tags []model.AssistantTagRef, run *assistantRunMark) (*model.AssistantMessage, error)`;
    - add `run *assistantRunMark` to `assistantState`;
    - add the turn-end hooks in `handle` and `processGone`.

**Interfaces:**
- Consumes:
  - Task 3: `model.AssistantRunRef`.
  - The existing `AssistantRepo.EnsureItemConversation`, `GetItemRef`, and `AssistantRunner.Live`
    and `Stop`.
- Produces:
  - `type AssistantRunTurn struct { RunID uuid.UUID; ActionID *uuid.UUID; User *model.AuthInfo; Text string; From, To, FromName, ToName string }`
  - `type AssistantRunHooks interface { RunTurnEnded(ctx context.Context, runID, conv uuid.UUID, errCode string); RunCallRefused(ctx context.Context, runID uuid.UUID, r model.AssistantRunRefusal) }`
  - `func (s *AssistantService) SetRunHooks(h AssistantRunHooks)`
  - `func (s *AssistantService) EnsureRunChat(ctx context.Context, user, workItemID uuid.UUID) (uuid.UUID, error)`:
    the ID of the user's conversation on the item, created or reopened.
  - `func (s *AssistantService) StartRun(ctx context.Context, conv uuid.UUID, t AssistantRunTurn) error`:
    - applies `gate(t.User)`;
    - sends `t.Text` as one turn of `conv` (which must be `t.User`'s item conversation);
    - returns the keyed errors `Send` returns: `assistant_turn_in_flight`,
      `assistant_too_many_chats`, `assistant_runner_unreachable`, `assistant_skill_unknown`, and
      so on.
  - `func (s *AssistantService) StopRun(ctx context.Context, conv uuid.UUID) error`: stops the
    process even mid-turn (`runner.Stop`).
  - `func (s *AssistantService) StopIdleChat(ctx context.Context, conv uuid.UUID) bool`: the
    existing `stopIdle`.
  - `func (s *AssistantService) RunInFlight(ctx context.Context, conv uuid.UUID) (bool, error)`:
    true when `runner.Live` lists `conv` in its current epoch with `TurnInFlight`.
  - `func (s *AssistantService) ReattachRun(conv, runID uuid.UUID)`: sets the run mark for the
    state's current `turnGen`. Called before `ResumeConsumers`.
  - Internal: `type assistantRunMark struct { id uuid.UUID; turnGen int; errCode string }`.

Behaviour of `send` when `run != nil`, in this order, under the conversation lock:
1. Claim `turnInFlight` exactly as today.
2. If `runner.Live` lists the conversation, `runner.Stop` it and revoke its stored key, so a
   fresh process starts (`needKey = true`).
3. Set `st.run = run`, with `run.turnGen = st.turnGen`, before `SendTurn`. Clear it on any error
   before the turn is accepted.
4. Store the user message with `Run *model.AssistantRunRef` (JSON `run`) beside `text` and
   `skill`.

In `handle`:
- an `EventError` while `st.run` matches the current `turnGen` records the first `ev.Code` in
  `st.run.errCode`;
- an `EventTurnDone` takes `st.run` (setting it to nil).

After the view lock is released, call `hooks.RunTurnEnded(s.bg, run.id, conv, run.errCode)` on a
new goroutine, never inline: the hook stops the process, whose exit event this consumer must
still read.

In `processGone`, a crash with a run mark on the crashed turn calls the hook the same way, with
`assistant.ErrCodeClaudeCrashed`.

- [ ] **Step 1: Write the failing tests** with the mocks of `assistant_test.go`:
  - `TestStartRun_StopsALiveProcessAndStartsFresh`: the conversation is listed live. The runner
    mock records `Stop(conv)` before `SendTurn`, and the `TurnRequest` carries a new non-empty
    `WeaverAPIKey`.
  - `TestStartRun_StoresTheRunRefOnTheUserMessage`: the stored message content decodes to
    `text == "/triage"`, `skill.name == "triage"` and
    `run == {id, action_id, from:"backlog", to:"open", from_name:"Backlog", to_name:"Triaged"}`.
  - `TestStartRun_BusyConversationAnswersTurnInFlight`: with a turn in flight it returns the
    `assistant_turn_in_flight` key, and neither `Stop` nor `SendTurn` is called.
  - `TestStartRun_NonAdminRefused`: a `User` with `GlobalRole: "member"` gives `model.ErrForbidden`.
  - `TestRunTurn_EndCallsHookWithErrorCode`: feed `handle` an `error{code:"usage_limit"}` and then
    `turn_done`. The hook receives `(runID, conv, "usage_limit")` once.
  - `TestRunTurn_EndCallsHookOnSuccess`: with no error event, the hook receives an `errCode` of `""`.
  - `TestRunTurn_LaterTurnIsNotARun`: after the run's `turn_done`, a user `Send` and its
    `turn_done` do not call the hook.
  - `TestRunTurn_CrashCallsHook`: `processGone(crashed=true, inFlight=true)` on the run's turn
    calls the hook with `claude_crashed`.
  - `TestReattachRun_MarksTheCurrentTurn`: after `ReattachRun`, a `turn_done` calls the hook.
- [ ] **Step 2: Run the tests and confirm they fail.** Command:
  `loom job run -d "assistant run turn tests" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/service/ -race -run "StartRun|RunTurn|ReattachRun|TestAssistant"'`.
  Expected: the new tests FAIL; the existing `TestAssistant*` still PASS.
- [ ] **Step 3: Implement** as described above. `Send` keeps its signature and behaviour; every
  existing `TestAssistant*` test must still pass.
- [ ] **Step 4: Run the tests again.** Same command. Expected: PASS.
- [ ] **Step 5: Commit.** `git commit -m "[ADEVT-774] Assistant run turns: fresh process, run mark, turn-end hook"`

---

### Task 5: Answering a run's approvals

**Files:**
- Modify:
  - `api/internal/assistant/types.go`:
    - `ApprovalAnswer.Message string`, JSON `message,omitempty`;
    - `Event.Auto bool` (`auto,omitempty`), `Event.Reason string` (`reason,omitempty`) and
      `Event.ReasonParams map[string]string` (`reason_params,omitempty`), commented "set by the
      API on a run's approval_requested, never by the runner".
  - `api/internal/assistant/runner/manager.go`: `Answer` uses `a.Message` as the deny message
    when it is non-empty.
  - `api/internal/service/assistant.go`: `handle` for approvals; `Answer`.
  - `web/src/api/assistantTypes.ts`: add `auto?`, `reason?` and `reason_params?` to
    `AssistantEvent` and `AssistantMessageContent`, and `run?: AssistantRunRef` to
    `AssistantMessageContent`, with the new interface `AssistantRunRef`.
  - `test/e2e/stubs/assistant/server.mjs`: a header comment line saying the stub never sets
    `auto`, `reason` or `reason_params`, which the API adds.
- Test:
  - `api/internal/assistant/runner/manager_test.go`
  - `api/internal/service/assistant_run_turn_test.go`
  - `api/internal/handler/assistant_test.go`

**Interfaces:**
- Consumes:
  - Task 1: `assistant.DecideUnattended`, `UnattendedDecision.Message`.
  - Task 4: `assistantRunMark`, `AssistantRunHooks.RunCallRefused`.
- Produces: the stored approval message content gains `auto: true`, `reason` and `reason_params`.
  The published event carries the same in `Auto`, `Reason` and `ReasonParams`.

Behaviour in `handle` for `EventApprovalRequested` while `st.run` matches the current `turnGen`:
1. Decide with `DecideUnattended(ev.Tool, ev.Input)`.
2. Set the decision on the event and on the stored content.
3. Do not append the event to `st.pending`. An auto approval is never pending: the tab's
   awaiting-approval flag and the view's `pending_approvals` leave it out.
4. After the view lock is released, on a goroutine, call
   `runner.Answer(s.bg, conv, ev.ApprovalID, assistant.ApprovalAnswer{Allow: d.Allow, Message: d.Message()})`.
   Log any error.
5. On refusal, call `hooks.RunCallRefused(s.bg, runID, model.AssistantRunRefusal{Tool: ev.Tool, Reason: d.Reason, Params: d.Params})`.

`AssistantService.Answer` returns `errAssistantApprovalGone` without calling the runner when the
conversation's state has a run mark and `turnInFlight`. The handler's request struct stays
`{allow, for_chat}`, so a browser can never set `Message`.

- [ ] **Step 1: Write the failing tests.**
  - `TestManagerAnswer_UsesTheGivenDenyMessage` (runner): a pending approval answered with
    `{Allow:false, Message:"refused: status"}` makes `RequestApproval` return
    `(false, "refused: status")`. An empty message still gives `"the user denied this action"`.
  - `TestRunApproval_AllowedCallAnsweredAndStoredAuto`: during a run's turn, feed `handle` an
    `approval_requested` for `update_items` with input `{"updates":[{"items":["A-1"],"priority":"high"}]}`.
    The runner mock gets `Answer(conv, id, {Allow:true})`, and the stored approval content has
    `auto == true` and no `reason`. `Conversation(...)` lists no pending approval.
  - `TestRunApproval_RefusedCallAnsweredWithReason`: the input sets `status`. `Answer` gets
    `Allow:false` and a `Message` containing `status`; the stored content has `reason == "fields"`;
    `RunCallRefused` is called once with `Tool:"update_items"`.
  - `TestRunApproval_UserTurnApprovalLeftToTheUser`: an approval in a non-run turn is stored with
    no `auto`, is listed as pending, and `Answer` is not called.
  - `TestAssistantAnswer_RefusedDuringARunTurn` (handler, through the chi router):
    `POST /assistant/conversations/{id}/approvals/{approvalId}` with
    `{"allow":true,"for_chat":true}` during a run's turn answers 409 with `error_key`
    `assistant_approval_gone`. The runner mock records no `Answer`.
- [ ] **Step 2: Run the tests and confirm they fail.** Command:
  `loom job run -d "run approval tests" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/assistant/... ./internal/service/ ./internal/handler/ -race -run "ManagerAnswer|RunApproval|AssistantAnswer|TestAssistant"'`.
  Expected: the new tests FAIL.
- [ ] **Step 3: Implement** as described above.
- [ ] **Step 4: Run the tests again.** Same command. Expected: PASS.
- [ ] **Step 5: Run the web typecheck.**
  `loom job run -d "web typecheck" --mem 3 -- nix develop -c sh -c 'cd web && (test -d node_modules || npm ci) && npm run typecheck'`.
  Expected: PASS.
- [ ] **Step 6: Commit.** `git commit -m "[ADEVT-774] Answer a run's approvals from the unattended rule"`

---

### Task 6: `AssistantRunService`: enqueue and the dispatcher pass

**Files:**
- Create:
  - `api/internal/service/assistant_run.go`
  - `api/internal/service/assistant_run_test.go`

**Interfaces:**
- Consumes:
  - Task 3: the repository method set (as the interface `AssistantRunStore`) and
    `GetItemRefByWorkItem`.
  - Task 4: `EnsureRunChat`, `StartRun`, `StopRun`, `StopIdleChat`, `RunInFlight`, `ReattachRun`,
    plus the existing `Available`. These form the interface `AssistantRunChats`, implemented by
    `*AssistantService`.
  - Existing: `AssistantSkills.Find`, `AgentWrapUpItems` (`GetByID` of a work item),
    `AssistantUsers` (`GetByID`), `OutputCommentPoster`, `TriggerEvents`.
- Produces:
  - `type AssistantRunItemRefs interface { GetItemRefByWorkItem(ctx context.Context, workItemID uuid.UUID) (*model.AssistantItemRef, error) }`
  - `type AssistantRunDeps struct`, with the fields:
    - `Runs AssistantRunStore`; `Chats AssistantRunChats`; `Skills AssistantSkills`;
      `ItemRefs AssistantRunItemRefs`;
    - `Items AgentWrapUpItems`; `Users AssistantUsers`; `Comments OutputCommentPoster`;
      `Events TriggerEvents`;
    - `Concurrency int`; `Timeout time.Duration`; `Interval time.Duration`;
      `Now func() time.Time`.

    Zero values default to a concurrency of 2, 30m, 10 s and `time.Now`.
  - `func NewAssistantRunService(d AssistantRunDeps) *AssistantRunService`
  - `type AssistantRunEnqueue struct { Action model.TransitionAction; ActionNumber int; Item *model.WorkItem; From, To, FromName, ToName string; Extra string }`
  - `func (s *AssistantRunService) Enqueue(ctx context.Context, info *model.AuthInfo, in AssistantRunEnqueue) (outcome string, runID uuid.UUID, err error)`
  - `func (s *AssistantRunService) Pass(ctx context.Context)`: one dispatcher pass.
  - `func (s *AssistantRunService) Run(ctx context.Context)`: loops `Pass` every `Interval`, or
    when woken through a 1-buffered channel, until `ctx` ends.
  - `func runRetryable(err error) bool`: true for the keys `assistant_turn_in_flight`,
    `assistant_too_many_chats` and `assistant_runner_unreachable`.
  - The error `transition_action_needs_admin` (`model.ErrForbidden`, "only a system admin's move
    can run an assistant skill").
  - Failure keys used by Task 7: `assistant_run_timed_out`, `assistant_run_interrupted`,
    `assistant_run_turn_failed` (param `code`) and `assistant_run_start_failed`.

`Enqueue`, in order:
1. `Chats.Available`, else `assistant_unavailable`.
2. `info.GlobalRole == model.RoleAdmin`, else `transition_action_needs_admin`.
3. `ItemRefs.GetItemRefByWorkItem(in.Item.ID)`.
4. `Skills.Find(ctx, info, ref.Namespace, ref.ProjectKey, false, *in.Action.SkillName)`.
   `ErrNotFound` gives `errAssistantSkillUnknown("/"+name)`.
5. Build the message: `"/"+skill`, plus `" "+in.Extra` when `Extra != ""`. Over `assistantMaxText`
   it gives `transition_action_prompt_too_large`.
6. `Runs.Enqueue`: inserted gives `queued`, otherwise `already_queued`.
7. Wake the dispatcher.

`Pass`:
1. **End overdue runs.** For each running run whose `StartedAt` is more than `Timeout` ago:
   `EndRunning(failed, "assistant_run_timed_out")`. When that returns true, call
   `noteFailure` (Task 7) and `Chats.StopRun(conv)`.
2. **Count the running runs.** Stop if the count is at the cap.
3. **Start queued runs.** Walk `ListQueued(ctx, 50)`, oldest first, while below the cap. For each
   run:
   0. If a running run (from this pass's `ListRunning`) has the same `WorkItemID` and `UserID`,
      skip it, leaving it queued: it waits for that run's turn to end.
   1. The mover from `Users.GetByID`, not active or not admin: `EndQueued(failed, transition_action_needs_admin)` and a note.
   2. The item from `Items.GetByID`: `ErrNotFound`, or a non-nil `DeletedAt`, gives
      `EndQueued(cancelled, "assistant_run_item_deleted")`; `item.Status != run.ToStatus` gives
      `EndQueued(cancelled, "assistant_run_item_moved")`. No note.
   3. Not `Chats.Available`: `EndQueued(failed, assistant_unavailable)` and a note.
   4. The skill no longer resolves: `EndQueued(failed, assistant_skill_unknown, {name})` and a note.
   5. `conv := Chats.EnsureRunChat(user, item)`, then `Runs.MarkRunning(id, conv, now)`.
      `false` means another pass took it: skip.
   6. `Chats.StartRun(conv, turn)`, where `turn.User` is
      `&model.AuthInfo{UserID, Email, GlobalRole}` from the user row. A `runRetryable` error
      gives `Runs.Requeue(id)` and moves on to the next queued run without counting it.
      `Requeue`'s `model.ErrConflict` gives `EndRunning(cancelled, "assistant_run_superseded")`:
      the newer queued run does the same work. Any other error gives
      `EndRunning(failed, key or "assistant_run_start_failed")` and a note. Success counts one
      toward the cap.

- [ ] **Step 1: Write the failing tests** with in-package mocks of each interface. The mock store
  returns lists in the query's order.
  - `TestAssistantRunEnqueue_QueuesAMessageWithTheSkill`: the stored `Message` is
    `"/triage focus on labels"` for `Extra: "focus on labels"`, and `"/triage"` for `""`. The
    outcome is `queued`.
  - `TestAssistantRunEnqueue_AlreadyQueued`: the store returns false, and the outcome is `already_queued`.
  - `TestAssistantRunEnqueue_QueuesBehindARunningRun`: with a running run for the same item and
    action, the store's `Enqueue` is still called and the outcome is `queued`.
  - `TestAssistantRunEnqueue_Refusals`: one case each for
    - an unavailable assistant, giving `assistant_unavailable`;
    - a member mover, giving `transition_action_needs_admin`;
    - a missing skill, giving `assistant_skill_unknown`;
    - a 16 KiB+1 message, giving `transition_action_prompt_too_large`.
  - `TestAssistantRunPass_StartsNoMoreThanTheCap`: 5 queued, cap 2, 0 running. `StartRun` is
    called twice, for the two oldest.
  - `TestAssistantRunPass_BusyChatStaysQueuedAndLaterRunsStart`: the first run's `StartRun`
    returns the `assistant_turn_in_flight` keyed error. It is `Requeue`d, and the second and third
    start.
  - `TestAssistantRunPass_MarksRunningBeforeSending`: the mock records `MarkRunning` before
    `StartRun`.
  - `TestAssistantRunPass_SkipsARunBehindItsItemsRunningRun`: one running and one queued run for
    the same item and user. The queued one is neither marked nor started, and stays queued.
  - `TestAssistantRunPass_RequeueConflictCancels`: `StartRun` returns `assistant_turn_in_flight`
    and `Requeue` returns `model.ErrConflict`, giving `EndRunning(cancelled, "assistant_run_superseded")`
    and no note.
  - `TestAssistantRunPass_AssistantOffFailsQueuedRuns`: `Available` is false and 3 runs are
    queued. Each gets `EndQueued(failed, "assistant_unavailable")`, and `StartRun` is never called.
  - `TestAssistantRunPass_ItemMovedOnIsCancelled`: `item.Status = "design"` and
    `run.ToStatus = "open"` give `EndQueued(cancelled, "assistant_run_item_moved")`, with no
    comment posted.
  - `TestAssistantRunPass_MoverNoLongerAdminFails`: gives `EndQueued(failed, "transition_action_needs_admin")`.
  - `TestAssistantRunPass_TimesOutAnOverdueRun`: `StartedAt` is 31 minutes ago and `Timeout` is
    30m. `EndRunning(failed, "assistant_run_timed_out")` is followed by `StopRun(conv)`.
- [ ] **Step 2: Run the tests and confirm they fail.** Command:
  `loom job run -d "assistant run service tests" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/service/ -race -run "AssistantRunEnqueue|AssistantRunPass"'`.
  Expected: FAIL.
- [ ] **Step 3: Implement** as described above. Leave `noteFailure` as a method that Task 7
  fills in; here it may only record the call.
- [ ] **Step 4: Run the tests again.** Same command. Expected: PASS.
- [ ] **Step 5: Commit.** `git commit -m "[ADEVT-774] Assistant run queue: enqueue and dispatcher"`

---

### Task 7: `AssistantRunService`: run ends, failure notes and recovery

**Files:**
- Modify: `api/internal/service/assistant_run.go`
- Test: `api/internal/service/assistant_run_test.go`

**Interfaces:**
- Consumes: Task 6's service and deps.
- Produces:
  - `func (s *AssistantRunService) RunTurnEnded(ctx context.Context, runID, conv uuid.UUID, errCode string)`
  - `func (s *AssistantRunService) RunCallRefused(ctx context.Context, runID uuid.UUID, r model.AssistantRunRefusal)`
  - `var _ AssistantRunHooks = (*AssistantRunService)(nil)`
  - `func (s *AssistantRunService) Recover(ctx context.Context) error`

`RunTurnEnded`:
- An `errCode` of `""` gives `EndRunning(done, "")`. Any other code gives
  `EndRunning(failed, "assistant_run_turn_failed", {"code": errCode})`.
- When that returns true: on failure, call `noteFailure`; in both cases, call
  `Chats.StopIdleChat(conv)` (false means the mover is already using the chat, so leave it) and
  wake the dispatcher.
- When it returns false, do nothing: the timeout or recovery already ended the run.

`RunCallRefused` calls `Runs.AddRefusal`. A failure is logged only.

`noteFailure(ctx, run *model.AssistantRun, reason string, params map[string]string, started bool)`:
1. **Post an internal comment** as the mover (`AuthInfo` from the user row) through `Comments`,
   with `ID: uuid.Must(uuid.NewV7())`. Use the item ref's project key and number, as
   `TransitionOutputService` posts its notes. The body, exactly:

   ```
   **`/{skill}` failed.** Moving this item from {FromName} to {ToName} ran `/{skill}` in the mover's assistant chat on this item, and it failed: {sentence}.
   ```

   When `started` is true, append ` The chat shows how far it got.` (with its leading space).

   Sentences by reason, and for `assistant_run_turn_failed` by `code`:

   | Reason or code | Sentence |
   |---|---|
   | `transition_action_needs_admin` | only a system admin's move can run the assistant, and the mover no longer is one |
   | `assistant_unavailable` | the AI assistant is not available |
   | `assistant_skill_unknown` | the skill /{skill} no longer exists for this item |
   | `assistant_run_timed_out` | it was still running after {timeout} and was stopped (format with `durationWords`) |
   | `assistant_run_interrupted` | Weaver restarted while it was running |
   | `assistant_run_start_failed` and any other key | it could not be started |
   | `usage_limit` | the assistant's Claude account reached its usage limit |
   | `not_signed_in` | the assistant's Claude account is signed out |
   | `claude_crashed` | the assistant's process stopped unexpectedly |
   | `mcp_unavailable` | the assistant could not reach Weaver's tools |
   | any other code | the assistant reported an error ({code}) |

2. **Record a `transition_action_failed` item event.** Use `ID: uuid.Must(uuid.NewV7())`, the
   actor from `eventActorFromAuthInfo` of the mover, and `Visibility: model.VisibilityInternal`.
   Its metadata:
   - `from`, `to`, `from_name`, `to_name`;
   - `action_id` (if any), `action_type` (`run_assistant_skill`) and `action_number`;
   - `reason`, `reason_params` (if any) and `run_id`.

A failure to post the comment or record the event is logged, never retried.

`Recover`: for each `ListRunning` row:
- with a non-nil `ConversationID` and `Chats.RunInFlight(conv) == true`: call
  `Chats.ReattachRun(conv, id)`;
- otherwise: `EndRunning(failed, "assistant_run_interrupted")` and `noteFailure(started=true)`.

- [ ] **Step 1: Write the failing tests.**
  - `TestAssistantRunEnded_DoneStopsTheChat`: `RunTurnEnded(id, conv, "")` gives
    `EndRunning(done)` and `StopIdleChat(conv)`, with no comment.
  - `TestAssistantRunEnded_FailedLeavesNoteAndEvent`: `errCode "usage_limit"` with skill `triage`,
    `FromName "Backlog"` and `ToName "Triaged"` posts an internal comment whose body equals:

    ```
    **`/triage` failed.** Moving this item from Backlog to Triaged ran `/triage` in the mover's assistant chat on this item, and it failed: the assistant's Claude account reached its usage limit. The chat shows how far it got.
    ```

    It also records one `transition_action_failed` event whose metadata has
    `reason == "assistant_run_turn_failed"`, `reason_params == {"code":"usage_limit"}` and the
    `run_id`.
  - `TestAssistantRunEnded_AlreadyEndedIsANoop`: `EndRunning` returns false, so no comment, no
    event and no stop.
  - `TestAssistantRunEnded_UnstartedFailureNoteHasNoChatSentence`: a queued run failed with
    `assistant_unavailable` gets a body ending in `it failed: the AI assistant is not available.`
  - `TestAssistantRunCallRefused_AddsRefusal`.
  - `TestAssistantRunRecover_ReattachesLiveRuns`: of two running runs, A is in flight and B is not
    live. A gets `ReattachRun(convA, A)`. B gets `EndRunning(failed, "assistant_run_interrupted")`
    and a note.
- [ ] **Step 2: Run the tests and confirm they fail.** Command:
  `loom job run -d "assistant run end tests" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/service/ -race -run "AssistantRunEnded|AssistantRunCallRefused|AssistantRunRecover|AssistantRunPass"'`.
  Expected: the new tests FAIL.
- [ ] **Step 3: Implement** as described above.
- [ ] **Step 4: Run the tests again.** Same command. Expected: PASS.
- [ ] **Step 5: Commit.** `git commit -m "[ADEVT-774] Assistant run ends, failure notes and restart recovery"`

---

### Task 8: The trigger branch, configuration and wiring

**Files:**
- Modify:
  - `api/internal/service/transition_trigger.go`
  - `api/internal/config/assistant.go`
  - `api/cmd/server/main.go`
  - `.env.template`
  - `docker-compose.yml`, only if it lists the api service's `ASSISTANT_*` variables one by one.
- Test:
  - `api/internal/service/transition_trigger_test.go`
  - `api/internal/config/assistant_test.go`
  - `api/internal/handler/workitem_trigger_test.go`

**Interfaces:**
- Consumes: Task 6's `AssistantRunEnqueue` and `Enqueue`; Task 7's hooks and `Recover`; Task 4's
  `SetRunHooks`.
- Produces:
  - `type TriggerAssistantRuns interface { Enqueue(ctx context.Context, info *model.AuthInfo, in AssistantRunEnqueue) (string, uuid.UUID, error) }`
  - `func (s *TransitionTriggerService) SetAssistantRuns(r TriggerAssistantRuns)`
  - `config.Assistant.RunConcurrency int` and `config.Assistant.RunTimeout time.Duration`.

Trigger branch, inside `Run`'s loop, for `a.ActionType == model.TransitionActionRunAssistantSkill`:
1. With `s.runs == nil`, fail the action with reason `assistant_unavailable`.
2. Otherwise render the extra text with `s.renderer.RenderTransitionPrompt`, which returns `""`
   for a nil prompt; the type has no context fields.
3. Call `s.runs.Enqueue(actx, info, AssistantRunEnqueue{Action: a, ActionNumber: i+1, Item: move.Item, From: move.From, To: move.To, FromName: r.displayName(move.From), ToName: r.displayName(move.To), Extra: extra})`.
4. A failure goes through `reasonFor` and `r.fail` as today.
5. On success, record `transition_action_run` with the extra metadata `outcome` and `run_id`. Do
   not call `RecordRun`.

`canStartSession` stays false for the type. The assignee check and the budget are unchanged.

Config:
- `ASSISTANT_RUN_CONCURRENCY` is an integer of at least 1, default 2.
- `ASSISTANT_RUN_TIMEOUT` is a Go duration greater than 0, default `30m`.
- An invalid value is an error naming the variable. Both are read only when `ASSISTANT_URL` is set.

Wiring in `api/cmd/server/main.go`:
1. Keep the `*TransitionTriggerService` in a variable.
2. After `assistantService` is built, when `assistantCfg != nil`, build `NewAssistantRunService`
   with:
   - `repository.NewAssistantRunRepository(db)`, `assistantService`, `assistantSkillService` and
     `assistantDeps.Repo`;
   - the work item repository and the user repository already used in `main.go`;
   - `workItemService` and `workItemEventRepo`;
   - `assistantCfg.RunConcurrency` and `assistantCfg.RunTimeout`.

   Then call `assistantService.SetRunHooks(runs)` and `trigger.SetAssistantRuns(runs)`.
3. Where `ResumeConsumers` is called, call `runs.Recover(ctx)` first (log any error), then
   `ResumeConsumers`, then `go runs.Run(ctx)` with the server's base context.

- [ ] **Step 1: Write the failing tests.**
  - `TestTransitionTrigger_AssistantSkillEnqueues`: one `run_assistant_skill` action, with
    `prompt "focus on {{priority}}"`, rendered by the mock to `"focus on high"`. Expect:
    - `Enqueue` is called with `Extra "focus on high"`, `ActionNumber 1`, `FromName` and `ToName`
      from the statuses mock;
    - `ApplyTransitionAction` and `RecordRun` are not called;
    - one `transition_action_run` event with `outcome "queued"` and the `run_id`;
    - no warnings.
  - `TestTransitionTrigger_AssistantSkillWithoutRunsFails`: with no runs set, the warning reason is
    `assistant_unavailable`.
  - `TestTransitionTrigger_AssistantSkillEnqueueErrorBecomesReason`: `Enqueue` returns
    `transition_action_needs_admin`. The warning reason equals that key, and a
    `transition_action_failed` event is recorded.
  - `TestLoadAssistant_RunSettings`:
    - the defaults are `2` and `30m`;
    - `ASSISTANT_RUN_CONCURRENCY=4` and `ASSISTANT_RUN_TIMEOUT=45m` are read;
    - `0`, `-1`, `x` and `0s` are errors naming their variable.
  - `TestWorkItemUpdate_AssistantSkillActionNeedsAdmin` (handler, real router, as the other tests
    of `workitem_trigger_test.go`):
    - a member assignee `PATCH`es the status across a transition carrying a skill action, wired to
      an `AssistantRunService` whose `Chats.Available` is true;
    - the response is 200 with one warning, `code "transition_action_failed"` and
      `params.reason "transition_action_needs_admin"`;
    - the same move by an admin assignee returns no warning and leaves one queued run in the store
      mock.
- [ ] **Step 2: Run the tests and confirm they fail.** Command:
  `loom job run -d "trigger and config tests" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/service/ ./internal/config/ ./internal/handler/ -race -run "TransitionTrigger|LoadAssistant|WorkItemUpdate"'`.
  Expected: the new tests FAIL.
- [ ] **Step 3: Implement** the branch, the config, the wiring, and the two `.env.template` lines
  (commented, with their defaults, beside the other `ASSISTANT_*` lines).
- [ ] **Step 4: Run the tests again, then build.** Same command, then
  `loom job run -d "api build" --mem 3 -- nix develop -c sh -c 'cd api && go build ./... && go vet ./...'`.
  Expected: PASS.
- [ ] **Step 5: Commit.** `git commit -m "[ADEVT-774] Trigger queues assistant runs; wire the dispatcher"`

---

### Task 9: The MCP tools learn the type

**Files:**
- Modify:
  - `mcp/workflow_actions.go`
  - `mcp/tool_save_transition_actions.go`
- Test:
  - `mcp/tool_save_transition_actions_test.go`
  - `mcp/tool_get_workflows_test.go`

**Interfaces:**
- Consumes: Task 2's JSON (`skill_name`, `skill_required`).
- Produces:
  - the action struct gains `SkillName *string`, JSON `skill_name`;
  - the rule mirror gains `SkillRequired bool`, JSON `skill_required`;
  - `actionBody` passes `skill_name`;
  - `formatTransitionAction` prints `skill /<name>` for the type in place of the session policy;
  - `formatActionRules` appends ` (skill required)` to a rule with `SkillRequired`.

The tool description adds one clause to the action-type sentence: "run_assistant_skill runs a
shared assistant skill (skill_name) unattended in the mover's assistant chat on the item; prompt
optional, sent after it". The schema adds `"skill_name":{"type":"string","description":"Shared
skill name, no slash; run_assistant_skill only"}`.

- [ ] **Step 1: Write the failing tests.**
  - `TestSaveTransitionActions_CreatesASkillAction`: the fake API registers the create `POST` and
    asserts the body has `action_type: "run_assistant_skill"` and `skill_name: "triage"`. The
    result names the action.
  - Extend `TestGetWorkflows…`'s fixture with
    `{type: "run_assistant_skill", session_policies: ["item_chat"], skill_required: true}` and an
    action with `skill_name: "triage"`. The output contains `run_assistant_skill: item_chat (skill required)`
    and `skill /triage`.
- [ ] **Step 2: Run the tests and confirm they fail.** Command:
  `loom job run -d "mcp tests" --mem 3 -- nix develop -c sh -c 'cd mcp && go test ./... -run "SaveTransitionActions|GetWorkflows|ToolDefinitions"'`.
  Expected: FAIL.
- [ ] **Step 3: Implement.** Keep `TestToolDefinitions_FitTheSizeTarget` passing; shorten other
  wording if needed.
- [ ] **Step 4: Run the full module tests.**
  `loom job run -d "mcp tests" --mem 3 -- nix develop -c sh -c 'cd mcp && go test ./...'`.
  Expected: PASS.
- [ ] **Step 5: Commit.** `git commit -m "[ADEVT-774] MCP: run_assistant_skill in save_transition_actions and get_workflows"`

---

### Task 10: The admin actions form

**Files:**
- Modify:
  - `web/src/api/transitionActionTypes.ts`
  - `web/src/utils/transitionActions.ts`
  - `web/src/utils/transitionActionApproval.ts`
  - `web/src/components/transitionActions/TransitionActionFormModal.tsx`
  - `web/src/components/transitionActions/TransitionActionRow.tsx`
  - `web/src/components/transitionActions/PromptEditor.tsx`, if it needs the type's prompt being optional
  - `web/src/components/assistant/TransitionActionApproval.tsx`
  - `web/src/i18n/*.json` (all 9), and `web/src/i18n/i18n.test.ts` exemptions only if a value
    equals the English
  - `test/e2e/lib/api.ts`: the `TransitionAction` type's unions and `skill_name`
- Test:
  - `web/src/utils/transitionActions.test.ts`
  - `web/src/utils/transitionActionApproval.test.ts`

**Interfaces:**
- Consumes: Task 2's API shape.
- Produces (`transitionActions.ts`):
  - `ACTION_TYPES` gains `'run_assistant_skill'` last.
  - `POLICIES_BY_TYPE.run_assistant_skill = ['item_chat']`, and its default policy is `'item_chat'`.
  - `promptRequired('run_assistant_skill') === false`.
  - `export const SKILL_NAME_PATTERN = /^[a-z0-9][a-z0-9-]{0,63}$/`
  - `export function usesSession(type: TransitionActionType): boolean`: false only for the skill
    type.
  - `export function skillNameError(type: TransitionActionType, name: string): string | null`.
    It returns an i18n key: `'admin.workflowActions.skillNameRequired'`,
    `'admin.workflowActions.skillNameInvalid'`, or `null`.

Form behaviour for the skill type:
- show a required "Skill" text field (`admin.workflowActions.skillName`, help
  `admin.workflowActions.skillNameHelp`) and the prompt editor labelled
  `admin.workflowActions.skillExtraPrompt`;
- hide the session policy select, the context fields and the post-output toggle;
- send `skill_name`, `context_fields: []` and `post_output_as_comment: false`.

For every other type the form sends `skill_name: null`. The row shows `/<skill_name>` in place of
the policy badge. The approval card (`TransitionActionApproval.tsx`) shows the skill as a setting,
and its default-policy line uses `defaultPolicy(...)` instead of its hard-coded conditional.

New `en.json` keys, each in every locale:
- the type and policy labels and help: `admin.workflowActions.types.run_assistant_skill` ("Run
  assistant skill"), `admin.workflowActions.typeHelp.run_assistant_skill`,
  `admin.workflowActions.policies.item_chat` ("Mover's item chat"),
  `admin.workflowActions.policyHelp.item_chat`;
- the skill field: `admin.workflowActions.skillName`, `admin.workflowActions.skillNameHelp`,
  `admin.workflowActions.skillExtraPrompt`, `admin.workflowActions.skillNameRequired`,
  `admin.workflowActions.skillNameInvalid`, `assistant.actionCard.skillName`;
- the errors: `errors.transition_action_skill_required`, `errors.transition_action_skill_invalid`,
  `errors.transition_action_skill_unsupported`,
  `errors.transition_action_context_fields_unsupported`,
  `errors.transition_action_post_output_unsupported` and `errors.transition_action_needs_admin`.

Match `en.json`'s existing structure for where these keys go.

- [ ] **Step 1: Write the failing tests.**
  - In `transitionActions.test.ts`:
    - `ACTION_TYPES` equals the four types;
    - `POLICIES_BY_TYPE.run_assistant_skill` equals `['item_chat']`;
    - `defaultPolicy('run_assistant_skill') === 'item_chat'`;
    - `usesSession` is false only for the skill type;
    - `skillNameError('run_assistant_skill', '')` is `'admin.workflowActions.skillNameRequired'`;
    - `'Triage'` and `'me:triage'` give `'admin.workflowActions.skillNameInvalid'`, and `'triage'`
      gives `null`;
    - `skillNameError('start_session', '')` is `null`.
  - In `transitionActionApproval.test.ts`, a save with `skill_name: "triage"` parses with the
    skill, and `skill_name: 5` fails parsing, so the card shows the summary.
- [ ] **Step 2: Run the tests and confirm they fail.** Command:
  `loom job run -d "web vitest" --mem 3 -- nix develop -c sh -c 'cd web && (test -d node_modules || npm ci) && npx vitest run src/utils/transitionActions.test.ts src/utils/transitionActionApproval.test.ts'`.
  Expected: FAIL.
- [ ] **Step 3: Implement** the types, utils, form, row, card and locale keys.
- [ ] **Step 4: Run the web checks.** Command:
  `loom job run -d "web checks" --mem 3 -- nix develop -c sh -c 'cd web && npm run lint && npm run typecheck && npx vitest run'`.
  Expected: PASS, the i18n completeness suite included.
- [ ] **Step 5: Commit.** `git commit -m "[ADEVT-774] Admin form for run_assistant_skill actions"`

---

### Task 11: The assistant chat shows runs

**Files:**
- Modify:
  - `web/src/utils/assistantTranscript.ts`
  - `web/src/components/assistant/ApprovalCard.tsx`
  - `web/src/components/assistant/AssistantMessageList.tsx`
  - `web/src/i18n/*.json` (all 9)
- Test: `web/src/utils/assistantTranscript.test.ts`

**Interfaces:**
- Consumes: Task 5's `assistantTypes.ts` fields.
- Produces:
  - `TranscriptItem` gains `auto?: boolean`, `reason?: string`,
    `reasonParams?: Record<string, string>` and `run?: AssistantRunRef`.
  - An approval item with `auto` is never `pending`. Its outcome is taken from its decision while
    `approval_resolved` has not arrived: allowed when `reason` is empty, otherwise denied.

Rendering:
- An `auto` approval renders the resolved line with:
  - `assistant.autoApproval.allowed` ("Approved by the move's rules"), or
  - `assistant.autoApproval.refused` ("Refused: {{reason}}"), where `{{reason}}` is
    `t('assistant.autoApproval.reasons.' + reason, params)`.

  It never renders buttons.
- A user message with `run` shows a badge (`assistant.run.badge`: "Run by moving {{from}} →
  {{to}}", with the display names) beside the skill badge.

Reason strings:

| Key | String |
|---|---|
| `fields` | "an unattended run may not change {{fields}}" |
| `unknown_field` | "{{field}} is not on the run's list" |
| `comment_edit` | "an unattended run may not edit existing comments" |
| `tool` | "an unattended run may not use {{tool}}" |
| `input` | "the call was too large to check" |

Also add `errors.assistant_run_timed_out`, `errors.assistant_run_interrupted`,
`errors.assistant_run_turn_failed` ("The assistant run failed ({{code}})") and
`errors.assistant_run_start_failed`. The activity timeline's `reasonText` resolves them.

- [ ] **Step 1: Write the failing tests** in `assistantTranscript.test.ts`:
  - a stored approval message with `{auto: true, reason: "fields", reason_params: {fields: "status"}, outcome: ""}`
    gives an item with `pending === false`, `auto === true` and `outcome === 'denied'`;
  - a live `approval_requested` event with `auto: true` and no reason gives `pending === false`
    and `outcome === 'allowed'`;
  - a user message with `run` carries it onto the item;
  - an approval without `auto` still gives `pending === true`.
- [ ] **Step 2: Run the tests and confirm they fail.** Command:
  `loom job run -d "web vitest" --mem 3 -- nix develop -c sh -c 'cd web && npx vitest run src/utils/assistantTranscript.test.ts'`.
  Expected: FAIL.
- [ ] **Step 3: Implement** the transcript fields, the card, the badge and the locale keys.
- [ ] **Step 4: Run the web checks.** Command:
  `loom job run -d "web checks" --mem 3 -- nix develop -c sh -c 'cd web && npm run lint && npm run typecheck && npx vitest run'`.
  Expected: PASS.
- [ ] **Step 5: Commit.** `git commit -m "[ADEVT-774] Assistant chat shows a run's badge and auto-decided approvals"`

---

### Task 12: End to end

**Files:**
- Modify:
  - `test/e2e/stubs/assistant/server.mjs`
  - `test/e2e/playwright.config.ts`
- Create: `test/e2e/tests/admin/assistant-runs.spec.ts`

**Interfaces:**
- Consumes: everything above. Use the helpers in `test/e2e/lib/assistant.ts` (`createAssistantAdmin`,
  `setAssistantEnabled`, `stubTurns`, `resetStub`) and `test/e2e/lib/api.ts`:
  - `createWorkflow`, `getWorkflow`, `setProjectDefaultWorkflow`;
  - `createTransitionAction`, `createAssistantSkill`, `deleteAssistantSkill`;
  - the item and comment helpers.
- Produces:
  - **The stub's `stub-run` script.** It plays when the turn text's skill block is
    `<skill name="stub-run" …>`, and gets the item from the preamble (`ITEM_PAGE`). It asks
    approval for, in order:
    1. `update_items {updates:[{items:[item], priority:"high"}]}`;
    2. `update_items {updates:[{items:[item], status:"done"}]}`;
    3. `add_comments {edits:[{item, comment_id:"00000000-0000-0000-0000-000000000000", body:"x"}]}`;
    4. `add_comments {comments:[{item, body:"Stub run hand-off."}]}`.

    It applies each allowed call through Weaver's API with the conversation's key, then replies
    "Run done."
  - **The stub's `stub-run-fail` script.** It emits `error {code:"turn_failed"}`, then `turn_done`.
  - **A Playwright project** `admin-assistant-runs` with `testMatch: /assistant-runs/` and
    `dependencies: ['admin-assistant']`. Add it to the `admin` project's `testIgnore`. Every
    project that lists `admin-assistant` in its dependencies also lists `admin-assistant-runs`.

Spec `assistant-runs.spec.ts`:
- **Setup.** Each test gets `test.setTimeout(120_000)`.
  - Create an admin of its own with `createAssistantAdmin` and turn the assistant on.
  - Create global skills `stub-run` and `stub-run-fail`.
  - Create a system workflow with statuses `backlog` ("Backlog", todo) and `open` ("Triaged",
    todo), and transitions both ways.
  - Make a project with that workflow as its default.
  - Create an item assigned to the spec's admin, in `backlog`.
- **Test "moving an item runs the skill and only allowed changes land":**
  1. Add a `run_assistant_skill` action with `skill_name: "stub-run"` on backlog→open.
  2. As the spec's admin, move the item to Triaged on the item page, through the status control.
  3. `expect.poll` `stubTurns` for a turn whose text contains `<skill name="stub-run"` and whose
     `key_email` is the admin's.
  4. `expect.poll` the item through the API until its priority is `high`. Its status stays `open`,
     and its comments include "Stub run hand-off.".
  5. Open the item's assistant view (✦). The chat shows the badge "Run by moving Backlog →
     Triaged", and resolved lines reading:
     - "Approved by the move's rules" twice (the priority and the new comment);
     - "Refused: an unattended run may not change status";
     - "Refused: an unattended run may not edit existing comments".

     None of them has a button.
- **Test "a failing run leaves a note":**
  1. The action uses `stub-run-fail`.
  2. After the move, `expect.poll` the item's comments for one starting ``**`/stub-run-fail` failed.**``
     and containing `it failed: the assistant reported an error (turn_failed).`
  3. The Activity tab shows a failed-action entry for Backlog → Triaged.
- **Teardown.** Delete the skills, the action and the project, and turn the assistant off in
  `afterAll`, as `assistant-agentic-workflow.spec.ts` does.

- [ ] **Step 1: Write the spec and the stub scripts.**
- [ ] **Step 2: Run the spec alone in the Docker stack.** Follow
  `docs/claude/e2e-one-spec-docker.md`, through
  `loom job run -d "e2e assistant runs" --lock weaver-e2e --mem 4 -- …`. Expected: PASS.
  - If uploads or Postgres answer 500, check the `/tb` disk (it runs near full) before debugging.
- [ ] **Step 3: Run the neighbouring admin specs.** Run `transition-actions*.spec.ts`,
  `transition-actions-trigger.spec.ts`, `assistant.spec.ts` and
  `assistant-agentic-workflow.spec.ts` the same way, to catch type-select and stub regressions.
  Expected: PASS.
- [ ] **Step 4: Commit.** `git commit -m "[ADEVT-774] E2E: transition action runs an assistant skill unattended"`

---

### Task 13: Docs and repository rules

**Files:**
- Modify:
  - `docs/ARCHITECTURE.md`: the sections "Transition actions" and "AI assistant".
  - `api/CLAUDE.md`
  - `mcp/CLAUDE.md`: the `toolset.json` rule's **Enforced** list.

**Interfaces:**
- Consumes: the names from Tasks 1 to 8.

Content:
- **ARCHITECTURE.md:**
  - the type and its CHECK arm;
  - `assistant_runs` and its states;
  - `AssistantRunService`: the cap, the pass, the start checks, timeouts and recovery;
  - the run turn: a fresh process, the run mark, the turn-end hook, and the process stopped
    afterwards;
  - `DecideUnattended` and the panel's refusal of a run's approvals;
  - the failure comment and event;
  - the two variables.
- **api/CLAUDE.md:**
  - Add `skill_name` and the skill type to the existing "Change `model.TransitionActionPlaceholders`…"
    rule.
  - Add a rule: "**Classify every new `update_items` or `create_items` field and every new
    assistant-set write or delete tool in `DecideUnattended` (`api/internal/assistant/unattended.go`).**
    A run refuses anything unclassified, so an unclassified field silently stops triage using it.
    **Enforced** by `TestDecideUnattended_ClassifiesEveryAssistantWriteTool`,
    `TestDecideUnattended_ClassifiesEveryUpdateItemsField` and
    `TestDecideUnattended_ClassifiesEveryCreateItemsField`."
  - Check the budget first with
    `nix develop -c sh -c 'cd tools && go run ./claudemd -root .. -v'`. If `api/CLAUDE.md` lacks
    headroom, shorten the new rule's context into a `docs/claude/` guide, linked from the rule and
    from `docs/claude/INDEX.md`.
- **mcp/CLAUDE.md:** add the three tests to the `toolset.json` rule's **Enforced** list.

- [ ] **Step 1: Write the docs.**
- [ ] **Step 2: Run the docs lint.** Command:
  `loom job run -d "lint docs" --mem 3 -- nix develop -c make lint-docs`. Expected: PASS.
- [ ] **Step 3: Commit.** `git commit -m "[ADEVT-774] Docs: assistant skill transition action"`

---

### Final verification

- [ ] **Run the full unit suite.**
  `loom job run -d "make test" --mem 4 -- nix develop -c sh -c 'GOFLAGS=-p=2 make test'`.
  Expected: PASS.
- [ ] **Run the full E2E suite.**
  `loom job run -d "make test-e2e" --lock weaver-e2e --mem 4 -- nix develop -c make test-e2e`.
  Expected: PASS.
- [ ] **Hand off.** Comment on ADEVT-774 with a summary and the branch
  (`aidanb/adevt-774-transition-action-t`).
