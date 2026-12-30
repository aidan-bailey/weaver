// A minimal stand-in for the GitHub REST API in the E2E stack: one
// installation of the GitHub App ("weaver-e2e", id 4242) with three
// repositories, one private. It checks credentials the way GitHub does, so
// the API and worker are exercised end to end:
//   - App JWTs must be RS256, signed with the App key, issued by
//     GITHUB_APP_CLIENT_ID, unexpired and at most 10 minutes long;
//   - installation tokens must be ones it issued;
//   - a private repository without a token is a 404.
// It also serves a fixture git repository for the repository mirror (serveGit)
// issue fixtures for the issue sync (serveIssues), and Actions fixtures for
// the CI sync (serveActions).
// At start it writes the App's private key to KEY_FILE (a Compose volume the
// API and worker read), so no key is committed. Dependency-free on purpose.
import crypto from 'node:crypto'
import fs from 'node:fs'
import http from 'node:http'
import path from 'node:path'
import { spawn, execFile } from 'node:child_process'
import zlib from 'node:zlib'

const PORT = Number(process.env.PORT || 8090)
const KEY_FILE = process.env.KEY_FILE || '/keys/app.pem'
const CLIENT_ID = process.env.GITHUB_APP_CLIENT_ID || 'Iv1.e2e'
const INSTALLATION_ID = 4242
const OWNER = 'weaver-e2e'
const REPOS = [
  { name: 'api', description: 'E2E API service', private: false },
  { name: 'web', description: 'E2E web app', private: false },
  { name: 'secret', description: 'Private E2E repository', private: true },
]

function loadOrCreateKey() {
  if (!fs.existsSync(KEY_FILE)) {
    const { privateKey } = crypto.generateKeyPairSync('rsa', { modulusLength: 2048 })
    fs.mkdirSync(path.dirname(KEY_FILE), { recursive: true })
    fs.writeFileSync(KEY_FILE, privateKey.export({ type: 'pkcs1', format: 'pem' }), { mode: 0o644 })
  }
  return crypto.createPublicKey(fs.readFileSync(KEY_FILE))
}

const publicKey = loadOrCreateKey()
const issuedTokens = new Set()

function bearer(req) {
  const auth = req.headers.authorization || ''
  return auth.startsWith('Bearer ') ? auth.slice('Bearer '.length) : ''
}

function decodePart(part) {
  return JSON.parse(Buffer.from(part, 'base64url').toString('utf8'))
}

function validAppJWT(req) {
  const parts = bearer(req).split('.')
  if (parts.length !== 3) return false
  try {
    const header = decodePart(parts[0])
    const claims = decodePart(parts[1])
    const signed = crypto.verify('sha256', Buffer.from(`${parts[0]}.${parts[1]}`), publicKey, Buffer.from(parts[2], 'base64url'))
    const now = Math.floor(Date.now() / 1000)
    return header.alg === 'RS256' && signed && claims.iss === CLIENT_ID && claims.exp > now && claims.exp - claims.iat <= 660
  } catch {
    return false
  }
}

function validInstallationToken(req) {
  return issuedTokens.has(bearer(req))
}

function send(res, status, body) {
  res.writeHead(status, { 'Content-Type': 'application/json' })
  res.end(JSON.stringify(body))
}

function repoJSON(r) {
  return {
    full_name: `${OWNER}/${r.name}`,
    html_url: `https://github.com/${OWNER}/${r.name}`,
    description: r.description,
    private: r.private,
    archived: false,
  }
}

// FIXTURE_DIR holds bare repositories (test/e2e/fixtures/git/make-fixture.sh)
// served over git's dumb HTTP protocol at /git/<owner>/<repo>/<path>, where
// the E2E worker's /etc/gitconfig points https://github.com/. Every repository
// of OWNER maps to the one fixture, so specs can use unique names, except that a
// name starting with "merged-" maps to merged.git: the same repository with a
// merge of branch e2e/merged-work on main, one starting with "pulls-" to
// pulls.git: the same repository with a branch e2e/pull-work one commit ahead of main,
// and one starting with "graph-" to graph.git: the code graph's sample repository.
const FIXTURE_DIR = process.env.FIXTURE_DIR || '/fixtures'

function serveGit(res, owner, repo, rest) {
  const name = repo.toLowerCase()
  const prefixed = [['merged-', 'merged.git'], ['pulls-', 'pulls.git'], ['graph-', 'graph.git']].find(([p]) => name.startsWith(p))
  const bare = prefixed ? prefixed[1] : 'fixture.git'
  const root = path.join(FIXTURE_DIR, owner.toLowerCase(), bare)
  const file = path.normalize(path.join(root, rest))
  if (owner.toLowerCase() !== OWNER || !file.startsWith(root + path.sep)) return send(res, 404, notFound)
  fs.readFile(file, (err, data) => {
    if (err) return send(res, 404, notFound)
    res.writeHead(200, { 'Content-Type': 'application/octet-stream' })
    res.end(data)
  })
}

// Writable repositories, for the specs of Send to GitHub (repo-send.spec.ts).
// A repository of OWNER whose name starts with "send-" is served over git's smart
// HTTP protocol (git-upload-pack and git-receive-pack, by spawning git) from a
// copy of a fixture the stub makes on first use under SEND_DIR: fixture.git, or
// pulls.git for a name starting with "send-pulls-" (branch e2e/pull-work one
// commit ahead of main). A push needs a Basic credential, any value (401
// without one). A name starting with "send-denied-" answers 403 to
// git-receive-pack, its info/refs included, and still serves fetches.
// GET /__stub/git/<owner>/<name>/refs answers { "<refname>": "<commit>" } for
// the copy, so a spec reads what a push left there.
const SEND_REPO = /^send-/
const SEND_DENIED = /^send-denied-/
const SEND_NAME = /^send-[a-z0-9-]+$/
const SEND_DIR = process.env.SEND_DIR || '/tmp/send'
const SEND_SERVICES = new Set(['git-upload-pack', 'git-receive-pack'])

// The copy's directory, made on first use; null for a name that is not a safe
// send- repository of OWNER. A trailing ".git" is dropped, as a mirror that
// retries with the suffix asks for it.
function sendCopy(owner, repo) {
  const name = repo.toLowerCase().replace(/\.git$/, '')
  if (owner.toLowerCase() !== OWNER || !SEND_NAME.test(name)) return null
  const dir = path.join(SEND_DIR, `${name}.git`)
  if (!fs.existsSync(dir)) {
    const bare = name.startsWith('send-pulls-') ? 'pulls.git' : 'fixture.git'
    fs.mkdirSync(SEND_DIR, { recursive: true })
    const partial = `${dir}.${process.pid}.${Date.now()}.tmp`
    fs.cpSync(path.join(FIXTURE_DIR, OWNER, bare), partial, { recursive: true })
    try {
      fs.renameSync(partial, dir)
    } catch {
      fs.rmSync(partial, { recursive: true, force: true })
    }
  }
  return { name, dir }
}

