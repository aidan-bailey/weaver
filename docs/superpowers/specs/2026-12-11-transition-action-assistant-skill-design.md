---
status: draft
item: ADEVT-774
---

# Transition action that runs an assistant skill unattended

## Why

ADEVT-744 moves Triage from a loom session to the Weaver assistant (its decision 12), and Triage
must stay automatic: every move into Triaged runs `/triage` with nobody watching. Today the
assistant runs only while someone is in the chat. The runner stops a process after 15 idle
minutes, an unanswered approval is denied after 10 minutes, and "Approve for this chat" lives in
one process's memory. Transition actions can only start, prompt or end loom sessions.

This item adds the mechanism: a transition action that runs a named assistant skill, as the mover,
in the mover's assistant chat on the item, applying a fixed list of changes without asking. The
`/triage` skill itself and ADEVT's action on Dev Workflow are ADEVT-750.

## Goals

- A fourth transition action type, `run_assistant_skill`, that names a skill and, optionally,
  extra text sent after it.
- A move across its transition queues a run. The run sends `/<skill> <text>` into the mover's
  assistant chat on the item, starting a process with no panel open, and the turn's transcript is
  stored there as any chat's is. The mover can open the chat afterwards, read it and carry on.
- The run's approval requests are answered at once by a fixed rule (below). A refused call is
  refused with its reason, which the model reads and the chat shows.
- Runs wait in a queue. At most `ASSISTANT_RUN_CONCURRENCY` (default 2) run at once, across all
  users, so moving many items starts no more than that.
- A run that fails leaves an internal comment on the item and a `transition_action_failed` entry
  in its activity timeline.
- The mover must be a system admin.

## Non-goals

- The `/triage` skill, Dev Workflow, and ADEVT's action configuration (ADEVT-749, ADEVT-750).
- A view of the queue. A queued run is seen only through the activity entry its move leaves.
- Teaching the seeded `/agentic-workflow` skill the new type. `get_workflows` already lists every
  type's rules from the server, so the assistant can draft one. Updating the seeded body needs a
  guarded migration like `000086_mcp_tool_set_switch`, which can follow separately.
- Unattended runs of anything but a skill, and runs triggered by anything but a person's move.

## Anti-goals

- A run must never change an item's status, assignee or due date, delete anything, edit an
  existing comment, or change project or workflow settings. That holds whatever the skill says,
  whatever the model tries, and whatever the mover approved earlier in the same chat.
- A refused call must never vanish. The model is told why, and the chat records it.
- Moving many items must never start more than the cap.
- Runs must never take the mover's interactive chats away. A run waits rather than stopping a busy
  chat.

## Constraints

- The trigger engine runs inside the `PATCH` that moved the item, within a 100 s budget for all of
  the move's actions (`api/internal/service/transition_trigger.go`). A run takes minutes, so the
  action only queues it.
- The trigger runs a move's actions only when the mover is the item's assignee, once for the whole
  move (`transition_trigger.go`, `reasonTransitionNotAssignee`). This stays as it is for the new
  type.
- The code that stores a chat's transcript (the consumer started by `startConsumer`,
  `api/internal/service/assistant.go`) runs in the API, and so must the code that starts runs.
- The assistant is for system admins only (`AssistantService.gate`), and a user has at most 4 live
  chats (`assistantMaxChatsPerUser`).
- `claude` runs with Claude Code's built-in tools off (`--tools ""`,
  `api/internal/assistant/runner/args.go`). The only calls that can need approval are Weaver MCP
  tools outside `assistant.ReadOnlyTools`, and Context7 tools other than its two lookups.
- An `approval_requested` event leaves out tool input over 128 KiB (`approvalInputMaxBytes`).
- Repository rules that apply here, from `api/CLAUDE.md`:
  - Change `allowedSessionPolicies` together with `mcp/workflow_actions.go` and
    `web/src/utils/transitionActions.ts`.
  - Change `assistant.Event` together with `web/src/api/assistantTypes.ts` and
    `test/e2e/stubs/assistant/server.mjs`.
  - Error keys go in every locale.
  - Breaking API changes are deprecated, never made. Everything here is additive.

