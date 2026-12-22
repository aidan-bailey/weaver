import { randomUUID } from 'crypto';
import type { APIRequestContext, Page } from '@playwright/test';
import { test, expect, getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';

// Agent users (ADEVT-1608): a session agent's user is added to a project and shows marked as an agent, can't be
// assigned or picked, and the project holds the four "Agents need a person to" switches. The test user owns the
// project; only making the agent and reading the Users list take an admin. A session agent is global (the Start
// dialog offers it to everyone as "Run as"), so playwright.config.ts runs the spec alone, after the agent chain.
const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';
const WALLS = ['Merge', 'Push', 'Finish or cancel', 'Delete'];

/** The keys of the agents the running test made, for afterEach to delete. */
const madeAgents: string[] = [];

/** Makes a session agent and finds its user, as `searcher` sees it. */
async function createSessionAgent(request: APIRequestContext, searcherToken: string) {
  const suffix = randomUUID().slice(0, 8);
  const key = `e2e-agent-user-${suffix}`;
  const name = `E2E Walls Agent ${suffix}`;
  await api.createAssistantAgent(request, getAdminToken(), {
    key,
    name,
    description: 'A session agent that joins a project',
    icon: 'wrench',
    instructions: 'Implement the item.',
    tool_set: 'agent',
    place: 'session',
  });
  madeAgents.push(key);
  const [user] = await api.searchUsers(request, searcherToken, name);
  expect(user).toMatchObject({ display_name: name, kind: 'agent' });
  return { name, userId: user.id };
}

const wallsSection = (page: Page) => page.getByRole('region', { name: 'Agents need a person to', exact: true });
const wallSwitch = (page: Page, name: string) => wallsSection(page).getByRole('switch', { name, exact: true });

/** Flips one switch on the settings page and returns the project's switches as the API answered the save. */
async function flipWall(page: Page, projectKey: string, name: string) {
  const patched = page.waitForResponse(
    (r) => r.request().method() === 'PATCH' && new URL(r.url()).pathname === `/api/v1/default/projects/${projectKey}`,
  );
  await wallSwitch(page, name).click();
  const response = await patched;
  expect(response.ok()).toBe(true);
  return (await response.json()).data.agent_walls;
}

test.describe('Agent users', () => {
  test.afterEach(async ({ request, testUser, testProject }) => {
    // An agent left behind shows in every Start dialog, so a delete that fails fails the test.
    for (const key of madeAgents.splice(0)) await api.deleteAssistantAgent(request, getAdminToken(), key);
    await api.deleteProject(request, testUser.token, testProject.key).catch(() => {});
  });

  test("an admin's session agent can be added to a project and shows marked", async ({ page, browser, request, testUser, testProject }) => {
    test.slow(); // two signed-in browsers, a person's and then an admin's
    const agent = await createSessionAgent(request, testUser.token);

    await page.goto(`/d/projects/${testProject.key}/settings?tab=users`);
    // The form opens on Member. With Viewer chosen, the agent must still be added as a member.
    await page.getByRole('button', { name: 'Member', exact: true }).click();
    await page.getByRole('button', { name: /^Viewer/ }).click();

    await page.getByPlaceholder('Search people and agents…', { exact: true }).fill(agent.name);
    const result = page.getByRole('button', { name: new RegExp(agent.name) });
    await expect(result.getByTestId('agent-tag')).toHaveText('Agent');
    // It is added, not invited: a person outside the namespace would get the invite label, and an email.
    await expect(result).not.toContainText('invite by email');
    await expect(result).not.toContainText('@');
    await result.click();

    const added = page.waitForResponse(
      (r) => r.request().method() === 'POST' && new URL(r.url()).pathname === `/api/v1/default/projects/${testProject.key}/members`,
    );
    await page.getByRole('button', { name: 'Add', exact: true }).click();
    const response = await added;
    expect(response.ok()).toBe(true);
    expect(response.request().postDataJSON()).toEqual({ user_id: agent.userId, role: 'member' });

    const rows = page.locator('[class*="divide-y"] > div');
    const agentRow = rows.filter({ hasText: agent.name });
    await expect(agentRow.getByTestId('agent-tag')).toHaveText('Agent');
    await expect(agentRow.getByText('Member', { exact: true })).toBeVisible();
    // A role select is a button that opens the role menu: the owner's row has one, the agent's role is text.
    await expect(rows.filter({ hasText: testUser.email }).getByRole('button', { name: 'Owner', exact: true })).toBeVisible();
    await expect(agentRow.getByRole('button', { name: 'Member', exact: true })).toHaveCount(0);

    const adminContext = await browser.newContext({
      storageState: { cookies: [], origins: [{ origin: BASE_URL, localStorage: [{ name: 'weaver_token', value: getAdminToken() }] }] },
    });
    try {
      const adminPage = await adminContext.newPage();
      await adminPage.goto('/admin/directory?tab=users');
      const main = adminPage.getByRole('main');
      const search = adminPage.getByPlaceholder('Search users...', { exact: true });

      // A person's row first, to show that the controls the agent's row lacks are found where they are drawn.
      await search.fill(testUser.displayName);
      await expect(main.getByText(testUser.email).locator('visible=true')).toHaveCount(1);
      await expect(main.getByRole('combobox')).toHaveCount(1);
      await expect(main.getByRole('spinbutton').first()).toBeVisible();

      await search.fill(agent.name);
      await expect(main.getByText(testUser.email)).toHaveCount(0);
      await expect(main.getByText(agent.name, { exact: true }).locator('visible=true')).toHaveCount(1);
      await expect(main.getByTestId('agent-tag').locator('visible=true')).toHaveText('Agent');
      await expect(main.getByRole('combobox')).toHaveCount(0);
      await expect(main.getByRole('spinbutton')).toHaveCount(0);
    } finally {
      await adminContext.close();
    }
  });

  test("an agent can't be assigned or picked", async ({ page, request, testUser, testProject }) => {
    const agent = await createSessionAgent(request, testUser.token);
    await api.addMember(request, testUser.token, testProject.key, agent.userId, 'member');
    const item = await api.createWorkItem(request, testUser.token, testProject.key, { title: 'Nobody yet', type: 'task' });

    await page.goto(`/d/projects/${testProject.key}/items/${item.item_number}`);
    const sidebar = page.getByRole('complementary', { name: 'Properties', exact: true });
    const assignee = sidebar.locator('div', { has: page.locator('> label', { hasText: /^Assignee$/ }) }).first();
    await assignee.getByRole('button', { name: 'Unassigned', exact: true }).click();
    // The owner in the list shows the members have loaded, and the agent is one of them.
    await expect(assignee.getByRole('button').filter({ hasText: testUser.email })).toBeVisible();
    await expect(assignee.getByRole('button').filter({ hasText: agent.name })).toHaveCount(0);
    await assignee.getByPlaceholder('Search members...', { exact: true }).fill(agent.name);
    await expect(assignee.getByText('No members found', { exact: true })).toBeVisible();

    const refused = await request.patch(`${BASE_URL}/api/v1/default/projects/${testProject.key}/items/${item.item_number}`, {
      headers: { Authorization: `Bearer ${testUser.token}` },
      data: { assignee_id: agent.userId },
    });
    expect(refused.status()).toBe(400);
    expect((await refused.json()).error.error_key).toBe('agent_not_assignable');
  });

  test('the four switches save', async ({ page, testProject }) => {
    await page.goto(`/d/projects/${testProject.key}/settings`);
    await expect(wallsSection(page).getByRole('switch')).toHaveCount(WALLS.length);
    for (const name of WALLS) await expect(wallSwitch(page, name)).toBeChecked();

    expect(await flipWall(page, testProject.key, 'Push')).toEqual({ merge: true, push: false, done: true, delete: true });
    await expect(wallSwitch(page, 'Push')).not.toBeChecked();

    await page.reload();
    for (const name of WALLS.filter((n) => n !== 'Push')) await expect(wallSwitch(page, name)).toBeChecked();
    await expect(wallSwitch(page, 'Push')).not.toBeChecked();

    expect(await flipWall(page, testProject.key, 'Push')).toEqual({ merge: true, push: true, done: true, delete: true });
    await expect(wallSwitch(page, 'Push')).toBeChecked();
  });
});
