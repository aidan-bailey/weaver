import { randomUUID } from 'crypto';
import type { APIRequestContext } from '@playwright/test';
import { test, expect, getAdminToken, type TestProject, type TestUser } from '../../lib/fixtures';
import * as api from '../../lib/api';
import { LOOM_WORKSPACE, createLoggedInUser, ensureLoomAgent, stubSessions, stubWeaver } from '../../lib/loom';

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';

// The memory store's guarantees rest on Postgres (row locks, version
// numbering, tombstones), which no Go test reaches; this spec proves them
// through the API.

/** A generic repository assigned to the project, mapped to the stub's workspace, with the Loom Agent a member. */
async function setUp(request: APIRequestContext, testUser: TestUser, testProject: TestProject) {
  const adminToken = getAdminToken();
  const botId = await ensureLoomAgent(request, adminToken);
  await api.addMember(request, testUser.token, testProject.key, botId, 'member');
  const suffix = randomUUID().slice(0, 8);
  const repo = await api.createNamespaceRepository(request, adminToken, 'default', {
    url: `https://git.example.test/e2e/mem-${suffix}`,
    name: `mem-repo-${suffix}`,
  });
  await api.updateNamespaceRepository(request, adminToken, 'default', repo.id, { loom_workspace: LOOM_WORKSPACE });
  await api.assignProjectRepository(request, testUser.token, testProject.key, repo.id);
  return { repo, suffix };
}

function memories(repoId: string, route = '') {
  return `${BASE_URL}/api/v1/repositories/${repoId}/memories${route}`;
}

function auth(token: string) {
  return { Authorization: `Bearer ${token}` };
}

async function put(request: APIRequestContext, token: string, repoId: string, path: string, data: Record<string, unknown>) {
  return request.put(memories(repoId, `/file?path=${encodeURIComponent(path)}`), { headers: auth(token), data });
}

async function errorKey(res: { json(): Promise<any> }): Promise<string> {
  return (await res.json()).error?.error_key;
}

