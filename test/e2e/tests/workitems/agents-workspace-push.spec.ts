import type { APIRequestContext, Page } from '@playwright/test';
import { randomUUID } from 'crypto';
import { test, expect, getAdminToken, type TestProject, type TestUser } from '../../lib/fixtures';
import * as api from '../../lib/api';
import {
  STUB_HEAD,
  STUB_PUSHED_HEAD,
  createLoggedInUser,
  loomSessionId,
  sendAgentReply,
  setStubDiff,
  setStubPush,
  setStubWhereabouts,
  setUpAgentItem,
  startAgentAndWait,
  stubLandCalls,
  stubPushCalls,
  type StubPushState,
} from '../../lib/loom';

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';
const WAITS = "Push waits for the agent's turn to end.";
const SHORT_PUSHED_HEAD = STUB_PUSHED_HEAD.slice(0, 7);
const SHORT_HEAD = STUB_HEAD.slice(0, 7);
// The commit loom last pushed, behind the branch's head.
const EARLIER_HEAD = '3333333333333333333333333333333333333333';
const SHORT_EARLIER_HEAD = EARLIER_HEAD.slice(0, 7);
const BEHIND = 'Commits not pushed yet.';

const panelOf = (page: Page) => page.getByRole('region', { name: 'Agent panel', exact: true });
const pushButtonOf = (page: Page) => panelOf(page).getByRole('button', { name: 'Push', exact: true });
const landButtonOf = (page: Page) => panelOf(page).getByRole('button', { name: 'Land', exact: true });
// While the dialog is open there are two buttons named Land: the confirm one is inside it.
const confirmLandOf = (page: Page) => page.getByRole('dialog').getByRole('button', { name: 'Land', exact: true });
// While the dialog is open there are two buttons named Push: the confirm one is inside it.
const confirmPushOf = (page: Page) => page.getByRole('dialog').getByRole('button', { name: 'Push', exact: true });
const pushNowOf = (page: Page) => panelOf(page).getByRole('button', { name: 'Push now', exact: true });
const isPushPost = (r: { method(): string; url(): string }) =>
  r.method() === 'POST' && new URL(r.url()).pathname.endsWith('/agent-session/push');

/**
 * The stub starts every session at status Prompting with one question open, a turn paused on the owner, and Push waits
 * for the turn to end: a reply makes the session Ready, the turn over. The page learns of it on its next poll.
 */
const endTheTurn = (request: APIRequestContext, testUser: TestUser, testProject: TestProject, itemNumber: number) =>
  sendAgentReply(request, testUser.token, testProject.key, itemNumber, 'go on');

/** One of loom's file objects: a modified file with one added line. */
const oneFile = () => ({
  path: 'api/internal/x.go',
  old_path: '',
  status: 'M',
  binary: false,
  added: 1,
  removed: 0,
  omitted: '',
  hunks: [{ header: '@@ -1 +1,2 @@', lines: [' package x', '+// push me'], cut: null }],
});

