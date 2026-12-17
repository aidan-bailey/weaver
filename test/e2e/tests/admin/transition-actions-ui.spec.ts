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

adminTest('admin disables, reorders and deletes actions, and the changes persist', async ({ page, request }) => {
  const adminToken = getAdminToken();
  const wf = await createExampleWorkflow(request);
  try {
    const transitionId = tid(wf, 'in_progress', 'in_review');
    const a1 = await api.createTransitionAction(request, adminToken, wf.id, transitionId, {
      action_type: 'prompt_session',
      prompt: 'First {{title}}',
      session_policy: 'reuse_or_new',
    });
    await api.createTransitionAction(request, adminToken, wf.id, transitionId, {
      action_type: 'prompt_session',
      prompt: 'Second {{title}}',
      session_policy: 'reuse_or_new',
    });

    await page.goto(`${BASE_URL}/admin/workflows/${wf.id}/actions`);
    const s = section(page, 'In Progress', 'In Review');
    await expand(s);
    const items = s.getByRole('listitem');
    await expect(items).toHaveText([/First/, /Second/]);

    await items.nth(0).getByRole('switch', { name: 'Enabled' }).click();
    await expect(items.nth(0).getByRole('switch', { name: 'Enabled' })).toHaveAttribute('aria-checked', 'false');
    await expect(items.nth(0)).toContainText('Off');

    await items.nth(1).getByRole('button', { name: 'Move up' }).click();
    await expect(items).toHaveText([/Second/, /First/]);
    await expect(items.nth(0).getByRole('button', { name: 'Move up' })).toBeDisabled();

    await items.nth(0).getByRole('button', { name: 'Delete action' }).click();
    const dialog = page.getByRole('dialog');
    await expect(dialog.getByRole('heading', { name: 'Delete action', exact: true })).toBeVisible();
    await dialog.getByRole('button', { name: 'Delete', exact: true }).click();
    await expect(dialog).toBeHidden();
    await expect(items).toHaveCount(1);

    await page.reload();
    await expand(s);
    await expect(s).toContainText('1 action');
    await expect(items).toHaveText([/First/]);
    await expect(items.nth(0).getByRole('switch', { name: 'Enabled' })).toHaveAttribute('aria-checked', 'false');

    const saved = await api.listTransitionActions(request, adminToken, wf.id, transitionId);
    expect(saved).toHaveLength(1);
    expect(saved[0]).toMatchObject({ id: a1.id, enabled: false });
  } finally {
    await api.deleteWorkflow(request, adminToken, wf.id);
  }
});

