import type { APIRequestContext, Page } from '@playwright/test';
import { test, expect, type TestProject, type TestUser } from '../../lib/fixtures';
import * as api from '../../lib/api';

// The work item page stays mounted when the route moves to another item. What was typed or opened on
// one item must not show on the next one, or be saved to it (ADEVT-1808).

const HOUR = 3600;

/** "Item A" and its sub-item "Item B", which link to each other on the page. */
const setUpPair = async (request: APIRequestContext, testUser: TestUser, testProject: TestProject) => {
  const a = await api.createWorkItem(request, testUser.token, testProject.key, { title: 'Item A', type: 'task', description: 'About A.' });
  const b = await api.createSubItem(request, testUser.token, testProject.key, a.item_number, { title: 'Item B', description: 'About B.' });
  return { a: a.item_number, b: b.item_number };
};

const heading = (page: Page, name: string) => page.getByRole('heading', { level: 1, name, exact: true });
const titleField = (page: Page) => page.getByRole('textbox', { name: 'Title', exact: true });
const commentBox = (page: Page) => page.getByPlaceholder(/^Add a comment/);

/** Loads item B and follows its link to item A, so that the browser's Back returns to B without a reload. */
const openAFromB = async (page: Page, projectKey: string, b: number) => {
  await page.goto(`/d/projects/${projectKey}/items/${b}`);
  await expect(heading(page, 'Item B')).toBeVisible({ timeout: 15000 });
  await page.getByRole('navigation', { name: 'Parent', exact: true }).getByRole('link').click();
  await expect(heading(page, 'Item A')).toBeVisible();
};

test('text typed on an item stays with it: the next item shows and saves its own', async ({ page, request, testUser, testProject }) => {
  const { a, b } = await setUpPair(request, testUser, testProject);
  await openAFromB(page, testProject.key, b);
  await heading(page, 'Item A').click();
  await titleField(page).fill('Typed on A');
  await page.getByTestId('description-body').dblclick();
  const description = page.locator('textarea').first();
  await expect(description).toHaveValue('About A.');
  await description.fill('Described on A');
  await commentBox(page).fill('A comment for A');

  await page.goBack();
  await expect(heading(page, 'Item B')).toBeVisible();
  await expect(titleField(page)).toHaveCount(0);
  await expect(page.getByTestId('description-body')).toHaveText('About B.');
  await expect(commentBox(page)).toHaveValue('');

  // The way back finds the text where it was typed.
  await page.goForward();
  await expect(titleField(page)).toHaveValue('Typed on A');
  await expect(description).toHaveValue('Described on A');
  await expect(commentBox(page)).toHaveValue('A comment for A');
  const saved = page.waitForResponse((r) => r.request().method() === 'PATCH' && r.url().endsWith(`/items/${a}`));
  await titleField(page).press('Enter');
  expect((await saved).ok()).toBe(true);
  await expect(heading(page, 'Typed on A')).toBeVisible();
  expect((await api.getWorkItem(request, testUser.token, testProject.key, b)).title).toBe('Item B');
});

test('a half-typed time entry and an estimate are not carried to the next item', async ({ page, request, testUser, testProject }) => {
  const { a, b } = await setUpPair(request, testUser, testProject);
  await api.updateWorkItem(request, testUser.token, testProject.key, a, { estimated_seconds: 4 * HOUR });
  await api.updateWorkItem(request, testUser.token, testProject.key, b, { estimated_seconds: HOUR });
  await openAFromB(page, testProject.key, b);
  const estimate = page.getByRole('complementary', { name: 'Properties', exact: true }).getByRole('textbox', { name: 'Estimate', exact: true });
  await expect(estimate).toHaveValue('4h');
  await page.getByRole('button', { name: 'Time', exact: true }).click();
  const work = page.getByPlaceholder('What did you work on?').filter({ visible: true });
  await work.fill('Work on A');

  await page.goBack();
  await expect(heading(page, 'Item B')).toBeVisible();
  await expect(work).toHaveValue('');
  // Leaving the field saves what it holds.
  await expect(estimate).toHaveValue('1h');
});

