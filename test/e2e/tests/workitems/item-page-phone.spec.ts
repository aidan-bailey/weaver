import { test, expect } from '../../lib/fixtures';
import * as api from '../../lib/api';
import type { Locator, Page } from '@playwright/test';

// The work item page's controls that a narrow screen used to push out of reach, and the words its
// Activity tab and its fields show (ADEVT-1808).

const PARAGRAPH =
  'The warehouse team sorts parcels by that reference, so they look it up by hand for every order that leaves the building before noon.';

const box = async (target: Locator) => (await target.boundingBox())!;

const openItem = async (page: Page, projectKey: string, itemNumber: number, query = '') => {
  await page.goto(`/d/projects/${projectKey}/items/${itemNumber}${query}`);
  await expect(page.getByRole('heading', { level: 1 })).toBeVisible({ timeout: 15000 });
};

/** Selects six characters that start in the last 130px of a line of the description. */
const selectNearRightEdge = async (page: Page) => {
  const found = await page.getByTestId('description-body').evaluate((body) => {
    const text = document.createTreeWalker(body, NodeFilter.SHOW_TEXT).nextNode()!;
    const right = body.getBoundingClientRect().right;
    for (let i = text.textContent!.length - 6; i > 0; i--) {
      const range = document.createRange();
      range.setStart(text, i);
      range.setEnd(text, i + 6);
      const rects = range.getClientRects();
      if (rects.length !== 1 || rects[0].left < right - 130) continue;
      window.getSelection()!.removeAllRanges();
      window.getSelection()!.addRange(range);
      return true;
    }
    return false;
  });
  expect(found, 'some words sit near the right edge').toBe(true);
};