## Approaches

- **A. The rule runs in the API (chosen by Aidan).** Runs wait in a database table, and a
  dispatcher in the API process starts them up to the cap. Each run's tool calls raise approval
  cards as today. The API's consumer recognises a card from a run's turn and answers it straight
  away from the rule. The chat shows every call the run made, each marked as approved or refused
  automatically. The E2E stub runner can raise those cards, so an end-to-end test exercises the
  real rule. Cost: a call whose input is over 128 KiB reaches the API without its input. The rule
  cannot inspect it, so it refuses it.
- **B. The rule runs in the runner.** Each turn would carry the rule to the assistant container,
  which would decide each call without raising a card. This sees every call's full input and keeps
  deciding through an API restart. But it changes the runner's contract. The E2E stub stands in
  for the runner, so an end-to-end test would check only the stub's copy of the rule. And calls
  approved silently leave no trace in the chat without new event types.
- **C. The queue runs in the worker.** Ruled out: the transcript is stored by the API's consumer,
  so the worker would need a second copy of that and both would write messages.

## Design

### 1. The action

- `action_type` `run_assistant_skill` takes a new session policy, `item_chat` ("runs in the
  mover's assistant chat on the item"). The form hides the policy, and the API serves it in the
  options like every other pair.
- New nullable column `workflow_transition_actions.skill_name`: a shared skill's name, without
  the slash. It must match the skill name rule (`assistantSkillNamePattern`, `^[a-z0-9][a-z0-9-]{0,63}$`).
- Personal skills (`/me:name`) are refused. The action is workflow-wide, so it must never depend
  on whose personal skills exist.
- Whether the skill exists is checked when the action runs, not when it is saved. A
  system-workflow action has no namespace or project to resolve project and namespace skills
  against.
- `prompt` is optional for this type. It is extra text sent after the command, and it uses the
  existing template grammar, with placeholders rendered inline. The rendered message
  (`/<skill_name> <prompt>`) must fit `assistantMaxText` (16 KiB).
- `context_fields` must be empty: the item chat's own preamble already describes the item.
- `post_output_as_comment` must be false: the skill posts its own hand-off.
- Every other type must have `skill_name` NULL.
- Migrations `000092` and `000093` (built as `000090` and `000091`, renumbered when ADEVT-746 and
  ADEVT-747 took those numbers on `main`):
  - `000092` adds the column and recreates the `action_type` and `session_policy` CHECKs and the
    `workflow_transition_actions_type_policy` pairing CHECK with the new pair and the rules above;
  - `000093` creates `assistant_runs` (section 3).
  - Its down migration deletes the new type's actions first.
  - The two inline CHECKs are unnamed; the builder reads their generated names from a scratch
    database (`scripts/pg-scratch.sh`).
- `TransitionActionService` (`api/internal/service/transition_action.go`):
  - `allowedSessionPolicies`, `transitionActionTypeOrder`, `defaultSessionPolicy` and
    `promptRequired` gain the type;
  - `normalizeAndValidate` enforces the rules above with keyed errors:
    - `transition_action_skill_required`;
    - `transition_action_skill_invalid`;
    - and, for `context_fields` and `post_output_as_comment` on this type, either a new key or
      `transition_action_policy_mismatch`, the builder's call.
- `TransitionActionTypeRule` gains whatever the clients need to show the type's fields (for
  example `skill_required: true`), so they stop assuming every type has a session to describe.

### 2. Moving an item

- `TransitionTriggerService.Run` keeps its order, budget and stop-at-first-failure. For a
  `run_assistant_skill` action it:
  - skips `RenderTransitionPrompt`'s loom framing, renders the prompt's placeholders inline with
    the same template code, and prefixes `/<skill_name>`;
  - calls a new dependency, `AssistantRuns.Enqueue(ctx, info, move, action, message)`, instead of
    `ApplyTransitionAction`;
  - never calls `RecordRun` (no output comment);
  - records `transition_action_run` with `outcome` `queued` or `already_queued` and `run_id`.
