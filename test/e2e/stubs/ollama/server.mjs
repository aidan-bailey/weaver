// A minimal stand-in for Ollama's embeddings endpoint in the E2E stack (the Weaver API and
// worker call POST /api/embed: api/internal/service/embedding.go). Dependency-free on purpose.
// Only GET / and POST /api/embed exist. There is no /api/tags on purpose: the server probes
// it to decide `ollama_available`, so a 404 keeps that false and the work-item semantic
// search switch disabled, which tests/admin/semantic-search.spec.ts relies on.
// A text's vector is deterministic and needs no model: each lowercase alphanumeric token adds
// weight to one dimension, and the sum is L2-normalized. Tokens of one concept group
// (docker/containers, postgres/database) share a dimension with weight 4, so texts about the
// same concept have a high cosine without sharing a word; any other token lands on a dimension
// from 16 up, picked by its hash, with weight 1.
import crypto from 'node:crypto'
import http from 'node:http'

const PORT = Number(process.env.PORT || 11434)
const DIMS = 768
const GROUPS = [
  ['docker', 'containers', 'container', 'podman'],
  ['postgres', 'database', 'databases', 'db'],
]

function embed(text) {
  const vec = new Array(DIMS).fill(0)
  const tokens = text.toLowerCase().split(/[^a-z0-9]+/).filter(Boolean)
  for (const token of tokens) {
    const group = GROUPS.findIndex((g) => g.includes(token))
    if (group >= 0) {
      vec[group] += 4
    } else {
      const h = crypto.createHash('sha256').update(token).digest().readUInt32BE(0)
      vec[16 + (h % (DIMS - 16))] += 1
    }
  }
  // No tokens would leave a zero vector, whose cosine is undefined.
  if (tokens.length === 0) vec[DIMS - 1] = 1
  const norm = Math.sqrt(vec.reduce((s, x) => s + x * x, 0))
  return vec.map((x) => x / norm)
}

function send(res, status, body, type = 'application/json') {
  res.writeHead(status, { 'Content-Type': type })
  res.end(typeof body === 'string' ? body : JSON.stringify(body))
}

http
  .createServer((req, res) => {
    const path = (req.url || '').split('?')[0]
    if (req.method === 'GET' && path === '/') return send(res, 200, 'Ollama is running', 'text/plain')
    if (req.method === 'POST' && path === '/api/embed') {
      const chunks = []
      req.on('data', (c) => chunks.push(c))
      req.on('end', () => {
        let body
        try {
          body = JSON.parse(Buffer.concat(chunks).toString('utf8'))
        } catch {
          return send(res, 400, { error: 'invalid JSON' })
        }
        const input = body.input
        const texts = typeof input === 'string' ? [input] : input
        if (!Array.isArray(texts) || !texts.every((t) => typeof t === 'string')) {
          return send(res, 400, { error: 'input must be a string or an array of strings' })
        }
        send(res, 200, { model: body.model, embeddings: texts.map(embed) })
      })
      return
    }
    send(res, 404, { error: 'not found' })
  })
  .listen(PORT, () => console.log(`ollama stub listening on ${PORT}`))