test.describe('Work item page on a phone', () => {
  test.use({ viewport: { width: 390, height: 844 } });

  test('editing the title or a file\'s description keeps Save and Cancel on the screen', async ({ page, request, testUser, testProject }) => {
    const item = await api.createWorkItem(request, testUser.token, testProject.key, { title: 'Old title', type: 'task' });
    await api.uploadAttachment(request, testUser.token, testProject.key, item.item_number, 'server.log', Buffer.from('a line'), 'text/plain', 'Before');

    for (const width of [320, 390]) {
      await page.setViewportSize({ width, height: 844 });
      await openItem(page, testProject.key, item.item_number);
      const title = page.getByRole('heading', { level: 1 });
      await title.click();
      const field = page.getByRole('textbox', { name: 'Title', exact: true });
      await expect(field).toBeFocused();
      await expect(page.getByRole('button', { name: 'Save', exact: true })).toBeInViewport({ ratio: 1 });
      await field.fill('Never saved');
      await page.getByRole('button', { name: 'Cancel', exact: true }).click();
      await expect(title).toHaveText('Old title');
    }

    await page.getByRole('heading', { level: 1 }).click();
    await page.getByRole('textbox', { name: 'Title', exact: true }).fill('New title');
    const saved = page.waitForResponse((r) => r.request().method() === 'PATCH' && r.url().endsWith(`/items/${item.item_number}`));
    await page.getByRole('button', { name: 'Save', exact: true }).click();
    expect((await saved).ok()).toBe(true);
    await expect(page.getByRole('heading', { level: 1 })).toHaveText('New title');

    await openItem(page, testProject.key, item.item_number, '?tab=attachments');
    await expect(page.getByRole('button', { name: 'Download', exact: true })).toBeVisible();
    await expect(page.getByRole('button', { name: 'Delete', exact: true })).toBeVisible();
    await page.getByRole('button', { name: 'Edit description', exact: true }).click();
    await expect(page.getByRole('textbox', { name: 'Edit description', exact: true })).toHaveValue('Before');
    await expect(page.getByRole('button', { name: 'Save', exact: true })).toBeInViewport({ ratio: 1 });
    await expect(page.getByRole('button', { name: 'Cancel', exact: true })).toBeInViewport({ ratio: 1 });
  });

  test('the inline comment box opens inside the text column, on a phone and beside the Properties panel', async ({ page, request, testUser, testProject }) => {
    const item = await api.createWorkItem(request, testUser.token, testProject.key, {
      title: 'Comment here', type: 'task', description: PARAGRAPH,
    });
    for (const viewport of [{ width: 390, height: 844 }, { width: 320, height: 568 }, { width: 1280, height: 800 }]) {
      const at = `${viewport.width}px`;
      await page.setViewportSize(viewport);
      await openItem(page, testProject.key, item.item_number);
      const column = await box(page.getByTestId('description-body'));
      await selectNearRightEdge(page);
      const add = page.getByTestId('inline-comment-add-button');
      await expect(add).toBeVisible();
      const addBox = await box(add);
      expect(addBox.x + addBox.width, at).toBeLessThanOrEqual(column.x + column.width + 1);

      await add.click();
      const composer = page.getByTestId('inline-comment-composer');
      await expect(composer.locator('textarea')).toBeFocused();
      const composerBox = await box(composer);
      expect(composerBox.x, at).toBeGreaterThanOrEqual(column.x - 1);
      expect(composerBox.x + composerBox.width, at).toBeLessThanOrEqual(column.x + column.width + 1);
      await composer.getByRole('button', { name: 'Cancel', exact: true }).click();
      await expect(composer).toHaveCount(0);
    }
  });

  test('the tab row says it goes on, and a link to a tab past the edge brings it into view', async ({ page, request, testUser, testProject }) => {
    const item = await api.createWorkItem(request, testUser.token, testProject.key, { title: 'Many tabs', type: 'task' });
    await openItem(page, testProject.key, item.item_number, '?tab=watchers');
    const watchers = page.getByRole('button', { name: 'Watchers', exact: true });
    const comments = page.getByRole('button', { name: 'Comments', exact: true });
    await expect(watchers).toBeInViewport({ ratio: 0.95 });
    await expect(watchers).toHaveAttribute('aria-current', 'page');

    // From the first tab the last one is off the edge, and an arrow says so.
    await comments.click();
    await expect(comments).toBeInViewport({ ratio: 0.95 });
    await expect(watchers).not.toBeInViewport({ ratio: 0.95 });
    const strip = page.getByRole('navigation').filter({ has: comments });
    await expect(strip.locator('svg.lucide-chevron-right')).toBeVisible();
    await expect(page.getByRole('button', { name: 'Showing newest first', exact: true })).toBeInViewport({ ratio: 1 });
  });

  test('an outdated inline comment leaves the description its full width and opens level with it, a live one makes room for its marker', async ({ page, request, testUser, testProject }) => {
    const item = await api.createWorkItem(request, testUser.token, testProject.key, {
      title: 'Marked text', type: 'task', description: PARAGRAPH,
    });
    await api.addInlineComment(request, testUser.token, testProject.key, item.item_number, 'About this line.', {
      start_line: 1, end_line: 1, snippet: PARAGRAPH,
    });
    await openItem(page, testProject.key, item.item_number);
    const text = page.getByTestId('description-body').locator('p').first();
    const heading = page.getByRole('heading', { name: 'Description', exact: true });
    const marker = page.getByTestId('inline-comment-gutter-icon');
    await expect(marker).toBeVisible();
    const markerBox = await box(marker);
    expect((await box(text)).x).toBeGreaterThanOrEqual(markerBox.x + markerBox.width);

    // With its words gone from the description the comment is outdated and draws no marker.
    await api.updateWorkItem(request, testUser.token, testProject.key, item.item_number, {
      description: '[The runbook](https://example.com/runbook) has moved.',
    });
    await openItem(page, testProject.key, item.item_number);
    await expect(page.getByTestId('inline-comment-outdated-badge').first()).toBeVisible({ timeout: 10000 });
    await expect(marker).toHaveCount(0);
    expect((await box(text)).x - (await box(heading)).x).toBeLessThanOrEqual(12);
    // An empty gutter over the text would take the clicks on a line's first letters.
    await text.getByRole('link', { name: 'The runbook', exact: true }).click({ trial: true, position: { x: 4, y: 8 }, timeout: 5000 });

    await page.getByTestId('inline-comment-view').first().click();
    const thread = page.getByTestId('inline-comment-thread');
    await expect(thread).toBeVisible();
    expect(Math.abs((await box(thread)).x - (await box(text)).x)).toBeLessThanOrEqual(1);
  });

  test('editing a long description opens a box that fills most of the screen', async ({ page, request, testUser, testProject }) => {
    const item = await api.createWorkItem(request, testUser.token, testProject.key, {
      title: 'Long text', type: 'task', description: Array.from({ length: 60 }, (_, i) => `Line ${i + 1} of the description.`).join('\n'),
    });
    await openItem(page, testProject.key, item.item_number);
    await page.getByTestId('description-body').dblclick();
    const field = page.locator('textarea').first();
    await expect(field).toHaveValue(/^Line 1 of/);
    // Six lines of it are about 150px. It stops growing at 60% of the window, so its buttons stay near.
    const height = (await box(field)).height;
    expect(height).toBeGreaterThan(844 * 0.5);
    expect(height).toBeLessThanOrEqual(844 * 0.6 + 1);
  });

  test('the Properties dialog\'s labels name their fields', async ({ page, request, testUser, testProject }) => {
    const item = await api.createWorkItem(request, testUser.token, testProject.key, { title: 'Named fields', type: 'task', priority: 'low' });
    await openItem(page, testProject.key, item.item_number);
    await page.getByRole('button', { name: 'Properties', exact: true }).click();
    const dialog = page.getByRole('dialog');
    for (const name of ['Type', 'Status', 'Priority', 'Complexity', 'Milestone']) {
      await expect(dialog.getByRole('combobox', { name, exact: true }), name).toBeVisible();
    }
    await expect(dialog.getByLabel('Due Date', { exact: true })).toBeVisible();
    // These two are buttons: the label and the value name them together.
    await expect(dialog.getByRole('button', { name: 'Assignee Unassigned', exact: true })).toBeVisible();
    await expect(dialog.getByRole('button', { name: 'Visibility internal', exact: true })).toBeVisible();

    // The hidden side panel holds the same fields: a tap on the dialog's label has to reach the dialog's own.
    await dialog.getByText('Estimate', { exact: true }).click();
    await expect(dialog.getByRole('textbox', { name: 'Estimate', exact: true })).toBeFocused();

    const saved = page.waitForResponse((r) => r.request().method() === 'PATCH' && r.url().endsWith(`/items/${item.item_number}`));
    await dialog.getByRole('combobox', { name: 'Priority', exact: true }).selectOption('high');
    expect((await saved).ok()).toBe(true);
    expect((await api.getWorkItem(request, testUser.token, testProject.key, item.item_number)).priority).toBe('high');

    // WCAG 2.2 asks for 24px.
    const info = await box(dialog.getByRole('button', { name: 'Visibility', exact: true }));
    expect(Math.min(info.width, info.height)).toBeGreaterThanOrEqual(24);

    // Its help opens in the dialog, never in a second one over it: one Escape would close both.
    await dialog.getByRole('button', { name: 'Visibility', exact: true }).click();
    await expect(page.getByText('Only project members can see this item').filter({ visible: true })).toBeVisible();
    await expect(page.getByRole('dialog')).toHaveCount(1);
  });

  test('starting a blocked item asks inside Properties, not in a second dialog over it', async ({ page, request, testUser, testProject }) => {
    const blocker = await api.createWorkItem(request, testUser.token, testProject.key, { title: 'Comes first', type: 'task' });
    const item = await api.createWorkItem(request, testUser.token, testProject.key, { title: 'Comes second', type: 'task' });
    await api.createRelation(request, testUser.token, testProject.key, blocker.item_number, { target_display_id: item.display_id, relation_type: 'blocks' });
    await openItem(page, testProject.key, item.item_number);
    await page.getByRole('button', { name: 'Properties', exact: true }).click();
    const dialog = page.getByRole('dialog');
    const status = dialog.getByRole('combobox', { name: 'Status', exact: true });
    const question = dialog.getByRole('region', { name: 'Start a blocked item?', exact: true });

    await expect(status).not.toHaveValue('in_progress');
    const before = await status.inputValue();
    await status.selectOption('in_progress');
    await expect(question).toContainText('Comes first');
    await expect(dialog).toHaveCount(1);
    await question.getByRole('button', { name: 'Cancel', exact: true }).click();
    await expect(status).toHaveValue(before);

    const saved = page.waitForResponse((r) => r.request().method() === 'PATCH' && r.url().endsWith(`/items/${item.item_number}`));
    await status.selectOption('in_progress');
    await question.getByRole('button', { name: 'Continue', exact: true }).click();
    expect((await saved).ok()).toBe(true);
    await expect(status).toHaveValue('in_progress');
    await expect(question).toHaveCount(0);
  });

  test('the link to the top of the comments moves none of them when it shows', async ({ page, request, testUser, testProject }) => {
    const item = await api.createWorkItem(request, testUser.token, testProject.key, { title: 'Many comments', type: 'task' });
    for (let i = 1; i <= 8; i++) {
      await api.addComment(request, testUser.token, testProject.key, item.item_number, `Comment ${i}, long enough to take a second line on a phone's screen.`);
    }
    await openItem(page, testProject.key, item.item_number);
    const oldest = page.getByTestId('comment').last();
    await expect(oldest).toContainText('Comment 1,');
    const top = () => oldest.evaluate((el) => el.getBoundingClientRect().top + window.scrollY);
    const link = oldest.getByRole('button', { name: 'Top' });
    await expect(link).toHaveCount(0);
    const before = await top();
    await oldest.scrollIntoViewIfNeeded();
    await expect(link).toBeVisible();
    expect(Math.abs((await top()) - before)).toBeLessThanOrEqual(1);
  });
});