const pktLine = (text) => Buffer.from((text.length + 4).toString(16).padStart(4, '0') + text)
const gitEnv = (protocol) => ({
  PATH: process.env.PATH,
  HOME: '/tmp',
  GIT_CONFIG_GLOBAL: '/dev/null',
  GIT_CONFIG_NOSYSTEM: '1',
  GIT_TERMINAL_PROMPT: '0',
  ...(protocol ? { GIT_PROTOCOL: protocol } : {}),
})

// Answers 401 for a push without a credential and 403 for a denied repository;
// returns true when it answered.
function refusePush(req, res, name, service) {
  if (service !== 'git-receive-pack') return false
  if (!/^Basic \S+/.test(req.headers.authorization || '')) {
    res.writeHead(401, { 'Content-Type': 'application/json', 'WWW-Authenticate': 'Basic realm="GitHub"' })
    res.end(JSON.stringify({ message: 'Requires authentication' }))
    return true
  }
  if (SEND_DENIED.test(name)) {
    send(res, 403, { message: 'Permission denied: the credential cannot write to this repository.' })
    return true
  }
  return false
}

function serveSendRefs(req, res, copy, service) {
  const protocol = String(req.headers['git-protocol'] || '')
  const v2 = /(^|:)version=2(:|$)/.test(protocol)
  const child = spawn('git', [service.slice(4), '--stateless-rpc', '--advertise-refs', copy.dir], { env: gitEnv(protocol) })
  res.writeHead(200, { 'Content-Type': `application/x-${service}-advertisement`, 'Cache-Control': 'no-cache' })
  if (!v2) res.write(Buffer.concat([pktLine(`# service=${service}\n`), Buffer.from('0000')]))
  child.stdout.pipe(res)
  child.stderr.on('data', (d) => console.error(`git ${service} ${copy.name}: ${d}`))
  child.on('error', () => res.end())
}

function serveSendRPC(req, res, copy, service) {
  const protocol = String(req.headers['git-protocol'] || '')
  const child = spawn('git', [service.slice(4), '--stateless-rpc', copy.dir], { env: gitEnv(protocol) })
  res.writeHead(200, { 'Content-Type': `application/x-${service}-result`, 'Cache-Control': 'no-cache' })
  child.stdout.pipe(res)
  child.stderr.on('data', (d) => console.error(`git ${service} ${copy.name}: ${d}`))
  child.on('error', () => res.end())
  const body = req.headers['content-encoding'] === 'gzip' ? req.pipe(zlib.createGunzip()) : req
  body.pipe(child.stdin)
  child.stdin.on('error', () => {})
}

function serveSendList(res, copy) {
  execFile('git', ['for-each-ref', '--format=%(refname) %(objectname)'], { cwd: copy.dir, env: gitEnv('') }, (err, out) => {
    if (err) return send(res, 500, { message: String(err) })
    const refs = {}
    for (const line of out.split('\n')) {
      const [ref, oid] = line.split(' ')
      if (ref && oid) refs[ref] = oid
    }
    send(res, 200, refs)
  })
}

// Pull requests, for the send-pulls-* repositories of OWNER (the ones whose copy
// is pulls.git, a branch e2e/pull-work one commit ahead of main), over the five
// requests Weaver's PullsClient sends: GET and POST /pulls, GET and PATCH
// /pulls/<n> and PUT /pulls/<n>/merge. Each needs a non-empty Bearer credential
// (401 without one) and answers the rate-limit headers the issue routes send.
//   - Numbers start at 101. A pull request's head.sha is read from the copy's
//     refs/heads/<head> on every answer, so a push that moves the branch changes
//     the pull request; updated_at moves forward on every change, strictly (a
//     change in the same millisecond as the last still gets a later time).
//   - POST answers 422 when an open pull request has the head (A pull request
//     already exists for weaver-e2e:<head>.) and when the head is already in
//     the base (No commits between <base> and <head>), 422 for a branch that
//     does not exist. PUT .../merge answers 409 when sha is not the head's
//     commit, 405 for a pull request that is not open, with a refusal set by
//     the hook, or whose merge conflicts, and else makes a real merge commit in
//     the copy (git merge-tree, commit-tree and update-ref on the base branch,
//     parents the old base tip and the head, message commit_title).
//   - GET /pulls lists with head=<owner>:<branch>, base and state (open by
//     default), newest first by sort=created (default) or sort=updated, and
//     answers an ETag over the body, 304 to a matching If-None-Match. As on
//     GitHub, the list rows leave out mergeable and mergeable_state; a single
//     read has them: true and clean, unless the hook set a state or the merge
//     would conflict.
// Hooks, no credential: PUT /__stub/pulls/<name>/<n> {state?: "open" | "closed",
// merge?: true, mergeable_state?: "dirty" | "blocked" | null, refuse_merge?:
// string | null} acts "on GitHub" (merge: true merges as the route does, with
// GitHub's default title), and GET /__stub/pulls/<name> answers { pulls, calls }
// for the pull requests and the requests the routes above received.
const PULL_REPO = /^send-pulls-/
const MERGEABLE_STATES = new Set(['dirty', 'blocked'])
const pullRepos = new Map()
let pullClock = 0

// A strictly increasing time in milliseconds: never the same twice, never back.
function pullNow() {
  pullClock = Math.max(Date.now(), pullClock + 1)
  return pullClock
}

const iso = (ms) => (ms === null ? null : new Date(ms).toISOString())

function pullRepo(name) {
  if (!pullRepos.has(name)) pullRepos.set(name, { next: 101, pulls: [], calls: [] })
  return pullRepos.get(name)
}

// One request at a time, so a merge's git steps never interleave with another's.
let pullChain = Promise.resolve()
function serially(fn) {
  const run = pullChain.then(fn)
  pullChain = run.catch(() => {})
  return run
}

function runGit(copy, args, env = {}) {
  return new Promise((resolve) => {
    execFile('git', args, { cwd: copy.dir, env: { ...gitEnv(''), ...env } }, (err, stdout, stderr) => {
      resolve({ code: err ? (typeof err.code === 'number' ? err.code : 1) : 0, stdout: stdout.trim(), stderr: stderr.trim() })
    })
  })
}

// The commit of refs/heads/<branch> in the copy, or null.
async function branchCommit(copy, branch) {
  const r = await runGit(copy, ['rev-parse', '--verify', '--quiet', `refs/heads/${branch}^{commit}`])
  return r.code === 0 && r.stdout ? r.stdout : null
}