test('a link on the page asks before it drops a changed title', async ({ page, request, testUser, testProject }) => {
  const { a } = await setUpPair(request, testUser, testProject);
  await page.goto(`/d/projects/${testProject.key}/items/${a}`);
  await expect(heading(page, 'Item A')).toBeVisible({ timeout: 15000 });
  await heading(page, 'Item A').click();
  await titleField(page).fill('Typed on A');

  const link = page.getByRole('link', { name: 'Item B', exact: true });
  const dialog = page.getByRole('dialog');
  await link.click();
  await expect(dialog.getByRole('heading', { name: 'Discard unsaved changes?', exact: true })).toBeVisible();
  await dialog.getByRole('button', { name: 'Keep editing', exact: true }).click();
  await expect(dialog).toHaveCount(0);
  await expect(titleField(page)).toHaveValue('Typed on A');

  await link.click();
  await dialog.getByRole('button', { name: 'Discard', exact: true }).click();
  await expect(heading(page, 'Item B')).toBeVisible();
  await page.goBack();
  await expect(heading(page, 'Item A')).toBeVisible();
});

test('a link on the page asks before it drops a half-typed time entry, sub-item, file note or inline comment', async ({ page, request, testUser, testProject }) => {
  const { a } = await setUpPair(request, testUser, testProject);
  const dialog = page.getByRole('dialog');
  const selectDescription = () =>
    page.getByTestId('description-body').evaluate((body) => {
      const text = document.createTreeWalker(body, NodeFilter.SHOW_TEXT).nextNode()!;
      window.getSelection()!.setBaseAndExtent(text, 0, text, text.textContent!.length);
    });
  const forms = [
    { open: () => page.getByRole('button', { name: 'Time', exact: true }).click(), field: page.getByPlaceholder('What did you work on?').filter({ visible: true }) },
    { open: () => page.getByRole('button', { name: 'Create', exact: true }).click(), field: page.getByPlaceholder('Sub-item title...') },
    { open: () => page.getByRole('button', { name: 'Attachments', exact: true }).click(), field: page.getByPlaceholder('Optional comment/description...') },
    {
      open: async () => {
        await selectDescription();
        await page.getByTestId('inline-comment-add-button').click();
      },
      field: page.getByTestId('inline-comment-composer').locator('textarea'),
    },
  ];
  for (const { open, field } of forms) {
    await page.goto(`/d/projects/${testProject.key}/items/${a}`);
    await expect(heading(page, 'Item A')).toBeVisible({ timeout: 15000 });
    await open();
    await field.fill('Half typed');
    // By keyboard: the inline comment's box lies over the link.
    const link = page.getByRole('link', { name: 'Item B', exact: true });
    await link.press('Enter');
    await expect(dialog.getByRole('heading', { name: 'Discard unsaved changes?', exact: true })).toBeVisible();
    await dialog.getByRole('button', { name: 'Keep editing', exact: true }).click();
    await expect(field).toHaveValue('Half typed');

    // Nothing typed, nothing to ask.
    await field.fill('');
    await link.press('Enter');
    await expect(heading(page, 'Item B')).toBeVisible();
    await expect(dialog).toHaveCount(0);
  }
});

test('Keep editing stays on the tab whose form was asked about, though a comment is half typed too', async ({ page, request, testUser, testProject }) => {
  const { a } = await setUpPair(request, testUser, testProject);
  await page.goto(`/d/projects/${testProject.key}/items/${a}`);
  await expect(heading(page, 'Item A')).toBeVisible({ timeout: 15000 });
  await commentBox(page).fill('A comment for A');
  await page.getByRole('button', { name: 'Time', exact: true }).click();
  const work = page.getByPlaceholder('What did you work on?').filter({ visible: true });
  await work.fill('Work on A');

  await page.getByRole('link', { name: 'Item B', exact: true }).click();
  const dialog = page.getByRole('dialog');
  await expect(dialog.getByRole('heading', { name: 'Discard unsaved changes?', exact: true })).toBeVisible();
  await dialog.getByRole('button', { name: 'Keep editing', exact: true }).click();
  await expect(dialog).toHaveCount(0);
  await expect(work).toHaveValue('Work on A');
  await page.getByRole('button', { name: 'Comments', exact: true }).click();
  await expect(commentBox(page)).toHaveValue('A comment for A');
});

