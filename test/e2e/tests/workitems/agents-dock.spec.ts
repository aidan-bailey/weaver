import { randomUUID } from 'crypto';
import type { APIRequestContext, Locator, Page } from '@playwright/test';
import { test, expect, getAdminToken, type TestUser } from '../../lib/fixtures';
import * as api from '../../lib/api';
import { driveAgent, killStubSession, loomSessionId, setStubState, setUpAgentItem, startAgentAndWait, stubSessions } from '../../lib/loom';
import { goWithinApp } from '../../lib/navigation';
import { reloadReadingPreferences } from '../../lib/preferences';

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';
const FIRST_TURN = 'I read the item and have a question before I start.';
const QUESTION = 'Which approach should I take?';

const dockOf = (page: Page) => page.getByRole('complementary', { name: 'Agents', exact: true });
const toggleOf = (page: Page) => page.getByRole('button', { name: 'Agents panel', exact: true });

/** Arm before the click or navigation that saves the dock's open state, so a reload after it cannot outrun the save. */
const dockSaved = (page: Page) =>
  page.waitForResponse((r) => r.request().method() === 'PUT' && r.url().includes('/user/preferences/dock_open'));

/** The dock's top line, which names the item it shows and opens its list. */
const topLineOf = (dock: Locator) => dock.getByTestId('dock-top-line');

/** The top line names the item `displayId` (its ID, then its title). */
const names = (displayId: string) => new RegExp(`^${displayId}( |$)`);

/** Closes the session the dock shows, with the wrap-up skipped so the worker's next ticks end it. */
async function closeShownSession(page: Page, dock: Locator): Promise<void> {
  await dock.getByRole('button', { name: 'Close session', exact: true }).click();
  const dialog = page.getByRole('dialog');
  await dialog.getByTestId('skip-wrap-up').check();
  await dialog.getByRole('button', { name: 'Close session', exact: true }).click();
  await expect(dialog).toHaveCount(0, { timeout: 15000 });
}

/** Waits until loom's session `id` is deleted, which the worker's close does last but for ending the row. */
async function untilLoomSessionKilled(request: APIRequestContext, id: number): Promise<void> {
  await expect
    .poll(async () => (await stubSessions(request)).find((x) => x.id === id)?.killed ?? false, { timeout: 150_000, intervals: [2000] })
    .toBe(true);
}

/** Picks a default-namespace item's row from the dock's list, opening the list first; a pick never navigates. */
async function pickAgent(dock: Locator, displayId: string): Promise<void> {
  const list = dock.getByTestId('dock-list');
  if (!(await list.isVisible())) await topLineOf(dock).click();
  await list.locator(`[data-row-key="default/${displayId}"]`).click();
  await expect(list).toBeHidden();
  await expect(topLineOf(dock)).toHaveText(names(displayId));
}

/**
 * Sets loom's state for the item's session through the stub, then reads the item's session until the row stores it
 * (`group` and the label, null for none): each read stores loom's state on the row, as the worker's sync would.
 */
async function setAgentState(
  request: APIRequestContext,
  testUser: TestUser,
  projectKey: string,
  itemNumber: number,
  state: Parameters<typeof setStubState>[2],
  stored: { group: string; label: string | null },
): Promise<void> {
  await setStubState(request, await loomSessionId(request, testUser, projectKey, itemNumber), state);
  const url = `${BASE_URL}/api/v1/default/projects/${projectKey}/items/${itemNumber}/agent-session`;
  await expect
    .poll(
      async () => {
        const session = (await (await request.get(url, { headers: { Authorization: `Bearer ${testUser.token}` } })).json()).data.session;
        return { group: session.session_group, label: session.status_label ?? null };
      },
      { timeout: 15000 },
    )
    .toEqual(stored);
}

/**
 * Visits the three places an agent's status shows, in turn: the dock list's row, the project Agents table's badge and
 * the board's pill. At each it calls `check` with that agent's status element, for each of `agents`.
 */
async function onThreeSurfaces<A extends { id: string; title: string }>(
  page: Page,
  projectKey: string,
  agents: A[],
  check: (status: Locator, agent: A) => Promise<void>,
): Promise<void> {
  const dock = dockOf(page);
  await page.goto(`/d/projects/${projectKey}/items`);
  await toggleOf(page).click();
  const list = dock.getByTestId('dock-list');
  if (!(await list.isVisible())) await topLineOf(dock).click();
  await expect(list.getByTestId('dock-row')).toHaveCount(agents.length, { timeout: 15000 });
  for (const agent of agents) await check(list.locator(`[data-row-key="default/${agent.id}"]`).getByTestId('dock-row-status'), agent);

  await page.goto(`/d/projects/${projectKey}/agents`);
  await expect(page.getByTestId('agent-row')).toHaveCount(agents.length, { timeout: 45000 });
  for (const agent of agents) {
    await check(page.getByTestId('agent-row').filter({ hasText: agent.id }).getByTestId('agent-status-badge'), agent);
  }

  await page.goto(`/d/projects/${projectKey}/items?view=board`);
  for (const agent of agents) {
    const card = page.locator('div[draggable]').filter({ hasText: agent.title });
    await check(card.getByTestId('agent-indicator').filter({ visible: true }), agent);
  }
}

