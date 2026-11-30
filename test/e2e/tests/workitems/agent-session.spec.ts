import { randomUUID } from 'crypto';
import type { APIRequestContext } from '@playwright/test';
import { test, expect, getAdminToken, type TestProject, type TestUser } from '../../lib/fixtures';
import * as api from '../../lib/api';
import { LOOM_WORKSPACE, createLoggedInUser, ensureLoomAgent, stubSessions } from '../../lib/loom';

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';

/** A repository mapped to the stub's workspace, assigned to the project, the bot a member, and an item linked to it. */
async function setUp(request: APIRequestContext, testUser: TestUser, testProject: TestProject) {
  const adminToken = getAdminToken();
  const botId = await ensureLoomAgent(request, adminToken);
  await api.addMember(request, testUser.token, testProject.key, botId, 'member');
  const suffix = randomUUID().slice(0, 8);
  const repo = await api.createNamespaceRepository(request, adminToken, 'default', {
    url: `https://git.example.test/e2e/agent-${suffix}`,
    name: `agent-repo-${suffix}`,
  });
  await api.updateNamespaceRepository(request, adminToken, 'default', repo.id, { loom_workspace: LOOM_WORKSPACE });
  await api.assignProjectRepository(request, testUser.token, testProject.key, repo.id);
  const item = await api.createWorkItem(request, testUser.token, testProject.key, {
    title: 'Fix login redirect', type: 'task', repository_ids: [repo.id],
  });
  return { repo, item, displayId: `${testProject.key}-${item.item_number}` };
}

test.describe('Agent sessions', () => {
  test('start an agent, answer its question, reply, and the agent can use its key', async ({ page, request, testUser, testProject }) => {
    const { repo, item, displayId } = await setUp(request, testUser, testProject);
    try {
      await page.goto(`/d/projects/${testProject.key}/items/${item.item_number}`);

      // Start from the header.
      await page.getByRole('button', { name: 'Start agent', exact: true }).first().click();
      const dialog = page.getByRole('dialog');
      await expect(dialog.getByRole('heading', { name: `Start an agent on ${displayId}`, exact: true })).toBeVisible();
      await expect(dialog.getByRole('combobox', { name: 'Repository', exact: true })).toHaveValue(repo.id);
      await dialog.getByLabel('Extra instructions (optional)', { exact: true }).fill('Start with the API side only.');
      await dialog.getByRole('button', { name: 'Start agent', exact: true }).click();
      await expect(dialog).not.toBeVisible({ timeout: 15000 });

      // The Agent tab opens on the waiting session: the first turn and the question.
      await expect(page.getByText('I read the item and have a question before I start.')).toBeVisible({ timeout: 15000 });
      const needsYou = page.getByRole('region', { name: 'Needs you', exact: true });
      await expect(needsYou.getByText('Which approach should I take?')).toBeVisible();

      // What Weaver sent loom.
      const sent = (await stubSessions(request)).find((s) => s.created.title.startsWith(`[${displayId}]`));
      expect(sent).toBeTruthy();
      expect(sent!.created.workspace).toBe(LOOM_WORKSPACE);
      expect(sent!.created.prompt).toContain(`Prefix every commit message with [${displayId}].`);
      expect(sent!.created.prompt).toContain('Start with the API side only.');
      const env = sent!.created.mcp_servers?.weaver?.env ?? {};
      expect(env.WEAVER_URL).toBe('http://api:8080');
      expect(env.WEAVER_NAMESPACE).toBe('default');
      expect(env.WEAVER_API_KEY).toMatch(/^wvk_/);

      // The minted key reads the item as the bot.
      const asBot = await request.get(`${BASE_URL}/api/v1/default/projects/${testProject.key}/items/${item.item_number}`, {
        headers: { Authorization: `Bearer ${env.WEAVER_API_KEY}` },
      });
      expect(asBot.status()).toBe(200);

      // Answer the question.
      await needsYou.getByRole('radio', { name: 'Small fix' }).check();
      await needsYou.getByRole('button', { name: 'Answer', exact: true }).click();
      await expect(page.getByText('Got it: Small fix. Working on it now.')).toBeVisible({ timeout: 15000 });
      await expect(needsYou).not.toBeVisible();

      // Reply.
      await page.getByLabel('Reply', { exact: true }).fill('Please add a regression test.');
      await page.getByRole('button', { name: 'Send', exact: true }).click();
      await expect(page.getByText('Noted: Please add a regression test.')).toBeVisible({ timeout: 15000 });

      const after = (await stubSessions(request)).find((s) => s.id === sent!.id)!;
      expect(after.answers).toEqual([
        { ask: 'ask-1', body: { answers: { 'Which approach should I take?': { labels: ['Small fix'] } } } },
      ]);
      expect(after.replies).toEqual(['Please add a regression test.']);

      // A second start is refused while this one is active: the header shows the badge instead.
      await expect(page.getByRole('button', { name: 'Start agent', exact: true })).toHaveCount(0);
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });

  test('a viewer sees no Start button', async ({ browser, request, testUser, testProject }) => {
    const { repo, item } = await setUp(request, testUser, testProject);
    const viewer = await createLoggedInUser(request, getAdminToken(), `e2e-viewer-${randomUUID().slice(0, 8)}@test.local`, 'E2E Viewer');
    await api.addMember(request, testUser.token, testProject.key, viewer.id, 'viewer');
    const context = await browser.newContext({
      storageState: { cookies: [], origins: [{ origin: BASE_URL, localStorage: [{ name: 'weaver_token', value: viewer.token }] }] },
    });
    try {
      const page = await context.newPage();
      await page.goto(`/d/projects/${testProject.key}/items/${item.item_number}`);
      await page.getByRole('button', { name: 'Agent', exact: true }).click();
      await expect(page.getByText('No agent has worked on this item yet.')).toBeVisible({ timeout: 10000 });
      await expect(page.getByRole('button', { name: 'Start agent', exact: true })).toHaveCount(0);
    } finally {
      await context.close();
      await api.deactivateUser(request, getAdminToken(), viewer.id).catch(() => {});
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });
});
