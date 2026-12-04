---
status: approved
item: ADEVT-118
parent: ADEVT-116
depends_on: ADEVT-117 (transition action API, main 43d2ed8)
---

# Agentic actions UI for system workflows

## 1. Intent

ADEVT-117 added agentic actions on workflow transitions: an API under
`/api/v1/admin/workflows/{workflowId}/transitions/{transitionId}/actions`, with no UI yet. This work
gives system admins a screen to configure them. For each system-wide workflow, the admin can see every
transition with its action count, and add, edit, switch off, reorder and delete that transition's
actions. A prompt editor catches bad placeholders before the server does. The workflow editor warns
before a save would delete transitions that have actions, which takes their actions with them.

This is the configuration half of ADEVT-116. Nothing runs actions yet (ADEVT-119 to ADEVT-122).

## 2. Goals, non-goals, anti-goals

**Goals**
- An admin reaches an agentic actions page for any system workflow from the workflows list.
- Each transition shows from → to status badges and an action count; expanding it lists its actions
  in run order.
- Create and edit actions in a form that offers only valid session policies for the chosen type,
  validates the prompt as the server does, and shows server errors inside the form.
- Switch an action on or off, reorder it, and delete it after a confirmation.
- The workflow editor shows each transition's action count and warns before saving a change that
  drops transitions with actions.
- The three ADEVT-116 examples (Open → In Progress, In Progress → In Review, In Review → Done) can be
  set up entirely through the UI.

**Non-goals**
- Backend changes. The five ADEVT-117 endpoints are enough.
- Previewing a rendered prompt against a real work item (after ADEVT-121).
- Actions on project workflows. The API rejects them, and the admin workflow list returns only
  system workflows (`project_id IS NULL`).
- Drag-and-drop reordering.
- An escape for a literal `{{` in a prompt (ADEVT-121 decides it). The help text says it isn't
  possible yet.

**Anti-goals**
- A workflow edit that silently deletes configured actions.
- A form that accepts a prompt the server then rejects for a reason the client could have caught.
- Translated strings that i18next mangles because they contain `{{…}}`.

## 3. Constraints

- **Repo rules (`web/CLAUDE.md`).**
  - Every string goes through `t()`, and every key goes in all 9 locale files. The `i18n completeness`
    suite enforces this.
  - API errors go through `getLocalizedError`.
  - Destructive actions are confirmed in a `<Modal>`, not `window.confirm`.
  - Success shows as an inline green `<Check>` cleared after about 2 s, not a toast.
  - No native `title` tooltips; use `Tooltip`.
  - Vitest runs without a DOM, so it tests only pure modules, and a module a test imports must not
    pull in `@/api/client`. UI behaviour is covered by Playwright.
  - A component observing a query stays mounted while that query is in error (no swap to a spinner).
- **i18next treats `{{name}}` as interpolation.** Placeholder tokens like `{{title}}` are rendered as
  JSX text, never put inside a translation string. Help text that must show braces gets them as
  variable values: `t('…', { open: '{{', close: '}}' })`. i18next 25 has `skipOnVariables: true` by
  default, so a value is not interpolated again.
- **The server's rules (`api/internal/service/transition_action.go`) are the source of truth.** The
  client copies them for fast feedback:
  - Allowed policies by type. `start_session`: `new`, `reuse_or_new`. `prompt_session`: `reuse`,
    `reuse_or_new`. `end_session`: `end`.
  - The default policy is `reuse_or_new`, or `end` for `end_session`.
  - A prompt that is blank after trimming counts as no prompt. A prompt is required for start and
    prompt actions.
  - The length limit is 20,000 characters counted as Unicode code points (Go
    `utf8.RuneCountInString`), not UTF-16 units. Count with `Array.from(s).length`.
  - Placeholder grammar, as in `validatePromptTemplate`: scan for `{{`. A `}}` in the text before it
    is malformed. After a `{{`, find the next `}}`: if there is none, or the inner text contains `{`
    or `}`, it is malformed. The inner text, trimmed, must be a known placeholder (`{{}}` gives the
    unknown name `""`). Single braces are plain text.
  - Placeholders are the context fields (`title`, `description`, `comments`, `repositories`,
    `relations`, `labels`, `sub_items`) plus `display_id`, `type`, `status`, `priority`,
    `from_status`, `to_status`, `project_key`, `url`, in that order (`model.TransitionActionPlaceholders`).
