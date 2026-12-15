import { test, expect } from '../../lib/fixtures';
import * as api from '../../lib/api';

type Page = import('@playwright/test').Page;

const badge = (level?: string) => (level ? `[data-testid="complexity-badge"][data-complexity="${level}"]` : '[data-testid="complexity-badge"]');

/** The titles of the list's rows, top to bottom. */
async function rowTitles(page: Page, titles: string[]): Promise<string[]> {
  const rows = await page.getByRole('table').locator('tbody tr').allInnerTexts();
  return titles
    .map((t) => ({ t, at: rows.findIndex((r) => r.includes(t)) }))
    .filter((x) => x.at >= 0)
    .sort((a, b) => a.at - b.at)
    .map((x) => x.t);
}

test.describe('Complexity levels', () => {
  test('set from the sidebar, then cleared', async ({ page, request, testUser, testProject }) => {
    const { token } = testUser;
    const key = testProject.key;
    const item = await api.createWorkItem(request, token, key, { title: 'Rate me', type: 'task' });

    await page.goto(`/d/projects/${key}/items/${item.item_number}`);
    const panel = page.getByRole('complementary', { name: 'Properties' });
    // The sidebar's field labels are not tied to their selects, so take the select after the label.
    const select = panel.getByText('Complexity', { exact: true }).locator('xpath=following::select[1]');
    await expect(select).toHaveValue('', { timeout: 10000 });
    await expect(select.locator('option')).toHaveText(['None', 'Low', 'Medium', 'High', 'Extra high']);

    // Set High: the PATCH carries the level.
    const set = page.waitForResponse((r) => r.request().method() === 'PATCH' && r.url().endsWith(`/items/${item.item_number}`));
    await select.selectOption('high');
    expect((await set).ok()).toBe(true);
    await expect(select).toHaveValue('high');
    expect((await api.getWorkItem(request, token, key, item.item_number)).complexity).toBe('high');

    // The list row shows the badge. The column shows from 1536px wide (it would squeeze Title below that).
    await page.setViewportSize({ width: 1600, height: 900 });
    await page.goto(`/d/projects/${key}/items`);
    const row = page.getByRole('table').locator('tbody tr').filter({ hasText: 'Rate me' });
    await expect(row.locator(badge('high'))).toBeVisible({ timeout: 10000 });

    // The activity names the level.
    await page.goto(`/d/projects/${key}/items/${item.item_number}`);
    await page.getByRole('button', { name: 'Activity', exact: true }).click();
    const setEvent = page.getByText('set Complexity', { exact: true });
    await expect(setEvent).toBeVisible({ timeout: 10000 });
    // The diff row shows the level's name after a plus sign (a set) ...
    await expect(page.getByText('+High', { exact: true })).toBeVisible();

    // None clears it: no badge in the list, and the activity says so.
    const clear = page.waitForResponse((r) => r.request().method() === 'PATCH' && r.url().endsWith(`/items/${item.item_number}`));
    await select.selectOption('');
    expect((await clear).ok()).toBe(true);
    expect((await api.getWorkItem(request, token, key, item.item_number)).complexity).toBeUndefined();
    await expect(page.getByText('cleared Complexity', { exact: true })).toBeVisible({ timeout: 10000 });
    // ... and the clear's row holds the old level after a minus sign.
    await expect(page.getByText('\u2212High', { exact: true })).toBeVisible();

    await page.goto(`/d/projects/${key}/items`);
    const listed = page.getByRole('table').locator('tbody tr').filter({ hasText: 'Rate me' });
    await expect(listed).toBeVisible({ timeout: 10000 });
    await expect(listed.locator(badge())).toHaveCount(0);
  });

  test('sort and filter', async ({ page, request, testUser, testProject }) => {
    const { token } = testUser;
    const key = testProject.key;
    await api.createWorkItem(request, token, key, { title: 'Item xhigh', type: 'task', complexity: 'xhigh' });
    await api.createWorkItem(request, token, key, { title: 'Item unset', type: 'task' });
    await api.createWorkItem(request, token, key, { title: 'Item low', type: 'task', complexity: 'low' });
    const all = ['Item low', 'Item xhigh', 'Item unset'];
    const table = page.getByRole('table');

    // Ascending: low, then xhigh, then the unset item.
    await page.goto(`/d/projects/${key}/items?sort=complexity&order=asc`);
    await expect(table.getByText('Item unset', { exact: true })).toBeVisible({ timeout: 10000 });
    expect(await rowTitles(page, all)).toEqual(['Item low', 'Item xhigh', 'Item unset']);

    // Descending turns the levels around and still leaves the unset item last.
    await page.goto(`/d/projects/${key}/items?sort=complexity&order=desc`);
    await expect(table.getByText('Item unset', { exact: true })).toBeVisible({ timeout: 10000 });
    expect(await rowTitles(page, all)).toEqual(['Item xhigh', 'Item low', 'Item unset']);

    // Not set shows only the unset item.
    await page.goto(`/d/projects/${key}/items`);
    await expect(table.getByText('Item low', { exact: true })).toBeVisible({ timeout: 10000 });
    await page.getByRole('button', { name: 'All complexities', exact: true }).click();
    const filtered = page.waitForResponse((r) => r.url().includes('/items') && r.url().includes('complexity=none'));
    await page.getByRole('checkbox', { name: 'Not set', exact: true }).check();
    await filtered;
    await expect(page).toHaveURL(/complexity=none/);
    await expect(table.getByText('Item unset', { exact: true })).toBeVisible({ timeout: 10000 });
    await expect(table.getByText('Item low', { exact: true })).toHaveCount(0);
    await expect(table.getByText('Item xhigh', { exact: true })).toHaveCount(0);
  });

  test('a saved search keeps its complexity filter', async ({ page, request, testUser, testProject }) => {
    const { token } = testUser;
    const key = testProject.key;
    await api.setPreference(request, token, 'welcome_dismissed', true);
    await api.createWorkItem(request, token, key, { title: 'Hard one', type: 'task', complexity: 'high' });
    await api.createWorkItem(request, token, key, { title: 'Easy one', type: 'task', complexity: 'low' });
    await api.createWorkItem(request, token, key, { title: 'Unrated one', type: 'task' });
    const table = page.getByRole('table');

    await page.goto(`/d/projects/${key}/items`);
    await expect(table.getByText('Easy one', { exact: true })).toBeVisible({ timeout: 10000 });

    // Filter on High, then save the search.
    await page.getByRole('button', { name: 'All complexities', exact: true }).click();
    await page.getByRole('checkbox', { name: 'High', exact: true }).check();
    await expect(page).toHaveURL(/complexity=high/);
    await expect(table.getByText('Easy one', { exact: true })).toHaveCount(0, { timeout: 10000 });
    await page.locator('button[aria-label="Save current filters"]').first().click();
    await expect(page.getByRole('heading', { name: 'Save Search' })).toBeVisible({ timeout: 5000 });
    await page.getByPlaceholder('e.g. My open bugs').fill('Hard ones');
    const saved = page.waitForResponse((r) => r.url().includes('/saved-searches') && r.request().method() === 'POST');
    await page.getByRole('button', { name: 'Save Search' }).click();
    expect((await saved).ok()).toBe(true);
    await expect(page.getByRole('heading', { name: 'Save Search' })).not.toBeVisible({ timeout: 5000 });
    const stored = await api.listSavedSearches(request, token, key);
    expect(stored.find((s) => s.name === 'Hard ones')?.filters).toMatchObject({ complexity: ['high'] });

    // Reload, clear the filters, and pick the search again.
    await page.reload();
    await expect(table.getByText('Hard one', { exact: true })).toBeVisible({ timeout: 10000 });
    await page.locator('button[aria-label="Clear all filters"]').first().click();
    await expect(page).not.toHaveURL(/complexity=/, { timeout: 5000 });
    await expect(table.getByText('Easy one', { exact: true })).toBeVisible({ timeout: 10000 });
    await expect(table.getByText('Unrated one', { exact: true })).toBeVisible();

    await page.locator('[class*="relative"]').filter({ has: page.locator('svg.lucide-chevron-down') }).first().click();
    await expect(page.getByPlaceholder('Search...')).toBeVisible({ timeout: 5000 });
    await page.getByRole('button', { name: 'Hard ones' }).click();

    await expect(page).toHaveURL(/complexity=high/, { timeout: 10000 });
    await expect(table.getByText('Hard one', { exact: true })).toBeVisible({ timeout: 10000 });
    await expect(table.getByText('Easy one', { exact: true })).toHaveCount(0);
    await expect(table.getByText('Unrated one', { exact: true })).toHaveCount(0);
    // The filter control shows one selection, and it is High.
    await page.getByRole('button', { name: /^All complexities/ }).click();
    await expect(page.getByRole('checkbox', { name: 'High', exact: true })).toBeChecked();
    await expect(page.getByRole('checkbox', { name: 'Low', exact: true })).not.toBeChecked();
  });

  test('a board card shows the badge only when complexity is set', async ({ page, request, testUser, testProject }) => {
    const { token } = testUser;
    const key = testProject.key;
    await api.createWorkItem(request, token, key, { title: 'Card high', type: 'task', complexity: 'high' });
    await api.createWorkItem(request, token, key, { title: 'Card unset', type: 'task' });

    await page.goto(`/d/projects/${key}/items?view=board`);
    // A card is the draggable div around its title.
    const card = (title: string) => page.locator('div[draggable]').filter({ hasText: title });
    await expect(card('Card high')).toBeVisible({ timeout: 10000 });
    await expect(card('Card unset')).toBeVisible();
    await expect(card('Card high').locator(badge('high'))).toHaveCount(1);
    await expect(card('Card unset').locator(badge())).toHaveCount(0);
  });

  test('at 1600px the column has its width and the columns after it keep theirs', async ({ page, request, testUser, testProject }) => {
    const { token } = testUser;
    const key = testProject.key;
    await api.createWorkItem(request, token, key, { title: 'Wide row', type: 'task', complexity: 'medium' });
    await page.setViewportSize({ width: 1600, height: 900 });
    await page.goto(`/d/projects/${key}/items`);
    const table = page.getByRole('table');
    await expect(table.getByText('Wide row', { exact: true })).toBeVisible({ timeout: 10000 });

    const width = (name: string) => table.locator('th').filter({ hasText: new RegExp(`^${name}`) }).evaluate((el) => el.getBoundingClientRect().width);
    const complexity = await width('Complexity');
    expect(complexity).toBeGreaterThanOrEqual(100);
    // Title is the flexible column; the fixed ones after Complexity keep their `w-*` widths (a `<col>` that
    // stops counting at its breakpoint shifts every width after it one column to the left).
    expect(await width('Title')).toBeGreaterThan(complexity);
    expect(await width('SLA')).toBeCloseTo(110, -1);
    expect(await width('Updated')).toBeCloseTo(130, -1);
  });
});
