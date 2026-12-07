import { randomUUID } from 'crypto';
import type { APIRequestContext } from '@playwright/test';
import { test as base, expect, getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';
import { createLoggedInUser } from '../../lib/loom';

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';
// The same test playwright.config.ts uses for `isDocker`: BASE_URL names the stack's web
// container rather than localhost (the Vite dev server).
const IN_DOCKER_STACK = !!process.env.BASE_URL && !process.env.BASE_URL.includes('localhost');

// Fact search in GET /api/v1/memories/search, against the Graphiti stub
// (test/e2e/stubs/graphiti/server.mjs) and the Ollama embedding stub
// (test/e2e/stubs/ollama/server.mjs) in the E2E stack. The SQL is Postgres-only, so only this
// spec runs it. The repository is assigned to the project but never mirrored, as in
// memory-facts.spec.ts.
const test = base.extend<{ repo: { id: string; name: string } }>({
  repo: async ({ request, testUser, testProject }, use) => {
    const name = `memfactsearch-${randomUUID().slice(0, 8)}`;
    const repo = await api.createNamespaceRepository(request, getAdminToken(), 'default', {
      url: `https://git.example.test/e2e/${name}`,
      name,
    });
    try {
      await api.assignProjectRepository(request, testUser.token, testProject.key, repo.id);
      await use({ id: repo.id, name });
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  },
});

async function putMemory(request: APIRequestContext, token: string, repoId: string, path: string, content: string) {
  const res = await request.put(`${BASE_URL}/api/v1/repositories/${repoId}/memories/file?path=${encodeURIComponent(path)}`, {
    headers: { Authorization: `Bearer ${token}` },
    data: { content },
  });
  expect(res.ok(), `PUT ${path}: ${res.status()}`).toBe(true);
}

function search(request: APIRequestContext, token: string, params: Record<string, string>) {
  return request.get(`${BASE_URL}/api/v1/memories/search?${new URLSearchParams(params)}`, {
    headers: { Authorization: `Bearer ${token}` },
  });
}

interface Source {
  path: string;
  version: number;
  version_id: string;
}

interface FactResult {
  fact: string;
  kind: string;
  valid: boolean;
  current_in: string[];
  repository: { id: string };
  invalidated_by: Source | null;
  replaced_by: { id: string; fact: string }[];
  sources: Source[];
}

const CI_FACT = 'ci: run the suite inside docker';
const DEV_DB = 'tests: use the dev DB';
const WORKTREE_DB = 'tests: run on a worktree DB';

test.describe('Memory fact search', () => {
  // Only the Docker stack runs the stubs. There a missing one means the compose environment
  // lost it, so the requests below fail instead of the spec vanishing green.
  test.skip(!IN_DOCKER_STACK, 'needs the Graphiti and Ollama stubs, which only the Docker stack runs');

  test('finds facts by meaning and keyword, with replacements and sources, only for readers', async ({ request, testUser, repo }) => {
    // Three ingests and an embed pass, each on a one-second tick.
    test.setTimeout(120_000);
    const token = testUser.token;
    // The order matters: the Graphiti stub invalidates the older fact of a subject.
    await putMemory(request, token, repo.id, 'ci.md', `---\nname: CI\n---\n- ${CI_FACT}\n`);
    await putMemory(request, token, repo.id, 'feedback-db.md', `---\nname: Tests\n---\n- ${DEV_DB}\n`);
    await putMemory(request, token, repo.id, 'db-setup.md', `---\nname: DB\n---\n- ${WORKTREE_DB}\n`);

    // "containers" shares no word with the fact or its file; only the stub's embedding relates
    // it to "docker". Poll until the worker has ingested and embedded the fact.
    let body: { data: { results: unknown[]; facts: { mode: string; results: FactResult[] } } } | undefined;
    await expect(async () => {
      const res = await search(request, token, { q: 'containers', repository_id: repo.id });
      expect(res.status()).toBe(200);
      body = await res.json();
      expect(body!.data.facts.results.map((f) => f.fact)).toContain(CI_FACT);
    }).toPass({ timeout: 60_000, intervals: [1000, 2000] });
    expect(body!.data.facts.mode).toBe('hybrid');
    expect(body!.data.results).toEqual([]);

    // The old fact is invalid, and the keyword list finds it. A repository counts as caught up
    // as soon as nothing is pending, and a one-second ingest tick can land between two of the
    // PUTs above, so the containers poll can pass while the DB files are still pending: poll
    // this whole block too.
    let devDb: FactResult | undefined;
    await expect(async () => {
      const keyword = await search(request, token, { q: 'dev DB', repository_id: repo.id });
      expect(keyword.status()).toBe(200);
      devDb = ((await keyword.json()).data.facts.results as FactResult[]).find((f) => f.fact === DEV_DB);
      expect(devDb, `no fact "${DEV_DB}" in the results`).toBeDefined();
      expect(devDb!.valid).toBe(false);
      expect(devDb!.kind).toBe('memory');
      expect(devDb!.replaced_by.map((r) => r.fact)).toContain(WORKTREE_DB);
      expect(devDb!.invalidated_by?.path).toBe('db-setup.md');
      expect(devDb!.current_in).toEqual(['feedback-db.md']);
      expect(devDb!.sources[0].path).toBe('feedback-db.md');
      expect(devDb!.sources[0].version).toBe(1);
    }).toPass({ timeout: 60_000, intervals: [1000, 2000] });

    // The source link resolves to the version that stated the fact.
    const version = await request.get(`${BASE_URL}/api/v1/repositories/${repo.id}/memories/versions/${devDb!.sources[0].version_id}`, {
      headers: { Authorization: `Bearer ${token}` },
    });
    expect(version.status()).toBe(200);
    expect((await version.json()).data.content).toContain('use the dev DB');

    // The owner's unscoped search finds the fact, so the outsider's empty result below means
    // something.
    const ownerOpen = await search(request, token, { q: 'containers' });
    expect(ownerOpen.status()).toBe(200);
    expect(((await ownerOpen.json()).data.facts.results as FactResult[]).map((f) => f.fact)).toContain(CI_FACT);

    // A user who cannot read the repository sees none of its facts, and cannot scope to it.
    const outsider = await createLoggedInUser(request, getAdminToken(), `e2e-factsearch-${randomUUID().slice(0, 8)}@test.local`, 'E2E Outsider');
    const open = await search(request, outsider.token, { q: 'containers' });
    expect(open.status()).toBe(200);
    const seen = (await open.json()).data.facts.results as FactResult[];
    expect(seen.filter((f) => f.repository.id === repo.id)).toEqual([]);
    const scoped = await search(request, outsider.token, { q: 'containers', repository_id: repo.id });
    expect(scoped.status()).toBe(404);
  });
});