test('a time entry or an inline comment that fails to save keeps its text and says why', async ({ page, request, testUser, testProject }) => {
  const { a } = await setUpPair(request, testUser, testProject);
  let refuse = true;
  await page.route((url) => /\/items\/\d+\/(time-entries|comments)(\/|$)/.test(url.pathname), (route) =>
    refuse && route.request().method() !== 'GET'
      ? route.fulfill({ status: 500, json: { error: { code: 'INTERNAL_ERROR', message: 'the disk is full' } } })
      : route.fallback());
  await page.goto(`/d/projects/${testProject.key}/items/${a}`);
  await expect(heading(page, 'Item A')).toBeVisible({ timeout: 15000 });
  const alert = page.getByRole('alert').filter({ visible: true });
  const save = page.getByRole('button', { name: 'Save', exact: true }).filter({ visible: true });

  await page.getByRole('button', { name: 'Time', exact: true }).click();
  const duration = page.getByPlaceholder('e.g. 30m, 2h').filter({ visible: true });
  const work = page.getByPlaceholder('What did you work on?').filter({ visible: true });
  const entry = page.getByText('Wrote the report', { exact: true });
  await duration.fill('30m');
  await work.fill('Wrote the report');
  await page.getByRole('button', { name: 'Log Time', exact: true }).filter({ visible: true }).click();
  await expect(alert).toHaveCount(1);
  await expect(duration).toHaveValue('30m');
  await expect(work).toHaveValue('Wrote the report');
  refuse = false;
  await page.getByRole('button', { name: 'Log Time', exact: true }).filter({ visible: true }).click();
  await expect(entry).toBeVisible();
  await expect(alert).toHaveCount(0);

  refuse = true;
  await entry.hover();
  // The first Edit is the description's.
  await page.getByRole('button', { name: 'Edit', exact: true }).filter({ visible: true }).last().click();
  await duration.last().fill('45m');
  await save.click();
  await expect(alert).toHaveCount(1);
  await expect(duration.last()).toHaveValue('45m');
  refuse = false;
  await save.click();
  await expect(duration).toHaveCount(1);
  await expect(page.getByText('45m', { exact: true }).first()).toBeVisible();
  await expect(alert).toHaveCount(0);

  refuse = true;
  await entry.hover();
  await page.getByRole('button', { name: 'Delete', exact: true }).filter({ visible: true }).click();
  const dialog = page.getByRole('dialog');
  await dialog.getByRole('button', { name: 'Delete', exact: true }).click();
  await expect(dialog.getByRole('alert')).toBeVisible();
  await dialog.getByRole('button', { name: 'Cancel', exact: true }).click();

  await page.getByTestId('description-body').evaluate((body) => {
    const text = document.createTreeWalker(body, NodeFilter.SHOW_TEXT).nextNode()!;
    window.getSelection()!.setBaseAndExtent(text, 0, text, text.textContent!.length);
  });
  await page.getByTestId('inline-comment-add-button').click();
  const composer = page.getByTestId('inline-comment-composer');
  await composer.locator('textarea').fill('About these words');
  await composer.getByRole('button', { name: 'Comment', exact: true }).click();
  await expect(composer.getByRole('alert')).toBeVisible();
  await expect(composer.locator('textarea')).toHaveValue('About these words');
  refuse = false;
  await composer.getByRole('button', { name: 'Comment', exact: true }).click();
  const thread = page.getByTestId('inline-comment-thread');
  await expect(thread).toContainText('About these words');

  refuse = true;
  await thread.locator('textarea').fill('A reply');
  await thread.getByRole('button', { name: 'Reply', exact: true }).click();
  await expect(thread.getByRole('alert')).toBeVisible();
  await expect(thread.locator('textarea')).toHaveValue('A reply');
});

