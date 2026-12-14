# The assistant creates, edits and deletes workflows — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Give the assistant a `save_workflow` MCP tool that creates and edits system workflows, plus a `workflow` kind for `delete`. A call that drops transition actions must name them, is checked against Weaver after approval, always asks, and gets an approval card that names them.

**Architecture:** The MCP tool takes changes (add/change/remove statuses and transitions), reads the current workflow, rebuilds the full lists and sends the existing `POST`/`PATCH /api/v1/admin/workflows` routes. It refuses, before writing, a call whose `drops_actions_on` differs from the transitions with actions that the change removes. The runner keeps asking for such a call after "Approve for this chat", and the web card renders from the call's input alone. The API's PATCH gains Create's category and to-do-first checks.

**Tech Stack:** Go (`api/` module; `mcp/` module on `mark3labs/mcp-go`), React + TypeScript + i18next (`web/`), Vitest, Playwright with the Node assistant runner stub.

**Spec:** `docs/superpowers/specs/2026-12-14-assistant-workflow-editing-design.md`

## Global Constraints

- Prefix every commit message with `[ADEVT-1055]`. **Never add a `Co-Authored-By` trailer**: the repo forbids it, and the commit hook that rejects it isn't installed in loom worktrees.
- Edit only under `/tb/Source/Personal/weaver/.loom/worktrees/aidanb/adevt-1055-let-the-assistant_18f11b1b9f3075b4`. Stage by path (`git add <paths>`), never `git add -A`, `git add .` or `git commit -a`.
- Run Go and Node only through `nix develop -c …` (mise isn't installed on this machine), and every build or test through loom's queue in the foreground: `loom job run -d "<what>" --mem 3 -- nix develop -c sh -c '<cmd>'`. Use `--mem 4` with `GOFLAGS=-p=2` for `make test`, and `--lock weaver-e2e --mem 4` for `make test-e2e`.
- Tool name `save_workflow`, kind `write`, sets `full` and `assistant` (not `agent`, not `reader`).
- Status categories: `todo`, `in_progress`, `done`, `cancelled`. Status name rule (the editor's, `web/src/utils/workflowStatusDraft.ts`): `^[a-z][a-z0-9_]*$`, at most 50 characters.
- The API limits a workflow to 50 statuses and 500 transitions. `maxTargets` (`mcp/batch.go`) is 200 and bounds `statuses` plus `transitions` in one call.
- Every new UI string goes in `web/src/i18n/en.json` (flat dotted keys) and all 8 other locale files, translated.
- An approval card renders from the tool input alone and sends no request. An input of the wrong shape makes its parser return `null` (`web/CLAUDE.md`).
- The 403 refusal goes through `needsSystemAdmin` (`mcp/tool_save_transition_actions.go`), so it reads "this needs a system admin (the workflow routes are admin-only): …".

## Review Focus

1. **A status renamed by its `name` rather than its display name.** The model may send `{name: "review"}` meaning the existing `in_review`. The tool adds a new status, and the old one stays. The report must say "added status review", so the model sees what happened. Pinned by `TestSaveWorkflow_EditReportsWhatItAddedAndRemoved` (Task 4).
2. **Transitions in `drops_actions_on` named by display name, or with `→`.** `"In Progress → Done"` must match `in_progress -> done`. Pinned by `TestSaveWorkflow_DropsListMatchesDisplayNamesAndArrows` (Task 4).
3. **A removed status whose transitions carry actions, with only the status listed.** The transitions removed implicitly must be in the drop check. Pinned by `TestSaveWorkflow_RemovedStatusTakesItsActionedTransitions` (Task 4).
4. **A model-written approval input of the wrong shape** (a `position` as a string, a `statuses` element as a string). The card falls back to the summary line and never throws. Pinned by the malformed cases in `web/src/utils/workflowApproval.test.ts` (Task 6).
5. **An edit that leaves no to-do status first.** Moving a to-do status away from position 0, or removing the only one, must be refused before the PATCH, and the API must refuse it too. Pinned by `TestSaveWorkflow_EditRefusesNoTodoFirst` (Task 4) and `TestWorkflowHandler_Update_RefusesNonTodoFirstStatus` (Task 1).

---

### Task 1: The API's PATCH makes Create's status checks

**Files:**
- Modify: `api/internal/service/workflow.go` (`Create`, lines ~102-133; `Update`, lines ~208-216)
- Test: `api/internal/handler/workflow_test.go`

**Interfaces:**
- Produces: `func validateStatusList(statuses []model.WorkflowStatus) error` (unexported, in `service`). It returns an `ErrValidation`-wrapped error for an invalid category (`invalid status category %q`) or for no `todo`-category status at position 0 (`workflow must have a todo-category status at position 0`). Both messages stay verbatim from Create.

- [ ] **Step 1: Write the failing handler tests** in `api/internal/handler/workflow_test.go`, modelled on `TestWorkflowHandler_Update` (chi router, `PATCH /api/v1/admin/workflows/{workflowId}`):
  - `TestWorkflowHandler_Update_RefusesInvalidCategory`: create a workflow with `open` (todo, 0). PATCH `{"statuses":[{"name":"open","display_name":"Open","category":"todo","position":0},{"name":"x","display_name":"X","category":"bogus","position":1}],"transitions":[]}` → `400`, and the body contains `invalid status category`.
  - `TestWorkflowHandler_Update_RefusesNonTodoFirstStatus`: PATCH statuses `[{"name":"done","display_name":"Done","category":"done","position":0},{"name":"open","display_name":"Open","category":"todo","position":1}]` → `400`, and the body contains `todo-category status at position 0`.
  - `TestWorkflowHandler_Update_ReplacesValidStatuses`: PATCH two valid statuses (todo at 0) and one transition between them → `200`, and the response's `statuses` has 2 entries and `transitions` 1.
- [ ] **Step 2: Run them and see the first two fail** (with 200):
  `loom job run -d "ADEVT-1055 T1 red" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/handler/ -run "TestWorkflowHandler_Update" -count=1'`
- [ ] **Step 3: Implement `validateStatusList`.** Move Create's category loop and to-do check into it, call it from Create (in the same place) and from Update inside `if input.Statuses != nil`, after the count checks.
- [ ] **Step 4: Run the handler and service tests; all pass:**
  `loom job run -d "ADEVT-1055 T1 green" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/handler/ ./internal/service/ -run "Workflow" -count=1'`
- [ ] **Step 5: Commit** `[ADEVT-1055] API: a workflow PATCH checks status categories and a to-do status first`.

---

### Task 2: Free tool-definition headroom

**Files:**
- Modify: the descriptions in `mcp/tool_update_items.go`, `mcp/tool_update_project.go`, `mcp/tool_save_transition_actions.go`, `mcp/tool_create_items.go`, `mcp/tool_delete.go` (the five largest definitions, 1.3–2.1 KB each)

**Interfaces:**
- Produces: the full set's definitions at least 1,000 bytes below 26,414. Record the new total in the commit message.

- [ ] **Step 1: Measure the baseline.** `loom job run -d "ADEVT-1055 T2 baseline" --mem 3 -- nix develop -c sh -c 'cd mcp && go test -run TestToolDefinitions_FitTheSizeTarget -v -count=1 .'`. Expect `full: 24 tools, 26414 bytes`.
- [ ] **Step 2: Shorten the five descriptions.**
  - **Cut:** words that restate the schema (a field's type, an enum's values, a property's own description), repeated "Runs in order; a failure does not stop the rest and nothing is rolled back" phrasing that `report` already shows in results, and filler.
  - **Keep:** every rule a model needs to make a correct call: limits, which field clears a value, the destructive warnings in `delete`, and `promptGrammarSentence`.
  - **Leave alone:** schema property names and `required` lists.
- [ ] **Step 3: Run the whole MCP suite; all pass, with the full set at ≤ 25,414 bytes:**
  `loom job run -d "ADEVT-1055 T2" --mem 3 -- nix develop -c sh -c 'cd mcp && go test ./... -count=1 && go test -run TestToolDefinitions_FitTheSizeTarget -v -count=1 .'`
- [ ] **Step 4: Commit** `[ADEVT-1055] MCP: shorten the largest tool descriptions (full set N bytes)`.

---

### Task 3: List `save_workflow`, and its create path

**Files:**
- Modify: `mcp/toolset.json` (after `save_transition_actions`), `mcp/main.go` (`toolImpls`), `mcp/workflow_actions.go`, `mcp/server_test.go` (`maxDefinitionBytes` and its comment, only if still over)
- Create: `mcp/tool_save_workflow.go`, `mcp/tool_save_workflow_test.go`
- Modify (listing on the other sides): `api/internal/assistant/toolsets.go` (assistant set, after `save_transition_actions`), `api/internal/assistant/unattended.go` (`"save_workflow": unattendedRefused`), `api/internal/assistant/runner/summary.go` (`toolTargets`), `api/internal/assistant/toolsets_test.go` and any test whose expected set lists change
- Create: `web/src/utils/workflowApproval.ts` (the constant only, for now)
- Modify: `web/src/utils/assistantToolset.test.ts` (import `SAVE_WORKFLOW`; add it to both card-key lists beside `SAVE_TRANSITION_ACTIONS`)

**Interfaces:**
- Produces, in `mcp/workflow_actions.go`:
  - `WorkflowDetail.Description *string` (`json:"description,omitempty"`)
  - `type workflowStatusBody struct { Name, DisplayName, Category string; Position int; Color *string }` with tags `name`, `display_name`, `category`, `position`, `color`
  - `type workflowTransitionBody struct { FromStatus, ToStatus string; Name *string }` with tags `from_status`, `to_status`, `name,omitempty`
  - `type workflowSaveBody struct { Name *string; Description *string; Statuses []workflowStatusBody; Transitions []workflowTransitionBody }` with tags `name,omitempty`, `description,omitempty`, `statuses`, `transitions`. Copy the tags from `createWorkflowRequest`/`createWorkflowStatusDTO`/`createWorkflowTransDTO` in `api/internal/handler/workflow.go`.
  - `func (c *Client) CreateWorkflow(body workflowSaveBody) (*WorkflowDetail, error)` (`POST /api/v1/admin/workflows`)
  - `func (c *Client) UpdateWorkflow(id string, body workflowSaveBody) (*WorkflowDetail, error)` (`PATCH /api/v1/admin/workflows/{id}`)
  - `func (c *Client) DeleteWorkflow(id string) error` (`DELETE`, 204)
- Produces, in `mcp/tool_save_workflow.go`:
  - `func saveWorkflowTool(string) mcp.Tool` and `func handleSaveWorkflow(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error)`
  - `type saveWorkflowArgs struct { Workflow string; Name *string; Description *string; Statuses []statusChange; Transitions []transitionChange; DropsActionsOn []string }` (tags `workflow`, `name`, `description`, `statuses`, `transitions`, `drops_actions_on`)
  - `type statusChange struct { Name string; DisplayName *string; Category *string; Position *int; Remove bool }` (tags `name`, `display_name`, `category`, `position`, `remove`)
  - `type transitionChange struct { From, To string; Name *string; Remove bool }` (tags `from`, `to`, `name`, `remove`)
- Produces, in `web/src/utils/workflowApproval.ts`: `export const SAVE_WORKFLOW = 'save_workflow'`
- Produces, in `summary.go`: `"save_workflow": {{key: "statuses", one: "status", many: "statuses"}, {key: "transitions", one: "transition", many: "transitions"}}`

- [ ] **Step 1: Write the definition** with `rawTool`, as close to this as the budget allows (the wording is yours, the fields and their meanings are fixed):

  ```go
  rawTool("save_workflow",
  	"Create a system workflow (omit workflow) or change one: name, description, statuses, transitions. An edit lists only what changes. A status matches by name: a new name adds it, remove: true removes it and its transitions. A transition matches by from and to (status name or display name): a new pair adds it, remove: true removes it. Removing a transition deletes its actions: list each removed transition that has actions in drops_actions_on, or nothing is saved. Needs a system admin.",
  	`{"type":"object","properties":{
  "workflow":{"type":"string","description":"Name or ID to change; omit to create one"},
  "name":{"type":"string"},
  "description":{"type":"string","description":"An empty string clears it"},
  "statuses":{"type":"array","items":{"type":"object","required":["name"],"properties":{
  "name":{"type":"string","description":"Lowercase key, e.g. in_review"},
  "display_name":{"type":"string"},
  "category":{"type":"string","enum":["todo","in_progress","done","cancelled"]},
  "position":{"type":"integer","description":"Edit only: 0-based place in the new list"},
  "remove":{"type":"boolean"}}}},
  "transitions":{"type":"array","items":{"type":"object","required":["from","to"],"properties":{
  "from":{"type":"string"},"to":{"type":"string"},
  "name":{"type":"string","description":"An empty string clears it"},
  "remove":{"type":"boolean"}}}},
  "drops_actions_on":{"type":"array","items":{"type":"string"},"description":"'from -> to' of each removed transition with actions"}}}`)
  ```

- [ ] **Step 2: Write the failing create tests** in `mcp/tool_save_workflow_test.go` (`newFakeAPI`, `runTool`; fake replies copied from `workflowDetailResponse`, named in a comment):
  - `TestSaveWorkflow_CreateSendsStatusesInOrder`: serve `GET /api/v1/admin/workflows` → `[{"id":"wf1","name":"Default"}]`, and `POST /api/v1/admin/workflows` → a detail with `id: "wf9"`, `name: "Dev"`. Call with `name: "Dev"`, `description: "For dev"`, and statuses `open`/Open/todo, `in_progress`/In Progress/in_progress, `done`/Done/done. Transitions `{from:"Open", to:"in_progress", name:"Start"}` and `{from:"in_progress", to:"done"}`. Assert: not an error; one POST, whose body has `name` `"Dev"`, `description` `"For dev"`, statuses with positions 0, 1, 2 in that order and `color` absent or null, and transitions `{from_status:"open", to_status:"in_progress", name:"Start"}` and `{from_status:"in_progress", to_status:"done"}` with no `name`. The result text contains `wf9` and `Dev`.
  - `TestSaveWorkflow_RefusesBadCallsBeforeAnyRequest`: a table. Each case: `runTool` returns an error, and `api.requests()` is empty. Cases:
    - nothing at all
    - create without `name`
    - create without `statuses`
    - create with `drops_actions_on`
    - create with a status `remove: true`
    - create with a status `position`
    - status name `In Review`
    - status name of 51 characters
    - create status without `display_name`
    - `category: "doing"`
    - create whose first status is `done`
    - create transition to an unlisted status
    - a repeated create transition pair
    - an edit (`workflow: "Default"`) with only `drops_actions_on`
    - `statuses` + `transitions` totalling 201
  - `TestSaveWorkflow_CreateRefusesATakenName`: list holds `{"name":"dev"}`; create `name: "Dev"` → error naming the taken name, and no POST sent.
  - `TestSaveWorkflow_NonAdminIsRefused`: `api.fails("GET /api/v1/admin/workflows", 403, "forbidden")` → error containing `needs a system admin`, and no POST.
- [ ] **Step 3: Run them; they fail** (the handler doesn't exist): `loom job run -d "ADEVT-1055 T3 red" --mem 3 -- nix develop -c sh -c 'cd mcp && go test -run TestSaveWorkflow -count=1 .'`
- [ ] **Step 4: Implement** the client calls (model them on `CreateTransitionAction`/`GetWorkflow`), the argument checks above, and the create path:
  1. `ListWorkflows` once, refusing a taken name (case-insensitive; 403 through `needsSystemAdmin`).
  2. Resolve each transition's `from`/`to` against the create's statuses by name or display name (case-insensitive).
  3. `POST` with positions = list order.
  4. Return through `report`: `created workflow <name> (id <id>): N statuses, M transitions`.

  For now, an edit returns `mcp.NewToolResultError("editing is not built yet")` *after* the argument checks; Task 4 replaces it. Register the tool in `toolImpls`, list it in `mcp/toolset.json`, and list it on the API and web sides (files above).
- [ ] **Step 5: Fit the budget.** Run `TestToolDefinitions_FitTheSizeTarget -v`. If `full` is over, first shorten the new description. If it is still over, raise `maxDefinitionBytes` to the full total rounded up to the next 100, and add "ADEVT-1055's save_workflow raised it." to its comment.
- [ ] **Step 6: Run the MCP, assistant and web toolset suites; all pass:**
  `loom job run -d "ADEVT-1055 T3 green" --mem 3 -- nix develop -c sh -c 'cd mcp && go test ./... -count=1 && cd ../api && go test ./internal/assistant/... ./internal/service/ -count=1 && cd ../web && npx vitest run src/utils/assistantToolset.test.ts'`
- [ ] **Step 7: Commit** `[ADEVT-1055] MCP: save_workflow creates a system workflow`.

---

### Task 4: `save_workflow` edits a workflow, checking the actions it drops

**Files:**
- Modify: `mcp/tool_save_workflow.go`
- Test: `mcp/tool_save_workflow_test.go`

**Interfaces:**
- Consumes: Task 3's types and client calls; `resolveWorkflowByRef`, `findTransition`, `needsSystemAdmin` (`mcp/tool_save_transition_actions.go`); `parallelMap`; `c.ListTransitionActions(workflowID, transitionID)`; `report`.
- Produces: `func applyWorkflowChanges(cur *WorkflowDetail, args saveWorkflowArgs) (workflowEdit, error)` (pure), where `type workflowEdit struct { Body workflowSaveBody; Removed []WorkflowTransition; Changes []string }` (`Changes` are the report's lines).

- [ ] **Step 1: Write the failing edit tests.** Fixture `serveEditWorkflow(api)`:
  - The workflow list holds `{"id":"wf1","name":"Dev"}` and `{"id":"wf2","name":"Other"}`.
  - `wf1` has statuses `open`/Open/todo/0 (colour `"#111"`), `in_progress`/In Progress/in_progress/1, `blocked`/Blocked/in_progress/2 and `done`/Done/done/3.
  - Its transitions: `t1` open→in_progress, `t2` in_progress→done, `t3` in_progress→blocked and `t4` blocked→in_progress.
  - Its actions: `t2` has one, `t3` has two, `t1` and `t4` have none. Register only the action reads each test expects; the fake fails any other request.

  The tests:
  - `TestSaveWorkflow_EditChangesStatusesAndTransitions`:
    - **Call:** rename to `"Dev Flow"`, `description: ""`, and add status `in_review`/In Review/in_progress at `position: 2`. Change `done`'s category to `cancelled`. Add transition in_progress→in_review, and rename `t1` to `"Begin"`.
    - **Expect:** no action reads (nothing removed), and one PATCH to `/api/v1/admin/workflows/wf1`. Its body has `name` `"Dev Flow"` and `description` `""`. Its statuses are, in order, open (colour `#111`, position 0), in_progress (1), in_review (2), blocked (3) and done (`cancelled`, 4). Its transitions are all four old pairs plus the new one, with `t1` named `"Begin"`.
  - `TestSaveWorkflow_DroppedActionsMustBeListed`: remove transition `in_progress -> done` without `drops_actions_on` → error naming `in_progress -> done` and `1 action`, with no PATCH. Again with `drops_actions_on: ["in_progress -> done"]` → PATCH sent without `t2`'s pair.
  - `TestSaveWorkflow_DropsListThatOverListsIsRefused`: remove `open -> in_progress` (no actions) with `drops_actions_on: ["open -> in_progress"]` → error that says to take it off the list, with no PATCH.
  - `TestSaveWorkflow_DropsListMatchesDisplayNamesAndArrows`: remove `{from:"In Progress", to:"Done"}` with `drops_actions_on: ["In Progress → Done"]` → PATCH sent.
  - `TestSaveWorkflow_RemovedStatusTakesItsActionedTransitions`: remove status `blocked`. Without a list → error naming `in_progress -> blocked` (2 actions); `blocked -> in_progress` has none and isn't named. With `drops_actions_on: ["in_progress -> blocked"]` → PATCH without `blocked`, `t3` or `t4`.
  - `TestSaveWorkflow_EditRefusesNoTodoFirst`: move `done` to `position: 0` → error, no PATCH. Remove `open` → error, no PATCH.
  - `TestSaveWorkflow_EditRefusesWhatIsNotThere`: remove status `nope`, and separately remove transition `open -> done` → each an error, no PATCH.
  - `TestSaveWorkflow_EditRefusesAProjectWorkflow`: `wf1` with `project_id` set → error mentioning a project workflow, with no action reads and no PATCH.
  - `TestSaveWorkflow_EditRenameRefusesATakenName`: rename to `"other"` → error, no PATCH.
  - `TestSaveWorkflow_EditReportsWhatItAddedAndRemoved`: add status `review`/Review/in_progress, and remove transition `open -> in_progress`. The result text contains `added status review` and `removed transition open -> in_progress`.
  - `TestSaveWorkflow_EditNonAdminIsRefused`: `GET /api/v1/admin/workflows` → 403 → error containing `needs a system admin`.
- [ ] **Step 2: Run them; they fail:** `loom job run -d "ADEVT-1055 T4 red" --mem 3 -- nix develop -c sh -c 'cd mcp && go test -run TestSaveWorkflow -count=1 .'`
- [ ] **Step 3: Implement the edit path.**
  1. Resolve the workflow (`resolveWorkflowByRef`), read it with `GetWorkflow`, and refuse a project workflow.
  2. Refuse a rename to another workflow's name (`ListWorkflows`, case-insensitive, excluding itself).
  3. Call `applyWorkflowChanges`.
  4. Read the actions of every `Removed` transition with `parallelMap` (a 403 through `needsSystemAdmin`).
  5. Compare the actioned set with `drops_actions_on`, resolved by `findTransition` against `cur`, as sets of transition IDs.
  6. `UpdateWorkflow`, then report `updated workflow <name>` with `Changes`, plus `deleted N actions on <from> -> <to>` per dropped transition.

  On a mismatch, the error lists each missing transition as `<from> -> <to> (N actions)` and each extra entry as it was given.

  `applyWorkflowChanges`, in this order (its tests are above):
  1. Statuses start as `cur.Statuses` sorted by `Position`, each keeping its `Color`.
  2. For each status change in input order: `remove` → it must exist, and is dropped. An existing name → set the fields given. A new name → needs `display_name` and `category`, and is appended.
  3. Then, for each change with `position` in input order, move that status to that index of the list (out of range → error).
  4. Positions are then re-numbered 0…n-1, and the status at 0 must be `todo`.
  5. Transitions start as `cur.Transitions` minus those touching a removed status. A `remove` change resolves `from`/`to` against `cur`'s statuses (name or display name, case-insensitive) and must match an existing pair. Any other change resolves against the new statuses: an existing pair → set `name` when given (`""` → nil), and a new pair → appended.
  6. `Removed` is every pair of `cur.Transitions` absent from the result.
- [ ] **Step 4: Run the MCP suite; all pass:** `loom job run -d "ADEVT-1055 T4 green" --mem 3 -- nix develop -c sh -c 'cd mcp && go test ./... -count=1'`
- [ ] **Step 5: Commit** `[ADEVT-1055] MCP: save_workflow edits a workflow and checks the actions it drops`.

---

### Task 5: `delete` kind `workflow`

**Files:**
- Modify: `mcp/tool_delete.go` (the enum, `deleteKindList`, `deleteFields`, `describeDeleteTarget`, `deleteOne`, and the description's kind list), `mcp/tool_delete_test.go`
- Modify: `web/src/utils/approvalBatch.ts` (`DELETE_TARGET_KEYS`; `ApprovalBatch` gains `note?: 'workflow_delete'`), `web/src/components/assistant/BatchApproval.tsx` (shows the note), `web/src/utils/approvalBatch.test.ts`, `web/src/i18n/*.json`

**Interfaces:**
- Consumes: `c.DeleteWorkflow(id)` (Task 3), `resolveWorkflowByRef`.
- Produces: i18n key `assistant.batch.workflowDeleteNote` = "Deletes its statuses, its transitions and every action on them."

- [ ] **Step 1: Write the failing tests.**
  - `TestDelete_Workflow` in `mcp/tool_delete_test.go`: the list holds `{"id":"wf3","name":"Old"}`, and `DELETE /api/v1/admin/workflows/wf3` → 204. Calling `kind: "workflow"` with `targets: [{workflow: "old"}]` succeeds, and the text contains `deleted workflow Old`.
  - `TestDelete_WorkflowRefusedByTheAPI`: the DELETE → 400 `workflow is in use by one or more projects` → the line carries that message.
  - `TestDelete_WorkflowNonAdmin`: the list → 403 → `needs a system admin`.
  - In `approvalBatch.test.ts`: `kind: 'workflow'`, `targets: [{ workflow: 'Old' }]` parses to one `remove` row with target `Old` and `note: 'workflow_delete'`. A `workflow` target without `workflow` → `null`. Other kinds have no `note`.
- [ ] **Step 2: Run them; they fail:** `loom job run -d "ADEVT-1055 T5 red" --mem 3 -- nix develop -c sh -c 'cd mcp && go test -run TestDelete_Workflow -count=1 . ; cd ../web && npx vitest run src/utils/approvalBatch.test.ts'`
- [ ] **Step 3: Implement.** In `mcp/tool_delete.go`, kind `workflow` takes fields `["workflow"]` and resolves with `resolveWorkflowByRef`; it reports `deleted workflow <label> (id <id>)` and errors through `needsSystemAdmin`. Add `workflow {workflow}` to the description. On the web side, add the `DELETE_TARGET_KEYS` entry and set `note` in `parseApprovalBatch` when `kind === 'workflow'`. `BatchApproval` renders `t('assistant.batch.workflowDeleteNote')` under the rows when `note` is set. Add the key to all 9 locale files.
- [ ] **Step 4: Run the MCP suite and the web tests and lint; all pass:** `loom job run -d "ADEVT-1055 T5 green" --mem 3 -- nix develop -c sh -c 'cd mcp && go test ./... -count=1 && cd ../web && npx vitest run && npm run lint'`
- [ ] **Step 5: Commit** `[ADEVT-1055] delete takes kind workflow`.

---

### Task 6: The approval card for `save_workflow`

**Files:**
- Modify: `web/src/utils/workflowApproval.ts` (the parser)
- Create: `web/src/utils/workflowApproval.test.ts`, `web/src/components/assistant/WorkflowApproval.tsx`
- Modify: `web/src/components/assistant/ApprovalCard.tsx` (pick the card), `web/src/i18n/*.json`

**Interfaces:**
- Consumes: `SAVE_WORKFLOW` (Task 3); `bareToolName` (`web/src/utils/assistantRefresh.ts`); category labels `global.categories.<category>`.
- Produces:
  ```ts
  export type StatusChange = { name: string; display_name?: string; category?: string; position?: number; remove: boolean }
  export type TransitionChange = { from: string; to: string; name?: string; remove: boolean }
  export type WorkflowSave = {
    mode: 'create' | 'edit'
    workflow?: string          // as the model named it (edit only)
    name?: string
    description?: string       // '' means cleared
    statuses: StatusChange[]
    transitions: TransitionChange[]
    dropsActionsOn: string[]
    removesStatus: boolean
  }
  export function parseWorkflowSave(tool: string, input: unknown): WorkflowSave | null
  ```
  i18n keys `assistant.workflowCard.*`:
  - `createTitle` "Create workflow “{{name}}”"
  - `editTitle` "Change workflow “{{workflow}}”"
  - `renameTo` "Rename to"
  - `description` "Description"
  - `cleared` "cleared"
  - `statuses` "Statuses"
  - `transitions` "Transitions"
  - `position` "position {{n}}"
  - `addOrChange` "Add or change"
  - `remove` "Remove"
  - `dropsTitle` "Deletes the actions on:"
  - `dropsCheck` "Weaver checks this list before saving and refuses a change that would delete actions it doesn't name."
  - `statusRemovalNote` "Removing a status also removes every transition into or out of it. Work items in a removed status keep it."

- [ ] **Step 1: Write the failing parser tests** in `workflowApproval.test.ts`:
  - **Create:** the create input from `TestSaveWorkflow_CreateSendsStatusesInOrder` → `mode: 'create'`, `name: 'Dev'`, 3 statuses with `remove: false`, 2 transitions, `dropsActionsOn: []` and `removesStatus: false`.
  - **Edit with drops:** `workflow: 'Dev'`, a status `{name:'blocked', remove:true}` and `drops_actions_on: ['in_progress -> blocked']` → `mode: 'edit'`, `removesStatus: true`, `dropsActionsOn: ['in_progress -> blocked']`.
  - **Cleared description:** `description: ''` → `description: ''`.
  - **A tool name with its prefix:** `mcp__weaver__save_workflow` parses.
  - **`null` cases:**
    - another tool
    - a non-object input
    - nothing to change
    - a create without `name`
    - `statuses: 'x'`
    - a status element `'open'`
    - a status without `name`
    - `position: '2'`
    - `position: -1`
    - `remove: 'yes'`
    - a transition without `to`
    - `drops_actions_on: [1]`
    - `workflow: 5`
- [ ] **Step 2: Run them; they fail:** `loom job run -d "ADEVT-1055 T6 red" --mem 3 -- nix develop -c sh -c 'cd web && npx vitest run src/utils/workflowApproval.test.ts'`
- [ ] **Step 3: Implement `parseWorkflowSave`** (pure, no `@/api/client` import), then `WorkflowApproval({ save }: { save: WorkflowSave })`, drawn as the spec's §5 sketch:
  - **Title:** `createTitle` or `editTitle`, then `renameTo` and the description row (`cleared` for `''`).
  - **Statuses:**
    - a create's are numbered 1…n, as "display name (name, category label)"
    - an edit's are split into an `addOrChange` list and a `remove` list, with `position` shown 1-based
  - **Transitions:** "from → to", the name in quotes, and the same two lists for an edit.
  - **Drops:** the `dropsTitle` block and `dropsCheck`, in red (`text-red-700 dark:text-red-400`), only when `dropsActionsOn` is non-empty.
  - **Status removal:** `statusRemovalNote` when `removesStatus`.

  The spec's sketch marks edit entries `+` (added) and `~` (changed), but the card can't tell the two apart without a lookup, which it may not make. So an edit's entries that aren't removals go under "Add or change", in red only for removals. Say why in a comment. In `ApprovalCard`, try `parseWorkflowSave` after `parseTransitionActionsSave` and render `<WorkflowApproval>` in place of the summary line. Add the keys to all 9 locale files, translated.
- [ ] **Step 4: Run all web tests, lint and the typecheck; all pass:** `loom job run -d "ADEVT-1055 T6 green" --mem 3 -- nix develop -c sh -c 'cd web && npx vitest run && npm run lint && npm run typecheck'`
- [ ] **Step 5: Commit** `[ADEVT-1055] Web: the approval card for save_workflow`.

---

### Task 7: The runner keeps asking for a call that drops actions

**Files:**
- Modify: `api/internal/assistant/toolsets.go`, `api/internal/assistant/runner/manager.go` (`RequestApproval`, the `c.approveAll` check), `api/internal/assistant/toolsets_test.go`, `api/internal/assistant/runner/manager_test.go` (the fake Claude's switch and two tests)
- Modify: `docs/claude/adding-an-mcp-tool.md` (step 6 and the "Approve for this chat" trap)

**Interfaces:**
- Produces: `func (s ToolSet) AlwaysAsksFor(tool string, input json.RawMessage) bool`. It is true when `tool` is in `s.AlwaysAsk()`, or when `tool == "save_workflow"` and `input` is a JSON object whose `drops_actions_on` is a non-empty array.

- [ ] **Step 1: Write the failing tests.**
  - `TestToolSet_AlwaysAsksFor` (table, assistant set):
    - `delete` with any input → true
    - `save_workflow` `{"drops_actions_on":["a -> b"]}` → true
    - `save_workflow` `{"drops_actions_on":[]}` → false
    - `save_workflow` `{}` → false
    - `save_workflow` with invalid JSON → false
    - `update_items` `{"drops_actions_on":["a -> b"]}` → false
  - In `manager_test.go`, add fake-Claude cases ahead of `"write"`:
    - `"drop actions"` → `call("save_workflow", {"workflow":"Dev","transitions":[{"from":"a","to":"b","remove":true}],"drops_actions_on":["a -> b"]})`
    - `"save workflow"` → the same without `drops_actions_on`
  - `TestManager_ApproveAllNeverCoversDroppedActions`, modelled on `TestManager_ApproveAllNeverCoversDelete`: after approve-all, `"drop actions"` emits an approval request for `save_workflow`, and `"save workflow"` emits none and finishes without error.
- [ ] **Step 2: Run them; they fail:** `loom job run -d "ADEVT-1055 T7 red" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/assistant/ ./internal/assistant/runner/ -run "AlwaysAsksFor|ApproveAll" -count=1'`
- [ ] **Step 3: Implement** `AlwaysAsksFor`. In `RequestApproval`, replace `!slices.Contains(c.proc.toolSet.AlwaysAsk(), short)` with `!c.proc.toolSet.AlwaysAsksFor(short, input)`, keeping the comment true. Update the guide: step 6 names `AlwaysAsksFor`, and the trap says a call that drops actions asks too.
- [ ] **Step 4: Run the assistant packages; all pass:** `loom job run -d "ADEVT-1055 T7 green" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/assistant/... -race -count=1'`
- [ ] **Step 5: Commit** `[ADEVT-1055] Runner: a save_workflow call that drops actions always asks`.

---

### Task 8: E2E through the stub runner, and the docs

**Files:**
- Modify: `test/e2e/stubs/assistant/server.mjs` (two scripts and the header comment), `test/e2e/tests/admin/assistant-agentic-workflow.spec.ts` (new tests at the end; same project, serial)
- Modify: `docs/ARCHITECTURE.md` (the MCP server's tools and the assistant's approval rules), `RELEASE_NOTES.md`

**Interfaces:**
- Consumes: the card's strings (Task 6), and the stub's `askApproval`, `weaverCall` and `WORKFLOW_PAGE`.
- Produces two stub scripts, matched on the user's text before the agentic ones:
  - `create workflow <name>`: asks approval of `save_workflow` (summary `save_workflow: 2 statuses, 1 transition`) with input `{name, statuses: [open/Open/todo, done/Done/done], transitions: [{from:'open', to:'done'}]}`. If allowed it `POST`s `/admin/workflows` (positions 0, 1) and replies `Created it.`, else `Left it.`.
  - `drop transition`: on the page's workflow (`WORKFLOW_PAGE`), it asks approval of `save_workflow`, removing the first transition, with `drops_actions_on: ['<from> -> <to>']`. If allowed it `PATCH`es the full lists without that pair and replies `Saved it.`, else `Left it.`.

- [ ] **Step 1: Write the specs** at the end of `assistant-agentic-workflow.spec.ts`:
  - `the assistant creates a workflow after approval`:
    1. Send `create workflow E2E Flow <uuid>`.
    2. The card shows `Create workflow “E2E Flow …”`, `Open`, `Done` and `open → done`.
    3. Approve, and see `Created it.`.
    4. `api.listWorkflows` holds the name. Delete it in the test's cleanup.
  - `a change that drops actions names them, and deny keeps them`:
    1. Create a workflow (`STATUSES`, transition `open → started`) and one action on that transition, through the API.
    2. Open its actions page, and send `drop transition`.
    3. The card shows `Deletes the actions on:` and `open -> started`.
    4. Deny, and see `Left it.`. The workflow still has the transition and its action.
    5. Send again, approve, and see `Saved it.`. The transition is gone.
- [ ] **Step 2: Run the spec against the old stub; the new tests fail.** Use the per-spec Docker stack in `docs/claude/e2e-one-spec-docker.md` (`--workers=2`).
- [ ] **Step 3: Add the stub scripts** and restart the stub (`$C restart <name>-stub`). Then run the spec again; all its tests pass.
- [ ] **Step 4: Docs.**
  - `docs/ARCHITECTURE.md` gains:
    - `save_workflow` in the MCP server's tool list
    - `delete`'s `workflow` kind
    - the rule that a call naming dropped actions asks after "Approve for this chat"
  - `RELEASE_NOTES.md` gets one entry. It covers the assistant creating, editing and deleting workflows, notes that the assistant image and the host's `weaver-mcp` need rebuilding, and adds that the workflow PATCH now refuses invalid categories and a non-to-do first status.
- [ ] **Step 5: Run the full gates:**
  - `loom job run -d "ADEVT-1055 make test" --mem 4 -- nix develop -c sh -c 'GOFLAGS=-p=2 make test'`
  - then `loom job run -d "ADEVT-1055 make test-e2e" --lock weaver-e2e --mem 4 -- nix develop -c make test-e2e`

  Both exit 0. Run them one after the other, never side by side (`web/node_modules`).
- [ ] **Step 6: Commit** `[ADEVT-1055] E2E and docs: the assistant edits workflows`.
