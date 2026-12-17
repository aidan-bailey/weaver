---
status: implemented
item: ADEVT-1418
---

# Agent chats, first cut: close from a row, waiting groups, the page's chat, the workspace entry

The first pull request of ADEVT-1418. It builds the seven sub-items the owner approved as the first
cut on 2026-12-16: ADEVT-1420, 1421, 1427, 1429, 1431, 1432 and 1435. Each sub-item carries its own
description and acceptance criteria in Weaver; this document fixes how they fit together and the
calls the sub-items leave open. The owner asked for the epic to be implemented item by item without
a design gate, so every call below is the builder's and is marked **Call**.

## Intent

Moving between agent chats has become slow and confusing in three ways the first cut addresses:

- An agent can only be ended from its own pane, so closing one seen in a list is a navigation, a
  button and a confirm.
- "Waiting on you" mixes agents that are blocked on an answer with agents that finished, and a row
  is a coloured dot with no words.
- The dock can show one item while the page shows another, and nothing says so. A pull request page
  is not treated as its item's page at all.
- The Agent workspace is two clicks and a page load away.

## Goals

- A live agent is closed from any row that lists it: the dock's list, the workspace rail, both
  Agents tables, and (when it has finished) its Feed entry and the dock's pin.
- Wherever waiting agents are listed, "Needs your answer" and "Finished, to review" are separate,
  named groups, and the counts in the top bar and the sidebar count the first only.
- A row says its status in words, and a waiting row says what is asked and for how long.
- The dock says when it shows an item that is not the page's, with one click back; a pull request
  page counts as its session item's page.
- The Agent workspace is in the sidebar, with the number of agents that need an answer.

## Non-goals

- The rest of the epic: one close for an item's chats and agent together (ADEVT-1422), skipping the
  wrap-up in the dialog (1423), closing on merge (1424), the hide icon (1425), closing all finished
  agents (1426), the keep-this-chat pin (1428), the chat's kind in the top line (1430), loom's label
  (1433), the shared status vocabulary (1434), table rows that open the workspace (1436) and the
  expand button on a chat (1437).
- Any change to loom.
- ADEVT-1189, 1190 and 1191.

## Anti-goals

- A regression in the dock's chat: a visit, a pick, a draft and a close behave as today wherever
  this document does not say otherwise.
- A poll per row. The lists stay one request each; nothing here reads a session's live view per
  list row. (The global Agents table reads each listed project's members once, cached, to decide
  who may close; see section 3.)
- A breaking API change. The one API change is an added response field.

## Approaches

**Where the waiting split is made.** (a) In the client, from `session_group` and `verdict`, which
every row already carries. (b) In the API, with a group field on each row and two lists. (a) is
chosen: the sub-item names it, the data is already there, and (b) would change three endpoints for
a grouping only the web app draws.

**Where "how long" comes from for a list row.** (a) Read each row's live session view, as a Feed
entry does. (b) Store loom's `since`, which every sync already reads (`loom.SessionState.Since`) and
drops, on the session row and send it with the row. (c) Show no time in the lists. (b) is chosen:
(a) is a poll per row, which the anti-goal forbids, and (c) fails ADEVT-1432's criterion.

**How a pull request page names its item.** (a) The page reports its item to the dock through an
action, as pages report extras with `useAssistantPageExtras`. (b) The dock's provider reads the pull
request itself from the path. (a) is chosen: the sub-item names it, and (b) would make the provider
observe a page's query.

## Design

### 1. Waiting kinds (ADEVT-1431)

`web/src/utils/needsYou.ts` gains the one definition every list uses:

- `type WaitKind = 'answer' | 'review'`.
- `waitKind(session)`: `null` once the session ended or while it is closing (`close_requested_at`
  set); `'answer'` for `session_group === 'needs_you'`; `'review'` for `your_turn` with the verdict
  `done`; else `null`. `isWaitingOnUser` stays and means `waitKind(...) !== null`. **Call:** a
  closing session leaves both waiting groups, since nothing can be answered while it closes; it
  lists under "Other agents" with the status "Closing". (ADEVT-1434 later moves a close that waits
  on a question back.)
- `chatWaitKind(tab)`: `'answer'` when `chatWaitsOnYou(tab)`; `'review'` for an item chat with no
  turn in flight, no pending approval and `attention.verdict === 'done'`; else `null`. **Call:** a
  chat judged done is "finished" everywhere, the plain Assistant's included, as the sub-item says
  ("agents and chats judged done"). Cost if wrong: longer Finished groups.

The lists:

- **Dock list** (`listModel`, `web/src/utils/assistantList.ts`): `ListGroup` becomes
  `'answer' | 'review' | 'agents' | 'chats'`, shown in that order. A row is in `answer` when its
  agent's kind or any of its chats' kinds is `answer`; else in `review` when one of them is
  `review`; else `agents` (a live agent) or `chats`, as today. `answer` rows are ordered longest
  wait first (section 2 gives each row its `since`); rows with no time follow, in today's order
  (agents' rows, then chats'). `review` keeps today's order: agents' rows, then chats'.
- **Rail** (`railEntries`, `web/src/utils/agentWorkspace.ts`): each entry gains
  `group: 'answer' | 'review' | 'other'`, and the entries come in that order, loom rows before chat
  rows inside a group, each keeping its input order. `AgentRail` draws a small heading above each
  group that has rows. The third heading reuses "Other agents".
- **Feed** (`NeedsYouFeed`): two sections, each with its heading and count: "Needs your answer"
  (loom rows of kind `answer`, then the chats that wait, as today) and "Finished, to review" (loom
  rows of kind `review`, then chats of kind `review`, newest verdict first). `useWaitingChats`
  keeps returning the `answer` chats; a second selector over the same cached chat list returns the
  `review` ones. The empty text shows only when both sections are empty. A closing row is filtered
  out of both.
- **Counts:** `useNeedsYouCount` counts rows of kind `answer` only. The top bar's Agents button
  and the sidebar's Feed badge therefore count blocked agents only; `useWaitingChatCount` already
  counts only `answer` chats.

Strings: `assistant.list.waiting` is replaced by `assistant.list.answer` ("Needs your answer") and
`assistant.list.review` ("Finished, to review"); `feed.needsYou.title` ("Need yous") goes, and the
Feed uses the same two keys.

### 2. Row text (ADEVT-1432)

**API (additive).** `loom_sessions` gains `status_since TEXT NULL`, written by
`LoomSessionRepository.UpdateState` from `model.LoomSessionState` (a new `Since` field the sync
fills from `loom.SessionState.Since`), stored as loom wrote it, like `close_wrap_up_since`. Every
session response carries `status_since` (string or null). An ended row keeps its last value. The
web type `AgentSession` gains `status_since: string | null`, and every read treats a missing field
as null (an API older than the field, or a row no sync has touched since the migration). The
migration is made with `make migrate-new`, which takes the next free number.

**No time without a `since`; one slow clock.** A wait with no `since` shows its reason and no time.
A list that shows waiting times keeps the current time in state and refreshes it every 30 s, the
way `AgentPushStatus` and `AgentJobs` do, and passes it to `waitedFor`. (Amended during the build:
the first draft read `Date.now()` at render and added no timer. The `react-hooks/purity` lint
refuses that, and a poll that returns unchanged data re-renders nothing, so the time would have
stood still.)

**One helper.** `web/src/utils/needsYou.ts` gains:

- `waitedFor(since, now)`, moved out of `NeedsYouFeed.tsx` and made pure (it takes `now`);
- `sessionWait(row)`: `{ kind, reason: row.wait_reason ?? '', since: row.status_since ?? null }`
  when `waitKind(row)` is not null, else null;
- `stillWaiting(view)` is also false while the view's session is closing, so a Feed entry and the
  pin go once the view's refetch after the close request shows it;
- `chatWait(tab)`: `{ kind, reason: attention.gist ?? '', approval, since }` when
  `chatWaitKind(tab)` is not null, else null. A pending approval has `approval: true`, no reason
  and no time; a verdict has `since: attention.at`.