test('a title, description or comment that fails to save keeps its text and says why, and then saves', async ({ page, request, testUser, testProject }) => {
  const item = await api.createWorkItem(request, testUser.token, testProject.key, { title: 'Old title', type: 'task', description: 'Old text.' });
  const path = `/api/v1/default/projects/${testProject.key}/items/${item.item_number}`;
  let refuse = true;
  await page.route((url) => url.pathname === path || url.pathname === `${path}/comments`, (route) =>
    refuse && route.request().method() !== 'GET'
      ? route.fulfill({ status: 500, json: { error: { code: 'INTERNAL_ERROR', message: 'the disk is full' } } })
      : route.fallback());
  await page.goto(`/d/projects/${testProject.key}/items/${item.item_number}`);
  await heading(page, 'Old title').click({ timeout: 15000 });
  const alert = page.getByRole('alert').filter({ visible: true });
  const save = page.getByRole('button', { name: 'Save', exact: true });

  await titleField(page).fill('New title');
  await titleField(page).press('Enter');
  await expect(alert).toHaveCount(1);
  await expect(titleField(page)).toHaveValue('New title');
  refuse = false;
  await save.click();
  await expect(heading(page, 'New title')).toBeVisible();
  await expect(alert).toHaveCount(0);

  refuse = true;
  await page.getByTestId('description-body').dblclick();
  const description = page.locator('textarea').first();
  await description.fill('New text.');
  await save.click();
  await expect(alert).toHaveCount(1);
  await expect(description).toHaveValue('New text.');
  // Cancel drops the text and the message with it.
  await page.getByRole('button', { name: 'Cancel', exact: true }).click();
  await expect(page.getByTestId('description-body')).toHaveText('Old text.');
  await expect(alert).toHaveCount(0);

  await commentBox(page).fill('A comment');
  await page.getByRole('button', { name: 'Add Comment', exact: true }).click();
  await expect(alert).toHaveCount(1);
  await expect(commentBox(page)).toHaveValue('A comment');
  refuse = false;
  await page.getByRole('button', { name: 'Add Comment', exact: true }).click();
  await expect(page.getByTestId('comment')).toContainText('A comment');
  await expect(commentBox(page)).toHaveValue('');
  await expect(alert).toHaveCount(0);
  const saved = await api.getWorkItem(request, testUser.token, testProject.key, item.item_number);
  expect([saved.title, saved.description]).toEqual(['New title', 'Old text.']);
});

test('a link clicked while a title saves asks, and goes on once the text is saved', async ({ page, request, testUser, testProject }) => {
  const { a } = await setUpPair(request, testUser, testProject);
  let answer: (ok: boolean) => void = () => {};
  await page.route(`**/api/v1/default/projects/${testProject.key}/items/${a}`, async (route) => {
    if (route.request().method() !== 'PATCH') return route.fallback();
    const ok = await new Promise<boolean>((resolve) => { answer = resolve; });
    return ok ? route.fallback() : route.fulfill({ status: 500, json: { error: { code: 'INTERNAL_ERROR', message: 'the disk is full' } } });
  });
  await page.goto(`/d/projects/${testProject.key}/items/${a}`);
  await heading(page, 'Item A').click({ timeout: 15000 });
  const link = page.getByRole('link', { name: 'Item B', exact: true });
  const question = page.getByRole('dialog').getByRole('heading', { name: 'Discard unsaved changes?', exact: true });
  const sent = () => page.waitForRequest((r) => r.method() === 'PATCH');

  // A save that fails under the question leaves the text and says why.
  await titleField(page).fill('Item A2');
  let saving = sent();
  await titleField(page).press('Enter');
  await saving;
  await link.click();
  await expect(question).toBeVisible();
  answer(false);
  await page.getByRole('dialog').getByRole('button', { name: 'Keep editing', exact: true }).click();
  await expect(page.getByRole('alert').filter({ visible: true })).toHaveCount(1);
  await expect(titleField(page)).toHaveValue('Item A2');

  // One that succeeds leaves nothing to ask, and the next item shows no tick for it.
  saving = sent();
  await titleField(page).press('Enter');
  await saving;
  await link.click();
  await expect(question).toBeVisible();
  answer(true);
  await expect(heading(page, 'Item B')).toBeVisible();
  await expect(question).toHaveCount(0);
  await expect.poll(async () => (await api.getWorkItem(request, testUser.token, testProject.key, a)).title).toBe('Item A2');
});