- **PATCH.** An omitted field is kept, `"prompt": ""` clears the prompt and `"context_fields": []`
  clears the fields. It is last-write-wins.
- **Transition identity.** `ReplaceStatusesAndTransitions` keeps a transition, with its ID and
  actions, as long as its from→to pair survives an edit. Any pair that disappears is deleted, and its
  actions cascade with it.
- **Stacked modals.** Each open `<Modal>` closes on Escape through its own `document` listener, so
  two stacked modals both close at once.

## 4. Approaches

**Action counts (the data question).**
1. *Per-transition fan-out (picked).* Run one `GET …/actions` per transition with TanStack
   `useQueries`, and count the lists. That's 12 requests for the seeded Task Workflow. It needs no
   backend change, and the lists are the same data the expanded rows show, so one cache serves both.
2. *`action_count` on the admin workflow detail.* One request, but it adds a backend change and a
   handler test, and every action mutation would also have to invalidate the workflow detail.
3. *A workflow-level `GET …/actions` endpoint.* The cleanest data shape, but it widens ADEVT-117's
   API for a screen that works without it.

**Where the view lives.**
1. *A route page, `/admin/workflows/:workflowId/actions` (picked).* The action form can open as a
   modal over it, a reload lands back on it, and it sits inside `AdminRoute`, so non-admins can't
   reach it.
2. *A modal opened from the list.* The action form would stack a second modal on it, and Escape
   closes both.

**Reordering.**
1. *Up/down buttons (picked).* They work from the keyboard, are reliable in Playwright, and need no
   library.
2. *Native HTML5 drag, as `SubItemList` does.* Nicer for long lists, but transitions hold only a
   handful of actions.

The owner approved the design with the picked options (2026-12-04).

## 5. Design

### 5.1 Files

| File | Role |
|---|---|
| `web/src/api/transitionActions.ts` | Types and the five API calls |
| `web/src/utils/transitionActions.ts` | Pure rules and helpers; no `@/api/client` import |
| `web/src/utils/transitionActions.test.ts` | Vitest for the pure module |
| `web/src/utils/workflowStatus.ts` | `CATEGORY_COLORS` and a status label helper, moved out of `SystemWorkflowsPage.tsx` so both pages share them |
| `web/src/hooks/useTransitionActions.ts` | Query and mutation hooks |
| `web/src/pages/SystemWorkflowActionsPage.tsx` | The new page |
| `web/src/components/transitionActions/TransitionActionFormModal.tsx` | Create/edit form |
| `web/src/components/transitionActions/PromptEditor.tsx` | Textarea, counter, placeholder picker, validation messages |
| `web/src/App.tsx` | Route `workflows/:workflowId/actions` under `/admin` |
| `web/src/pages/SystemWorkflowsPage.tsx` | Entry button, editor count badges, and the drop warning |
| `web/src/i18n/*.json` | New keys under `admin.workflowActions.*`, in all 9 locales |
| `test/e2e/tests/admin/transition-actions-ui.spec.ts` | Playwright UI spec |

### 5.2 API client (`web/src/api/transitionActions.ts`)

```ts
export type TransitionActionType = 'start_session' | 'prompt_session' | 'end_session'
export type SessionPolicy = 'new' | 'reuse' | 'reuse_or_new' | 'end'
export interface TransitionAction {
  id: string; transition_id: string; action_type: TransitionActionType
  prompt: string | null; context_fields: string[]; session_policy: SessionPolicy
  post_output_as_comment: boolean; enabled: boolean; position: number
  created_by: string | null; created_at: string; updated_at: string
}
export interface TransitionActionInput {           // POST body
  action_type: TransitionActionType; prompt?: string | null; context_fields?: string[]
  session_policy?: SessionPolicy; post_output_as_comment?: boolean; enabled?: boolean
}
export type TransitionActionPatch = Partial<TransitionActionInput>   // PATCH body
listTransitionActions(workflowId, transitionId): Promise<TransitionAction[]>
createTransitionAction(workflowId, transitionId, input): Promise<TransitionAction>
updateTransitionAction(workflowId, transitionId, actionId, patch): Promise<TransitionAction>
deleteTransitionAction(workflowId, transitionId, actionId): Promise<void>
reorderTransitionActions(workflowId, transitionId, actionIds): Promise<TransitionAction[]>
```

The types are pure, so the utils module may import them with `import type` (erased at build time).

