# Queued agent starts: retries and more waiting states (ADEVT-867)

Status: design. Aidan approved approach B (2026-12-11), its Weaver flow
(2026-12-12), and rules 10 to 13 with the null-session response
(2026-12-12). Details marked "my call" are the author's and open to
correction.

It builds on queued agent starts
(`docs/superpowers/specs/2026-12-11-queued-agent-session-start-design.md`,
ADEVT-746). Rule numbers below are this document's own.

## Intent

ADEVT-744 runs one agent session per stage, started by the transition
actions of a status move. A `start_session` action runs once, at the move.
If it fails there, the item sits in its new stage with no session, and the
only sign is a toast. Two causes are nobody's mistake and clear up by
themselves:

- **Loom can't be reached** (it is restarting, or slow), at the move or
  when the worker starts a queued start.
- **The item's session isn't ready**: it is paused, or still starting.

Today a queued start only waits for a *closing* session, and nothing is
ever tried twice (ADEVT-746 rule 10), because a start that timed out may
have created a session in loom that Weaver never learned the ID of. This
change makes Weaver carry the move's intent out once the obstacle clears,
without ever leaving two sessions for one item.

## Goals

- A start that fails because loom is unreachable, at the move or in the
  worker, is retried and succeeds once loom is back.
- No duplicate session when the first attempt did reach loom, and no
  session left in loom that Weaver has no row for.
- A `start_session` that meets a paused or starting session is queued
  rather than failed (which policy does what: rules 10 to 12).
- The mover can see that Weaver is still trying, until when, and why it
  gave up.

## Non-goals

- Retrying a hand start (the Start dialog). It fails and is undone as today.
- Queueing a `prompt_session` action. It fails as today.
- A `start_session` with policy `new`, alone, replacing an open session.
  It fails with `transition_action_session_active` as today (ADEVT-746
  rule 1: an `end_session` comes first).
- Resuming a paused session so that an `end_session`'s final prompt and
  wrap-up reach its agent (rule 13). That is ADEVT-872.
- A start the move had no time left to run (`transition_action_timeout`
  before the action began). It stays a plain failure: it happens only
  behind another slow action, and queueing it would need the trigger, not
  the session service, to write the queue.
- A session loom reports Recoverable. The integration API can't recover
  one (rule 10).
- An item deleted while its start is to be confirmed. `EndForItem` ends
  the row as it ends any session's, and that already leaves the loom
  session running without Weaver access.
- Killing sessions that earlier Weaver versions orphaned in loom.
- The issues filed against the queue, ADEVT-777 to ADEVT-790, except that
  rule 7 records the started event a dead worker used to lose (part of
  ADEVT-787).
- Showing a pending start anywhere but the item's Agent tab, its Activity
  and the move's toast.

## Anti-goals (a failure even if it works)

- Two loom sessions for one item.
- A prompt delivered twice: each delivery is a turn of agent work.
- A session running in loom with no Weaver row, or with a revoked agent
  key, inside the retry window.
- Weaver killing a session that may hold unpushed work.
- A start that fires into an item that has moved on, or as someone who may
  no longer start one.
- Retrying without end, or giving up without telling anyone.

## Constraints

- Loom's half is ADEVT-871: the lookup, and loom's core refusing a create
  whose title the workspace already holds. Neither exists yet. Weaver is
  built and tested against its loom stub and can merge first.
- The two halves of ADEVT-871 must ship in one loom release. Weaver can
  detect a loom without the lookup (rule 9), but not a loom with the
  lookup and without the atomic title check, where a create-again could
  make a second session.
- Loom decodes the create body strictly (`DisallowUnknownFields`), so
  Weaver adds no field to it.

## Approaches

| | How | Trade-off |
|---|---|---|
| A. Retry only what never reached loom | The loom client records whether a connection was opened. Only a start that never connected is retried. | No loom change, no duplicate possible. A loom that takes the request and then hangs is never retried, and a session it did create stays orphaned. |
| **B. Ask loom before retrying (chosen)** | As A, and after a start that got no clear answer Weaver keeps the row and the agent key, asks loom for the session by title, adopts it if it is there and creates again if not. | Every transient failure is retried and a session that did land is adopted. It needs a loom change (ADEVT-871) and a fallback to A on an older loom. |
| C. Retry everything, trust loom's 409 for a taken title | No lookup. | Loom's title check is not atomic today, so two sessions can result. |

Aidan picked B on 2026-12-11.

## Terms

A call to loom ends one of four ways. The first two are a new distinction:
today the client reports both as one error, `loom.ErrUnreachable`.

