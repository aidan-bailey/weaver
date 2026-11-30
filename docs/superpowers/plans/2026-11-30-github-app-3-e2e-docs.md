# GitHub App, Part 3: E2E and Docs Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** The E2E suite drives the GitHub App flow end to end against a stub GitHub API, and operators can register and configure the App from the docs.

**Architecture:** A dependency-free Node HTTP server (`test/e2e/stubs/github/server.mjs`) stands in for `api.github.com`: one installation (`weaver-e2e`, id 4242) with three repositories, one private. It generates the App's RSA key into a Compose volume at start, verifies App JWTs and the installation tokens it issued, and answers 404 for a private repository requested without one. `docker-compose.e2e.yml` points the API and worker at it through `GITHUB_API_URL` and the `GITHUB_APP_*` variables. A spec under `test/e2e/tests/admin/` (installations and grants are global state) covers the admin and picker flow.

**Tech Stack:** Node 22 (`node:http`, `node:crypto`), Docker Compose, Playwright.

**Spec:** `docs/superpowers/specs/2026-11-30-github-app-design.md` (§8, §9).

---

## Repo rules that apply to every task

From `CLAUDE.md` and `test/e2e/CLAUDE.md`:

- Run the full suite with `make test-e2e` (Docker). It builds every image, so it takes a while; run it once at the end, not per task.
- A spec that changes global state goes under `test/e2e/tests/admin/` (the `admin` project runs before `chromium-setup`). Leave the default namespace as other specs expect it: the spec removes its repositories and grants afterwards.
- Find fields by label with `exact: true`; a `Select` by `getByRole('combobox', { name, exact: true })`.
- Set up non-UI data through helpers in `test/e2e/lib/api.ts`.
- Docs: every rule-like fact stays out of `CLAUDE.md` unless it is a rule; `docs/ARCHITECTURE.md` paths must resolve (`make lint-docs` checks them).
- **Never** add a `Co-Authored-By` trailer; no `[KEY-N]` prefix.

## Finding from planning

The existing repository specs (`test/e2e/tests/projects/namespace-repositories.spec.ts`, `test/e2e/tests/workitems/repositories.spec.ts`) register only `git.example.test` URLs, which are `generic` and never synced. Pointing `GITHUB_API_URL` at the stub does not change them, so the spec's §9 caveat about updating them does not apply (recorded in Task 6).

---

### Task 1: The GitHub API stub

**Files:**
- Create: `test/e2e/stubs/github/server.mjs`

- [ ] **Step 1: Create the stub**

```js
// A minimal stand-in for the GitHub REST API in the E2E stack: one
// installation of the GitHub App ("weaver-e2e", id 4242) with three
// repositories, one private. It checks credentials the way GitHub does, so
// the API and worker are exercised end to end:
//   - App JWTs must be RS256, signed with the App key, issued by
//     GITHUB_APP_CLIENT_ID, unexpired and at most 10 minutes long;
//   - installation tokens must be ones it issued;
//   - a private repository without a token is a 404.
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

const badCredentials = { message: 'Bad credentials' }
const notFound = { message: 'Not Found' }

const server = http.createServer((req, res) => {
  const { pathname } = new URL(req.url, 'http://stub')

  if (req.method === 'GET' && pathname === '/health') return send(res, 200, { ok: true })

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
```

- [ ] **Step 2: Smoke-test it on the host**

Run (the key goes to a temp dir; the JWT comes from a one-off Node snippet signing with that key):

```bash
nix develop -c sh -c '
  d=$(mktemp -d); KEY_FILE=$d/app.pem PORT=18090 node test/e2e/stubs/github/server.mjs & pid=$!; sleep 1
  curl -s localhost:18090/health; echo
  curl -s -o /dev/null -w "no jwt: %{http_code}\n" localhost:18090/app/installations
  jwt=$(KEY_FILE=$d/app.pem node -e "
    const c=require(\"crypto\"),fs=require(\"fs\");const b=o=>Buffer.from(JSON.stringify(o)).toString(\"base64url\");
    const n=Math.floor(Date.now()/1000);const h=b({alg:\"RS256\",typ:\"JWT\"}),p=b({iss:\"Iv1.e2e\",iat:n-60,exp:n+540});
    const s=c.sign(\"sha256\",Buffer.from(h+\".\"+p),fs.readFileSync(process.env.KEY_FILE)).toString(\"base64url\");console.log(h+\".\"+p+\".\"+s)")
  curl -s -H "Authorization: Bearer $jwt" localhost:18090/app/installations; echo
  tok=$(curl -s -X POST -H "Authorization: Bearer $jwt" localhost:18090/app/installations/4242/access_tokens | node -pe "JSON.parse(require(\"fs\").readFileSync(0)).token")
  curl -s -o /dev/null -w "private without token: %{http_code}\n" localhost:18090/repos/weaver-e2e/secret
  curl -s -H "Authorization: Bearer $tok" localhost:18090/repos/weaver-e2e/secret; echo
  kill $pid; rm -rf $d'
```