### 5.3 Pure module (`web/src/utils/transitionActions.ts`)

- `ACTION_TYPES`, `CONTEXT_FIELDS` and `PLACEHOLDERS`, in the server's order. `MAX_PROMPT_LENGTH = 20000`.
- `POLICIES_BY_TYPE`, `defaultPolicy(type)`, and `policyAfterTypeChange(type, current)`, which keeps
  the current policy if it's still allowed and otherwise returns the default.
- `promptLength(s)` counts code points. `promptRequired(type)`.
- `validatePrompt(prompt)` returns `null`, `{ kind: 'malformed' }` or `{ kind: 'unknown', name }`,
  using the server's grammar and stopping at the first problem, as the server does.
- `placeholdersUsed(prompt)` returns the distinct known names in order, and
  `untickedContextFields(prompt, fields)` returns the used context-field placeholders that aren't
  ticked.
- `insertPlaceholder(text, selStart, selEnd, name)` returns `{ text, cursor }`, inserting `{{name}}`
  in place of the selection.
- `moveId(ids, index, delta)` returns a new array with one element moved, or the same order at the
  ends.
- `droppedTransitions(original, drafts)` returns the original transitions whose from→to pair no draft
  has.
- `formErrors(state)` gathers the client-side blocking errors (prompt required, too long, malformed,
  unknown placeholder) as i18n keys with their params.

### 5.4 Hooks (`web/src/hooks/useTransitionActions.ts`)

- Query key: `['workflows', workflowId, 'transitions', transitionId, 'actions']`. It sits under
  `['workflows']`, so the editor's existing `invalidateQueries({ queryKey: ['workflows'] })` also
  refetches the action lists after a workflow save that may have cascaded deletes.
- `useTransitionActions(workflowId, transitionId)` returns one list.
- `useTransitionActionLists(workflowId, transitionIds)` runs `useQueries` over the same keys and
  returns `{ byTransition: Record<id, TransitionAction[] | undefined>, isLoading, isError }`.
- `useCreateTransitionAction`, `useUpdateTransitionAction`, `useDeleteTransitionAction` and
  `useReorderTransitionActions` each invalidate the one transition's key on success.

### 5.5 Entry point

In `SystemWorkflowsPage`, each workflow row gets a ghost button with lucide `Bot` and the tooltip
"Agentic actions", placed before View. It's a `Link` to `/admin/workflows/{id}/actions`. The sidebar
Workflows entry already has `end: false`, so it stays highlighted on the sub-route. The page has no
command-palette entry, because it's a per-workflow detail page, like a work item.

### 5.6 The page (`SystemWorkflowActionsPage`)

```
← Workflows
Agentic actions — Task Workflow
Run agent actions when an item moves between statuses. Actions run in order.

┌──────────────────────────────────────────────────────────────┐
│ ▸ [Backlog] → [Open]          Prioritize            0 actions│
│ ▾ [Open] → [In Progress]      Start Work            2 actions│
│    1  Start session · New            ↑ ↓  [on]  ✎  🗑        │
│       "Work on {{display_id}}: {{title}} …"  · 3 fields      │
│    2  Prompt session · Reuse or new  ↑ ↓  [off] ✎  🗑        │
│    [+ Add action]                                            │
│ ▸ [In Progress] → [In Review] Submit for Review     0 actions│
└──────────────────────────────────────────────────────────────┘
```

- The page reads `useWorkflow(workflowId)` for statuses and transitions, and
  `useTransitionActionLists` for the counts.
- The heading row is a direct child of the page root, with `sticky-page-header` as in the list page.
- The back link goes to `/admin/workflows`.
- **Workflow states.**
  - While loading: a spinner.
  - On error (bad ID, 404) or a project workflow (`project_id` set): a message and the back link. The
    component stays mounted in both cases.
  - No transitions: an empty state pointing to the workflow editor.
- **Transition rows.**
  - Each row is a `button` with `aria-expanded`, showing the from badge → to badge (colours from
    `CATEGORY_COLORS`, labels from `workitems.statuses.<name>` with the status's `display_name` as
    default) and the transition name.
  - The count badge says "N actions" (plural keys), or "…" while that list loads.
  - All rows start collapsed, and any number can be open.
