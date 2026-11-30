# Loom agent sessions — E2E and docs (plan 3 of 3) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** The E2E stack runs against a loom stub and proves the whole flow (map a repository, start an agent, see the conversation, answer, reply, the minted key works, a viewer cannot start), and the docs say how the integration works and how to set it up.

**Architecture:** `test/e2e/stubs/loom/server.mjs` stands in for loom's integration API (spec section 1) the way `test/e2e/stubs/github/server.mjs` stands in for GitHub: dependency-free Node, a bearer token, canned behaviour, plus an unauthenticated `/__stub/sessions` inspection route for assertions. The E2E API and worker get `LOOM_*` pointing at it. Two specs: `tests/admin/loom.spec.ts` (admin pages) and `tests/workitems/agent-session.spec.ts` (the item flow).

**Tech Stack:** Node 22 (stub), Playwright, Docker Compose.

**Spec:** [`docs/superpowers/specs/2026-11-30-loom-integration-design.md`](../specs/2026-11-30-loom-integration-design.md) sections 9–10. Builds on plans 1 and 2 (both committed).

---

## Ground rules

- **The E2E suite is heavy:** run it only through loom's queue, in the background: `loom job run -d "e2e" -- nix develop -c make test-e2e` with Bash `run_in_background`. It builds images and runs the whole stack (several minutes).
- **Stage and commit by path**; never `git add -A`/`.`/`commit -a`. No `Co-Authored-By` trailer.
- Rules from `test/e2e/CLAUDE.md`: users and projects come from the `testUser`/`testProject` fixtures, other data from `test/e2e/lib/api.ts` helpers; drive through the UI only the flow under test; a spec that touches instance-wide state lives under `tests/admin/`; find fields with `getByLabel(..., { exact: true })` (`getByRole('combobox', …)` for a `requiredMarker` select).
- The loom integration is on for the **whole** E2E stack, so every item page now shows the agent button and an Agent tab and issues one `GET …/agent-session` (a 404 for items without a session). The admin smoke spec already ignores "Failed to load resource".

## File map

| File | Responsibility |
|---|---|
| `test/e2e/stubs/loom/server.mjs` | The loom stub |
| `docker-compose.e2e.yml` | `loom-stub` service; `LOOM_*` on `api` and `worker`; `LOOM_STUB_URL` on `playwright` |
| `test/e2e/lib/api.ts` | `updateNamespaceRepository` |
| `test/e2e/lib/loom.ts` | Stub constants, `ensureLoomAgent`, `createLoggedInUser`, `stubSessions` |
| `test/e2e/tests/admin/loom.spec.ts` | Loom card; mapping a repository to a workspace |
| `test/e2e/tests/workitems/agent-session.spec.ts` | Start, conversation, answer, reply, the minted key, a viewer |
| `docs/ARCHITECTURE.md` | A "Loom agent sessions" section; the stub in "E2E stack" |
| `MANUAL_INSTALL.md` | "## 9. Loom agent sessions (optional)" |
| `README.md` | A bullet under Integrations & Monitoring |

---

### Task 1: The loom stub and the E2E stack

**Files:**
- Create: `test/e2e/stubs/loom/server.mjs`
- Modify: `docker-compose.e2e.yml`

- [ ] **Step 1: Write the stub**

`test/e2e/stubs/loom/server.mjs`:

```js
// A minimal stand-in for loom's integration API in the E2E stack (spec
// docs/superpowers/specs/2026-11-30-loom-integration-design.md, section 1).
// Dependency-free on purpose. It checks the bearer token the way loom does and
// answers like loom:
//   - one workspace, "weaver-e2e";
//   - a created session waits on one question (needs_you) until it is
//     answered, then it is your_turn; a reply adds a turn;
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
```

- [ ] **Step 2: Smoke-test the stub**

Run (port 7499 so nothing collides):