- **Never connected**: no connection to loom was opened (refused, DNS,
  connect timeout). Nothing was sent, so repeating the call is always safe.
- **No clear answer**: the request went out, then came a timeout, a dropped
  connection or a 5xx. Loom may or may not have acted.
- **Refused**: loom answered 400, 401, 404 or 409.
- **Answered**: 2xx.

More words:

- **Try**: one worker step for a queued start that calls loom.
- **Workflow start**: a start a `start_session` action began, at the move
  or in the worker. Its session row carries the ID of the queued start it
  belongs to, written in the row's insert (the *mark*).
- **To-be-confirmed session**: a marked session row with no loom ID whose
  create is not under way. A loom session may exist for it.
- **Wanted**: a to-be-confirmed session is wanted while the queued start
  its mark names still exists, has not failed, passes rule 8's checks, and
  the session is not closing.

## Behaviour: retries

Rules 1 to 9 were approved as a summary on 2026-12-12; the details beyond
that summary are marked as my calls.

1. **Which failures of a start retry.** Only a workflow start retries.

   | The create | What Weaver does |
   |---|---|
   | never connected | Undoes the attempt as today (row deleted, key revoked) and tries again later. |
   | got no clear answer | Keeps the session row and its agent key, and confirms with loom (rule 2). |
   | was refused, or failed inside Weaver (not the assignee, no repository, …) | Fails as today. No retry. |

