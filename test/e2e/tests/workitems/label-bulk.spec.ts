import { test, expect } from '../../lib/fixtures';
import * as api from '../../lib/api';

type Page = import('@playwright/test').Page;

function rowOf(page: Page, title: string) {
  return page.getByRole('table').getByRole('row').filter({ hasText: title });
}

async function selectRows(page: Page, titles: string[]) {
  for (const title of titles) await rowOf(page, title).getByRole('checkbox').check();
  await expect(page.getByText(`${titles.length} selected`, { exact: true })).toBeVisible();
}

test.describe('Bulk labels', () => {
  test('the toolbar marks a label on all or some of the selected items, adds it to all and removes it from all', async ({ page, request, testUser, testProject }) => {
    const { token } = testUser;
    const key = testProject.key;
    await api.createProjectLabel(request, token, key, { name: 'bug', color: '#dc2626' });
    await api.createProjectLabel(request, token, key, { name: 'ui', color: '#2563eb' });
    const a = await api.createWorkItem(request, token, key, { title: 'Item A', type: 'task' });
    const b = await api.createWorkItem(request, token, key, { title: 'Item B', type: 'task' });
    await api.createWorkItem(request, token, key, { title: 'Item C', type: 'task' });
    expect((await api.changeItemLabels(request, token, key, a.item_number, { add: ['bug', 'ui'] })).status).toBe(200);
    expect((await api.changeItemLabels(request, token, key, b.item_number, { add: ['bug'] })).status).toBe(200);

    await page.goto(`/d/projects/${key}/items`);
    await expect(rowOf(page, 'Item A')).toBeVisible({ timeout: 10000 });
    await expect(rowOf(page, 'Item A')).toContainText('ui');
    await expect(rowOf(page, 'Item B')).not.toContainText('ui');

    // bug is on both selected items, ui on one of them.
    await selectRows(page, ['Item A', 'Item B']);
    const bulk = page.getByTestId('bulk-labels');
    await bulk.getByRole('button', { name: 'Labels', exact: true }).click();
    await expect(bulk.getByRole('option').filter({ hasText: 'bug' })).toHaveAttribute('data-mark', 'checked');
    await expect(bulk.getByRole('option').filter({ hasText: 'ui' })).toHaveAttribute('data-mark', 'partial');

    // Choosing the partial label adds it to both.
    await bulk.getByRole('option').filter({ hasText: 'ui' }).click();
    await expect(rowOf(page, 'Item A')).toContainText('ui');
    await expect(rowOf(page, 'Item B')).toContainText('ui', { timeout: 10000 });
    // The popover is closed and the selection cleared, as after every bulk action.
    await expect(page.getByRole('listbox')).toHaveCount(0);
    await expect(page.getByTestId('bulk-labels')).toHaveCount(0);

    // Reselect: both labels are on both items now. Choosing bug removes it from both.
    await selectRows(page, ['Item A', 'Item B']);
    await bulk.getByRole('button', { name: 'Labels', exact: true }).click();
    await expect(bulk.getByRole('option').filter({ hasText: 'ui' })).toHaveAttribute('data-mark', 'checked');
    await bulk.getByRole('option').filter({ hasText: 'bug' }).click();
    await expect(rowOf(page, 'Item A')).not.toContainText('bug', { timeout: 10000 });
    await expect(rowOf(page, 'Item B')).not.toContainText('bug');
    await expect(rowOf(page, 'Item A')).toContainText('ui');
    await expect(rowOf(page, 'Item B')).toContainText('ui');
  });
});
