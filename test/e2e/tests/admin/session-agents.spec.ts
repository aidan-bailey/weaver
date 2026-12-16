import { randomUUID } from 'crypto';
import type { APIRequestContext, Page } from '@playwright/test';
import { test as base, expect, getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';
import { createAssistantAdmin, resetDock, setAssistantEnabled } from '../../lib/assistant';
import { createWorkspaceRepo, ensureLoomAgent, LOOM_WORKSPACE, stubSessions } from '../../lib/loom';

// Session agents (ADEVT-950), end to end against the loom stub: an admin defines an agent a loom session runs as, a
// session started by hand and one started by a transition action name it, and the session takes the agent's settings
// and shows its name. An agent is global (the Start dialog's "Run as" and every dock's tab read it), so
// playwright.config.ts runs the spec alone, after the whole agent chain, one test at a time. The sessions belong to
// the mover, who is the item's assignee, and starting one opens that user's dock, so the spec runs as an admin of its
// own (see createAssistantAdmin). It turns the global assistant_enabled setting on for the dock's tab row and off at the end, as the
// other assistant specs do, which is also why it runs after them.
let admin: { id: string; email: string; token: string } | undefined;

const test = base.extend({
  storageState: async ({}, use) => {
    const state = {
      cookies: [],
      // Playwright's request fixture reads storageState too, before beforeAll has made the admin.
      origins: admin ? [{ origin: process.env.BASE_URL || 'http://localhost:5173', localStorage: [{ name: 'weaver_token', value: admin.token }] }] : [],
    };
    await use(state as any);
  },
});

test.describe.configure({ mode: 'serial' });

const AGENT_KEY = 'e2e-implementer';
const AGENT_NAME = 'E2E Implementer';
const ROLE_HEADING = `## Your role: ${AGENT_NAME}`;
// Not `high`, the stub workspace's default effort, so an assertion on it holds only if the agent's effort was applied.
const AGENT_EFFORT = 'xhigh';
const FLOW_NAME_PREFIX = 'E2E Session Agents Flow';
const ACTION_PROMPT = 'Work on {{display_id}} as the agent.';

const STATUSES: api.WorkflowStatus[] = [
  { name: 'backlog', display_name: 'Backlog', category: 'todo', position: 0 },
  { name: 'open', display_name: 'Triaged', category: 'todo', position: 1 },
];

let workflow: api.WorkflowDetail | undefined;
let project: { id: string; key: string; name: string } | undefined;
let repoId: string | undefined;
let transitionId: string | undefined;
let agentMade = false;
/** The agent session an item's start made in the stub, by item number. */
const started = new Map<number, { id: number; key: string }>();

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

/** An item in Backlog, linked to the spec's repository and assigned to the spec's admin. */
async function backlogItem(request: APIRequestContext, title: string) {
  const item = await api.createWorkItem(request, specAdmin().token, proj().key, {
    title,
    type: 'task',
    repository_ids: [repoId!],
    assignee_id: specAdmin().id,
  });
  return { item, displayId: `${proj().key}-${item.item_number}` };
}

const sessionsFor = async (request: APIRequestContext, displayId: string) =>
  (await stubSessions(request)).filter((s) => s.created.title.startsWith(`[${displayId}]`));

/** The dock's tab row, which holds the loom tab. */
const dockTabs = (page: Page) => page.getByTestId('dock-tabs');

/** Opens the item, starts its agent through the dialog (as `agentName` when given), and waits for the dialog to close. */
async function startFromDialog(page: Page, itemNumber: number, displayId: string, agentName?: string) {
  await page.goto(`/d/projects/${proj().key}/items/${itemNumber}`);
  await page.getByRole('button', { name: 'Start agent', exact: true }).first().click();
  const dialog = page.getByRole('dialog');
  await expect(dialog.getByRole('heading', { name: `Start an agent on ${displayId}`, exact: true })).toBeVisible();
  // Loom's launch options and the session agents come with the dialog's reads: wait for the account picker they fill.
  await expect(dialog.getByRole('combobox', { name: 'Account', exact: true })).toHaveValue('default');
  const runAs = dialog.getByRole('combobox', { name: 'Run as', exact: true });
  await expect(runAs).toBeVisible();
  if (agentName) {
    await runAs.selectOption({ label: agentName });
    // The agent's model and effort replace the workspace's defaults in the pickers.
    await expect(dialog.getByRole('combobox', { name: 'Model', exact: true })).toHaveValue('opus');
    await expect(dialog.getByRole('combobox', { name: 'Effort', exact: true })).toHaveValue(AGENT_EFFORT);
    await expect(dialog.getByText('Permission mode: auto', { exact: true })).toBeVisible();
  }
  await dialog.getByRole('button', { name: 'Start agent', exact: true }).click();
  await expect(dialog).not.toBeVisible({ timeout: 15000 });
}

/**
 * Moves the item to the `open` status on its page, through the status control, and waits for the item's PATCH
 * (the move's actions run in it; leaving the page first would cancel it). The workflow names `open` "Triaged".
 */
async function moveToOpen(page: Page, itemNumber: number): Promise<void> {
  await page.goto(`/d/projects/${proj().key}/items/${itemNumber}`);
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

test.describe('Session agents', () => {
  test.beforeAll(async ({ request }) => {
    const suffix = randomUUID().slice(0, 8);
    admin = await createAssistantAdmin(request, getAdminToken(), `e2e-session-agents-${suffix}@test.local`, `Session Agents ${suffix}`);
    // A leftover from an aborted run would make the key taken, and an action it left names the agent.
    await api.deleteAssistantAgentAndItsActions(request, getAdminToken(), AGENT_KEY, FLOW_NAME_PREFIX);
    const created = await api.createWorkflow(request, getAdminToken(), {
      name: `${FLOW_NAME_PREFIX} ${suffix}`,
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
    project = await api.createProject(request, specAdmin().token, `SA${suffix.slice(0, 3).toUpperCase()}`, `E2E Session Agents ${suffix}`);
    // The API runs the item type's workflow and the board offers the project default's; point both at this one.
    await api.setProjectTypeWorkflow(request, specAdmin().token, project.key, 'task', workflow.id);
    await api.setProjectDefaultWorkflow(request, specAdmin().token, project.key, workflow.id);
    // The loom agent bot must be a member of the project, as for every agent start.
    await api.addMember(request, specAdmin().token, project.key, await ensureLoomAgent(request, getAdminToken()), 'member');
    repoId = (await createWorkspaceRepo(request, { ...specAdmin(), displayName: '', password: '' }, project)).id;
    // The dock's tab row, where the loom tab shows the agent's name, belongs to the assistant half of the dock.
    await setAssistantEnabled(request, getAdminToken(), true);
    await resetDock(request, specAdmin().token);
  });

  test.afterAll(async ({ request }) => {
    // The transition's actions go first: an agent an action names can't be deleted. List them, so a test that
    // failed after saving the action leaves none behind.
    if (workflow && transitionId) {
      const actions = await api.listTransitionActions(request, getAdminToken(), workflow.id, transitionId).catch(() => []);
      for (const action of actions) {
        await api.deleteTransitionAction(request, getAdminToken(), workflow.id, transitionId, action.id).catch(() => {});
      }
    }
    if (agentMade) await api.deleteAssistantAgent(request, getAdminToken(), AGENT_KEY).catch(() => {});
    if (project) await api.deleteProject(request, specAdmin().token, project.key).catch(() => {});
    if (workflow) await api.deleteWorkflow(request, getAdminToken(), workflow.id).catch(() => {});
    await setAssistantEnabled(request, getAdminToken(), false);
    if (repoId) await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repoId).catch(() => {});
  });

  test('an admin creates a session agent on the Agents page and sees it listed as a Loom session', async ({ page, request }) => {
    agentMade = true; // deleted after the spec even if the page never gets that far
    await page.goto('/admin/assistant-agents');
    await expect(page.getByRole('heading', { name: 'Agents', exact: true })).toBeVisible();
    await page.getByRole('link', { name: 'New agent', exact: true }).click();
    await expect(page).toHaveURL(/\/admin\/assistant-agents\/new$/);

    // The place comes first: a chat agent unless the admin says otherwise.
    await expect(page.getByRole('radio', { name: 'Weaver chat', exact: true })).toBeChecked();
    await page.getByRole('radio', { name: 'Loom session', exact: true }).check();
    await expect(page.getByText('The only tool set a session agent can have.', { exact: true })).toBeVisible();

    await page.getByLabel('Name', { exact: true }).fill(AGENT_NAME);
    await expect(page.getByLabel('Key', { exact: true })).toHaveValue(AGENT_KEY);
    await page.getByLabel('Description', { exact: true }).fill('Implements an item in its repository');
    await page.getByRole('radiogroup', { name: 'Icon', exact: true }).getByRole('radio', { name: 'search', exact: true }).click();
    await page.getByLabel('Instructions', { exact: true }).fill('Implement the item. Marker 950.');
    await page.getByLabel('Model', { exact: true }).fill('opus');
    await page.getByLabel('Effort', { exact: true }).selectOption(AGENT_EFFORT);
    await page.getByLabel('Permission mode', { exact: true }).selectOption('auto');
    await page.getByRole('button', { name: 'Create agent', exact: true }).click();

    await expect(page).toHaveURL(/\/admin\/assistant-agents$/);
    const row = page.getByRole('list', { name: 'Agents', exact: true }).getByRole('link').filter({ hasText: AGENT_NAME });
    await expect(row).toHaveCount(1);
    await expect(row).toContainText('Loom session');
    await expect(row).toContainText(`opus · ${AGENT_EFFORT}`);

    const stored = await api.getAssistantAgent(request, getAdminToken(), AGENT_KEY);
    expect(stored).toMatchObject({
      place: 'session',
      tool_set: 'agent',
      model: 'opus',
      effort: AGENT_EFFORT,
      permission_mode: 'auto',
      account: null,
    });
  });

  test("the Start dialog's Run as picks the agent, and the session takes its settings, tab and comments' mark", async ({ page, request }) => {
    const { item, displayId } = await backlogItem(request, 'Add the export');
    await startFromDialog(page, item.item_number, displayId, AGENT_NAME);

    // What Weaver sent loom: the agent's settings, its tool set and its instructions in the prompt.
    await expect.poll(async () => (await sessionsFor(request, displayId)).length, { timeout: 15000 }).toBe(1);
    const [sent] = await sessionsFor(request, displayId);
    started.set(item.item_number, { id: sent.id, key: sent.created.mcp_servers?.weaver?.env?.WEAVER_API_KEY ?? '' });
    expect(sent.created.workspace).toBe(LOOM_WORKSPACE);
    expect(sent.created.model).toBe('opus');
    expect(sent.created.effort).toBe(AGENT_EFFORT);
    expect(sent.created.permission_mode).toBe('auto');
    expect(sent.created.mcp_servers?.weaver?.env?.WEAVER_TOOLSET).toBe('agent');
    expect(sent.created.prompt).toContain(ROLE_HEADING);
    expect(sent.created.prompt).toContain('Implement the item. Marker 950.');

    // The dock opens on the session, and its tab is the agent's, not "Agent".
    await expect(dockTabs(page).getByRole('button', { name: AGENT_NAME, exact: true })).toBeVisible({ timeout: 15000 });
    await expect(dockTabs(page).getByRole('button', { name: 'Agent', exact: true })).toHaveCount(0);

    // The project's Agents page names the agent on the item's row.
    await page.goto(`/d/projects/${proj().key}/agents`);
    const row = page.getByTestId('agent-row').filter({ hasText: displayId });
    await expect(row).toHaveCount(1, { timeout: 15000 });
    await expect(row).toContainText(AGENT_NAME);
  });

  test("a comment made with the live session's key reads back with the agent, and the item shows it", async ({ page, request }) => {
    const [itemNumber, session] = [...started.entries()][0];
    expect(session.key).toMatch(/^wvk_/);
    const body = 'Implemented the export, ready for review.';
    await api.addComment(request, session.key, proj().key, itemNumber, body);

    const comments = await api.listComments(request, specAdmin().token, proj().key, itemNumber);
    expect(comments.find((c) => c.body === body)?.via_agent).toEqual({ key: AGENT_KEY, name: AGENT_NAME });

    await page.goto(`/d/projects/${proj().key}/items/${itemNumber}`);
    await expect(page.getByText(body, { exact: true })).toBeVisible({ timeout: 15000 });
    await expect(page.getByText(`via ${AGENT_NAME}`, { exact: true })).toBeVisible();
  });

  test("a transition's start_session action names the agent through the form's select, and the move starts the session as it", async ({ page, request }) => {
    // The form: the agent select offers no agent first, and the session agent.
    await page.goto(`/admin/workflows/${wf().id}/actions`);
    const section = page.getByRole('region', { name: 'Backlog → Triaged', exact: true });
    await section.locator('button[aria-expanded]').click();
    await section.getByRole('button', { name: 'Add action' }).click();
    const dialog = page.getByRole('dialog');
    await expect(dialog.getByRole('heading', { name: 'Add action', exact: true })).toBeVisible();
    await dialog.getByLabel('Action type', { exact: true }).selectOption('start_session');
    await dialog.getByLabel('Session policy', { exact: true }).selectOption('new');
    const agent = dialog.getByLabel('Agent', { exact: true });
    await expect(agent.locator('option').first()).toHaveText('No agent');
    await expect(agent).toHaveValue('');
    await agent.selectOption({ label: AGENT_NAME });
    await expect(agent).toHaveValue(AGENT_KEY);
    await dialog.getByRole('textbox', { name: 'Prompt', exact: true }).fill(ACTION_PROMPT);
    await dialog.getByRole('button', { name: 'Save', exact: true }).click();
    await expect(dialog).toBeHidden();
    await expect(section).toContainText('1 action');
    // The action's row names its agent.
    await expect(section).toContainText(AGENT_NAME);

    const [action] = await api.listTransitionActions(request, getAdminToken(), wf().id, transitionId!);
    expect(action).toMatchObject({ action_type: 'start_session', agent: AGENT_KEY });

    // The move: the stub's create carries the agent's settings.
    const { item, displayId } = await backlogItem(request, 'Add the import');
    await moveToOpen(page, item.item_number);
    await expect.poll(async () => (await sessionsFor(request, displayId)).length, { timeout: 30000 }).toBe(1);
    const [sent] = await sessionsFor(request, displayId);
    expect(sent.created.model).toBe('opus');
    expect(sent.created.effort).toBe(AGENT_EFFORT);
    expect(sent.created.permission_mode).toBe('auto');
    expect(sent.created.mcp_servers?.weaver?.env?.WEAVER_TOOLSET).toBe('agent');
    expect(sent.created.prompt).toContain(ROLE_HEADING);
    expect(sent.created.prompt).toContain(`Work on ${displayId} as the agent.`);
  });

  test('a plain start sends no permission mode and the tab says Agent', async ({ page, request }) => {
    const { item, displayId } = await backlogItem(request, 'Add the report');
    await startFromDialog(page, item.item_number, displayId);

    await expect.poll(async () => (await sessionsFor(request, displayId)).length, { timeout: 15000 }).toBe(1);
    const [sent] = await sessionsFor(request, displayId);
    expect(sent.created).not.toHaveProperty('permission_mode');
    expect(sent.created.prompt).not.toContain('## Your role');

    await expect(dockTabs(page).getByRole('button', { name: 'Agent', exact: true })).toBeVisible({ timeout: 15000 });
    await expect(dockTabs(page).getByRole('button', { name: AGENT_NAME, exact: true })).toHaveCount(0);
  });
});
