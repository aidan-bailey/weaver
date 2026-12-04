# Agentic Actions UI Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** An admin page per system workflow to configure the agentic actions on its transitions, plus a warning in the workflow editor before a save drops transitions that have actions.

**Architecture:**
- A pure rules module mirrors the server's validation for instant feedback.
- TanStack Query hooks fan out one `GET …/actions` per transition, and the counts come from those lists.
- A new route page `/admin/workflows/:workflowId/actions` lists the transitions, with a modal form for creating and editing actions.
- `SystemWorkflowEditorModal` reuses the same lists to warn before a save drops actions.
- No backend change.

**Tech Stack:** React 19, TypeScript, TanStack Query 5.90, i18next 25 / react-i18next 16, Tailwind, lucide-react, Vitest (no DOM), Playwright.

**Spec:** `docs/superpowers/specs/2026-12-04-agentic-actions-ui-design.md`

## Global Constraints

- **Strings:** every UI string is read through `const { t } = useTranslation()`.
- **Locales:** every new key goes in all 9 locale files, `web/src/i18n/{ar,de,en,es,fr,ja,ko,pt,zh}.json` (flat dotted keys), in the same task that adds it to `en.json`.
  - A translation that is legitimately identical to English needs its key added to `SAME_VALUE_ALLOWED` in `web/src/i18n/i18n.test.ts`, with the reason in a comment.
  - Plural keys use `_one`/`_other` and include `{{count}}`.
- **Braces:** a placeholder token (`{{title}}` and the like) is never part of a translation string. Render tokens as JSX text. Help text that shows braces receives them as variables (`t(key, { open: '{{', close: '}}' })`); i18next 25 does not re-interpolate variable values.
- **API errors:** show them with `getLocalizedError(err, t, '<fallback key>')` from `web/src/utils/apiError.ts`, never with `err.message`.
- **Destructive actions:** confirm them in a `<Modal>` (`web/src/components/ui/Modal.tsx`), never with `window.confirm`.
- **Success feedback:** an inline green `<Check>` (lucide) driven by a `savedId` state that is cleared by `setTimeout` after 2000 ms. No toasts.
- **Tooltips:** use `Tooltip` (`web/src/components/ui/Tooltip.tsx`), never a native `title`. Every icon-only button has an `aria-label`.
- **Errored queries:** a component observing a query stays mounted while it is in error. Change what it renders; never swap it for a spinner.
- **Client-free modules:** `web/src/api/transitionActionTypes.ts` and `web/src/utils/transitionActions.ts` must never import `@/api/client`, directly or through another import (Vitest throws on import).
- **Lint:** `npm run lint` in `web/` stays clean, with no `eslint-disable` comments.
- **E2E locators** (`test/e2e/CLAUDE.md`):
  - find a dialog with an unnamed `getByRole('dialog')` and check its title with `getByRole('heading', { name, exact: true })`;
  - find fields with `getByLabel(…, { exact: true })`, except a `requiredMarker` field, which uses `getByRole('textbox', { name, exact: true })`;
  - find switches by name.