- **Expanded rows.**
  - Actions are listed by `position`, each showing:
    - its 1-based index, the type label and the policy label;
    - the first line of the prompt, truncated, or "No prompt" for an end action without one;
    - the number of context fields, and whether output posts as a comment.
  - A disabled action is greyed out, with an "Off" badge.
  - Controls:
    - Move up and Move down, which call `PUT /order` with the swapped full list of IDs and are
      disabled at the ends and while a reorder runs.
    - A `Toggle` labelled "Enabled", which sends PATCH `{ enabled }`.
    - Edit, which opens the form.
    - Delete, which opens a confirmation modal and then sends `DELETE`.
  - Each icon button has a `Tooltip` and an `aria-label`.
  - After a successful save, toggle or move, a green `<Check>` shows on that action row for about
    2 s (a `savedId` state).
  - Errors from toggle, move or delete go to `showNotification(getLocalizedError(…), 'error')`, as
    the existing page does.
  - An empty transition shows "No actions on this transition yet." and an **Add action** button. A
    transition with actions shows **Add action** below its list.

### 5.7 The form (`TransitionActionFormModal`)

- The modal title is "Add action" or "Edit action", with the transition's from → to under the title.
  The body uses the `wide` size, or `className="!max-w-2xl"`; the builder picks whichever reads
  better.
- **Action type:** a `Select` labelled "Action type" with three translated options, plus a one-line
  description of the selected type. Changing it runs `policyAfterTypeChange`.
- **Session policy:** a `Select` labelled "Session policy" listing only `POLICIES_BY_TYPE[type]`,
  with help text for the selected policy:
  - new: ends the item's active session and starts a fresh one;
  - reuse: prompts the active session, and fails if there isn't one;
  - reuse_or_new: prompts the active session or starts one, which suits backward moves such as In
    Review → In Progress;
  - end: sends the optional final prompt, then ends the session.
  For `end_session` the select has a single option.
