import type { APIRequestContext, Page } from '@playwright/test';
import { test, expect, type TestProject, type TestUser } from '../../lib/fixtures';
import {
  STUB_HEAD,
  loomSessionId,
  setStubDiff,
  setStubWhereabouts,
  setUpPullRequestItem,
  startAgentAndWait,
} from '../../lib/loom';

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';
const ITEM_TITLE = 'Fix login redirect';
const LINK = 'Pull request #1';

// The session's own pull request, over the branch e2e/pull-work of the pulls.git mirror (one commit ahead of main;
// setUpPullRequestItem). The Changes tab opens it, and the session shows it twice: in the pane's header row and, in
// place of the Open button, in the side panel's Changes body. Both links carry one name, so each is found by its
// container: the panel is the "Agent panel" region, the header is every link outside it.

test.describe('Agents workspace pull request', () => {
  test.use({ viewport: { width: 1440, height: 900 } });

  const panelOf = (page: Page) => page.getByRole('region', { name: 'Agent panel', exact: true });
  const headerLinkOf = (page: Page) => page.locator('a:not([aria-label="Agent panel"] a)').filter({ hasText: LINK });
  const isSessionGet = (r: { method(): string; url(): string }, itemNumber: number) =>
    r.method() === 'GET' && new URL(r.url()).pathname.endsWith(`/items/${itemNumber}/agent-session`);

  /** An item with a started agent on the mirrored branch, a diff that opens the side panel, and the branch one commit ahead. */
  async function setUpSession(request: APIRequestContext, testUser: TestUser, testProject: TestProject) {
    const { repo, item } = await setUpPullRequestItem(request, testUser, testProject);
    await startAgentAndWait(request, testUser, testProject.key, item.item_number);
    const sessionId = await loomSessionId(request, testUser, testProject.key, item.item_number);
    await setStubWhereabouts(request, sessionId, { head: STUB_HEAD, ahead: 1 });
    await setStubDiff(request, sessionId, {
      head: STUB_HEAD,
      files: [
        {
          path: 'src/pull.go',
          old_path: '',
          status: 'A',
          binary: false,
          added: 1,
          removed: 0,
          omitted: '',
          hunks: [{ header: '@@ -0,0 +1 @@', lines: ['+func pull() {}'], cut: null }],
        },
      ],
    });
    return { repo, item, sessionId, path: `/user/agents/d/${testProject.key}-${item.item_number}` };
  }

  test('open a pull request from the Changes tab', async ({ page, request, testUser, testProject }) => {
    // Agent set-up and the mirror's first sync outrun Playwright's 30 s default.
    test.setTimeout(120_000);
    const { repo, path } = await setUpSession(request, testUser, testProject);

    await page.goto(path);
    const panel = panelOf(page);
    await expect(panel).toBeVisible({ timeout: 15000 });
    await expect(panel.getByRole('tab', { name: /^Changes/ })).toHaveAttribute('aria-selected', 'true');
    await panel.getByRole('button', { name: 'Open pull request', exact: true }).click();

    const dialog = page.getByRole('dialog');
    await expect(dialog.getByRole('heading', { name: 'Open pull request', exact: true })).toBeVisible();
    // The session is the page's own: nothing to choose, and the title starts as the item's.
    await expect(dialog.getByLabel('Session', { exact: true })).toHaveCount(0);
    await expect(dialog.getByRole('textbox', { name: 'Title', exact: true })).toHaveValue(ITEM_TITLE);

    await dialog.getByRole('button', { name: 'Open pull request', exact: true }).click();
    await expect(dialog).toHaveCount(0, { timeout: 15000 });
    // It opens in place: the page stays on the workspace.
    await expect(page).toHaveURL(new RegExp(`${path}$`));

    // The header shows it, and the Changes tab shows it where the button was.
    const header = headerLinkOf(page);
    await expect(header).toHaveText(LINK, { timeout: 15000 });
    await expect(header).toHaveAttribute('href', new RegExp(`/pull-requests/${repo.id}/1$`));
    const inPanel = panel.getByRole('link', { name: LINK, exact: true });
    await expect(inPanel).toBeVisible();
    await expect(inPanel).toHaveAttribute('href', new RegExp(`/pull-requests/${repo.id}/1$`));
    await expect(panel.getByRole('button', { name: 'Open pull request', exact: true })).toHaveCount(0);
  });

  test('the Changes tab offers no Open while one is open', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(120_000);
    const { item, path } = await setUpSession(request, testUser, testProject);

    // Open it through the API, as an agent or another tab would.
    const headers = { Authorization: `Bearer ${testUser.token}` };
    const sessions = await request.get(`${BASE_URL}/api/v1/default/projects/${testProject.key}/items/${item.item_number}/pull-requests/sessions`, { headers });
    if (!sessions.ok()) throw new Error(`List sessions failed (${sessions.status()}): ${await sessions.text()}`);
    const sessionId: string = (await sessions.json()).data[0].id;
    const opened = await request.post(`${BASE_URL}/api/v1/default/projects/${testProject.key}/pull-requests`, {
      headers,
      data: { session_id: sessionId, title: 'Opened before the page', description: 'Opened by the spec.' },
    });
    if (opened.status() !== 201) throw new Error(`Open pull request failed (${opened.status()}): ${await opened.text()}`);

    // The absence below holds only once the page has read the session.
    const read = page.waitForResponse((r) => isSessionGet(r.request(), item.item_number));
    await page.goto(path);
    await read;
    const panel = panelOf(page);
    await expect(panel).toBeVisible({ timeout: 15000 });
    await expect(panel.getByRole('link', { name: LINK, exact: true })).toBeVisible({ timeout: 15000 });
    await expect(headerLinkOf(page)).toHaveText(LINK);
    await expect(panel.getByRole('button', { name: 'Open pull request', exact: true })).toHaveCount(0);
  });
});
