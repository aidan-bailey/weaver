import type { APIRequestContext, Page } from '@playwright/test';
import { test, expect, getAdminToken, type TestProject, type TestUser } from '../../lib/fixtures';
import * as api from '../../lib/api';
import { loomSessionId, setStubDiff, setStubFlows, setUpAgentItem, startAgentAndWait, stubDoc } from '../../lib/loom';

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';

const SPEC = 'docs/superpowers/specs/2026-12-13-e2e-design.md';
const PLAN = 'docs/superpowers/plans/2026-12-13-e2e.md';

const columnOf = (page: Page) => page.getByRole('region', { name: 'Agent panel', exact: true });
const isSessionGet = (r: { method(): string; url(): string }, itemNumber: number) =>
  r.method() === 'GET' && new URL(r.url()).pathname.endsWith(`/items/${itemNumber}/agent-session`);
const isDocumentsGet = (r: { method(): string; url(): string }, itemNumber: number) =>
  r.method() === 'GET' && new URL(r.url()).pathname.endsWith(`/items/${itemNumber}/agent-session/documents`);

/** An item with a started agent, its loom session and the page's URL; `fn` runs, then the repository goes. */
async function withAgent(
  request: APIRequestContext,
  testUser: TestUser,
  testProject: TestProject,
  fn: (a: { path: string; itemPath: string; sessionId: number; itemNumber: number }) => Promise<void>,
) {
  const { repo, item } = await setUpAgentItem(request, testUser, testProject);
  try {
    await startAgentAndWait(request, testUser, testProject.key, item.item_number);
    const sessionId = await loomSessionId(request, testUser, testProject.key, item.item_number);
    await fn({
      path: `/user/agents/d/${testProject.key}-${item.item_number}`,
      itemPath: `/d/projects/${testProject.key}/items/${item.item_number}`,
      sessionId,
      itemNumber: item.item_number,
    });
  } finally {
    await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
  }
}

/**
 * A session with changed lines opens its side panel beside the chat from xl (documents alone leave it behind the
 * header's buttons), so the tabs show without a click.
 */
const openThePanel = (request: APIRequestContext, sessionId: number) =>
  setStubDiff(request, sessionId, {
    files: [
      {
        path: 'web/src/x.tsx', old_path: '', status: 'A', binary: false, added: 1, removed: 0, omitted: '',
        hunks: [{ header: '@@ -0,0 +1 @@', lines: ['+a'], cut: null }],
      },
    ],
  });

const designOnly = (text: string) => [
  { plan: SPEC, spec: SPEC, title: 'E2E design', docs: { spec: stubDoc('The e2e design', text) } },
];
const designAndPlan = (designText: string, planText: string) => [
  {
    plan: PLAN,
    spec: SPEC,
    title: 'E2E flow',
    docs: { spec: stubDoc('The e2e design', designText), plan: stubDoc('The e2e plan', planText) },
  },
];

test.describe('Agents workspace documents', () => {
  test.use({ viewport: { width: 1440, height: 900 } });

  test("a session's design shows in a Design tab beside the chat", async ({ page, request, testUser, testProject }) => {
    test.setTimeout(60_000);
    await withAgent(request, testUser, testProject, async ({ path, sessionId, itemNumber }) => {
      await openThePanel(request, sessionId);
      await setStubFlows(request, sessionId, designOnly('Design text one.'));
      const read = page.waitForResponse((r) => isSessionGet(r.request(), itemNumber));
      await page.goto(path);
      await read;
      const column = columnOf(page);
      const design = column.getByRole('tab', { name: 'Design', exact: true });
      await expect(design).toBeVisible({ timeout: 15000 });
      // The session answered with its flows, so a missing Plan tab is the answer, not a request in flight.
      await expect(column.getByRole('tab', { name: 'Plan', exact: true })).toHaveCount(0);

      await design.click();
      await expect(column.getByRole('heading', { name: 'The e2e design', exact: true })).toBeVisible({ timeout: 15000 });
      await expect(column.getByText('Design text one.')).toBeVisible();
      await expect(column.getByText('2026-12-13-e2e-design.md', { exact: true })).toBeVisible();
      // The live tab says how long ago the document changed.
      await expect(column.getByText(/^updated (< 1m|\d+(m|h|d|w|mo)) ago$/)).toBeVisible();
      await expect(page.getByRole('textbox', { name: 'Reply', exact: true })).toBeVisible();
    });
  });

  test('a changed document shows without a page reload', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(90_000);
    await withAgent(request, testUser, testProject, async ({ path, sessionId }) => {
      await openThePanel(request, sessionId);
      await setStubFlows(request, sessionId, designOnly('Design text one.'));
      await page.goto(path);
      const column = columnOf(page);
      await column.getByRole('tab', { name: 'Design', exact: true }).click({ timeout: 15000 });
      await expect(column.getByText('Design text one.')).toBeVisible({ timeout: 15000 });
      await page.evaluate(() => {
        (window as unknown as { __marker: number }).__marker = 1;
      });

      // The panel follows the session poll.
      await setStubFlows(request, sessionId, designAndPlan('Design text two.', 'Plan text one.'));
      await expect(column.getByText('Design text two.')).toBeVisible({ timeout: 20000 });
      const plan = column.getByRole('tab', { name: 'Plan', exact: true });
      await expect(plan).toBeVisible({ timeout: 20000 });
      await plan.click();
      await expect(column.getByText('Plan text one.')).toBeVisible({ timeout: 15000 });
      expect(await page.evaluate(() => (window as unknown as { __marker?: number }).__marker)).toBe(1);
    });
  });

  test('a document with no blocks shows as empty, not as an error', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(60_000);
    await withAgent(request, testUser, testProject, async ({ path, sessionId }) => {
      await openThePanel(request, sessionId);
      await setStubFlows(request, sessionId, [{ plan: SPEC, spec: SPEC, title: 'E2E design', docs: { spec: { blocks: null } } }]);
      await page.goto(path);
      const column = columnOf(page);
      await column.getByRole('tab', { name: 'Design', exact: true }).click({ timeout: 15000 });
      await expect(column.getByText('2026-12-13-e2e-design.md', { exact: true })).toBeVisible({ timeout: 15000 });
      await expect(column.getByRole('alert')).toHaveCount(0);
    });
  });
});

