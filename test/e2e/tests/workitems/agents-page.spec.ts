import { randomUUID } from 'crypto';
import type { APIRequestContext } from '@playwright/test';
import { test, expect, getAdminToken, type TestProject, type TestUser } from '../../lib/fixtures';
import * as api from '../../lib/api';
import { LOOM_WORKSPACE, createLoggedInUser, ensureLoomAgent, startAgentAndWait } from '../../lib/loom';

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';

/** A repository mapped to the stub's workspace, assigned to the project, the bot a member, and an item linked to it. */
async function setUp(request: APIRequestContext, testUser: TestUser, testProject: TestProject) {
  const adminToken = getAdminToken();
  const botId = await ensureLoomAgent(request, adminToken);
  await api.addMember(request, testUser.token, testProject.key, botId, 'member');
  const suffix = randomUUID().slice(0, 8);
  const repo = await api.createNamespaceRepository(request, adminToken, 'default', {
    url: `https://git.example.test/e2e/agents-page-${suffix}`,
    name: `agents-page-${suffix}`,
  });
  await api.updateNamespaceRepository(request, adminToken, 'default', repo.id, { loom_workspace: LOOM_WORKSPACE });
  await api.assignProjectRepository(request, testUser.token, testProject.key, repo.id);
  const item = await api.createWorkItem(request, testUser.token, testProject.key, {
    title: 'Fix login redirect', type: 'task', repository_ids: [repo.id], assignee_id: testUser.id,
  });
  return { repo, item };
}

