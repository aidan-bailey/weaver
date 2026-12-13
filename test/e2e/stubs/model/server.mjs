// A minimal stand-in for the model provider in the E2E stack (the Weaver API calls
// POST {base_url}/v1/messages, the Anthropic Messages API, to judge whether an item chat's
// agent waits on the user: api/internal/attention, api/internal/modelprovider). Dependency-free
// on purpose.
// The judge sends one user message whose text is a JSON object with the agent's `last_message`.
// The stub answers a structured-output Messages response: verdict "needs_you" when that message
// contains a "?", else "done". It records each call's output_config.effort and last_message:
//   GET /__stub/calls   what the stub was asked, in order
//   POST /__stub/reset  forgets them
import http from 'node:http'

const PORT = Number(process.env.PORT || 8080)

let calls = []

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

function messages(res, raw) {
  let body
  try {
    body = JSON.parse(raw)
  } catch {
    return send(res, 400, { type: 'error', error: { type: 'invalid_request_error', message: 'invalid JSON' } })
  }
  let input
  try {
    input = JSON.parse(userText(body))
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
    if (req.method === 'POST' && path === '/__stub/reset') {
      calls = []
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
