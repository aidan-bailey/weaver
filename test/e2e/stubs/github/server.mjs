// A minimal stand-in for the GitHub REST API in the E2E stack: one
// installation of the GitHub App ("weaver-e2e", id 4242) with three
// repositories, one private. It checks credentials the way GitHub does, so
// the API and worker are exercised end to end:
//   - App JWTs must be RS256, signed with the App key, issued by
//     GITHUB_APP_CLIENT_ID, unexpired and at most 10 minutes long;
//   - installation tokens must be ones it issued;
//   - a private repository without a token is a 404.
// It also serves a fixture git repository for the repository mirror (serveGit).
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
// of OWNER maps to the one fixture, so specs can use unique names.
const FIXTURE_DIR = process.env.FIXTURE_DIR || '/fixtures'

function serveGit(res, owner, rest) {
  const root = path.join(FIXTURE_DIR, owner.toLowerCase(), 'fixture.git')
  const file = path.normalize(path.join(root, rest))
  if (owner.toLowerCase() !== OWNER || !file.startsWith(root + path.sep)) return send(res, 404, notFound)
  fs.readFile(file, (err, data) => {
    if (err) return send(res, 404, notFound)
    res.writeHead(200, { 'Content-Type': 'application/octet-stream' })
    res.end(data)
  })
}

const badCredentials = { message: 'Bad credentials' }
const notFound = { message: 'Not Found' }

const server = http.createServer((req, res) => {
  const { pathname } = new URL(req.url, 'http://stub')

  if (req.method === 'GET' && pathname === '/health') return send(res, 200, { ok: true })

  // Dumb HTTP ignores ?service=git-upload-pack, so git falls back to it.
  const gitPath = pathname.match(/^\/git\/([^/]+)\/[^/]+\/(.+)$/)
  if (req.method === 'GET' && gitPath) return serveGit(res, gitPath[1], gitPath[2])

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
