import { randomUUID } from 'crypto';
import type { APIRequestContext, Page } from '@playwright/test';
import { test as base, expect, getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';
import { createAssistantAdmin, releaseStubRuns, resetDock, setAssistantEnabled, stubTurns } from '../../lib/assistant';

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';

// A transition action that runs an assistant skill unattended (ADEVT-774): an admin moves
// an item across the transition, the API queues a run and a dispatcher starts the mover's
// chat on the item, and the stub runner plays the skill's tool calls (its stub-run and
// stub-run-fail scripts). The API answers each approval itself, so the spec drives only the
// move and the chat's transcript through the page; the rest is set up through the API.
// The run belongs to the mover, who must be a system admin and the item's assignee, so the
// spec runs as an admin of its own (see createAssistantAdmin). playwright.config.ts runs it
// in its own project after admin-assistant, because both switch the global
// assistant_enabled setting.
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

function specAdmin() {
  if (!admin) throw new Error('the spec admin is created in beforeAll');
  return admin;
}

let workflow: api.WorkflowDetail | undefined;
let project: { id: string; key: string; name: string } | undefined;
const skillIds: string[] = [];
let actionId: string | undefined;

function wf(): api.WorkflowDetail {
  if (!workflow) throw new Error('the workflow is created in beforeAll');
  return workflow;
}

function proj() {
  if (!project) throw new Error('the project is created in beforeAll');
  return project;
}

function forwardTransitionId(): string {
  const t = wf().transitions.find((t) => t.from_status === 'backlog' && t.to_status === 'open');
  if (!t) throw new Error('workflow has no backlog->open transition');
  return t.id;
}

/** Adds the action running `skillName` on backlog → open, makes an item in Backlog assigned to the spec's admin, and returns it. */
async function setUpMove(request: APIRequestContext, skillName: string) {
  const action = await api.createTransitionAction(request, getAdminToken(), wf().id, forwardTransitionId(), {
    action_type: 'run_assistant_skill',
    skill_name: skillName,
  });
  // The old type name is an alias: it is saved, and read back, as run_agent naming the Assistant.
  expect(action.action_type).toBe('run_agent');
  expect(action.agent).toBe('assistant');
  actionId = action.id;
  const item = await api.createWorkItem(request, specAdmin().token, proj().key, {
    title: `Run ${skillName}`,
    type: 'task',
    assignee_id: specAdmin().id,
  });
  expect((await api.getWorkItem(request, specAdmin().token, proj().key, item.item_number)).status).toBe('backlog');
  return item;
}

/**
 * Moves the item to the `open` status on its page, through the status control. The workflow names `open`
 * "Triaged", and the page shows that name rather than the translation of `open` ("Open").
 */
async function moveToOpen(page: Page, itemNumber: number): Promise<void> {
  await page.goto(`/d/projects/${proj().key}/items/${itemNumber}`);
  const sidebar = page.getByRole('complementary', { name: 'Properties' });
  const statusSelect = sidebar.locator('div', { has: page.locator('> label', { hasText: /^Status$/ }) }).first().locator('select');
  await expect(statusSelect).toHaveValue('backlog', { timeout: 15000 });
  await statusSelect.selectOption({ label: 'Triaged' });
  await expect(statusSelect).toHaveValue('open', { timeout: 15000 });
}

test.describe('AI assistant: transition action runs a skill', () => {
  test.beforeAll(async ({ request }) => {
    const suffix = randomUUID().slice(0, 8);
    admin = await createAssistantAdmin(request, getAdminToken(), `e2e-asst-run-${suffix}@test.local`, `Assistant Run ${suffix}`);
    await setAssistantEnabled(request, getAdminToken(), true);
    for (const name of ['stub-run', 'stub-run-fail', 'stub-run-hold']) {
      const skill = await api.createAssistantSkill(request, getAdminToken(), '/admin/assistant-skills', {
        name,
        description: `Stub skill ${name}`,
        body: `Do what ${name} says.`,
      });
      skillIds.push(skill.id);
    }
    const created = await api.createWorkflow(request, getAdminToken(), {
      name: `E2E Assistant Run Flow ${suffix}`,
      statuses: STATUSES,
      transitions: [
        { from_status: 'backlog', to_status: 'open', name: 'Triage' },
        { from_status: 'open', to_status: 'backlog', name: 'Untriage' },
      ],
    });
    workflow = await api.getWorkflow(request, getAdminToken(), created.id);
    // A key is a letter and at most 4 more characters: A and 4 hex digits, a new draw on the rare key in use (as testProject does).
    for (let attempt = 0; ; attempt++) {
      const key = `A${randomUUID().slice(0, 4).toUpperCase()}`;
      try {
        project = await api.createProject(request, specAdmin().token, key, `E2E Assistant Run ${suffix}`);
        break;
      } catch (err: any) {
        if (attempt === 2 || !err.message?.includes('already in use')) throw err;
      }
    }
    // The API runs the item type's workflow and the board offers the project default's; point both at this one.
    await api.setProjectTypeWorkflow(request, specAdmin().token, project.key, 'task', workflow.id);
    await api.setProjectDefaultWorkflow(request, specAdmin().token, project.key, workflow.id);
    await resetDock(request, specAdmin().token);
  });

  test.afterEach(async ({ request }) => {
    if (actionId && workflow) {
      await api.deleteTransitionAction(request, getAdminToken(), workflow.id, forwardTransitionId(), actionId).catch(() => {});
    }
    actionId = undefined;
  });

  test.afterAll(async ({ request }) => {
    await releaseStubRuns(request).catch(() => 0);
    // A failure here still fails the spec; the assistant still goes off for the specs after this one, and the
    // deletes still run.
    try {
      await api.deleteSystemSetting(request, getAdminToken(), 'assistant_run_concurrency');
    } finally {
      try {
        await setAssistantEnabled(request, getAdminToken(), false);
      } finally {
        for (const id of skillIds) await api.deleteAssistantSkill(request, getAdminToken(), id).catch(() => {});
        if (project) await api.deleteProject(request, specAdmin().token, project.key).catch(() => {});
        if (workflow) await api.deleteWorkflow(request, getAdminToken(), workflow.id).catch(() => {});
      }
    }
  });

  test('moving an item runs the skill and only allowed changes land', async ({ page, request }) => {
    test.setTimeout(120_000);
    const item = await setUpMove(request, 'stub-run');
    // A person's own comment, to show beside the run's: it carries no "via" mark.
    await api.addComment(request, specAdmin().token, proj().key, item.item_number, 'Mine.');
    await moveToOpen(page, item.item_number);

    await expect
      .poll(async () => (await stubTurns(request)).some((t) => t.text.includes('<skill name="stub-run"') && t.key_email === specAdmin().email), { timeout: 60_000 })
      .toBe(true);

    // Only the priority and the new comment land; the status stays where the move put it.
    await expect
      .poll(async () => (await api.getWorkItem(request, specAdmin().token, proj().key, item.item_number)).priority, { timeout: 60_000 })
      .toBe('high');
    await expect
      .poll(async () => (await api.listComments(request, specAdmin().token, proj().key, item.item_number)).map((c) => c.body), { timeout: 60_000 })
      .toContain('Stub run hand-off.');
    expect((await api.getWorkItem(request, specAdmin().token, proj().key, item.item_number)).status).toBe('open');

    // The run wrote with the chat's key, so its comment is marked with the agent; the person's is not.
    const comments = await api.listComments(request, specAdmin().token, proj().key, item.item_number);
    expect(comments.find((c) => c.body === 'Stub run hand-off.')?.via_agent).toEqual({ key: 'assistant', name: 'Assistant' });
    expect(comments.find((c) => c.body === 'Mine.')?.via_agent).toBeUndefined();

    // The page shows the same marks. Each absence is judged after the response it depends on.
    const itemPath = `/api/v1/default/projects/${proj().key}/items/${item.item_number}`;
    const isGet = (suffix: string) => (r: { url(): string; request(): { method(): string } }) =>
      new URL(r.url()).pathname === itemPath + suffix && r.request().method() === 'GET';
    const commentsLoaded = page.waitForResponse(isGet('/comments'));
    await page.reload();
    await commentsLoaded;
    const handOff = page.getByTestId('comment').filter({ hasText: 'Stub run hand-off.' });
    await expect(handOff).toHaveCount(1);
    await expect(handOff.getByText('via Assistant', { exact: true })).toBeVisible();
    const mine = page.getByTestId('comment').filter({ hasText: 'Mine.' });
    await expect(mine).toHaveCount(1);
    await expect(mine.getByText(/^via /)).toHaveCount(0);

    const eventsLoaded = page.waitForResponse(isGet('/events'));
    await page.getByRole('button', { name: 'Activity', exact: true }).click();
    await eventsLoaded;
    const priorityChange = page.getByTestId('activity-event').filter({ hasText: 'changed Priority' });
    await expect(priorityChange).toHaveCount(1);
    await expect(priorityChange.getByText('via Assistant', { exact: true })).toBeVisible();
    const statusChange = page.getByTestId('activity-event').filter({ hasText: 'changed Status' });
    await expect(statusChange).toHaveCount(1);
    await expect(statusChange.getByText(/^via /)).toHaveCount(0);

    // The page looked up the item's chat before the run made it and holds a draft; the open dock polls
    // the chat list while it shows the draft, and the run's chat replaces it.
    await page.getByTestId('assistant-toggle').click();
    const panel = page.getByTestId('dock');
    await expect(panel).toBeVisible();
    await expect(panel.getByTestId('assistant-user-run')).toHaveText('Run by moving Backlog → Triaged', { timeout: 30_000 });
    const resolved = panel.getByTestId('assistant-approval-resolved');
    await expect(resolved).toHaveCount(4, { timeout: 30_000 });
    await expect(resolved.filter({ hasText: "Approved by the move's rules" })).toHaveCount(2);
    await expect(resolved.filter({ hasText: 'Refused: an unattended run may not change status' })).toHaveCount(1);
    await expect(resolved.filter({ hasText: 'Refused: an unattended run may not edit existing comments' })).toHaveCount(1);
    await expect(resolved.getByRole('button')).toHaveCount(0);
    await expect(panel.getByTestId('assistant-approval')).toHaveCount(0);
    await expect(panel.getByText('Run done.', { exact: true })).toBeVisible();
  });

  test('a failing run leaves a note', async ({ page, request }) => {
    test.setTimeout(120_000);
    const item = await setUpMove(request, 'stub-run-fail');
    await moveToOpen(page, item.item_number);

    await expect
      .poll(
        async () => {
          const comments = await api.listComments(request, specAdmin().token, proj().key, item.item_number);
          return comments.some(
            (c) => c.body.startsWith('**`/stub-run-fail` failed.**') && c.body.includes('it failed: the assistant reported an error (turn_failed).'),
          );
        },
        { timeout: 60_000 },
      )
      .toBe(true);

    // The failure note is written by the run service, not with the chat's key: no mark, in the API or on the page.
    const comments = await api.listComments(request, specAdmin().token, proj().key, item.item_number);
    const note = comments.find((c) => c.body.startsWith('**`/stub-run-fail` failed.**'));
    expect(note).toBeDefined();
    expect(note?.via_agent).toBeUndefined();

    // The page loaded before the run wrote its note and its failure event; a reload reads both as they are now,
    // and the absence checks below are judged after the comments response.
    const commentsLoaded = page.waitForResponse(
      (r) => new URL(r.url()).pathname === `/api/v1/default/projects/${proj().key}/items/${item.item_number}/comments` && r.request().method() === 'GET',
    );
    await page.reload();
    await commentsLoaded;
    const noteOnPage = page.getByTestId('comment').filter({ hasText: '/stub-run-fail' });
    await expect(noteOnPage).toHaveCount(1);
    await expect(noteOnPage.getByText(/^via /)).toHaveCount(0);

    await page.getByRole('button', { name: 'Activity', exact: true }).click();
    await expect(
      page.getByText('action 1 (Run agent) failed on Backlog → Triaged: The assistant run failed (turn_failed)'),
    ).toBeVisible({ timeout: 15000 });
  });

  test('the admin changes the run limit on the Features card and the dispatcher follows it without a restart', async ({ page, request }) => {
    test.setTimeout(180_000);
    const first = await setUpMove(request, 'stub-run-hold');
    const second = await api.createWorkItem(request, specAdmin().token, proj().key, {
      title: 'Run stub-run-hold too',
      type: 'task',
      assignee_id: specAdmin().id,
    });
    // The held turns of this test's items: each is a run the dispatcher started and that is still running.
    const items = [first.item_number, second.item_number].map((n) => new RegExp(`/${proj().key}-${n}(?!\\d)`));
    const heldRuns = async () =>
      (await stubTurns(request)).filter((t) => t.text.startsWith('<skill name="stub-run-hold"') && items.some((re) => re.test(t.text))).length;
    try {
      await page.goto('/admin/features');
      const card = page.getByTestId('assistant-card');
      const line = card.getByTestId('assistant-limits');
      const field = card.getByTestId('assistant-run-concurrency');
      const save = card.getByRole('button', { name: 'Save unattended runs at once', exact: true });
      await expect(field).toHaveAttribute('placeholder', '2', { timeout: 10000 });
      await field.fill('1');
      await save.click();
      await expect(line).toContainText('unattended runs at once: 1');

      // At 1, one run starts and the other waits for it.
      for (const n of [first.item_number, second.item_number]) {
        await api.updateWorkItem(request, specAdmin().token, proj().key, n, { status: 'open' });
      }
      await expect.poll(heldRuns, { timeout: 60_000 }).toBe(1);
      // More than one dispatcher pass (every 10 seconds) goes by with the second run still waiting.
      await page.waitForTimeout(12_000);
      expect(await heldRuns()).toBe(1);

      // Raised to 2, the next pass (woken by the save) starts the waiting run: no restart.
      await field.fill('2');
      await save.click();
      await expect(line).toContainText('unattended runs at once: 2');
      await expect.poll(heldRuns, { timeout: 30_000 }).toBe(2);
      expect(await releaseStubRuns(request)).toBe(2);

      // Cleared: back to the default (ASSISTANT_RUN_CONCURRENCY, unset in the E2E stack, so 2).
      await field.fill('');
      await save.click();
      await page.reload();
      await expect(line).toContainText('unattended runs at once: 2', { timeout: 10000 });
      await expect(field).toHaveValue('');
    } finally {
      await releaseStubRuns(request).catch(() => 0);
      await api.deleteSystemSetting(request, getAdminToken(), 'assistant_run_concurrency');
    }
  });
});