- **Commits:**
  - The message starts with `[ADEVT-118]` and has no `Co-Authored-By` trailer (the repo's commit hook rejects it).
  - Stage by path (`git add <paths>`), never `git add -A`, `git add .` or `git commit -a`.
- **Tooling:**
  - mise is absent on this machine, so run toolchain commands through `nix develop -c` from the worktree root.
  - Builds, lints, typechecks and test runs go through `loom job run -d "<what>" -- <cmd>`.
  - `web/node_modules` is absent until the first `npm ci`.
- **Commands used below:**
  - `WEB(x)` = `loom job run -d "<what>" -- nix develop -c sh -c 'cd web && x'`.
  - `E2E(spec…)` = `loom job run -d "<what>" -- sh /tmp/adevt118-e2e.sh <spec…>`. The script is written in Task 2.

## Review Focus

1. **Double clicks on Move up/Move down.** Two `PUT …/order` calls built from the same stale list mean the second gets a 400 `transition_action_reorder_mismatch`. Expected:
   - both move buttons in the section are disabled while a reorder is pending;
   - the list refetches on settle, so an error leaves the true order on screen next to the error notification.
   Pinned in Task 3 (the disabled state and `onSettled` invalidation).
2. **An unknown workflow ID or a project workflow in the URL.** Expected: a message and the back link, never an endless spinner. Pinned in Task 2 by the E2E test with a random UUID; the `project_id` branch is in the same component.
3. **Escape or a backdrop click on a form with edits.** Expected: the form stays open with the text kept. Pinned in Task 4's E2E test ("Escape keeps a dirty form open").
4. **The editor opened before the action lists load, or with one that failed.** Expected:
   - Save is disabled while the lists load;
   - a dropped transition whose count is unknown is still listed in the warning, as "could not be checked".
   Pinned by `dropWarnings` in Task 1 and the disabled Save in Task 5.
5. **A whitespace-only prompt.** Expected: for start and prompt actions it is "prompt required" (the server stores a blank prompt as none); for an end action it saves as no prompt. Pinned by the `promptError` Vitest in Task 1 and the end-action step in Task 4's E2E test.

---

### Task 1: Pure rules module

**Files:**
- Create: `web/src/api/transitionActionTypes.ts`
- Create: `web/src/utils/transitionActions.ts`
- Test: `web/src/utils/transitionActions.test.ts`

**Interfaces:**
- Produces, in `web/src/api/transitionActionTypes.ts` (types only):
  ```ts
  export type TransitionActionType = 'start_session' | 'prompt_session' | 'end_session'
  export type SessionPolicy = 'new' | 'reuse' | 'reuse_or_new' | 'end'
  export type ContextField = 'title' | 'description' | 'comments' | 'repositories' | 'relations' | 'labels' | 'sub_items'
  export interface TransitionAction {
    id: string; transition_id: string; action_type: TransitionActionType; prompt: string | null
    context_fields: ContextField[]; session_policy: SessionPolicy; post_output_as_comment: boolean
    enabled: boolean; position: number; created_by: string | null; created_at: string; updated_at: string
  }
  export interface TransitionActionInput {
    action_type: TransitionActionType; prompt?: string | null; context_fields?: ContextField[]
    session_policy?: SessionPolicy; post_output_as_comment?: boolean; enabled?: boolean
  }
  export type TransitionActionPatch = Partial<TransitionActionInput>
  ```
- Produces, in `web/src/utils/transitionActions.ts`:
  ```ts
  export const ACTION_TYPES: readonly TransitionActionType[]
  export const CONTEXT_FIELDS: readonly ContextField[]
  export const ITEM_PLACEHOLDERS: readonly string[]   // display_id … url
  export const PLACEHOLDERS: readonly string[]        // CONTEXT_FIELDS then ITEM_PLACEHOLDERS
  export const MAX_PROMPT_LENGTH = 20000
  export const POLICIES_BY_TYPE: Readonly<Record<TransitionActionType, readonly SessionPolicy[]>>
  export function defaultPolicy(type: TransitionActionType): SessionPolicy
  export function policyAfterTypeChange(type: TransitionActionType, current: SessionPolicy): SessionPolicy
  export function promptRequired(type: TransitionActionType): boolean
  export function promptLength(prompt: string): number
  export type PromptProblem = { kind: 'malformed' } | { kind: 'unknown'; name: string }
  export type PromptError = { kind: 'required' } | { kind: 'too_long' } | PromptProblem
  export function validatePrompt(prompt: string): PromptProblem | null
  export function promptError(type: TransitionActionType, prompt: string): PromptError | null
  export function placeholdersUsed(prompt: string): string[]
  export function untickedContextFields(prompt: string, ticked: readonly string[]): ContextField[]
  export function insertPlaceholder(text: string, selStart: number, selEnd: number, name: string): { text: string; cursor: number }
  export function moveId<T>(ids: readonly T[], index: number, delta: -1 | 1): T[]
  export interface TransitionPair { from_status: string; to_status: string }
  export function droppedTransitions<T extends TransitionPair>(original: readonly T[], drafts: readonly TransitionPair[]): T[]
  export interface DropWarning<T> { transition: T; count: number | null }
  export function dropWarnings<T extends TransitionPair & { id: string }>(
    original: readonly T[], drafts: readonly TransitionPair[], counts: Readonly<Record<string, number | undefined>>,
  ): DropWarning<T>[]
  ```

- [ ] **Step 1: Write the failing test** `web/src/utils/transitionActions.test.ts`

```ts
import { describe, it, expect } from 'vitest'
import {
  ACTION_TYPES, CONTEXT_FIELDS, PLACEHOLDERS, MAX_PROMPT_LENGTH, POLICIES_BY_TYPE,
  defaultPolicy, policyAfterTypeChange, promptRequired, promptLength, validatePrompt, promptError,
  placeholdersUsed, untickedContextFields, insertPlaceholder, moveId, droppedTransitions, dropWarnings,
} from './transitionActions'

describe('rule tables', () => {
  it('match the server lists in api/internal/model/transition_action.go', () => {
    expect(ACTION_TYPES).toEqual(['start_session', 'prompt_session', 'end_session'])
    expect(CONTEXT_FIELDS).toEqual(['title', 'description', 'comments', 'repositories', 'relations', 'labels', 'sub_items'])
    expect(PLACEHOLDERS).toEqual([...CONTEXT_FIELDS, 'display_id', 'type', 'status', 'priority', 'from_status', 'to_status', 'project_key', 'url'])
    expect(MAX_PROMPT_LENGTH).toBe(20000)
    expect(POLICIES_BY_TYPE).toEqual({
      start_session: ['new', 'reuse_or_new'],
      prompt_session: ['reuse', 'reuse_or_new'],
      end_session: ['end'],
    })
  })

  it('defaults the policy and keeps it across type changes only when still allowed', () => {
    expect(defaultPolicy('start_session')).toBe('reuse_or_new')
    expect(defaultPolicy('prompt_session')).toBe('reuse_or_new')
    expect(defaultPolicy('end_session')).toBe('end')
    expect(policyAfterTypeChange('prompt_session', 'reuse_or_new')).toBe('reuse_or_new')
    expect(policyAfterTypeChange('prompt_session', 'new')).toBe('reuse_or_new')
    expect(policyAfterTypeChange('start_session', 'reuse')).toBe('reuse_or_new')
    expect(policyAfterTypeChange('start_session', 'end')).toBe('reuse_or_new')
    expect(policyAfterTypeChange('end_session', 'new')).toBe('end')
  })

  it('requires a prompt for start and prompt actions only', () => {
    expect(promptRequired('start_session')).toBe(true)
    expect(promptRequired('prompt_session')).toBe(true)
    expect(promptRequired('end_session')).toBe(false)
  })
})

describe('promptLength', () => {
  it('counts code points, as the server counts runes', () => {
    expect(promptLength('abc')).toBe(3)
    expect(promptLength('a😀b')).toBe(3)
  })
})

describe('validatePrompt', () => {
  it.each([
    'plain text',
    'single {braces} are text',
    '{{title}}',
    '{{ title }} and {{\tdisplay_id\n}}',
    'Work on {{display_id}}: {{title}}',
  ])('accepts %j', (prompt) => {
    expect(validatePrompt(prompt)).toBeNull()
  })

  it.each([
    ['{{}}', ''],
    ['{{ nope }}', 'nope'],
    ['{{Title}}', 'Title'],
    ['style={{color: red}}', 'color: red'],
    ['{{nope}} {{also}}', 'nope'],
  ])('flags %j as the unknown placeholder %j', (prompt, name) => {
    expect(validatePrompt(prompt)).toEqual({ kind: 'unknown', name })
  })

  it.each(['stray }} here', 'open {{title', '{{a{b}}', '{{ti}tle}}', '{{{title}}}', '{{title}} }}'])(
    'flags %j as malformed',
    (prompt) => {
      expect(validatePrompt(prompt)).toEqual({ kind: 'malformed' })
    },
  )
})

describe('promptError', () => {
  it('needs a non-blank prompt for start and prompt actions', () => {
    expect(promptError('start_session', '')).toEqual({ kind: 'required' })
    expect(promptError('prompt_session', '  \n ')).toEqual({ kind: 'required' })
    expect(promptError('end_session', '')).toBeNull()
    expect(promptError('end_session', '   ')).toBeNull()
  })

  it('checks the length, in code points, before placeholders', () => {
    expect(promptError('end_session', 'a'.repeat(20000))).toBeNull()
    expect(promptError('end_session', 'a'.repeat(20001))).toEqual({ kind: 'too_long' })
    expect(promptError('start_session', '😀'.repeat(20000))).toBeNull()
    expect(promptError('start_session', '{{nope}}' + 'a'.repeat(20000))).toEqual({ kind: 'too_long' })
  })

  it('reports placeholder problems', () => {
    expect(promptError('start_session', '{{nope}}')).toEqual({ kind: 'unknown', name: 'nope' })
    expect(promptError('end_session', 'x }}')).toEqual({ kind: 'malformed' })
  })
})

describe('placeholders and context fields', () => {
  it('lists the known placeholders used, once each, in first-use order', () => {
    expect(placeholdersUsed('{{title}} {{ comments }} {{title}} {{nope}} {{url}}')).toEqual(['title', 'comments', 'url'])
  })

  it('finds context-field placeholders that are not ticked', () => {
    expect(untickedContextFields('{{title}} {{ comments }} {{url}}', ['title'])).toEqual(['comments'])
    expect(untickedContextFields('{{url}} {{display_id}}', [])).toEqual([])
  })

  it('inserts a placeholder at the cursor or over the selection', () => {
    expect(insertPlaceholder('Work on ', 8, 8, 'display_id')).toEqual({ text: 'Work on {{display_id}}', cursor: 22 })
    expect(insertPlaceholder('Hello NAME!', 6, 10, 'title')).toEqual({ text: 'Hello {{title}}!', cursor: 15 })
  })
})

describe('moveId', () => {
  it('moves one id and leaves the input alone', () => {
    const ids = ['a', 'b', 'c']
    expect(moveId(ids, 0, 1)).toEqual(['b', 'a', 'c'])
    expect(moveId(ids, 2, -1)).toEqual(['a', 'c', 'b'])
    expect(moveId(ids, 0, -1)).toEqual(['a', 'b', 'c'])
    expect(moveId(ids, 2, 1)).toEqual(['a', 'b', 'c'])
    expect(ids).toEqual(['a', 'b', 'c'])
  })
})

describe('dropped transitions', () => {
  const original = [
    { id: 't1', from_status: 'open', to_status: 'in_progress' },
    { id: 't2', from_status: 'in_progress', to_status: 'in_review' },
    { id: 't3', from_status: 'in_review', to_status: 'done' },
  ]

  it('finds the transitions whose from→to pair no draft keeps', () => {
    // a status unticked: its transitions are gone from the drafts
    expect(droppedTransitions(original, [original[0]]).map((t) => t.id)).toEqual(['t2', 't3'])
    // a row's "to" changed: the old pair is dropped though the row remains
    const changed = [{ from_status: 'open', to_status: 'done' }, original[1], original[2]]
    expect(droppedTransitions(original, changed).map((t) => t.id)).toEqual(['t1'])
    // same pairs in another order: nothing dropped
    expect(droppedTransitions(original, [...original].reverse())).toEqual([])
  })

  it('warns for dropped transitions with actions, or whose count is unknown', () => {
    const drafts = [original[0]]
    expect(dropWarnings(original, drafts, { t1: 2, t2: 0, t3: undefined })).toEqual([
      { transition: original[2], count: null },
    ])
    expect(dropWarnings(original, drafts, { t1: 2, t2: 1, t3: 3 })).toEqual([
      { transition: original[1], count: 1 },
      { transition: original[2], count: 3 },
    ])
    expect(dropWarnings(original, original, { t1: 2, t2: 1, t3: 3 })).toEqual([])
  })
})
```

- [ ] **Step 2: Install web deps, then run the test and see it fail**

Run: `WEB(npm ci)`, then `WEB(npx vitest run src/utils/transitionActions.test.ts)`
Expected: FAIL, failed to resolve `./transitionActions`.

- [ ] **Step 3: Write `web/src/api/transitionActionTypes.ts`** with the types in the Interfaces block. It has no imports.

- [ ] **Step 4: Implement `web/src/utils/transitionActions.ts`** with the signatures in the Interfaces block. It imports only `import type { … } from '@/api/transitionActionTypes'`.
  - `promptLength` is `Array.from(prompt).length`.
  - `promptError` checks in the server's order: blank after `trim()` (then `required` if `promptRequired`, else `null`), then `too_long`, then `validatePrompt`. The length check uses the untrimmed prompt.
  - `placeholdersUsed` matches `/\{\{([^{}]*)\}\}/g`, trims each match, and keeps names in `PLACEHOLDERS`.
  - `validatePrompt` follows `validatePromptTemplate` (`api/internal/service/transition_action.go`) step for step:

```ts
export function validatePrompt(prompt: string): PromptProblem | null {
  let rest = prompt
  for (;;) {
    const open = rest.indexOf('{{')
    const text = open >= 0 ? rest.slice(0, open) : rest
    if (text.includes('}}')) return { kind: 'malformed' }
    if (open < 0) return null
    rest = rest.slice(open + 2)
    const end = rest.indexOf('}}')
    if (end < 0 || /[{}]/.test(rest.slice(0, end))) return { kind: 'malformed' }
    const name = rest.slice(0, end).trim()
    if (!PLACEHOLDERS.includes(name)) return { kind: 'unknown', name }
    rest = rest.slice(end + 2)
  }
}
```

- [ ] **Step 5: Run the test and see it pass**

Run: `WEB(npx vitest run src/utils/transitionActions.test.ts)`
Expected: PASS, all tests.

- [ ] **Step 6: Commit**

```bash
git add web/src/api/transitionActionTypes.ts web/src/utils/transitionActions.ts web/src/utils/transitionActions.test.ts
git commit -m "[ADEVT-118] Mirror the transition action rules on the client"
```

---

### Task 2: Data layer and the agentic actions page (read-only)

**Files:**
- Create: `web/src/api/transitionActions.ts`
- Create: `web/src/hooks/useTransitionActions.ts`
- Create: `web/src/utils/workflowStatus.ts`
- Create: `web/src/components/transitionActions/TransitionBadges.tsx`
- Create: `web/src/components/transitionActions/TransitionActionsSection.tsx`
- Create: `web/src/components/transitionActions/TransitionActionRow.tsx`
- Create: `web/src/pages/SystemWorkflowActionsPage.tsx`
- Modify: `web/src/App.tsx:83` (add the route after `workflows`)
- Modify: `web/src/pages/SystemWorkflowsPage.tsx`:
  - lines 23-28: delete `CATEGORY_COLORS` and import it from `@/utils/workflowStatus`;
  - lines 116-127: add the entry link before View.
- Modify: `web/src/i18n/*.json` (9 files)
- Create: `test/e2e/tests/admin/transition-actions-ui.spec.ts`
- Create (scratch, outside the repo): `/tmp/adevt118-e2e.sh`

**Interfaces:**
- Consumes: the Task 1 types.
- Produces:
  ```ts
  // web/src/api/transitionActions.ts: re-exports the Task 1 types, plus
  listTransitionActions(workflowId: string, transitionId: string): Promise<TransitionAction[]>
  createTransitionAction(workflowId: string, transitionId: string, input: TransitionActionInput): Promise<TransitionAction>
  updateTransitionAction(workflowId: string, transitionId: string, actionId: string, patch: TransitionActionPatch): Promise<TransitionAction>
  deleteTransitionAction(workflowId: string, transitionId: string, actionId: string): Promise<void>
  reorderTransitionActions(workflowId: string, transitionId: string, actionIds: string[]): Promise<TransitionAction[]>
  // paths: `/admin/workflows/${workflowId}/transitions/${transitionId}/actions` [`/${actionId}` | `/order`], responses `{ data }`

  // web/src/hooks/useTransitionActions.ts
  transitionActionsKey(workflowId: string, transitionId: string): readonly ['workflows', string, 'transitions', string, 'actions']
  useTransitionActionLists(workflowId: string, transitionIds: readonly string[]):
    { lists: Record<string, TransitionAction[] | undefined>; failed: ReadonlySet<string>; isLoading: boolean }
  useCreateTransitionAction(workflowId: string)    // mutate({ transitionId, input })
  useUpdateTransitionAction(workflowId: string)    // mutate({ transitionId, actionId, patch })
  useDeleteTransitionAction(workflowId: string)    // mutate({ transitionId, actionId })
  useReorderTransitionActions(workflowId: string)  // mutate({ transitionId, actionIds })
  // every mutation invalidates transitionActionsKey(workflowId, transitionId) in onSettled

  // web/src/utils/workflowStatus.ts (pure)
  export const CATEGORY_COLORS: Record<string, 'blue' | 'indigo' | 'green' | 'gray'>
  export function statusLabel(t: TFunction, name: string, statuses: readonly { name: string; display_name: string }[]): string
  export function transitionLabel(t: TFunction, from: string, to: string, statuses: readonly { name: string; display_name: string }[]): string // `${from} → ${to}`

  // components
  TransitionBadges({ from, to, statuses }: { from: string; to: string; statuses: readonly WorkflowStatus[] })
  TransitionActionsSection(props: {
    workflowId: string; transition: WorkflowTransition; statuses: readonly WorkflowStatus[]
    actions: TransitionAction[] | undefined; failed: boolean; savedId: string | null
  })   // Tasks 3 and 4 add callback props
  TransitionActionRow(props: { action: TransitionAction; index: number; saved: boolean })   // Task 3 adds controls
  ```

**en.json keys (translate into the 8 other locales in the same commit):**

| Key | English |
|---|---|
| `admin.workflowActions.open` | Agentic actions |
| `admin.workflowActions.openFor` | Agentic actions for {{name}} |
| `admin.workflowActions.back` | Workflows |
| `admin.workflowActions.title` | Agentic actions — {{name}} |
| `admin.workflowActions.description` | Run agent actions when an item moves between statuses. Each transition's actions run in order. |
| `admin.workflowActions.loadError` | Couldn't load this workflow. |
| `admin.workflowActions.projectWorkflow` | Agentic actions can only be set on system-wide workflows. |
| `admin.workflowActions.noTransitions` | This workflow has no transitions. Add some in the workflow editor first. |
| `admin.workflowActions.count_one` / `_other` | {{count}} action / {{count}} actions |
| `admin.workflowActions.loadActionsError` | Couldn't load this transition's actions. |
| `admin.workflowActions.noActions` | No actions on this transition yet. |
| `admin.workflowActions.types.start_session` / `.prompt_session` / `.end_session` | Start session / Prompt session / End session |
| `admin.workflowActions.policies.new` / `.reuse` / `.reuse_or_new` / `.end` | New session / Reuse session / Reuse or new / End |
| `admin.workflowActions.noPrompt` | No prompt |
| `admin.workflowActions.fieldCount_one` / `_other` | {{count}} context field / {{count}} context fields |
| `admin.workflowActions.postsComment` | Posts a comment |
| `admin.workflowActions.off` | Off |

- [ ] **Step 1: Write the E2E runner** `/tmp/adevt118-e2e.sh`, following `docs/claude/e2e-one-spec-docker.md` with its own compose project:

```sh
#!/bin/sh
set -eu
cd /tb/Source/Personal/weaver/.loom/worktrees/aidanb/adevt-118-agentic-workflow-cr_18ee037244ddd857
C="docker compose -f docker-compose.e2e.yml -p weaver-e2e-adevt118"
trap '$C down -v --rmi local --remove-orphans >/dev/null 2>&1 || true' EXIT
$C build
$C up -d --wait api web worker mailpit loom-stub assistant-stub github-stub
mkdir -p /tmp/e2e-auth-adevt118 && chmod 777 /tmp/e2e-auth-adevt118
R="$C run --rm --no-deps -v /tmp/e2e-auth-adevt118:/e2e/.auth playwright"
$R --project=setup
$R --project=admin --no-deps "$@"
```

- [ ] **Step 2: Write the failing E2E tests** in `test/e2e/tests/admin/transition-actions-ui.spec.ts`. The spec's shared scaffolding:
  - Copy `adminTest` = `base.extend({ storageState })` with the admin token from `test/e2e/tests/admin/workflows.spec.ts:7-20`. Keep `base` for the non-admin test.
  - `STATUSES`: open/Open/todo/0, in_progress/In Progress/in_progress/1, in_review/In Review/in_progress/2, done/Done/done/3.
  - `createExampleWorkflow(request)` creates the workflow `E2E Agentic UI ${randomUUID().slice(0, 8)}` with these statuses and the transitions open→in_progress "Start Work", in_progress→in_review "Submit for Review" and in_review→done "Approve", and returns `api.getWorkflow`.
  - `tid(wf, from, to)` looks up a transition's ID.
  - `section(page, from, to)` = `page.getByRole('region', { name: \`${from} → ${to}\`, exact: true })`.
  - `expand(section)` clicks `section.locator('button[aria-expanded]')`.
  - Every test deletes its workflow in `finally` with `api.deleteWorkflow`.

```ts
adminTest('admin opens a workflow\'s agentic actions and sees every transition with its count', async ({ page, request }) => {
  // seed: one start_session action ('Start {{display_id}}') on open→in_progress, through api.createTransitionAction
  await page.goto(`${BASE_URL}/admin/workflows`)
  await page.getByRole('link', { name: `Agentic actions for ${wf.name}`, exact: true }).click()
  await expect(page).toHaveURL(new RegExp(`/admin/workflows/${wf.id}/actions$`))
  await expect(page.getByRole('heading', { name: `Agentic actions — ${wf.name}`, exact: true })).toBeVisible()
  await expect(section(page, 'Open', 'In Progress')).toContainText('1 action')
  await expect(section(page, 'In Progress', 'In Review')).toContainText('0 actions')
  await expect(section(page, 'In Review', 'Done')).toContainText('0 actions')
  const s = section(page, 'Open', 'In Progress'); await expand(s)
  await expect(s.getByRole('listitem')).toHaveCount(1)
  await expect(s.getByRole('listitem').first()).toContainText('Start session')
  await expect(s.getByRole('listitem').first()).toContainText('Start {{display_id}}')
  const empty = section(page, 'In Review', 'Done'); await expand(empty)
  await expect(empty.getByText('No actions on this transition yet.')).toBeVisible()
})

adminTest('an unknown workflow shows an error instead of a spinner', async ({ page }) => {
  await page.goto(`${BASE_URL}/admin/workflows/${randomUUID()}/actions`)
  await expect(page.getByText("Couldn't load this workflow.")).toBeVisible()
})

base('a non-admin is sent away from the agentic actions page', async ({ page }) => {
  await page.goto(`${BASE_URL}/admin/workflows/${randomUUID()}/actions`)
  await expect(page).toHaveURL(/\/projects/)
  await expect(page.getByRole('heading', { name: /^Agentic actions/ })).toHaveCount(0)
})
```

- [ ] **Step 3: Run the spec and see it fail**

Run: `E2E(tests/admin/transition-actions-ui.spec.ts)`
Expected: the two admin tests FAIL (no link, no page). The non-admin test may already pass, because `AdminRoute` covers every `/admin/*` path.

- [ ] **Step 4: Implement the API client, the hooks and `workflowStatus.ts`** with the Interfaces block's signatures.
  - The API calls follow `web/src/api/workflows.ts` (`api` from `./client`, `DataResponse<T>`).
  - `useTransitionActionLists` uses `useQueries`, with `enabled: !!workflowId`.

- [ ] **Step 5: Implement the page and its components.**
  - **`App.tsx`:** add `<Route path="workflows/:workflowId/actions" element={<SystemWorkflowActionsPage />} />` inside the `/admin` route.
  - **The page** reads `useParams().workflowId`, `useWorkflow(workflowId)` and `useTransitionActionLists(workflowId, transitions.map(t => t.id))`.
  - **Header:** the root `div` is `max-w-3xl mx-auto space-y-6`, like the list page. A `Link` back to `/admin/workflows` (with `ArrowLeft`) sits above a `sticky-page-header` block, which holds an `h2` with the `title` text and the `description`.
  - **States:**
    - loading: a `Spinner`;
    - `isError`: `loadError`;
    - `workflow.project_id`: `projectWorkflow`;
    - no transitions: `noTransitions`.
    In every one of these states the header and back link stay rendered.
  - **One `TransitionActionsSection` per transition**, in the workflow's order.
  - **`TransitionActionsSection`** renders a `<section aria-label={transitionLabel(…)}>`. Its header `button` has `aria-expanded` and toggles local `open` state (collapsed at first) and shows:
    - `TransitionBadges`;
    - the transition `name` in grey;
    - right-aligned, the `count` text, a small `Spinner` while `actions` is undefined, or `loadActionsError` when `failed`.
    When open, it shows a `<ul>` of `TransitionActionRow`s sorted by `position`, or `noActions`.
  - **`TransitionActionRow`** renders an `<li>` showing:
    - `index + 1`, the type label and the policy label (`types.*`, `policies.*`);
    - the first line of the prompt, truncated (`truncate`), or `noPrompt`;
    - `fieldCount` and `postsComment` when set;
    - an `Off` badge, and a greyed row (`opacity-60`), when the action is disabled;
    - a green `<Check>` when `saved`.
  - **`SystemWorkflowsPage`:** the entry is a `Link` to `/admin/workflows/${wf.id}/actions`, styled as a ghost small button, holding a `Bot` icon. It has `aria-label={t('admin.workflowActions.openFor', { name: wf.name })}` and is wrapped in `<Tooltip content={t('admin.workflowActions.open')}>`.

- [ ] **Step 6: Add the keys to all 9 locales**, then run the i18n suite and the lint/typecheck.

Run: `WEB(npx vitest run src/i18n/i18n.test.ts)`, then `WEB(npm run lint && npm run typecheck)`
Expected: PASS, with no lint findings.

- [ ] **Step 7: Run the spec and see it pass**

Run: `E2E(tests/admin/transition-actions-ui.spec.ts)`
Expected: 3 passed.

- [ ] **Step 8: Commit**

```bash
git add web/src/api/transitionActions.ts web/src/hooks/useTransitionActions.ts web/src/utils/workflowStatus.ts \
  web/src/components/transitionActions web/src/pages/SystemWorkflowActionsPage.tsx web/src/App.tsx \
  web/src/pages/SystemWorkflowsPage.tsx web/src/i18n test/e2e/tests/admin/transition-actions-ui.spec.ts
git commit -m "[ADEVT-118] Add the agentic actions page for system workflows"
```

---

### Task 3: Toggle, reorder and delete

**Files:**
- Modify: `web/src/components/transitionActions/TransitionActionRow.tsx`
- Modify: `web/src/components/transitionActions/TransitionActionsSection.tsx`
- Modify: `web/src/pages/SystemWorkflowActionsPage.tsx`
- Modify: `web/src/i18n/*.json`
- Modify: `test/e2e/tests/admin/transition-actions-ui.spec.ts`

**Interfaces:**
- Consumes: `useUpdateTransitionAction`, `useReorderTransitionActions` and `useDeleteTransitionAction` (Task 2); `moveId` (Task 1).
- Produces:
  - `TransitionActionsSection` gains the props `onDelete(transition, action)` and `onSaved(actionId)`.
  - `TransitionActionRow` gains the props:
    - `isFirst`, `isLast`, `busy`;
    - `onMove(delta: -1 | 1)`, `onToggle(enabled: boolean)`, `onDelete()`.
  - The page holds the `deleteTarget` and `savedId` state, and the delete confirmation `<Modal>`.

**en.json keys:**

| Key | English |
|---|---|
| `admin.workflowActions.moveUp` / `.moveDown` | Move up / Move down |
| `admin.workflowActions.enabled` | Enabled |
| `admin.workflowActions.delete` | Delete action |
| `admin.workflowActions.deleteConfirmTitle` | Delete action |
| `admin.workflowActions.deleteConfirmBody` | Delete this {{type}} action from {{transition}}? This can't be undone. |
| `admin.workflowActions.updateError` / `.reorderError` / `.deleteError` | Couldn't update the action. / Couldn't reorder the actions. / Couldn't delete the action. |

- [ ] **Step 1: Write the failing E2E test**

```ts
adminTest('admin disables, reorders and deletes actions, and the changes persist', async ({ page, request }) => {
  // seed on in_progress→in_review: a1 = prompt_session 'First {{title}}', a2 = prompt_session 'Second {{title}}'
  await page.goto(`${BASE_URL}/admin/workflows/${wf.id}/actions`)
  const s = section(page, 'In Progress', 'In Review'); await expand(s)
  const items = s.getByRole('listitem')
  await expect(items).toHaveText([/First/, /Second/])
  await items.nth(0).getByRole('switch', { name: 'Enabled' }).click()
  await expect(items.nth(0).getByRole('switch', { name: 'Enabled' })).toHaveAttribute('aria-checked', 'false')
  await expect(items.nth(0)).toContainText('Off')
  await items.nth(1).getByRole('button', { name: 'Move up' }).click()
  await expect(items).toHaveText([/Second/, /First/])
  await expect(items.nth(0).getByRole('button', { name: 'Move up' })).toBeDisabled()
  await items.nth(0).getByRole('button', { name: 'Delete action' }).click()
  const dialog = page.getByRole('dialog')
  await expect(dialog.getByRole('heading', { name: 'Delete action', exact: true })).toBeVisible()
  await dialog.getByRole('button', { name: 'Delete', exact: true }).click()
  await expect(dialog).toBeHidden()
  await expect(items).toHaveCount(1)
  await page.reload(); await expand(s)
  await expect(s).toContainText('1 action')
  await expect(items).toHaveText([/First/])
  await expect(items.nth(0).getByRole('switch', { name: 'Enabled' })).toHaveAttribute('aria-checked', 'false')
  const saved = await api.listTransitionActions(request, getAdminToken(), wf.id, tid(wf, 'in_progress', 'in_review'))
  expect(saved).toHaveLength(1)
  expect(saved[0]).toMatchObject({ id: a1.id, enabled: false })
})
```

- [ ] **Step 2: Run the spec and see the new test fail**

Run: `E2E(tests/admin/transition-actions-ui.spec.ts)`
Expected: the new test FAILS (no `Enabled` switch). The 3 earlier tests pass.

- [ ] **Step 3: Implement the controls.**
  - **Row controls**, right-aligned: Move up (`ChevronUp`) and Move down (`ChevronDown`) ghost buttons, a `Toggle` with `label={t('admin.workflowActions.enabled')}`, and a Delete button (`Trash2`, red). Each icon button has an `aria-label` and a `Tooltip`.
  - **Moves:**
    - Move up is disabled when `isFirst || busy`, and Move down when `isLast || busy`.
    - The section's `busy` is `reorder.isPending`.
    - A move calls `reorder.mutate({ transitionId, actionIds: moveId(sortedIds, index, delta) })`.
  - **Toggle:** calls `update.mutate({ transitionId, actionId, patch: { enabled } })`.
  - **Successes** call `onSaved(action.id)`; the page sets `savedId` and clears it after 2000 ms.
  - **Errors** call `showNotification(getLocalizedError(err, t, '<updateError|reorderError|deleteError key>'), 'error')`, using `useNotification` from `@/contexts/NotificationContext`.
  - **Delete confirmation:** a `<Modal>` titled `deleteConfirmTitle`. Its body is `deleteConfirmBody` with `{ type: <type label>, transition: transitionLabel(…) }`. Its buttons are `common.cancel` and a danger button showing `common.delete`, or `common.deleting` while pending. On success it closes; on error it notifies and closes.

- [ ] **Step 4: Add the keys to all 9 locales**, then run the i18n suite and the lint/typecheck.

Run: `WEB(npx vitest run src/i18n/i18n.test.ts)`, then `WEB(npm run lint && npm run typecheck)`
Expected: PASS.

- [ ] **Step 5: Run the spec and see it pass**

Run: `E2E(tests/admin/transition-actions-ui.spec.ts)`
Expected: 4 passed.

- [ ] **Step 6: Commit**

```bash
git add web/src/components/transitionActions web/src/pages/SystemWorkflowActionsPage.tsx web/src/i18n \
  test/e2e/tests/admin/transition-actions-ui.spec.ts
git commit -m "[ADEVT-118] Toggle, reorder and delete transition actions"
```

---

### Task 4: The action form and prompt editor

**Files:**
- Create: `web/src/components/transitionActions/TransitionActionFormModal.tsx`
- Create: `web/src/components/transitionActions/PromptEditor.tsx`
- Modify: `web/src/components/transitionActions/TransitionActionsSection.tsx`: add the **Add action** button, both in the empty state and below the list.
- Modify: `web/src/components/transitionActions/TransitionActionRow.tsx`: add the Edit button.
- Modify: `web/src/pages/SystemWorkflowActionsPage.tsx`: hold the `formTarget` state and render the modal.
- Modify: `web/src/i18n/*.json`
- Modify: `test/e2e/lib/api.ts`: add `deleteTransitionAction(request, adminToken, workflowId, transitionId, actionId): Promise<void>` after `createTransitionAction`.
- Modify: `test/e2e/tests/admin/transition-actions-ui.spec.ts`

**Interfaces:**
- Consumes:
  - from Task 1: `ACTION_TYPES`, `CONTEXT_FIELDS`, `ITEM_PLACEHOLDERS`, `POLICIES_BY_TYPE`, `defaultPolicy`, `policyAfterTypeChange`, `promptRequired`, `promptLength`, `promptError`, `untickedContextFields`, `insertPlaceholder` and `MAX_PROMPT_LENGTH`;
  - from Task 2: `useCreateTransitionAction`, `useUpdateTransitionAction` and `TransitionBadges`.
- Produces:
  ```ts
  TransitionActionFormModal(props: {
    workflowId: string; transition: WorkflowTransition; statuses: readonly WorkflowStatus[]
    action: TransitionAction | null          // null = create
    onClose: () => void; onSaved: (action: TransitionAction) => void
  })
  PromptEditor(props: {
    value: string; onChange: (v: string) => void; actionType: TransitionActionType
    contextFields: readonly ContextField[]; showRequired: boolean
  })
  ```
  - `TransitionActionsSection` gains the props `onAdd(transition)` and `onEdit(transition, action)`.
  - `TransitionActionRow` gains `onEdit()`.

**en.json keys:**

| Key | English |
|---|---|
| `admin.workflowActions.addAction` | Add action |
| `admin.workflowActions.edit` | Edit action |
| `admin.workflowActions.addTitle` / `.editTitle` | Add action / Edit action |
| `admin.workflowActions.actionType` / `.sessionPolicy` | Action type / Session policy |
| `admin.workflowActions.typeHelp.start_session` | Starts an agent session for the item and sends it the prompt. |
| `admin.workflowActions.typeHelp.prompt_session` | Sends the prompt to the item's agent session. |
| `admin.workflowActions.typeHelp.end_session` | Optionally sends a final prompt, then ends the item's agent session. |
| `admin.workflowActions.policyHelp.new` | Ends the item's active session, if any, and starts a fresh one. |
| `admin.workflowActions.policyHelp.reuse` | Prompts the active session. The action fails if there isn't one. |
| `admin.workflowActions.policyHelp.reuse_or_new` | Prompts the active session, or starts one. Good for backward moves such as In Review → In Progress. |
| `admin.workflowActions.policyHelp.end` | Sends the optional final prompt, then ends the session. |
| `admin.workflowActions.prompt` / `.promptOptional` | Prompt / Final prompt (optional) |
| `admin.workflowActions.placeholderGroupContext` / `.placeholderGroupItem` | Context fields / Item and transition |
| `admin.workflowActions.insertPlaceholder` | Insert {{token}} |
| `admin.workflowActions.placeholderSyntax` | Write placeholders as {{example}}. Spaces inside the braces are allowed. |
| `admin.workflowActions.noEscape` | A prompt can't contain a literal {{open}} or {{close}} yet, so code such as JSX style attributes can't be included. |
| `admin.workflowActions.untickedFields` | Not ticked under Context fields: {{fields}}. |
| `admin.workflowActions.contextFields` / `.contextFieldsHelp` | Context fields / Work item data sent along with the prompt. |
| `admin.workflowActions.fields.title` … `.sub_items` | Title, Description, Comments, Repositories, Relations, Labels, Sub-items |
| `admin.workflowActions.postOutputAsComment` | Post the agent's output as a comment |
| `admin.workflowActions.saveError` | Couldn't save the action. |

- [ ] **Step 1: Write the failing E2E tests**

```ts
adminTest('admin sets up the three ADEVT-116 examples entirely through the UI', async ({ page, request }) => {
  await page.goto(`${BASE_URL}/admin/workflows/${wf.id}/actions`)
  const dialog = page.getByRole('dialog')
  // Open → In Progress: start a new session
  const s1 = section(page, 'Open', 'In Progress'); await expand(s1)
  await s1.getByRole('button', { name: 'Add action' }).click()
  await expect(dialog.getByRole('heading', { name: 'Add action', exact: true })).toBeVisible()
  await dialog.getByLabel('Action type', { exact: true }).selectOption('start_session')
  await dialog.getByLabel('Session policy', { exact: true }).selectOption('new')
  const prompt = dialog.getByRole('textbox', { name: 'Prompt', exact: true })
  await prompt.fill('Work on ')
  await dialog.getByRole('button', { name: 'Insert {{display_id}}', exact: true }).click()
  await page.keyboard.type(': ')
  await dialog.getByRole('button', { name: 'Insert {{title}}', exact: true }).click()
  await expect(prompt).toHaveValue('Work on {{display_id}}: {{title}}')
  await dialog.getByRole('checkbox', { name: 'Comments', exact: true }).check()
  await dialog.getByRole('checkbox', { name: 'Description', exact: true }).check()
  await dialog.getByRole('button', { name: 'Save', exact: true }).click()
  await expect(dialog).toBeHidden()
  await expect(s1).toContainText('1 action')
  // In Progress → In Review: prompt_session / reuse, prompt
  //   'List a human review checklist for {{display_id}} and every assumption you made.'
  // In Review → Done: end_session; the policy select offers only 'End';
  //   textbox 'Final prompt (optional)' = 'Create follow-up items for any minor work left on {{display_id}}.'
  await page.reload()
  // all three sections show '1 action'; then, through api.listTransitionActions:
  //   s1[0] matches { action_type: 'start_session', session_policy: 'new', prompt: 'Work on {{display_id}}: {{title}}',
  //                   context_fields: ['description', 'comments'], post_output_as_comment: true, enabled: true }
  //   s2[0] matches { action_type: 'prompt_session', session_policy: 'reuse' }
  //   s3[0] matches { action_type: 'end_session', session_policy: 'end', prompt: 'Create follow-up items …' }
  // edit: expand s2, 'Edit action', heading 'Edit action', policy → 'reuse_or_new', Save; reload;
  //   the API shows session_policy 'reuse_or_new'
})

adminTest('the action form enforces the type, policy and prompt rules', async ({ page, request }) => {
  // seed: a start_session 'Seeded {{title}}' on open→in_progress
  // on 'In Progress → In Review': expand, 'Add action'
  const type = dialog.getByLabel('Action type', { exact: true })
  const policy = dialog.getByLabel('Session policy', { exact: true })
  await expect(type).toHaveValue('start_session'); await expect(policy).toHaveValue('reuse_or_new')
  await expect(policy.locator('option')).toHaveText(['New session', 'Reuse or new'])
  await policy.selectOption('new')
  await type.selectOption('prompt_session')
  await expect(policy.locator('option')).toHaveText(['Reuse session', 'Reuse or new'])
  await expect(policy).toHaveValue('reuse_or_new')
  await type.selectOption('end_session')
  await expect(policy.locator('option')).toHaveText(['End']); await expect(policy).toHaveValue('end')
  await type.selectOption('start_session')
  await dialog.getByRole('button', { name: 'Save', exact: true }).click()
  await expect(dialog.getByText('A Start session action needs a prompt.')).toBeVisible()
  const prompt = dialog.getByRole('textbox', { name: 'Prompt', exact: true })
  await prompt.fill('Hi {{nope}}'); await expect(dialog.getByText('Unknown placeholder in the prompt: nope.')).toBeVisible()
  await prompt.fill('Hi }}'); await expect(dialog.getByText('The prompt has an unclosed or stray placeholder bracket.')).toBeVisible()
  await prompt.fill('abc'); await expect(dialog.getByText('3 / 20,000')).toBeVisible()
  await prompt.fill('a'.repeat(20001))
  await expect(dialog.getByText('The prompt is longer than 20,000 characters.')).toBeVisible()
  await dialog.getByRole('button', { name: 'Save', exact: true }).click(); await expect(dialog).toBeVisible()
  await prompt.fill('Use {{comments}}')
  await expect(dialog.getByText('Not ticked under Context fields: Comments.')).toBeVisible()
  await dialog.getByRole('checkbox', { name: 'Comments', exact: true }).check()
  await expect(dialog.getByText('Not ticked under Context fields: Comments.')).toBeHidden()
  // Escape keeps a dirty form open
  await page.keyboard.press('Escape'); await expect(dialog).toBeVisible()
  expect(await api.listTransitionActions(request, token, wf.id, tid(wf, 'in_progress', 'in_review'))).toHaveLength(0)
  // a whitespace-only final prompt is optional for an end action
  await type.selectOption('end_session')
  await dialog.getByRole('textbox', { name: 'Final prompt (optional)', exact: true }).fill('   ')
  await dialog.getByRole('button', { name: 'Save', exact: true }).click(); await expect(dialog).toBeHidden()
  await expect(section(page, 'In Progress', 'In Review')).toContainText('1 action')
  // a server error shows inside the form
  const s1 = section(page, 'Open', 'In Progress'); await expand(s1)
  await s1.getByRole('listitem').first().getByRole('button', { name: 'Edit action' }).click()
  await api.deleteTransitionAction(request, token, wf.id, tid(wf, 'open', 'in_progress'), seeded.id)
  await dialog.getByRole('button', { name: 'Save', exact: true }).click()
  await expect(dialog.getByText('This transition action no longer exists.')).toBeVisible()
  await expect(dialog.getByRole('heading', { name: 'Edit action', exact: true })).toBeVisible()
})
```

- [ ] **Step 2: Run the spec and see the new tests fail**

Run: `E2E(tests/admin/transition-actions-ui.spec.ts)`
Expected: the 2 new tests FAIL (no **Add action** button). The 4 earlier tests pass.

- [ ] **Step 3: Implement `PromptEditor`.**
  - **Textarea:** a `textarea` with an `id` and a `<label htmlFor>`. The label is `prompt` when `promptRequired(actionType)`, plus a `requiredMarker`-style `<span className="text-red-500" aria-hidden="true"> *</span>`. Otherwise the label is `promptOptional`. Use `rows={10}`, `font-mono text-sm`, `resize-y`.
  - **Counter:** under the textarea, right-aligned, plain text `${nf.format(promptLength(value))} / ${nf.format(MAX_PROMPT_LENGTH)}`, where `nf = new Intl.NumberFormat(i18n.language)`. It turns `text-red-600` over the limit.
  - **Errors:** the error from `promptError(actionType, value)`, except that `required` shows only when `showRequired`. It renders in red, through these keys:

    | `promptError` result | Key | Params |
    |---|---|---|
    | `required` | `errors.transition_action_prompt_required` | `{ type: t(\`admin.workflowActions.types.${actionType}\`) }` |
    | `too_long` | `errors.transition_action_prompt_too_long` | `{ max: nf.format(MAX_PROMPT_LENGTH) }` |
    | `malformed` | `errors.transition_action_malformed_placeholder` | none |
    | `unknown` | `errors.transition_action_unknown_placeholder` | `{ placeholder: name }` |

  - **Unticked fields:** `untickedFields`, with `fields` set to the translated `fields.*` labels joined by `', '`, in amber.
  - **Placeholder picker:** two labelled groups (`placeholderGroupContext` over `CONTEXT_FIELDS`, `placeholderGroupItem` over `ITEM_PLACEHOLDERS`). Each entry is a small `type="button"` whose JSX text is `` {`{{${name}}}`} `` and whose `aria-label` is `t('admin.workflowActions.insertPlaceholder', { token: \`{{${name}}}\` })`. On click, it reads the textarea's `selectionStart` and `selectionEnd` (through a ref), calls `insertPlaceholder`, then `onChange(text)`, then `requestAnimationFrame(() => { ref.focus(); ref.setSelectionRange(cursor, cursor) })`.
  - **Help text:** `placeholderSyntax` with `{ example: '{{title}}' }` and `noEscape` with `{ open: '{{', close: '}}' }`, in grey `text-xs`.

- [ ] **Step 4: Implement `TransitionActionFormModal` and wire it in.**
  - **State:** `{ action_type, session_policy, prompt, context_fields, post_output_as_comment, enabled }`, initialised from `action` (`prompt ?? ''`). For a new action the defaults are `start_session`, `reuse_or_new`, `''`, `[]`, `true`, `true`.
  - **Dirty guard:** `dirty` = the state differs from the initial state. Render `<Modal open onClose={onClose} dismissable={!dirty} title={…} className="!max-w-2xl">`, with `TransitionBadges` as the first line of the body.
  - **Type and policy:** `Select` (`web/src/components/ui/Select.tsx`) for `actionType`, followed by the `typeHelp.<type>` text. A type change runs `policyAfterTypeChange`. Then a `Select` for `sessionPolicy` over `POLICIES_BY_TYPE[type]`, followed by the `policyHelp.<policy>` text.
  - **The rest of the body:** the `PromptEditor`; the `contextFields` checkbox group (each option is a `<label><input type="checkbox"> {fields.<f>}</label>`), with `contextFieldsHelp` under it; a `Toggle` labelled `postOutputAsComment`; a `Toggle` labelled `enabled`.
  - **Save:**
    - Set `showRequired = true`. If `promptError(...)` returns an error, stop.
    - Sort `context_fields` into `CONTEXT_FIELDS` order.
    - Create sends `create.mutate({ transitionId, input: { action_type, session_policy, prompt, context_fields, post_output_as_comment, enabled } })`. Edit sends `update.mutate({ transitionId, actionId, patch: <the same six fields> })`, with `prompt` sent as typed (`''` clears it).
    - On success, call `onSaved(result)` and then `onClose()`. The page flashes `savedId = result.id`.
    - On error, keep the modal open and show `getLocalizedError(err, t, 'admin.workflowActions.saveError')` in a red box directly above the footer.
  - **Footer:** `common.cancel` (always closes) and `common.save`, which shows `common.saving` while pending.
  - **Section:** **Add action** (`Plus` icon) appears in the empty state and below the list.
  - **Row:** an Edit button (`Pencil`, `aria-label` set to `edit`, with a `Tooltip`) before Delete.

- [ ] **Step 5: Add `deleteTransitionAction` to `test/e2e/lib/api.ts`**, mirroring `createTransitionAction`. It sends `DELETE` to `${transitionActionsUrl(...)}/${actionId}` and throws unless the response is ok.

- [ ] **Step 6: Add the keys to all 9 locales**, then run the i18n suite and the lint/typecheck.

Run: `WEB(npx vitest run src/i18n/i18n.test.ts)`, then `WEB(npm run lint && npm run typecheck)`
Expected: PASS.

- [ ] **Step 7: Run the spec and see it pass**

Run: `E2E(tests/admin/transition-actions-ui.spec.ts)`
Expected: 6 passed.

- [ ] **Step 8: Commit**

```bash
git add web/src/components/transitionActions web/src/pages/SystemWorkflowActionsPage.tsx web/src/i18n \
  test/e2e/lib/api.ts test/e2e/tests/admin/transition-actions-ui.spec.ts
git commit -m "[ADEVT-118] Add the transition action form and prompt editor"
```

---

### Task 5: Workflow editor counts and drop warning

**Files:**
- Modify: `web/src/pages/SystemWorkflowsPage.tsx`:
  - lines 123-127: the Edit button's `aria-label`;
  - lines 317-634: `SystemWorkflowEditorModal`.
- Modify: `web/src/i18n/*.json`
- Modify: `test/e2e/tests/admin/transition-actions-ui.spec.ts`

**Interfaces:**
- Consumes: `useTransitionActionLists` (Task 2); `dropWarnings` and `DropWarning` (Task 1); `TransitionBadges` and `transitionLabel` (Task 2).
- Produces: nothing new for other tasks.

**en.json keys:**

| Key | English |
|---|---|
| `admin.workflows.editFor` | Edit {{name}} |
| `admin.workflowActions.dropTitle` | Remove agentic actions? |
| `admin.workflowActions.dropBody` | Saving removes these transitions, and their agentic actions are deleted with them: |
| `admin.workflowActions.dropCountUnknown` | Actions could not be checked |
| `admin.workflowActions.dropBack` | Back to editing |
| `admin.workflowActions.dropConfirm` | Save and delete actions |

- [ ] **Step 1: Write the failing E2E test**

```ts
adminTest('the workflow editor warns before a save drops transitions with actions', async ({ page, request }) => {
  // seed one action on each of the three transitions
  await page.goto(`${BASE_URL}/admin/workflows`)
  const dialog = page.getByRole('dialog')
  // editing only the name saves without a warning
  await page.getByRole('button', { name: `Edit ${wf.name}`, exact: true }).click()
  await expect(dialog.getByRole('heading', { name: 'Edit Workflow', exact: true })).toBeVisible()
  await expect(dialog.getByText('1 action')).toHaveCount(3)
  const renamed = `${wf.name} edited`
  await dialog.getByLabel('Workflow name', { exact: true }).fill(renamed)
  await dialog.getByRole('button', { name: 'Save', exact: true }).click()
  await expect(dialog).toBeHidden()
  // unticking In Review warns; going back and cancelling changes nothing
  await page.getByRole('button', { name: `Edit ${renamed}`, exact: true }).click()
  await dialog.getByRole('button', { name: /In Review/, pressed: true }).click()
  await dialog.getByRole('button', { name: 'Save', exact: true }).click()
  await expect(dialog.getByRole('heading', { name: 'Remove agentic actions?', exact: true })).toBeVisible()
  await expect(dialog.getByRole('listitem')).toHaveCount(2)
  await expect(dialog.getByRole('listitem', { name: 'In Progress → In Review' })).toContainText('1 action')
  await expect(dialog.getByRole('listitem', { name: 'In Review → Done' })).toContainText('1 action')
  await dialog.getByRole('button', { name: 'Back to editing' }).click()
  await expect(dialog.getByRole('heading', { name: 'Edit Workflow', exact: true })).toBeVisible()
  await dialog.getByRole('button', { name: 'Cancel', exact: true }).click(); await expect(dialog).toBeHidden()
  expect((await api.getWorkflow(request, token, wf.id)).transitions).toHaveLength(3)
  // confirming saves, and only the dropped transitions' actions go
  await page.getByRole('button', { name: `Edit ${renamed}`, exact: true }).click()
  await dialog.getByRole('button', { name: /In Review/, pressed: true }).click()
  await dialog.getByRole('button', { name: 'Save', exact: true }).click()
  await dialog.getByRole('button', { name: 'Save and delete actions' }).click(); await expect(dialog).toBeHidden()
  const after = await api.getWorkflow(request, token, wf.id)
  expect(after.transitions.map((t) => `${t.from_status}>${t.to_status}`)).toEqual(['open>in_progress'])
  expect(await api.listTransitionActions(request, token, wf.id, tid(wf, 'open', 'in_progress'))).toHaveLength(1)
})
```

- [ ] **Step 2: Run the spec and see the new test fail**

Run: `E2E(tests/admin/transition-actions-ui.spec.ts)`
Expected: the new test FAILS (no `Edit <name>` button). The 6 earlier tests pass.

- [ ] **Step 3: Implement the editor changes.**
  - **Row Edit button:** add `aria-label={t('admin.workflows.editFor', { name: wf.name })}`.
  - **Status pool buttons:** add `aria-pressed={isSelected}`.
  - **Action lists:** in edit mode, call `useTransitionActionLists(workflowId ?? '', existingWorkflow?.transitions.map(t => t.id) ?? [])`, and build `counts: Record<id, number | undefined>` from `lists`.
  - **Count badge:** each draft row whose `from_status`/`to_status` pair matches an original transition with a count above 0 shows a small `Bot` icon and the `admin.workflowActions.count` text before the delete button.
  - **Save disabled** while `isEdit && isLoading`.
  - **`handleSave`:**
    - Keep the existing validation and input building.
    - In edit mode, compute `dropWarnings(existingWorkflow.transitions, transitions, counts)`. If the result is non-empty, store it in `pendingDrops` and return.
    - The actual mutate call moves into `doSave()`, which the confirm button calls.
  - **Warning view:** while `pendingDrops` is non-null, the same `<Modal>` swaps its `title` to `dropTitle` and its body to the warning (no second modal, since stacked modals both close on Escape):
    - `dropBody`;
    - a `<ul>` of `<li aria-label={transitionLabel(…)}>`, each holding `TransitionBadges` plus `count` text, or `dropCountUnknown` when `count === null`;
    - the buttons `dropBack` (sets `pendingDrops` to null and keeps every edit) and a danger `dropConfirm` that calls `doSave()`.

- [ ] **Step 4: Add the keys to all 9 locales**, then run the i18n suite and the lint/typecheck.

Run: `WEB(npx vitest run src/i18n/i18n.test.ts)`, then `WEB(npm run lint && npm run typecheck)`
Expected: PASS.

- [ ] **Step 5: Run the spec, together with the backend's action spec, and see both pass**

Run: `E2E(tests/admin/transition-actions-ui.spec.ts tests/admin/transition-actions.spec.ts tests/admin/workflows.spec.ts)`
Expected: all passed (7 UI tests, plus the existing specs).

- [ ] **Step 6: Commit**

```bash
git add web/src/pages/SystemWorkflowsPage.tsx web/src/i18n test/e2e/tests/admin/transition-actions-ui.spec.ts
git commit -m "[ADEVT-118] Warn before a workflow edit drops transitions with actions"
```

---

### Task 6: Docs and final gates

**Files:**
- Modify: `docs/ARCHITECTURE.md` (the "Transition actions" section, around lines 363-381)
- Modify: `api/CLAUDE.md` ("Layering and wiring")

**Interfaces:** none.

- [ ] **Step 1: Add a bullet to the ARCHITECTURE "Transition actions" section.** It says that admins configure actions at `/admin/workflows/:workflowId/actions` (`web/src/pages/SystemWorkflowActionsPage.tsx`), and that `web/src/utils/transitionActions.ts` copies the type/policy pairs, the placeholder and context-field lists and the template grammar for instant feedback, with the server staying the judge.

- [ ] **Step 2: Check the CLAUDE.md budget headroom**

Run: `loom job run -d "claudemd headroom" -- nix develop -c sh -c 'cd tools && go run ./claudemd -root .. -v'`
Expected: the headroom for `api/CLAUDE.md` is printed. It needs room for one line under 1,200 bytes.

- [ ] **Step 3: Add the rule to `api/CLAUDE.md` under "Layering and wiring"**, in the repo's rule shape:

> - **Change `model.TransitionActionPlaceholders`, `model.TransitionActionContextFields`, `allowedSessionPolicies` or `validatePromptTemplate` (`api/internal/service/transition_action.go`) together with `web/src/utils/transitionActions.ts`.** The admin form checks prompts and policies with its own copy, and nothing compiles across the two. **Convention**: a form that blocks a prompt the server accepts, or lets through one it rejects (`web/src/utils/transitionActions.test.ts` pins the client's copy, not its agreement with the Go code).

  If the headroom is short, put the rule in a short guide `docs/claude/transition-action-rules-sync.md` instead, list it in `docs/claude/INDEX.md`, and link it from a one-line rule.

- [ ] **Step 4: Run the docs lint**

Run: `loom job run -d "lint-docs" -- nix develop -c make lint-docs`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add docs/ARCHITECTURE.md api/CLAUDE.md   # plus the docs/claude files if Step 3 used them
git commit -m "[ADEVT-118] Document the agentic actions UI and its rule copy"
```

- [ ] **Step 6: Run the full web gate**

Run: `loom job run -d "make test-web" -- nix develop -c make test-web`
Expected: PASS (npm ci, eslint, Vitest, `tsc -b && vite build`).

- [ ] **Step 7: Run the full E2E suite**

Run: `loom job submit -d "make test-e2e ADEVT-118" --lock weaver-e2e -- nix develop -c make test-e2e`
Expected: no failures. Re-run a flaky test in an unrelated spec once, and report it.