test('the title\'s field keeps the room to read it on a tablet, beside the sidebar', async ({ page, request, testUser, testProject }) => {
  const item = await api.createWorkItem(request, testUser.token, testProject.key, { title: 'The sign-in page drops the query string', type: 'task' });
  for (const width of [640, 768, 1024, 1280]) {
    await page.setViewportSize({ width, height: 844 });
    await openItem(page, testProject.key, item.item_number);
    await page.getByRole('heading', { level: 1 }).click();
    const field = page.getByRole('textbox', { name: 'Title', exact: true });
    expect((await box(field)).width, `${width}px`).toBeGreaterThan(300);
    for (const name of ['Save', 'Cancel']) {
      await expect(page.getByRole('button', { name, exact: true }), `${name} at ${width}px`).toBeInViewport({ ratio: 1 });
    }
  }
});

test('the Activity tab shows an estimate in hours and words every event in the reader\'s language', async ({ page, request, testUser, testProject }) => {
  const item = await api.createWorkItem(request, testUser.token, testProject.key, { title: 'Busy item', type: 'task' });
  await api.updateWorkItem(request, testUser.token, testProject.key, item.item_number, { estimated_seconds: 14400 });
  await api.createTimeEntry(request, testUser.token, testProject.key, item.item_number, { started_at: new Date().toISOString(), duration_seconds: 1800 });
  await api.addWatcher(request, testUser.token, testProject.key, item.item_number, testUser.id);

  await openItem(page, testProject.key, item.item_number, '?tab=activity');
  const events = page.getByTestId('activity-event');
  await expect(events.filter({ hasText: 'set Estimate' })).toContainText('4h');
  await expect(events.filter({ hasText: 'logged time' })).toHaveCount(1);
  await expect(events.filter({ hasText: 'added a watcher' })).toHaveCount(1);

  await page.addInitScript(() => localStorage.setItem('weaver_language', 'de'));
  await openItem(page, testProject.key, item.item_number, '?tab=activity');
  await expect(events.filter({ hasText: 'hat Zeit erfasst' })).toHaveCount(1);
  await expect(events.filter({ hasText: 'hat einen Beobachter hinzugefügt' })).toHaveCount(1);
});