- `canStartSession` is false for the type.
- `Enqueue` checks, failing with a keyed error that becomes the move's warning reason:
  - the assistant is available (`assistant_unavailable`);
  - the mover is a system admin (new key `transition_action_needs_admin`);
  - the skill resolves for the mover in the item's namespace and project, through
    `AssistantSkills.Find` (`assistant_skill_unknown`);
  - the message fits 16 KiB (`transition_action_prompt_too_large`).
- It then inserts a `queued` row. If the same action already has a queued run for the item, it
  inserts nothing and answers `already_queued`. A run already running does not count, so a move
  back while one runs queues another behind it.
- It wakes the dispatcher.
- The trigger is built before the assistant service in `api/cmd/server/main.go`, so the runs
  dependency is set afterwards, through a setter, as `SetAgentSessions` is. Without the assistant
  configured, `Enqueue` answers `assistant_unavailable`.

### 3. The queue

`assistant_runs`:

| Column | Notes |
|---|---|
| `id` | UUIDv7 |
| `action_id` | FK to the action, `ON DELETE SET NULL` |
| `work_item_id` | FK, `ON DELETE CASCADE` |
| `user_id` | the mover, FK, `ON DELETE CASCADE` |
| `conversation_id` | FK to `assistant_conversations`, `ON DELETE SET NULL`; set when the run starts |
| `workflow_id` | FK, `ON DELETE SET NULL`; for the statuses' display names |
| `from_status`, `to_status` | |
| `message` | the rendered text |
| `state` | `queued`, `running`, `done`, `failed` or `cancelled` |
| `reason` | an error key, for `failed` and `cancelled` |
| `refused` | JSONB list of the calls the rule refused: tool and reason |
| `created_at`, `started_at`, `finished_at`, `updated_at` | |

- A unique partial index on `(work_item_id, action_id) WHERE state = 'queued'` holds the dedupe.
- Partial indexes on the queued rows by `created_at`, and on the running rows, serve the
  dispatcher.
- A new `AssistantRunService` in `api/internal/service` owns the queue. Its dispatcher is a
  goroutine the API starts at boot. It runs a pass every 10 s, and at once when woken by an
  enqueue or a run's end.
- Each pass first ends overdue runs (section 6). It then starts queued runs, oldest first, while
  fewer than `ASSISTANT_RUN_CONCURRENCY` are `running`.
- Before starting a run, the dispatcher checks it:
  - the mover is gone, deactivated or no longer an admin → `failed`
    (`transition_action_needs_admin`);
  - the item is deleted → `cancelled`;
  - the item is no longer in `to_status` (moved on before its run started) → `cancelled`, with
    no note;
  - the assistant is unavailable (setting off) → `failed` (`assistant_unavailable`);
  - the skill no longer resolves → `failed` (`assistant_skill_unknown`);
  - the mover's chat on the item has a turn in flight, or another of its runs is running → stays
    queued, and the pass tries the next one;
  - the runner is unreachable, or the mover's live-chat cap can't be made room for
    (`assistant_too_many_chats`) → stays queued, to be retried on a later pass.
- A queued run has no age limit. A wait behind a runner outage, a signed-out Claude or a busy chat
  ends when the run can start, and the item is still in the status that asked for it. An age
  limit would also fail runs that are simply waiting their turn: at a cap of 2 and a few minutes
  a run, the end of a 30-item move waits over an hour. Switching the assistant off fails queued
  runs at their turn (`assistant_unavailable`), with the usual note.
- Only one API instance runs, as the assistant's in-memory state already assumes. The claim still
  uses `FOR UPDATE SKIP LOCKED`, so a second instance could never start a run twice.

### 4. Running a run

