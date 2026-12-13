import type { APIRequestContext, Page } from '@playwright/test';
import { randomUUID } from 'crypto';
import { test, expect, getAdminToken, type TestProject, type TestUser } from '../../lib/fixtures';
import * as api from '../../lib/api';
import {
  STUB_HEAD,
  createLoggedInUser,
  loomSessionId,
  sendAgentReply,
  setStubDiff,
  setStubPush,
  setUpAgentItem,
  startAgentAndWait,
  stubPushCalls,
} from '../../lib/loom';

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';
const WAITS = "Push waits for the agent's turn to end.";

const panelOf = (page: Page) => page.getByRole('region', { name: 'Agent panel', exact: true });
const pushButtonOf = (page: Page) => panelOf(page).getByRole('button', { name: 'Push', exact: true });
const landButtonOf = (page: Page) => panelOf(page).getByRole('button', { name: 'Land', exact: true });
// While the dialog is open there are two buttons named Push: the confirm one is inside it.
const confirmPushOf = (page: Page) => page.getByRole('dialog').getByRole('button', { name: 'Push', exact: true });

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
    await withAgent(request, testUser, testProject, async ({ path, sessionId }) => {
      await setStubDiff(request, sessionId, { head: STUB_HEAD, files: [oneFile()] });
      await setStubPush(request, sessionId, {
        notices: [{ text: 'remote: Create a pull request\n  https://example.test/pr', error: false, at: new Date().toISOString() }],
      });
      await page.goto(path);
      await expect(panelOf(page).getByText('1 file')).toBeVisible({ timeout: 15000 });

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
    await withAgent(request, testUser, testProject, async ({ path, sessionId }) => {
      await setStubDiff(request, sessionId, { head: STUB_HEAD, files: [oneFile()] });
      await setStubPush(request, sessionId, { refuse: refusal });
      await page.goto(path);
      await expect(panelOf(page).getByText('1 file')).toBeVisible({ timeout: 15000 });

      await pushButtonOf(page).click();
      await confirmPushOf(page).click();

      await expect(page.getByRole('alert').filter({ hasText: refusal })).toContainText(`Loom refused the request: ${refusal}`, { timeout: 15000 });
      await expect(page.getByRole('dialog')).toHaveCount(0);
      expect(await stubPushCalls(request, sessionId)).toBe(1);
    });
  });

  test('a push loom never confirms says it may still be running', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(90_000);
    await withAgent(request, testUser, testProject, async ({ path, sessionId }) => {
      await setStubDiff(request, sessionId, { head: STUB_HEAD, files: [oneFile()] });
      await setStubPush(request, sessionId, { status: 503 });
      await page.goto(path);
      await expect(panelOf(page).getByText('1 file')).toBeVisible({ timeout: 15000 });

      await pushButtonOf(page).click();
      await confirmPushOf(page).click();

      await expect(page.getByRole('alert')).toContainText("Loom didn't confirm the push. It may still be running: try again in a minute.", { timeout: 15000 });
      await expect(page.getByRole('dialog')).toHaveCount(0);
    });
  });

  test("Push waits while the agent works, and is offered again when its turn ends", async ({ page, request, testUser, testProject }) => {
    test.setTimeout(90_000);
    await withAgent(request, testUser, testProject, async ({ path, sessionId, itemNumber }) => {
      await setStubDiff(request, sessionId, { head: STUB_HEAD, files: [oneFile()] });
      await page.goto(path);
      await expect(panelOf(page).getByText('1 file')).toBeVisible({ timeout: 15000 });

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
      await expect(landButtonOf(page)).toBeEnabled();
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
    await withAgent(request, testUser, testProject, async ({ path, sessionId }) => {
      await setStubDiff(request, sessionId, { head: STUB_HEAD, files: [oneFile()] });
      await setStubPush(request, sessionId, { delay_ms: 5000 });
      await page.goto(path);
      const panel = panelOf(page);
      await expect(panel.getByText('1 file')).toBeVisible({ timeout: 15000 });

      await pushButtonOf(page).click();
      await confirmPushOf(page).click();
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
});