2. **Confirming.** A try for a to-be-confirmed session asks loom for the
   sessions with the row's workspace and title that Weaver's token created
   (the lookup, ADEVT-871). It considers those whose ID no other Weaver row
   holds and that loom created at or after the row's own `created_at`,
   compared to the whole second so that a truncated time still matches (my
   call).
   - **Found:** Weaver adopts it: it stores the ID on the row, which is
     then an ordinary session, and the queued start is done (the started
     event and the output run are recorded as for any worker start, with
     the row's `created_at` as the time the prompt was sent).
   - **Not found, and wanted:** Weaver creates again *on the same row*,
     with the row's title and workspace and a newly minted key, after the
     checks `Start` makes. Loom's core refuses a second session with a
     taken title, so a first attempt that lands late cannot become a
     second session.
     - Answered: the row gets the ID and the new key. Every earlier key
       of the row is revoked.
     - Refused with 409: the new key is revoked, and the next try looks
       again. A session found then is an earlier attempt's. None found
       means loom refused for another reason: the start fails with
       `loom_rejected`.
     - Never connected: the new key is revoked; the next try starts over.
     - No clear answer again: the new key is kept beside the earlier ones.
     - A check that fails (the mover is no longer the assignee, the
       repository link is gone): the start fails with that key.
   - **Not found, and not wanted:** nothing is created. The row is looked
     up again until its hour ends (rule 4).
   - **Keys (my call).** A to-be-confirmed row remembers the key of every
     create that got no clear answer. When Weaver adopts a session and
     can't tell which of those keys it carries, all of them stay valid
     until the session ends, and are revoked then with the row's own. It
     can tell in two cases: after an answered create (the new key), and
     when only one create was ever unclear (that key).
   - **A lookup that fails** for any reason but rule 9's is a failed try:
     never connected, no clear answer, 400 or 401 alike.

3. **A session found is always adopted, never killed (my call).** That
   holds when nothing wants the start any more. A session that exists in
   loom gets a row, shows in the Agent tab and can be closed there; if the
   row is closing, the close machine then closes it as any session.

4. **Backoff and limit.** After a failed try the next waits 15 s, 30 s,
   1 min, 2 min, then 5 min each time. The worker task runs every 15 s, so
   these are lower bounds. The start's give-up time is fixed once, one hour
   after its first transient failure, and never moves. At that time:
   - the queued start fails with its last transient reason
     (`loom_unreachable`, or `loom_unauthorized`), recorded as today (the
     row's error and a `transition_action_failed` event);
   - then its to-be-confirmed row, if any, is discarded (keys revoked,
     row deleted). The order matters: a crash between the two leaves an
     unwanted row, which rule 8 handles.

   A to-be-confirmed row that is not wanted is discarded one hour after
   its `created_at`. Waiting for a session to close does not count towards
   any limit.

5. **At the move.** A `start_session` whose start fails by rule 1's first
   two rows becomes a queued start, written by `ApplyTransitionAction`.
   The move still reports it as its first failure, so the actions after it
   do not run, as today. The reason is new: `queued_start_retrying`, with
   the give-up time. It wins over `transition_action_timeout` when the
   action's own deadline is what cut the create. The toast and the
   Activity line then read:

   > Moved from Triaged to Design, but action 1 of 2 (Start session)
   > failed: Loom couldn't be reached. Weaver keeps trying until 14:05.
   > The remaining actions didn't run.

   If the queued start can't be written, the move reports the plain
   failure (`loom_unreachable`): nothing is retried, and a kept row is
   unwanted (rule 8).

6. **In the worker.** A queued start whose try fails transiently goes back
   to waiting, by rule 4. A queued start records the
   `transition_action_failed` event with `queued_start_retrying` once: at
   the move (rule 5), or at its first transient failure in the worker.
   Later failed tries record nothing until it succeeds or fails for good.

7. **A worker that died mid-try (my call).** A queued start left
   `starting` past `agentStaleStart` no longer fails outright with
   `queued_start_interrupted`. By what the dead try left:
   - a marked session row with a loom ID: the start worked. The started
     event and the output run are recorded and the queued start is
     deleted.
   - a marked session row with no loom ID: it is to be confirmed (rule 2).
   - no marked row, for a start: the try never reached loom. It is tried
     again.
   - a queued start that was sending a prompt (rule 10): Weaver can't know
     whether it was delivered. It fails with `queued_start_interrupted`
     and is never sent again.

8. **What still cancels or supersedes.** As ADEVT-746: one queued start per
   item; a later `end_session` cancels it; a later queued start replaces
   it; any newer session supersedes it; it runs only while the item is in
   the move's `to` status and the mover is active. New here:
   - Each of these is checked before every try, not only the first.
   - "Newer", for a queued start that waits on no session: the item's
     latest session row was created after the queued start and is not the
     start's own marked row.
   - A to-be-confirmed session that is not wanted (its queued start was
     cancelled, replaced, dropped or failed, or the session is closing) is
     still looked up until its hour ends and adopted if found (rule 3),
     but never created again. The worker finds such rows by their mark.
   - A hand Start during the wait works as today. While a to-be-confirmed
     row holds the item's one open-session slot it answers
     `agent_session_active`.
   - A move's start that meets a queued start whose try is under way
     (`starting`) is refused with `agent_session_starting`, as today.

9. **An older loom.** A loom without the lookup answers it 404, or 405
   (the path exists for `POST`, and Go's mux answers a known path with
   the wrong method 405). Either means "can't look up": the start fails
   with `loom_unreachable`, as today, and then the to-be-confirmed row is
   discarded. Never-connected starts still retry. ADEVT-871 says 404
   only; the client must accept both.

## Behaviour: sessions that aren't ready

Aidan approved rules 10 to 13 on 2026-12-12; the details marked are my
calls.

10. **`start_session` with `reuse_or_new` on an open session that can't
    take a prompt** is queued instead of failing with
    `agent_session_starting` or `agent_session_paused`.
    - **What queues at the move:** a session with no loom ID; one loom
      reports Loading, Paused or Recoverable; a status read that fails
      transiently; a send that never connected. The first two are not
      failures (the `queued` outcome, as for a closing session); the last
      two are reported by rule 5.
    - **What does not:** a send with no clear answer fails with
      `loom_unreachable`, as today. It is never repeated, at the move or
      in the worker.
    - **Each try** reads the session from loom first, as `promptRow` does
      at the move (my call: the stored status can be 30 s old, too stale
      to act on). Then, by status:
      - no loom ID, or Loading: wait.
      - Paused: resume it (loom's `POST /sessions/{id}/resume`), then
        wait. A resume loom refuses (409) or doesn't finish in time (503)
        is not a failure: the next try reads the status again.
      - Recoverable: wait. Loom's integration API resumes only a Paused
        session and has no recover (my call).
      - any other status: send the move's prompt, with the post-output
        note the move would have added, and record the run as the move
        would have (`prompted`, with the output run for a post-output
        action). A send loom refuses with 409 is not a failure either:
        the next try reads again. A 400 fails with `loom_rejected`.
    - If the session ends first (closed, gone), a new one is started, as
      the policy says. If it starts closing, the queued start waits for
      the close, then starts a new one. If that close fails, the session
      is active again and the queued start goes on waiting for it.
    - A status read or a resume that fails transiently is tried again by
      rule 4's backoff.
    - Its give-up time is one hour after the move, fixed at the move. It
      then fails with what it last waited on: `agent_session_starting`,
      `agent_session_paused` or `loom_unreachable`.

11. **`start_session` with `new`, alone**, on an open session fails as
    today, paused or starting included.

12. **[`end_session`, `start_session` `new`] on a starting session.** Today
    the end fails with `agent_session_starting` and the move stops. Instead
    a transition's end records the close on a row that has no loom ID yet,
    and the start queues behind it as for any closing session. The close
    machine already skips a closing row with no loom ID, so the close
    begins once the session has one. If the start under way fails and its
    row is deleted, the queued start has nothing left to wait for and runs.
    The hand Close button is unchanged.

13. **A paused session that is ended (not in this item).** [`end_session`,
    `start_session` `new`] on a paused session already queues. But the
    close skips the final prompt and the wrap-up on a paused session
    (`"no agent for the final prompt"`), then kills it, and loom's kill
    deletes commits never pushed. Resuming it first would fix that for
    every `end_session`, with or without a start. That is a change to the
    close machine, so it is its own item, ADEVT-872.

## What the mover sees

- **The toast**, at the move: rule 5's text for a transient failure.
  Nothing new for a start queued behind a session that isn't ready: like a
  start behind a closing session, it is not a failure.
- **Activity**: the queued line for rule 10 says the prompt is sent once
  the session is ready; rules 5 and 6 add the "keeps trying until" line;
  the final `started`, `prompted` or failed event is today's.
- **The Agent tab**, one line by what the start waits for:

  | Waiting for | Line |
  |---|---|
  | the session to close (today) | A new session starts once this one has closed. |
  | the session to be ready | The move's prompt is sent once this session is ready. |
  | loom, between tries | Loom couldn't be reached. Weaver tries again at 13:42 and keeps trying until 14:05. |
  | loom, to confirm a start | Loom didn't answer when this session was started. Weaver is checking whether it started, until 14:05. |
  | nothing: it failed | The next session couldn't start: (reason). (today) |

  An item with no session at all can now have a pending or failed start
  (its first start never connected). The tab then shows the line above the
  Start button.

## Shape of the change

### Loom client (`api/internal/loom`)

- A new sentinel for *never connected* that still satisfies
  `errors.Is(err, ErrUnreachable)`, so every existing caller is unchanged.
  The client learns it from whether a connection was obtained for the
  request (`net/http/httptrace`'s `GotConn`), not from parsing error text.
  A request that fails after `GotConn` got no clear answer. `Create` and
  `Send` both need the distinction.
- `FindSessions(ctx, workspace, title)`:
  `GET /api/v1/sessions?workspace=&title=` returning
  `[{id, created_at}]` (RFC 3339, sub-second). 404 and 405 map to a new
  "lookup unsupported" error.
- `Resume(ctx, id)`: `POST /sessions/{id}/resume`, with 503 mapped to
  `ErrNotFinished` as `Pause` and `Kill` map it.

### Storage (one migration)

- `agent_session_queued_starts`:
  - `after_session_id` becomes nullable with `ON DELETE SET NULL`. Null
    means nothing to wait for: the start runs when due.
  - `wait_for`: what the start waits on `after_session_id` for: `closed`
    (today's rows) or `ready` (rule 10).
  - `attempts`, `next_attempt_at`, `retry_until` and the last transient
    error key, for rule 4 and the Agent tab.
  - `ListDue` leaves out a row whose `next_attempt_at` is in the future.
- `loom_sessions`: the mark (the queued start's ID, set in the insert;
  it is not a foreign key, since the queued start may be replaced or
  deleted first) and the keys of creates that got no clear answer
  (rule 2). A queued start finds its own session row by the mark, so no
  second statement links the two.
- `failCloseQuery` fails only a queued start that waits for `closed`: one
  waiting for `ready` goes on waiting on the session, which is active
  again.

### Start (`AgentSessionService.Start`)

- A new input, set only by `startForTransition` and the worker: the
  queued start's ID. The move makes that ID before it starts, and uses it
  for the queued start it writes if the start fails. With it, the row is
  inserted marked, and a create with no clear answer keeps the row and
  key and says so in the error. Without it (hand starts,
  `prompt_session`), `undoStart` runs as today.
- The create step becomes callable on an existing row, for rule 2's
  create-again.
- `Sync` leaves a marked row with no loom ID alone; the worker task owns
  it. Its 5 min give-up still applies to unmarked rows.
- Ending a session revokes every key the row remembers.

### Move side (`ApplyTransitionAction`)

- A start that fails transiently upserts the queued start (rule 5) on a
  context the action's deadline does not cut, and returns the keyed error
  `queued_start_retrying` with the give-up time as a parameter.
  `reasonFor` (`transition_trigger.go`) lets that key win over its
  timeout check.
- `reuse_or_new`, for a `start_session` action: rule 10's four cases
  queue a `ready` row. `promptRow` must tell a failed status read from a
  failed send, and a never-connected send from an unclear one.
- `requestTransitionClose` records the close on a row with no loom ID
  (rule 12).
- `Upsert` keeps refusing to replace a row in `starting`.

### Worker (`QueuedStartService`, task `loom.queued_starts`)

One task still, every 15 s, inside `queuedStartBudget`. Per due row:

- waiting for `closed`: today's path, with rule 1's outcomes after the
  start.
- waiting on no session: the same from the checks on; if the row has a
  to-be-confirmed session of its own, rule 2.
- waiting for `ready`: rule 10.
- It also lists marked session rows with no loom ID that are not wanted,
  and looks them up (rule 8).
- The backoff steps and the one-hour limit are fields of
  `QueuedStartDeps`, so tests set them.

### API and web

- `GET …/items/{n}/agent-session`:
  - `queued_start` gains `waiting_for` (`closed`, `ready`, `loom`,
    `confirm`), `reason` (the last transient error key), `next_attempt_at`
    and `retry_until` (UTC). Additive.
  - **A contract change, approved by Aidan (2026-12-12):** when the item
    has no session but has a queued start to show, the route answers 200
    with `"session": null` instead of 404 `agent_session_not_found`. No
    200 carried a null session before, and that state could not occur
    before. Only the web app reads this route (the MCP server does not).
    Every caller of `getAgentSession` (`web/src/api/agentSessions.ts`)
    must take a null session.
- The move's warning and the `transition_action_failed` event carry
  `reason: queued_start_retrying` with `reason_params.until` (UTC, RFC
  3339); the web formats it in the user's timezone.
- New i18n keys in `en.json` and every locale:
  `errors.queued_start_retrying`, the three new Agent tab lines and the
  `ready` Activity line.
- `web/src/utils/agentSession.ts` keeps polling while a start is pending,
  as today; a pending start now lasts up to an hour.

### E2E loom stub (`test/e2e/stubs/loom/server.mjs`)

The lookup, resume, a taken title refused with 409, and switches a test
sets through `/__stub/…`: answer the next creates by dropping the
connection, before or after creating the session.

### Docs

`docs/ARCHITECTURE.md`'s queued-start section. A comment on ADEVT-871:
the 405, the ship-together constraint, and that the lookup's `workspace`
must accept what create accepts.

## Tests

- **Loom client**: a closed port is *never connected*; a server that
  accepts and drops, a 5xx and a timeout are *no clear answer*; the lookup
  decodes, and maps 404 and 405 to unsupported.
- **Service**, with in-package mocks:
  - a start that never connected is queued at the move and started by a
    later run;
  - one with no clear answer keeps its marked row and key; found is
    adopted with no second create; not found is created again on the same
    row; 409 then found adopts the earlier attempt's; two unclear creates
    keep both keys until the session ends;
  - the backoff steps, the fixed give-up time, the fail-then-discard
    order, and the events recorded (the retrying event once);
  - an older loom fails and discards;
  - cancel, replace, item moved, inactive mover and a failed check
    between tries; a row nobody wants is adopted when found, never
    created again, and discarded at its hour;
  - a stale `starting` row, each of rule 7's four cases;
  - `reuse_or_new` on a session with no loom ID, Loading, Paused and
    Recoverable; a refused resume and a refused send; the prompt sent
    exactly once; an unclear send failing at the move and in the worker;
    the session ending first; the limit;
  - [end, start `new`] on a starting session, with the start under way
    succeeding and failing;
  - `queued_start_retrying` winning over the timeout reason;
  - a hand start and a `prompt_session` still undo and fail as today.
- **Repository**: the changed queries against Postgres
  (`scripts/pg-scratch.sh`, `TestDB_*`).
- **Handler**: the GET in each new state, the null session included; a
  status move whose start fails transiently returns rule 5's warning.
- **Web**: the Agent tab line per `waiting_for`; the null-session state;
  the Activity and toast texts.
- **E2E**, the done-when cases at the UI:
  - the stub drops the create's connection after creating the session:
    the item ends with that one session, adopted;
  - the stub drops creates without creating, then recovers: the session
    starts with no further move;
  - a `reuse_or_new` start on a paused session resumes it and delivers
    the prompt once.

## Left to the builder

- Column, method and error names not fixed above, and the exact SQL.
- How the marked insert and the create-again step split `Start`.
- Whether the Agent tab's null-session state reuses `AgentQueuedStart` or
  a sibling.
- The stub's switch names.
