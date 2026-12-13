---
status: approved
item: ADEVT-569
---

# A Jobs view on the Agents workspace (ADEVT-569)

## Intent

An agent session's build and test jobs (loom's work queue) are visible only in loom's terminal or
phone app. Reviewing an agent's work from Weaver (ADEVT-527) includes seeing whether its builds and
tests ran, how they ended and what they printed.

This relays loom's job log through Weaver's API and adds a Jobs tab to the Agents workspace's side
panel (`/user/agents`), beside the Changes and Mockup tabs (ADEVT-685): the session's jobs, and the
selected job's log, followed while the job runs.

## Goals

- Weaver's API relays a live session's job log, loom's JSON unchanged.
- The side panel has a Jobs tab: the session's jobs in a list above, the selected job's facts and
  log below.
- A running job's log follows: new output appends every 2 s while the tab shows it, and the view
  trails the bottom unless the reader scrolled up.
- A job's log that loom no longer holds says so in words, not as an error.

## Non-goals

- Job controls (start now, park, pause, resume, cancel). Loom's `POST …/jobs/{job}/{action}` is not
  on the integration listener, so the view is read-only.
- Jobs in the dock, on the item page's Agent tab, or as a mark on a rail row.
- The jobs of an ended session.
- An MCP tool for jobs or their logs.
- Loom's `jobs_label` shown as text: it is loom's English (`⚙ job 216 +1`). Weaver words its own.
- A job's usage samples, which loom's session JSON doesn't carry.

## Anti-goals

- **Jobs pulling attention** (the user picked this): a job that starts, ends or fails never opens
  the panel, never switches its tab, and never widens it.
- A live session's row ended because loom answered 404 to the log read (root `CLAUDE.md`).
- A log read on every send, answer or session refetch: the log's key sits outside
  `agentSessionQueryKey` and `projects`.
- A log read while the Jobs tab isn't on screen, or a poll of a job that has ended.
- Log text reaching the DOM as HTML or Markdown. It is one text node.
- A log that grows without bound in the page.

## Constraints

- **Loom already serves the log to Weaver.** `GET /api/v1/sessions/{id}/jobs/{job}/log` is on the
  integration listener (loom `internal/web/routes.go`, `integration: true`, ADEVT-526). No loom
  change is needed.
