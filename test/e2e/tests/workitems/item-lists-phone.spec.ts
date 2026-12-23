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

  test('the all items page names its scope in full, and a saved search\'s badge and dialogs have the page to themselves', async ({ page, request, testUser, testProject }) => {
    await page.goto('/d/items');
    const scope = page.getByRole('heading', { name: /^Items/ }).locator('span');
    await expect(scope).toBeVisible({ timeout: 15000 });
    expect(await shownWidth(scope)).toBeGreaterThanOrEqual((await box(scope)).width - 1);
    expect(await scope.evaluate((el) => el.scrollWidth - el.clientWidth)).toBeLessThanOrEqual(1);

    await api.createSavedSearch(request, testUser.token, testProject.key, { name: 'Only bugs', filters: { type: ['bug'] }, view_mode: 'list', shared: false });
    await page.goto(`/d/projects/${testProject.key}/items`);
    const saved = page.getByRole('button', { name: 'Saved Searches', exact: true }).filter({ visible: true });
    await saved.click();
    await page.getByRole('button', { name: 'Only bugs', exact: true }).click();
    await expect(page).toHaveURL(/type=bug/, { timeout: 10000 });
    // The badge on the button is not under the pinned title row.
    const badge = saved.getByText('1', { exact: true });
    await expect(badge).toBeVisible();
    const onTop = () => badge.evaluate((el) => {
      const r = el.getBoundingClientRect();
      return document.elementFromPoint(r.left + r.width / 2, r.top + 1.5) === el;
    });
    await expect.poll(onTop).toBe(true);

    // One dialog at a time, so that Escape closes the one in front and no other.
    const dialog = page.getByRole('dialog');
    await page.getByRole('button', { name: 'Filters', exact: true }).filter({ visible: true }).click();
    await dialog.getByRole('button', { name: 'Save current filters', exact: true }).click();
    await expect(page.getByRole('heading', { name: 'Save Search', exact: true })).toBeVisible();
    await expect(dialog).toHaveCount(1);
    await page.keyboard.press('Escape');
    await expect(dialog).toHaveCount(0);

    await saved.click();
    await dialog.getByRole('button', { name: 'Edit', exact: true }).click();
    await dialog.getByRole('button', { name: 'Rename Saved Search', exact: true }).click();
    await expect(page.getByRole('heading', { name: 'Rename Saved Search', exact: true })).toBeVisible();
    await expect(dialog).toHaveCount(1);
    await page.keyboard.press('Escape');
    await expect(page.getByRole('heading', { name: 'Rename Saved Search', exact: true })).toHaveCount(0);
    await expect(dialog.getByRole('button', { name: 'Only bugs', exact: true })).toBeVisible();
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

test.describe('Item lists on a small tablet', () => {
  // The sidebar shows from 640px, and leaves the page no wider than a phone.
  test.use({ viewport: { width: 640, height: 900 } });

  test('the title row keeps the page\'s title in view, and the page does not pan sideways', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(60_000);
    const key = testProject.key;
    const queue = await api.createQueue(request, testUser.token, key, { name: 'Tablet queue', queue_type: 'support' });
    const pages = [
      { path: `/d/projects/${key}/items`, name: /Items/ },
      { path: '/d/items', name: /Items/ },
      { path: `/d/projects/${key}/queues/${queue.id}/items`, name: 'Tablet queue' },
    ];
    for (const { path, name } of pages) {
      await page.goto(path);
      const title = page.getByRole('heading', { name }).first();
      await expect(title, path).toBeAttached({ timeout: 15000 });
      await expect.poll(() => shownWidth(title), path).toBeGreaterThanOrEqual(40);
      expect(await sidewaysRange(page), path).toBeLessThanOrEqual(0);
    }
    await expect(page.getByRole('link', { name: 'Back to queues', exact: true })).toBeVisible();

    // The longest words of the nine languages, beside the queues page's own button.
    await page.addInitScript(() => localStorage.setItem('weaver_language', 'de'));
    await page.goto(`/d/projects/${key}/queues`);
    await expect(page.getByRole('heading', { name: 'Warteschlangen', exact: true })).toBeVisible({ timeout: 15000 });
    await expect(page.getByRole('button', { name: 'Neu', exact: true })).toBeInViewport({ ratio: 1 });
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
    await api.createSubItem(request, testUser.token, key, item.item_number, { title: 'First step' });
    await api.addToInbox(request, testUser.token, item.id);
    expect((await api.toggleWatch(request, testUser.token, key, item.item_number)).is_watching).toBe(true);

    for (const path of [`/d/projects/${key}/items`, '/d/items', `/d/projects/${key}/queues/${queue.id}/items`, '/user/inbox', '/user/watchlist']) {
      await page.goto(path);
      const text = page.getByRole('table').getByText(title, { exact: true });
      await expect(text, path).toBeAttached({ timeout: 15000 });
      // All items has the wider ID column, for the namespace.
      await expect.poll(() => shownWidth(text), path).toBeGreaterThanOrEqual(path === '/d/items' ? 35 : 60);
    }
  });

  test('the lists sort by the columns whose headers this width hides', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(60_000);
    const key = testProject.key;
    const queue = await api.createQueue(request, testUser.token, key, { name: 'Sorted queue', queue_type: 'support' });
    await api.createWorkItem(request, testUser.token, key, { title: 'Sorted row', type: 'ticket', queue_id: queue.id });
    const sort = page.getByRole('button', { name: 'Sort by', exact: true });
    const dialog = page.getByRole('dialog');
    const listedBy = (sortKey: string) =>
      page.waitForRequest((req) => {
        const url = new URL(req.url());
        return url.pathname.endsWith(`/projects/${key}/items`) && url.searchParams.get('sort') === sortKey;
      });

    for (const path of [`/d/projects/${key}/items`, `/d/projects/${key}/queues/${queue.id}/items`]) {
      await page.goto(path);
      await expect(page.getByRole('table').getByText('Sorted row', { exact: true })).toBeVisible({ timeout: 15000 });
      await expect(page.getByRole('columnheader', { name: 'Updated' }), path).toHaveCount(0);
      await sort.click();
      for (const [option, sortKey] of [['Date updated', 'updated_at'], ['SLA Deadline', 'sla_target_at']]) {
        const listed = listedBy(sortKey);
        await dialog.getByRole('button', { name: option, exact: true }).click();
        await listed;
      }
      await page.keyboard.press('Escape');
      await expect(dialog).toHaveCount(0);
    }
    // With the headers there, they are what sorts: from 1280px all those of a queue, which has no complexity.
    const updated = page.getByRole('columnheader', { name: 'Updated' });
    await page.setViewportSize({ width: 1280, height: 768 });
    await expect(updated).toBeVisible();
    await expect(sort).toHaveCount(0);

    // A project's list has it, and room for its header only from 1536px.
    const complexity = page.getByRole('columnheader', { name: 'Complexity' });
    await page.goto(`/d/projects/${key}/items`);
    await expect(updated).toBeVisible({ timeout: 15000 });
    await expect(complexity).toHaveCount(0);
    await sort.click();
    const byComplexity = listedBy('complexity');
    await dialog.getByRole('button', { name: 'Complexity', exact: true }).click();
    await byComplexity;
    await page.keyboard.press('Escape');
    await expect(dialog).toHaveCount(0);
    await page.setViewportSize({ width: 1536, height: 768 });
    await expect(complexity).toBeVisible();
    await expect(sort).toHaveCount(0);
  });
});