test("a field that was opened and not typed in neither asks nor saves over somebody else's change", async ({ page, request, testUser, testProject }) => {
  const { a } = await setUpPair(request, testUser, testProject);
  await page.goto(`/d/projects/${testProject.key}/items/${a}`);
  await expect(heading(page, 'Item A')).toBeVisible({ timeout: 15000 });
  await page.getByTestId('description-body').dblclick();
  const description = page.locator('textarea').first();
  await expect(description).toHaveValue('About A.');
  await api.updateWorkItem(request, testUser.token, testProject.key, a, { description: 'Changed by somebody else.' });

  await description.press('Control+Enter');
  await expect(description).not.toHaveValue('About A.');
  expect((await api.getWorkItem(request, testUser.token, testProject.key, a)).description).toBe('Changed by somebody else.');

  // Opened again and left alone, it is closed on the way back.
  await page.reload();
  await expect(page.getByTestId('description-body')).toHaveText('Changed by somebody else.', { timeout: 15000 });
  await page.getByTestId('description-body').dblclick();
  await expect(description).toHaveValue('Changed by somebody else.');
  await page.getByRole('link', { name: 'Item B', exact: true }).click();
  await expect(heading(page, 'Item B')).toBeVisible();
  await page.goBack();
  await expect(page.getByTestId('description-body')).toHaveText('Changed by somebody else.');
});

test('an Enter or Escape that belongs to an input method neither saves nor closes a title', async ({ page, request, testUser, testProject }) => {
  const { a } = await setUpPair(request, testUser, testProject);
  await page.goto(`/d/projects/${testProject.key}/items/${a}`);
  await heading(page, 'Item A').click({ timeout: 15000 });
  await titleField(page).fill('Half');
  let patches = 0;
  page.on('request', (r) => { if (r.method() === 'PATCH') patches++; });
  for (const key of ['Enter', 'Escape']) {
    await titleField(page).evaluate((el, k) => el.dispatchEvent(new KeyboardEvent('keydown', { key: k, bubbles: true, cancelable: true, isComposing: true })), key);
    await expect(titleField(page)).toHaveValue('Half');
  }
  await titleField(page).press('Enter');
  await expect(heading(page, 'Half')).toBeVisible();
  expect(patches).toBe(1);
});

