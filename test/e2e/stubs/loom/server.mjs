// A minimal stand-in for loom's integration API in the E2E stack (spec
// docs/superpowers/specs/2026-11-30-loom-integration-design.md, section 1).
// Dependency-free on purpose. It checks the bearer token the way loom does and
// answers like loom:
//   - two workspaces, "weaver-e2e" and "weaver-e2e-legacy" (whose launch defaults
//     answer 404, as a loom older than launch-defaults on the integration
//     listener does);
//   - a created session waits on one question (needs_you) until it is
//     answered, then it is your_turn; every reply adds a turn and leaves the
//     session Ready with a fresh `since` (as loom does when a turn ends); a
//     reply of exactly "[e2e] finish" finishes the session (your_turn, verdict
//     done); a reply of exactly "[e2e] busy" leaves it Running (working), as
//     an agent mid-turn, and it stays so; a reply never clears an open ask, so
//     a session finished before its question was answered still holds it (an
//     Inbox entry and the dock's pin then show the ask, not Approve);
//   - an unknown session is 404, a closed ask 409, a taken title 409;
//   - sends (ADEVT-610): POST /sessions/{id}/send takes a `mode` of none, '', `when_finished` or `next_step` (400
//     for any other; `now` is 409 `now is not available yet`, as loom answers), records {text, mode} and answers
//     {id, notices} with an `id` of 16 hex digits. While the state hook's `hold` is set, a text that doesn't start with
//     "[e2e]" becomes no turn: it joins the session's `undelivered` list as {id, text, mode (none is `when_finished`),
//     queued, held (all but `next_step`)} until the deliver hook takes it. A session reports `undelivered` (null when
//     empty). With the hook's `legacy` set it is a loom without send modes: no `undelivered` key, and the send takes
//     any mode and answers no `id`;
//   - slash commands (ADEVT-625): GET /sessions/{id}/commands answers {commands, at} by loom's own rules: a command is
//     {name, description, source, plugin, args, runnable, refusal}, and `at` is when the list last changed. By default
//     they are `compact`, `clear`, `model` (whose args are required), `review` from a plugin and `help`, a built-in that
//     loom doesn't run. A session that is paused or busy, an empty list and the commands hook's `refuse` are 409, and a
//     `legacy` session is 404, as a loom without the route. A sent text whose first word is `/name` runs that command and
//     is refused (409) as loom refuses it: with a mode other than none or `when_finished`, for a name the list lacks
//     (compact, clear and model run all the same), for a built-in loom doesn't run, for arguments the command takes none
//     of, and for a `/model` without any. `undelivered` never lists it. Its turn has `command: true`, and comes at once
//     or, while a turn runs (Running, or `hold`) or asks something (an open ask, or Prompting), when that turn is over:
//     by an interrupt, by the ask's answer (after its turn), by the state hook, or by a send that leaves the session
//     Ready with no ask open. A new session has its ask open, so a command waits there. A `/clear` starts no new
//     conversation here;
//   - the agent answers a message with its words, "Noted: <words>", without the blocks Weaver puts behind them;
//   - stop and cancel (ADEVT-617): POST /sessions/{id}/interrupt answers {interrupted: false, notices} unless the session
//     is Running; else it cuts the turn (`interrupted_at`, which the session then reports), every undelivered message
//     becomes a turn, in order, and the session is Ready. While an ask is open it is 409 `an ask is open`, and the state
//     hook's `interrupt_refuse` makes it 409 with that text. POST /sessions/{id}/messages/{msg}/cancel drops a held
//     message, else 409 `that message was already handed to Claude`. A `legacy` session answers 404 to both, as a loom without the routes;
//   - closing: POST /pause sets the session Paused at once, GET /chats lists
//     one conversation and one subagent, GET /turns?of=<conversation> pages
//     the transcript (two pages; ?agent=agent-1 is the subagent's one turn),
//     GET /chats/archive is a small zip, and POST /kill deletes the session.
//   - launch defaults: GET /launch-defaults?workspace=<name> offers the accounts
//     `default` (the workspace default) and `work` with their plan usage, `work`'s
//     sample an hour old and so stale, and loom's own model and effort lists with
//     `sonnet` and `high` as the workspace's settings and loom's seven permission modes
//     (the workspace's own setting is none); an unknown workspace is 400, and a create naming
//     an account, model, effort or permission mode outside them is 400, as loom answers each;
//   - memory sync: PUT /api/v1/weaver stores Weaver's origin and the Loom Agent
//     key as loom does (204), refusing a key without the wvk_ prefix or a URL
//     that is not an http(s) origin with a 400 quoting neither;
//   - lookup and resume (ADEVT-867): GET /api/v1/sessions?workspace=&title= lists the live sessions of the
//     workspace with exactly that title as [{id, created_at}] (created_at RFC 3339 with milliseconds; 400 without
//     both parameters), and POST /api/v1/sessions/{id}/resume makes a paused session Ready (409 `the session is
//     not paused (<status>)` otherwise).
//   - workspaces on Weaver (ADEVT-1406; the contract is section 3 of
//     docs/superpowers/specs/2026-12-16-loom-clones-from-weaver-design.md): GET /api/v1/workspaces gives each workspace
//     an `origin` {kind, repository_id}, the two fixed ones {other, ""} except that the legacy one has no `origin` at
//     all, as a loom older than this. PUT /api/v1/weaver/repositories/{repo}/workspace (body {retry}) is 400 for a
//     {repo} that is not a UUID and 409 `loom has no Weaver connection` before PUT /api/v1/weaver has run; else a
//     repository with a workspace whose origin is its own answers `ready`, and otherwise the first call answers
//     `cloning` and the next `ready` with a new workspace `e2e-<first 8 of the ID>` (origin {weaver, repo}) added to the
//     list. A repository scripted to fail answers `failed` with its text, as loom does for a failed clone, until a call
//     carries `retry: true`, which starts the clone again; a scripted refusal is 409 with its text. PUT
//     /api/v1/weaver/repositories/{repo}/origin (body {workspace, target}) is 409 `no workspace named <name>` for an
//     unknown workspace, 409 with the scripted `moveRefuse`, else it sets the workspace's origin (`weaver` with the
//     repository's ID, or `other`) and answers {origin, warning: ""}. Neither route answers 404: Weaver reads that as a
//     loom older than the routes.
// POST /__stub/workspaces (no auth) with {name, origin} adds a workspace (`origin` is a kind such as "other", or
// {kind, repository_id}); POST /__stub/setups with {repository_id, fail?, refuse?, moveRefuse?, moveUnconfirmed?} scripts one
// repository's answers (replacing any script before it; `moveUnconfirmed: true` makes the origin route make the move and then
// answer 503, as loom does when its call runs out of time while it carries on); GET /__stub/workspace-calls lists the calls both routes received, in order, as
// [{route: "workspace"|"origin", repository_id, body}].
// GET /__stub/sessions (no auth) returns what Weaver sent, for assertions; it
// still lists a killed session, flagged killed, and reports paused, the git branch the session reports, every send it
// received as `sends`, the list it holds as `undelivered`, how many turns it cut as `interrupts` and `interrupted_at`.
// PUT /__stub/create-faults (no auth) with {drop_before, drop_after, title_prefix?} makes creates fail as a dropped
// connection does: the next `drop_before` creates destroy the socket without creating, and the `drop_after` after
// those create the session, then destroy the socket without answering. Only a create whose title starts with
// `title_prefix` (default: every title) uses a fault, so a spec's fault cannot be spent by another spec's start.
// The body replaces the faults of its prefix: zero counts clear them.
// PUT /__stub/branches (no auth) with {title_prefix, branch} gives the sessions created from now on whose title starts
// with `title_prefix` that git branch, in place of `agent/<id>`; `branch: ''` clears the prefix's. Set apart by prefix, as
// the create faults are, so a spec's branch reaches only its own session. The longest matching prefix wins. A create that
// sends a `branch` (a start that continues an item's branch, ADEVT-752) makes the session report that branch, ahead of
// the prefix's and `agent/<id>`, and the create is recorded with it in `created.branch`.
// GET /__stub/weaver (no auth) returns the last connection Weaver gave
// ({url, api_key} or nulls) and how many PUTs it accepted.
// PUT /__stub/sessions/{id}/mockup (no auth) with {screen, html, refuse?} sets the session's brainstorm
// companion screen, changed now; DELETE clears it. The session then reports mockup {screen, changed, fresh:
// true} (null with none), and GET /api/v1/sessions/{id}/mockup/page answers {screen, changed, html}, or 409 with
// `refuse` as its reason, or 409 with loom's own text when no companion runs.
// PUT /__stub/sessions/{id}/flows (no auth) with {flows: [{plan, spec?, title?, stage?, unreadable?, docs?: {spec?, plan?}}]}
// sets the session's flows, each stamped `updated` now (so a second PUT is a change the worker re-copies); DELETE clears
// them. The session then reports flows as loom's summaries (`plan`; `spec` and `title` default ""; `stage` defaults to
// "design" when `plan` equals `spec`, else "draft"; `unreadable` defaults ""; the other fields blank, zero, null or false),
// null with none. `docs.spec` and `docs.plan` are {blocks, cut?}: GET /api/v1/sessions/{id}/flow/doc?plan=&doc=spec|plan
// answers {path, blocks, cut} (path is the flow's spec for doc=spec, its plan for doc=plan), 400 for a missing `plan` or
// `doc`, 409 `no flow <plan> in the session's worktree` for an unknown plan, and 409 `the flow <plan> has no <doc>` when
// the flow's docs lack it.
// PUT /__stub/sessions/{id}/diff (no auth) with {base?, files?, refuse?} sets the session's worktree patch (base
// defaults to STUB_BASE, files to none); DELETE clears it. The session then reports diff {added, removed}, summed
// over the files (zeros with none), and GET /api/v1/sessions/{id}/diff answers {base, files}, or 409 with `refuse`
// as its error. With nothing stored it answers {base: STUB_BASE, files: []}. A `head` in the hook's body (a string) is the
// commit the patch was read at: the diff then answers {base, head, files}, and without one it carries no `head`, as a loom
// that does not report it. An `uncommitted` list in the hook's body (loom's file objects) makes the session a loom with
// the uncommitted-only mode (ADEVT-1162): the diff then reads its `against` parameter, answering `files` with
// against: 'base' for none or `base`, `uncommitted` with against: 'head' for `head`, and 400 `against must be base or
// head` for anything else. Without the list the stub ignores the parameter and sends no `against`, as an older loom.
// PUT /__stub/sessions/{id}/land (no auth) with {refuse?, base?, delay_ms?, notices?} sets how the session's land answers;
// GET on the same path answers {calls: [{head}]}, every land the session received in order (`head` is null for a body
// with none; a land refused for its body is not recorded). POST /api/v1/sessions/{id}/land is loom's land: a body with a
// `head` while the diff has none is 400 (`invalid body: unknown field "head"`, as a loom that predates it answers); then
// the call is recorded, `delay_ms` passes, and a stored `refuse` is 409 with it as the error, a diff whose `uncommitted`
// list has files is 409 `land <title>: the worktree has <n> uncommitted files: commit them first` (loom refuses a land
// over a dirty worktree), a `head` unlike the diff's is 409 `land <title>: the branch moved since it was reviewed`, else
// 200 {base (default "main"), head (the diff's, else STUB_HEAD), already (true from the second success on), notices
// (stored, else null)}.
// PUT /__stub/sessions/{id}/push (no auth) with {refuse?, status?, delay_ms?, notices?} sets how the session's push answers;
// GET on the same path answers {calls: n}, how many pushes the session received. POST /api/v1/sessions/{id}/push is loom's
// push: the call is counted, `delay_ms` passes, and a stored `status` answers that status with `the push is still running`
// (as loom's 503 does when its token wait runs out), else a stored `refuse` is 409 with it as the error, else 200 {notices
// (stored, else null)}; a 200 while the session's diff carries a `head` moves that head to STUB_PUSHED_HEAD, as loom's
// commit of a dirty worktree moves the branch before it pushes. A `state` in the hook's body ({auto?, head?, at?, error?,
// error_at?}; auto defaults to true, the rest to '') makes the session a loom with push-on-commit (ADEVT-1161): the
// session then reports it as `push`, and its push is "push now", which never commits: a stored `refuse` also becomes
// the state's error (with error_at now) before the 409, and a 200 sets the state's head to the branch's (the branch
// facts' head, else the diff's, else STUB_HEAD) and its at to now, clears the error, moves no head, and answers {branch,
// head, notices}. `status` answers as before and changes nothing. Without a `state` the session reports no `push`.
// PUT /__stub/sessions/{id}/branch (no auth) with {head?, ahead?, parity_known?, pr?, push?} sets the branch facts the
// session reports (ADEVT-688): `head` (default ''), `ahead` (default 0), `parity_known` (default true; always false while
// the session is Paused, as loom cannot count a paused session's branch) and `pr` ({number, state, checks, url?}, default
// null); a `push` (any of loom's {auto, head, at, error, error_at}, ADEVT-1168; each defaults to false or '') is the
// same push state the push hook's `state` sets, so the session then reports it. DELETE clears them all. A 200 land then
// sets `ahead` to 0, and a 200 push without a push state moves a `head` that is set to STUB_PUSHED_HEAD. A field of the
// wrong type, or one the hook doesn't know, answers 400 and changes nothing. Without the hook a session reports head
// '', ahead 0, parity_known true (false while Paused), pr null and no push block, as a loom older than push-on-commit.
// PUT /__stub/sessions/{id}/jobs (no auth) with {jobs, focus?, logs?, refuse?, missing?} sets the session's loom jobs:
// each job is filled with loom's defaults for the fields it leaves out (state queued, empty strings, exit null, falses,
// control ''), `focus` (default 0) is the session's jobs_focus, `logs` maps a job id to its log text (merged into the
// logs held, so a log the body does not name stays), `refuse` lists job ids whose log loom answers 409 for, and
// `missing` makes the log route answer 404, as a loom older than it does. DELETE clears the jobs and every log.
// POST /__stub/sessions/{id}/jobs/{job}/log (no auth) with {text} appends text to that job's log.
// The session then reports jobs ([] with none), jobs_label '' and jobs_focus, and GET
// /api/v1/sessions/{id}/jobs/{job}/log?after= answers by byte offset over the log's UTF-8 bytes, a page of 64 KiB at
// most: no `after` is the last page (cut when earlier bytes are left out), an `after` past the end is the last page with
// reset, else the bytes from `after`. 409 `job N is not in the queue` for a refused or unlisted job, 400 for an `after`
// that is not digits.
// GET /api/v1/integration/stream (bearer) is loom's integration stream (text/event-stream, frames `event:`/`data:`, no
// `id`): `snapshot {build, sessions: [{session, turns}]}` first, then, from a 100 ms flush, `session {session, turns}` when
// a session's view changed, `turns {session, conversation, end}` when its turn count changed, `gone {session}` for a
// session that was killed, and `ping {}` every 20 s. `session` carries the session as GET /sessions/{id} answers it.
// POST /__stub/sessions/{id}/turns (no auth) with {text} adds a turn "Pushed: <text>" and changes nothing else (not the
// status, last message or since), so a session waiting on its question gets a turn only the stream announces.
// PUT /__stub/sessions/{id}/state (no auth) with {status?, group?, verdict?, ask?, hold?, legacy?, interrupt_refuse?,
// run_commands?} sets whichever of them it names; `ask: true` reopens `ask-1` with the stub's question, `ask: false`
// clears the asks; `hold` and `legacy` change how a send is taken (see sends above), and `interrupt_refuse` is what an
// interrupt is refused with ('' for none). `run_commands: true` makes a turn of each waiting command and leaves the
// status, as while Claude works on one. 404 for an unknown session.
// PUT /__stub/sessions/{id}/commands (no auth) with {commands?, refuse?} sets the session's slash commands, changed now:
// `commands` are {name, description?, source?, plugin?} (source defaults to `user`; the rest of each entry follows from
// loom's rules) and default to the list above; `refuse` is why loom has no list, and refuses every command sent too.
// POST /__stub/sessions/{id}/deliver (no auth) with {id, as} takes that message off the session's undelivered list:
// `as: 'turn'` adds it as a turn "<text>" answered "Noted: <text>", `as: 'step'` adds nothing (read mid-turn). 404 for
// an unknown session or message.
import crypto from 'node:crypto'
import http from 'node:http'

