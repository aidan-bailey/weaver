# Graph selection card: Assign to me (ADEVT-922)

## Intent

Let the user take a work item from the work item graph without leaving it. Today the card's agent
slot reads "Assign this item to yourself to start an agent." and offers no way to do that, so
starting an agent on an unassigned item means going to the item page and back.

## Goals

- An **Assign to me** button on a loaded item's selection card (`GraphSelectionCard.tsx`).
- A click assigns the item to the current user; on an item someone else holds, it asks first.
- The card shows the new assignee once the graph has refetched: the button goes away, Start agent
  appears where loom is on, and the Details' Assignee row names the user.

## Non-goals

- No button on the nodes themselves.
- No Unassign, and no picker for assigning anyone else (the item page has those).
- No assignee on the canvas (node colour, mark or tooltip).

## Anti-goals

- Taking over someone else's item in one accidental click.
- A button that the API then refuses (an assignee must be a project member and not a viewer or
  customer: `api/internal/service/workitem.go`).
- A button that flashes back for a moment after the save, before the refetch lands.

## Approaches

- **Placement.** *Card (chosen):* the card already has the actions row, the edit permission, the
  item's namespace and the dead-end hint text this button replaces. *On the nodes (rejected):* Sigma
  draws nodes on a canvas, so a button there needs its own hit-testing and its own permission and
  namespace handling.
- **An item someone else holds.** A: one-click takeover (no guard against a misclick). B: hide the
  button, so taking over means the item page. **C (chosen by Aidan):** show the button and confirm
  "Take over from <name>?" before reassigning.

## Behaviour

| The item's assignee | The card shows | A click |
|---|---|---|
| The current user | no button | — |
| Nobody | **Assign to me** | assigns at once |
| Someone else | **Assign to me** | opens a confirm `Modal` naming the current assignee ("Take over from Sam?"), with Cancel and **Assign to me**; assigns only on confirm |

- **Who sees it:** a user whose real project membership is a role that may be an assignee (owner,
  admin or member; never viewer or customer), from the members list the card already loads. A global
  admin who isn't a member doesn't see it: the card's existing `canEdit` falls back to `owner` for
  them, but the API would refuse the assignment. Until the members list loads, the button is
  hidden. A stand-in card shows no actions, as today.
- **The hint:** while the button shows, the card leaves out the agent slot's "Assign this item to
  yourself to start an agent." text. Elsewhere (the agent pane, and on the card when the button is
  hidden) the text stays.
- **The save:** `updateWorkItem` with `assignee_id` set to the current user, sent with the item's
  namespace through `paneNamespace`, then the same invalidation the card's moves use
  (`invalidateWorkItemQueries`, with that namespace). The button stays disabled and pending until the
  graph's refetch settles, held no longer than the moves' `REFETCH_HOLD_MS`. Use `mutateAsync` in
  the caller, not a `mutate` callback (`web/CLAUDE.md`).
- **Outliving the card:** the save, its pending state and the confirm dialog are owned at the view
  level (`WorkItemGraphView`), like `useGraphItemMove` and its start-blocked dialog, so closing the
  card mid-save or mid-question loses nothing.
- **Success:** the button's place shows a green `<Check>` reading "Assigned to you" for about 2 s,
  then Start agent or nothing. This is the repo's inline-success pattern; it matters most where loom
  is off and Details is closed, where nothing else on the card changes.
- **Failure:** the view's existing error banner, named by the item's display ID
  (`"ADEVT-12: <getLocalizedError(…, 'workitems.detail.updateError')>"`), dismissable, as a failed
  move shows today. The item is refetched so the card shows the item as it really is.
- **A filter that excludes the user's items** (for example an Unassigned filter): the item leaves
  the graph after the refetch, as Mark done already does under the default open-status filter. No
  special handling.
- **Strings:** new keys under `workitems.graph.card.*` in `en.json` and every other locale file in
  `web/src/i18n/` (enforced by `web/src/i18n/i18n.test.ts`).

## Tests

- **Vitest:** the pure decision of who sees the button and whether a click confirms, from the node's
  assignee, the user's ID and their real role. It goes in a client-free module such as
  `web/src/utils/workItemGraphActions.ts`.
- **E2E** (`test/e2e/tests/workitems/graph-select.spec.ts`), through the card in a browser:
  - an unassigned item is assigned in one click and the card shows Start agent;
  - another member's item asks first; Cancel leaves the assignee, and confirm takes it;
  - the user's own item shows no button;
  - a viewer still sees no actions;
  - another namespace's item on the All-namespaces level is assigned in its own namespace
    (`graph-select-namespace.spec.ts`).

## Left to the builder

The hook's shape (a sibling of `useGraphItemMove`, or folded into it), whether the error banner is
shared with moves, exact copy wording within the table above, and the fallback name when the current
assignee isn't in the members list (`common.unknown` or similar).
