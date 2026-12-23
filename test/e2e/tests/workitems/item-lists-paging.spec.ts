import { randomUUID } from 'crypto';
import { test, expect, getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';
import type { Page } from '@playwright/test';

// What the item lists say about their own state: that there is more to load, what Select all takes in, that a
// search found nothing, whose item it is, and whether you watch it or have it in your inbox; and that all of its
// pages follow a change (ADEVT-1808).

/**
 * Cuts the first page of the list at `path` to two rows and says there is more, so that three items make two
 * pages. The second page is the server's own answer to the cursor the page sends.
 */
async function twoOnFirstPage(page: Page, path: string) {
  await page.route((url) => url.pathname.startsWith('/api/') && url.pathname.endsWith(path), async (route) => {
    if (route.request().method() !== 'GET' || new URL(route.request().url()).searchParams.has('cursor')) return route.fallback();
    const response = await route.fetch();
    const body = await response.json();
    // The inbox answers {data: {items, has_more}}, the others {data: [...], meta: {has_more}}; a list of IDs has no pages.
    if (Array.isArray(body.data?.items)) {
      body.data.items = body.data.items.slice(0, 2);
      body.data.has_more = true;
    } else if (body.meta && 'has_more' in body.meta) {
      body.data = body.data.slice(0, 2);
      body.meta.has_more = true;
      // All items asks for the page after this one by the server's cursor, the others by the last row they have.
      body.meta.cursor = body.data[body.data.length - 1]?.id;
    }
    await route.fulfill({ response, json: body });
  });
}

/** Holds back the server's answers for the list at `path` until the function it returns is called. */
async function holdList(page: Page, path: string): Promise<() => void> {
  let letGo = () => {};
  const released = new Promise<void>((resolve) => { letGo = resolve; });
  await page.route((url) => url.pathname.startsWith('/api/') && url.pathname.endsWith(path), async (route) => {
    await released;
    await route.fallback();
  });
  return letGo;
}

const cardOf = (page: Page, title: string) =>
  page.getByRole('button').filter({ hasText: title }).filter({ visible: true });

test.describe('Item lists: more than one page', () => {
  test('Load more goes once the last page is in, and Select all takes in every row on the page', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(90_000);
    const key = testProject.key;
    const queue = await api.createQueue(request, testUser.token, key, { name: 'Paged queue', queue_type: 'support' });
    for (const n of [1, 2, 3]) {
      const item = await api.createWorkItem(request, testUser.token, key, { title: `Paged item ${n}`, type: 'ticket', queue_id: queue.id });
      await api.addToInbox(request, testUser.token, item.id);
      expect((await api.toggleWatch(request, testUser.token, key, item.item_number)).is_watching).toBe(true);
    }
    for (const path of [`/projects/${key}/items`, '/user/watchlist', '/user/inbox']) await twoOnFirstPage(page, path);

    const rows = page.getByRole('table').locator('tbody tr');
    const more = page.getByRole('button', { name: 'Load more', exact: true });
    const lists = [
      { path: `/d/projects/${key}/items`, selects: true },
      { path: `/d/projects/${key}/queues/${queue.id}/items`, selects: true },
      { path: '/user/watchlist', selects: false },
      { path: '/user/inbox', selects: false },
    ];
    for (const { path, selects } of lists) {
      await page.goto(path);
      await expect(rows, path).toHaveCount(2, { timeout: 15000 });
      await more.click();
      await expect(rows, path).toHaveCount(3, { timeout: 10000 });
      await expect(more, path).toHaveCount(0);
      if (!selects) continue;
      const all = page.getByLabel('Select all');
      await all.check();
      await expect(rows.getByRole('checkbox', { checked: true }), path).toHaveCount(3);
      await all.uncheck();
      await expect(rows.getByRole('checkbox', { checked: true }), path).toHaveCount(0);
    }
    await page.unrouteAll({ behavior: 'wait' });
  });

  test('Load more keeps the keyboard focus while the next page loads', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(90_000);
    const key = testProject.key;
    const queue = await api.createQueue(request, testUser.token, key, { name: 'Keyboard queue', queue_type: 'support' });
    for (const n of [1, 2, 3]) {
      const item = await api.createWorkItem(request, testUser.token, key, { title: `Keyboard item ${n}`, type: 'ticket', queue_id: queue.id });
      await api.addToInbox(request, testUser.token, item.id);
      expect((await api.toggleWatch(request, testUser.token, key, item.item_number)).is_watching).toBe(true);
    }
    const rows = page.getByRole('table').locator('tbody tr');
    const more = page.getByRole('button', { name: 'Load more', exact: true });
    const lists = [
      { path: `/d/projects/${key}/items`, list: `/projects/${key}/items` },
      { path: `/d/projects/${key}/queues/${queue.id}/items`, list: `/projects/${key}/items` },
      { path: '/d/items', list: '/api/v1/items' },
      { path: '/user/watchlist', list: '/user/watchlist' },
      { path: '/user/inbox', list: '/user/inbox' },
    ];
    for (const list of new Set(lists.map((l) => l.list))) await twoOnFirstPage(page, list);

    for (const { path, list } of lists) {
      await page.goto(path);
      await expect(rows, path).toHaveCount(2, { timeout: 15000 });
      const letGo = await holdList(page, list);
      await more.press('Enter');
      await expect(more, path).toBeDisabled();
      await expect(more, path).toBeFocused();
      letGo();
      await expect(rows, path).toHaveCount(3, { timeout: 10000 });
    }
    await page.unrouteAll({ behavior: 'wait' });
  });

  test('a bulk change shows on every row it changed, those of a later page too', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(90_000);
    const key = testProject.key;
    const queue = await api.createQueue(request, testUser.token, key, { name: 'Bulk queue', queue_type: 'support' });
    for (const n of [1, 2, 3]) {
      await api.createWorkItem(request, testUser.token, key, { title: `Bulk row ${n}`, type: 'ticket', queue_id: queue.id });
    }
    await twoOnFirstPage(page, `/projects/${key}/items`);

    const rows = page.getByRole('table').locator('tbody tr');
    const lists = [
      { path: `/d/projects/${key}/items`, status: 'Triaged' },
      { path: `/d/projects/${key}/queues/${queue.id}/items`, status: 'Investigating' },
    ];
    for (const { path, status } of lists) {
      await page.goto(path);
      await expect(rows, path).toHaveCount(2, { timeout: 15000 });
      await page.getByRole('button', { name: 'Load more', exact: true }).click();
      await expect(rows, path).toHaveCount(3, { timeout: 10000 });
      await page.getByLabel('Select all').check();
      await page.locator('select').filter({ has: page.locator('option', { hasText: 'Change status' }) }).selectOption({ label: status });
      await expect(rows.filter({ hasText: status }), path).toHaveCount(3, { timeout: 15000 });
      await expect(rows.getByRole('checkbox', { checked: true }), path).toHaveCount(0);
    }
    await page.unrouteAll({ behavior: 'wait' });
  });

  test('Load more and a refresh at the same time both happen, whichever came first', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(90_000);
    const key = testProject.key;
    const path = `/projects/${key}/items`;
    let newest = 0;
    for (const n of [1, 2, 3]) {
      newest = (await api.createWorkItem(request, testUser.token, key, { title: `Racing row ${n}`, type: 'task', priority: 'low' })).item_number;
    }
    await twoOnFirstPage(page, path);

    const rows = page.getByRole('table').locator('tbody tr');
    const more = page.getByRole('button', { name: 'Load more', exact: true });
    const refresh = page.getByRole('button', { name: 'Refresh', exact: true }).filter({ visible: true });
    const races = [
      // The refresh brings the change, so Load more must not cancel it.
      { first: refresh, second: more, change: { priority: 'critical' }, shows: 'Critical' },
      // A refresh ends the request for the page, so Load more must ask again.
      { first: more, second: refresh, change: { priority: 'high' }, shows: 'High' },
    ];
    for (const { first, second, change, shows } of races) {
      await page.goto(`/d/projects/${key}/items`);
      await expect(rows, shows).toHaveCount(2, { timeout: 15000 });
      await api.updateWorkItem(request, testUser.token, key, newest, change);
      const letGo = await holdList(page, path);
      const asked = page.waitForRequest((req) => new URL(req.url()).pathname.endsWith(path));
      await first.click();
      await asked;
      await second.click();
      letGo();
      await expect(rows, shows).toHaveCount(3, { timeout: 15000 });
      await expect(rows.first(), shows).toContainText(shows);
      await expect(more, shows).toHaveCount(0);
    }
    await page.unrouteAll({ behavior: 'wait' });
  });

  test('a board has Load more under it, where a short window keeps it clear of the columns', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(90_000);
    const key = testProject.key;
    const queue = await api.createQueue(request, testUser.token, key, { name: 'Board queue', queue_type: 'support' });
    for (const n of [1, 2, 3]) {
      await api.createWorkItem(request, testUser.token, key, { title: `Board card ${n}`, type: 'task', queue_id: queue.id });
    }
    for (const path of [`/projects/${key}/items`, '/api/v1/items']) await twoOnFirstPage(page, path);
    await page.route((url) => /\/items\/\d+$/.test(url.pathname), (route) =>
      route.request().method() === 'PATCH' ? route.fulfill({ status: 409, json: { error: { code: 'CONFLICT', message: 'Refused' } } }) : route.fallback());

    // Too short for the board's least height, the rows above it and the button at once.
    await page.setViewportSize({ width: 1280, height: 620 });
    const cards = page.getByRole('listitem').filter({ hasText: 'Board card' });
    const more = page.getByRole('button', { name: 'Load more', exact: true });
    for (const path of [`/d/projects/${key}/items?view=board`, '/d/items?view=board', `/d/projects/${key}/queues/${queue.id}/items`]) {
      await page.goto(path);
      if (path.includes('/queues/')) await page.getByRole('button', { name: 'Board', exact: true }).filter({ visible: true }).click();
      await expect(cards, path).toHaveCount(2, { timeout: 15000 });
      if (path.startsWith('/d/projects/')) {
        // A refused move puts a banner above the columns, which moves the button down with them. All items has no moves.
        await cards.first().getByRole('button', { name: '…', exact: true }).click();
        await cards.first().getByRole('button', { name: 'Open', exact: true }).click();
        await expect(page.getByRole('alert').getByRole('button', { name: 'Close', exact: true }), path).toBeVisible({ timeout: 10000 });
      }
      await more.click({ timeout: 10000 });
      await expect(cards, path).toHaveCount(3, { timeout: 10000 });
      await expect(more, path).toHaveCount(0);
    }
    await page.unrouteAll({ behavior: 'wait' });
  });

  test('the inbox heading leaves out a completed item on a page that is not loaded', async ({ page, request, testUser, testProject }) => {
    const key = testProject.key;
    const items: { id: string; item_number: number }[] = [];
    for (const n of [1, 2, 3]) items.push(await api.createWorkItem(request, testUser.token, key, { title: `Counted ${n}`, type: 'task' }));
    // The inbox keeps the order they were sent in, so the finished one is on the second page.
    for (const item of items) await api.addToInbox(request, testUser.token, item.id);
    for (const status of ['in_progress', 'in_review', 'done']) {
      await api.updateWorkItem(request, testUser.token, key, items[2].item_number, { status });
    }
    await twoOnFirstPage(page, '/user/inbox');

    await page.goto('/user/inbox');
    const rows = page.getByRole('table').locator('tbody tr');
    const heading = page.getByRole('heading', { name: 'Inbox', exact: true }).locator('xpath=..');
    const more = page.getByRole('button', { name: 'Load more', exact: true });
    await expect(rows).toHaveCount(2, { timeout: 15000 });
    await expect(more).toBeVisible();
    await expect(heading).toContainText('(2)');

    // The rows stay until a search is answered, and so does their number.
    const letGo = await holdList(page, '/user/inbox');
    await page.getByPlaceholder('Search inbox...').filter({ visible: true }).fill('Counted');
    await expect(more).toHaveCount(0);
    await expect(rows).toHaveCount(2);
    await expect(heading).toContainText('(2)');
    letGo();
    await expect(more).toBeVisible({ timeout: 10000 });
    await expect(heading).toContainText('(2)');
    await more.click();
    await expect(more).toHaveCount(0);
    await expect(heading).toContainText('(2)');
    await page.unrouteAll({ behavior: 'wait' });
  });

  test('a row that is gone leaves the list, whichever page it was on, and Select all follows the rows there are', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(90_000);
    const key = testProject.key;
    const items: { item_number: number }[] = [];
    for (const n of [1, 2, 3]) {
      const item = await api.createWorkItem(request, testUser.token, key, { title: `Leaving row ${n}`, type: 'task' });
      items.push(item);
      await api.addToInbox(request, testUser.token, item.id);
      expect((await api.toggleWatch(request, testUser.token, key, item.item_number)).is_watching).toBe(true);
    }
    for (const path of [`/projects/${key}/items`, '/user/watchlist', '/user/inbox']) await twoOnFirstPage(page, path);

    const rows = page.getByRole('table').locator('tbody tr');
    const loadBoth = async (path: string) => {
      await page.goto(path);
      await expect(rows, path).toHaveCount(2, { timeout: 15000 });
      await page.getByRole('button', { name: 'Load more', exact: true }).click();
      await expect(rows, path).toHaveCount(3, { timeout: 10000 });
    };

    // Taken out here, from the second page.
    for (const [path, name] of [['/user/inbox', 'Remove from inbox'], ['/user/watchlist', 'Unwatch']]) {
      await loadBoth(path);
      await rows.last().getByRole('button', { name, exact: true }).click();
      await expect(rows, path).toHaveCount(2, { timeout: 10000 });
    }

    // Deleted elsewhere, from the first page: the row that moves up from the second page is there once.
    await loadBoth(`/d/projects/${key}/items`);
    const all = page.getByLabel('Select all');
    const ticked = rows.getByRole('checkbox', { checked: true });
    await all.check();
    await expect(ticked).toHaveCount(3);
    await api.deleteWorkItem(request, testUser.token, key, items[2].item_number);
    await page.getByRole('button', { name: 'Refresh', exact: true }).filter({ visible: true }).click();
    await expect(rows.filter({ hasText: 'Leaving row 3' })).toHaveCount(0, { timeout: 10000 });
    await expect(rows).toHaveCount(2);
    await expect(all).toBeChecked();
    await all.uncheck();
    await expect(ticked).toHaveCount(0);
    await all.check();
    await expect(ticked).toHaveCount(2);
    await page.unrouteAll({ behavior: 'wait' });
  });
});

