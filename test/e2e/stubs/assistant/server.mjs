// A minimal stand-in for the AI assistant's runner (api/cmd/assistant, served by
// api/internal/assistant/runner/server.go) in the E2E stack. Dependency-free on
// purpose. It checks the bearer token and answers the runner API with a fixed
// epoch, playing one scripted turn per message instead of running Claude Code:
//   line started → session → tool_started/tool_finished get_items → text_delta "Looking" (the reply being
//   written) → text_done with the whole reply. During get_items it asks GET /api/v1/auth/me with the
//   conversation's Weaver key and records whose key it is. A message containing "close" asks for approval of
//   update_items (status Done; with the page's work item as its input when the page
//   context names one, else with no input, as for an input too large to send) and
//   waits; a message containing "ask me" replies "Which do you want, A or B?"; otherwise it
//   replies "Stub reply.". turn_done ends it.
//   A message containing "label set" asks approval of save_labels creating global size/XS and
//   editing size/S, and replies "Saved them." or "Left them."; one containing "drop label" asks
//   approval of delete kind label for size/XL, and replies "Deleted it." or "Left it.". Neither
//   calls the API: the card is what the spec checks.
//   A message containing "draft action" or "improve prompt" plays an agentic-workflow turn
//   against the workflow named in the turn's "Page: agentic actions for workflow" line,
//   acting with the conversation's key:
//     draft action    asks approval of save_transition_actions creating one action
//                     (start_session, new session, context title) on the first transition,
//                     naming the workflow and transition by name ("open -> started"), creates
//                     it if allowed and replies "Created it.", else "Left it.".
//     improve prompt  asks approval of save_transition_actions changing the prompt of the
//                     first action of the first transition, naming workflow and transition by
//                     ID, applies it with PATCH if allowed and replies "Updated it.", else
//                     "Left it.".
//   A message containing "create workflow <name>" or "drop transition" plays a save_workflow turn
//   (ADEVT-1055), acting with the conversation's key:
//     create workflow <name>  asks approval of save_workflow creating <name> with two statuses (open,
//                             done) and one transition, POSTs /admin/workflows if allowed and replies
//                             "Created it.", else "Left it.".
//     drop transition         on the page's workflow, asks approval of save_workflow removing its first
//                             transition and naming it in drops_actions_on; if allowed it PATCHes the
//                             workflow with the full status and transition lists less that one, as
//                             the real tool does (a PATCH with statuses and no transitions would wipe
//                             them all), and replies "Saved it.", else "Left it.". With "unreadable"
//                             in the message, the removal goes under the key Transitions, which the
//                             card can't read (the real tool refuses it): the stub then never PATCHes
//                             and replies "Refused it." if allowed, else "Left it.".
//   A turn whose text leads with <skill name="stub-run" …> plays a transition action's run
//   (the item comes from the page context): it asks approval of four calls in order, applies the
//   two the API allows with the conversation's key, and replies "Run done.":
//     1. update_items priority → high                  (allowed)
//     2. update_items status → done                    (refused: status)
//     3. add_comments editing an existing comment      (refused: comment edit)
//     4. add_comments a new comment "Stub run hand-off." (allowed)
//   A turn with no skill block whose text (after the page context) starts with "stub-run-prompt" plays
//   the same four calls: the run of an action that has a prompt and no skill (ADEVT-919).
//   A turn with no skill block whose text starts with "stub-run-other-item <REF>" plays, with the page's item as
//   its own, two add_comments calls (ADEVT-877): a new comment "Stub run hand-off." on the item REF (a display
//   ID such as PROJ-7), then the same on its own item, each applied only if the API allows it, and replies
//   "Run done.". Under the own_item rule the first is refused (reason other_item) and the second applied.
//   A skill block named "stub-run-fail" ends the turn with an error event (turn_failed) instead.
//   A skill block named "stub-run-hold" holds the turn (a running run) until POST /__stub/release,
//   then replies "Run done.".
//   A message containing "show screen" plays show_screen (ADEVT-875): it posts a screen to
//   POST /assistant/screens with the conversation's key, emits tool_started and tool_finished for
//   show_screen (summary: the title) and replies "Showed it."; if the API refuses the screen it
//   emits tool_finished with is_error and replies "Screen failed.". The screen is the title
//   "Pick a layout" with a fragment of two .option elements (data-choice a and b; each one's text is its h3, which is the pick's text), unless
//   POST /__stub/next-screen {title, html} (no auth) set the next one: it is used once.
//   After POST /__stub/hold-reply (no auth), the next turn that ends on a reply (the scripts above that reply with
//   text_done, not a run) holds it, as a slow turn does, until POST /__stub/release; then it replies and ends.
//   A message containing "hold tool" first says "Looking", a message of its own, then holds its get_items call open
//   until POST /__stub/release. Text ahead of a tool always ends (text_done) before tool_started, as Claude Code writes
//   it (api/internal/assistant/runner/testdata/turn_midturn_text_then_tool.jsonl), so a turn stopped in a tool has a
//   stopped text_done with no text.
//   A call that asks for approval is a tool like any other: tool_started, approval_requested, approval_resolved, what
//   the call does if allowed, then tool_finished (is_error when it was refused).
// Lines, as the runner follows them (api/internal/assistant/runner/lines.go). Each turn request is a line with an id;
// the same id again is accepted and not taken twice, also by the chat's next process: the answer then carries the line's
// `state` and `last_seq`, as GET /v1/conversations/<id>/lines/<line> does (state "" for a line never given, or one a
// process was still to read when it ended). With `steer` in the request a line is taken while a turn runs. It
// joins that turn at its next step, which is after the next tool_finished ("line" started comes then, and the turn's one
// reply answers both), or gets a turn of its own when the turn has no step left; turn_done says "busy" while one waits.
// Without `steer` it is a 409 turn_in_flight. POST /v1/conversations/<id>/interrupt {cancel_queued} stops the running
// turn, at any point of any script: with cancel_queued the lines that wait are cancelled, the running tool ends with
// is_error, a waiting approval is cancelled, then text_done and turn_done come with "stopped". The process stays, and a
// line that still waits runs next.
//   POST /__stub/steer {on:false} makes this an older runner, which has none of that: no "line" events, no "busy", no
//   `steer` in the status or the live list, 409 for any turn request while one runs, no interrupt or lines route, and no
//   tool events around an approval. POST /__stub/steer {on:true} or a reset turns it back.
//   POST /__stub/crash?conversation=<id> ends the chat's process as a crash of Claude Code does: error claude_crashed and
//   turn_done when a turn ran, then process_exited. The lines it had not read are forgotten.
//   POST /__stub/lose-answer takes the next turn request and cuts its connection in place of an answer, once.
//   Never played: an interrupt that ends in a kill, and `idle`, which the runner sends when a dropped line
//   leaves the process free with no turn_done to say so.
// The API's own events (user_message, waiting) are not the runner's, so the stub never sends them. Nor does it set the
// approval fields "auto", "reason" or "reason_params", which the API adds to the approvals of a run's turn.
// GET /__stub/turns (no auth) returns what Weaver sent, each line with whether it started
// a process; GET /__stub/lines?conversation=<id> returns the lines one chat was given, in order, each {line_id, text,
// steer, state} with state queued, started, ended, cancelled or forgotten; POST /__stub/reset forgets them (and a queued
// next-screen, reply hold or lost answer, and an older runner); GET /__stub/live lists the
// conversations with a running process; POST /__stub/release ends every hold (stub-run-hold runs, a held reply, a held tool). /v1/status reports an
// API key set, so the card's switch can be turned on, and lists the tool sets of
// api/internal/assistant/toolsets.go; each recorded turn carries its `toolset`. A turn naming a set outside
// them gets 400 {"error":"unknown_toolset"} before the conversation is looked at, as the runner's manager answers.
import { randomUUID } from 'node:crypto'
import http from 'node:http'

