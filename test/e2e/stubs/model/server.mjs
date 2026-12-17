// A minimal stand-in for the model provider in the E2E stack (the Weaver API calls
// POST {base_url}/v1/messages, the Anthropic Messages API, to judge whether an item chat's
// agent waits on the user: api/internal/attention, api/internal/modelprovider; and to check an
// item against its nearest items: api/internal/service/item_check_input.go). Dependency-free
// on purpose.
// The judge sends one user message whose text is a JSON object with the agent's `last_message`.
// The stub answers a structured-output Messages response: verdict "needs_you" when that message
// contains a "?", else "done". It records each call's output_config.effort and last_message:
//   GET /__stub/calls         what the judge was asked, in order
//   POST /__stub/reset        forgets them, and the item checks below
// An item check sends one user message whose text starts `<item>`: the subject item's block, then
// a `<candidate>` block per nearest item. The stub answers `{"findings": [...]}`, one finding for
// each line of the subject's block of the form
//   stub-finding: <kind> <DISPLAY-ID of a candidate> <confidence>
// (a `self_stale` finding names the subject itself), with the titles as its two statements. It
// records `{ subject, findings }` per check:
//   GET /__stub/item-checks   what the stub was asked to check, in order
import http from 'node:http'

const PORT = Number(process.env.PORT || 8080)

let calls = []
let itemChecks = []

function send(res, status, body, type = 'application/json') {
  res.writeHead(status, { 'Content-Type': type })
  res.end(typeof body === 'string' ? body : JSON.stringify(body))
}

// The text of the request's last user message, whether its content is a string or content blocks.
function userText(body) {
  const messages = Array.isArray(body.messages) ? body.messages : []
  const content = messages.filter((m) => m.role === 'user').at(-1)?.content
  if (typeof content === 'string') return content
  if (Array.isArray(content)) return content.map((b) => (b.type === 'text' ? b.text : '')).join('')
  return ''
}

const FINDING_LINE = /^stub-finding: (duplicate|overlap|conflict|stale|self_stale) ([A-Z][A-Z0-9]*-\d+) (high|medium|low)$/

// The value of the block's `Title: ` line.
function titleOf(block) {
  const line = block.split('\n').find((l) => l.startsWith('Title: '))
  return line ? line.slice('Title: '.length) : ''
}

// Answer an item check (text starting `<item>`) from the `stub-finding:` lines of the subject.
function itemCheck(res, body, text) {
  const end = text.indexOf('</item>')
  const subjectBlock = text.slice('<item>'.length, end < 0 ? undefined : end).trim()
  const subject = subjectBlock.split('\n')[0].split(' ')[0]
  const candidates = [...text.matchAll(/<candidate>([\s\S]*?)<\/candidate>/g)].map((m) => m[1].trim())
  const itemStatement = titleOf(subjectBlock)
  const findings = []
  for (const line of subjectBlock.split('\n')) {
    const m = FINDING_LINE.exec(line)
    if (!m) continue
    const [, kind, otherID, confidence] = m
    // A block opens `<DISPLAY-ID> (<type>, ...`, so compare the whole ID: `X-1` is a prefix of `X-12`.
    const candidate = candidates.find((c) => c.split(' ')[0] === otherID)
    findings.push({
      other: Number(otherID.slice(otherID.lastIndexOf('-') + 1)),
      kind,
      item_statement: itemStatement,
      other_statement: kind === 'self_stale' || !candidate ? itemStatement : titleOf(candidate),
      explanation: `stub ${kind}: ${subject} and ${otherID}`,
      confidence,
    })
  }
  itemChecks.push({ subject, findings: findings.length })
  send(res, 200, {
    id: 'msg_stub',
    type: 'message',
    role: 'assistant',
    model: body.model,
    content: [{ type: 'text', text: JSON.stringify({ findings }) }],
    stop_reason: 'end_turn',
    stop_sequence: null,
    usage: { input_tokens: 12, output_tokens: 7 },
  })
}

function messages(res, raw) {
  let body
  try {
    body = JSON.parse(raw)
  } catch {
    return send(res, 400, { type: 'error', error: { type: 'invalid_request_error', message: 'invalid JSON' } })
  }
  const text = userText(body)
  if (text.startsWith('<item>')) return itemCheck(res, body, text)
  let input
  try {
    input = JSON.parse(text)
  } catch {
    return send(res, 400, { type: 'error', error: { type: 'invalid_request_error', message: 'the user message is not JSON' } })
  }
  const lastMessage = typeof input.last_message === 'string' ? input.last_message : ''
  calls.push({ effort: body.output_config?.effort ?? '', last_message: lastMessage })
  const answer = lastMessage.includes('?')
    ? { verdict: 'needs_you', gist: "answer the stub's question" }
    : { verdict: 'done', gist: 'finished' }
  send(res, 200, {
    id: 'msg_stub',
    type: 'message',
    role: 'assistant',
    model: body.model,
    content: [{ type: 'text', text: JSON.stringify(answer) }],
    stop_reason: 'end_turn',
    stop_sequence: null,
    usage: { input_tokens: 12, output_tokens: 7 },
  })
}

http
  .createServer((req, res) => {
    const path = (req.url || '').split('?')[0]
    if (req.method === 'GET' && path === '/') return send(res, 200, 'Model stub is running', 'text/plain')
    if (req.method === 'GET' && path === '/__stub/calls') return send(res, 200, calls)
    if (req.method === 'GET' && path === '/__stub/item-checks') return send(res, 200, itemChecks)
    if (req.method === 'POST' && path === '/__stub/reset') {
      calls = []
      itemChecks = []
      return send(res, 200, { ok: true })
    }
    if (req.method === 'POST' && path === '/v1/messages') {
      const chunks = []
      req.on('data', (c) => chunks.push(c))
      req.on('end', () => messages(res, Buffer.concat(chunks).toString('utf8')))
      return
    }
    send(res, 404, { type: 'error', error: { type: 'not_found_error', message: 'not found' } })
  })
  .listen(PORT, () => console.log(`model stub listening on ${PORT}`))