const PORT = Number(process.env.PORT || 7421)
const TOKEN = process.env.LOOM_TOKEN || 'e2e-loom-token'
const LEGACY_WORKSPACE = 'weaver-e2e-legacy'
// The workspaces loom lists: the two fixed ones, then those the hooks and a clone add. Only the legacy one has no
// `origin`, as a loom older than ADEVT-1406.
const WORKSPACES = [
  { name: 'weaver-e2e', label: 'Weaver E2E', origin: { kind: 'other', repository_id: '' } },
  { name: LEGACY_WORKSPACE, label: 'Weaver E2E (legacy loom)' },
]
const ACCOUNTS = ['default', 'work']
// Loom's lists (config.ClaudeModelAliases() and config.ClaudeEfforts).
const MODELS = ['default', 'sonnet', 'opus', 'fable', 'haiku']
const EFFORTS = ['default', 'low', 'medium', 'high', 'xhigh', 'max']
// Loom's permission modes (the daemon's list; the workspace's own setting is the empty one, "not set").
const PERMISSION_MODES = ['default', 'manual', 'acceptEdits', 'plan', 'auto', 'dontAsk', 'bypassPermissions']
const QUESTION = {
  question: 'Which approach should I take?',
  header: 'Approach',
  multi: false,
  options: [
    { label: 'Small fix', description: 'Patch the redirect only' },
    { label: 'Rewrite', description: 'Redo the login flow' },
  ],
}

// The slash commands a session's Claude lists until the commands hook sets others.
const COMMANDS = [
  { name: 'compact', description: 'Summarise the conversation to free up context', source: 'builtin', plugin: '' },
  { name: 'clear', description: 'Start a new conversation', source: 'builtin', plugin: '' },
  { name: 'model', description: 'Change the model', source: 'builtin', plugin: '' },
  { name: 'review', description: 'Review the branch', source: 'plugin', plugin: 'code-review' },
  { name: 'help', description: 'Show help', source: 'builtin', plugin: '' },
]
const COMMAND_SOURCES = ['builtin', 'plugin', 'user', 'project', 'mcp']
const COMMAND_NAME = /^[A-Za-z0-9_:-]{1,128}$/
// The built-ins a send runs whether or not they are listed.
const RUN_UNLISTED = ['compact', 'clear', 'model']