adminTest('admin sets up the three ADEVT-116 examples entirely through the UI', async ({ page, request }) => {
  const adminToken = getAdminToken();
  const wf = await createExampleWorkflow(request);
  try {
    await page.goto(`${BASE_URL}/admin/workflows/${wf.id}/actions`);
    const dialog = page.getByRole('dialog');

    // Open -> In Progress: start a new session
    const s1 = section(page, 'Open', 'In Progress');
    await expand(s1);
    await s1.getByRole('button', { name: 'Add action' }).click();
    await expect(dialog.getByRole('heading', { name: 'Add action', exact: true })).toBeVisible();
    await dialog.getByLabel('Action type', { exact: true }).selectOption('start_session');
    await dialog.getByLabel('Session policy', { exact: true }).selectOption('new');
    const prompt = dialog.getByRole('textbox', { name: 'Prompt', exact: true });
    await prompt.fill('Work on ');
    await dialog.getByRole('button', { name: 'Insert {{display_id}}', exact: true }).click();
    await page.keyboard.type(': ');
    await dialog.getByRole('button', { name: 'Insert {{title}}', exact: true }).click();
    await expect(prompt).toHaveValue('Work on {{display_id}}: {{title}}');
    await dialog.getByRole('checkbox', { name: 'Comments', exact: true }).check();
    await dialog.getByRole('checkbox', { name: 'Description', exact: true }).check();
    await dialog.getByRole('button', { name: 'Save', exact: true }).click();
    await expect(dialog).toBeHidden();
    await expect(s1).toContainText('1 action');

    // In Progress -> In Review: prompt the existing session
    const s2 = section(page, 'In Progress', 'In Review');
    await expand(s2);
    await s2.getByRole('button', { name: 'Add action' }).click();
    await dialog.getByLabel('Action type', { exact: true }).selectOption('prompt_session');
    await dialog.getByLabel('Session policy', { exact: true }).selectOption('reuse');
    await dialog
      .getByRole('textbox', { name: 'Prompt', exact: true })
      .fill('List a human review checklist for {{display_id}} and every assumption you made.');
    await dialog.getByRole('button', { name: 'Save', exact: true }).click();
    await expect(dialog).toBeHidden();
    await expect(s2).toContainText('1 action');

    // In Review -> Done: end the session after a final prompt
    const s3 = section(page, 'In Review', 'Done');
    await expand(s3);
    await s3.getByRole('button', { name: 'Add action' }).click();
    await dialog.getByLabel('Action type', { exact: true }).selectOption('end_session');
    await expect(dialog.getByLabel('Session policy', { exact: true }).locator('option')).toHaveText(['End']);
    await dialog
      .getByRole('textbox', { name: 'Final prompt (optional)', exact: true })
      .fill('Create follow-up items for any minor work left on {{display_id}}.');
    await dialog.getByRole('button', { name: 'Save', exact: true }).click();
    await expect(dialog).toBeHidden();
    await expect(s3).toContainText('1 action');

    await page.reload();
    await expect(s1).toContainText('1 action');
    await expect(s2).toContainText('1 action');
    await expect(s3).toContainText('1 action');

    const t1 = tid(wf, 'open', 'in_progress');
    const t2 = tid(wf, 'in_progress', 'in_review');
    const t3 = tid(wf, 'in_review', 'done');
    const a1 = await api.listTransitionActions(request, adminToken, wf.id, t1);
    const a2 = await api.listTransitionActions(request, adminToken, wf.id, t2);
    const a3 = await api.listTransitionActions(request, adminToken, wf.id, t3);
    expect(a1[0]).toMatchObject({
      action_type: 'start_session',
      session_policy: 'new',
      prompt: 'Work on {{display_id}}: {{title}}',
      context_fields: ['description', 'comments'],
      post_output_as_comment: true,
      enabled: true,
    });
    expect(a2[0]).toMatchObject({ action_type: 'prompt_session', session_policy: 'reuse' });
    expect(a3[0]).toMatchObject({
      action_type: 'end_session',
      session_policy: 'end',
      prompt: 'Create follow-up items for any minor work left on {{display_id}}.',
    });

    // Edit: switch the review prompt to reuse-or-new
    await expand(s2);
    await s2.getByRole('listitem').first().getByRole('button', { name: 'Edit action' }).click();
    await expect(dialog.getByRole('heading', { name: 'Edit action', exact: true })).toBeVisible();
    await dialog.getByLabel('Session policy', { exact: true }).selectOption('reuse_or_new');
    await dialog.getByRole('button', { name: 'Save', exact: true }).click();
    await expect(dialog).toBeHidden();
    await page.reload();
    const edited = await api.listTransitionActions(request, adminToken, wf.id, t2);
    expect(edited[0]).toMatchObject({ session_policy: 'reuse_or_new' });
  } finally {
    await api.deleteWorkflow(request, adminToken, wf.id);
  }
});

