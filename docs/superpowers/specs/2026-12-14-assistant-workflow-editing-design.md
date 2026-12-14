# The assistant creates, edits and deletes workflows (ADEVT-1055)

## Intent

An admin sets up workflows today only in the admin workflow editor (`web/src/pages/SystemWorkflowsPage.tsx`). The assistant can read them (`get_workflows`) and edit the agentic actions on their transitions (`save_transition_actions`, `delete` kind `transition_action`), but it can't create a workflow or change its statuses or transitions. Set-up work such as ADEVT-749 (Create Dev Workflow) and ADEVT-755 (Epic Workflow) therefore still needs the editor. This change lets the assistant do it, behind the same approval step as every other change.

## Goals

- The assistant creates a system workflow: name, description, statuses (name, display name, category, in order) and transitions (with optional names).
- The assistant edits a system workflow: renames it, changes or clears its description, and adds, changes or removes statuses and transitions.
- The assistant deletes a system workflow through `delete`.
- Only system admins can do any of it. Anyone else gets a refusal that says so.
- Every change shows an approval card first. A card names every transition that has actions and that the change removes, and such a call asks even after "Approve for this chat".

## Non-goals

- Mapping a project's item types to a workflow (`UpdateTypeWorkflow`, ADEVT-754). It needs a project owner or admin, not a system admin, and it moves live items onto another workflow's statuses. It gets a follow-up item.
- Project workflows. They have their own routes, editor and permissions. The tool refuses them, as transition actions do.
- Renaming a status's `name`, which is the key items store. An edit changes a status's display name. A status with a different `name` is a different status.
- Checking whether work items sit in a status the edit removes. Neither the editor nor the API guards this today. The card warns that such items keep their status.
- Setting status colours. The tool sends back the colour each kept status has, and none for a new one (the editor sends `color: null` on every save, so it wipes them).
- Guarding against a race between the tool's read and its save. Another admin's save, or an action added in between, can still be dropped uncovered. The PATCH has no precondition to check against, and adding one is an API change this item doesn't need.

## Anti-goals

- A save that deletes transition actions without the card having named them.
- A card that sends requests built from the model's input. Such a request can blank the app (`web/CLAUDE.md`).
- A tool that replaces the whole workflow from the model's input, where one forgotten transition is a silent drop.

## Approaches

1. **Chosen: one `save_workflow` tool whose input lists changes, with the call naming the actions it drops.** An edit lists only what changes. The tool reads the current workflow, applies the changes and sends the full lists, as the editor does. Every removed transition that has actions must be listed in `drops_actions_on`. After approval, the tool checks that list against Weaver and refuses the call, saving nothing, when it differs. The card works from the input alone, and the runner can read the same list to keep asking after "Approve for this chat". The cost is one refused attempt when the model leaves a transition off.
2. **The same tool, with the card working out the drops.** The card fetches the workflow and every transition's actions. It is right even when the model isn't, but it sends requests built from model output. The runner can't tell from the input that actions go, so "Approve for this chat" can't be made to ask. And the card shows the state at render time, not at run time.
3. **The model sends the whole workflow, as the API takes it.** The simplest tool, but a forgotten transition is dropped silently, and the card still needs every lookup that option 2 makes.

The admin picked 1.

## How the save works today

