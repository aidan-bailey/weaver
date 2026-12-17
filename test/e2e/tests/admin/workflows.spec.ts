import { test as base, expect } from '../../lib/fixtures';
import { getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';
import { withCleanup } from '../../lib/cleanup';
import { randomUUID } from 'crypto';

// Admin context — workflow management requires admin role
const test = base.extend({
  storageState: async ({}, use) => {
    const adminToken = getAdminToken();
    const state = {
      cookies: [],
      origins: [
        {
          origin: process.env.BASE_URL || 'http://localhost:5173',
          localStorage: [{ name: 'weaver_token', value: adminToken }],
        },
      ],
    };
    await use(state as any);
  },
});

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';

test.describe.configure({ mode: 'serial' });

test.describe('Admin Workflows API', () => {
  let createdWorkflowId: string;

  test('list system workflows via /admin/workflows', async ({ request }) => {
    const adminToken = getAdminToken();
    const workflows = await api.listWorkflows(request, adminToken);

    // Default seeded workflows should exist
    expect(workflows.length).toBeGreaterThanOrEqual(2);

    const names = workflows.map((w) => w.name);
    expect(names).toContain('Task Workflow');
    expect(names).toContain('Ticket Workflow');
  });

  test('get workflow detail via /admin/workflows/:id', async ({ request }) => {
    const adminToken = getAdminToken();
    const workflows = await api.listWorkflows(request, adminToken);
    const taskWorkflow = workflows.find((w) => w.name === 'Task Workflow');
    expect(taskWorkflow).toBeTruthy();

    const detail = await api.getWorkflow(request, adminToken, taskWorkflow!.id);
    expect(detail.name).toBe('Task Workflow');
    expect(detail.statuses.length).toBeGreaterThan(0);
    expect(detail.transitions.length).toBeGreaterThan(0);
  });

  test('list system statuses via /admin/workflows/statuses', async ({ request }) => {
    const adminToken = getAdminToken();
    const statuses = await api.listSystemStatuses(request, adminToken);

    expect(statuses.length).toBeGreaterThan(0);
    // All statuses should have a category
    for (const s of statuses) {
      expect(['todo', 'in_progress', 'done', 'cancelled']).toContain(s.category);
    }
  });

  test('get transitions map via /admin/workflows/:id/transitions', async ({ request }) => {
    const adminToken = getAdminToken();
    const workflows = await api.listWorkflows(request, adminToken);
    const taskWorkflow = workflows.find((w) => w.name === 'Task Workflow');

    const transitions = await api.getTransitionsMap(request, adminToken, taskWorkflow!.id);
    // Should be an object with status names as keys
    expect(typeof transitions).toBe('object');
    expect(Object.keys(transitions).length).toBeGreaterThan(0);
  });

  test('non-admin user gets 403 on /admin/workflows', async ({ request }) => {
    const adminToken = getAdminToken();
    const uniqueId = Date.now().toString(36).slice(-6);
    const email = `e2e-wf-${uniqueId}@test.local`;

    // Create a regular (non-admin) user
    const created = await api.createUser(request, adminToken, email, `WF User ${uniqueId}`);
    const tempLogin = await api.login(request, email, created.temporary_password);
    await api.changePassword(request, tempLogin.token, created.temporary_password, 'TestPass123!');
    const userLogin = await api.login(request, email, 'TestPass123!');

    // Try to list workflows as non-admin — should get 403
    const res = await request.get(`${BASE_URL}/api/v1/admin/workflows`, {
      headers: { Authorization: `Bearer ${userLogin.token}` },
    });
    expect(res.status()).toBe(403);

    // Cleanup
    await api.deactivateUser(request, adminToken, userLogin.user.id).catch(() => {});
  });

  test('old /workflows path returns 404', async ({ request }) => {
    const adminToken = getAdminToken();
    const res = await request.get(`${BASE_URL}/api/v1/workflows`, {
      headers: { Authorization: `Bearer ${adminToken}` },
    });
    // The old path should no longer work
    expect([404, 405]).toContain(res.status());
  });
});

// The two agent settings of a workflow (ADEVT-1465) through the system editor. Each test makes a workflow of its
// own through the API, so the built-in ones stay as they are.
test.describe('Admin workflow editor: agent settings', () => {
  const STATUSES = [
    { name: 'open', display_name: 'Open', category: 'todo', position: 0 },
    { name: 'review', display_name: 'Review', category: 'in_progress', position: 1 },
    { name: 'done', display_name: 'Done', category: 'done', position: 2 },
  ];
  const TRANSITIONS = [
    { from_status: 'open', to_status: 'review' },
    { from_status: 'review', to_status: 'done' },
  ];
  const MERGED_LABEL = 'When a pull request merges, move the item to';

  async function withWorkflow(
    request: Parameters<typeof api.createWorkflow>[0],
    extra: Partial<api.CreateWorkflowInput>,
    body: (wf: { id: string; name: string }) => Promise<void>,
  ) {
    const adminToken = getAdminToken();
    const wf = await api.createWorkflow(request, adminToken, {
      name: `E2E Agent Settings ${randomUUID().slice(0, 8)}`,
      statuses: STATUSES,
      transitions: TRANSITIONS,
      ...extra,
    });
    try {
      await body(wf);
    } finally {
      await api.deleteWorkflow(request, adminToken, wf.id);
    }
  }

  test('the switch and the merged status save, survive a reload, and clear', async ({ page, request }) => {
    await withWorkflow(request, {}, async (wf) => {
      const adminToken = getAdminToken();
      const dialog = page.getByRole('dialog');
      const agentSwitch = dialog.getByRole('switch', { name: 'Agent sessions move items', exact: true });
      const merged = dialog.getByRole('combobox', { name: MERGED_LABEL, exact: true });
      const open = async () => {
        await page.getByRole('button', { name: `Edit ${wf.name}`, exact: true }).click();
        await expect(dialog.getByRole('heading', { name: 'Edit Workflow', exact: true })).toBeVisible();
      };

      // A new workflow starts with both off.
      await page.goto(`${BASE_URL}/admin/workflows`);
      await open();
      await expect(agentSwitch).toHaveAttribute('aria-checked', 'false');
      await expect(merged).toHaveValue('');
      await expect(merged.locator('option').first()).toHaveText('None');

      // Turn the switch on, choose Done, save.
      await agentSwitch.click();
      await expect(agentSwitch).toHaveAttribute('aria-checked', 'true');
      await merged.selectOption({ label: 'Done' });
      await dialog.getByRole('button', { name: 'Save', exact: true }).click();
      await expect(dialog).toBeHidden();
      expect(await api.getWorkflow(request, adminToken, wf.id)).toMatchObject({ agent_moves_items: true, merged_status: 'done' });

      // Both are still set after a reload.
      await page.reload();
      await open();
      await expect(agentSwitch).toHaveAttribute('aria-checked', 'true');
      await expect(merged).toHaveValue('done');

      // None and off clear them, and the clear reaches the server: an absent field would have kept the stored value.
      await merged.selectOption({ label: 'None' });
      await agentSwitch.click();
      await expect(agentSwitch).toHaveAttribute('aria-checked', 'false');
      await dialog.getByRole('button', { name: 'Save', exact: true }).click();
      await expect(dialog).toBeHidden();
      expect(await api.getWorkflow(request, adminToken, wf.id)).toMatchObject({ agent_moves_items: false, merged_status: null });

      await page.reload();
      await open();
      await expect(agentSwitch).toHaveAttribute('aria-checked', 'false');
      await expect(merged).toHaveValue('');
    });
  });

  test('removing the merged status from the form sets the select back to None', async ({ page, request }) => {
    await withWorkflow(request, { merged_status: 'done' }, async (wf) => {
      await page.goto(`${BASE_URL}/admin/workflows`);
      await page.getByRole('button', { name: `Edit ${wf.name}`, exact: true }).click();
      const dialog = page.getByRole('dialog');
      await expect(dialog.getByRole('heading', { name: 'Edit Workflow', exact: true })).toBeVisible();
      const merged = dialog.getByRole('combobox', { name: MERGED_LABEL, exact: true });
      await expect(merged).toHaveValue('done');

      // Removing another status leaves the choice alone; removing the chosen one cannot keep it.
      await dialog.getByRole('button', { name: 'Remove review', exact: true }).click();
      await expect(merged).toHaveValue('done');
      await dialog.getByRole('button', { name: 'Remove done', exact: true }).click();
      await expect(merged).toHaveValue('');
      await expect(merged.locator('option')).toHaveCount(2); // None and Open
    });
  });

  test('a stored merged status the workflow lacks shows as an unknown option, and a real one saves over it', async ({ page, request }) => {
    await withWorkflow(request, { merged_status: 'done' }, async (wf) => {
      // The API refuses every write that leaves the merged status naming none of the workflow's statuses, so no
      // route stores one: the editor's read of the workflow is rewritten to name a status it lacks.
      const isWorkflow = (url: URL) => url.pathname === `/api/v1/admin/workflows/${wf.id}`;
      await page.route(isWorkflow, async (route) => {
        if (route.request().method() !== 'GET') return route.continue();
        const response = await route.fetch();
        const body = await response.json();
        body.data.merged_status = 'shipped';
        await route.fulfill({ response, json: body });
      });
      await withCleanup(
        'unknown merged status',
        async () => {
          await page.goto(`${BASE_URL}/admin/workflows`);
          await page.getByRole('button', { name: `Edit ${wf.name}`, exact: true }).click();
          const dialog = page.getByRole('dialog');
          await expect(dialog.getByRole('heading', { name: 'Edit Workflow', exact: true })).toBeVisible();
          const merged = dialog.getByRole('combobox', { name: MERGED_LABEL, exact: true });
          await expect(merged).toHaveValue('shipped');
          await expect(merged.locator('option:checked')).toHaveText('shipped (unknown status)');
          await expect(merged.locator('option')).toHaveCount(5); // None, the unknown one, Open, Review and Done

          await merged.selectOption({ label: 'Review' });
          await expect(merged).toHaveValue('review');
          const saved = page.waitForResponse((r) => r.request().method() === 'PATCH' && isWorkflow(new URL(r.url())));
          await dialog.getByRole('button', { name: 'Save', exact: true }).click();
          expect((await saved).ok()).toBe(true);
          await expect(dialog).toBeHidden();
          expect(await api.getWorkflow(request, getAdminToken(), wf.id)).toMatchObject({ merged_status: 'review' });
        },
        // The save's refetch can still be in the handler: waiting for it keeps its fulfil from landing on a closed page.
        () => page.unrouteAll({ behavior: 'wait' }),
      );
    });
  });
});
