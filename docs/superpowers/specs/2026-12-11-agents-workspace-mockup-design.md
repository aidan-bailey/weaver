---
status: approved
item: ADEVT-748
---

# The brainstorm companion's mockup on the Agents workspace (ADEVT-748)

## Intent

Brainstorming's visual companion shows mockups, diagrams and A/B/C choices as HTML pages, served
from the agent session's worktree. Loom's phone app shows them; Weaver doesn't. So a Design stage
run from Weaver (ADEVT-744, decision 2) means switching to the phone app whenever the agent puts
something on screen.

This puts the companion's current screen on the Agents workspace page (`/user/agents`, ADEVT-472),
beside the chat, so the user sees the mockup and answers in the reply box without leaving Weaver.
It is the first use of the third column that page's design left room for.

## Goals

- While the shown agent has a current screen (loom's session object carries a `mockup`), the
  workspace shows it. With none, the page is as it is today.
- The screen is view-only: the answer is the typed reply, as in loom's phone app.
- A new screen replaces the old one without a page reload, and a reload button re-reads it.
- The page a session wrote can't reach Weaver's token, the app's DOM, the API or any other host
  beyond `https:` scripts, styles, images and fonts (loom's policy).

## Non-goals

- Choosing by clicking in the mockup. A click selects inside the frame only and reaches neither
  the companion nor the chat.
- Earlier screens, or the screens of a companion that has stopped.
- The companion's own `/files/*` assets: a screen that references them shows them broken, as in
  loom.
- The mockup in the dock, on the item page's Agent tab, or in the rail (no dot on a row).
- An MCP tool for it.
- The loom change itself, which is a separate item in loom's repository (see The loom route).

## Anti-goals

- Session-written HTML running on Weaver's origin, or with any sandbox token beyond
  `allow-scripts`, or without the content policy below.
- A blob URL or any other address for the page that could be opened outside the frame.
- A live session's row ended because loom answered 404 to the mockup read (see The relay).
- A new poll. The page is read when the screen changes or the user asks, never on an interval.
- A read of the page while no frame shows it.
- The chat hidden without the user asking: a mockup that appears never widens by itself.
- A change to Weaver's global security headers (`api/internal/middleware/security.go`,
  `docker/nginx.conf`).

## Constraints

- **Loom serves the page only to phones today.** `GET /api/v1/sessions/{id}/mockup` answers HTML
  on the device-cookie listener. Weaver calls the integration listener (`api/internal/loom`,
  bearer token), where that route isn't mounted; loom's
  `TestRoutes_TheIntegrationFlagIsOnWeaversRoutesAndNothingElse` pins the list. Weaver's API can't
  read the companion directly either: it listens on the host's loopback, and the API runs in
  Compose.
- **Weaver already receives the companion's state.** Loom's session object, which the relay
  passes through unchanged (`GET …/agent-session`, `view.loom`), carries
  `mockup: {screen, changed, fresh} | null`. The web's `Session` type
  (`web/src/api/loomTypes.ts`) doesn't declare it yet. Loom refreshes it when a turn hands back
  to the user and on each page read.
- **`mockup: null` is the only "no screen" signal, and it has two causes Weaver can't tell
  apart:** the companion stopped, or it shows the skill's waiting screen (`waiting*.html`, pushed
  when the conversation goes back to text), for which loom reports no mockup so that a spent
  question isn't shown. This design treats both the same: no current screen. So in a brainstorm
  that alternates visual and text questions, the mockup goes at the turn that returns to text and
  comes back, beside the chat, with the next screen. That is loom's behaviour too (its tab goes
  and returns).
- **An iframe can't authenticate to Weaver's API.** The web app sends a bearer token from
  localStorage (`web/src/api/client.ts`). The API and nginx both answer `X-Frame-Options: DENY`.
- **A 404 from loom ends the session's row.** `AgentSessionService.relayError`
  (`api/internal/service/agent_session.go`) treats loom's 404 as "loom no longer has this
  session". A loom older than the new route answers 404 for the unknown path.