adminTest('the action form enforces the type, policy and prompt rules', async ({ page, request }) => {
  const adminToken = getAdminToken();
  const wf = await createExampleWorkflow(request);
  try {
    const seeded = await api.createTransitionAction(request, adminToken, wf.id, tid(wf, 'open', 'in_progress'), {
      action_type: 'start_session',
      prompt: 'Seeded {{title}}',
      session_policy: 'new',
    });

    await page.goto(`${BASE_URL}/admin/workflows/${wf.id}/actions`);
    const s = section(page, 'In Progress', 'In Review');
    await expand(s);
    await s.getByRole('button', { name: 'Add action' }).click();
    const dialog = page.getByRole('dialog');
    const save = dialog.getByRole('button', { name: 'Save', exact: true });

    const type = dialog.getByLabel('Action type', { exact: true });
    const policy = dialog.getByLabel('Session policy', { exact: true });
    await expect(type).toHaveValue('start_session');
    await expect(policy).toHaveValue('reuse_or_new');
    await expect(policy.locator('option')).toHaveText(['New session', 'Reuse or new']);
    await policy.selectOption('new');
    await type.selectOption('prompt_session');
    await expect(policy.locator('option')).toHaveText(['Reuse session', 'Reuse or new']);
    await expect(policy).toHaveValue('reuse_or_new');
    await type.selectOption('end_session');
    await expect(policy.locator('option')).toHaveText(['End']);
    await expect(policy).toHaveValue('end');
    await type.selectOption('start_session');

    // "Prompt required" waits for the first save attempt
    await expect(dialog.getByText('A Start session action needs a prompt.')).toBeHidden();
    await save.click();
    await expect(dialog.getByText('A Start session action needs a prompt.')).toBeVisible();

    // A whitespace-only prompt counts as missing too
    const prompt = dialog.getByRole('textbox', { name: 'Prompt', exact: true });
    await prompt.fill('   ');
    await save.click();
    await expect(dialog.getByText('A Start session action needs a prompt.')).toBeVisible();

    await prompt.fill('Hi {{nope}}');
    await expect(dialog.getByText('Unknown placeholder in the prompt: nope.')).toBeVisible();
    await prompt.fill('Hi }}');
    await expect(dialog.getByText('The prompt has an unclosed or stray placeholder bracket.')).toBeVisible();
    await prompt.fill('abc');
    await expect(dialog.getByText('3 / 20,000')).toBeVisible();
    await prompt.fill('a'.repeat(20001));
    await expect(dialog.getByText('The prompt is longer than 20,000 characters.')).toBeVisible();
    await save.click();
    await expect(dialog).toBeVisible();

    await prompt.fill('Use {{comments}}');
    await expect(dialog.getByText('Not ticked under Context fields: Comments.')).toBeVisible();
    await dialog.getByRole('checkbox', { name: 'Comments', exact: true }).check();
    await expect(dialog.getByText('Not ticked under Context fields: Comments.')).toBeHidden();

    // Escape keeps a dirty form open
    await page.keyboard.press('Escape');
    await expect(dialog).toBeVisible();
    // ...and so does a click on the backdrop
    await page.mouse.click(5, 5);
    await expect(dialog).toBeVisible();
    expect(await api.listTransitionActions(request, adminToken, wf.id, tid(wf, 'in_progress', 'in_review'))).toHaveLength(0);

    // A whitespace-only final prompt is optional for an end action
    await type.selectOption('end_session');
    await dialog.getByRole('textbox', { name: 'Final prompt (optional)', exact: true }).fill('   ');
    await save.click();
    await expect(dialog).toBeHidden();
    await expect(s).toContainText('1 action');

    // A server error shows inside the form
    const s1 = section(page, 'Open', 'In Progress');
    await expand(s1);
    await s1.getByRole('listitem').first().getByRole('button', { name: 'Edit action' }).click();
    await api.deleteTransitionAction(request, adminToken, wf.id, tid(wf, 'open', 'in_progress'), seeded.id);
    await save.click();
    await expect(dialog.getByText('This transition action no longer exists.')).toBeVisible();
    await expect(dialog.getByRole('heading', { name: 'Edit action', exact: true })).toBeVisible();
  } finally {
    await api.deleteWorkflow(request, adminToken, wf.id);
  }
});