```bash
loom job run --lock port:7499 -d "loom stub smoke" -- nix develop -c sh -c '
PORT=7499 node test/e2e/stubs/loom/server.mjs & pid=$!; sleep 1
H="Authorization: Bearer e2e-loom-token"; U=http://127.0.0.1:7499
curl -s -o /dev/null -w "%{http_code}\n" $U/api/v1/workspaces
curl -s -H "$H" $U/api/v1/workspaces; echo
curl -s -H "$H" -H "Content-Type: application/json" -d "{\"workspace\":\"weaver-e2e\",\"title\":\"[P-1] t\",\"prompt\":\"hello\"}" $U/api/v1/sessions; echo
curl -s -H "$H" $U/api/v1/sessions/1001 | head -c 120; echo
curl -s -H "$H" -H "Content-Type: application/json" -d "{\"answers\":{\"Which approach should I take?\":{\"labels\":[\"Small fix\"]}}}" $U/api/v1/sessions/1001/asks/ask-1/answer; echo
curl -s -o /dev/null -w "%{http_code}\n" -H "$H" -H "Content-Type: application/json" -d "{}" $U/api/v1/sessions/1001/asks/ask-1/answer
curl -s $U/__stub/sessions | head -c 200; echo
kill $pid'
```

Expected, in order: `401`; `[{"name":"weaver-e2e","label":"Weaver E2E"}]`; `{"id":1001,"notices":null}`; a JSON object starting `{"id":1001,…"group":"needs_you"`; `{"notices":null}`; `409`; a JSON array holding session 1001 with `"group":"your_turn"`.

- [ ] **Step 3: Wire it into the E2E stack**

In `docker-compose.e2e.yml`:

1. After the `github-stub` service, add:

```yaml
  loom-stub:
    # Stands in for loom's integration API (test/e2e/stubs/loom/server.mjs).
    image: node:22-alpine
    command: ["node", "/stub/server.mjs"]
    environment:
      PORT: "7421"
      LOOM_TOKEN: "e2e-loom-token"
    volumes:
      - ./test/e2e/stubs/loom:/stub:ro
    healthcheck:
      test: ["CMD", "wget", "-q", "--spider", "http://localhost:7421/health"]
      interval: 2s
      timeout: 5s
      retries: 15
    restart: "no"
```

2. In `api`: add to `depends_on`:

```yaml
      loom-stub:
        condition: service_healthy
```

and to `environment` (after `GITHUB_APP_PRIVATE_KEY_FILE`):

```yaml
      LOOM_URL: "http://loom-stub:7421"
      LOOM_TOKEN: "e2e-loom-token"
      LOOM_AGENT_USER: "loom-agent@e2e.test"
      LOOM_AGENT_WEAVER_URL: "http://api:8080"
      LOOM_WEB_URL: "http://loom.localhost:7420"
```

3. In `worker`: the same `depends_on` entry, and the same variables except `LOOM_WEB_URL`.

4. In `playwright`: add `LOOM_STUB_URL: "http://loom-stub:7421"` to `environment`, and `loom-stub: { condition: service_healthy }` to `depends_on`.

- [ ] **Step 4: Validate the compose file**

Run: `docker compose -f docker-compose.e2e.yml config --quiet && echo ok`
Expected: `ok`.

- [ ] **Step 5: Commit**

```bash
git add test/e2e/stubs/loom/server.mjs docker-compose.e2e.yml
git commit -m "Run the E2E stack against a loom stub" -- test/e2e/stubs/loom/server.mjs docker-compose.e2e.yml
```

---

### Task 2: E2E helpers

**Files:**
- Modify: `test/e2e/lib/api.ts` (after `deleteNamespaceRepository`, ~line 1962; and `SourceRepoResponse`, line 1929)
- Create: `test/e2e/lib/loom.ts`

- [ ] **Step 1: The repository update helper**

In `test/e2e/lib/api.ts`, add `loom_workspace?: string | null;` to `SourceRepoResponse`, and after `deleteNamespaceRepository`:

```ts
export async function updateNamespaceRepository(
  request: APIRequestContext,
  token: string,
  slug: string,
  repoId: string,
  data: { name?: string; token?: string; loom_workspace?: string | null },
): Promise<SourceRepoResponse> {
  const res = await request.patch(`${BASE_URL}/api/v1/namespaces/${slug}/repositories/${repoId}`, {
    headers: { Authorization: `Bearer ${token}` },
    data,
  });
  if (!res.ok()) throw new Error(`Update repository failed (${res.status()}): ${await res.text()}`);
  const body = await res.json();
  return body.data;
}
```

- [ ] **Step 2: The loom helpers**

`test/e2e/lib/loom.ts`:

```ts
import type { APIRequestContext } from '@playwright/test';
import * as api from './api';

// The loom stub (test/e2e/stubs/loom/server.mjs) and the API's LOOM_* settings in docker-compose.e2e.yml.
export const LOOM_AGENT_EMAIL = 'loom-agent@e2e.test';
export const LOOM_WORKSPACE = 'weaver-e2e';
export const LOOM_STUB_URL = process.env.LOOM_STUB_URL || 'http://localhost:7421';

const PASSWORD = 'TestPass123!';

/** The bot user LOOM_AGENT_USER names: created once, shared by every spec (never deactivated). */
export async function ensureLoomAgent(request: APIRequestContext, adminToken: string): Promise<string> {
  const find = async () => (await api.listUsers(request, adminToken)).find((u) => u.email === LOOM_AGENT_EMAIL);
  const existing = await find();
  if (existing) return existing.id;
  try {
    return (await api.createUser(request, adminToken, LOOM_AGENT_EMAIL, 'Loom Agent')).user.id;
  } catch (err) {
    // Another spec created it first.
    const raced = await find();
    if (raced) return raced.id;
    throw err;
  }
}

/** A fresh user with a known password and a token, as the testUser fixture makes one. */
export async function createLoggedInUser(request: APIRequestContext, adminToken: string, email: string, displayName: string) {
  const created = await api.createUser(request, adminToken, email, displayName);
  const temp = await api.login(request, email, created.temporary_password);
  await api.changePassword(request, temp.token, created.temporary_password, PASSWORD);
  const final = await api.login(request, email, PASSWORD);
  await api.setPreference(request, final.token, 'welcome_dismissed', true);
  return { id: final.user.id, token: final.token };
}

export interface StubSession {
  id: number;
  title: string;
  status: string;
  group: string;
  created: {
    workspace: string;
    title: string;
    prompt: string;
    mcp_servers?: Record<string, { command: string; env?: Record<string, string> }>;
  };
  answers: { ask: string; body: Record<string, unknown> }[];
  replies: string[];
}

/** What Weaver sent the stub, session by session. */
export async function stubSessions(request: APIRequestContext): Promise<StubSession[]> {
  const res = await request.get(`${LOOM_STUB_URL}/__stub/sessions`);
  if (!res.ok()) throw new Error(`Loom stub sessions failed (${res.status()})`);
  return res.json();
}
```

- [ ] **Step 3: Typecheck the E2E package**

Run: `loom job run -d "e2e typecheck" -- nix develop -c sh -c 'cd test/e2e && npx tsc --noEmit -p .'`
Expected: exit 0. (If `test/e2e/node_modules` is missing: `cd test/e2e && npm ci` first, through the queue.)

- [ ] **Step 4: Commit**

```bash
git add test/e2e/lib/api.ts test/e2e/lib/loom.ts
git commit -m "Add E2E helpers for the loom stub and the agent user" -- test/e2e/lib/api.ts test/e2e/lib/loom.ts
```

---

### Task 3: The admin spec

**Files:**
- Create: `test/e2e/tests/admin/loom.spec.ts`

- [ ] **Step 1: Write the spec**

`test/e2e/tests/admin/loom.spec.ts`:

```ts
import { randomUUID } from 'crypto';
import { test as base, expect, getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';
import { LOOM_AGENT_EMAIL, LOOM_WORKSPACE, ensureLoomAgent } from '../../lib/loom';

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';

// The default namespace's catalog is an admin page, so this spec runs as the system admin.
const test = base.extend({
  storageState: async ({}, use) => {
    const state = {
      cookies: [],
      origins: [{ origin: BASE_URL, localStorage: [{ name: 'weaver_token', value: getAdminToken() }] }],
    };
    await use(state as any);
  },
});

test.describe('Loom integration (admin)', () => {
  test('the Loom card shows loom reachable and the agent user active', async ({ page, request }) => {
    await ensureLoomAgent(request, getAdminToken());
    await page.goto('/admin/integrations');
    const card = page.getByRole('region', { name: 'Loom', exact: true });
    await expect(card.getByText('Reachable', { exact: true })).toBeVisible({ timeout: 10000 });
    await expect(card.getByText(LOOM_AGENT_EMAIL)).toBeVisible();
    await expect(card.getByText('Active', { exact: true })).toBeVisible();
  });

  test('a repository is mapped to a loom workspace in the catalog', async ({ page, request }) => {
    const token = getAdminToken();
    const suffix = randomUUID().slice(0, 8);
    const repo = await api.createNamespaceRepository(request, token, 'default', {
      url: `https://git.example.test/e2e/loom-${suffix}`,
      name: `loom-repo-${suffix}`,
    });
    try {
      await page.goto('/admin/repositories');
      const row = page.getByRole('listitem').filter({ hasText: repo.name });
      await row.getByRole('button', { name: 'Edit', exact: true }).click();
      const dialog = page.getByRole('dialog');
      await dialog.getByLabel('Loom workspace', { exact: true }).selectOption(LOOM_WORKSPACE);
      await dialog.getByRole('button', { name: 'Save', exact: true }).click();
      await expect(dialog).not.toBeVisible({ timeout: 10000 });

      const repos = await api.listNamespaceRepositories(request, token, 'default');
      expect(repos.find((r) => r.id === repo.id)?.loom_workspace).toBe(LOOM_WORKSPACE);
    } finally {
      await api.deleteNamespaceRepository(request, token, 'default', repo.id);
    }
  });
});
```

(`<section aria-labelledby="loom-title">` makes the card a `region` named by its heading, "Loom".)

- [ ] **Step 2: Typecheck**

Run: `loom job run -d "e2e typecheck" -- nix develop -c sh -c 'cd test/e2e && npx tsc --noEmit -p .'`
Expected: exit 0. It runs with the full suite in Task 5.

- [ ] **Step 3: Commit**

```bash
git add test/e2e/tests/admin/loom.spec.ts
git commit -m "Cover the Loom card and workspace mapping in E2E" -- test/e2e/tests/admin/loom.spec.ts
```

---

### Task 4: The work item spec

**Files:**
- Create: `test/e2e/tests/workitems/agent-session.spec.ts`

- [ ] **Step 1: Write the spec**

`test/e2e/tests/workitems/agent-session.spec.ts`:

```ts
import { randomUUID } from 'crypto';
import type { APIRequestContext } from '@playwright/test';
import { test, expect, getAdminToken, type TestProject, type TestUser } from '../../lib/fixtures';
import * as api from '../../lib/api';
import { LOOM_WORKSPACE, createLoggedInUser, ensureLoomAgent, stubSessions } from '../../lib/loom';

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';

/** A repository mapped to the stub's workspace, assigned to the project, the bot a member, and an item linked to it. */
async function setUp(request: APIRequestContext, testUser: TestUser, testProject: TestProject) {
  const adminToken = getAdminToken();
  const botId = await ensureLoomAgent(request, adminToken);
  await api.addMember(request, testUser.token, testProject.key, botId, 'member');
  const suffix = randomUUID().slice(0, 8);
  const repo = await api.createNamespaceRepository(request, adminToken, 'default', {
    url: `https://git.example.test/e2e/agent-${suffix}`,
    name: `agent-repo-${suffix}`,
  });
  await api.updateNamespaceRepository(request, adminToken, 'default', repo.id, { loom_workspace: LOOM_WORKSPACE });
  await api.assignProjectRepository(request, testUser.token, testProject.key, repo.id);
  const item = await api.createWorkItem(request, testUser.token, testProject.key, {
    title: 'Fix login redirect', type: 'task', repository_ids: [repo.id],
  });
  return { repo, item, displayId: `${testProject.key}-${item.item_number}` };
}