test.describe('Agents workspace push', () => {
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

  test("a push says it pushed the branch, with loom's notices", async ({ page, request, testUser, testProject }) => {
    test.setTimeout(90_000);
    await withAgent(request, testUser, testProject, async ({ path, sessionId, itemNumber }) => {
      await endTheTurn(request, testUser, testProject, itemNumber);
      await setStubDiff(request, sessionId, { head: STUB_HEAD, files: [oneFile()] });
      await setStubPush(request, sessionId, {
        notices: [{ text: 'remote: Create a pull request\n  https://example.test/pr', error: false, at: new Date().toISOString() }],
      });
      await page.goto(path);
      await expect(panelOf(page).getByText('1 file')).toBeVisible({ timeout: 15000 });

      await expect(pushButtonOf(page)).toBeEnabled({ timeout: 20000 });
      await pushButtonOf(page).click();
      const dialog = page.getByRole('dialog');
      await expect(dialog.getByRole('heading', { name: 'Push this branch?', exact: true })).toBeVisible();
      await expect(dialog).toContainText('skipping commit hooks');
      await confirmPushOf(page).click();

      await expect(dialog).toHaveCount(0, { timeout: 15000 });
      const status = page.getByRole('status').filter({ hasText: 'Pushed agent/' });
      await expect(status).toContainText(`Pushed agent/${sessionId} to origin.`, { timeout: 15000 });
      await expect(status).toContainText('remote: Create a pull request');
      await expect(status).toContainText('https://example.test/pr');
      expect(await stubPushCalls(request, sessionId)).toBe(1);
    });
  });

  test("loom's refusal shows as loom wrote it", async ({ page, request, testUser, testProject }) => {
    test.setTimeout(90_000);
    const refusal = 'push x: failed to push branch: ! [rejected] (non-fast-forward)';
    await withAgent(request, testUser, testProject, async ({ path, sessionId, itemNumber }) => {
      await endTheTurn(request, testUser, testProject, itemNumber);
      await setStubDiff(request, sessionId, { head: STUB_HEAD, files: [oneFile()] });
      await setStubPush(request, sessionId, { refuse: refusal });
      await page.goto(path);
      await expect(panelOf(page).getByText('1 file')).toBeVisible({ timeout: 15000 });

      await expect(pushButtonOf(page)).toBeEnabled({ timeout: 20000 });
      await pushButtonOf(page).click();
      await confirmPushOf(page).click();

      await expect(page.getByRole('alert').filter({ hasText: refusal })).toContainText(`Loom refused the request: ${refusal}`, { timeout: 15000 });
      await expect(page.getByRole('dialog')).toHaveCount(0);
      expect(await stubPushCalls(request, sessionId)).toBe(1);
    });
  });

  test('a push loom never confirms says it may still be running', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(90_000);
    await withAgent(request, testUser, testProject, async ({ path, sessionId, itemNumber }) => {
      await endTheTurn(request, testUser, testProject, itemNumber);
      await setStubDiff(request, sessionId, { head: STUB_HEAD, files: [oneFile()] });
      await setStubPush(request, sessionId, { status: 503 });
      await page.goto(path);
      await expect(panelOf(page).getByText('1 file')).toBeVisible({ timeout: 15000 });

      await expect(pushButtonOf(page)).toBeEnabled({ timeout: 20000 });
      await pushButtonOf(page).click();
      await confirmPushOf(page).click();

      const alert = page.getByRole('alert').filter({ hasText: "didn't confirm the push" });
      await expect(alert).toContainText("Loom didn't confirm the push. It may still be running: try again in a minute.", { timeout: 15000 });
      await expect(page.getByRole('dialog')).toHaveCount(0);
      expect(await stubPushCalls(request, sessionId)).toBe(1);
    });
  });

  test("Push waits while the agent works, and is offered again when its turn ends", async ({ page, request, testUser, testProject }) => {
    test.setTimeout(90_000);
    await withAgent(request, testUser, testProject, async ({ path, sessionId, itemNumber }) => {
      await setStubDiff(request, sessionId, { head: STUB_HEAD, files: [oneFile()] });
      await page.goto(path);
      await expect(panelOf(page).getByText('1 file')).toBeVisible({ timeout: 15000 });

      // A question is open mid-turn (the stub's session starts so, status Prompting): the turn is paused, not ended.
      await expect(pushButtonOf(page)).toBeDisabled();
      await pushButtonOf(page).locator('..').hover();
      await expect(page.getByRole('tooltip')).toContainText(WAITS);

      // Answered: the turn is over and Push is on offer.
      await endTheTurn(request, testUser, testProject, itemNumber);
      await expect(pushButtonOf(page)).toBeEnabled({ timeout: 20000 });
      await page.mouse.move(0, 0);

      // Idle: the dialog opens with Push on offer.
      await pushButtonOf(page).click();
      const dialog = page.getByRole('dialog');
      await expect(dialog.getByRole('heading', { name: 'Push this branch?', exact: true })).toBeVisible();
      await expect(confirmPushOf(page)).toBeEnabled();

      // The agent starts a turn: the open dialog follows the session's group.
      await sendAgentReply(request, testUser.token, testProject.key, itemNumber, '[e2e] busy');
      await expect(confirmPushOf(page)).toBeDisabled({ timeout: 20000 });
      await expect(dialog).toContainText(WAITS);

      await page.keyboard.press('Escape');
      await expect(dialog).toHaveCount(0);
      await expect(pushButtonOf(page)).toBeDisabled();
      // Land waits for the turn too.
      await expect(landButtonOf(page)).toBeDisabled();
      // The disabled button takes no pointer events: the tooltip belongs to its wrapper.
      await pushButtonOf(page).locator('..').hover();
      await expect(page.getByRole('tooltip')).toContainText(WAITS);

      await sendAgentReply(request, testUser.token, testProject.key, itemNumber, 'carry on');
      await expect(pushButtonOf(page)).toBeEnabled({ timeout: 20000 });
      expect(await stubPushCalls(request, sessionId)).toBe(0);
    });
  });

  test('a viewer sees no Push button', async ({ page, browser, request, testUser, testProject }) => {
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
          // The button waits for the members, so the absence holds only once they have been read.
          const membersRead = viewerPage.waitForResponse((r) => r.request().method() === 'GET' && new URL(r.url()).pathname.endsWith(`/projects/${testProject.key}/members`));
          await viewerPage.goto(path);
          await membersRead;
          await expect(panelOf(viewerPage).getByText('1 file')).toBeVisible({ timeout: 20000 });
          await expect(panelOf(viewerPage).getByRole('button', { name: /x\.go/ })).toBeVisible();
          await expect(pushButtonOf(viewerPage)).toHaveCount(0);
        } finally {
          await context.close();
        }
      } finally {
        await api.deactivateUser(request, getAdminToken(), viewer.id).catch(() => {});
      }
      // Control: the owner's page of the same agent does offer it.
      await page.goto(path);
      await expect(pushButtonOf(page)).toBeVisible({ timeout: 15000 });
    });
  });

  test('a running push locks Push and Land, and its outcome outlives the body', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(90_000);
    await withAgent(request, testUser, testProject, async ({ path, sessionId, itemNumber }) => {
      await endTheTurn(request, testUser, testProject, itemNumber);
      await setStubDiff(request, sessionId, { head: STUB_HEAD, files: [oneFile()] });
      await setStubPush(request, sessionId, { delay_ms: 5000 });
      await page.goto(path);
      const panel = panelOf(page);
      await expect(panel.getByText('1 file')).toBeVisible({ timeout: 15000 });

      await expect(pushButtonOf(page)).toBeEnabled({ timeout: 20000 });
      await pushButtonOf(page).click();
      await confirmPushOf(page).dblclick();
      const dialog = page.getByRole('dialog');
      await expect(dialog).toContainText('Pushing… This can take up to a minute.');
      await expect(confirmPushOf(page)).toBeDisabled();

      // Dismissing the dialog does not stop the push, and both buttons stay locked while it runs.
      await page.keyboard.press('Escape');
      await expect(dialog).toHaveCount(0);
      await expect(pushButtonOf(page)).toBeDisabled();
      await expect(landButtonOf(page)).toBeDisabled();

      // Widening remounts the body: the outcome, held above it, shows when the push ends and stays.
      await panel.getByRole('button', { name: 'Widen the panel', exact: true }).click();
      await expect(panel.getByRole('button', { name: 'Show chat', exact: true })).toBeVisible();
      const status = page.getByRole('status').filter({ hasText: `Pushed agent/${sessionId} to origin.` });
      await expect(status).toBeVisible({ timeout: 20000 });
      await expect(pushButtonOf(page)).toBeEnabled();
      await expect(landButtonOf(page)).toBeEnabled();
      await page.waitForTimeout(2000);
      await expect(status).toBeVisible();
      expect(await stubPushCalls(request, sessionId)).toBe(1);
    });
  });

  test('a push moves the branch: the diff is read again and a Land right after it holds the new head', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(90_000);
    await withAgent(request, testUser, testProject, async ({ path, sessionId, itemNumber }) => {
      await endTheTurn(request, testUser, testProject, itemNumber);
      await setStubDiff(request, sessionId, { head: STUB_HEAD, files: [oneFile()] });
      await page.goto(path);
      await expect(panelOf(page).getByText('1 file')).toBeVisible({ timeout: 15000 });
      await expect(pushButtonOf(page)).toBeEnabled({ timeout: 20000 });

      // The stub's push moves the head, as loom's commit of a dirty worktree does.
      await pushButtonOf(page).click();
      await confirmPushOf(page).click();
      await expect(page.getByRole('status').filter({ hasText: `Pushed agent/${sessionId} to origin.` })).toBeVisible({ timeout: 15000 });
      await expect(page.getByRole('dialog')).toHaveCount(0);

      // The Land dialog names the head of the diff on screen: wait for the re-read one before confirming.
      await landButtonOf(page).click();
      const dialog = page.getByRole('dialog');
      await expect(dialog).toContainText(`Only the commit you reviewed, ${SHORT_PUSHED_HEAD}, lands.`, { timeout: 15000 });
      await confirmLandOf(page).click();

      await expect(page.getByRole('status').filter({ hasText: `Landed on main at ${SHORT_PUSHED_HEAD}.` })).toBeVisible({ timeout: 15000 });
      expect(await stubLandCalls(request, sessionId)).toEqual([{ head: STUB_PUSHED_HEAD }]);
      expect(await stubPushCalls(request, sessionId)).toBe(1);
    });
  });

  // A loom with push-on-commit reports each session's push; the panel shows it in place of the Push button.
  test.describe('push status', () => {
    const minutesAgo = (n: number) => new Date(Date.now() - n * 60_000).toISOString();

    /** A branch two commits ahead at STUB_HEAD, one worktree change, and loom's push state as given. */
    async function armSession(request: APIRequestContext, sessionId: number, state: StubPushState) {
      await setStubWhereabouts(request, sessionId, { head: STUB_HEAD, ahead: 2 });
      await setStubDiff(request, sessionId, { head: STUB_HEAD, files: [oneFile()], uncommitted: [oneFile()] });
      await setStubPush(request, sessionId, { state });
    }

    test('a branch loom pushed says which commit and when, with nothing to press', async ({ page, request, testUser, testProject }) => {
      test.setTimeout(90_000);
      await withAgent(request, testUser, testProject, async ({ path, sessionId }) => {
        await armSession(request, sessionId, { head: STUB_HEAD, at: minutesAgo(2) });
        await page.goto(path);
        const line = panelOf(page).getByRole('status').filter({ hasText: `Pushed ${SHORT_HEAD}` });
        await expect(line).toBeVisible({ timeout: 15000 });
        await expect(line).toHaveText(`Pushed ${SHORT_HEAD} 2 minutes ago.`);
        await expect(pushNowOf(page)).toHaveCount(0);
        await expect(pushButtonOf(page)).toHaveCount(0);
        await expect(landButtonOf(page)).toBeVisible();
      });
    });

    test('commits loom has not pushed say so, and Push now pushes mid-turn with no dialog', async ({ page, request, testUser, testProject }) => {
      test.setTimeout(90_000);
      await withAgent(request, testUser, testProject, async ({ path, sessionId }) => {
        // The turn is left open: the session is Prompting, which Push now does not wait for.
        await armSession(request, sessionId, { head: EARLIER_HEAD, at: minutesAgo(5) });
        await page.goto(path);
        const panel = panelOf(page);
        await expect(panel.getByRole('status').filter({ hasText: BEHIND })).toContainText(`Last pushed ${SHORT_EARLIER_HEAD}`, { timeout: 15000 });

        // Once Push now is enabled the panel has drawn its controls, so the Push button's absence means something.
        await expect(pushNowOf(page)).toBeEnabled();
        await expect(pushButtonOf(page)).toHaveCount(0);
        const pushed = page.waitForResponse((r) => isPushPost(r.request()));
        await pushNowOf(page).click();
        await expect(page.getByRole('dialog')).toHaveCount(0);
        expect((await pushed).status()).toBe(200);
        expect(await stubPushCalls(request, sessionId)).toBe(1);

        // The next session read carries loom's new push state; the success itself is quiet.
        await expect(panel.getByRole('status').filter({ hasText: `Pushed ${SHORT_HEAD}` })).toBeVisible({ timeout: 20000 });
        await expect(panel.getByText(BEHIND)).toHaveCount(0);
        await expect(pushNowOf(page)).toHaveCount(0);
        await expect(page.getByRole('status').filter({ hasText: 'to origin.' })).toHaveCount(0);
      });
    });

    test("a failed Push now shows its alert, which is gone once the status line reads pushed", async ({ page, request, testUser, testProject }) => {
      test.setTimeout(90_000);
      await withAgent(request, testUser, testProject, async ({ path, sessionId }) => {
        const refusal = 'push x: the remote refused the branch';
        await armSession(request, sessionId, { head: EARLIER_HEAD, at: minutesAgo(5) });
        await setStubPush(request, sessionId, { refuse: refusal, state: { head: EARLIER_HEAD, at: minutesAgo(5) } });
        await page.goto(path);
        const panel = panelOf(page);
        await expect(panel.getByRole('status').filter({ hasText: BEHIND })).toBeVisible({ timeout: 15000 });

        const pushed = page.waitForResponse((r) => isPushPost(r.request()));
        await pushNowOf(page).click();
        expect((await pushed).ok()).toBe(false);
        // Loom's push state records the refusal too, so its words may show twice.
        const failure = page.getByRole('alert').filter({ hasText: refusal });
        await expect(failure.first()).toBeVisible({ timeout: 15000 });

        // Loom then pushes the branch by itself.
        await setStubPush(request, sessionId, { state: { head: STUB_HEAD, at: new Date().toISOString() } });
        await expect(panel.getByRole('status').filter({ hasText: `Pushed ${SHORT_HEAD}` })).toBeVisible({ timeout: 20000 });
        await expect(failure).toHaveCount(0);
      });
    });

    test("a failed push shows loom's words, with Push now", async ({ page, request, testUser, testProject }) => {
      test.setTimeout(90_000);
      await withAgent(request, testUser, testProject, async ({ path, sessionId }) => {
        await armSession(request, sessionId, {
          head: EARLIER_HEAD,
          at: minutesAgo(30),
          error: 'rejected: non-fast-forward',
          error_at: minutesAgo(1),
        });
        await page.goto(path);
        await expect(panelOf(page).getByRole('alert').filter({ hasText: 'Push failed: rejected: non-fast-forward' })).toBeVisible({ timeout: 15000 });
        await expect(pushNowOf(page)).toBeEnabled();
      });
    });

    test('a workspace with automatic push off says so, with Push now', async ({ page, request, testUser, testProject }) => {
      test.setTimeout(90_000);
      await withAgent(request, testUser, testProject, async ({ path, sessionId }) => {
        await armSession(request, sessionId, { auto: false });
        await page.goto(path);
        await expect(panelOf(page).getByRole('status').filter({ hasText: 'Automatic push is off for this workspace.' })).toBeVisible({ timeout: 15000 });
        await expect(pushNowOf(page)).toBeEnabled();
      });
    });

    test('a viewer sees the push status, with no Push now and no Land', async ({ page, browser, request, testUser, testProject }) => {
      test.setTimeout(90_000);
      await withAgent(request, testUser, testProject, async ({ path, sessionId }) => {
        await armSession(request, sessionId, { head: EARLIER_HEAD, at: minutesAgo(5) });
        const viewer = await createLoggedInUser(request, getAdminToken(), `e2e-viewer-${randomUUID().slice(0, 8)}@test.local`, 'E2E Viewer');
        try {
          await api.addMember(request, testUser.token, testProject.key, viewer.id, 'viewer');
          const context = await browser.newContext({
            viewport: { width: 1440, height: 900 },
            storageState: { cookies: [], origins: [{ origin: BASE_URL, localStorage: [{ name: 'weaver_token', value: viewer.token }] }] },
          });
          try {
            const viewerPage = await context.newPage();
            // Push now and Land wait for the members, so their absence holds only once they have been read.
            const membersRead = viewerPage.waitForResponse((r) => r.request().method() === 'GET' && new URL(r.url()).pathname.endsWith(`/projects/${testProject.key}/members`));
            await viewerPage.goto(path);
            await membersRead;
            await expect(panelOf(viewerPage).getByRole('status').filter({ hasText: BEHIND })).toBeVisible({ timeout: 20000 });
            await expect(pushNowOf(viewerPage)).toHaveCount(0);
            await expect(landButtonOf(viewerPage)).toHaveCount(0);
          } finally {
            await context.close();
          }
        } finally {
          await api.deactivateUser(request, getAdminToken(), viewer.id).catch(() => {});
        }
        // Control: the owner's page of the same agent does offer both.
        await page.goto(path);
        await expect(pushNowOf(page)).toBeVisible({ timeout: 15000 });
        await expect(landButtonOf(page)).toBeVisible();
      });
    });
  });
});
