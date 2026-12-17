import type { APIRequestContext, Page } from '@playwright/test';
import { test, expect, getAdminToken, type TestProject, type TestUser } from '../../lib/fixtures';
import * as api from '../../lib/api';
import { STUB_HEAD, STUB_PUSHED_HEAD, loomSessionId, setStubPush, setStubWhereabouts, setUpAgentItem } from '../../lib/loom';

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';

// Every test here closes its session and waits for the archive: the worker's loom.close ticks every 30 s (a close with
// an unanswered question skips the wrap-up), and the archive wait alone may take 120 s.
const CLOSE_TEST_TIMEOUT = 210_000;

/**
 * An item with a started agent (its question left unanswered, which skips the wrap-up), whose loom session id and
 * agent-session URL `fn` gets; the repository goes afterwards.
 */
async function withAgent(
  request: APIRequestContext,
  testUser: TestUser,
  testProject: TestProject,
  fn: (a: { itemNumber: number; sessionId: number; url: string; headers: Record<string, string> }) => Promise<void>,
) {
  const { repo, item } = await setUpAgentItem(request, testUser, testProject);
  try {
    const url = `${BASE_URL}/api/v1/default/projects/${testProject.key}/items/${item.item_number}/agent-session`;
    const headers = { Authorization: `Bearer ${testUser.token}` };
    const started = await request.post(url, { headers, data: {} });
    expect(started.status()).toBe(201);
    const sessionId = await loomSessionId(request, testUser, testProject.key, item.item_number);
    await fn({ itemNumber: item.item_number, sessionId, url, headers });
  } finally {
    await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
  }
}

/** Closes the session through the API (202) and waits on the item page until its archived chats show. */
async function closeAndWaitForArchives(
  page: Page,
  request: APIRequestContext,
  testProject: TestProject,
  a: { itemNumber: number; url: string; headers: Record<string, string> },
) {
  const closed = await request.post(`${a.url}/close`, { headers: a.headers });
  expect(closed.status()).toBe(202);
  await page.goto(`/d/projects/${testProject.key}/items/${a.itemNumber}`);
  await page.getByRole('button', { name: 'Agents panel', exact: true }).click();
  const archives = page.getByRole('region', { name: 'Archived chats', exact: true });
  await expect(archives.getByRole('heading', { name: 'Archived chats', exact: true })).toBeVisible({ timeout: 120000 });
  return archives;
}

test.describe('Where a closed agent session left its work', () => {
  test('a landed session says where it landed after the close', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(CLOSE_TEST_TIMEOUT);
    await withAgent(request, testUser, testProject, async (a) => {
      await setStubWhereabouts(request, a.sessionId, { head: STUB_HEAD, ahead: 2 });
      const landed = await request.post(`${a.url}/land`, { headers: a.headers, data: {} });
      expect(landed.status()).toBe(200);

      const archives = await closeAndWaitForArchives(page, request, testProject, a);
      const line = `Landed on main at ${STUB_HEAD.slice(0, 7)}.`;
      await expect(page.getByTestId('agent-whereabouts').filter({ visible: true })).toHaveText(line);
      await expect(archives.getByTestId('agent-archive-whereabouts')).toHaveText(line);
      // The stub names the branch agent/<id>, and loom no longer has the session: the branch came from the row.
      // The short head beside it has a tooltip child holding the full SHA, so it is matched by containment.
      await expect(page.getByText(`Branch agent/${a.sessionId}`, { exact: true }).filter({ visible: true }).first()).toBeVisible();
      await expect(page.getByTestId('agent-head').filter({ visible: true }).first()).toContainText(STUB_HEAD.slice(0, 7));
    });
  });

  test('a pushed session says which commit went to origin', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(CLOSE_TEST_TIMEOUT);
    await withAgent(request, testUser, testProject, async (a) => {
      await setStubWhereabouts(request, a.sessionId, { head: STUB_HEAD, ahead: 2 });
      const pushed = await request.post(`${a.url}/push`, { headers: a.headers });
      expect(pushed.status()).toBe(200);
      // Each read is a live one, and the first at least 4 s after the push stores the pushed head.
      await expect
        .poll(async () => (await (await request.get(a.url, { headers: a.headers })).json()).data.session.pushed?.head, { timeout: 30000 })
        .toBe(STUB_PUSHED_HEAD);

      const archives = await closeAndWaitForArchives(page, request, testProject, a);
      const line = `Pushed to origin at ${STUB_PUSHED_HEAD.slice(0, 7)}.`;
      await expect(page.getByTestId('agent-whereabouts').filter({ visible: true })).toHaveText(line);
      await expect(archives.getByTestId('agent-archive-whereabouts')).toHaveText(line);
    });
  });

  test('a session loom pushed by itself says which commit went to origin', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(CLOSE_TEST_TIMEOUT);
    await withAgent(request, testUser, testProject, async (a) => {
      // A loom with push-on-commit reports its own push on the session; Weaver never sends one.
      await setStubWhereabouts(request, a.sessionId, { head: STUB_HEAD, ahead: 2 });
      await setStubPush(request, a.sessionId, { state: { head: STUB_HEAD, at: new Date().toISOString() } });
      await expect
        .poll(async () => (await (await request.get(a.url, { headers: a.headers })).json()).data.session.pushed?.head, { timeout: 30000 })
        .toBe(STUB_HEAD);

      const archives = await closeAndWaitForArchives(page, request, testProject, a);
      const line = `Pushed to origin at ${STUB_HEAD.slice(0, 7)}.`;
      await expect(page.getByTestId('agent-whereabouts').filter({ visible: true })).toHaveText(line);
      await expect(archives.getByTestId('agent-archive-whereabouts')).toHaveText(line);
    });
  });

  test('a session closed with commits nowhere says they went with the branch', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(CLOSE_TEST_TIMEOUT);
    await withAgent(request, testUser, testProject, async (a) => {
      await setStubWhereabouts(request, a.sessionId, { head: STUB_HEAD, ahead: 3 });

      const archives = await closeAndWaitForArchives(page, request, testProject, a);
      const line = 'Not landed or pushed when it closed: 3 commits went with the branch.';
      await expect(page.getByTestId('agent-whereabouts').filter({ visible: true })).toHaveText(line);
      await expect(archives.getByTestId('agent-archive-whereabouts')).toHaveText(line);
    });
  });
});
