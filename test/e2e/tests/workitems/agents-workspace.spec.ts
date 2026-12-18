import type { APIRequestContext, Locator, Page } from '@playwright/test';
import { randomUUID } from 'crypto';
import { test, expect, getAdminToken, type TestProject, type TestUser } from '../../lib/fixtures';
import * as api from '../../lib/api';
import { navRows, openPalette } from '../../lib/palette';
import { createLoggedInUser, driveAgent, setUpAgentItem, startAgentAndWait } from '../../lib/loom';

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';

// Every stub agent's first turn reads the same: check which agent shows by its row and the header's title, never by the turn.
const FIRST_TURN = 'I read the item and have a question before I start.';
const TITLE_A = 'Fix login redirect';
const TITLE_B = 'Second agent item';
const LIST_PATH = '/api/v1/user/agent-sessions';

const railOf = (page: Page) => page.getByRole('navigation', { name: 'Your agents', exact: true });
const rowsOf = (page: Page) => railOf(page).getByTestId('agent-workspace-row');
const rowOf = (page: Page, displayId: string) => rowsOf(page).filter({ has: page.getByText(displayId, { exact: true }) });
const titleOf = (page: Page, title: string) => page.getByRole('heading', { level: 2, name: title, exact: true });
const replyOf = (scope: Page | Locator) => scope.getByRole('textbox', { name: 'Reply', exact: true });
/** The Agents pages' link to the workspace, not the sidebar's entry for it, which has the same name while no agent needs an answer. */
const pageLink = (page: Page) =>
  page.getByRole('link', { name: 'Agent workspace', exact: true }).and(page.locator(':not([data-app-sidebar] *)'));
const dockOf = (page: Page) => page.getByRole('complementary', { name: 'Agents', exact: true });
const workspaceUrl = (key: string, n: number) => new RegExp(`/user/agents/d/${key}-${n}$`);

/** Arm before the navigation that loads the user's agent list. */
const agentsListed = (page: Page) =>
  page.waitForResponse((r) => r.request().method() === 'GET' && new URL(r.url()).pathname === LIST_PATH);

/** A second item on A's repository, assigned to testUser, then both agents started, A first. Returns B's number. */
async function startTwoAgents(request: APIRequestContext, testUser: TestUser, testProject: TestProject, repoId: string, a: number) {
  const b = await api.createWorkItem(request, testUser.token, testProject.key, {
    title: TITLE_B, type: 'task', repository_ids: [repoId], assignee_id: testUser.id,
  });
  await startAgentAndWait(request, testUser, testProject.key, a);
  await startAgentAndWait(request, testUser, testProject.key, b.item_number);
  return b.item_number;
}

