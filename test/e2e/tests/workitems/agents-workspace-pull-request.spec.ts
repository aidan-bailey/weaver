import type { APIRequestContext, Page } from '@playwright/test';
import { test, expect, getAdminToken, type TestProject, type TestUser } from '../../lib/fixtures';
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

  test.describe('the dock on a pull request page', () => {
    const dockOf = (page: Page) => page.getByRole('complementary', { name: 'Agents', exact: true });
    const topLineOf = (page: Page) => dockOf(page).getByTestId('dock-top-line');
    const sidebarLink = (page: Page, name: string) => page.locator('nav.hidden.sm\\:block').getByRole('link', { name, exact: true });
    /** The list's row of a pull request, found by its `<repository>!<number>` reference (the title column is too narrow beside it to click); a click on the row opens the page. */
    const pullRow = (page: Page, pull: { suffix: string; number: number }) =>
      page.getByRole('row').filter({ hasText: `pulls-${pull.suffix}!${pull.number}` });
    /** The top line names the item `displayId`, then its pull request `n` (the ID, ` · PR #n`, the title). */
    const namesPull = (displayId: string, n: number) => new RegExp(`^${displayId} · PR #${n}( |$)`);
    /** The top line names the item `displayId` and no pull request. */
    const namesItem = (displayId: string) => new RegExp(`^${displayId}(?! · PR)( |$)`);

    /** Opens a pull request for the item's session through the API, as an agent or another tab would; its number. */
    async function openPullRequest(request: APIRequestContext, testUser: TestUser, projectKey: string, itemNumber: number, title: string) {
      const headers = { Authorization: `Bearer ${testUser.token}` };
      const sessions = await request.get(`${BASE_URL}/api/v1/default/projects/${projectKey}/items/${itemNumber}/pull-requests/sessions`, { headers });
      if (!sessions.ok()) throw new Error(`List sessions failed (${sessions.status()}): ${await sessions.text()}`);
      const sessionId: string = (await sessions.json()).data[0].id;
      const opened = await request.post(`${BASE_URL}/api/v1/default/projects/${projectKey}/pull-requests`, {
        headers,
        data: { session_id: sessionId, title, description: 'Opened by the spec.' },
      });
      if (opened.status() !== 201) throw new Error(`Open pull request failed (${opened.status()}): ${await opened.text()}`);
      return (await opened.json()).data.number as number;
    }

    /** An item with a started agent and an open pull request of its own, on a repository of its own. */
    async function pullRequestItem(request: APIRequestContext, testUser: TestUser, project: TestProject, title: string) {
      const { repo, item, displayId, suffix } = await setUpPullRequestItem(request, testUser, project);
      await startAgentAndWait(request, testUser, project.key, item.item_number);
      const number = await openPullRequest(request, testUser, project.key, item.item_number, title);
      return { repo, item, displayId, suffix, number, title, path: `/d/projects/${project.key}/pull-requests/${repo.id}/${number}` };
    }

    /** A second item on the same repository, its session on the same branch, with a started agent and a pull request of its own. */
    async function secondPullRequestItem(request: APIRequestContext, testUser: TestUser, project: TestProject, repoId: string, title: string) {
      const item = await api.createWorkItem(request, testUser.token, project.key, {
        title: 'Second pull request item', type: 'task', repository_ids: [repoId], assignee_id: testUser.id,
      });
      const displayId = `${project.key}-${item.item_number}`;
      await setStubBranch(request, `[${displayId}]`, PULL_BRANCH);
      await startAgentAndWait(request, testUser, project.key, item.item_number);
      const number = await openPullRequest(request, testUser, project.key, item.item_number, title);
      return { item, displayId, number, title, path: `/d/projects/${project.key}/pull-requests/${repoId}/${number}` };
    }

    /** Another item of the project with a started agent, the dock's neighbour. */
    async function neighbour(request: APIRequestContext, testUser: TestUser, project: TestProject, repoId: string) {
      const item = await api.createWorkItem(request, testUser.token, project.key, {
        title: 'Neighbour item', type: 'task', repository_ids: [repoId], assignee_id: testUser.id,
      });
      await startAgentAndWait(request, testUser, project.key, item.item_number);
      return { item, displayId: `${project.key}-${item.item_number}` };
    }

    /** Opens the dock on the item's page, where it shows that item, and returns the dock. */
    async function openDockOn(page: Page, project: TestProject, itemNumber: number, displayId: string) {
      await page.goto(`/d/projects/${project.key}/items/${itemNumber}`);
      await page.getByRole('button', { name: 'Agents panel', exact: true }).click();
      await expect(topLineOf(page)).toHaveText(new RegExp(`^${displayId}( |$)`), { timeout: 15000 });
      return dockOf(page);
    }

    /** Records every line or mark of the dock's disagreement that is ever put on the page, however briefly. */
    async function recordMismatch(page: Page) {
      await page.evaluate(() => {
        const seen: string[] = [];
        (window as unknown as { __seenMismatch: string[] }).__seenMismatch = seen;
        const note = (el: Element) => {
          for (const hit of [el, ...Array.from(el.querySelectorAll('[data-testid]'))]) {
            const id = hit.getAttribute('data-testid');
            if (id === 'dock-mismatch') seen.push(id);
          }
        };
        new MutationObserver((records) => {
          for (const r of records) r.addedNodes.forEach((n) => n instanceof Element && note(n));
        }).observe(document.body, { childList: true, subtree: true });
      });
    }
    const seenMismatch = (page: Page) => page.evaluate(() => (window as unknown as { __seenMismatch: string[] }).__seenMismatch);

    test('a pull request page shows its session item in the dock', async ({ page, request, testUser, testProject }) => {
      test.setTimeout(120_000);
      const a = await pullRequestItem(request, testUser, testProject, 'Pull request of A');
      try {
        const b = await neighbour(request, testUser, testProject, a.repo.id);
        const dock = await openDockOn(page, testProject, b.item.item_number, b.displayId);
        await recordMismatch(page);

        // By the sidebar, which keeps the app mounted and the dock on the neighbour.
        await sidebarLink(page, 'Pull requests').click();
        await pullRow(page, a).click();
        await expect(page).toHaveURL(new RegExp(`/pull-requests/${a.repo.id}/${a.number}$`));

        await expect(topLineOf(page)).toHaveText(namesPull(a.displayId, a.number), { timeout: 15000 });
        await expect(dock.getByTestId('agent-view')).toBeVisible();
        await expect(dock.getByTestId('dock-mismatch')).toHaveCount(0);
        await expect(dock.getByTestId('dock-elsewhere')).toHaveCount(0);
        // The pull request is the line's own text; the open-item link still goes to the item.
        await expect(dock.getByTestId('dock-open-item')).toHaveAttribute('href', new RegExp(`/items/${a.item.item_number}$`));
        await page.waitForTimeout(1000);
        expect(await seenMismatch(page)).toEqual([]);
      } finally {
        await api.deleteNamespaceRepository(request, getAdminToken(), 'default', a.repo.id);
      }
    });

    test('leaving the pull request page behaves as leaving an item page', async ({ page, request, testUser, testProject }) => {
      test.setTimeout(120_000);
      const a = await pullRequestItem(request, testUser, testProject, 'Pull request of A');
      try {
        // Leaving the item's own page for a list: the dock keeps the item and marks the page as not its own.
        const dock = await openDockOn(page, testProject, a.item.item_number, a.displayId);
        await sidebarLink(page, 'Items').click();
        await expect(page).toHaveURL(new RegExp(`/projects/${testProject.key}/items$`));
        await expect(dock.getByTestId('dock-elsewhere')).toBeVisible();
        await expect(topLineOf(page)).toHaveText(namesItem(a.displayId));
        await expect(dock.getByTestId('agent-view')).toBeVisible();

        // Into the pull request's page and out of it to the list: the same.
        await sidebarLink(page, 'Pull requests').click();
        await pullRow(page, a).click();
        await expect(topLineOf(page)).toHaveText(namesPull(a.displayId, a.number), { timeout: 15000 });
        await expect(dock.getByTestId('dock-elsewhere')).toHaveCount(0);

        await sidebarLink(page, 'Pull requests').click();
        await expect(page).toHaveURL(new RegExp(`/projects/${testProject.key}/pull-requests$`));
        await expect(dock.getByTestId('dock-elsewhere')).toBeVisible();
        await expect(topLineOf(page)).toHaveText(namesItem(a.displayId));
        await expect(dock.getByTestId('agent-view')).toBeVisible();
        await expect(dock.getByTestId('dock-mismatch')).toHaveCount(0);
      } finally {
        await api.deleteNamespaceRepository(request, getAdminToken(), 'default', a.repo.id);
      }
    });

    test('from one pull request to another the dock follows', async ({ page, request, testUser, testProject }) => {
      test.setTimeout(150_000);
      const a = await pullRequestItem(request, testUser, testProject, 'Pull request of A');
      try {
        // One branch holds one open pull request, so the first is closed (its page still names its item).
        const closed = await request.post(`${BASE_URL}/api/v1/default/projects/${testProject.key}/pull-requests/${a.repo.id}/${a.number}/close`, {
          headers: { Authorization: `Bearer ${testUser.token}` },
        });
        if (!closed.ok()) throw new Error(`Close pull request failed (${closed.status()}): ${await closed.text()}`);
        const c = await secondPullRequestItem(request, testUser, testProject, a.repo.id, 'Pull request of C');
        await page.goto(a.path);
        await page.getByRole('button', { name: 'Agents panel', exact: true }).click();
        await expect(topLineOf(page)).toHaveText(namesPull(a.displayId, a.number), { timeout: 15000 });
        await recordMismatch(page);

        // The same page component with another pull request: the router's own navigation, as a link would make it.
        const goTo = (to: string) =>
          page.evaluate((path) => {
            const state = window.history.state as { idx?: number } | null;
            window.history.pushState({ ...state, idx: (state?.idx ?? 0) + 1, key: `e2e-${path}` }, '', path);
            window.dispatchEvent(new PopStateEvent('popstate', { state: window.history.state }));
          }, to);
        await goTo(c.path);
        await expect(page.getByRole('heading', { name: c.title })).toBeVisible({ timeout: 15000 });
        await expect(topLineOf(page)).toHaveText(namesPull(c.displayId, c.number), { timeout: 15000 });
        await expect(dockOf(page).getByTestId('dock-elsewhere')).toHaveCount(0);

        await goTo(a.path);
        await expect(page.getByRole('heading', { name: a.title })).toBeVisible({ timeout: 15000 });
        await expect(topLineOf(page)).toHaveText(namesPull(a.displayId, a.number), { timeout: 15000 });
        await expect(dockOf(page).getByTestId('dock-elsewhere')).toHaveCount(0);
        await page.waitForTimeout(1000);
        expect(await seenMismatch(page)).toEqual([]);
      } finally {
        await api.deleteNamespaceRepository(request, getAdminToken(), 'default', a.repo.id);
      }
    });

    test('a pull request with no session item leaves the dock as it is', async ({ page, request, testUser, testProject }) => {
      test.setTimeout(120_000);
      const a = await pullRequestItem(request, testUser, testProject, 'Pull request of A');
      try {
        const b = await neighbour(request, testUser, testProject, a.repo.id);
        // The pull request as a branch opened by hand would have it: no linked item is the session's.
        await page.route(new RegExp(`/api/v1/.*/pull-requests/${a.repo.id}/${a.number}$`), async (route) => {
          const response = await route.fetch();
          const body = await response.json();
          body.data.items = body.data.items.map((i: object) => ({ ...i, session_item: false }));
          await route.fulfill({ response, json: body });
        });
        const dock = await openDockOn(page, testProject, b.item.item_number, b.displayId);

        await sidebarLink(page, 'Pull requests').click();
        await pullRow(page, a).click();
        await expect(page.getByRole('heading', { name: a.title })).toBeVisible({ timeout: 15000 });
        await expect(dock.getByTestId('dock-elsewhere')).toBeVisible();
        await expect(topLineOf(page)).toHaveText(namesItem(b.displayId));
        await expect(dock.getByTestId('dock-mismatch')).toHaveCount(0);
      } finally {
        await api.deleteNamespaceRepository(request, getAdminToken(), 'default', a.repo.id);
      }
    });
  });
});
