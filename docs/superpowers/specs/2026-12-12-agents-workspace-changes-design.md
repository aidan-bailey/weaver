---
status: approved
item: ADEVT-685
---

# A Changes view on the Agents workspace (ADEVT-685)

## Intent

What an agent session changed is visible only in loom's terminal or phone app. Weaver's repository
mirror sees only refs pushed upstream, so it can't show a session's uncommitted or unpushed work.
Reviewing an agent's work from Weaver (ADEVT-527) starts with seeing it.

This relays loom's diff of the session's worktree through Weaver's API and shows it on the Agents
workspace page (`/user/agents`), in the column beside the chat that the brainstorm mockup
(ADEVT-748) uses today. That column becomes a side panel with two tabs, Changes and Mockup.

## Goals

- Weaver's API relays a live session's diff, loom's JSON unchanged.
- The workspace shows the diff beside the chat: a fold per changed file, with its hunks.
- A file whose hunks loom left out says so and why. It is never drawn as an empty file.
- The session's `+added −removed` counts show without opening anything, and the diff on screen
  follows them without a page reload.
- The mockup keeps working as it does today, as a tab of the same panel.

## Non-goals

- Changes in the dock, on the item page's Agent tab, or as a mark on a rail row.
- The changes of an ended session: loom removes its worktree.
- An MCP tool for the diff.
- Commits, ahead and behind, push, land or a pull request (other items under ADEVT-527).
- Syntax highlighting, word-level highlights, a side-by-side view, line-number gutters, comments
  on lines, expand-all, a staged and unstaged split.
- A hidden panel remembered across a page reload.

## Anti-goals

- A file shown empty, or with nothing under its name, when loom omitted its hunks.
- Diff text reaching the DOM as HTML or Markdown. Every line is a text node.
- A live session's row ended because loom answered 404 to the diff read (root `CLAUDE.md`).
- A new interval poll, or a diff read while the Changes tab isn't on screen.
- The chat hidden without the user asking.
- The panel reopening by itself for an agent the user hid it for, except when a mockup appears.
- A weaker mockup: its frame is still drawn only through `mockupFrameProps`
  (`web/src/utils/agentMockup.ts`) and is never mounted inside a hidden container.

## Constraints

- **Loom already serves the diff to Weaver.** `GET /api/v1/sessions/{id}/diff` is on the
  integration listener (loom `internal/web/routes.go`, `integration: true`), bearer token, for a
  session that token created. No loom change is needed.