const PORT = Number(process.env.PORT || 7431)
const TOKEN = process.env.ASSISTANT_TOKEN || 'e2e-assistant-token'
const WEAVER_URL = (process.env.WEAVER_URL || 'http://api:8080').replace(/\/$/, '')
const EPOCH = 'stub-epoch'
const SESSION_ID = 'stub-session-1'
// The page context block's opening and closing lines (BuildPreamble in api/internal/service/assistant_preamble.go).
const PREAMBLE_START = '[Weaver page context: what the user is looking at]'
const PREAMBLE_END = '[End page context]'
// The runner's tool sets (api/internal/assistant/toolsets.go); a turn with none runs on `assistant`.
const TOOL_SETS = ['assistant', 'reader', 'author']
// The opening and closing lines of the blocks the API writes ahead of the person's words (tagBlockStart and
// picksBlockStart in api/internal/service/assistant_tags.go and assistant_picks.go).
const TAGS_START = '[Weaver tagged context: entities the user tagged in this message]'
const TAGS_END = '[End tagged context]'
const PICKS_START = '[Weaver screen picks: what the user clicked on screens you showed, oldest first]'
const PICKS_END = '[End screen picks]'
const WEB_URL = (process.env.WEAVER_WEB_URL || 'http://web:80').replace(/\/$/, '')
const HEARTBEAT_MS = 15000
// A reply wider than the panel: a many-column table with long cells, a long
// code line and a long unbroken URL, for the layout spec.
const WIDE_REPLY = [
  'Wide reply.',
  '',
  '| Key | Name | Description | Owner | Status | Repository |',
  '|---|---|---|---|---|---|',
  '| TF | Taskforce | ' + 'a-very-long-description-without-spaces-'.repeat(4) + ' | someone@example.test | active | https://git.example.test/' + 'x'.repeat(80) + ' |',
  '',
  '```',
  'const line = "' + 'y'.repeat(200) + '"',
  '```',
  '',
  'https://weaver.example.test/' + 'z'.repeat(150),
].join('\n')

// conversation id → { seq, events, subs, proc, past, pending }
// proc is the stand-in for a running claude process: { key, email, approveAll, gone, lines, turn, ended }. Its lines
// are the records of `turns` it was given, oldest first; turn is the one it plays, null between two; ended counts them.
// past is the lines of the processes before proc, but for those no turn read.
const convs = new Map()
let turns = []
let nextApproval = 1
let nextToolUse = 1
// POST /__stub/steer {on:false} clears it: the stub is then an older runner.
let steers = true
// POST /__stub/lose-answer sets it, for the next turn request.
let loseAnswer = false

