import { test, expect } from '../../lib/fixtures';
import * as api from '../../lib/api';
import type { Locator, Page } from '@playwright/test';

// What a phone draws wrong without any page panning sideways: rows that squeeze or wrap their
// parts over each other, and controls that only a hover reveals (ADEVT-1438).

/** How far the window can pan sideways. */
const sidewaysRange = (page: Page) =>
  page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);

const box = async (target: Locator) => (await target.boundingBox())!;

const opacityOf = (target: Locator) => target.evaluate((el) => getComputedStyle(el).opacity);
const fontSizeOf = (target: Locator) => target.evaluate((el) => parseFloat(getComputedStyle(el).fontSize));

test.describe('On a phone', () => {
  test.use({ viewport: { width: 390, height: 844 } });

  test('an All-items card keeps its ID clear of the badges beside it', async ({ page, request, testUser, testProject }) => {
    // Type, status, priority and complexity together are wider than the card, so the row has to scroll.
    const item = await api.createWorkItem(request, testUser.token, testProject.key, {
      title: 'Crowded card', type: 'feedback', priority: 'critical', complexity: 'xhigh',
    });
    await page.goto('/d/items');
    const card = page.getByRole('button').filter({ hasText: 'Crowded card' }).filter({ visible: true });
    await expect(card).toBeVisible({ timeout: 15000 });

    const id = card.getByText(item.display_id, { exact: true });
    const type = card.getByText('Feedback', { exact: true });
    await expect(id).toBeInViewport({ ratio: 1 });
    const idBox = await box(id);
    const typeBox = await box(type);
    expect(idBox.x + idBox.width).toBeLessThanOrEqual(typeBox.x);
    // The namespace's name is drawn too, not squeezed to nothing.
    const where = card.locator('[data-namespace]');
    expect((await box(where)).width).toBeGreaterThan(idBox.width + 20);
  });

  test('the work item page keeps Back on one line and the assign hint on a line of its own', async ({ page, request, testUser, testProject }) => {
    // Unassigned, so the page says who may start an agent instead of offering the button.
    const item = await api.createWorkItem(request, testUser.token, testProject.key, { title: 'Hint item', type: 'task' });
    await page.goto(`/d/projects/${testProject.key}/items/${item.item_number}`);
    await expect(page.getByRole('heading', { level: 1, name: 'Hint item' })).toBeVisible({ timeout: 15000 });

    const back = page.getByRole('button', { name: 'Back to items' });
    const hint = page.getByText('Assign this item to yourself to start an agent.').filter({ visible: true });
    await expect(hint).toBeVisible({ timeout: 15000 });
    const backBox = await box(back);
    const hintBox = await box(hint);
    // One line of text-sm is 20px tall.
    expect(backBox.height).toBeLessThanOrEqual(24);
    expect(hintBox.height).toBeLessThanOrEqual(20);
    expect(hintBox.y).toBeGreaterThanOrEqual(backBox.y + backBox.height);
    const properties = page.getByRole('button', { name: 'Properties', exact: true });
    await expect(properties).toBeInViewport({ ratio: 1 });
    expect(await sidewaysRange(page)).toBeLessThanOrEqual(0);
  });

  test('an agent\'s long name on a comment wraps clear of the comment\'s buttons', async ({ page, request, testUser, testProject }) => {
    const agent = 'Release notes and changelog writer for the web application platform';
    const item = await api.createWorkItem(request, testUser.token, testProject.key, { title: 'Agent item', type: 'task' });
    await api.addComment(request, testUser.token, testProject.key, item.item_number, 'Written by an agent.');
    await page.route(/\/api\/v1\/.*\/items\/\d+\/comments(\?|$)/, async (route) => {
      const response = await route.fetch();
      const body = await response.json();
      for (const comment of body.data) comment.via_agent = { key: 'writer', name: agent };
      await route.fulfill({ response, json: body });
    });
    await page.goto(`/d/projects/${testProject.key}/items/${item.item_number}`);
    const comment = page.getByTestId('comment').filter({ hasText: 'Written by an agent.' });
    const name = comment.getByText(agent, { exact: false });
    await expect(name).toBeVisible({ timeout: 15000 });
    const nameBox = await box(name);
    const edit = await box(comment.getByRole('button', { name: 'Edit', exact: true }));
    expect(nameBox.x + nameBox.width).toBeLessThanOrEqual(edit.x);
    expect(await sidewaysRange(page)).toBeLessThanOrEqual(0);
  });

  test('the New item dialog shows its whole title beside the project key', async ({ page, testProject }) => {
    await page.goto(`/d/projects/${testProject.key}/items`);
    await page.getByRole('button', { name: 'New', exact: true }).click();
    const dialog = page.getByRole('dialog');
    const title = dialog.getByRole('heading', { level: 2 });
    await expect(title).toBeVisible();
    expect(await title.evaluate((el) => el.scrollWidth <= el.clientWidth + 1)).toBe(true);
    await expect(dialog.getByText(testProject.key, { exact: true })).toBeInViewport({ ratio: 1 });
  });

  test('the preferences strip brings the current section into view and shows there is more', async ({ page }) => {
    const strip = page.getByRole('main').getByRole('navigation');
    const last = strip.getByRole('link', { name: 'Authentication', exact: true });

    // Loaded on a section that sits past the screen's edge, the strip has already scrolled to it.
    await page.goto('/preferences/authentication');
    await expect(last).toBeVisible({ timeout: 15000 });
    await expect(last).toBeInViewport({ ratio: 0.95 });
    await expect(last).toHaveAttribute('aria-current', 'page');

    // On the first section the last one is off the edge, and an arrow says the strip goes on.
    await strip.getByRole('link', { name: 'Profile', exact: true }).click();
    await expect(page).toHaveURL(/\/preferences\/profile$/);
    await expect(strip.getByRole('link', { name: 'Profile', exact: true })).toBeInViewport({ ratio: 0.95 });
    await expect(last).not.toBeInViewport({ ratio: 0.95 });
    const more = await strip.evaluate((nav) => {
      const arrow = nav.querySelector('svg.lucide-chevron-right');
      return arrow !== null && arrow.getBoundingClientRect().width > 0;
    });
    expect(more).toBe(true);
    expect(await sidewaysRange(page)).toBeLessThanOrEqual(0);
  });

  test('the menu\'s project list hides the menu rows it opens over', async ({ page, testProject }) => {
    await page.goto(`/d/projects/${testProject.key}/items`);
    await page.getByRole('button', { name: 'Menu', exact: true }).click();
    await page.getByTestId('project-switcher-badge').filter({ visible: true }).click();
    const list = page.getByTestId('scope-project-list');
    await expect(list).toBeVisible();

    // The list covers the menu's first rows, so a see-through panel draws their text behind its own.
    // Chromium reports the colour as rgb(), rgba() or a "… / alpha" form; no alpha means solid.
    const alpha = await list.evaluate((el) => {
      const colour = getComputedStyle(el).backgroundColor;
      const slash = colour.match(/\/\s*([\d.]+)\s*\)/);
      if (slash) return parseFloat(slash[1]);
      const rgba = colour.match(/^rgba\((?:[^,]+,){3}\s*([\d.]+)\)/);
      return rgba ? parseFloat(rgba[1]) : 1;
    });
    expect(alpha).toBeGreaterThanOrEqual(0.9);
  });

  test('a card\'s scroll arrows pass under the pinned title row', async ({ page, request, testUser, testProject }) => {
    for (let i = 0; i < 12; i++) {
      await api.createWorkItem(request, testUser.token, testProject.key, {
        title: `Arrow item ${i}`, type: 'feedback', priority: 'critical', complexity: 'xhigh',
      });
    }
    await page.goto(`/d/projects/${testProject.key}/items`);
    await expect(page.getByRole('button').filter({ hasText: 'Arrow item 0' }).filter({ visible: true })).toBeVisible({ timeout: 15000 });
    const board = page.getByRole('button', { name: 'Board', exact: true });

    // Scroll one badge row's arrow behind the title row, then ask which of the two paints on top. An
    // arrow with a z-index of its own in the page's stacking context paints over the header; one inside
    // a stacking context of its row's does not.
    const leaks = await board.evaluate(async (boardButton) => {
      let title: Element = boardButton;
      while (getComputedStyle(title).position !== 'sticky') {
        if (!title.parentElement) throw new Error('the title row is not pinned');
        title = title.parentElement;
      }
      const arrows = () => Array.from(document.querySelectorAll('svg.lucide-chevron-right')).filter((el) => el.getBoundingClientRect().width > 0);
      const bar = () => title.getBoundingClientRect();
      const target = arrows().find((el) => el.getBoundingClientRect().top > bar().bottom + 200);
      if (!target) throw new Error('no badge row overflows, so no arrow is drawn');
      const r = target.getBoundingClientRect();
      window.scrollBy(0, r.top + r.height / 2 - (bar().top + bar().height / 2));
      await new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve)));
      const zOf = (el: Element) => Number(getComputedStyle(el).zIndex) || 0;
      let behind = 0;
      let count = 0;
      for (const arrow of arrows()) {
        const a = arrow.getBoundingClientRect();
        if (a.bottom <= bar().top || a.top >= bar().bottom) continue;
        behind++;
        let isolated = false;
        for (let p = arrow.parentElement; p && p !== document.body; p = p.parentElement) {
          if (getComputedStyle(p).isolation === 'isolate') { isolated = true; break; }
        }
        if (!isolated && zOf(arrow) >= zOf(title)) count++;
      }
      if (behind === 0) throw new Error('no arrow ended up behind the title row');
      return count;
    });
    expect(leaks).toBe(0);
  });
});