- `POST /api/v1/admin/workflows` (`WorkflowHandler.Create`) takes `name`, `description`, `statuses` (`name`, `display_name`, `category`, `position`, `color`) and `transitions` (`from_status`, `to_status`, `name`). `WorkflowService.Create` checks the name (not empty, not a default workflow's name), at least 1 and at most 50 statuses, at most 500 transitions, each category valid, a `todo` status at position 0, and transitions that name listed statuses and don't repeat a pair.
- `PATCH /api/v1/admin/workflows/{id}` (`WorkflowHandler.Update`) takes `name` and `description`, and, when `statuses` is present, replaces the statuses and transitions (`ReplaceStatusesAndTransitions`). A present `statuses` with an absent `transitions` replaces the transitions with none. Transitions are matched by their `(from_status, to_status)` pair: a kept pair keeps its row, ID and actions, and a pair the new list leaves out is deleted, with its actions cascading away. `WorkflowService.Update` checks the counts, the status references and duplicate pairs, but **not** the categories or the `todo` status at position 0.
- `DELETE /api/v1/admin/workflows/{id}` refuses a project workflow, a default workflow and one that a project uses.
- All three sit behind `middleware.RequireAdmin`, which answers 403 to anyone who isn't a system admin.

## Design

### 1. The API: Update makes Create's checks

`WorkflowService.Update`, when it replaces statuses, also refuses an invalid category and a list whose position-0 status isn't `todo`, as Create does. One helper serves both, with the messages Create uses today, so no new error text and no new error keys appear. This is not a breaking change for a caller that the editor already holds to these rules. A handler test sends each refused PATCH.

### 2. The MCP tool `save_workflow`

- **Listing:** in `mcp/toolset.json` as kind `write`, sets `full` and `assistant`, not `agent` (a loom agent must not edit workflows, as with `save_transition_actions`). It goes in the `assistant` entry of `ToolSets` (`api/internal/assistant/toolsets.go`) and is refused in unattended runs (`unattendedTools`, `api/internal/assistant/unattended.go`).
- **One workflow per call.** The API saves a workflow in one request, and a card reads best for one workflow. `checkTargets` bounds the statuses and transitions together.
- **Input** (the schema's descriptions stay short, see §7):

  | Field | Meaning |
  |---|---|
  | `workflow` | Name or ID of the workflow to change. Omit it to create one. |
  | `name` | The new workflow's name, or the new name of the one changed. |
  | `description` | Markdown. `""` clears it. |
  | `statuses[]` | `{name, display_name, category, position, remove}`. Create: every status, in order, the first a `todo`. Edit: one whose `name` exists changes its display name, category or position; one that doesn't is added; `remove: true` removes it and every transition into or out of it. |
  | `transitions[]` | `{from, to, name, remove}`, statuses by name or display name. Create: every transition. Edit: a new pair is added, an existing one is renamed (`name: ""` clears it), `remove: true` removes it. |
  | `drops_actions_on[]` | `"from -> to"` for each removed transition that has actions. |

- **Before any request**, the tool refuses: nothing to do; a create without `name` or `statuses`; a create with `drops_actions_on` or any `remove`; a status `name` that doesn't match the editor's rule (`^[a-z][a-z0-9_]*$`, at most 50 characters, from `web/src/utils/workflowStatusDraft.ts`); a status with a missing display name; a category outside `todo`, `in_progress`, `done` and `cancelled`; a create whose first status isn't `todo`; a transition naming a status that isn't in the create's list; a repeated pair; a batch over `maxTargets`.
- **Workflow names stay unique.** *(My call.)* Nothing in the database makes them unique, but `resolveWorkflowByRef` fails on a name two workflows share. So a create, or a rename, to a name another workflow already has (case-insensitive) is refused before the write. The check uses the same list the resolution reads.
- **Create** sends `POST` with positions 0…n-1 in list order and reports the new workflow's name and ID, with its counts.
- **Edit:**
  1. Resolve `workflow` with `resolveWorkflowByRef` and read it (`GetWorkflow`). A project workflow is refused.
  2. Apply the changes to the current lists. A status entry matches by `name`. A transition entry matches its statuses by name or display name, as `findTransition` does, and is stored by status name. Errors here (a transition to a status the result doesn't have, a removal of something that isn't there, a duplicate pair, a result with no `todo` at position 0) refuse the call before any write.
  3. Work out the removed transitions: the explicit removals, plus every transition of a removed status. Read each one's actions (`ListTransitionActions`, in parallel). If the set of removed transitions that have at least one action differs from `drops_actions_on`, refuse the call and save nothing. The refusal names what to list (each transition with its action count) or what to take off the list. *(My call.)* Each `drops_actions_on` entry resolves against the current workflow as `findTransition` does (status name or display name, case-insensitive, `->` or `→`), and the comparison is between sets of transition IDs. A repeated entry counts once, and an entry that resolves to no transition, or to one the change keeps or that has no actions, makes the sets differ.
  4. Send one `PATCH` with `name`, `description`, and the full `statuses` (positions re-numbered 0…n-1, each kept status with the colour it had) and `transitions` lists.
  5. Report what changed: statuses added, changed and removed, transitions added, renamed and removed, and the actions deleted with them.
- **Refusals for non-admins:** a 403 from any of these routes comes back as "save_workflow needs a system admin (the workflow routes are admin-only)", through `needsSystemAdmin`.

### 3. `delete` kind `workflow`

`delete` takes kind `workflow`, with targets `{workflow}` (name or ID), and calls `DELETE /api/v1/admin/workflows/{id}`. The API's refusals (a default workflow, one in use, a project workflow) and a 403 reach the model as they come, the 403 through `needsSystemAdmin`. The web batch card learns the kind (`DELETE_TARGET_KEYS`, `web/src/utils/approvalBatch.ts`). `delete` already always asks.

*(My call.)* A deleted workflow takes all its transitions and their actions with it, and the delete card can't list them without a lookup. So for kind `workflow` the card adds a fixed line, "Deletes its statuses, its transitions and every action on them." `delete` takes no `drops_actions_on`: deleting a whole workflow is plainly destructive, and the card already asks every time.

### 4. The runner: dropped actions always ask

`RequestApproval` (`api/internal/assistant/runner/manager.go`) skips the card after "Approve for this chat" for every tool except `ToolSet.AlwaysAsk()`. It also asks for a `save_workflow` call whose input holds a non-empty `drops_actions_on`. The rule is a function of the tool and its input, kept beside `AlwaysAsk` in `api/internal/assistant`, and tested both ways: such a call asks after "Approve for this chat", and a call without the list does not.

`toolTargets` (`api/internal/assistant/runner/summary.go`) lists `statuses` and `transitions` for `save_workflow`, so the summary counts them and a call too large to show is denied.

### 5. The approval card

A pure parser, `web/src/utils/workflowApproval.ts`, turns a `save_workflow` input into what the card shows, or `null` for an input of the wrong shape (the card then shows the summary line). A component, `web/src/components/assistant/WorkflowApproval.tsx`, draws it, and `ApprovalCard` picks it as it picks `TransitionActionApproval`. Like that card, it renders from the input alone and sends no request: `workflow` is shown as the model named it.

```
Create workflow "Dev Workflow"                 Change workflow "Dev Workflow"
Description: Statuses and moves for dev work   Rename to: Dev Flow
Statuses                                       Statuses
  1. Open (open, To do)                          + In Review (in_review, In progress), position 3
  2. In Progress (in_progress, In progress)      ~ Done: category → Done
  3. Done (done, Done)                           − Blocked (blocked)
Transitions                                    Transitions
  Open → In Progress "Start"                     + In Progress → In Review
  In Progress → Done                             ~ Open → In Progress: name → "Begin"
                                                 − In Progress → Done
                                               ⚠ Deletes the actions on:
                                                 In Progress → Done
                                               Removing a status also removes every
                                               transition into or out of it. Items in a
                                               removed status keep it.
```

- The ⚠ block lists `drops_actions_on`, in red, and only appears when the list is not empty. A line under it says that Weaver checks the list before saving and refuses a call that would delete actions it doesn't name.
- The status-removal note appears when the input removes a status.
- Statuses show their display name, then their name and category. Transitions show status names as the model gave them.
- New strings go in `web/src/i18n/en.json` and every other locale file.

### 6. Tests

| What | Where |
|---|---|
| Create sends the POST body the API takes, positions in order | `mcp/tool_save_workflow_test.go` (`newFakeAPI`, `runTool`) |
| Edit: status and transition add, change, remove, rename the workflow, clear the description; the PATCH body holds the full lists | same |
| A removed status takes its transitions with it | same |
| Dropped actions: unlisted → refused, no PATCH sent; over-listed → refused; listed exactly → saved | same |
| Non-admin: a 403 → the "needs a system admin" refusal | same |
| Refusals before any request, a project workflow refused | same |
| `delete` kind `workflow`, including a 403 | `mcp/tool_delete_test.go` |
| Update refuses a bad category and a non-`todo` first status | `api/internal/handler` (a PATCH per case) |
| A call with `drops_actions_on` asks after "Approve for this chat"; one without doesn't | `api/internal/assistant/runner` |
| The parser: create, edit, drops, malformed input → `null` | `web/src/utils/workflowApproval.test.ts` |
| The delete card's `workflow` kind | `web/src/utils/approvalBatch.test.ts` |
| The card in the panel: names the dropped transitions; approve saves, deny leaves the workflow as it was | an E2E spec on the assistant runner stub (`test/e2e/stubs/assistant/server.mjs` plays a `save_workflow` turn) in the `admin-assistant` project |

The toolset consistency tests (`TestToolSpecs_Consistent`, `TestToolSets_*`, `web/src/utils/assistantToolset.test.ts`) follow from the listing.

### 7. Definition budget

The full set's definitions take 26,414 of `maxDefinitionBytes` (26,500, `mcp/server_test.go`). `save_workflow` needs roughly 1.5–2 KB. Shorten existing descriptions first, then raise the target only by what is still short, with the reason in the constant's comment, as ADEVT-644 did.

### 8. Docs

- `docs/ARCHITECTURE.md`: the MCP server's tool list and the assistant's approval rules (the input-based always-ask).
- `docs/claude/adding-an-mcp-tool.md`: step 6 and the "Approve for this chat" trap name the new rule.
- `RELEASE_NOTES.md`.
- The host's `weaver-mcp` binary and the assistant image need rebuilding when this ships, since the tool set changes.

## Settled after review

- **Default workflows (Task Workflow, Ticket Workflow) can be edited, as in the editor.** *(The admin's decision.)* Only deleting them is refused, by the API. The card doesn't mark a default workflow, because it does no lookups. It lists every removal as for any other workflow.
- The sketch's `+` (added) and `~` (changed) marks need a lookup to tell apart, so an edit's card lists "Add or change" and "Remove" instead. *(My call, while planning.)*
- A `remove` naming a status or transition the workflow doesn't have is refused after approval, so nothing is saved. The card can't know, since it does no lookups. *(My call.)*
- §7's trimming pass picks which descriptions to shorten. The target goes up only by what trimming can't free, and the constant's comment says why. *(My call, as approved.)*

## Left to the builder

- The exact wording and field order of the tool description and schema, within the budget.
- Whether a status entry's `position` on an edit counts in the new list (after removals) or the old one. Pick one and say which in the schema.
- How the report lines read, within the `report` helper.
- The card's layout details, within what the sketch shows.
