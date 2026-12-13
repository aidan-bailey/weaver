# Graph selection card: Assign to me — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** An **Assign to me** button on the work item graph's selection card. It assigns an unassigned item at once, asks "Take over from <name>?" before taking another member's item, and shows the new assignee once the graph has refetched.

**Architecture:** A pure decision, `assignToMeAction`, says what the card offers. A view-level hook, `useGraphItemAssign` (a sibling of `useGraphItemMove`), owns the save, its pending state, the take-over dialog, the 2 s "Assigned to you" check and the error. The card is wired the same way it is for moves: `WorkItemGraphView` → `GraphCardLayer` → `GraphSelectionCard`.

**Tech Stack:** React 19, TanStack Query, i18next, lucide-react, Vitest (no DOM), Playwright.

**Spec:** `docs/superpowers/specs/2026-12-13-graph-assign-to-me-design.md`

## Global Constraints

- Every commit message starts with `[ADEVT-922]`. No `Co-Authored-By` trailer (`.githooks/commit-msg` rejects one).
- Stage by path (`git add <paths>`), never `git add -A`, `git add .` or `git commit -a`.
- Every new key goes in `web/src/i18n/en.json` **and** in each of `ar`, `de`, `es`, `fr`, `ja`, `ko`, `pt` and `zh` `.json`. Translate every value (the i18n suite rejects values left in English) and keep the `{{name}}` and `{{id}}` placeholders.
- Every request and invalidation carries the node's namespace through `paneNamespace(node.namespaceSlug, activeNamespace?.slug)`.
- Read the save with `mutateAsync` in the caller, never through a `mutate(vars, { onSuccess })` callback.
- Run heavy commands through loom, with the toolchain from `nix develop -c` (mise isn't installed on this machine), e.g. `loom job run --mem 4 -d "<what>" -- nix develop -c make test-web`. Never run `npm ci` while an E2E Docker build is copying `web/`.

## Review Focus

1. **A second click while the save is in flight** sends one PATCH: the button is disabled while its node is pending, and the hook ignores a node it's already saving. Test: Task 2, the held-PATCH test.
2. **A save the API refuses** (the user was demoted meanwhile, or the server failed) shows the view's banner named by the item's ID, enables the button again, and leaves the item unchanged. Test: Task 2, the failed-save test.
3. **A user who isn't a real member** (a global admin outside the project), or a members list that hasn't loaded, gets no button, because the API would refuse the assignment. Test: Task 1's unit cases.
4. **Escape on the take-over dialog** cancels it, sends nothing, and leaves the card selected (the view's own Escape clears the selection when no dialog is open). Test: Task 3.
5. **An item of another namespace** on the All-namespaces graph is assigned in its own namespace. Test: Task 2, in `graph-select-namespace.spec.ts`.

---

### Task 1: The decision — what the card offers

**Files:**
- Modify: `web/src/utils/workItemGraphActions.ts` (append)
- Test: `web/src/utils/workItemGraphActions.test.ts` (append a `describe`)

**Interfaces:**
- Produces:
  ```ts
  /** What the card's Assign to me offers: nothing, a one-click assign, or a take-over that asks first. */
  export type AssignToMe = 'none' | 'assign' | 'takeOver'
  /**
   * `role` is the user's real project role from the members list: undefined while it loads, and for
   * a global admin who isn't a member, who the API refuses as an assignee.
   */
  export function assignToMeAction(assigneeId: string | null, userId: string | undefined, role: string | undefined): AssignToMe
  ```

- [ ] **Step 1: Write the failing tests**

```ts
describe('assignToMeAction', () => {
  it('offers nothing without a role that may be assigned', () => {
    for (const role of [undefined, 'viewer', 'customer']) expect(assignToMeAction(null, 'me', role)).toBe('none')
  })
  it('offers nothing without a user, or on their own item', () => {
    expect(assignToMeAction(null, undefined, 'member')).toBe('none')
    expect(assignToMeAction('me', 'me', 'member')).toBe('none')
  })
  it('assigns an unassigned item at once, for an owner, an admin or a member', () => {
    for (const role of ['owner', 'admin', 'member']) expect(assignToMeAction(null, 'me', role)).toBe('assign')
  })
  it("takes over someone else's item", () => {
    expect(assignToMeAction('sam', 'me', 'member')).toBe('takeOver')
  })
})
```

- [ ] **Step 2: Run them and watch them fail**

Run: `loom job run --mem 4 -d "ADEVT-922 vitest actions" -- nix develop -c sh -c 'cd web && { [ -d node_modules ] || npm ci --no-audit --no-fund; } && npx vitest run src/utils/workItemGraphActions.test.ts'`
Expected: FAIL. `assignToMeAction` is not exported.

- [ ] **Step 3: Implement `assignToMeAction`** in `web/src/utils/workItemGraphActions.ts`. The roles that may be assigned are exactly `owner`, `admin` and `member` (`api/internal/service/workitem.go` refuses viewers, customers and non-members). Keep the module client-free: type imports only.

- [ ] **Step 4: Run them and watch them pass** (the same command). Expected: PASS, along with the file's existing cases.

- [ ] **Step 5: Commit**

```bash
git add web/src/utils/workItemGraphActions.ts web/src/utils/workItemGraphActions.test.ts
git commit -m "[ADEVT-922] assignToMeAction: what the graph card's Assign to me offers"
```

---

### Task 2: Assign to me for an unassigned item

**Files:**
- Create: `web/src/hooks/useGraphItemAssign.ts`
- Modify: `web/src/hooks/useGraphItemMove.ts`: export `REFETCH_HOLD_MS` and `atMost`, unchanged.
- Modify: `web/src/components/agent/AgentButton.tsx`: an `assignHint` prop.
- Modify: `web/src/components/workitems/graph/GraphSelectionCard.tsx`, `GraphCardLayer.tsx` and `WorkItemGraphView.tsx`
- Modify: the 9 files in `web/src/i18n/`
- Modify: `docs/ARCHITECTURE.md` (the paragraph from "A loaded item's card" through "Moves run in one view-level hook")
- Test: `test/e2e/tests/workitems/graph-select.spec.ts`, `test/e2e/tests/workitems/graph-select-namespace.spec.ts`

**Interfaces:**
- Consumes: `assignToMeAction`, `AssignToMe` (Task 1); `GraphMoveError`, `REFETCH_HOLD_MS`, `atMost` (`useGraphItemMove.ts`); `updateWorkItem(projectKey, itemNumber, { assignee_id }, ns)`; `invalidateWorkItemQueries(qc, projectKey, itemNumber, ns, opts?)`.
- Produces:
  ```ts
  // web/src/hooks/useGraphItemAssign.ts
  export interface GraphItemAssign {
    /** Node ids whose assignment is saving; held until the graph has refetched, for at most REFETCH_HOLD_MS. */
    pending: ReadonlySet<string>
    /** Node ids assigned in the last ASSIGNED_SHOWN_MS: their card shows "Assigned to you". */
    assigned: ReadonlySet<string>
    /** The last failed assignment's error and item display ID, until dismissed or the next assignment starts. */
    error: GraphMoveError | undefined
    dismissError: () => void
    /** Assigns the node to `userId`. Resolves when it settles; never rejects. A node already pending is ignored. */
    assign: (node: GraphNode, userId: string) => Promise<void>
  }
  export function useGraphItemAssign(): GraphItemAssign
  ```
  `GraphCardLayerProps` and `GraphSelectionCardProps` each gain `assign: GraphItemAssign`. `AgentButtonProps` gains `assignHint?: boolean`.

- [ ] **Step 1: Write the failing E2E tests** in `graph-select.spec.ts`, inside `test.describe('Graph selection card', …)`:

  - **Update `Start agent starts a session from the card`.** Its last block ("Someone else's item offers the hint…") becomes: on `unowned`, `card.getByRole('button', { name: 'Assign to me', exact: true })` is visible, and `card` does `not.toContainText('Assign this item to yourself to start an agent.')`. Click the button, then expect `card.getByRole('button', { name: 'Start agent', exact: true })` visible with `{ timeout: 10000 }`.
  - **`Assign to me takes an unassigned item in one click (ADEVT-922)`.**
    - Set up: `itemIn(…, 'Free to take', [])` and `itemIn(…, 'Beside it', [])`, related.
    - Open the graph and select the first item.
    - Arm `page.waitForRequest` for its PATCH, then `holdPatch(page, testProject.key, item.item_number)`.
    - Click **Assign to me** and `await held.arrived`. Expect the button `toBeDisabled()` and the request's `postDataJSON()` to equal `{ assignee_id: testUser.id }`.
    - `held.release((route) => route.continue())`. Expect `card.getByTestId('work-item-graph-card-assigned')` to have text `Assigned to you`, then reach count 0 within `{ timeout: 5000 }`. The button's count is 0 afterwards.
    - Click **Details**: `card.getByTestId('work-item-graph-card-people')` contains `testUser.displayName`.
    - `api.getWorkItem(…).assignee_id` is `testUser.id`.
  - **`a failed Assign to me names the item in the banner and leaves it unassigned (ADEVT-922)`.**
    - Same setup, then `holdPatch` and `held.release((route) => route.fulfill({ status: 500, json: { error: 'boom' } }))`.
    - `page.getByRole('alert').filter({ hasText: \`${item.display_id}: \` })` is visible.
    - The button is enabled again.
    - `api.getWorkItem(…).assignee_id` is `null`.
  - **`the user's own item offers no Assign to me (ADEVT-922)`.**
    - Create the item with `assignee_id: testUser.id` (`api.createWorkItem`), plus a related item.
    - Arm the members `waitForResponse` before `openGraph`, as the viewer test does, and await it.
    - Select the item. The button's count is 0.
  - **`a viewer sees no actions`.** Add: the button's count is 0.

  In `graph-select-namespace.spec.ts`, before "Nothing about the project went to the default namespace":
  - `selectNode(page, blocked.display_id)`.
  - Arm `page.waitForRequest` for `PATCH ${own}/items/${blocked.item_number}`.
  - Click **Assign to me** and await the request.
  - `expect.poll` on `api.getWorkItem(…, slug)` until `assignee_id` is `testUser.id`.

- [ ] **Step 2: Run them and watch them fail.** Use the per-spec Docker stack from `docs/claude/e2e-one-spec-docker.md`, with `C="docker compose -f docker-compose.e2e.yml -p weaver-e2e-adevt922"`, auth directory `/tmp/e2e-auth-adevt922`, through `loom job run --mem 4`. Run `graph-select.spec.ts` under `--project=chromium --no-deps`, and `graph-select-namespace.spec.ts` under `--project=namespace --no-deps`.
  Expected: the new and updated tests FAIL, finding no **Assign to me** button. Every other test passes.

- [ ] **Step 3: Implement the copy.** Add after `workitems.graph.card.moving` in `en.json`, and translated in the other 8 files:
  - `"workitems.graph.card.assignToMe": "Assign to me"`
  - `"workitems.graph.card.assigned": "Assigned to you"`

- [ ] **Step 4: Implement `useGraphItemAssign`.** Model it on `useGraphItemMove`:
  - a `useMutation` whose `mutationFn` sends `{ assignee_id: userId }` with the node's namespace;
  - an `onSuccess` that returns `atMost(invalidateWorkItemQueries(…, nsOf(node)), REFETCH_HOLD_MS)`;
  - an `onError` that invalidates with `{ itemOnly: true }`;
  - a ref set of ids in flight for the guard.

  On success, add the id to `assigned` and remove it after `ASSIGNED_SHOWN_MS = 2000`. Clear the pending timers on unmount.

- [ ] **Step 5: Implement the card.**
  - `WorkItemGraphView` calls `useGraphItemAssign()` and passes `assign` through `GraphCardLayer` to each `GraphSelectionCard` and on to `LoadedCard`.
  - Pull the view's move-error banner JSX out into a local `ItemErrorBanner({ error, onDismiss }: { error: GraphMoveError; onDismiss: () => void })`, unchanged. Render it for `move.error` and for `assign.error`.
  - In `LoadedCard`:
    - `const memberRole = members?.find((m) => m.user_id === user?.id)?.role`;
    - `myRole` becomes `memberRole ?? (globalAdmin ? 'owner' : null)`;
    - `const offer = assignToMeAction(node.assigneeId, user?.id, memberRole)`.
  - Inside the `canEdit` block, just before `AgentButton`:
    - while `assign.assigned.has(node.id)`: `<span role="status" data-testid="work-item-graph-card-assigned">` with a green `<Check className="h-3.5 w-3.5" aria-hidden="true" />` and `t('workitems.graph.card.assigned')`, styled `inline-flex items-center gap-1 text-xs text-green-700 dark:text-green-400`;
    - otherwise, when `offer === 'assign'`: a `<Button size="sm" variant="secondary">` labelled `t('workitems.graph.card.assignToMe')`, `disabled` and showing a `<Spinner size="sm" />` while `assign.pending.has(node.id)`, whose click calls `void assign.assign(node, user!.id)`.
  - Pass `assignHint={offer !== 'assign'}` to `AgentButton`.
  - Start agent shows beside the check as soon as the refetch makes the user the assignee. This is my call: the spec says "then", and waiting 2 s to show it would only delay it.

- [ ] **Step 6: Implement `assignHint`** in `AgentButton`. It defaults to `true`. When it is `false` and `!isAssignee`, return `null` instead of the "Assign this item to yourself to start an agent." text. `AgentSessionPane` and the item page are unchanged.

- [ ] **Step 7: Update `docs/ARCHITECTURE.md`.** In the card's list of actions, add "**Assign to me** (offered by `assignToMeAction` to a real owner, admin or member; it replaces `AgentButton`'s assign hint)". In the "Moves run in one view-level hook" paragraph, say that assignments run the same way in `useGraphItemAssign` (`web/src/hooks/useGraphItemAssign.ts`), with the node's namespace and the same refetch hold.

- [ ] **Step 8: Run the web gate.** `loom job run --mem 4 -d "ADEVT-922 test-web" -- nix develop -c make test-web`. Expected: lint, Vitest (with the i18n completeness suite), `tsc -b` and the build all pass.

- [ ] **Step 9: Run the E2E specs again** (rebuild `web` and `playwright` in the stack). Expected: both files PASS.

- [ ] **Step 10: Commit**

```bash
git add web/src/hooks/useGraphItemAssign.ts web/src/hooks/useGraphItemMove.ts web/src/components/agent/AgentButton.tsx \
  web/src/components/workitems/graph/GraphSelectionCard.tsx web/src/components/workitems/graph/GraphCardLayer.tsx \
  web/src/components/workitems/graph/WorkItemGraphView.tsx web/src/i18n/*.json docs/ARCHITECTURE.md \
  test/e2e/tests/workitems/graph-select.spec.ts test/e2e/tests/workitems/graph-select-namespace.spec.ts
git commit -m "[ADEVT-922] Graph card: Assign to me for an unassigned item"
```

---

### Task 3: Taking over another member's item

**Files:**
- Modify: `web/src/hooks/useGraphItemAssign.ts`, `web/src/components/workitems/graph/GraphSelectionCard.tsx`, `web/src/components/workitems/graph/WorkItemGraphView.tsx`, the 9 files in `web/src/i18n/`, `docs/ARCHITECTURE.md`
- Test: `test/e2e/tests/workitems/graph-select.spec.ts`

**Interfaces:**
- Consumes: Task 2's `GraphItemAssign`.
- Produces: `assign: (node: GraphNode, userId: string, takeOverFrom?: string) => Promise<void>`. With `takeOverFrom` (the current assignee's display name), it asks first and resolves without saving on Cancel or dismiss. `GraphItemAssign` gains `dialog: JSX.Element | null`: the take-over dialog, which the view renders once.

- [ ] **Step 1: Write the failing E2E test `Assign to me on another member's item asks first; Cancel and Escape keep them, confirm takes it (ADEVT-922)`.**
  - **Set up:**
    - `holder = await createLoggedInUser(request, getAdminToken(), \`e2e-holder-${randomUUID().slice(0, 8)}@test.local\`, 'E2E Holder')`;
    - `api.addMember(request, testUser.token, testProject.key, holder.id, 'member')`;
    - an item `'Held by someone'` created with `assignee_id: holder.id`, related to a second item;
    - a collector of PATCHes to the item's path, registered before `openGraph`.
  - **Ask, then Cancel:** select the item and click **Assign to me**. The `page.getByRole('dialog')` has heading `Take over from E2E Holder?` (`exact: true`) and contains `${item.display_id} is assigned to E2E Holder.` Click **Cancel**: the dialog is hidden, the collector is empty, and `assignee_id` is still `holder.id`.
  - **Ask, then Escape:** click **Assign to me** again and press `Escape`. The dialog is hidden, `selectionCard(page)` is still visible with `data-item` equal to the item's display ID, and the collector is empty.
  - **Ask, then confirm:**
    - arm `page.waitForResponse` for the PATCH;
    - click **Assign to me**, then the dialog's `Assign to me` button;
    - await the response;
    - the dialog is hidden, `work-item-graph-card-assigned` reads `Assigned to you`, and `assignee_id` is `testUser.id`.
  - **Clean up:** in `finally`, `api.deactivateUser(request, getAdminToken(), holder.id).catch(() => {})`.

- [ ] **Step 2: Run it and watch it fail** (the Task 2 stack, `graph-select.spec.ts`). Expected: FAIL. The holder's item offers no **Assign to me**.

- [ ] **Step 3: Implement the copy.** Add to all 9 files, translated, keeping both placeholders:
  - `"workitems.graph.card.takeOverTitle": "Take over from {{name}}?"`
  - `"workitems.graph.card.takeOverBody": "{{id}} is assigned to {{name}}. Assign it to you instead?"`

- [ ] **Step 4: Implement the dialog in `useGraphItemAssign`** the way `useStartBlockedConfirm` asks:
  - a promise resolved by Cancel or by the `Modal`'s `onClose`;
  - a pending question answered with `false` when a new one starts, or when the hook unmounts;
  - `data-testid="graph-take-over-confirm"` on the body;
  - buttons `common.cancel` (secondary) and `workitems.graph.card.assignToMe` (primary).

  The node's id is claimed for the whole question, as `useGraphItemMove` claims it, so a second click while the dialog is open is ignored. Render `{assign.dialog}` beside `{move.dialog}` in `WorkItemGraphView`.

- [ ] **Step 5: Implement the card.**
  - Show the button for `offer === 'assign' || offer === 'takeOver'`.
  - For `takeOver`, pass `takeOverFrom`: the assignee's `display_name` from `members`, or `t('common.unknown')` when they aren't in the list.
  - Pass `assignHint={offer === 'none'}`.

- [ ] **Step 6: Extend `docs/ARCHITECTURE.md`.** The Assign to me sentence from Task 2 says that taking another member's item asks first, in a dialog the hook owns, so it outlives the card.

- [ ] **Step 7: Run the web gate and the E2E specs again** (Task 2's Steps 8 and 9). Expected: PASS.

- [ ] **Step 8: Commit**

```bash
git add web/src/hooks/useGraphItemAssign.ts web/src/components/workitems/graph/GraphSelectionCard.tsx \
  web/src/components/workitems/graph/WorkItemGraphView.tsx web/src/i18n/*.json docs/ARCHITECTURE.md \
  test/e2e/tests/workitems/graph-select.spec.ts
git commit -m "[ADEVT-922] Graph card: Assign to me asks before taking over another member's item"
```

---

### Final verification

- [ ] Tear down the per-spec stack (`$C down -v --rmi local --remove-orphans`).
- [ ] Run the full suite: `loom job run --lock weaver-e2e --mem 4 -d "ADEVT-922 e2e" -- nix develop -c make test-e2e`. Expected: PASS. If a spec this branch didn't touch fails, check it against `main` before calling it unrelated.
- [ ] Run `loom job run --mem 4 -d "ADEVT-922 lint-docs" -- nix develop -c make lint-docs`. Expected: PASS. ARCHITECTURE's new paths and names must resolve.