test.describe('On a small phone', () => {
  test.use({ viewport: { width: 360, height: 640 } });

  test('the project overview\'s page icons keep each label whole, and the page does not pan sideways', async ({ page, testProject }) => {
    await page.goto(`/d/projects/${testProject.key}`);
    const main = page.getByRole('main');
    await expect(main.getByText('Open work items', { exact: false }).first()).toBeVisible({ timeout: 15000 });

    for (const name of ['Overview', 'Items', 'Queues', 'Milestones', 'Workflows', 'Settings']) {
      const link = main.getByRole('link', { name, exact: true });
      await expect(link, name).toBeInViewport({ ratio: 1 });
      const label = link.getByText(name, { exact: true });
      // One line of text-xs is 16px tall; a wrapped label is 32px.
      expect((await box(label)).height, name).toBeLessThanOrEqual(18);
      expect(await label.evaluate((el) => el.scrollWidth <= el.clientWidth), name).toBe(true);
    }
    expect(await sidewaysRange(page)).toBeLessThanOrEqual(0);
  });
});

test.describe('On the smallest phone', () => {
  // isMobile: without it the desktop scrollbar's gutter hides the first 15px of an overflow.
  test.use({ viewport: { width: 320, height: 640 }, hasTouch: true, isMobile: true });

  test('a page over every namespace wraps its title in a language with long words', async ({ page }) => {
    await page.addInitScript(() => localStorage.setItem('weaver_language', 'es'));
    for (const path of ['/d/agents', '/d/repositories']) {
      await page.goto(path);
      const title = page.getByRole('heading', { level: 1 });
      await expect(title, path).toContainText('Todos los espacios de nombres', { timeout: 15000 });
      const { x, width } = await box(title);
      expect(x + width, path).toBeLessThanOrEqual(320);
      expect(await sidewaysRange(page), path).toBeLessThanOrEqual(0);
    }
  });
});