- **Prompt (`PromptEditor`):**
  - A monospace `textarea` labelled "Prompt", about 10 rows, resizable vertically, with
    `requiredMarker` when the type needs a prompt. The label notes "(optional final prompt)" for end.
  - Under it, a counter "1,234 / 20,000" using `Intl.NumberFormat` for the user's locale. It turns red
    over the limit.
  - **Placeholder picker:** two groups of small buttons, "Context fields" and "Item and transition".
    Each shows the literal `{{name}}` as JSX text. Clicking one inserts it at the textarea's
    selection through `insertPlaceholder`, then restores focus and puts the cursor after the token.
  - **Help text:** "Write placeholders as `{{example}}`; spaces inside the braces are allowed." with
    `{ example: '{{title}}' }`. Then the escape note: "A prompt can't contain a literal `{{open}}` or
    `{{close}}` yet, so code such as JSX style attributes can't be included." with
    `{ open: '{{', close: '}}' }`.
  - **Live validation**, shown under the counter, reuses the server's translations:
    - `errors.transition_action_malformed_placeholder`;
    - `errors.transition_action_unknown_placeholder` with `{ placeholder }`;
    - `errors.transition_action_prompt_too_long` with `{ max }`.
    The text is identical to what the server would return. "Prompt required"
    (`errors.transition_action_prompt_required` with the type's label) shows only after the first
    save attempt, so an empty new form isn't red.
  - **Unticked-field warning** (amber, doesn't block saving): "The prompt uses {{fields}}, which
    isn't ticked under Context fields." Fields are joined with the translated field labels.
- **Context fields:** a checkbox group with translated labels (Title, Description, Comments,
  Repositories, Relations, Labels, Sub-items), sent in `CONTEXT_FIELDS` order.
- **Post output as a comment:** a `Toggle` with a label, on by default. **Enabled:** a `Toggle`, on by
  default.
- **Save:**
  - It runs `formErrors`, and if any error remains it shows it and stops.
  - Create sends POST with every field and an explicit `session_policy`.
  - Edit sends PATCH with every field: `prompt` as typed (`''` clears it) and `context_fields` as an
    array, possibly `[]`.
  - On success it closes and flashes the row's `<Check>`.
  - On failure it shows `getLocalizedError(err, t, 'admin.workflowActions.saveError')` in a red box
    just above the footer buttons, inside the form. The modal stays open with the input kept.
- **Dirty guard:** the modal gets `dismissable={!dirty}`, so Escape and a backdrop click don't throw
  away an edited prompt. Cancel always closes.

### 5.8 Workflow editor warning (`SystemWorkflowEditorModal`)

- In edit mode, the editor loads `useTransitionActionLists(workflowId, existingWorkflow.transitions)`.
- Each draft transition row whose from→to pair matches an original transition with actions shows a
  small count badge ("2 actions", with a `Bot` icon) beside the label input.
- **On save**, after the existing validation:
  - Compute `droppedTransitions(original, drafts)`, and keep those with a count above 0, plus those
    whose count failed to load.
  - If any remain, open a confirmation modal instead of saving: "Remove agentic actions?" It lists
    each dropped transition as from → to with its count ("count unknown" if its list failed to
    load), with Cancel and a danger **Save and delete actions** button.
  - Confirming runs the existing save. The confirmation replaces the editor's content area instead
    of opening a second modal, because stacked modals both close on Escape.
  - Save stays disabled while the counts are still loading in edit mode.
- This catches every way a transition disappears: unticking a status, changing a row's from or to,
  and deleting a row. The editor can't rename a status's `name`, because statuses come from a pool.

### 5.9 i18n

New keys go under `admin.workflowActions.*`, in all 9 locales. Count strings use `_one`/`_other`.
The type and policy labels (`admin.workflowActions.types.<type>`, `.policies.<policy>`,
`.policyHelp.<policy>`) and the context-field labels (`.fields.<field>`) live in the component body,
not in module-level arrays. Placeholder tokens are never inside a translation string.

## 6. Testing

- **Vitest** (`web/src/utils/transitionActions.test.ts`):
  - the policy tables and `policyAfterTypeChange`;
  - code-point length with an emoji;
  - `validatePrompt` on server-equivalent cases: plain text, single braces, `{{ title }}`, `{{}}`,
    an unknown name, a stray `}}`, an unclosed `{{`, `{{a{b}}`, and two placeholders;
  - `untickedContextFields`, `insertPlaceholder` with and without a selection, `moveId` at the ends,
    `droppedTransitions` for an untick, a from/to change and a row delete;
  - `formErrors`.
- **Playwright** (`test/e2e/tests/admin/transition-actions-ui.spec.ts`, admin storage state as in
  `workflows.spec.ts`). Each test creates its own system workflow through `api.createWorkflow`, with
  statuses open, in_progress, in_review and done and the three ADEVT-116 transitions, and deletes it
  in `finally`. Locators follow `test/e2e/CLAUDE.md`: an unnamed `getByRole('dialog')`,
  `getByLabel(…, { exact: true })`, and `getByRole('textbox', { name })` for the required prompt.
  1. *The three examples through the UI.* Open the page from the workflow row. Every transition shows
     0 actions. Add:
     - a start action (policy new) whose prompt uses a placeholder inserted through the picker, with
       fields ticked;
     - a prompt action (reuse);
     - an end action with a final prompt.
     Reload, then check the counts and the saved values on the page and through
     `api.listTransitionActions`.
  2. *Form rules.*
     - The policy options per type, and the reset on a type change.
     - The prompt is required for start actions and optional for end actions.
     - Unknown and malformed placeholders are flagged before saving, and nothing is posted.
     - The counter changes as text is typed.
     - A server error shows inside the form: open Edit, delete the action through the API, then
       save, which gives a 404 `transition_action_not_found`.
  3. *Toggle, reorder and delete.* Seed two actions through the API, then disable one, move one, and
     delete one through the confirmation. Reload and check through the API.
  4. *Editor warning.* Seed an action, open the editor, untick In Review, and save. The warning lists
     the dropped transitions with counts. Cancel keeps the workflow unchanged, and confirming saves
     it, after which the action is gone.
  5. *Non-admin.* The `testUser` fixture's storage state visits `/admin/workflows/{id}/actions` and
     is redirected away by `AdminRoute`, never seeing the page heading.
- **Gates:** `make test-web` (lint, Vitest, `tsc -b`, build), the new spec, and the existing
  `admin/workflows.spec.ts` and `admin/transition-actions.spec.ts`, run in Docker following
  `docs/claude/e2e-one-spec-docker.md`.

## 7. Left to the builder

- Exact Tailwind styling, icon choices beyond `Bot`, and the modal size.
- Whether the form and editor share one helper component for from → to badges (recommended:
  `TransitionBadges` in `web/src/components/transitionActions/`).
- Whether optimistic updates are used for the toggle and reorder. Plain mutate-then-invalidate is
  acceptable.
- The translations' wording in the 8 non-English locales.
