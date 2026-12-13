import type { Page } from '@playwright/test';
import { test, expect } from '../../lib/fixtures';
import * as api from '../../lib/api';

// A workflow may rename a status whose key the app translates (Dev Workflow's
// "Implement" on in_progress). The page shows the workflow's name, not the
// translation; a status left at its default English label is still translated.
// Data is set up through the API; only the pages are under test.

/** A status column of the board, named by its heading. */
const column = (page: Page, name: string) => page.getByRole('region', { name, exact: true });

/** The item page's status select: the only one offering an in-progress status. */
const statusSelect = (page: Page) =>
  page.locator('select').filter({ has: page.locator('option[value="in_progress"]') }).filter({ visible: true }).first();

test.describe('Status display names', () => {
  test("a workflow's own name for a translated status shows on the board and the item page", async ({ page, request, testUser, testProject }) => {
    const wf = await api.createProjectWorkflow(request, testUser.token, testProject.key, {
      name: 'Renamed Statuses',
      statuses: [
        { name: 'open', display_name: 'Open', category: 'todo', position: 0 },
        { name: 'in_progress', display_name: 'Implement', category: 'in_progress', position: 1 },
        { name: 'in_review', display_name: 'Review', category: 'in_progress', position: 2 },
        { name: 'done', display_name: 'Done', category: 'done', position: 3 },
      ],
      transitions: [
        { from_status: 'open', to_status: 'in_progress' },
        { from_status: 'in_progress', to_status: 'in_review' },
        { from_status: 'in_review', to_status: 'done' },
      ],
    });
    await api.setProjectTypeWorkflow(request, testUser.token, testProject.key, 'task', wf.id);
    await api.setProjectDefaultWorkflow(request, testUser.token, testProject.key, wf.id);
    const item = await api.createWorkItem(request, testUser.token, testProject.key, { title: 'Renamed status item', type: 'task' });
    await api.updateWorkItem(request, testUser.token, testProject.key, item.item_number, { status: 'in_progress' });

    await page.goto(`/d/projects/${testProject.key}/items?view=board`);
    await expect(column(page, 'Implement')).toBeVisible({ timeout: 10000 });
    await expect(column(page, 'Review')).toBeVisible();
    await expect(column(page, 'Open')).toBeVisible();
    // The columns all come from the one workflow response, so the translated names are absent, not still loading.
    await expect(column(page, 'In Progress')).toHaveCount(0);
    await expect(column(page, 'In Review')).toHaveCount(0);
    await expect(column(page, 'Implement').locator('div[draggable]').filter({ hasText: 'Renamed status item' })).toBeVisible();

    await page.goto(`/d/projects/${testProject.key}/items/${item.item_number}`);
    await expect(statusSelect(page)).toHaveValue('in_progress', { timeout: 10000 });
    await expect(statusSelect(page).locator('option[value="in_progress"]')).toHaveText('Implement');
    await expect(statusSelect(page).locator('option[value="in_review"]')).toHaveText('Review');
  });
});