- `web/CLAUDE.md`'s rules apply: every string in all ten locale files, no native `title`
  tooltips, every request and query key through `paneNamespace`, pure modules only under Vitest.
  `api/CLAUDE.md` has 3 bytes of budget left and `web/CLAUDE.md` about 700, so new rules go in a
  `docs/claude/` guide, linked from an existing rule where one fits.

## Approaches

How the page gets into a frame:

- **1. Fetch it, draw it from a string (picked; my call, see Calls I made).** The web app reads
  the page as JSON through the authenticated API and draws it in
  `<iframe sandbox="allow-scripts" srcdoc>`, with loom's content policy prepended as a `<meta>`
  tag. No header exception, no new kind of credential, and the page has no address. Checked in
  Chromium with this session's real companion page: the frame is in standards mode, the helper's
  handlers work, and `localStorage`, the parent document and `fetch` are all blocked (without the
  tag, the fetch went through).
- **2. Frame a URL with a short-lived ticket, as loom does.** Matches loom most literally, with
  the sandbox in the response header too. Costs a route that authenticates by a token in the URL
  (which reaches access logs) and exceptions to `X-Frame-Options: DENY` in the API middleware
  and `docker/nginx.conf`.
- **3. A blob URL.** Ruled out: opened in a new tab, it runs on Weaver's origin with the token in
  reach.

Where it shows (the user picked C in the visual companion):

- **A.** A third column always beside the chat: about 440px at a 1440px window, under the
  companion's 700px breakpoint, so its side-by-side options stack.
- **B.** A tab in the chat column: full width, but the conversation is hidden while you look.
- **C. A third column that can widen (picked).** Starts as A; a button gives the mockup the
  conversation's space, with the asks and the reply box still under it.

How loom's side gets done (the user picked the split): the loom route is its own item for a loom
session; this item builds Weaver's side against the E2E loom stub.

## Design

### The loom route (contract; built in loom's repository)

Weaver expects, on the integration listener:

- `GET /api/v1/sessions/{id}/mockup/page`, bearer token, for a session that token created.
- 200: `{"screen": "<file name>", "changed": "<RFC 3339>", "html": "<the page>"}`. The HTML is
  the companion's page as loom's `ReadMockup` returns it, unedited, at most 1 MiB.
- 409 `{"error": "<reason>"}`: no companion runs in the session's worktree, or its page was
  refused. 504: no answer in time. 404: not this token's session.

This contract is Weaver's request, not yet loom's behaviour: the loom item carries it, and
whatever loom ships (a different path, a different body) is matched here before the by-hand check.
A different path is one constant in `api/internal/loom/client.go`.

**Merge order.** This work may merge before loom ships the route, with no setting to gate it.
Until then the mockup column shows the "unavailable" error below whenever a session has a current
screen; nothing else is affected. Only the plan's last step, the by-hand check, depends on the
loom item.

### The relay

- `loom.Client.Mockup(ctx, id) (json.RawMessage, error)`: `GET /sessions/{id}/mockup/page`
  through `do`, on the default client. `LoomClient` (`api/internal/service/agent_session.go`)
  gains the method.
- `AgentSessionService.Mockup(ctx, info, projectKey, itemNumber)`: the active row through
  `s.active(…, agentReadRoles)`, as `Turns` (a viewer may read), then the client call.
- **It never calls `relayError`.** A `loom.ErrNotFound` becomes the keyed error
  `agent_mockup_unavailable` (`model.ErrNotFound`, "loom can't serve this session's mockup") and
  the row is left alone: the 404 may mean a loom without the route. A session that is really gone
  is ended by the session read the page polls every 5 s. Every other error goes through
  `loomError`: a 409 is `loom_rejected` with loom's reason as `message`, a 504 or a failed dial
  `loom_unreachable`, a 401 `loom_unauthorized`.
- `GET /api/v1/{namespace}/projects/{projectKey}/items/{itemNumber}/agent-session/mockup`
  (`AgentSessionHandler.Mockup`, registered beside `/turns` in `api/cmd/server/main.go`):
  `writeData(w, 200, raw)`, loom's JSON unchanged; errors through `handleAgentSessionError`.
- The HTML is never logged.

### The web: data

