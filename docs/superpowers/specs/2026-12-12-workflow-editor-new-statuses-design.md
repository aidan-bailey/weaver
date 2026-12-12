---
status: approved
item: ADEVT-869
---

# Workflow editor: new statuses and display names (ADEVT-869)

## Intent

The workflow editors can only pick statuses that some built-in workflow already has, and copy their
display names as they are. Dev Workflow (ADEVT-749) needs two statuses no workflow has (`triage`,
`design`) and two renamed ones (`in_progress` shown as Implement, `in_review` as Review), so today it
can only be made with a raw `POST /api/v1/admin/workflows`. This change lets an admin build it, and
workflows like it, in either editor.

## Goals

- Both editors (admin System Workflows, a project's Workflows tab) can add a new status with a name,
  display name and category.
- Both editors can change the display name of any selected status.
- Both editors can remove any selected status, including one the pool doesn't offer (today only a
  pool chip can deselect, so such a status can never be removed).
- A status created in one system workflow is offered in the pool of the next (the owner's choice (b)).
- Saving sends all of this to the API; an E2E test creates a workflow with a status no other
  workflow uses.

## Non-goals

- **How statuses are labelled across the web.** The web shows a status's translation before its
  `display_name`, so a renamed `in_progress` still reads In Progress on the board, list and sidebar.
  That is ADEVT-870; this change leaves the label rule alone.
- Reordering statuses (order stays selection order), changing a selected status's category, colours.
- Any change to what the create and update endpoints accept.

## Constraints

- No breaking API change. The pool change only widens a list.
- Every new UI string goes in `web/src/i18n/en.json` and the nine other locale files, translated.
- Vitest covers pure modules only; UI behaviour is covered by E2E.

## Approaches

1. **A shared status section, with the logic in a separate file (picked).** One
   component renders the status part of both modals; the draft logic lives in a pure module with
   unit tests. Each modal keeps its own save path, transitions section and (system only) the
   transition-action drop warnings.
2. **Copy the new UI into both modals.** Matches today's duplication, but the two copies drift
   and the logic stays untested.
3. **Merge the two modals into one editor.** Removes all duplication, but is a refactor of save
   handling and the drop-warnings flow that the item never asked for.

## The design

### API: a wider pool

`WorkflowRepository.ListAllStatuses` (`api/internal/repository/workflow.go`) reads statuses from
every system workflow (`w.project_id IS NULL`) instead of only the built-in ones
(`w.is_default = true`). Its `DISTINCT ON (ws.name)` prefers a built-in workflow's row
(`ORDER BY ws.name, w.is_default DESC, ws.position`), so Dev Workflow's Implement never replaces
In Progress as the pool's `in_progress`. Both pool endpoints (`GET /api/v1/admin/workflows/statuses`
and the project one) use it, so both editors see the change.

The project endpoint feeds more than the project editor (found in the whole-branch review; implementer's
ruling, open to the owner): the list pages' default open-status filter and status filter
(`useProjectItemsView`), the list page's bulk status move, the queue, watchlist and graph pages, and MCP's
`get_projects` and `find_items` status resolution. The wider pool is kept for them too. Once a project uses
Dev Workflow (ADEVT-754), its `triage` and `design` items would otherwise drop out of the default filter and
`find_items`. Statuses a project's workflows don't use already appear there today (ticket statuses in a
task-only project). The cost: more of them do, and a project-only status that shares its name with a later
custom system status takes that row's category in those views.

### Web: the logic module

`web/src/utils/workflowStatusDraft.ts`, pure, with `workflowStatusDraft.test.ts` beside it:

- turn a display name into a name: lower case, runs of anything but `a-z0-9` become one `_`, trimmed
  of `_` ("Needs Info" → `needs_info`);
- check a new status: name matches `^[a-z][a-z0-9_]*$` and is at most 50 characters; it is not
  already selected ("this workflow already has …"); it is not in the pool ("… already exists;
  select it above"); display name is non-empty after trimming; category is one of the four;
- add (appended at the end of the order), rename the display name, and remove (also drops the
  transitions that use it, and renumbers positions), as functions over the editor's draft state.

The save path refuses a selected status whose display name is empty.

### Web: the shared component

`WorkflowStatusesEditor` (a new file under `web/src/components/`), rendered by
`SystemWorkflowEditorModal` (`web/src/pages/SystemWorkflowsPage.tsx`) and `WorkflowEditorModal`
(`web/src/pages/ProjectWorkflowsPage.tsx`) in place of their status sections:

- the pool chips, as today (toggle on and off);
- the selected statuses in order, replacing today's read-only "Status order" badges: position, a
  display-name text box, the name read-only beside it, a category badge, and a remove button;
- a "New status" form: display name, name (filled from the display name as snake_case until the
  admin edits it), category select, and Add; a refused status shows why under the form.

### Tests

- Vitest for the logic module.
- One E2E spec covering both editors: each creates a workflow, through the UI, with a new status
  that only this run uses (a run-unique name) and a pool status with a changed display name, then
  reads the workflow back through the API and checks name, display name and category.
- Go: the existing workflow handler and service tests keep passing; the query change is checked
  against Postgres with `scripts/pg-scratch.sh`.

## Left to the builder

- Accessible names for the new controls (the E2E spec needs them), the exact layout and wording,
  and the component's file name and props.
- Whether the editor's transition selects show the draft display name or keep today's label rule
  (ADEVT-870 will settle the rule everywhere).