- **The shape** (loom `docs/specs/web-api.md`): `Patch = {base: string, files: File[] | null}`;
  `File = {path, old_path, status, binary, added, removed, hunks: Hunk[] | null, omitted}`;
  `Hunk = {header: string, lines: string[] | null, cut: number[] | null}`. `status` is `A`, `M`,
  `D`, `R` or `C`; `omitted` is `""`, `lines` or `budget`. A line is the diff line with its
  leading ` `, `+`, `-` or `\`. `cut` holds the indexes of lines loom cut at 2,000 bytes. A diff
  keeps at most 1 MiB of lines and 5,000 lines a file. Loom only ever adds fields and values, so a
  status or an `omitted` value this build doesn't know must still draw.
- **Weaver already receives the counts.** Loom's session object carries
  `diff: {added, removed}`, and the relay passes that object through unchanged
  (`GET …/agent-session`, `view.loom`), on the 5 s poll the page already runs. The web's `Session`
  type (`web/src/api/loomTypes.ts`) doesn't declare it yet. A current loom always sends it
  (zeros when it has nothing); an older loom may not.
- **The session view sometimes has no `loom`:** while the first read loads, on a read error, and
  on a sync blip (`sync_error`). `mockupOf` answers null for all of them, so today a blip looks
  like the mockup going.
- **The counts are not a full change signal.** An edit that leaves both counts the same doesn't
  move them, and a change of only binary files or renames can leave them at zero.
- **A 404 from loom ends the session's row** in `AgentSessionService.relayError`
  (`api/internal/service/agent_session.go`). `Mockup` avoids it; so must this relay.
- **The loom client cuts a response at 8 MiB without an error** (`maxBody`,
  `api/internal/loom/client.go`). Loom's 1 MiB bound is on line bytes, before JSON escaping, so a
  pathological diff's JSON could pass 8 MiB and arrive cut.
- **The side column and its widened form exist** (`web/src/pages/AgentWorkspacePage.tsx`,
  `AgentMockup`, `mockupForm` and `nextWidenedFor` in `web/src/utils/agentMockup.ts`, the pane's
  `cover` slot in `AgentSessionPane`, the header's `mockupButton`). This work reshapes them.
- `web/CLAUDE.md`'s rules apply: every string in every locale file, no native `title`, requests
  and query keys through `paneNamespace`, pure modules only under Vitest, `overscroll-contain` on
  a region that scrolls inside the page, a query's observer kept mounted while it is in error.
- `api/CLAUDE.md` and `web/CLAUDE.md` are within 20 bytes of their size budgets: no new rule
  lines.

## Approaches

How the diff reaches the page:

- **1. Relay loom's JSON unchanged; the web draws loom's hunks (picked; my call).** It is how
  `/turns` and `/mockup` work, and loom has already cut the diff into files, hunks and lines.
- **2. Weaver's API reshapes the patch into a model of its own.** A second contract to keep in
  step with loom's, which nothing reads yet.
- **3. Weaver computes the diff from its mirror.** Ruled out: the mirror sees only pushed refs.

How the lines are drawn: a small component of Weaver's own over loom's hunks (picked; my call).
A diff library (`diff` is already a web dependency) builds a diff from two texts or parses a
patch file; here the hunks arrive ready.

Where it shows (the user picked A in the visual companion):

- **A. One side panel with two tabs (picked).** The chat stays visible; the mockup and the
  changes share the column, one at a time; widen works for either.
- **B.** A Chat and Changes tab on the chat column: mockup and diff side by side, but the
  conversation is hidden while the diff is read.
- **C.** A further column: everything visible, about 300px a column at a 1440px window.

Whether the panel opens by itself (the user clicked X in the visual companion):

- **X. It opens by itself (picked)** whenever the session has changed lines, with a hide button.
- **Y.** Closed until the header's Changes button is clicked.

## Design

### The relay

- `loom.Client.Diff(ctx, id) (json.RawMessage, error)`: `GET /sessions/{id}/diff` through `do`,
  on the default client. A 2xx body that isn't valid JSON (cut at `maxBody`) is the package's
  own error, never relayed. `LoomClient` (`api/internal/service/agent_session.go`) gains the
  method.
- `AgentSessionService.Diff(ctx, info, projectKey, itemNumber)`: the active row through
  `s.active(…, agentReadRoles)`, as `Turns` and `Mockup` (a viewer may read), then the client
  call.
- **It never calls `relayError`.** `loom.ErrNotFound` becomes the keyed error
  `agent_diff_unavailable` (`model.ErrNotFound`, "loom can't serve this session's diff") and the
  row is left alone. A session that is really gone is ended by the session read the page polls.
  The client's unreadable-body error becomes the keyed error `agent_diff_unreadable`
  (`model.ErrUnavailable`, "loom's diff is too large to read"), since it fails the same way on
  every read and a bare 500 would say nothing. Every other error goes through `loomError`: a 409
  is `loom_rejected` with loom's reason, a 504 or a failed dial `loom_unreachable`, a 401
  `loom_unauthorized`.
- `GET /api/v1/{namespace}/projects/{projectKey}/items/{itemNumber}/agent-session/diff`
  (`AgentSessionHandler.Diff`, registered beside `/mockup` in `api/cmd/server/main.go`):
  `writeData(w, 200, raw)`; errors through `handleAgentSessionError`.
- The diff is never logged. The route is an addition; no existing client changes.

### The web: data

- `Session` (`web/src/api/loomTypes.ts`) gains `diff?: {added: number; removed: number}`, and
  the file gains `Patch`, `PatchFile` and `Hunk` as above, with `status` and `omitted` typed as
  strings.
- `getAgentDiff(projectKey, itemNumber, namespace)` in `web/src/api/agentSessions.ts`, and a
  hook beside `useAgentMockup`:
  - the namespace comes from `paneNamespace`, and the key is rooted outside `projects` and
    outside `agentSessionQueryKey`'s prefix (`agent-diff`), for the reason `agentMockupQueryKey`
    gives: the broad invalidations there would re-read up to 1 MiB and could swap a good diff for
    an error;
  - no refetch interval, none on focus or reconnect, no retry;
  - it runs only while the Changes tab's body is mounted.
- **When the diff is read:** when the Changes tab comes on screen; while it is on screen, when
  either count changes and when loom's status goes from `Running` to anything else (a turn
  ended or stopped for the user, so the diff is re-read even when the counts didn't move); and
  when the reload button is pressed. A status that becomes `Running` reads nothing: a reply
  costs one read, when its turn ends, not two. Both come from the session view the page polls.
- While a re-read runs, the diff already on screen stays. Earlier reads' results don't pile up
  in the cache.

### The web: the panel

The mockup column becomes a side panel. A pure, client-free module (new, or
`web/src/utils/agentMockup.ts` extended) holds its rules, under Vitest.

```
from xl, beside the chat                                   widened
┌ rail ┬ chat ───────────┬ Mockup │ Changes +42 −7  ↻ ⤢ ✕ ┐  ┌ rail ┬ ADEVT-685 Changes view…   Open item ↗ ┐
│● 685 │ ADEVT-685 …  ↗  │ 3 files · +42 −7 · since 6aebaa2│  │● 685 │ status · title · branch · Close        │
│● 746 │ status · Close  │ M ▾ agent_session.go     +18 −2 │  │● 746 │ Mockup │ Changes +42 −7  ↻  Show chat  │
│      │ conversation …  │   @@ -401,6 +401,19 @@ …        │  │      │ M ▾ api/internal/handler/agent_sess…  │
│      │                 │   +func (h *Handler) Diff(…     │  │      │   @@ -401,6 +401,19 @@ func (h *Agen… │
│      │ [Reply…]  Send  │ A ▸ AgentChanges.tsx        +24 │  │      │ [Reply…]                        Send  │
└──────┴─────────────────┴─────────────────────────────────┘  └──────┴────────────────────────────────────────┘

below xl, or the panel hidden: no side column
│ ADEVT-685 Changes view…        [Mockup •] [Changes +42 −7]  Open item ↗ │
```

- **What the rules read.** The panel's rules read the last view of the shown item that carried
  `loom`, not the view of the moment: a view without `loom` (a blip, a read error) changes
  nothing on screen, and the mockup and the counts last seen stay. Only a view that carries
  `loom`, or a session that has ended, moves the panel. This also holds the mockup through a
  blip, which today drops it.
- **Tabs.** A live session whose view has carried `loom` has a Changes tab, and a Mockup tab
  while it has a mockup. A session that isn't live, or one still starting (no `loom` seen yet),
  has no panel and no buttons. A live session loom can't diff (closing, being deleted) keeps the
  tab and shows loom's reason in it.
- **The Changes tab's label** carries the session's counts, `+added` and `−removed`, each shown
  while above zero, as does the header's Changes button. With no `diff` in the view, the label
  is the word alone.
- **Which tab shows.** With no pick, Mockup when there is one, else Changes. A tab the user
  picks, in the strip or with a header button, holds for that item. A mockup that appears takes
  the tab and clears the pick, since the agent is waiting on it. A mockup that goes leaves
  Changes.
- **"Appears"** means: two views of the same item, both carrying `loom`, seen while that item
  is shown, the earlier with no mockup and the later with one. The first view of an item after
  the page loads or the agent is switched to is not an appearance, so coming back to an agent
  never reopens a panel that was hidden or moves a picked tab.
- **The Mockup tab's dot.** While Changes is selected and the mockup is `fresh`, the Mockup tab
  shows the dot the header's Mockup button shows today, with the same accessible wording.
- **Only the selected tab's body is mounted.** So the mockup's frame is never hidden, the diff
  isn't read while the mockup shows, and each comes back from its query's cache.
- **Open or hidden (from `xl`, 1280px).** Each item has one of three states, kept until the
  page is left and across switches between agents: no choice, opened, hidden.
  - No choice: the panel is open while the session has a mockup or changed lines (either count
    above zero), and closed otherwise.
  - The strip's hide button sets hidden. The panel then stays closed whatever changes arrive;
    the header's Changes button shows the new counts.
  - A header button sets opened, on the tab named. The panel then stays open, at zero counts
    too.
  - A mockup that appears clears hidden back to no choice, so the panel opens.
- **The header's buttons** show whenever the panel isn't on screen and the session is live:
  Changes always, Mockup while there is one. From `xl` they open the panel beside the chat;
  below `xl` they open it widened.
- **Widened.** The panel takes the conversation's place through the pane's `cover` slot, as the
  mockup does today: the turn list is hidden, not unmounted; the item header, the status line,
  the asks and the reply box stay; the pane's earlier-sessions list and its toggle give way. The
  strip's widen button becomes "Show chat". Both tabs are available while widened.
- **The widened state** holds for the item it was set on. It ends on "Show chat", when the shown
  agent changes, when the session stops being live, and when the tab it was set on goes (the
  mockup goes while the Mockup tab was widened): the panel is then beside the chat on Changes.
- **Below `xl`** there is no side column, and no hide button: the panel is either widened or
  behind the header's buttons.
- **The strip:** the tabs, then reload, widen (or "Show chat") and, beside the chat, hide.
  Reload re-reads the selected tab's content. Under the strip, the Mockup tab keeps its screen
  name and age; the Changes tab has its summary line.
- The tabs are a tablist with tabs and a tabpanel, with arrow-key movement between tabs. Icon
  buttons carry accessible names and the repo's tooltip pattern.
- The panel's tab body is its own scroll container (`overflow-y-auto overscroll-contain`). No
  ancestor of the top bar or sidebar gains an overflow other than `clip`.

### The web: the Changes tab

- **The summary line:** the file count, the summed `+added −removed` of the files, and "since
  `<base>`" with the base's first seven characters when loom sent one.
- **A fold per file,** in loom's order, each a button with `aria-expanded`:
  - the status letter, coloured for `A`, `D` and `R`/`C`, with the word for it (Added, Modified,
    Deleted, Renamed, Copied) for screen readers; an unknown letter is drawn as sent, muted;
  - the file's name, and under it its folder (`./` at the root), or "from `<old_path>`" for a
    rename or copy that has one;
  - its counts, or "binary".
- **Folds start closed,** except when the diff has exactly one file. The open set is kept by
  path across re-reads and resets when the shown agent changes.
- **An open file shows its hunks** in one box that scrolls sideways (lines never wrap): each
  hunk's header with the `@@ … @@` part set apart, then its lines, tinted by first character
  (`+` added, `-` removed, `\` muted). A line whose index is in `cut` ends with a muted "…".
- **An open file with no hunks to draw says why,** in this order:
  - `omitted: "lines"`: "Too long to show here (N changed lines)", N being added plus removed;
  - `omitted: "budget"`: "Not shown: the whole diff is over 1 MiB";
  - any other non-empty `omitted`: "Not shown (`<value>`)";
  - `binary`: "Binary file";
  - no hunks: "No text changes".
- **No files:** "No changes since `<base>`", or "No changes" with no base.

### Loading and errors

- No diff yet: a spinner in the tab's body.
- A failed read with no diff held: `getLocalizedError(error, t, 'agentChanges.loadFailed')` in
  the body, the reload button still in the strip. A `loom_rejected` shows loom's reason;
  `agent_diff_unavailable` has its own string in every locale.
- A failed re-read with a diff held: the diff stays, with a line above it saying it couldn't be
  refreshed and why.
- `agent_diff_unreadable` has its own string too.
- The component that observes the query stays mounted through an error.

### Strings

New keys in every locale file: the tab and button label "Changes", the summary line (file count
with plural forms, "since"), the five status words, "binary", the five reasons, the two empty
states, "Reload the changes", "Widen" and "Hide" for the panel as the builder names them, the
couldn't-refresh line, `agentChanges.loadFailed`, `errors.agent_diff_unavailable` and
`errors.agent_diff_unreadable`. The
mockup's existing strings stay where they still fit.

### Docs

- `docs/ARCHITECTURE.md`, Loom agent sessions: the relay list gains `/diff` (a 404 doesn't end
  the row; the body is loom's `Patch`), and the workspace's third column is described as the
  side panel with its two tabs.
- No new `CLAUDE.md` rule lines. The existing root rule (never end a row on a 404 from a route
  older looms lack) names its mockup test; the new handler test stands beside it.

## Testing

- **Go, `api/internal/loom`:** `Diff` sends `GET /api/v1/sessions/{id}/diff` with the bearer and
  returns the body unchanged; 404, 409, 401 and 5xx map to the package's errors; a 2xx body that
  isn't valid JSON is the unreadable-body error.
- **Go, handler tests** (`api/internal/handler`, chi-wired, the loom client mocked, as the
  mockup's): the route answers loom's JSON under `data`; a viewer may read; a non-member may
  not; no active session is `agent_session_not_found`; a loom 409 is `loom_rejected` with loom's
  reason; an unreachable loom is `loom_unreachable`; an unreadable body is
  `agent_diff_unreadable`; and a loom 404 is `agent_diff_unavailable` with the row not ended
  (the next `GET …/agent-session` still returns the live session).
- **Vitest,** the pure modules: the reason for a file with no hunks, in the order above,
  including an unknown `omitted`; the name and folder split; the summed counts;
  when a read is due (a count changes, the status leaves `Running`, the status becomes
  `Running`); the query key outside `agentSessionQueryKey`'s prefix; and the panel's rules:
  which tabs, which tab shows (no pick, a pick, a mockup appearing over a pick, a mockup going),
  open or hidden (the three states, new changes while hidden, zero counts while opened, a
  mockup appearing while hidden, a missing `diff`), a view without `loom` changing nothing, the
  first view of an item not being an appearance, the form at and below `xl`, and when widened
  ends.
- **E2E.** The loom stub (`test/e2e/stubs/loom/server.mjs`) gains a per-session patch, set and
  cleared through a `/__stub/…` hook with a helper in `test/e2e/lib/loom.ts`: the session object
  reports `diff` summed from it, and `GET …/diff` answers it (`{base, files: []}` by default,
  409 with a reason when told to refuse). A new
  `test/e2e/tests/workitems/agents-workspace-changes.spec.ts`, each test that waits out the 5 s
  poll setting its own timeout:
  1. At 1440px, a live session with no changes has no side panel; the header's Changes button
     opens it, and it says there are no changes since the base.
  2. Once the stub has a patch, the panel opens by itself beside the chat: the tab shows the
     counts, the summary line shows, the conversation is still visible, and opening a file shows
     its hunk's lines.
  3. A file omitted for `lines`, one for `budget` and a binary one each say why when opened.
  4. New counts in the stub re-read the diff without a reload of the app, and a file that was
     open stays open; the reload button sends a read (`waitForRequest`).
  5. Hide closes the panel; it stays closed after switching to another agent and back; the
     header's Changes button opens it again.
  6. With a patch showing, a mockup that appears takes the tab, and both tabs are there;
     picking Changes shows the diff again, and it stays through a new screen; clearing the
     mockup leaves Changes alone.
  7. Widen on Changes hides the turn list and keeps a typed reply; "Show chat" returns.
  8. At 1024px there is no side column; the header's Changes button opens the panel widened.
  9. A read the stub refuses (409) shows loom's reason and the reload button.
  10. A reply to a session that stays `Ready` sends no diff read (the diff's key is outside
      what the reply invalidates).
  11. With the counts held, a session the stub makes busy and then ready again sends one diff
      read, when it turns ready.
- The mockup's spec (`agents-workspace-mockup.spec.ts`) keeps every assertion; its locators
  follow the new markup.
- **By hand,** against the real loom: a session with a renamed file, a binary file and a
  lockfile-sized change, on the workspace page.

## Calls I made (for the user to check)

1. The relay passes loom's JSON through; the web draws it. No library, no reshaped model.
2. Changes is on the Agents workspace only: not the dock, the item's Agent tab or the rail.
3. Live sessions only; a viewer of the project can read the diff, as they can the conversation.
4. No timer. The diff re-reads when a count changes, when a turn ends, and on reload. An edit
   that leaves both counts the same shows after the turn ends or a reload.
5. Folds start closed, except a lone file.
6. A mockup that appears takes the tab and reopens a hidden panel; otherwise your tab and your
   hide hold for that agent until you leave the page.
7. Only the selected tab is mounted, so switching back to the mockup redraws its frame from
   the cache (no request), as moving it between the column and the widened form does today.
8. A session with a mockup but no changes still shows the Changes tab (it says "No changes").
9. With only binary or renamed files the counts are zero, so the panel doesn't open by itself;
   the header's Changes button is there.
10. A loom 404 on the diff never ends the session's row; it shows as "unavailable".
11. No line numbers, highlighting or side-by-side view; the hunk header carries the numbers.
12. No new `CLAUDE.md` rule lines (both files are at their budgets).
13. A hidden panel stays hidden when new changes arrive; the header's button shows the counts.
14. A sync blip changes nothing on screen: the panel keeps what it last knew. This also keeps
    the mockup through a blip, which today drops it for a moment.
15. Coming back to an agent that has a mockup doesn't count as the mockup appearing.
16. A diff too large for Weaver to read says so (`agent_diff_unreadable`) rather than failing
    with a bare error.
17. A session that is closing keeps its Changes tab and shows loom's reason if loom refuses.

## Left to the builder

- Component, hook, module and string-key names beyond those above, and whether the panel's
  rules extend `agentMockup.ts` or live in a new module (the mockup's security helpers stay
  where `agentMockup.test.ts` pins them).
- How `AgentMockup` splits into a tab body and the shared strip.
- How the hook meets "one read per due change, the old diff stays, nothing piles up".
- How the page keeps the last view that carried `loom` for the shown item.
- The client error's name, and `agent_diff_unreadable`'s status beyond `model.ErrUnavailable`'s
  mapping.
- Whether the 404 handling is shared with `Mockup`'s.
- Styling, icons, the copy in each locale, and the colours for added and removed lines in both
  themes (`MemoryDiffView`'s are a model).
- The stub hook's shape.
