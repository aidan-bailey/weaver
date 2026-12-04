import { test, expect } from '../../lib/fixtures';
import * as api from '../../lib/api';

/** Transition a work item through Task Workflow steps to a target status. */
async function advanceWorkItem(
  request: import('@playwright/test').APIRequestContext,
  token: string,
  projectKey: string,
  itemNumber: number,
  steps: string[],
) {
  for (const status of steps) {
    await api.updateWorkItem(request, token, projectKey, itemNumber, { status });
  }
}

async function dismissWelcome(request: import('@playwright/test').APIRequestContext, token: string) {
  await api.setPreference(request, token, 'welcome_dismissed', true);
}

test.describe('Sub-items', () => {
  test('inline creation, parent breadcrumb, and rollups on list and board views', async ({ request, testUser, testProject, page }) => {
    await dismissWelcome(request, testUser.token);

    const parent = await api.createWorkItem(request, testUser.token, testProject.key, {
      title: 'Parent epic item',
      type: 'epic',
    });

    await page.goto(`/d/projects/${testProject.key}/items/${parent.item_number}`);

    const subItemsSection = page.locator('#sub-items-section');
    await expect(subItemsSection).toBeVisible({ timeout: 10000 });

    // Open inline create form and add two sub-items
    await subItemsSection.getByRole('button', { name: 'Create', exact: true }).click();
    const titleInput = subItemsSection.getByPlaceholder('Sub-item title...');
    await titleInput.fill('Sub-item alpha');
    await subItemsSection.locator('form').getByRole('button', { name: 'Create', exact: true }).click();
    await expect(subItemsSection.getByText('Sub-item alpha')).toBeVisible({ timeout: 10000 });

    await titleInput.fill('Sub-item beta');
    await subItemsSection.locator('form').getByRole('button', { name: 'Create', exact: true }).click();
    await expect(subItemsSection.getByText('Sub-item beta')).toBeVisible({ timeout: 10000 });

    // Verify 0/2 rollup in Sub-items header
    await expect(subItemsSection.getByText('0/2 completed')).toBeVisible();

    // Click into child and verify clickable parent breadcrumb back to parent
    await subItemsSection.getByRole('link', { name: 'Sub-item alpha' }).click();
    await expect(page).toHaveURL(new RegExp(`/projects/${testProject.key}/items/\\d+$`), { timeout: 10000 });

    const breadcrumb = page.getByRole('navigation', { name: 'Parent' });
    await expect(breadcrumb).toBeVisible({ timeout: 10000 });
    await expect(breadcrumb).toContainText(parent.display_id);
    await expect(breadcrumb).toContainText('Parent epic item');

    await breadcrumb.getByRole('link').click();
    await expect(page).toHaveURL(new RegExp(`/projects/${testProject.key}/items/${parent.item_number}$`), { timeout: 10000 });

    // Verify rollup pill and parent chip on List view
    await page.goto(`/d/projects/${testProject.key}/items`);
    const table = page.getByRole('table');
    await expect(table).toBeVisible({ timeout: 10000 });

    const parentRow = table.locator('tr', { hasText: 'Parent epic item' });
    await expect(parentRow.getByTestId('sub-item-rollup')).toHaveText('0/2');

    const childRow = table.locator('tr', { hasText: 'Sub-item alpha' });
    const listParentChip = childRow.getByTestId('parent-chip');
    await expect(listParentChip).toHaveText(`↳ ${parent.display_id}`);

    // Clicking the parent chip navigates directly to the parent, not the child
    await listParentChip.click();
    await expect(page).toHaveURL(new RegExp(`/projects/${testProject.key}/items/${parent.item_number}$`), { timeout: 10000 });
    await page.goto(`/d/projects/${testProject.key}/items`);
    await expect(table).toBeVisible({ timeout: 10000 });

    // Switch to Board view and verify rollup pill and parent chip on cards
    await page.getByRole('button', { name: 'Board', exact: true }).click();
    await expect(page).toHaveURL(/view=board/, { timeout: 10000 });

    const parentCard = page.locator('[draggable="true"]', { hasText: 'Parent epic item' });
    await expect(parentCard.getByTestId('sub-item-rollup')).toHaveText('0/2', { timeout: 10000 });

    const childCard = page.locator('[draggable="true"]', { hasText: 'Sub-item alpha' });
    await expect(childCard.getByTestId('parent-chip')).toHaveText(`↳ ${parent.display_id}`);
  });

  test('checkbox promotion and live inline chip updates on completion', async ({ request, testUser, testProject, page }) => {
    await dismissWelcome(request, testUser.token);

    const parent = await api.createWorkItem(request, testUser.token, testProject.key, {
      title: 'Checklist parent',
      type: 'task',
      description: '- [ ] First step\n- [x] Already done',
    });

    await page.goto(`/d/projects/${testProject.key}/items/${parent.item_number}`);
    await expect(page.getByText('First step')).toBeVisible({ timeout: 10000 });
    await expect(page.getByText('Already done')).toBeVisible();

    // Checked checkbox must not have a convert button
    const checkedItem = page.locator('li.task-list-item', { hasText: 'Already done' });
    await expect(checkedItem.getByTestId('convert-checkbox-btn')).toHaveCount(0);

    // Hover unchecked checkbox and click convert
    const uncheckedItem = page.locator('li.task-list-item', { hasText: 'First step' });
    await uncheckedItem.hover();
    await uncheckedItem.getByTestId('convert-checkbox-btn').click();

    // Verify live chip renders in description and row appears in Sub-items panel
    const liveChip = page.getByTestId('sub-item-inline-chip');
    await expect(liveChip).toBeVisible({ timeout: 10000 });
    await expect(liveChip).toContainText('First step');

    const subItemsSection = page.locator('#sub-items-section');
    await expect(subItemsSection.getByText('First step')).toBeVisible({ timeout: 10000 });
    await expect(subItemsSection.getByText('0/1 completed')).toBeVisible();

    // Complete the promoted sub-item via API and reload parent
    const subItems = await api.listSubItems(request, testUser.token, testProject.key, parent.item_number);
    expect(subItems.data).toHaveLength(1);
    await advanceWorkItem(request, testUser.token, testProject.key, subItems.data[0].item_number, [
      'in_progress',
      'in_review',
      'done',
    ]);

    await page.reload();
    await expect(liveChip).toBeVisible({ timeout: 10000 });
    await expect(liveChip).toContainText('Done');
    await expect(liveChip.getByRole('link', { name: 'First step' })).toHaveCSS('text-decoration-line', 'line-through');
  });

  test('completion gate blocks done while sub-items open, allows cancelled, unblocks on completion', async ({ request, testUser, testProject, page }) => {
    await dismissWelcome(request, testUser.token);

    const parentInReview = await api.createWorkItem(request, testUser.token, testProject.key, {
      title: 'Gated review parent',
      type: 'task',
    });
    await advanceWorkItem(request, testUser.token, testProject.key, parentInReview.item_number, [
      'in_progress',
      'in_review',
    ]);
    const openSub = await api.createSubItem(request, testUser.token, testProject.key, parentInReview.item_number, {
      title: 'Blocking sub-item',
    });

    const parentCancellable = await api.createWorkItem(request, testUser.token, testProject.key, {
      title: 'Cancellable parent',
      type: 'task',
    });
    await advanceWorkItem(request, testUser.token, testProject.key, parentCancellable.item_number, ['in_progress']);
    await api.createSubItem(request, testUser.token, testProject.key, parentCancellable.item_number, {
      title: 'Sub-item under cancelled parent',
    });

    // Check DetailSidebar on parentInReview: done option disabled + hint shown
    await page.goto(`/d/projects/${testProject.key}/items/${parentInReview.item_number}`);
    const sidebar = page.getByRole('complementary', { name: 'Properties' });
    const statusSelect = sidebar.locator('div', { has: page.locator('> label', { hasText: /^Status$/ }) }).first().locator('select');
    await expect(statusSelect).toBeVisible({ timeout: 10000 });
    await expect(statusSelect.locator('option[value="done"]')).toBeDisabled();
    await expect(sidebar.getByText('Complete 1 remaining sub-item first.')).toBeVisible();

    // Check BoardView menu also disables Done for parentInReview
    await page.goto(`/d/projects/${testProject.key}/items?view=board`);
    const reviewCard = page.locator('[draggable="true"]', { hasText: 'Gated review parent' });
    await expect(reviewCard).toBeVisible({ timeout: 10000 });
    await reviewCard.getByRole('button', { name: '…' }).click();
    const disabledDoneBtn = reviewCard.getByRole('button', { name: 'Done', exact: true });
    await expect(disabledDoneBtn).toBeDisabled();
    // Clicking the disabled Done option must not bubble and navigate off the board
    await disabledDoneBtn.click({ force: true });
    await expect(page).toHaveURL(/view=board/);

    // Check DetailSidebar on parentCancellable: cancelled remains selectable
    await page.goto(`/d/projects/${testProject.key}/items/${parentCancellable.item_number}`);
    const cancelStatusSelect = sidebar.locator('div', { has: page.locator('> label', { hasText: /^Status$/ }) }).first().locator('select');
    await expect(cancelStatusSelect).toBeVisible({ timeout: 10000 });
    await expect(cancelStatusSelect.locator('option[value="cancelled"]')).toBeEnabled();
    await cancelStatusSelect.selectOption('cancelled');
    await expect(cancelStatusSelect).toHaveValue('cancelled', { timeout: 10000 });

    // Complete openSub via API and verify parentInReview can now move to done
    await advanceWorkItem(request, testUser.token, testProject.key, openSub.item_number, [
      'in_progress',
      'in_review',
      'done',
    ]);

    await page.goto(`/d/projects/${testProject.key}/items/${parentInReview.item_number}`);
    const unblockedSelect = sidebar.locator('div', { has: page.locator('> label', { hasText: /^Status$/ }) }).first().locator('select');
    await expect(unblockedSelect.locator('option[value="done"]')).toBeEnabled({ timeout: 10000 });
    await expect(sidebar.getByText('Complete 1 remaining sub-item first.')).not.toBeVisible();
    await unblockedSelect.selectOption('done');
    await expect(unblockedSelect).toHaveValue('done', { timeout: 10000 });
  });

  test('link existing item with reparent modal confirmation and timeline events', async ({ request, testUser, testProject, page }) => {
    await dismissWelcome(request, testUser.token);

    const parent1 = await api.createWorkItem(request, testUser.token, testProject.key, {
      title: 'Original parent',
      type: 'epic',
    });
    const parent2 = await api.createWorkItem(request, testUser.token, testProject.key, {
      title: 'Target parent',
      type: 'epic',
    });
    const child = await api.createWorkItem(request, testUser.token, testProject.key, {
      title: 'Movable child',
      type: 'task',
    });
    await api.linkSubItem(request, testUser.token, testProject.key, parent1.item_number, {
      child_display_id: child.display_id,
    });

    await page.goto(`/d/projects/${testProject.key}/items/${parent2.item_number}`);
    const subItemsSection = page.locator('#sub-items-section');
    await expect(subItemsSection).toBeVisible({ timeout: 10000 });

    // Link existing item already belonging to parent1
    await subItemsSection.getByRole('button', { name: 'Link existing', exact: true }).click();
    await subItemsSection.getByPlaceholder('Search by title or ID...').fill(child.display_id);
    await subItemsSection.getByRole('button', { name: 'Add', exact: true }).click();

    // Reparent modal dialog should appear
    const dialog = page.getByRole('dialog');
    await expect(dialog).toBeVisible({ timeout: 5000 });
    await expect(dialog.getByRole('heading', { name: 'Move sub-item?', exact: true })).toBeVisible();
    await expect(dialog).toContainText(parent1.display_id);

    await dialog.getByRole('button', { name: 'Move sub-item', exact: true }).click();
    await expect(dialog).not.toBeVisible({ timeout: 5000 });

    // Verify child moved to parent2 and event recorded on parent2
    await expect(subItemsSection.getByText(child.display_id)).toBeVisible({ timeout: 10000 });
    await page.getByRole('button', { name: 'Activity', exact: true }).click();
    await expect(page.getByText('added sub-item')).toBeVisible({ timeout: 10000 });

    // Verify parent1 removed child and recorded event
    await page.goto(`/d/projects/${testProject.key}/items/${parent1.item_number}`);
    await expect(page.locator('#sub-items-section').getByText(child.display_id)).toHaveCount(0);
    await page.getByRole('button', { name: 'Activity', exact: true }).click();
    await expect(page.getByText('removed sub-item')).toBeVisible({ timeout: 10000 });

    // Verify child recorded parent change event
    await page.goto(`/d/projects/${testProject.key}/items/${child.item_number}`);
    await page.getByRole('button', { name: 'Activity', exact: true }).click();
    await expect(page.getByText('changed parent')).toBeVisible({ timeout: 10000 });
  });

  test('drag-and-drop reorder persists and unlink leaves child standalone', async ({ request, testUser, testProject, page }) => {
    await dismissWelcome(request, testUser.token);

    const parent = await api.createWorkItem(request, testUser.token, testProject.key, {
      title: 'Reorder parent',
      type: 'epic',
    });
    const child1 = await api.createSubItem(request, testUser.token, testProject.key, parent.item_number, {
      title: 'First child',
    });
    const child2 = await api.createSubItem(request, testUser.token, testProject.key, parent.item_number, {
      title: 'Second child',
    });

    await page.goto(`/d/projects/${testProject.key}/items/${parent.item_number}`);
    const subItemsSection = page.locator('#sub-items-section');
    const rows = subItemsSection.locator('[draggable="true"]');
    await expect(rows).toHaveCount(2, { timeout: 10000 });
    await expect(rows.nth(0)).toContainText(child1.display_id);
    await expect(rows.nth(1)).toContainText(child2.display_id);

    // Drag second row onto first row and wait for reorder persistence
    const reorderResp = page.waitForResponse(
      (res) => res.url().includes('/sub-items/reorder') && res.request().method() === 'PATCH' && res.ok(),
    );
    await rows.nth(1).dragTo(rows.nth(0));
    await reorderResp;

    await expect(rows.nth(0)).toContainText(child2.display_id);
    await expect(rows.nth(1)).toContainText(child1.display_id);

    // Reload to verify persisted order
    await page.reload();
    await expect(rows).toHaveCount(2, { timeout: 10000 });
    await expect(rows.nth(0)).toContainText(child2.display_id);
    await expect(rows.nth(1)).toContainText(child1.display_id);

    // Unlink child2 and verify it remains accessible as standalone top-level item
    const secondChildRow = subItemsSection.locator('[draggable="true"]', { hasText: child2.display_id });
    await secondChildRow.hover();
    await secondChildRow.getByRole('button', { name: 'Unlink', exact: true }).click();
    await expect(subItemsSection.getByText(child2.display_id)).toHaveCount(0, { timeout: 10000 });

    await page.goto(`/d/projects/${testProject.key}/items/${child2.item_number}`);
    await expect(page.getByRole('heading', { name: 'Second child', exact: true })).toBeVisible({ timeout: 10000 });
    await expect(page.getByRole('navigation', { name: 'Parent' })).toHaveCount(0);
  });

  test('hierarchy filters, search qualifiers, and saved search round-trip', async ({ request, testUser, testProject, page }) => {
    await dismissWelcome(request, testUser.token);

    await api.createWorkItem(request, testUser.token, testProject.key, {
      title: 'Standalone task',
      type: 'task',
    });
    const parent = await api.createWorkItem(request, testUser.token, testProject.key, {
      title: 'Parent with children',
      type: 'epic',
    });
    await api.createSubItem(request, testUser.token, testProject.key, parent.item_number, {
      title: 'Nested sub-item',
    });

    await page.goto(`/d/projects/${testProject.key}/items`);
    const table = page.getByRole('table');
    await expect(table).toBeVisible({ timeout: 10000 });
    await expect(table.getByText('Standalone task')).toBeVisible({ timeout: 10000 });
    await expect(table.getByText('Parent with children')).toBeVisible();
    await expect(table.getByText('Nested sub-item')).toBeVisible();

    // Filter by Top-level only + Has sub-items
    const filterBar = page.getByTestId('desktop-filter-bar');
    await filterBar.getByRole('button', { name: 'Hierarchy', exact: true }).click();
    await filterBar.getByLabel('Top-level only', { exact: true }).check();
    await filterBar.getByLabel('Has sub-items', { exact: true }).check();
    await filterBar.getByRole('button', { name: /Hierarchy/ }).click();

    await expect(page).toHaveURL(/hierarchy=/, { timeout: 10000 });
    await expect(table.getByText('Parent with children')).toBeVisible({ timeout: 10000 });
    await expect(table.getByText('Standalone task')).toHaveCount(0);
    await expect(table.getByText('Nested sub-item')).toHaveCount(0);

    // Save as a Saved Search
    await page.locator('button[aria-label="Save current filters"]').first().click();
    const saveDialog = page.getByRole('dialog');
    await expect(saveDialog).toBeVisible({ timeout: 5000 });
    await expect(saveDialog.getByRole('heading', { name: 'Save Search', exact: true })).toBeVisible();
    await saveDialog.getByPlaceholder('e.g. My open bugs').fill('Top Parents');
    await saveDialog.getByRole('button', { name: 'Save Search', exact: true }).click();
    await expect(saveDialog).not.toBeVisible({ timeout: 5000 });

    // Clear filters, wait for debounced view state persistence, reload page, and re-select Saved Search
    const clearStateResp = page.waitForResponse(
      (res) => res.url().includes('workitem_view_state') && res.request().method() === 'PUT' && res.ok(),
    );
    await page.locator('button[aria-label="Clear all filters"]').first().click();
    await clearStateResp;
    await expect(table.getByText('Standalone task')).toBeVisible({ timeout: 10000 });
    await expect(table.getByText('Nested sub-item')).toBeVisible();

    await page.reload();
    await expect(table).toBeVisible({ timeout: 10000 });

    const selectorBtn = filterBar.locator('[class*="relative"]').filter({ has: page.locator('svg.lucide-chevron-down') }).first();
    await selectorBtn.click();
    await page.getByRole('button', { name: 'Top Parents', exact: true }).click();

    await expect(page).toHaveURL(/hierarchy=/, { timeout: 10000 });
    await expect(table.getByText('Parent with children')).toBeVisible({ timeout: 10000 });
    await expect(table.getByText('Standalone task')).toHaveCount(0);
    await expect(table.getByText('Nested sub-item')).toHaveCount(0);

    // Clear filters and test search qualifiers parent:<DISPLAY_ID> and -has:parent
    await page.locator('button[aria-label="Clear all filters"]').first().click();
    await expect(table.getByText('Standalone task')).toBeVisible({ timeout: 10000 });

    const searchInput = page.getByPlaceholder('Search items... ( / )').first();
    await searchInput.fill(`parent:${parent.display_id}`);
    await expect(table.getByText('Nested sub-item')).toBeVisible({ timeout: 10000 });
    await expect(table.getByText('Parent with children')).toHaveCount(0);
    await expect(table.getByText('Standalone task')).toHaveCount(0);

    await searchInput.fill('-has:parent');
    await expect(table.getByText('Parent with children')).toBeVisible({ timeout: 10000 });
    await expect(table.getByText('Standalone task')).toBeVisible();
    await expect(table.getByText('Nested sub-item')).toHaveCount(0);
  });
});
