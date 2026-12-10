import { test, expect, getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';
import { createLoggedInUser } from '../../lib/loom';
import { randomUUID } from 'crypto';

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';

type Page = import('@playwright/test').Page;

function sidebar(page: Page) {
  return page.getByRole('complementary', { name: 'Properties', exact: true });
}

/**
 * The picker's inline create form: the innermost box holding a Name field and a Cancel button. The
 * picker's popover is portalled to the body, outside the sidebar and any dialog; ancestors come first in
 * document order, so the last match is the form itself.
 */
function labelForm(page: Page) {
  return page
    .locator('div')
    .filter({ has: page.getByRole('textbox', { name: 'Name', exact: true }) })
    .filter({ has: page.getByRole('button', { name: 'Cancel', exact: true }) })
    .last();
}

async function openItem(page: Page, projectKey: string, itemNumber: number) {
  await page.goto(`/d/projects/${projectKey}/items/${itemNumber}`);
  await expect(sidebar(page).getByRole('button', { name: 'Labels', exact: true })).toBeVisible({ timeout: 15000 });
}

test.describe('Item labels', () => {
  test('pick with the keyboard, see the chip and the timeline, then toggle it off', async ({ page, request, testUser, testProject }) => {
    await api.createProjectLabel(request, testUser.token, testProject.key, { name: 'bug', color: '#dc2626' });
    await api.createProjectLabel(request, testUser.token, testProject.key, { name: 'blocked', color: '#d97706' });
    const item = await api.createWorkItem(request, testUser.token, testProject.key, { title: 'Label me', type: 'task' });

    await openItem(page, testProject.key, item.item_number);
    const trigger = sidebar(page).getByRole('button', { name: 'Labels', exact: true });
    await expect(trigger).toContainText('No labels');

    await trigger.click();
    const search = page.getByRole('textbox', { name: 'Filter labels…', exact: true });
    await expect(search).toBeFocused();
    await search.fill('bl');
    // Native <option>s elsewhere on the page also have the role, so count the listbox's own.
    await expect(page.getByRole('listbox').getByRole('option')).toHaveCount(1);
    await page.keyboard.press('ArrowDown');
    // The change request is armed before the Enter that sends it.
    const added = page.waitForResponse((r) => r.url().includes(`/items/${item.item_number}/labels`) && r.request().method() === 'POST');
    await page.keyboard.press('Enter');
    expect((await added).ok()).toBe(true);
    await expect(page.getByRole('option', { name: 'blocked', exact: true })).toHaveAttribute('data-mark', 'checked');

    // Escape closes only the popover: the page stays on the item.
    await page.keyboard.press('Escape');
    await expect(page.getByRole('listbox')).toHaveCount(0);
    await expect(page).toHaveURL(new RegExp(`/items/${item.item_number}`));
    await expect(trigger).toContainText('blocked');
    await expect(trigger).not.toContainText('bug');

    await page.getByRole('button', { name: 'Activity', exact: true }).click();
    const addedEntry = page.getByText('added label', { exact: true }).locator('..');
    await expect(addedEntry).toBeVisible({ timeout: 10000 });
    await expect(addedEntry).toContainText('blocked');

    // Toggle it off: the option unticks, the chip goes, and the log says so.
    await trigger.click();
    const removed = page.waitForResponse((r) => r.url().includes(`/items/${item.item_number}/labels`) && r.request().method() === 'POST');
    await page.getByRole('option', { name: 'blocked', exact: true }).click();
    expect((await removed).ok()).toBe(true);
    await expect(page.getByRole('option', { name: 'blocked', exact: true })).toHaveAttribute('data-mark', 'none');
    await page.keyboard.press('Escape');
    await expect(trigger).toContainText('No labels');
    const removedEntry = page.getByText('removed label', { exact: true }).locator('..');
    await expect(removedEntry).toBeVisible({ timeout: 10000 });
    await expect(removedEntry).toContainText('blocked');
  });

  test('the sidebar picker opens in view, though the field sits low in a scrolling sidebar', async ({ page, request, testUser, testProject }) => {
    for (const [name, color] of [['alpha', '#16a34a'], ['beta', '#9333ea'], ['gamma', '#db2777'], ['delta', '#d97706'], ['epsilon', '#2563eb']]) {
      await api.createProjectLabel(request, testUser.token, testProject.key, { name, color });
    }
    const item = await api.createWorkItem(request, testUser.token, testProject.key, { title: 'Low field', type: 'task' });
    await openItem(page, testProject.key, item.item_number);

    await sidebar(page).getByRole('button', { name: 'Labels', exact: true }).click();
    const list = page.getByRole('listbox');
    await expect(list.getByRole('option')).toHaveCount(5);
    // The field sits low in the sidebar's scroller, and the popover is wider than the sidebar: it opens
    // whole, in view (above the field when below has no room), not clipped by the scroller.
    await expect(page.getByRole('textbox', { name: 'Filter labels…', exact: true })).toBeInViewport({ ratio: 1 });
    await expect(list.getByRole('option').last()).toBeInViewport({ ratio: 1 });
  });

  test('an owner creates a label from the picker; a member is not offered the create row', async ({ page, request, browser, testUser, testProject }) => {
    const item = await api.createWorkItem(request, testUser.token, testProject.key, { title: 'Needs a new label', type: 'task' });
    await openItem(page, testProject.key, item.item_number);
    const trigger = sidebar(page).getByRole('button', { name: 'Labels', exact: true });

    await trigger.click();
    await page.getByRole('textbox', { name: 'Filter labels…', exact: true }).fill('perf');
    await page.getByRole('button', { name: 'Create label “perf”' }).click();
    // The form replaces the list; the name is prefilled, and the colour has its default.
    await expect(labelForm(page).getByRole('textbox', { name: 'Name', exact: true })).toHaveValue('perf');
    await labelForm(page).getByRole('button', { name: 'Create', exact: true }).click();
    await expect(trigger).toContainText('perf', { timeout: 10000 });

    // The label is a project label, so it is in Project settings → Labels.
    await page.goto(`/d/projects/${testProject.key}/settings?tab=labels`);
    await expect(page.getByRole('listitem').filter({ hasText: 'perf' })).toBeVisible({ timeout: 10000 });

    // A member can pick labels but not make them.
    const uid = randomUUID().slice(0, 8);
    const member = await createLoggedInUser(request, getAdminToken(), `label-member-${uid}@e2e.local`, `Label Member ${uid}`);
    try {
      await api.addMember(request, testUser.token, testProject.key, member.id, 'member');
      const context = await browser.newContext({
        storageState: { cookies: [], origins: [{ origin: BASE_URL, localStorage: [{ name: 'weaver_token', value: member.token }] }] },
      });
      try {
        const memberPage = await context.newPage();
        await memberPage.goto(`/d/projects/${testProject.key}/items/${item.item_number}`);
        const memberTrigger = sidebar(memberPage).getByRole('button', { name: 'Labels', exact: true });
        await expect(memberTrigger).toContainText('perf', { timeout: 15000 });
        await memberTrigger.click();
        const search = memberPage.getByRole('textbox', { name: 'Filter labels…', exact: true });
        // The labels have loaded once the option is there, so the create row's absence means something.
        await expect(memberPage.getByRole('option', { name: 'perf', exact: true })).toBeVisible();
        await search.fill('brand-new');
        await expect(memberPage.getByRole('listbox').getByRole('option')).toHaveCount(0);
        await expect(memberPage.getByText('No labels match')).toBeVisible();
        await expect(memberPage.getByRole('button', { name: /^Create label/ })).toHaveCount(0);
      } finally {
        await context.close();
      }
    } finally {
      await api.deactivateUser(request, getAdminToken(), member.id).catch(() => {});
    }
  });

  test('a repository label is offered only while the item links the repository', async ({ page, request, testUser, testProject }) => {
    const adminToken = getAdminToken();
    const suffix = randomUUID().slice(0, 8);
    const repo = await api.createNamespaceRepository(request, adminToken, 'default', {
      url: `https://git.example.test/e2e/labels-${suffix}`,
      name: `label-repo-${suffix}`,
    });
    try {
      await api.createRepositoryLabel(request, adminToken, 'default', repo.id, { name: 'api', color: '#2563eb' });
      await api.assignProjectRepository(request, testUser.token, testProject.key, repo.id);
      await api.createProjectLabel(request, testUser.token, testProject.key, { name: 'perf', color: '#0d9488' });
      const item = await api.createWorkItem(request, testUser.token, testProject.key, { title: 'Touches the repo', type: 'task' });

      // The labels that reach the project, which include the repository's: armed before the page asks.
      const reach = page.waitForResponse(
        (r) => r.url().includes(`/projects/${testProject.key}/labels`) && r.request().method() === 'GET',
      );
      await openItem(page, testProject.key, item.item_number);
      const trigger = sidebar(page).getByRole('button', { name: 'Labels', exact: true });
      const group = page.getByText(`Repository · ${repo.name}`, { exact: true });

      // Unlinked: the repository's label is not offered, once the list has the project's labels.
      expect((await reach).ok()).toBe(true);
      await trigger.click();
      await expect(page.getByRole('listbox').getByRole('option', { name: 'perf', exact: true })).toBeVisible();
      await expect(group).toHaveCount(0);
      await page.keyboard.press('Escape');

      // Link the repository in the sidebar: its group appears.
      await sidebar(page).getByRole('button', { name: 'Select repositories' }).click();
      // The checkbox is controlled by the item's links, so it ticks only once the link has been saved.
      await page.getByRole('checkbox', { name: repo.name }).click();
      await expect.poll(async () => (await api.listWorkItemRepositories(request, testUser.token, testProject.key, item.item_number)).length).toBe(1);
      await page.keyboard.press('Escape');
      await sidebar(page).getByRole('button', { name: 'Labels', exact: true }).click();
      await expect(group).toBeVisible();
      const added = page.waitForResponse((r) => r.url().includes(`/items/${item.item_number}/labels`) && r.request().method() === 'POST');
      await page.getByRole('option', { name: 'api', exact: true }).click();
      expect((await added).ok()).toBe(true);
      await page.keyboard.press('Escape');
      await expect(trigger).toContainText(`${repo.name} · api`);

      // Unlink it: the label goes with the link, and the log says so.
      await sidebar(page).getByRole('button', { name: repo.name }).click();
      await page.getByRole('checkbox', { name: repo.name }).click();
      await expect(trigger).toContainText('No labels', { timeout: 10000 });
      await page.getByRole('button', { name: 'Activity', exact: true }).click();
      await expect(page.getByText('removed label', { exact: true })).toBeVisible({ timeout: 10000 });
    } finally {
      await api.deleteNamespaceRepository(request, adminToken, 'default', repo.id);
    }
  });

  test('the create modal picks an existing label, makes a new one, and saves both with the item', async ({ page, request, testUser, testProject }) => {
    await api.createProjectLabel(request, testUser.token, testProject.key, { name: 'bug', color: '#dc2626' });

    await page.goto(`/d/projects/${testProject.key}/items`);
    await page.getByRole('button', { name: 'New Item', exact: true }).click();
    // .first(): the discard prompt can render a second dialog on top (create-modal.spec.ts).
    const dialog = page.getByRole('dialog').first();
    const titleBox = dialog.getByRole('textbox', { name: 'Title', exact: true });
    await titleBox.fill('Born labelled');
    await dialog.getByRole('combobox', { name: 'Type', exact: true }).selectOption('task');
    const trigger = dialog.getByRole('button', { name: 'Labels', exact: true });
    await expect(trigger).toContainText('No labels');

    await trigger.click();
    await page.getByRole('listbox').getByRole('option', { name: 'bug', exact: true }).click();
    await page.getByRole('textbox', { name: 'Filter labels…', exact: true }).fill('perf');
    await page.getByRole('button', { name: 'Create label “perf”' }).click();
    // The inline label form's Create, not the modal's.
    await labelForm(page).getByRole('button', { name: 'Create', exact: true }).click();
    await expect(trigger).toContainText('perf', { timeout: 10000 });
    await expect(trigger).toContainText('bug');

    // Escape closes the popover only; the modal and its title stay.
    await page.keyboard.press('Escape');
    await expect(dialog).toBeVisible();
    await expect(titleBox).toHaveValue('Born labelled');

    await page.keyboard.press('ControlOrMeta+Enter');
    await expect(dialog).not.toBeVisible({ timeout: 10000 });
    const row = page.getByRole('table').getByRole('row').filter({ hasText: 'Born labelled' });
    await expect(row).toContainText('bug', { timeout: 10000 });
    await expect(row).toContainText('perf');
  });

  /** Three labelled items in a project: the row under test carries alpha, beta and gamma; the other none. */
  async function seedListRows(request: import('@playwright/test').APIRequestContext, token: string, key: string) {
    for (const [name, color] of [['alpha', '#16a34a'], ['beta', '#9333ea'], ['gamma', '#db2777']]) {
      await api.createProjectLabel(request, token, key, { name, color });
    }
    const labelled = await api.createWorkItem(request, token, key, { title: 'Has three labels', type: 'task' });
    await api.createWorkItem(request, token, key, { title: 'Has none', type: 'task' });
    const change = await api.changeItemLabels(request, token, key, labelled.item_number, { add: ['alpha', 'beta', 'gamma'] });
    expect(change.status).toBe(200);
  }

  const width = (loc: import('@playwright/test').Locator) => loc.evaluate((el) => el.getBoundingClientRect().width);

  test('in a narrow Title cell the chips collapse to colour dots and the title keeps its width', async ({ page, request, testUser, testProject }) => {
    await seedListRows(request, testUser.token, testProject.key);
    await page.setViewportSize({ width: 1280, height: 900 });
    await page.goto(`/d/projects/${testProject.key}/items`);
    const table = page.getByRole('table');
    const row = table.getByRole('row').filter({ hasText: 'Has three labels' });
    await expect(row).toBeVisible({ timeout: 10000 });
    await expect(row).toContainText('+1');
    await expect(row).not.toContainText('gamma');
    await expect(table.getByRole('row').filter({ hasText: 'Has none' })).not.toContainText('alpha');

    // The title's visible box (the link's parent truncates, so the link itself would report its full text).
    const link = row.getByRole('link', { name: 'Has three labels', exact: true });
    expect(await width(link.locator('xpath=..'))).toBeGreaterThanOrEqual(100);

    // Each visible label is a dot about 10px wide, and its name is still in the page and on its tooltip.
    for (const name of ['alpha', 'beta']) {
      const chip = row.getByText(name, { exact: true }).locator('xpath=..');
      expect(await width(chip), `chip ${name}`).toBeGreaterThanOrEqual(8);
      expect(await width(chip), `chip ${name}`).toBeLessThanOrEqual(12);
    }
    await row.getByText('beta', { exact: true }).locator('xpath=../..').hover();
    await expect(page.getByRole('tooltip')).toHaveText('beta');

    // The +1 sits wholly inside the Title cell.
    const cell = link.locator('xpath=ancestor::td');
    const more = row.getByText('+1', { exact: true });
    const [cellBox, moreBox] = [await cell.boundingBox(), await more.boundingBox()];
    expect(moreBox!.x + moreBox!.width).toBeLessThanOrEqual(cellBox!.x + cellBox!.width);

    // A labelled row is no taller than a row with none.
    const rowHeight = (await row.boundingBox())!.height;
    expect((await table.getByRole('row').filter({ hasText: 'Has none' }).boundingBox())!.height).toBeCloseTo(rowHeight, 0);
  });

  test('in a wide Title cell the chips are tinted pills with their text', async ({ page, request, testUser, testProject }) => {
    await seedListRows(request, testUser.token, testProject.key);
    await page.setViewportSize({ width: 1600, height: 900 });
    await page.goto(`/d/projects/${testProject.key}/items`);
    const row = page.getByRole('table').getByRole('row').filter({ hasText: 'Has three labels' });
    await expect(row).toBeVisible({ timeout: 10000 });
    await expect(row).toContainText('+1');
    for (const name of ['alpha', 'beta']) {
      const text = row.getByText(name, { exact: true });
      expect(await width(text), `text ${name}`).toBeGreaterThan(10);
      expect(await width(text.locator('xpath=..')), `chip ${name}`).toBeGreaterThanOrEqual(40);
    }
  });
});
