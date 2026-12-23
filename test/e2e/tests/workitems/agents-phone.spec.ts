import type { Locator, Page } from '@playwright/test';
import { test, expect, getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';
import {
  STUB_HEAD,
  driveAgent,
  loomSessionId,
  setStubDiff,
  setStubMockup,
  setStubWhereabouts,
  setUpAgentItem,
  startAgentAndWait,
} from '../../lib/loom';

// The Agents pages, the agent workspace and the Start agent dialog on a phone: titles, questions and controls that a
// row too full, a table too wide or a window too short pushes off the screen (ADEVT-1808).

const LONG_TITLE = 'Move the session store out of the web process so that deploys stop signing people out';
const FIRST_TURN = 'I read the item and have a question before I start.';
const QUESTION = 'Which approach should I take?';

/** How far the window can pan sideways. */
const sidewaysRange = (page: Page) =>
  page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
const box = async (target: Locator) => (await target.boundingBox())!;
/** Whether an element's text is wider than the element, so that its end is cut. */
const isCut = (target: Locator) => target.evaluate((el) => el.scrollWidth > el.clientWidth);

test.describe('Agents on a phone', () => {
  test.use({ viewport: { width: 390, height: 844 } });

  test('the project page shows whole titles and the status, and its buttons leave the heading alone', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(90_000);
    const { repo, item, displayId } = await setUpAgentItem(request, testUser, testProject);
    try {
      await api.updateWorkItem(request, testUser.token, testProject.key, item.item_number, { title: LONG_TITLE });
      const second = await api.createWorkItem(request, testUser.token, testProject.key, {
        title: 'Second agent item', type: 'task', repository_ids: [repo.id], assignee_id: testUser.id,
      });
      // Two finished agents, which is what brings "Close finished agents" into the header.
      for (const number of [item.item_number, second.item_number]) {
        await startAgentAndWait(request, testUser, testProject.key, number);
        await driveAgent(request, testUser, testProject.key, number, 'finished');
      }

      await page.goto(`/d/projects/${testProject.key}/agents`);
      await expect(page.getByTestId('agent-row')).toHaveCount(2, { timeout: 15000 });
      const row = page.getByTestId('agent-row').filter({ hasText: displayId });
      const title = row.getByText(LONG_TITLE, { exact: true });
      await expect(title).toBeInViewport({ ratio: 1 });
      expect(await isCut(title)).toBe(false);
      await expect(row.getByTestId('agent-status-badge')).toBeInViewport({ ratio: 1 });

      const closeFinished = page.getByRole('button', { name: 'Close finished agents', exact: true });
      await expect(closeFinished).toBeInViewport({ ratio: 1 });
      const description = await box(page.getByText("Agents working on this project's items right now.", { exact: true }));
      expect((await box(closeFinished)).y).toBeGreaterThanOrEqual(description.y + description.height);
      // A line or two, not a column one word wide.
      expect(description.width).toBeGreaterThan(200);
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });

  test("an agent's page keeps the item's title and every header button on the screen", async ({ page, request, testUser, testProject }) => {
    test.setTimeout(60_000);
    const { repo, item, displayId } = await setUpAgentItem(request, testUser, testProject);
    try {
      await api.updateWorkItem(request, testUser.token, testProject.key, item.item_number, { title: LONG_TITLE });
      await startAgentAndWait(request, testUser, testProject.key, item.item_number);
      const sessionId = await loomSessionId(request, testUser, testProject.key, item.item_number);
      // The fullest header: a mockup, line counts and a head commit.
      await setStubMockup(request, sessionId, { screen: 'layout.html', html: '<h2>Which layout works better?</h2>' });
      await setStubDiff(request, sessionId, {
        files: [{ path: 'web/src/x.tsx', old_path: '', status: 'M', binary: false, added: 1212, removed: 348, omitted: 'lines', hunks: null }],
      });
      await setStubWhereabouts(request, sessionId, { head: STUB_HEAD, ahead: 2 });

      await page.goto(`/user/agents/d/${displayId}`);
      const title = page.getByRole('heading', { level: 2, name: LONG_TITLE, exact: true });
      const mockup = page.getByRole('button', { name: /^Mockup\b/ });
      const changes = page.getByRole('button', { name: /^Changes/ });
      const openItem = page.getByRole('link', { name: 'Open item', exact: true });
      await expect(mockup).toBeVisible({ timeout: 15000 });
      for (const control of [mockup, changes, openItem]) await expect(control).toBeInViewport({ ratio: 1 });
      expect((await box(title)).width).toBeGreaterThan(100);
      expect(await sidewaysRange(page)).toBeLessThanOrEqual(0);

      // Tall enough for a finger.
      const back = page.getByRole('link', { name: 'Back to your agents', exact: true });
      const description = page.getByRole('button', { name: 'Description', exact: true });
      for (const link of [back, openItem, description]) expect((await box(link)).height).toBeGreaterThanOrEqual(24);

      // The full commit is drawn only while it shows, so it never widens the page.
      const head = page.getByTestId('agent-head');
      await expect(head).toContainText(STUB_HEAD.slice(0, 7), { timeout: 15000 });
      await expect(page.getByText(STUB_HEAD, { exact: true })).toHaveCount(0);
      await head.hover();
      await expect(page.getByRole('tooltip')).toHaveText(STUB_HEAD);
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });

  test('with the browser\'s bars open, the list marks no agent until one is open, and its question shows', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(60_000);
    await page.setViewportSize({ width: 390, height: 664 });
    const { repo, item, displayId } = await setUpAgentItem(request, testUser, testProject);
    try {
      await startAgentAndWait(request, testUser, testProject.key, item.item_number);
      await page.goto('/user/agents');
      const row = page.getByTestId('agent-workspace-row').filter({ hasText: displayId });
      await expect(row).toBeVisible({ timeout: 15000 });
      await expect(row).not.toHaveAttribute('aria-current');

      await row.click();
      await expect(page.getByText(QUESTION)).toBeInViewport({ timeout: 15000 });
      // The end of the conversation and the reply box are still there around it.
      await expect(page.getByText(FIRST_TURN, { exact: true })).toBeInViewport();
      await expect(page.getByRole('textbox', { name: 'Reply', exact: true })).toBeInViewport({ ratio: 1 });

      await page.getByRole('link', { name: 'Back to your agents', exact: true }).click();
      await expect(row).toBeVisible();
      await expect(row).not.toHaveAttribute('aria-current');
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });

  test('the Start agent dialog fits, and it and its X have names', async ({ page, request, testUser, testProject }) => {
    const { repo, item, displayId } = await setUpAgentItem(request, testUser, testProject);
    try {
      const variable = 'ARTIFACT_REGISTRY_CREDENTIALS_PRODUCTION';
      await api.createAgentEnvVar(request, getAdminToken(), `/namespaces/default/repositories/${repo.id}/agent-env`, {
        name: variable, value: 'x', secret: true,
      });
      await page.goto(`/d/projects/${testProject.key}/items/${item.item_number}`);
      await page.getByRole('button', { name: 'Start agent', exact: true }).filter({ visible: true }).first().click();

      const dialog = page.getByRole('dialog', { name: `Start an agent on ${displayId}`, exact: true });
      await expect(dialog).toBeVisible();
      const name = dialog.getByText(variable, { exact: true });
      await expect(name).toBeVisible({ timeout: 15000 });
      expect(await isCut(name)).toBe(false);
      expect(await isCut(dialog)).toBe(false);
      expect(await isCut(dialog.getByRole('heading', { level: 2 }))).toBe(false);
      // One above the other: side by side, neither has room for its value.
      const model = await box(dialog.getByLabel('Model', { exact: true }));
      expect((await box(dialog.getByLabel('Effort', { exact: true }))).y).toBeGreaterThanOrEqual(model.y + model.height);

      await dialog.getByRole('button', { name: 'Close', exact: true }).click();
      await expect(page.getByRole('dialog')).toHaveCount(0);
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });
});

test('an agent page for an item that does not exist says so in the reader\'s language', async ({ page, request, testUser, testProject }) => {
  test.setTimeout(60_000);
  const { repo, item } = await setUpAgentItem(request, testUser, testProject);
  try {
    await startAgentAndWait(request, testUser, testProject.key, item.item_number);
    await page.goto(`/user/agents/d/${testProject.key}-99999`);
    await expect(page.getByText('Work item not found.', { exact: true })).toBeVisible({ timeout: 15000 });
    await page.addInitScript(() => localStorage.setItem('weaver_language', 'de'));
    await page.reload();
    await expect(page.getByText('Element nicht gefunden.', { exact: true })).toBeVisible({ timeout: 15000 });
  } finally {
    await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
  }
});

test('the Agents table keeps a translated start time on one line', async ({ page, request, testUser, testProject }) => {
  test.setTimeout(60_000);
  const { repo, item } = await setUpAgentItem(request, testUser, testProject);
  try {
    await api.updateWorkItem(request, testUser.token, testProject.key, item.item_number, { title: LONG_TITLE });
    await startAgentAndWait(request, testUser, testProject.key, item.item_number);
    const threeWeeksAgo = new Date(Date.now() - 23 * 24 * 3600 * 1000).toISOString();
    await page.route('**/agent-sessions/active', async (route) => {
      const response = await route.fetch();
      const body = await response.json();
      for (const session of body.data) session.created_at = threeWeeksAgo;
      await route.fulfill({ response, json: body });
    });
    await page.addInitScript(() => localStorage.setItem('weaver_language', 'de'));
    await page.setViewportSize({ width: 1280, height: 800 });
    await page.goto(`/d/projects/${testProject.key}/agents`);
    const started = page.getByTestId('agent-row').getByText(/^vor 3 Wochen/);
    await expect(started).toBeVisible({ timeout: 15000 });
    const lines = await started.evaluate((el) => {
      const range = document.createRange();
      range.selectNode(el.firstChild!);
      return range.getClientRects().length;
    });
    expect(lines).toBe(1);
    // The table still fits its box, so nothing scrolls sideways.
    const table = page.getByRole('table');
    expect(await table.evaluate((el) => el.scrollWidth - el.parentElement!.clientWidth)).toBeLessThanOrEqual(1);
  } finally {
    await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
  }
});

test.describe('The Feed on a narrow touch screen', () => {
  // Headless Chromium keeps 15 px for a scrollbar, which leaves the page a 320 px phone's width.
  test.use({ viewport: { width: 335, height: 700 }, hasTouch: true });

  test('a waiting time\'s hover date does not widen the page', async ({ page, request, testUser, testProject }) => {
    const { repo, item } = await setUpAgentItem(request, testUser, testProject);
    try {
      await startAgentAndWait(request, testUser, testProject.key, item.item_number);
      await page.goto('/user/feed');
      await expect(page.getByTestId('needs-you-entry').getByText(/^Waiting/)).toBeVisible({ timeout: 15000 });
      expect(await page.evaluate(() => matchMedia('(hover: none) and (pointer: coarse)').matches)).toBe(true);
      expect(await sidewaysRange(page)).toBeLessThanOrEqual(0);
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });
});
