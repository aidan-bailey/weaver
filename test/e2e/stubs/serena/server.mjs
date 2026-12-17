// A minimal stand-in for the Serena supervisor in the E2E stack (spec
// docs/superpowers/specs/2026-12-13-code-intelligence-api-design.md, "E2E stub").
// Dependency-free on purpose. It checks the bearer token and answers like the
// supervisor in front of Serena, over plain-JSON MCP (streamable HTTP):
//   - POST /repos/<id>/mcp: `initialize` answers with an Mcp-Session-Id, a
//     notification (no id) answers 202, `tools/call` answers one text content
//     and isError; DELETE (closing the session) answers 200. Every one of
//     these answers for a ready repository carries X-Weaver-Commit.
//   - A repository the stub has no settings for is 404 {"error":"not found"}
//     (as the supervisor answers one it does not list); one whose state is not
//     `ready` is 503 {"error":"<state>"} with Retry-After: 10; a bad token is 401.
// Settings are per repository id, set by the spec (no auth):
//   PUT    /__stub/repos/<id> {state, commit, delay_ms?}  state is ready, starting, preparing,
//          error or unsupported; delay_ms holds every later tools/call that long before it answers
//   DELETE /__stub/repos/<id>                              the repository is unlisted
// Answers are the recordings of Serena 2.1.0 in ./answers (the API's own fixtures):
//   - find_symbol with name_path_pattern "/" (an overview) answers go-overview, each symbol's
//     relative_path set to the one asked for;
//   - find_symbol "Total" answers go-find-body (its body left out unless include_body), and any
//     other name answers [];
//   - find_referencing_symbols "Circle" answers go-references; any other name is a tool error, as
//     Serena answers a name it cannot find.
import crypto from 'node:crypto'
import fs from 'node:fs'
import http from 'node:http'

const PORT = Number(process.env.PORT || 9140)
const TOKEN = process.env.SERENA_TOKEN || 'e2e-serena-token'
const FIXTURE_FILE = 'pkg/shapes/shapes.go'

const answer = (name) =>
  JSON.parse(fs.readFileSync(new URL(`./answers/${name}.json`, import.meta.url), 'utf8')).text
const OVERVIEW = answer('go-overview')
const FIND_BODY = answer('go-find-body')
const REFERENCES = answer('go-references')

// id -> {state, commit, delay_ms}
const repos = new Map()

function toolResult(name, args) {
  if (name === 'find_symbol') {
    if (args.name_path_pattern === '/') {
      const symbols = JSON.parse(OVERVIEW).map((symbol) => ({ ...symbol, relative_path: args.relative_path || FIXTURE_FILE }))
      return { text: JSON.stringify(symbols), isError: false }
    }
    if (args.name_path_pattern === 'Total') {
      if (args.include_body) return { text: FIND_BODY, isError: false }
      const symbols = JSON.parse(FIND_BODY).map(({ body, ...rest }) => rest)
      return { text: JSON.stringify(symbols), isError: false }
    }
    return { text: '[]', isError: false }
  }
  if (name === 'find_referencing_symbols') {
    if (args.name_path === 'Circle') return { text: REFERENCES, isError: false }
    return {
      text: `Error executing tool find_referencing_symbols: ValueError: No symbol matching '${args.name_path}' found`,
      isError: true,
    }
  }
  return { text: `Error executing tool ${name}: unknown tool`, isError: true }
}

function send(res, status, body, headers = {}) {
  const payload = body === undefined ? '' : JSON.stringify(body)
  res.writeHead(status, { 'Content-Type': 'application/json', ...headers })
  res.end(payload)
}

function readBody(req) {
  return new Promise((resolve) => {
    const chunks = []
    req.on('data', (c) => chunks.push(c))
    req.on('end', () => resolve(Buffer.concat(chunks).toString('utf8')))
  })
}

async function control(req, res, id) {
  if (req.method === 'PUT') {
    let cfg
    try {
      cfg = JSON.parse(await readBody(req))
    } catch {
      return send(res, 400, { error: 'invalid body' })
    }
    repos.set(id, { state: cfg.state || 'ready', commit: cfg.commit || '', delay_ms: Number(cfg.delay_ms || 0) })
    return send(res, 200, repos.get(id))
  }
  if (req.method === 'DELETE') {
    repos.delete(id)
    return send(res, 200, { ok: true })
  }
  return send(res, 405, { error: 'method not allowed' })
}

async function mcp(req, res, cfg) {
  const commit = { 'X-Weaver-Commit': cfg.commit }
  if (req.method === 'DELETE') return send(res, 200, { ok: true }, commit)
  if (req.method !== 'POST') return send(res, 405, { error: 'method not allowed' })
  let msg
  try {
    msg = JSON.parse(await readBody(req))
  } catch {
    return send(res, 400, { error: 'invalid body' })
  }
  if (msg.id === undefined || msg.id === null) {
    res.writeHead(202, commit)
    return res.end()
  }
  const reply = (result) => send(res, 200, { jsonrpc: '2.0', id: msg.id, result }, commit)
  switch (msg.method) {
    case 'initialize':
      res.setHeader('Mcp-Session-Id', crypto.randomUUID())
      return reply({
        protocolVersion: msg.params?.protocolVersion,
        capabilities: { tools: {} },
        serverInfo: { name: 'serena-stub', version: '2.1.0' },
      })
    case 'ping':
      return reply({})
    case 'tools/call': {
      const { text, isError } = toolResult(msg.params?.name, msg.params?.arguments || {})
      const done = () => reply({ content: [{ type: 'text', text }], isError })
      return cfg.delay_ms > 0 ? setTimeout(done, cfg.delay_ms) : done()
    }
    default:
      return send(res, 200, { jsonrpc: '2.0', id: msg.id, error: { code: -32601, message: 'method not found' } }, commit)
  }
}

http
  .createServer(async (req, res) => {
    const url = new URL(req.url, 'http://stub')
    if (url.pathname === '/health') return send(res, 200, { ok: true })
    const ctl = url.pathname.match(/^\/__stub\/repos\/([^/]+)$/)
    if (ctl) return control(req, res, ctl[1])
    if (req.headers.authorization !== `Bearer ${TOKEN}`) return send(res, 401, { error: 'unauthorized' })
    const m = url.pathname.match(/^\/repos\/([^/]+)\/mcp$/)
    const cfg = m && repos.get(m[1])
    if (!cfg) return send(res, 404, { error: 'not found' })
    if (cfg.state !== 'ready') return send(res, 503, { error: cfg.state }, { 'Retry-After': '10' })
    return mcp(req, res, cfg)
  })
  .listen(PORT, () => console.log(`serena stub listening on ${PORT}`))