- **The log's shape** (loom `docs/specs/web-api.md`): `JobLog = {text: string, start: number,
  end: number, cut: boolean, reset: boolean}`, query `after` (a byte offset, as a string). Without
  `after` loom answers the log's tail; with it, the log from that offset. At most 64 KiB a read,
  cleaned of terminal escapes. An `after` past the end answers a fresh tail with `reset`. A
  malformed `job` or `after` is 400; a job that isn't the session's, or that the queue no longer
  holds, is 409.
- **The job list arrives already.** Loom's session JSON carries `jobs: Job[] | null`,
  `jobs_label: string` and `jobs_focus: number`, and Weaver's session read passes it through
  unchanged (`GET …/agent-session`, `view.loom`) on the page's 5 s poll. So a job's state shows up
  to 5 s late; only the log needs a read of its own.
- **The `Job` type** (loom `docs/specs/web-api.md`): `{id: number, state: JobState, description,
  command, agent, submitted, started, ended: string, exit: {code: number, signal?: string} | null,
  failure, cancel_reason, waiting: string, parked, paused, pause_reclaimed, forced: boolean,
  control: string, control_error: string}`. `JobState` is `held`, `queued`, `running`, `done`,
  `failed`, `cancelled` or `lost`; loom only ever adds values, so an unknown state must still draw.
  Times are UTC strings, `""` when unset.
- **The list's order and bounds:** running, then waiting, then at most 10 finished jobs, newest
  first (loom `internal/web/jobs.go`). `jobs_focus` is the lowest running job's ID, 0 when none
  runs (loom `core/job_badges.go`). An older loom may send `jobs: null` and no `jobs_label` or
  `jobs_focus`.
- **The web's `Session` type** (`web/src/api/loomTypes.ts`) types `jobs` as `{id, state}[] | null`
  today; `liveJobCount` (`web/src/utils/agentSession.ts`) reads it for the closing step.
- **A 404 from loom ends the session's row** in `AgentSessionService.relayError`
  (`api/internal/service/agent_session.go`). `Mockup` and `Diff` avoid it; so must this relay.
- **The side panel exists** (`web/src/components/agent/AgentSidePanel.tsx`, its rules in
  `web/src/utils/agentPanel.ts`, its state in `web/src/hooks/useWorkspacePanel.ts`, the header's
  buttons in `AgentItemHeader`). This work adds a tab to it.
- **Loom's app is the model** for the view and the follow logic: `JobBody.tsx`
  (`internal/web/ui/src/panels/job/`), `session/jobs.ts`, and `useJobLog`, `appendLog` and
  `LOG_POLL` in `api/reads.ts`, at loom commit `98abe3b7` (the last to touch them). Its tests
  (`job.test.tsx`, `session/jobs.test.ts`) render with a DOM, which Weaver's Vitest doesn't have.
- `web/CLAUDE.md`'s rules apply: every string in every locale file, no native `title`, requests and
  query keys through `paneNamespace`, pure modules only under Vitest (and free of
  `@/api/client`), `overscroll-contain` on a region that scrolls inside the page, a query's observer
  kept mounted while it is in error, `getLocalizedError` for API errors.

## Approaches

How the log reaches the page:

- **1. Relay loom's JSON unchanged; the web appends pages (picked; my call).** It is how `/turns`,
  `/mockup` and `/diff` work, and how loom's own app follows a log.
- **2. Weaver's API holds the log and serves it whole.** State on the server for a view, and a
  second contract.

How the tab lays out (the user picked 1):

- **1. List above, log below (picked).** A compact list capped at about a third of the tab's
  height, scrolling inside; the selected job's facts and log fill the rest. Every job's state stays
  in sight while one log is read, and a switch is one click.
- **2. Drill-down, as loom's phone app does.** The list, then a job's screen with a back link: the
  log gets the whole panel, but the other jobs are out of sight and a switch is two clicks.
- **3. A fold per job, as the Changes tab's files.** Consistent with Changes, but a running log
  follows inside a small box mid-list and pushes the jobs below it down.

Whether jobs pull attention (the user picked A):

- **A. Never (picked).** The tab's label counts live jobs; a Jobs header button shows while the
  panel is closed.
- **B.** A job that starts while the panel is closed opens it on Jobs.
- **C.** A job that fails switches to the Jobs tab.

## Design

### The relay

- `loom.Client.JobLog(ctx, id, job int64, after string) (json.RawMessage, error)`:
  `GET /sessions/{id}/jobs/{job}/log`, with `after` as a query parameter when it isn't `""`,
  through `do` on the default client. `LoomClient` (`api/internal/service/agent_session.go`) gains
  the method. (A 64 KiB answer can't reach `maxBody`, so no unreadable-body error is needed; the
  builder may check `json.Valid` as `Diff` does.)
- `AgentSessionService.JobLog(ctx, info, projectKey, itemNumber, job int64, after string)`: the
  active row through `s.active(…, agentReadRoles)` (a viewer may read, as with the diff), then the
  client call.
- **It never calls `relayError`.**
  - `loom.ErrNotFound` becomes the keyed error `agent_job_log_unavailable` (`model.ErrNotFound`,
    "loom can't serve this session's job logs"), and the row is left alone. A session that is
    really gone is ended by the session read the page polls.
  - A `*loom.RejectedError` with status 409 becomes `agent_job_log_gone` (`model.ErrConflict`,
    "loom no longer holds this job's log"): the job isn't the session's, or has left the queue.
  - Everything else goes through `loomError`: a 400 is `loom_rejected` with loom's reason, a 504 or
    a failed dial `loom_unreachable`, a 401 `loom_unauthorized`.
- `GET /api/v1/{namespace}/projects/{projectKey}/items/{itemNumber}/agent-session/jobs/{job}/log`
  (`AgentSessionHandler.JobLog`, registered beside `/diff` in `api/cmd/server/main.go`):
  - `job` must be a positive decimal integer and `after`, when present, a non-negative decimal
    integer; otherwise 400 `validation_error`, and loom isn't called. Other query parameters are
    not passed on.
  - `writeData(w, 200, raw)`; errors through `handleAgentSessionError`.
- The log is never logged. The route is an addition; no existing client changes.

### The web: data

- `loomTypes.ts` gains `JobState` (the seven values, plus `string` so an unknown one types),
  `Exit`, `Job` (every field above) and `JobLog`. `Session.jobs` becomes `Job[] | null`, and
  `Session` gains `jobs_label?: string` and `jobs_focus?: number` (optional: an older loom).
  `liveJobCount` keeps working on the wider type.
- `getAgentJobLog(projectKey, itemNumber, job, after, namespace)` in
  `web/src/api/agentSessions.ts`, and `useAgentJobLog` beside `useAgentDiff`:
  - the namespace comes from `paneNamespace`; the key is
    `namespacedKey(['agent-job-log', projectKey, itemNumber, job], namespace)`, outside `projects`
    and outside `agentSessionQueryKey`'s prefix, so a send, an answer or a session refetch never
    re-reads a log;
  - **each read appends.** The query's data is the held log `{text, end, cut}`. A read with a held
    log asks `after` its `end` and appends the page; a read with none asks for the tail. A page
    with `reset` replaces the held log. A held log that passes 512 Ki characters (loom's
    `MAX_LOG_CHARS`) drops its oldest text at a line break and is marked `cut`. A held log is
    always read `after`, never as a tail: a tail page doesn't say it is a reset, so appending it
    would repeat text;
  - while the job is live (`held`, `queued` or `running`) the query reads every 2 s. When the job
    stops being live it drains: it reads again at once while each read brings new text (`end`
    moved), and stops at the first that brings none. A read is at most 64 KiB, so a single last
    read could leave a chatty job's end unread;
  - polling also stops on `agent_job_log_gone` and `agent_job_log_unavailable`. Any other failed
    read keeps the held log and waits for the next tick;
  - no retry, no refetch on focus or reconnect; a mount reads, `after` the held end while the log
    is still cached;
  - the default cache time (5 minutes unobserved); a log dropped from the cache is read again as
    a tail;
  - it runs only while the Jobs tab's body is mounted, and only for the selected job.
- The pure part (the held log's append, reset and trim; when to poll; the key) lives in a
  client-free module under Vitest, with the hook as a thin wrapper.

### The web: the panel

- `PanelTab` gains `'jobs'`. A live session whose view has carried `loom` has the tabs Mockup
  (while it has a mockup), Changes and Jobs, in that order. The Jobs tab is always there for such a
  session, with "No jobs" when it lists none.
- **Jobs pull nothing** (anti-goal): the rules that open the panel by themselves, pick its tab
  with no pick, or take the tab (a mockup appearing) read no job. With no pick the tab stays Mockup
  when there is one, else Changes.
- **The Jobs tab's label** is "Jobs", followed by the count of live jobs (`liveJobCount`) when it is
  above zero.
- **The header's Jobs button** shows when the panel isn't on screen and the session lists at least
  one job, with the same count. From `xl` it opens the panel beside the chat on Jobs; below `xl`,
  widened, as the other buttons do.
- **Reload** in the strip, on the Jobs tab, reads the selected job's log again (after its held
  end), and reads again after `agent_job_log_gone` or `agent_job_log_unavailable`.
- **Which job shows:**
  - a job the user picked in the list, while the list holds it;
  - else `jobs_focus` while it is above zero and listed (the lowest running job);
  - else the job shown last for this item, while the list holds it;
  - else the first listed job;
  - with no jobs, none.

  The pick and the job shown last are kept per item for the page's life, above the tab body (as
  the Changes tab's open files are), so a widen, a tab switch or a hide keeps them. So with no pick
  the view follows the running job, and when it ends, stays on it.

```
from xl, beside the chat
┌ chat ───────────┬ Mockup │ Changes +42 −7 │ Jobs 1        ↻ ⤢ ✕ ┐
│ ADEVT-569 …  ↗  │ ◐ make test-web           running · 1m 12s   │
│ status · Close  │ ✓ cargo check             exit 0 · 3 min ago │
│ conversation …  │ ✗ go test ./internal/…    exit 1 · 9 min ago │
│                 │──────────────────────────────────────────────│
│                 │ ◐ job 216 · running · 1m 12s                 │
│                 │ make test-web                                │
│                 │ ┌──────────────────────────────────────────┐ │
│                 │ │ > vitest run …                            │ │
│ [Reply…]  Send  │ │ ✓ agentPanel.test.ts (41)                 │ │
└─────────────────┴──────────────────────────────────────────────┘
```

### The web: the Jobs tab

A port of loom's `JobBody.tsx` with a list added, opening with a
`// Ported from loom internal/web/ui/src/panels/job/JobBody.tsx @ 98abe3b7.` header as
`AgentConversation.tsx` has. Loom's facts and wording move into a pure module so they can be
tested, and every word goes through `t()`.