adminTest('the workflow editor warns before a save drops transitions with actions', async ({ page, request }) => {
  const adminToken = getAdminToken();
  const wf = await createExampleWorkflow(request);
  try {
    for (const [from, to] of [['open', 'in_progress'], ['in_progress', 'in_review'], ['in_review', 'done']]) {
      await api.createTransitionAction(request, adminToken, wf.id, tid(wf, from, to), {
        action_type: 'prompt_session',
        prompt: 'Hello {{title}}',
        session_policy: 'reuse_or_new',
      });
    }

    await page.goto(`${BASE_URL}/admin/workflows`);
    const dialog = page.getByRole('dialog');
    const save = dialog.getByRole('button', { name: 'Save', exact: true });

    // editing only the name saves without a warning
    await page.getByRole('button', { name: `Edit ${wf.name}`, exact: true }).click();
    await expect(dialog.getByRole('heading', { name: 'Edit Workflow', exact: true })).toBeVisible();
    await expect(dialog.getByText('1 action')).toHaveCount(3);
    const renamed = `${wf.name} edited`;
    await dialog.getByLabel('Workflow name', { exact: true }).fill(renamed);
    await save.click();
    await expect(dialog).toBeHidden();

    // unticking In Review warns; going back and cancelling changes nothing
    await page.getByRole('button', { name: `Edit ${renamed}`, exact: true }).click();
    await dialog.getByRole('button', { name: /In Review/, pressed: true }).click();
    await save.click();
    await expect(dialog.getByRole('heading', { name: 'Remove agentic actions?', exact: true })).toBeVisible();
    await expect(dialog.getByRole('listitem')).toHaveCount(2);
    await expect(dialog.getByRole('listitem', { name: 'In Progress → In Review' })).toContainText('1 action');
    await expect(dialog.getByRole('listitem', { name: 'In Review → Done' })).toContainText('1 action');
    // Escape acts like "Back to editing": the editor stays open with its edits
    await page.keyboard.press('Escape');
    await expect(dialog).toBeVisible();
    await expect(dialog.getByRole('heading', { name: 'Edit Workflow', exact: true })).toBeVisible();
    await expect(dialog.getByRole('button', { name: /In Review/, pressed: false })).toBeVisible();
    await save.click();
    await expect(dialog.getByRole('heading', { name: 'Remove agentic actions?', exact: true })).toBeVisible();
    await dialog.getByRole('button', { name: 'Back to editing' }).click();
    await expect(dialog.getByRole('heading', { name: 'Edit Workflow', exact: true })).toBeVisible();
    // every edit is still there
    await expect(dialog.getByRole('button', { name: /In Review/, pressed: false })).toBeVisible();
    await dialog.getByRole('button', { name: 'Cancel', exact: true }).click();
    await expect(dialog).toBeHidden();
    expect((await api.getWorkflow(request, adminToken, wf.id)).transitions).toHaveLength(3);

    // confirming saves, and only the dropped transitions' actions go
    await page.getByRole('button', { name: `Edit ${renamed}`, exact: true }).click();
    await dialog.getByRole('button', { name: /In Review/, pressed: true }).click();
    await save.click();
    await dialog.getByRole('button', { name: 'Save and delete actions' }).click();
    await expect(dialog).toBeHidden();
    const after = await api.getWorkflow(request, adminToken, wf.id);
    expect(after.transitions.map((t) => `${t.from_status}>${t.to_status}`)).toEqual(['open>in_progress']);
    expect(await api.listTransitionActions(request, adminToken, wf.id, tid(wf, 'open', 'in_progress'))).toHaveLength(1);
  } finally {
    await api.deleteWorkflow(request, adminToken, wf.id);
  }
});

adminTest('a start-session action takes a skill and the continue-branch switch', async ({ page, request }) => {
  const adminToken = getAdminToken();
  const wf = await createExampleWorkflow(request);
  try {
    const transitionId = tid(wf, 'open', 'in_progress');
    await page.goto(`${BASE_URL}/admin/workflows/${wf.id}/actions`);
    const s = section(page, 'Open', 'In Progress');
    await expand(s);
    await s.getByRole('button', { name: 'Add action' }).click();
    const dialog = page.getByRole('dialog');
    const branch = dialog.getByRole('switch', { name: "Continue the item's branch", exact: true });
    const skill = dialog.getByRole('textbox', { name: 'Skill (optional)', exact: true });

    // The switch is for a start-session action only; the skill is for it and a run-agent action.
    const type = dialog.getByLabel('Action type', { exact: true });
    await expect(type).toHaveValue('start_session');
    await expect(branch).toBeVisible();
    await expect(branch).toHaveAttribute('aria-checked', 'false');
    await expect(skill).toBeVisible();
    await type.selectOption('prompt_session');
    await expect(branch).toHaveCount(0);
    await expect(skill).toHaveCount(0);
    await type.selectOption('end_session');
    await expect(branch).toHaveCount(0);
    await expect(skill).toHaveCount(0);
    await type.selectOption('run_agent');
    await expect(branch).toHaveCount(0);
    await expect(skill).toBeVisible();
    await type.selectOption('start_session');
    await expect(branch).toBeVisible();

    await dialog.getByLabel('Session policy', { exact: true }).selectOption('new');
    await dialog.getByRole('textbox', { name: 'Prompt', exact: true }).fill('Implement {{display_id}}');
    await skill.fill('implement');
    await branch.click();
    await expect(branch).toHaveAttribute('aria-checked', 'true');
    await dialog.getByRole('button', { name: 'Save', exact: true }).click();
    await expect(dialog).toBeHidden();

    const row = s.getByRole('listitem').first();
    await expect(row).toContainText('/implement');
    await expect(row).toContainText('continues branch');
    const saved = await api.listTransitionActions(request, adminToken, wf.id, transitionId);
    expect(saved).toHaveLength(1);
    expect(saved[0]).toMatchObject({ action_type: 'start_session', skill_name: 'implement', continue_branch: true });

    // Switching the type away saves the skill and the switch cleared.
    await page.reload();
    await expand(s);
    await s.getByRole('listitem').first().getByRole('button', { name: 'Edit action' }).click();
    await expect(branch).toHaveAttribute('aria-checked', 'true');
    await expect(skill).toHaveValue('implement');
    await type.selectOption('prompt_session');
    await dialog.getByRole('button', { name: 'Save', exact: true }).click();
    await expect(dialog).toBeHidden();
    await expect(s.getByRole('listitem').first()).not.toContainText('continues branch');
    const after = await api.listTransitionActions(request, adminToken, wf.id, transitionId);
    expect(after[0]).toMatchObject({ action_type: 'prompt_session', skill_name: null, continue_branch: false });
  } finally {
    await api.deleteWorkflow(request, adminToken, wf.id);
  }
});

