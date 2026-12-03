---
status: approved
item: ADEVT-82
---

# "Need yous" on the Feed (ADEVT-82)

## Intent

A user running agents across several projects and namespaces wants one place that shows every agent
session blocked on them, and wants to unblock each one there without opening its item's Agent tab.
Today a waiting session shows only on its own item (header badge, Agent tab), as a pill on List and
Board rows (ADEVT-41), and on one project's Agents page (ADEVT-44). The Feed (`/user/feed`) is still
a placeholder (`FeedPage` in `web/src/pages/InboxPage.tsx`, "Feeds coming soon"), so the Need yous
become its first real content.

## Goals

- The Feed shows a **Need yous** section, above the rest of the Feed. It lists every active agent
  session that is either **needs you** (loom's `needs_you` group) or **done** (loom's `your_turn`
  group with verdict `done`, the "Done" badge), on a work item **assigned to the user**, in any
  project and namespace. The user must also be an owner, admin, member or viewer of the project.
- Needs-you entries come first, then done ones. Each shows its status ("Needs you" or "Done") so
  the two read differently.
- Each entry shows the namespace and project, the work item (display ID and title, linked to its
  Agent tab), the repository, what the agent asks or reports, and how long it has waited.
- The user answers from the entry:
  - questions through the question form;
  - permission asks with Approve / Deny;
  - plan approvals with Approve plan / Reply with changes;
  - a prose ask, or a done session's result, with **Approve** (sends `Approve`) or a reply box.
- An entry leaves the Feed once the session stops waiting on the user: answered here or
  elsewhere, or ended.
- The Feed nav item shows a badge with the number of open entries (needs-you and done), live,
  hidden at zero.
- New entries appear without a reload.

## Non-goals

- Other Feed content (activity, comments, status changes): the "coming soon" placeholder stays
  below the section.
- Sessions on items assigned to someone else or to no one, even in the user's projects.
- Dismissing a done entry. A done session stays on the Feed until it's answered or closed. After
  **Approve**, the agent's reply usually ends in Done again, so the entry comes back; closing the
  session is how it leaves (decided by the user).
- Sessions in `your_turn` without verdict `done` (a plain "Your turn"), and sessions that are
  working, starting or paused.
- Answering from the MCP server or the Agents page.
- Push delivery (SSE, websockets): Weaver polls everywhere else, and loom state reaches Weaver
  only through polling.

## Anti-goals

- A Feed that waits on loom to render at all: a slow or unreachable loom must not blank the list.
- A badge that counts sessions the Feed doesn't show, or the reverse, for longer than one refresh.

## Constraints

- Weaver stores loom state on `loom_sessions` (`session_group`, `verdict`, `wait_reason`), which the
  worker's `loom.sync` task refreshes every 30 s, and `AgentSessionService.Get` refreshes on each
  read (`applyState`). The asks themselves (question options, a permission's tool and input) are
  only in loom and reach the browser through `GET …/items/{n}/agent-session`.
- Loom's `needs_you` group (`groupOf` in loom's `internal/web/fleet.go`) is any of three cases:
  **Prompting** (a live `question` or `permission` ask; plan approval is a `permission` ask for the
  `ExitPlanMode` tool), **Asks you** (`Ready`, verdict `needs_you`: the agent stopped and its last
  message asks something, with a one-line `gist`), and **Flow asks** (a flow card, which Weaver
  has no UI for).
- Loom's **Done** is `your_turn` with verdict `done` (`groupOf`; Weaver's `agentBadge` shows it as
  `done`): the agent finished its turn and its classifier judged the work complete. A done session
  stays done until someone replies or the session ends.
- Work items carry one `assignee_id`. Starting an agent doesn't change it.
- Project keys are unique per namespace, not globally, so every per-item call from the Feed must
  carry the namespace (`nsPrefix(slug)` in `web/src/api/client.ts`), and every query key must too.
- Reading needs owner/admin/member/viewer (`agentReadRoles`). Answering and sending need
  owner/admin/member (`agentWriteRoles`).
- The Feed nav item is hidden for customer-only users (`isCustomerOnly`), and agent UI hides while
  loom is off (`useLoomSettings().enabled`).
- No breaking API change: the existing endpoints keep their shape.
- Times travel in UTC, and the frontend formats them.

## Approaches

1. **List from Weaver's rows, load each entry live (picked).** A new user-level endpoint lists the
   user's waiting sessions across every project from `loom_sessions`, joined to item, project,
   namespace and repository. The badge reads the same list. Both refresh every 30 s from the
   database alone. Each entry then reads the existing per-item `GET …/agent-session` (a live loom
   read that also refreshes the stored row) every 5 s while the Feed is open, and renders the
   Agent tab's existing `NeedsYou` / `Asks` / `ReplyBox` components. There's no migration and
   almost no new answering code. The cost is one loom read per open Need you, and only while the
   Feed is open. Picked by the user.