// Moves updated_at of each open pull request whose head branch has moved.
async function followHeads(copy, repo) {
  for (const p of repo.pulls) {
    if (p.state !== 'open') continue
    const sha = await branchCommit(copy, p.head)
    if (sha && sha !== p.headSha) {
      p.headSha = sha
      p.updated = pullNow()
    }
  }
}

// Whether merging the head into the base conflicts (git merge-tree exits 1).
async function conflicts(copy, base, head) {
  const r = await runGit(copy, ['merge-tree', '--write-tree', base, head])
  return r.code === 1
}

async function pullJSON(copy, name, p, single) {
  const out = {
    id: 5000000 + p.number,
    number: p.number,
    html_url: `https://github.com/${OWNER}/${name}/pull/${p.number}`,
    title: p.title,
    body: p.body,
    state: p.state,
    draft: false,
    user: ghUser,
    merged: p.merged,
    merged_at: iso(p.mergedAt),
    merge_commit_sha: p.mergeCommitSha,
    created_at: iso(p.created),
    updated_at: iso(p.updated),
    closed_at: p.state === 'closed' ? iso(p.closedAt) : null,
    head: { ref: p.head, label: `${OWNER}:${p.head}`, sha: p.headSha },
    base: { ref: p.base, label: `${OWNER}:${p.base}` },
  }
  if (!single) return out
  if (p.state !== 'open') {
    out.mergeable = null
    out.mergeable_state = 'unknown'
  } else if (p.mergeableState === 'dirty' || (!p.mergeableState && (await conflicts(copy, p.base, p.head)))) {
    out.mergeable = false
    out.mergeable_state = 'dirty'
  } else {
    out.mergeable = true
    out.mergeable_state = p.mergeableState || 'clean'
  }
  return out
}

function readJSONBody(req) {
  return new Promise((resolve) => {
    const chunks = []
    req.on('data', (c) => chunks.push(c))
    req.on('end', () => {
      const text = Buffer.concat(chunks).toString('utf8')
      if (!text) return resolve({})
      try {
        const v = JSON.parse(text)
        resolve(v && typeof v === 'object' ? v : null)
      } catch {
        resolve(null)
      }
    })
    req.on('error', () => resolve(null))
  })
}

// GitHub's shape of a refused write: message "Validation Failed" and the reason in errors.
const invalid = (message) => ({ message: 'Validation Failed', errors: [{ resource: 'PullRequest', code: 'custom', message }] })

// Merges pull request p into its base in the copy; returns the merge commit, or
// null when the merge conflicts or the branches are gone.
async function mergeInCopy(copy, p, title, message) {
  const base = await branchCommit(copy, p.base)
  const head = await branchCommit(copy, p.head)
  if (!base || !head) return null
  const tree = await runGit(copy, ['merge-tree', '--write-tree', base, head])
  if (tree.code !== 0) return null
  const who = { GIT_AUTHOR_NAME: 'GitHub', GIT_AUTHOR_EMAIL: 'noreply@github.com', GIT_COMMITTER_NAME: 'GitHub', GIT_COMMITTER_EMAIL: 'noreply@github.com' }
  const msg = ['-m', title, ...(message ? ['-m', message] : [])]
  const made = await runGit(copy, ['commit-tree', tree.stdout.split('\n')[0], '-p', base, '-p', head, ...msg], who)
  if (made.code !== 0) return null
  const moved = await runGit(copy, ['update-ref', `refs/heads/${p.base}`, made.stdout, base])
  if (moved.code !== 0) return null
  p.state = 'closed'
  p.merged = true
  p.headSha = head
  p.mergeCommitSha = made.stdout
  p.mergedAt = p.closedAt = p.updated = pullNow()
  return made.stdout
}

const defaultMergeTitle = (p) => `Merge pull request #${p.number} from ${OWNER}/${p.head}`