// A line id the runner takes: a UUID in its plain form.
const LINE_ID = /^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$/

const isOver = (line) => line.state === 'ended' || line.state === 'cancelled'
/** Whether a line the process was given is not over. */
const isBusy = (proc) => proc.lines.some((l) => !isOver(l))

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

function conv(id) {
  let c = convs.get(id)
  if (!c) {
    c = { seq: 0, events: [], subs: new Set(), proc: null, past: [], pending: new Map() }
    convs.set(id, c)
  }
  return c
}

function frame(ev) {
  return `id: ${ev.seq}\nevent: ${ev.type}\ndata: ${JSON.stringify(ev)}\n\n`
}

function emit(c, ev) {
  c.seq++
  const full = { seq: c.seq, at: new Date().toISOString(), ...ev }
  c.events.push(full)
  for (const res of c.subs) res.write(frame(full))
}

// The start of every reply, as the text that streams, and all that a "hold tool" turn says before its tool.
const OPENING = 'Looking'

const tick = () => new Promise((r) => setTimeout(r, 20))

async function keyEmail(key) {
  try {
    const res = await fetch(`${WEAVER_URL}/api/v1/auth/me`, { headers: { Authorization: `Bearer ${key}` } })
    if (!res.ok) return `error ${res.status}`
    const body = await res.json()
    return body.data?.email ?? ''
  } catch (err) {
    return `error ${err.message}`
  }
}

// startLine marks a waiting line as taken in by the turn t.
function startLine(t, line) {
  line.state = 'started'
  line.key_email = t.proc.email
  if (steers) emit(t.c, { type: 'line', line_id: line.line_id, state: 'started' })
}

function startTool(t, tool, summary) {
  const id = `tu-${nextToolUse++}`
  t.tools.set(id, tool)
  emit(t.c, { type: 'tool_started', tool_use_id: id, tool, summary })
  return id
}

function endTool(t, id, failed) {
  const tool = t.tools.get(id)
  t.tools.delete(id)
  emit(t.c, { type: 'tool_finished', tool_use_id: id, tool, ...(failed && { is_error: true }) })
}

// finishTool ends a tool call of a turn that goes on: its next step takes in the lines that wait.
function finishTool(t, id, failed) {
  endTool(t, id, failed)
  for (const line of t.proc.lines) if (line.state === 'queued') startLine(t, line)
}

// What POST /__stub/release lets go of: a "stub-run-hold" run, a "hold tool" call, a reply POST /__stub/hold-reply held.
let held = []

// hold waits for POST /__stub/release, or for the end of the turn t.
function hold(t) {
  return new Promise((resolve) => held.push({ t, resolve }))
}

// letGo ends the holds `which` picks and returns how many there were.
function letGo(which) {
  const ending = held.filter(which)
  held = held.filter((h) => !which(h))
  for (const h of ending) h.resolve()
  return ending.length
}

// endTurn ends the turn t, and with it every line it took in.
function endTurn(t, stopped) {
  t.proc.turn = null
  t.proc.ended++
  for (const line of t.proc.lines) if (line.state === 'started') line.state = 'ended'
  emit(t.c, { type: 'turn_done', ...(stopped && { stopped: true }), ...(steers && isBusy(t.proc) && { busy: true }) })
}

// writeText streams the start of a message.
function writeText(t) {
  t.writing = OPENING
  emit(t.c, { type: 'text_delta', text: OPENING })
}

// endText ends the message being written with its whole text.
function endText(t, text) {
  t.writing = ''
  emit(t.c, { type: 'text_done', text })
}

// reply gives the turn's last text and ends it.
function reply(t, text) {
  if (!t.writing) writeText(t)
  endText(t, text)
  endTurn(t)
}

// callTool plays a call that asks for approval, running `apply` when it is allowed; it resolves to 'allowed', 'denied',
// or 'cancelled' when the turn ended first.
async function callTool(t, tool, summary, input, apply) {
  if (!t.alive()) return 'cancelled'
  const toolUse = steers ? startTool(t, tool, summary) : null
  const outcome = t.proc.approveAll ? 'allowed' : await askApproval(t, tool, summary, input)
  if (outcome === 'cancelled') return outcome
  let failed = outcome !== 'allowed'
  try {
    if (!failed && apply) await apply()
  } catch (err) {
    failed = true
    throw err
  } finally {
    if (toolUse !== null && t.alive()) finishTool(t, toolUse, failed)
  }
  return t.alive() ? outcome : 'cancelled'
}

// askApproval resolves to 'allowed', 'denied' or 'cancelled'.
function askApproval(t, tool, summary, input) {
  const { c } = t
  const id = `ap-${nextApproval++}`
  return new Promise((resolve) => {
    c.pending.set(id, resolve)
    emit(c, { type: 'approval_requested', approval_id: id, tool, summary, ...(input !== undefined && { input }) })
  })
}

// cancelApprovals closes every card that waits.
function cancelApprovals(c) {
  for (const [id, resolve] of c.pending) {
    emit(c, { type: 'approval_resolved', approval_id: id, outcome: 'cancelled' })
    resolve('cancelled')
  }
  c.pending.clear()
}

