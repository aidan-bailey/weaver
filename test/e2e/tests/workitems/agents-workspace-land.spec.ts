import type { APIRequestContext, Page, Request, Route } from '@playwright/test';
import { randomUUID } from 'crypto';
import { test, expect, getAdminToken, type TestProject, type TestUser } from '../../lib/fixtures';
import * as api from '../../lib/api';
import {
  STUB_HEAD,
  createLoggedInUser,
  endAgentTurn,
  loomSessionId,
  pauseStubSession,
  setStubDiff,
  setStubLand,
  setStubWhereabouts,
  setUpAgentItem,
  startAgentAndWait,
  stubLandCalls,
} from '../../lib/loom';

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';
const SHORT_HEAD = STUB_HEAD.slice(0, 7);
const NOTHING_UNCOMMITTED = `Nothing uncommitted on ${SHORT_HEAD}.`;
// The head a commit moves the branch to.
const NEXT_HEAD = '2222222222222222222222222222222222222222';
const REFUSAL = 'land x: the worktree has 2 uncommitted files: commit or push them first';

const panelOf = (page: Page) => page.getByRole('region', { name: 'Agent panel', exact: true });
const landButtonOf = (page: Page) => panelOf(page).getByRole('button', { name: 'Land', exact: true });
// While the dialog is open there are two buttons named Land: the confirm one is inside it.
const confirmButtonOf = (page: Page) => page.getByRole('dialog').getByRole('button', { name: 'Land', exact: true });
const isDiffGet = (r: { method(): string; url(): string }) =>
  r.method() === 'GET' && new URL(r.url()).pathname.endsWith('/agent-session/diff');
const isLandPost = (r: { method(): string; url(): string }) =>
  r.method() === 'POST' && new URL(r.url()).pathname.endsWith('/agent-session/land');
const isSessionGet = (r: { method(): string; url(): string }) =>
  r.method() === 'GET' && new URL(r.url()).pathname.endsWith('/agent-session');

/**
 * Records, in the order the page sends and hears them, its land requests, their answers and its session and diff
 * reads, from the call on. `readsAfterLand` gives the reads of one kind the page started once the latest land had
 * answered: the follow-ups a land starts, and not a poll already on its way.
 */
function landTimeline(page: Page) {
  const events: { kind: 'land' | 'land answered' | 'diff' | 'session'; request: Request }[] = [];
  page.on('request', (request) => {
    const kind = isLandPost(request) ? 'land' : isDiffGet(request) ? 'diff' : isSessionGet(request) ? 'session' : null;
    if (kind) events.push({ kind, request });
  });
  page.on('response', (response) => {
    if (isLandPost(response.request())) events.push({ kind: 'land answered', request: response.request() });
  });
  return {
    readsAfterLand(kind: 'diff' | 'session'): Request[] {
      const answered = events.map((e) => e.kind).lastIndexOf('land answered');
      return answered < 0 ? [] : events.slice(answered + 1).filter((e) => e.kind === kind).map((e) => e.request);
    },
  };
}

/**
 * Holds at the network every agent-session read `matches` picks from now on, until the returned function releases
 * them, so a check can run while the reads a land starts are still pending.
 */
async function holdReads(page: Page, matches: (r: Request) => boolean): Promise<() => Promise<void>> {
  let open!: () => void;
  const gate = new Promise<void>((resolve) => (open = resolve));
  const url = (u: URL) => u.pathname.includes('/agent-session');
  const hold = async (route: Route) => {
    if (!matches(route.request())) return route.fallback();
    await gate;
    // A read the page cancelled while it was held (a refetch replaces a poll in flight) has nothing to continue.
    await route.continue().catch(() => {});
  };
  await page.route(url, hold);
  return async () => {
    open();
    await page.unroute(url, hold);
  };
}

/** Resolves once the page has painted two more frames, after what an answer that just arrived renders. */
const nextPaint = (page: Page) =>
  page.evaluate(() => new Promise<void>((resolve) => requestAnimationFrame(() => requestAnimationFrame(() => resolve()))));