- **The list** (`role="listbox"` or a list of buttons with `aria-pressed`/`aria-current`, the
  builder's call), in loom's order, capped at about a third of the tab's height, its own scroll
  container (`overflow-y-auto overscroll-contain`). Each row:
  - the state's glyph (`◐` running, `○` queued or held, `⊘` cancelled, `✓` done with exit 0, `✗`
    done otherwise, failed or lost, `?` an unknown state), coloured as loom's tones (running in the
    accent, `✓` green, `✗` red, the rest muted), `aria-hidden`;
  - the title: the description, else the command in monospace;
  - the sub-line, as loom's `jobLine`: `job N`, then how long it has run (running), its state and
    why it waits (queued, held), or how it ended and how long ago (finished).
- **The facts** of the selected job, as loom's `JobScreen`: `job N · <state text>`, where the state
  text is, joined with ` · ` and leaving out empty parts:
  - running: "running", the time since `started`, "paused" when paused with its memory reclaimed,
    "paused, CPU only" when paused without, "forced" when forced;
  - queued or held: the state word and `waiting` (loom's text, as sent);
  - finished: how it ended (its `failure` as sent; else "cancelled: <cancel_reason>"; else its
    signal; else "exit N"; else the raw state), "ran <duration>" when it has both times, and how
    long ago it ended.

  Then the command in monospace when the job has a description, and "submitted by subagent
  <agent>" when it has one. `parked`, `control` and `control_error` aren't shown (they go with the
  controls).
