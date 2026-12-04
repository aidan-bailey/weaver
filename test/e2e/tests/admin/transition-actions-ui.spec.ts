import { randomUUID } from 'crypto';
import { test as base, expect, getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';
import type { APIRequestContext, Locator, Page } from '@playwright/test';

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';

// Admin context: the agentic actions page is admin-only.
const adminTest = base.extend({
  storageState: async ({}, use) => {
    const adminToken = getAdminToken();
    const state = {
      cookies: [],
      origins: [
        {
          origin: BASE_URL,
          localStorage: [{ name: 'weaver_token', value: adminToken }],
        },
      ],
    };
    await use(state as any);
  },
});

const STATUSES = [
  { name: 'open', display_name: 'Open', category: 'todo', position: 0 },
  { name: 'in_progress', display_name: 'In Progress', category: 'in_progress', position: 1 },
  { name: 'in_review', display_name: 'In Review', category: 'in_progress', position: 2 },
  { name: 'done', display_name: 'Done', category: 'done', position: 3 },
];

async function createExampleWorkflow(request: APIRequestContext) {
  const adminToken = getAdminToken();
  const created = await api.createWorkflow(request, adminToken, {
    name: `E2E Agentic UI ${randomUUID().slice(0, 8)}`,
    statuses: STATUSES,
    transitions: [
      { from_status: 'open', to_status: 'in_progress', name: 'Start Work' },
      { from_status: 'in_progress', to_status: 'in_review', name: 'Submit for Review' },
      { from_status: 'in_review', to_status: 'done', name: 'Approve' },
    ],
  });
  return api.getWorkflow(request, adminToken, created.id);
}

function tid(wf: api.WorkflowDetail, from: string, to: string): string {
  const t = wf.transitions.find((x) => x.from_status === from && x.to_status === to);
  if (!t) throw new Error(`no transition ${from} -> ${to}`);
  return t.id;
}

function section(page: Page, from: string, to: string): Locator {
  return page.getByRole('region', { name: `${from} → ${to}`, exact: true });
}

async function expand(s: Locator) {
  await s.locator('button[aria-expanded]').click();
}

adminTest("admin opens a workflow's agentic actions and sees every transition with its count", async ({ page, request }) => {
  const adminToken = getAdminToken();
  const wf = await createExampleWorkflow(request);
  try {
    await api.createTransitionAction(request, adminToken, wf.id, tid(wf, 'open', 'in_progress'), {
      action_type: 'start_session',
      prompt: 'Start {{display_id}}',
      session_policy: 'new',
    });

    await page.goto(`${BASE_URL}/admin/workflows`);
    await page.getByRole('link', { name: `Agentic actions for ${wf.name}`, exact: true }).click();
    await expect(page).toHaveURL(new RegExp(`/admin/workflows/${wf.id}/actions$`));
    await expect(page.getByRole('heading', { name: `Agentic actions — ${wf.name}`, exact: true })).toBeVisible();

    await expect(section(page, 'Open', 'In Progress')).toContainText('1 action');
    await expect(section(page, 'In Progress', 'In Review')).toContainText('0 actions');
    await expect(section(page, 'In Review', 'Done')).toContainText('0 actions');

    const s = section(page, 'Open', 'In Progress');
    await expand(s);
    await expect(s.getByRole('listitem')).toHaveCount(1);
    await expect(s.getByRole('listitem').first()).toContainText('Start session');
    await expect(s.getByRole('listitem').first()).toContainText('Start {{display_id}}');

    const empty = section(page, 'In Review', 'Done');
    await expand(empty);
    await expect(empty.getByText('No actions on this transition yet.')).toBeVisible();
  } finally {
    await api.deleteWorkflow(request, adminToken, wf.id);
  }
});

adminTest('an unknown workflow shows an error instead of a spinner', async ({ page }) => {
  await page.goto(`${BASE_URL}/admin/workflows/${randomUUID()}/actions`);
  await expect(page.getByText("Couldn't load this workflow.")).toBeVisible();
});

base('a non-admin is sent away from the agentic actions page', async ({ page }) => {
  await page.goto(`${BASE_URL}/admin/workflows/${randomUUID()}/actions`);
  await expect(page).toHaveURL(/\/projects/);
  await expect(page.getByRole('heading', { name: /^Agentic actions/ })).toHaveCount(0);
});