Expected: `{"ok":true}`, `no jwt: 401`, the installation array, `private without token: 404`, then the private repository's JSON with `"stargazers_count":7`.

- [ ] **Step 3: Commit**

```bash
git add test/e2e/stubs/github/server.mjs
git commit -m "Add a GitHub API stub for the E2E stack"
```

---

### Task 2: Wire the stub into the E2E stack

**Files:**
- Modify: `docker-compose.e2e.yml`

- [ ] **Step 1: Add the stub service** (after the `nats` service)

```yaml
  github-stub:
    # Stands in for api.github.com (test/e2e/stubs/github/server.mjs) and
    # generates the GitHub App key the API and worker read from /keys.
    image: node:22-alpine
    command: ["node", "/stub/server.mjs"]
    environment:
      GITHUB_APP_CLIENT_ID: "Iv1.e2e"
      KEY_FILE: "/keys/app.pem"
    volumes:
      - ./test/e2e/stubs/github:/stub:ro
      - github-app-key:/keys
    healthcheck:
      test: ["CMD", "wget", "-q", "--spider", "http://localhost:8090/health"]
      interval: 2s
      timeout: 5s
      retries: 15
    restart: "no"
```

- [ ] **Step 2: Point the API and the worker at it**

In both the `api` and the `worker` services:

Add to `depends_on`:

```yaml
      github-stub:
        condition: service_healthy
```

Add to `environment`:

```yaml
      GITHUB_API_URL: "http://github-stub:8090"
      GITHUB_APP_CLIENT_ID: "Iv1.e2e"
      GITHUB_APP_SLUG: "weaver-e2e"
      GITHUB_APP_PRIVATE_KEY_FILE: "/keys/app.pem"
```

Add a `volumes` key (neither service has one yet):

```yaml
    volumes:
      - github-app-key:/keys:ro
```

- [ ] **Step 3: Declare the volume** (end of the file, top level)

```yaml

volumes:
  github-app-key:
```

`scripts/e2e-docker.sh` runs `down -v`, so every run starts with a fresh key.

- [ ] **Step 4: Validate the file**

Run: `docker compose -f docker-compose.e2e.yml config --quiet && echo ok`
Expected: `ok`.

- [ ] **Step 5: Commit**

```bash
git add docker-compose.e2e.yml
git commit -m "Run the E2E stack against the GitHub API stub"
```

---

### Task 3: API helpers and the spec

**Files:**
- Modify: `test/e2e/lib/api.ts` (append after the source repository helpers)
- Create: `test/e2e/tests/admin/github-app.spec.ts`

- [ ] **Step 1: Append the helpers to `test/e2e/lib/api.ts`**

```ts
export async function listNamespaceRepositories(
  request: APIRequestContext,
  token: string,
  slug: string,
): Promise<SourceRepoResponse[]> {
  const res = await request.get(`${BASE_URL}/api/v1/namespaces/${slug}/repositories?include_archived=true`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  if (!res.ok()) throw new Error(`List repositories failed (${res.status()}): ${await res.text()}`);
  const body = await res.json();
  return body.data ?? [];
}

// --- GitHub App ---

export interface GitHubInstallationResponse {
  id: string;
  installation_id: number;
  account_login: string;
  status: string;
}

export interface GitHubAppResponse {
  configured: boolean;
  install_url: string;
  installations: (GitHubInstallationResponse & { namespaces: { slug: string; name: string }[] })[];
}

export async function getGitHubApp(request: APIRequestContext, token: string): Promise<GitHubAppResponse> {
  const res = await request.get(`${BASE_URL}/api/v1/admin/github-app`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  if (!res.ok()) throw new Error(`Get GitHub App failed (${res.status()}): ${await res.text()}`);
  return (await res.json()).data;
}

export async function reconcileGitHubApp(request: APIRequestContext, token: string): Promise<GitHubAppResponse> {
  const res = await request.post(`${BASE_URL}/api/v1/admin/github-app/installations/reconcile`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  if (!res.ok()) throw new Error(`Reconcile GitHub App failed (${res.status()}): ${await res.text()}`);
  return (await res.json()).data;
}

export async function grantGitHubInstallation(
  request: APIRequestContext,
  token: string,
  installationId: string,
  slug: string,
): Promise<void> {
  const res = await request.put(`${BASE_URL}/api/v1/admin/github-app/installations/${installationId}/namespaces/${slug}`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  if (!res.ok()) throw new Error(`Grant installation failed (${res.status()}): ${await res.text()}`);
}

export async function revokeGitHubInstallation(
  request: APIRequestContext,
  token: string,
  installationId: string,
  slug: string,
): Promise<void> {
  const res = await request.delete(`${BASE_URL}/api/v1/admin/github-app/installations/${installationId}/namespaces/${slug}`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  if (!res.ok()) throw new Error(`Revoke installation failed (${res.status()}): ${await res.text()}`);
}

export async function listNamespaceGitHubInstallations(
  request: APIRequestContext,
  token: string,
  slug: string,
): Promise<GitHubInstallationResponse[]> {
  const res = await request.get(`${BASE_URL}/api/v1/namespaces/${slug}/github-installations`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  if (!res.ok()) throw new Error(`List namespace installations failed (${res.status()}): ${await res.text()}`);
  return (await res.json()).data ?? [];
}
```