test.describe('Repository memories API', () => {
  test('versions survive delete and re-create, and history pages by cursor', async ({ request, testUser, testProject }) => {
    const { repo } = await setUp(request, testUser, testProject);
    try {
      const tok = testUser.token;
      let res = await put(request, tok, repo.id, 'a.md', { content: 'one' });
      expect(res.status()).toBe(201);
      let body = (await res.json()).data;
      expect(body.version).toBe(1);
      expect(body.author).toBe('human');

      res = await put(request, tok, repo.id, 'a.md', { content: 'one' });
      expect(res.status()).toBe(200);
      expect((await res.json()).data.version).toBe(1);

      res = await put(request, tok, repo.id, 'a.md', { content: 'two' });
      expect(res.status()).toBe(201);
      expect((await res.json()).data.version).toBe(2);

      res = await request.delete(memories(repo.id, '/file?path=a.md'), { headers: auth(tok) });
      expect(res.status()).toBe(204);

      res = await request.get(memories(repo.id, '/file?path=a.md'), { headers: auth(tok) });
      expect(res.status()).toBe(404);
      expect(await errorKey(res)).toBe('memory_file_not_found');

      res = await request.get(memories(repo.id), { headers: auth(tok) });
      expect((await res.json()).data.files.map((f: { path: string }) => f.path)).not.toContain('a.md');

      // The old content again: a new version, not a no-op against the tombstone.
      res = await put(request, tok, repo.id, 'a.md', { content: 'two' });
      expect(res.status()).toBe(201);
      expect((await res.json()).data.version).toBe(4);

      res = await request.get(memories(repo.id, '/versions?path=a.md'), { headers: auth(tok) });
      body = (await res.json()).data;
      expect(body.versions.map((v: { version: number }) => v.version)).toEqual([4, 3, 2, 1]);
      expect(body.versions[1].deleted).toBe(true);
      for (const v of body.versions) expect(v).not.toHaveProperty('content');
      expect(body.next_cursor).toBeNull();

      res = await request.get(memories(repo.id, '/versions?path=a.md&limit=2'), { headers: auth(tok) });
      body = (await res.json()).data;
      expect(body.versions.map((v: { version: number }) => v.version)).toEqual([4, 3]);
      expect(body.next_cursor).toEqual(expect.any(String));
      res = await request.get(memories(repo.id, `/versions?path=a.md&limit=2&cursor=${body.next_cursor}`), { headers: auth(tok) });
      body = (await res.json()).data;
      expect(body.versions.map((v: { version: number }) => v.version)).toEqual([2, 1]);
      expect(body.next_cursor).toBeNull();

      // One old version, with its content.
      const v1 = body.versions[1].id;
      res = await request.get(memories(repo.id, `/versions/${v1}`), { headers: auth(tok) });
      expect((await res.json()).data.content).toBe('one');
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });

  test('ever_written stays true once every file is deleted', async ({ request, testUser, testProject }) => {
    const { repo } = await setUp(request, testUser, testProject);
    try {
      const tok = testUser.token;
      const list = async () => (await (await request.get(memories(repo.id), { headers: auth(tok) })).json()).data;

      let set = await list();
      expect(set.files).toEqual([]);
      expect(set.ever_written).toBe(false);

      expect((await put(request, tok, repo.id, 'only.md', { content: 'x' })).status()).toBe(201);
      expect((await list()).ever_written).toBe(true);

      expect((await request.delete(memories(repo.id, '/file?path=only.md'), { headers: auth(tok) })).status()).toBe(204);
      set = await list();
      // Emptied, not never written: Loom must not import into it again.
      expect(set.files).toEqual([]);
      expect(set.ever_written).toBe(true);
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });

  test('the key Weaver gives Loom at startup writes as Claude', async ({ request, testUser, testProject }) => {
    // The API pushes the key once the Loom Agent user exists, retrying with
    // backoff up to 30 s apart, so a fresh stack may take that long.
    test.setTimeout(90_000);
    const { repo } = await setUp(request, testUser, testProject);
    try {
      await expect
        .poll(async () => (await stubWeaver(request)).api_key, { timeout: 60_000, intervals: [1_000] })
        .toMatch(/^wvk_/);
      const sent = await stubWeaver(request);
      expect(sent.url).toBe('http://api:8080');

      const res = await put(request, sent.api_key!, repo.id, 'synced.md', {
        content: 'from loom\n',
        loom_workspace: LOOM_WORKSPACE,
        agent: 'loom-watcher',
      });
      expect(res.status()).toBe(201);
      const body = (await res.json()).data;
      expect(body.author).toBe('claude');
      expect(body.user.display_name).toBe('Loom Agent');
      expect(body.agent).toBe('loom-watcher');
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });

  test('identical writes at the same moment store one version', async ({ request, testUser, testProject }) => {
    const { repo } = await setUp(request, testUser, testProject);
    try {
      const tok = testUser.token;
      expect((await put(request, tok, repo.id, 'race.md', { content: 'one' })).status()).toBe(201);
      // The waiters block on the file row's lock while the first commits; each
      // must then see the new content and write nothing.
      const results = await Promise.all(
        Array.from({ length: 6 }, () => put(request, tok, repo.id, 'race.md', { content: 'two' })),
      );
      const statuses = results.map((r) => r.status()).sort();
      expect(statuses).toEqual([200, 200, 200, 200, 200, 201]);
      const history = (await (await request.get(memories(repo.id, '/versions?path=race.md'), { headers: auth(tok) })).json()).data;
      expect(history.versions.map((v: { version: number }) => v.version)).toEqual([2, 1]);
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });

  test('MEMORY.md is never stored', async ({ request, testUser, testProject }) => {
    const { repo } = await setUp(request, testUser, testProject);
    try {
      for (const path of ['MEMORY.md', 'memory.md']) {
        const res = await put(request, testUser.token, repo.id, path, { content: '- [x](x.md)' });
        expect(res.status()).toBe(400);
        expect(await errorKey(res)).toBe('memory_index_not_storable');
      }
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });

  test('a viewer reads but cannot write, and an outsider sees nothing', async ({ request, testUser, testProject }) => {
    const { repo, suffix } = await setUp(request, testUser, testProject);
    try {
      const adminToken = getAdminToken();
      const viewer = await createLoggedInUser(request, adminToken, `mem-viewer-${suffix}@e2e.test`, 'Memory Viewer');
      await api.addMember(request, testUser.token, testProject.key, viewer.id, 'viewer');
      const outsider = await createLoggedInUser(request, adminToken, `mem-outsider-${suffix}@e2e.test`, 'Memory Outsider');

      expect((await request.get(memories(repo.id), { headers: auth(viewer.token) })).status()).toBe(200);
      const res = await put(request, viewer.token, repo.id, 'v.md', { content: 'x' });
      expect(res.status()).toBe(403);
      expect(await errorKey(res)).toBe('memory_write_forbidden');

      expect((await request.get(memories(repo.id), { headers: auth(outsider.token) })).status()).toBe(404);
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });

  test("the Loom Agent's writes are recorded as Claude's and indexed", async ({ request, testUser, testProject }) => {
    const { repo } = await setUp(request, testUser, testProject);
    try {
      // Weaver mints the Loom Agent a key when it starts an agent session.
      const item = await api.createWorkItem(request, testUser.token, testProject.key, {
        title: 'Remember things', type: 'task', repository_ids: [repo.id], assignee_id: testUser.id,
      });
      const displayId = `${testProject.key}-${item.item_number}`;
      const sessionUrl = `${BASE_URL}/api/v1/default/projects/${testProject.key}/items/${item.item_number}/agent-session`;
      const started = await request.post(sessionUrl, { headers: auth(testUser.token), data: {} });
      expect(started.status()).toBe(201);
      const sent = (await stubSessions(request)).find((s) => s.created.title.startsWith(`[${displayId}]`));
      const botKey = sent?.created.mcp_servers?.weaver?.env?.WEAVER_API_KEY;
      expect(botKey).toMatch(/^wvk_/);

      const res = await put(request, botKey!, repo.id, 'b.md', {
        content: '---\nname: Bee\ndescription: the b one\n---\nbody\n',
        loom_workspace: LOOM_WORKSPACE,
        agent: 'claude-code',
      });
      expect(res.status()).toBe(201);
      const body = (await res.json()).data;
      expect(body.author).toBe('claude');
      expect(body.user.display_name).toBe('Loom Agent');
      expect(body.loom_workspace).toBe(LOOM_WORKSPACE);
      expect(body.agent).toBe('claude-code');

      const list = (await (await request.get(memories(repo.id), { headers: auth(testUser.token) })).json()).data;
      expect(list.index).toContain('- [Bee](b.md) — the b one');
      expect(list.files.find((f: { path: string }) => f.path === 'b.md').author).toBe('claude');
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });
});

async function search(request: APIRequestContext, token: string, params: Record<string, string>) {
  return request.get(`${BASE_URL}/api/v1/memories/search?${new URLSearchParams(params)}`, { headers: auth(token) });
}

interface Hit {
  repository: { id: string };
  path: string;
  version: number;
  current_version: number;
  status: string;
  deleted_at: string | null;
  snippet: string;
}

async function hits(res: { status(): number; json(): Promise<any> }): Promise<Hit[]> {
  expect(res.status()).toBe(200);
  return (await res.json()).data.results;
}

test.describe('Repository memory search API', () => {
  test('finds current, superseded and deleted files once each', async ({ request, testUser, testProject }) => {
    const { repo, suffix } = await setUp(request, testUser, testProject);
    try {
      const user = testUser.token;
      const tok = `zq${suffix}`;
      expect((await put(request, user, repo.id, 'cur.md', { content: `alpha ${tok}` })).status()).toBe(201);
      expect((await put(request, user, repo.id, 'old.md', { content: `${tok} beta` })).status()).toBe(201);
      expect((await put(request, user, repo.id, 'old.md', { content: 'gamma' })).status()).toBe(201);
      expect((await put(request, user, repo.id, 'both.md', { content: `${tok} one` })).status()).toBe(201);
      expect((await put(request, user, repo.id, 'both.md', { content: `${tok} two` })).status()).toBe(201);
      expect((await put(request, user, repo.id, 'del.md', { content: `${tok} delta` })).status()).toBe(201);
      expect((await request.delete(memories(repo.id, '/file?path=del.md'), { headers: auth(user) })).status()).toBe(204);

      let found = await hits(await search(request, user, { q: tok }));
      expect(found.map((h) => h.path).sort()).toEqual(['both.md', 'cur.md', 'del.md', 'old.md']);
      const by = (path: string) => found.find((h) => h.path === path)!;

      expect(by('cur.md')).toMatchObject({ status: 'current', version: 1, current_version: 1 });
      expect(by('cur.md').snippet).toContain(`**${tok}**`);
      expect(by('old.md')).toMatchObject({ status: 'superseded', version: 1, current_version: 2 });
      expect(by('both.md')).toMatchObject({ status: 'current', version: 2 });
      expect(by('del.md')).toMatchObject({ status: 'deleted', version: 1, current_version: 2 });
      expect(by('del.md').deleted_at).toBeTruthy();

      // Writing the path again ends the deletion: the old match is superseded.
      expect((await put(request, user, repo.id, 'del.md', { content: 'epsilon' })).status()).toBe(201);
      found = await hits(await search(request, user, { q: tok }));
      expect(found).toHaveLength(4);
      expect(found.find((h) => h.path === 'del.md')).toMatchObject({
        status: 'superseded', version: 1, current_version: 3, deleted_at: null,
      });
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });

  test('an outsider finds nothing, an admin finds all, repository_id narrows, deleted repositories drop out', async ({ request, testUser, testProject }) => {
    const { repo: repoA, suffix } = await setUp(request, testUser, testProject);
    const adminToken = getAdminToken();
    let repoB: { id: string } | undefined;
    try {
      repoB = await api.createNamespaceRepository(request, adminToken, 'default', {
        url: `https://git.example.test/e2e/mem-b-${suffix}`,
        name: `mem-repo-b-${suffix}`,
      });
      await api.assignProjectRepository(request, testUser.token, testProject.key, repoB.id);
      const user = testUser.token;
      const tok = `zq${suffix}`;
      expect((await put(request, user, repoA.id, 'a.md', { content: tok })).status()).toBe(201);
      expect((await put(request, user, repoB.id, 'b.md', { content: tok })).status()).toBe(201);

      expect(await hits(await search(request, user, { q: tok }))).toHaveLength(2);
      const narrowed = await hits(await search(request, user, { q: tok, repository_id: repoA.id }));
      expect(narrowed.map((h) => h.path)).toEqual(['a.md']);

      const outsider = await createLoggedInUser(request, adminToken, `mem-search-outsider-${suffix}@e2e.test`, 'Memory Searcher');
      expect(await hits(await search(request, outsider.token, { q: tok }))).toHaveLength(0);
      expect((await search(request, outsider.token, { q: tok, repository_id: repoA.id })).status()).toBe(404);

      expect(await hits(await search(request, adminToken, { q: tok }))).toHaveLength(2);

      await api.deleteNamespaceRepository(request, adminToken, 'default', repoB.id);
      repoB = undefined;
      const remaining = await hits(await search(request, user, { q: tok }));
      expect(remaining.map((h) => h.path)).toEqual(['a.md']);
    } finally {
      if (repoB) await api.deleteNamespaceRepository(request, adminToken, 'default', repoB.id);
      await api.deleteNamespaceRepository(request, adminToken, 'default', repoA.id);
    }
  });

  test('stop words and stray syntax return 200, and a missing q is 400', async ({ request, testUser }) => {
    const user = testUser.token;
    const stop = await search(request, user, { q: 'the' });
    expect(await hits(stop)).toEqual([]);
    expect(Array.isArray((await stop.json()).data.facts.results)).toBe(true);
    for (const q of ['"unclosed', '-', 'or']) {
      const res = await search(request, user, { q });
      expect(res.status()).toBe(200);
      expect(Array.isArray((await res.json()).data.facts.results)).toBe(true);
    }
    const res = await search(request, user, {});
    expect(res.status()).toBe(400);
  });

  test('a worst-case file near 256 KiB is written and indexed up to 100,000 characters', async ({ request, testUser, testProject }) => {
    const { repo, suffix } = await setUp(request, testUser, testProject);
    try {
      const head = `zqh${suffix}`;
      const tail = `zqt${suffix}`;
      // Many distinct short lexemes make the tsvector as large as the content allows.
      let content = head;
      let bytes = Buffer.byteLength(`${content} ${tail}`, 'utf8');
      for (let i = 1; ; i++) {
        const hex = i.toString(16);
        const word = ` Ⱥ${hex}-Ⱥq${hex}`;
        const size = Buffer.byteLength(word, 'utf8');
        if (bytes + size > 262000) break;
        content += word;
        bytes += size;
      }
      content += ` ${tail}`;

      const res = await put(request, testUser.token, repo.id, 'big.md', { content });
      expect(res.status()).toBe(201);
      expect(await hits(await search(request, testUser.token, { q: head }))).toHaveLength(1);
      // The tail sits past the first 100,000 characters, which is all that is indexed.
      expect(await hits(await search(request, testUser.token, { q: tail }))).toHaveLength(0);
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });

  test('a file of 4-byte characters near 256 KiB is written and searchable', async ({ request, testUser, testProject }) => {
    // The 100,000-character cap does not bind here (256 KiB of 4-byte characters is about
    // 65,000 characters), so the content cap alone bounds the tsvector: this is the worst
    // measured pattern, hyphenated pairs of distinct ideographs, at about 72% of the 1 MB limit.
    const { repo, suffix } = await setUp(request, testUser, testProject);
    try {
      const head = `zqi${suffix}`;
      const pairs: string[] = [];
      let bytes = Buffer.byteLength(head, 'utf8');
      for (let i = 0; ; i++) {
        const pair = String.fromCodePoint(0x20000 + 2 * i) + '-' + String.fromCodePoint(0x20001 + 2 * i);
        const size = Buffer.byteLength(` ${pair}`, 'utf8');
        if (bytes + size > 262000) break;
        pairs.push(pair);
        bytes += size;
      }
      const content = `${head} ${pairs.join(' ')}`;
      expect(Buffer.byteLength(content, 'utf8')).toBeLessThanOrEqual(262000);
      expect(Buffer.byteLength(content, 'utf8')).toBeGreaterThan(250000);

      const res = await put(request, testUser.token, repo.id, 'wide.md', { content });
      expect(res.status()).toBe(201);
      expect(await hits(await search(request, testUser.token, { q: head }))).toHaveLength(1);
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });

  test('a negation-only query never matches a deleted file by its tombstone', async ({ request, testUser, testProject }) => {
    // A tombstone's empty tsvector satisfies a negated term, so the query must exclude
    // tombstones from matching: one that did would be a hit with a NULL snippet and a 500.
    const { repo, suffix } = await setUp(request, testUser, testProject);
    try {
      const user = testUser.token;
      const tok = `zq${suffix}`;
      const never = `zqnever${suffix}`;
      expect((await put(request, user, repo.id, 'del.md', { content: `${tok} delta` })).status()).toBe(201);
      expect((await request.delete(memories(repo.id, '/file?path=del.md'), { headers: auth(user) })).status()).toBe(204);
      expect((await put(request, user, repo.id, 'live.md', { content: 'epsilon' })).status()).toBe(201);

      for (const q of [`-${never}`, `${tok} or -${never}`]) {
        const found = await hits(await search(request, user, { q, repository_id: repo.id }));
        for (const h of found) expect(typeof h.snippet).toBe('string');
        const del = found.find((h) => h.path === 'del.md')!;
        expect(del).toMatchObject({ status: 'deleted', version: 1 });
        expect(found.find((h) => h.path === 'live.md')).toMatchObject({ status: 'current' });
      }
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });
});
