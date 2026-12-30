import { randomUUID } from 'crypto';
import type { APIRequestContext, Browser, Page } from '@playwright/test';
import { test, expect, getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';
import { createAssistantAdmin } from '../../lib/assistant';
import { createLoggedInUser } from '../../lib/loom';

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
  return { key, name, userId: user.id, email: user.email };
}

/** A browser context of its own, signed in with `token`. */
const signedInContext = (browser: Browser, token: string) =>
  browser.newContext({
    storageState: { cookies: [], origins: [{ origin: BASE_URL, localStorage: [{ name: 'weaver_token', value: token }] }] },
  });

/** Opens the admin's Users list. Its rows have no test id, so a test searches it down to one person. */
async function openUsersList(page: Page) {
  await page.goto('/admin/directory?tab=users');
  return { main: page.getByRole('main'), search: page.getByPlaceholder('Search users...', { exact: true }) };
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
    // An agent left behind shows in every Start dialog, so a delete that fails fails the test. An agent the test
    // already deleted is not a failure.
    try {
      for (const key of madeAgents.splice(0)) await api.deleteAssistantAgent(request, getAdminToken(), key);
    } finally {
      await api.deleteProject(request, testUser.token, testProject.key);
    }
  });

  test("an admin's session agent can be added to a project and shows marked", async ({ page, browser, request, testUser, testProject }) => {
    test.slow(); // two signed-in browsers, a person's and then an admin's
    const agent = await createSessionAgent(request, testUser.token);

    await page.goto(`/d/projects/${testProject.key}/settings?tab=users`);
    // The form opens on Member. With Viewer chosen, the agent must still be added as a member.
    await page.getByRole('button', { name: 'Member', exact: true }).click();
    await page.getByRole('button', { name: /^Viewer/ }).click();

    const search = page.getByPlaceholder('Search people and agents…', { exact: true });
    await search.fill(agent.name);
    const result = page.getByRole('button', { name: new RegExp(agent.name) });
    await expect(result.getByTestId('agent-tag')).toHaveText('Agent');

    // An address the search finds nobody by is offered an email invite.
    const inviteRow = page.getByRole('button', { name: /^Invite ".+" by email$/ });
    await search.fill(`nobody-${randomUUID().slice(0, 8)}@test.local`);
    await expect(inviteRow).toBeVisible();
    // The agent's whole address finds the agent instead, which is added and never invited. It shows no address.
    const found = page.waitForResponse((r) => {
      const url = new URL(r.url());
      return url.pathname === '/api/v1/users' && url.searchParams.get('q') === agent.email;
    });
    await search.fill(agent.email);
    await found;
    await expect(result.getByTestId('agent-tag')).toHaveText('Agent');
    await expect(inviteRow).toHaveCount(0);
    await expect(result).not.toContainText('@');
    await result.click();

    const added = page.waitForResponse(
      (r) => r.request().method() === 'POST' && new URL(r.url()).pathname === `/api/v1/default/projects/${testProject.key}/members`,
    );
    await page.getByRole('button', { name: 'Add', exact: true }).click();
    const response = await added;
    expect(response.ok()).toBe(true);
    expect(response.request().postDataJSON()).toEqual({ user_id: agent.userId, role: 'member' });

    const agentRow = page.getByTestId(`member-row-${agent.userId}`);
    await expect(agentRow).toContainText(agent.name);
    await expect(agentRow.getByTestId('agent-tag')).toHaveText('Agent');
    await expect(agentRow.getByText('Member', { exact: true })).toBeVisible();
    // A role select is a button that opens the role menu: the owner's row has one, the agent's role is text.
    await expect(page.getByTestId(`member-row-${testUser.id}`).getByRole('button', { name: 'Owner', exact: true })).toBeVisible();
    await expect(agentRow.getByRole('button', { name: 'Member', exact: true })).toHaveCount(0);

    const adminContext = await signedInContext(browser, getAdminToken());
    try {
      const { main, search } = await openUsersList(await adminContext.newPage());
      const resetPassword = main.getByRole('button', { name: 'Reset Password', exact: true });

      // A person's row first, to show that the controls the agent's row lacks are found where they are drawn.
      await search.fill(testUser.displayName);
      await expect(main.getByText(testUser.email).locator('visible=true')).toHaveCount(1);
      await expect(main.getByRole('combobox')).toHaveCount(1);
      await expect(main.getByRole('spinbutton').first()).toBeVisible();
      await expect(resetPassword).toHaveCount(1);

      await search.fill(agent.name);
      await expect(main.getByText(testUser.email)).toHaveCount(0);
      await expect(main.getByText(agent.name, { exact: true }).locator('visible=true')).toHaveCount(1);
      await expect(main.getByTestId('agent-tag').locator('visible=true')).toHaveText('Agent');
      await expect(main.getByRole('combobox')).toHaveCount(0);
      await expect(main.getByRole('spinbutton')).toHaveCount(0);
      await expect(resetPassword).toHaveCount(0);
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
    await assignee.getByRole('button', { name: 'Assignee Unassigned', exact: true }).click();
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

  test('a member sees the switches disabled, as the owner saved them', async ({ browser, request, testUser, testProject }) => {
    test.slow(); // makes a second user and signs it in
    await api.setAgentWalls(request, testUser.token, testProject.key, { push: false, delete: false });
    const suffix = randomUUID().slice(0, 8);
    const email = `e2e-walls-member-${suffix}@test.local`;
    const member = await createLoggedInUser(request, getAdminToken(), email, `E2E Walls Member ${suffix}`);
    await api.addMember(request, testUser.token, testProject.key, member.id, 'member');

    const context = await signedInContext(browser, member.token);
    try {
      const page = await context.newPage();
      // A switch is disabled until the members load too: the owner's row shows they have, and so that the page
      // knows this reader's role.
      await page.goto(`/d/projects/${testProject.key}/settings?tab=users`);
      await expect(page.getByTestId(`member-row-${testUser.id}`)).toBeVisible();
      await page.getByRole('button', { name: 'General', exact: true }).click();

      for (const name of WALLS) await expect(wallSwitch(page, name)).toBeDisabled();
      await expect(wallSwitch(page, 'Merge')).toBeChecked();
      await expect(wallSwitch(page, 'Push')).not.toBeChecked();
      await expect(wallSwitch(page, 'Finish or cancel')).toBeChecked();
      await expect(wallSwitch(page, 'Delete')).not.toBeChecked();
    } finally {
      await context.close();
      await api.deactivateUser(request, getAdminToken(), member.id).catch(() => {});
    }
  });

  test("a deleted agent's user shows disabled and can't be enabled", async ({ browser, request, testUser }) => {
    test.slow(); // makes a disabled person and an admin
    const agent = await createSessionAgent(request, testUser.token);
    await api.deleteAssistantAgent(request, getAdminToken(), agent.key);
    const suffix = randomUUID().slice(0, 8);
    const personName = `E2E Disabled ${suffix}`;
    const personEmail = `e2e-disabled-${suffix}@test.local`;
    const person = await api.createUser(request, getAdminToken(), personEmail, personName);
    await api.deactivateUser(request, getAdminToken(), person.user.id);
    // The list leaves disabled users out until an admin asks for them, which is saved as that admin's preference,
    // so this test has an admin of its own.
    const admin = await createAssistantAdmin(request, getAdminToken(), `e2e-users-admin-${suffix}@test.local`, `E2E Users Admin ${suffix}`);
    await api.setPreference(request, admin.token, 'admin_users_status_filter', JSON.stringify(['active', 'disabled']));

    const context = await signedInContext(browser, admin.token);
    try {
      const { main, search } = await openUsersList(await context.newPage());
      // The control that enables a user is a button that reads "Disabled"; a user who can't be enabled has the same
      // word as a badge.
      const enable = main.getByRole('button', { name: 'Disabled', exact: true });

      await search.fill(personName);
      await expect(main.getByText(personEmail).locator('visible=true')).toHaveCount(1);
      await expect(enable).toHaveCount(1);

      await search.fill(agent.name);
      await expect(main.getByText(personEmail)).toHaveCount(0);
      await expect(main.getByTestId('agent-tag').locator('visible=true')).toHaveText('Agent');
      await expect(main.getByText('Disabled', { exact: true }).locator('visible=true')).toHaveCount(1);
      await expect(enable).toHaveCount(0);
    } finally {
      await context.close();
      await api.deactivateUser(request, getAdminToken(), admin.id).catch(() => {});
    }
  });
});
