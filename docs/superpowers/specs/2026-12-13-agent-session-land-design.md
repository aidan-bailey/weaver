---
status: draft
item: ADEVT-687
---

# A Land action for agent sessions (ADEVT-687)

## Intent

An agent's finished work sits on its session branch. Today the owner lands it by hand in a
terminal. ADEVT-526 decided that loom lands it: `POST /sessions/{id}/land` fast-forwards the
workspace's local base branch to the session branch's tip and pushes nothing. This item relays
that route through Weaver's API and adds a Land button to the Agents workspace's Changes tab, so
the owner reads the diff and lands it in one place (ADEVT-527).

## Goals

- Weaver's API relays a live session's land and answers loom's `{base, head, already, notices}`
  unchanged.
- The Changes tab has a Land button with a confirm step. Its outcome shows in the tab: where the
  base branch is now, or loom's refusal in loom's own words.
- **Only the head the owner reviewed lands**, once loom can check it (the reviewed-head decision,
  below). Against a loom that can't, Land still works and the confirm step says it is unchecked.
- A land whose answer never arrives (loom's 30 s wait ran out, Weaver's own timeout, a dropped
  connection) reads as "not confirmed, try again", and trying again is safe.

## Non-goals

- Push, a pull request, or recording where the work went (ADEVT-686, ADEVT-688). Weaver stores
  nothing about a land: after a page reload the outcome line is gone, and a second Land answers
  "already landed".
- Land in the dock, on the item page's Agent tab, or as an MCP tool.
- Moving the item's status, closing the session or commenting on the item after a land.
- Predicting loom's refusals in the UI (uncommitted files, a moved base). Loom refuses and its
  words show.
- Stopping an agent from landing its own work through the API: it has a shell in the same
  repository.

## Anti-goals

- A live session's row ended because loom answered 404 to the land (root `CLAUDE.md`).
- A `head` sent to a loom that doesn't know the field. Loom's decoder rejects unknown fields, so
  that land would fail with a 400.
- A refusal reworded or summarised: the owner acts on loom's words.
- An outcome lost because the owner switched tab, widened the panel or dismissed the dialog while
  the land ran.

## Constraints

- **Loom's route** (loom `docs/specs/web-api.md`, `session/git/land.go`): no body today; 200
  `{base, head, already, notices}` (`head` is the base's tip after landing, a full SHA; `notices`
  is `{text, error, at}[] | null`); 409 `{"error": "<words>"}` for every refusal; 404 for a
  session it doesn't have, and from a loom older than the route; 503 for a token once the land
  has run 30 s, while it carries on. A repeat answers `already: true`.
- **Loom's diff answers no head today** (`{base, files}`), and neither does its session object, so
  Weaver can't yet say which commit was reviewed.
- Weaver's loom client gives every call but create 15 s (`loom.DefaultTimeout`). nginx and the API
  server allow 120 s.
- Weaver relays loom's bodies as raw JSON (`api/internal/loom/client.go`).

## Approaches to the reviewed-head decision

The owner picked **B** on 2026-12-13.

- **A. No guard.** Land takes whatever the branch tip is. No loom change, but a commit the agent
  made after the review lands too, and a `post-merge` hook runs on it.
- **B. Guard, built forward-compatibly (picked).** Loom's diff answers the `head` it was read at
  and `land` takes `{"head"}`, refusing on a mismatch. Weaver sends `head` only when the diff
  carried one, so it works unguarded against today's loom and guarded once loom changes, with no
  version check: the two loom changes ship in one loom commit, so a diff with `head` means land
  honours it. A loom that served `head` on the diff alone would answer 400 to every land; the loom
  item says so.
- **C. A Weaver-side check** (re-read the diff and compare just before landing). Dropped: it is
  racy, and loom truncates large diffs.

### The loom contract (a new loom item, not built here)

The item is filed when this design is approved, and its ID is written here. The field names below
are the contract: the E2E stub mirrors them.

- `GET /sessions/{id}/diff` gains `head`: the full SHA of the session branch's tip when the diff
  was read.
- `POST /sessions/{id}/land` takes an optional `{"head": "<full sha>"}`. When it is set and the
  branch's tip is another commit, loom refuses with a 409 in its own words and changes nothing.
  The commit it compares is the one it fast-forwards to.
- Known gap, accepted: the diff is of the worktree, so it can show uncommitted changes beside the
  head's. Loom refuses a land while they exist; if the agent discards them, the reviewed head
  lands without them.

## Design

### API

`POST /api/v1/{namespace}/projects/{projectKey}/items/{itemNumber}/agent-session/land`

- **Body:** none, or `{"head": "<sha>"}`. `head` is 40 or 64 lowercase hex characters; anything
  else, or a body that isn't a JSON object, is 400 `invalid request body`. An absent or empty
  `head` is a land without the check.
- **Who:** project owner, admin and member (`agentWriteRoles`), as for Send and Close. A session
  that is closing answers `agent_session_closing`, as Send does.