// The base commit a session's patch is against when the hook names none (also STUB_BASE in test/e2e/lib/loom.ts).
const STUB_BASE = '0123456789abcdef0123456789abcdef01234567'
// The head a land reports when the session's diff carries none (also STUB_HEAD in test/e2e/lib/loom.ts).
const STUB_HEAD = 'fedcba9876543210fedcba9876543210fedcba98'
// The head a diff moves to after a successful push (also STUB_PUSHED_HEAD in test/e2e/lib/loom.ts).
const STUB_PUSHED_HEAD = '1111111111111111111111111111111111111111'

// One page of a job's log, in bytes (loom's own page is the same order of size).
const STUB_LOG_PAGE = 65536

const sessions = new Map()
const killed = new Map() // sessions POST /kill deleted, kept for GET /__stub/sessions
const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/
// The smallest valid zip: an end-of-central-directory record with no entries.
const EMPTY_ZIP = Buffer.from([0x50, 0x4b, 0x05, 0x06, ...new Array(18).fill(0)])
let nextId = 1001

const now = () => new Date().toISOString()

// createFaults is what PUT /__stub/create-faults set, by title prefix: how many creates of titles starting with the
// prefix still drop before and after. Prefixes are set apart so specs running in parallel keep their own faults.
const createFaults = new Map()

// branches is what PUT /__stub/branches set: the branch of the sessions whose title starts with the prefix.
const branches = new Map()

// weaver is the connection PUT /api/v1/weaver last stored.
let weaver = { url: null, api_key: null, puts: 0 }

