// A minimal stand-in for loom's integration API in the E2E stack (spec
// docs/superpowers/specs/2026-11-30-loom-integration-design.md, section 1).
// Dependency-free on purpose. It checks the bearer token the way loom does and
// answers like loom:
//   - one workspace, "weaver-e2e";
//   - a created session waits on one question (needs_you) until it is
//     answered, then it is your_turn; a reply adds a turn, and a reply of
//     exactly "[e2e] finish" finishes the session (your_turn, verdict done);
//   - an unknown session is 404, a closed ask 409, a taken title 409.
// GET /__stub/sessions (no auth) returns what Weaver sent, for assertions.
import http from 'node:http'

const PORT = Number(process.env.PORT || 7421)
const TOKEN = process.env.LOOM_TOKEN || 'e2e-loom-token'
const WORKSPACES = [{ name: 'weaver-e2e', label: 'Weaver E2E' }]
const QUESTION = {
  question: 'Which approach should I take?',
  header: 'Approach',
  multi: false,
  options: [
    { label: 'Small fix', description: 'Patch the redirect only' },
    { label: 'Rewrite', description: 'Redo the login flow' },
  ],
}

const sessions = new Map()
let nextId = 1001

const now = () => new Date().toISOString()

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
  return { kind: 'text', at: now(), blocks: [{ t: 'p', c: [{ t: 'text', v }] }] }
}

function addTurn(s, text, claudeSays) {
  s.turns.push({
    id: s.nextTurn, at: now(), from: 'you', name: '', text, cut: false, command: false, partial: false,
    items: [textItem(claudeSays)],
  })
  s.nextTurn += 100
}

// view is the Session object loom's GET /sessions/{id} sends (the fields Weaver reads, and a few more).
function view(s) {
  return {
    id: s.id, workspace: 1, title: s.title, branch: s.branch, group: s.group, label: s.title, status: s.status,
    since: s.since, wait: { reason: s.group === 'needs_you' ? 'Claude asked a question' : '', detail: '' },
    last_message: s.lastMessage, ahead: 0, behind: 0, parity_known: true, pr: null, account: '', agents: null,
    remote_url: '', asks: s.asks, claude: true, mockup: null, jobs: null, jobs_label: '', jobs_focus: 0,
    verdict: s.verdict, flows: null,
  }
}

function inspect(s) {
  return { id: s.id, title: s.title, status: s.status, group: s.group, created: s.created, answers: s.answers, replies: s.replies }
}

function create(res, body) {
  if (!body || typeof body.workspace !== 'string' || typeof body.title !== 'string' || typeof body.prompt !== 'string') {
    return send(res, 400, { error: 'workspace, title and prompt are required' })
  }
  if (!WORKSPACES.some((w) => w.name === body.workspace)) return send(res, 400, { error: `no workspace named ${body.workspace}` })
  if ([...body.title].length > 32) return send(res, 400, { error: 'title cannot be longer than 32 characters' })
  if ([...sessions.values()].some((s) => s.title === body.title)) {
    return send(res, 409, { error: `the workspace already holds a session titled ${body.title}` })
  }
  const id = nextId++
  const s = {
    id, title: body.title, branch: `agent/${id}`, status: 'Prompting', group: 'needs_you', verdict: 'needs_you',
    since: now(), lastMessage: 'Claude asked a question',
    asks: [{ id: 'ask-1', kind: 'question', agent: '', opened: now(), answering: false, questions: [QUESTION] }],
    turns: [], nextTurn: 100, created: body, answers: [], replies: [],
  }
  addTurn(s, body.prompt.split('\n')[0], 'I read the item and have a question before I start.')
  sessions.set(id, s)
  send(res, 201, { id, notices: null })
}

function turns(res, s, query) {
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
  send(res, 200, { notices: null })
}

function reply(res, s, body) {
  if (!body || typeof body.text !== 'string' || body.text.trim() === '') return send(res, 400, { error: 'text is required' })
  s.replies.push(body.text)
  if (body.text.trim() === '[e2e] finish') {
    addTurn(s, body.text, 'Finished: PR is up')
    s.status = 'Ready'
    s.group = 'your_turn'
    s.verdict = 'done'
    s.lastMessage = 'Finished: PR is up'
    return send(res, 200, { notices: null })
  }
  addTurn(s, body.text, `Noted: ${body.text}`)
  s.lastMessage = `Noted: ${body.text}`
  send(res, 200, { notices: null })
}

const server = http.createServer(async (req, res) => {
  const url = new URL(req.url, 'http://stub')
  const path = url.pathname
  if (path === '/health') return send(res, 200, { ok: true })
  if (req.method === 'GET' && path === '/__stub/sessions') return send(res, 200, [...sessions.values()].map(inspect))
  if (!path.startsWith('/api/v1/')) return send(res, 404, { error: 'not found' })
  if (req.headers.authorization !== `Bearer ${TOKEN}`) return send(res, 401, { error: 'unknown integration token' })

  let body
  try {
    body = await readBody(req)
  } catch {
    return send(res, 400, { error: 'invalid JSON' })
  }

  if (req.method === 'GET' && path === '/api/v1/workspaces') return send(res, 200, WORKSPACES)
  if (req.method === 'POST' && path === '/api/v1/sessions') return create(res, body)

  const m = path.match(/^\/api\/v1\/sessions\/(\d+)(\/.*)?$/)
  if (!m) return send(res, 404, { error: 'not found' })
  const s = sessions.get(Number(m[1]))
  if (!s) return send(res, 404, { error: 'no such session' })
  const rest = m[2] ?? ''
  if (req.method === 'GET' && rest === '') return send(res, 200, view(s))
  if (req.method === 'GET' && rest === '/turns') return turns(res, s, url.searchParams)
  if (req.method === 'POST' && rest === '/send') return reply(res, s, body)
  const a = rest.match(/^\/asks\/([^/]+)\/answer$/)
  if (req.method === 'POST' && a) return answer(res, s, decodeURIComponent(a[1]), body)
  if (req.method === 'POST' && rest === '/kill') {
    sessions.delete(s.id)
    return send(res, 200, { notices: null })
  }
  send(res, 404, { error: 'not found' })
})

server.listen(PORT, () => console.log(`loom stub listening on :${PORT}`))