const WORKFLOW_PAGE = /Page: agentic actions for workflow ".*?" \(([0-9a-f-]{36})\)/
// The work item the page context names, qualified by namespace or not.
const ITEM_PAGE = /work item ((?:[a-z0-9-]+\/)?[A-Z][A-Z0-9]*-\d+)/

// weaverCall calls the Weaver API with the conversation's key and returns the response's data.
async function weaverCall(proc, method, path, body) {
  const res = await fetch(`${WEAVER_URL}/api/v1${path}`, {
    method,
    headers: { Authorization: `Bearer ${proc.key}`, ...(body !== undefined && { 'Content-Type': 'application/json' }) },
    ...(body !== undefined && { body: JSON.stringify(body) }),
  })
  if (!res.ok) throw new Error(`${method} ${path}: ${res.status} ${await res.text()}`)
  return res.status === 204 ? undefined : (await res.json()).data
}

// agenticWorkflowTurn plays the "draft action" and "improve prompt" scripts; it resolves to the reply, or null when the turn was cancelled.
async function agenticWorkflowTurn(t, text, draft) {
  const workflowId = text.match(WORKFLOW_PAGE)?.[1]
  if (!workflowId) return 'No agentic workflow page.'
  const workflow = await weaverCall(t.proc, 'GET', `/admin/workflows/${workflowId}`)
  const transition = workflow.transitions[0]
  const actionsPath = `/admin/workflows/${workflowId}/transitions/${transition.id}/actions`
  if (draft) {
    const created = {
      action_type: 'start_session',
      session_policy: 'new',
      context_fields: ['title'],
      prompt: 'Start work on {{display_id}}.',
    }
    const input = {
      workflow: workflow.name,
      transition: `${transition.from_status} -> ${transition.to_status}`,
      actions: [created],
    }
    const outcome = await callTool(t, 'save_transition_actions', 'save_transition_actions: 1 action', input, () =>
      weaverCall(t.proc, 'POST', actionsPath, created),
    )
    if (outcome === 'cancelled') return null
    return outcome === 'allowed' ? 'Created it.' : 'Left it.'
  }
  const action = (await weaverCall(t.proc, 'GET', actionsPath))[0]
  if (!action) return 'No action to improve.'
  const change = { id: action.id, prompt: 'Start work on {{display_id}} and report back.' }
  const input = { workflow: workflowId, transition: transition.id, actions: [change] }
  const outcome = await callTool(t, 'save_transition_actions', 'save_transition_actions: 1 action', input, () =>
    weaverCall(t.proc, 'PATCH', `${actionsPath}/${action.id}`, { prompt: change.prompt }),
  )
  if (outcome === 'cancelled') return null
  return outcome === 'allowed' ? 'Updated it.' : 'Left it.'
}

// workflowTurn plays the "create workflow" and "drop transition" scripts; it resolves to the reply, or null when the turn was cancelled.
async function workflowTurn(t, text, createdName) {
  if (createdName !== undefined) {
    const statuses = [
      { name: 'open', display_name: 'Open', category: 'todo' },
      { name: 'done', display_name: 'Done', category: 'done' },
    ]
    const transitions = [{ from: 'open', to: 'done' }]
    const input = { name: createdName, statuses, transitions }
    const outcome = await callTool(t, 'save_workflow', 'save_workflow: 2 statuses, 1 transition', input, () =>
      weaverCall(t.proc, 'POST', '/admin/workflows', {
        name: createdName,
        statuses: statuses.map((s, position) => ({ ...s, position })),
        transitions: transitions.map((tr) => ({ from_status: tr.from, to_status: tr.to })),
      }),
    )
    if (outcome === 'cancelled') return null
    return outcome === 'allowed' ? 'Created it.' : 'Left it.'
  }
  const workflowId = text.match(WORKFLOW_PAGE)?.[1]
  if (!workflowId) return 'No agentic workflow page.'
  const workflow = await weaverCall(t.proc, 'GET', `/admin/workflows/${workflowId}`)
  const [dropped, ...kept] = workflow.transitions
  if (!dropped) return 'No transition to drop.'
  const unreadable = /unreadable/i.test(text)
  const input = {
    workflow: workflow.name,
    [unreadable ? 'Transitions' : 'transitions']: [{ from: dropped.from_status, to: dropped.to_status, remove: true }],
    drops_actions_on: [`${dropped.from_status} -> ${dropped.to_status}`],
  }
  // The real tool refuses an input the card can't read, so an allowed one changes nothing.
  const save = async () => {
    if (unreadable) return
    await weaverCall(t.proc, 'PATCH', `/admin/workflows/${workflowId}`, {
      statuses: workflow.statuses.map((s) => ({
        name: s.name,
        display_name: s.display_name,
        category: s.category,
        position: s.position,
        color: s.color ?? null,
      })),
      transitions: kept.map((tr) => ({ from_status: tr.from_status, to_status: tr.to_status, name: tr.name ?? null })),
    })
  }
  const outcome = await callTool(t, 'save_workflow', 'save_workflow: 1 transition', input, save)
  if (outcome === 'cancelled') return null
  if (outcome !== 'allowed') return 'Left it.'
  return unreadable ? 'Refused it.' : 'Saved it.'
}