async function servePulls(req, res, url, pathname, match) {
  const [, owner, repoName, numberText] = match
  const name = repoName.toLowerCase()
  const headers = { 'Content-Type': 'application/json', 'X-RateLimit-Remaining': '4999', 'X-RateLimit-Reset': String(Math.floor(Date.now() / 1000) + 3600) }
  const json = (status, body, extra = {}) => {
    res.writeHead(status, { ...headers, ...extra })
    res.end(JSON.stringify(body))
  }
  if (!bearer(req)) return json(401, { message: 'Requires authentication' })
  const copy = sendCopy(owner, repoName)
  if (!copy) return json(404, notFound)
  const body = req.method === 'GET' ? {} : await readJSONBody(req)
  if (body === null) return json(400, { message: 'Problems parsing JSON' })
  const repo = pullRepo(name)
  repo.calls.push({ method: req.method, path: pathname, query: url.search, body: req.method === 'GET' ? null : body })

  await followHeads(copy, repo)
  const number = numberText === undefined ? null : Number(numberText)
  const p = number === null ? null : repo.pulls.find((x) => x.number === number)
  if (number !== null && !p) return json(404, notFound)

  if (number === null && req.method === 'GET') {
    const state = url.searchParams.get('state') || 'open'
    const head = url.searchParams.get('head')
    const base = url.searchParams.get('base')
    const key = url.searchParams.get('sort') === 'updated' ? 'updated' : 'created'
    const dir = url.searchParams.get('direction') === 'asc' ? 1 : -1
    const perPage = Math.min(100, Math.max(1, Number(url.searchParams.get('per_page')) || 30))
    const rows = repo.pulls
      .filter((x) => state === 'all' || (state === 'open' ? x.state === 'open' : state === 'closed' && x.state === 'closed'))
      .filter((x) => !head || `${OWNER}:${x.head}` === head)
      .filter((x) => !base || x.base === base)
      .sort((a, b) => dir * (a[key] - b[key]) || dir * (a.number - b.number))
      .slice(0, perPage)
    const list = []
    for (const x of rows) list.push(await pullJSON(copy, name, x, false))
    const text = JSON.stringify(list)
    const etag = `"pulls-${crypto.createHash('sha1').update(text).digest('hex').slice(0, 20)}"`
    if (req.headers['if-none-match'] === etag) {
      res.writeHead(304, { ...headers, ETag: etag })
      return res.end()
    }
    res.writeHead(200, { ...headers, ETag: etag })
    return res.end(text)
  }

  if (number === null && req.method === 'POST') {
    const title = typeof body.title === 'string' ? body.title.trim() : ''
    if (!title) return json(422, invalid('title is missing'))
    const head = String(body.head || '').replace(new RegExp(`^${OWNER}:`, 'i'), '')
    const base = String(body.base || '')
    const headSha = head && !head.includes(':') ? await branchCommit(copy, head) : null
    const baseSha = base ? await branchCommit(copy, base) : null
    if (!headSha) return json(422, invalid(`head ${body.head} is invalid`))
    if (!baseSha) return json(422, invalid(`base ${body.base} is invalid`))
    if (repo.pulls.some((x) => x.state === 'open' && x.head === head)) return json(422, invalid(`A pull request already exists for ${OWNER}:${head}.`))
    if ((await runGit(copy, ['merge-base', '--is-ancestor', headSha, baseSha])).code === 0) return json(422, invalid(`No commits between ${base} and ${head}`))
    const now = pullNow()
    const created = { number: repo.next++, title, body: typeof body.body === 'string' ? body.body : '', head, base, headSha, state: 'open', merged: false, mergedAt: null, mergeCommitSha: null, closedAt: null, created: now, updated: now, mergeableState: null, refuseMerge: null }
    repo.pulls.push(created)
    return json(201, await pullJSON(copy, name, created, true))
  }

  if (req.method === 'GET') return json(200, await pullJSON(copy, name, p, true))

  if (req.method === 'PATCH') {
    let changed = false
    if (body.state !== undefined && !['open', 'closed'].includes(body.state)) return json(422, invalid(`state ${body.state} is invalid`))
    if (body.title !== undefined && (typeof body.title !== 'string' || !body.title.trim())) return json(422, invalid('title is invalid'))
    if (body.state === 'open' && p.state === 'closed') {
      if (p.merged) return json(422, invalid('Cannot reopen a merged pull request'))
      if (repo.pulls.some((x) => x.state === 'open' && x.head === p.head)) return json(422, invalid(`A pull request already exists for ${OWNER}:${p.head}.`))
      p.state = 'open'
      p.closedAt = null
      changed = true
    } else if (body.state === 'closed' && p.state === 'open') {
      p.state = 'closed'
      p.closedAt = pullNow()
      changed = true
    }
    if (typeof body.title === 'string' && body.title !== p.title) {
      p.title = body.title
      changed = true
    }
    if (typeof body.body === 'string' && body.body !== p.body) {
      p.body = body.body
      changed = true
    }
    if (changed) p.updated = pullNow()
    return json(200, await pullJSON(copy, name, p, true))
  }

  // PUT .../merge
  if (p.state !== 'open') return json(405, { message: 'Pull Request is not mergeable' })
  if (body.sha !== undefined && body.sha !== p.headSha) return json(409, { message: 'Head branch was modified. Review and try the merge again.' })
  if (body.merge_method !== undefined && body.merge_method !== 'merge') return json(405, { message: 'Merge method not allowed' })
  if (p.refuseMerge) return json(405, { message: p.refuseMerge })
  const sha = await mergeInCopy(copy, p, body.commit_title || defaultMergeTitle(p), body.commit_message)
  if (!sha) return json(405, { message: 'Pull Request is not mergeable' })
  return json(200, { sha, merged: true, message: 'Pull Request successfully merged' })
}

// The hooks: act on a pull request "on GitHub", and show what the routes saw.
async function servePullHooks(req, res, match) {
  const name = match[1].toLowerCase()
  const number = match[2] === undefined ? null : Number(match[2])
  const copy = sendCopy(OWNER, name)
  if (!copy) return send(res, 404, notFound)
  const repo = pullRepo(name)
  await followHeads(copy, repo)
  if (number === null) {
    const pulls = []
    for (const p of repo.pulls) pulls.push({ ...(await pullJSON(copy, name, p, true)), refuse_merge: p.refuseMerge })
    return send(res, 200, { pulls, calls: repo.calls })
  }
  const p = repo.pulls.find((x) => x.number === number)
  if (!p) return send(res, 404, notFound)
  const body = await readJSONBody(req)
  if (body === null) return send(res, 400, { message: 'Problems parsing JSON' })
  if (body.state !== undefined && !['open', 'closed'].includes(body.state)) return send(res, 422, invalid(`state ${body.state} is invalid`))
  if (body.mergeable_state != null && !MERGEABLE_STATES.has(body.mergeable_state)) return send(res, 422, invalid(`mergeable_state ${body.mergeable_state} is invalid`))
  let changed = false
  if (body.state === 'closed' && p.state === 'open') {
    p.state = 'closed'
    p.closedAt = pullNow()
    changed = true
  } else if (body.state === 'open' && p.state === 'closed') {
    if (p.merged) return send(res, 409, { message: 'A merged pull request cannot be reopened' })
    p.state = 'open'
    p.closedAt = null
    changed = true
  }
  if (body.merge) {
    if (p.state !== 'open') return send(res, 409, { message: 'Only an open pull request can be merged' })
    if (!(await mergeInCopy(copy, p, defaultMergeTitle(p), ''))) return send(res, 409, { message: 'The pull request does not merge cleanly' })
    changed = false // mergeInCopy moved updated_at
  }
  if (body.mergeable_state !== undefined && (body.mergeable_state ?? null) !== p.mergeableState) {
    p.mergeableState = body.mergeable_state ?? null
    changed = true
  }
  if (body.refuse_merge !== undefined && (body.refuse_merge || null) !== p.refuseMerge) {
    p.refuseMerge = body.refuse_merge || null
    changed = true
  }
  if (changed) p.updated = pullNow()
  return send(res, 200, await pullJSON(copy, name, p, true))
}

