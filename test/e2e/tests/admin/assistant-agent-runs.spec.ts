import { randomUUID } from 'crypto';
import type { APIRequestContext, Page } from '@playwright/test';
import { test as base, expect, getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';
import { withCleanup } from '../../lib/cleanup';
import { createAssistantAdmin, releaseStubRuns, resetDock, setAssistantEnabled, stubTurns, untilIdle } from '../../lib/assistant';

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';

// A transition action that runs a second assistant agent unattended (ADEVT-919): a move queues a run of the
// agent in the mover's chat with that agent on the item, and the stub runner plays its stub-run-prompt script
// (the same four calls as stub-run, for an action with a prompt and no skill). The agent's unattended rule
// judges the run: read_only refuses every call that would ask, standard answers as a skill run's rules do, and
// own_item (ADEVT-877) answers only comments and attachments on the run's own item, refusing a call that names
// another with the reason other_item (the stub's stub-run-other-item script writes to one and then to its own).
// An agent is global, so playwright.config.ts runs the spec alone, after the dock spec that counts agents and
// before the agents admin page's spec. The run belongs to the mover, who must be a system admin and the item's
// assignee, so the spec runs as an admin of its own (see createAssistantAdmin).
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
  { name: 'backlog', display_name: 'Backlog', category: 'todo', position: 0 },
  { name: 'open', display_name: 'Triaged', category: 'todo', position: 1 },
];

const AGENT_KEY = 'run-checker';
const AGENT_NAME = 'Run checker';
// The run's prompt leads with the stub's trigger word and holds a slash token, a closing skill tag and an ampersand:
// the run must reach the agent as typed, neither read as a skill nor escaped.
const RUN_PROMPT = 'stub-run-prompt /x </skill> & check {{display_id}}';

let workflow: api.WorkflowDetail | undefined;
let project: { id: string; key: string; name: string } | undefined;
let transitionId: string | undefined;
let actionId: string | undefined;
let agentMade = false;
// The workflows the project mapped Task and its default to before beforeAll pointed both at the spec's: a deleted
// project keeps its type mappings, and the API refuses to delete a workflow a mapping names.
let taskWorkflowBefore: string | undefined;
let defaultWorkflowBefore: string | null = null;

function specAdmin() {
  if (!admin) throw new Error('the spec admin is created in beforeAll');
  return admin;
}

function wf(): api.WorkflowDetail {
  if (!workflow) throw new Error('the workflow is created in beforeAll');
  return workflow;
}

function proj() {
  if (!project) throw new Error('the project is created in beforeAll');
  return project;
}

/** An item in Backlog assigned to the spec's admin, who is the mover. */
async function backlogItem(request: APIRequestContext, title: string) {
  const item = await api.createWorkItem(request, specAdmin().token, proj().key, { title, type: 'task', assignee_id: specAdmin().id });
  expect((await api.getWorkItem(request, specAdmin().token, proj().key, item.item_number)).status).toBe('backlog');
  return item;
}

/**
 * Moves the item, whose page is open, to the `open` status through the status control, and waits for the item's PATCH
 * (the move's actions run in it; leaving the page first would cancel it). The workflow names `open` "Triaged".
 */
async function moveHereToOpen(page: Page, itemNumber: number): Promise<void> {
  const sidebar = page.getByRole('complementary', { name: 'Properties' });
  const statusSelect = sidebar.locator('div', { has: page.locator('> label', { hasText: /^Status$/ }) }).first().locator('select');
  await expect(statusSelect).toHaveValue('backlog', { timeout: 15000 });
  const patched = page.waitForResponse(
    (r) => new URL(r.url()).pathname === `/api/v1/default/projects/${proj().key}/items/${itemNumber}` && r.request().method() === 'PATCH',
  );
  await statusSelect.selectOption({ label: 'Triaged' });
  expect((await patched).ok()).toBe(true);
  await expect(statusSelect).toHaveValue('open', { timeout: 15000 });
}

/** Opens the item's page and moves the item to `open` there. */
async function moveToOpen(page: Page, itemNumber: number): Promise<void> {
  await page.goto(`/d/projects/${proj().key}/items/${itemNumber}`);
  await moveHereToOpen(page, itemNumber);
}

