# Workflow editor: new statuses and display names Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Both workflow editors can add a new status (name, display name, category), rename a selected status's display name and remove any selected status. The status pool offers every system workflow's statuses.

**Architecture:** One query change in `WorkflowRepository.ListAllStatuses` widens the pool, with built-in workflows winning name clashes. On the web, a pure module (`web/src/utils/workflowStatusDraft.ts`) holds the draft logic, and a shared `WorkflowStatusesEditor` component replaces the status section of both editor modals. Each modal keeps its own save path.

**Tech Stack:** Go + Postgres (`database/sql`), React + TanStack Query + i18next, Vitest, Playwright.

**Spec:** `docs/superpowers/specs/2026-12-12-workflow-editor-new-statuses-design.md`

## Global Constraints

- Prefix every commit message with `[ADEVT-869]`; never add a `Co-Authored-By` trailer (the commit hook rejects it). Stage by path (`git add <paths>`), never `-a`/`.`.
- Run Go, Node and npm through `nix develop -c …` (mise isn't installed here). Run builds, tests, lint and typecheck through `loom job run -d "<what>" --mem 3 -- …` **in the foreground** (E2E: `--mem 4`).
- A fresh worktree has no `web/node_modules`: the first web job runs `npm ci --no-audit --no-fund` first. Never run `npm ci` while a Docker E2E build is copying `web/`.
- No breaking API change: the create and update endpoints keep accepting exactly what they accept today.
- Every new UI string goes in `web/src/i18n/en.json` and all nine other locale files (`ar de es fr ja ko pt zh`), translated. A translation equal to the English one fails the `i18n completeness` suite unless the key is added to `SAME_VALUE_ALLOWED` in `web/src/i18n/i18n.test.ts` with its reason (as `labels.form.name` is for German "Name").
- Don't change how statuses are labelled outside the editor (ADEVT-870).
- Vitest covers pure modules only; the module must not import `@/api/client` directly or indirectly (import types with `import type`).

## Review Focus

1. **Editing a workflow that holds a status the pool doesn't offer** (a project workflow's own status): the status shows in the selected list and can be renamed and removed. Pinned by Task 4's project test.
2. **A selected status whose display name is cleared or only spaces:** save is refused with the status named, and the API never gets a blank display name. Pinned by Task 2 (`firstBlankDisplayName`) and Task 4's system test.
3. **A new status whose name is already a pool status** (for example "Done" → `done`): it's refused with "select it above" and nothing is added. Pinned by Task 2 and Task 4's system test.
4. **Removing a status that transitions use:** those transitions go too, or the API refuses the save. Pinned by Task 2 (`removeStatus`).
5. **A renamed built-in status in a system workflow** (`in_progress` shown as Implement): the pool keeps the built-in label. Pinned by Task 1's DB test and Task 4's system test.

---

### Task 1: The pool covers every system workflow

**Files:**
- Modify: `api/internal/repository/workflow.go:403-411` (`ListAllStatuses` query)
- Create: `api/internal/repository/workflow_db_test.go`

**Interfaces:**
- Produces: `GET /api/v1/admin/workflows/statuses` and `GET /api/v1/{ns}/projects/{key}/workflows/statuses` return one row per status name across all workflows with `project_id IS NULL`. The response shape is unchanged.

- [ ] **Step 1: Write the failing DB test** `TestDB_ListAllStatuses_EverySystemWorkflowBuiltInWins` in `workflow_db_test.go`. Use the package's DB-test header comment, as in `home_repo_db_test.go`. Use `db := dbtest.Migrated(t)`, `w := seedLabelWorld(t, db)` (for a project ID) and `repo := NewWorkflowRepository(db)`. Create the following with `repo.Create`:
  - system workflow "Dev Workflow" (`ProjectID: nil`, `IsDefault: false`) with statuses `backlog` "Backlog" todo 0, `triage` "Triage" todo 1, `in_progress` "Implement" in_progress 2;
  - then a second system workflow "Later Workflow" with `open` "Open" todo 0 and `triage` "Triage Later" todo 1;
  - a project workflow (`ProjectID: &w.P1`) "Project only" with `open` "Open" todo 0 and `project_only` "Project Only" in_progress 1.

  Then call `repo.ListAllStatuses(ctx)` and assert:
  - `triage` is present with `DisplayName == "Triage"` (the earlier workflow wins) and `Category == "todo"`;
  - `in_progress` has `DisplayName == "In Progress"` (the built-in seeded row wins over "Implement");
  - `project_only` is absent;
  - every name appears exactly once.

