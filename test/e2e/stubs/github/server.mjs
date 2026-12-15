// A minimal stand-in for the GitHub REST API in the E2E stack: one
// installation of the GitHub App ("weaver-e2e", id 4242) with three
// repositories, one private. It checks credentials the way GitHub does, so
// the API and worker are exercised end to end:
//   - App JWTs must be RS256, signed with the App key, issued by
//     GITHUB_APP_CLIENT_ID, unexpired and at most 10 minutes long;
//   - installation tokens must be ones it issued;
//   - a private repository without a token is a 404.
// It also serves a fixture git repository for the repository mirror (serveGit)
// and issue fixtures for the issue sync (serveIssues).
// At start it writes the App's private key to KEY_FILE (a Compose volume the
// API and worker read), so no key is committed. Dependency-free on purpose.
import crypto from 'node:crypto'
import fs from 'node:fs'
import http from 'node:http'
import path from 'node:path'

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
// merge of branch e2e/merged-work on main, and one starting with "pulls-" to
// pulls.git: the same repository with a branch e2e/pull-work one commit ahead of main.
const FIXTURE_DIR = process.env.FIXTURE_DIR || '/fixtures'

function serveGit(res, owner, repo, rest) {
  const name = repo.toLowerCase()
  const bare = name.startsWith('merged-') ? 'merged.git' : name.startsWith('pulls-') ? 'pulls.git' : 'fixture.git'
  const root = path.join(FIXTURE_DIR, owner.toLowerCase(), bare)
  const file = path.normalize(path.join(root, rest))
  if (owner.toLowerCase() !== OWNER || !file.startsWith(root + path.sep)) return send(res, 404, notFound)
  fs.readFile(file, (err, data) => {
    if (err) return send(res, 404, notFound)
    res.writeHead(200, { 'Content-Type': 'application/octet-stream' })
    res.end(data)
  })
}

// Issue fixtures, served for any repository of OWNER whose name starts with
// "issues-", with or without a token, so specs can use unique names. #3 is a
// pull request, which the API lists with the issues and the sync must skip.
// #2's one comment is in THREAD_ONLY: the repository-wide comments endpoint
// never lists it, so only the sync's thread reconcile can copy it.
// A repository named "issues-many-*" serves instead 60 open issues with no
// comments and no labels (#n is "Bulk issue n", updated n minutes after the
// first), for the Issues page's "Load more".
const ISSUE_REPO = /^issues-/
const MANY_REPO = /^issues-many-/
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
  let rows
  let etag = ''
  if (kind === 'issues') {
    rows = (many ? BULK_ISSUES : ISSUES).filter(fresh).map((i) => issueJSON(repo, i))
    etag = '"issues-v1"'
  } else if (kind === 'comments') {
    rows = (many ? [] : COMMENTS).filter(fresh).map((c) => commentJSON(repo, c))
    etag = '"comments-v1"'
  } else {
    rows = (many ? [] : COMMENTS.concat(THREAD_ONLY)).filter((c) => c.issue === number).map((c) => commentJSON(repo, c))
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

const badCredentials = { message: 'Bad credentials' }
const notFound = { message: 'Not Found' }

const server = http.createServer((req, res) => {
  const { pathname } = new URL(req.url, 'http://stub')

  if (req.method === 'GET' && pathname === '/health') return send(res, 200, { ok: true })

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

  // Issue routes come before the generic repository route below; the comments
  // routes first, because "issues/comments" also matches "issues/<n>".
  const issuePath = pathname.match(/^\/repos\/([^/]+)\/(issues-[^/]+)\/issues(?:\/(comments|(\d+)\/comments))?$/)
  if (req.method === 'GET' && issuePath && issuePath[1].toLowerCase() === OWNER && ISSUE_REPO.test(issuePath[2])) {
    const url = new URL(req.url, 'http://stub')
    if (!issuePath[3]) return serveIssues(req, res, url, issuePath[2], 'issues')
    if (issuePath[3] === 'comments') return serveIssues(req, res, url, issuePath[2], 'comments')
    return serveIssues(req, res, url, issuePath[2], 'thread', Number(issuePath[4]))
  }

  const repoPath = pathname.match(/^\/repos\/([^/]+)\/([^/]+)$/)
  if (req.method === 'GET' && repoPath) {
    const repo = repoPath[1].toLowerCase() === OWNER ? REPOS.find((r) => r.name === repoPath[2]) : undefined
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
