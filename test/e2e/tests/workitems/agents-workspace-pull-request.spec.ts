import type { APIRequestContext, Page } from '@playwright/test';
import { test, expect, type TestProject, type TestUser } from '../../lib/fixtures';
import * as api from '../../lib/api';
import { withCleanup } from '../../lib/cleanup';
import {
  PULL_BRANCH,
  STUB_HEAD,
  loomSessionId,
  setStubBranch,
  setStubDiff,
  setStubWhereabouts,
  setUpPullRequestItem,
  startAgentAndWait,
} from '../../lib/loom';
import { pullsUrl } from '../../lib/pullRequests';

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
    return { repo, ...(await startSession(request, testUser, testProject, item)) };
  }

  /** Starts the item's agent and gives its stub session the diff and the commit ahead that setUpSession gives. */
  async function startSession(request: APIRequestContext, testUser: TestUser, testProject: TestProject, item: { item_number: number }) {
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
    return { item, sessionId, path: `/user/agents/d/${testProject.key}-${item.item_number}` };
  }

  /** Opens the item's first listed session as a pull request through the API, as an agent or another tab would. */
  async function openForItem(request: APIRequestContext, testUser: TestUser, testProject: TestProject, itemNumber: number) {
    const headers = { Authorization: `Bearer ${testUser.token}` };
    const sessions = await request.get(`${BASE_URL}/api/v1/default/projects/${testProject.key}/items/${itemNumber}/pull-requests/sessions`, { headers });
    if (!sessions.ok()) throw new Error(`List sessions failed (${sessions.status()}): ${await sessions.text()}`);
    const sessionId: string = (await sessions.json()).data[0].id;
    const opened = await request.post(pullsUrl(testProject.key), {
      headers,
      data: { session_id: sessionId, title: 'Opened outside the page', description: 'Opened by the spec.' },
    });
    if (opened.status() !== 201) throw new Error(`Open pull request failed (${opened.status()}): ${await opened.text()}`);
    const pr = (await opened.json()).data;
    return { repoId: pr.repository.id as string, number: pr.number as number };
  }

  /** Closes a pull request the test opened, so it holds its branch no longer. */
  async function closePull(request: APIRequestContext, testUser: TestUser, testProject: TestProject, pr: { repoId: string; number: number }) {
    const res = await request.post(`${pullsUrl(testProject.key)}/${pr.repoId}/${pr.number}/close`, {
      headers: { Authorization: `Bearer ${testUser.token}` },
    });
    if (!res.ok()) throw new Error(`Close pull request failed (${res.status()}): ${await res.text()}`);
  }

  const isOpenPost = (r: { method(): string; url(): string }, projectKey: string) =>
    r.method() === 'POST' && new URL(r.url()).pathname.endsWith(`/projects/${projectKey}/pull-requests`);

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

  test('a pull request opened while the dialog is up closes the dialog and shows in the Changes tab', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(120_000);
    const { item, path } = await setUpSession(request, testUser, testProject);

    await page.goto(path);
    const panel = panelOf(page);
    await expect(panel).toBeVisible({ timeout: 15000 });
    await panel.getByRole('button', { name: 'Open pull request', exact: true }).click();
    const dialog = page.getByRole('dialog');
    await expect(dialog.getByRole('heading', { name: 'Open pull request', exact: true })).toBeVisible();

    // The session's own pull request opens elsewhere while the dialog is up.
    const pr = await openForItem(request, testUser, testProject, item.item_number);
    await withCleanup(
      'opened meanwhile',
      async () => {
        const refused = page.waitForResponse((r) => isOpenPost(r.request(), testProject.key));
        await dialog.getByRole('button', { name: 'Open pull request', exact: true }).click();
        const answer = await refused;
        expect(answer.status()).toBe(409);
        expect((await answer.json()).error).toMatchObject({ error_key: 'pull_request_already_open' });

        // The dialog closes on the refusal, and the refetch the refusal starts shows the pull request; the session's
        // own poll would take longer than this to bring it.
        await expect(dialog).toHaveCount(0, { timeout: 5000 });
        await expect(page.getByText('This session already has an open pull request.')).toHaveCount(0);
        await expect(panel.getByRole('link', { name: LINK, exact: true })).toBeVisible({ timeout: 10000 });
        await expect(headerLinkOf(page)).toHaveText(LINK);
        await expect(panel.getByRole('button', { name: 'Open pull request', exact: true })).toHaveCount(0);
      },
      () => closePull(request, testUser, testProject, pr),
    );
  });

  test('a pull request another session holds on the branch keeps the dialog up and names it', async ({ page, request, testUser, testProject }) => {
    // Two agent set-ups and the mirror's first sync.
    test.setTimeout(180_000);
    const { repo, item: first } = await setUpSession(request, testUser, testProject);
    const pr = await openForItem(request, testUser, testProject, first.item_number);
    await withCleanup(
      'branch held',
      async () => {
        // A second item whose session works on the same branch of the same repository.
        const second = await api.createWorkItem(request, testUser.token, testProject.key, {
          title: 'Fix login redirect again', type: 'task', repository_ids: [repo.id], assignee_id: testUser.id,
        });
        await setStubBranch(request, `[${testProject.key}-${second.item_number}]`, PULL_BRANCH);
        const { path } = await startSession(request, testUser, testProject, second);

        await page.goto(path);
        const panel = panelOf(page);
        await expect(panel).toBeVisible({ timeout: 15000 });
        await panel.getByRole('button', { name: 'Open pull request', exact: true }).click();
        const dialog = page.getByRole('dialog');
        await expect(dialog.getByRole('heading', { name: 'Open pull request', exact: true })).toBeVisible();

        const refused = page.waitForResponse((r) => isOpenPost(r.request(), testProject.key));
        await dialog.getByRole('button', { name: 'Open pull request', exact: true }).click();
        const answer = await refused;
        expect(answer.status()).toBe(409);
        expect((await answer.json()).error).toMatchObject({ error_key: 'pull_request_already_open', params: { number: String(pr.number), branch: PULL_BRANCH } });

        // The dialog stays up and says which pull request holds the branch.
        await expect(dialog.getByText(`Branch ${PULL_BRANCH} already has an open pull request, #${pr.number}.`, { exact: true })).toBeVisible();
        await page.waitForTimeout(1000);
        await expect(dialog.getByRole('heading', { name: 'Open pull request', exact: true })).toBeVisible();
        await expect(panel.getByRole('link', { name: LINK, exact: true })).toHaveCount(0);
        await dialog.getByRole('button', { name: 'Cancel', exact: true }).click();
        await expect(dialog).toHaveCount(0);
      },
      () => closePull(request, testUser, testProject, pr),
    );
  });
});