- [ ] **Step 2: Create `test/e2e/tests/admin/github-app.spec.ts`**

```ts
import { test as base, expect } from '../../lib/fixtures';
import { getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';
// The stub GitHub (test/e2e/stubs/github/server.mjs) has one installation on
// this organization, with repositories api, web and secret (private).
const OWNER = 'weaver-e2e';

// Installations and grants are instance-wide, so this spec lives under admin/.
const test = base.extend({
  storageState: async ({}, use) => {
    const state = {
      cookies: [],
      origins: [{ origin: BASE_URL, localStorage: [{ name: 'weaver_token', value: getAdminToken() }] }],
    };
    await use(state as any);
  },
});

test.describe.configure({ mode: 'serial' });

test.describe('GitHub App', () => {
  // Leave the default namespace as the other specs expect it.
  test.afterEach(async ({ request }) => {
    const token = getAdminToken();
    const repos = await api.listNamespaceRepositories(request, token, 'default');
    for (const repo of repos.filter((r) => r.url.startsWith(`https://github.com/${OWNER}/`))) {
      await api.deleteNamespaceRepository(request, token, 'default', repo.id);
    }
    const app = await api.getGitHubApp(request, token);
    for (const inst of app.installations) {
      for (const ns of inst.namespaces) {
        await api.revokeGitHubInstallation(request, token, inst.id, ns.slug);
      }
    }
  });

  test('admin grants an installation and adds a private repository from it', async ({ page }) => {
    // GitHub's Setup URL brings the admin back here; the page reconciles installations.
    await page.goto('/admin/integrations?github_app=installed');
    const card = page.getByRole('region', { name: 'GitHub App', exact: true });
    await expect(card.getByText(OWNER, { exact: true })).toBeVisible({ timeout: 15000 });
    await expect(card.getByText('Active', { exact: true })).toBeVisible();
    await expect.poll(() => new URL(page.url()).searchParams.get('github_app')).toBeNull();

    await card.getByRole('combobox', { name: `Grant ${OWNER} to a namespace`, exact: true }).selectOption('default');
    await expect(card.getByRole('button', { name: /^Revoke from / })).toBeVisible({ timeout: 10000 });

    await page.goto('/admin/repositories');
    await page.getByRole('button', { name: 'Add from GitHub', exact: true }).click();
    const dialog = page.getByRole('dialog');
    await expect(dialog.getByText(`${OWNER}/api`, { exact: true })).toBeVisible({ timeout: 15000 });
    await expect(dialog.getByText(`${OWNER}/web`, { exact: true })).toBeVisible();
    await dialog.getByRole('checkbox', { name: new RegExp(`${OWNER}/secret`) }).check();
    await dialog.getByRole('button', { name: 'Add selected (1)', exact: true }).click();
    await expect(dialog).not.toBeVisible({ timeout: 10000 });

    const row = page.getByRole('listitem').filter({ has: page.getByRole('link', { name: `${OWNER}/secret`, exact: true }) });
    await expect(row.getByText('GitHub App', { exact: true })).toBeVisible();
    // The worker fetches it with an installation token minted by the stub;
    // the catalog polls while the repository is pending.
    await expect(row.getByText('Synced', { exact: true })).toBeVisible({ timeout: 30000 });
    await expect(row.getByText('7 stars', { exact: true })).toBeVisible();
    await expect(row.getByText('Private', { exact: true })).toBeVisible();
  });

  test('grants are admin-only, idempotent and revocable', async ({ request, testUser }) => {
    const token = getAdminToken();
    const app = await api.reconcileGitHubApp(request, token);
    expect(app.configured).toBe(true);
    const inst = app.installations.find((i) => i.account_login === OWNER);
    expect(inst, 'the stub installation').toBeTruthy();

    const forbidden = await request.put(`${BASE_URL}/api/v1/admin/github-app/installations/${inst!.id}/namespaces/default`, {
      headers: { Authorization: `Bearer ${testUser.token}` },
    });
    expect(forbidden.status()).toBe(403);

    await api.grantGitHubInstallation(request, token, inst!.id, 'default');
    await api.grantGitHubInstallation(request, token, inst!.id, 'default');
    expect((await api.listNamespaceGitHubInstallations(request, token, 'default')).map((i) => i.id)).toEqual([inst!.id]);

    await api.revokeGitHubInstallation(request, token, inst!.id, 'default');
    expect(await api.listNamespaceGitHubInstallations(request, token, 'default')).toEqual([]);
  });
});
```

- [ ] **Step 3: Typecheck the E2E package**

Run: `nix develop -c sh -c 'cd test/e2e && npm ci --no-audit --no-fund >/dev/null && npx tsc --noEmit -p .'`
Expected: no errors.

- [ ] **Step 4: Commit**

```bash
git add test/e2e/lib/api.ts test/e2e/tests/admin/github-app.spec.ts
git commit -m "Add E2E coverage for the GitHub App flow"
```

---

### Task 4: Run the full E2E suite

- [ ] **Step 1: Run it**

Run: `nix develop -c make test-e2e 2>&1 | tail -60`
Expected: `E2E tests passed!`, with `GitHub App › admin grants an installation and adds a private repository from it` and `… › grants are admin-only, idempotent and revocable` passing.

- [ ] **Step 2: On failure**

Read the Playwright logs the script prints and the HTML report (`make test-e2e-report`), plus the stack's container logs (re-run with the stack up: `docker compose -f docker-compose.e2e.yml -p weaver-e2e logs github-stub api worker`). Fix the cause with superpowers:systematic-debugging; do not loosen assertions. Re-run until green.

---

### Task 5: Operator and architecture docs

**Files:**
- Modify: `.env.template` (after the `--- Worker ---` block)
- Modify: `MANUAL_INSTALL.md` (new section after `## 7. Health Checks`)
- Modify: `docs/ARCHITECTURE.md` (Source repositories section; E2E stack section)