test.describe('Item lists on a laptop', () => {
  test.use({ viewport: { width: 1280, height: 800 } });

  test('the Type and SLA cells show all of their text', async ({ page, request, testUser, testProject }) => {
    const key = testProject.key;
    const workflow = (await api.listProjectWorkflows(request, testUser.token, key)).find((w) => w.name === 'Ticket Workflow')!;
    const [first] = [...workflow.statuses].sort((a, b) => a.position - b.position);
    await api.setSLATargets(request, testUser.token, key, 'feedback', workflow.id, [
      { status_name: first.name, priority: 'medium', target_seconds: 10 * 3600 + 45 * 60, calendar_mode: '24x7' },
    ]);
    const queue = await api.createQueue(request, testUser.token, key, { name: 'Laptop cells', queue_type: 'feedback' });
    await api.createWorkItem(request, testUser.token, key, { title: 'Whole cells', type: 'feedback', priority: 'medium', queue_id: queue.id });

    for (const path of [`/d/projects/${key}/items`, `/d/projects/${key}/queues/${queue.id}/items`]) {
      await page.goto(path);
      const row = page.getByRole('table').getByRole('row').filter({ hasText: 'Whole cells' });
      for (const text of [row.getByText('Feedback', { exact: true }), row.getByText(/^10h \d+m left$/)]) {
        await expect(text, path).toBeVisible({ timeout: 15000 });
        expect(await shownWidth(text), path).toBeGreaterThanOrEqual((await box(text)).width - 1);
      }
    }
  });

  test('a status too long for its column ends inside it', async ({ page, request, testUser, testProject }) => {
    const key = testProject.key;
    const item = await api.createWorkItem(request, testUser.token, key, { title: 'Long status', type: 'ticket' });
    for (const status of ['investigating', 'waiting_on_customer']) {
      await api.updateWorkItem(request, testUser.token, key, item.item_number, { status });
    }
    await api.addToInbox(request, testUser.token, item.id);

    for (const path of ['/user/inbox', `/d/projects/${key}/items`]) {
      await page.goto(path);
      const status = page.getByRole('table').getByText('Waiting on Customer', { exact: true });
      await expect(status, path).toBeVisible({ timeout: 15000 });
      const [text, cell] = [await box(status), await box(status.locator('xpath=ancestor::td'))];
      expect(text.x + text.width, path).toBeLessThanOrEqual(cell.x + cell.width);
    }
  });

  test('a sortable header keeps its arrow inside its cell in the longest languages', async ({ page, request, testUser, testProject }) => {
    await api.createWorkItem(request, testUser.token, testProject.key, { title: 'Any row', type: 'task' });
    const headers = page.getByRole('table').locator('th');
    for (const [language, priority] of [['pt', 'Prioridade'], ['de', 'Priorität'], ['es', 'Prioridad']]) {
      await page.addInitScript((l) => localStorage.setItem('weaver_language', l), language);
      await page.goto(`/d/projects/${testProject.key}/items`);
      await expect(headers.filter({ hasText: priority }), language).toBeVisible({ timeout: 15000 });
      const strays = await headers.evaluateAll((cells) => cells.filter((cell) => {
        const arrow = cell.querySelector('svg')?.getBoundingClientRect();
        return !!arrow && arrow.width > 0 && arrow.right > cell.getBoundingClientRect().right + 0.5;
      }).map((cell) => cell.textContent));
      expect(strays, language).toEqual([]);
    }
  });

  test('at the large font size every table still leaves the title room to be read', async ({ page, request, testUser, testProject }) => {
    const key = testProject.key;
    const title = 'Refund path: partial refunds, and refunds after the settlement window has closed';
    await api.createWorkItem(request, testUser.token, key, { title, type: 'task' });
    await api.setPreference(request, testUser.token, 'fontSize', 'large');
    for (const [path, least] of [[`/d/projects/${key}/items`, 100], ['/d/items', 70]] as const) {
      await page.goto(path);
      const text = page.getByRole('table').getByText(title, { exact: true });
      await expect(text, path).toBeAttached({ timeout: 15000 });
      await expect.poll(() => page.evaluate(() => getComputedStyle(document.documentElement).fontSize), path).toBe('19.4px');
      await expect.poll(() => shownWidth(text), path).toBeGreaterThanOrEqual(least);
    }
  });
});