adminTest('the home-repository switch shows for a start-session action only, and its badge and value persist', async ({ page, request }) => {
  const adminToken = getAdminToken();
  const wf = await createExampleWorkflow(request);
  try {
    const transitionId = tid(wf, 'open', 'in_progress');
    await page.goto(`${BASE_URL}/admin/workflows/${wf.id}/actions`);
    const s = section(page, 'Open', 'In Progress');
    await expand(s);
    await s.getByRole('button', { name: 'Add action' }).click();
    const dialog = page.getByRole('dialog');
    const homeRepo = dialog.getByRole('switch', { name: 'May run in the home repository', exact: true });

    // Only a start-session action takes the switch, and it starts off.
    const type = dialog.getByLabel('Action type', { exact: true });
    await expect(type).toHaveValue('start_session');
    await expect(homeRepo).toBeVisible();
    await expect(homeRepo).toHaveAttribute('aria-checked', 'false');
    await type.selectOption('prompt_session');
    await expect(homeRepo).toHaveCount(0);
    await type.selectOption('end_session');
    await expect(homeRepo).toHaveCount(0);
    await type.selectOption('start_session');
    await expect(homeRepo).toBeVisible();

    await dialog.getByLabel('Session policy', { exact: true }).selectOption('new');
    await dialog.getByRole('textbox', { name: 'Prompt', exact: true }).fill('Triage {{display_id}}');
    await homeRepo.click();
    await expect(homeRepo).toHaveAttribute('aria-checked', 'true');
    await dialog.getByRole('button', { name: 'Save', exact: true }).click();
    await expect(dialog).toBeHidden();

    const row = s.getByRole('listitem').first();
    await expect(row).toContainText('home repository');
    const saved = await api.listTransitionActions(request, adminToken, wf.id, transitionId);
    expect(saved).toHaveLength(1);
    expect(saved[0]).toMatchObject({ action_type: 'start_session', allow_home_repo: true });

    // Reopening shows it on; switching the type away saves it off.
    await page.reload();
    await expand(s);
    await s.getByRole('listitem').first().getByRole('button', { name: 'Edit action' }).click();
    await expect(homeRepo).toHaveAttribute('aria-checked', 'true');
    await type.selectOption('prompt_session');
    await dialog.getByRole('button', { name: 'Save', exact: true }).click();
    await expect(dialog).toBeHidden();
    await expect(s.getByRole('listitem').first()).not.toContainText('home repository');
    const after = await api.listTransitionActions(request, adminToken, wf.id, transitionId);
    expect(after[0]).toMatchObject({ action_type: 'prompt_session', allow_home_repo: false });
  } finally {
    await api.deleteWorkflow(request, adminToken, wf.id);
  }
});

const ACTION_OPTIONS_PATH = '/api/v1/admin/workflows/transition-action-options';