const RUN_COMMENT = 'Stub run hand-off.'
// A work item's display ID, optionally namespace-qualified, split into the API path's parts.
const DISPLAY_ID = /^(?:([a-z0-9-]+)\/)?([A-Z][A-Z0-9]*)-(\d+)$/

// The screen the "show screen" script posts: a fragment in the frame's own classes, two choices to click.
const DEFAULT_SCREEN = {
  title: 'Pick a layout',
  html: [
    '<h2>Pick a layout</h2>',
    '<div class="options">',
    '  <div class="option" data-choice="a" onclick="toggleSelect(this)"><h3>A · Inside</h3></div>',
    '  <div class="option" data-choice="b" onclick="toggleSelect(this)"><h3>B · Over</h3></div>',
    '</div>',
  ].join('\n'),
}
// What POST /__stub/next-screen set for the next "show screen" turn, once.
let nextScreen = null

// showScreenTurn plays the "show screen" script; it resolves to the reply, or null when the turn was cancelled.
async function showScreenTurn(t) {
  const screen = nextScreen ?? DEFAULT_SCREEN
  nextScreen = null
  // The summary the runner gives a screen (Summarize, api/internal/assistant/runner/summary.go) is its title.
  const toolUse = startTool(t, 'show_screen', screen.title)
  let reply = 'Showed it.'
  let failed = false
  try {
    await weaverCall(t.proc, 'POST', '/assistant/screens', { title: screen.title, html: screen.html })
  } catch {
    failed = true
    reply = 'Screen failed.'
  }
  if (!t.alive()) return null
  finishTool(t, toolUse, failed)
  return reply
}

// POST /__stub/hold-reply set it: the next turn that ends on a reply holds it until POST /__stub/release.
let holdNextReply = false

// runTurn plays the "stub-run" script, or with otherRef the "stub-run-other-item" one; it resolves to the reply,
// or null when the turn was cancelled.
async function runTurn(t, preamble, otherRef) {
  const item = preamble.match(ITEM_PAGE)?.[1]
  const id = item?.match(DISPLAY_ID)
  if (!id) return 'No work item page.'
  const pathOf = (m) => `/${m[1] ?? 'default'}/projects/${m[2]}/items/${m[3]}`
  const itemPath = pathOf(id)
  const comment = (ref, path) => ({
    tool: 'add_comments',
    input: { comments: [{ item: ref, body: RUN_COMMENT }] },
    apply: () => weaverCall(t.proc, 'POST', `${path}/comments`, { body: RUN_COMMENT }),
  })
  let steps
  if (otherRef) {
    const other = otherRef.match(DISPLAY_ID)
    if (!other) return 'No other item.'
    steps = [comment(otherRef, pathOf(other)), comment(item, itemPath)]
  } else {
    steps = [
      {
        tool: 'update_items',
        input: { updates: [{ items: [item], priority: 'high' }] },
        apply: () => weaverCall(t.proc, 'PATCH', itemPath, { priority: 'high' }),
      },
      { tool: 'update_items', input: { updates: [{ items: [item], status: 'done' }] } },
      {
        tool: 'add_comments',
        input: { edits: [{ item, comment_id: '00000000-0000-0000-0000-000000000000', body: 'x' }] },
      },
      comment(item, itemPath),
    ]
  }
  for (const step of steps) {
    if ((await callTool(t, step.tool, step.tool, step.input, step.apply)) === 'cancelled') return null
  }
  return 'Run done.'
}

// afterBlock drops the block from start to end that text opens with; text that doesn't open with start is the
// person's own words, kept whole even when they hold the end marker.
function afterBlock(text, start, end) {
  const lead = text.trimStart()
  if (!lead.startsWith(start)) return text
  const at = lead.indexOf(end)
  return at < 0 ? text : lead.slice(at + end.length)
}

// blockOf is the block from start up to its end marker that text opens with; '' when text doesn't open with start,
// by afterBlock's rule.
function blockOf(text, start, end) {
  const lead = text.trimStart()
  if (!lead.startsWith(start)) return ''
  const at = lead.indexOf(end)
  return at < 0 ? '' : lead.slice(0, at)
}

