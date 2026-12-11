import type { APIRequestContext, Page } from '@playwright/test';
import { test, expect, getAdminToken, type TestProject, type TestUser } from '../../lib/fixtures';
import * as api from '../../lib/api';
import { clearStubMockup, loomSessionId, sendAgentReply, setStubMockup, setUpAgentItem, startAgentAndWait } from '../../lib/loom';

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';

const FIRST_TURN = 'I read the item and have a question before I start.';
// The probe is a page's own script: it reports what the frame lets it do. `no-cors` makes the fetch resolve unless
// the policy blocks it, so a rejection proves the policy and not CORS.
const PROBE_PATH = '/api/v1/user/agent-sessions?probe=1';
const PROBE = `<p id="probe"></p><script>(async () => {
  const out = []
  try { localStorage.getItem('x'); out.push('storage=READABLE') } catch { out.push('storage=blocked') }
  try { void parent.document.title; out.push('parent=READABLE') } catch { out.push('parent=blocked') }
  try { await fetch(PROBE_URL, { mode: 'no-cors' }); out.push('fetch=ALLOWED') } catch { out.push('fetch=blocked') }
  document.getElementById('probe').textContent = out.join(' ')
})()</script>`.replace('PROBE_URL', JSON.stringify(`${BASE_URL}${PROBE_PATH}`));
const fullPage = (heading: string) =>
  `<!DOCTYPE html><html><head><title>t</title></head><body><h2>${heading}</h2><p>"quoted" &amp; </p><!-- </iframe> -->${PROBE}</body></html>`;
const fragment = (heading: string) => `<h2>${heading}</h2>${PROBE}`;
const BLOCKED = 'storage=blocked parent=blocked fetch=blocked';

const columnOf = (page: Page) => page.getByRole('region', { name: 'Mockup', exact: true });
// The header's button below xl: its name is "Mockup", and "Mockup new" while the screen is fresh.
const mockupButtonOf = (page: Page) => page.getByRole('button', { name: /^Mockup\b/ });
const isMockupGet = (r: { method(): string; url(): string }) =>
  r.method() === 'GET' && new URL(r.url()).pathname.endsWith('/agent-session/mockup');