test.describe('Item lists on a phone: what a list and a card say', () => {
  test.use({ viewport: { width: 390, height: 844 } });

  test('a search that finds nothing says so in the inbox and the watchlist, and an empty inbox says it is empty', async ({ page, request, testUser, testProject }) => {
    const item = await api.createWorkItem(request, testUser.token, testProject.key, { title: 'Only item here', type: 'task' });
    await api.addToInbox(request, testUser.token, item.id);
    expect((await api.toggleWatch(request, testUser.token, testProject.key, item.item_number)).is_watching).toBe(true);

    for (const [path, placeholder] of [['/user/inbox', 'Search inbox...'], ['/user/watchlist', 'Search items...']]) {
      await page.goto(path);
      await expect(cardOf(page, 'Only item here'), path).toBeVisible({ timeout: 15000 });
      await page.getByPlaceholder(placeholder).filter({ visible: true }).fill('no item has this name');
      await expect(page.getByText('No work items found', { exact: true }).filter({ visible: true }), path).toBeVisible({ timeout: 10000 });
      await expect(page.getByText('Your inbox is empty', { exact: true })).toHaveCount(0);
    }

    const { items } = await api.listInboxItems(request, testUser.token);
    await api.removeFromInbox(request, testUser.token, items[0].id);
    await page.goto('/user/inbox');
    await expect(page.getByText('Your inbox is empty', { exact: true })).toBeVisible({ timeout: 15000 });
  });

  test('the inbox counts the items it shows, and its card shows a description without the Markdown signs', async ({ page, request, testUser, testProject }) => {
    const key = testProject.key;
    const open = await api.createWorkItem(request, testUser.token, key, {
      title: 'Still open', type: 'task', description: '## Context\n\nThe **sign-in** page redirects to `/login`.',
    });
    const finished = await api.createWorkItem(request, testUser.token, key, { title: 'Finished since', type: 'task' });
    for (const status of ['in_progress', 'in_review', 'done']) {
      await api.updateWorkItem(request, testUser.token, key, finished.item_number, { status });
    }
    for (const item of [finished, open]) await api.addToInbox(request, testUser.token, item.id);

    await page.goto('/user/inbox');
    const card = cardOf(page, 'Still open');
    await expect(card).toBeVisible({ timeout: 15000 });
    await expect(card).toContainText('Context The sign-in page redirects to /login.');
    // Completed items are hidden unless the page's settings say otherwise, and are not in the number.
    await expect(cardOf(page, 'Finished since')).toHaveCount(0);
    await expect(page.getByRole('heading', { name: 'Inbox', exact: true }).locator('xpath=..')).toContainText('(1)');
  });

  test('the watchlist never calls an assigned item unassigned, whichever project its assignee is in', async ({ page, request, testUser, testProject }) => {
    const admin = getAdminToken();
    const suffix = randomUUID().slice(0, 4).toUpperCase();
    const other = await api.createProject(request, testUser.token, `W${suffix}`, `Watched elsewhere ${suffix}`);
    // One assignee per project, neither a member of the other's: the page asks for one project's members only.
    const people: string[] = [];
    try {
      for (const [i, key] of [testProject.key, other.key].entries()) {
        const name = `Assignee ${i} ${suffix}`;
        const { user } = await api.createUser(request, admin, `e2e-assignee-${i}-${randomUUID().slice(0, 8)}@test.local`, name);
        people.push(user.id);
        await api.addMember(request, testUser.token, key, user.id, 'member');
        const item = await api.createWorkItem(request, testUser.token, key, { title: `Assigned in project ${i}`, type: 'task', assignee_id: user.id });
        expect((await api.toggleWatch(request, testUser.token, key, item.item_number)).is_watching).toBe(true);
      }
      const free = await api.createWorkItem(request, testUser.token, testProject.key, { title: 'Nobody has this', type: 'task' });
      await api.toggleWatch(request, testUser.token, testProject.key, free.item_number);

      await page.goto('/user/watchlist');
      for (const i of [0, 1]) {
        const card = cardOf(page, `Assigned in project ${i}`);
        await expect(card).toContainText(new RegExp(`Assignee ${i} ${suffix}|Someone else`), { timeout: 15000 });
        await expect(card).not.toContainText('Unassigned');
      }
      await expect(cardOf(page, 'Nobody has this')).toContainText('Unassigned');
    } finally {
      for (const id of people) await api.deactivateUser(request, admin, id).catch(() => {});
    }
  });

  test('a queue\'s card shows that you watch the item and have it in your inbox', async ({ page, request, testUser, testProject }) => {
    const key = testProject.key;
    const queue = await api.createQueue(request, testUser.token, key, { name: 'Phone queue', queue_type: 'support' });
    const mine = await api.createWorkItem(request, testUser.token, key, { title: 'Followed ticket', type: 'ticket', queue_id: queue.id });
    await api.createWorkItem(request, testUser.token, key, { title: 'Other ticket', type: 'ticket', queue_id: queue.id });
    await api.addToInbox(request, testUser.token, mine.id);
    expect((await api.toggleWatch(request, testUser.token, key, mine.item_number)).is_watching).toBe(true);

    await page.goto(`/d/projects/${key}/queues/${queue.id}/items`);
    const card = cardOf(page, 'Followed ticket');
    await expect(card.getByRole('button', { name: 'Unwatch', exact: true })).toBeVisible({ timeout: 15000 });
    const other = cardOf(page, 'Other ticket');
    await expect(other.getByRole('button', { name: 'Send to inbox', exact: true })).toBeVisible();
    await expect(other.getByRole('button', { name: 'Watch', exact: true })).toBeVisible();
    // The button does what it says: it takes the item out, and then offers to send it again.
    await card.getByRole('button', { name: 'Remove from inbox', exact: true }).click();
    await expect(card.getByRole('button', { name: 'Send to inbox', exact: true })).toBeVisible({ timeout: 10000 });
    expect((await api.listInboxItems(request, testUser.token)).items).toHaveLength(0);
  });

  test('a card knows that its item is in the inbox, past the first fifty of it too', async ({ page, request, testUser, testProject }) => {
    const add = async (title: string) => {
      const item = await api.createWorkItem(request, testUser.token, testProject.key, { title, type: 'task' });
      await api.addToInbox(request, testUser.token, item.id);
    };
    for (let i = 0; i < 50; i += 10) await Promise.all(Array.from({ length: 10 }, (_, n) => add(`Filler ${i + n}`)));
    await add('Fifty-first');

    await page.goto(`/d/projects/${testProject.key}/items`);
    const card = cardOf(page, 'Fifty-first');
    await expect(card).toBeVisible({ timeout: 15000 });
    await expect(card.getByRole('button', { name: 'Remove from inbox', exact: true })).toBeVisible();
  });
});
