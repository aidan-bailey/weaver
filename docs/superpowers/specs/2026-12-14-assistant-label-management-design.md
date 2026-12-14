# Assistant label management (ADEVT-703)

Short design. Status: approved 2026-12-14; built on this branch (the prompt change was dropped: the plan's "Deviation from the spec" says why).

## Intent

The assistant can read labels and put them on items or take them off, but it can't create, edit or delete a label. Size and complexity are moving to global labels (`size/XS`…`size/XL`, `complexity/low`…`complexity/xhigh`, ADEVT-9 and ADEVT-10), and today those can only be made by hand in Admin → Labels. The assistant should manage label sets itself at all four scopes (global, namespace, project, repository) under the UI's permissions, and show an approval card before every change.

## Goals

- Create a label with a name, colour and description at any of the four scopes.
- Edit a label's name, colour or description at any scope. Added at the owner's request; the item didn't ask for it.
- Delete a label at any scope.
- The permissions match the UI's, and every change shows an approval card first.

## Non-goals

- New API routes or permission rules. The API already serves create (`POST …/labels` per scope), edit (`PATCH /labels/{id}`) and delete (`DELETE /labels/{id}`), and `LabelService.check` (`api/internal/service/label.go`) applies the UI's rules: global labels need a system admin, namespace and repository labels a namespace owner or admin, project labels a project owner or admin. The assistant calls the API with the user's own key, so it can never do more than the user can.
- A tool to list labels at a scope. `get_projects` (include `labels`) already lists every label that reaches a project.
- Letting agents (the `agent` set) or unattended runs manage labels.

## Approaches

- **A. One `save_labels` write tool for create and edit, and a `label` kind on `delete`. Chosen.** One call and one card cover a set-up job such as "create size/XS…XL and recolour complexity/high", and it costs about half the definition bytes of B.
- **B. Separate `create_labels` and `update_labels`**, like `create_items` and `update_items`. Each description is simpler, but this means two definitions, two cards and two unattended rows. Not chosen.
- **C. One tool for create, edit and delete.** Ruled out: a delete must ask every time (`ToolSet.AlwaysAsk()` holds the `delete`-kind tools), which a mixed write tool can't do.

## Design

### `save_labels` (`mcp/tool_save_labels.go`; kind `write`; sets `full` and `assistant`)

- It takes `labels`, a list of entries, refused over `maxTargets` with `checkTargets` before any request. Results are reported per entry through `report`, and one failure does not stop the rest.
- An entry names its scope with at most one of three fields: `namespace` (a slug), `project` (`KEY` or `namespace/KEY`) or `repository` (name, full name or ID). An entry with none of them is global. An entry with two of them is refused before any request.
- An entry **without `label`** creates a label. `name` and `color` (`#rrggbb`) are required, `description` is optional.
- An entry **with `label`** (an existing label's name or ID, within the entry's scope) edits that label. It sends only the fields the entry gives, and `description: ""` clears the description. A `label` that names no label of that scope fails, so a mistyped name never creates a new label.
- Finding the label to edit: list the scope's collection route (`GET`) and match only labels owned by that scope, by ID or by name (case-insensitive). A scope's list also holds labels it inherits (a namespace's list includes the global ones), so an unfiltered match would edit the wrong label.
- Routes:
  - global: `/api/v1/admin/labels`
  - namespace: `/api/v1/namespaces/{slug}/labels`
  - project: `/api/v1/{ns}/projects/{KEY}/labels`
  - repository: `/api/v1/namespaces/{slug}/repositories/{id}/labels`

  A repository's namespace slug comes from its `namespace_id`. The MCP `SourceRepo` struct doesn't decode that field yet.
- Results:
  - Success lines say what changed, e.g. `created global label size/XS (id …)` and `updated label complexity/high in project ADEVT: color #… → #…`.
  - A 403 says who may do it: a system admin for global labels, a namespace owner or admin for namespace and repository labels, a project owner or admin for project labels.
  - The API's own message for a taken name (the duplicate rule) is passed through as it comes.
- After any success, call `resetLookups()`, as `delete` does.

### `delete`, kind `label`

- Target: `{label}` plus at most one of `namespace`, `project`, `repository`, resolved exactly as `save_labels` resolves an edit. `deleteTarget` today requires a fixed set of fields for each kind; the `label` kind needs those scope fields to be optional.
- The delete detaches the label from every item, with no history entry on each item. This is what the UI's delete already does (`LabelService.Delete`). The result line gives the label's item count from the listing, e.g. `deleted global label size/XS (removed from 12 items)`.
- It always asks, even after "approve for this chat", because `delete` is a delete-kind tool. This settles the item's first open question.

### The runner, the card and unattended runs

- `mcp/toolset.json`: `save_labels`, kind `write`, sets `full` and `assistant`. `ToolSets` (`api/internal/assistant/toolsets.go`): add it to the assistant set. `toolTargets` (`api/internal/assistant/runner/summary.go`): `labels` (label / labels).
- `DecideUnattended`: `save_labels` is `unattendedRefused`, like `update_project`. A label set is a person's call. `delete` is refused already.
- Approval card (`web/src/utils/approvalBatch.ts`):
  - `save_labels` joins `BATCH_TOOLS` with a parser. Each row is marked `new` (tone add) or `edit` (tone change); its target is the scope and the label (`global · size/XS`, `project ADEVT · bug`), and its fields are the ones the entry sets.
  - `delete` learns kind `label`, whose scope keys are optional, so `DELETE_TARGET_KEYS`' fixed key lists need a case for it.
  - Malformed input gives `null` (the card falls back to the summary line), as for every other tool.
- Prompt: name `save_labels` in `api/internal/service/assistant_prompt.tmpl`.
- Definition budget: the full set is at 26,414 of `maxDefinitionBytes` (26,500, `mcp/server_test.go`). Raise it by what this change adds, with ADEVT-703 noted beside it as ADEVT-644 is, and keep the new description and the `delete` additions tight.

## Tests

- **MCP handler tests** with `newFakeAPI` and `runTool`, fake replies copied from `labelResponse` (`api/internal/handler/label.go`). They cover:
  - the requests sent for each scope, create and edit
  - an edit sending only the given fields
  - an inherited label not being matched
  - two scope fields refused before any request
  - an oversized batch refused before any request
  - one failure not stopping the rest
  - the 403 messages
  - the `label` kind of `delete`, with its item count
- **Runner and unattended tests:** the existing consistency tests (`TestToolSets_*`, `TestDecideUnattended_ClassifiesEveryAssistantWriteTool`) pass once the new tool is in each list.
- **Card tests:** `web/src/utils/approvalBatch.test.ts` cases for `save_labels` rows and `delete` kind `label`, including the malformed-input cases; `web/src/utils/assistantToolset.test.ts` passes.
- **E2E:** one case in `test/e2e/tests/admin/assistant.spec.ts`, where the stub (`test/e2e/stubs/assistant/server.mjs`) proposes a `save_labels` call and the card shows its rows before approval.

## Docs

`docs/ARCHITECTURE.md` (the MCP server's tool list), `RELEASE_NOTES.md`, and `README.md` if it gives a tool count.

## Calls I made (correct any)

- Edits are explicit: `label` present means edit, absent means create. There's no upsert by name.
- A label is always named within a scope, never by a bare ID across scopes, so the tool always lists that scope first. This catches a wrong scope and gives the item count for deletes.
- The card shows a colour as its hex text, like any other field, with no colour swatch.
- `save_labels` is kept out of the `agent` set and refused for unattended runs.
- The definition budget is raised rather than other tools' descriptions shortened to make room.

## Left to the builder

- Wording of the tool description and result lines, within the budget.
- Whether the `delete` resolution shares code with `save_labels`' edit lookup (it should, if it's natural).