test.describe('Agents page', () => {
  test('lists running sessions, opens the workspace on one from a row, and drops ended ones', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(150000);
    const { repo, item } = await setUp(request, testUser, testProject);
    const displayId = `${testProject.key}-${item.item_number}`;
    try {
      // Reachable from the project's sidebar, between Repositories and Queues.
      await page.goto(`/d/projects/${testProject.key}`);
      const nav = page.locator(`a[href$="/projects/${testProject.key}/agents"]`).filter({ visible: true }).first();
      await nav.click();
      await expect(page).toHaveURL(new RegExp(`/projects/${testProject.key}/agents$`));
      await expect(page.getByRole('heading', { name: 'Agents', exact: true })).toBeVisible();
      await expect(page.getByText('No agents are running in this project.')).toBeVisible({ timeout: 10000 });

      // Start a session behind the page's back, and let Weaver read loom's state.
      const sessionUrl = `${BASE_URL}/api/v1/default/projects/${testProject.key}/items/${item.item_number}/agent-session`;
      const headers = { Authorization: `Bearer ${testUser.token}` };
      const started = await request.post(sessionUrl, { headers, data: {} });
      expect(started.status()).toBe(201);
      await expect.poll(async () => {
        const res = await request.get(sessionUrl, { headers });
        return (await res.json()).data.session.session_group;
      }, { timeout: 15000 }).toBe('needs_you');

      // The page picks it up on its own poll, without a reload.
      const rows = page.getByTestId('agent-row');
      await expect(rows).toHaveCount(1, { timeout: 45000 });
      const row = rows.first();
      await expect(row).toContainText(displayId);
      await expect(row).toContainText('Fix login redirect');
      await expect(row).toContainText(repo.name);
      await expect(row).toContainText('Needs you', { timeout: 45000 });

      // At 1280 px with the namespace sidebar open the Open item link leaves the title its room: a short title may lose
      // its last letters to an ellipsis, but is never squeezed to a few characters (docs/claude/datatable-column-widths.md).
      const title = row.getByText('Fix login redirect', { exact: true });
      await expect(title).toBeVisible();
      expect(await title.evaluate((el) => el.clientWidth)).toBeGreaterThanOrEqual(90);
      await expect(row.getByTestId('agent-row-open-item')).toBeInViewport();

      // The row's main link opens the workspace on the item's agent; its Open item link leads to the item's page, no query.
      const main = row.locator('a:not([data-testid="agent-row-open-item"])');
      await expect(main).toHaveCount(1);
      await expect(main).toHaveAttribute('href', new RegExp(`/user/agents/d/${displayId}$`));
      await main.click();
      await expect(page).toHaveURL(new RegExp(`/user/agents/d/${displayId}$`));
      await expect(page.getByRole('heading', { level: 2, name: 'Fix login redirect', exact: true })).toBeVisible({ timeout: 15000 });
      await expect(page.getByText('I read the item and have a question before I start.')).toBeVisible({ timeout: 15000 });
      await page.goBack();
      await expect(rows).toHaveCount(1);
      const openItem = row.getByTestId('agent-row-open-item');
      await expect(openItem).toHaveAccessibleName(`Open ${displayId}`);
      await expect(openItem).toHaveAttribute('href', new RegExp(`/projects/${testProject.key}/items/${item.item_number}$`));
      await openItem.click();
      await expect(page).toHaveURL(new RegExp(`/projects/${testProject.key}/items/${item.item_number}$`));
      await expect(page.getByRole('heading', { level: 1, name: 'Fix login redirect' })).toBeVisible({ timeout: 15000 });

      // A deleted repository (soft-deleted) shows as a dash, and the session stays listed.
      await page.goBack();
      await expect(rows).toHaveCount(1);
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
      await expect(row).not.toContainText(repo.name, { timeout: 45000 });
      await expect(row.getByRole('cell').nth(1)).toHaveText('—');

      // Deleting the item ends its session; the page drops it, again without a reload.
      await api.deleteWorkItem(request, testUser.token, testProject.key, item.item_number);
      await expect(rows).toHaveCount(0, { timeout: 45000 });
      await expect(page.getByText('No agents are running in this project.')).toBeVisible();
    } finally {
      // Usually deleted above already.
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id).catch(() => {});
    }
  });

  test("a row for another user's agent opens the workspace on it", async ({ browser, request, testUser, testProject }) => {
    test.setTimeout(90000);
    const { repo, item } = await setUp(request, testUser, testProject);
    const displayId = `${testProject.key}-${item.item_number}`;
    const email = `e2e-agents-viewer-${randomUUID().slice(0, 8)}@test.local`;
    const member = await createLoggedInUser(request, getAdminToken(), email, 'E2E Agents Member');
    try {
      await api.addMember(request, testUser.token, testProject.key, member.id, 'member');
      await startAgentAndWait(request, testUser, testProject.key, item.item_number);
      const context = await browser.newContext({
        storageState: { cookies: [], origins: [{ origin: BASE_URL, localStorage: [{ name: 'weaver_token', value: member.token }] }] },
      });
      try {
        // The member has no agent of their own: the table lists the testUser's, and the row's link shows it.
        const memberPage = await context.newPage();
        await memberPage.goto(`/d/projects/${testProject.key}/agents`);
        const row = memberPage.getByTestId('agent-row');
        await expect(row).toHaveCount(1, { timeout: 15000 });
        await row.locator('a:not([data-testid="agent-row-open-item"])').click();
        await expect(memberPage).toHaveURL(new RegExp(`/user/agents/d/${displayId}$`));
        await expect(memberPage.getByText('I read the item and have a question before I start.')).toBeVisible({ timeout: 15000 });
        await expect(memberPage.getByText('No agent has worked on this item yet.')).toHaveCount(0);
      } finally {
        await context.close();
      }
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id).catch(() => {});
      await api.deactivateUser(request, getAdminToken(), member.id).catch(() => {});
    }
  });

  test('a user without the assistant makes no chat-list request', async ({ page, testProject }) => {
    const asked: string[] = [];
    page.on('request', (r) => { if (new URL(r.url()).pathname === '/api/v1/assistant/conversations') asked.push(r.url()); });
    const listed = page.waitForResponse((r) => new URL(r.url()).pathname.endsWith('/agent-sessions/active'));
    await page.goto(`/d/projects/${testProject.key}/agents`);
    await listed;
    await expect(page.getByText('No agents are running in this project.')).toBeVisible();
    await page.waitForTimeout(2000);
    expect(asked).toEqual([]);
    await expect(page.getByTestId('agent-chat-row')).toHaveCount(0);
  });

  test('without agents or the assistant the sidebar has no Agent workspace entry', async ({ page, testProject }) => {
    // The API runs with loom on; the page learns of it from the public settings, rewritten here as off.
    await page.route('**/api/v1/settings/public', async (route) => {
      const response = await route.fetch();
      const body = await response.json();
      await route.fulfill({ response, json: { ...body, data: { ...body.data, loom_enabled: false } } });
    });
    const settingsRead = page.waitForResponse((r) => new URL(r.url()).pathname.endsWith('/api/v1/settings/public'));
    await page.goto(`/d/projects/${testProject.key}/items`);
    await settingsRead;

    const sidebar = page.getByTestId('app-sidebar');
    await expect(sidebar.getByRole('link', { name: 'Feed', exact: true })).toBeVisible();
    await expect(sidebar.getByRole('link', { name: /Agent workspace/ })).toHaveCount(0);
    await expect(sidebar.locator('a[href="/user/agents"]')).toHaveCount(0);
  });
});
