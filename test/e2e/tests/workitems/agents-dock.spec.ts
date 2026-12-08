import type { Page } from '@playwright/test';
import { test, expect, getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';
import { setUpAgentItem, startAgentAndWait } from '../../lib/loom';

const FIRST_TURN = 'I read the item and have a question before I start.';
const QUESTION = 'Which approach should I take?';

const dockOf = (page: Page) => page.getByRole('complementary', { name: 'Agents', exact: true });
const toggleOf = (page: Page) => page.getByRole('button', { name: 'Agents panel', exact: true });

/** Arm before the click or navigation that saves the dock's open state, so a reload after it cannot outrun the save. */
const dockSaved = (page: Page) =>
  page.waitForResponse((r) => r.request().method() === 'PUT' && r.url().includes('/user/preferences/agent_dock_open'));

test.describe('Agents dock', () => {
  test.describe('on a wide screen', () => {
    test.use({ viewport: { width: 1440, height: 900 } });

    test('one click from the Agents page shows the description beside the agent\'s chat', async ({ page, request, testUser, testProject }) => {
      const { repo, item } = await setUpAgentItem(request, testUser, testProject);
      try {
        const description = 'Dock check: the description sits beside the chat.';
        await api.updateWorkItem(request, testUser.token, testProject.key, item.item_number, { description });
        await startAgentAndWait(request, testUser, testProject.key, item.item_number);

        await page.goto(`/d/projects/${testProject.key}/agents`);
        const row = page.getByTestId('agent-row').first();
        await expect(row).toBeVisible({ timeout: 45000 });
        await row.getByRole('link').click();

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

        await page.goto(`/d/projects/${testProject.key}/items/${a.item_number}`);
        await toggleOf(page).click();
        const dock = dockOf(page);
        await expect(dock).toBeVisible();
        const chipA = dock.getByRole('link', { name: idA, exact: true });
        const chipB = dock.getByRole('link', { name: idB, exact: true });
        await expect(dock.getByRole('navigation', { name: 'Your agents', exact: true }).getByRole('link')).toHaveCount(2, { timeout: 15000 });
        await expect(chipA).toHaveAttribute('aria-current', 'true');
        await expect(chipB).not.toHaveAttribute('aria-current', 'true');

        // A typed reply stays with its agent while you look at another.
        const reply = dock.getByRole('textbox', { name: 'Reply', exact: true });
        await expect(dock.getByText(FIRST_TURN)).toBeVisible({ timeout: 15000 });
        await reply.fill('draft for A');
        await chipB.click();
        await expect(page).toHaveURL(new RegExp(`/items/${b.item_number}$`));
        await expect(chipB).toHaveAttribute('aria-current', 'true');
        await expect(reply).toHaveValue('');
        await chipA.click();
        await expect(page).toHaveURL(new RegExp(`/items/${a.item_number}$`));
        await expect(reply).toHaveValue('draft for A');

        // Sending clears it.
        await dock.getByRole('button', { name: 'Send', exact: true }).click();
        await expect(dock.getByText('Noted: draft for A')).toBeVisible({ timeout: 15000 });
        await chipB.click();
        await expect(page).toHaveURL(new RegExp(`/items/${b.item_number}$`));
        await chipA.click();
        await expect(page).toHaveURL(new RegExp(`/items/${a.item_number}$`));
        // The URL changes before the pane re-renders: wait for A's chip, so the box read below is A's, not B's still-empty one.
        await expect(chipA).toHaveAttribute('aria-current', 'true');
        await expect(reply).toHaveValue('');

        // An unsaved comment on the item page stops the hop and asks.
        await chipB.click();
        await expect(page).toHaveURL(new RegExp(`/items/${b.item_number}$`));
        await page.getByPlaceholder(/^Add a comment/).fill('half-written comment');
        await chipA.click();
        const dialog = page.getByRole('dialog');
        await expect(dialog.getByRole('heading', { name: 'Unsaved comment', exact: true })).toBeVisible();
        await dialog.getByRole('button', { name: 'Keep editing', exact: true }).click();
        await expect(dialog).not.toBeVisible();
        await expect(page).toHaveURL(new RegExp(`/items/${b.item_number}$`));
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
        await expect(dock.getByRole('link', { name: idA, exact: true })).toHaveAttribute('aria-current', 'true', { timeout: 15000 });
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
        await dock.getByRole('button', { name: 'Close the Agents panel', exact: true }).click();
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
        const prefsRead = (p: Page) =>
          p.waitForResponse((r) => r.request().method() === 'GET' && new URL(r.url()).pathname.endsWith('/user/preferences'));
        saved = dockSaved(page);
        // The save refetches the preferences; let that read finish, so the one awaited after the reload is the reload's.
        const refetched = prefsRead(page);
        await dock.getByRole('button', { name: 'Close the Agents panel', exact: true }).click();
        await saved;
        await refetched;
        // The dock is closed before the preferences arrive, too: wait for the read, and check it holds the saved value.
        const [loaded] = await Promise.all([prefsRead(page), page.reload()]);
        const prefs = (await loaded.json()).data as { key: string; value: unknown }[];
        expect(prefs.find((p) => p.key === 'agent_dock_open')?.value).toBe(false);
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
  });

  test.describe('on a phone', () => {
    test.use({ viewport: { width: 390, height: 844 } });

    test('the dock opens from the item header and stays open after a hop', async ({ page, request, testUser, testProject }) => {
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

        await dock.getByRole('link', { name: idB, exact: true }).click();
        await expect(page).toHaveURL(new RegExp(`/items/${b.item_number}$`));
        await expect(dock).toBeVisible();
        // Both agents' first turns read the same, so check the pane is B's before looking at it.
        await expect(dock.getByRole('link', { name: idB, exact: true })).toHaveAttribute('aria-current', 'true');
        await expect(dock.getByText(FIRST_TURN)).toBeVisible({ timeout: 15000 });

        await dock.getByRole('button', { name: 'Close the Agents panel', exact: true }).click();
        await expect(dock).toBeHidden();
        await expect(page.getByRole('heading', { name: 'Second agent item', exact: true }).filter({ visible: true })).toBeVisible();
      } finally {
        await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
      }
    });
  });
});