- `Session` (`web/src/api/loomTypes.ts`) gains `mockup?: Mockup | null`, with
  `Mockup = {screen: string; changed: string; fresh: boolean}`.
- `getAgentMockup(projectKey, itemNumber, namespace)` in `web/src/api/agentSessions.ts`, and a
  hook beside `useAgentSession`:
  - query key: `namespacedKey(['agent-mockup', projectKey, itemNumber, screen, changed],
    namespace)`, with the namespace from `paneNamespace`. The screen's file name and `changed`
    make a new screen a new entry, so the old page never shows under the new name. **The key is
    rooted outside `projects`, and so not under `agentSessionQueryKey`'s prefix either**: the
    broad invalidations under `projects` (after each assistant turn, item edits, repository
    changes, a namespace reset) and the reply, answer, start and close mutations' invalidation of
    that prefix refetch every active query beneath them whatever its stale time, which would
    re-read a page of up to 1 MiB and could replace a good frame with an error;
  - no refetch interval, no refetch on focus, `staleTime: Infinity`, no retry on a keyed 4xx;
  - enabled only while a frame is on screen.
- The workspace page learns of the mockup from the session view it already polls
  (`useAgentSession` with the pane's own arguments, so the two share one query and one request).
  A session that isn't live, or a view with no `loom`, has no mockup. The strip's file name and
  age come from this view's `mockup`, not from the page read's body; after a reload the two may
  disagree until the next poll.

### The web: the frame

A pure module, `web/src/utils/agentMockup.ts` (client-free, under Vitest), owns everything
security-relevant:

- `MOCKUP_CSP`, loom's policy without the two directives a `<meta>` can't carry (`sandbox`,
  which the iframe's attribute supplies, and `frame-ancestors`, which an `srcdoc` has no use
  for):

  ```
  default-src 'none'; script-src 'unsafe-inline' https:; style-src 'unsafe-inline' https:;
  img-src data: https:; font-src data: https:; connect-src 'none'; form-action 'none';
  base-uri 'none'
  ```

- `mockupSrcdoc(html)`: `<meta http-equiv="Content-Security-Policy" content="…">` followed by
  the page, nothing else changed. The tag comes first, so it governs every script in the page;
  an `srcdoc` document is never in quirks mode, so preceding the page's doctype is safe.
- `mockupFrameProps(html)`: `{sandbox: 'allow-scripts', srcDoc: mockupSrcdoc(html),
  referrerPolicy: 'no-referrer'}`. The component spreads these onto the `<iframe>` and sets
  nothing else that grants the page anything (no `allow`, no extra sandbox token).

The component adds an accessible name ("Mockup: layout.html") and keys the frame on the page, so
a new page is a new document.

### The web: layout

```
from xl, beside the chat (default)             widened
┌ rail ┬ chat ───────────┬ Mockup · layout.html · 2m ↻ ⤢ ┐   ┌ rail ┬ ADEVT-748 Show the…   Open item ↗ ┐
│● 748 │ ADEVT-748 …  ↗  │ ┌───────────────────────────┐ │   │● 748 │ status · title · branch · Close   │
│● 746 │ status · Close  │ │ Which layout works better?│ │   │● 746 │ Mockup · layout.html · 2m ↻ Show chat│
│      │ conversation …  │ │ A  Single column          │ │   │      │ ┌──────────────────────────────┐  │
│      │                 │ │ B  Two column             │ │   │      │ │ Which layout works better?   │  │
│      │ [Reply…]  Send  │ └───────────────────────────┘ │   │      │ └──────────────────────────────┘  │
└──────┴─────────────────┴───────────────────────────────┘   │      │ [Reply…]                    Send  │
                                                             └──────┴───────────────────────────────────┘
```

- **Beside the chat.** From `xl` (1280px), while the shown agent has a mockup, the page's flex
  row gets a third column to the right of the chat. The chat and the mockup share the width left
  of the rail equally. The column is a strip and the frame, which fills the rest of the height
  and scrolls inside itself.
- **The strip:** the label "Mockup", the screen's file name, its age (from `changed`, relative),
  a reload button and a widen button. Icon buttons carry accessible names and the repo's tooltip
  pattern, never `title`.
- **Widened.** The mockup takes the conversation's place in the chat column: the turn list is
  hidden and the strip and frame show where it was. The item header, the pane's status line, the
  asks and the reply box stay where they are. The strip's widen button becomes "Show chat". The
  turn list is hidden, not unmounted, as the pane already does for earlier sessions, so its
  scroll position and the reply draft survive. While the mockup covers the chat, the pane's earlier-sessions
  list does not show and its toggle is not offered (the choice is kept, so the list is back after "Show chat"):
  the frame is never mounted inside a hidden container.
- **Below `xl`** there is no third column. While the shown agent has a mockup, the item header
  shows a "Mockup" button (beside "Open item"), with a dot while the mockup is `fresh` (the button's accessible name then reads "Mockup new"). It opens
  the widened form; "Show chat" returns.
- **The widened state** is page state. It applies only to the mockup it was set on: it resets
  when the shown agent changes and when that agent's `mockup` goes null (the companion stopped or
  went to its waiting screen). So a screen that appears later never opens widened, and never
  hides the chat by itself. A new screen while the `mockup` stays non-null (only `changed`
  moves) keeps it.
- When the view's `mockup` goes null, the column or the widened frame goes and the chat is as
  before.
- The frame may reload when it moves between the column and the widened form; the page comes
  from the query cache, so that costs no request.
- No ancestor of the top bar or sidebar gains `overflow-hidden` or `overflow-auto`
  (`web/CLAUDE.md`); the frame is its own scroll container.

### Reload, loading and errors

- A new `changed` in the session view changes the query key: the frame's place shows a spinner
  until the new page arrives.
- The reload button refetches the current entry. Loom's read also re-finds the companion, so the
  next session poll reflects a companion that has stopped.
- A failed read shows in the frame's place, with the reload button still there:
  `getLocalizedError(error, t, 'agentMockup.loadFailed')`. A `loom_rejected` shows loom's reason
  ("Loom refused the request: no brainstorm companion is running…"); `agent_mockup_unavailable`
  has its own string in every locale.

### Strings

New keys in all ten locale files: the label "Mockup" (also the item header's button), the
frame's accessible name, "Reload the mockup", "Widen the mockup", "Show chat", the fallback
`agentMockup.loadFailed`, and `errors.agent_mockup_unavailable`. The age reuses an existing
relative-time helper if one fits.

### Docs

- `docs/ARCHITECTURE.md`, Loom agent sessions: the relay list gains `/mockup`, with the two
  facts that differ from the other relays (a 404 doesn't end the row; the web draws the HTML
  sandboxed from a string).
- A guide, `docs/claude/session-written-html.md`, listed in `docs/claude/INDEX.md`: session-
  written HTML is drawn only through `mockupFrameProps`; why a blob URL, `allow-same-origin` or a
  frame without the policy tag is a takeover of the viewer's account; and that a relay of a loom
  route newer than the integration's first set must not end the row on a 404. Link it from the
  rules it extends where the budgets allow; if a `CLAUDE.md` has no room, the guide and its
  enforcing tests stand alone.

## Testing

- **Go, `api/internal/loom`:** `Mockup` sends `GET /api/v1/sessions/{id}/mockup/page` with the
  bearer and returns the body unchanged; 404, 409, 401 and 5xx map to the package's errors.
- **Go, handler tests** (`api/internal/handler`, chi-wired, the service's loom client mocked):
  the route answers loom's JSON under `data`; a viewer may read; a non-member may not; no active
  session is `agent_session_not_found`; a loom 409 is `loom_rejected` carrying loom's reason; an
  unreachable loom is `loom_unreachable`; and **a loom 404 is `agent_mockup_unavailable` with the
  session's row not ended** (the mock repository's `End` is never called, and the next
  `GET …/agent-session` still returns the live session).
- **Vitest, `web/src/utils/agentMockup.test.ts`:** `MOCKUP_CSP` is exactly the policy above;
  `mockupSrcdoc` starts with the policy tag and ends with the page byte for byte;
  `mockupFrameProps` returns exactly `allow-scripts` and no other key that grants anything; the
  layout helper (which form shows for: no mockup, a mockup at `xl`, below `xl`, widened, the
  agent changed, the `mockup` gone null and back); the query key is not under
  `agentSessionQueryKey`'s prefix.
- **E2E.** The loom stub (`test/e2e/stubs/loom/server.mjs`) gains a per-session mockup, set and
  cleared through a `/__stub/…` hook as its other test hooks are, reported in the session object
  and served at `…/mockup/page` (409 with a reason when none). A new
  `test/e2e/tests/workitems/agents-workspace-mockup.spec.ts`, each test that waits out the 5 s
  poll setting its own timeout (`test/e2e/CLAUDE.md`):
  1. With no companion, the workspace has no mockup column and no "Mockup" button.
  2. At 1440px, once the stub has a mockup, the third column appears beside the chat with the
     screen's name, and the frame shows the page's text. The conversation is still visible.
  3. The frame's `sandbox` attribute is exactly `allow-scripts`, and a probe script in the stub's
     page reports that `localStorage` and the parent document throw and that a `fetch` to
     Weaver's API fails.
  4. A new screen (a new `changed`) replaces the frame's content without a reload of the app;
     the reload button sends a new read (`waitForRequest`).
  5. Widen hides the turn list and keeps the reply box; a reply typed before widening is still
     there, and "Show chat" brings the conversation back.
  6. At 1024px there is no third column; the "Mockup" button opens the widened form and "Show
     chat" returns.
  7. Clearing the stub's mockup removes the column; from the widened form the chat comes back,
     and a mockup set again shows beside the chat, not widened.
  8. A read the stub refuses (409) shows loom's reason and the reload button.
  9. Sending a reply while the mockup shows sends no new page read.
- **By hand**, once loom has the route: a real brainstorm with the companion running, on the
  workspace page, in Chromium and Firefox (the policy tag was checked only in Chromium).

## Calls I made (for the user to check)

1. **Delivery: fetch and `srcdoc`, not a ticketed URL.** You picked the layout but not this; I
   went with my recommendation. It keeps Weaver's security headers untouched and adds no
   credential in a URL.
2. The page is on the Agents workspace only. The dock and the item page's Agent tab don't show
   it, and the rail shows no dot.
3. View-only, as in loom: clicking an option highlights it in the frame and tells nobody.
4. Three columns from 1280px (`xl`), chat and mockup at equal widths. Below that, the "Mockup"
   button and the widened form.
5. Widened keeps the item header, the status line, the asks and the reply box; only the turn
   list gives way.
6. The widened state resets when you switch agents or the companion stops, so the chat is never
   hidden without you asking.
7. A viewer of the project can see the mockup, as they can read the conversation.
8. A loom 404 on the mockup read never ends the session's row. Until loom ships the route, a
   running companion shows an "unavailable" message in the column.
9. The loom route's suggested path is `GET /api/v1/sessions/{id}/mockup/page`, answering
   `{screen, changed, html}`.
10. When the agent goes back to a text question (the companion's waiting screen), the mockup
    goes, and the next screen opens beside the chat even if the last one was widened. Loom gives
    Weaver no way to tell a waiting screen from a stopped companion, and keeping a spent question
    on screen is what loom avoids.
11. No merge-order rule and no setting: this can merge before loom's route exists (see 8).
12. No new `CLAUDE.md` rule lines (both files are at their size budgets): a `docs/claude/` guide
    instead, with the rules enforced by the Vitest and handler tests above.
13. `.superpowers/` is added to `.gitignore`: the companion's screens were showing as untracked
    files in the session's diff.

## Left to the builder

- Component, hook and file names beyond those above, and where the layout helper lives.
- How the pane takes the frame in place of its turn list (a slot prop, a wrapper), as long as the
  turn list stays mounted and the dock's use of the pane is unchanged.
- The strip's styling and icons, the exact copy in each locale, and the tooltip pattern.
- The stub hook's shape, and whether E2E drives it from `test/e2e/lib/loom.ts`.
- Whether the keyed error's HTTP status needs anything beyond `model.ErrNotFound`'s mapping.
- Which shows when the pane's earlier-sessions list is open and the user widens the mockup: the mockup (see Widened).
