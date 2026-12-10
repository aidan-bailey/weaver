---
status: approved
item: ADEVT-565
builds_on:
  - docs/superpowers/specs/2026-12-09-items-graph-view-design.md
  - docs/superpowers/specs/2026-12-09-assistant-and-agents-dock-design.md
---

# A dedicated Graph page (ADEVT-565)

## Intent

The owner uses the Graph view of the Items page (ADEVT-478) to see where the work stands, and wants
it to become the place they organise, administer and run the work from. Today the graph is a
picture: every action sends them to the item page and back.

Their loop, in their words, is: look around to see which items are open, working, blocked and ready
to be done; go to each ready-to-be-done item and move it to done if it is complete; check which
items have been unblocked and maybe start an agent on them; check which items have higher priority.
To decide an item is complete they see the amber halo, click into the item to read the agent's
status, then check the branch is merged into main.

This epic gives the graph its own page under Overview in the sidebar and removes each of those
trips: act on an item where it is drawn, see its agent and priority without a click, and see
whether its branch is merged.

## Goals

- **A Graph page in the sidebar**, directly under Overview, for one project and for All projects,
  with the canvas filling the window and the Items page's filters, search and saved searches.
- **Everything the Graph view does today** (ADEVT-478): the network layout, fills, rings, halo,
  stand-ins, the unlinked toggle, Find, Fit, the legend, the hover tooltip, in-place refresh.
- **Select and act.** A click selects an item instead of leaving the page. The selected item gets a
  card with Mark done, a status menu, Start agent and Open item.
- **The dock follows the selection**, so the owner can read an item's agent, answer it, start one
  or ask the assistant about the item while the graph stays put.