test.describe('On a touch screen', () => {
  // hasTouch turns the hover and pointer media features to a phone's; isMobile alone leaves them a desktop's.
  test.use({ viewport: { width: 390, height: 844 }, hasTouch: true });

  test('the description\'s edit and copy buttons show without a hover, and fields are 16px', async ({ page, request, testUser, testProject }) => {
    const item = await api.createWorkItem(request, testUser.token, testProject.key, {
      title: 'Touch item', type: 'task', description: 'Some text.',
    });
    await page.goto(`/d/projects/${testProject.key}/items/${item.item_number}`);
    await expect(page.getByRole('heading', { level: 1, name: 'Touch item' })).toBeVisible({ timeout: 15000 });

    const edit = page.getByRole('button', { name: 'Edit', exact: true }).first();
    const copy = page.getByRole('button', { name: 'Copy to clipboard', exact: true }).first();
    const comment = page.getByPlaceholder('Add a comment', { exact: false });
    await expect(comment).toBeVisible();

    // hasTouch is what makes headless Chromium report a phone's media features; without them the
    // assertions below would be about a mouse.
    expect(await page.evaluate(() => matchMedia('(hover: none) and (pointer: coarse)').matches)).toBe(true);
    await expect.poll(() => opacityOf(edit)).toBe('1');
    await expect.poll(() => opacityOf(copy)).toBe('1');
    // iOS Safari zooms the page on a focused field whose text is under 16px.
    expect(await fontSizeOf(comment)).toBeGreaterThanOrEqual(16);

    await edit.click();
    await expect(page.getByRole('button', { name: 'Save', exact: true }).first()).toBeVisible();
  });
});

