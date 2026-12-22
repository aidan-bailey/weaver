import { randomUUID } from 'crypto';
import { test, expect } from '../../lib/fixtures';
import * as api from '../../lib/api';
import type { Locator, Page } from '@playwright/test';

// A project's Workflows and Milestones pages on a phone: a long name slid the page sideways and its dialogs off
// the screen, and rows built for a wide window cut their text to a few letters (ADEVT-1808).

const WIDTH = 390;

/** How far the window can pan sideways. */
const sidewaysRange = (page: Page) =>
  page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);

const box = async (target: Locator) => (await target.boundingBox())!;

/** A workflow with one transition, and a name as long as a team might give it. */
const longWorkflow = () => ({
  name: `Hardware returns and warranty replacement ${randomUUID().slice(0, 8)}`,
  statuses: [
    { name: 'open', display_name: 'Open', category: 'todo', position: 0 },
    { name: 'in_progress', display_name: 'In Progress', category: 'in_progress', position: 1 },
    { name: 'in_review', display_name: 'In Review', category: 'in_progress', position: 2 },
  ],
  transitions: [{ from_status: 'in_progress', to_status: 'in_review', name: 'Submit for Review' }],
});

test.describe('Workflows and milestones on a phone', () => {
  test.use({ viewport: { width: WIDTH, height: 844 } });

  test('long names keep the Workflows page, its SLA button and the timezone on the screen', async ({ page, request, testUser, testProject }) => {
    const workflow = await api.createProjectWorkflow(request, testUser.token, testProject.key, longWorkflow());
    await api.setProjectTypeWorkflow(request, testUser.token, testProject.key, 'task', workflow.id);
    const list = await api.createEscalationList(request, testUser.token, testProject.key, {
      name: 'Customer-facing incidents outside business hours',
      levels: [{ threshold_pct: 50, user_ids: [testUser.id] }],
    });
    await api.setEscalationMapping(request, testUser.token, testProject.key, 'task', list.id);

    await page.goto(`/d/projects/${testProject.key}/workflows`);
    const task = page.getByRole('combobox').filter({ hasText: workflow.name }).first();
    await expect(task).toHaveValue(workflow.id, { timeout: 15000 });
    expect(await sidewaysRange(page)).toBeLessThanOrEqual(0);

    await page.getByRole('button', { name: 'Escalation', exact: true }).click();
    await expect(page.getByRole('combobox').filter({ hasText: list.name }).first()).toHaveValue(list.id);
    expect(await sidewaysRange(page)).toBeLessThanOrEqual(0);

    // the business hours' timezone has room for its whole name
    const timezone = page.getByText('Timezone', { exact: true }).locator('..').getByRole('button').first();
    const zone = 'America/North_Dakota/New_Salem';
    await timezone.click();
    await page.getByPlaceholder('Search timezones...').fill(zone);
    await page.getByRole('listitem').getByRole('button', { name: zone, exact: true }).click();
    await expect(timezone).toHaveText(zone);
    expect(await timezone.evaluate((el) => el.scrollWidth <= el.clientWidth + 1), 'the timezone is not cut').toBe(true);

    // the button at the end of the row opens a dialog whose Save can be pressed
    await page.getByRole('button', { name: 'Configure SLA', exact: true }).first().click();
    const save = await box(page.getByRole('dialog').getByRole('button', { name: 'Save', exact: true }));
    expect(save.x).toBeGreaterThanOrEqual(0);
    expect(save.x + save.width).toBeLessThanOrEqual(WIDTH);
  });

  test('a transition shows both statuses above its label, and a refused save says so beside the buttons', async ({ page, request, testUser, testProject }) => {
    const workflow = await api.createProjectWorkflow(request, testUser.token, testProject.key, longWorkflow());
    await page.goto(`/d/projects/${testProject.key}/workflows`);
    await page.getByRole('button', { name: `Edit ${workflow.name}`, exact: true }).click();
    const dialog = page.getByRole('dialog');
    const label = dialog.getByPlaceholder('Label', { exact: true });
    await expect(label).toHaveValue('Submit for Review', { timeout: 15000 });

    const statuses = label.locator('..').getByRole('combobox');
    const from = await box(statuses.first());
    const to = await box(statuses.last());
    expect(to.y).toBe(from.y);
    expect((await box(label)).y).toBeGreaterThanOrEqual(from.y + from.height);
    // on a line of their own each has 127 px; sharing it with the label left them 71
    expect(from.width).toBeGreaterThanOrEqual(115);
    expect(to.width).toBeGreaterThanOrEqual(115);
    await expect(statuses.first()).toHaveAccessibleName('From status');
    await expect(statuses.last()).toHaveAccessibleName('To status');

    const refusal = 'A workflow with this name already exists.';
    await page.route(`**/projects/${testProject.key}/workflows/${workflow.id}`, (route) =>
      route.request().method() === 'GET'
        ? route.fallback()
        : route.fulfill({ status: 409, json: { error: { code: 'CONFLICT', message: refusal } } }));
    await dialog.getByRole('button', { name: 'Save', exact: true }).click();
    await expect(dialog.getByText(refusal, { exact: true })).toBeInViewport({ ratio: 1 });
  });

  test('a milestone with long hours keeps its time line inside its card', async ({ page, request, testUser, testProject }) => {
    const milestone = await api.createMilestone(request, testUser.token, testProject.key, { name: 'Autumn release' });
    const item = await api.createWorkItem(request, testUser.token, testProject.key, { title: 'Long work', type: 'task' });
    await api.updateWorkItem(request, testUser.token, testProject.key, item.item_number, {
      milestone_id: milestone.id,
      estimated_seconds: 450_000,
    });
    await api.createTimeEntry(request, testUser.token, testProject.key, item.item_number, {
      started_at: new Date().toISOString(),
      duration_seconds: 999_900,
    });

    await page.goto(`/d/projects/${testProject.key}/milestones`);
    const card = page.getByRole('link').filter({ hasText: milestone.name });
    const share = card.getByText('100%', { exact: true });
    await expect(share).toBeVisible({ timeout: 15000 });
    const cardBox = await box(card);
    const shareBox = await box(share);
    expect(shareBox.x + shareBox.width).toBeLessThanOrEqual(cardBox.x + cardBox.width);
    expect(await sidewaysRange(page)).toBeLessThanOrEqual(0);
  });
});