test.describe('Work item page on a phone held sideways', () => {
  // hasTouch turns the hover media feature to a phone's; the width is past the sm breakpoint.
  test.use({ viewport: { width: 844, height: 390 }, hasTouch: true });

  test('a checkbox\'s Convert to sub-item button shows without a hover', async ({ page, request, testUser, testProject }) => {
    const item = await api.createWorkItem(request, testUser.token, testProject.key, {
      title: 'Checklist', type: 'task', description: '- [ ] Add the reference',
    });
    await openItem(page, testProject.key, item.item_number);
    expect(await page.evaluate(() => matchMedia('(hover: none)').matches)).toBe(true);
    const convert = page.getByRole('button', { name: 'Convert to sub-item', exact: true });
    await expect(convert).toBeVisible();
    await expect.poll(() => convert.evaluate((el) => getComputedStyle(el).opacity)).toBe('1');
  });

  test('a tap on the empty description opens its field, and editing a comment puts the cursor in it', async ({ page, request, testUser, testProject }) => {
    const item = await api.createWorkItem(request, testUser.token, testProject.key, { title: 'Nothing said yet', type: 'task' });
    await api.addComment(request, testUser.token, testProject.key, item.item_number, 'To be edited');
    await openItem(page, testProject.key, item.item_number);
    await page.getByRole('button', { name: 'No description. Click to add one.', exact: true }).tap();
    const description = page.locator('textarea').first();
    await expect(description).toBeFocused();
    await description.fill('Now it says something.');
    await page.getByRole('button', { name: 'Save', exact: true }).tap();
    await expect(page.getByTestId('description-body')).toHaveText('Now it says something.');

    const comment = page.getByTestId('comment');
    await comment.getByRole('button', { name: 'Edit', exact: true }).tap();
    await expect(comment.getByRole('textbox')).toBeFocused();
    await page.keyboard.type('!');
    await expect(comment.getByRole('textbox')).toHaveValue('To be edited!');
  });
});

test.describe('Work item page on a touch screen', () => {
  test.use({ viewport: { width: 390, height: 844 }, hasTouch: true });

  test("a tap on the item's ID says it was copied, with no tooltip left behind", async ({ page, request, testUser, testProject }) => {
    const item = await api.createWorkItem(request, testUser.token, testProject.key, { title: 'Copy my ID', type: 'task' });
    await openItem(page, testProject.key, item.item_number);
    const id = page.getByRole('button', { name: item.display_id, exact: true });
    const color = () => id.evaluate((el) => getComputedStyle(el).color);
    const before = await color();
    await id.tap();
    await expect.poll(color).not.toBe(before);
    await expect.poll(color, { timeout: 5000 }).toBe(before);
    await expect(page.getByRole('tooltip')).toHaveCount(0);
  });
});