- [ ] **Step 2: Run it and watch it fail** on the `triage` assertion.

  Run: `loom job run -d "ADEVT-869 db tests" --mem 3 -- nix develop -c make test-db`
  Expected: FAIL in `TestDB_ListAllStatuses_EverySystemWorkflowBuiltInWins` (triage missing).

- [ ] **Step 3: Change the query.** Replace `WHERE w.is_default = true` with `WHERE w.project_id IS NULL`, and the inner `ORDER BY ws.name, ws.position` with `ORDER BY ws.name, w.is_default DESC, w.created_at, ws.position`. Keep the outer `ORDER BY position, name` and the scanned columns.

- [ ] **Step 4: Run the DB tests and the packages that use the pool.**

  Run: `loom job run -d "ADEVT-869 db tests" --mem 3 -- nix develop -c make test-db`
  Expected: PASS.
  Run: `loom job run -d "ADEVT-869 go tests" --mem 3 -- nix develop -c sh -c 'cd api && go vet ./internal/repository/ && go test ./internal/repository/ ./internal/service/ ./internal/handler/ -race'`
  Expected: PASS.

- [ ] **Step 5: Commit** `api/internal/repository/workflow.go` and `api/internal/repository/workflow_db_test.go`: `[ADEVT-869] Status pool: every system workflow, built-in rows first`.

---

### Task 2: The draft logic module

**Files:**
- Create: `web/src/utils/workflowStatusDraft.ts`
- Create: `web/src/utils/workflowStatusDraft.test.ts`

**Interfaces:**
- Produces (all exported from `@/utils/workflowStatusDraft`; no function mutates its input):

```ts
export type StatusCategory = 'todo' | 'in_progress' | 'done' | 'cancelled'
export const STATUS_CATEGORIES: readonly StatusCategory[] // ['todo', 'in_progress', 'done', 'cancelled']
export const MAX_STATUS_NAME_LENGTH = 50
export interface StatusDraft { name: string; display_name: string; category: StatusCategory; position: number }
export interface TransitionDraft { from_status: string; to_status: string; name: string }
export interface WorkflowDraft { statuses: StatusDraft[]; transitions: TransitionDraft[] }
export interface NewStatusInput { name: string; display_name: string; category: StatusCategory }
/** An i18n key under workflows.newStatus.* and its params. */
export interface DraftError { key: string; params?: Record<string, string> }

export function nameFromDisplayName(displayName: string): string
export function checkNewStatus(input: NewStatusInput, selected: readonly { name: string }[], pool: readonly { name: string }[]): DraftError | null
export function addStatus(draft: WorkflowDraft, input: NewStatusInput): WorkflowDraft
export function renameStatus(draft: WorkflowDraft, name: string, displayName: string): WorkflowDraft
export function removeStatus(draft: WorkflowDraft, name: string): WorkflowDraft
export function togglePoolStatus(draft: WorkflowDraft, status: { name: string; display_name: string; category: StatusCategory }): WorkflowDraft
export function firstBlankDisplayName(statuses: readonly StatusDraft[]): string | null
```

- [ ] **Step 1: Write the failing tests** in `workflowStatusDraft.test.ts`, one `describe` per function:
  - `nameFromDisplayName`: `'Needs Info'` → `'needs_info'`; `'  Peer   Review! '` → `'peer_review'`; `'Ünïcode Café'` → `'unicode_cafe'` (accents stripped); `'2nd Look'` → `'2nd_look'`; `''` → `''`.
  - `checkNewStatus` (the checks run in this order; the first failure is returned):
    - a valid input returns `null`;
    - display name `'   '` → `{ key: 'workflows.newStatus.displayNameRequired' }`;
    - names `''`, `'Bad'`, `'2nd_look'`, `'a-b'` and `'a'.repeat(51)` → `{ key: 'workflows.newStatus.nameInvalid' }`;
    - `'a'.repeat(50)` → `null`;
    - a name in `selected` → `{ key: 'workflows.newStatus.nameTaken', params: { name } }`, even when it's also in `pool`;
    - a name only in `pool` → `{ key: 'workflows.newStatus.nameInPool', params: { name } }`.
  - `addStatus`: appends with `position === statuses.length` and a trimmed display name (`'  Triage '` → `'Triage'`), leaves `transitions` unchanged, and leaves the input draft unchanged.
  - `renameStatus`: changes only the named status's `display_name`, to the raw text (`'Implement '` stays as is).
  - `removeStatus`: given `open`(0), `doing`(1), `done`(2) and transitions `open→doing`, `doing→done`, `open→done`, removing `doing` leaves `open`(0), `done`(1) and only `open→done`.
  - `togglePoolStatus`: adds an absent status, copying its `display_name` and `category`, at the end. For a present status it gives the same result as `removeStatus`.
  - `firstBlankDisplayName`: returns the `name` of the first status by `position` whose trimmed display name is empty, and `null` when there is none.

