---
status: draft
date: 2026-12-10
item: ADEVT-43
---

# The cost of agent sessions (ADEVT-43)

## Intent

The owner runs several loom agent sessions at once on a Claude subscription and wants to keep an eye on
the plan limits: the 5-hour and 7-day windows each account is held to. They want to glance at a session
and see what it has used. They asked for no analytics, reports or charts, only the number, shown where
sessions already appear.

Two figures answer that together:

- **How close the account is to its limits.** Its 5-hour and 7-day percentages, which loom already
  probes. Today Weaver shows them only in the Start dialog's account picker.
- **Which session is using the limit up.** Each session's cost, as dollars at API list prices with the
  tokens behind them, and an estimate of the share of each plan window it has used.

On a subscription the dollars are not a bill. They are a measure that weighs tokens the way the plan
does, roughly: a session that uses more Opus tokens costs more dollars and also uses more of the plan.
Every place that shows dollars says so.

## Acceptance criteria (from ADEVT-43, plus the plan share the owner chose)

- A running session shows its current cost, updated as it works (within about a minute).
- A finished session shows its final cost.
- The cost's details (tokens by kind and by model, the plan share, the account, when it was read) show
  on hover.
- A session shows its estimated share of a 5-hour and a 7-day window.
- The Agents pages show each account's current 5-hour and 7-day usage.

## Goals, non-goals, anti-goals

**Goals:** the figures above, live and final, wherever a session appears today: the global and
project Agents pages, the item's agent pane and the item's archived sessions.

**Non-goals:**

- History, trends, totals by item, milestone or model. Measuring the fleet is ADEVT-523, which can
  build on the figures stored here.
- Budgets, alerts or stopping a session that costs too much.
- Costs of sessions that ended before this ships. Loom cannot price a session once it has been killed,
  and Weaver has no price table of its own. They show no cost.
- Costs of loom sessions Weaver did not start. Loom has those figures, but Weaver only shows its own
  sessions.

**Anti-goals** (failures even if the code works):

- **A dollar figure that reads as a bill.** Every dollar figure is labelled as API list prices.
- **Two price tables that drift apart.** Loom already keeps one (`flow/lib/prices.toml`, which its
  `loom flow costs` reads); nothing else prices tokens.
- **A plan share that looks exact.** It is always shown as an estimate (`~`, and "estimated" in the
  hover).
- **A wrong number shown for a failure.** A session loom could not price shows no cost, not `$0.00`. A
  session with some unpriced models shows the priced part and says some models are unpriced.

## Today

- **Loom reports no usage per session.** Its `Session` object (`internal/web/fleet.go`, the record
  `GET /api/v1/sessions/{id}` serves on the integration listener) and its turns route carry no token
  counts. Its only usage figures are per account: `account.Usage` (`account/usage.go`), probed every
  2 minutes (`usageInterval`, `core/usage.go`) and served in `/launch-defaults`' `usage`. The probe runs
  only when an account besides the default is registered (`maybeUsageProbe` skips when
  `HasExtraAccounts()` is false).
- **Loom can already price a session's transcripts, offline.** `flow/lib/agent_costs.py session` adds up
  the usage in a Claude Code session's transcripts (the main conversation and every subagent), counting
  each message ID once at its largest values, and prices it with `prices.toml`: input, 5-minute and
  1-hour cache writes, cache reads and output, per model, with Haiku's long-prompt tier and the `us_only`
  multiplier. It runs from the CLI (`loom flow costs session`) and for the flow board, not on a timer.
  Each assistant message in a transcript records its usage, its model and a timestamp. Loom's
  `session/transcript` package already indexes a session's transcripts for the chats route.
- **Weaver reads loom's session every 30 seconds** (`AgentSessionService.Sync`, the worker's
  `loom.sync`), and the close machine reads it on each run (`closeRun.st`) up to the kill
  (`closeKilling`). `loom.Client.Session` (`api/internal/loom/client.go`) decodes only status, group,
  verdict, wait reason, `since` and the live job count into `loom.SessionState`. Weaver stores those
  on `loom_sessions` (`model.LoomSession`), but not the session's `account`, which loom does send.
