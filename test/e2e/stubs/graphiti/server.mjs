// A minimal stand-in for the Graphiti service (graphiti/, called by
// api/internal/graphiti/client.go) in the E2E stack. Dependency-free on purpose.
// It checks the bearer token and keeps one small fact graph per group, in memory, with
// no LLM: every line `- <subject>: <text>` outside a file's frontmatter is a fact.
//   Ingest: the episode joins every edge it states, creating the missing ones. A stated
//     fact expires an older, not yet expired edge with the same subject and other text, which
//     is how a newer file invalidates an older one. The result holds the stated edges and the
//     edges just expired, each with its full episode list. Ingesting a version again replaces
//     its earlier episode.
//   Remove: partitions the episode's edges as graphiti/app/graph.py does: an edge that keeps
//     other episodes is updated, one left with none is deleted.
//   Draft: drops the line `- <fact>` from the files, for `invalid` issues from every file and
//     for `duplicate` issues from every file but the first path alphabetically.
// GET /health and the /__stub routes need no token. GET /__stub/ingests?group= lists the
// version IDs ingested into a group; POST /__stub/reset forgets every group.
import crypto from 'node:crypto'
import http from 'node:http'

const PORT = Number(process.env.PORT || 7441)
const TOKEN = process.env.GRAPHITI_TOKEN || 'e2e-graphiti-token'
const GROUP = /^repo_[0-9a-f]{32}$/
const FACT_LINE = /^- ([^:]+): (.+)$/
const ROUTE = /^\/groups\/([^/]+)(\/episodes(?:\/([^/]+))?)?$/

// group → { episodes: Map<episodeId, versionId>, byVersion: Map<versionId, episodeId>,
//           edges: Map<uuid, edge> }. An edge is the wire Edge and nothing else.
const groups = new Map()