- [ ] **Step 2: Run them and watch them fail** (module missing).

  Run: `loom job run -d "ADEVT-869 vitest" --mem 3 -- nix develop -c sh -c 'cd web && npm ci --no-audit --no-fund && npx vitest run src/utils/workflowStatusDraft.test.ts'`
  Expected: FAIL, cannot resolve `./workflowStatusDraft`.

- [ ] **Step 3: Implement the module.**
  - `nameFromDisplayName`: `normalize('NFD')`, strip the `̀-ͯ` combining marks, lower-case, turn each run of characters outside `a-z0-9` into one `_`, then trim `_` from both ends.
  - Name rule: `/^[a-z][a-z0-9_]*$/` and length ≤ `MAX_STATUS_NAME_LENGTH`.
  - `removeStatus` sorts by position before it renumbers.

- [ ] **Step 4: Run the tests and lint.**

  Run: `loom job run -d "ADEVT-869 vitest" --mem 3 -- nix develop -c sh -c 'cd web && npx vitest run src/utils/workflowStatusDraft.test.ts && npx eslint src/utils/workflowStatusDraft.ts src/utils/workflowStatusDraft.test.ts'`
  Expected: PASS, no lint findings.

- [ ] **Step 5: Commit** both files: `[ADEVT-869] Workflow status draft logic: new, rename, remove, checks`.

---

### Task 3: The shared status editor in both modals

**Files:**
- Create: `web/src/components/workflows/WorkflowStatusesEditor.tsx`
- Modify: `web/src/pages/SystemWorkflowsPage.tsx` (`SystemWorkflowEditorModal`: drop the local `StatusDraft`/`TransitionDraft`, `toggleStatus` and the "Status Selection" block, lines ~316-327, 388-406, 600-641)
- Modify: `web/src/pages/ProjectWorkflowsPage.tsx` (`WorkflowEditorModal`: the same parts, lines ~952-963, 1015-1035, the status section near 1171-1210)
- Modify: `web/src/i18n/en.json` and `ar de es fr ja ko pt zh` `.json`; `web/src/i18n/i18n.test.ts` only if a translation must equal English

**Interfaces:**
- Consumes: everything Task 2 exports; `WorkflowStatus` from `@/api/workflows` (type-only import); `CATEGORY_COLORS` from `@/utils/workflowStatus`.
- Produces:

```ts
export function WorkflowStatusesEditor(props: {
  statuses: StatusDraft[]
  transitions: TransitionDraft[]
  pool: readonly WorkflowStatus[]
  onChange: (next: WorkflowDraft) => void
}): JSX.Element
```

- Accessible names the E2E spec (Task 4) relies on, with their English text:

| Control | Accessible name (en) | Key |
|---|---|---|
| Selected status's display-name text box | `Display name of {{name}}` (e.g. `Display name of open`) | `workflows.statusDisplayNameFor` |
| Selected status's remove button | `Remove {{name}}` | `workflows.removeStatus` |
| New-status display name input (`id="new-status-display-name"`) | `Display name` | `workflows.newStatus.displayName` |
| New-status name input (`id="new-status-name"`) | `Name` | `workflows.newStatus.name` |
| New-status category `Select` (`id="new-status-category"`) | `Category`; options labelled from the existing `global.categories.<category>` keys | `workflows.newStatus.category` |
| Add button | `Add status` | `workflows.newStatus.add` |

  Other new keys (en text): `workflows.newStatus.title` "New status"; `workflows.newStatus.displayNamePlaceholder` "e.g. Triage"; `workflows.newStatus.displayNameRequired` "Enter a display name."; `workflows.newStatus.nameInvalid` "Use lowercase letters, digits and _, starting with a letter (at most 50 characters)."; `workflows.newStatus.nameTaken` "This workflow already has a status named {{name}}."; `workflows.newStatus.nameInPool` "{{name}} already exists; select it above."; `workflows.displayNameRequired` "Give {{name}} a display name."

- [ ] **Step 1: Add the i18n keys** to `en.json` beside the other `workflows.*` keys, and to every other locale, translated. Then run the i18n suite.

  Run: `loom job run -d "ADEVT-869 i18n" --mem 3 -- nix develop -c sh -c 'cd web && npx vitest run src/i18n/i18n.test.ts'`
  Expected: PASS. If German "Name" fails as untranslated, add `'workflows.newStatus.name', // de: "Name" is the word there too` to `SAME_VALUE_ALLOWED`.

