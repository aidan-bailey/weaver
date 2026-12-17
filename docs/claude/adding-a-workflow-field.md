# Adding a workflow field

**Symptom:** a new top-level workflow setting (not a status or a transition) saves in one editor and not the other, comes back unset after a save, can be set but never cleared, is missing from `get_workflows` or an approval card, or is rejected by the assistant's `save_workflow` as an unknown key.

**Cause:** one workflow field passes through three languages and two Go modules (`api/`, `mcp/`, `web/`) that share no compiler, and the wire format has three states (absent, a value, cleared) that a `bool` or a plain string cannot hold. ADEVT-1465's `agent_moves_items` (bool, default false) and `merged_status` (a status key or none) are the worked example, and the places below are what that change touched.

**Rule:** list the places below against the field before the first edit, change each in one branch, and decide the clearing convention first.

## The clearing convention

On the wire, an absent key **keeps** the stored value, a `""` string **clears** it (`merged_status`), and Create reads `""` as none. A bool is written whenever it is present (`false` is a value, so the request type carries `*bool`). Both editors therefore **always send both fields**: `x || undefined` cannot clear a field, because `false` and `''` become an absent key that keeps the stored value. The read side answers `null` for an unset string, never `""`.

## Procedure

API (`api/`):
1. **Migration** through `make migrate-new` (model: `000114_workflow_agent_settings`): a column with a default or NULL, and the down file.
2. **Model:** the field on `model.Workflow` (`api/internal/model/workflow.go`) with its JSON tag (a nullable string is `*string`).
3. **Repository** (`api/internal/repository/workflow.go`): the column in `workflowColumns` (every read selects it), the INSERT, the scan, and **both** UPDATE statements, in `Update` and in `ReplaceStatusesAndTransitions` (an edit that sends statuses takes the second). A column missed in one saves in one editor path and reverts in the other.
4. **Service** (`api/internal/service/workflow.go`): the create input (a value), the update input (a pointer, nil keeps), the `""`-clears translation, and any rule over the write as it will stand (`checkMergedStatus` refuses a status the workflow's final statuses lack, and runs on a statuses replace as well as on a direct write). A rule that names a status also holds when the statuses change: removing the named status must fail the write, so the editor resets the choice first.
5. **Handler** (`api/internal/handler/workflow.go`): the create and update request DTOs, the list and detail response DTOs, and the admin routes and the project routes, which share the DTOs but have their own create and update code.
6. **Error key:** each new `model.NewKeyedError` key in every locale file under `web/src/i18n/` (`errors.workflow_merged_status_unknown`); the i18n completeness test fails a missing one.

MCP (`mcp/`, its own module):
7. `mcp/workflow_actions.go`: the field on `WorkflowDetail`, which `get_workflows` reads, and on the save body (pointer plus `omitempty`, so the tool can send absent). Add it to `Workflow` in `mcp/client.go`, the list type, only when a tool shows it from the list.
8. `mcp/tool_save_workflow.go`: the key in `saveWorkflowKeys` (an unlisted key is refused as unknown), the schema and the description; `mcp/tool_save_workflow_edit.go`: the field in the edit body and its change summary, or an edit drops it silently while a create saves it. `mcp/tool_get_workflows.go`: the field in the output.
9. **The definition size target.** The new schema grows the tool definitions; shorten descriptions to fit, and never raise `maxDefinitionBytes` (`mcp/server_test.go`) for this. Follow [`adding-an-mcp-tool.md`](adding-an-mcp-tool.md) for anything else a tool change touches.

Web (`web/`):
10. `web/src/api/workflows.ts`: the field on the workflow type and on the create and update inputs.
11. **Both editors**, `web/src/pages/SystemWorkflowsPage.tsx` and `web/src/pages/ProjectWorkflowsPage.tsx`, through `agentSettingsInput` (`web/src/utils/workflowSettings.ts`), so both send both fields on create and on edit. A field that depends on the statuses (the merged status) passes through `keptMergedStatus` whenever the form's statuses change.
12. **The assistant's approval card:** `SAVE_KEYS` in `web/src/utils/workflowApproval.ts` must equal the MCP's `saveWorkflowKeys` (a key one side lacks makes the card read the save as something else, or not at all; `TestSaveWorkflowKeys_MatchTheApprovalCardsSaveKeys` in `mcp/` fails on a difference), and `web/src/components/assistant/WorkflowApproval.tsx` draws a row per field, "cleared" for `''`.
13. Strings in every locale file: the editor label and hint, the detail view, the card row, and any message.

Docs: the workflow section of `docs/ARCHITECTURE.md` (the column, the wire convention and what the field does).

Tests: a handler test per request shape (absent keeps, a value sets, `""` clears, an unknown status is 400) on the admin and the project routes, `TestDB_*` for the repository's SQL, an MCP test of `save_workflow` and `get_workflows`, Vitest for `workflowApproval` and `workflowSettings`, and an E2E spec that saves through the editor, reloads and clears (model: `test/e2e/tests/admin/workflows.spec.ts`, "Admin workflow editor: agent settings"). `test/e2e/lib/api.ts` carries the field on `CreateWorkflowInput` and `WorkflowDetail`, so a spec can set it up and read it back.

## Traps

- **Built-in workflows list before Task Workflow.** The list is ordered `is_default DESC, name`, so a spec or a page that takes the first workflow gets the first built-in by name, which is "Superpowers Workflow", not "Task Workflow"; that holds because every built-in is a default today, and a non-default workflow lists after all of them whatever its name. The server's pick of a new project's default (`pickDefaultWorkflow` in `api/internal/service/project.go`) and the web's `pickDefaultWorkflow` (`web/src/utils/workflowSettings.ts`) prefer Task Workflow, then a built-in whose sessions do not move items; a spec picks `'Task Workflow'` by name, as `test/e2e/tests/workitems/dependencies-api.spec.ts` does.
- **A seeded workflow is created once.** The seed skips a name that exists, so a change to a seeded default reaches only new installs; an existing install needs a migration, as the skill's seed (`000115`) is.
- **`api/CLAUDE.md` is at its size budget.** A rule for a new field goes in this guide and `docs/claude/INDEX.md`, not in a package `CLAUDE.md`.

## What the gates won't tell you

No gate walks this list (the key lists of the approval card and the tool excepted, item 12). A column missed in one UPDATE, an editor that sends `undefined` for a cleared field, and a project route that lacks the field all compile and pass their own package's tests. Only the E2E editor spec's save, reload and clear catches the editors, and nothing catches the project route but a handler test written for it; read the list against the diff.
