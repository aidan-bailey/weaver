import { randomUUID } from 'crypto';
import type { APIRequestContext, Page } from '@playwright/test';
import { test as base, expect, getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';
const GRAPHITI_STUB_URL = process.env.GRAPHITI_STUB_URL;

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
  test.skip(!GRAPHITI_STUB_URL, 'needs the Graphiti stub (GRAPHITI_STUB_URL), which only the Docker stack runs');

  test('an invalid fact is flagged, and accepting its proposal writes a curation version', async ({ page, request, testUser, testProject, repo }) => {
    // Two ingests and a curation draft, each on a one-second tick, then the accept.
    test.setTimeout(120_000);
    await putMemory(request, testUser.token, repo.id, FEEDBACK, `---\nname: Tests\n---\n- ${DEV_DB}\n- commits: small\n`);
    await putMemory(request, testUser.token, repo.id, 'db-setup.md', `---\nname: DB\n---\n- ${WORKTREE_DB}\n`);

    await page.goto(`/d/projects/${testProject.key}/repositories/${repo.id}/memories/${FEEDBACK}`);

    // The worker ingests both versions on its next tick, and the page does not poll: reload until
    // the panel shows the dev-DB fact as invalid.
    const facts = page.getByRole('complementary', { name: 'Facts' });
    const devDb = facts.getByRole('listitem').filter({ hasText: DEV_DB });
    await expect(async () => {
      await page.reload();
      await expect(devDb).toContainText('Invalid', { timeout: 3000 });
    }).toPass({ timeout: 60_000, intervals: [1000, 2000] });
    await expect(devDb).toContainText('Replaced by');
    await expect(devDb).toContainText(WORKTREE_DB);
    await expect(facts.getByRole('listitem').filter({ hasText: 'commits: small' })).toContainText('Valid');

    // The file's row in the list carries the flag, and the open proposal is counted.
    const row = sidebar(page).getByRole('link', { name: new RegExp(`^${FEEDBACK.replace('.', '\\.')}`) });
    await expect(row).toContainText('1 invalid fact');
    await expect(sidebar(page).getByRole('link', { name: /^Proposals/ })).toContainText('1');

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

    // The fact it removed is no longer flagged.
    await expect(row).not.toContainText('invalid fact');
    await expect(sidebar(page).getByRole('link', { name: /^Proposals/ })).toContainText('0');

    // A curation version is never sent to the graph.
    const curationVersion = new URL(page.url()).searchParams.get('v');
    expect(curationVersion).toBeTruthy();
    const group = `repo_${repo.id.replaceAll('-', '')}`;
    const res = await request.get(`${GRAPHITI_STUB_URL}/__stub/ingests`, { params: { group } });
    expect(res.ok()).toBe(true);
    const { version_ids } = await res.json();
    expect(version_ids).toHaveLength(2);
    expect(version_ids).not.toContain(curationVersion);
  });
});