- [ ] **Step 1: `.env.template`**

Append:

```sh

# --- GitHub App (optional) ---
# Lets namespaces sync private GitHub repositories, and pick repositories,
# through this instance's GitHub App instead of a token per repository.
# Leave the GITHUB_APP_* values empty to disable. MANUAL_INSTALL.md section 8
# describes registering the App.
# @manual optional GitHub App client ID (the App's settings page, "Client ID")
GITHUB_APP_CLIENT_ID=__OPTIONAL__
# @manual optional GitHub App URL slug (from https://github.com/apps/<slug>)
GITHUB_APP_SLUG=__OPTIONAL__
# @manual optional GitHub App private key PEM, single-quoted with newlines written as \n (or set GITHUB_APP_PRIVATE_KEY_FILE)
GITHUB_APP_PRIVATE_KEY=__OPTIONAL__
# @manual optional Path to the GitHub App private key PEM file (instead of GITHUB_APP_PRIVATE_KEY)
GITHUB_APP_PRIVATE_KEY_FILE=__OPTIONAL__
# @manual optional GitHub REST API base URL
GITHUB_API_URL=https://api.github.com
```

Check it still parses: `./install.sh --manual-setup-info | grep -A1 GITHUB_APP_CLIENT_ID` shows the variable and its description.

- [ ] **Step 2: `MANUAL_INSTALL.md`**, append:

````markdown

## 8. GitHub App (optional)

Without a GitHub App, a private GitHub repository needs its own access token in the catalog. With one, an organization or user installs your instance's App once, a system admin grants that installation to namespaces, and Weaver syncs their repositories with short-lived installation tokens. A per-repository token keeps working and takes precedence.

1. **Register the App** on GitHub: your account's or organization's **Settings → Developer settings → GitHub Apps → New GitHub App**.
   - **Homepage URL:** your `BASE_URL`.
   - **Setup URL:** `<BASE_URL>/admin/integrations?github_app=installed`, with **Redirect on update** ticked.
   - **Webhook:** untick **Active**.
   - **Repository permissions:** leave only **Metadata: Read-only** (the default).
   - **Where can this GitHub App be installed?** "Only on this account", or "Any account" to let other organizations install it.
