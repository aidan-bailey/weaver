import { randomUUID } from 'crypto';
import { test, expect } from '../../lib/fixtures';
import * as api from '../../lib/api';
import type { APIRequestContext, Locator, Page } from '@playwright/test';

// The work item page's rows and small forms where the row is narrow: a phone, and a tablet whose sidebar
// leaves the page a phone's width. Each case is a title, a name, a value or a field the row used to
// squeeze out of sight while the page itself never panned (ADEVT-1808).

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';
const LONG_NAME = 'Aleksandra Konstantinopoulou-Weber';
const LONG_TITLE = 'Refund path: partial refunds, and refunds after the settlement window has closed';
const RELATED_TITLE = 'Webhook retries send the same event twice when the receiver answers slowly';

/** Where an element is and how much of its own text it shows. A zero-width element has a rect too. */
const rect = (target: Locator) =>
  target.evaluate((el) => {
    const r = el.getBoundingClientRect();
    return {
      left: r.left, right: r.right, top: r.top, bottom: r.bottom, width: r.width, height: r.height,
      whole: el.scrollWidth <= el.clientWidth + 1,
    };
  });

/** The room a select has for its text less what the shown option needs; under -1 (rounding) the text is cut. */
const selectSpare = (target: Locator) =>
  target.evaluate((el) => {
    const select = el as HTMLSelectElement;
    const style = getComputedStyle(select);
    const pen = document.createElement('canvas').getContext('2d')!;
    pen.font = `${style.fontWeight} ${style.fontSize} ${style.fontFamily}`;
    const room = select.clientWidth - parseFloat(style.paddingLeft) - parseFloat(style.paddingRight);
    return room - pen.measureText(select.selectedOptions[0].text).width;
  });

const openItem = async (page: Page, projectKey: string, itemNumber: number, query = '') => {
  await page.goto(`/d/projects/${projectKey}/items/${itemNumber}${query}`);
  await expect(page.getByRole('heading', { level: 1 })).toBeVisible({ timeout: 15000 });
};

async function rename(request: APIRequestContext, token: string, displayName: string) {
  const res = await request.patch(`${BASE_URL}/api/v1/user/profile`, {
    headers: { Authorization: `Bearer ${token}` },
    data: { display_name: displayName },
  });
  expect(res.ok(), await res.text()).toBe(true);
}