2. **The server fills in the asks.** The list endpoint reads loom for each session and returns the
   asks inline. It's one request per refresh, but each refresh waits on loom, and a slow loom
   stalls the whole list. Rejected.
3. **Store the asks during sync.** A JSONB column filled by `loom.sync`, so the Feed reads the
   database only. It needs a migration, keeps copies of loom's permission inputs in Weaver, and
   leaves answered entries up for as long as 30 s. Rejected.

## Design

### API

- **Repository:** `LoomSessionRepository.NeedsYouForUser(ctx, userID)` returns
  `[]model.NeedsYouLoomSession`, which is the `ActiveLoomSession` plus `ProjectKey`, `ProjectName`,
  `NamespaceSlug`, `NamespaceName` and `Role` (the user's project role). A row is included when:
  - `ended_at IS NULL`;
  - `session_group = 'needs_you' OR (session_group = 'your_turn' AND verdict = 'done')`;
  - the work item's `assignee_id = $1`;
  - the item and project aren't deleted;
  - `project_members` has the user with a role in `agentReadRoles`.

  The repository join keeps `sr.deleted_at IS NULL` in its `ON` clause, as in
  `activeForProjectQuery`. Order is needs-you rows first, then done, each newest session first.
- **Scope is assignment,** and membership is checked as well. A system admin is treated like
  anyone else: only their assigned items, in projects they're a member of.
- **Service:** `AgentSessionService.ListNeedsYou(ctx, info)` refuses a nil `info` or a system key
  (`model.ErrForbidden`, like `projectFor`), returns an empty list while loom is off, and else
  returns the repository's rows.
- **Handler:** `AgentSessionHandler.ListNeedsYou` serves `GET /api/v1/user/agent-sessions/needs-you`,
  registered beside `/user/inbox` in `api/cmd/server/main.go` (authenticated, not namespaced). Each
  row is the `agentSessionResponse` fields plus `item_number`, `item_title`, `repository_name`
  (full name, else name, null when the repository is gone), `project_key`, `project_name`,
  `namespace_slug`, `namespace_name`, and `can_answer` (the role is in `agentWriteRoles`).
- The list is not paginated: it's bounded by active sessions (at most one per item), as on the
  Agents page.

### Web

- **API client** (`web/src/api/agentSessions.ts`): `listNeedsYou()` and a `NeedsYouSession` type.
  The per-item functions (`getAgentSession`, `sendAgentReply`, `answerAgentAsk`) take an optional
  namespace slug passed to `nsPrefix(slug)`. Without one they behave as today.
- **Hooks** (`web/src/hooks/useAgentSession.ts`):
  - `useNeedsYou()` queries `['user', 'agent-sessions', 'needs-you']`, is enabled only while loom
    is on, and refreshes every `AGENT_POLL_IDLE_MS`.
  - `useNeedsYouCount()` uses the same query with `select: rows => rows.length`, so the badge and
    the Feed share one request.
  - `useAgentSession`, `useSendAgentReply` and `useAnswerAgentAsk` take an optional namespace slug.
    When it's given, it goes into the request path and is prepended to the query key, so two
    namespaces' `WEB-1` never share a cache entry.
  - The send and answer mutations keep invalidating only the item's view; the entry refreshes the
    list when it hides (below).
- **Component props:** `NeedsYou`, `Asks` and `ReplyBox` gain an optional `namespace` prop, passed
  down to those hooks.
- **Feed section** (`FeedPage`): a "Need yous" heading with the count and a list of entries, above
  the existing placeholder. With loom off, the section doesn't render. With loom on and nothing
  waiting, it shows a one-line empty state.
- **Entry** (`NeedsYouFeedEntry`, under `web/src/components/agent/`):
  - **Header:** namespace name, project key, item display ID and title linking to
    `/{toUrlSegment(slug)}/projects/{key}/items/{n}?tab=agent`, repository name or a dash, and
    "waiting {relative time}" with an absolute-time tooltip, and an `AgentStatusBadge` (Needs you /
    Done).
  - **Live read:** `useAgentSession(key, n, { enabled, tabOpen: true, namespace: slug })`, so it
    refreshes every 5 s while live.
  - **Body**, by what the live view holds:
    - Loom's `Session` with asks: the existing `NeedsYou` box (reason, asks, "Open in Claude").
    - Loom's `Session` with no asks (Asks you, Flow asks, Done): the reason (`wait.reason`, else
      `gist`, else the session's `last_message` for a done session), an **Approve** button that
      sends the text `Approve` through the send endpoint, and `ReplyBox`.
    - While the live view loads, or when it carries `loom_error`: the row's `wait_reason` and a
      "can't reach loom" note, with no controls.
    - When `can_answer` is false: the reason and the link, with no answer controls.
  - **Waiting time** is loom's `session.since`, the time the session entered its current status.
    Before the live view arrives, the time shows as a dash.
  - **Leaving:** the entry hides as soon as its live view shows it is no longer waiting on the
    user. That means `view.session.ended_at` is set, or `view.loom` is present and is neither
    `group = 'needs_you'` nor `group = 'your_turn'` with `verdict = 'done'`. While the view holds
    `loom_error`, or no `loom` yet, the entry stays. One pure helper defines "waiting on the user"
    and serves both the row check and the live check.
  - **On hiding,** the entry invalidates the needs-you list query. This works because `Send` and
    `Answer` only relay to loom and never update the row; the entry's own `Get` is what stores the
    new state (`applyState`) just before it hides. The list refetch it triggers then reads the
    fresh row, so the badge drops right after the entry does.
  - **The answer path:** a send or answer invalidates the entry's view, the view refetch stores the
    state and hides the entry, and hiding refreshes the list. `Send` and `Answer` stay unchanged.
  - **Answered elsewhere** (the Agent tab): that read updates the row, and the badge catches up on
    its 30 s poll.
- **Plan approval:** in `Asks`'s `PermissionAsk`, an ask whose `tool` is `ExitPlanMode` labels
  Allow as **Approve plan** and Deny as **Reply with changes**. The deny modal's copy changes to
  match, and it still sends `{allow: false, message}`. This also applies in the Agent tab.
- **Badge:** in `AppSidebar`'s `userNav`, the Feed item gets `badge: useNeedsYouCount()`
  (undefined at zero), the way the Inbox gets its count. `AppShell` has no Feed item of its own.
  The badge shows only while loom is on.
- **i18n:** new keys in `en.json` and every other locale, translated, as `web/src/i18n/i18n.test.ts`
  requires.

### Tests

- **Repository** (`NeedsYouForUser`): needs-you and done rows across two namespaces, in that order.
  Excluded are: plain `your_turn` and other groups, items assigned to someone else or no one,
  ended sessions, deleted items or projects, non-member projects, and customer-role projects. A
  deleted repository gives a null name.
- **Service:** system key refused, loom off returns empty, rows passed through.
- **Handler:** response shape, including `can_answer` for a viewer vs a member.
- **Vitest (pure helpers):** what the entry shows from a view (asks / no asks / error /
  read-only, done), whether a session is waiting on the user (needs-you, done, plain your-turn,
  ended), the item link builder, and the badge value.
- **E2E** against the loom stub (`test/e2e/stubs/loom/server.mjs`, which creates sessions waiting
  on one question):
  - **Needs you:** on an item assigned to the test user, start an agent and open the Feed. The
    entry shows its item, project, namespace, repository and question, and the badge shows 1.
    Answering it from the Feed makes the entry leave and the badge hide. The link opens the
    Agent tab.
  - **Not assigned:** an agent on an unassigned item never appears.
  - **Done:** a session the stub reports as done shows with the Done badge, and Approve sends
    `Approve`. Today the stub's answer moves a session to `your_turn` / `waiting`, so it needs a
    way to reach `done`, such as a reply text it treats as finishing.

## Calls made by the designer (not discussed)

- The empty state shows a short line rather than hiding the section, so the user can tell the
  Feed checked.
- Viewers see entries without controls, because answering needs member or above.
- "Done" is loom's Done (`your_turn` + verdict `done`); a plain "Your turn" is left out.
- Needs-you entries sort above done ones.
- The badge counts the same rows the Feed lists, needs-you and done alike, including ones the
  user can only view.
- The Approve button also shows on Flow asks and Done entries, which have no asks Weaver can
  render.
- Waiting time comes from loom's live `since`, so there's no column to store it.
- An entry decides it has left from loom's live `group` (and `ended_at`), not from the stored
  row, and stays up while loom can't be read.
- The entry refreshes the list when it hides, rather than `Send`/`Answer` storing state, so
  existing endpoint behaviour doesn't change.

## Left to the builder

- Entry layout and spacing, the mobile layout, and the exact copy of the heading, empty state and
  "can't reach loom" note.
- Where `NeedsYouFeedEntry`'s pure helpers live (`web/src/utils/agentSession.ts` or a new file).
- How the E2E brings the session row into `needs_you` before the Feed reads it: wait for
  `loom.sync`, or open the item once so `Get` stores the state.
