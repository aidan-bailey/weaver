import { randomUUID } from 'crypto';
import type { APIRequestContext, Page } from '@playwright/test';
import { test, expect, getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';

// The blocking-dependency UI: badges, the dependency filter, the start
// confirm and the cross-project relation picker. Data is set up through the
// API; only the flow under test goes through the page.

async function dismissWelcomeModal(page: Page) {
  const welcomeHeading = page.getByRole('heading', { name: 'Welcome' });
  if (await welcomeHeading.isVisible({ timeout: 2000 }).catch(() => false)) {
    await page.keyboard.press('Escape');
    await expect(welcomeHeading).not.toBeVisible({ timeout: 3000 });
  }
}

/** Creates A blocks B in the test project and returns both. */
async function blockedPair(request: APIRequestContext, token: string, projectKey: string, prefix: string) {
  const a = await api.createWorkItem(request, token, projectKey, { title: `${prefix} blocker A`, type: 'task' });
  const b = await api.createWorkItem(request, token, projectKey, { title: `${prefix} blocked B`, type: 'task' });
  await api.createRelation(request, token, projectKey, a.item_number, { target_display_id: b.display_id, relation_type: 'blocks' });
  return { a, b };
}

/** Walks an item to a done status through the Task Workflow's allowed transitions. */
async function completeItem(request: APIRequestContext, token: string, projectKey: string, itemNumber: number) {
  const workflows = await api.listProjectWorkflows(request, token, projectKey);
  const wf = workflows.find((w) => w.name === 'Task Workflow') ?? workflows.find((w) => w.is_default) ?? workflows[0];
  const detail = await api.getWorkflow(request, getAdminToken(), wf.id);
  const category = new Map(detail.statuses.map((s) => [s.name, s.category]));
  const start = (await api.getWorkItem(request, token, projectKey, itemNumber)).status;
  const prev = new Map<string, string | null>([[start, null]]);
  const queue = [start];
  let target: string | undefined;
  while (queue.length > 0 && !target) {
    const cur = queue.shift()!;
    for (const t of detail.transitions.filter((tr) => tr.from_status === cur)) {
      if (prev.has(t.to_status)) continue;
      prev.set(t.to_status, cur);
      if (category.get(t.to_status) === 'done') target = t.to_status;
      queue.push(t.to_status);
    }
  }
  if (!target) throw new Error(`no path from ${start} to done`);
  const path: string[] = [];
  for (let s: string | null = target; s !== null && s !== start; s = prev.get(s) ?? null) path.unshift(s);
  for (const status of path) await api.updateWorkItem(request, token, projectKey, itemNumber, { status });
}

const badge = (scope: Page | ReturnType<Page['locator']>) => scope.getByTestId('blocked-badge').filter({ visible: true });

/** The item page's status select: the only one offering an in-progress status. */
const statusSelect = (page: Page) =>
  page.locator('select').filter({ has: page.locator('option[value="in_progress"]') }).filter({ visible: true }).first();

test.describe('Blocking dependencies in the UI', () => {
  test('badge on list, board and item page', async ({ request, testUser, testProject, page }) => {
    const { a, b } = await blockedPair(request, testUser.token, testProject.key, 'Badge');

    await page.goto(`/d/projects/${testProject.key}/items`);
    await dismissWelcomeModal(page);
    const table = page.getByRole('table');
    const rowB = table.getByRole('row').filter({ hasText: 'Badge blocked B' });
    const rowA = table.getByRole('row').filter({ hasText: 'Badge blocker A' });
    await expect(badge(rowB)).toHaveText('Blocked', { timeout: 10000 });
    await expect(badge(rowA)).toHaveCount(0);

    await page.goto(`/d/projects/${testProject.key}/items?view=board`);
    const cardB = page.locator('div[draggable]').filter({ hasText: 'Badge blocked B' });
    const cardA = page.locator('div[draggable]').filter({ hasText: 'Badge blocker A' });
    await expect(badge(cardB)).toHaveText('Blocked', { timeout: 10000 });
    await expect(badge(cardA)).toHaveCount(0);

    await page.goto(`/d/projects/${testProject.key}/items/${b.item_number}`);
    await expect(badge(page).first()).toHaveText('Blocked', { timeout: 10000 });
    await page.goto(`/d/projects/${testProject.key}/items/${a.item_number}`);
    await expect(page.getByRole('heading', { name: 'Badge blocker A' }).first()).toBeVisible({ timeout: 10000 });
    await expect(badge(page)).toHaveCount(0);
  });

  test('dependency filter', async ({ request, testUser, testProject, page }) => {
    await blockedPair(request, testUser.token, testProject.key, 'Filter');

    await page.goto(`/d/projects/${testProject.key}/items`);
    await dismissWelcomeModal(page);
    const table = page.getByRole('table');
    await expect(table.getByText('Filter blocker A')).toBeVisible({ timeout: 10000 });

    await page.locator('#dependency-filter').selectOption('blocked');
    await expect(page).toHaveURL(/dependency=blocked/, { timeout: 10000 });
    await expect(table.getByText('Filter blocked B')).toBeVisible({ timeout: 10000 });
    await expect(table.getByText('Filter blocker A')).toHaveCount(0);

    await page.locator('button[aria-label="Save current filters"]').first().click();
    await expect(page.getByRole('heading', { name: 'Save Search' })).toBeVisible({ timeout: 5000 });
    await page.getByPlaceholder('e.g. My open bugs').fill('Blocked only');
    await page.getByRole('button', { name: 'Save Search' }).click();
    await expect(page.getByRole('heading', { name: 'Save Search' })).not.toBeVisible({ timeout: 5000 });

    // A fresh visit without the filter, then pick the saved search.
    await page.goto(`/d/projects/${testProject.key}/items`);
    await page.locator('#dependency-filter').selectOption('');
    await expect(table.getByText('Filter blocker A')).toBeVisible({ timeout: 10000 });
    const selectorBtn = page.getByRole('group', { name: 'Saved Searches', exact: true }).getByRole('button', { expanded: false });
    await selectorBtn.click();
    await page.getByRole('button', { name: 'Blocked only' }).click();

    await expect(page).toHaveURL(/dependency=blocked/, { timeout: 10000 });
    await expect(page.locator('#dependency-filter')).toHaveValue('blocked');
    await expect(table.getByText('Filter blocked B')).toBeVisible({ timeout: 10000 });
    await expect(table.getByText('Filter blocker A')).toHaveCount(0);
  });

  test('start confirm cancel', async ({ request, testUser, testProject, page }) => {
    const { a, b } = await blockedPair(request, testUser.token, testProject.key, 'Cancel');
    const before = (await api.getWorkItem(request, testUser.token, testProject.key, b.item_number)).status;

    await page.goto(`/d/projects/${testProject.key}/items/${b.item_number}`);
    await dismissWelcomeModal(page);
    await statusSelect(page).selectOption('in_progress');

    const dialog = page.getByRole('dialog');
    await expect(dialog.getByRole('heading', { name: 'Start a blocked item?', exact: true })).toBeVisible({ timeout: 5000 });
    await expect(dialog.getByText(a.display_id)).toBeVisible({ timeout: 5000 });
    await dialog.getByRole('button', { name: 'Cancel', exact: true }).click();
    await expect(dialog).toHaveCount(0);

    expect((await api.getWorkItem(request, testUser.token, testProject.key, b.item_number)).status).toBe(before);
    await expect(statusSelect(page)).toHaveValue(before);
  });

  test('start confirm continue', async ({ request, testUser, testProject, page }) => {
    const { b } = await blockedPair(request, testUser.token, testProject.key, 'Continue');

    await page.goto(`/d/projects/${testProject.key}/items/${b.item_number}`);
    await dismissWelcomeModal(page);
    await statusSelect(page).selectOption('in_progress');

    const dialog = page.getByRole('dialog');
    await expect(dialog.getByRole('heading', { name: 'Start a blocked item?', exact: true })).toBeVisible({ timeout: 5000 });
    await dialog.getByRole('button', { name: 'Continue', exact: true }).click();

    await expect
      .poll(async () => (await api.getWorkItem(request, testUser.token, testProject.key, b.item_number)).status, { timeout: 10000 })
      .toBe('in_progress');
  });

  test('closing last blocker clears badge', async ({ request, testUser, testProject, page }) => {
    const { a, b } = await blockedPair(request, testUser.token, testProject.key, 'Close');

    await page.goto(`/d/projects/${testProject.key}/items/${b.item_number}`);
    await dismissWelcomeModal(page);
    await expect(badge(page).first()).toBeVisible({ timeout: 10000 });

    await completeItem(request, testUser.token, testProject.key, a.item_number);
    await page.reload();
    await expect(page.getByRole('heading', { name: 'Close blocked B' }).first()).toBeVisible({ timeout: 10000 });
    await expect(badge(page)).toHaveCount(0);
  });

  test('epic shows blocked count', async ({ request, testUser, testProject, page }) => {
    const epic = await api.createWorkItem(request, testUser.token, testProject.key, { title: 'Rollup epic', type: 'epic' });
    const { b } = await blockedPair(request, testUser.token, testProject.key, 'Rollup');
    await api.linkSubItem(request, testUser.token, testProject.key, epic.item_number, { child_display_id: b.display_id });

    await page.goto(`/d/projects/${testProject.key}/items`);
    await dismissWelcomeModal(page);
    const row = page.getByRole('table').getByRole('row').filter({ hasText: 'Rollup epic' });
    const rollup = row.getByTestId('sub-item-rollup');
    await expect(rollup).toContainText('0/1', { timeout: 10000 });
    await expect(rollup).toContainText('1 blocked');
  });

  test('badge on a blocked sub-item row', async ({ request, testUser, testProject, page }) => {
    const epic = await api.createWorkItem(request, testUser.token, testProject.key, { title: 'Child badge epic', type: 'epic' });
    const { b } = await blockedPair(request, testUser.token, testProject.key, 'Child badge');
    await api.linkSubItem(request, testUser.token, testProject.key, epic.item_number, { child_display_id: b.display_id });
    await api.createSubItem(request, testUser.token, testProject.key, epic.item_number, { title: 'Child badge free C' });

    await page.goto(`/d/projects/${testProject.key}/items/${epic.item_number}`);
    await dismissWelcomeModal(page);
    const section = page.locator('#sub-items-section');
    const rowB = section.locator('div[draggable]').filter({ hasText: 'Child badge blocked B' });
    const rowC = section.locator('div[draggable]').filter({ hasText: 'Child badge free C' });
    await expect(badge(rowB)).toHaveText('Blocked', { timeout: 10000 });
    await expect(rowC).toBeVisible();
    await expect(badge(rowC)).toHaveCount(0);
  });

  test('adding and removing a blocker updates the badge without a reload', async ({ request, testUser, testProject, page }) => {
    const a = await api.createWorkItem(request, testUser.token, testProject.key, { title: 'Live blocker A', type: 'task' });
    const b = await api.createWorkItem(request, testUser.token, testProject.key, { title: 'Live blocked B', type: 'task' });

    await page.goto(`/d/projects/${testProject.key}/items/${b.item_number}`);
    await dismissWelcomeModal(page);
    await expect(page.getByRole('heading', { name: 'Live blocked B' }).first()).toBeVisible({ timeout: 10000 });
    await expect(badge(page)).toHaveCount(0);

    await page.getByRole('button', { name: 'Relations', exact: true }).click();
    await page.getByPlaceholder(/search/i).fill(a.display_id);
    await page.getByRole('option').filter({ hasText: a.display_id }).first().click();
    await page.locator('select').filter({ has: page.locator('option[value="caused_by"]') }).selectOption('blocked_by');
    await page.getByRole('button', { name: 'Add', exact: true }).click();

    await expect(page.getByTestId('relations-blocked-by')).toBeVisible({ timeout: 10000 });
    await expect(badge(page).first()).toHaveText('Blocked', { timeout: 10000 });

    await page.getByTestId('relations-blocked-by').getByRole('button', { name: 'Remove' }).click();
    await expect(page.getByTestId('relations-blocked-by')).toHaveCount(0, { timeout: 10000 });
    await expect(badge(page)).toHaveCount(0, { timeout: 10000 });
  });

  test('cross-project link from picker', async ({ request, testUser, testProject, page }) => {
    const otherKey = `F${randomUUID().slice(0, 4).toUpperCase()}`;
    await api.createProject(request, testUser.token, otherKey, `E2E Other ${otherKey}`);
    const a = await api.createWorkItem(request, testUser.token, testProject.key, { title: 'Picker source A', type: 'task' });
    const other = await api.createWorkItem(request, testUser.token, otherKey, { title: 'Picker target elsewhere', type: 'task' });

    await page.goto(`/d/projects/${testProject.key}/items/${a.item_number}`);
    await dismissWelcomeModal(page);
    await page.getByRole('button', { name: 'Relations', exact: true }).click();

    await page.getByPlaceholder(/search/i).fill('Picker target elsewhere');
    await page.getByRole('option').filter({ hasText: other.display_id }).first().click();
    await page.locator('select').filter({ has: page.locator('option[value="caused_by"]') }).selectOption('blocks');
    await page.getByRole('button', { name: 'Add', exact: true }).click();
    await expect(page.getByRole('link', { name: other.display_id })).toBeVisible({ timeout: 10000 });

    await page.goto(`/d/projects/${otherKey}/items/${other.item_number}`);
    await expect(badge(page).first()).toHaveText('Blocked', { timeout: 10000 });
  });
});