// Issue fixtures, served for any repository of OWNER whose name starts with
// "issues-", with or without a token, so specs can use unique names. #3 is a
// pull request, which the API lists with the issues and the sync must skip.
// #2's one comment is in THREAD_ONLY: the repository-wide comments endpoint
// never lists it, so only the sync's thread reconcile can copy it.
// A repository named "issues-many-*" serves instead 60 open issues with no
// comments and no labels (#n is "Bulk issue n", updated n minutes after the
// first), for the Issues page's "Load more".
// A repository named "issues-hostile-*" serves one open issue, #1, with no
// comments, whose title and label carry an <img>, a javascript: link and HTML a
// page must show as text, and fetch nothing for.
// A repository named "issues-twin-*" also answers the repository route, so the
// metadata sync gives it a full name; the other issues-* repositories have none.
const ISSUE_REPO = /^issues-/
const MANY_REPO = /^issues-many-/
const HOSTILE_REPO = /^issues-hostile-/
const TWIN_REPO = /^issues-twin-/
const issueURL = (repo, n) => `https://api.github.com/repos/${OWNER}/${repo}/issues/${n}`
const ghUser = { login: 'octo', avatar_url: 'https://avatars.example/octo.png' }
const ISSUES = [
  { number: 1, title: 'Login returns 500 on expired token', state: 'open', comments: 2, updated_at: '2026-12-01T10:00:00Z', labels: [{ name: 'bug', color: 'd73a4a' }], assignees: [ghUser],
    // Third-party text the issue page must render safely: only the docs link may become a link,
    // and no image or HTML tag may make the browser fetch /api/v1/issue-body-probe.
    body: [
      'Steps to reproduce:',
      '',
      '1. Sign in',
      '2. Wait for the token to expire',
      '',
      '**Expected:** a redirect to the login page.',
      '',
      'See [the docs](https://example.com/docs) and [a local path](/api/v1/issue-body-probe?kind=link).',
      '',
      '![probe image](/api/v1/issue-body-probe?kind=image)',
      '',
      '<img src="/api/v1/issue-body-probe?kind=html" alt="html probe">',
      '',
      '[click me](javascript:alert(1))',
      '',
      '[a protocol-relative link](//evil.example/issue-body-probe)',
    ].join('\n') },
  { number: 2, title: 'Dark mode toggle', state: 'closed', comments: 1, updated_at: '2026-12-02T10:00:00Z', labels: [] },
  { number: 3, title: 'Fix login', state: 'open', comments: 1, updated_at: '2026-12-03T10:00:00Z', labels: [], pull_request: { url: 'https://api.github.com/pulls/3' } },
]
const BULK_ISSUES = Array.from({ length: 60 }, (_, k) => ({
  number: k + 1,
  title: `Bulk issue ${k + 1}`,
  state: 'open',
  comments: 0,
  updated_at: new Date(Date.UTC(2026, 11, 1, 0, k + 1)).toISOString().replace('.000Z', 'Z'),
  labels: [],
}))
const HOSTILE_ISSUES = [
  { number: 1, title: 'Hostile <img src="/api/v1/issue-title-probe" onerror="alert(1)"> [click](javascript:alert(1))', state: 'open', comments: 0, updated_at: '2026-12-01T10:00:00Z', labels: [{ name: '<b>label</b>', color: 'd73a4a' }] },
]
const COMMENTS = [
  { id: 9001, issue: 1, body: 'First', updated_at: '2026-12-01T10:05:00Z' },
  { id: 9002, issue: 1, body: 'Second', updated_at: '2026-12-01T10:06:00Z' },
  { id: 9003, issue: 3, body: 'Looks good', updated_at: '2026-12-03T10:05:00Z' },
]
const THREAD_ONLY = [
  { id: 9004, issue: 2, body: 'Late', updated_at: '2026-12-02T10:05:00Z' },
]

function issueJSON(repo, i) {
  return {
    id: 7000 + i.number,
    number: i.number,
    title: i.title,
    body: i.body ?? `Body of #${i.number}`,
    state: i.state,
    state_reason: i.state === 'closed' ? 'completed' : null,
    user: ghUser,
    labels: i.labels,
    assignees: i.assignees ?? [],
    milestone: null,
    comments: i.comments,
    html_url: `https://github.com/${OWNER}/${repo}/issues/${i.number}`,
    created_at: '2026-11-30T09:00:00Z',
    updated_at: i.updated_at,
    closed_at: i.state === 'closed' ? i.updated_at : null,
    ...(i.pull_request ? { pull_request: i.pull_request } : {}),
  }
}

function commentJSON(repo, c) {
  return {
    id: c.id,
    user: ghUser,
    body: c.body,
    html_url: `https://github.com/${OWNER}/${repo}/issues/${c.issue}#issuecomment-${c.id}`,
    issue_url: issueURL(repo, c.issue),
    created_at: c.updated_at,
    updated_at: c.updated_at,
  }
}

// Rows are in ascending updated_at, filtered to updated_at >= since. The
// response's ETag answers a matching If-None-Match with 304.
function serveIssues(req, res, url, repo, kind, number) {
  const since = url.searchParams.get('since')
  const fresh = (row) => !since || row.updated_at >= since
  const many = MANY_REPO.test(repo)
  const hostile = HOSTILE_REPO.test(repo)
  const issues = hostile ? HOSTILE_ISSUES : many ? BULK_ISSUES : ISSUES
  const noComments = many || hostile
  let rows
  let etag = ''
  if (kind === 'issues') {
    rows = issues.filter(fresh).map((i) => issueJSON(repo, i))
    etag = '"issues-v1"'
  } else if (kind === 'comments') {
    rows = (noComments ? [] : COMMENTS).filter(fresh).map((c) => commentJSON(repo, c))
    etag = '"comments-v1"'
  } else {
    rows = (noComments ? [] : COMMENTS.concat(THREAD_ONLY)).filter((c) => c.issue === number).map((c) => commentJSON(repo, c))
  }
  const headers = { 'Content-Type': 'application/json', 'X-RateLimit-Remaining': '4999', 'X-RateLimit-Reset': String(Math.floor(Date.now() / 1000) + 3600) }
  if (etag) headers.ETag = etag
  if (etag && req.headers['if-none-match'] === etag) {
    res.writeHead(304, headers)
    return res.end()
  }
  res.writeHead(200, headers)
  res.end(JSON.stringify(rows))
}