/** A v4-shaped UUID derived from `text`, so the same input always names the same node. */
function uuidOf(text) {
  const h = crypto.createHash('sha256').update(text).digest()
  h[6] = (h[6] & 0x0f) | 0x40
  h[8] = (h[8] & 0x3f) | 0x80
  const x = h.subarray(0, 16).toString('hex')
  return `${x.slice(0, 8)}-${x.slice(8, 12)}-${x.slice(12, 16)}-${x.slice(16, 20)}-${x.slice(20, 32)}`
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

function groupOf(name) {
  let g = groups.get(name)
  if (!g) {
    g = { episodes: new Map(), byVersion: new Map(), edges: new Map() }
    groups.set(name, g)
  }
  return g
}

/** The lines of `content` after its frontmatter, if it opens with one. */
function bodyLines(content) {
  const lines = content.split('\n')
  if (lines[0] === '---') {
    const end = lines.indexOf('---', 1)
    if (end !== -1) return lines.slice(end + 1)
  }
  return lines
}

/** The facts `content` states, as [line, subject, text]. */
function factsOf(content) {
  const out = []
  for (const line of bodyLines(content)) {
    const m = line.match(FACT_LINE)
    if (m) out.push([line, m[1], m[2]])
  }
  return out
}

/** Removes `episodeId` from the group's edges the way the real service does. */
function removeEpisode(g, episodeId) {
  const deleted = []
  const updated = []
  for (const edge of [...g.edges.values()]) {
    if (!edge.episodes.includes(episodeId)) continue
    edge.episodes = edge.episodes.filter((e) => e !== episodeId)
    if (edge.episodes.length > 0) {
      updated.push({ uuid: edge.uuid, episodes: [...edge.episodes] })
    } else {
      g.edges.delete(edge.uuid)
      deleted.push(edge.uuid)
    }
  }
  const versionId = g.episodes.get(episodeId)
  g.episodes.delete(episodeId)
  if (versionId !== undefined && g.byVersion.get(versionId) === episodeId) g.byVersion.delete(versionId)
  return { deleted_edges: deleted, updated_edges: updated }
}

function ingest(name, body) {
  const g = groupOf(name)
  const old = g.byVersion.get(body.version_id)
  if (old) removeEpisode(g, old)

  const episodeId = crypto.randomUUID()
  g.episodes.set(episodeId, body.version_id)
  g.byVersion.set(body.version_id, episodeId)
  const refTime = new Date(body.reference_time || Date.now())
  const now = new Date().toISOString()

  const stated = new Map()
  for (const [line, subject, text] of factsOf(body.content || '')) {
    const id = uuidOf(`${name}|${line}`)
    let edge = g.edges.get(id)
    if (!edge) {
      edge = {
        uuid: id,
        fact: `${subject}: ${text}`,
        name: 'STATES',
        source: { uuid: uuidOf(`${name}|${subject}`), name: subject },
        target: { uuid: uuidOf(`${name}|${text}`), name: text },
        valid_at: refTime.toISOString(),
        invalid_at: null,
        expired_at: null,
        episodes: [],
      }
      g.edges.set(id, edge)
    }
    // A fact stated again is valid again.
    edge.expired_at = null
    edge.invalid_at = null
    if (!edge.episodes.includes(episodeId)) edge.episodes.push(episodeId)
    stated.set(id, edge)
  }

  const expired = new Map()
  for (const s of stated.values()) {
    for (const other of g.edges.values()) {
      if (stated.has(other.uuid) || other.expired_at !== null) continue
      if (other.source.uuid !== s.source.uuid || other.target.uuid === s.target.uuid) continue
      if (new Date(other.valid_at) >= refTime) continue
      other.expired_at = now
      other.invalid_at = refTime.toISOString()
      expired.set(other.uuid, other)
    }
  }

  return { episode_id: episodeId, edges: [...stated.values(), ...expired.values()] }
}

function draft(body) {
  const files = new Map(body.files.map((f) => [f.path, f.content]))
  const paths = [...files.keys()].sort()
  const facts = []
  for (const issue of body.issues) {
    for (const f of issue.facts || []) {
      const line = `- ${f.fact}`
      const from = issue.kind === 'duplicate' ? paths.slice(1) : paths
      for (const path of from) {
        const lines = files.get(path).split('\n')
        const kept = lines.filter((l) => l !== line)
        if (kept.length !== lines.length) files.set(path, kept.join('\n'))
      }
      facts.push(f.fact)
    }
  }
  const changed = body.files.filter((f) => files.get(f.path) !== f.content)
  return {
    files: changed.map((f) => ({ path: f.path, content: files.get(f.path) })),
    reason: facts.map((f) => `Remove: ${f}`).join('\n'),
  }
}

const server = http.createServer(async (req, res) => {
  const url = new URL(req.url, 'http://stub')
  const path = url.pathname

  if (req.method === 'GET' && path === '/health') {
    return send(res, 200, { ok: true, falkordb: true, embedder: true, llm: true })
  }
  if (req.method === 'GET' && path === '/__stub/ingests') {
    const g = groups.get(url.searchParams.get('group') || '')
    return send(res, 200, { version_ids: g ? [...g.byVersion.keys()] : [] })
  }
  if (req.method === 'POST' && path === '/__stub/reset') {
    groups.clear()
    return send(res, 200, { ok: true })
  }

  if (req.headers.authorization !== `Bearer ${TOKEN}`) return send(res, 401, { error: 'unauthorized' })

  let body
  try {
    body = await readBody(req)
  } catch {
    return send(res, 400, { error: 'invalid_request' })
  }

  if (req.method === 'GET' && path === '/groups') {
    return send(res, 200, { groups: [...groups.keys()].sort() })
  }
  if (req.method === 'POST' && path === '/proposals/draft') {
    const ok =
      body &&
      Array.isArray(body.files) &&
      Array.isArray(body.issues) &&
      body.files.every((f) => typeof f.path === 'string' && typeof f.content === 'string')
    if (!ok) return send(res, 400, { error: 'invalid_request' })
    return send(res, 200, draft(body))
  }

  const m = path.match(ROUTE)
  if (!m) return send(res, 404, { error: 'not_found' })
  const name = decodeURIComponent(m[1])
  if (!GROUP.test(name)) return send(res, 400, { error: 'invalid_request' })
  const episodesPath = m[2] !== undefined
  const episodeId = m[3] === undefined ? undefined : decodeURIComponent(m[3])

  if (!episodesPath && req.method === 'DELETE') {
    groups.delete(name)
    return send(res, 200, { ok: true })
  }
  if (episodesPath && episodeId === undefined && req.method === 'POST') {
    if (!body || typeof body.version_id !== 'string' || body.version_id === '' || typeof body.content !== 'string') {
      return send(res, 400, { error: 'invalid_request' })
    }
    return send(res, 200, ingest(name, body))
  }
  if (episodeId !== undefined && req.method === 'DELETE') {
    const g = groups.get(name)
    if (!g || !g.episodes.has(episodeId)) return send(res, 404, { error: 'episode_not_found' })
    return send(res, 200, removeEpisode(g, episodeId))
  }
  return send(res, 404, { error: 'not_found' })
})

server.listen(PORT, () => console.log(`graphiti stub listening on ${PORT}`))