test.describe('On a touch tablet', () => {
  // Wider than a phone, but still no hover: a control hidden by the window's width never comes back here.
  test.use({ viewport: { width: 820, height: 1180 }, hasTouch: true });

  test('the work item page\'s row buttons show without a hover', async ({ page, request, testUser, testProject }) => {
    const parent = await api.createWorkItem(request, testUser.token, testProject.key, { title: 'Tablet parent', type: 'epic' });
    const item = await api.createSubItem(request, testUser.token, testProject.key, parent.item_number, { title: 'Tablet item' });
    await api.createSubItem(request, testUser.token, testProject.key, item.item_number, { title: 'Tablet sub-item' });
    const other = await api.createWorkItem(request, testUser.token, testProject.key, { title: 'Tablet relation', type: 'task' });
    await api.createRelation(request, testUser.token, testProject.key, item.item_number, {
      target_display_id: other.display_id, relation_type: 'relates_to',
    });
    await api.addComment(request, testUser.token, testProject.key, item.item_number, 'A tablet comment.');
    await api.createTimeEntry(request, testUser.token, testProject.key, item.item_number, {
      started_at: '2026-01-05T10:00:00Z', duration_seconds: 3600,
    });

    const open = async (query: string) => {
      await page.goto(`/d/projects/${testProject.key}/items/${item.item_number}${query}`);
      await expect(page.getByRole('heading', { level: 1, name: 'Tablet item' })).toBeVisible({ timeout: 15000 });
    };
    const shows = async (button: Locator, what: string) => {
      await expect(button, what).toBeVisible({ timeout: 15000 });
      await expect.poll(() => opacityOf(button), what).toBe('1');
    };

    await open('');
    expect(await page.evaluate(() => matchMedia('(hover: none) and (pointer: coarse)').matches)).toBe(true);
    const comment = page.getByTestId('comment').filter({ hasText: 'A tablet comment.' });
    await shows(comment.getByRole('button', { name: 'Edit', exact: true }), 'a comment\'s edit button');
    await shows(comment.getByRole('button', { name: 'Delete', exact: true }), 'a comment\'s delete button');
    await shows(page.locator('#sub-items-section').getByRole('button', { name: 'Unlink', exact: true }), 'a sub-item\'s unlink button');
    await shows(page.getByRole('navigation', { name: 'Parent', exact: true }).getByRole('button', { name: 'Unlink', exact: true }), 'the parent line\'s unlink button');

    await open('?tab=time');
    const entry = page.locator('.group\\/entry');
    await shows(entry.getByRole('button', { name: 'Edit', exact: true }), 'a time entry\'s edit button');
    await shows(entry.getByRole('button', { name: 'Delete', exact: true }), 'a time entry\'s delete button');

    await open('?tab=relations');
    const remove = page.getByRole('main').getByRole('button', { name: 'Remove', exact: true });
    await shows(remove, 'a relation\'s remove button');
    await remove.tap();
    await expect(page.getByRole('main').getByRole('link', { name: 'Tablet relation', exact: true })).toHaveCount(0);
  });
});

test.describe('With a keyboard', () => {
  test('a comment\'s edit button shows when the focus reaches it, and only then', async ({ page, request, testUser, testProject }) => {
    const item = await api.createWorkItem(request, testUser.token, testProject.key, { title: 'Keyboard item', type: 'task' });
    await api.addComment(request, testUser.token, testProject.key, item.item_number, 'A comment to edit.');
    await page.goto(`/d/projects/${testProject.key}/items/${item.item_number}`);
    const comment = page.getByTestId('comment').filter({ hasText: 'A comment to edit.' });
    const edit = comment.getByRole('button', { name: 'Edit', exact: true });
    await expect(comment).toBeVisible({ timeout: 15000 });
    await expect.poll(() => opacityOf(edit)).toBe('0');

    // Tab first, so the browser takes the focus for a keyboard's and draws it (:focus-visible).
    await page.keyboard.press('Tab');
    await edit.focus();
    await expect.poll(() => opacityOf(edit)).toBe('1');
  });
});