// GitHub Actions fixtures, served for any repository of OWNER whose name starts
// with "ci-" (serveActions), with the rate-limit headers the issue routes send.
// Its metadata (the generic repository route) says it is public, on main.
//   - 9000000001: workflow CI (11) on main, a push, completed with a failure;
//     its title carries HTML a page must show as text. Jobs: test-api failed
//     (its step "Run tests" failed) and test-web succeeded.
//   - 9000000002: CI on feature/x, a pull request, in progress, one job.
//   - 9000000003: workflow Docs (12) on main, completed with success.
//   - 9000000004: CI on main from a fork (head_repository is another
//     repository), a pull request, completed with success, newer than
//     9000000001: it must not turn CI's gate green.
// Workflow 13 is disabled_manually. Times are fixed at the stub's start, hours
// back, so no run is "active" (unfinished and updated in the last hour) and
// none is old enough to be pruned.
// A job's log needs a credential (401 without one) and answers 302 to
// /__stub/ci-logs/<job>, which refuses (400) a request that carries an
// Authorization header: the credential must not follow GitHub's redirect.
// A repository whose name starts with "ci-flip-" serves one run of its own
// instead (ciFlipRun): see CI_FLIP_AFTER_MS.
// POST /__stub/ci-rerun/<repo> re-runs 9000000001 in that repository: from then
// on it is attempt 2, completed with success and updated later, its jobs
// succeeded, and the runs list's ETag changes with it (ciRerunOf).
const CI_REPO = /^ci-/
const CI_FLIP_REPO = /^ci-flip-/
const CI_T0 = Math.floor(Date.now() / 60000) * 60000 - 3 * 60 * 60 * 1000
const ciTime = (seconds, t0 = CI_T0) => new Date(t0 + seconds * 1000).toISOString().replace('.000Z', 'Z')
const CI_WORKFLOWS = [
  { id: 11, name: 'CI', path: '.github/workflows/ci.yml', state: 'active' },
  { id: 12, name: 'Docs', path: '.github/workflows/docs.yml', state: 'active' },
  { id: 13, name: 'Nightly', path: '.github/workflows/nightly.yml', state: 'disabled_manually' },
]
const CI_RUNS = [
  { id: 9000000001, workflow: 11, number: 812, title: 'Merge <b>bold</b> <script>window.__ci_xss=1</script>', branch: 'main', sha: 'a73c6cb0a1b2c3d4e5f60718293a4b5c6d7e8f90', event: 'push', status: 'completed', conclusion: 'failure', created: 0, updated: 362 },
  { id: 9000000002, workflow: 11, number: 813, title: 'Add the feature', branch: 'feature/x', sha: '1f0e2aa0a1b2c3d4e5f60718293a4b5c6d7e8f90', event: 'pull_request', status: 'in_progress', conclusion: null, created: 3600, updated: 3610 },
  { id: 9000000003, workflow: 12, number: 311, title: 'Publish the docs', branch: 'main', sha: 'a73c6cb0a1b2c3d4e5f60718293a4b5c6d7e8f90', event: 'push', status: 'completed', conclusion: 'success', created: 7200, updated: 7241 },
  { id: 9000000004, workflow: 11, number: 814, title: 'Tidy the README from a fork', branch: 'main', sha: '0f0f0f0fa1b2c3d4e5f60718293a4b5c6d7e8f90', event: 'pull_request', status: 'completed', conclusion: 'success', created: 5400, updated: 5460, fork: true },
]
// GitHub's repository IDs: every ci-* repository's own, and the fork's.
const CI_REPO_ID = 77000001
const CI_FORK_REPO_ID = 77000002
// Steps' and jobs' times are seconds after their run's creation.
const CI_JOBS = {
  9000000001: [
    { id: 8000000011, name: 'test-api', status: 'completed', conclusion: 'failure', started: 5, completed: 360, steps: [
      { number: 1, name: 'Set up job', status: 'completed', conclusion: 'success', started: 5, completed: 10 },
      { number: 2, name: 'Run tests', status: 'completed', conclusion: 'failure', started: 10, completed: 355 },
      { number: 3, name: 'Post', status: 'completed', conclusion: 'skipped', started: null, completed: null },
    ] },
    { id: 8000000012, name: 'test-web', status: 'completed', conclusion: 'success', started: 5, completed: 300, steps: [
      { number: 1, name: 'Set up job', status: 'completed', conclusion: 'success', started: 5, completed: 10 },
      { number: 2, name: 'Run tests', status: 'completed', conclusion: 'success', started: 10, completed: 295 },
    ] },
  ],
  9000000002: [
    { id: 8000000021, name: 'test-api', status: 'in_progress', conclusion: null, started: 5, completed: null, steps: [
      { number: 1, name: 'Set up job', status: 'completed', conclusion: 'success', started: 5, completed: 10 },
      { number: 2, name: 'Run tests', status: 'in_progress', conclusion: null, started: 10, completed: null },
    ] },
  ],
}

// The ci-* repositories whose CI #812 (9000000001) was re-run, and the run as
// its second attempt shows it: completed with success, updated after the first.
const CI_RERUN_ID = 9000000001
const ciRerun = new Set()

function ciRerunOf(r) {
  if (r.id !== CI_RERUN_ID) return r
  const passed = (x) => ({ ...x, status: 'completed', conclusion: x.conclusion === 'skipped' ? 'skipped' : 'success' })
  return {
    ...r, attempt: 2, status: 'completed', conclusion: 'success', updated: 900,
    jobs: CI_JOBS[r.id].map((j) => ({ ...passed(j), steps: j.steps.map(passed) })),
  }
}

function ciRunJSON(repo, r) {
  const wf = CI_WORKFLOWS.find((w) => w.id === r.workflow)
  return {
    id: r.id,
    name: wf.name,
    display_title: r.title,
    path: wf.path,
    run_number: r.number,
    run_attempt: r.attempt ?? 1,
    event: r.event,
    status: r.status,
    conclusion: r.conclusion,
    workflow_id: r.workflow,
    head_branch: r.branch,
    head_sha: r.sha,
    html_url: `https://github.com/${OWNER}/${repo}/actions/runs/${r.id}`,
    created_at: ciTime(r.created, r.t0),
    updated_at: ciTime(r.updated, r.t0),
    run_started_at: ciTime(r.created, r.t0),
    actor: ghUser,
    repository: { id: CI_REPO_ID },
    head_repository: { id: r.fork ? CI_FORK_REPO_ID : CI_REPO_ID },
  }
}

function ciJobJSON(repo, run, j) {
  const at = (s) => (s === null ? null : ciTime(run.created + s, run.t0))
  return {
    id: j.id,
    run_id: run.id,
    run_attempt: run.attempt ?? 1,
    name: j.name,
    status: j.status,
    conclusion: j.conclusion,
    started_at: at(j.started),
    completed_at: at(j.completed),
    html_url: `https://github.com/${OWNER}/${repo}/actions/runs/${run.id}/job/${j.id}`,
    steps: j.steps.map((s) => ({ number: s.number, name: s.name, status: s.status, conclusion: s.conclusion, started_at: at(s.started), completed_at: at(s.completed) })),
  }
}

// The ci-flip-* run (CI #900 on main, a push): in progress, with its job
// test-api running "Run tests", until CI_FLIP_AFTER_MS after the repository's
// first Actions request; then completed with a failure, test-api failed in
// "Run tests", and the runs list's ETag changes with it. Its log's storage hop
// answers only after CI_FLIP_LOG_DELAY_MS, so a sync writes the failed run and
// its jobs well before the log: a run page that stops polling once the run
// has failed never shows the log.
const CI_FLIP_AFTER_MS = 10000
const CI_FLIP_LOG_DELAY_MS = 8000
const CI_FLIP_RUN_ID = 9000000901
const CI_FLIP_JOB_ID = 8000000901
const ciFlipStart = new Map()

function ciFlipDone(repo) {
  return Date.now() - ciFlipStart.get(repo) >= CI_FLIP_AFTER_MS
}