- `AssistantService` gains an internal entry point for a run, alongside `Send`. It shares Send's
  body and builds the mover's `AuthInfo` from their user row. It:
  1. ensures the mover's item conversation (`EnsureItemConversation`, which reopens a closed one,
     so the chat shows in the dock's list);
  2. under the conversation lock, claims the turn exactly as `Send` does (`turnInFlight`), and
     answers "busy" if it can't, which leaves the run queued;
  3. stops the conversation's process if one is live. The run always starts a fresh process, so an
     earlier "Approve for this chat" never carries over. The next turn resumes the stored Claude
     session, so the chat's history is kept;
  4. marks the conversation's state as belonging to the run (run ID and turn generation) before
     `SendTurn`, so the first approval is caught;
  5. sends the turn like any other: the skill block, the item's preamble, the system prompt, the
     model settings, a minted key and the live-chat cap;
  6. stores the user message with a `run` object beside `text` and `skill`: run ID, action ID, and
     the from and to statuses with their display names.
- The run row turns `running` with `conversation_id` and `started_at` once `SendTurn` is accepted.
- A turn the run cannot start for a reason other than "busy", the cap or an unreachable runner
  fails the run.
- When the run's turn ends (`turn_done`, or a crash closed by `processGone`), the consumer tells
  `AssistantRunService`, which:
  - marks the row `done`, or `failed` if an `error` event came during the turn (its code is the
    reason);
  - stops the process and revokes its key, which frees the runner and the mover's cap. The
    transcript and the Claude session stay, so the mover's next message resumes it;
  - wakes the dispatcher.
- Every state change from `running` is conditional (`WHERE state = 'running'`), so a timeout and a
  late `turn_done` can't both end a run.

### 5. The approval rule

- `handle` (`api/internal/service/assistant.go`) treats an `approval_requested` event in a run's
  turn specially:
  - it decides it with a pure function, `assistant.UnattendedDecision(tool, input)`, in
    `api/internal/assistant` beside `ReadOnlyTools`;
  - it stores the approval message with `auto: true`, and with the refusal's `reason` and params;
  - it publishes the event with the decision;
  - outside the view lock, it calls `runner.Answer`.
- `assistant.ApprovalAnswer` gains `Message`, which the runner uses as the deny message when set,
  so the model reads the reason.
- The panel's answer route builds its own `ApprovalAnswer` and never sets `Message`.
- **The panel cannot answer a run's approval.** `AssistantService.Answer` refuses, with
  `assistant_approval_gone`, any approval while the conversation's state marks a run's turn in
  flight. A click in the window before the rule's answer lands, "Approve for this chat" above
  all, would otherwise put the run's process into approve-all mode. `RequestApproval` would then
  allow every later call without raising a card. A handler test sends that request.
- `assistant.Event` gains `Auto` and `Reason`, set only by the API, never by the runner, so a panel
  that is watching draws the decided card instead of buttons. `web/src/api/assistantTypes.ts`
  changes with it.
- A refused call is added to the run row's `refused` list.
- One refusal never reaches the API: the runner denies, without raising a card, a call whose input
  is over 128 KiB and that names more than one target (`approvalTooLargeMessage`,
  `Manager.RequestApproval`). The model reads that message, and the chat shows the call as a
  failed tool call. That row is its record, and the `refused` list holds only the rule's
  refusals. The runner is unchanged.

The rule works on short tool names, and on field allowlists, never denylists, so a field added to
a tool later is refused until it is classified:

| Tool | Decision |
|---|---|
| `update_items` | Allowed when no update names `status`, `assignee` or `due_date` and every field is known: `items`, `title`, `type`, `priority`, `description`, `labels`, `add_labels`, `remove_labels`, `milestone`, `queue`, `estimate_minutes`, `parent`, `add_repositories`, `remove_repositories`, `sub_item_order`, `inbox`, `inbox_position` |
| `create_items` | Allowed when no item names `status`, `assignee` or `due_date` and every field is known: `project`, `title`, `type`, `priority`, `description`, `labels`, `milestone`, `queue`, `parent`, `repositories`, `relations`, `ref` |
| `split_item` | Allowed |
| `relate_items` | Allowed, both `add` and `remove` |
| `add_comments` | Allowed when `edits` is absent or empty |
| `log_time`, `update_project`, `save_transition_actions`, `delete`, any other tool | Refused |
| A call whose input is missing or not a JSON object | Refused (`too large to check`) |

