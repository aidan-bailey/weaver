# Agents workspace Jobs view Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Relay loom's job log through Weaver's API and show a session's jobs, and the selected job's log, in a Jobs tab of the Agents workspace's side panel.

**Architecture:** A new relay, `GET …/agent-session/jobs/{job}/log?after=`, passes loom's `JobLog` JSON through unchanged. Like `/diff`, it never ends the row on a loom 404. On the web:
- a pure module (`agentJobs.ts`) words jobs and holds the log-following rules;
- the panel rules (`agentPanel.ts`) gain a third tab that pulls no attention;
- `AgentJobs` (a port of loom's `JobBody.tsx`) draws the list above the log, and follows a running job's log through `useAgentJobLog`.

**Tech Stack:** Go (chi, `httptest`), React 19 + TanStack Query 5 + i18next, Vitest (no DOM), Playwright against the loom stub (`test/e2e/stubs/loom/server.mjs`).

**Spec:** `docs/superpowers/specs/2026-12-13-agents-workspace-jobs-design.md` (approved). Read it with this plan: it carries the why, the anti-goals and the copy.

## Global Constraints

- Edit only under `/tb/Source/Personal/weaver/.loom/worktrees/aidanb/adevt-569-weaver-jobs-view-f_18f0c64ac39cb939`.
- Commit messages start with `[ADEVT-569]`. Never add a `Co-Authored-By` trailer (root `CLAUDE.md`). Stage by path, never `git add -A` or `git add .`.
- **Toolchain.** mise is not installed; run Go, npm and make through `nix develop -c`.
- **Heavy commands go through loom's queue, in the foreground:** `loom job run -d "<what>" --mem <N> -- <cmd>`.

  | Command | Flags |
  |---|---|
  | Go package tests, one Vitest file | `--mem 3` |
  | `make test-web` | `--mem 4` |
  | targeted E2E stack | `--mem 4` |
  | `make test-e2e` | `--lock weaver-e2e --mem 4` |
- If `web/node_modules` is missing, run `loom job run -d "npm ci" --mem 3 --io -- nix develop -c sh -c 'cd web && npm ci'` once before any Vitest run.
- **Error keys:**
  - `agent_job_log_unavailable` (`model.ErrNotFound`, "loom can't serve this session's job logs");
  - `agent_job_log_gone` (`model.ErrConflict`, "loom no longer holds this job's log");
  - each is also `errors.<key>` in every locale file.
- **The log query** is keyed `namespacedKey(['agent-job-log', projectKey, itemNumber, job], namespace)`, never under `projects` or `agentSessionQueryKey`. Its options:
  - `retry: false`, `refetchOnWindowFocus: false`, `refetchOnReconnect: false`, `refetchOnMount: 'always'`;
  - the default `gcTime`;
  - `refetchInterval` 2000 ms while the job is live and the log isn't stopped, else `false`.
- Every request and query key of the panel takes the item's namespace through `paneNamespace` (`web/src/utils/agentDock.ts`).
- Log text, commands, descriptions and loom's free text (`failure`, `cancel_reason`, `waiting`, `agent`) reach the DOM only as React text children: never as raw HTML, never through Markdown.
- **Jobs pull no attention:** no job ever opens the panel, picks or takes its tab, or widens it.
- **Strings:**
  - every UI string goes in `web/src/i18n/en.json`, translated in all ten locale files in `web/src/i18n/`;
  - keys are flat and dotted (`"agentJobs.label": "Jobs"`);
  - plurals use `_one`/`_other` only;
  - a translation that is legitimately the same as English (a format-only `"{{s}}s"`) goes in `SAME_VALUE_ALLOWED` in `web/src/i18n/i18n.test.ts`, with its reason.
- No native `title` attributes (the repo's `Tooltip`); `overflow-y-auto overscroll-contain` on every region that scrolls inside the panel; a component observing a query stays mounted while that query is in error.
- Unit tests only for pure modules (`*.test.ts` beside the source), and a module a test imports stays free of `@/api/client`.
- No new `CLAUDE.md` rule lines.

## Review Focus

1. **An older loom:** `jobs: null` with no `jobs_label` or `jobs_focus`. Expected: a Jobs tab saying "No jobs.", no header Jobs button, no crash. Pinned in Tasks 2 and 3.
2. **Multi-byte output split across reads:** a `✓` appended in one read and more text in the next. Expected: each character drawn once, never garbled, because offsets are loom's byte `end` and never computed from string length. Pinned in Task 5, test 3.
3. **Switching jobs while one is running:** expected that only the shown job's log is read. Picking a finished job stops the running job's poll. Pinned in Task 5, test 4.
4. **A queued job with no `started`:** expected "queued · <waiting>" with no duration, and "No output yet." for its log. Pinned in Task 2.
5. **An out-of-range `job` in the path** (`99999999999999999999`): expected 400, not 500, with loom not called. Pinned in Task 1.

---

### Task 1: The job log relay

**Files:**
- Modify: `api/internal/loom/client.go` (after `Diff`, ~:354)
- Modify: `api/internal/loom/client_test.go` (after `TestDiff`, ~:693)
- Modify: `api/internal/service/agent_session.go` (the `LoomClient` interface ~:111; the error constructors beside `errAgentDiffUnreadable` ~:373; `JobLog` after `Diff` ~:1322)
- Modify: `api/internal/service/agent_session_test.go` (`asFakeLoom` gains `JobLog`, beside `Diff` ~:658)
- Modify: `api/internal/handler/agent_session.go` (`JobLog` after `Diff` ~:469)
- Modify: `api/internal/handler/agent_session_test.go` (`ashLoom` ~:300–350; the tests after `TestAgentSessionHandler_Diff_Loom404LeavesTheSessionLive`)
- Modify: `api/cmd/server/main.go:1126` (the route)
- Modify: `docs/ARCHITECTURE.md` (Loom agent sessions, ~:643–660)

**Interfaces:**
- Produces:
  - `func (c *Client) JobLog(ctx context.Context, id, job int64, after string) (json.RawMessage, error)`;
  - `LoomClient.JobLog` with the same signature;
  - `func (s *AgentSessionService) JobLog(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, job int64, after string) (json.RawMessage, error)`;
  - `func (h *AgentSessionHandler) JobLog(w http.ResponseWriter, r *http.Request)`, at `GET …/agent-session/jobs/{job}/log`.
  - The answer is `{"data": <loom's JobLog>}`. A 404 is `agent_job_log_unavailable`, a 409 is `agent_job_log_gone`, and a bad `job` or `after` is 400 `validation_error`.

- [ ] **Step 1: Write the failing client test `TestJobLog`** in `client_test.go`, using `newStub` and `s.on` as `TestDiff` does:
  - `s.on("GET", "/api/v1/sessions/7/jobs/216/log", 200, `{"text":"ok\n","start":0,"end":3,"cut":false,"reset":false}`)`; `c.JobLog(ctx, 7, 216, "")` returns the body unchanged, and `s.lastQuery` has no `after` key.
  - `c.JobLog(ctx, 7, 216, "3")` sends `after=3` (`s.lastQuery.Get("after") == "3"`) and a bearer of `Bearer secret`.
  - A 409 `{"error":"job 216 is not in the queue"}` is a `*RejectedError` with status 409 and that message.
  - A 400 is a `*RejectedError` with status 400.
  - A 404 is `ErrNotFound`.
  - A 401 is `ErrUnauthorized`.
  - A 504 is `ErrUnreachable`.

- [ ] **Step 2: Write the failing handler tests** in `agent_session_test.go`.
  - `ashLoom` gains the fields `jobLogRaw string`, `jobLogErr error`, `jobLogJob int64`, `jobLogAfter string` and `jobLogCalls int`. Its `JobLog` records the job and `after`, counts the call, and returns the error or the raw body.
  - Give `asFakeLoom` a `JobLog` that returns `nil, nil`.
  - Tests:
    - `TestAgentSessionHandler_JobLog`:
      - before start, `GET ashBase+"/jobs/216/log"` is 404 `agent_session_not_found`;
      - after `e.startAgent(t)` with `jobLogRaw` set, a viewer's `GET ashBase+"/jobs/216/log?after=12&x=1"` is 200, with `data.text` equal to loom's and `jobLogJob == 216`, `jobLogAfter == "12"`;
      - a `GET` with no `after` passes `""`;
      - a user with no project role gets the same status as the turns route gives them.
    - `TestAgentSessionHandler_JobLog_InvalidParams`: each of the paths `/jobs/0/log`, `/jobs/-1/log`, `/jobs/x/log`, `/jobs/99999999999999999999/log`, `/jobs/216/log?after=-1`, `/jobs/216/log?after=x` and `/jobs/216/log?after=` is 400 `validation_error`, with `jobLogCalls == 0`.
    - `TestAgentSessionHandler_JobLog_LoomErrors`: table-driven, as `TestAgentSessionHandler_Diff_LoomErrors` is:
      - `&loom.RejectedError{Status: 409, …}` → 409 `agent_job_log_gone`;
      - `&loom.RejectedError{Status: 400, Message: "bad after"}` → 400 `loom_rejected`, with the body containing `bad after`;
      - `loom.ErrUnreachable` → 503 `loom_unreachable`;
      - `loom.ErrUnauthorized` → the same status and key the turns route gives.
    - `TestAgentSessionHandler_JobLog_Loom404LeavesTheSessionLive`: as `TestAgentSessionHandler_Diff_Loom404LeavesTheSessionLive`, with `jobLogErr = loom.ErrNotFound`. The answer is 404 `agent_job_log_unavailable`, `e.onlyRow(t).EndedAt == nil`, and a following `GET ashBase+"/"` returns the session without `ended_at`.

- [ ] **Step 3: Run them to see them fail**

  Run: `loom job run -d "job log relay (red)" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/loom/... ./internal/handler/... -run "TestJobLog|TestAgentSessionHandler_JobLog" -race'`
  Expected: FAIL to compile (`JobLog` undefined).

- [ ] **Step 4: Implement the relay**
  - **Client:** `GET sessionPath(id, "/jobs/"+strconv.FormatInt(job, 10)+"/log")` through `c.do` on `c.http`. The query is `url.Values{"after": {after}}` when `after != ""`, else nil.
  - **Service:** `JobLog` takes the active row with `agentReadRoles`, then:
    - `loom.ErrNotFound` → `errAgentJobLogUnavailable()`;
    - a `*loom.RejectedError` with `Status == 409` → `errAgentJobLogGone()`;
    - any other error → `loomError(err)`;
    - never `relayError`.
  - The doc comment says why, as `Diff`'s does. Both constructors use `model.NewKeyedError` with the key, sentinel and message in Global Constraints.
  - **Handler:** `job` is parsed with `strconv.ParseInt(chi.URLParam(r, "job"), 10, 64)` and must be `> 0`.
    - `after`, read with `r.URL.Query()`, is either absent or parses with `strconv.ParseInt(…, 10, 64)` to `>= 0`; anything else (an empty `after=` included) is `writeError(w, 400, CodeValidationError, "invalid job")` or `"invalid after"`.
    - The handler passes the parsed `after` on as its decimal string. Errors go through `handleAgentSessionError(w, r, err, "failed to read agent job log")`.
  - **Route:** `r.Get("/jobs/{job}/log", agentSessions.JobLog)` under `/diff`.

- [ ] **Step 5: Run the tests to see them pass**

  Run: `loom job run -d "job log relay" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/loom/... ./internal/service/... ./internal/handler/... -race -cover'`
  Expected: PASS, and each package's coverage no lower than before.

- [ ] **Step 6: Document the relay** in `docs/ARCHITECTURE.md`, Loom agent sessions.
  - Add a bullet after the `/diff` one: `…/agent-session/jobs/{job}/log` (`AgentSessionHandler.JobLog`) relays loom's `GET /sessions/{id}/jobs/{job}/log` (`{text, start, end, cut, reset}`, from `after` or the tail) unchanged. A loom 404 is `agent_job_log_unavailable` and never ends the row; a 409 (the job isn't the session's, or left the queue) is `agent_job_log_gone`.
  - Change "Every relay but the mockup and the diff ends the row at once on a 404" to name the job log too.
  - In the mockup bullet, the side panel has "Changes, Mockup and Jobs tabs".

- [ ] **Step 7: Check the docs lint**

  Run: `loom job run -d "lint-docs" --mem 3 -- nix develop -c make lint-docs`
  Expected: PASS.

- [ ] **Step 8: Commit**

```bash
git add api/internal/loom/client.go api/internal/loom/client_test.go api/internal/service/agent_session.go api/internal/service/agent_session_test.go api/internal/handler/agent_session.go api/internal/handler/agent_session_test.go api/cmd/server/main.go docs/ARCHITECTURE.md
git commit -m "[ADEVT-569] API: relay a session's job log; a loom 404 never ends the row"
```

---

### Task 2: Loom's job types and the pure job helpers

**Files:**
- Modify: `web/src/api/loomTypes.ts` (beside `Session`, ~:63–82)
- Create: `web/src/utils/agentJobs.ts`
- Create: `web/src/utils/agentJobs.test.ts`
- Modify: `web/src/i18n/*.json` (all ten: the job wording keys below)
- Maybe modify: `web/src/i18n/i18n.test.ts` (`SAME_VALUE_ALLOWED`)

**Interfaces:**
- Produces, in `loomTypes.ts`:
  - `type JobState = 'held' | 'queued' | 'running' | 'done' | 'failed' | 'cancelled' | 'lost' | (string & {})`;
  - `interface Exit { code: number; signal?: string }`;
  - `interface Job { id: number; state: JobState; description: string; command: string; agent: string; submitted: string; started: string; ended: string; exit: Exit | null; failure: string; cancel_reason: string; waiting: string; parked: boolean; paused: boolean; pause_reclaimed: boolean; forced: boolean; control: string; control_error: string }`;
  - `interface JobLog { text: string; start: number; end: number; cut: boolean; reset: boolean }`;
  - `Session.jobs: Job[] | null`, plus `jobs_label?: string` and `jobs_focus?: number`.
- Produces, in `agentJobs.ts` (client-free; it may import `getErrorKey` from `@/utils/apiError`, `relativeTime` from `@/utils/relativeTime` and `namespacedKey`):
  - `type Translate = (key: string, params?: Record<string, string | number>) => string`
  - `isLiveJob(job: Pick<Job, 'state'>): boolean`: true for `held`, `queued` and `running`.
  - `jobGlyph(job: Job): string` and `jobTone(job: Job): string` (a Tailwind class string).
  - `elapsed(from: number, to: number, t: Translate): string`
  - `jobEnd(job: Job, t: Translate): string`
  - `stateWord(state: string, t: Translate): string`
  - `jobStateText(job: Job, now: number, t: Translate, language: string): string`: the facts line after `job N · `.
  - `jobLine(job: Job, now: number, t: Translate, language: string): string`: the list's sub-line.
  - `jobTitle(job: Job): { text: string; mono: boolean }`
  - `interface HeldLog { text: string; end: number; cut: boolean }`, `MAX_LOG_CHARS = 524288` and `LOG_POLL_MS = 2000`.
  - `appendLog(held: HeldLog | undefined, page: JobLog, max?: number): HeldLog`
  - `logAfter(held: HeldLog | undefined): string | undefined`
  - `logStopped(error: unknown): boolean`
  - `logInterval(live: boolean, error: unknown): number | false`
  - `drainAgain(before: HeldLog | undefined, after: HeldLog | undefined): boolean`
  - `shownJob(jobs: Job[], pick: number | null, focus: number | undefined, last: number | null): number | null`
  - `FOLLOW_MARGIN = 40` and `atFollowEdge(scrollTop: number, clientHeight: number, scrollHeight: number): boolean`
  - `agentJobLogQueryKey(projectKey: string, itemNumber: number, job: number, namespace?: string): unknown[]`

- [ ] **Step 1: Add the types** to `loomTypes.ts`. Then check that `liveJobCount` (`web/src/utils/agentSession.ts:79`) and its test still typecheck against `Job[]`; fix test fixtures that build `{id, state}` jobs with a `job(…)` helper that fills the rest.

- [ ] **Step 2: Add the wording keys** to `en.json`, then to the other nine locales:

  | Key | English |
  |---|---|
  | `agentJobs.state.held` … `agentJobs.state.lost` | `held`, `queued`, `running`, `done`, `failed`, `cancelled`, `lost` |
  | `agentJobs.paused` | `paused` |
  | `agentJobs.pausedCpu` | `paused, CPU only` |
  | `agentJobs.forced` | `forced` |
  | `agentJobs.cancelled` | `cancelled: {{reason}}` |
  | `agentJobs.exit` | `exit {{code}}` |
  | `agentJobs.ran` | `ran {{duration}}` |
  | `agentJobs.job` | `job {{id}}` |
  | `agentJobs.elapsed.seconds` | `{{s}}s` |
  | `agentJobs.elapsed.minutes` | `{{m}}m {{s}}s` |
  | `agentJobs.elapsed.hours` | `{{h}}h {{m}}m` |
  | `agentJobs.submittedBy` | `submitted by subagent {{agent}}` |

- [ ] **Step 3: Write the failing tests** in `agentJobs.test.ts`. They port loom's `session/jobs.test.ts` and the facts half of `panels/job/job.test.tsx` at loom `98abe3b7`.
  - Build `t` from `en.json` (`(k, p) => en[k].replace(/{{(\w+)}}/g, (_, n) => String(p?.[n]))`), use `'en'` as the language, and a fixed `NOW = Date.parse('2026-12-13T10:00:00Z')`.
  - Use a `job(over: Partial<Job>)` fixture with loom's empty defaults (`''`, `false`, `exit: null`, `state: 'queued'`). Assertions:
    - **`jobGlyph`:** running `◐`; queued and held `○`; cancelled `⊘`; done with exit 0 `✓`; done with exit 1 or `exit: null` `✗`; failed and lost `✗`; `'mystery'` `?`.
    - **`jobTone`:** `✓` and `✗` get different classes, and `?` the same class as `○`.
    - **`elapsed(from, to, t)`:**
      - 45 000 ms is `45s`; 130 000 ms is `2m 10s`; 3 840 000 ms is `1h 4m`;
      - `elapsed(NaN, NOW, t)` is `''`;
      - a negative span is `0s`.
    - **`jobEnd`:** a `failure` wins as sent; then `cancel_reason: 'superseded'` is `cancelled: superseded`; then `exit: {code: -1, signal: 'SIGKILL'}` is `SIGKILL`; then `exit: {code: 2}` is `exit 2`; then a state of `'mystery'` with no exit is `mystery`.
    - **`jobStateText`:**
      - a running job started 72 s before `NOW` is `running · 1m 12s`;
      - with `paused: true, pause_reclaimed: true, forced: true` it is `running · 1m 12s · paused · forced`;
      - with `paused: true, pause_reclaimed: false` it is `running · 1m 12s · paused, CPU only`.
    - **A queued job** with `waiting: 'waiting for 4 GB'` and `started: ''` is `queued · waiting for 4 GB` (Review Focus 4).
    - **A done job:** with exit 0, started 3 m and ended 1 m before `NOW`, it is `exit 0 · ran 2m 0s · 1 minute ago`. With no `started` the "ran" part is left out.
    - **`jobLine`:**
      - a running job is `job 7 · 1m 12s`;
      - a queued one is `job 7 · queued · waiting for 4 GB`;
      - a finished one is `job 7 · exit 1 · 1 minute ago`;
      - an unknown state reads its raw word.
    - **`jobTitle`:** the description when set (`mono: false`), else the command (`mono: true`).
    - **`appendLog`:**
      - with no held log a page becomes `{text, end, cut}`;
      - a page appends to the held text, taking the page's `end` and keeping the held `cut`;
      - a page with `reset` replaces the held log, taking the page's `cut`;
      - with `max = 12`, appending `"aaaa\nbbbb\n"` to `"cccc\ndddd\n"` keeps `"aaaa\nbbbb\n"` and sets `cut: true`, trimmed at the first line break at or after `length − max` (loom's rule: with `max = 10` the same input keeps only `"bbbb\n"`);
      - a text past `max` with no line break is cut at `max` characters from the end.
    - **`logAfter`:** `undefined` with no held log; `'1234'` for `end: 1234`.
    - **`logStopped`:**
      - true for axios-shaped errors whose `response.data.error.error_key` is `agent_job_log_gone` or `agent_job_log_unavailable`;
      - false for `loom_unreachable`, a plain `Error` and `null`.
    - **`logInterval`:** `2000` while live with no error or a `loom_unreachable` error; `false` when not live; `false` when live but stopped.
    - **`drainAgain`:**
      - true when `after.end` differs from `before.end`, or when `before` is undefined and `after` defined;
      - false when the ends match, or when `after` is undefined.
    - **`shownJob`,** for jobs `[running 9, queued 8, done 5]` in that order:
      - a listed pick of 5 → 5;
      - an unlisted pick → the focus 9;
      - pick null with focus 9 → 9;
      - focus 0 and last 5 → 5;
      - focus 0, last null → 9 (the first);
      - focus `undefined` (an older loom) and last null → 9;
      - an unlisted focus → last, or the first;
      - no jobs → null.
    - **`atFollowEdge`:** `(900, 50, 1000)` is false, `(0, 960, 1000)` is true, `(0, 959, 1000)` is false, and `(0, 1000, 1000)` is true.
    - **`agentJobLogQueryKey('P', 3, 216)`** doesn't start with `agentSessionQueryKey('P', 3)`'s first element, and its first element is `'agent-job-log'`. With a namespace it matches `namespacedKey`'s widening.

- [ ] **Step 4: Run them to see them fail**

  Run: `loom job run -d "agentJobs vitest (red)" --mem 3 -- nix develop -c sh -c 'cd web && npx vitest run src/utils/agentJobs.test.ts'`
  Expected: FAIL (module not found).

- [ ] **Step 5: Implement `agentJobs.ts`**
  - Port loom's `session/jobs.ts` and `JobBody.tsx`'s `stateText`, with each English word replaced by its key through `t`. Join parts with `' · '`, leaving out empty ones (loom's `joinParts`).
  - "How long ago" is `relativeTime(job.ended, now, language)`.
  - **Tones:** `◐` `text-indigo-600 dark:text-indigo-400`, `✓` `text-green-600 dark:text-green-400`, `✗` `text-red-600 dark:text-red-400`, and the rest `text-gray-500 dark:text-gray-400`.
  - `appendLog` follows loom's `appendLog` in `api/reads.ts`.
  - `logStopped` reads `getErrorKey(error)`.
  - Open the file with `// Ported in part from loom internal/web/ui/src/session/jobs.ts and panels/job/JobBody.tsx @ 98abe3b7.`

- [ ] **Step 6: Run the tests and the i18n suite**

  Run: `loom job run -d "agentJobs + i18n vitest" --mem 3 -- nix develop -c sh -c 'cd web && npx vitest run src/utils/agentJobs.test.ts src/utils/agentSession.test.ts src/i18n/i18n.test.ts'`
  Expected: PASS. An "untranslated" failure on a format-only key (`agentJobs.elapsed.*` in a locale that writes it as English does) is fixed by adding that key to `SAME_VALUE_ALLOWED` with its reason, never by mangling the translation.

- [ ] **Step 7: Commit**

```bash
git add web/src/api/loomTypes.ts web/src/utils/agentJobs.ts web/src/utils/agentJobs.test.ts web/src/i18n/*.json web/src/i18n/i18n.test.ts web/src/utils/agentSession.test.ts
git commit -m "[ADEVT-569] Web: loom's Job type and the pure job wording and log-following helpers"
```

---

### Task 3: The panel's Jobs tab rules and the job selection state

**Files:**
- Modify: `web/src/utils/agentPanel.ts`
- Modify: `web/src/utils/agentPanel.test.ts`
- Modify: `web/src/hooks/useWorkspacePanel.ts`

**Interfaces:**
- Consumes: `Job` (Task 2) and `liveJobCount` (`web/src/utils/agentSession.ts`).
- Produces:
  - `PanelTab = 'mockup' | 'changes' | 'jobs'`.
  - `PanelFacts` gains `jobs: Job[]` (`[]` for none or `null`), `liveJobs: number` and `focus: number | undefined`.
  - `panelTabs(facts)` returns `['mockup', 'changes', 'jobs']` while there is a mockup, else `['changes', 'jobs']`, and `[]` with no `loom`.
  - `jobsButton(facts: PanelFacts): boolean`, true while `facts.jobs.length > 0`.
  - `WorkspacePanel` gains:
    - `jobPick: number | null` and `setJobPick(id: number): void`;
    - `lastJob: number | null` and `setLastJob(id: number): void`;
    - both are kept per item for the page's life, held above the tab body as `changesOpen` is.

- [ ] **Step 1: Write the failing tests** in `agentPanel.test.ts`, extending its fixtures with a `jobs` field:
  - `panelFacts` reads `jobs`, `liveJobs` (two running and one done → 2) and `focus`; an older loom (`jobs: null`, no `jobs_focus`) gives `jobs: []`, `liveJobs: 0` and `focus: undefined`.
  - `panelTabs` gives `['changes', 'jobs']` for a live session without a mockup, `['mockup', 'changes', 'jobs']` with one, and `[]` with no `loom`.
  - `selectedTab(['changes', 'jobs'], null)` is `'changes'` and `selectedTab(['mockup', 'changes', 'jobs'], null)` is `'mockup'`: no pick ever selects Jobs. `selectedTab(…, 'jobs')` is `'jobs'`.
  - `panelOpen(NO_CHOICE, facts)` is false for a session with running jobs, no mockup and zero counts.
  - `mockupAppeared` and `afterMockupAppeared` behave as before when jobs change between views (a job starting is no appearance).
  - `jobsButton` is false for `jobs: []` and for an older loom's `jobs: null`, and true with one finished job.

- [ ] **Step 2: Run them to see them fail**

  Run: `loom job run -d "agentPanel vitest (red)" --mem 3 -- nix develop -c sh -c 'cd web && npx vitest run src/utils/agentPanel.test.ts'`
  Expected: FAIL.

- [ ] **Step 3: Implement the rules and the state**
  - Change `agentPanel.ts` as the Interfaces block says.
  - `useWorkspacePanel` holds `{itemKey, pick, last}` per item in a `Record<string, …>` beside `choices`, so a switch away and back keeps them.
  - `openFrom('jobs')` behaves as for the other tabs.
  - `AgentSidePanel` and `AgentItemHeader` compile unchanged at this point. Until Task 4 the strip draws the `'jobs'` tab under the Changes label with an empty body. That is expected between these two commits, and Task 4 finishes it.

- [ ] **Step 4: Run the tests and the typecheck**

  Run: `loom job run -d "agentPanel vitest + typecheck" --mem 3 -- nix develop -c sh -c 'cd web && npx vitest run src/utils/agentPanel.test.ts && npm run typecheck'`
  Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add web/src/utils/agentPanel.ts web/src/utils/agentPanel.test.ts web/src/hooks/useWorkspacePanel.ts
git commit -m "[ADEVT-569] Web: a Jobs tab in the panel's rules that pulls no attention, and the per-item job selection"
```

---

### Task 4: The Jobs tab

**Files:**
- Modify: `web/src/api/agentSessions.ts` (beside `getAgentDiff`, ~:311)
- Modify: `web/src/hooks/useAgentSession.ts` (beside `useAgentDiff`, ~:265)
- Create: `web/src/components/agent/AgentJobs.tsx`
- Modify: `web/src/components/agent/AgentSidePanel.tsx`
- Modify: `web/src/components/agent/AgentItemHeader.tsx`
- Modify: `web/src/pages/AgentWorkspacePage.tsx`
- Modify: `web/src/i18n/*.json` (all ten)

**Interfaces:**
- Consumes: everything Task 2 and Task 3 produce; `getLocalizedError` (`web/src/utils/apiError.ts`).
- Produces:
  - `getAgentJobLog(projectKey: string, itemNumber: number, job: number, after: string | undefined, namespace?: string): Promise<JobLog>`. It sends `GET ${sessionPath(…)}/jobs/${job}/log`, with `params: { after }` only when `after` is defined.
  - `useAgentJobLog(projectKey: string, itemNumber: number, job: number, live: boolean, namespace?: string): { log: HeldLog | undefined; error: unknown; stopped: boolean; reload(): void }`.
  - `AgentJobs({ item, jobs, focus, pick, last, onPick, onShown }: { item: DockItem; jobs: Job[]; focus: number | undefined; pick: number | null; last: number | null; onPick(id: number): void; onShown(id: number): void })`.

- [ ] **Step 1: Add the request and the hook**
  - The `queryFn` reads the held log with `queryClient.getQueryData<HeldLog>(key)`, asks `logAfter(held)`, and returns `appendLog(held, page)`.
  - `refetchInterval: (q) => logInterval(live, q.state.error)`. The other options are in Global Constraints.
  - **Drain:** an effect watches `live`.
    - When it goes from true to false for the same `job`, and the log isn't stopped, it sets a draining ref and refetches.
    - An effect on the query's `dataUpdatedAt` refetches again while draining and `drainAgain(previous, current)`, and clears draining when it is false.
    - A change of `job` clears draining.
  - `reload()` is `refetch()`. `stopped` is `logStopped(error)`.
  - The doc comment says the key sits outside the session view's, so a send or an answer never re-reads a log.

- [ ] **Step 2: Add the tab's keys** to `en.json`, then to the other nine locales:

  | Key | English |
  |---|---|
  | `agentJobs.label` | `Jobs` |
  | `agentJobs.live_one` / `agentJobs.live_other` | `{{count}} running or waiting` |
  | `agentJobs.reload` | `Reload the log` |
  | `agentJobs.listLabel` | `The session's jobs` |
  | `agentJobs.none` | `No jobs.` |
  | `agentJobs.log.cut` | `Earlier output not shown.` |
  | `agentJobs.log.emptyLive` | `No output yet.` |
  | `agentJobs.log.empty` | `No output.` |
  | `agentJobs.log.gone` | `This job's log is no longer available.` |
  | `agentJobs.loadFailed` | `Couldn't load the log.` |
  | `agentJobs.refreshFailed` | `Couldn't refresh the log: {{reason}}` |
  | `errors.agent_job_log_unavailable` | `Loom can't serve this session's job logs.` |
  | `errors.agent_job_log_gone` | `This job's log is no longer available.` |

- [ ] **Step 3: Write `AgentJobs.tsx`.** Open it with `// Ported from loom internal/web/ui/src/panels/job/JobBody.tsx @ 98abe3b7.`, then follow the spec's "The web: the Jobs tab" section.
  - **No jobs:** `agentJobs.none` in muted text.
  - **Layout:** a flex column filling the tab body.
    - The list sits on top in `<ul aria-label={t('agentJobs.listLabel')}>`, capped at `max-h-[33%]`, with `overflow-y-auto overscroll-contain`.
    - Each row is a `<button aria-current={shown ? 'true' : undefined}>` holding:
      - the glyph (`aria-hidden`, `jobTone`);
      - the title (`jobTitle`, mono when it says so);
      - the `jobLine` sub-line.
    - Clicking a row calls `onPick(id)`.
  - **The shown job** is `shownJob(jobs, pick, focus, last)`. An effect calls `onShown(id)` when it changes.
  - **Facts:** `t('agentJobs.job', {id})` and `jobStateText(…)`, joined with ` · ` beside the glyph. Under them, the command (mono) when there is a description, and `agentJobs.submittedBy` when `agent` is set.
  - **Clock:** `now` is state set from `Date.now()` in an effect. A 1 s `setInterval` runs only while `jobs.some((j) => j.state === 'running')`; otherwise `now` updates when `jobs` changes.
  - **Log body:** keep the component that calls `useAgentJobLog` mounted through errors. It is a child keyed by the job, so a switch starts clean.
    - `stopped` with `agent_job_log_gone`: `agentJobs.log.gone` (muted, not `role="alert"`), the held log kept below it.
    - No log yet with an error: `getLocalizedError(error, t, 'agentJobs.loadFailed')` (`role="alert"`). `agent_job_log_unavailable` resolves through `errors.*`.
    - No log and no error: a `Spinner`.
    - An empty text: `agentJobs.log.emptyLive` while `isLiveJob`, else `agentJobs.log.empty`.
    - Otherwise, an optional `agentJobs.refreshFailed` line (an error that isn't gone), an optional `agentJobs.log.cut` line, then `<pre>` with `whitespace-pre-wrap break-words font-mono text-[11px] leading-[1.45]` inside a `min-h-0 flex-1 overflow-y-auto overscroll-contain` box.
  - **Follow:** a ref on the log box.
    - Its scroll handler stores `atFollowEdge(el.scrollTop, el.clientHeight, el.scrollHeight)`.
    - A layout effect on the log text scrolls to the bottom while that's true. It starts true for each job.

- [ ] **Step 4: Wire the tab in**
  - **`AgentSidePanel`:**
    - The `'jobs'` tab's label is `t('agentJobs.label')`, then, when `facts.liveJobs > 0`, an `aria-hidden` count plus a `sr-only` `t('agentJobs.live', {count})`.
    - The body is `<AgentJobs …>` inside the tabpanel, which for Jobs is a `flex h-full flex-col`, not the Changes scroller.
    - Reload on Jobs refetches `agentJobLogQueryKey(…, shownJob(…), ns)` with `exact: true` when a job shows. Its label is `t('agentJobs.reload')`.
    - New props `jobPick`, `lastJob`, `onJobPick` and `onJobShown` pass through.
  - **`AgentItemHeader`:** `panelButtons` gains `jobs: number` (the live count) and `showJobs: boolean` (`jobsButton(facts)`). The Jobs button, after Changes, shows while `showJobs`. It reads `t('agentJobs.label')` plus the count when above zero, and calls `onOpen('jobs')`.
  - **`AgentWorkspacePage`:** passes the new panel fields to both `AgentSidePanel`s and the header.

- [ ] **Step 5: Run the web gate**

  Run: `loom job run -d "test-web" --mem 4 -- nix develop -c make test-web`
  Expected: PASS (eslint, Vitest including the i18n suite, `tsc -b && vite build`).

- [ ] **Step 6: Commit**

```bash
git add web/src/api/agentSessions.ts web/src/hooks/useAgentSession.ts web/src/components/agent/AgentJobs.tsx web/src/components/agent/AgentSidePanel.tsx web/src/components/agent/AgentItemHeader.tsx web/src/pages/AgentWorkspacePage.tsx web/src/i18n/*.json web/src/i18n/i18n.test.ts
git commit -m "[ADEVT-569] Web: the Jobs tab, the session's jobs above the selected job's followed log"
```

---

### Task 5: The loom stub's jobs and the E2E spec

**Files:**
- Modify: `test/e2e/stubs/loom/server.mjs`:
  - the header comment (~:47);
  - `view` (~:151), where `jobs: null` becomes the session's jobs;
  - a hook beside `stubDiff` (~:189);
  - its dispatch beside the diff hook's (~:426);
  - a route beside `/diff` (~:451).
- Modify: `test/e2e/lib/loom.ts` (beside `clearStubDiff`, ~:160)
- Create: `test/e2e/tests/workitems/agents-workspace-jobs.spec.ts`

**Interfaces:**
- Consumes: the route (Task 1), and the tab's labels and strings (Tasks 2 and 4).
- Produces:
  - `setStubJobs(request, id, { jobs, focus?, logs?, refuse?, missing? }: { jobs: StubJobIn[]; focus?: number; logs?: Record<number, string>; refuse?: number[]; missing?: boolean })`, where `StubJobIn` is `Partial<Job>` with a required `id`;
  - `appendStubJobLog(request, id, job, text)`;
  - `clearStubJobs(request, id)`.

- [ ] **Step 1: Give the stub jobs**
  - **`PUT /__stub/sessions/{id}/jobs`:**
    - fills each job with loom's defaults (`state: 'queued'`, empty strings, `exit: null`, falses, `control: ''`) and replaces the jobs, `focus` (default 0), `refuse` and `missing`;
    - merges `logs` into the per-job log texts, keeping logs it doesn't name.
  - **`POST /__stub/sessions/{id}/jobs/{job}/log`** with `{text}` appends to that job's log.
  - **`DELETE /__stub/sessions/{id}/jobs`** clears it all.
  - **`view`** sends `jobs` (`[]` with none), `jobs_label: ''` and `jobs_focus` from the focus.
  - **`GET /api/v1/sessions/{id}/jobs/{job}/log`** answers by byte offset over `Buffer.from(log, 'utf8')`, with a page of 64 KiB (`STUB_LOG_PAGE = 65536`):
    - 404 when `missing`; 409 `{error: 'job N is not in the queue'}` for a refused or unlisted job;
    - 400 for an `after` that isn't digits;
    - no `after`: the last page, with `start` = max(0, len − page), `cut: start > 0` and `reset: false`;
    - `after` past the length: that tail with `reset: true`;
    - otherwise, from `after` to at most one page further, with `cut: false` and `reset: false`;
    - `end` is the page's end offset, and the text is that byte range decoded as UTF-8.
  - Document the hooks in the header comment, as the diff's are.

- [ ] **Step 2: Add the helpers** to `test/e2e/lib/loom.ts`, in `setStubDiff`'s style.

- [ ] **Step 3: Write the spec** `agents-workspace-jobs.spec.ts`, set up as `agents-workspace-changes.spec.ts` is (`setUpAgentItem`, `startAgentAndWait`, `loomSessionId`, `panelOf`, 1440×900 unless a test says otherwise).
  - Count log reads with `page.on('request')` filtered on `/agent-session/jobs/` paths. Each test that waits out the 5 s poll sets its own timeout.
  1. No jobs: no header Jobs button. The Changes button opens the panel, whose Jobs tab says `No jobs.`
  2. A running job 9 (`description: 'make test-web'`, log `"> vitest run\n"`) and a done job 5 (exit 0, log `"ok\n"`), focus 9, no patch:
     - the panel stays closed after a poll;
     - the header's Jobs button reads `Jobs` with `1`, and opens the panel on Jobs;
     - both rows show, job 9 has `aria-current`, and the log shows `> vitest run`.
  3. Following, with job 9 shown:
     - `appendStubJobLog(…, 9, '✓ agentPanel.test.ts\n')` appears within 5 s with no reload;
     - appending `'✓ done'` in two calls (`'✓ do'`, `'ne\n'`) shows `✓ done` exactly once (Review Focus 2).
     - Then append `'last line\n'` and set job 9 to `done` with exit 0 in the same tick:
       - the facts read `exit 0`;
       - `last line` shows;
       - after one read that brings nothing new, the read count holds still for 6 s.
  4. Picking job 5 shows `ok` and gives it `aria-current`. Afterwards, no read of job 9's log is sent for 5 s (Review Focus 3).
  5. Truncation: a job whose log is 70 000 ASCII bytes ending in `TAIL-MARKER` shows `Earlier output not shown.` and `TAIL-MARKER`.
  6. A refused job (`refuse: [5]`), picked, shows `This job's log is no longer available.` with no `role="alert"` in the tab.
  7. `missing: true` shows `Loom can't serve this session's job logs.` After the next session poll the conversation still shows `FIRST_TURN`, and the rail row is still live.
  8. With a patch set (the panel open on Changes), a job that starts in the stub leaves Changes selected after a poll.
  9. With job 5 (done) shown, `sendAgentReply` and the session refetch after it send no log read.
  10. Pick job 5, switch to a second agent and back: job 5 is still shown.

- [ ] **Step 4: Run the spec and its neighbours** on a stack of its own.
  - Follow `docs/claude/e2e-one-spec-docker.md`, with the project name `weaver-e2e-adevt569` and the auth dir `/tmp/e2e-auth-adevt569`.
  - Run `agents-workspace-jobs.spec.ts`, `agents-workspace-changes.spec.ts` and `agents-workspace-mockup.spec.ts`.
  - Run it as a script through `loom job run -d "jobs e2e" --mem 4 -- sh -c '…'`.
  - Expected: all pass.

- [ ] **Step 5: Run the full suite**

  Run: `loom job run -d "e2e full" --lock weaver-e2e --mem 4 -- nix develop -c make test-e2e`
  Expected: PASS.

- [ ] **Step 6: Commit**

```bash
git add test/e2e/stubs/loom/server.mjs test/e2e/lib/loom.ts test/e2e/tests/workitems/agents-workspace-jobs.spec.ts
git commit -m "[ADEVT-569] E2E: the loom stub's jobs and logs, and the Jobs tab spec"
```