- **Weaver shows account usage once,** in the Start dialog's account picker (`agentAccountLabel`,
  `web/src/utils/agentSession.ts`), from `GET …/agent-session/launch-options` relaying loom's
  `/launch-defaults`.
- **Where sessions appear:** `GlobalAgentsPage` and `ProjectAgentsPage` (`web/src/pages/`), whose
  tables list active sessions; the item's agent pane (`AgentSessionPane`, `AgentItemHeader`); the
  item's archived sessions (`AgentArchives`). The pages poll (`useAgentSession.ts`).

## Approaches

The owner picked **A and B together**.

- **A. Loom prices each session, Weaver shows it.** Loom adds a usage block to its `Session` object:
  dollars at API list prices and tokens by kind and model, from the session's transcripts and loom's
  one price table. Weaver's sync stores it, and the close keeps the last reading. *Trade-off:* a loom
  change and release come first, but there is one price table and the figure is live.
- **B. Loom also estimates each session's share of the plan windows.** Loom splits each account's rise
  in its 5-hour and 7-day percentages across the account's sessions, by what each one spent. *Trade-off:*
  it speaks in the limit's own units, but it is an estimate. Anything else on the account (claude.ai,
  another machine, loom's own model calls) is charged to whichever sessions were running.
- **C. Weaver reads the transcripts itself** (from the archive zip it stores at close, and for running
  sessions by downloading loom's chat zip every few minutes). *Rejected:* it needs a price table in
  Weaver, re-downloads a growing zip per session, and the live figure would trail by minutes.

A variant of A, where loom sends raw token counts and Weaver prices them, was dropped because it means a
second price table.

## Design

The work splits into two halves that meet at one contract: the `usage` block on loom's `Session`
object. Each half is tracked as its own work item and can be built and tested separately. Weaver
treats a missing block as "no figures yet", so it can ship before or after loom.

### The contract: `Session.usage`

Loom's `Session` object (the device API's and the integration listener's, which are one type) gains:

```
usage: SessionUsage | null      // null: not Claude, no transcript yet, or loom could not read one

SessionUsage {
  usd: number                   // the priced part, at API list prices
  unpriced: string[]            // models seen with no price; [] when every model is priced
  tokens: {                     // summed over every model
    input: number
    output: number
    cache_read: number
    cache_write: number         // 5-minute and 1-hour writes together
  }
  by_model: [{ model: string, usd: number | null, input, output, cache_read, cache_write }]
                                // most expensive first; usd null for an unpriced model
  plan: {                       // B's estimate, in percentage points; null when loom has no samples
    five_hour: number | null    // for this session's account
    seven_day: number | null
  } | null
  at: string                    // RFC 3339: when loom last brought the figures up to date
}
```

`Session.account`, already sent, names the account the plan figures belong to.

### Loom half

- **What counts.** All of the session's transcripts: every conversation in its Claude project dir and
  every subagent's, as the chats route indexes them. Each message ID counts once, at its largest values,
  as `agent_costs.py` does. The figure for a session must agree with `loom flow costs session` on the
  same transcripts, so the two never contradict each other. Whether the daemon ports the counting to Go
  or runs the script is the loom builder's call. Either way it has to stay cheap with many long sessions
  running: it reads only what a transcript appended since the last pass, rather than re-reading whole
  files every 30 seconds.
- **One price table.** The daemon prices with `flow/lib/prices.toml`. How it reads the file is the loom
  builder's call.
- **The plan estimate (B).** For each pair of consecutive usage samples of an account:
  - The rise is the later percentage minus the earlier. If the window reset between them (its
    `resets_at` moved forward), the rise is the later percentage, because the new window started from
    zero. A negative rise counts as 0.
  - The rise is split across the loom sessions on that account (`Session.account`), in proportion to
    each one's dollars from assistant messages timestamped inside the interval.
  - If no session spent anything in the interval, the rise is left unassigned.
  - A session's `plan.five_hour` and `plan.seven_day` are the sums of its shares over its whole life.
    They never reset, so they mean the same while it runs and after it ends. Over 100 means it used more
    than one window's worth.
- **Samples have to exist.** The usage probe has to run whenever a Claude session runs, not only when an
  extra account is registered. Loom keeps each account's samples, so an estimate survives a daemon
  restart. Because transcripts carry timestamps, the rise across a gap in the samples can still be split
  by cost inside the gap.
- **Docs.** The route docs in `internal/web/routes.go` and `docs/specs/web-api.md` describe the block,
  including that `usd` is at API list prices.

### Weaver half

- **Read.** `loom.Client.Session` decodes `account` and `usage` into `loom.SessionState`. If the block
  is missing or null, the result says so explicitly: "no figures", not zero.
- **Store.** A migration adds the account and the usage to `loom_sessions`. The column shape is the
  Weaver builder's call: typed totals with `by_model` as `jsonb`, or one `jsonb` block, plus the time
  it was read. `applyState` (sync) and the close machine's read both store it. A read with no block
  keeps the last stored figures, so a loom restart or an older loom never blanks a figure Weaver
  already had. An ended row keeps its last figures for good: that is the final cost. Because the close
  machine reads the session on the run that kills it, the final figure includes the wrap-up turn.
- **API.** `agentSessionResponse` (`api/internal/handler/agent_session.go`), which every session
  listing and the archives embed, gains `account` and `usage` (null when none), in Weaver's own shape:
  `usd`, `unpriced`, `tokens`, `by_model`, `plan`, `at`. The change is additive. `web/src/api/agentSessions.ts`
  gains the matching types.
- **Account usage on the Agents pages.** A Weaver endpoint returns each loom account's current usage
  (`account`, `plan`, `five_hour`, `seven_day`, `at`, and the staleness bound), read from loom's
  `/launch-defaults`. Its `usage` lists every account whatever workspace is named. It is shown only to
  users who may see the account usage in the Start dialog today; the builder confirms that rule from
  `LaunchOptions`. Without loom configured, or with no accounts reported, the bar is hidden.
- **Display.** Shown where sessions already appear:
  - **Agents pages** (global and project): a Cost column, `$11.80 · ~31% 5h` (dollars to the cent,
    the plan share rounded to a whole percent, `<1%` below one, `—` with no figures). Above the table,
    an account bar: `default 5h 42% · 7d 18%`, dimmed with its age when stale, using
    `agentAccountLabel`'s rules for a window that has reset.
  - **The item's agent pane header:** the same cost text beside the status badge.
  - **Archived sessions:** each archived session shows its final cost.
  - **Hover on any cost:** "at API list prices, not a bill"; the plan share for both windows, marked
    estimated; the account; tokens by kind; one line per model with its dollars; any unpriced models;
    and when the figures were read.
- **Live updates.** The pages and the pane already poll. A running session's figures are at most one
  sync (30 s) plus one poll old. No new polling is added.
- **i18n.** Every new string is a key in `web/src/i18n/en.json` and every other locale file.

### Testing

- **Loom:** pricing agrees with `agent_costs.py session` on fixture transcripts (duplicated message
  IDs, subagents, an unpriced model, the long-prompt tier); the estimate on fixture samples (a split
  across two sessions, a window reset between samples, an interval with no spend, a gap); the block on
  the integration listener's session route.
- **Weaver:**
  - Client tests for decoding the block, a missing block and a null block.
  - Service tests: sync stores the figures; a read with no block keeps them; the close stores them on
    the killing run; an ended row keeps them.
  - Handler tests that the listings and archives return `usage` and `account`.
  - Vitest for the cost text and hover lines (rounding, `<1%`, unpriced, `—`).
  - An E2E spec against the loom stub (`test/e2e/stubs/loom/server.mjs`, which gains the block): an
    active session's cost on the Agents page and in the pane, its hover, and the final cost on its
    archive.

## Left to the builders

- Loom: Go port or the Python script; how the daemon reads `prices.toml`; where samples and running
  totals are kept.
- Weaver: the column shape; the account-usage endpoint's path and any caching (loom's usage moves every
  2 minutes); the hover's component and layout, within the content listed above.
