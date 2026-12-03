import type { APIRequestContext, Page } from '@playwright/test';
import { test, expect } from '../../lib/fixtures';
import * as api from '../../lib/api';

// Dragging a card between the project board's status columns: allowed and
// refused drops, the sub-item done rule and the start-blocked confirm. Data is
// set up through the API; only the drag goes through the page.

async function setStatus(request: APIRequestContext, token: string, projectKey: string, itemNumber: number, steps: string[]) {
  for (const status of steps) {
    await api.updateWorkItem(request, token, projectKey, itemNumber, { status });
  }
}

const statusOf = async (request: APIRequestContext, token: string, projectKey: string, itemNumber: number) =>
  (await api.getWorkItem(request, token, projectKey, itemNumber)).status;

/** A status column of the board, named by its heading. */
const column = (page: Page, name: string) => page.getByRole('region', { name, exact: true });

/** The draggable card titled `title` inside a column. */
const card = (page: Page, columnName: string, title: string) =>
  column(page, columnName).locator('[draggable="true"]').filter({ hasText: title });

const count = (page: Page, columnName: string) => column(page, columnName).locator('h3 + span');

async function openBoard(page: Page, projectKey: string) {
  await page.goto(`/d/projects/${projectKey}/items?view=board`);
  await expect(column(page, 'Open')).toBeVisible({ timeout: 10000 });
}

test.describe('Board drag and drop', () => {
  test('a drop on an allowed column moves the card and updates the counts', async ({ request, testUser, testProject, page }) => {
    await api.setPreference(request, testUser.token, 'welcome_dismissed', true);
    const item = await api.createWorkItem(request, testUser.token, testProject.key, { title: 'Drag me forward', type: 'task' });
    await setStatus(request, testUser.token, testProject.key, item.item_number, ['open']);

    await openBoard(page, testProject.key);
    await expect(card(page, 'Open', 'Drag me forward')).toBeVisible({ timeout: 10000 });
    await expect(count(page, 'Open')).toHaveText('1');
    await expect(count(page, 'In Progress')).toHaveText('0');

    await card(page, 'Open', 'Drag me forward').dragTo(column(page, 'In Progress'));

    await expect(card(page, 'In Progress', 'Drag me forward')).toBeVisible({ timeout: 10000 });
    await expect(card(page, 'Open', 'Drag me forward')).toHaveCount(0);
    await expect(count(page, 'Open')).toHaveText('0');
    await expect(count(page, 'In Progress')).toHaveText('1');
    expect(await statusOf(request, testUser.token, testProject.key, item.item_number)).toBe('in_progress');
  });

  test('a drop on a column the workflow does not allow leaves the card in place', async ({ request, testUser, testProject, page }) => {
    await api.setPreference(request, testUser.token, 'welcome_dismissed', true);
    const item = await api.createWorkItem(request, testUser.token, testProject.key, { title: 'Stay in open', type: 'task' });
    await setStatus(request, testUser.token, testProject.key, item.item_number, ['open']);

    await openBoard(page, testProject.key);
    await expect(card(page, 'Open', 'Stay in open')).toBeVisible({ timeout: 10000 });

    // open -> in_review is not a transition of the Task Workflow.
    await card(page, 'Open', 'Stay in open').dragTo(column(page, 'In Review'));

    await expect(card(page, 'Open', 'Stay in open')).toBeVisible();
    await expect(count(page, 'In Review')).toHaveText('0');
    expect(await statusOf(request, testUser.token, testProject.key, item.item_number)).toBe('open');
  });

  test('a parent with incomplete sub-items cannot be dropped on a done column', async ({ request, testUser, testProject, page }) => {
    await api.setPreference(request, testUser.token, 'welcome_dismissed', true);
    const parent = await api.createWorkItem(request, testUser.token, testProject.key, { title: 'Gated parent', type: 'task' });
    await setStatus(request, testUser.token, testProject.key, parent.item_number, ['in_progress', 'in_review']);
    await api.createSubItem(request, testUser.token, testProject.key, parent.item_number, { title: 'Open sub-item' });

    await openBoard(page, testProject.key);
    await expect(card(page, 'In Review', 'Gated parent')).toBeVisible({ timeout: 10000 });

    await card(page, 'In Review', 'Gated parent').dragTo(column(page, 'Done'));

    await expect(card(page, 'In Review', 'Gated parent')).toBeVisible();
    await expect(count(page, 'Done')).toHaveText('0');
    expect(await statusOf(request, testUser.token, testProject.key, parent.item_number)).toBe('in_review');
  });

  test('dropping a blocked item on an in-progress column asks first, and Cancel leaves it in place', async ({ request, testUser, testProject, page }) => {
    await api.setPreference(request, testUser.token, 'welcome_dismissed', true);
    const blocker = await api.createWorkItem(request, testUser.token, testProject.key, { title: 'Drag blocker', type: 'task' });
    const blocked = await api.createWorkItem(request, testUser.token, testProject.key, { title: 'Drag blocked', type: 'task' });
    await api.createRelation(request, testUser.token, testProject.key, blocker.item_number, {
      target_display_id: blocked.display_id,
      relation_type: 'blocks',
    });
    await setStatus(request, testUser.token, testProject.key, blocked.item_number, ['open']);

    await openBoard(page, testProject.key);
    await expect(card(page, 'Open', 'Drag blocked')).toBeVisible({ timeout: 10000 });

    await card(page, 'Open', 'Drag blocked').dragTo(column(page, 'In Progress'));

    const dialog = page.getByRole('dialog');
    await expect(dialog.getByRole('heading', { name: 'Start a blocked item?', exact: true })).toBeVisible({ timeout: 5000 });
    await dialog.getByRole('button', { name: 'Cancel', exact: true }).click();
    await expect(dialog).toHaveCount(0);

    await expect(card(page, 'Open', 'Drag blocked')).toBeVisible();
    await expect(count(page, 'In Progress')).toHaveText('0');
    expect(await statusOf(request, testUser.token, testProject.key, blocked.item_number)).toBe('open');

    // Continue moves it.
    await card(page, 'Open', 'Drag blocked').dragTo(column(page, 'In Progress'));
    await dialog.getByRole('button', { name: 'Continue', exact: true }).click();
    await expect(card(page, 'In Progress', 'Drag blocked')).toBeVisible({ timeout: 10000 });
    expect(await statusOf(request, testUser.token, testProject.key, blocked.item_number)).toBe('in_progress');
  });
});
