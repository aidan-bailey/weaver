---
status: approved
item: ADEVT-701
builds_on:
  - docs/superpowers/specs/2026-12-10-dedicated-graph-page-design.md
---

# The graph's selection card: more to read, several open (ADEVT-701)

## Intent

Piece 2 of the Graph page (ADEVT-587) put a card beside the selected node with the item's ID,
title, status and a few actions. The owner's verdict after a day of use: "the information provided
is far too limited". To judge an item they still open its page.

Their goal, in their words: "I'm trying to get to the point where I can do everything from the
graph, in the meantime I'll still need to go to the item page every now and then."

This item makes the card tell them enough to judge an item where it is drawn, and lets them keep
several cards open, "just having context of multiple issues at once". It adds no new actions. It is
one step toward the goal, and it shapes the card so later steps add to it without reshaping it.

## Goals

- **The card reads like a short item page.** The owner picked what it shows from a mockup of nine
  parts:
  - type, coloured status and priority;
  - the description;
  - the agent: its state, how long, its branch and its last message;
  - repository and branch state;
  - the latest comment;
  - assignee and dates;
  - labels and milestone.
- **A small card that opens** (the owner's choice of three layouts). Closed, it is about the size of
  today's card. **Details** opens the rest in place.
- **Several cards open at once.** A card can be pinned. A pinned card stays where it is on the
  screen, can be dragged, and is tied to its dot by a thin line (the owner's choice of three
  placements).
- **One item stays current.** The ring, the dock, Escape and Find keep the rules piece 2 gave them.
- **The six open follow-ups on the card are closed here** (my call; see "Follow-ups folded in").

## Non-goals

- **New actions.** The card keeps Mark done, Move to, Start agent and Open item. Editing a field,
  commenting, assigning and everything else stay on the item page for now.
- **The dot's ring and halo spelled out in words** (Can start, Ready to be done) and **a list of the
  item's links** on the card. The owner left both out of their pick; the graph draws them and the
  hover tooltip names the links.
- **Merged or pushed state.** Weaver has no such notion today. It arrives with piece 5 (ADEVT-590),
  which adds its row to the card's Repository section.
- **Selecting several items for a bulk change.** Pinned cards are for reading side by side. Each
  card acts on its own item only.
- **Remembering pinned cards** across a reload or a visit to another page.
- **Moving a pinned card with the keyboard**, and resizing a card.
- **A new API endpoint or parameter.** Everything comes from requests the web app already makes.
- **Piece 4's zoomed-in cards** (ADEVT-589). This design only keeps them possible; see
  "What this leaves for piece 4".

## Anti-goals

- **A card that still sends the owner to the item page to read** the description, the latest
  comment or what the agent last said.
- **A canvas that janks.** Panning with five cards open costs style and attribute writes per camera
  frame: no React state, no layout read.
- **Clicking around leaves a trail.** Opening, pinning or expanding a card changes no item and
  creates no chat. Ten clicks on ten dots leave one card, as today.
- **A request to the wrong namespace** for a card on another namespace's item at `/d/graph`.
- **A card that disagrees with the rest of Weaver.** Status, type, priority and labels are drawn
  with the components List and Board use; agent state reads as piece 3 words it.
- **A card that costs more than today's until it is opened.** A closed card makes the requests
  today's card makes and no others; Details adds the comments and the milestones. No card polls
  faster than the idle rate (30 s), and none polls a session that is not live.

## Constraints

- **Build on ADEVT-588, after it is on `main`.** Its plan
  (`docs/superpowers/plans/2026-12-11-graph-page-3-agent-marks.md` on branch
  `aidanb/adevt-588-graph-page-3-agent`) gives the view an `agentSessions` map, joins it to nodes as
  `NodeAgent`, and in a task not yet built passes `agent?: NodeAgent` to the card with an
  `agentStateLines` helper. This design uses those. The build plan is written once ADEVT-588 is on
  `main`, against what landed, not against its plan. Its plan passes `agent` for the selected node
  only; here the view passes each card its own `agents.get(id)`.
- **The shared view.** `WorkItemGraphView` serves the Graph pages and the Items page's Graph view,
  so both get all of this. The Items page's canvas is short (`h-[60vh] min-h-80`); the card must
  work there.
- **Web rules** (`web/CLAUDE.md`), those this touches:
  - every string in `en.json` and the eight other locales;
  - no function-valued Sigma styles;
  - a component observing an errored query stays mounted;
  - a mutation's result is read with `await mutateAsync(...)`;
  - never a `<Modal>` over a `<Modal>`; no native `title` tooltips;
  - every request, query key and invalidation for another namespace's item carries that namespace
    through `paneNamespace` (`web/src/utils/agentDock.ts`);
  - labels are drawn with `LabelChip`;
  - inner scrollers get `overscroll-contain`;
  - unit tests cover pure modules only, free of `@/api/client`.
- **What the data offers today** (checked in the code on 2026-12-11):
  - *Graph rows are full list rows.* `GraphItem` is a compile-time `Pick`; at runtime each row
    carries `description` in full, `label_details`, `milestone_id`, `due_date`, `created_at`,
    `updated_at`, `reporter_name` and `repositories` (`{id, name, url, provider}`, absent when the
    item has none). No row carries an assignee name or a milestone name.
  - *Comments.* `GET …/items/{n}/comments` returns every comment oldest first, with no limit or
    order parameter. `listComments` and `useComments` take no namespace. A comment carries
    `author_id`, no author name, and may be an inline (anchored) comment or a reply.
  - *Agent sessions.* The lists the graph pages poll carry state, wait reason and verdict. Branch,
    state-since and last message exist only on loom's `Session` object, which only
    `GET …/items/{n}/agent-session` returns (`useAgentSession`, which takes a namespace), and only
    for a live session. That request reads loom live, so each poll of it has a cost. An ended
    session has `loom: null`. At the All level an ended session is not in the list at all.
  - *What today's card already requests.* For an editor, `AgentButton` calls
    `useAgentSession(projectKey, itemNumber, { enabled, tabOpen: false, namespace })` for its item
    whether or not anything is open: every 30 s while the session is live, not at all once it is
    not. The card also calls `useMembers` and `useProjectWorkflow`, which are cached per project and
    do not poll. A numeric `refetchMs` passed to `useAgentSession` overrides its
    stop-when-not-live rule, so the card passes none.
  - *The canvas reports one node's screen point* per camera frame (`onSelectedMove`), the selected
    one. Nothing in production code returns another node's point.
  - *Shift-click on a node* does nothing special today: it selects.
  - *Relative time.* `formatRelativeTime` (`web/src/utils/duration.ts`) returns hard-coded English.
- **Status moves** keep piece 2's rules unchanged: the item type's workflow, the Board's guards,
  pending for up to a minute, warnings in `TransitionWarningsBanner`.

## Approaches

**Where the information lives.** The owner chose between three mockups of the same seven parts:

- **A bigger card beside the dot.** Everything on one card that follows the dot. It covers about a
  third of the canvas and lands somewhere different for every dot.
- **A small card that opens (chosen).** The canvas stays readable while clicking around; the detail
  is one click away, and the card remembers how it was left.
- **A panel on the canvas's edge** (my recommendation). Room for everything, actions always in the
  same place; the eye travels between the dot and the edge. The owner passed it over.

A fourth idea, a third view in the dock beside Assistant and Agent, was dropped: the dock belongs to
every page, so that is a dock project.

**Where pinned cards sit.** The owner chose between three mockups:

- **On their dots.** Least to build, but neighbouring items' cards overlap, which is exactly when
  the owner wants to read both.
- **Floating where they are put (chosen).** Pinning lets go of the dot; the card stays on the
  screen, can be dragged, and a line ties it to its dot.
- **In a tray on the left edge.** Always tidy, but the cards leave their dots, and it is close to
  the panel the owner passed over.

**How it is built** (my call; the owner talks in outcomes):

1. **One card layer over a small pure model (chosen).** A pure module holds the open cards: which
   item is current, which are pinned, where each pinned card sits, which have Details open. A layer
   component draws them all. It replaces today's single anchored card.
   - *For:* the rules (what a click, Escape or a refresh does to the set of cards) are unit-testable
     without a DOM; one mechanism places every card.
   - *Against:* it rewrites the placement code piece 2 shipped a day ago.
2. **Keep today's anchored card and add pinned cards beside it.** Less change to working code, but
   two mechanisms that must agree about the same item when the current card is pinned.
3. **Build piece 4's card layer now and make this a mode of it.** Dropped: piece 4 has no plan, its
   cards follow dots and have a different job, and it would hold this item behind a larger one.

Dragging is hand-written with pointer capture, as `AssistantResizeHandle` does it. A floating-window
library was not worth a dependency for one behaviour.

## Design

### The card, closed

About 320 px wide, the same width closed and open. From the top:

- **Header:** the display ID, `TypeBadge`, `StatusBadge` (with the statuses of the item type's
  workflow, which the card already loads), `PriorityBadge`, then **Pin** and **Close**.
- **Title,** clamped as today.
- **State line:** the Blocked chip and the sub-item rollup, as today (my call: nothing the card
  shows today is taken away), and the agent's state in words from piece 3. While a move is pending
  the status reads "Moving to …" as today.
- **Actions,** for a caller who may edit the item's project: Mark done, Move to, Start agent, under
  piece 2's rules, unchanged.
- **Open item** sits in the actions row, for everyone, no longer a text link on its own row. It is
  an anchor (`Link`) styled as the secondary button. A plain click is intercepted and goes through
  the view's `onOpen`, the path a double-click on the dot takes; Ctrl/Cmd-click and middle-click are
  left to the browser and open a new tab.
- **Details** toggle at the row's end.

A viewer sees everything but the three editing actions. A stand-in shows what it holds (ID, title,
status), Pin, Close and Open item, and has no Details: its row was never loaded (my call).

### The card, open

Details adds these sections below the actions, in this order (my call: what decides "is this done"
first, reference last). A section with nothing to show is left out, never drawn empty.

1. **Agent.** The section exists when the view's session list gives the item an agent
   (`NodeAgent`), and its state words always come from that list, as on the closed card.
   - *A live session* (the list gives it a mark) adds, from the detail request's `loom` object: how
     long it has been in its state (`since`), its branch, and its last message, read the way the
     Needs-you feed reads it (wait reason, else gist, else last message), two lines clamped. While
     that request loads the lines are a placeholder; if it fails, the error and Retry.
   - *An ended session:* the state words only, and no detail lines even if a cached detail says
     otherwise. The list wins where the two disagree.
   - *No agent in the list* (none, or an ended one at the All level): no section.
   - *Loom off:* no section and no request.
2. **Latest comment.** The newest comment that is neither a reply nor an inline comment (my call:
   the agent's "Done" summary is such a comment; replies and inline comments need their context):
   its author, when, and its body as Markdown, clamped to a few lines.
3. **Description.** Rendered as Markdown, clamped to a few lines with a fade, with **Show more** to
   remove the clamp. An item with no description has no section.
4. **Repository.** The names of the item's repositories, each a link to its `url`. Piece 5 adds
   merged state here.
5. **People and dates.** The assignee by name, or Unassigned; updated and created as relative
   times; the due date when set.
6. **Labels and milestone.** `LabelChip`s from `label_details`; the milestone's name.

The card is never taller than the canvas: past that it scrolls inside, as today. Opening Details or
Show more re-measures and re-places the card.

**A new card starts the way the last one was left.** Whether Details is open belongs to each card,
and a card keeps it when it is pinned or unpinned. A card that opens (a click on a dot, a
Shift-click) starts from a per-user preference, and every Details toggle on any card writes that
preference (`usePreference`/`useSetPreference`, as the graph pages remember `showDates`). Show more
is not remembered.

### Where each part comes from

| Part | Source | Request |
|---|---|---|
| Type, status, priority, title, description, labels, dates, repositories | the graph row | none new |
| Assignee name | `useMembers(projectKey, ns)` | already made by the card |
| Status colour, moves | `useProjectWorkflow(projectKey, type, ns)` | already made by the card |
| Agent state in words | the view's `agentSessions`, as piece 3 joins it | none new |
| Agent branch, since, last message | `useAgentSession`, with `AgentButton`'s options | already made by an editor's card; a viewer's card makes it only while Details is open |
| Latest comment | `useComments`, with a namespace added | only while Details is open |
| Comment author's name | as `CommentList` resolves it | follows `CommentList` |
| Milestone name | `useMilestones(projectKey, ns)` | only while Details is open and the item has a milestone |

- **`GraphNode` grows.** The model copies what the card reads from the row onto the node:
  `description`, `labelDetails`, `milestoneId`, `dueDate`, `createdAt`, `updatedAt`, `repositories`.
  `GraphItem`'s `Pick` grows to match. A stand-in carries none of them.
- **The agent detail request** is the one `AgentButton` already makes, with the same options and so
  the same query: the Agent section adds an observer, not a request. It uses the dock's query key
  too, so the current item's card and the dock's Agent view share it. A card asks at the idle rate
  (30 s), never at the dock's 5 s, and not at all once the session is not live. A viewer's card has
  no `AgentButton`, so it makes the request only while its Details is open.
- **Comments gain a namespace.** `listComments` and `useComments` take an optional namespace and
  widen their query key with it only for another namespace, as `paneNamespace` and `namespacedKey`
  do elsewhere. Callers that pass none behave exactly as before. The comment mutations are not
  touched: the card writes no comment.
- **Loading and errors.** A section whose request is loading shows a one-line placeholder; one whose
  request failed shows the error through `getLocalizedError` with Retry. The section's component
  stays mounted while its query is in error.
- **Relative times** come from a new pure helper built on `Intl.RelativeTimeFormat` with the
  current i18n language, unit-tested. `formatRelativeTime` and its callers are left alone.
- **Markdown** uses the shared `getMarkdownComponents`, as the item page's comments do. This is
  Weaver's own item text, not GitHub issue text.

### Several cards

**Terms.** The *current* item is the selected one: it has the ring and the dock shows it. A card is
*pinned* or not. At most one unpinned card exists, and it is always the current item's.

- **A click on a dot** makes that item current and opens its card beside the dot, replacing the
  previous current card unless that one is pinned. If the item's card is already pinned, the click
  makes it current and brings that card to the front; no second card opens.
- **Pin** on a card pins it. The card stays exactly where it is on the screen and stops following
  the camera. The item stays current.
- **Unpin** on the current item's card sends it back beside its dot. On any other card it closes the
  card, since only the current item may have an unpinned one.
- **Shift-click on a dot** toggles that item's pinned card and never opens the item page:
  - *no card:* it opens one already pinned, at the place it would hang beside the dot, without
    changing the current item or the dock (my call: it adds context without moving what the owner
    is working on);
  - *the current item's unpinned card:* it pins it where it is, as Pin does;
  - *a pinned card, current or not:* it closes it, as Close does.
  - With Shift held, the second click of a double-click is ignored, as a Ctrl/Cmd double-click is
    ignored today.
- **A press anywhere on a card** brings it to the front.
- **A click on a pinned card makes its item current,** so the ring and the dock follow what the
  owner is reading. It does not move the camera.
  - It counts for a click anywhere on the card, its buttons included (Details, Mark done, Move to,
    Start agent, Open item), which then do their own work.
  - It does not count for Close, for Pin and Unpin, or for a press that turns into a drag.
  - The previous current item's card, if unpinned, closes, exactly as when another dot is clicked:
    an unpinned card is the one that gives way.
- **Escape, or a click on empty canvas,** clears the current selection. The current card closes
  unless it is pinned. Pinned cards stay. An open Move to menu still takes Escape first.
- **Close** on a card closes that card. Closing the current item's card clears the selection, as
  today.
- **Close all** appears in the view's toolbar while any card is pinned, with the count, and closes
  every pinned card. It leaves the current unpinned card alone. The toolbar is the shared view's, so
  the Items page's Graph view has it too.
- **Dragging.** A pinned card is dragged by its header. It cannot leave the canvas. When the canvas
  shrinks, cards are pushed back inside.
- **Overlap.** Cards may overlap; the last one clicked or dragged is on top.
- **The tie line.** A thin line runs from each pinned card to its dot while the dot is on the
  canvas, and is hidden while it is not. The current item's unpinned card needs none.
- **The hover tooltip** is hidden for the current item only, as today. Hovering the dot of a pinned
  card that is not current still shows it.
- **What closes a card without the owner.** A card lives while its item is drawn: in the graph, and
  not hidden by the unlinked toggle, the test today's selection uses. A refresh that drops the item,
  or the toggle hiding it, closes its card, pinned or not, and it does not come back if the item
  does. A new load (a changed filter) clears the current selection as today and keeps the pinned
  cards whose items are still drawn, found by item ID.
- **Leaving the view loses the cards:** another page, or the Items page's switch to List or Board.
- **No cap** on pinned cards (my call). Each costs one line per frame and what one card costs today:
  for an editor, one agent request every 30 s while its session is live.
- **The dock** follows the current item exactly as piece 2 built it. Pinning, unpinning, dragging
  and Shift-click never touch it.

### How the layer works

- **The model** is a pure module beside `workItemGraphActions.ts`: the list of open cards (item ID,
  pinned, position when pinned, whether Details is open, order), the current item, and one function
  per event above that returns the next state. The view holds it in React state; it changes on
  clicks, never per frame.
- **A pinned card's position** is its top-left corner in pixels from the canvas's top-left. A resize
  only pushes it back inside; nothing is scaled.
- **The canvas reports every tracked node.** `onSelectedMove` becomes a report of the screen point
  and radius of each node the view asks about (the current one and every pinned one), once per
  camera frame, synchronously, as today. A node that is hidden or gone reports null.
- **Per camera frame** the view writes the current card's transform, as today, and each tie line's
  end points. Card sizes and pinned positions are cached and re-measured only by a
  `ResizeObserver`, as today. Pinned cards are not touched by a camera frame at all.
- **Shift-click** needs the canvas to tell a shift-click from a click. Ctrl/Cmd-click and
  middle-click keep opening a new tab.
- **Cards stay outside Sigma's container,** as today, so Sigma never sees a press, a wheel turn or
  a double-click on a card.
- **The test handle** gains what the E2E specs need: the open cards with their item, whether each
  is pinned and current, and each card's rectangle.

### Follow-ups folded in

- **ADEVT-692.** When the item type's workflow fails to load, the card says so in the actions row
  with `getLocalizedError` and a Retry, and still offers no move.
- **ADEVT-693.** The layer holds a ref to each card. Nothing finds a card with
  `querySelector('[role="group"]')`.
- **ADEVT-694.** On the Items page, the view's `onOpen` (the card's Open item and a double-click on
  a dot) takes the same path as a click on a list row, so the list's filter is saved first.
- **ADEVT-696.** The Move to menu handles Home and End, closes on Tab and on Escape from its toggle,
  and the toggle names the menu with `aria-controls`: the keyboard model of `LabelListbox`.
- **ADEVT-697.** When a card closes with the focus inside it, the focus goes to the canvas.
- **ADEVT-700.** The Start agent dialog is rendered by the view, keyed by the item it was opened
  for, so a card closing or a refresh does not unmount it mid-start. One dialog at a time.

### What this leaves for piece 4

Piece 4 (ADEVT-589) draws a small card on every dot in view when zoomed in, and says the selected
one "carries the selection card's actions in place, and no separate selection card is drawn".

- The closed card's header, state line and actions are components piece 4 can draw in place.
- Pinned cards float on the screen, so they are unaffected by the switch between dots and cards.
- How Details opens from a zoomed-in card is piece 4's to decide. The simplest reading is that the
  selected zoomed-in card gets the same Details toggle.

### Strings

New keys under `workitems.graph.card` in `en.json` and the eight other locales: Pin, Unpin, Details,
Show more and Show less, the section headings, Unassigned, the Close all button with its count, the
loading and retry lines, and the workflow-load error.

### Docs

- `docs/ARCHITECTURE.md`: the Graph page's part gains the card layer, pinned cards and where the
  card's detail comes from.
- `docs/claude/other-namespace-components.md`: comments and milestones join the requests a card
  makes for another namespace's item.

## Testing

- **Unit** (pure modules):
  - the cards model: every event in "Several cards" (click, click on a pinned item, pin, unpin on
    the current and on another card, Shift-click in each of its three cases, a click on a pinned
    card with an unpinned current card open, Escape, Close, Close all, an item dropped by a
    refresh, a new load), Details starting from the preference, and keeping cards inside a
    shrinking canvas;
  - which comment is the latest (replies and inline comments skipped, none when there is none);
  - the relative-time helper in two languages;
  - the model copying the new fields onto a node, and none onto a stand-in.
- **E2E**, through the canvas's test handle, extending `graph-select.spec.ts`,
  `graph-select-namespace.spec.ts` and `graph-view.spec.ts`:
  - Details shows the description, the latest comment, the assignee, a label and the milestone, and
    a second card opens the way the first was left;
  - with a live session, the open card shows the branch and the last message; with loom off, no
    agent section and no agent request;
  - Pin keeps a card open when another dot is clicked; the pinned card does not move when the camera
    pans; dragging moves it and it stays inside the canvas;
  - Shift-click opens a pinned card and leaves the current item and the dock alone;
  - Escape closes the unpinned current card and leaves pinned ones; Close all closes them;
  - a click on a pinned card makes its item current, the dock follows, and the other item's
    unpinned card closes; Close on a pinned card that is not current changes neither;
  - Mark done on a pinned card that is not current moves that card's item and makes it current;
  - a viewer sees Details and no editing actions;
  - at `/d/graph`, the comments and milestones requests of a card on another namespace's item go to
    that namespace;
  - a failed workflow load shows the error and Retry (ADEVT-692);
  - the Start agent dialog survives its card closing (ADEVT-700);
  - closing a card with the focus inside returns the focus to the canvas (ADEVT-697);
  - on the Items page, Open item from the card saves the list's filter (ADEVT-694).

## Calls I made (for the owner to check)

1. **The Blocked chip and the sub-item rollup stay** on the closed card, though "ring and halo in
   words" was left out of the pick: they are there today.
2. **The sections' order:** agent, latest comment, description, repository, people and dates,
   labels and milestone.
3. **"Latest comment" skips replies and inline comments.**
4. **The Repository section names repositories only** until piece 5. The branch name is in the
   Agent section, and only for a live session.
5. **Shift-click pins without changing the current item or the dock.** A click on a pinned card
   does change them, its buttons included, and closes the other item's card if that one is unpinned.
   Close, Pin and dragging change neither.
6. **Unpin closes a card that isn't the current item's.**
7. **A changed filter keeps pinned cards** whose items are still drawn, and clears the current
   selection as today.
8. **No cap on pinned cards.** Each editor's card with a live session asks for it every 30 s, as
   today's one card does.
9. **Details is remembered per user, not per project.** Show more is not remembered.
10. **The card loads all of an item's comments** to show one, as the item page does. An API limit
    is left for the day it is slow.
11. **A stand-in has no Details.**
12. **All six follow-ups are in.**
13. **This is built after ADEVT-588 merges,** and its build plan is written then.
14. **A card's Details state is its own;** any card's toggle sets how the next new card starts.

## Left to the builder

- The card's exact width, clamps and spacing, and how the tie line meets the card.
- The shape of the canvas's tracked-node report and of the cards model.
- How the Start agent dialog is lifted out of `AgentButton` into the view.
- How the Items page's row click saves the filter, and routing Open item through it.
- How `CommentList` resolves an author's name, and following it.
- The preference key for Details, and the test handle's new methods.
