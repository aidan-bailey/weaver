import { randomUUID } from 'crypto';
import type { APIRequestContext, Page } from '@playwright/test';
import { test as base, expect, getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';
const GRAPHITI_STUB_URL = process.env.GRAPHITI_STUB_URL;
// The same test playwright.config.ts uses for `isDocker`: BASE_URL names the stack's web
// container rather than localhost (the Vite dev server).
const IN_DOCKER_STACK = !!process.env.BASE_URL && !process.env.BASE_URL.includes('localhost');

// The facts side of the memory audit page, against the Graphiti stub in the E2E stack
// (test/e2e/stubs/graphiti/server.mjs): the facts panel, the invalid-fact flag in the
// file list, and a proposal that is reviewed and accepted. The repository is assigned to the
// project but never mirrored, as in repo-memories.spec.ts.
const test = base.extend<{ repo: { id: string; name: string } }>({
  repo: async ({ request, testUser, testProject }, use) => {
    const name = `memfacts-${randomUUID().slice(0, 8)}`;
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

/** The invalid fact count the memory list (what the sidebar draws) gives the file at `path`. */
async function invalidFacts(request: APIRequestContext, token: string, repoId: string, path: string): Promise<number> {
  const res = await request.get(`${BASE_URL}/api/v1/repositories/${repoId}/memories`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  expect(res.ok(), `GET memories: ${res.status()}`).toBe(true);
  const files: { path: string; invalid_facts: number }[] = (await res.json()).data.files;
  return files.find((f) => f.path === path)?.invalid_facts ?? 0;
}

function sidebar(page: Page) {
  return page.getByRole('navigation', { name: 'Memory files' });
}

function versionRows(page: Page) {
  return page.getByRole('list', { name: 'File versions' }).getByRole('listitem');
}

function selectedVersion(page: Page, version: number) {
  return page.getByRole('region', { name: `Selected version v${version}` });
}

const FEEDBACK = 'feedback-tests.md';
const DEV_DB = 'tests: use the dev DB';
const WORKTREE_DB = 'tests: run on a worktree DB';

test.describe('Memory facts', () => {
  // Only the Docker stack runs the stub. There a missing GRAPHITI_STUB_URL means the compose
  // environment lost it, so the test below fails instead of the spec vanishing green.
  test.skip(!IN_DOCKER_STACK, 'needs the Graphiti stub, which only the Docker stack runs');

  test('an invalid fact is flagged, and accepting its proposal writes a curation version', async ({ page, request, testUser, testProject, repo }) => {
    // Two ingests and a curation draft, each on a one-second tick, then the accept.
    test.setTimeout(120_000);
    expect(GRAPHITI_STUB_URL, 'GRAPHITI_STUB_URL is unset in the Docker stack: check the playwright service in docker-compose.e2e.yml').toBeTruthy();
    const stubUrl = GRAPHITI_STUB_URL as string;
    await putMemory(request, testUser.token, repo.id, FEEDBACK, `---\nname: Tests\n---\n- ${DEV_DB}\n- commits: small\n`);
    await putMemory(request, testUser.token, repo.id, 'db-setup.md', `---\nname: DB\n---\n- ${WORKTREE_DB}\n`);

    // The worker ingests both versions on later ticks. The page reads the file list (the sidebar's flag) and
    // the file's facts (the panel) in separate requests, and polls the list only every 10 s, and only until the
    // repository has caught up: an ingest that lands between the two reads shows in the panel and not in the
    // row. Wait for the API to count the flag, then load the page, which reads both after the ingest.
    await expect
      .poll(() => invalidFacts(request, testUser.token, repo.id, FEEDBACK), {
        timeout: 60_000,
        intervals: [1000, 2000],
        message: `the worker never flagged a fact of ${FEEDBACK} invalid`,
      })
      .toBe(1);
    await page.goto(`/d/projects/${testProject.key}/repositories/${repo.id}/memories/${FEEDBACK}`);

    const facts = page.getByRole('complementary', { name: 'Facts' });
    const devDb = facts.getByRole('listitem').filter({ hasText: DEV_DB });
    await expect(devDb).toContainText('Invalid');
    await expect(devDb).toContainText('Replaced by');
    await expect(devDb).toContainText(WORKTREE_DB);
    await expect(facts.getByRole('listitem').filter({ hasText: 'commits: small' })).toContainText('Valid');

    // The file's row in the list carries the flag, and the open proposal is counted.
    const row = sidebar(page).getByRole('link', { name: new RegExp(`^${FEEDBACK.replace('.', '\\.')}`) });
    await expect(row).toContainText('1 invalid fact');
    // The draft follows the ingest by a debounce and a tick, and the page does not poll for it.
    await expect(async () => {
      await page.reload();
      await expect(sidebar(page).getByRole('link', { name: /^Proposals/ })).toContainText('1', { timeout: 3000 });
    }).toPass({ timeout: 30_000, intervals: [1000, 2000] });

    // A source link opens that version in the file's History tab.
    await devDb.getByRole('link', { name: 'v1', exact: true }).click();
    await expect(page).toHaveURL(/tab=history&v=/);
    await expect(selectedVersion(page, 1)).toBeVisible();

    // The proposal rewrites the file; its card shows the diff.
    await sidebar(page).getByRole('link', { name: /^Proposals/ }).click();
    const card = page.getByRole('article');
    await expect(card).toHaveCount(1);
    await expect(card.getByText(`Remove: ${DEV_DB}`, { exact: true })).toBeVisible();
    await expect(card.getByText(FEEDBACK, { exact: true })).toBeVisible();
    await expect(card.getByText(`- ${DEV_DB}`, { exact: true })).toBeVisible();
    await expect(card.getByText('−1', { exact: true })).toBeVisible();

    await card.getByRole('button', { name: 'Accept', exact: true }).click();
    const dialog = page.getByRole('dialog');
    await expect(dialog.getByRole('heading', { name: 'Accept this proposal?', exact: true })).toBeVisible();
    await dialog.getByRole('button', { name: 'Accept', exact: true }).click();

    // Accepting lands on the written file's History tab, at the curation version.
    await expect(page).toHaveURL(new RegExp(`/memories/${FEEDBACK.replace('.', '\\.')}\\?.*tab=history`));
    await expect(versionRows(page)).toHaveCount(2);
    const top = versionRows(page).first();
    await expect(top).toContainText('v2');
    await expect(top).toContainText('Curation');
    await expect(selectedVersion(page, 2)).toBeVisible();
    await expect(page.getByText('Proposal accepted')).toBeVisible();

    // The fact it removed is no longer flagged. The row must be there, or "not flagged" proves nothing.
    await expect(row).toBeVisible();
    await expect(row).not.toContainText('invalid fact');
    await expect(sidebar(page).getByRole('link', { name: /^Proposals/ })).toContainText('0');

    // A curation version is never sent to the graph. The worker ingests one version per repository
    // per one-second tick, oldest first, so a later ordinary write that reaches the stub proves
    // the ticks ran past the curation version: ingested, it would be listed before this write.
    const curationVersion = new URL(page.url()).searchParams.get('v');
    expect(curationVersion).toBeTruthy();
    const group = `repo_${repo.id.replaceAll('-', '')}`;
    const ingested = async (): Promise<string[]> => {
      const res = await request.get(`${stubUrl}/__stub/ingests`, { params: { group } });
      expect(res.ok()).toBe(true);
      return (await res.json()).version_ids;
    };
    await putMemory(request, testUser.token, repo.id, 'notes.md', '---\nname: Notes\n---\n- notes: written after the curation\n');
    await expect.poll(async () => (await ingested()).length, { timeout: 30_000, intervals: [500] }).toBe(3);
    // Keep watching across a few more ticks, in case the curation version is ingested late.
    const watchUntil = Date.now() + 4000;
    do {
      const ids = await ingested();
      expect(ids).toHaveLength(3);
      expect(ids).not.toContain(curationVersion);
      await page.waitForTimeout(500);
    } while (Date.now() < watchUntil);
  });
});