/** One of loom's file objects: a modified file with one added line. */
const oneFile = () => ({
  path: 'api/internal/x.go',
  old_path: '',
  status: 'M',
  binary: false,
  added: 1,
  removed: 0,
  omitted: '',
  hunks: [{ header: '@@ -1 +1,2 @@', lines: [' package x', '+// land me'], cut: null }],
});

test.describe('Agents workspace land', () => {
  test.use({ viewport: { width: 1440, height: 900 } });

  /** An item with a started agent, its loom session and the page's URL; `fn` runs, then the repository goes. */
  async function withAgent(
    request: APIRequestContext,
    testUser: TestUser,
    testProject: TestProject,
    fn: (a: { path: string; sessionId: number }) => Promise<void>,
  ) {
    const { repo, item } = await setUpAgentItem(request, testUser, testProject);
    try {
      await startAgentAndWait(request, testUser, testProject.key, item.item_number);
      // The stub starts a session mid-turn (a question open), when Land is disabled: end the turn first.
      await endAgentTurn(request, testUser, testProject.key, item.item_number);
      const sessionId = await loomSessionId(request, testUser, testProject.key, item.item_number);
      await fn({ path: `/user/agents/d/${testProject.key}-${item.item_number}`, sessionId });
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  }

  test('a land held to the reviewed commit says where it landed, and a second one says it was already there', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(90_000);
    await withAgent(request, testUser, testProject, async ({ path, sessionId }) => {
      await setStubDiff(request, sessionId, { head: STUB_HEAD, files: [oneFile()] });
      await setStubLand(request, sessionId, { notices: [{ text: 'post-merge: rebuilt\nthe index', error: false, at: new Date().toISOString() }] });
      await page.goto(path);
      await expect(panelOf(page).getByText('1 file')).toBeVisible({ timeout: 15000 });

      await landButtonOf(page).click();
      const dialog = page.getByRole('dialog');
      await expect(dialog.getByRole('heading', { name: 'Land this branch?', exact: true })).toBeVisible();
      await expect(dialog).toContainText(`Only the commit you reviewed, ${SHORT_HEAD}, lands.`);
      await expect(dialog).not.toContainText("can't check");
      // The dialog and the outcome wait for the land's answer only, not for the session read it starts after.
      const timeline = landTimeline(page);
      const release = await holdReads(page, isSessionGet);
      try {
        await confirmButtonOf(page).click();
        await expect.poll(() => timeline.readsAfterLand('session').length, { timeout: 15000 }).toBeGreaterThan(0);

        await expect(dialog).toHaveCount(0, { timeout: 15000 });
        const status = page.getByRole('status').filter({ hasText: 'Landed on main' });
        await expect(status).toContainText(`Landed on main at ${SHORT_HEAD}. Nothing was pushed.`);
        await expect(status).toContainText('post-merge: rebuilt');
        await expect(status).toContainText('the index');
        // The dialog closes with the outcome, not behind it with Land enabled again.
        await expect(page.getByRole('dialog')).toHaveCount(0);
      } finally {
        await release();
      }
      expect(await stubLandCalls(request, sessionId)).toEqual([{ head: STUB_HEAD }]);

      await landButtonOf(page).click();
      await confirmButtonOf(page).click();
      await expect(page.getByRole('status').filter({ hasText: `Already on main (${SHORT_HEAD}).` })).toBeVisible({ timeout: 15000 });
      await expect(page.getByRole('dialog')).toHaveCount(0);
      expect(await stubLandCalls(request, sessionId)).toEqual([{ head: STUB_HEAD }, { head: STUB_HEAD }]);
    });
  });

  test("loom's refusal shows as loom wrote it, and the diff is read again", async ({ page, request, testUser, testProject }) => {
    test.setTimeout(90_000);
    await withAgent(request, testUser, testProject, async ({ path, sessionId }) => {
      await setStubDiff(request, sessionId, { head: STUB_HEAD, files: [oneFile()] });
      await setStubLand(request, sessionId, { refuse: REFUSAL });
      await page.goto(path);
      await expect(panelOf(page).getByText('1 file')).toBeVisible({ timeout: 15000 });

      await landButtonOf(page).click();
      const timeline = landTimeline(page);
      // The refusal and the dialog wait for the land's answer only, not for the diff read it starts after.
      const release = await holdReads(page, isDiffGet);
      try {
        const landed = page.waitForResponse((r) => isLandPost(r.request()));
        await confirmButtonOf(page).click();
        expect((await landed).status()).toBe(409);
        // The diff is not polled, so a read that starts after the refusal has answered is the one the refusal asked for.
        await expect.poll(() => timeline.readsAfterLand('diff').length, { timeout: 15000 }).toBeGreaterThan(0);

        await expect(page.getByRole('alert').filter({ hasText: REFUSAL })).toContainText(`Loom refused the request: ${REFUSAL}`, { timeout: 15000 });
        await expect(page.getByRole('dialog')).toHaveCount(0);
      } finally {
        await release();
      }
      expect(await stubLandCalls(request, sessionId)).toEqual([{ head: STUB_HEAD }]);
    });
  });

  test('a diff without a head lands unguarded, and the dialog says so', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(90_000);
    await withAgent(request, testUser, testProject, async ({ path, sessionId }) => {
      await setStubDiff(request, sessionId, { files: [oneFile()] });
      await page.goto(path);
      await expect(panelOf(page).getByText('1 file')).toBeVisible({ timeout: 15000 });

      await landButtonOf(page).click();
      const dialog = page.getByRole('dialog');
      await expect(dialog).toContainText("This loom can't check that the branch is as you reviewed it");
      await expect(dialog).not.toContainText('Only the commit you reviewed');
      await confirmButtonOf(page).click();

      await expect(page.getByRole('status').filter({ hasText: `Landed on main at ${SHORT_HEAD}.` })).toBeVisible({ timeout: 15000 });
      expect(await stubLandCalls(request, sessionId)).toEqual([{ head: null }]);
    });
  });

  test('a viewer sees the files and no Land button', async ({ page, browser, request, testUser, testProject }) => {
    test.setTimeout(90_000);
    await withAgent(request, testUser, testProject, async ({ path, sessionId }) => {
      await setStubDiff(request, sessionId, { head: STUB_HEAD, files: [oneFile()] });
      const viewer = await createLoggedInUser(request, getAdminToken(), `e2e-viewer-${randomUUID().slice(0, 8)}@test.local`, 'E2E Viewer');
      try {
        await api.addMember(request, testUser.token, testProject.key, viewer.id, 'viewer');
        const context = await browser.newContext({
          viewport: { width: 1440, height: 900 },
          storageState: { cookies: [], origins: [{ origin: BASE_URL, localStorage: [{ name: 'weaver_token', value: viewer.token }] }] },
        });
        try {
          const viewerPage = await context.newPage();
          await viewerPage.goto(path);
          await expect(panelOf(viewerPage).getByText('1 file')).toBeVisible({ timeout: 20000 });
          await expect(panelOf(viewerPage).getByRole('button', { name: /x\.go/ })).toBeVisible();
          // The Land button waits for the viewer's role, so its absence holds only once the page knows it: the
          // read-only line in place of the reply box shows only then, and only for a role that cannot act.
          await expect(viewerPage.getByText('You can view this session but not answer it.', { exact: true })).toBeVisible();
          await expect(landButtonOf(viewerPage)).toHaveCount(0);
        } finally {
          await context.close();
        }
      } finally {
        await api.deactivateUser(request, getAdminToken(), viewer.id).catch(() => {});
      }
      // Control: the owner's page of the same agent does offer it.
      await page.goto(path);
      await expect(landButtonOf(page)).toBeVisible({ timeout: 15000 });
    });
  });

  test('a running land locks the button, and its outcome outlives the body', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(90_000);
    await withAgent(request, testUser, testProject, async ({ path, sessionId }) => {
      await setStubDiff(request, sessionId, { head: STUB_HEAD, files: [oneFile()] });
      await setStubLand(request, sessionId, { delay_ms: 5000 });
      await page.goto(path);
      const panel = panelOf(page);
      await expect(panel.getByText('1 file')).toBeVisible({ timeout: 15000 });

      await landButtonOf(page).click();
      const timeline = landTimeline(page);
      await confirmButtonOf(page).click();
      const dialog = page.getByRole('dialog');
      await expect(dialog).toContainText('Landing… This can take up to a minute.');
      await expect(confirmButtonOf(page)).toBeDisabled();

      // Dismissing the dialog does not stop the land, and the panel's button stays locked while it runs.
      await page.keyboard.press('Escape');
      await expect(dialog).toHaveCount(0);
      await expect(landButtonOf(page)).toBeDisabled();

      // Widening remounts the body: the outcome, held above it, shows when the land ends and stays.
      await panel.getByRole('button', { name: 'Widen the panel', exact: true }).click();
      await expect(panel.getByRole('button', { name: 'Show chat', exact: true })).toBeVisible();
      const status = page.getByRole('status').filter({ hasText: `Landed on main at ${SHORT_HEAD}.` });
      await expect(status).toBeVisible({ timeout: 20000 });
      await expect(landButtonOf(page)).toBeEnabled();
      // What could take the outcome away is the session as it is after the land, which the land's own follow-up read
      // brings: once that read has finished and the page has painted past it, the outcome is still there.
      await expect.poll(() => timeline.readsAfterLand('session').length, { timeout: 15000 }).toBeGreaterThan(0);
      await (await timeline.readsAfterLand('session')[0].response())?.finished();
      await nextPaint(page);
      await expect(status).toBeVisible();
      expect(await stubLandCalls(request, sessionId)).toEqual([{ head: STUB_HEAD }]);
    });
  });

  // A loom with the uncommitted-only mode shows the worktree against its head, so Land follows the commits ahead.
  test('with nothing uncommitted, Land shows for a branch with commits and lands the head the tab names', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(90_000);
    await withAgent(request, testUser, testProject, async ({ path, sessionId }) => {
      await setStubWhereabouts(request, sessionId, { head: STUB_HEAD, ahead: 2 });
      await setStubDiff(request, sessionId, { head: STUB_HEAD, files: [oneFile()], uncommitted: [] });
      await page.goto(path);
      await expect(panelOf(page).getByText(NOTHING_UNCOMMITTED, { exact: true })).toBeVisible({ timeout: 15000 });

      await landButtonOf(page).click();
      const dialog = page.getByRole('dialog');
      await expect(dialog).toContainText(`Only ${SHORT_HEAD}, the commit the Changes tab names, lands.`);
      await confirmButtonOf(page).click();

      await expect(page.getByRole('status').filter({ hasText: `Landed on main at ${SHORT_HEAD}.` })).toBeVisible({ timeout: 15000 });
      expect(await stubLandCalls(request, sessionId)).toEqual([{ head: STUB_HEAD }]);
    });
  });

  test('uncommitted files hold Land back until the agent commits them', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(90_000);
    await withAgent(request, testUser, testProject, async ({ path, sessionId }) => {
      // Loom refuses a land while the worktree has uncommitted files, so Land waits and says why.
      await setStubWhereabouts(request, sessionId, { head: STUB_HEAD, ahead: 2 });
      await setStubDiff(request, sessionId, { head: STUB_HEAD, files: [oneFile()], uncommitted: [oneFile()] });
      await page.goto(path);
      await expect(panelOf(page).getByText(`uncommitted on ${SHORT_HEAD}`, { exact: true })).toBeVisible({ timeout: 15000 });
      await expect(landButtonOf(page)).toBeDisabled();
      // The disabled button takes no pointer events: the tooltip belongs to its wrapper.
      await landButtonOf(page).locator('..').hover();
      await expect(page.getByRole('tooltip')).toContainText('Land waits until the agent commits 1 file: loom lands only a clean worktree.');
      await page.mouse.move(0, 0);

      // The agent commits it: the head moves, the worktree is clean, and Land lands the new head.
      await setStubDiff(request, sessionId, { head: NEXT_HEAD, files: [oneFile()], uncommitted: [] });
      await setStubWhereabouts(request, sessionId, { head: NEXT_HEAD, ahead: 3 });
      await expect(landButtonOf(page)).toBeEnabled({ timeout: 20000 });
      await landButtonOf(page).click();
      await expect(page.getByRole('dialog')).toContainText(`Only ${NEXT_HEAD.slice(0, 7)}, the commit the Changes tab names, lands.`);
      await confirmButtonOf(page).click();
      await expect(page.getByRole('status').filter({ hasText: `Landed on main at ${NEXT_HEAD.slice(0, 7)}.` })).toBeVisible({ timeout: 15000 });
      expect(await stubLandCalls(request, sessionId)).toEqual([{ head: NEXT_HEAD }]);
    });
  });

  test("mid-turn Land is disabled with the reason and offered once the turn ends; paused, it says to resume", async ({ page, request, testUser, testProject }) => {
    test.setTimeout(120_000);
    const { repo, item } = await setUpAgentItem(request, testUser, testProject);
    try {
      // The stub starts its session mid-turn, with a question open; this test leaves it so.
      await startAgentAndWait(request, testUser, testProject.key, item.item_number);
      const sessionId = await loomSessionId(request, testUser, testProject.key, item.item_number);
      await setStubWhereabouts(request, sessionId, { head: STUB_HEAD, ahead: 2 });
      await setStubDiff(request, sessionId, { head: STUB_HEAD, files: [oneFile()], uncommitted: [] });
      await page.goto(`/user/agents/d/${testProject.key}-${item.item_number}`);
      await expect(panelOf(page).getByText(NOTHING_UNCOMMITTED, { exact: true })).toBeVisible({ timeout: 15000 });
      const land = landButtonOf(page);
      await expect(land).toBeVisible();
      await expect(land).toBeDisabled();
      // The disabled button takes no pointer events: the tooltip belongs to its wrapper.
      await land.locator('..').hover();
      await expect(page.getByRole('tooltip')).toContainText("Land waits for the agent's turn to end.");
      await page.mouse.move(0, 0);

      await endAgentTurn(request, testUser, testProject.key, item.item_number);
      await expect(land).toBeEnabled({ timeout: 20000 });

      // Loom refuses a land of a paused session too.
      await pauseStubSession(request, sessionId);
      await expect(land).toBeDisabled({ timeout: 20000 });
      await land.locator('..').hover();
      await expect(page.getByRole('tooltip')).toContainText('Land is unavailable while the session is paused: resume it in loom first.');
      expect(await stubLandCalls(request, sessionId)).toEqual([]);
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });

  test('a branch with nothing ahead offers no Land', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(90_000);
    await withAgent(request, testUser, testProject, async ({ path, sessionId }) => {
      await setStubWhereabouts(request, sessionId, { head: STUB_HEAD, ahead: 0 });
      await setStubDiff(request, sessionId, { head: STUB_HEAD, files: [oneFile()], uncommitted: [] });
      // Land waits for the members and the patch, so its absence holds only once both have been read.
      const membersRead = page.waitForResponse((r) => r.request().method() === 'GET' && new URL(r.url()).pathname.endsWith(`/projects/${testProject.key}/members`));
      const diffRead = page.waitForResponse((r) => isDiffGet(r.request()));
      await page.goto(path);
      await Promise.all([membersRead, diffRead]);
      await expect(panelOf(page).getByText(NOTHING_UNCOMMITTED, { exact: true })).toBeVisible({ timeout: 15000 });
      await expect(landButtonOf(page)).toHaveCount(0);

      // Control: a commit ahead, which the next session read brings, offers it.
      await setStubWhereabouts(request, sessionId, { head: STUB_HEAD, ahead: 1 });
      await expect(landButtonOf(page)).toBeVisible({ timeout: 20000 });
    });
  });
});
