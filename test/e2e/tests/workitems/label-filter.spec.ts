import { test, expect } from '../../lib/fixtures';
import * as api from '../../lib/api';

type Page = import('@playwright/test').Page;

/** The filter bar's Labels button; its accessible name gains the active count. */
function labelsButton(page: Page) {
  return page.getByRole('button', { name: /^Labels/ });
}

function option(page: Page, name: string) {
  return page.getByRole('option').filter({ hasText: name });
}

test.describe('Label filter', () => {
  test('include, any, exclude, board, reload; a deleted label drops out of the saved filter but not out of a URL', async ({ page, request, testUser, testProject }) => {
    const { token } = testUser;
    const key = testProject.key;
    await api.createProjectLabel(request, token, key, { name: 'bug', color: '#dc2626' });
    const ui = await api.createProjectLabel(request, token, key, { name: 'ui', color: '#2563eb' });
    await api.createProjectLabel(request, token, key, { name: 'wontfix', color: '#64748b' });
    const a = await api.createWorkItem(request, token, key, { title: 'Item A', type: 'task' });
    const b = await api.createWorkItem(request, token, key, { title: 'Item B', type: 'task' });
    const c = await api.createWorkItem(request, token, key, { title: 'Item C', type: 'task' });
    expect((await api.changeItemLabels(request, token, key, a.item_number, { add: ['bug', 'ui'] })).status).toBe(200);
    expect((await api.changeItemLabels(request, token, key, b.item_number, { add: ['bug'] })).status).toBe(200);
    expect((await api.changeItemLabels(request, token, key, c.item_number, { add: ['wontfix'] })).status).toBe(200);

    await page.goto(`/d/projects/${key}/items`);
    const table = page.getByRole('table');
    const title = (name: string) => table.getByText(name, { exact: true });
    await expect(title('Item A')).toBeVisible({ timeout: 10000 });
    await expect(title('Item B')).toBeVisible();
    await expect(title('Item C')).toBeVisible();

    // Include bug: A and B.
    await labelsButton(page).click();
    await option(page, 'bug').click();
    await expect(title('Item C')).not.toBeVisible({ timeout: 10000 });
    await expect(title('Item A')).toBeVisible();
    await expect(title('Item B')).toBeVisible();

    // And ui: all of them must match, so A only.
    await option(page, 'ui').click();
    await expect(title('Item B')).not.toBeVisible({ timeout: 10000 });
    await expect(title('Item A')).toBeVisible();

    // Any of them: A and B again.
    await page.getByRole('radio', { name: 'any', exact: true }).click();
    await expect(title('Item B')).toBeVisible({ timeout: 10000 });
    await expect(title('Item A')).toBeVisible();
    await expect(title('Item C')).not.toBeVisible();

    // Two clicks on wontfix: include, then exclude. C was never in the result, and A and B stay.
    await option(page, 'wontfix').click();
    await expect(title('Item C')).toBeVisible({ timeout: 10000 });
    await option(page, 'wontfix').click();
    await expect(title('Item C')).not.toBeVisible({ timeout: 10000 });
    await expect(option(page, 'wontfix')).toHaveAttribute('data-mark', 'excluded');
    await expect(title('Item A')).toBeVisible();
    await expect(title('Item B')).toBeVisible();
    await page.keyboard.press('Escape');

    const summary = page.getByTestId('label-filter-summary');
    await expect(summary).toHaveText(/bug\s*OR\s*ui\s*NOT\s*wontfix/);

    // The board shows the same items. Its switch saves the view state, which is armed before the click.
    const saved = page.waitForResponse((r) => r.url().includes('/user-settings/') && r.request().method() === 'PUT');
    await page.getByRole('button', { name: 'Board', exact: true }).click();
    await expect(page).toHaveURL(/view=board/, { timeout: 10000 });
    await saved;
    await expect(page.getByText('Item A', { exact: true })).toBeVisible({ timeout: 10000 });
    await expect(page.getByText('Item B', { exact: true })).toBeVisible();
    await expect(page.getByText('Item C', { exact: true })).toHaveCount(0);

    // Back to the list, so the saved view is a list that carries the filter.
    const savedList = page.waitForResponse((r) => r.url().includes('/user-settings/') && r.request().method() === 'PUT');
    await page.getByRole('button', { name: 'List', exact: true }).click();
    await expect(page).not.toHaveURL(/view=board/, { timeout: 10000 });
    await savedList;

    // Reload: the filter is restored from the URL.
    await page.reload();
    await expect(summary).toHaveText(/bug\s*OR\s*ui\s*NOT\s*wontfix/, { timeout: 10000 });
    await expect(title('Item A')).toBeVisible({ timeout: 10000 });
    await expect(title('Item B')).toBeVisible();
    await expect(title('Item C')).not.toBeVisible();

    // Delete ui. A clean URL restores the saved view, which is pruned of the label that is gone.
    await api.deleteLabel(request, token, ui.id);
    const filtered = page.waitForResponse((r) => r.url().includes('/items') && r.url().includes('labels_none'));
    await page.goto(`/d/projects/${key}/items`);
    await filtered;
    await expect(summary).toBeVisible({ timeout: 10000 });
    await expect(summary).toContainText('bug');
    await expect(summary).toContainText('NOT');
    await expect(summary).toContainText('wontfix');
    await expect(summary).not.toContainText('ui');
    await expect(summary).not.toContainText('Unknown label');
    await expect(title('Item A')).toBeVisible();
    await expect(title('Item B')).toBeVisible();
    await expect(title('Item C')).not.toBeVisible();

    // A URL is not pruned: the deleted id stays as an unknown label, which can be removed or cleared.
    const urlFiltered = page.waitForResponse((r) => r.url().includes('/items') && r.url().includes(`labels_all=${ui.id}`));
    await page.goto(`/d/projects/${key}/items?labels_all=${ui.id}`);
    await urlFiltered;
    await expect(summary).toContainText('Unknown label', { timeout: 10000 });
    await expect(summary.getByRole('button', { name: 'Remove Unknown label', exact: true })).toBeVisible();
    // The list has rendered the response (empty: the id matches nothing) before Item A's absence counts.
    await expect(page.getByRole('table').getByText('No work items found', { exact: true })).toBeVisible();
    await expect(title('Item A')).not.toBeVisible();
    await summary.getByRole('button', { name: 'Clear label filter', exact: true }).click();
    await expect(summary).toHaveCount(0);
    await expect(title('Item A')).toBeVisible({ timeout: 10000 });
    await expect(title('Item B')).toBeVisible();
    await expect(title('Item C')).toBeVisible();
  });
});