- **Durations** read as loom's `elapsed` (`45s`, `2m 10s`, `1h 4m`), with the unit words
  translated; "how long ago" through `relativeTime` (`web/src/utils/relativeTime.ts`). Times are
  read from loom's UTC strings and shown relative, so no timezone conversion arises. While the
  list holds a running job, the tab redraws its clock every second (a display tick, no request);
  otherwise it redraws with the page's 5 s session poll.
- **The log,** in a `<pre>` that wraps (`whitespace-pre-wrap break-words`, monospace, small), its
  own scroll container (`overflow-y-auto overscroll-contain`) filling the rest of the tab:
  - it trails the bottom on open and as output arrives, unless the reader is more than 40 px above
    the bottom; back within 40 px, it trails again (loom's rule);
  - "Earlier output not shown." above the text when the held log is `cut`;
  - "No output yet." for an empty log of a live job, "No output." for an ended one;
  - a spinner before the first read lands.
- **Errors** (the component observing the query stays mounted through each):
  - `agent_job_log_gone`: "This job's log is no longer available." in muted text, not as an error,
    the held log kept beneath it if there is one;
  - a failed first read: `getLocalizedError(error, t, 'agentJobs.loadFailed')`;
    `agent_job_log_unavailable` has its own string;
  - a failed later read: the held log stays, with a line above it saying it couldn't be refreshed
    and why.
- **No jobs:** "No jobs" in the body; no list, no log.

### Strings

New keys in every locale file: "Jobs" (the tab and the header button), "No jobs", the seven state
words, "paused", "paused, CPU only", "forced", "cancelled: {{reason}}", "exit {{code}}",
"ran {{duration}}", "job {{id}}", the duration forms, "submitted by subagent {{agent}}", the three
log notices ("Earlier output not shown.", "No output yet.", "No output."), the gone notice, the
couldn't-refresh line, "Reload the log", `agentJobs.loadFailed`,
`errors.agent_job_log_unavailable` and `errors.agent_job_log_gone`.

### Docs

- `docs/ARCHITECTURE.md`, Loom agent sessions: the relay list gains `/jobs/{job}/log` (a 404 is
  `agent_job_log_unavailable` and doesn't end the row; a 409 is `agent_job_log_gone`; the body is
  loom's `JobLog`); the side panel's description names the Jobs tab; the sentence "Every relay but
  the mockup and the diff ends the row at once on a 404" names the job log too.
- No new `CLAUDE.md` rule lines. The root rule against ending a row on a 404 already covers this
  route; the new handler test stands beside the mockup's and the diff's.

## Testing

- **Go, `api/internal/loom`:** `JobLog` sends `GET /api/v1/sessions/{id}/jobs/{job}/log` with the
  bearer, sends `after` when given and no query when not, and returns the body unchanged; 404, 409,
  400, 401 and 5xx map to the package's errors.
- **Go, handler tests** (`api/internal/handler`, chi-wired, the loom client mocked, as the diff's):
  the route answers loom's JSON under `data` and passes `job` and `after` to the client; a viewer
  may read; a non-member may not; no active session is `agent_session_not_found`; a `job` of `0`,
  `-1` or `x`, and an `after` of `-1` or `x`, are 400 with loom not called; a loom 409 is
  `agent_job_log_gone`; a loom 400 is `loom_rejected` with loom's reason; an unreachable loom is
  `loom_unreachable`; and a loom 404 is `agent_job_log_unavailable` with the row not ended
  (`TestAgentSessionHandler_JobLog_Loom404LeavesTheSessionLive`: the next `GET …/agent-session`
  still returns the live session).
- **Vitest,** the pure modules, porting loom's tests where they test logic: the glyph and tone of
  each state, a done job's tone following its exit code, an unknown state neutral; the state text
  of a running job (paused both ways, forced), a waiting one and a finished one (failure, cancel
  reason, signal, exit code, raw state; "ran" only with both times); `elapsed`'s three forms and an
  unparsable start; the held log's append, `reset` replacing, `cut` carried from the held log, and
  the trim at a line break past the cap marking `cut`; a read asking `after` the held end, and
  the tail with none; when to read again (every 2 s while live; at once after the job ends while
  a read brings new text, and no more after one that brings none; never after gone or
  unavailable); which
  job shows (a pick, a pick the list dropped, the focus, the focus at 0 after the shown job ended,
  the first, none); the log key outside `agentSessionQueryKey`'s prefix; and the panel's rules:
  three tabs, no pick never choosing Jobs, a job never opening the panel, and the header's Jobs
  button only while a job is listed.
- **E2E.** The loom stub (`test/e2e/stubs/loom/server.mjs`) gains per-session jobs and logs, set
  through a `/__stub/sessions/{id}/jobs` hook (PUT sets the jobs, filling loom's defaults for the
  fields a test leaves out, and optionally the focus, each job's log text and a job to refuse with
  409; DELETE clears; a second hook appends to a job's log), with helpers in
  `test/e2e/lib/loom.ts`. The session object sends `jobs` (`[]` with none), `jobs_label` and
  `jobs_focus`. `GET …/jobs/{job}/log` answers by byte offset as loom does: the tail without
  `after`, the text past `after` with it, a fresh tail with `reset` for an `after` past the end,
  409 for a refused or unknown job. The stub can also answer 404 there, for an older loom. A new
  `test/e2e/tests/workitems/agents-workspace-jobs.spec.ts`, each test that waits out the 5 s poll
  setting its own timeout:
  1. At 1440px, a live session with no jobs has no Jobs header button; opened from the Changes
     button, the panel has a Jobs tab that says there are no jobs.
  2. With a running job and a finished one, and no changes, the panel doesn't open by itself; the
     header's Jobs button shows the live count and opens the panel on Jobs; both jobs are listed,
     the running one is selected, and its log shows.
  3. Output appended in the stub appears without a reload; when the stub ends the job, its facts
     say how it ended, output the stub appended just before the end shows, and once a read brings
     nothing new no more log reads are sent.
  4. Picking the finished job shows its log; a log longer than the stub's page shows "Earlier
     output not shown."
  5. A job the stub refuses shows "This job's log is no longer available." and no error styling.
  6. A stub 404 on the log shows the unavailable string, and the session stays live (the
     conversation still shows after the next poll).
  7. With Changes showing and a patch, a job that starts doesn't switch the tab.
  8. A reply to the session, with an ended job's log showing, sends no log read.
  9. A picked job stays picked after switching to another agent and back.
- The Changes and mockup specs keep every assertion; their locators follow any new markup.
- **By hand,** against the real loom: a session running `make test-web` through `loom job`, with
  its log followed to the end on the workspace page.

## Calls I made (for the user to check)

1. The relay passes loom's JSON through; the web appends pages, as loom's app does.
2. Jobs show on the Agents workspace only: not the dock, the item's Agent tab or the rail.
3. Live sessions only; a viewer of the project can read job logs, as they can the diff.
4. The Jobs tab is always there for a live session ("No jobs"); the header's Jobs button shows
   only while the session lists a job, so it never leads to an empty tab.
5. With no pick the view follows the running job loom's badge names, and when that job ends,
   stays on it rather than jumping to another.
6. The log polls every 2 s only while its job is live, the Jobs tab shows it, and loom hasn't said
   it is gone or unavailable. When the job ends it keeps reading until a read brings nothing new,
   so a chatty job's last output isn't cut off at loom's 64 KiB page.
7. A 409 ("no longer available") keeps whatever log was already held beneath the notice; loom's
   app drops it.
8. A loom 404 on the log never ends the session's row; it shows as "unavailable" and stops polling.
9. Weaver words the job lines itself in every locale; loom's free text (`failure`,
   `cancel_reason`, `waiting`, the command) shows as sent, and `jobs_label` isn't shown.
10. The page keeps at most 512 Ki characters of a log, dropping the oldest at a line break and
    saying earlier output isn't shown.
11. Loom's DOM tests port as tests of pure modules; what's drawn is covered by E2E.
12. No new `CLAUDE.md` rule lines.
13. Logs stay in the page's cache for the default 5 minutes after the tab stops showing them, not
    loom's keep-the-last-5 rule; a dropped log is read again from its tail.
14. A running job's clock ticks every second (a redraw, no request), so "running · 1m 12s" never
    freezes on a quiet session.

## Left to the builder

- Component, hook, module and string-key names beyond those above, and whether the job helpers
  extend `agentSession.ts` or live in a new module.
- The list's exact ARIA pattern, given rows are selectable but carry no controls.
- How the hook meets "one read in flight, appended once"; loom's `requestLog`/`again` is a model.
- How the follow rule measures the log's scroll container (loom's `useScrollPane` is a model;
  `AgentConversation`'s `measure` is Weaver's).
- The stub hook's shape.
- Styling, icons, the colours for the tones in both themes, and the copy in each locale.
