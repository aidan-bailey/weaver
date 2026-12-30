import { randomUUID } from 'crypto';
import { test, expect, getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';
import type { Locator } from '@playwright/test';

// The workflow editors can create a status no workflow has and rename the
// statuses they pick (ADEVT-869). This spec lives under admin/ because a
// system workflow's new status joins every editor's pool while it exists.

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';

const adminTest = test.extend({
  storageState: async ({}, use) => {
    const state = {
      cookies: [],
      origins: [{ origin: BASE_URL, localStorage: [{ name: 'weaver_token', value: getAdminToken() }] }],
    };
    await use(state as any);
  },
});

/** A pool chip: its label, then its category as people read it, in brackets; a selected chip starts with a tick. */
function poolChip(dialog: Locator, label: string, category: string, pressed: boolean): Locator {
  return dialog.getByRole('button', { name: new RegExp(`^✓?\\s*${label}\\s*\\(${category}\\)$`), pressed });
}

function pick<T extends { name: string; display_name: string; category: string; position: number }>(statuses: T[]) {
  return statuses.map(({ name, display_name, category, position }) => ({ name, display_name, category, position }));
}

adminTest('the system editor creates a workflow with a new status and a renamed one', async ({ page, request }) => {
  const adminToken = getAdminToken();
  const id = randomUUID().replace(/-/g, '').slice(0, 8);
  const wfName = `E2E New Status ${id}`;
  try {
    await page.goto(`${BASE_URL}/admin/workflows`);
    await page.getByRole('button', { name: 'New Workflow', exact: true }).click();
    const dialog = page.getByRole('dialog');
    await expect(dialog.getByRole('heading', { name: 'Create Workflow', exact: true })).toBeVisible();
    await dialog.getByLabel('Workflow name', { exact: true }).fill(wfName);

    // a picked status gets a display-name box
    await poolChip(dialog, 'Open', 'To do', false).click();
    await dialog.getByLabel('Display name of open', { exact: true }).fill('Ready');

    // a name the pool already has is refused
    await dialog.getByLabel('Display name', { exact: true }).fill('Done');
    await dialog.getByRole('button', { name: 'Add status', exact: true }).click();
    await expect(dialog.getByText('done already exists; select it above.', { exact: true })).toBeVisible();
    await expect(dialog.getByLabel('Display name of done', { exact: true })).toHaveCount(0);
    // picking the chip it points to clears the refusal; the chip is put back for the rest of the test
    await poolChip(dialog, 'Done', 'Done', false).click();
    await expect(dialog.getByText('done already exists; select it above.', { exact: true })).toBeHidden();
    await poolChip(dialog, 'Done', 'Done', true).click();
    await expect(dialog.getByLabel('Display name of done', { exact: true })).toHaveCount(0);

    // a new status: its name follows the display name
    await dialog.getByLabel('Display name', { exact: true }).fill(`Triage ${id}`);
    await expect(dialog.getByLabel('Name', { exact: true })).toHaveValue(`triage_${id}`);
    await dialog.getByLabel('Category', { exact: true }).selectOption({ label: 'In progress' });
    await dialog.getByRole('button', { name: 'Add status', exact: true }).click();
    await expect(dialog.getByLabel(`Display name of triage_${id}`, { exact: true })).toHaveValue(`Triage ${id}`);
    await expect(dialog.getByLabel('Display name', { exact: true })).toHaveValue('');

    // a blank display name blocks the save
    await dialog.getByLabel('Display name of open', { exact: true }).fill('  ');
    await dialog.getByRole('button', { name: 'Create', exact: true }).click();
    await expect(dialog.getByText('Give open a display name.', { exact: true })).toBeVisible();
    await dialog.getByLabel('Display name of open', { exact: true }).fill('Ready');
    await dialog.getByRole('button', { name: 'Create', exact: true }).click();
    await expect(dialog).toBeHidden();

    const created = (await api.listWorkflows(request, adminToken)).find((w) => w.name === wfName);
    expect(created).toBeTruthy();
    const detail = await api.getWorkflow(request, adminToken, created!.id);
    expect(pick(detail.statuses)).toEqual([
      { name: 'open', display_name: 'Ready', category: 'todo', position: 0 },
      { name: `triage_${id}`, display_name: `Triage ${id}`, category: 'in_progress', position: 1 },
    ]);

    // the new status joins the pool; the built-in Open keeps its label
    const pool = await api.listSystemStatuses(request, adminToken);
    expect(pool.find((s) => s.name === `triage_${id}`)?.display_name).toBe(`Triage ${id}`);
    expect(pool.find((s) => s.name === 'open')?.display_name).toBe('Open');
  } finally {
    const leftover = (await api.listWorkflows(request, adminToken)).find((w) => w.name === wfName);
    if (leftover) await api.deleteWorkflow(request, adminToken, leftover.id);
  }
});

test('the project editor creates, renames and removes statuses', async ({ page, request, testUser, testProject }) => {
  const id = randomUUID().replace(/-/g, '').slice(0, 8);
  const wfName = `E2E Project Statuses ${id}`;
  const statusesOf = async () => {
    const wf = (await api.listProjectWorkflows(request, testUser.token, testProject.key)).find((w) => w.name === wfName);
    expect(wf).toBeTruthy();
    return pick(wf!.statuses);
  };
  try {
    await page.goto(`/d/projects/${testProject.key}/workflows`);
    await page.getByRole('button', { name: 'New Workflow', exact: true }).click();
    const dialog = page.getByRole('dialog');
    await expect(dialog.getByRole('heading', { name: 'Create Workflow', exact: true })).toBeVisible();
    await dialog.getByLabel('Workflow name', { exact: true }).fill(wfName);

    // a picked status can be removed from its row
    await poolChip(dialog, 'Open', 'To do', false).click();
    await poolChip(dialog, 'Done', 'Done', false).click();
    await dialog.getByRole('button', { name: 'Remove done', exact: true }).click();
    await expect(poolChip(dialog, 'Done', 'Done', false)).toBeVisible();
    await expect(dialog.getByLabel('Display name of done', { exact: true })).toHaveCount(0);

    // a name of the longest length wraps in its row instead of being cut off
    const longName = `long_${id}_`.padEnd(50, 'x');
    await dialog.getByLabel('Display name', { exact: true }).fill(`Long ${id}`);
    await dialog.getByLabel('Name', { exact: true }).fill(longName);
    await dialog.getByRole('button', { name: 'Add status', exact: true }).click();
    const longRow = dialog.getByRole('listitem').filter({ has: page.getByLabel(`Display name of ${longName}`, { exact: true }) });
    const longCode = longRow.locator('code');
    await expect(longCode).toHaveText(longName);
    expect(await longCode.evaluate((el) => el.scrollWidth <= el.clientWidth), 'the name is wrapped, not cut').toBe(true);
    await longRow.getByRole('button', { name: `Remove ${longName}`, exact: true }).click();
    await expect(longRow).toHaveCount(0);

    // a name typed by hand stays when the display name changes
    await dialog.getByLabel('Display name', { exact: true }).fill('Peer Review');
    await dialog.getByLabel('Name', { exact: true }).fill(`peer_${id}`);
    await dialog.getByLabel('Display name', { exact: true }).fill(`Peer Review ${id}`);
    await expect(dialog.getByLabel('Name', { exact: true })).toHaveValue(`peer_${id}`);
    await dialog.getByLabel('Category', { exact: true }).selectOption({ label: 'In progress' });
    await dialog.getByRole('button', { name: 'Add status', exact: true }).click();
    await dialog.getByRole('button', { name: 'Create', exact: true }).click();
    await expect(dialog).toBeHidden();
    expect(await statusesOf()).toEqual([
      { name: 'open', display_name: 'Open', category: 'todo', position: 0 },
      { name: `peer_${id}`, display_name: `Peer Review ${id}`, category: 'in_progress', position: 1 },
    ]);

    // a status the pool doesn't offer can be renamed when editing
    const edit = page.getByRole('button', { name: `Edit ${wfName}`, exact: true });
    await edit.click();
    await expect(dialog.getByRole('heading', { name: 'Edit Workflow', exact: true })).toBeVisible();
    const peer = dialog.getByLabel(`Display name of peer_${id}`, { exact: true });
    await expect(peer).toHaveValue(`Peer Review ${id}`);
    await peer.fill('Peer Check');
    await dialog.getByRole('button', { name: 'Save', exact: true }).click();
    await expect(dialog).toBeHidden();
    expect((await statusesOf())[1].display_name).toBe('Peer Check');

    // ... and removed
    await edit.click();
    await dialog.getByRole('button', { name: `Remove peer_${id}`, exact: true }).click();
    await dialog.getByRole('button', { name: 'Save', exact: true }).click();
    await expect(dialog).toBeHidden();
    expect(await statusesOf()).toEqual([{ name: 'open', display_name: 'Open', category: 'todo', position: 0 }]);
  } finally {
    // admin specs must not leave projects that sort before "UI Table Project"
    await api.deleteProject(request, testUser.token, testProject.key).catch(() => {});
  }
});