adminTest("with the agent options failing, the Agent select is disabled and says why, and another type still saves", async ({ page, request }) => {
  const adminToken = getAdminToken();
  const wf = await createExampleWorkflow(request);
  try {
    await page.route(
      (url) => url.pathname === ACTION_OPTIONS_PATH,
      (route) => route.fulfill({ status: 500, contentType: 'application/json', body: '{}' }),
    );
    await page.goto(`${BASE_URL}/admin/workflows/${wf.id}/actions`);
    const s = section(page, 'Open', 'In Progress');
    await expand(s);
    await s.getByRole('button', { name: 'Add action' }).click();
    const dialog = page.getByRole('dialog');
    const type = dialog.getByLabel('Action type', { exact: true });
    await type.selectOption('run_agent');

    // The options query and its one retry both fail before the select gives up.
    const agent = dialog.getByRole('combobox', { name: 'Agent', exact: true });
    await expect(agent).toBeDisabled({ timeout: 15_000 });
    // The load error sits in the select's own field, under it.
    await expect(agent.locator('xpath=../..').getByText("Couldn't load the agents.", { exact: true })).toBeVisible();

    await type.selectOption('start_session');
    await dialog.getByRole('textbox', { name: 'Prompt', exact: true }).fill('Start {{display_id}}');
    const saved = page.waitForResponse((r) => r.request().method() === 'POST' && new URL(r.url()).pathname.endsWith('/actions'));
    await dialog.getByRole('button', { name: 'Save', exact: true }).click();
    expect((await saved).ok()).toBe(true);
    await expect(dialog).toBeHidden();
    await expect(s).toContainText('1 action');
    const actions = await api.listTransitionActions(request, adminToken, wf.id, tid(wf, 'open', 'in_progress'));
    expect(actions).toHaveLength(1);
    expect(actions[0]).toMatchObject({ action_type: 'start_session', agent: null, prompt: 'Start {{display_id}}' });
  } finally {
    await api.deleteWorkflow(request, adminToken, wf.id);
  }
});

adminTest('a new run_agent action starts on the first agent the options list and saves with it', async ({ page, request }) => {
  const adminToken = getAdminToken();
  const wf = await createExampleWorkflow(request);
  try {
    // The Assistant's unattended rule is fixed in code, so it can't be turned off to drop it from the options:
    // the page reads them with the Assistant left out, as it would see them with the Assistant off.
    let listed: { key: string; name: string }[] = [];
    await page.route(
      (url) => url.pathname === ACTION_OPTIONS_PATH,
      async (route) => {
        const response = await route.fetch();
        const body = await response.json();
        listed = (body.data.agents as { key: string; name: string }[]).filter((a) => a.key !== 'assistant');
        await route.fulfill({ response, json: { ...body, data: { ...body.data, agents: listed } } });
      },
    );
    const optionsRead = page.waitForResponse((r) => new URL(r.url()).pathname === ACTION_OPTIONS_PATH);
    await page.goto(`${BASE_URL}/admin/workflows/${wf.id}/actions`);
    const s = section(page, 'Open', 'In Progress');
    await expand(s);
    await s.getByRole('button', { name: 'Add action' }).click();
    await optionsRead;
    expect(listed.length).toBeGreaterThan(0);
    const first = listed[0];

    const dialog = page.getByRole('dialog');
    await dialog.getByLabel('Action type', { exact: true }).selectOption('run_agent');
    const agent = dialog.getByRole('combobox', { name: 'Agent', exact: true });
    await expect(agent).toHaveValue(first.key);
    await expect(agent.locator('option:checked')).toHaveText(first.name);
    await expect(agent.locator('option')).toHaveText(listed.map((a) => a.name));
    await expect(agent.locator('option', { hasText: 'Choose an agent' })).toHaveCount(0);

    await dialog.getByRole('textbox', { name: 'Prompt (optional)', exact: true }).fill('Look at {{display_id}}');
    const saved = page.waitForResponse((r) => r.request().method() === 'POST' && new URL(r.url()).pathname.endsWith('/actions'));
    await dialog.getByRole('button', { name: 'Save', exact: true }).click();
    const res = await saved;
    expect(res.ok()).toBe(true);
    expect(res.request().postDataJSON()).toMatchObject({ action_type: 'run_agent', agent: first.key });
    await expect(dialog).toBeHidden();
    const actions = await api.listTransitionActions(request, adminToken, wf.id, tid(wf, 'open', 'in_progress'));
    expect(actions).toHaveLength(1);
    expect(actions[0]).toMatchObject({ action_type: 'run_agent', agent: first.key, prompt: 'Look at {{display_id}}' });
  } finally {
    await api.deleteWorkflow(request, adminToken, wf.id);
  }
});