- **Agent state and priority on the graph**, without a click.
- **Dots from afar, cards up close** (the owner's choice of three mockups): zooming into a cluster
  opens its dots into cards that spell out each item and carry its actions.
- **Merged state.** Weaver records whether a session's branch has been merged into the repository's
  default branch, and "ready to be done" covers an item whose agent has finished and whose branch
  is merged.

## Non-goals

- Drawing a link by dragging between items (the owner: "I don't really need drawing links by
  drag"), and editing relations from the graph in any other way.
- Creating an item from a node (a sub-item, a blocker). The page keeps the Items header's ordinary
  New item button.
- Selecting several items for a bulk change.
- Saved node positions, or dragging nodes.
- A different graph library (see Approaches).
- Removing or changing the Items page's List and Board, or removing its Graph toggle.
- Merge state from loom or from the local repository. It comes from Weaver's mirror of the remote
  (the owner's choice), so it is true only after a push.
- A filter on agent state.
- The MCP tools and the MCPB bundle: unchanged.

## Anti-goals

- **A page that still sends the owner to the item page** to close an item, start an agent or read
  an agent's status.
- **A canvas that janks** while panning with cards or the selection card on screen, or a hover
  that restyles every node (function-valued Sigma styles).
- **A graph that disagrees with the rest of Weaver.** The card's status menu offers exactly the
  moves the API accepts; agent state reads as it does on List, Board and the dock; "can start" and
  "blocked" stay the Ready and Blocked rules.
- **Clicking through items leaves a trail.** Selecting ten items in a row must not create or reopen
  ten assistant chats, and must not change any item.
- **A wrong "merged".** A branch is shown as merged only when the default branch holds a merge of
  it; "unknown" is never drawn as "not merged".
- **A slower Items page or list API.** Callers that don't ask for the new data pay nothing.
- **A request to the wrong namespace** for an item drawn at the All-namespaces level.

## Constraints

- **Web rules** (`web/CLAUDE.md`), those this epic touches:
  - every string in `en.json` and the eight other locales;
  - a new page is reachable from the Cmd/Ctrl+K palette through `web/src/utils/sidebarNav.ts`;
  - anything that fills the window is sized with `--app-fill-h`, inner scrollers get
    `overscroll-contain`, and ancestors of the sticky chrome clip with `overflow-x-clip`;
  - Sigma styles take no function values; state goes through `whenState`;
  - the lazy canvas stays inside its local error boundary;
  - a component observing an errored query stays mounted;
  - a mutation whose result matters is read with `await mutateAsync(...)`;
  - never a `<Modal>` over a `<Modal>`; no native `title` tooltips;
  - every request and query key for an item of another namespace carries that namespace
    (`paneNamespace`, `web/src/utils/agentDock.ts`);
  - unit tests cover pure modules only, free of `@/api/client`.
- **The loom integration is optional.** With it off the page works, without agent marks, Start
  agent or merged state.
- **The mirror is optional** (`MIRROR_DIR`, `api/internal/config/mirror.go`). Without it, or for a
  repository with no mirror, merged state stays unknown.
- **API changes are additive** (root `CLAUDE.md`): new nullable columns, new response fields and an
  opt-in query parameter. Nothing existing changes shape.
- **Worker rules** (`api/internal/workers/CLAUDE.md`): `git` runs only through
  `api/internal/vcs/gitmirror`; work that runs git per repository is its own `PeriodicTask` with a
  time budget, never folded into `loom.sync`.
- **Database rules** (`api/internal/database/CLAUDE.md`): a new migration pair from
  `make migrate-new`, times as `timestamptz` in UTC.
- **Status moves run transition actions.** A signed-in person's `PATCH …/items/{n}` runs the
  transition's agentic actions inside the request (ADEVT-119), can take up to a minute, and returns
  `transition_action_failed` warnings. A move from the graph is such a move.
- **The page's statuses must be the item type's.** `useProjectWorkflow` called without an item type
  returns the project default workflow, which the API may refuse for an item of another type
  (`docs/claude/board-workflow-resolution.md`).

## Approaches

**What an item looks like.** The owner chose between three mockups of the same items:

- **Dots:** today's network, with more signals on each dot and a card beside the selected one.
- **Cards:** every item a card with its title, states and buttons, epics as boxes, blocking arrows
  left to right. Far fewer items fit on screen.
- **Both, by zoom (chosen):** dots for the whole picture, cards when zoomed into a cluster.

**Drawing it.** Two real ways; the owner settled it by dropping drag-to-link.

1. **Stay on Sigma v4 and lay HTML cards over the dots (chosen).** The canvas keeps drawing dots
   and lines. Cards and the selection card are HTML placed at each node's screen point, as the
   hover tooltip is placed today (`framedGraphToViewport`, the camera's `updated` event).
   - *For:* keeps the network layout, the 1,000-item cap, the layout worker, the test handle and
     the E2E specs; one graph library for this page, the Items Graph view and the memory graph.
   - *Against:* the layout spaces dots, not cards, so cards in a dense cluster overlap until the
     owner zooms further; two layers must stay in step while panning.
2. **Move the page to React Flow.** Every item is a DOM element that draws itself as a dot or a
   card from the zoom level.
   - *For:* cards, buttons, selection and drag-to-connect are built in.
   - *Against:* its main gain is drag-to-connect, which is a non-goal. It brings no layout, puts up
     to 1,000 items in the DOM, rewrites the canvas and its tests, and leaves two graph libraries.

A third idea, Sigma for the overview and a second renderer for a zoomed-in cluster, was dropped:
double the work with a visible seam.

**Merged state.** Three ways; the owner picked the second.

1. Leave the merge check manual and show only the branch name.
2. **Weaver works it out from its mirror of the remote (chosen).** No change to loom; true only
   after a push.
3. Loom reports it from the local repository. Right for unpushed merges, but needs a loom change.

**Where the graph lives.** A page of its own, with the Items page keeping its Graph toggle (my
call). Both render the same view component, so the toggle gains pieces 2 to 4. Removing the toggle
would break saved searches whose `view_mode` is `graph`.

## Design

The epic is five pieces, built and merged in this order. Each is a sub-item of ADEVT-565
(ADEVT-586 to ADEVT-590, each blocked by the one before), and is planned when it is picked up.

### Piece 1: the page

No new behaviour: the existing view on a page of its own.

- **Routes.** `/<ns>/projects/<KEY>/graph` for a project, `/<ns>/graph` for a namespace and
  `/d/graph` for all namespaces.
  - `web/src/utils/scope.ts`: add `graph` to `ScopePage`, `PROJECT_PAGES` and `GLOBAL_PAGES`
    (`NAMESPACE_PAGES`, `pageFromPath`, `scopePath` and `scopeTarget` follow from the arrays).
  - `web/src/App.tsx`: a `graph` route beside `items` under `/:namespace`.
  - `web/src/pages/ProjectDetailPage.tsx`: a `graph` route beside `items`.
  - No reserved-slug change: the namespace is read by position, and the API gains no route.
- **Sidebar and palette.** One entry in `SCOPED_PAGES` (`web/src/utils/sidebarNav.ts`), directly
  after `overview`, labelled **Graph** (`sidebar.graph`). It is not in `PROJECT_ONLY_PAGES`, so it
  is enabled under Project = All, where Overview is greyed out. The palette picks it up from the
  builder. `navigationCatalog.test.ts` and `scope.test.ts` hold hard-coded page lists that gain
  `graph`.
- **Filters.**
  - *Project level:* the same filter bar, search and saved-search selector as the Items page.
    About 430 lines of that logic sit inside `web/src/pages/WorkItemListPage.tsx` today (URL
    parsing, remembered view state, saved searches). They move into a hook both pages use; the
    Items page must behave exactly as before.
  - *All level:* the same bar as the global Items page, around `parseGlobalItemsParams`
    (`web/src/utils/globalItemsParams.ts`). The global page has no saved searches, and neither
    does this one.
  - The filter is in the URL, as on the Items pages, so a reload and a shared link restore it.
  - **Its own remembered filter** (my call). The project page remembers its filter per user and
    project under its own setting, separate from the Items page's `workitem_view_state`, so
    narrowing the graph doesn't narrow the list.
  - **First visit shows open items** (my call): every status whose category is to do or in
    progress. Done items still appear as faded stand-ins where an open item links to them.
    - The All level's filter holds categories, so the default is those two.
    - The project level's filter holds status names, so the default is the names of the project's
      statuses in those two categories, worked out when the page first opens. A project with
      custom status names gets its own names, never a fixed list.
  - **Saved searches are the project's** (my call): the same list as the Items page. Choosing one
    applies its filters and ignores its `view_mode`; one saved from this page is saved with
    `view_mode: graph`.
- **Header.** The page title, search, the refresh button with its interval, and at project level
  the New item button. No List/Board/Graph toggle.
- **The canvas fills the window.** The canvas height is hard-coded today (`h-[60vh] min-h-80` in
  `WorkItemGraphCanvas.tsx`). It becomes the caller's choice: the Items page keeps today's height,
  the Graph page sizes the view to `--app-fill-h` below its header and filter bar. The window does
  not scroll on this page at desktop widths.
- **Data.** `useWorkItemGraph` with a project or global `GraphSource`, as the Items pages build it.
- **Opening an item** still navigates in this piece; piece 2 changes the click.

### Piece 2: select and act

Applies to the shared view, so the Items page's Graph view gets it too.

- **Selection.**
  - A left click on a node selects it. A click on the empty canvas, or Escape, clears it.
  - Double-click opens the item page. Ctrl/Cmd-click and middle-click open it in a new tab, as
    today.
  - The selected node is told apart from a hovered one, keeps its label on, and keeps its lines and
    neighbours highlighted while selected.
  - Selection is a Sigma node state (`whenState`), never a function-valued style.
  - Find selects the node it moves to.
  - A refresh that removes the selected item clears the selection.
- **The selection card.** An HTML card anchored beside the selected node.
  - It stays beside the node while the camera moves. It is repositioned from the camera's
    `updated` event by writing its transform directly, not through React state per frame. (The
    hover tooltip is dismissed on a camera move today; the card is not.)
  - It hangs toward the middle of the canvas, as the tooltip does, so it stays inside it.
  - It shows the display ID, title, status, priority (`PriorityBadge`), the Blocked chip, the
    sub-item rollup, and from piece 3 the agent's state.
  - The hover tooltip is not shown for the selected node.
  - A stand-in's card shows what the stand-in holds and Open item only.
- **Actions on the card.**
  - **Status menu:** the moves the item's own workflow allows from its status, from
    `useProjectWorkflow(projectKey, item.type, namespaceSlug)`, which is how the item page agrees
    with the API.
  - **Mark done:** a one-click button when that workflow allows a move from the item's status to
    exactly one status of the `done` category. With several, the owner uses the status menu.
  - **Guards, as the Board applies them:** the start-blocked confirm (`useStartBlockedConfirm`),
    and done targets disabled while the item has incomplete sub-items.
  - **Saving:** `await mutateAsync(...)`. The card shows the move as pending, since transition
    actions can hold the request for up to a minute. Warnings show in `TransitionWarningsBanner`
    above the canvas, and a failure shows through `getLocalizedError`.
  - **After a move** the graph query is invalidated (the update's invalidation prefix already
    covers it) and merges in place: the node restyles and nothing is laid out again.
  - **Start agent:** shown when loom is on and the item has no live session, under `AgentButton`'s
    rules (the caller may edit the project and is the assignee; otherwise the "assign to start"
    text). It opens `StartAgentModal`.
  - **Open item:** a link to the item page.
  - **Who sees actions:** only a caller who may edit the item's project. At the All level the card
    decides that per item, the way `AgentSessionPane` decides `canManage`.
  - **Other namespaces:** at `/d/graph` an item can belong to a namespace other than the active
    one. Every request, query key and invalidation of the card carries the item's namespace. The
    update mutation takes none today and gains one.
- **The dock follows the selection.**
  - Selecting an item makes the dock show that item, on whichever of Assistant and Agent the dock
    last showed, and opens the dock if it is closed (my call: the owner asked for the click to
    bring the dock up).
  - The dock already accepts an item from any page: `showAgent` and `pickRow`
    (`web/src/contexts/dockContext.ts`) take an item and don't navigate. `showAgent` forces the
    Agent view, so this needs a way in that keeps the kept view.
  - **Selecting must not create or reopen an assistant chat.** On the Assistant view the dock
    shows the item's open chat if there is one, else a draft that becomes a chat on first send.
  - Clearing the selection leaves the dock as it is. Leaving the page leaves the dock on the last
    item, as a pick does today.
  - Users without either half of the dock get selection and the card only.
- **Priority on the graph.** `GraphItem` and `GraphNode` gain `priority` (the loader already
  fetches it). Critical and high items carry a mark before their display ID in the node's label;
  medium and low carry none. The tooltip and the card show the badge.
- **Legend:** gains the priority marks.

### Piece 3: agent state on the dots

- **Data.**
  - *Project level:* `useProjectAgentSessions` (each item's latest session, ended ones included,
    polled every 30 s), as List and Board use.
  - *All level:* `useGlobalAgentSessions`, paged to the end, as the global Items page does today.
    It returns live sessions only until piece 5.
  - The sessions join the graph by work item ID. The graph model stays a pure module: the view
    passes the sessions in beside the items.
- **Marks.** A mark inside the dot, from `agentBadge` (`web/src/utils/agentSession.ts`):
  - **working:** `starting`, `working`, `closing`;
  - **waiting on you:** `needs_you`, `your_turn`;
  - **finished:** `done`;
  - **stalled:** `paused`, `sync_error`, drawn muted;
  - no mark for an ended session or an item with none.
- **Where the state shows in words:** the tooltip and the selection card show the session's state
  as `AgentIndicator` words it, with its wait reason.
- **Refresh.** A change in a session restyles its node in place. It never lays the graph out again
  and never moves a node.
- **Stand-ins** carry no agent mark.
- **Legend:** gains the agent marks.
- **Loom off:** no marks, and no session query.

### Piece 4: cards by zoom

- **When cards show.** Cards replace labels when the owner has zoomed in far enough that the nodes
  in view are few and spread out. Zooming back out returns to dots. The switch is automatic, with
  no mode button, and has hysteresis so it doesn't flicker at the boundary.
- **What a card is.** An HTML card centred on its node, the same size at every zoom, so zooming
  further spreads cards apart. It shows the display ID, the priority mark, the status, the title on
  one line, the Blocked or Can start chip, the agent's state, and "ready to be done" as an amber
  outline. Done, cancelled and stand-in cards are faded.
- **Actions.** A card is selectable like a dot. The selected card carries the selection card's
  actions in place, and no separate selection card is drawn while cards show.
- **Overlap.** Cards may overlap in a dense cluster. The hovered or selected card comes to the
  front.
- **Performance.**
  - A cap on the number of cards drawn; past it the view stays on dots.
  - Cards move with the camera by direct transform writes from the camera's `updated` event.
  - A card mounts or unmounts only when the set of nodes in view changes.
- **Hidden nodes** (unlinked items with the toggle off) get no card.
- **Test handle:** reports which display IDs have a card.

### Piece 5: merged state

The only piece that changes the API, the worker and the database.

- **Why the mirror can't compare branches.** Session branches are never pushed; the remote holds
  only the default branch. That branch carries each merge as a commit whose subject names the
  branch, such as `[ADEVT-12] Merge branch 'aidanb/adevt-12-github-issues'`.
- **Storing the branch.**
  - `loom_sessions` gains nullable `branch`, `merged_at` (`timestamptz`) and `merge_commit`.
  - Loom's session JSON carries `branch` (`web/src/api/loomTypes.ts` copies it), but
    `loom.Client.Session` (`api/internal/loom/client.go`) doesn't decode it. It starts to, and
    `loom.sync` stores it the first time it sees one. A stored branch is never overwritten.
  - `loom.sync` reads live sessions only, so a session that ended before this ships has no branch
    and its merged state stays unknown.
- **Finding the merge.** A new periodic task of its own, with a time budget, registered only when
  both loom and the mirror are on.
  - *Pending sessions:* a branch, no `merged_at`, a repository, and either live or ended within
    the last 30 days (my call, to bound the work).
  - *One read per repository,* not per session: the first-parent merge commits of the mirror's
    default branch since the oldest pending session of that repository began.
  - *The match:* a merge commit whose subject contains `Merge branch '<branch>'`, quotes included,
    committed after the session began. The first-parent walk and the quotes together exclude
    `Merge branch 'main' into <branch>` commits.
  - *The write:* `merged_at` (the commit's time, UTC) and `merge_commit`, only while `merged_at`
    is null, so a re-run changes nothing. A branch merged twice keeps its first merge.
  - The branch name is only ever compared with commit subjects in Go. It is never passed to `git`.
- **Reading history.** Nothing in `gitmirror` reads commit history today, and neither allow-list
  has a history subcommand. The reader's list (`readAllowed`, `reader.go`) gains one read-only
  history subcommand and the reader gains a function returning a branch's first-parent merge
  commits (hash, time, subject) since a time. The runner's list, which guards against writing to a
  remote, is unchanged.
- **The API.**
  - The session JSON gains `branch`, `merged_at` and `merge_commit`.
  - `GET /api/v1/agent-sessions` (the All level) returns live sessions only. It gains an opt-in
    parameter that returns each item's latest session, ended ones included, as the project
    endpoint already does. Without the parameter it answers as today.
- **"Ready to be done", widened.** An open item (to do or in progress) is ready to be done when
  either:
  - it has sub-items and all are done or cancelled (today's rule); or
  - its latest session's branch is merged, that session has ended or its agent reports done, and
    it has no unfinished sub-items.

  Both draw the amber halo. The tooltip and the card say which rule fired.
- **On the card and tooltip:** the branch name, and "Merged" with its date or "Not merged yet".
  Unknown shows neither.
- **Lag.** Merged turns true after the owner pushes the default branch, the mirror next syncs
  (`MIRROR_SYNC_INTERVAL`, 15 minutes by default) and the task next runs. The repository page's
  existing Sync hurries the mirror.
- **What it won't recognise:** a squash or fast-forward merge, a merge commit whose subject was
  rewritten, and a merge into a branch other than the default.
- **Work after the merge** (accepted: the owner merges when the work is done). The mirror
  never holds the session's branch, so Weaver can't tell whether the agent committed again after
  the merge it found. A branch merged part-way through a session reads "Merged" from then on, and
  the item turns ready to be done when the agent next finishes, even if its later commits are
  unmerged. The design accepts this: the card and tooltip show the merge's date beside the
  session's state, so the owner can see a merge older than the agent's last work.

### Loading, empty and error states

As the Graph view has them today (ADEVT-478): the spinner, the in-place error with the canvas kept
mounted, List's empty message, "None of these items are linked", and the cap line. A failed session
query draws no agent marks and never blocks the graph.

### Strings

New keys under `sidebar.graph` and `workitems.graph.*`, in `en.json` and the eight other locales.
"Graph" is the same word in German, so `sidebar.graph` joins the allowed same-value list in
`web/src/i18n/i18n.test.ts`, as `workitems.view.graph` did.

### Docs

- `docs/ARCHITECTURE.md`: the Graph page, the merged-state task and the new session fields.
- `web/CLAUDE.md`: the Sigma styles rule and the lazy-chunk rule name the graphs' canvases and
  specs; update them if a canvas or spec is added or renamed.
- `api/internal/workers/CLAUDE.md`: the `gitmirror` rule names only the runner's allow-list. If
  the reader's list changes, say which list may hold read-only history subcommands.
- `docs/claude/`: a guide only if a piece teaches something a later session would need.

## Testing

Each piece's plan sets its own gates. The floor:

- **Piece 1.**
  - Unit: `scope.test.ts` and `navigationCatalog.test.ts` with `graph` at every level; the
    extracted filter logic's pure parts.
  - E2E: the page opens from the sidebar and the palette at project and All level; the filter
    survives a reload; a saved search applies; the canvas fits the window without the page
    scrolling (`scroll-fit.spec.ts`'s pattern); the chunk-failure Retry still works; the Items
    page's existing specs pass unchanged.
- **Piece 2.**
  - Unit: which moves the card offers; when Mark done shows; the guards.
  - E2E, through the canvas's test handle: click selects and shows the card; Mark done moves the
    item and the node restyles without a new layout; a transition warning shows in the banner;
    Start agent starts a session; the dock shows the selected item and keeps its view; selecting
    several items creates no assistant chat; a viewer sees no actions; at `/d/graph` a move on an
    item of another namespace goes to that namespace.
- **Piece 3.**
  - Unit: the badge-to-mark mapping; joining sessions to nodes.
  - E2E: a node shows each mark for a session in that state; a state change restyles without a
    layout; loom off draws none.
- **Piece 4.**
  - Unit: the rule that decides when cards show, its hysteresis and its cap.
  - E2E: zooming into a cluster shows cards and zooming out returns to dots; a card's Mark done
    works; hidden nodes get no card.
- **Piece 5.**
  - API, handler tests through a chi router and service tests with in-package mocks: the branch is
    stored once; a matching first-parent merge sets `merged_at` once; a `Merge branch 'main' into
    <branch>` commit, a merge before the session began, a session with no mirror and a session
    ended more than 30 days ago set nothing; the new parameter returns latest sessions and its
    absence changes nothing.
  - `gitmirror`: the new read function against a real bare repository, and the allow-list tests.
  - Unit: the widened ready-to-be-done rule, including an item with unfinished sub-items.
  - E2E: a merged, finished session's item draws the halo and the card says "Merged". The E2E
    stack already sets `MIRROR_DIR` and runs a loom stub; making the stub return a `branch`, and
    giving the mirror a repository whose default branch holds a `Merge branch '<branch>'` commit,
    is part of this piece.

## Calls I made (for the owner to check)

- The Items page keeps its Graph toggle, and gains selection, the card, agent marks and cards.
- The Graph page remembers its own filter, separate from the Items page's.
- A first visit shows open items: every status in the to do and in progress categories, so a
  project with custom status names gets its own.
- A branch merged part-way through a session keeps reading "Merged"; the merge's date on the card
  is the only guard (see Piece 5, "Work after the merge").
- Piece 5 extends the E2E loom stub and mirror fixture so its last test can run.
- The page uses the project's saved searches, ignores their view mode, and saves its own as
  `graph`. The All level has none, as the global Items page has none.
- The page keeps the New item button; creating an item from a node is out.
- Selecting opens the dock if it is closed, and keeps the dock's Assistant or Agent view.
- Double-click opens the item page; a single click no longer does, on the Items Graph view too.
- Mark done appears only when the item's workflow has exactly one done status to move to.
- Critical and high priority get a mark by the ID; medium and low get none.
- Agent states are grouped into four marks: working, waiting on you, finished and stalled.
- Cards switch on by zoom alone, and the selected card carries the actions.
- A merge is recognised by a first-parent merge commit on the default branch naming the branch.
- Sessions that ended more than 30 days ago are no longer checked for a merge.
- A merged branch makes an item ready to be done only once its agent has finished or its session
  has ended, and only if it has no unfinished sub-items.
- Merged state can lag a push by about 15 minutes; there is no "check now" control.
- At the All level, latest sessions come from an opt-in parameter on the existing list, not a new
  endpoint.

## Left to the builder

- Module, hook and component names, and how the Items page's filter logic is split out.
- The sidebar icon, the priority and agent glyphs, and how the selected node is drawn.
- How the agent mark is drawn: Sigma's image layer (`@sigma/node-image`, a new dependency; confirm
  it works with the pinned Sigma, which the current docs describe but this design did not verify
  against 4.0.6) or small HTML marks over the few dots that have a session.
- The exact zoom rule for cards, its hysteresis, the card cap and the card's size.
- How the dock is told to show an item on its kept view: a new method on the dock context or the
  existing ones.
- The new task's name, interval and budget, the history subcommand, and how the worker gets a
  mirror reader.
- The opt-in parameter's name.
- The test handle's new methods.