- [ ] **Step 2: Build `WorkflowStatusesEditor`.** Top to bottom:
  - **Pool chips:** exactly as the modals render them today (same markup, `aria-pressed`, label and `(category)` suffix; `test/e2e/tests/admin/transition-actions-ui.spec.ts` finds them by `/In Review/` and `pressed`). A click calls `togglePoolStatus`.
  - **Selected statuses:** shown when there are any, under the existing `workflows.statusOrder` heading, sorted by position. Each row has the position number, a display-name `<input>` with `aria-label` from `workflows.statusDisplayNameFor` (`onChange` → `renameStatus`), the name in a `<code>`, a `Badge` with `CATEGORY_COLORS[category]` and `t('global.categories.<category>')`, and a remove button with `aria-label` from `workflows.removeStatus` (`Trash2` icon, `removeStatus`).
  - **New status form:** under a `workflows.newStatus.title` sub-heading, with the three fields and **Add status**. Keep local state for display name, name, category (default `'todo'`), a `nameEdited` flag and the current `DraftError`. While `nameEdited` is false, each display-name change also sets name to `nameFromDisplayName(value)`; typing in the name field sets `nameEdited`. Add runs `checkNewStatus(input, statuses, pool)`. On an error it shows `t(error.key, error.params)` under the form (`text-sm text-red-600 dark:text-red-400`). Otherwise it calls `onChange(addStatus(...))` and resets the form, `nameEdited` included.

- [ ] **Step 3: Wire both modals.**
  - Import `StatusDraft`/`TransitionDraft` from the module.
  - Render `<WorkflowStatusesEditor statuses={statuses} transitions={transitions} pool={statusPool} onChange={(d) => { setStatuses(d.statuses); setTransitions(d.transitions) }} />` in place of the old status section, keeping its `workflows.selectStatuses` label above it.
  - In `handleSave`, after the `statusRequired` check, refuse with `t('workflows.displayNameRequired', { name })` when `firstBlankDisplayName(statuses)` returns a name.
  - Send `display_name: s.display_name.trim()`.
  - Leave the transition section and its label rule as they are.

- [ ] **Step 4: Run lint, typecheck and Vitest.**

  Run: `loom job run -d "ADEVT-869 web checks" --mem 3 -- nix develop -c sh -c 'cd web && npm run lint && npm run typecheck && npx vitest run'`
  Expected: PASS.

- [ ] **Step 5: Commit** the component, both pages and the locale files (plus `i18n.test.ts` if changed): `[ADEVT-869] Workflow editors: add, rename and remove statuses`.

---

### Task 4: E2E: both editors create a workflow with a new status