// playTurn plays the turn that `line` opens, until it ends by itself or is stopped.
async function playTurn(c, proc, line) {
  const text = line.text
  // A skill turn leads with its <skill …>…</skill> block, ahead of the page context: the trigger words match only what the person typed.
  const afterSkill = text.replace(/^<skill [^>]*>[\s\S]*?<\/skill>\s*/, '')
  // The page context opens the turn when the page sent one; a turn without it is the person's own words, whole.
  const afterPreamble = afterBlock(afterSkill, PREAMBLE_START, PREAMBLE_END)
  // A tagged message carries its tag block after the page context, ahead of the person's own words.
  const afterTags = afterBlock(afterPreamble, TAGS_START, TAGS_END)
  // Picks on screens the agent showed follow the tag block, so a turn of only picks has empty words.
  const userText = afterBlock(afterTags, PICKS_START, PICKS_END)
  await tick()
  if (proc.gone) return
  // tools are the calls that run now, by id, and writing is the text streamed of a message not ended yet. An await may outlive the turn: after each, alive() says whether it did.
  const t = { c, proc, tools: new Map(), writing: '', alive: () => proc.turn === t }
  proc.turn = t
  startLine(t, line)
  emit(c, { type: 'session', session_id: SESSION_ID })
  const holdsTool = /hold tool/i.test(userText)
  if (holdsTool) {
    writeText(t)
    endText(t, OPENING)
  }
  const toolUse = startTool(t, 'get_items', 'get_items')
  if (!proc.email) proc.email = await keyEmail(proc.key)
  line.key_email = proc.email
  if (t.alive() && holdsTool) await hold(t)
  if (!t.alive()) return
  finishTool(t, toolUse)
  const skill = text.match(/^<skill name="([^"]*)"/)?.[1]
  if (skill === 'stub-run-fail') {
    emit(c, { type: 'error', code: 'turn_failed' })
    return endTurn(t)
  }
  if (skill === 'stub-run-hold') {
    await hold(t)
    if (t.alive()) reply(t, 'Run done.')
    return
  }
  const otherRef = skill ? undefined : userText.trimStart().match(/^stub-run-other-item\s+(\S+)/)?.[1]
  if (skill === 'stub-run' || (!skill && userText.trimStart().startsWith('stub-run-prompt')) || otherRef) {
    const preamble = blockOf(afterSkill, PREAMBLE_START, PREAMBLE_END)
    let done
    try {
      done = await runTurn(t, preamble, otherRef)
    } catch (err) {
      done = `Stub error: ${err.message}`
    }
    if (done !== null && t.alive()) reply(t, done)
    return
  }
  let answer = 'Stub reply.'
  if (/table/i.test(userText)) answer = WIDE_REPLY
  // "link /some/path" replies with a link to that path on Weaver's web URL, as the agent builds them.
  const link = userText.match(/link (\/\S+)/)
  if (link) answer = `Here it is: [the item](${WEB_URL}${link[1]})`
  // "ask me" ends the turn on a question, which the model stub's judge reads as waiting on the person.
  if (/ask me/i.test(userText)) answer = 'Which do you want, A or B?'
  if (/close/i.test(userText)) {
    const preamble = blockOf(afterSkill, PREAMBLE_START, PREAMBLE_END)
    const item = preamble.match(ITEM_PAGE)?.[1]
    const input = item ? { updates: [{ items: [item], status: 'Done' }] } : undefined
    // The summary the runner gives a call on one item (Summarize, api/internal/assistant/runner/summary.go).
    const summary = item ? `update_items ${item}: status → Done` : 'update_items'
    const outcome = await callTool(t, 'update_items', summary, input)
    if (outcome === 'cancelled') return
    answer = outcome === 'allowed' ? 'Done, closed it.' : 'OK, left it.'
  }
  if (/show screen/i.test(userText)) {
    const done = await showScreenTurn(t)
    if (done === null) return
    answer = done
  }
  const createdName = userText.match(/create workflow (.+)/i)?.[1].trim()
  if (createdName !== undefined || /drop transition/i.test(userText)) {
    try {
      const done = await workflowTurn(t, text, createdName)
      if (done === null) return
      answer = done
    } catch (err) {
      answer = `Stub error: ${err.message}`
    }
  }
  // The summaries the runner gives these calls (Summarize, api/internal/assistant/runner/summary.go).
  if (/label set/i.test(userText)) {
    const input = {
      labels: [
        { name: 'size/XS', color: '#22c55e', description: 'One file, a few lines' },
        { label: 'size/S', color: '#84cc16' },
      ],
    }
    const outcome = await callTool(t, 'save_labels', 'save_labels: 2 labels, color, description, name', input)
    if (outcome === 'cancelled') return
    answer = outcome === 'allowed' ? 'Saved them.' : 'Left them.'
  }
  if (/drop label/i.test(userText)) {
    const input = { kind: 'label', targets: [{ label: 'size/XL' }] }
    const outcome = await callTool(t, 'delete', 'delete label: label → size/XL', input)
    if (outcome === 'cancelled') return
    answer = outcome === 'allowed' ? 'Deleted it.' : 'Left it.'
  }
  const draft = /draft action/i.test(userText)
  if (draft || /improve prompt/i.test(userText)) {
    try {
      const done = await agenticWorkflowTurn(t, text, draft)
      if (done === null) return
      answer = done
    } catch (err) {
      answer = `Stub error: ${err.message}`
    }
  }
  if (!t.alive()) return
  if (holdNextReply) {
    holdNextReply = false
    writeText(t)
    await hold(t)
    if (!t.alive()) return
  }
  reply(t, answer)
}

// play runs the process: a turn for each line that waits, until none does.
async function play(c, proc) {
  if (proc.playing) return
  proc.playing = true
  for (let line; (line = proc.lines.find((l) => l.state === 'queued')) && !proc.gone; ) await playTurn(c, proc, line)
  proc.playing = false
}

/** A line the chat was given, by its process or one before; not one that ended unread. */
const givenLine = (c, lineId) => [...(c?.proc?.lines ?? []), ...(c?.past ?? [])].find((l) => l.line_id === lineId)

// lineAnswer is what the runner says of a line: state "" for one it doesn't know.
function lineAnswer(c, lineId) {
  const line = givenLine(c, lineId)
  return { epoch: EPOCH, last_seq: c?.seq ?? 0, state: line?.state ?? '', after: line?.after ?? 0 }
}