2. On the App's settings page, note the **Client ID** and the slug (the last part of its public page, `https://github.com/apps/<slug>`), and **Generate a private key** (a `.pem` file).
3. Configure the API **and** the worker, then restart both:

   ```sh
   GITHUB_APP_CLIENT_ID=Iv23liExampleClientID
   GITHUB_APP_SLUG=my-weaver
   GITHUB_APP_PRIVATE_KEY_FILE=/opt/weaver/github-app.pem
   ```

   With Docker Compose, put the key in `.env` instead, single-quoted, with each newline written as `\n`:

   ```sh
   GITHUB_APP_PRIVATE_KEY='-----BEGIN RSA PRIVATE KEY-----\nMIIE...\n-----END RSA PRIVATE KEY-----'
   ```

   Set either `GITHUB_APP_PRIVATE_KEY` or `GITHUB_APP_PRIVATE_KEY_FILE`, not both. A partial configuration stops the API and worker at startup.
4. In Weaver, open **System Settings → Integrations → GitHub App** and choose **Install on GitHub**. Pick the account and repositories; GitHub sends you back and the installation appears. Grant it to the namespaces that may use it.
5. Namespace owners and admins can now use **Add from GitHub** on their **Repositories** tab. Installations GitHub removes or suspends are picked up on **Refresh** and on the worker's next `REPO_SYNC_INTERVAL` run.
````

- [ ] **Step 3: `docs/ARCHITECTURE.md`**

In "Source repositories", replace the bullet

```markdown
- The worker's `RepoSyncTask` decrypts the optional per-repository token (`crypto.Encryptor`),
  fetches, and records `sync_status`, `sync_error` (an `errors.*` key) and `last_synced_at`.
```

with

```markdown
- The worker's `RepoSyncTask` picks a repository's credential, fetches, and records
  `sync_status`, `sync_error` (an `errors.*` key) and `last_synced_at`. The credential is the
  repository's own token (decrypted with `crypto.Encryptor`), else an installation token for an
  `active` GitHub App installation granted to its namespace on the account that owns it, else none.
- The GitHub App is optional (`GITHUB_APP_*`). `api/internal/vcs/github/app` signs the App JWT,
  caches 1-hour installation tokens in memory per process, and lists installations and their
  repositories. Installations (`github_installations`) and the namespaces a system admin grants
  them to (`namespace_github_installations`) are refreshed from `GET /app/installations` by
  `GitHubAppService.Reconcile`, from System Settings → Integrations and at the start of each
  `repository.refresh` run. `GITHUB_API_URL` points the App client and the metadata provider at
  the API (the E2E stub in tests).
```

In "E2E stack", replace `web, Playwright), with the frontend served by the API.` with:

```markdown
web, Playwright, and a GitHub API stub, `test/e2e/stubs/github/server.mjs`), with the frontend served by the API.
```

- [ ] **Step 4: Run the docs lint**

Run: `nix develop -c make lint-docs`
Expected: `Docs lint passed`.

- [ ] **Step 5: Commit**

```bash
git add .env.template MANUAL_INSTALL.md docs/ARCHITECTURE.md
git commit -m "Document the optional GitHub App"
```

---

### Task 6: Spec amendments and the docs/claude check

- [ ] **Step 1: Append to the spec's Amendments**

```markdown
10. The existing repository E2E specs register only generic `git.example.test` URLs, so pointing `GITHUB_API_URL` at the stub leaves them unchanged; §9's caveat does not apply.
11. The stub generates the App key itself at start (into the `github-app-key` Compose volume) instead of a separate init container; the API and worker wait for its healthcheck.
12. The E2E spec also covers grants over the API: admin-only (403), idempotent, revocable.
```

- [ ] **Step 2: Decide on a `docs/claude/` entry**

CLAUDE.md asks whether a future session would have done better with something learned here. Candidate: "the E2E stack stubs GitHub; add endpoints to `test/e2e/stubs/github/server.mjs` when a spec needs more of GitHub". It is a fact, already in `docs/ARCHITECTURE.md` (Task 5); add no guide unless Task 4's debugging found a trap worth a procedure.

- [ ] **Step 3: Commit**

```bash
git add docs/superpowers/specs/2026-11-30-github-app-design.md
git commit -m "Record GitHub App E2E amendments in the spec"
```