test.describe('Agents dock', () => {
  test.describe('on a wide screen', () => {
    test.use({ viewport: { width: 1440, height: 900 } });

    test('Open item from the Agents page, with the dock open, shows the description beside the agent\'s chat', async ({ page, request, testUser, testProject }) => {
      const { repo, item } = await setUpAgentItem(request, testUser, testProject);
      try {
        const description = 'Dock check: the description sits beside the chat.';
        await api.updateWorkItem(request, testUser.token, testProject.key, item.item_number, { description });
        await startAgentAndWait(request, testUser, testProject.key, item.item_number);
        // The row's Open item link goes to the item's page with no query, which leaves the dock as it is: open on the agents.
        await api.setPreference(request, testUser.token, 'dock_open', true);
        await api.setPreference(request, testUser.token, 'dock_view', 'agent');

        await page.goto(`/d/projects/${testProject.key}/agents`);
        const row = page.getByTestId('agent-row').first();
        await expect(row).toBeVisible({ timeout: 45000 });
        await row.getByTestId('agent-row-open-item').click();
        await expect(page).toHaveURL(new RegExp(`/projects/${testProject.key}/items/${item.item_number}$`));

        const dock = dockOf(page);
        await expect(dock).toBeVisible({ timeout: 15000 });
        await expect(dock.getByText(FIRST_TURN)).toBeVisible({ timeout: 15000 });
        await expect(dock.getByRole('region', { name: 'Needs you', exact: true }).getByText(QUESTION)).toBeVisible();

        // Both halves fit one screen with no scrolling.
        await expect(page.getByText(description).filter({ visible: true })).toBeInViewport();
        await expect(dock.getByRole('textbox', { name: 'Reply', exact: true })).toBeInViewport();
        expect(await page.evaluate(() => window.scrollY)).toBe(0);
      } finally {
        await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
      }
    });

    test('hopping between agents keeps a typed reply, and an unsaved comment asks first', async ({ page, request, testUser, testProject }) => {
      const { repo, item: a, displayId: idA } = await setUpAgentItem(request, testUser, testProject);
      try {
        const b = await api.createWorkItem(request, testUser.token, testProject.key, {
          title: 'Second agent item', type: 'task', repository_ids: [repo.id], assignee_id: testUser.id,
        });
        const idB = `${testProject.key}-${b.item_number}`;
        await startAgentAndWait(request, testUser, testProject.key, a.item_number);
        await startAgentAndWait(request, testUser, testProject.key, b.item_number);

        const pageA = new RegExp(`/items/${a.item_number}$`);
        await page.goto(`/d/projects/${testProject.key}/items/${a.item_number}`);
        await toggleOf(page).click();
        const dock = dockOf(page);
        await expect(dock).toBeVisible();
        await expect(topLineOf(dock)).toHaveText(names(idA), { timeout: 15000 });
        await topLineOf(dock).click();
        await expect(dock.getByTestId('dock-list').getByTestId('dock-row')).toHaveCount(2, { timeout: 15000 });
        await topLineOf(dock).click();

        // A typed reply stays with its agent while you look at another, and the page stays put.
        const reply = dock.getByRole('textbox', { name: 'Reply', exact: true });
        await expect(dock.getByText(FIRST_TURN)).toBeVisible({ timeout: 15000 });
        await reply.fill('draft for A');
        await pickAgent(dock, idB);
        await expect(page).toHaveURL(pageA);
        await expect(reply).toHaveValue('');
        await pickAgent(dock, idA);
        await expect(reply).toHaveValue('draft for A');

        // Sending clears it.
        await dock.getByRole('button', { name: 'Send', exact: true }).click();
        await expect(dock.getByText('Noted: draft for A')).toBeVisible({ timeout: 15000 });
        await pickAgent(dock, idB);
        await pickAgent(dock, idA);
        await expect(reply).toHaveValue('');
        await expect(page).toHaveURL(pageA);

        // An unsaved comment on the page stops ↗ to the dock's item and asks.
        await pickAgent(dock, idB);
        await page.getByPlaceholder(/^Add a comment/).fill('half-written comment');
        await dock.getByTestId('dock-open-item').click();
        const dialog = page.getByRole('dialog');
        await expect(dialog.getByRole('heading', { name: 'Unsaved comment', exact: true })).toBeVisible();
        await dialog.getByRole('button', { name: 'Keep editing', exact: true }).click();
        await expect(dialog).not.toBeVisible();
        await expect(page).toHaveURL(pageA);
      } finally {
        await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
      }
    });

    /** Two items of the project, each with a started agent; B is A's sub-item, so B's page links up to A's. */
    async function twoAgentItems(request: APIRequestContext, testUser: TestUser, project: { key: string }) {
      const { repo, item: a, displayId: idA } = await setUpAgentItem(request, testUser, project);
      const b = await api.createWorkItem(request, testUser.token, project.key, {
        title: 'Second agent item', type: 'task', repository_ids: [repo.id], assignee_id: testUser.id,
      });
      const idB = `${project.key}-${b.item_number}`;
      await startAgentAndWait(request, testUser, project.key, a.item_number);
      await startAgentAndWait(request, testUser, project.key, b.item_number);
      await api.linkSubItem(request, testUser.token, project.key, a.item_number, { child_display_id: idB });
      return { repo, a, b, idA, idB };
    }

    test("on an item page with another item's chat open, the dock says so and returns in one click", async ({ page, request, testUser, testProject }) => {
      const { repo, b, idA, idB } = await twoAgentItems(request, testUser, testProject);
      try {
        // A member has no assistant, so nothing here may ask for or make a chat: every POST to /assistant/ is recorded.
        const posts: string[] = [];
        page.on('request', (r) => {
          if (r.method() === 'POST' && new URL(r.url()).pathname.includes('/assistant/')) posts.push(r.url());
        });

        await page.goto(`/d/projects/${testProject.key}/items/${b.item_number}`);
        await toggleOf(page).click();
        const dock = dockOf(page);
        await expect(topLineOf(dock)).toHaveText(names(idB), { timeout: 15000 });
        await expect(dock.getByTestId('dock-mismatch')).toHaveCount(0);

        await pickAgent(dock, idA);
        const line = dock.getByTestId('dock-mismatch');
        await expect(line).toHaveText(new RegExp(`^Showing ${idA}\\. This page is ${idB}\\.`));
        await expect(line).toHaveAttribute('role', 'status');
        const before = posts.length;

        await line.getByTestId('dock-mismatch-back').click();
        await expect(topLineOf(dock)).toHaveText(names(idB));
        await expect(line).toHaveCount(0);
        // The view the dock was on: the agent view, now B's.
        await expect(dock.getByTestId('agent-view')).toBeVisible();
        await expect(dock.getByText(FIRST_TURN)).toBeVisible({ timeout: 15000 });
        expect(posts.slice(before)).toEqual([]);
      } finally {
        await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
      }
    });

    test('at its narrowest the dock wraps the line and keeps its button in reach', async ({ page, request, testUser, testProject }) => {
      const { repo, b, idA, idB } = await twoAgentItems(request, testUser, testProject);
      try {
        await page.goto(`/d/projects/${testProject.key}/items/${b.item_number}`);
        await toggleOf(page).click();
        const dock = dockOf(page);
        await expect(topLineOf(dock)).toHaveText(names(idB), { timeout: 15000 });

        // Drag the dock's left edge far to the right: it stops at its minimum width.
        const handle = page.getByRole('separator', { name: 'Resize the Agents panel', exact: true });
        const box = (await handle.boundingBox())!;
        const y = box.y + box.height / 2;
        await page.mouse.move(box.x + box.width / 2, y);
        await page.mouse.down();
        await page.mouse.move(box.x + box.width / 2 + 600, y, { steps: 10 });
        await page.mouse.up();
        await expect.poll(async () => (await dock.boundingBox())!.width).toBeCloseTo(320, 0);

        await pickAgent(dock, idA);
        const line = dock.getByTestId('dock-mismatch');
        await expect(line).toBeVisible();
        const back = line.getByTestId('dock-mismatch-back');
        await expect(back).toBeInViewport({ ratio: 1 });
        expect(await line.evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(true);
        expect((await dock.boundingBox())!.width).toBeCloseTo(320, 0);
        await back.click();
        await expect(topLineOf(dock)).toHaveText(names(idB));
      } finally {
        await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
      }
    });

    test('at its narrowest the who line stays one row', async ({ page, request, testUser, testProject }) => {
      const { repo, item } = await setUpAgentItem(request, testUser, testProject);
      try {
        await startAgentAndWait(request, testUser, testProject.key, item.item_number);
        await page.goto(`/d/projects/${testProject.key}/items/${item.item_number}`);
        await toggleOf(page).click();
        const dock = dockOf(page);
        const who = dock.getByTestId('dock-who');
        await expect(who.getByTestId('dock-who-name')).toHaveText('Agent', { timeout: 15000 });
        await expect(who.getByTestId('dock-who-word')).toHaveText('Needs you');

        const oneRow = async () => {
          const row = await who.evaluate((el) => {
            const style = getComputedStyle(el);
            return {
              scrollHeight: el.scrollHeight,
              clientHeight: el.clientHeight,
              height: el.getBoundingClientRect().height,
              // One line of text with the row's own padding; the line's height comes from its style.
              oneLine: parseFloat(style.lineHeight) + parseFloat(style.paddingTop) + parseFloat(style.paddingBottom),
            };
          });
          expect(row.scrollHeight).toBe(row.clientHeight);
          expect(row.height).toBeLessThanOrEqual(row.oneLine);
          const word = who.getByTestId('dock-who-word');
          expect(await word.evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(true);
          await expect(word).toBeInViewport({ ratio: 1 });
        };

        // Drag the dock's left edge far to the right: it stops at its minimum width.
        const handle = page.getByRole('separator', { name: 'Resize the Agents panel', exact: true });
        const box = (await handle.boundingBox())!;
        const y = box.y + box.height / 2;
        await page.mouse.move(box.x + box.width / 2, y);
        await page.mouse.down();
        await page.mouse.move(box.x + box.width / 2 + 600, y, { steps: 10 });
        await page.mouse.up();
        await expect.poll(async () => (await dock.boundingBox())!.width).toBeCloseTo(320, 0);
        await oneRow();

        // A phone's narrowest screen.
        await page.setViewportSize({ width: 320, height: 700 });
        await expect.poll(async () => (await dock.boundingBox())!.width).toBeLessThanOrEqual(320);
        await oneRow();
      } finally {
        await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
      }
    });

    test('no line while the dock and the page agree', async ({ page, request, testUser, testProject }) => {
      const { repo, b, idA, idB } = await twoAgentItems(request, testUser, testProject);
      try {
        await page.goto(`/d/projects/${testProject.key}/items/${b.item_number}`);
        await toggleOf(page).click();
        const dock = dockOf(page);
        await expect(topLineOf(dock)).toHaveText(names(idB), { timeout: 15000 });
        await expect(dock.getByTestId('dock-mismatch')).toHaveCount(0);

        // Picked away and back: the line comes and goes with the disagreement.
        await pickAgent(dock, idA);
        await expect(dock.getByTestId('dock-mismatch')).toBeVisible();
        await pickAgent(dock, idB);
        await expect(dock.getByTestId('dock-mismatch')).toHaveCount(0);
        await expect(dock.getByTestId('dock-elsewhere')).toHaveCount(0);
      } finally {
        await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
      }
    });

    test('on a page with no item the top line is marked, with no button', async ({ page, request, testUser, testProject }) => {
      const { repo, a, idA } = await twoAgentItems(request, testUser, testProject);
      try {
        await page.goto(`/d/projects/${testProject.key}/items/${a.item_number}`);
        await toggleOf(page).click();
        const dock = dockOf(page);
        await expect(topLineOf(dock)).toHaveText(names(idA), { timeout: 15000 });
        await expect(dock.getByTestId('dock-elsewhere')).toHaveCount(0);

        // To the project's list page by the sidebar, which keeps the app mounted and the dock on A.
        await page.locator('nav.hidden.sm\\:block').getByRole('link', { name: 'Items', exact: true }).click();
        await expect(page).toHaveURL(new RegExp(`/projects/${testProject.key}/items$`));
        const mark = dock.getByTestId('dock-elsewhere');
        await expect(mark).toBeVisible();
        await expect(mark).toHaveAccessibleName('Not the page you are on');
        await expect(topLineOf(dock)).toHaveText(names(idA));
        await expect(dock.getByTestId('dock-mismatch')).toHaveCount(0);
        // The mark is not inside the heading button, whose name stays the item's.
        await expect(topLineOf(dock).getByTestId('dock-elsewhere')).toHaveCount(0);
      } finally {
        await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
      }
    });

    test("unkept, the dock shows each item page's own item", async ({ page, request, testUser, testProject }) => {
      const { repo, a, b, idA, idB } = await twoAgentItems(request, testUser, testProject);
      try {
        await page.goto(`/d/projects/${testProject.key}/items/${a.item_number}`);
        await toggleOf(page).click();
        const dock = dockOf(page);
        await expect(topLineOf(dock)).toHaveText(names(idA), { timeout: 15000 });
        await expect(dock.getByTestId('dock-keep')).toHaveAttribute('aria-pressed', 'false');

        await goWithinApp(page, `/d/projects/${testProject.key}/items/${b.item_number}`);
        await expect(topLineOf(dock)).toHaveText(names(idB), { timeout: 15000 });
        await expect(dock.getByTestId('dock-mismatch')).toHaveCount(0);
        await goWithinApp(page, `/d/projects/${testProject.key}/items/${a.item_number}`);
        await expect(topLineOf(dock)).toHaveText(names(idA), { timeout: 15000 });
      } finally {
        await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
      }
    });

    test('kept, the dock keeps its chat across item pages and says so', async ({ page, request, testUser, testProject }) => {
      const { repo, a, b, idA, idB } = await twoAgentItems(request, testUser, testProject);
      try {
        await page.goto(`/d/projects/${testProject.key}/items/${a.item_number}`);
        await toggleOf(page).click();
        const dock = dockOf(page);
        await expect(topLineOf(dock)).toHaveText(names(idA), { timeout: 15000 });
        const keep = dock.getByTestId('dock-keep');
        await expect(keep).toHaveAccessibleName('Keep this chat while you browse');
        await keep.click();
        await expect(keep).toHaveAttribute('aria-pressed', 'true');

        // B's page: still A, and the line names both.
        await goWithinApp(page, `/d/projects/${testProject.key}/items/${b.item_number}`);
        const line = dock.getByTestId('dock-mismatch');
        await expect(line).toHaveText(new RegExp(`^Kept on ${idA}\\. This page is ${idB}\\.`));
        await expect(topLineOf(dock)).toHaveText(names(idA));
        await expect(keep).toHaveAttribute('aria-pressed', 'true');

        // A page with no item: still A, and nothing says "elsewhere": the pressed pin says why. The line was up for B's
        // page, so its going is what shows the provider has taken the new route; only then is the mark's absence a fact.
        await goWithinApp(page, `/d/projects/${testProject.key}/items?view=board`);
        await expect(line).toHaveCount(0);
        await expect(page).toHaveURL(/items\?view=board$/);
        await expect(topLineOf(dock)).toHaveText(names(idA));
        await expect(dock.getByTestId('dock-elsewhere')).toHaveCount(0);
        await expect(keep).toHaveAttribute('aria-pressed', 'true');

        // Follow the page, on B's page: B shows and the pin is off.
        await goWithinApp(page, `/d/projects/${testProject.key}/items/${b.item_number}`);
        await expect(line).toBeVisible();
        const back = line.getByTestId('dock-mismatch-back');
        await expect(back).toHaveText('Follow the page');
        await back.click();
        await expect(topLineOf(dock)).toHaveText(names(idB));
        await expect(line).toHaveCount(0);
        await expect(keep).toHaveAttribute('aria-pressed', 'false');
        await expect(dock.getByTestId('agent-view')).toBeVisible();

        // Off, it follows again.
        await goWithinApp(page, `/d/projects/${testProject.key}/items/${a.item_number}`);
        await expect(topLineOf(dock)).toHaveText(names(idA));
      } finally {
        await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
      }
    });

    test('pressing the pin again turns it off and shows the page', async ({ page, request, testUser, testProject }) => {
      const { repo, a, b, idA, idB } = await twoAgentItems(request, testUser, testProject);
      try {
        await page.goto(`/d/projects/${testProject.key}/items/${a.item_number}`);
        await toggleOf(page).click();
        const dock = dockOf(page);
        await expect(topLineOf(dock)).toHaveText(names(idA), { timeout: 15000 });
        const keep = dock.getByTestId('dock-keep');
        await keep.click();
        await goWithinApp(page, `/d/projects/${testProject.key}/items/${b.item_number}`);
        await expect(dock.getByTestId('dock-mismatch')).toHaveText(new RegExp(`^Kept on ${idA}`));

        await keep.click();
        await expect(keep).toHaveAttribute('aria-pressed', 'false');
        await expect(topLineOf(dock)).toHaveText(names(idB));
        await expect(dock.getByTestId('dock-mismatch')).toHaveCount(0);
        expect(await page.evaluate(() => sessionStorage.getItem('weaver.dock.keep'))).toBeNull();
      } finally {
        await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
      }
    });

    test("a pick in the dock's list keeps the pin on", async ({ page, request, testUser, testProject }) => {
      const { repo, a, b, idA, idB } = await twoAgentItems(request, testUser, testProject);
      try {
        await page.goto(`/d/projects/${testProject.key}/items/${a.item_number}`);
        await toggleOf(page).click();
        const dock = dockOf(page);
        await expect(topLineOf(dock)).toHaveText(names(idA), { timeout: 15000 });
        const keep = dock.getByTestId('dock-keep');
        await keep.click();
        await expect(keep).toHaveAttribute('aria-pressed', 'true');

        // A third page, with no item: the pick keeps the pin and the dock now keeps B.
        await goWithinApp(page, `/d/projects/${testProject.key}/items?view=board`);
        await expect(page).toHaveURL(/items\?view=board$/);
        await pickAgent(dock, idB);
        await expect(keep).toHaveAttribute('aria-pressed', 'true');

        await goWithinApp(page, `/d/projects/${testProject.key}/items/${a.item_number}`);
        await expect(topLineOf(dock)).toHaveText(names(idB));
        await expect(dock.getByTestId('dock-mismatch')).toHaveText(new RegExp(`^Kept on ${idB}\\. This page is ${idA}\\.`));
        await expect(keep).toHaveAttribute('aria-pressed', 'true');
        // The record follows the pick.
        const stored = await page.evaluate(() => sessionStorage.getItem('weaver.dock.keep'));
        expect(JSON.parse(stored ?? 'null')).toMatchObject({ item: { project_key: testProject.key, number: b.item_number }, view: 'agent' });
      } finally {
        await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
      }
    });

    test('a link that names an item turns the pin off', async ({ page, request, testUser, testProject }) => {
      const { repo, a, b, idA, idB } = await twoAgentItems(request, testUser, testProject);
      try {
        await page.goto(`/d/projects/${testProject.key}/items/${a.item_number}`);
        await toggleOf(page).click();
        const dock = dockOf(page);
        await expect(topLineOf(dock)).toHaveText(names(idA), { timeout: 15000 });
        const keep = dock.getByTestId('dock-keep');
        await keep.click();
        await expect(keep).toHaveAttribute('aria-pressed', 'true');

        await page.goto(`/d/projects/${testProject.key}/items/${b.item_number}?tab=agent`);
        await expect(dock).toBeVisible({ timeout: 15000 });
        await expect(topLineOf(dock)).toHaveText(names(idB), { timeout: 15000 });
        await expect(dock.getByTestId('agent-view')).toBeVisible();
        await expect(keep).toHaveAttribute('aria-pressed', 'false');
        await expect(dock.getByTestId('dock-mismatch')).toHaveCount(0);
        expect(await page.evaluate(() => sessionStorage.getItem('weaver.dock.keep'))).toBeNull();
      } finally {
        await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
      }
    });

    test('the pin lasts through a reload, and a link on that load still wins', async ({ page, request, testUser, testProject }) => {
      const { repo, a, b, idA, idB } = await twoAgentItems(request, testUser, testProject);
      try {
        const saved = dockSaved(page);
        await page.goto(`/d/projects/${testProject.key}/items/${a.item_number}`);
        await toggleOf(page).click();
        await saved;
        const dock = dockOf(page);
        await expect(topLineOf(dock)).toHaveText(names(idA), { timeout: 15000 });
        const keep = dock.getByTestId('dock-keep');
        await keep.click();
        await goWithinApp(page, `/d/projects/${testProject.key}/items/${b.item_number}`);
        await expect(dock.getByTestId('dock-mismatch')).toBeVisible();

        // B's page, reloaded: the dock still keeps A.
        await reloadReadingPreferences(page);
        await expect(dock).toBeVisible({ timeout: 15000 });
        await expect(topLineOf(dock)).toHaveText(names(idA), { timeout: 15000 });
        await expect(keep).toHaveAttribute('aria-pressed', 'true');
        await expect(dock.getByTestId('dock-mismatch')).toHaveText(new RegExp(`^Kept on ${idA}\\. This page is ${idB}\\.`));
        await expect(dock.getByTestId('agent-view')).toBeVisible();

        // A link that names an item, on a load with the pin stored, wins.
        await page.goto(`/d/projects/${testProject.key}/items/${b.item_number}?tab=agent`);
        await expect(dock).toBeVisible({ timeout: 15000 });
        await expect(topLineOf(dock)).toHaveText(names(idB), { timeout: 15000 });
        await expect(keep).toHaveAttribute('aria-pressed', 'false');
        await expect(dock.getByTestId('dock-mismatch')).toHaveCount(0);
      } finally {
        await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
      }
    });

    test("a pin is its user's: the next user signed in on the tab does not inherit it", async ({ page, request, testUser, testProject }) => {
      const { repo, a, b, idA, idB } = await twoAgentItems(request, testUser, testProject);
      const email = `e2e-pin-${randomUUID().slice(0, 8)}@test.local`;
      const created = await api.createUser(request, getAdminToken(), email, 'Second Pin User');
      const temp = await api.login(request, email, created.temporary_password);
      const password = 'TestPass123!';
      await api.changePassword(request, temp.token, created.temporary_password, password);
      const second = await api.login(request, email, password);
      try {
        await api.addMember(request, testUser.token, testProject.key, second.user.id, 'member');
        await api.setPreference(request, second.token, 'welcome_dismissed', true);
        await api.setPreference(request, second.token, 'dock_open', true);
        await api.setPreference(request, second.token, 'dock_view', 'agent');

        // User 1 keeps A and moves to B's page.
        await page.goto(`/d/projects/${testProject.key}/items/${a.item_number}`);
        await toggleOf(page).click();
        const dock = dockOf(page);
        await expect(topLineOf(dock)).toHaveText(names(idA), { timeout: 15000 });
        await dock.getByTestId('dock-keep').click();
        await goWithinApp(page, `/d/projects/${testProject.key}/items/${b.item_number}`);
        await expect(dock.getByTestId('dock-mismatch')).toBeVisible();

        // Signs out: the tab's storage outlives the session.
        await page.locator('nav').first().getByRole('button', { name: testUser.displayName }).click();
        await page.getByRole('button', { name: 'Sign out' }).click();
        await expect(page).toHaveURL(/\/login/, { timeout: 10000 });
        expect(await page.evaluate(() => sessionStorage.getItem('weaver.dock.keep'))).not.toBeNull();

        // The sign-in page is reloaded, so user 2 meets no query cache of user 1's (an in-app sign-out keeps it, and the
        // dock's agent fallback can pick user 1's cached agent on user 2's first pass); the tab's storage stays.
        await page.reload();
        await expect(page.getByLabel('Email')).toBeVisible({ timeout: 15000 });
        expect(await page.evaluate(() => sessionStorage.getItem('weaver.dock.keep'))).not.toBeNull();

        // Records every moment the dock says it keeps something, from here on.
        await page.evaluate(() => {
          const seen: string[] = [];
          (window as unknown as { __seenKept: string[] }).__seenKept = seen;
          const look = () => {
            if (document.querySelector('[data-testid="dock-mismatch"]')?.textContent?.startsWith('Kept')) seen.push('line');
            if (document.querySelector('[data-testid="dock-keep"][aria-pressed="true"]')) seen.push('pressed');
          };
          new MutationObserver(look).observe(document.body, { childList: true, subtree: true, attributes: true, characterData: true });
        });

        // User 2 signs in on the same tab.
        await page.getByLabel('Email').fill(email);
        await page.getByLabel('Password').fill(password);
        await page.getByRole('button', { name: 'Sign in', exact: true }).click();
        // A deliberate sign-out carries no page along, so user 2 lands on the projects page, where the dock's provider
        // mounts and reads the tab's storage: a pin restored there would show on the landing page already.
        await expect(page).toHaveURL(/\/d\/projects$/, { timeout: 15000 });
        await expect(dock).toBeVisible({ timeout: 15000 });
        await expect(dock.locator('[data-testid="dock-keep"][aria-pressed="true"]')).toHaveCount(0);
        // Then to B's page inside the app, which keeps the provider (and the observer above) alive.
        await goWithinApp(page, `/d/projects/${testProject.key}/items/${b.item_number}`);
        await expect(page).toHaveURL(new RegExp(`/items/${b.item_number}$`), { timeout: 15000 });
        await expect(topLineOf(dock)).toHaveText(names(idB), { timeout: 15000 });
        await expect(dock.getByTestId('dock-keep')).toHaveAttribute('aria-pressed', 'false');
        await expect(dock.getByTestId('dock-mismatch')).toHaveCount(0);
        await page.waitForTimeout(1000);
        expect(await page.evaluate(() => (window as unknown as { __seenKept: string[] }).__seenKept)).toEqual([]);
        expect(await page.evaluate(() => sessionStorage.getItem('weaver.dock.keep'))).toBeNull();
      } finally {
        await api.deactivateUser(request, getAdminToken(), second.user.id).catch(() => {});
        await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
      }
    });

    test('the toggle works from the keyboard', async ({ page, request, testUser, testProject }) => {
      const { repo, a, idA } = await twoAgentItems(request, testUser, testProject);
      try {
        await page.goto(`/d/projects/${testProject.key}/items/${a.item_number}`);
        await toggleOf(page).click();
        const dock = dockOf(page);
        await expect(topLineOf(dock)).toHaveText(names(idA), { timeout: 15000 });

        // From the top line's first button: the item's link, then the toggle.
        await topLineOf(dock).focus();
        await page.keyboard.press('Tab');
        await expect(dock.getByTestId('dock-open-item')).toBeFocused();
        await page.keyboard.press('Tab');
        const keep = dock.getByRole('button', { name: 'Keep this chat while you browse', exact: true });
        await expect(keep).toBeFocused();
        await expect(keep).toHaveAttribute('aria-pressed', 'false');
        await page.keyboard.press('Space');
        await expect(keep).toHaveAttribute('aria-pressed', 'true');
        await expect(dock.getByRole('button', { name: 'Keep this chat while you browse', exact: true, pressed: true })).toBeFocused();
        await page.keyboard.press('Space');
        await expect(keep).toHaveAttribute('aria-pressed', 'false');
      } finally {
        await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
      }
    });

    test('moving from one item page to the next never shows the line', async ({ page, request, testUser, testProject }) => {
      const { repo, a, b, idA, idB } = await twoAgentItems(request, testUser, testProject);
      try {
        await page.goto(`/d/projects/${testProject.key}/items/${b.item_number}`);
        await toggleOf(page).click();
        const dock = dockOf(page);
        await expect(topLineOf(dock)).toHaveText(names(idB), { timeout: 15000 });

        // Records any line or mark that is ever put on the page, however briefly.
        await page.evaluate(() => {
          const seen: string[] = [];
          (window as unknown as { __seenMismatch: string[] }).__seenMismatch = seen;
          const note = (el: Element) => {
            for (const hit of [el, ...Array.from(el.querySelectorAll('[data-testid]'))]) {
              const id = hit.getAttribute('data-testid');
              if (id === 'dock-mismatch' || id === 'dock-elsewhere') seen.push(id);
            }
          };
          new MutationObserver((records) => {
            for (const r of records) r.addedNodes.forEach((n) => n instanceof Element && note(n));
          }).observe(document.body, { childList: true, subtree: true });
        });

        // B is A's sub-item: its parent breadcrumb is a link to A's page.
        await page.getByRole('navigation', { name: 'Parent' }).getByRole('link').click();
        await expect(page).toHaveURL(new RegExp(`/items/${a.item_number}$`));
        await expect(topLineOf(dock)).toHaveText(names(idA), { timeout: 15000 });
        // Let the lookups and polls settle: the line must not show late either.
        await page.waitForTimeout(1500);
        expect(await page.evaluate(() => (window as unknown as { __seenMismatch: string[] }).__seenMismatch)).toEqual([]);
      } finally {
        await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
      }
    });

    test('the top-bar count follows the agents waiting on you', async ({ page, request, testUser, testProject }) => {
      const { repo, item: a, displayId: idA } = await setUpAgentItem(request, testUser, testProject);
      try {
        const b = await api.createWorkItem(request, testUser.token, testProject.key, {
          title: 'Second agent item', type: 'task', repository_ids: [repo.id], assignee_id: testUser.id,
        });
        await startAgentAndWait(request, testUser, testProject.key, a.item_number);
        await startAgentAndWait(request, testUser, testProject.key, b.item_number);

        await page.goto('/d/projects');
        const badge = page.getByTestId('agent-dock-toggle');
        await expect(badge).toContainText('2', { timeout: 45000 });

        // Opened away from any item, the dock shows the first agent: A, started first.
        await toggleOf(page).click();
        const dock = dockOf(page);
        await expect(topLineOf(dock)).toHaveText(names(idA), { timeout: 15000 });
        const needsYou = dock.getByRole('region', { name: 'Needs you', exact: true });
        await expect(needsYou.getByText(QUESTION)).toBeVisible({ timeout: 15000 });

        await needsYou.getByRole('radio', { name: 'Small fix' }).check();
        await needsYou.getByRole('button', { name: 'Answer', exact: true }).click();
        await expect(dock.getByText('Got it: Small fix. Working on it now.')).toBeVisible({ timeout: 15000 });
        await expect(badge).toHaveText('1', { timeout: 45000 });
      } finally {
        await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
      }
    });

    test('the list groups agents that need an answer apart from finished ones', async ({ page, request, testUser, testProject }) => {
      const { repo, item: asking, displayId: idAsking } = await setUpAgentItem(request, testUser, testProject);
      try {
        const finished = await api.createWorkItem(request, testUser.token, testProject.key, {
          title: 'Second agent item', type: 'task', repository_ids: [repo.id], assignee_id: testUser.id,
        });
        const idFinished = `${testProject.key}-${finished.item_number}`;
        await startAgentAndWait(request, testUser, testProject.key, asking.item_number);
        await startAgentAndWait(request, testUser, testProject.key, finished.item_number);
        await driveAgent(request, testUser, testProject.key, finished.item_number, 'finished');

        await page.goto(`/d/projects/${testProject.key}/items/${asking.item_number}`);
        await toggleOf(page).click();
        const dock = dockOf(page);
        await topLineOf(dock).click();
        const list = dock.getByTestId('dock-list');
        await expect(list.getByTestId('dock-row')).toHaveCount(2, { timeout: 15000 });

        const answer = list.getByRole('group', { name: 'Needs your answer', exact: true });
        const review = list.getByRole('group', { name: 'Finished, to review', exact: true });
        await expect(answer.locator(`[data-row-key="default/${idAsking}"]`)).toHaveCount(1);
        await expect(answer.getByTestId('dock-row')).toHaveCount(1);
        await expect(review.locator(`[data-row-key="default/${idFinished}"]`)).toHaveCount(1);
        await expect(review.getByTestId('dock-row')).toHaveCount(1);
        await expect(list.getByRole('group', { name: 'Waiting on you', exact: true })).toHaveCount(0);
      } finally {
        await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
      }
    });

    test('a row says its status, and a waiting row what is asked and for how long', async ({ page, request, testUser, testProject }) => {
      const { repo, item: asking, displayId: idAsking } = await setUpAgentItem(request, testUser, testProject);
      try {
        const make = (title: string) =>
          api.createWorkItem(request, testUser.token, testProject.key, {
            title, type: 'task', repository_ids: [repo.id], assignee_id: testUser.id,
          });
        const finished = await make('Finished agent item');
        const working = await make('Working agent item');
        const idFinished = `${testProject.key}-${finished.item_number}`;
        const idWorking = `${testProject.key}-${working.item_number}`;
        for (const n of [asking.item_number, finished.item_number, working.item_number]) {
          await startAgentAndWait(request, testUser, testProject.key, n);
        }
        await driveAgent(request, testUser, testProject.key, finished.item_number, 'finished');
        await driveAgent(request, testUser, testProject.key, working.item_number, 'working');

        await page.goto(`/d/projects/${testProject.key}/items/${asking.item_number}`);
        await toggleOf(page).click();
        const dock = dockOf(page);
        await topLineOf(dock).click();
        const list = dock.getByTestId('dock-list');
        await expect(list.getByTestId('dock-row')).toHaveCount(3, { timeout: 15000 });
        const row = (id: string) => list.locator(`[data-row-key="default/${id}"]`);

        await expect(row(idAsking).getByTestId('dock-row-status')).toHaveText('Needs you');
        await expect(row(idAsking).getByTestId('dock-row-wait')).toContainText('Claude asked a question');
        await expect(row(idAsking).getByTestId('dock-row-wait')).toHaveText(/Waiting (< 1m|\d+m)/);
        await expect(row(idFinished).getByTestId('dock-row-wait')).toHaveText(/Finished (< 1m|\d+m) ago/);
        await expect(row(idWorking).getByTestId('dock-row-status')).toHaveText('Working');
        await expect(row(idWorking).getByTestId('dock-row-wait')).toHaveCount(0);
      } finally {
        await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
      }
    });

    test('an agent waiting on a job, one never started and one asked a flow question each say so', async ({ page, request, testUser, testProject }) => {
      test.setTimeout(120_000);
      const { repo, item: waiting, displayId: idWaiting } = await setUpAgentItem(request, testUser, testProject);
      try {
        const make = (title: string) =>
          api.createWorkItem(request, testUser.token, testProject.key, {
            title, type: 'task', repository_ids: [repo.id], assignee_id: testUser.id,
          });
        const unstarted = await make('Never started agent item');
        const flow = await make('Flow asks agent item');
        for (const n of [waiting.item_number, unstarted.item_number, flow.item_number]) {
          await startAgentAndWait(request, testUser, testProject.key, n);
        }
        const key = testProject.key;
        await setAgentState(request, testUser, key, waiting.item_number, { status: 'Ready', group: 'working', verdict: 'waiting' }, { group: 'working', label: 'Waiting' });
        await setAgentState(request, testUser, key, unstarted.item_number, { status: 'Ready', group: 'paused', label: 'Not started' }, { group: 'paused', label: 'Not started' });
        await setAgentState(request, testUser, key, flow.item_number, { status: 'Ready', group: 'needs_you', label: 'Flow asks' }, { group: 'needs_you', label: 'Flow asks' });

        const agents = [
          { id: idWaiting, title: 'Fix login redirect', word: 'Waiting on a job' },
          { id: `${key}-${unstarted.item_number}`, title: 'Never started agent item', word: 'Not started' },
          { id: `${key}-${flow.item_number}`, title: 'Flow asks agent item', word: 'Flow asks' },
        ];
        await onThreeSurfaces(page, key, agents, async (status, agent) => {
          await expect(status).toHaveText(agent.word, { timeout: 15000 });
        });
      } finally {
        await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
      }
    });

    test('the same agent has one colour in the dock, the table and the board', async ({ page, request, testUser, testProject }) => {
      test.setTimeout(120_000);
      const { repo, item: waiting, displayId: idWaiting } = await setUpAgentItem(request, testUser, testProject);
      try {
        const asking = await api.createWorkItem(request, testUser.token, testProject.key, {
          title: 'Needs an answer agent item', type: 'task', repository_ids: [repo.id], assignee_id: testUser.id,
        });
        await startAgentAndWait(request, testUser, testProject.key, waiting.item_number);
        await startAgentAndWait(request, testUser, testProject.key, asking.item_number);
        await setAgentState(
          request, testUser, testProject.key, waiting.item_number,
          { status: 'Ready', group: 'working', verdict: 'waiting' }, { group: 'working', label: 'Waiting' },
        );

        const agents = [
          { id: idWaiting, title: 'Fix login redirect', meaning: 'waiting' },
          { id: `${testProject.key}-${asking.item_number}`, title: 'Needs an answer agent item', meaning: 'answer' },
        ];
        await onThreeSurfaces(page, testProject.key, agents, async (status, agent) => {
          await expect(status).toHaveAttribute('data-agent-meaning', agent.meaning, { timeout: 15000 });
        });
      } finally {
        await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
      }
    });

    test('on the agent view the who line follows the pane within its poll, not the lists\'', async ({ page, request, testUser, testProject }) => {
      test.setTimeout(120_000);
      const { repo, item } = await setUpAgentItem(request, testUser, testProject);
      try {
        await startAgentAndWait(request, testUser, testProject.key, item.item_number);
        const id = await loomSessionId(request, testUser, testProject.key, item.item_number);
        await api.setPreference(request, testUser.token, 'dock_open', true);
        await api.setPreference(request, testUser.token, 'dock_view', 'agent');
        // A loom without a stream: the stream's signals refetch the lists with the view, so only the poll is left to tell them apart.
        await page.route('**/agent-session/stream', (route) =>
          route.fulfill({ status: 200, contentType: 'text/event-stream', body: 'event: ready\ndata: {"live":false}\n\n' }),
        );
        await page.goto(`/d/projects/${testProject.key}/items/${item.item_number}`);
        const dock = dockOf(page);
        const word = dock.getByTestId('dock-who-word');
        const dot = word.locator('[data-agent-meaning]');
        const badge = dock.getByTestId('agent-status-badge').first();
        await expect(word).toHaveText('Needs you', { timeout: 30000 });

        // The agent works: the wait on the user ends, so the lists refetch (the one change the old rule saw).
        await setStubState(request, id, { status: 'Running', group: 'working', verdict: 'stopped' });
        await expect(word).toHaveText('Working', { timeout: 45000 });
        await expect(badge).toHaveAttribute('data-agent-meaning', 'working', { timeout: 15000 });

        // Then it changes to another state that does not wait on the user, with no read of the item's session
        // by the test: only the pane's poll (or its stream) sees it, and the lists poll every 30 s. The who line
        // and its dot must follow the pane within 15 s.
        const states = [
          { state: { status: 'Ready', group: 'your_turn', verdict: 'stopped' }, word: 'Idle', meaning: 'idle' },
          { state: { status: 'Ready', group: 'working', verdict: 'waiting' }, word: 'Waiting on a job', meaning: 'waiting' },
        ];
        for (const next of states) {
          await setStubState(request, id, next.state);
          await expect(badge).toHaveAttribute('data-agent-meaning', next.meaning, { timeout: 15000 });
          await expect(word).toHaveText(next.word, { timeout: 15000 });
          await expect(dot).toHaveAttribute('data-agent-meaning', next.meaning, { timeout: 15000 });
        }
      } finally {
        await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
      }
    });

    test('with a loom that sends no label the words are today\'s, and "Your turn" reads "Idle"', async ({ page, request, testUser, testProject }) => {
      test.setTimeout(120_000);
      const { repo, item: idle, displayId: idIdle } = await setUpAgentItem(request, testUser, testProject);
      try {
        const asking = await api.createWorkItem(request, testUser.token, testProject.key, {
          title: 'Needs an answer agent item', type: 'task', repository_ids: [repo.id], assignee_id: testUser.id,
        });
        await startAgentAndWait(request, testUser, testProject.key, idle.item_number);
        await startAgentAndWait(request, testUser, testProject.key, asking.item_number);
        // A turn that ended with no verdict that waits on the user, and an agent still asking: neither with a label.
        await setAgentState(
          request, testUser, testProject.key, idle.item_number,
          { status: 'Ready', group: 'your_turn', verdict: 'stopped', label: null }, { group: 'your_turn', label: null },
        );
        await setAgentState(request, testUser, testProject.key, asking.item_number, { label: null }, { group: 'needs_you', label: null });

        const agents = [
          { id: idIdle, title: 'Fix login redirect', word: 'Idle' },
          { id: `${testProject.key}-${asking.item_number}`, title: 'Needs an answer agent item', word: 'Needs you' },
        ];
        await onThreeSurfaces(page, testProject.key, agents, async (status, agent) => {
          await expect(status).toHaveText(agent.word, { timeout: 15000 });
        });
      } finally {
        await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
      }
    });

    test('a long question never widens the list', async ({ page, request, testUser, testProject }) => {
      const { repo, item, displayId } = await setUpAgentItem(request, testUser, testProject);
      try {
        await api.updateWorkItem(request, testUser.token, testProject.key, item.item_number, { title: 'x'.repeat(300) });
        await startAgentAndWait(request, testUser, testProject.key, item.item_number);
        await page.goto(`/d/projects/${testProject.key}/items/${item.item_number}`);
        await toggleOf(page).click();
        const dock = dockOf(page);

        // Drag the dock's left edge far to the right: it stops at its minimum width.
        const handle = page.getByRole('separator', { name: 'Resize the Agents panel', exact: true });
        await expect(handle).toBeVisible();
        const box = (await handle.boundingBox())!;
        const y = box.y + box.height / 2;
        await page.mouse.move(box.x + box.width / 2, y);
        await page.mouse.down();
        await page.mouse.move(box.x + box.width / 2 + 600, y, { steps: 10 });
        await page.mouse.up();
        await expect.poll(async () => (await dock.boundingBox())!.width).toBeCloseTo(320, 0);

        await topLineOf(dock).click();
        const list = dock.getByTestId('dock-list');
        const row = list.locator(`[data-row-key="default/${displayId}"]`);
        await expect(row.getByTestId('dock-row-wait')).toContainText('Claude asked a question', { timeout: 15000 });
        const nav = list.getByRole('navigation');
        const fits = await nav.evaluate((el) => el.scrollWidth <= el.clientWidth);
        expect(fits).toBe(true);
      } finally {
        await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
      }
    });

    test('the button, the close button and Ctrl+; toggle the dock, from inside the reply box too', async ({ page, request, testUser, testProject }) => {
      const { repo, item } = await setUpAgentItem(request, testUser, testProject);
      try {
        await startAgentAndWait(request, testUser, testProject.key, item.item_number);
        await page.goto(`/d/projects/${testProject.key}/items/${item.item_number}`);
        const toggle = toggleOf(page);
        const dock = dockOf(page);
        await expect(toggle).toHaveAttribute('aria-pressed', 'false');

        await toggle.click();
        await expect(dock).toBeVisible();
        await expect(toggle).toHaveAttribute('aria-pressed', 'true');
        await dock.getByRole('button', { name: 'Hide the Agents panel', exact: true }).click();
        await expect(dock).toBeHidden();
        await expect(toggle).toHaveAttribute('aria-pressed', 'false');

        await page.keyboard.press('Control+;');
        await expect(dock).toBeVisible();

        // The shortcut works while typing, too.
        const reply = dock.getByRole('textbox', { name: 'Reply', exact: true });
        await expect(reply).toBeVisible({ timeout: 15000 });
        await reply.focus();
        await page.keyboard.press('Control+;');
        await expect(dock).toBeHidden();
      } finally {
        await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
      }
    });

    test('the hide control says Hide and hides the dock', async ({ page, request, testUser, testProject }) => {
      const { repo, item } = await setUpAgentItem(request, testUser, testProject);
      try {
        await startAgentAndWait(request, testUser, testProject.key, item.item_number);
        await page.goto(`/d/projects/${testProject.key}/items/${item.item_number}`);
        const dock = dockOf(page);
        await toggleOf(page).click();
        await expect(dock).toBeVisible();

        const hide = dock.getByRole('button', { name: 'Hide the Agents panel', exact: true });
        await expect(hide).toBeVisible();
        // The top line's ✕ is for closing a chat or an agent, never for hiding the panel.
        await expect(dock.getByRole('button', { name: 'Close the Agents panel', exact: true })).toHaveCount(0);
        await hide.hover();
        const tip = dock.getByText('Hide (Ctrl+;)', { exact: true });
        await expect(tip).toHaveCSS('opacity', '1');

        await hide.click();
        await expect(page.getByTestId('dock')).toHaveCount(0);
      } finally {
        await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
      }
    });

    test("a member's dock is their agents alone, and opens where their Agents dock was", async ({ page, request, testUser, testProject }) => {
      const { repo, item, displayId } = await setUpAgentItem(request, testUser, testProject);
      try {
        await startAgentAndWait(request, testUser, testProject.key, item.item_number);
        // The Agents dock was open at 520 before the one dock: it opens there, never having saved its own keys.
        await api.setPreference(request, testUser.token, 'agent_dock_open', true);
        await api.setPreference(request, testUser.token, 'agent_dock_width', 520);

        const settingsRead = page.waitForResponse((r) => new URL(r.url()).pathname.endsWith('/api/v1/settings/public'));
        await page.goto('/d/projects');
        await settingsRead;
        const dock = dockOf(page);
        await expect(dock).toBeVisible({ timeout: 15000 });
        await expect.poll(async () => (await dock.boundingBox())!.width).toBeCloseTo(520, 0);
        await expect(topLineOf(dock)).toHaveText(names(displayId), { timeout: 15000 });

        // No assistant: no ✦, no switch, and no General row; the list is the member's agents.
        await expect(page.getByTestId('assistant-toggle')).toHaveCount(0);
        await expect(dock.getByTestId('dock-tabs')).toHaveCount(0);
        await topLineOf(dock).click();
        const list = dock.getByTestId('dock-list');
        await expect(list.getByTestId('dock-row')).toHaveCount(1, { timeout: 15000 });
        await expect(list.locator('[data-row-key="general"]')).toHaveCount(0);
        await expect(list.locator(`[data-row-key="default/${displayId}"]`)).toBeVisible();
      } finally {
        await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
      }
    });

    test("when your agents can't be listed, the dock's list says so, never that you have none", async ({ page }) => {
      await page.route('**/api/v1/user/agent-sessions', (r) =>
        r.fulfill({ status: 500, contentType: 'application/json', body: '{"error":"boom"}' }));
      await page.goto('/d/projects');
      await toggleOf(page).click();
      const dock = dockOf(page);
      // The query retries once before it gives up; the agent view says so first.
      await expect(dock.getByText("Couldn't load your agents.", { exact: true })).toBeVisible({ timeout: 15000 });

      await topLineOf(dock).click();
      const list = dock.getByTestId('dock-list');
      await expect(list.getByText("Couldn't load your agents.", { exact: true })).toBeVisible();
      await expect(list.getByText(/^No agents are running for you/)).toHaveCount(0);
    });

    test('?tab=agent opens the dock, even after you closed it', async ({ page, request, testUser, testProject }) => {
      const { repo, item } = await setUpAgentItem(request, testUser, testProject);
      try {
        await startAgentAndWait(request, testUser, testProject.key, item.item_number);
        const path = `/d/projects/${testProject.key}/items/${item.item_number}`;
        const dock = dockOf(page);

        let saved = dockSaved(page);
        await page.goto(`${path}?tab=agent`);
        await expect(dock).toBeVisible({ timeout: 15000 });
        await expect(page).toHaveURL(new RegExp(`/items/${item.item_number}$`));
        await expect(page.getByPlaceholder(/^Add a comment/)).toBeVisible();
        await saved;

        // Closed, it stays closed across a reload.
        saved = dockSaved(page);
        await dock.getByRole('button', { name: 'Hide the Agents panel', exact: true }).click();
        await saved;
        // The dock is closed before the preferences arrive, too: wait for the read, and check it holds the saved value.
        const prefs = await reloadReadingPreferences(page);
        expect(prefs.find((p) => p.key === 'dock_open')?.value).toBe(false);
        await expect(page.getByPlaceholder(/^Add a comment/)).toBeVisible();
        await expect(dock).toBeHidden();

        // ?tab=agent opens it again, and that sticks too.
        saved = dockSaved(page);
        await page.goto(`${path}?tab=agent`);
        await expect(dock).toBeVisible({ timeout: 15000 });
        await saved;
        await page.reload();
        await expect(dock).toBeVisible({ timeout: 15000 });
      } finally {
        await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
      }
    });

    test('after a close asked here the dock leaves the ended session for the next agent waiting', async ({ page, request, testUser, testProject }) => {
      // The worker's close task ticks every 30 s, and the row ends on a tick after the loom session is deleted.
      test.setTimeout(240_000);
      const { repo, a, idA, idB } = await twoAgentItems(request, testUser, testProject);
      try {
        const loomId = await loomSessionId(request, testUser, testProject.key, a.item_number);
        await page.goto(`/d/projects/${testProject.key}/items/${a.item_number}`);
        await toggleOf(page).click();
        const dock = dockOf(page);
        await expect(topLineOf(dock)).toHaveText(names(idA), { timeout: 15000 });
        await expect(dock.getByText(FIRST_TURN)).toBeVisible({ timeout: 15000 });

        await closeShownSession(page, dock);
        await untilLoomSessionKilled(request, loomId);

        await expect(topLineOf(dock)).toHaveText(names(idB), { timeout: 60_000 });
        await expect(dock.getByText('This agent session has ended.')).toHaveCount(0);
      } finally {
        await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
      }
    });

    test('a session that ends without an ask keeps its pane', async ({ page, request, testUser, testProject }) => {
      // The session's end shows on the next read of the item's session, polled up to 30 s, then the dock's own 30 s.
      test.setTimeout(240_000);
      const { repo, a, idA } = await twoAgentItems(request, testUser, testProject);
      try {
        const loomId = await loomSessionId(request, testUser, testProject.key, a.item_number);
        await page.goto(`/d/projects/${testProject.key}/items/${a.item_number}`);
        await toggleOf(page).click();
        const dock = dockOf(page);
        await expect(topLineOf(dock)).toHaveText(names(idA), { timeout: 15000 });
        await expect(dock.getByText(FIRST_TURN)).toBeVisible({ timeout: 15000 });

        // Loom reports the session gone, and a read of the item's session (the one that sees loom's 404) ends the row.
        await killStubSession(request, loomId);
        const url = `/api/v1/default/projects/${testProject.key}/items/${a.item_number}/agent-session`;
        await expect
          .poll(async () => (await (await page.request.get(url, { headers: { Authorization: `Bearer ${testUser.token}` } })).json()).data.session.ended_at, {
            timeout: 30_000,
          })
          .toEqual(expect.any(String));

        // The dock's session poll runs every 30 s while the live stream is open, so the ended row can take that long to show.
        await expect(dock.getByText('This agent session has ended.')).toBeVisible({ timeout: 60_000 });
        // B, which waits on an answer, is not where the dock went.
        await page.waitForTimeout(1500);
        await expect(topLineOf(dock)).toHaveText(names(idA));
      } finally {
        await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
      }
    });

    test('the dock hides when nothing else waits', async ({ page, request, testUser, testProject }) => {
      test.setTimeout(240_000);
      const { repo, item, displayId } = await setUpAgentItem(request, testUser, testProject);
      try {
        await startAgentAndWait(request, testUser, testProject.key, item.item_number);
        const loomId = await loomSessionId(request, testUser, testProject.key, item.item_number);
        // A page with no item: the agent view shows the only agent by its fallback.
        await page.goto('/d/projects');
        await toggleOf(page).click();
        const dock = dockOf(page);
        await expect(topLineOf(dock)).toHaveText(names(displayId), { timeout: 15000 });
        await expect(dock.getByText(FIRST_TURN)).toBeVisible({ timeout: 15000 });

        await closeShownSession(page, dock);
        await untilLoomSessionKilled(request, loomId);

        await expect(page.getByTestId('dock')).toHaveCount(0, { timeout: 60_000 });
      } finally {
        await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
      }
    });

    test('a dock shown again after the session ended, with the page left in between, moves on to the next agent waiting', async ({ page, request, testUser, testProject }) => {
      test.setTimeout(240_000);
      const { repo, a, idA, idB } = await twoAgentItems(request, testUser, testProject);
      try {
        const loomId = await loomSessionId(request, testUser, testProject.key, a.item_number);
        // The Agents workspace draws the agent itself, so the dock never opens here and its agents list is never read.
        await page.goto(`/user/agents/d/${idA}`);
        const rail = page.getByRole('navigation', { name: 'Your agents', exact: true });
        await expect(rail.getByTestId('agent-workspace-row')).toHaveCount(2, { timeout: 15000 });
        await rail.getByRole('button', { name: `Close the agent session for ${idA}`, exact: true }).click();
        const dialog = page.getByRole('dialog');
        await dialog.getByTestId('skip-wrap-up').check();
        await dialog.getByRole('button', { name: 'Close session', exact: true }).click();
        await expect(dialog).toHaveCount(0, { timeout: 15000 });
        await untilLoomSessionKilled(request, loomId);

        // Leave the workspace by a link (a reload would forget the ask), then show the dock: the ended session
        // sends it to B, which waits on an answer; an agents list not yet read must not send it nowhere.
        await page.getByRole('link', { name: 'Projects', exact: true }).first().click();
        await expect(page).toHaveURL(/\/d\/projects/);
        await toggleOf(page).click();
        const dock = dockOf(page);
        await expect(topLineOf(dock)).toHaveText(names(idB), { timeout: 60_000 });
        await expect(dock.getByText('This agent session has ended.')).toHaveCount(0);
      } finally {
        await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
      }
    });
  });

  test.describe('on a phone', () => {
    test.use({ viewport: { width: 390, height: 844 } });

    test('the dock opens from the item header and stays open after a pick', async ({ page, request, testUser, testProject }) => {
      const { repo, item: a } = await setUpAgentItem(request, testUser, testProject);
      try {
        const b = await api.createWorkItem(request, testUser.token, testProject.key, {
          title: 'Second agent item', type: 'task', repository_ids: [repo.id], assignee_id: testUser.id,
        });
        const idB = `${testProject.key}-${b.item_number}`;
        await startAgentAndWait(request, testUser, testProject.key, a.item_number);
        await startAgentAndWait(request, testUser, testProject.key, b.item_number);

        await page.goto(`/d/projects/${testProject.key}/items/${a.item_number}`);
        await page.getByRole('button', { name: 'Needs you', exact: true }).filter({ visible: true }).click();
        const dock = dockOf(page);
        await expect(dock).toBeVisible({ timeout: 15000 });
        // It covers the page, from its left edge to the window's scrollbar (the viewport is 390 wide; headless Chromium's scrollbar takes 15).
        const box = (await dock.boundingBox())!;
        expect(box.x).toBeLessThanOrEqual(1);
        expect(box.width).toBeGreaterThanOrEqual(370);

        // Both agents' first turns read the same: pickAgent waits for the top line to name B before the pane is read.
        await pickAgent(dock, idB);
        await expect(page).toHaveURL(new RegExp(`/items/${a.item_number}$`));
        await expect(dock).toBeVisible();
        await expect(dock.getByText(FIRST_TURN)).toBeVisible({ timeout: 15000 });

        await dock.getByRole('button', { name: 'Hide the Agents panel', exact: true }).click();
        await expect(dock).toBeHidden();
        await expect(page.getByRole('heading', { name: 'Fix login redirect', exact: true }).filter({ visible: true })).toBeVisible();
      } finally {
        await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
      }
    });
  });
});