- Refusal reasons are keys with params, translated by the panel:
  - forbidden fields, naming them;
  - an unknown field, naming it;
  - comment edits;
  - a tool runs never use, naming it;
  - input too large to check.
- The deny message sent to the model is English. It names the rule and tells the model to leave
  the change to a person and say so in its hand-off.
- Tests pin the classification against the MCP server:
  - every write or delete tool of the `assistant` set in `mcp/toolset.json` has a row;
  - every property of `update_items`' and `create_items`' input schemas is classified.
  - The second test reads `mcp/tool_update_items.go` and `mcp/tool_create_items.go`, as
    `toolset_test.go` reads `mcp/toolset.json`, so a new field fails a test instead of being
    silently refused.
- `api/CLAUDE.md` gains a rule saying so.

### 6. Failures

- These end a run as `failed`:
  - a refusal by the dispatcher's checks (section 3);
  - an `error` event during the turn (`claude_crashed`, `usage_limit`, `not_signed_in`,
    `mcp_unavailable`, `turn_failed`);
  - a send the runner refuses;
  - a run still running after `ASSISTANT_RUN_TIMEOUT` (default 30 minutes): its row is marked
    `failed` (`assistant_run_timed_out`) first, then its process is stopped;
  - a run left running by an API restart (below), `assistant_run_interrupted`.
- A failed run leaves two things:
  - an **internal comment** by the mover, the author the run's own comments carry. It says which
    skill the move to which status ran, that it failed, the reason in a sentence, and to open the
    item's assistant chat to see how far it got. It is English, as the loom output's failure note
    is (`failureNoteBody`);
  - a **`transition_action_failed` item event** with the same metadata the trigger writes (from,
    to, action) and the reason, which the activity timeline already renders.
- A `cancelled` run leaves neither: the item was moved on or deleted.
- **Restart.** At API boot, before `ResumeConsumers` starts consumers, `AssistantRunService` loads
  the `running` rows:
  - a run whose conversation the runner still lists in its current epoch, with a turn in flight,
    has its run marking put back on the conversation's state, so the resumed consumer goes on
    answering its approvals;
  - any other running row fails with `assistant_run_interrupted`.

### 7. Configuration

- `ASSISTANT_RUN_CONCURRENCY` (default 2, at least 1) and `ASSISTANT_RUN_TIMEOUT` (default 30m)
  are read by `config.LoadAssistant` in the API.
- They are listed in `.env.template` and the docs, beside the other `ASSISTANT_*` variables.

### 8. Clients

- **Admin actions page**:
  - `web/src/api/transitionActionTypes.ts` and `web/src/utils/transitionActions.ts` gain the type,
    the policy and `skill_name`;
  - `TransitionActionFormModal` shows a skill name field and an optional "extra text" prompt for
    the type, and hides the policy, context fields and post-output toggle;
  - `TransitionActionRow` shows `/<skill_name>` in place of the policy badge;
  - the i18n keys for the type, the field, its help and the new error keys go in every locale;
  - `test/e2e/lib/api.ts`'s `TransitionAction` type widens.
- **Assistant chat**:
  - a user message with `run` shows a badge, "Run by moving From → To", beside the skill badge;
  - an approval with `auto` shows its outcome as "Approved by the move's rules" or "Refused: …"
    with the translated reason, never buttons, whether stored or live.
- **Activity and warnings**: the new reason keys translate through `reasonText`.
- **MCP**:
  - the hard-coded type list in `save_transition_actions`' description and schema
    (`mcp/tool_save_transition_actions.go`) names the new type and `skill_name`;
  - `actionBody` and `formatTransitionAction` (`mcp/workflow_actions.go`) carry and print
    `skill_name`;
  - `get_workflows` lists the type's rules from the server unchanged;
  - the assistant's `TransitionActionApproval` card shows the type and skill.