// connectWeaver validates a connection the way loom's memsync.ParseConnection does.
function connectWeaver(res, body) {
  const key = typeof body?.api_key === 'string' ? body.api_key.trim() : ''
  if (key.length <= 4 || !key.startsWith('wvk_') || /\s/.test(key)) {
    return send(res, 400, { error: 'the API key must be a Weaver API key' })
  }
  const raw = typeof body?.url === 'string' ? body.url.trim() : ''
  if (/[?#]/.test(raw)) return send(res, 400, { error: 'the URL must have no query or fragment' })
  // Like loom, trim one trailing slash: anything after the host left then is a path.
  const trimmed = raw.replace(/\/$/, '')
  let u
  try {
    u = new URL(trimmed)
  } catch {
    return send(res, 400, { error: 'the URL must be an absolute http or https URL with a host' })
  }
  if ((u.protocol !== 'http:' && u.protocol !== 'https:') || u.host === '') {
    return send(res, 400, { error: 'the URL must be an absolute http or https URL with a host' })
  }
  if (u.username || u.password) return send(res, 400, { error: 'the URL must have no user information' })
  if (/^[^:]+:\/\/[^/]*\//.test(trimmed)) return send(res, 400, { error: 'the URL must be the API base, with no path' })
  weaver = { url: `${u.protocol}//${u.host}`, api_key: key, puts: weaver.puts + 1 }
  res.writeHead(204)
  res.end()
}

// setups is what POST /__stub/setups scripted, by repository ID: {fail, refuse, moveRefuse, moveUnconfirmed, retried}.
const setups = new Map()
// clones holds the repositories whose first workspace call answered `cloning`.
const clones = new Set()
// workspaceCalls is every call of the two Weaver routes, for GET /__stub/workspace-calls.
const workspaceCalls = []

const noWeaverConnection = 'loom has no Weaver connection'

// ensureWorkspace is PUT /api/v1/weaver/repositories/{repo}/workspace.
function ensureWorkspace(res, repo, body) {
  if (!UUID.test(repo)) return send(res, 400, { error: `repository: ${repo} is not a UUID` })
  workspaceCalls.push({ route: 'workspace', repository_id: repo, body: body ?? null })
  if (weaver.url === null) return send(res, 409, { error: noWeaverConnection })
  const script = setups.get(repo) ?? {}
  if (script.refuse) return send(res, 409, { error: script.refuse })
  const own = WORKSPACES.find((w) => w.origin?.kind === 'weaver' && w.origin.repository_id === repo)
  if (own) return send(res, 200, { state: 'ready', workspace: own.name, origin: own.origin, error: '' })
  if (script.fail && !script.retried) {
    if (body?.retry !== true) return send(res, 200, { state: 'failed', workspace: '', origin: null, error: script.fail })
    script.retried = true
  }
  if (!clones.has(repo)) {
    clones.add(repo)
    return send(res, 200, { state: 'cloning', workspace: '', origin: null, error: '' })
  }
  const added = { name: `e2e-${repo.slice(0, 8)}`, label: `e2e-${repo.slice(0, 8)}`, origin: { kind: 'weaver', repository_id: repo } }
  WORKSPACES.push(added)
  send(res, 200, { state: 'ready', workspace: added.name, origin: added.origin, error: '' })
}

// moveOrigin is PUT /api/v1/weaver/repositories/{repo}/origin.
function moveOrigin(res, repo, body) {
  if (!UUID.test(repo)) return send(res, 400, { error: `repository: ${repo} is not a UUID` })
  workspaceCalls.push({ route: 'origin', repository_id: repo, body: body ?? null })
  if (weaver.url === null) return send(res, 409, { error: noWeaverConnection })
  const ws = WORKSPACES.find((w) => w.name === body?.workspace)
  if (!ws) return send(res, 409, { error: `no workspace named ${body?.workspace}` })
  const script = setups.get(repo) ?? {}
  if (script.moveRefuse) return send(res, 409, { error: script.moveRefuse })
  if (body?.target !== 'weaver' && body?.target !== 'github') return send(res, 400, { error: 'target must be weaver or github' })
  ws.origin = body.target === 'weaver' ? { kind: 'weaver', repository_id: repo } : { kind: 'other', repository_id: '' }
  // The move is made; loom's answer never arrives in time.
  if (script.moveUnconfirmed) return send(res, 503, { error: 'the move is still running' })
  send(res, 200, { origin: ws.origin, warning: '' })
}

// stubWorkspace is POST /__stub/workspaces: it adds a workspace to the list.
function stubWorkspace(res, body) {
  if (typeof body?.name !== 'string' || body.name === '') return send(res, 400, { error: 'name is required' })
  if (WORKSPACES.some((w) => w.name === body.name)) return send(res, 409, { error: `a workspace named ${body.name} exists` })
  const origin = typeof body.origin === 'string' ? { kind: body.origin, repository_id: '' } : body.origin
  if (!origin || typeof origin.kind !== 'string') return send(res, 400, { error: 'origin is required' })
  WORKSPACES.push({ name: body.name, label: body.name, origin: { kind: origin.kind, repository_id: origin.repository_id ?? '' } })
  send(res, 200, {})
}

// stubSetup is POST /__stub/setups: it scripts one repository's answers, forgetting any script before it.
function stubSetup(res, body) {
  if (typeof body?.repository_id !== 'string' || !UUID.test(body.repository_id)) return send(res, 400, { error: 'repository_id must be a UUID' })
  setups.set(body.repository_id, {
    fail: typeof body.fail === 'string' ? body.fail : '',
    refuse: typeof body.refuse === 'string' ? body.refuse : '',
    moveRefuse: typeof body.moveRefuse === 'string' ? body.moveRefuse : '',
    moveUnconfirmed: body.moveUnconfirmed === true,
    retried: false,
  })
  send(res, 200, {})
}

function send(res, status, body) {
  res.writeHead(status, { 'Content-Type': 'application/json' })
  res.end(JSON.stringify(body))
}

function readBody(req) {
  return new Promise((resolve, reject) => {
    let data = ''
    req.on('data', (chunk) => (data += chunk))
    req.on('end', () => {
      if (data === '') return resolve(undefined)
      try {
        resolve(JSON.parse(data))
      } catch (err) {
        reject(err)
      }
    })
    req.on('error', reject)
  })
}

function textItem(v) {
  return { kind: 'text', at: now(), blocks: [{ t: 'p', c: [{ t: 'text', v }] }], text: v }
}

function addTurn(s, text, claudeSays, at = now(), command = false) {
  s.turns.push({
    id: s.nextTurn, at, from: 'you', name: '', text, cut: false, command, partial: false,
    items: [textItem(claudeSays)],
  })
  s.nextTurn += 100
}

// noted is the agent's answer to a message: its words. The blocks behind them would put each tag and file on the page twice.
function noted(text) {
  const blocks = text.search(/(^|\n\n)\[Weaver (tagged context|attachments): /)
  return `Noted: ${(blocks < 0 ? text : text.slice(0, blocks)) || 'no words'}`
}

// usage is the session's usage block (loom's Session.usage). It grows with each reply, so a test can watch it change.
// Its `at` is when the figures last changed (loom's measurement time), never the time of the read: a fresh `at` on
// every flush would make every session's view change ten times a second, and the stream send a frame for each.
function usage(s) {
  const n = s.replies.length
  const tokens = { input: 1200 + 300 * n, output: 800 + 200 * n, cache_read: 50000, cache_write: 4000, thinking: 600 }
  return {
    account: 'default', usd: 1 + 0.5 * n, usd_thinking: 0.25, unpriced: [], tokens,
    by_model: [{ model: 'claude-opus-5-5', usd: 1 + 0.5 * n, usd_thinking: 0.25, ...tokens }],
    plan: { five_hour: 3 + n, seven_day: 0.4 }, at: s.usageAt,
  }
}

// labelOf is the `label` loom sends for the session: its own word for the status, as loom's groupOf derives it from the
// status, the group and the verdict (a session with no flow card). A test overrides it through the state hook: a string
// is sent as is, and null means no `label` field at all (an older loom). It returns undefined for that last case.
function labelOf(s) {
  if (s.label === null) return undefined
  if (typeof s.label === 'string') return s.label
  switch (s.status) {
    case 'Prompting': return 'Needs you'
    case 'Ready':
      if (s.group === 'needs_you') return 'Asks you'
      if (s.verdict === 'done') return 'Done'
      if (s.verdict === 'waiting') return 'Waiting'
      return 'Your turn'
    case 'Running': return 'Working'
    case 'Loading': return 'Loading'
    case 'Deleting': return 'Deleting'
    case 'Paused': return 'Paused'
    case 'Recoverable': return 'Recoverable'
    default: return s.status
  }
}

// view is the Session object loom's GET /sessions/{id} sends (the fields Weaver reads, and a few more).
function view(s) {
  const files = s.diff?.files ?? []
  const diff = { added: files.reduce((n, f) => n + (f.added || 0), 0), removed: files.reduce((n, f) => n + (f.removed || 0), 0) }
  return {
    id: s.id, workspace: 1, title: s.title, branch: s.branch, group: s.group, ...(labelOf(s) === undefined ? {} : { label: labelOf(s) }), status: s.status,
    since: s.since, wait: { reason: s.group === 'needs_you' ? 'Claude asked a question' : '', detail: '' },
    last_message: s.lastMessage, head: s.branchFacts?.head ?? '', ahead: s.branchFacts?.ahead ?? 0, behind: 0,
    parity_known: s.status === 'Paused' ? false : (s.branchFacts?.parity_known ?? true), pr: s.branchFacts?.pr ?? null, account: '', agents: null,
    remote_url: '', asks: s.asks, claude: true, mockup: s.mockup ? { screen: s.mockup.screen, changed: s.mockup.changed, fresh: true } : null, jobs: s.jobs?.list ?? [], jobs_label: '', jobs_focus: s.jobs?.focus ?? 0,
    verdict: s.verdict, flows: flowSummaries(s), diff, usage: usage(s),
    ...(s.pushState ? { push: { ...s.pushState } } : {}),
    ...(s.legacy ? {} : { undelivered: s.undelivered.length > 0 ? s.undelivered : null }),
    ...(s.interruptedAt ? { interrupted_at: s.interruptedAt } : {}),
  }
}

// PUSH_DEFAULTS is loom's push block for a session that has pushed nothing since its daemon started, as the branch
// hook's `push` fills it (the push hook's `state` defaults `auto` to true instead).
const PUSH_DEFAULTS = { auto: false, head: '', at: '', error: '', error_at: '' }

function inspect(s) {
  return {
    id: s.id, title: s.title, branch: s.branch, status: s.status, group: s.group, label: labelOf(s), created: s.created, answers: s.answers, replies: s.replies,
    paused: s.paused, killed: killed.has(s.id), resumes: s.resumes, created_at: s.createdAt,
    sends: s.sends, undelivered: s.undelivered, interrupts: s.interrupts, interrupted_at: s.interruptedAt,
  }
}

// stubMockup is the stub's own hook: PUT sets the session's companion screen, DELETE clears it.
async function stubMockup(req, res, id) {
  const s = sessions.get(id)
  if (!s) return send(res, 404, { error: 'no such session' })
  if (req.method === 'DELETE') {
    s.mockup = null
    return send(res, 200, {})
  }
  let body
  try {
    body = await readBody(req)
  } catch {
    return send(res, 400, { error: 'invalid JSON' })
  }
  if (!body || typeof body.screen !== 'string' || typeof body.html !== 'string') {
    return send(res, 400, { error: 'screen and html are required' })
  }
  s.mockup = { screen: body.screen, html: body.html, refuse: typeof body.refuse === 'string' ? body.refuse : '', changed: now() }
  send(res, 200, {})
}

// flowSummaries are the session's flows as loom's FlowSummary objects, null with none.
function flowSummaries(s) {
  if (!s.flows) return null
  return s.flows.map((f) => ({
    plan: f.plan, spec: f.spec, title: f.title, part: '', stage: f.stage, status: '', kind: '', run: '', done: 0, total: 0,
    drafted: 0, asks: '', phase: '', updated: f.updated, unreadable: f.unreadable, spent: null, replying: false, pipeline: null,
  }))
}

// stubFlows is the stub's own hook: PUT sets the session's flows, DELETE clears them.
async function stubFlows(req, res, id) {
  const s = sessions.get(id)
  if (!s) return send(res, 404, { error: 'no such session' })
  if (req.method === 'DELETE') {
    s.flows = null
    return send(res, 200, {})
  }
  let body
  try {
    body = await readBody(req)
  } catch {
    return send(res, 400, { error: 'invalid JSON' })
  }
  if (!Array.isArray(body?.flows) || body.flows.some((f) => typeof f?.plan !== 'string' || f.plan === '')) {
    return send(res, 400, { error: 'flows, each with a plan, are required' })
  }
  const updated = now()
  s.flows = body.flows.map((f) => {
    const spec = typeof f.spec === 'string' ? f.spec : ''
    return {
      plan: f.plan, spec, title: typeof f.title === 'string' ? f.title : '',
      stage: typeof f.stage === 'string' ? f.stage : f.plan === spec ? 'design' : 'draft',
      unreadable: typeof f.unreadable === 'string' ? f.unreadable : '', updated, docs: f.docs ?? {},
    }
  })
  send(res, 200, {})
}

// flowDoc answers GET /flow/doc?plan=&doc=: one document of the flow, in loom's {path, blocks, cut} shape.
function flowDoc(res, s, query) {
  const plan = query.get('plan')
  const doc = query.get('doc')
  if (!plan || !doc) return send(res, 400, { error: 'plan and doc are required' })
  const flow = (s.flows ?? []).find((f) => f.plan === plan)
  if (!flow) return send(res, 409, { error: `no flow ${plan} in the session's worktree` })
  if (doc !== 'spec' && doc !== 'plan') return send(res, 400, { error: 'doc must be spec or plan' })
  const d = flow.docs[doc]
  if (!d) return send(res, 409, { error: `the flow ${plan} has no ${doc}` })
  send(res, 200, { path: doc === 'spec' ? flow.spec : flow.plan, blocks: d.blocks ?? null, cut: d.cut === true })
}

// stubDiff is the stub's own hook: PUT sets the session's patch, DELETE clears it.
async function stubDiff(req, res, id) {
  const s = sessions.get(id)
  if (!s) return send(res, 404, { error: 'no such session' })
  if (req.method === 'DELETE') {
    s.diff = null
    return send(res, 200, {})
  }
  let body
  try {
    body = await readBody(req)
  } catch {
    return send(res, 400, { error: 'invalid JSON' })
  }
  s.diff = {
    base: typeof body?.base === 'string' ? body.base : STUB_BASE,
    files: Array.isArray(body?.files) ? body.files : [],
    head: typeof body?.head === 'string' ? body.head : '',
    refuse: typeof body?.refuse === 'string' ? body.refuse : '',
    uncommitted: Array.isArray(body?.uncommitted) ? body.uncommitted : null,
  }
  send(res, 200, {})
}

// JOB_DEFAULTS are loom's Job fields; a job a test sets keeps what it names.
const JOB_DEFAULTS = {
  state: 'queued', description: '', command: '', agent: '', submitted: '', started: '', ended: '', exit: null,
  failure: '', cancel_reason: '', waiting: '', parked: false, paused: false, pause_reclaimed: false, forced: false,
  control: '', control_error: '',
}

// stubJobs is the stub's own hook: PUT sets the session's jobs, DELETE clears them and their logs.
async function stubJobs(req, res, id) {
  const s = sessions.get(id)
  if (!s) return send(res, 404, { error: 'no such session' })
  if (req.method === 'DELETE') {
    s.jobs = null
    return send(res, 200, {})
  }
  let body
  try {
    body = await readBody(req)
  } catch {
    return send(res, 400, { error: 'invalid JSON' })
  }
  if (!Array.isArray(body?.jobs) || body.jobs.some((j) => !Number.isInteger(j?.id))) {
    return send(res, 400, { error: 'jobs, each with an id, are required' })
  }
  const logs = s.jobs?.logs ?? new Map()
  for (const [job, text] of Object.entries(body.logs ?? {})) logs.set(Number(job), String(text))
  s.jobs = {
    list: body.jobs.map((j) => ({ ...JOB_DEFAULTS, ...j })),
    focus: Number.isInteger(body.focus) ? body.focus : 0,
    refuse: Array.isArray(body.refuse) ? body.refuse : [],
    missing: body.missing === true,
    logs,
  }
  send(res, 200, {})
}

// stubJobLog appends text to a job's log.
async function stubJobLog(req, res, id, job) {
  const s = sessions.get(id)
  if (!s) return send(res, 404, { error: 'no such session' })
  let body
  try {
    body = await readBody(req)
  } catch {
    return send(res, 400, { error: 'invalid JSON' })
  }
  if (typeof body?.text !== 'string') return send(res, 400, { error: 'text is required' })
  s.jobs ??= { list: [], focus: 0, refuse: [], missing: false, logs: new Map() }
  s.jobs.logs.set(job, (s.jobs.logs.get(job) ?? '') + body.text)
  send(res, 200, {})
}

// jobLog answers GET /sessions/{id}/jobs/{job}/log?after= by byte offset, as loom does.
function jobLog(res, s, job, query) {
  const jobs = s.jobs
  if (jobs?.missing) return send(res, 404, { error: 'not found' })
  if (!jobs || jobs.refuse.includes(job) || !jobs.list.some((j) => j.id === job)) {
    return send(res, 409, { error: `job ${job} is not in the queue` })
  }
  const afterRaw = query.get('after')
  if (afterRaw !== null && !/^\d+$/.test(afterRaw)) return send(res, 400, { error: 'after must be a byte offset' })
  const bytes = Buffer.from(jobs.logs.get(job) ?? '', 'utf8')
  const len = bytes.length
  const tail = () => Math.max(0, len - STUB_LOG_PAGE)
  let start
  let end = len
  let cut = false
  let reset = false
  if (afterRaw === null) {
    start = tail()
    cut = start > 0
  } else if (Number(afterRaw) > len) {
    start = tail()
    cut = start > 0
    reset = true
  } else {
    start = Number(afterRaw)
    end = Math.min(len, start + STUB_LOG_PAGE)
  }
  send(res, 200, { text: bytes.subarray(start, end).toString('utf8'), start, end, cut, reset })
}

function diffPage(res, s, query) {
  if (s.diff?.refuse) return send(res, 409, { error: s.diff.refuse })
  const page = { base: s.diff?.base ?? STUB_BASE, files: s.diff?.files ?? [] }
  if (s.diff?.head) page.head = s.diff.head
  if (Array.isArray(s.diff?.uncommitted)) {
    const against = query.get('against') ?? ''
    if (against === 'head') {
      page.against = 'head'
      page.files = s.diff.uncommitted
    } else if (against === '' || against === 'base') {
      page.against = 'base'
    } else {
      return send(res, 400, { error: 'against must be base or head' })
    }
  }
  send(res, 200, page)
}

// stubLand is the stub's own hook: PUT sets how the session's land answers, GET lists the lands it received.
async function stubLand(req, res, id) {
  const s = sessions.get(id)
  if (!s) return send(res, 404, { error: 'no such session' })
  if (req.method === 'GET') return send(res, 200, { calls: s.landCalls ?? [] })
  let body
  try {
    body = await readBody(req)
  } catch {
    return send(res, 400, { error: 'invalid JSON' })
  }
  s.land = {
    refuse: typeof body?.refuse === 'string' ? body.refuse : '',
    base: typeof body?.base === 'string' ? body.base : 'main',
    delay_ms: Number.isFinite(body?.delay_ms) ? body.delay_ms : 0,
    notices: Array.isArray(body?.notices) ? body.notices : null,
  }
  send(res, 200, {})
}

async function land(res, s, body) {
  const head = typeof body?.head === 'string' ? body.head : null
  if (head !== null && !s.diff?.head) return send(res, 400, { error: 'invalid body: unknown field "head"' })
  ;(s.landCalls ??= []).push({ head })
  const cfg = s.land ?? { refuse: '', base: 'main', delay_ms: 0, notices: null }
  if (cfg.delay_ms > 0) await new Promise((resolve) => setTimeout(resolve, cfg.delay_ms))
  if (cfg.refuse) return send(res, 409, { error: cfg.refuse })
  const dirty = s.diff?.uncommitted?.length ?? 0
  if (dirty > 0) return send(res, 409, { error: `land ${s.title}: the worktree has ${dirty} uncommitted files: commit them first` })
  if (head !== null && head !== s.diff.head) return send(res, 409, { error: `land ${s.title}: the branch moved since it was reviewed` })
  const already = s.landed === true
  s.landed = true
  if (s.branchFacts) s.branchFacts.ahead = 0
  send(res, 200, { base: cfg.base, head: s.diff?.head || STUB_HEAD, already, notices: cfg.notices })
}

// branchFactsError says what is wrong with the branch hook's body, or '' when each field it sets has loom's type.
function branchFactsError(body) {
  if (!body || typeof body !== 'object' || Array.isArray(body)) return 'the body must be an object'
  const isString = (v) => typeof v === 'string'
  const checks = {
    head: isString,
    ahead: (v) => Number.isInteger(v) && v >= 0,
    parity_known: (v) => typeof v === 'boolean',
    pr: (v) =>
      v === null ||
      (typeof v === 'object' && Number.isInteger(v.number) && isString(v.state) && isString(v.checks) && (v.url === undefined || isString(v.url))),
    push: (v) => typeof v === 'object' && v !== null && Object.entries(v).every(([k, f]) => k in PUSH_DEFAULTS && typeof f === typeof PUSH_DEFAULTS[k]),
  }
  for (const [field, value] of Object.entries(body)) {
    if (!(field in checks)) return `unknown field ${JSON.stringify(field)}`
    if (!checks[field](value)) return `${field} has the wrong type`
  }
  return ''
}

// stubBranch is the stub's own hook: PUT sets the branch facts the session reports, DELETE clears them.
async function stubBranch(req, res, id) {
  const s = sessions.get(id)
  if (!s) return send(res, 404, { error: 'no such session' })
  if (req.method === 'DELETE') {
    delete s.branchFacts
    delete s.pushState
    return send(res, 200, {})
  }
  let body
  try {
    body = await readBody(req)
  } catch {
    return send(res, 400, { error: 'invalid JSON' })
  }
  const wrong = branchFactsError(body)
  if (wrong) return send(res, 400, { error: wrong })
  const { push: pushFacts, ...facts } = body
  s.branchFacts = facts
  if (pushFacts) s.pushState = { ...PUSH_DEFAULTS, ...pushFacts }
  send(res, 200, {})
}

// stubPush is the stub's own hook: PUT sets how the session's push answers, GET counts the pushes it received.
async function stubPush(req, res, id) {
  const s = sessions.get(id)
  if (!s) return send(res, 404, { error: 'no such session' })
  if (req.method === 'GET') return send(res, 200, { calls: s.pushCalls ?? 0 })
  let body
  try {
    body = await readBody(req)
  } catch {
    return send(res, 400, { error: 'invalid JSON' })
  }
  s.push = {
    refuse: typeof body?.refuse === 'string' ? body.refuse : '',
    status: Number.isInteger(body?.status) ? body.status : 0,
    delay_ms: Number.isFinite(body?.delay_ms) ? body.delay_ms : 0,
    notices: Array.isArray(body?.notices) ? body.notices : null,
  }
  if (body?.state && typeof body.state === 'object') {
    s.pushState = { auto: true, head: '', at: '', error: '', error_at: '', ...body.state }
  }
  send(res, 200, {})
}

async function push(res, s) {
  s.pushCalls = (s.pushCalls ?? 0) + 1
  const cfg = s.push ?? { refuse: '', status: 0, delay_ms: 0, notices: null }
  if (cfg.delay_ms > 0) await new Promise((resolve) => setTimeout(resolve, cfg.delay_ms))
  if (cfg.status) return send(res, cfg.status, { error: 'the push is still running' })
  if (s.pushState) {
    // Push now: pushes the branch's commits as they are, never committing first.
    if (cfg.refuse) {
      s.pushState = { ...s.pushState, error: cfg.refuse, error_at: new Date().toISOString() }
      return send(res, 409, { error: cfg.refuse })
    }
    const head = s.branchFacts?.head || s.diff?.head || STUB_HEAD
    s.pushState = { ...s.pushState, head, at: new Date().toISOString(), error: '', error_at: '' }
    return send(res, 200, { branch: s.branch, head, notices: cfg.notices })
  }
  if (cfg.refuse) return send(res, 409, { error: cfg.refuse })
  if (s.diff?.head) s.diff.head = STUB_PUSHED_HEAD
  if (s.branchFacts?.head) s.branchFacts.head = STUB_PUSHED_HEAD
  send(res, 200, { notices: cfg.notices })
}

function mockupPage(res, s) {
  if (s.mockup?.refuse) return send(res, 409, { error: s.mockup.refuse })
  if (!s.mockup) return send(res, 409, { error: "no brainstorm companion is running in this session's worktree" })
  send(res, 200, { screen: s.mockup.screen, changed: s.mockup.changed, html: s.mockup.html })
}

function setCreateFaults(res, body) {
  const count = (v) => (Number.isInteger(v) && v > 0 ? v : 0)
  const prefix = typeof body?.title_prefix === 'string' ? body.title_prefix : ''
  const faults = { before: count(body?.drop_before), after: count(body?.drop_after) }
  if (faults.before === 0 && faults.after === 0) createFaults.delete(prefix)
  else createFaults.set(prefix, faults)
  send(res, 200, {})
}

function setBranch(res, body) {
  if (typeof body?.title_prefix !== 'string' || typeof body?.branch !== 'string') {
    return send(res, 400, { error: 'title_prefix and branch are required' })
  }
  if (body.branch === '') branches.delete(body.title_prefix)
  else branches.set(body.title_prefix, body.branch)
  send(res, 200, {})
}

// branchFor is the branch of a session titled `title`: the one set for the longest prefix of the title, else none.
function branchFor(title) {
  let best = ''
  let branch = ''
  for (const [prefix, b] of branches) {
    if (title.startsWith(prefix) && prefix.length >= best.length) {
      best = prefix
      branch = b
    }
  }
  return branch
}

// takeCreateFault says which fault the create of title meets: 'before', 'after' or '' for none.
function takeCreateFault(title) {
  if (typeof title !== 'string') return ''
  for (const [prefix, faults] of createFaults) {
    if (!title.startsWith(prefix)) continue
    if (faults.before > 0) {
      faults.before--
      return 'before'
    }
    if (faults.after > 0) {
      faults.after--
      return 'after'
    }
  }
  return ''
}

// findSessions answers GET /sessions?workspace=&title=: the live sessions of the workspace with exactly that title.
function findSessions(res, query) {
  const workspace = query.get('workspace')
  const title = query.get('title')
  if (!workspace || !title) return send(res, 400, { error: 'workspace and title are required' })
  const found = [...sessions.values()].filter((s) => s.created.workspace === workspace && s.title === title)
  send(res, 200, found.map((s) => ({ id: s.id, created_at: s.createdAt })))
}

function resume(res, s) {
  if (!s.paused) return send(res, 409, { error: `the session is not paused (${s.status})` })
  s.paused = false
  s.status = 'Ready'
  s.group = 'your_turn'
  s.verdict = 'waiting'
  s.since = now()
  s.resumes++
  send(res, 200, { notices: null })
}

function create(req, res, body) {
  if (!body || typeof body.workspace !== 'string' || typeof body.title !== 'string' || typeof body.prompt !== 'string') {
    return send(res, 400, { error: 'workspace, title and prompt are required' })
  }
  if (!WORKSPACES.some((w) => w.name === body.workspace)) return send(res, 400, { error: `no workspace named ${body.workspace}` })
  if (typeof body.account === 'string' && body.account !== '' && !ACCOUNTS.includes(body.account)) {
    return send(res, 400, { error: `account "${body.account}" is not registered` })
  }
  for (const [name, allowed] of [['model', MODELS], ['effort', EFFORTS], ['permission_mode', PERMISSION_MODES]]) {
    const v = body[name]
    if (typeof v === 'string' && v !== '' && !allowed.includes(v)) {
      return send(res, 400, { error: `${name} "${v}": want one of ${allowed.join(', ')}` })
    }
  }
  if ([...body.title].length > 32) return send(res, 400, { error: 'title cannot be longer than 32 characters' })
  if ([...sessions.values()].some((s) => s.title === body.title)) {
    return send(res, 409, { error: `the workspace already holds a session titled ${body.title}` })
  }
  const fault = takeCreateFault(body.title)
  if (fault === 'before') return req.socket.destroy()
  const id = nextId++
  const s = {
    id, title: body.title, branch: (typeof body.branch === 'string' && body.branch) || branchFor(body.title) || `agent/${id}`, status: 'Prompting', group: 'needs_you', verdict: 'needs_you',
    since: now(), lastMessage: 'Claude asked a question',
    asks: [{ id: 'ask-1', kind: 'question', agent: '', opened: now(), answering: false, questions: [QUESTION] }],
    turns: [], nextTurn: 100, created: body, answers: [], replies: [],
    convId: crypto.randomUUID(), paused: false, resumes: 0, createdAt: now(), usageAt: now(),
    undelivered: [], sends: [], hold: false, legacy: false, interrupts: 0, interruptedAt: '', interruptRefuse: '',
    commands: COMMANDS, commandsAt: now(), commandsRefuse: '', waitingCommands: [],
  }
  addTurn(s, body.prompt.split('\n')[0], 'I read the item and have a question before I start.')
  sessions.set(id, s)
  // The fault is taken after the checks above, so a refused create spends none.
  if (fault === 'after') return req.socket.destroy()
  send(res, 201, { id, notices: null })
}

// launchDefaults answers GET /launch-defaults?workspace=<name> in loom's shape:
// the default account, the accounts, the model and effort settings with loom's
// lists, and every account's plan usage, with windows that reset in the future
// and `work`'s sample past the stale bound.
function launchDefaults(res, query) {
  if (query.get('workspace') === LEGACY_WORKSPACE) return send(res, 404, { error: 'not found' })
  if (!WORKSPACES.some((w) => w.name === query.get('workspace'))) return send(res, 400, { error: 'workspace: no such workspace' })
  const H = 3_600_000
  const at = (offset) => new Date(Date.now() + offset).toISOString()
  send(res, 200, {
    account: 'default', accounts: ACCOUNTS,
    model: 'sonnet', models: MODELS, permission_mode: '', permission_modes: PERMISSION_MODES, effort: 'high', efforts: EFFORTS,
    usage: [
      { account: 'default', plan: 'max', five_hour: { pct: 42, resets_at: at(2 * H) }, seven_day: { pct: 18, resets_at: at(72 * H) }, at: at(0) },
      { account: 'work', plan: 'max', five_hour: { pct: 91, resets_at: at(H) }, seven_day: { pct: 64, resets_at: at(48 * H) }, at: at(-H) },
    ],
    usage_stale_after_s: 240,
  })
}

// chatTurns answers GET /turns?of=<conversation>: the main conversation in two
// pages (the newer half first, with earlier set to the id to pass as before),
// or the subagent's one turn.
function chatTurns(res, s, query) {
  const of = query.get('of')
  if (!UUID.test(of)) return send(res, 400, { error: 'of must be a conversation id' })
  if (of !== s.convId) return send(res, 409, { error: 'no such conversation' })
  const agent = query.get('agent')
  if (agent) {
    if (agent !== 'agent-1') return send(res, 409, { error: 'no such agent' })
    const turn = {
      id: 100, at: now(), from: 'task', name: 'Explore', text: '', cut: false, command: false, partial: false,
      items: [textItem('Subagent looked around.')],
    }
    return send(res, 200, { conversation: of, turns: [turn], earlier: null, reset: false, skipped: 0 })
  }
  const mid = Math.floor(s.turns.length / 2)
  const before = query.get('before')
  if (before) {
    const older = s.turns.filter((t) => t.id < Number(before))
    return send(res, 200, { conversation: of, turns: older, earlier: null, reset: false, skipped: 0 })
  }
  const newer = s.turns.slice(mid)
  send(res, 200, { conversation: of, turns: newer, earlier: mid > 0 ? s.turns[mid].id : null, reset: false, skipped: 0 })
}

function chats(res, s) {
  const at = now()
  send(res, 200, {
    conversations: [{ id: s.convId, entrypoint: 'cli', current: true, started: s.since, updated: at, bytes: 1024 }],
    agents: [{
      id: 'agent-1', conversation: s.convId, type: 'Explore', description: 'Look around', teammate: false, state: 'done',
      started: s.since, missing: false, bytes: 42,
    }],
  })
}

function turns(res, s, query) {
  if (query.has('of')) return chatTurns(res, s, query)
  const after = query.get('after')
  const list = after ? s.turns.filter((t) => t.id >= Number(after)) : s.turns
  send(res, 200, { conversation: `conv-${s.id}`, turns: list, earlier: null, reset: false, skipped: 0 })
}

function answer(res, s, ask, body) {
  if (!s.asks.some((a) => a.id === ask)) return send(res, 409, { error: 'that ask is no longer open' })
  s.answers.push({ ask, body })
  s.asks = []
  const typed = body?.answers?.[QUESTION.question]
  const picked = typed?.labels?.[0] ?? typed?.other ?? (body?.allow === false ? 'denied' : 'answered')
  addTurn(s, `Answered: ${picked}`, `Got it: ${picked}. Working on it now.`)
  s.status = 'Ready'
  s.group = 'your_turn'
  s.verdict = 'waiting'
  s.lastMessage = `Got it: ${picked}`
  if (!commandsWait(s)) runWaitingCommands(s)
  send(res, 200, { notices: null })
}

// parseCommand is the slash command a sent text runs, null for a message: a first word of '/' and a name, so a path is none.
function parseCommand(text) {
  const [, name, args] = text.trim().match(/^\/(\S*)([^]*)$/) ?? []
  return name !== undefined && COMMAND_NAME.test(name) ? { name, args: args.trim() } : null
}

const isBuiltin = (s, name) => s.commands.some((c) => c.name === name && c.source === 'builtin')

// commandRule is what a chat may do with a command: the arguments it takes, and why a send is refused ('' when it runs).
function commandRule(name, source, builtin) {
  const args = name === 'clear' || (name === 'reload-skills' && builtin) ? 'none' : name === 'model' ? 'required' : 'optional'
  let refusal = ''
  if (!COMMAND_NAME.test(name)) {
    refusal = source === 'mcp'
      ? "loom doesn't run an MCP server's prompt from a chat"
      : `loom can't send /${name} from a chat: its name has characters a reply can't carry`
  } else if (builtin && !RUN_UNLISTED.includes(name) && name !== 'reload-skills') {
    refusal = `/${name} is a built-in loom doesn't run from a reply: it may open a menu or end the session`
  }
  return { args, refusal }
}

// commandRefusal is why the session can't run a sent command, '' when it can.
function commandRefusal(s, { name, args }) {
  if (s.commandsRefuse) return s.commandsRefuse
  if (!RUN_UNLISTED.includes(name) && !s.commands.some((c) => c.name === name)) return `this session's Claude has no /${name} command`
  const rule = commandRule(name, '', isBuiltin(s, name))
  if (rule.refusal) return rule.refusal
  if (rule.args === 'none' && args !== '') return `/${name} takes no arguments`
  if (rule.args === 'required' && args === '') return '/model needs a model name: a bare /model opens a menu nobody can answer'
  return ''
}

// commandsPage answers GET /commands.
function commandsPage(res, s) {
  if (s.legacy) return send(res, 404, { error: 'not found' })
  let why = s.commandsRefuse
  if (s.status === 'Loading' || s.status === 'Deleting') why = `the session is busy (${s.status})`
  else if (s.status === 'Paused' || s.status === 'Recoverable') why = `the session is not running (${s.status})`
  else if (why === '' && s.commands.length === 0) why = "this session's Claude has not listed its commands yet: try again in a moment"
  if (why) return send(res, 409, { error: `list the commands of ${s.title}: ${why}` })
  const commands = s.commands.map((c) => {
    const { args, refusal } = commandRule(c.name, c.source, isBuiltin(s, c.name))
    return { ...c, args, runnable: refusal === '', refusal }
  })
  send(res, 200, { commands, at: s.commandsAt })
}

// commandsWait is whether Claude is not idle, so a command stays in its queue: an open ask is part of a turn too.
const commandsWait = (s) => s.hold || s.asks.length > 0 || ['Running', 'Prompting'].includes(s.status)

// runWaitingCommands makes a turn of each command that waited for Claude to be idle.
function runWaitingCommands(s, at) {
  for (const text of s.waitingCommands.splice(0)) addTurn(s, text, noted(text), at, true)
}

// sendMessage answers POST /send: loom's check of the mode, then a turn at once, or, while the session holds sends, an
// entry in its undelivered list. A legacy session is a loom without modes, whose answer has no id.
function sendMessage(res, s, body) {
  if (!body || typeof body.text !== 'string' || body.text.trim() === '') return send(res, 400, { error: 'text is required' })
  const mode = body.mode
  const command = parseCommand(body.text)
  if (!s.legacy) {
    if (command && ['next_step', 'now'].includes(mode)) {
      return send(res, 409, { error: `send to ${s.title}: a slash command runs once Claude is idle, so it takes no other send mode` })
    }
    if (mode === 'now') return send(res, 409, { error: 'now is not available yet' })
    if (![undefined, '', 'when_finished', 'next_step'].includes(mode)) {
      return send(res, 400, { error: 'mode must be when_finished, next_step or now' })
    }
    const why = command ? commandRefusal(s, command) : ''
    if (why) return send(res, 409, { error: `send to ${s.title}: ${why}` })
  }
  s.sends.push({ text: body.text, mode })
  if (s.legacy) return reply(res, s, body.text, {}, command !== null)
  const id = crypto.randomBytes(8).toString('hex')
  if (command) {
    // As the transcript has it: the name and its arguments.
    const text = `/${command.name} ${command.args}`.trim()
    if (!commandsWait(s)) return reply(res, s, text, { id }, true)
    s.waitingCommands.push(text)
    return send(res, 200, { id, notices: null })
  }
  if (s.hold && !body.text.startsWith('[e2e]')) {
    s.undelivered.push({ id, text: body.text, mode: mode || 'when_finished', queued: now(), held: mode !== 'next_step' })
    return send(res, 200, { id, notices: null })
  }
  reply(res, s, body.text, { id })
}

// interrupt answers POST /interrupt: it cuts a running turn, and the messages that waited through it go in as turns. A
// legacy session is a loom without the route.
function interrupt(res, s) {
  if (s.legacy) return send(res, 404, { error: 'not found' })
  if (s.interruptRefuse) return send(res, 409, { error: s.interruptRefuse })
  // Loom cuts no turn while an ask waits for its answer, whatever the status.
  if (s.asks.length > 0) return send(res, 409, { error: 'an ask is open' })
  if (s.status !== 'Running') return send(res, 200, { interrupted: false, notices: null })
  s.interrupts += 1
  s.interruptedAt = now()
  // They go in once the turn is cut, so their turns begin after it: a millisecond on, or the two could be equal.
  const after = new Date(Date.parse(s.interruptedAt) + 1).toISOString()
  // The commands first: Claude has them in its queue, while loom held the messages back.
  runWaitingCommands(s, after)
  for (const message of s.undelivered) addTurn(s, message.text, noted(message.text), after)
  s.undelivered = []
  s.status = 'Ready'
  s.group = 'your_turn'
  s.since = now()
  send(res, 200, { interrupted: true, notices: null })
}

// cancelMessage answers POST /messages/{msg}/cancel, which drops a message loom still holds.
function cancelMessage(res, s, msg) {
  if (s.legacy) return send(res, 404, { error: 'not found' })
  const message = s.undelivered.find((m) => m.id === msg)
  if (!message?.held) return send(res, 409, { error: 'that message was already handed to Claude' })
  s.undelivered = s.undelivered.filter((m) => m !== message)
  send(res, 200, { notices: null })
}

// reply runs the turn a message starts, then answers with `answered` and no notices.
function reply(res, s, text, answered, command = false) {
  s.replies.push(text)
  s.usageAt = now()
  if (text.trim() === '[e2e] finish') {
    addTurn(s, text, 'Finished: PR is up')
    s.status = 'Ready'
    s.group = 'your_turn'
    s.verdict = 'done'
    s.since = now()
    s.lastMessage = 'Finished: PR is up'
    if (!commandsWait(s)) runWaitingCommands(s)
    return send(res, 200, { ...answered, notices: null })
  }
  addTurn(s, text, noted(text), now(), command)
  s.lastMessage = noted(text)
  if (text.trim() === '[e2e] busy') {
    s.status = 'Running'
    s.group = 'working'
    s.since = now()
    return send(res, 200, { ...answered, notices: null })
  }
  s.status = 'Ready'
  s.group = 'your_turn'
  s.since = now()
  if (!commandsWait(s)) runWaitingCommands(s)
  send(res, 200, { ...answered, notices: null })
}

// streams are the open GET /api/v1/integration/stream responses. sent is what the flush last sent each of them, by
// session ID: the JSON of its view and its turn count.
const streams = new Map()
const STREAM_PING_MS = 20_000
let lastPing = Date.now()

function turnsRef(s) {
  return { conversation: `conv-${s.id}`, end: s.turns.length }
}

function frame(res, event, data) {
  res.write(`event: ${event}\ndata: ${JSON.stringify(data)}\n\n`)
}

function openStream(req, res) {
  res.writeHead(200, { 'Content-Type': 'text/event-stream', 'Cache-Control': 'no-store' })
  const sent = new Map()
  for (const s of sessions.values()) sent.set(s.id, { view: JSON.stringify(view(s)), turns: s.turns.length })
  frame(res, 'snapshot', { build: 'stub', sessions: [...sessions.values()].map((s) => ({ session: view(s), turns: turnsRef(s) })) })
  streams.set(res, sent)
  // The stream lives as long as its response: the request's close follows the request, not the connection.
  res.on('close', () => streams.delete(res))
}

// flushStreams sends every open stream what changed since it last sent.
function flushStreams() {
  if (streams.size === 0) return
  const ping = Date.now() - lastPing >= STREAM_PING_MS
  if (ping) lastPing = Date.now()
  for (const [res, sent] of streams) {
    for (const s of sessions.values()) {
      const v = JSON.stringify(view(s))
      const before = sent.get(s.id)
      if (!before || before.view !== v) frame(res, 'session', { session: view(s), turns: turnsRef(s) })
      if (before && before.turns !== s.turns.length) frame(res, 'turns', { session: s.id, ...turnsRef(s) })
      sent.set(s.id, { view: v, turns: s.turns.length })
    }
    for (const id of [...sent.keys()]) {
      if (sessions.has(id)) continue
      frame(res, 'gone', { session: id })
      sent.delete(id)
    }
    if (ping) frame(res, 'ping', {})
  }
}
setInterval(flushStreams, 100).unref()

// stubTurns is the stub's own hook: POST adds a turn and changes nothing else about the session.
async function stubTurns(req, res, id) {
  const s = sessions.get(id)
  if (!s) return send(res, 404, { error: 'no such session' })
  let body
  try {
    body = await readBody(req)
  } catch {
    return send(res, 400, { error: 'invalid JSON' })
  }
  if (typeof body?.text !== 'string' || body.text === '') return send(res, 400, { error: 'text is required' })
  addTurn(s, body.text, `Pushed: ${body.text}`)
  send(res, 200, {})
}

// stubState is the stub's own hook: PUT sets the session's status, group and verdict, and opens or clears its ask. A
// string `label` overrides the word the stub derives from them, and a null one makes the session send no label.
async function stubState(req, res, id) {
  const s = sessions.get(id)
  if (!s) return send(res, 404, { error: 'no such session' })
  let body
  try {
    body = await readBody(req)
  } catch {
    return send(res, 400, { error: 'invalid JSON' })
  }
  for (const k of ['status', 'group', 'verdict']) {
    if (typeof body?.[k] === 'string') s[k] = body[k]
  }
  if (typeof body?.label === 'string' || body?.label === null) s.label = body.label
  if (body?.ask === true) s.asks = [{ id: 'ask-1', kind: 'question', agent: '', opened: now(), answering: false, questions: [QUESTION] }]
  if (body?.ask === false) s.asks = []
  for (const k of ['hold', 'legacy']) {
    if (typeof body?.[k] === 'boolean') s[k] = body[k]
  }
  if (typeof body?.interrupt_refuse === 'string') s.interruptRefuse = body.interrupt_refuse
  if (body?.run_commands === true || !commandsWait(s)) runWaitingCommands(s)
  send(res, 200, {})
}

// stubDeliver is the stub's own hook: POST takes a held message off the list, as a turn or as one read mid-turn.
async function stubDeliver(req, res, id) {
  const s = sessions.get(id)
  if (!s) return send(res, 404, { error: 'no such session' })
  let body
  try {
    body = await readBody(req)
  } catch {
    return send(res, 400, { error: 'invalid JSON' })
  }
  if (body?.as !== 'turn' && body?.as !== 'step') return send(res, 400, { error: 'as must be turn or step' })
  const message = s.undelivered.find((m) => m.id === body.id)
  if (!message) return send(res, 404, { error: 'no such message' })
  s.undelivered = s.undelivered.filter((m) => m !== message)
  if (body.as === 'turn') addTurn(s, message.text, noted(message.text))
  send(res, 200, {})
}

// stubCommands is the stub's own hook: PUT sets the slash commands the session's Claude lists, or why loom has no list.
async function stubCommands(req, res, id) {
  const s = sessions.get(id)
  if (!s) return send(res, 404, { error: 'no such session' })
  let body
  try {
    body = await readBody(req)
  } catch {
    return send(res, 400, { error: 'invalid JSON' })
  }
  const list = body?.commands ?? COMMANDS
  const valid = (c) => typeof c?.name === 'string' && c.name !== '' && (c.source === undefined || COMMAND_SOURCES.includes(c.source))
  if (!Array.isArray(list) || !list.every(valid)) return send(res, 400, { error: 'commands, each with a name and a source loom knows, are required' })
  s.commands = list.map(({ name, description = '', source = 'user', plugin = '' }) => ({ name, description, source, plugin }))
  s.commandsRefuse = typeof body?.refuse === 'string' ? body.refuse : ''
  s.commandsAt = now()
  send(res, 200, {})
}

const server = http.createServer(async (req, res) => {
  const url = new URL(req.url, 'http://stub')
  const path = url.pathname
  if (path === '/health') return send(res, 200, { ok: true })
  if (req.method === 'GET' && path === '/__stub/sessions') return send(res, 200, [...sessions.values(), ...killed.values()].map(inspect))
  if (req.method === 'PUT' && path === '/__stub/create-faults') {
    let faults
    try {
      faults = await readBody(req)
    } catch {
      return send(res, 400, { error: 'invalid JSON' })
    }
    return setCreateFaults(res, faults)
  }
  if (req.method === 'PUT' && path === '/__stub/branches') {
    let hook
    try {
      hook = await readBody(req)
    } catch {
      return send(res, 400, { error: 'invalid JSON' })
    }
    return setBranch(res, hook)
  }
  if (req.method === 'GET' && path === '/__stub/weaver') return send(res, 200, weaver)
  if (req.method === 'GET' && path === '/__stub/workspace-calls') return send(res, 200, workspaceCalls)
  if (req.method === 'POST' && (path === '/__stub/workspaces' || path === '/__stub/setups')) {
    let hook
    try {
      hook = await readBody(req)
    } catch {
      return send(res, 400, { error: 'invalid JSON' })
    }
    return path === '/__stub/workspaces' ? stubWorkspace(res, hook) : stubSetup(res, hook)
  }
  const hook = path.match(/^\/__stub\/sessions\/(\d+)\/mockup$/)
  if (hook && (req.method === 'PUT' || req.method === 'DELETE')) return stubMockup(req, res, Number(hook[1]))
  const flowsHook = path.match(/^\/__stub\/sessions\/(\d+)\/flows$/)
  if (flowsHook && (req.method === 'PUT' || req.method === 'DELETE')) return stubFlows(req, res, Number(flowsHook[1]))
  const diffHook = path.match(/^\/__stub\/sessions\/(\d+)\/diff$/)
  if (diffHook && (req.method === 'PUT' || req.method === 'DELETE')) return stubDiff(req, res, Number(diffHook[1]))
  const branchHook = path.match(/^\/__stub\/sessions\/(\d+)\/branch$/)
  if (branchHook && (req.method === 'PUT' || req.method === 'DELETE')) return stubBranch(req, res, Number(branchHook[1]))
  const jobsHook = path.match(/^\/__stub\/sessions\/(\d+)\/jobs$/)
  if (jobsHook && (req.method === 'PUT' || req.method === 'DELETE')) return stubJobs(req, res, Number(jobsHook[1]))
  const jobLogHook = path.match(/^\/__stub\/sessions\/(\d+)\/jobs\/(\d+)\/log$/)
  if (jobLogHook && req.method === 'POST') return stubJobLog(req, res, Number(jobLogHook[1]), Number(jobLogHook[2]))
  const landHook = path.match(/^\/__stub\/sessions\/(\d+)\/land$/)
  if (landHook && (req.method === 'PUT' || req.method === 'GET')) return stubLand(req, res, Number(landHook[1]))
  const pushHook = path.match(/^\/__stub\/sessions\/(\d+)\/push$/)
  if (pushHook && (req.method === 'PUT' || req.method === 'GET')) return stubPush(req, res, Number(pushHook[1]))
  const turnsHook = path.match(/^\/__stub\/sessions\/(\d+)\/turns$/)
  if (turnsHook && req.method === 'POST') return stubTurns(req, res, Number(turnsHook[1]))
  const stateHook = path.match(/^\/__stub\/sessions\/(\d+)\/state$/)
  if (stateHook && req.method === 'PUT') return stubState(req, res, Number(stateHook[1]))
  const deliverHook = path.match(/^\/__stub\/sessions\/(\d+)\/deliver$/)
  if (deliverHook && req.method === 'POST') return stubDeliver(req, res, Number(deliverHook[1]))
  const commandsHook = path.match(/^\/__stub\/sessions\/(\d+)\/commands$/)
  if (commandsHook && req.method === 'PUT') return stubCommands(req, res, Number(commandsHook[1]))
  if (!path.startsWith('/api/v1/')) return send(res, 404, { error: 'not found' })
  if (req.headers.authorization !== `Bearer ${TOKEN}`) return send(res, 401, { error: 'unknown integration token' })

  if (req.method === 'GET' && path === '/api/v1/integration/stream') return openStream(req, res)

  let body
  try {
    body = await readBody(req)
  } catch {
    return send(res, 400, { error: 'invalid JSON' })
  }

  if (req.method === 'GET' && path === '/api/v1/workspaces') return send(res, 200, WORKSPACES)
  if (req.method === 'GET' && path === '/api/v1/launch-defaults') return launchDefaults(res, url.searchParams)
  if (req.method === 'GET' && path === '/api/v1/sessions') return findSessions(res, url.searchParams)
  if (req.method === 'POST' && path === '/api/v1/sessions') return create(req, res, body)
  if (req.method === 'PUT' && path === '/api/v1/weaver') return connectWeaver(res, body)
  const weaverRepo = path.match(/^\/api\/v1\/weaver\/repositories\/([^/]+)\/(workspace|origin)$/)
  if (weaverRepo && req.method === 'PUT') {
    return weaverRepo[2] === 'workspace' ? ensureWorkspace(res, weaverRepo[1], body) : moveOrigin(res, weaverRepo[1], body)
  }

  const m = path.match(/^\/api\/v1\/sessions\/(\d+)(\/.*)?$/)
  if (!m) return send(res, 404, { error: 'not found' })
  const s = sessions.get(Number(m[1]))
  if (!s) return send(res, 404, { error: 'no such session' })
  const rest = m[2] ?? ''
  if (req.method === 'GET' && rest === '') return send(res, 200, view(s))
  if (req.method === 'GET' && rest === '/mockup/page') return mockupPage(res, s)
  if (req.method === 'GET' && rest === '/flow/doc') return flowDoc(res, s, url.searchParams)
  if (req.method === 'GET' && rest === '/commands') return commandsPage(res, s)
  if (req.method === 'GET' && rest === '/diff') return diffPage(res, s, url.searchParams)
  const jl = rest.match(/^\/jobs\/(\d+)\/log$/)
  if (req.method === 'GET' && jl) return jobLog(res, s, Number(jl[1]), url.searchParams)
  if (req.method === 'POST' && rest === '/land') return land(res, s, body)
  if (req.method === 'POST' && rest === '/push') return push(res, s)
  if (req.method === 'GET' && rest === '/turns') return turns(res, s, url.searchParams)
  if (req.method === 'POST' && rest === '/send') return sendMessage(res, s, body)
  if (req.method === 'POST' && rest === '/interrupt') return interrupt(res, s)
  const cancel = rest.match(/^\/messages\/([^/]+)\/cancel$/)
  if (req.method === 'POST' && cancel) return cancelMessage(res, s, decodeURIComponent(cancel[1]))
  const a = rest.match(/^\/asks\/([^/]+)\/answer$/)
  if (req.method === 'POST' && a) return answer(res, s, decodeURIComponent(a[1]), body)
  if (req.method === 'POST' && rest === '/resume') return resume(res, s)
  if (req.method === 'POST' && rest === '/pause') {
    s.status = 'Paused'
    s.group = 'paused'
    s.paused = true
    return send(res, 200, { notices: null })
  }
  if (req.method === 'GET' && rest === '/chats') return chats(res, s)
  if (req.method === 'GET' && rest === '/chats/archive') {
    res.writeHead(200, { 'Content-Type': 'application/zip', 'Content-Length': EMPTY_ZIP.length })
    return res.end(EMPTY_ZIP)
  }
  if (req.method === 'POST' && rest === '/kill') {
    sessions.delete(s.id)
    killed.set(s.id, s)
    return send(res, 200, { notices: null })
  }
  send(res, 404, { error: 'not found' })
})

server.listen(PORT, () => console.log(`loom stub listening on :${PORT}`))