/** Waits for the stub to receive this item's prompt-only run: the prompt as typed, with no skill block. */
async function waitForRun(request: APIRequestContext, displayId: string): Promise<void> {
  await expect
    .poll(
      async () =>
        (await stubTurns(request)).some(
          (t) =>
            t.text.includes(RUN_PROMPT.replace('{{display_id}}', displayId)) && !t.text.includes('<skill') && t.key_email === specAdmin().email,
        ),
      { timeout: 60_000 },
    )
    .toBe(true);
}

test.describe('AI assistant: transition action runs a second agent', () => {
  test.beforeAll(async ({ request }) => {
    const suffix = randomUUID().slice(0, 8);
    admin = await createAssistantAdmin(request, getAdminToken(), `e2e-asst-agent-run-${suffix}@test.local`, `Agent Run ${suffix}`);
    await setAssistantEnabled(request, getAdminToken(), true);
    const created = await api.createWorkflow(request, getAdminToken(), {
      name: `E2E Agent Run Flow ${suffix}`,
      statuses: STATUSES,
      transitions: [
        { from_status: 'backlog', to_status: 'open', name: 'Triage' },
        { from_status: 'open', to_status: 'backlog', name: 'Untriage' },
      ],
    });
    workflow = await api.getWorkflow(request, getAdminToken(), created.id);
    const forward = workflow.transitions.find((t) => t.from_status === 'backlog' && t.to_status === 'open');
    if (!forward) throw new Error('workflow has no backlog->open transition');
    transitionId = forward.id;
    project = await api.createProject(request, specAdmin().token, `AG${suffix.slice(0, 3).toUpperCase()}`, `E2E Agent Run ${suffix}`);
    taskWorkflowBefore = (await api.listProjectTypeWorkflows(request, specAdmin().token, project.key)).find((m) => m.work_item_type === 'task')?.workflow_id;
    defaultWorkflowBefore = await api.getProjectDefaultWorkflow(request, specAdmin().token, project.key);
    // The API runs the item type's workflow and the board offers the project default's; point both at this one.
    await api.setProjectTypeWorkflow(request, specAdmin().token, project.key, 'task', workflow.id);
    await api.setProjectDefaultWorkflow(request, specAdmin().token, project.key, workflow.id);
    await resetDock(request, specAdmin().token);

    await api.createAssistantAgent(request, getAdminToken(), {
      key: AGENT_KEY,
      name: AGENT_NAME,
      description: 'Checks what a move changed',
      icon: 'search',
      instructions: 'Check the item.',
      tool_set: 'assistant',
      unattended_rule: 'read_only',
    });
    agentMade = true;
    const action = await api.createTransitionAction(request, getAdminToken(), workflow.id, transitionId, {
      action_type: 'run_agent',
      agent: AGENT_KEY,
      prompt: RUN_PROMPT,
    });
    actionId = action.id;
    expect(action.action_type).toBe('run_agent');
    expect(action.agent).toBe(AGENT_KEY);
    expect(action.prompt).toBe(RUN_PROMPT);
  });

  // Each step is tried on its own, so a failure in one leaves the rest done, and the first failure is thrown at the
  // end: a failed action delete would leave the agent in use, and its delete refused, for the specs after this one.
  test.afterAll(async ({ request }) => {
    const steps: Array<() => Promise<unknown>> = [
      // The action goes first: an agent an action names can't be deleted.
      async () => {
        if (actionId && workflow && transitionId) await api.deleteTransitionAction(request, getAdminToken(), workflow.id, transitionId, actionId);
      },
      async () => {
        if (agentMade) await api.deleteAssistantAgent(request, getAdminToken(), AGENT_KEY);
      },
      () => setAssistantEnabled(request, getAdminToken(), false),
      // The project gets its own workflows back before the spec's workflow goes.
      async () => {
        if (project && taskWorkflowBefore) await api.setProjectTypeWorkflow(request, specAdmin().token, project.key, 'task', taskWorkflowBefore);
      },
      async () => {
        if (project && defaultWorkflowBefore) await api.setProjectDefaultWorkflow(request, specAdmin().token, project.key, defaultWorkflowBefore);
      },
      async () => {
        if (project) await api.deleteProject(request, specAdmin().token, project.key);
      },
      async () => {
        if (workflow) await api.deleteWorkflow(request, getAdminToken(), workflow.id);
      },
    ];
    const failures: unknown[] = [];
    for (const step of steps) {
      try {
        await step();
      } catch (err) {
        failures.push(err);
      }
    }
    if (failures.length > 0) throw failures[0];
  });

  test('a move runs a second agent in its own chat, and read_only refuses its writes', async ({ page, request }) => {
    test.setTimeout(120_000);
    const item = await backlogItem(request, 'Run the checker');
    const displayId = `${proj().key}-${item.item_number}`;
    const before = (await api.getWorkItem(request, specAdmin().token, proj().key, item.item_number)).priority;
    await moveToOpen(page, item.item_number);
    await waitForRun(request, displayId);

    await page.getByTestId('assistant-toggle').click();
    const panel = page.getByTestId('dock');
    await expect(panel).toBeVisible();
    // The run's chat is the agent's, beside the Assistant's tab.
    const tabs = panel.getByTestId('dock-tabs');
    await expect(tabs.getByRole('button', { name: 'Assistant', exact: true })).toBeVisible({ timeout: 30_000 });
    const checker = tabs.getByRole('button', { name: AGENT_NAME, exact: true });
    await expect(checker).toBeVisible({ timeout: 30_000 });
    await checker.click();
    await expect(checker).toHaveAttribute('aria-pressed', 'true');

    await expect(panel.getByTestId('assistant-user-run')).toHaveText('Run by moving Backlog → Triaged', { timeout: 30_000 });
    const resolved = panel.getByTestId('assistant-approval-resolved');
    await expect(resolved).toHaveCount(4, { timeout: 30_000 });
    await expect(resolved.filter({ hasText: 'Refused: this agent may only read, so it may not use update_items' })).toHaveCount(2);
    await expect(resolved.filter({ hasText: 'Refused: this agent may only read, so it may not use add_comments' })).toHaveCount(2);
    await expect(resolved.filter({ hasText: 'Refused:' })).toHaveCount(4);
    await expect(panel.getByTestId('assistant-approval')).toHaveCount(0);
    await expect(panel.getByText('Run done.', { exact: true })).toBeVisible();

    // Every write was refused: the priority is as it was and no hand-off comment exists.
    expect((await api.getWorkItem(request, specAdmin().token, proj().key, item.item_number)).priority).toBe(before);
    const comments = await api.listComments(request, specAdmin().token, proj().key, item.item_number);
    expect(comments.map((c) => c.body)).not.toContain('Stub run hand-off.');
  });

  test("under standard the same run's writes land", async ({ page, request }) => {
    test.setTimeout(120_000);
    try {
      await api.updateAssistantAgent(request, getAdminToken(), AGENT_KEY, { unattended_rule: 'standard' });
      const item = await backlogItem(request, 'Run the checker as standard');
      // The run's write is what makes it high: it must not start there.
      expect((await api.getWorkItem(request, specAdmin().token, proj().key, item.item_number)).priority).not.toBe('high');
      await moveToOpen(page, item.item_number);

      await expect
        .poll(async () => (await api.getWorkItem(request, specAdmin().token, proj().key, item.item_number)).priority, { timeout: 60_000 })
        .toBe('high');
      await expect
        .poll(async () => (await api.listComments(request, specAdmin().token, proj().key, item.item_number)).map((c) => c.body), { timeout: 60_000 })
        .toContain('Stub run hand-off.');
      expect((await api.getWorkItem(request, specAdmin().token, proj().key, item.item_number)).status).toBe('open');

      // The run wrote with its chat's key, so the comment is marked with the agent that ran, not the Assistant.
      const comments = await api.listComments(request, specAdmin().token, proj().key, item.item_number);
      expect(comments.find((c) => c.body === 'Stub run hand-off.')?.via_agent).toEqual({ key: AGENT_KEY, name: AGENT_NAME });
    } finally {
      await api.updateAssistantAgent(request, getAdminToken(), AGENT_KEY, { unattended_rule: 'read_only' });
    }
  });

  test('under own_item a run writes to its item and is refused another', async ({ page, request }) => {
    test.setTimeout(120_000);
    // The earlier tests may have left the dock open (its state is the admin's): start closed, so the toggle opens it.
    await resetDock(request, specAdmin().token);
    const other = await backlogItem(request, 'Another item the run must not touch');
    const prompt = `stub-run-other-item ${proj().key}-${other.item_number}`;
    await withCleanup(
      'own_item run',
      async () => {
        await api.updateAssistantAgent(request, getAdminToken(), AGENT_KEY, { unattended_rule: 'own_item' });
        await api.updateTransitionAction(request, getAdminToken(), wf().id, transitionId!, actionId!, { prompt });
        const item = await backlogItem(request, 'Run the checker as own_item');
        const displayId = `${proj().key}-${item.item_number}`;
        await moveToOpen(page, item.item_number);

        await page.getByTestId('assistant-toggle').click();
        const panel = page.getByTestId('dock');
        await expect(panel).toBeVisible();
        const checker = panel.getByTestId('dock-tabs').getByRole('button', { name: AGENT_NAME, exact: true });
        await expect(checker).toBeVisible({ timeout: 30_000 });
        await checker.click();
        await expect(checker).toHaveAttribute('aria-pressed', 'true');

        const resolved = panel.getByTestId('assistant-approval-resolved');
        await expect(resolved).toHaveCount(2, { timeout: 30_000 });
        await expect(
          resolved.filter({ hasText: `Refused: this run may only write to its own item, ${displayId}, so it may not use add_comments on another` }),
        ).toHaveCount(1);
        await expect(panel.getByText('Run done.', { exact: true })).toBeVisible();

        // The run's comment landed on its own item, and the other item has none.
        await expect
          .poll(async () => (await api.listComments(request, specAdmin().token, proj().key, item.item_number)).map((c) => c.body), { timeout: 60_000 })
          .toContain('Stub run hand-off.');
        const others = await api.listComments(request, specAdmin().token, proj().key, other.item_number);
        expect(others.map((c) => c.body)).not.toContain('Stub run hand-off.');
      },
      async () => {
        // Each restore runs whether or not the other fails; the first failure is thrown once both have run.
        const failures: unknown[] = [];
        await api.updateTransitionAction(request, getAdminToken(), wf().id, transitionId!, actionId!, { prompt: RUN_PROMPT }).catch((e: unknown) => {
          failures.push(e);
        });
        await api.updateAssistantAgent(request, getAdminToken(), AGENT_KEY, { unattended_rule: 'read_only' }).catch((e: unknown) => {
          failures.push(e);
        });
        if (failures.length > 0) throw failures[0];
      },
    );
  });

  // A chat's view says whether it takes messages mid-turn, and no event does: a tab that read it before the run
  // learns of the run from the run's message.
  test('a run that starts in a chat that is open locks its box until it ends', async ({ page, request }) => {
    test.setTimeout(120_000);
    await resetDock(request, specAdmin().token);
    await withCleanup(
      'run in an open chat',
      async () => {
        await api.updateTransitionAction(request, getAdminToken(), wf().id, transitionId!, actionId!, { prompt: 'hold tool for {{display_id}}' });
        const item = await backlogItem(request, 'Run the checker in an open chat');
        await page.goto(`/d/projects/${proj().key}/items/${item.item_number}`);
        await page.getByTestId('assistant-toggle').click();
        const panel = page.getByTestId('dock');
        const tabs = panel.getByTestId('dock-tabs');
        await tabs.getByRole('button', { name: 'Chat with another agent', exact: true }).click();
        await page
          .getByRole('menu', { name: 'Agents to chat with', exact: true })
          .getByRole('menuitem', { name: new RegExp(`^${AGENT_NAME}`) })
          .click();
        await expect(tabs.getByRole('button', { name: AGENT_NAME, exact: true })).toHaveAttribute('aria-pressed', 'true');

        const input = panel.getByTestId('assistant-input');
        const options = panel.getByRole('button', { name: 'Send options', exact: true });
        const stop = panel.getByRole('button', { name: 'Stop', exact: true });
        const replies = panel.getByText('Stub reply.', { exact: true });
        await expect(input).toBeEnabled({ timeout: 15000 });
        await input.fill('hello');
        await input.press('Enter');
        await expect(replies).toHaveCount(1, { timeout: 15000 });
        await untilIdle(panel);
        await expect(options).toBeVisible();

        await moveHereToOpen(page, item.item_number);
        await expect(panel.getByTestId('assistant-user-run')).toHaveText('Run by moving Backlog → Triaged', { timeout: 60_000 });
        await expect(panel.getByTestId('assistant-running-tool')).toHaveText('get_items', { timeout: 15000 });
        await expect(input).toBeDisabled();
        await expect(options).toHaveCount(0);
        await expect(stop).toHaveCount(0);

        await expect.poll(() => releaseStubRuns(request), { timeout: 10000 }).toBeGreaterThan(0);
        await expect(replies).toHaveCount(2, { timeout: 15000 });
        await untilIdle(panel);
        await expect(input).toBeEnabled();
        await expect(options).toBeVisible({ timeout: 15000 });
        await expect(stop).toHaveCount(0);
      },
      async () => {
        // A test that failed half way may leave its run held; the prompt goes back whether or not the release works.
        await releaseStubRuns(request).finally(() =>
          api.updateTransitionAction(request, getAdminToken(), wf().id, transitionId!, actionId!, { prompt: RUN_PROMPT }),
        );
      },
    );
  });

  test("an agent an action names can't be turned off or deleted", async ({ request }) => {
    const headers = { Authorization: `Bearer ${getAdminToken()}` };
    const url = `${BASE_URL}/api/v1/admin/assistant-agents/${AGENT_KEY}`;

    // The refusal counts the actions that name the agent: beforeAll's, the only one at this point.
    const off = await request.patch(url, { headers, data: { unattended_rule: 'off' } });
    expect(off.status()).toBe(409);
    const offError = (await off.json()).error;
    expect(offError.error_key).toBe('assistant_agent_in_use');
    expect(offError.params?.count).toBe('1');

    const del = await request.delete(url, { headers });
    expect(del.status()).toBe(409);
    const delError = (await del.json()).error;
    expect(delError.error_key).toBe('assistant_agent_in_use');
    expect(delError.params?.count).toBe('1');
  });

  test('the actions page saves a prompt-only run_agent action naming the second agent', async ({ page, request }) => {
    // The Untriage transition, which no test moves, so the action this test saves never runs.
    const back = wf().transitions.find((t) => t.from_status === 'open' && t.to_status === 'backlog');
    if (!back) throw new Error('workflow has no open->backlog transition');
    const prompt = 'Check {{display_id}} by hand';
    let savedId: string | undefined;
    try {
      await page.goto(`${BASE_URL}/admin/workflows/${wf().id}/actions`);
      const s = page.getByRole('region', { name: 'Triaged → Backlog', exact: true });
      await s.locator('button[aria-expanded]').click();
      await s.getByRole('button', { name: 'Add action' }).click();
      const dialog = page.getByRole('dialog');
      await expect(dialog.getByRole('heading', { name: 'Add action', exact: true })).toBeVisible();
      await dialog.getByLabel('Action type', { exact: true }).selectOption('run_agent');
      const agent = dialog.getByRole('combobox', { name: 'Agent', exact: true });
      await expect(agent.locator('option', { hasText: AGENT_NAME })).toHaveCount(1);
      await agent.selectOption({ label: AGENT_NAME });
      await expect(agent).toHaveValue(AGENT_KEY);
      await expect(dialog.getByLabel('Skill (optional)', { exact: true })).toHaveValue('');
      await dialog.getByRole('textbox', { name: 'Prompt (optional)', exact: true }).fill(prompt);
      const saved = page.waitForResponse(
        (r) => r.url().includes(`/transitions/${back.id}/actions`) && r.request().method() === 'POST',
      );
      await dialog.getByRole('button', { name: 'Save', exact: true }).click();
      const res = await saved;
      expect(res.ok()).toBe(true);
      savedId = (await res.json()).data.id;
      await expect(dialog).toBeHidden();

      // The row names the agent, not the Assistant, and shows no skill.
      const row = s.getByRole('listitem');
      await expect(row).toHaveCount(1);
      await expect(row.getByText('Run agent', { exact: true })).toBeVisible();
      await expect(row.getByText(AGENT_NAME, { exact: true })).toBeVisible();
      await expect(row.getByText('Assistant', { exact: true })).toHaveCount(0);
      await expect(row.getByText(/^\//)).toHaveCount(0);

      // The API reads back what the form sent.
      const actions = await api.listTransitionActions(request, getAdminToken(), wf().id, back.id);
      expect(actions).toHaveLength(1);
      expect(actions[0]).toMatchObject({ id: savedId, action_type: 'run_agent', agent: AGENT_KEY, skill_name: null, prompt });
    } finally {
      if (savedId) await api.deleteTransitionAction(request, getAdminToken(), wf().id, back.id, savedId);
    }
  });
});