- **200:** `{"data": <loom's answer, unchanged>}`.
- **Loom's client:** `Client.Land(ctx, id, head)` posts `{"head": head}` when `head` is set and no
  body otherwise, with its own timeout of 45 s (`loom.LandTimeout`), past loom's 30 s wait.
- **Errors:**

  | Loom answers | Weaver answers |
  |---|---|
  | 409, 400 | the same status, `loom_rejected` with loom's words (as today) |
  | 503 or another 5xx, a timeout or a dropped connection after one was made, a 2xx body that isn't valid JSON | 503 `agent_land_unconfirmed` (new): "Loom didn't confirm the land. Try again: a repeat is safe." |
  | 404 | 404 `agent_land_unavailable` (new); the row is never ended, so no `relayError` |
  | no connection (`loom.ErrNotSent`) | `loom_unreachable` (as today) |
  | 401 | `loom_unauthorized` (as today) |

  `agent_land_unconfirmed` covers every case where loom may have received the land. A 404 is the
  same key whether loom lacks the route or the session: a session really gone is ended by the
  session read the page polls, as for the diff.

- Nothing is stored and no event is published.

### Web

- **The button** sits at the right of the Changes tab's summary line (`3 files +10 −2 since
  abc1234`). It shows when the diff has files, the session isn't closing and the user may manage
  the agent (the roles above; the pane's `canManage` rule, shared rather than copied). Until the
  user's role is known it doesn't show. It is disabled while a land of this item runs.
- **The confirm dialog** (`Modal`, Cancel and Land): it says the local base branch is
  fast-forwarded to the session's branch and nothing is pushed. When the diff carries a `head`, it
  names the short SHA and says only that commit lands. When it doesn't, it says this loom can't
  check the branch is as reviewed, so a later commit lands too. The `head` sent is the one of the
  diff on screen when the dialog opened, not a later refetch's. A `head` that isn't 40 or 64
  lowercase hex characters counts as none: the dialog says unchecked and no `head` is sent.
- **While it runs** the dialog stays open with Land disabled and a line that it can take up to a
  minute. Dismissing the dialog doesn't stop the land. When the request settles the dialog closes.
- **The outcome line** sits at the top of the tab's body, above the summary line, and is drawn
  whatever the file list holds (an empty diff, a failed refresh):
  - landed: a green check and "Landed on `main` at `abc1234`. Nothing was pushed."
  - already: a green check and "Already on `main` (`abc1234`)."
  - loom's notices, each as a line under it: the `text` as a text node that wraps and keeps its
    line breaks (a hook's output can be long), in the error colour when `error` is set and muted
    otherwise. `at` isn't shown, and `null` is no notices.
  - a failure: an alert line through `getLocalizedError`, so a refusal reads "Loom refused the
    request: …" with loom's words.
- Loom's diff is against the session's starting commit, not the base branch's tip, so the files
  stay listed after a land and the button stays: a second Land answers "already".
- After a refusal the diff is read again, so the tab shows what is there now and the next Land
  carries its head. After a success the session view is invalidated.
- **The state** (running, and the last outcome) is held above the side panel, per agent, for the
  page's life. Unlike the Changes tab's open files it is never reset on a switch of agent, so a tab
  switch, a widen, a hide, a dismissed dialog or a switch to another agent and back keeps it, and
  a land that settles while another agent shows is stored for its own.
- `Patch` in `web/src/api/loomTypes.ts` gains `head?: string`. New strings go in every locale.

### Tests

- **Handler tests** (`api/internal/handler/agent_session_test.go`, through a chi router): the
  answer is relayed unchanged; `head` reaches loom and no body is sent without one; a bad `head`
  is 400; a 409 carries loom's words; a 503 and a dropped connection are
  `agent_land_unconfirmed`; a 404 is `agent_land_unavailable` and leaves the session live; a
  viewer is 403; a closing session is refused.
- **Loom client tests:** the body with and without `head`, and that the 45 s client is the one
  used.
- **E2E** (`test/e2e/tests/workitems/agents-workspace-land.spec.ts`): the loom stub serves
  `POST /sessions/{id}/land`, records each call's body, and takes a refusal and a head through a
  `__stub` hook; its diff can carry `head`, and without one it answers 400 to a land with a body,
  as today's loom would. Cases: a guarded land shows the outcome and sent the head; a refusal
  shows loom's words and re-reads the diff; an unguarded land says so and sends no body; a viewer
  sees no button; the outcome survives a tab switch.
- **Unit tests** for any pure helper (the outcome's text parts, the head check).

### Docs

`docs/ARCHITECTURE.md` gains the route beside the diff relay's entry, and the stub's header
comment its new routes.

## Left to the builder

- Where the page-level land state lives (in `useWorkspacePanel` or a hook beside it), and how the
  manage rule is shared with `AgentSessionPane`.
- The exact copy, within the meanings above.
- Whether the root `CLAUDE.md` rule on 404s names the new handler test as well.
