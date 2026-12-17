import { randomUUID } from 'crypto';
import type { Page } from '@playwright/test';
import { test, expect, getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';
import { createLoggedInUser, driveAgent, sendAgentReply, setUpAgentItem, startAgentAndWait, stubSessions } from '../../lib/loom';

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';

const dockOf = (page: Page) => page.getByRole('complementary', { name: 'Agents', exact: true });
const closeControl = (scope: Page | ReturnType<Page['locator']>, displayId: string) =>
  scope.getByRole('button', { name: `Close the agent session for ${displayId}`, exact: true });

/** True for the close request of an item's agent session. */
const isCloseOf = (key: string, n: number) => (r: { method(): string; url(): string }) =>
  r.method() === 'POST' && r.url().includes(`/projects/${key}/items/${n}/agent-session/close`);

/** The confirm every control opens: its heading, then Close session. */
async function confirmClose(page: Page): Promise<void> {
  const dialog = page.getByRole('dialog');
  await expect(dialog.getByRole('heading', { name: 'Close this agent session?', exact: true })).toBeVisible();
  await dialog.getByRole('button', { name: 'Close session', exact: true }).click();
}

/**
 * The dock leaves a session whose close was asked in it once the session ends (agents only: it hides). Asserts that,
 * then goes back to the ended session on purpose, as a user would, and asserts the dock stays on it.
 */
async function returnToEndedSession(page: Page): Promise<void> {
  await expect(page.getByTestId('dock')).toHaveCount(0, { timeout: 150000 });
  await page.getByRole('button', { name: 'Agents panel', exact: true }).click();
  await expect(dockOf(page)).toBeVisible();
  await expect(dockOf(page).getByText('This agent session has ended.')).toBeVisible({ timeout: 15000 });
  await expect(page.getByTestId('dock')).toHaveCount(1);
}

test.describe('Closing an agent session', () => {
  test('close a session, then read its archived chats and download the zip', async ({ page, request, testUser, testProject }) => {
    // The worker's loom.close ticks every 30 s: one tick sends the wrap-up, the next sees the finished turn and runs the rest.
    test.setTimeout(210000);
    const { repo, item, displayId } = await setUpAgentItem(request, testUser, testProject);
    try {
      const started = await request.post(
        `${BASE_URL}/api/v1/default/projects/${testProject.key}/items/${item.item_number}/agent-session`,
        { headers: { Authorization: `Bearer ${testUser.token}` }, data: {} },
      );
      expect(started.status()).toBe(201);
      await page.goto(`/d/projects/${testProject.key}/items/${item.item_number}`);
      await page.getByRole('button', { name: 'Agents panel', exact: true }).click();

      // Answer the question first, so the main conversation has two turns and the copy pages through both.
      const needsYou = page.getByRole('region', { name: 'Needs you', exact: true });
      await expect(needsYou.getByText('Which approach should I take?')).toBeVisible({ timeout: 15000 });
      await needsYou.getByRole('radio', { name: 'Small fix' }).check();
      await needsYou.getByRole('button', { name: 'Answer', exact: true }).click();
      await expect(page.getByText('Got it: Small fix. Working on it now.')).toBeVisible({ timeout: 15000 });

      // Close it.
      await page.getByRole('button', { name: 'Close session', exact: true }).click();
      const dialog = page.getByRole('dialog');
      await expect(dialog.getByRole('heading', { name: 'Close this agent session?', exact: true })).toBeVisible();
      await dialog.getByRole('button', { name: 'Close session', exact: true }).click();
      await expect(dialog).not.toBeVisible({ timeout: 15000 });
      // The badge renders in more than one place, some of them hidden: look only at what is visible.
      const closingOrArchived = page.getByText('Closing', { exact: true }).or(page.getByText('Archived chats', { exact: true }));
      await expect(closingOrArchived.filter({ visible: true }).first()).toBeVisible({ timeout: 15000 });

      // The worker asks for the wrap-up, waits for the turn, then pauses, copies the chats, archives the zip and deletes the loom session.
      await returnToEndedSession(page);
      const archives = page.getByRole('region', { name: 'Archived chats', exact: true });
      await expect(archives.getByRole('heading', { name: 'Archived chats', exact: true })).toBeVisible({ timeout: 120000 });
      await expect(page.getByRole('button', { name: 'Close session', exact: true })).toHaveCount(0);

      // The final cost: the stub's usage grows with each reply, and the wrap-up was one.
      const closed = (await stubSessions(request)).find((s) => s.created.title.startsWith(`[${displayId}]`));
      expect(closed).toBeTruthy();
      const replies = closed!.replies.length;
      await expect(archives.getByTestId('agent-final-cost')).toHaveText(
        `Final cost: $${(1.25 + 0.5 * replies).toFixed(2)} · ~${3 + replies}% 5h`,
      );

      // The main conversation, both its pages: the earlier turn and the later one.
      await archives.getByRole('button', { name: /^Current/ }).click();
      await expect(archives.getByText('I read the item and have a question before I start.')).toBeVisible({ timeout: 15000 });
      await expect(archives.getByText('Got it: Small fix. Working on it now.')).toBeVisible();

      // The subagent's transcript.
      await archives.getByRole('button', { name: /^Subagent: Explore/ }).click();
      await expect(archives.getByText('Subagent looked around.')).toBeVisible({ timeout: 15000 });

      // The zip, and what the stub saw: paused, then killed.
      const downloadZip = archives.getByRole('button', { name: 'Download zip', exact: true });
      await expect(downloadZip).toBeVisible();
      const download = page.waitForEvent('download');
      await downloadZip.click();
      expect((await download).suggestedFilename()).toMatch(/-chats\.zip$/);
      const sent = (await stubSessions(request)).find((s) => s.created.title.startsWith(`[${displayId}]`));
      expect(sent).toBeTruthy();
      expect(sent!.paused).toBe(true);
      expect(sent!.killed).toBe(true);

      // The wrap-up: one message to the agent, and the project's Minors milestone it files deferred work under.
      const wrapUps = sent!.replies.filter((r) => r.includes('Rulings I made'));
      expect(wrapUps).toHaveLength(1);
      expect(wrapUps[0]).toContain(displayId);
      expect(wrapUps[0]).toContain('Minors');
      expect((await api.listMilestones(request, testUser.token, testProject.key)).map((m) => m.name)).toContain('Minors');
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });

  test('skip the wrap-up while the agent is busy', async ({ page, request, testUser, testProject }) => {
    // The agent never finishes its turn, so only Skip wrap-up lets the next 30 s tick move on.
    test.setTimeout(180000);
    const { repo, item, displayId } = await setUpAgentItem(request, testUser, testProject);
    try {
      const started = await request.post(
        `${BASE_URL}/api/v1/default/projects/${testProject.key}/items/${item.item_number}/agent-session`,
        { headers: { Authorization: `Bearer ${testUser.token}` }, data: {} },
      );
      expect(started.status()).toBe(201);
      await page.goto(`/d/projects/${testProject.key}/items/${item.item_number}`);
      await page.getByRole('button', { name: 'Agents panel', exact: true }).click();

      const needsYou = page.getByRole('region', { name: 'Needs you', exact: true });
      await expect(needsYou.getByText('Which approach should I take?')).toBeVisible({ timeout: 15000 });
      await needsYou.getByRole('radio', { name: 'Small fix' }).check();
      await needsYou.getByRole('button', { name: 'Answer', exact: true }).click();
      await expect(page.getByText('Got it: Small fix. Working on it now.')).toBeVisible({ timeout: 15000 });

      // Weaver refuses a reply once the session is closing, so make the agent busy first.
      await sendAgentReply(request, testUser.token, testProject.key, item.item_number, '[e2e] busy');

      await page.getByRole('button', { name: 'Close session', exact: true }).click();
      const dialog = page.getByRole('dialog');
      await expect(dialog.getByRole('heading', { name: 'Close this agent session?', exact: true })).toBeVisible();
      await dialog.getByRole('button', { name: 'Close session', exact: true }).click();
      await expect(dialog).not.toBeVisible({ timeout: 15000 });

      // The agent is mid-turn (loom Running), so the wrap-up cannot be asked yet.
      await expect(page.getByText("Waiting for the agent's current turn to finish before asking it to record its rulings and deferred minors…")).toBeVisible({ timeout: 15000 });
      await page.getByRole('button', { name: 'Skip wrap-up', exact: true }).click();
      await page.getByRole('button', { name: 'Confirm', exact: true }).click();

      await returnToEndedSession(page);
      const archives = page.getByRole('region', { name: 'Archived chats', exact: true });
      await expect(archives.getByRole('heading', { name: 'Archived chats', exact: true })).toBeVisible({ timeout: 90000 });

      const sent = (await stubSessions(request)).find((s) => s.created.title.startsWith(`[${displayId}]`));
      expect(sent).toBeTruthy();
      expect(sent!.killed).toBe(true);
      expect(sent!.replies).toEqual(['[e2e] busy']);
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });

  test('a close with the wrap-up skipped is one confirm', async ({ page, request, testUser, testProject }) => {
    const { repo, item } = await setUpAgentItem(request, testUser, testProject);
    try {
      await startAgentAndWait(request, testUser, testProject.key, item.item_number);
      await page.goto(`/d/projects/${testProject.key}/items/${item.item_number}`);
      await page.getByRole('button', { name: 'Agents panel', exact: true }).click();

      await page.getByRole('button', { name: 'Close session', exact: true }).click();
      const dialog = page.getByRole('dialog');
      await expect(dialog.getByRole('heading', { name: 'Close this agent session?', exact: true })).toBeVisible();
      await dialog.getByRole('checkbox', { name: 'Skip the wrap-up', exact: true }).check();
      await expect(dialog.getByText("Anything the agent hasn't recorded yet stays only in the archived chat.", { exact: true })).toBeVisible();
      const closed = page.waitForRequest(isCloseOf(testProject.key, item.item_number));
      await dialog.getByRole('button', { name: 'Close session', exact: true }).click();
      expect((await closed).postDataJSON()).toEqual({ skip_wrap_up: true });
      await expect(dialog).not.toBeVisible({ timeout: 15000 });

      // The wrap-up is already skipped: the pane offers no Skip wrap-up, and says the session is closing.
      await expect(page.getByText('Closing', { exact: true }).filter({ visible: true }).first()).toBeVisible({ timeout: 15000 });
      await expect(page.getByRole('button', { name: 'Skip wrap-up', exact: true })).toHaveCount(0);
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });

  test('a plain close sends no body', async ({ page, request, testUser, testProject }) => {
    const { repo, item } = await setUpAgentItem(request, testUser, testProject);
    try {
      await startAgentAndWait(request, testUser, testProject.key, item.item_number);
      await page.goto(`/d/projects/${testProject.key}/items/${item.item_number}`);
      await page.getByRole('button', { name: 'Agents panel', exact: true }).click();

      await page.getByRole('button', { name: 'Close session', exact: true }).click();
      const dialog = page.getByRole('dialog');
      await expect(dialog.getByRole('checkbox', { name: 'Skip the wrap-up', exact: true })).not.toBeChecked();
      const closed = page.waitForRequest(isCloseOf(testProject.key, item.item_number));
      await dialog.getByRole('button', { name: 'Close session', exact: true }).click();
      expect((await closed).postData()).toBeNull();
      await expect(dialog).not.toBeVisible({ timeout: 15000 });
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });

  test('closes an agent from its row in the dock list without opening its session', async ({ page, request, testUser, testProject }) => {
    const { repo, item: a, displayId: idA } = await setUpAgentItem(request, testUser, testProject);
    try {
      const b = await api.createWorkItem(request, testUser.token, testProject.key, {
        title: 'Second agent item', type: 'task', repository_ids: [repo.id], assignee_id: testUser.id,
      });
      const idB = `${testProject.key}-${b.item_number}`;
      await startAgentAndWait(request, testUser, testProject.key, a.item_number);
      await startAgentAndWait(request, testUser, testProject.key, b.item_number);

      // A's page, with the dock on A and its list open: B is another agent's row.
      await page.goto(`/d/projects/${testProject.key}/items/${a.item_number}`);
      await page.getByRole('button', { name: 'Agents panel', exact: true }).click();
      const dock = dockOf(page);
      const topLine = dock.getByTestId('dock-top-line');
      await expect(topLine).toHaveText(new RegExp(`^${idA}( |$)`), { timeout: 15000 });
      await topLine.click();
      const list = dock.getByTestId('dock-list');
      const rowB = list.locator(`[data-row-key="default/${idB}"]`);
      await expect(rowB).toBeVisible({ timeout: 15000 });

      // Hidden until the row is hovered (opacity, so only the computed style tells), then there; and there while
      // the keyboard is anywhere in the row, its pick button included.
      const wrapper = closeControl(list, idB).locator('xpath=..');
      await expect(wrapper).toHaveCSS('opacity', '0');
      await list.locator('li').filter({ has: page.locator(`[data-row-key="default/${idB}"]`) }).hover();
      await expect(wrapper).toHaveCSS('opacity', '1');
      await page.mouse.move(0, 0);
      await expect(wrapper).toHaveCSS('opacity', '0');
      await rowB.focus();
      await expect(wrapper).toHaveCSS('opacity', '1');

      const closed = page.waitForRequest(isCloseOf(testProject.key, b.item_number));
      await closeControl(list, idB).click();
      await confirmClose(page);
      await closed;
      await expect(page.getByRole('dialog')).toHaveCount(0, { timeout: 15000 });
      await expect(rowB.getByTestId('dock-row-status')).toHaveText('Closing', { timeout: 15000 });
      await expect(closeControl(list, idB)).toHaveCount(0);
      // The other agent's row keeps its control; the list stayed open and the dock still names A: B was never opened.
      await expect(closeControl(list, idA)).toHaveCount(1);
      await expect(list).toBeVisible();
      await expect(topLine).toHaveText(new RegExp(`^${idA}( |$)`));
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });

  test('closes an agent from the workspace rail', async ({ page, request, testUser, testProject }) => {
    const { repo, item: a } = await setUpAgentItem(request, testUser, testProject);
    try {
      const b = await api.createWorkItem(request, testUser.token, testProject.key, {
        title: 'Second agent item', type: 'task', repository_ids: [repo.id], assignee_id: testUser.id,
      });
      await startAgentAndWait(request, testUser, testProject.key, a.item_number);
      await startAgentAndWait(request, testUser, testProject.key, b.item_number);
      await page.goto('/user/agents');
      const rail = page.getByRole('navigation', { name: 'Your agents', exact: true });
      // The bare workspace shows one of the two, whose row is current; the other's row is the one closed here.
      await expect(rail.getByTestId('agent-workspace-row')).toHaveCount(2, { timeout: 15000 });
      await expect(rail.locator('[data-testid="agent-workspace-row"][aria-current="true"]')).toHaveCount(1);
      const otherRow = '[data-testid="agent-workspace-row"]:not([aria-current="true"])';
      const row = rail.locator(otherRow);
      const displayId = ((await row.textContent()) ?? '').match(new RegExp(`${testProject.key}-\\d+`))![0];
      const item = displayId === `${testProject.key}-${a.item_number}` ? a : b;
      const url = page.url();

      // Hidden until the row is hovered (opacity, so only the computed style tells), then there; and there while
      // the keyboard is on the row's link.
      const wrapper = closeControl(rail, displayId).locator('xpath=..');
      await expect(wrapper).toHaveCSS('opacity', '0');
      await rail.locator('li').filter({ has: page.locator(otherRow) }).hover();
      await expect(wrapper).toHaveCSS('opacity', '1');
      await page.mouse.move(0, 0);
      await expect(wrapper).toHaveCSS('opacity', '0');
      await row.focus();
      await expect(wrapper).toHaveCSS('opacity', '1');

      const closed = page.waitForRequest(isCloseOf(testProject.key, item.item_number));
      await closeControl(rail, displayId).click();
      await confirmClose(page);
      await closed;
      await expect(page.getByRole('dialog')).toHaveCount(0, { timeout: 15000 });
      await expect(row).toContainText('Closing', { timeout: 15000 });
      await expect(closeControl(rail, displayId)).toHaveCount(0);
      // The control is not part of the row's link: no navigation happened.
      expect(page.url()).toBe(url);
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });

  test("the rail's close dialog stays open while the agent's row moves to another group", async ({ page, request, testUser, testProject }) => {
    // The move shows on the rail's next poll of the agents list, every 30 s.
    test.setTimeout(120_000);
    const { repo, item, displayId } = await setUpAgentItem(request, testUser, testProject);
    try {
      await startAgentAndWait(request, testUser, testProject.key, item.item_number);
      await page.goto('/user/agents');
      const rail = page.getByRole('navigation', { name: 'Your agents', exact: true });
      // By test ID and heading text: an open dialog may hide the rail's roles.
      const group = (name: string) => rail.getByTestId('agent-rail-group').filter({ has: page.locator('h3', { hasText: name }) });
      await expect(group('Needs your answer').getByTestId('agent-workspace-row')).toContainText(displayId, { timeout: 15000 });

      await closeControl(rail, displayId).click();
      const dialog = page.getByRole('dialog');
      const heading = dialog.getByRole('heading', { name: 'Close this agent session?', exact: true });
      await expect(heading).toBeVisible();

      // The agent goes to work: its row leaves "Needs your answer" for "Other agents", a list of its own.
      await driveAgent(request, testUser, testProject.key, item.item_number, 'working');
      await expect(group('Other agents').getByTestId('agent-workspace-row')).toContainText(displayId, { timeout: 45000 });
      await expect(group('Needs your answer')).toHaveCount(0);
      await expect(heading).toBeVisible();

      const closed = page.waitForRequest(isCloseOf(testProject.key, item.item_number));
      await dialog.getByRole('button', { name: 'Close session', exact: true }).click();
      await closed;
      await expect(dialog).toHaveCount(0, { timeout: 15000 });
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });

  test('closes an agent from the project Agents table and the global one', async ({ page, request, testUser, testProject }) => {
    const { repo, item: a, displayId: idA } = await setUpAgentItem(request, testUser, testProject);
    try {
      const b = await api.createWorkItem(request, testUser.token, testProject.key, {
        title: 'Second agent item', type: 'task', repository_ids: [repo.id], assignee_id: testUser.id,
      });
      const idB = `${testProject.key}-${b.item_number}`;
      await startAgentAndWait(request, testUser, testProject.key, a.item_number);
      await startAgentAndWait(request, testUser, testProject.key, b.item_number);
      const rowOf = (id: string) => page.getByTestId('agent-row').filter({ hasText: id });

      // The project's table closes A.
      await page.goto(`/d/projects/${testProject.key}/agents`);
      await expect(rowOf(idA)).toBeVisible({ timeout: 45000 });
      let closed = page.waitForRequest(isCloseOf(testProject.key, a.item_number));
      await rowOf(idA).getByRole('button', { name: 'Close session', exact: true }).click();
      await confirmClose(page);
      await closed;
      await expect(page.getByRole('dialog')).toHaveCount(0, { timeout: 15000 });
      await expect(rowOf(idA)).toContainText('Closing', { timeout: 15000 });
      await expect(rowOf(idA).getByRole('button', { name: 'Close session', exact: true })).toHaveCount(0);
      // B's row, which nothing closed, still has its button.
      await expect(rowOf(idB).getByRole('button', { name: 'Close session', exact: true })).toBeVisible();

      // The global table closes B.
      await page.goto('/d/agents');
      await expect(rowOf(idB)).toBeVisible({ timeout: 45000 });
      closed = page.waitForRequest(isCloseOf(testProject.key, b.item_number));
      await rowOf(idB).getByRole('button', { name: 'Close session', exact: true }).click();
      await confirmClose(page);
      await closed;
      await expect(page.getByRole('dialog')).toHaveCount(0, { timeout: 15000 });
      await expect(rowOf(idB)).toContainText('Closing', { timeout: 15000 });
      await expect(rowOf(idB).getByRole('button', { name: 'Close session', exact: true })).toHaveCount(0);
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });

  test('a viewer sees no close control on a row', async ({ browser, request, testUser, testProject }) => {
    const { repo, item, displayId } = await setUpAgentItem(request, testUser, testProject);
    const viewer = await createLoggedInUser(request, getAdminToken(), `e2e-viewer-${randomUUID().slice(0, 8)}@test.local`, 'E2E Viewer');
    const context = await browser.newContext({
      storageState: { cookies: [], origins: [{ origin: BASE_URL, localStorage: [{ name: 'weaver_token', value: viewer.token }] }] },
    });
    try {
      await api.addMember(request, testUser.token, testProject.key, viewer.id, 'viewer');
      await startAgentAndWait(request, testUser, testProject.key, item.item_number);
      const viewerPage = await context.newPage();
      const members = viewerPage.waitForResponse(
        (r) => r.request().method() === 'GET' && new URL(r.url()).pathname.endsWith(`/projects/${testProject.key}/members`),
      );
      await viewerPage.goto(`/d/projects/${testProject.key}/agents`);
      await members;
      // The row is there, and so is no control on it.
      const row = viewerPage.getByTestId('agent-row').filter({ hasText: displayId });
      await expect(row).toBeVisible({ timeout: 45000 });
      await expect(viewerPage.getByTestId('close-agent')).toHaveCount(0);
    } finally {
      await context.close();
      await api.deactivateUser(request, getAdminToken(), viewer.id).catch(() => {});
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });

  test('a close that fails keeps the dialog open with its error', async ({ page, request, testUser, testProject }) => {
    const { repo, item, displayId } = await setUpAgentItem(request, testUser, testProject);
    try {
      await startAgentAndWait(request, testUser, testProject.key, item.item_number);
      const failed = new RegExp(`/projects/${testProject.key}/items/${item.item_number}/agent-session/close$`);
      await page.route(failed, (route) =>
        route.request().method() === 'POST' ? route.fulfill({ status: 500, json: { error: 'boom' } }) : route.fallback(),
      );
      const dialog = page.getByRole('dialog');
      const refusal = dialog.getByText("Couldn't close the session.", { exact: true });

      // The project's table: its row re-renders on the failed request's refetch.
      await page.goto(`/d/projects/${testProject.key}/agents`);
      const row = page.getByTestId('agent-row').filter({ hasText: displayId });
      await expect(row).toBeVisible({ timeout: 45000 });
      await row.getByRole('button', { name: 'Close session', exact: true }).click();
      await confirmClose(page);
      await expect(refusal).toBeVisible({ timeout: 15000 });
      await dialog.getByRole('button', { name: 'Cancel', exact: true }).click();
      await expect(dialog).toHaveCount(0);
      await expect(row.getByRole('button', { name: 'Close session', exact: true })).toBeVisible();

      // The dock's list, whose dialog the dock owns.
      await page.getByRole('button', { name: 'Agents panel', exact: true }).click();
      const dock = dockOf(page);
      await dock.getByTestId('dock-top-line').click();
      const list = dock.getByTestId('dock-list');
      await expect(list.locator(`[data-row-key="default/${displayId}"]`)).toBeVisible({ timeout: 15000 });
      await closeControl(list, displayId).click();
      await confirmClose(page);
      await expect(refusal).toBeVisible({ timeout: 15000 });
      await dialog.getByRole('button', { name: 'Cancel', exact: true }).click();
      await expect(dialog).toHaveCount(0);
      await expect(closeControl(list, displayId)).toHaveCount(1);
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });
});