test.describe('Agent sessions', () => {
  test('start an agent, answer its question, reply, and the agent can use its key', async ({ page, request, testUser, testProject }) => {
    const { repo, item, displayId } = await setUp(request, testUser, testProject);
    try {
      await page.goto(`/d/projects/${testProject.key}/items/${item.item_number}`);

      // Start from the header.
      await page.getByRole('button', { name: 'Start agent', exact: true }).first().click();
      const dialog = page.getByRole('dialog');
      await expect(dialog.getByRole('heading', { name: `Start an agent on ${displayId}`, exact: true })).toBeVisible();
      await expect(dialog.getByRole('combobox', { name: 'Repository', exact: true })).toHaveValue(repo.id);
      await dialog.getByLabel('Extra instructions (optional)', { exact: true }).fill('Start with the API side only.');
      await dialog.getByRole('button', { name: 'Start agent', exact: true }).click();
      await expect(dialog).not.toBeVisible({ timeout: 15000 });

      // The Agent tab opens on the waiting session: the first turn and the question.
      await expect(page.getByText('I read the item and have a question before I start.')).toBeVisible({ timeout: 15000 });
      const needsYou = page.getByRole('region', { name: 'Needs you', exact: true });
      await expect(needsYou.getByText('Which approach should I take?')).toBeVisible();

      // What Weaver sent loom.
      const sent = (await stubSessions(request)).find((s) => s.created.title.startsWith(`[${displayId}]`));
      expect(sent).toBeTruthy();
      expect(sent!.created.workspace).toBe(LOOM_WORKSPACE);
      expect(sent!.created.prompt).toContain(`Prefix every commit message with [${displayId}].`);
      expect(sent!.created.prompt).toContain('Start with the API side only.');
      const env = sent!.created.mcp_servers?.weaver?.env ?? {};
      expect(env.WEAVER_URL).toBe('http://api:8080');
      expect(env.WEAVER_NAMESPACE).toBe('default');
      expect(env.WEAVER_API_KEY).toMatch(/^wvk_/);

      // The minted key reads the item as the bot.
      const asBot = await request.get(`${BASE_URL}/api/v1/default/projects/${testProject.key}/items/${item.item_number}`, {
        headers: { Authorization: `Bearer ${env.WEAVER_API_KEY}` },
      });
      expect(asBot.status()).toBe(200);

      // Answer the question.
      await needsYou.getByRole('radio', { name: 'Small fix' }).check();
      await needsYou.getByRole('button', { name: 'Answer', exact: true }).click();
      await expect(page.getByText('Got it: Small fix. Working on it now.')).toBeVisible({ timeout: 15000 });
      await expect(needsYou).not.toBeVisible();

      // Reply.
      await page.getByLabel('Reply', { exact: true }).fill('Please add a regression test.');
      await page.getByRole('button', { name: 'Send', exact: true }).click();
      await expect(page.getByText('Noted: Please add a regression test.')).toBeVisible({ timeout: 15000 });

      const after = (await stubSessions(request)).find((s) => s.id === sent!.id)!;
      expect(after.answers).toEqual([
        { ask: 'ask-1', body: { answers: { 'Which approach should I take?': { labels: ['Small fix'] } } } },
      ]);
      expect(after.replies).toEqual(['Please add a regression test.']);

      // A second start is refused while this one is active: the header shows the badge instead.
      await expect(page.getByRole('button', { name: 'Start agent', exact: true })).toHaveCount(0);
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });

  test('a viewer sees no Start button', async ({ browser, request, testUser, testProject }) => {
    const { repo, item } = await setUp(request, testUser, testProject);
    const viewer = await createLoggedInUser(request, getAdminToken(), `e2e-viewer-${randomUUID().slice(0, 8)}@test.local`, 'E2E Viewer');
    await api.addMember(request, testUser.token, testProject.key, viewer.id, 'viewer');
    const context = await browser.newContext({
      storageState: { cookies: [], origins: [{ origin: BASE_URL, localStorage: [{ name: 'weaver_token', value: viewer.token }] }] },
    });
    try {
      const page = await context.newPage();
      await page.goto(`/d/projects/${testProject.key}/items/${item.item_number}`);
      await page.getByRole('button', { name: 'Agent', exact: true }).click();
      await expect(page.getByText('No agent has worked on this item yet.')).toBeVisible({ timeout: 10000 });
      await expect(page.getByRole('button', { name: 'Start agent', exact: true })).toHaveCount(0);
    } finally {
      await context.close();
      await api.deactivateUser(request, getAdminToken(), viewer.id).catch(() => {});
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });
});
```

(`page.getByRole('region', { name: 'Needs you' })` is `NeedsYou`'s `<section aria-label>`. The two "Start agent" buttons — header and dialog — are told apart by scoping to the dialog.)

- [ ] **Step 2: Typecheck**

Run: `loom job run -d "e2e typecheck" -- nix develop -c sh -c 'cd test/e2e && npx tsc --noEmit -p .'`
Expected: exit 0. If `TestProject`/`TestUser` are not exported as types from `lib/fixtures.ts`, they are (`export interface TestUser`, `export interface TestProject`).

- [ ] **Step 3: Commit**

```bash
git add test/e2e/tests/workitems/agent-session.spec.ts
git commit -m "Cover starting and talking to an agent in E2E" -- test/e2e/tests/workitems/agent-session.spec.ts
```

---

### Task 5: Run the E2E suite

- [ ] **Step 1: Run it**

Run (background, several minutes): `loom job run -d "e2e" -- nix develop -c make test-e2e > /tmp/e2e.log 2>&1`
Expected: `## E2E tests passed`. Plans 1 and 2 meet Postgres and a browser here for the first time, so expect to fix real defects: the migration, the repository SQL, the UI flow. Fix each in the file that owns it, rerun, and commit each fix by path with a message naming what broke. Failures in specs this work never touched, that also fail on `main`, are reported, not fixed.

- [ ] **Step 2: Read the report on failure**

`test/e2e/playwright-report/` holds the HTML report; `test/e2e/test-results/` the traces and screenshots of failures.

---

### Task 6: Docs

**Files:**
- Modify: `docs/ARCHITECTURE.md` (after "### Source repositories", before "### Identity and data patterns"; and "## E2E stack")
- Modify: `MANUAL_INSTALL.md` (append after section 8)
- Modify: `README.md` ("### Integrations & Monitoring")

- [ ] **Step 1: ARCHITECTURE**

Insert before `### Identity and data patterns`:

```markdown
### Loom agent sessions

Optional (`LOOM_*`, `api/internal/config/loom.go`): a member starts a [loom](https://github.com/aidan-bailey/loom)
session from a work item, and the item's Agent tab shows it. Loom runs on the same machine; the
API and worker reach its integration listener at `LOOM_URL` with a bearer token
(`api/internal/loom`), through `host.docker.internal` in Compose.

- `AgentSessionService` (`api/internal/service/agent_session.go`) owns the rules. A start
  inserts the `loom_sessions` row first (the partial unique index `loom_sessions_active` allows
  one active session per item), mints a read+write key for the bot user (`LOOM_AGENT_USER`,
  30-day backstop expiry) and stores its ID, then asks loom to create the session with the
  prompt (`agent_prompt.tmpl`) and an `mcp_servers` entry carrying the key. Each step's failure
  undoes the ones before it.
- The relay (`…/items/{itemNumber}/agent-session`, `/turns`, `/send`, `/asks/{ask}/answer`) passes
  loom's JSON through unchanged; the frontend's `web/src/api/loomTypes.ts` copies loom's types.
- The worker's `loom.sync` periodic task (30 s) stores each active session's status, group and
  verdict, ends a session loom no longer has, gives up a start that never got loom's ID, and
  revokes the ended session's key. A relay that meets a 404 ends the row at once.
- `source_repositories.loom_workspace` maps a repository to a loom workspace by name.
- The frontend polls: 5 s while the Agent tab is open on a live session, 30 s otherwise. The
  conversation components in `web/src/components/agent/` are ported from loom's web app.
```

In `## E2E stack`, change "and a GitHub API stub, `test/e2e/stubs/github/server.mjs`)" to "a GitHub API stub, `test/e2e/stubs/github/server.mjs`, and a loom stub, `test/e2e/stubs/loom/server.mjs`, whose `/__stub/sessions` shows what Weaver sent it)".

- [ ] **Step 2: MANUAL_INSTALL**

Append:

```markdown
## 9. Loom agent sessions (optional)

With [loom](https://github.com/aidan-bailey/loom) running on the same machine, members can start a loom agent session from a work item and follow it, answer its questions and reply from the item's **Agent** tab.

1. **Turn on loom's integration listener** where Weaver's API can reach it, and add a token for Weaver:
   - Docker Compose: listen on the Docker bridge, for example `loom integration enable --listen 172.17.0.1:7421`; Weaver reaches it as `http://host.docker.internal:7421` (`docker-compose.yml` maps `host.docker.internal` for the API and worker).
   - API on the host: `loom integration enable --listen 127.0.0.1:7421`.
   - `loom integration token add weaver` prints the token once. A token reaches only the sessions it created, so to rotate it, revoke and re-add **the same name**; a new name would leave Weaver's running sessions behind.
2. **Create the agent user** in Weaver (System Settings → Directory), for example "Weaver Agent", and add it as a **member** of every project agents should work in. Its comments show under this name.
3. **Install `weaver-mcp`** on the loom host, on the loom daemon's `PATH` (see the MCP server section of the README).
4. **Set the environment** for both the API and the worker:

   | Variable | Value |
   |---|---|
   | `LOOM_URL` | The listener, e.g. `http://host.docker.internal:7421` |
   | `LOOM_TOKEN` or `LOOM_TOKEN_FILE` | The token from step 1 |
   | `LOOM_AGENT_USER` | The agent user's email |
   | `LOOM_AGENT_WEAVER_URL` | Weaver's URL as the agent on the host reaches it, e.g. `http://localhost:8080` |
   | `LOOM_AGENT_MCP_COMMAND` | Optional; default `weaver-mcp` |
   | `LOOM_WEB_URL` | Optional; loom's web app, for the **Open in loom** link |

5. **Map repositories to loom workspaces**: in **Repositories**, edit a repository and pick its **Loom workspace**.
6. Check **System Settings → Integrations → Loom**: loom reachable, the agent user active.

Each session gets its own key for the agent user, revoked when the session ends (and expiring after 30 days at the latest). Deleting a work item ends its session in Weaver; the loom session keeps running without Weaver access.
```

- [ ] **Step 3: README**

Under `### Integrations & Monitoring`, add:

```markdown
- **Loom agent sessions** (optional): start a [loom](https://github.com/aidan-bailey/loom) agent from a work item, then answer its questions and reply from the item's Agent tab
```

- [ ] **Step 4: Docs lint**

Run: `loom job run -d "docs lint" -- nix develop -c make lint-docs`
Expected: `## Docs lint passed`. (It checks `docs/ARCHITECTURE.md`'s links and backticked paths: every path above exists after plans 1–2.)

- [ ] **Step 5: Commit**

```bash
git add docs/ARCHITECTURE.md MANUAL_INSTALL.md README.md
git commit -m "Document loom agent sessions" -- docs/ARCHITECTURE.md MANUAL_INSTALL.md README.md
```