test('a description waits for its pasted picture before it can be saved', async ({ page, request, testUser, testProject }) => {
  const { a } = await setUpPair(request, testUser, testProject);
  let finish: () => void = () => {};
  const held = new Promise<void>((resolve) => { finish = resolve; });
  await page.route(`**/items/${a}/attachments`, async (route) => {
    if (route.request().method() === 'POST') await held;
    return route.fallback();
  });
  await page.goto(`/d/projects/${testProject.key}/items/${a}`);
  await expect(heading(page, 'Item A')).toBeVisible({ timeout: 15000 });
  await page.getByTestId('description-body').dblclick();
  const description = page.locator('textarea').first();
  await description.evaluate((el) => {
    const data = new DataTransfer();
    data.items.add(new File(['x'], 'shot.png', { type: 'image/png' }));
    el.dispatchEvent(new ClipboardEvent('paste', { clipboardData: data, bubbles: true, cancelable: true }));
  });
  await expect(description).toHaveValue(/Uploading shot\.png/);
  const save = page.getByRole('button', { name: 'Save', exact: true });
  await expect(save).toBeDisabled();
  await description.press('Control+Enter');
  finish();
  await expect(description).toHaveValue(/!\[shot\.png\]\(/);
  await save.click();
  await expect(description).not.toHaveValue(/shot/);
  expect((await api.getWorkItem(request, testUser.token, testProject.key, a)).description).toMatch(/^About A\.!\[shot\.png\]\(\/api\//);
});

test('a look at another tab keeps a half-made comment edit and time entry, and a reopened edit starts without the last error', async ({ page, request, testUser, testProject }) => {
  const { a } = await setUpPair(request, testUser, testProject);
  await api.addComment(request, testUser.token, testProject.key, a, 'First words');
  await page.goto(`/d/projects/${testProject.key}/items/${a}`);
  await expect(heading(page, 'Item A')).toBeVisible({ timeout: 15000 });
  const tab = (name: string) => page.getByRole('button', { name, exact: true });
  const comment = page.getByTestId('comment');
  const edit = comment.locator('textarea');

  await comment.getByText('First words').dblclick();
  await edit.fill('Second words');
  await tab('Time').click();
  await expect(comment).toBeHidden();
  const work = page.getByPlaceholder('What did you work on?').filter({ visible: true });
  await work.fill('Half an hour');
  await tab('Comments').click();
  await expect(edit).toHaveValue('Second words');
  await expect(work).toHaveCount(0);
  await tab('Time').click();
  await expect(work).toHaveValue('Half an hour');
  await work.fill('');
  await tab('Comments').click();

  let refuse = true;
  await page.route(`**/items/${a}/comments/**`, (route) =>
    refuse ? route.fulfill({ status: 500, json: { error: { code: 'INTERNAL_ERROR', message: 'the disk is full' } } }) : route.fallback());
  await comment.getByRole('button', { name: 'Save', exact: true }).click();
  await expect(comment.getByRole('alert')).toBeVisible();
  await comment.getByRole('button', { name: 'Cancel', exact: true }).click();
  await comment.getByText('First words').dblclick();
  await expect(edit).toHaveValue('First words');
  await expect(comment.getByRole('alert')).toHaveCount(0);
  refuse = false;
  await edit.fill('Third words');
  await comment.getByRole('button', { name: 'Save', exact: true }).click();
  await expect(edit).toHaveCount(0);
  await expect(comment).toContainText('Third words');
});

test("an attachment's description, deletion or download that failed says so", async ({ page, request, testUser, testProject }) => {
  const item = await api.createWorkItem(request, testUser.token, testProject.key, { title: 'With a file', type: 'task' });
  await api.uploadAttachment(request, testUser.token, testProject.key, item.item_number, 'server.log', Buffer.from('a line'), 'text/plain', 'Before');
  await page.goto(`/d/projects/${testProject.key}/items/${item.item_number}?tab=attachments`);
  await expect(heading(page, 'With a file')).toBeVisible({ timeout: 15000 });
  await expect(page.getByRole('button', { name: 'server.log', exact: true })).toBeVisible();
  let refuse = true;
  await page.route((url) => url.pathname.includes(`/items/${item.item_number}/attachments/`), (route) =>
    refuse ? route.fulfill({ status: 500, json: { error: { code: 'INTERNAL_ERROR', message: 'the disk is full' } } }) : route.fallback());
  const alert = page.getByRole('alert').filter({ visible: true });

  await page.getByRole('button', { name: 'Download', exact: true }).click();
  await expect(alert).toHaveText('Could not download server.log.');
  refuse = false;
  const file = page.waitForEvent('download');
  await page.getByRole('button', { name: 'Download', exact: true }).click();
  expect((await file).suggestedFilename()).toBe('server.log');
  await expect(alert).toHaveCount(0);

  refuse = true;
  await page.getByRole('button', { name: 'Edit description', exact: true }).click();
  const field = page.getByRole('textbox', { name: 'Edit description', exact: true });
  await field.fill('After');
  await field.press('Enter');
  await expect(alert).toHaveCount(1);
  await expect(field).toHaveValue('After');
  refuse = false;
  await page.getByRole('button', { name: 'Save', exact: true }).click();
  await expect(field).toHaveCount(0);
  await expect(page.getByText('After', { exact: true })).toBeVisible();
  await expect(alert).toHaveCount(0);

  refuse = true;
  await page.getByRole('button', { name: 'Delete', exact: true }).filter({ visible: true }).last().click();
  const dialog = page.getByRole('dialog');
  await expect(dialog.getByRole('heading', { name: 'Delete Attachment', exact: true })).toBeVisible();
  await dialog.getByRole('button', { name: 'Delete', exact: true }).click();
  await expect(dialog.getByRole('alert')).toBeVisible();
  refuse = false;
  await dialog.getByRole('button', { name: 'Delete', exact: true }).click();
  await expect(dialog).toHaveCount(0);
  await expect(page.getByRole('button', { name: 'server.log', exact: true })).toHaveCount(0);
});

test("a file's failed download and unsaved note belong to that file alone", async ({ page, request, testUser, testProject }) => {
  const { a } = await setUpPair(request, testUser, testProject);
  // Newest first on the page: the older of the two files is the lower one.
  const files: string[] = [];
  for (const note of ['Older', 'Newer']) {
    files.push((await api.uploadAttachment(request, testUser.token, testProject.key, a, 'notes.txt', Buffer.from(note), 'text/plain', note)).id);
  }
  const path = (id: string) => `/items/${a}/attachments/${id}`;
  let hold: Promise<void> | undefined;
  await page.route((url) => files.some((id) => url.pathname.endsWith(path(id))), async (route) => {
    const failing = route.request().url().includes(files[0]) && route.request().method() === 'GET';
    if (failing) return route.fulfill({ status: 500, json: { error: { code: 'INTERNAL_ERROR', message: 'the disk is full' } } });
    if (route.request().method() === 'PATCH') await hold;
    return route.fallback();
  });
  await page.goto(`/d/projects/${testProject.key}/items/${a}?tab=attachments`);
  await expect(heading(page, 'Item A')).toBeVisible({ timeout: 15000 });
  const alert = page.getByRole('alert').filter({ visible: true });
  const download = page.getByRole('button', { name: 'Download', exact: true });

  // The message stands with the file, below its own button's row and not above the whole list.
  await download.nth(1).click();
  await expect(alert).toHaveText('Could not download notes.txt.');
  const top = async (l: ReturnType<typeof page.getByRole>) => (await l.boundingBox())!.y;
  expect(await top(alert)).toBeGreaterThan(await top(download.nth(1)));

  // The preview of the other file, which has the same name, doesn't repeat it.
  const preview = page.getByRole('dialog', { name: 'notes.txt', exact: true });
  await page.getByRole('button', { name: 'notes.txt', exact: true }).nth(1).click();
  await preview.getByRole('button', { name: 'Download', exact: true }).click();
  await expect(preview.getByRole('alert')).toHaveText('Could not download notes.txt.');
  await preview.getByRole('button', { name: 'Close', exact: true }).click();
  await page.getByRole('button', { name: 'notes.txt', exact: true }).first().click();
  await expect(preview.getByText('Newer', { exact: true })).toBeVisible();
  await expect(preview.getByRole('alert')).toHaveCount(0);
  await preview.getByRole('button', { name: 'Close', exact: true }).click();

  // While a note saves, its field takes no more text and no other note opens.
  let finish: () => void = () => {};
  hold = new Promise<void>((resolve) => { finish = resolve; });
  const editNote = page.getByRole('button', { name: 'Edit description', exact: true });
  const field = page.getByRole('textbox', { name: 'Edit description', exact: true });
  await editNote.first().click();
  await field.fill('Newest');
  await field.press('Enter');
  await expect(field).not.toBeEditable();
  await expect(editNote.last()).toBeDisabled();
  finish();
  await expect(field).toHaveCount(0);
  await expect(page.getByText('Newest', { exact: true })).toBeVisible();

  // A file deleted under its open note leaves nothing to ask about.
  await editNote.first().click();
  await field.fill('Never saved');
  await page.getByRole('button', { name: 'Delete', exact: true }).filter({ visible: true }).first().click();
  await page.getByRole('dialog').getByRole('button', { name: 'Delete', exact: true }).click();
  await expect(page.getByRole('dialog')).toHaveCount(0);
  await expect(field).toHaveCount(0);
  await page.getByRole('link', { name: 'Item B', exact: true }).click();
  await expect(heading(page, 'Item B')).toBeVisible();
});

test('a search result on the item already open keeps a half-typed comment and asks nothing', async ({ page, request, testUser, testProject }) => {
  const word = `Medlar${Date.now()}`;
  const item = await api.createWorkItem(request, testUser.token, testProject.key, { title: word, type: 'task' });
  await page.goto(`/d/projects/${testProject.key}/items/${item.item_number}`);
  await expect(heading(page, word)).toBeVisible({ timeout: 15000 });
  await commentBox(page).fill('Half an answer');
  await page.getByRole('button', { name: 'Search', exact: true }).filter({ visible: true }).click();
  const palette = page.getByRole('dialog', { name: 'Search', exact: true });
  await palette.getByRole('textbox').fill(word);
  await palette.getByText(word).first().click();
  await expect(palette).toHaveCount(0);
  await expect(heading(page, word)).toBeVisible();
  await expect(page.getByRole('dialog')).toHaveCount(0);
  await expect(commentBox(page)).toHaveValue('Half an answer');
});

test('a search result asks before it drops a changed title', async ({ page, request, testUser, testProject }) => {
  const word = `Quince${Date.now()}`;
  await api.createWorkItem(request, testUser.token, testProject.key, { title: word, type: 'task' });
  const { a } = await setUpPair(request, testUser, testProject);
  await page.goto(`/d/projects/${testProject.key}/items/${a}`);
  await heading(page, 'Item A').click({ timeout: 15000 });
  await titleField(page).fill('Typed on A');

  await page.getByRole('button', { name: 'Search', exact: true }).filter({ visible: true }).click();
  const palette = page.getByRole('dialog', { name: 'Search', exact: true });
  await palette.getByRole('textbox').fill(word);
  await palette.getByText(word).first().click();
  const ask = page.getByRole('dialog').filter({ has: page.getByRole('heading', { name: 'Discard unsaved changes?', exact: true }) });
  await expect(ask).toBeVisible();
  await ask.getByRole('button', { name: 'Keep editing', exact: true }).click();
  await expect(titleField(page)).toHaveValue('Typed on A');
  expect(page.url()).toContain(`/items/${a}`);
});

test("the browser tab names an item that doesn't load by its ID, not by the last item's title", async ({ page, request, testUser, testProject }) => {
  const { a, b } = await setUpPair(request, testUser, testProject);
  await page.route(`**/api/v1/default/projects/${testProject.key}/items/${a}`, (route) =>
    route.fulfill({ status: 404, json: { error: { code: 'NOT_FOUND', message: 'resource not found' } } }));
  await page.goto(`/d/projects/${testProject.key}/items/${b}`);
  await expect(page).toHaveTitle(new RegExp(`^${testProject.key}-${b} Item B - `), { timeout: 15000 });
  await page.getByRole('navigation', { name: 'Parent', exact: true }).getByRole('link').click();
  await expect(page.getByText('Work item not found.', { exact: true })).toBeVisible({ timeout: 10000 });
  await expect(page).toHaveTitle(new RegExp(`^${testProject.key}-${a} - `));
});