// accept answers a turn request, unless POST /__stub/lose-answer has its answer lost.
function accept(res, body) {
  if (!loseAnswer) return send(res, 202, body)
  loseAnswer = false
  res.destroy()
}

function turn(res, id, body) {
  if (!body || typeof body.text !== 'string') return send(res, 400, { error: 'bad_body' })
  // An older runner reads neither of the two.
  const lineId = (steers && body.line_id) || ''
  const steer = steers && body.steer === true
  if (lineId && !LINE_ID.test(lineId)) return send(res, 400, { error: 'bad_body' })
  if (!TOOL_SETS.includes(body.toolset || 'assistant')) return send(res, 400, { error: 'unknown_toolset' })
  const c = conv(id)
  if (lineId && givenLine(c, lineId)) return accept(res, lineAnswer(c, lineId))
  if (c.proc && isBusy(c.proc) && !steer) return send(res, 409, { error: 'turn_in_flight' })
  const started = !c.proc
  if (!c.proc) {
    if (steer) return send(res, 404, { error: 'no_conversation' })
    if (!body.weaver_api_key) return send(res, 409, { error: 'key_required' })
    c.proc = { key: body.weaver_api_key, email: '', approveAll: false, gone: false, lines: [], turn: null, ended: 0, playing: false }
  }
  const line = {
    conversation_id: id,
    text: body.text,
    system_prompt: body.system_prompt ?? '',
    resume_session_id: body.resume_session_id ?? '',
    model: body.model ?? '',
    effort: body.effort ?? '',
    auth: body.auth ?? '',
    context7: body.context7 === true,
    toolset: body.toolset ?? '',
    started,
    key_email: '',
    line_id: lineId || randomUUID(),
    steer,
    state: 'queued',
    after: c.seq,
  }
  turns.push(line)
  c.proc.lines.push(line)
  accept(res, { epoch: EPOCH, after: line.after })
  play(c, c.proc)
}

// interrupt stops the running turn as Claude Code does: the lines that wait are dropped when it asks, the running tool
// ends, its approval is closed, and a message still being written ends with the text so far; with none, the stopped
// text_done has no text. The answer comes once the turn has ended.
async function interrupt(res, id, body) {
  if (!body) return send(res, 400, { error: 'bad_body' })
  const c = convs.get(id)
  const proc = c?.proc
  if (!proc || !isBusy(proc)) return send(res, 200, { interrupted: false })
  // A turn about to start is stopped once it has; one that ends meanwhile was the one to stop.
  const { ended } = proc
  while (!proc.gone && !proc.turn && proc.ended === ended) await tick()
  const t = proc.turn
  if (proc.gone || !t || proc.ended !== ended) return send(res, 200, { interrupted: false })
  const cancelled = []
  for (const line of proc.lines) {
    if (!body.cancel_queued || line.state !== 'queued') continue
    line.state = 'cancelled'
    cancelled.push(line.line_id)
    emit(c, { type: 'line', line_id: line.line_id, state: 'cancelled' })
  }
  for (const tool of [...t.tools.keys()]) endTool(t, tool, true)
  cancelApprovals(c)
  emit(c, { type: 'text_done', ...(t.writing && { text: t.writing }), stopped: true })
  endTurn(t, true)
  letGo((h) => h.t === t)
  send(res, 200, { interrupted: true, ...(cancelled.length > 0 && { cancelled }) })
}

function events(req, res, id, url) {
  const c = convs.get(id)
  if (!c || (!c.proc && c.events.length === 0)) return send(res, 404, { error: 'no_conversation' })
  const after = Number(url.searchParams.get('after') || 0)
  res.writeHead(200, { 'Content-Type': 'text/event-stream', 'Cache-Control': 'no-cache', Connection: 'keep-alive' })
  for (const ev of c.events) if (ev.seq > after) res.write(frame(ev))
  c.subs.add(res)
  const ping = setInterval(() => res.write(': ping\n\n'), HEARTBEAT_MS)
  req.on('close', () => {
    clearInterval(ping)
    c.subs.delete(res)
  })
}

function answer(res, convId, approvalId, body) {
  const c = convs.get(convId)
  const resolve = c?.pending.get(approvalId)
  if (!resolve) return send(res, 409, { error: 'approval_gone' })
  c.pending.delete(approvalId)
  if (body?.allow && body?.for_chat && c.proc) c.proc.approveAll = true
  const outcome = body?.allow ? 'allowed' : 'denied'
  emit(c, { type: 'approval_resolved', approval_id: approvalId, outcome })
  resolve(outcome)
  res.writeHead(204)
  res.end()
}

// endProcess ends the conversation's "process" the way the runner does: open approvals are cancelled, then
// process_exited. A crash with a turn running first says so, and ends the turn.
function endProcess(c, crashed) {
  const { proc } = c
  if (!proc) return
  const { turn } = proc
  proc.gone = true
  proc.turn = null
  if (crashed && isBusy(proc)) {
    emit(c, { type: 'error', code: 'claude_crashed' })
    emit(c, { type: 'turn_done' })
  }
  cancelApprovals(c)
  letGo((h) => h.t === turn)
  for (const line of proc.lines) {
    if (line.state === 'queued') line.state = 'forgotten'
    else if (line.state === 'started') line.state = 'ended'
  }
  c.past.push(...proc.lines.filter((l) => l.state !== 'forgotten'))
  c.proc = null
  emit(c, { type: 'process_exited' })
}