test.describe('Work item rows on a phone', () => {
  test.use({ viewport: { width: 360, height: 640 }, hasTouch: true });

  test('sub-items, relations and linked pull requests show their titles', async ({ page, request, testUser, testProject }) => {
    const item = await api.createWorkItem(request, testUser.token, testProject.key, { title: 'Rows', type: 'epic' });
    await api.createSubItem(request, testUser.token, testProject.key, item.item_number, { title: LONG_TITLE, priority: 'high' });
    const other = await api.createWorkItem(request, testUser.token, testProject.key, { title: RELATED_TITLE, type: 'bug', priority: 'critical' });
    await api.createRelation(request, testUser.token, testProject.key, item.item_number, {
      target_display_id: other.display_id, relation_type: 'relates_to',
    });
    // A linked pull request needs a mirrored repository; the row only needs its list.
    await page.route(`**/projects/${testProject.key}/items/${item.item_number}/pull-requests`, (route) =>
      route.fulfill({
        json: {
          data: [{
            id: randomUUID(), repository: { id: randomUUID(), name: 'web', full_name: null }, number: 1, state: 'open',
            title: LONG_TITLE, author: null, head_branch: 'fix/pull-work', base_branch: 'main',
            opened_commit: null, head_commit: null, merge_base: null, landed_commit: null, branch_deleted_at: null,
            closed_at: null, closed_by: null, merged_at: null, created_at: '2026-01-05T10:00:00Z',
            updated_at: '2026-01-05T10:00:00Z', github: null, comment_count: 0,
          }],
        },
      }));

    await openItem(page, testProject.key, item.item_number);
    const section = page.locator('#sub-items-section');
    const subTitle = section.getByRole('link', { name: LONG_TITLE, exact: true });
    await expect(subTitle).toBeVisible({ timeout: 15000 });
    const sectionBox = await rect(section);
    const subBox = await rect(subTitle);
    expect(subBox.width).toBeGreaterThan(sectionBox.width / 2);
    // The unlink cross is beside the row's text, not on it.
    const unlink = await rect(section.getByRole('button', { name: 'Unlink', exact: true }));
    expect(subBox.right).toBeLessThanOrEqual(unlink.left);
    expect(unlink.right).toBeLessThanOrEqual(sectionBox.right);

    await openItem(page, testProject.key, item.item_number, '?tab=relations');
    const main = page.getByRole('main');
    const type = main.getByRole('combobox', { name: 'Relation type', exact: true });
    await expect(type).toBeVisible({ timeout: 15000 });
    const relationTitle = main.getByRole('link', { name: RELATED_TITLE, exact: true });
    await expect(relationTitle).toBeVisible();
    expect((await rect(relationTitle)).width).toBeGreaterThan(sectionBox.width / 2);

    await openItem(page, testProject.key, item.item_number, '?tab=pull-requests');
    const row = main.getByRole('listitem').filter({ hasText: 'web!1' });
    await expect(row).toBeVisible({ timeout: 15000 });
    const pullTitle = await rect(row.getByRole('link', { name: LONG_TITLE, exact: true }));
    expect(pullTitle.width).toBeGreaterThan(sectionBox.width / 2);
  });

  test('a long author name leaves the date, the duration and the buttons clear', async ({ page, request, testUser, testProject }) => {
    await rename(request, testUser.token, LONG_NAME);
    const item = await api.createWorkItem(request, testUser.token, testProject.key, {
      title: 'Long author', type: 'task', description: 'A paragraph to comment on.',
    });
    await api.addComment(request, testUser.token, testProject.key, item.item_number, 'A plain comment.');
    await api.createTimeEntry(request, testUser.token, testProject.key, item.item_number, {
      started_at: '2026-01-05T10:00:00Z', duration_seconds: 5400,
    });

    /** The row shows its name on one line, its date whole, and neither runs under the icons or past the row. */
    const checkRow = async (row: Locator, right: number) => {
      const name = await rect(row.getByText(LONG_NAME, { exact: true }));
      expect(name.width).toBeGreaterThan(120);
      expect(name.height).toBeLessThanOrEqual(26);
      expect(name.right).toBeLessThanOrEqual(right);
      const date = await rect(row.getByText(/^\d{1,2}\/\d{1,2}\/\d{4}/));
      expect(date.width).toBeGreaterThan(80);
      expect(date.whole).toBe(true);
      expect(date.right).toBeLessThanOrEqual(right);
    };

    await openItem(page, testProject.key, item.item_number);
    const comment = page.getByTestId('comment').filter({ hasText: 'A plain comment.' });
    await expect(comment.getByText(LONG_NAME, { exact: true })).toBeVisible({ timeout: 15000 });
    await checkRow(comment, (await rect(comment.getByRole('button', { name: 'Edit', exact: true }))).left);

    await openItem(page, testProject.key, item.item_number, '?tab=time');
    const entry = page.locator('.group\\/entry');
    await expect(entry.getByText(LONG_NAME, { exact: true })).toBeVisible({ timeout: 15000 });
    const edit = await rect(entry.getByRole('button', { name: 'Edit', exact: true }));
    await checkRow(entry, edit.left);
    const duration = await rect(entry.getByText('1h 30m', { exact: true }));
    expect(duration.right).toBeLessThanOrEqual(edit.left);

    await api.addInlineComment(request, testUser.token, testProject.key, item.item_number, 'On the text.', {
      start_line: 1, end_line: 1, snippet: 'A paragraph to comment on.',
    });
    await openItem(page, testProject.key, item.item_number);
    await page.getByTestId('inline-comment-gutter-icon').click();
    const reply = page.getByTestId('inline-comment-thread-item');
    await expect(reply).toBeVisible();
    await checkRow(reply, (await rect(reply)).right);
  });

  test('the new sub-item form shows which type and project it will create', async ({ page, request, testUser, testProject }) => {
    // The project picker shows only with a second project to choose.
    const second = await api.createProject(request, testUser.token, `R${randomUUID().slice(0, 4).toUpperCase()}`, 'Second project');
    try {
      const item = await api.createWorkItem(request, testUser.token, testProject.key, { title: 'Parent', type: 'epic' });
      await openItem(page, testProject.key, item.item_number);
      const section = page.locator('#sub-items-section');
      await section.getByRole('button', { name: 'Create', exact: true }).click();
      const type = section.getByRole('combobox', { name: 'Type', exact: true });
      const project = section.getByRole('combobox', { name: 'Project', exact: true });
      await expect(type).toHaveValue('task');
      await expect(project).toHaveValue(testProject.key);
      expect(await selectSpare(type)).toBeGreaterThanOrEqual(-1);
      expect(await selectSpare(project)).toBeGreaterThanOrEqual(-1);
      const right = (await rect(section)).right;
      expect((await rect(section.getByRole('button', { name: 'Cancel', exact: true }))).right).toBeLessThanOrEqual(right);

      // Beside a tablet's sidebar the title field is the part that used to be squeezed.
      await page.setViewportSize({ width: 768, height: 1024 });
      const title = section.getByPlaceholder('Sub-item title...');
      await expect.poll(async () => (await rect(title)).width).toBeGreaterThan(200);
      expect(await selectSpare(type)).toBeGreaterThanOrEqual(-1);
      expect(await selectSpare(project)).toBeGreaterThanOrEqual(-1);
    } finally {
      await api.deleteProject(request, testUser.token, second.key);
    }
  });

  test('the time form shows the whole date and stays inside its row, also beside a tablet\'s sidebar', async ({ page, request, testUser, testProject }) => {
    const item = await api.createWorkItem(request, testUser.token, testProject.key, { title: 'Time form', type: 'task' });
    await api.createTimeEntry(request, testUser.token, testProject.key, item.item_number, {
      started_at: '2026-01-05T10:00:00Z', duration_seconds: 5400, description: 'Read the logs',
    });
    await openItem(page, testProject.key, item.item_number, '?tab=time');
    const entry = page.locator('.group\\/entry');
    await entry.getByRole('button', { name: 'Edit', exact: true }).click();
    // The new entry's date comes first on the page, the edited one's after it.
    const dates = page.getByRole('main').locator('input[type="date"]').filter({ visible: true });
    await expect(dates).toHaveCount(2);
    const newDate = dates.first();
    const editDate = entry.locator('input[type="date"]');
    await expect(editDate).toHaveValue('2026-01-05');

    // The date's text, its padding and the browser's calendar icon take about 140px in a 16px field.
    for (const date of [newDate, editDate]) expect((await rect(date)).width).toBeGreaterThanOrEqual(140);

    await page.setViewportSize({ width: 768, height: 1024 });
    const description = entry.getByPlaceholder('What did you work on?').filter({ visible: true });
    await expect(description).toHaveValue('Read the logs');
    await expect.poll(async () => (await rect(newDate)).width).toBeGreaterThanOrEqual(140);
    expect((await rect(editDate)).width).toBeGreaterThanOrEqual(140);
    expect((await rect(description)).width).toBeGreaterThan(150);
    const right = (await rect(entry)).right;
    const cancel = entry.getByRole('button', { name: 'Cancel', exact: true }).filter({ visible: true });
    expect((await rect(cancel)).right).toBeLessThanOrEqual(right + 1);
  });

  test('the New item dialog gives the attachment box a line of its own', async ({ page, testUser, testProject }) => {
    await page.goto(`/d/projects/${testProject.key}/items`);
    await page.getByRole('button', { name: 'New', exact: true }).click();
    const dialog = page.getByRole('dialog');
    const files = dialog.getByLabel('Attachments', { exact: true });
    await expect(files).toBeVisible();
    const filesBox = await rect(files);
    const cancel = await rect(dialog.getByRole('button', { name: 'Cancel', exact: true }));
    expect(filesBox.width).toBeGreaterThan((await rect(dialog)).width * 0.7);
    expect(filesBox.bottom).toBeLessThanOrEqual(cancel.top);

    // A picked watcher's cross says whom it takes off the list.
    await dialog.getByText('Add watchers...', { exact: true }).click();
    await dialog.getByRole('button', { name: new RegExp(testUser.email) }).click();
    await dialog.getByRole('button', { name: `Remove ${testUser.displayName}`, exact: true }).click();
    await expect(dialog.getByRole('button', { name: `Remove ${testUser.displayName}`, exact: true })).toHaveCount(0);
  });
});