**Files:**
- Create: `test/e2e/tests/admin/workflow-editor-statuses.spec.ts` (under `admin/` because the system workflow it creates joins the global pool while it exists)
- Modify: `web/src/pages/ProjectWorkflowsPage.tsx` (the edit button's `aria-label`, step 2)
- Modify: `test/e2e/lib/api.ts`. Widen `WorkflowDetail.statuses` to `{ name: string; display_name: string; category: string; position: number }[]`, and give `listProjectWorkflows` the same `statuses` field in its return type. Only types change; existing callers are unaffected.

**Interfaces:**
- Consumes: Task 3's accessible names; `api.getWorkflow`, `api.listWorkflows`, `api.listSystemStatuses`, `api.deleteWorkflow`, `api.listProjectWorkflows`, `api.deleteProject`; `test`, `getAdminToken` from `../../lib/fixtures`; an admin-storage `adminTest`, built as in `transition-actions-ui.spec.ts`.

Use a run-unique suffix `const id = randomUUID().replace(/-/g, '').slice(0, 8)` (lower-case hex). Find the dialog with an unnamed `page.getByRole('dialog')` and check its title with `getByRole('heading', { name, exact: true })`. Find fields with `getByLabel(..., { exact: true })`.

- [ ] **Step 1: Write the system-editor test** `adminTest('the system editor creates a workflow with a new status and a renamed one', …)`, with `finally` deleting the workflow it created (look it up by name):
  1. Go to `/admin/workflows`, click **New Workflow**, and expect the heading `Create Workflow`. Fill `Workflow name` with `E2E New Status ${id}`.
  2. Click the pool chip `{ name: /^Open/, pressed: false }`, then fill `Display name of open` with `Ready`.
  3. Fill `Display name` with `Done` and click **Add status**. Expect the text `done already exists; select it above.` and no `Display name of done` box.
  4. Fill `Display name` with `Triage ${id}`. Expect `Name` to have the value `triage_${id}`. Select category `In progress` and click **Add status**. Expect `Display name of triage_${id}` to have the value `Triage ${id}`.
  5. Clear `Display name of open` and click **Create**. Expect the text `Give open a display name.` with the dialog still open. Fill `Ready` again and click **Create**. Expect the dialog to be hidden.
  6. Check through the API: the workflow's statuses equal `[{ name: 'open', display_name: 'Ready', category: 'todo', position: 0 }, { name: 'triage_' + id, display_name: 'Triage ' + id, category: 'in_progress', position: 1 }]` (compare those four fields). `api.listSystemStatuses` holds `triage_${id}`, and its `open` still reads `Open`.

- [ ] **Step 2: Write the project-editor test** `test('the project editor creates, renames and removes statuses', …)` with the `testUser`/`testProject` fixtures. In `finally`, call `api.deleteProject(request, testUser.token, testProject.key)` (admin specs must not leave projects that sort before "UI Table Project").
  1. Go to `/d/projects/${testProject.key}/workflows`, click **New Workflow**, and fill the name `E2E Project Statuses ${id}`.
  2. Click the pool chips for Open and Done. Click `Remove done` and expect the Done chip to show `pressed: false`.
  3. Fill `Display name` with `Peer Review`, then fill `Name` with `peer_${id}`. Fill `Display name` with `Peer Review ${id}` and expect `Name` to keep `peer_${id}`. Select `In progress` and click **Add status**.
  4. Click **Create** and expect the dialog to be hidden. Through `api.listProjectWorkflows`, the workflow's statuses are `open` todo 0 and `peer_${id}` "Peer Review ${id}" in_progress 1.
  5. Reopen it with its edit button and expect `Display name of peer_${id}` to have the value `Peer Review ${id}` (this status is not in the pool). Fill it with `Peer Check`, click **Save** and expect the dialog to be hidden. The API then shows the display name `Peer Check`.
  6. Reopen it, click `Remove peer_${id}` and click **Save**. The API shows only `open`.

  The project page's edit button (`ProjectWorkflowsPage.tsx`, the pencil `Button` that calls `openEditor(wf.id)`, near line 249) has no accessible name. Give it `aria-label={t('admin.workflows.editFor', { name: wf.name })}` as the system page does (an existing key, "Edit {{name}}"), and find it with `getByRole('button', { name: \`Edit ${wfName}\`, exact: true })`.

- [ ] **Step 3: Typecheck the spec.**

  Run: `nix develop -c sh -c 'web/node_modules/.bin/tsc --noEmit -p test/e2e 2>&1 | grep -E "workflow-editor-statuses|lib/api.ts" || echo clean'`
  Expected: `clean`. The tree has unrelated type errors elsewhere, so read only these files.

- [ ] **Step 4: Run the spec in its own Docker stack** (procedure: `docs/claude/e2e-one-spec-docker.md`; a spec under `tests/admin/` needs only `setup`). Write the sequence to a script in the scratchpad and run it as one job.

  Run: `loom job run -d "ADEVT-869 e2e spec" --mem 4 -- sh <scratchpad>/e2e-869.sh`, where the script does the following with `C="docker compose -f docker-compose.e2e.yml -p weaver-e2e-adevt869"`:
  - `$C build`
  - `$C up -d --wait api web worker mailpit loom-stub assistant-stub github-stub graphiti-stub ollama-stub`
  - `R="$C run --rm --no-deps -v /tmp/e2e-auth-adevt869:/e2e/.auth playwright"`
  - `$R --project=setup`
  - `$R --project=admin --no-deps tests/admin/workflow-editor-statuses.spec.ts tests/admin/transition-actions-ui.spec.ts tests/admin/workflows.spec.ts`

  Expected: all pass. Keep the stack up while iterating, and take it down with `$C down -v --rmi local --remove-orphans` at the end.

- [ ] **Step 5: Commit** the spec, `test/e2e/lib/api.ts` and `web/src/pages/ProjectWorkflowsPage.tsx`: `[ADEVT-869] E2E: both workflow editors create a workflow with a new status`.

---

### Final gates (after all tasks)

- `loom job run -d "ADEVT-869 make test" --mem 4 -- env GOFLAGS=-p=2 nix develop -c make test`: PASS.
- `loom job run -d "ADEVT-869 db tests" --mem 3 -- nix develop -c make test-db`: PASS.
- `loom job run -d "ADEVT-869 full e2e" --lock weaver-e2e --mem 4 -- nix develop -c make test-e2e`: PASS.