test.describe('Agents workspace documents below xl', () => {
  test.use({ viewport: { width: 1024, height: 900 } });

  test('below xl a Design button opens the panel on the document', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(60_000);
    await withAgent(request, testUser, testProject, async ({ path, sessionId }) => {
      await setStubFlows(request, sessionId, designOnly('Design text one.'));
      await page.goto(path);
      const button = page.getByRole('button', { name: 'Design', exact: true });
      await expect(button).toBeVisible({ timeout: 15000 });
      await button.click();
      await expect(page.getByText('Design text one.')).toBeVisible({ timeout: 15000 });
    });
  });
});

test.describe('Item page documents', () => {
  test.use({ viewport: { width: 1440, height: 900 } });

  test('the item page keeps the documents after the session closes', async ({ page, request, testUser, testProject }) => {
    // The worker's loom.documents copies the documents and loom.close advances the close, each on a 30 s tick: the copy
    // waits for one tick, and the close for a tick to skip the wrap-up and another to finish the steps after it.
    test.setTimeout(300_000);
    await withAgent(request, testUser, testProject, async ({ itemPath, sessionId, itemNumber }) => {
      await setStubFlows(request, sessionId, designAndPlan('Design text one.', 'Plan text one.'));
      const sessionUrl = `${BASE_URL}/api/v1/default/projects/${testProject.key}/items/${itemNumber}/agent-session`;
      const headers = { Authorization: `Bearer ${testUser.token}` };

      await expect
        .poll(
          async () => {
            const res = await request.get(`${sessionUrl}/documents`, { headers });
            if (!res.ok()) return -1;
            const sessions = (await res.json()).data as { documents: unknown[] }[];
            return sessions.reduce((n, s) => n + s.documents.length, 0);
          },
          { timeout: 60_000, intervals: [2000] },
        )
        .toBe(2);

      await page.goto(itemPath);
      await page.getByRole('button', { name: 'Documents', exact: true }).click({ timeout: 15000 });
      const documents = page.getByRole('region', { name: 'Documents', exact: true });
      await expect(documents.getByRole('heading', { name: 'The e2e design', exact: true })).toBeVisible({ timeout: 15000 });
      await expect(documents.getByText("live: the copy is refreshed as the agent's turns end")).toBeVisible();
      // The item page gives the document's last update as a date and a time, not as an age.
      const stamp = documents.getByText(/^updated /);
      await expect(stamp).toHaveText(/^updated .*\d{1,2}[:.]\d{2}/);
      await expect(stamp).not.toHaveText(/ago/);
      await documents.getByRole('button', { name: 'Plan', exact: true }).click();
      await expect(documents.getByText('Plan text one.')).toBeVisible({ timeout: 15000 });

      // Close the session through the API and wait until it has ended.
      const closed = await request.post(`${sessionUrl}/close`, { headers });
      expect(closed.status()).toBe(202);
      const skipped = await request.post(`${sessionUrl}/close/skip-wrap-up`, { headers });
      expect(skipped.status()).toBe(202);
      await expect
        .poll(
          async () => {
            const res = await request.get(sessionUrl, { headers });
            return res.ok() ? (await res.json()).data.session.ended_at : null;
          },
          { timeout: 180_000, intervals: [3000] },
        )
        .toEqual(expect.any(String));

      await page.reload();
      await page.getByRole('button', { name: 'Documents', exact: true }).click({ timeout: 15000 });
      await expect(documents.getByRole('heading', { name: 'The e2e design', exact: true })).toBeVisible({ timeout: 15000 });
      await expect(documents.getByText("live: the copy is refreshed as the agent's turns end")).toHaveCount(0);
      await documents.getByRole('button', { name: 'Plan', exact: true }).click();
      await expect(documents.getByText('Plan text one.')).toBeVisible({ timeout: 15000 });
    });
  });

  test('a documents link on an item without documents falls back to comments', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(60_000);
    const item = await api.createWorkItem(request, testUser.token, testProject.key, { title: 'No session here', type: 'task' });
    await api.addComment(request, testUser.token, testProject.key, item.item_number, 'A comment the fallback shows');

    // Armed before the goto: the missing tab is only the answer once the list has come back empty.
    const listed = page.waitForResponse((r) => isDocumentsGet(r.request(), item.item_number));
    await page.goto(`/d/projects/${testProject.key}/items/${item.item_number}?tab=documents`);
    expect((await listed).status()).toBe(200);

    await expect(page.getByText('A comment the fallback shows')).toBeVisible({ timeout: 15000 });
    await expect(page.getByRole('button', { name: 'Documents', exact: true })).toHaveCount(0);
    await expect(page.getByRole('region', { name: 'Documents', exact: true })).toHaveCount(0);
  });
});