function ciFlipRun(repo) {
  const done = ciFlipDone(repo)
  // Created two seconds before the first request, on a whole second.
  const t0 = Math.floor(ciFlipStart.get(repo) / 1000) * 1000 - 2000
  const after = CI_FLIP_AFTER_MS / 1000
  return {
    id: CI_FLIP_RUN_ID, workflow: 11, number: 900, title: 'Flip the gate', branch: 'main',
    sha: 'f11af11aa1b2c3d4e5f60718293a4b5c6d7e8f90', event: 'push', t0, created: 0,
    status: done ? 'completed' : 'in_progress', conclusion: done ? 'failure' : null, updated: done ? after + 2 : 1,
    etag: done ? 'v2' : 'v1',
    jobs: [{ id: CI_FLIP_JOB_ID, name: 'test-api', status: done ? 'completed' : 'in_progress', conclusion: done ? 'failure' : null, started: 1, completed: done ? after + 1 : null, steps: [
      { number: 1, name: 'Set up job', status: 'completed', conclusion: 'success', started: 1, completed: 2 },
      { number: 2, name: 'Run tests', status: done ? 'completed' : 'in_progress', conclusion: done ? 'failure' : null, started: 2, completed: done ? after + 1 : null },
    ] }],
  }
}

// A job's log: a line before its failed step, lines inside the step's window
// ending with the failure and a line of HTML, and a line after it.
function ciLog(jobId, repo) {
  if (jobId === CI_FLIP_JOB_ID) return ciFlipLog(repo)
  const run = CI_RUNS.find((r) => (CI_JOBS[r.id] || []).some((j) => j.id === jobId))
  const job = run && CI_JOBS[run.id].find((j) => j.id === jobId)
  if (!job) return null
  const line = (s, text) => `${new Date(CI_T0 + (run.created + s) * 1000).toISOString().replace('Z', '0000Z')} ${text}`
  return [
    line(6, '##[group]Set up job'),
    line(9, '##[endgroup]'),
    line(11, '##[group]Run tests'),
    line(12, '\u001b[36;1mgo test ./...\u001b[0m'),
    line(300, 'ok  \tgithub.com/acme/api/internal/model\t0.12s'),
    line(350, '--- FAIL: TestGate'),
    line(354, '<img src=x onerror="window.__ci_xss=1">'),
    line(358, 'Post job cleanup.'),
  ].join('\n') + '\n'
}

// The flip run's log: lines inside "Run tests" end with the failure. The
// redirect names the repository, so each ci-flip-* repository gets its own times.
function ciFlipLog(repo) {
  if (!repo || !ciFlipStart.has(repo)) return null
  const t0 = ciFlipRun(repo).t0
  const line = (s, text) => `${new Date(t0 + s * 1000).toISOString().replace('Z', '0000Z')} ${text}`
  const after = CI_FLIP_AFTER_MS / 1000
  return [
    line(1, '##[group]Set up job'),
    line(2, '##[group]Run tests'),
    line(after - 1, 'ok  \tgithub.com/acme/api/internal/flip\t0.10s'),
    line(after, '--- FAIL: TestFlip'),
    line(after + 2, 'Post job cleanup.'),
  ].join('\n') + '\n'
}

function serveActions(req, res, url, repo, rest) {
  const headers = { 'Content-Type': 'application/json', 'X-RateLimit-Remaining': '4999', 'X-RateLimit-Reset': String(Math.floor(Date.now() / 1000) + 3600) }
  const json = (status, body) => {
    res.writeHead(status, headers)
    res.end(JSON.stringify(body))
  }
  const flip = CI_FLIP_REPO.test(repo)
  if (flip && !ciFlipStart.has(repo)) ciFlipStart.set(repo, Date.now())
  const runsOf = () => (flip ? [ciFlipRun(repo)] : ciRerun.has(repo) ? CI_RUNS.map(ciRerunOf) : CI_RUNS)
  if (rest === 'runs') {
    const branch = url.searchParams.get('branch')
    const version = flip ? `flip-${ciFlipRun(repo).etag}` : ciRerun.has(repo) ? 'rerun' : 'v1'
    const etag = branch ? `"ci-runs-${branch}-${version}"` : `"ci-runs-${version}"`
    headers.ETag = etag
    if (req.headers['if-none-match'] === etag) {
      res.writeHead(304, headers)
      return res.end()
    }
    // Newest first, as GitHub lists them.
    const runs = runsOf().filter((r) => !branch || r.branch === branch).sort((a, b) => b.created - a.created).map((r) => ciRunJSON(repo, r))
    return json(200, { total_count: runs.length, workflow_runs: runs })
  }
  if (rest === 'workflows') {
    return json(200, { total_count: CI_WORKFLOWS.length, workflows: CI_WORKFLOWS.map((w) => ({ id: w.id, name: w.name, path: w.path, state: w.state })) })
  }
  const runPath = rest.match(/^runs\/(\d+)(\/jobs)?$/)
  if (runPath) {
    const run = runsOf().find((r) => r.id === Number(runPath[1]))
    if (!run) return json(404, notFound)
    if (!runPath[2]) return json(200, ciRunJSON(repo, run))
    const jobs = (run.jobs || CI_JOBS[run.id] || []).map((j) => ciJobJSON(repo, run, j))
    return json(200, { total_count: jobs.length, jobs })
  }
  const logPath = rest.match(/^jobs\/(\d+)\/logs$/)
  if (logPath) {
    if (!req.headers.authorization) return json(401, { message: 'Must have admin rights to Repository.' })
    if (!ciLog(Number(logPath[1]), repo)) return json(404, notFound)
    headers.Location = `http://${req.headers.host}/__stub/ci-logs/${logPath[1]}?repo=${encodeURIComponent(repo)}`
    res.writeHead(302, headers)
    return res.end()
  }
  json(404, notFound)
}

// The storage host GitHub redirects a log download to: it takes no credential.
function serveCILog(req, res, jobId, repo) {
  if (req.headers.authorization) return send(res, 400, { message: 'Authorization header is not allowed on a signed URL' })
  const log = ciLog(jobId, repo)
  if (!log) return send(res, 404, notFound)
  const answer = () => {
    res.writeHead(200, { 'Content-Type': 'text/plain' })
    res.end(log)
  }
  if (jobId === CI_FLIP_JOB_ID) return setTimeout(answer, CI_FLIP_LOG_DELAY_MS)
  answer()
}

const badCredentials = { message: 'Bad credentials' }
const notFound = { message: 'Not Found' }