test.describe('Agents workspace', () => {
  test.describe('on a wide screen', () => {
    test.use({ viewport: { width: 1440, height: 900 } });

    test('the Agents pages link to the workspace, which opens on your first agent', async ({ page, request, testUser, testProject }) => {
      const { repo, item, displayId: idA } = await setUpAgentItem(request, testUser, testProject);
      try {
        const b = await startTwoAgents(request, testUser, testProject, repo.id, item.item_number);
        const idB = `${testProject.key}-${b}`;

        for (const from of ['/d/agents', `/d/projects/${testProject.key}/agents`]) {
          await page.goto(from);
          await pageLink(page).click();
          await expect(page).toHaveURL(/\/user\/agents$/);
          await expect(rowsOf(page)).toHaveCount(2, { timeout: 15000 });
          await expect(rowOf(page, idA)).toHaveAttribute('aria-current', 'true');
          await expect(rowOf(page, idB)).not.toHaveAttribute('aria-current', 'true');
          await expect(titleOf(page, TITLE_A)).toBeVisible();
        }
      } finally {
        await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
      }
    });

    test('the sidebar opens the Agent workspace from any page, with the count of agents that need an answer', async ({ page, request, testUser, testProject }) => {
      const { repo, item, displayId: idAsking } = await setUpAgentItem(request, testUser, testProject);
      try {
        const finished = await api.createWorkItem(request, testUser.token, testProject.key, {
          title: TITLE_B, type: 'task', repository_ids: [repo.id], assignee_id: testUser.id,
        });
        await startAgentAndWait(request, testUser, testProject.key, item.item_number);
        await startAgentAndWait(request, testUser, testProject.key, finished.item_number);
        await driveAgent(request, testUser, testProject.key, finished.item_number, 'finished');

        const sidebar = page.getByTestId('app-sidebar');
        // The link's name is its label and, when agents need an answer, their count.
        const workspace = sidebar.getByRole('link', { name: /^Agent workspace/ });
        const scopedAgents = sidebar.getByRole('link', { name: 'Agents', exact: true });

        // From a project's list page: the badge counts the asking agent, not the finished one.
        await page.goto(`/d/projects/${testProject.key}/items`);
        await expect(workspace).toHaveText(/^Agent workspace\s*1$/, { timeout: 15000 });
        await expect(workspace).not.toHaveAttribute('aria-current', 'page');
        await workspace.click();
        await expect(page).toHaveURL(/\/user\/agents$/);
        await expect(rowOf(page, idAsking)).toHaveAttribute('aria-current', 'true', { timeout: 15000 });
        // Only the workspace entry is current; the scoped Agents link is not.
        await expect(workspace).toHaveAttribute('aria-current', 'page');
        await expect(scopedAgents).not.toHaveAttribute('aria-current', 'page');

        // On a project's Agents page only the scoped link is.
        await page.goto(`/d/projects/${testProject.key}/agents`);
        await expect(scopedAgents).toHaveAttribute('aria-current', 'page', { timeout: 15000 });
        await expect(workspace).not.toHaveAttribute('aria-current', 'page');

        // The palette lists the page once.
        await openPalette(page);
        await expect(navRows(page).filter({ hasText: /^Agent workspace$/ })).toHaveCount(1);
      } finally {
        await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
      }
    });

    test('the rail groups agents that need an answer apart from finished ones, and says how long each has waited', async ({ page, request, testUser, testProject }) => {
      const { repo, item: asking, displayId: idAsking } = await setUpAgentItem(request, testUser, testProject);
      try {
        // No space in the title, so only the rail's own clamping keeps the row inside it.
        await api.updateWorkItem(request, testUser.token, testProject.key, asking.item_number, { title: 'x'.repeat(300) });
        const finished = await api.createWorkItem(request, testUser.token, testProject.key, {
          title: TITLE_B, type: 'task', repository_ids: [repo.id], assignee_id: testUser.id,
        });
        const idFinished = `${testProject.key}-${finished.item_number}`;
        await startAgentAndWait(request, testUser, testProject.key, asking.item_number);
        await startAgentAndWait(request, testUser, testProject.key, finished.item_number);
        await driveAgent(request, testUser, testProject.key, finished.item_number, 'finished');

        await page.goto('/user/agents');
        const rail = railOf(page);
        await expect(rowsOf(page)).toHaveCount(2, { timeout: 15000 });
        const answer = rail.getByRole('group', { name: 'Needs your answer', exact: true });
        const review = rail.getByRole('group', { name: 'Finished, to review', exact: true });
        await expect(rail.getByTestId('agent-rail-group')).toHaveCount(2);
        await expect(answer.getByTestId('agent-workspace-row')).toHaveCount(1);
        await expect(answer.getByTestId('agent-workspace-row')).toContainText(idAsking);
        await expect(answer.getByTestId('agent-workspace-row')).toHaveText(/Waiting (< 1m|\d+m)/);
        await expect(review.getByTestId('agent-workspace-row')).toHaveCount(1);
        await expect(review.getByTestId('agent-workspace-row')).toContainText(idFinished);
        await expect(review.getByTestId('agent-workspace-row')).toHaveText(/Finished (< 1m|\d+m) ago/);

        const fits = await rail.getByTestId('agent-rail-scroll').evaluate((el) => el.scrollWidth <= el.clientWidth);
        expect(fits).toBe(true);
      } finally {
        await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
      }
    });

    test('picking an agent switches the chat in place; Back, Forward and a reload keep the selection', async ({ page, request, testUser, testProject }) => {
      const { repo, item, displayId: idA } = await setUpAgentItem(request, testUser, testProject);
      try {
        const key = testProject.key;
        const b = await startTwoAgents(request, testUser, testProject, repo.id, item.item_number);
        const rowA = rowOf(page, idA);
        const rowB = rowOf(page, `${key}-${b}`);

        await page.goto('/user/agents');
        await expect(rowA).toHaveAttribute('aria-current', 'true', { timeout: 15000 });

        await rowB.click();
        await expect(page).toHaveURL(workspaceUrl(key, b));
        await expect(rowB).toHaveAttribute('aria-current', 'true');
        await expect(rowA).not.toHaveAttribute('aria-current', 'true');
        await expect(titleOf(page, TITLE_B)).toBeVisible();

        // Back to the bare page: it shows the agent it kept, A.
        await page.goBack();
        await expect(page).toHaveURL(/\/user\/agents$/);
        await expect(rowA).toHaveAttribute('aria-current', 'true');
        await expect(titleOf(page, TITLE_A)).toBeVisible();
        await page.goForward();
        await expect(page).toHaveURL(workspaceUrl(key, b));
        await expect(rowB).toHaveAttribute('aria-current', 'true');
        await expect(titleOf(page, TITLE_B)).toBeVisible();

        await page.reload();
        await expect(rowB).toHaveAttribute('aria-current', 'true', { timeout: 15000 });
        await expect(titleOf(page, TITLE_B)).toBeVisible();

        // An item no agent has worked on: its header and the pane's empty state, and no row marked.
        const c = await api.createWorkItem(request, testUser.token, key, { title: 'Item with no agent', type: 'task' });
        await page.goto(`/user/agents/d/${key}-${c.item_number}`);
        await expect(titleOf(page, 'Item with no agent')).toBeVisible({ timeout: 15000 });
        await expect(page.getByText('No agent has worked on this item yet.')).toBeVisible({ timeout: 15000 });
        // The list is in flight after the goto: wait for its rows before checking none is current.
        await expect(rowsOf(page)).toHaveCount(2, { timeout: 15000 });
        await expect(railOf(page).locator('[aria-current]')).toHaveCount(0);
      } finally {
        await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
      }
    });

    test('a typed reply survives switching agents and the trip to the dock', async ({ page, request, testUser, testProject }) => {
      const { repo, item, displayId: idA } = await setUpAgentItem(request, testUser, testProject);
      try {
        const key = testProject.key;
        const a = item.item_number;
        const b = await startTwoAgents(request, testUser, testProject, repo.id, a);
        await api.setPreference(request, testUser.token, 'dock_open', true);
        await api.setPreference(request, testUser.token, 'dock_view', 'agent');
        const rowA = rowOf(page, idA);
        const rowB = rowOf(page, `${key}-${b}`);

        await page.goto(`/user/agents/d/${key}-${a}`);
        await expect(page.getByText(FIRST_TURN)).toBeVisible({ timeout: 15000 });
        const reply = replyOf(page);
        await reply.fill('draft for A');

        await rowB.click();
        // The URL changes before the pane re-renders: wait for B's row, so the box read below is B's.
        await expect(rowB).toHaveAttribute('aria-current', 'true');
        await expect(reply).toHaveValue('');
        await rowA.click();
        await expect(rowA).toHaveAttribute('aria-current', 'true');
        await expect(reply).toHaveValue('draft for A');

        // The item page's dock is on the same agent, with the same draft.
        await page.getByRole('link', { name: 'Open item', exact: true }).click();
        await expect(page).toHaveURL(new RegExp(`/projects/${key}/items/${a}$`));
        const dock = dockOf(page);
        await expect(dock).toBeVisible({ timeout: 15000 });
        await expect(replyOf(dock)).toHaveValue('draft for A', { timeout: 15000 });
      } finally {
        await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
      }
    });

    test('the dock\'s expand button opens the workspace on its agent; the dock hides there and comes back after', async ({ page, request, testUser, testProject }) => {
      const { repo, item } = await setUpAgentItem(request, testUser, testProject);
      try {
        const key = testProject.key;
        const b = await startTwoAgents(request, testUser, testProject, repo.id, item.item_number);
        const idB = `${key}-${b}`;
        await api.setPreference(request, testUser.token, 'dock_open', true);
        await api.setPreference(request, testUser.token, 'dock_view', 'agent');

        await page.goto(`/d/projects/${key}/items/${b}`);
        const dock = dockOf(page);
        const namesB = new RegExp(`^${idB}( |$)`);
        await expect(dock.getByTestId('dock-top-line')).toHaveText(namesB, { timeout: 15000 });

        await dock.getByRole('button', { name: 'Open in the agent workspace', exact: true }).click();
        await expect(page).toHaveURL(workspaceUrl(key, b));
        await expect(titleOf(page, TITLE_B)).toBeVisible();
        await expect(rowOf(page, idB)).toHaveAttribute('aria-current', 'true', { timeout: 15000 });
        // The preferences were read before the click (the dock had shown), so its absence here is the page's doing.
        await expect(dock).toHaveCount(0);
        await expect(page.getByRole('button', { name: 'Agents panel', exact: true })).toHaveAttribute('aria-pressed', 'true');
        await expect(page.getByTestId('agent-dock-expand')).toHaveCount(0);

        // Off the workspace the dock is back, on the page's last selection.
        await page.getByRole('link', { name: 'Inbox', exact: true }).click();
        await expect(page).toHaveURL(/\/user\/inbox$/);
        await expect(dock).toBeVisible();
        await expect(dock.getByTestId('dock-top-line')).toHaveText(namesB, { timeout: 15000 });
        // The button is there again, off the workspace.
        await expect(dock.getByTestId('agent-dock-expand')).toBeVisible();
      } finally {
        await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
      }
    });

    test('the description opens and closes', async ({ page, request, testUser, testProject }) => {
      const { repo, item } = await setUpAgentItem(request, testUser, testProject);
      try {
        const description = 'Workspace check: the description shows on demand.';
        await api.updateWorkItem(request, testUser.token, testProject.key, item.item_number, { description });
        await startAgentAndWait(request, testUser, testProject.key, item.item_number);

        const itemPath = `/api/v1/default/projects/${testProject.key}/items/${item.item_number}`;
        const itemRead = page.waitForResponse((r) => r.request().method() === 'GET' && new URL(r.url()).pathname === itemPath);
        await page.goto('/user/agents');
        const toggle = page.getByRole('button', { name: 'Description', exact: true });
        const text = page.getByText(description);
        await expect(toggle).toHaveAttribute('aria-expanded', 'false', { timeout: 15000 });
        // The item has loaded, and its description stays out of sight behind the closed disclosure.
        await itemRead;
        await expect(text).not.toBeVisible();

        await toggle.click();
        await expect(toggle).toHaveAttribute('aria-expanded', 'true');
        await expect(text).toBeVisible();
        await toggle.click();
        await expect(toggle).toHaveAttribute('aria-expanded', 'false');
        await expect(text).toBeHidden();
      } finally {
        await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
      }
    });

    test('when your agents can\'t be listed, the rail says so and the chat still works', async ({ page, request, testUser, testProject }) => {
      const { repo, item } = await setUpAgentItem(request, testUser, testProject);
      try {
        await startAgentAndWait(request, testUser, testProject.key, item.item_number);
        await page.route('**/api/v1/user/agent-sessions', (r) =>
          r.fulfill({ status: 500, contentType: 'application/json', body: '{"error":"boom"}' }));

        await page.goto(`/user/agents/d/${testProject.key}-${item.item_number}`);
        // The query retries once before it gives up.
        await expect(railOf(page).getByText('Couldn\'t load your agents.', { exact: true })).toBeVisible({ timeout: 15000 });
        await expect(titleOf(page, TITLE_A)).toBeVisible();
        await expect(page.getByText(FIRST_TURN)).toBeVisible({ timeout: 15000 });
      } finally {
        await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
      }
    });

    test('with no agents, the rail says so; a customer-only user gets the loom-off text', async ({ page, browser, request, testUser, testProject }) => {
      const listed = agentsListed(page);
      await page.goto('/user/agents');
      await listed;
      await expect(railOf(page).getByText('No agents are running for you. Start one from an item assigned to you.', { exact: true })).toBeVisible();

      const item = await api.createWorkItem(request, testUser.token, testProject.key, { title: 'Customer view item', type: 'task' });
      const customer = await createLoggedInUser(request, getAdminToken(), `e2e-customer-${randomUUID().slice(0, 8)}@test.local`, 'E2E Customer');
      try {
        await api.addMember(request, testUser.token, testProject.key, customer.id, 'customer');
        const context = await browser.newContext({
          storageState: { cookies: [], origins: [{ origin: BASE_URL, localStorage: [{ name: 'weaver_token', value: customer.token }] }] },
        });
        try {
          const customerPage = await context.newPage();
          // The page is off for this user, so it reads neither its agents nor an agent session, not even before it knows it is off.
          const agentReads: string[] = [];
          customerPage.on('request', (r) => {
            const { pathname } = new URL(r.url());
            if (pathname === LIST_PATH || pathname.endsWith('/agent-session')) agentReads.push(r.url());
          });
          const loomOff = customerPage.getByText('Agents aren\'t enabled on this Weaver instance.', { exact: true });

          await customerPage.goto('/user/agents');
          await expect(loomOff).toBeVisible({ timeout: 15000 });
          await expect(customerPage.getByRole('navigation', { name: 'Your agents', exact: true })).toHaveCount(0);

          await customerPage.goto(`/user/agents/d/${testProject.key}-${item.item_number}`);
          await expect(loomOff).toBeVisible({ timeout: 15000 });
          // The page mounts after /me, so a regressed query would start just after the text shows: give it time to.
          await customerPage.waitForTimeout(2_000);
          expect(agentReads).toEqual([]);
        } finally {
          await context.close();
        }
      } finally {
        await api.deactivateUser(request, getAdminToken(), customer.id).catch(() => {});
      }
    });
  });

  test.describe('on a phone', () => {
    test.use({ viewport: { width: 390, height: 844 } });

    test('on a phone the rail and the chat take turns', async ({ page, request, testUser, testProject }) => {
      const { repo, item, displayId: idA } = await setUpAgentItem(request, testUser, testProject);
      try {
        const key = testProject.key;
        const a = item.item_number;
        const b = await startTwoAgents(request, testUser, testProject, repo.id, a);
        const rail = railOf(page);
        const reply = replyOf(page);
        const back = page.getByRole('link', { name: 'Back to your agents', exact: true });
        // With nothing picked, no chat is on the page, so nothing reads an agent session.
        const sessionReads: string[] = [];
        page.on('request', (r) => {
          if (new URL(r.url()).pathname.endsWith('/agent-session')) sessionReads.push(r.url());
        });

        await page.goto('/user/agents');
        await expect(rowsOf(page)).toHaveCount(2, { timeout: 15000 });
        await expect(rail).toBeVisible();
        // It fills the content column, not the wide screen's 288 px rail. (The column is about 340 px: the 390 px
        // window less headless Chromium's scrollbar and the page's padding.)
        const { rail: railWidth, column } = await rail.evaluate((el) => ({
          rail: el.getBoundingClientRect().width,
          column: el.parentElement!.getBoundingClientRect().width,
        }));
        expect(railWidth).toBeGreaterThan(320);
        expect(railWidth).toBeCloseTo(column, 0);
        // The rows show in the commit after the list answers, so a stray chat would mount just after: give it time to.
        await page.waitForTimeout(2_000);
        await expect(page.getByRole('textbox', { name: 'Reply', exact: true, includeHidden: true })).toHaveCount(0);
        expect(sessionReads).toEqual([]);

        // The first row is the agent the page kept: tapping it shows its chat.
        await rowOf(page, idA).click();
        await expect(page).toHaveURL(workspaceUrl(key, a));
        await expect(rail).toBeHidden();
        await expect(titleOf(page, TITLE_A)).toBeVisible();
        await expect(reply).toBeVisible({ timeout: 15000 });
        await expect(page.getByText(FIRST_TURN)).toBeVisible();

        await back.click();
        await expect(page).toHaveURL(/\/user\/agents$/);
        await expect(rail).toBeVisible();

        await rowOf(page, `${key}-${b}`).click();
        await expect(page).toHaveURL(workspaceUrl(key, b));
        await expect(rail).toBeHidden();
        await expect(titleOf(page, TITLE_B)).toBeVisible();
        await expect(reply).toBeVisible({ timeout: 15000 });

        await back.click();
        await expect(page).toHaveURL(/\/user\/agents$/);
        await expect(rail).toBeVisible();
      } finally {
        await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
      }
    });
  });
});