test.describe('Agents workspace mockup', () => {
  test.use({ viewport: { width: 1440, height: 900 } });

  /** An item with a started agent, its loom session and the page's URL; `fn` runs, then the repository goes. */
  async function withAgent(
    request: APIRequestContext,
    testUser: TestUser,
    testProject: TestProject,
    fn: (a: { path: string; sessionId: number; itemNumber: number }) => Promise<void>,
  ) {
    const { repo, item } = await setUpAgentItem(request, testUser, testProject);
    try {
      await startAgentAndWait(request, testUser, testProject.key, item.item_number);
      const sessionId = await loomSessionId(request, testUser, testProject.key, item.item_number);
      await fn({ path: `/user/agents/d/${testProject.key}-${item.item_number}`, sessionId, itemNumber: item.item_number });
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  }

  test('with no companion, the workspace has no mockup', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(60_000);
    await withAgent(request, testUser, testProject, async ({ path, itemNumber }) => {
      const read = page.waitForResponse(
        (r) => r.request().method() === 'GET' && new URL(r.url()).pathname.endsWith(`/items/${itemNumber}/agent-session`),
      );
      await page.goto(path);
      await read;
      await expect(page.getByText(FIRST_TURN)).toBeVisible({ timeout: 15000 });
      await expect(columnOf(page)).toHaveCount(0);
      await expect(mockupButtonOf(page)).toHaveCount(0);
    });
  });

  test("a companion's screen shows beside the chat", async ({ page, request, testUser, testProject }) => {
    test.setTimeout(60_000);
    await withAgent(request, testUser, testProject, async ({ path, sessionId }) => {
      await setStubMockup(request, sessionId, { screen: 'layout.html', html: fullPage('Which layout works better?') });
      await page.goto(path);
      const column = columnOf(page);
      await expect(column).toBeVisible({ timeout: 15000 });
      await expect(column.getByText('layout.html', { exact: true })).toBeVisible();
      const frame = column.frameLocator('iframe');
      await expect(frame.getByRole('heading', { name: 'Which layout works better?' })).toBeVisible({ timeout: 15000 });
      await expect(frame.getByText('"quoted" &')).toBeVisible();
      // The chat is still there beside it.
      await expect(page.getByRole('textbox', { name: 'Reply', exact: true })).toBeVisible();
      await expect(page.getByText(FIRST_TURN)).toBeVisible();
    });
  });

  test('the page is sandboxed and bound by the policy', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(60_000);
    await withAgent(request, testUser, testProject, async ({ path, sessionId }) => {
      const probed: string[] = [];
      page.on('request', (r) => {
        if (r.url().includes('probe=1')) probed.push(r.url());
      });
      await setStubMockup(request, sessionId, { screen: 'layout.html', html: fullPage('Which layout works better?') });
      await page.goto(path);
      const column = columnOf(page);
      const frame = column.frameLocator('iframe');
      await expect(frame.getByRole('heading', { name: 'Which layout works better?' })).toBeVisible({ timeout: 15000 });
      await expect(column.locator('iframe')).toHaveAttribute('sandbox', 'allow-scripts');
      await expect(frame.locator('#probe')).toHaveText(BLOCKED, { timeout: 15000 });

      // A bare fragment is held to the same policy.
      await setStubMockup(request, sessionId, { screen: 'fragment.html', html: fragment('A fragment') });
      await expect(frame.getByRole('heading', { name: 'A fragment' })).toBeVisible({ timeout: 20000 });
      await expect(frame.locator('#probe')).toHaveText(BLOCKED, { timeout: 15000 });
      expect(probed).toEqual([]);
    });
  });

  test('a new screen replaces the old one, and reload reads again', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(60_000);
    await withAgent(request, testUser, testProject, async ({ path, sessionId }) => {
      await setStubMockup(request, sessionId, { screen: 'layout.html', html: fullPage('Which layout works better?') });
      await page.goto(path);
      const column = columnOf(page);
      const frame = column.frameLocator('iframe');
      await expect(frame.getByRole('heading', { name: 'Which layout works better?' })).toBeVisible({ timeout: 15000 });
      const url = page.url();
      await page.evaluate(() => {
        (window as unknown as { __marker: number }).__marker = 1;
      });

      // The column follows the 5 s session poll.
      await setStubMockup(request, sessionId, { screen: 'layout-v2.html', html: fullPage('Now which colours?') });
      await expect(column.getByText('layout-v2.html', { exact: true })).toBeVisible({ timeout: 20000 });
      await expect(frame.getByRole('heading', { name: 'Now which colours?' })).toBeVisible({ timeout: 15000 });
      expect(page.url()).toBe(url);
      expect(await page.evaluate(() => (window as unknown as { __marker?: number }).__marker)).toBe(1);

      const reads: string[] = [];
      page.on('request', (r) => {
        if (isMockupGet(r)) reads.push(r.url());
      });
      await column.getByRole('button', { name: 'Reload the mockup', exact: true }).click();
      await expect(frame.getByRole('heading', { name: 'Now which colours?' })).toBeVisible({ timeout: 15000 });
      // A short bounded settle: a second read would have started by now.
      await page.waitForTimeout(1000);
      expect(reads).toHaveLength(1);
    });
  });

  test('a refused read says why', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(60_000);
    await withAgent(request, testUser, testProject, async ({ path, sessionId }) => {
      const reason = 'the companion answered something that is not its page';
      await setStubMockup(request, sessionId, { screen: 'layout.html', html: '', refuse: reason });
      await page.goto(path);
      const column = columnOf(page);
      await expect(column.getByText(reason)).toBeVisible({ timeout: 15000 });
      await expect(column.getByRole('button', { name: 'Reload the mockup', exact: true })).toBeVisible();
      await expect(column.locator('iframe')).toHaveCount(0);
    });
  });

  test('a reply reads no new page', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(60_000);
    await withAgent(request, testUser, testProject, async ({ path, sessionId }) => {
      await setStubMockup(request, sessionId, { screen: 'layout.html', html: fullPage('Which layout works better?') });
      await page.goto(path);
      const frame = columnOf(page).frameLocator('iframe');
      await expect(frame.getByRole('heading', { name: 'Which layout works better?' })).toBeVisible({ timeout: 15000 });

      const reads: string[] = [];
      page.on('request', (r) => {
        if (isMockupGet(r)) reads.push(r.url());
      });
      const text = 'Go with the first layout';
      await page.getByRole('textbox', { name: 'Reply', exact: true }).fill(text);
      await page.getByRole('button', { name: 'Send', exact: true }).click();
      await expect(page.getByText(text, { exact: true })).toBeVisible({ timeout: 15000 });
      await page.waitForTimeout(2000);
      expect(reads).toEqual([]);
    });
  });

  test("widening gives the mockup the conversation's place", async ({ page, request, testUser, testProject }) => {
    test.setTimeout(60_000);
    await withAgent(request, testUser, testProject, async ({ path, sessionId, itemNumber }) => {
      await setStubMockup(request, sessionId, { screen: 'layout.html', html: fullPage('Which layout works better?') });
      // Enough turns for the list to scroll.
      for (let i = 1; i <= 6; i++) {
        await sendAgentReply(request, testUser.token, testProject.key, itemNumber, `Reply ${i}: ${'a long enough line of words '.repeat(12)}`);
      }
      await page.goto(path);
      const column = columnOf(page);
      await expect(column).toBeVisible({ timeout: 15000 });
      const reply = page.getByRole('textbox', { name: 'Reply', exact: true });
      // Scroll the turn list away from both ends: the widened form must leave it where it was.
      const turns = page.getByText(FIRST_TURN).locator('xpath=ancestor::div[contains(@class,"overflow-y-auto")][1]');
      await expect(turns.getByText('Reply 6:').last()).toBeVisible({ timeout: 15000 });
      const middle = await turns.evaluate((el) => {
        el.scrollTop = Math.floor((el.scrollHeight - el.clientHeight) / 2);
        return el.scrollTop;
      });
      expect(middle).toBeGreaterThan(0);
      expect(await turns.evaluate((el) => el.scrollHeight - el.clientHeight)).toBeGreaterThan(middle + 20);
      await reply.fill('half a thought');
      await page.getByRole('button', { name: 'Widen the mockup', exact: true }).click();

      await expect(column).toBeVisible();
      await expect(page.getByText(FIRST_TURN)).toBeHidden();
      await expect(page.getByText(FIRST_TURN)).toHaveCount(1);
      await expect(reply).toBeVisible();
      await expect(reply).toHaveValue('half a thought');
      await expect(column.frameLocator('iframe').getByRole('heading', { name: 'Which layout works better?' })).toBeVisible({ timeout: 15000 });
      await expect(page.getByRole('button', { name: 'Widen the mockup', exact: true })).toHaveCount(0);

      // A turn that lands while the list is hidden must not move the reader either.
      await sendAgentReply(request, testUser.token, testProject.key, itemNumber, `Reply 7: ${'a late line '.repeat(8)}`);
      await expect(turns.getByText('Reply 7:').last()).toBeAttached({ timeout: 20000 });

      await column.getByRole('button', { name: 'Show chat', exact: true }).click();
      await expect(page.getByText(FIRST_TURN)).toBeVisible();
      await expect.poll(() => turns.evaluate((el) => el.scrollTop)).toBe(middle);
      await expect(reply).toHaveValue('half a thought');
      await expect(column).toBeVisible();
      await expect(page.getByRole('button', { name: 'Widen the mockup', exact: true })).toBeVisible();
      // Beside the chat again: the column is to the right of the turns.
      const turnsBox = await turns.boundingBox();
      const columnBox = await column.boundingBox();
      expect(columnBox!.x).toBeGreaterThan(turnsBox!.x + turnsBox!.width - 1);
    });
  });

  test('widened with the earlier sessions open, the mockup still shows', async ({ page, request, testUser, testProject }) => {
    // The worker's loom.close ticks every 30 s: one tick sends the wrap-up, the next archives the chats.
    test.setTimeout(240_000);
    await withAgent(request, testUser, testProject, async ({ path, itemNumber }) => {
      const sessionUrl = `${BASE_URL}/api/v1/default/projects/${testProject.key}/items/${itemNumber}/agent-session`;
      const headers = { Authorization: `Bearer ${testUser.token}` };
      const closed = await request.post(`${sessionUrl}/close`, { headers, data: {} });
      expect(closed.status()).toBe(202);
      await expect
        .poll(async () => ((await (await request.get(`${sessionUrl}/archives`, { headers })).json()).data ?? []).length, { timeout: 150_000 })
        .toBe(1);
      // A second session on the item, so the first is an earlier one.
      await startAgentAndWait(request, testUser, testProject.key, itemNumber);
      const sessionId = await loomSessionId(request, testUser, testProject.key, itemNumber);
      await setStubMockup(request, sessionId, { screen: 'layout.html', html: fullPage('Which layout works better?') });

      await page.goto(path);
      const column = columnOf(page);
      await expect(column).toBeVisible({ timeout: 15000 });
      await page.getByRole('button', { name: 'Earlier sessions (1)', exact: true }).click();
      await expect(page.getByRole('region', { name: 'Archived chats', exact: true })).toBeVisible();

      await page.getByRole('button', { name: 'Widen the mockup', exact: true }).click();
      await expect(column.frameLocator('iframe').getByRole('heading', { name: 'Which layout works better?' })).toBeVisible({ timeout: 15000 });
      await expect(column.locator('iframe')).toBeVisible();
      await expect(page.getByRole('region', { name: 'Archived chats', exact: true })).toHaveCount(0);
      await expect(page.getByRole('button', { name: /^Earlier sessions/ })).toHaveCount(0);

      // Back to the chat column: the earlier sessions are where the reader left them.
      await column.getByRole('button', { name: 'Show chat', exact: true }).click();
      await expect(page.getByRole('region', { name: 'Archived chats', exact: true })).toBeVisible();
      await expect(page.getByRole('button', { name: 'Back to the chat', exact: true })).toBeVisible();
    });
  });

  test('below xl a button opens the mockup', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(60_000);
    await page.setViewportSize({ width: 1024, height: 768 });
    await withAgent(request, testUser, testProject, async ({ path, sessionId }) => {
      await setStubMockup(request, sessionId, { screen: 'layout.html', html: fullPage('Which layout works better?') });
      await page.goto(path);
      const button = mockupButtonOf(page);
      await expect(button).toHaveCount(1, { timeout: 15000 });
      await expect(page.getByText(FIRST_TURN)).toBeVisible();
      await expect(columnOf(page)).toHaveCount(0);

      await button.click();
      const column = columnOf(page);
      await expect(column).toBeVisible();
      await expect(column.frameLocator('iframe').getByRole('heading', { name: 'Which layout works better?' })).toBeVisible({ timeout: 15000 });
      await expect(page.getByText(FIRST_TURN)).toBeHidden();
      await expect(page.getByRole('textbox', { name: 'Reply', exact: true })).toBeVisible();
      await expect(mockupButtonOf(page)).toHaveCount(0);

      await column.getByRole('button', { name: 'Show chat', exact: true }).click();
      await expect(columnOf(page)).toHaveCount(0);
      await expect(page.getByText(FIRST_TURN)).toBeVisible();
      await expect(mockupButtonOf(page)).toHaveCount(1);
    });
  });

  test('when the screen goes, the chat comes back', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(90_000);
    await withAgent(request, testUser, testProject, async ({ path, sessionId }) => {
      await setStubMockup(request, sessionId, { screen: 'layout.html', html: fullPage('Which layout works better?') });
      await page.goto(path);
      const column = columnOf(page);
      await expect(column).toBeVisible({ timeout: 15000 });
      await page.getByRole('button', { name: 'Widen the mockup', exact: true }).click();
      await expect(page.getByText(FIRST_TURN)).toBeHidden();

      await clearStubMockup(request, sessionId);
      await expect(column).toHaveCount(0, { timeout: 20000 });
      await expect(page.getByText(FIRST_TURN)).toBeVisible();

      // A screen that comes later does not open widened.
      await setStubMockup(request, sessionId, { screen: 'next.html', html: fullPage('A later screen') });
      await expect(column).toBeVisible({ timeout: 20000 });
      await expect(page.getByText(FIRST_TURN)).toBeVisible();
      await expect(page.getByRole('button', { name: 'Widen the mockup', exact: true })).toBeVisible();
    });
  });
});