const server = http.createServer((req, res) => {
  const { pathname } = new URL(req.url, 'http://stub')

  if (req.method === 'GET' && pathname === '/health') return send(res, 200, { ok: true })

  // A send- repository over smart HTTP, before the dumb routes below.
  const sendGit = pathname.match(/^\/git\/([^/]+)\/(send-[^/]+)\/(info\/refs|git-upload-pack|git-receive-pack)$/)
  if (sendGit && SEND_REPO.test(sendGit[2])) {
    const copy = sendCopy(sendGit[1], sendGit[2])
    if (!copy) return send(res, 404, notFound)
    if (sendGit[3] === 'info/refs') {
      const service = new URL(req.url, 'http://stub').searchParams.get('service')
      if (req.method !== 'GET' || !SEND_SERVICES.has(service)) return send(res, 403, { message: 'Dumb HTTP is not served here' })
      if (refusePush(req, res, copy.name, service)) return
      return serveSendRefs(req, res, copy, service)
    }
    if (req.method !== 'POST') return send(res, 404, notFound)
    if (refusePush(req, res, copy.name, sendGit[3])) return
    return serveSendRPC(req, res, copy, sendGit[3])
  }
  const sendList = pathname.match(/^\/__stub\/git\/([^/]+)\/([^/]+)\/refs$/)
  if (req.method === 'GET' && sendList) {
    const copy = SEND_REPO.test(sendList[2]) ? sendCopy(sendList[1], sendList[2]) : null
    return copy ? serveSendList(res, copy) : send(res, 404, notFound)
  }

  // Dumb HTTP ignores ?service=git-upload-pack, so git falls back to it.
  const gitPath = pathname.match(/^\/git\/([^/]+)\/([^/]+)\/(.+)$/)
  if (req.method === 'GET' && gitPath) return serveGit(res, gitPath[1], gitPath[2], gitPath[3])

  if (req.method === 'GET' && pathname === '/app/installations') {
    if (!validAppJWT(req)) return send(res, 401, badCredentials)
    return send(res, 200, [{
      id: INSTALLATION_ID,
      account: { login: OWNER, type: 'Organization' },
      repository_selection: 'selected',
      suspended_at: null,
    }])
  }

  const tokenPath = pathname.match(/^\/app\/installations\/(\d+)\/access_tokens$/)
  if (req.method === 'POST' && tokenPath) {
    if (!validAppJWT(req)) return send(res, 401, badCredentials)
    if (Number(tokenPath[1]) !== INSTALLATION_ID) return send(res, 404, notFound)
    const token = `ghs_e2e_${crypto.randomBytes(12).toString('hex')}`
    issuedTokens.add(token)
    return send(res, 201, { token, expires_at: new Date(Date.now() + 60 * 60 * 1000).toISOString() })
  }

  if (req.method === 'GET' && pathname === '/installation/repositories') {
    if (!validInstallationToken(req)) return send(res, 401, badCredentials)
    return send(res, 200, { total_count: REPOS.length, repositories: REPOS.map(repoJSON) })
  }

  // Pull request routes (servePulls) and their hooks, before the generic repository route.
  const pullPath = pathname.match(/^\/repos\/([^/]+)\/(send-pulls-[^/]+)\/pulls(?:\/(\d+)(\/merge)?)?$/)
  if (pullPath && PULL_REPO.test(pullPath[2])) {
    const [, , , number, merge] = pullPath
    const served = merge ? req.method === 'PUT' : number ? ['GET', 'PATCH'].includes(req.method) : ['GET', 'POST'].includes(req.method)
    if (served) return serially(() => servePulls(req, res, new URL(req.url, 'http://stub'), pathname, pullPath)).catch((err) => send(res, 500, { message: String(err) }))
  }
  const pullHook = pathname.match(/^\/__stub\/pulls\/(send-pulls-[^/]+)(?:\/(\d+))?$/)
  if (pullHook && (pullHook[2] ? req.method === 'PUT' : req.method === 'GET')) {
    return serially(() => servePullHooks(req, res, pullHook)).catch((err) => send(res, 500, { message: String(err) }))
  }

  // Issue routes come before the generic repository route below; the comments
  // routes first, because "issues/comments" also matches "issues/<n>".
  const issuePath = pathname.match(/^\/repos\/([^/]+)\/(issues-[^/]+)\/issues(?:\/(comments|(\d+)\/comments))?$/)
  if (req.method === 'GET' && issuePath && issuePath[1].toLowerCase() === OWNER && ISSUE_REPO.test(issuePath[2])) {
    const url = new URL(req.url, 'http://stub')
    if (!issuePath[3]) return serveIssues(req, res, url, issuePath[2], 'issues')
    if (issuePath[3] === 'comments') return serveIssues(req, res, url, issuePath[2], 'comments')
    return serveIssues(req, res, url, issuePath[2], 'thread', Number(issuePath[4]))
  }

  // Actions routes, also before the generic repository route.
  const actionsPath = pathname.match(/^\/repos\/([^/]+)\/(ci-[^/]+)\/actions\/(.+)$/)
  if (req.method === 'GET' && actionsPath && actionsPath[1].toLowerCase() === OWNER && CI_REPO.test(actionsPath[2])) {
    return serveActions(req, res, new URL(req.url, 'http://stub'), actionsPath[2], actionsPath[3])
  }
  const rerunPath = pathname.match(/^\/__stub\/ci-rerun\/(ci-[^/]+)$/)
  if (req.method === 'POST' && rerunPath && !CI_FLIP_REPO.test(rerunPath[1])) {
    ciRerun.add(rerunPath[1])
    return send(res, 200, { rerun: rerunPath[1] })
  }
  const ciLogPath = pathname.match(/^\/__stub\/ci-logs\/(\d+)$/)
  if (req.method === 'GET' && ciLogPath) return serveCILog(req, res, Number(ciLogPath[1]), new URL(req.url, 'http://stub').searchParams.get('repo'))

  const repoPath = pathname.match(/^\/repos\/([^/]+)\/([^/]+)$/)
  if (req.method === 'GET' && repoPath) {
    const ciRepo = CI_REPO.test(repoPath[2])
      ? { name: repoPath[2], description: 'E2E CI fixtures', private: false }
      : SEND_REPO.test(repoPath[2])
        ? { name: repoPath[2], description: 'E2E send fixtures', private: false }
        : TWIN_REPO.test(repoPath[2])
          ? { name: repoPath[2], description: 'E2E issue fixtures', private: false }
          : undefined
    const repo = repoPath[1].toLowerCase() === OWNER ? REPOS.find((r) => r.name === repoPath[2]) ?? ciRepo : undefined
    if (!repo || (repo.private && !validInstallationToken(req))) return send(res, 404, notFound)
    return send(res, 200, {
      ...repoJSON(repo),
      default_branch: 'main',
      visibility: repo.private ? 'private' : 'public',
      stargazers_count: 7,
    })
  }

  send(res, 404, notFound)
})

server.listen(PORT, () => console.log(`github stub listening on :${PORT}`))