function stop(res, id) {
  const c = convs.get(id)
  if (c) endProcess(c, false)
  res.writeHead(204)
  res.end()
}

const server = http.createServer(async (req, res) => {
  const url = new URL(req.url, `http://localhost:${PORT}`)
  const path = url.pathname
  try {
    if (req.method === 'GET' && path === '/health') return send(res, 200, { ok: true })
    if (req.method === 'GET' && path === '/__stub/turns') return send(res, 200, turns)
    if (req.method === 'GET' && path === '/__stub/lines') {
      const given = turns.filter((l) => l.conversation_id === url.searchParams.get('conversation'))
      return send(res, 200, given.map(({ line_id, text, steer, state }) => ({ line_id, text, steer, state })))
    }
    if (req.method === 'GET' && path === '/__stub/live') {
      return send(res, 200, [...convs.entries()].filter(([, c]) => c.proc).map(([id]) => id))
    }
    if (req.method === 'POST' && path === '/__stub/release') {
      return send(res, 200, { released: letGo(() => true) })
    }
    if (req.method === 'POST' && path === '/__stub/hold-reply') {
      holdNextReply = true
      return send(res, 200, { ok: true })
    }
    if (req.method === 'POST' && path === '/__stub/steer') {
      const body = await readBody(req)
      if (typeof body?.on !== 'boolean') return send(res, 400, { error: 'bad_body' })
      steers = body.on
      return send(res, 200, { ok: true })
    }
    if (req.method === 'POST' && path === '/__stub/lose-answer') {
      loseAnswer = true
      return send(res, 200, { ok: true })
    }
    if (req.method === 'POST' && path === '/__stub/crash') {
      const c = convs.get(url.searchParams.get('conversation'))
      if (!c?.proc) return send(res, 404, { error: 'no_conversation' })
      endProcess(c, true)
      return send(res, 200, { ok: true })
    }
    if (req.method === 'POST' && path === '/__stub/next-screen') {
      const body = await readBody(req)
      if (typeof body?.title !== 'string' || typeof body?.html !== 'string') return send(res, 400, { error: 'bad_body' })
      nextScreen = { title: body.title, html: body.html }
      return send(res, 200, { ok: true })
    }
    if (req.method === 'POST' && path === '/__stub/reset') {
      turns = []
      nextScreen = null
      holdNextReply = false
      loseAnswer = false
      steers = true
      return send(res, 200, { ok: true })
    }
    if (!path.startsWith('/v1/')) return send(res, 404, { error: 'not_found' })
    if (req.headers.authorization !== `Bearer ${TOKEN}`) return send(res, 401, { error: 'unauthorized' })

    if (req.method === 'GET' && path === '/v1/status') {
      return send(res, 200, {
        signed_in: true,
        version: 'stub',
        model: process.env.ASSISTANT_MODEL || 'opus',
        effort: process.env.ASSISTANT_EFFORT || 'medium',
        api_key_set: true,
        context7_key_set: true,
        tool_sets: TOOL_SETS,
        ...(steers && { steer: true }),
      })
    }
    if (req.method === 'GET' && path === '/v1/conversations') {
      const live = [...convs.entries()]
        .filter(([, c]) => c.proc)
        .map(([conversation_id, c]) => ({
          conversation_id,
          last_seq: c.seq,
          turn_in_flight: isBusy(c.proc),
          ...(steers && { lines: c.proc.lines.map(({ line_id, state }) => ({ id: line_id, state })) }),
        }))
      return send(res, 200, { epoch: EPOCH, conversations: live, ...(steers && { steer: true }) })
    }
    const m = path.match(/^\/v1\/conversations\/([0-9a-f-]{36})(\/.*)?$/)
    if (!m) return send(res, 404, { error: 'not_found' })
    const [, convId, rest = ''] = m
    if (req.method === 'POST' && rest === '/turns') return turn(res, convId, await readBody(req))
    if (req.method === 'GET' && rest === '/events') return events(req, res, convId, url)
    const asked = req.method === 'GET' && rest.match(/^\/lines\/([^/]+)$/)
    if (asked || (req.method === 'POST' && rest === '/interrupt')) {
      if (steers && asked) {
        const lineId = asked[1].toLowerCase()
        if (!LINE_ID.test(lineId)) return send(res, 400, { error: 'bad_line' })
        return send(res, 200, lineAnswer(convs.get(convId), lineId))
      }
      if (steers) return await interrupt(res, convId, await readBody(req))
      // What chi's router answers for a route it doesn't have.
      res.writeHead(404, { 'Content-Type': 'text/plain; charset=utf-8' })
      return res.end('404 page not found\n')
    }
    const ap = rest.match(/^\/approvals\/([^/]+)$/)
    if (req.method === 'POST' && ap) return answer(res, convId, decodeURIComponent(ap[1]), await readBody(req))
    if (req.method === 'DELETE' && (rest === '' || rest === '/')) return stop(res, convId)
    return send(res, 404, { error: 'not_found' })
  } catch (err) {
    send(res, 400, { error: 'bad_body', detail: String(err) })
  }
})

server.listen(PORT, () => console.log(`assistant stub listening on :${PORT}`))