**Dock list rows.** `ListRow` gains `wait: { kind, reason, approval, since } | null`: the agent's
wait when its kind is the row's group, else the first chat's (in the row's chat order) whose kind
is. Each agent row shows its status word (`agent.status.<badge>`) as visible muted text after the
title, in place of today's screen-reader-only text. A row with `wait` gets a second line: the
reason, truncated to one line (for an approval, `feed.chat.approval`), then the time: "Waiting 5m"
(`feed.needsYou.waiting`) for `answer`, "Finished 5m ago" (new key `agent.wait.finished`) for
`review`. Rows with no `wait` stay one line. Nothing in a row may force the list wider than the
dock's minimum width: the title and the reason truncate, the status word does not shrink.

**Rail rows.** The reason line stays; the time is added after it, from the same helper, for loom
rows and chat rows.

**Feed entries.** The time prefers the live view's `loom.since` and falls back to the row's
`status_since`.

### 3. Closing from a row (ADEVT-1420, 1421)

- `canCloseAgent(session, canManage)` in `web/src/utils/agentSession.ts`: live, not closing, no
  failed close, and `canManage`. `AgentSessionPane` uses it for its existing button.
- `CloseAgentButton` (`web/src/components/agent/CloseAgentButton.tsx`): props `projectKey`,
  `itemNumber`, `namespace` (the item's real slug; the button applies `paneNamespace`), `displayId`,
  `show` and `variant: 'icon' | 'text'`. It draws the button while `show`, and `CloseAgentModal`
  while its dialog is open, whether or not `show` still holds, so the refetch that flips the row to
  "Closing" never unmounts an open dialog. The same file exports the bare icon button
  (`CloseAgentIcon`) for the dock's list, whose dialog `Dock` owns: a dialog inside the list would
  send its Escape to the list's own key handler, and close with the list. The icon variant is lucide's `CircleX` with the app's
  tooltip ("Close session") and the accessible name "Close the agent session for {{item}}"
  (`agent.close.rowLabel`); the text variant is the pane's "Close session" button.
- `CloseAgentModal` reads its result with `await close.mutateAsync()` (the web rule for a mutation
  whose refetch can unmount its caller).
- `useInvalidateAgentSession` also invalidates the global Agents table's query, so a close made
  from that table shows at once.

Where it shows, and who may:

| Surface | Variant | May close |
|---|---|---|
| Dock list row with a live agent | icon | `row.can_answer` |
| Workspace rail, loom rows | icon | `row.can_answer` |
| Project Agents table | text, in a new last column | `useAgentCanManage(projectKey)` |
| Global Agents table | text, in a new last column | `useAgentCanManage` per row's project, through `paneNamespace` |
| Feed entry and dock pin, badge `done` only | text, beside Approve | `row.can_answer` |

`can_answer` is `CanAnswerAgent` on the server: a system admin, or the roles the close request
allows (`agentWriteRoles`). The rows of the two tables carry no `can_answer`, so they use
`useAgentCanManage`: once for the project table, and for the global table once per listed project
(the members query is cached per project and shared with the item pages). **Call:** no second API
field for this; cost if wrong, one members request per project listed on the global table.

- **Dock list.** `ListRow` gains `closable: boolean` (from `canCloseAgent(agent, agent.can_answer)`)
  and its row draws the icon button to the left of the chats' ✕. **Call:** until ADEVT-1422 merges
  the two, a row with both chats and an agent shows both controls: ✕ closes its chats, as today,
  and the circled ✕ closes its agent. Rows are picked by a button that fills the row, so the
  close control is its sibling, never inside it, hidden with `can-hover:opacity-0` until the row is
  hovered, focused or active.
- **Rail.** A loom row is a link; the icon button is a sibling at the row's top right, shown the
  same way.
- **Tables.** The column has no heading text beyond a screen-reader one ("Actions"). The row's
  "Closing" badge is the click's visible result.
- **Feed and pin (1421).** `NeedsYouAnswer` draws the text button beside Approve when the body is
  `reply` and the session's badge is `done`. A session that asks a question shows none. Once the
  close is under way the entry and the pin go (`stillWaiting` is false for a closing session, and
  the Feed filters closing rows). A close that failed (`isCloseFailed`) brings the entry back with
  the pane's failure line (`agent.close.failed` with the reason) above the buttons and the button
  reading "Retry close"; `canCloseAgent` stays false for it, so list rows show no control and the
  retry lives where the error is. A failed close on a session that is not `done` is retried from
  its pane, as today.

### 4. The page's item, and the mismatch line (ADEVT-1427, 1429)

**The page's item.** The provider's route item becomes: the path's item (`dockRouteItem`), else the
item a page reported. A new action `setPageItem(report | null)` and hook
`useDockPageItem(item, pullRequestNumber)` (`web/src/hooks/useDock.ts`) let `PullRequestPage` report
its session item (`pr.items.find((i) => i.session_item)`, in the page's namespace) while it is
mounted; the hook clears the report on unmount and when the item changes. A reported item counts as
an item page for the route effect (`itemPage: true`), so a visit asks for the item's chat exactly
as the item's own page does, and leaving the pull request page takes the path leaving an item page
takes. A pull request with no session item reports nothing.

**What the provider exposes.** `DockLists` gains `mismatch` (below) and `pagePullRequest: number |
null`. Both follow from `display.shown`, so they change as often as it does and belong with it. The
page's item they are judged against is the one the route effect last applied, set in that effect
beside the state it commits, so moving from one item page to the next never draws the line for a
frame.

**The mismatch.** `pageMismatch(shown, pageItem, onWorkspace)` in `web/src/utils/dock.ts`:

- `none` when the dock shows General or the agents view with no item, or shows the page's item;
- `differs` (with the page's item) when the dock shows an item and the page has another;
- `elsewhere` when the dock shows an item and the page has none, except on the Agents workspace,
  which is `none`: its bare page keeps an agent the URL does not name, and its rail marks the
  current one. A workspace URL that selects an item is a page with that item, so `differs` applies
  there as on an item page. A page's own selection is exempt in the same way (amended during the
  build): while the dock shows the item the graph's selection (`showItem`) named on this page, the
  result is `none`; picking another item from the dock's list there is `elsewhere` again.

For `differs`, `Dock` draws a line under the top line (above the tabs), `role="status"`:
"Showing ADEVT-12. This page is ADEVT-40." and a button "Show this page's chat"
(`dock.mismatch.line`, `dock.mismatch.back`). For `elsewhere`, the top line shows a small muted
icon after the title (lucide `Unlink`) with the tooltip and accessible text "Not the page you are
on" (`dock.mismatch.elsewhere`), and no button. The list being open hides neither.

**The way back.** A new action `showPageItem()` (a promise that rejects when its lookup fails, as
`pickRow` does; the dock shows the failure under the top line) runs the route effect's own step for the page's
item (`onRouteChange` with the same `ask`), starts its lookup if it returns one, and then keeps the
view the dock shows now as the override when it differs from the kept view, as a graph selection
does. It never calls `openItemConversation` beyond what that step's lookup does. The reducer part is
a pure function in `web/src/utils/assistantTabs.ts` with unit tests.

**The pull request in the top line.** `pagePullRequest` is the reported number while the dock shows
the reported item, else null. When it is set, the top line reads "ADEVT-12 · PR #4" (`dock.topLine.pullRequest`), before the title.

### 5. The sidebar entry (ADEVT-1435)

`userNavItems(t, { agentWorkspace })` adds `{ to: AGENT_WORKSPACE_PATH, label:
t('agentWorkspace.title'), icon: BotMessageSquare, end: false }` after Feed when `agentWorkspace`
holds. Both callers pass "loom is on, or the user has the assistant", the page's own gate;
`userNavItems` is already left out for a customer-only user. The hand-written catalog entry in
`web/src/utils/navigationCatalog.ts` goes. `AppSidebar` gives the entry a badge: the loom rows of
kind `answer` plus the agent chats (`isAgentChat`) that wait for an answer, which is what its rail
lists under "Needs your answer". The loom part is `useNeedsYouCount`, the count the Feed's badge
already reads, so the two badges differ only by the plain Assistant's waiting chats, which the Feed
lists and the workspace does not. The palette's entry takes the sidebar's icon, so it changes from
`Bot` (which the scoped Agents page keeps) to `BotMessageSquare`. `docs/claude/adding-a-page.md` loses its example of the workspace
as a page with no sidebar entry.

## Tests

- **Vitest:** `waitKind`, `chatWaitKind`, `sessionWait`, `chatWait`, `waitedFor`; `listModel`'s four
  groups, the order inside `answer`, `wait` and `closable`; `railEntries`' groups; `canCloseAgent`;
  `pageMismatch`; the way-back reducer; `userNavItems` and the catalog listing the workspace once.
- **Go:** `UpdateState` writing `status_since`; the session response carrying it (a handler test);
  the migration applied by the DB tests; the changed query run through `scripts/pg-scratch.sh`.
- **E2E** (loom stub): close an agent from a dock-list row, a rail row and a table row without
  opening its session, with the control absent for a viewer and while closing (1420); a finished
  agent closed from its Feed entry and from the pin, and no control on one that asks (1421); the
  two groups in the dock list, the rail and the Feed, and the counts (1431); a row's status word,
  reason and time, and no horizontal scroll at the dock's minimum width (1432); a pick from the
  list on an item page, the line, and the return (1427); a pull request page with the dock open
  (1429); the sidebar entry and its badge, and its absence without loom and the assistant (1435).
  Existing specs that name "Waiting on you" or "Need yous" are updated.

## Left to the builder

- Exact Tailwind classes and spacing, within the web rules (tooltips, `can-hover:`, no `title`).
- The translations of the new strings in the eight other locales.
- Which existing E2E spec file each new test joins.
- `docs/ARCHITECTURE.md` and `RELEASE_NOTES.md` wording.
