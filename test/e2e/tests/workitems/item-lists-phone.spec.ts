import { test, expect } from '../../lib/fixtures';
import * as api from '../../lib/api';
import { createBlockedPair, waitReady } from '../../lib/workItemGraph';
import type { Locator, Page } from '@playwright/test';

// The item lists (a project's items, all items, a queue, the inbox, the watchlist and the graph) where room is
// short: what a narrow window used to squeeze to nothing, push off the screen or keep for a mouse (ADEVT-1808).

const box = async (target: Locator) => (await target.boundingBox())!;

/** How far the window can pan sideways. */
const sidewaysRange = (page: Page) =>
  page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);

/** How much of an element shows: its own opacity times that of everything around it. */
const shownOpacity = (target: Locator) =>
  target.evaluate((el) => {
    let opacity = 1;
    for (let at: Element | null = el; at; at = at.parentElement) opacity *= parseFloat(getComputedStyle(at).opacity);
    return opacity;
  });

/** The width of an element that is left to see, whichever ancestor cuts it off. */
const shownWidth = (target: Locator) =>
  target.evaluate((el) => {
    let { left, right } = el.getBoundingClientRect();
    for (let at = el.parentElement; at; at = at.parentElement) {
      if (getComputedStyle(at).overflowX === 'visible') continue;
      const r = at.getBoundingClientRect();
      left = Math.max(left, r.left);
      right = Math.min(right, r.right);
    }
    return Math.max(0, right - left);
  });

/** An item's card in a phone's list. */
const cardOf = (page: Page, title: string) =>
  page.getByRole('button').filter({ hasText: title }).filter({ visible: true });

test.describe('Item lists on a small phone', () => {
  test.use({ viewport: { width: 320, height: 568 }, hasTouch: true });

  test('the Filters and Sort by dialogs end on the screen, with their last control in reach', async ({ page, testProject }) => {
    await page.goto(`/d/projects/${testProject.key}/items`);
    for (const name of ['Filters', 'Sort by']) {
      const open = page.getByRole('button', { name, exact: true }).filter({ visible: true });
      await expect(open).toBeVisible({ timeout: 15000 });
      await open.click();
      const dialog = page.getByRole('dialog');
      await expect(dialog).toBeVisible();
      await expect.poll(async () => { const b = await box(dialog); return b.y + b.height; }, name).toBeLessThanOrEqual(568);
      const last = dialog.locator('button, select, input').filter({ visible: true }).last();
      await last.scrollIntoViewIfNeeded();
      await expect(last, name).toBeInViewport({ ratio: 1 });
      await page.keyboard.press('Escape');
      await expect(dialog).toBeHidden();
    }
  });

  test('the inbox search keeps room for its text beside the page\'s buttons', async ({ page, request, testUser, testProject }) => {
    const item = await api.createWorkItem(request, testUser.token, testProject.key, { title: 'Inbox search item', type: 'task' });
    await api.addToInbox(request, testUser.token, item.id);
    await page.goto('/user/inbox');
    await expect(cardOf(page, 'Inbox search item')).toBeVisible({ timeout: 15000 });

    const search = page.getByPlaceholder('Search inbox...').filter({ visible: true });
    await expect(search).toBeVisible();
    expect((await box(search)).width).toBeGreaterThanOrEqual(170);
    for (const name of ['Filter by project', 'Edit', 'Refresh', 'Auto-refresh']) {
      await expect(page.getByRole('button', { name, exact: true }).filter({ visible: true }), name).toBeInViewport({ ratio: 1 });
    }
    expect(await sidewaysRange(page)).toBeLessThanOrEqual(0);
  });
});