### 9. Tests

- **Go, unit:**
  - `UnattendedDecision`, table-driven over every row above, plus the two cross-module checks;
  - the action validation's new pairs;
  - the trigger's new branch: enqueue, warning reasons, events, no `RecordRun`, the start floor
    untouched.
- **Go, service:**
  - `AssistantRunService` with mocks:
    - the cap;
    - oldest first;
    - skipping a busy chat without blocking later runs;
    - each start check's outcome;
    - finish on `turn_done` and on an error;
    - the timeout's conditional update;
    - the failure comment and event;
    - restart reattach and interrupt;
  - `AssistantService`'s run path:
    - fresh process;
    - the run marking set before `SendTurn`;
    - an approval in the run's turn answered with the rule's decision and stored with `auto`;
    - an approval in a later turn left to the user.
- **Go, handler:** a `PATCH` move by a non-admin assignee answers the `transition_action_needs_admin`
  warning; a move by an admin answers no warning and leaves a queued run.
- **E2E** (`test/e2e/tests/admin/`, its own admin through `createAssistantAdmin`):
  - the stub runner gains a script, played when the turn's skill block is named `stub-run`. It asks
    approval for:
    - an `update_items` that changes priority;
    - one that changes status;
    - an `add_comments` edit.
  - It applies each call allowed, with the conversation's key, then adds a hand-off comment and
    replies. A skill named `stub-run-fail` ends its turn with `turn_failed`.
  - The spec configures the action through the API, moves an assigned item through the UI, and
    waits for the stub to see the turn. It then checks:
    - the priority changed, the status didn't and the hand-off comment is there;
    - the item's chat shows the run badge and three auto-decided cards (one approved, two
      refused);
    - the failing skill leaves the failure comment and activity entry.

### 10. Docs

- `docs/ARCHITECTURE.md`: "Transition actions" and "AI assistant" describe the type, the queue,
  the rule, the failure notes and the two variables.
- `api/CLAUDE.md`:
  - the rule naming the lists to change together gains the new rule and `skill_name`;
  - a new rule says to classify every new `update_items` and `create_items` field in
    `UnattendedDecision`.

## Decided by Aidan

- Approach A: the rule is applied in the API.
- The approval rule's boundary:
  - every `update_items` field except status, assignee and due date (title, milestone, queue,
    estimate, parent, sub-item order and inbox included);
  - creates, splits and relations (adding and removing);
  - new comments, but not edits to existing ones;
  - never deletes or project and workflow settings.

## My calls (correct any)

- The mover must be a system admin, checked when the run is queued and again when it starts.
- The cap is an environment variable, default 2. The run timeout is 30 minutes.
- Each run starts a fresh process and stops it after its turn.
- A run waits for the chat to be free rather than stopping a busy chat.
- A queued run is cancelled, silently, if the item has left the target status before it starts.
  One queued run per item and action; a move back during a run queues one more.
- A failure leaves an internal comment by the mover and an activity entry. A refused call is
  recorded in the chat and on the run row, and the model is told so it can mention it in its
  hand-off; a refusal is not a failure.
- `create_items` is allowed for top-level items too, under the same three-field rule.
- Unknown fields and tools are refused, and tests force each new one to be classified.
- The skill is named by a column, not by a slash command in the prompt, and only shared skills
  qualify.
- The panel can't answer a run's approval cards, including "Approve for this chat".
- Queued runs have no age limit.
- The runner's own refusal of an oversized multi-target call is recorded as a failed tool call in
  the chat, not in the run's `refused` list.

## Left to the builder

- The names of the internal entry point, the run marking's fields and the finish callback, and
  whether the dispatcher learns of a turn's end by callback or by reading the state on each pass,
  as long as a finished run is closed within seconds and the restart path holds.
- The exact English of the failure comment and deny messages, and of the new i18n strings.
- Whether the context-field and post-output errors for the new type get their own keys.
