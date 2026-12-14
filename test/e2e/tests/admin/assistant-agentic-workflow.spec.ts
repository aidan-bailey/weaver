import { randomUUID } from 'crypto';
import type { APIRequestContext, Page } from '@playwright/test';
import { test as base, expect, getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';
import { createAssistantAdmin, resetDock, setAssistantEnabled, stubTurns, type StubTurn } from '../../lib/assistant';

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';

// Building agentic transition actions through the assistant (ADEVT-288): the
// actions page's buttons prefill the /agentic-workflow request, and the stub
// runner plays the model's tool calls against the real API, so the approval
// cards, the page's refresh after an approval and the seeded skill run for real.
// The assistant keeps one conversation per user, so the spec runs as an admin of
// its own (see createAssistantAdmin), its tests in order on one shared workflow.
// playwright.config.ts runs it in its own project after the admin one, because
// assistant.spec.ts switches the same global assistant_enabled setting. The
// stub plays its scripts on the workflow's first transition, which the API
// lists by from-status name, so the statuses are named to put Open first.
let admin: { id: string; email: string; token: string } | undefined;

const test = base.extend({
  storageState: async ({}, use) => {
    const state = {
      cookies: [],
      // Playwright's request fixture reads storageState too, before beforeAll has made the admin.
      origins: admin ? [{ origin: BASE_URL, localStorage: [{ name: 'weaver_token', value: admin.token }] }] : [],
    };
    await use(state as any);
  },
});

test.describe.configure({ mode: 'serial' });

const STATUSES: api.WorkflowStatus[] = [
  { name: 'open', display_name: 'Open', category: 'todo', position: 0 },
  { name: 'started', display_name: 'Doing', category: 'in_progress', position: 1 },
  { name: 'done', display_name: 'Done', category: 'done', position: 2 },
];

const SKILL_PREFIX = '/agentic-workflow ';
const START_PROMPT = 'Start work on {{display_id}}.';
const IMPROVED_PROMPT = 'Start work on {{display_id}} and report back.';

function specAdmin() {
  if (!admin) throw new Error('the spec admin is created in beforeAll');
  return admin;
}

let workflow: api.WorkflowDetail | undefined;

function wf(): api.WorkflowDetail {
  if (!workflow) throw new Error('the workflow is created in beforeAll');
  return workflow;
}

function transitionId(from: string, to: string): string {
  const t = wf().transitions.find((t) => t.from_status === from && t.to_status === to);
  if (!t) throw new Error(`workflow has no ${from}->${to} transition`);
  return t.id;
}

/** Starts the spec's admin on an empty conversation with the dock closed. */
async function freshChat(request: APIRequestContext): Promise<void> {
  await setAssistantEnabled(request, getAdminToken(), true);
  const headers = { Authorization: `Bearer ${specAdmin().token}` };
  const res = await request.delete(`${BASE_URL}/api/v1/assistant/conversation`, { headers });
  if (!res.ok()) throw new Error(`New chat failed (${res.status()}): ${await res.text()}`);
  await resetDock(request, specAdmin().token);
}

async function adminTurns(request: APIRequestContext): Promise<StubTurn[]> {
  return (await stubTurns(request)).filter((t) => t.key_email === specAdmin().email);
}

/**
 * Opens the workflow's actions page and waits for the skills-in-effect query:
 * the page's buttons prefix the request with /agentic-workflow only once it has
 * loaded, and prefill the bare request before.
 */
async function openActionsPage(page: Page, target: { id: string; name: string } = wf()): Promise<void> {
  const skills = page.waitForResponse((r) => new URL(r.url()).pathname === '/api/v1/assistant/skills' && r.ok());
  await page.goto(`/admin/workflows/${target.id}/actions`);
  await skills;
  await expect(page.getByRole('heading', { name: `Agentic actions — ${target.name}`, exact: true })).toBeVisible();
}

function section(page: Page, label: string) {
  return page.getByRole('region', { name: label, exact: true });
}

/** Types `text` over the panel's input and sends it. */
async function send(panel: ReturnType<Page['getByTestId']>, text: string): Promise<void> {
  const input = panel.getByTestId('assistant-input');
  await expect(input).toBeEnabled({ timeout: 15000 });
  await input.fill(text);
  await panel.getByRole('button', { name: 'Send', exact: true }).click();
}

test.describe('AI assistant: agentic workflow actions', () => {
  test.beforeAll(async ({ request }) => {
    const suffix = randomUUID().slice(0, 8);
    admin = await createAssistantAdmin(request, getAdminToken(), `e2e-asst-wf-${suffix}@test.local`, `Assistant Workflow ${suffix}`);
    const created = await api.createWorkflow(request, getAdminToken(), {
      name: `E2E Assistant Flow ${suffix}`,
      statuses: STATUSES,
      transitions: [
        { from_status: 'open', to_status: 'started', name: 'Start' },
        { from_status: 'started', to_status: 'done', name: 'Finish' },
      ],
    });
    workflow = await api.getWorkflow(request, getAdminToken(), created.id);
    await setAssistantEnabled(request, getAdminToken(), true);
  });

  test.afterAll(async ({ request }) => {
    await setAssistantEnabled(request, getAdminToken(), false);
    if (workflow) await api.deleteWorkflow(request, getAdminToken(), workflow.id);
  });

  test('the API serves the action rules to admins and the agentic-workflow skill is seeded', async ({ request }) => {
    const auth = { Authorization: `Bearer ${getAdminToken()}` };
    const options = await request.get(`${BASE_URL}/api/v1/admin/workflows/transition-action-options`, { headers: auth });
    expect(options.status()).toBe(200);
    expect((await options.json()).data.action_types[0].type).toBe('start_session');

    const skills = await api.listAssistantSkills(request, getAdminToken(), '/admin/assistant-skills');
    expect(skills.map((s) => s.name)).toContain('agentic-workflow');
  });

  test('Suggest a workflow opens the assistant with the request typed in and the workflow as context', async ({ page, request }) => {
    await freshChat(request);
    await openActionsPage(page);
    await page.getByRole('button', { name: 'Suggest a workflow', exact: true }).click();
    const panel = page.getByTestId('dock');
    await expect(panel).toBeVisible();
    await expect(panel.getByTestId('assistant-input')).toHaveValue(
      `${SKILL_PREFIX}suggest agentic actions for the transitions of this workflow`,
    );
    await expect(panel.getByTestId('assistant-context')).toContainText(`Agentic actions · ${wf().name}`);
  });

  test('a drafted action shows in full on its card and a denial changes nothing', async ({ page, request }) => {
    await freshChat(request);
    const before = (await adminTurns(request)).length;
    await openActionsPage(page);
    await page.getByRole('button', { name: 'Suggest a workflow', exact: true }).click();
    const panel = page.getByTestId('dock');
    await send(panel, `${SKILL_PREFIX}draft action`);

    const approval = panel.getByTestId('assistant-approval');
    const card = approval.getByTestId('assistant-action-card');
    await expect(card).toBeVisible({ timeout: 15000 });
    // The card shows the workflow and transition as the call names them, here by name.
    await expect(card).toContainText('Actions on open -> started');
    await expect(card).toContainText(`Workflow: ${wf().name}`);
    await expect(card).toContainText('New action');
    await expect(card).toContainText('Start session');
    await expect(card).toContainText('New session');
    await expect(card.locator('pre')).toHaveText(START_PROMPT);
    await approval.getByRole('button', { name: 'Deny', exact: true }).click();
    await expect(panel.getByText('Left it.', { exact: true })).toBeVisible({ timeout: 15000 });

    expect(await api.listTransitionActions(request, getAdminToken(), wf().id, transitionId('open', 'started'))).toEqual([]);
    await expect(section(page, 'Open → Doing')).toContainText('0 actions');

    const turns = (await adminTurns(request)).slice(before);
    expect(turns).toHaveLength(1);
    expect(turns[0].text).toContain(`Page: agentic actions for workflow "${wf().name}"`);
    expect(turns[0].text).toContain('<skill name="agentic-workflow"');
  });

  test('approving the draft adds the action to the page without a reload', async ({ page, request }) => {
    await freshChat(request);
    await openActionsPage(page);
    await expect(section(page, 'Open → Doing')).toContainText('0 actions');
    await page.getByRole('button', { name: 'Suggest a workflow', exact: true }).click();
    const panel = page.getByTestId('dock');
    await send(panel, `${SKILL_PREFIX}draft action`);

    const approval = panel.getByTestId('assistant-approval');
    await expect(approval.getByTestId('assistant-action-card')).toBeVisible({ timeout: 15000 });
    await approval.getByRole('button', { name: 'Approve', exact: true }).click();
    await expect(panel.getByText('Created it.', { exact: true })).toBeVisible({ timeout: 15000 });

    await expect(section(page, 'Open → Doing')).toContainText('1 action', { timeout: 15000 });
    expect(await api.listTransitionActions(request, getAdminToken(), wf().id, transitionId('open', 'started'))).toHaveLength(1);
  });

  test('an improved prompt shows in full and the approved change reaches the row', async ({ page, request }) => {
    await freshChat(request);
    const [action] = await api.listTransitionActions(request, getAdminToken(), wf().id, transitionId('open', 'started'));
    await openActionsPage(page);
    await page.getByRole('button', { name: 'Suggest a workflow', exact: true }).click();
    const panel = page.getByTestId('dock');
    await send(panel, `${SKILL_PREFIX}improve prompt`);

    const approval = panel.getByTestId('assistant-approval');
    const card = approval.getByTestId('assistant-action-card');
    await expect(card).toBeVisible({ timeout: 15000 });
    // This call names the workflow and transition by ID, and the card shows them as given.
    await expect(card).toContainText(`Actions on ${transitionId('open', 'started')}`);
    await expect(card).toContainText(`Workflow: ${wf().id}`);
    await expect(card).toContainText(`Change action ${action.id}`);
    await expect(card.locator('pre')).toHaveText(IMPROVED_PROMPT);
    await approval.getByRole('button', { name: 'Approve', exact: true }).click();
    await expect(panel.getByText('Updated it.', { exact: true })).toBeVisible({ timeout: 15000 });

    const open = section(page, 'Open → Doing');
    await open.getByRole('button').first().click();
    await expect(open).toContainText(IMPROVED_PROMPT, { timeout: 15000 });
  });

  test('Ask assistant and Draft with assistant prefill the request for their transition', async ({ page, request }) => {
    await freshChat(request);
    const [action] = await api.listTransitionActions(request, getAdminToken(), wf().id, transitionId('open', 'started'));
    await openActionsPage(page);

    const open = section(page, 'Open → Doing');
    await open.getByRole('button').first().click();
    await open.getByRole('button', { name: 'Ask assistant', exact: true }).click();
    const panel = page.getByTestId('dock');
    await expect(panel.getByTestId('assistant-input')).toHaveValue(
      `${SKILL_PREFIX}improve the prompt of the Start session action on Open → Doing (action ${action.id})`,
    );

    const finish = section(page, 'Doing → Done');
    await finish.getByRole('button').first().click();
    await finish.getByRole('button', { name: 'Draft with assistant', exact: true }).click();
    await expect(panel.getByTestId('assistant-input')).toHaveValue(
      `${SKILL_PREFIX}draft an action for the Doing → Done transition`,
    );
  });

  // ADEVT-1055: the stub plays save_workflow calls ("create workflow <name>", "drop transition",
  // "drop transition unreadable"),
  // so the card, the approval and the API's change run for real.
  test('the assistant creates a workflow after approval', async ({ page, request }) => {
    await freshChat(request);
    const name = `E2E Flow ${randomUUID().slice(0, 8)}`;
    try {
      await openActionsPage(page);
      await page.getByRole('button', { name: 'Suggest a workflow', exact: true }).click();
      const panel = page.getByTestId('dock');
      await send(panel, `create workflow ${name}`);

      const approval = panel.getByTestId('assistant-approval');
      const card = approval.getByTestId('assistant-workflow-card');
      await expect(card).toBeVisible({ timeout: 15000 });
      await expect(card).toContainText(`Create workflow “${name}”`);
      await expect(card).toContainText('Open (open, To do)');
      await expect(card).toContainText('Done (done, Done)');
      await expect(card).toContainText('open → done');
      await approval.getByRole('button', { name: 'Approve', exact: true }).click();
      await expect(panel.getByText('Created it.', { exact: true })).toBeVisible({ timeout: 15000 });

      const created = (await api.listWorkflows(request, getAdminToken())).find((w) => w.name === name);
      expect(created).toBeDefined();
      const detail = await api.getWorkflow(request, getAdminToken(), created!.id);
      expect(detail.statuses.map((s) => [s.name, s.position])).toEqual([
        ['open', 0],
        ['done', 1],
      ]);
      expect(detail.transitions.map((t) => `${t.from_status}->${t.to_status}`)).toEqual(['open->done']);
    } finally {
      const created = (await api.listWorkflows(request, getAdminToken())).find((w) => w.name === name);
      if (created) await api.deleteWorkflow(request, getAdminToken(), created.id);
    }
  });

  test('a change that drops actions names them, and deny keeps them', async ({ page, request }) => {
    await freshChat(request);
    const created = await api.createWorkflow(request, getAdminToken(), {
      name: `E2E Drop Flow ${randomUUID().slice(0, 8)}`,
      statuses: STATUSES,
      transitions: [
        { from_status: 'open', to_status: 'started', name: 'Start' },
        { from_status: 'started', to_status: 'done', name: 'Finish' },
      ],
    });
    try {
      const target = await api.getWorkflow(request, getAdminToken(), created.id);
      const start = target.transitions.find((t) => t.from_status === 'open' && t.to_status === 'started');
      if (!start) throw new Error('the new workflow has no open->started transition');
      await api.createTransitionAction(request, getAdminToken(), target.id, start.id, {
        action_type: 'start_session',
        session_policy: 'new',
        context_fields: ['title'],
        prompt: START_PROMPT,
      });

      await openActionsPage(page, target);
      await page.getByRole('button', { name: 'Suggest a workflow', exact: true }).click();
      const panel = page.getByTestId('dock');
      await send(panel, 'drop transition');

      const approval = panel.getByTestId('assistant-approval');
      const card = approval.getByTestId('assistant-workflow-card');
      await expect(card).toBeVisible({ timeout: 15000 });
      const drops = card.getByTestId('assistant-workflow-drops');
      await expect(drops).toContainText('Deletes the actions on:');
      await expect(drops).toContainText('open -> started');
      await approval.getByRole('button', { name: 'Deny', exact: true }).click();
      await expect(panel.getByText('Left it.', { exact: true })).toBeVisible({ timeout: 15000 });

      const kept = await api.getWorkflow(request, getAdminToken(), target.id);
      expect(kept.transitions.map((t) => `${t.from_status}->${t.to_status}`)).toEqual(['open->started', 'started->done']);
      expect(await api.listTransitionActions(request, getAdminToken(), target.id, start.id)).toHaveLength(1);

      await send(panel, 'drop transition');
      const again = panel.getByTestId('assistant-approval');
      await expect(again.getByTestId('assistant-workflow-card')).toBeVisible({ timeout: 15000 });
      await again.getByRole('button', { name: 'Approve', exact: true }).click();
      await expect(panel.getByText('Saved it.', { exact: true })).toBeVisible({ timeout: 15000 });

      // The stub sent the full lists, so the other transition and every status stay.
      const saved = await api.getWorkflow(request, getAdminToken(), target.id);
      expect(saved.transitions.map((t) => `${t.from_status}->${t.to_status}`)).toEqual(['started->done']);
      expect(saved.statuses.map((s) => s.name)).toEqual(['open', 'started', 'done']);

      // An input the card can't read shows the summary line, and still the drops in red.
      await send(panel, 'drop transition unreadable');
      const unreadable = panel.getByTestId('assistant-approval');
      await expect(unreadable.getByText('save_workflow: 1 transition', { exact: true })).toBeVisible({ timeout: 15000 });
      await expect(unreadable.getByTestId('assistant-workflow-card')).toHaveCount(0);
      const fallback = unreadable.getByTestId('assistant-workflow-drops');
      await expect(fallback).toContainText('Deletes the actions on:');
      await expect(fallback).toContainText('started -> done');
      await unreadable.getByRole('button', { name: 'Deny', exact: true }).click();
      // The first deny's reply is still in the chat.
      await expect(panel.getByText('Left it.', { exact: true })).toHaveCount(2, { timeout: 15000 });
    } finally {
      await api.deleteWorkflow(request, getAdminToken(), created.id);
    }
  });
});