test.describe('Item lists on a phone', () => {
  test.use({ viewport: { width: 390, height: 844 }, hasTouch: true });

  test('a card\'s icons take a finger and its title ends before them, and the auto-refresh menu opens on the screen', async ({ page, request, testUser, testProject }) => {
    // With dates off the title moves up beside the bell.
    await api.setPreference(request, testUser.token, 'showDates', false);
    const title = 'Refund path: partial refunds, and refunds after the settlement window has closed';
    await api.createWorkItem(request, testUser.token, testProject.key, { title, type: 'task' });
    await page.goto('/d/items');
    const card = cardOf(page, title);
    await expect(card).toBeVisible({ timeout: 15000 });

    const watch = card.getByRole('button', { name: 'Watch', exact: true });
    for (const button of [card.getByRole('button', { name: 'Send to inbox', exact: true }), watch]) {
      await expect(button).toBeVisible();
      const b = await box(button);
      expect(b.width).toBeGreaterThanOrEqual(24);
      expect(b.height).toBeGreaterThanOrEqual(24);
    }
    const titleBox = await box(card.getByText(title, { exact: true }));
    expect(titleBox.x + titleBox.width).toBeLessThanOrEqual((await box(watch.locator('svg'))).x);
    // The room around the icon is the button's too: a tap there watches the item and does not open it.
    await watch.tap({ position: { x: 4, y: 4 } });
    await expect(card.getByRole('button', { name: 'Unwatch', exact: true })).toBeVisible({ timeout: 10000 });
    await expect(page).toHaveURL(/\/d\/items/);

    await page.getByRole('button', { name: 'Auto-refresh' }).filter({ visible: true }).tap();
    const off = page.getByRole('button', { name: 'Off', exact: true });
    await expect(off).toBeVisible();
    await expect(off).toBeInViewport({ ratio: 1 });
  });

  test('the graph\'s legend sits under the canvas, not over it', async ({ page, request, testUser, testProject }) => {
    await createBlockedPair(request, testUser.token, testProject.key);
    await page.goto(`/d/projects/${testProject.key}/graph`);
    await waitReady(page);
    const legend = page.getByTestId('work-item-graph-legend');
    await expect(legend).toBeVisible();
    const stage = await box(page.getByTestId('work-item-graph-stage'));
    expect((await box(legend)).y).toBeGreaterThanOrEqual(stage.y + stage.height - 1);
    expect(await sidewaysRange(page)).toBeLessThanOrEqual(0);
  });
});

test.describe('Item lists on a touch tablet', () => {
  // Wide enough for the tables, whose row buttons a mouse's hover reveals; a finger has no hover.
  test.use({ viewport: { width: 1180, height: 820 }, hasTouch: true });

  test('a row\'s inbox buttons show without a hover on the items, the watchlist and the inbox', async ({ page, request, testUser, testProject }) => {
    const item = await api.createWorkItem(request, testUser.token, testProject.key, { title: 'Tablet row', type: 'task' });
    expect((await api.toggleWatch(request, testUser.token, testProject.key, item.item_number)).is_watching).toBe(true);
    const row = page.getByRole('table').getByRole('row').filter({ hasText: 'Tablet row' });

    for (const path of [`/d/projects/${testProject.key}/items`, '/user/watchlist']) {
      await page.goto(path);
      await expect(row).toBeVisible({ timeout: 15000 });
      expect(await page.evaluate(() => matchMedia('(hover: none)').matches)).toBe(true);
      await expect.poll(() => shownOpacity(row.getByRole('button', { name: 'Send to inbox', exact: true })), path).toBe(1);
    }

    await api.addToInbox(request, testUser.token, item.id);
    await page.goto('/user/inbox');
    const remove = row.getByRole('button', { name: 'Remove from inbox', exact: true });
    await expect(row).toBeVisible({ timeout: 15000 });
    await expect.poll(() => shownOpacity(remove)).toBe(1);
    await remove.tap();
    await expect(row).toHaveCount(0);
  });
});

test.describe('Item lists on a small laptop', () => {
  test.use({ viewport: { width: 1024, height: 768 } });

  test('every table leaves the title room to be read', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(60_000);
    const key = testProject.key;
    const title = 'Refund path: partial refunds, and refunds after the settlement window has closed';
    const queue = await api.createQueue(request, testUser.token, key, { name: 'Laptop queue', queue_type: 'support' });
    const item = await api.createWorkItem(request, testUser.token, key, { title, type: 'ticket', queue_id: queue.id });
    // Blocked, so on the lists that show it a badge competes with the title for the cell.
    const blocker = await api.createWorkItem(request, testUser.token, key, { title: 'Blocker', type: 'task' });
    await api.createRelation(request, testUser.token, key, item.item_number, { target_display_id: blocker.display_id, relation_type: 'blocked_by' });
    await api.addToInbox(request, testUser.token, item.id);
    expect((await api.toggleWatch(request, testUser.token, key, item.item_number)).is_watching).toBe(true);

    for (const path of [`/d/projects/${key}/items`, '/d/items', `/d/projects/${key}/queues/${queue.id}/items`, '/user/inbox', '/user/watchlist']) {
      await page.goto(path);
      const text = page.getByRole('table').getByText(title, { exact: true });
      await expect(text, path).toBeAttached({ timeout: 15000 });
      await expect.poll(() => shownWidth(text), path).toBeGreaterThanOrEqual(60);
    }
  });
});
