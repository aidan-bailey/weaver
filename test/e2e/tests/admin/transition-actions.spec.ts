import type { Page } from '@playwright/test';
import { test as base, expect, getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';
import { setUpAgentItem, stubSessions } from '../../lib/loom';
import { randomUUID } from 'crypto';

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';

// The API tests below need no page; the built-in workflow's tests drive the admin pages as the setup admin.
const test = base.extend({
  storageState: async ({}, use) => {
    const state = {
      cookies: [],
      origins: [{ origin: BASE_URL, localStorage: [{ name: 'weaver_token', value: getAdminToken() }] }],
    };
    await use(state as any);
  },
});

// Transition actions (ADEVT-117) through the admin API, against real Postgres:
// the Go tests pin the SQL's shape only. Under tests/admin/ because each test
// creates a system-wide workflow.

const STATUSES: api.WorkflowStatus[] = [
  { name: 'open', display_name: 'Open', category: 'todo', position: 0 },
  { name: 'doing', display_name: 'Doing', category: 'in_progress', position: 1 },
  { name: 'done', display_name: 'Done', category: 'done', position: 2 },
];

function transitionId(wf: api.WorkflowDetail, from: string, to: string): string {
  const t = wf.transitions.find((t) => t.from_status === from && t.to_status === to);
  if (!t) throw new Error(`workflow has no ${from}->${to} transition`);
  return t.id;
}

async function createSystemWorkflow(request: any, adminToken: string): Promise<api.WorkflowDetail> {
  const wf = await api.createWorkflow(request, adminToken, {
    name: `E2E Actions ${randomUUID().slice(0, 8)}`,
    statuses: STATUSES,
    transitions: [
      { from_status: 'open', to_status: 'doing', name: 'Start' },
      { from_status: 'doing', to_status: 'done', name: 'Finish' },
    ],
  });
  return api.getWorkflow(request, adminToken, wf.id);
}

test.describe('Transition actions — admin API', () => {
  test('admin creates, edits, reorders and deletes a transition\'s actions', async ({ request }) => {
    const adminToken = getAdminToken();
    const auth = { Authorization: `Bearer ${adminToken}` };
    const wf = await createSystemWorkflow(request, adminToken);
    try {
      const tid = transitionId(wf, 'open', 'doing');
      const url = api.transitionActionsUrl(wf.id, tid);

      const start = await api.createTransitionAction(request, adminToken, wf.id, tid, {
        action_type: 'start_session',
        prompt: 'Work on {{display_id}}: {{ title }}',
        context_fields: ['description', 'comments'],
      });
      expect(start).toMatchObject({
        transition_id: tid,
        action_type: 'start_session',
        session_policy: 'reuse_or_new',
        context_fields: ['description', 'comments'],
        post_output_as_comment: true,
        enabled: true,
        position: 0,
      });
      expect(start.created_by).toBeTruthy();

      const end = await api.createTransitionAction(request, adminToken, wf.id, tid, { action_type: 'end_session' });
      expect(end).toMatchObject({ session_policy: 'end', prompt: null, context_fields: [], position: 1 });

      // Edit: disable the start action and swap its fields.
      const patched = await request.patch(`${url}/${start.id}`, {
        headers: auth,
        data: { enabled: false, context_fields: ['labels'] },
      });
      expect(patched.status()).toBe(200);
      expect((await patched.json()).data).toMatchObject({ enabled: false, context_fields: ['labels'], position: 0 });

      // Reorder.
      const reordered = await request.put(`${url}/order`, { headers: auth, data: { action_ids: [end.id, start.id] } });
      expect(reordered.status()).toBe(200);
      const order = (await reordered.json()).data as api.TransitionAction[];
      expect(order.map((a) => [a.id, a.position])).toEqual([[end.id, 0], [start.id, 1]]);

      // The admin list includes the disabled action, in position order.
      const listed = await api.listTransitionActions(request, adminToken, wf.id, tid);
      expect(listed.map((a) => a.id)).toEqual([end.id, start.id]);

      // Delete.
      const deleted = await request.delete(`${url}/${end.id}`, { headers: auth });
      expect(deleted.status()).toBe(204);
      expect((await api.listTransitionActions(request, adminToken, wf.id, tid)).map((a) => a.id)).toEqual([start.id]);
    } finally {
      await api.deleteWorkflow(request, adminToken, wf.id);
    }
  });

  test('invalid actions are rejected with a clear error', async ({ request }) => {
    const adminToken = getAdminToken();
    const wf = await createSystemWorkflow(request, adminToken);
    try {
      const url = api.transitionActionsUrl(wf.id, transitionId(wf, 'open', 'doing'));
      const cases: [Record<string, unknown>, string][] = [
        [{ action_type: 'prompt_session' }, 'transition_action_prompt_required'],
        [{ action_type: 'end_session', context_fields: ['secrets'] }, 'transition_action_unknown_context_field'],
        [{ action_type: 'start_session', prompt: 'Do {{titel}}' }, 'transition_action_unknown_placeholder'],
        [{ action_type: 'end_session', session_policy: 'reuse' }, 'transition_action_policy_mismatch'],
      ];
      for (const [data, key] of cases) {
        const res = await request.post(url, { headers: { Authorization: `Bearer ${adminToken}` }, data });
        expect(res.status(), JSON.stringify(data)).toBe(400);
        const body = await res.json();
        expect(body.error.error_key).toBe(key);
        expect(body.error.message).toBeTruthy();
      }
      expect(await api.listTransitionActions(request, adminToken, wf.id, transitionId(wf, 'open', 'doing'))).toEqual([]);
    } finally {
      await api.deleteWorkflow(request, adminToken, wf.id);
    }
  });

  test('actions survive a workflow edit and cascade with their transition and workflow', async ({ request }) => {
    const adminToken = getAdminToken();
    const wf = await createSystemWorkflow(request, adminToken);
    let deleted = false;
    try {
      const kept = transitionId(wf, 'open', 'doing');
      const dropped = transitionId(wf, 'doing', 'done');
      const keptAction = await api.createTransitionAction(request, adminToken, wf.id, kept, {
        action_type: 'start_session',
        prompt: 'Go',
      });
      await api.createTransitionAction(request, adminToken, wf.id, dropped, { action_type: 'end_session' });

      // The workflow editor sends the whole set without transition IDs:
      // rename open->doing, drop doing->done, add done->open.
      const edited = await api.updateWorkflow(request, adminToken, wf.id, {
        statuses: STATUSES,
        transitions: [
          { from_status: 'open', to_status: 'doing', name: 'Begin' },
          { from_status: 'done', to_status: 'open', name: 'Reopen' },
        ],
      });

      // The kept transition keeps its ID, its new name, and its action.
      expect(transitionId(edited, 'open', 'doing')).toBe(kept);
      expect(edited.transitions.find((t) => t.id === kept)?.name).toBe('Begin');
      expect((await api.listTransitionActions(request, adminToken, wf.id, kept)).map((a) => a.id)).toEqual([keptAction.id]);

      // The dropped transition is gone; deleting it succeeded only because
      // its action cascaded.
      const gone = await request.get(api.transitionActionsUrl(wf.id, dropped), {
        headers: { Authorization: `Bearer ${adminToken}` },
      });
      expect(gone.status()).toBe(404);
      expect((await gone.json()).error.error_key).toBe('transition_not_found');

      // Deleting the workflow cascades through its transitions to the action.
      const del = await request.delete(`${process.env.BASE_URL || 'http://localhost:5173'}/api/v1/admin/workflows/${wf.id}`, {
        headers: { Authorization: `Bearer ${adminToken}` },
      });
      expect(del.status()).toBe(204);
      deleted = true;
    } finally {
      if (!deleted) await api.deleteWorkflow(request, adminToken, wf.id);
    }
  });

  test('non-admins are rejected', async ({ request, testUser }) => {
    const adminToken = getAdminToken();
    const wf = await createSystemWorkflow(request, adminToken);
    try {
      const url = api.transitionActionsUrl(wf.id, transitionId(wf, 'open', 'doing'));
      const auth = { Authorization: `Bearer ${testUser.token}` };
      expect((await request.get(url, { headers: auth })).status()).toBe(403);
      expect((await request.post(url, { headers: auth, data: { action_type: 'end_session' } })).status()).toBe(403);
      expect(await api.listTransitionActions(request, adminToken, wf.id, transitionId(wf, 'open', 'doing'))).toEqual([]);
    } finally {
      await api.deleteWorkflow(request, adminToken, wf.id);
    }
  });

  test('actions cannot be attached to a project-scoped workflow', async ({ request, testUser, testProject }) => {
    const adminToken = getAdminToken();
    try {
      const wf = await api.createProjectWorkflow(request, testUser.token, testProject.key, {
        name: `E2E Project Flow ${randomUUID().slice(0, 8)}`,
        statuses: STATUSES,
        transitions: [{ from_status: 'open', to_status: 'doing' }],
      });
      expect(wf.project_id).toBe(testProject.id);

      const res = await request.post(api.transitionActionsUrl(wf.id, transitionId(wf, 'open', 'doing')), {
        headers: { Authorization: `Bearer ${adminToken}` },
        data: { action_type: 'start_session', prompt: 'Go' },
      });
      expect(res.status()).toBe(400);
      expect((await res.json()).error.error_key).toBe('transition_action_project_workflow');
    } finally {
      // Admin specs delete their projects so the admin directory's first page stays stable.
      await api.deleteProject(request, testUser.token, testProject.key).catch(() => {});
    }
  });
});

// The built-in Superpowers Workflow (ADEVT-1465): seeded at API startup with its start and end actions. A project that
// maps its task type to it gets a session, started with the skill's text and a Status section, when a person moves an
// item from Open to Design.
test.describe('Superpowers Workflow', () => {
  const NAME = 'Superpowers Workflow';

  const section = (page: Page, from: string, to: string) => page.getByRole('region', { name: `${from} → ${to}`, exact: true });

  test('the admin list has it, and its Open to Design move starts the skill', async ({ page, request }) => {
    const workflows = await api.listWorkflows(request, getAdminToken());
    expect(workflows.map((w) => w.name)).toContain(NAME);

    await page.goto(`${BASE_URL}/admin/workflows`);
    const row = page.getByRole('link', { name: `Agentic actions for ${NAME}`, exact: true });
    await expect(row).toBeVisible();
    await row.click();
    await expect(page.getByRole('heading', { name: `Agentic actions — ${NAME}`, exact: true })).toBeVisible();

    const start = section(page, 'Open', 'Design');
    await expect(start).toContainText('1 action');
    await start.locator('button[aria-expanded]').click();
    const action = start.getByRole('listitem');
    await expect(action).toHaveCount(1);
    await expect(action).toContainText('Start session');
    await expect(action).toContainText('/superpowers-workflow');
    await expect(action).toContainText('Moved from {{from_status}} to {{to_status}}.');
  });

  test("moving an assigned item from Open to Design starts a session with the skill's text and a Status section", async ({ request, testUser, testProject }) => {
    // Agent set-up, then two moves, the second of which starts the session through the loom stub.
    test.setTimeout(90_000);
    const adminToken = getAdminToken();
    const wf = (await api.listWorkflows(request, adminToken)).find((w) => w.name === NAME);
    expect(wf, `the built-in ${NAME} is seeded`).toBeTruthy();
    try {
      await api.setProjectTypeWorkflow(request, testUser.token, testProject.key, 'task', wf!.id);
      await api.setProjectDefaultWorkflow(request, testUser.token, testProject.key, wf!.id);
      // The item starts in New, the first status; a person's move through the API runs the actions as the UI's does.
      const { item, displayId } = await setUpAgentItem(request, testUser, testProject);
      await api.updateWorkItem(request, testUser.token, testProject.key, item.item_number, { status: 'open' });
      expect((await stubSessions(request)).filter((s) => s.created.title.startsWith(`[${displayId}]`))).toHaveLength(0);

      await api.updateWorkItem(request, testUser.token, testProject.key, item.item_number, { status: 'design' });
      expect((await api.getWorkItem(request, testUser.token, testProject.key, item.item_number)).status).toBe('design');

      await expect
        .poll(async () => (await stubSessions(request)).filter((s) => s.created.title.startsWith(`[${displayId}]`)).length, { timeout: 15_000 })
        .toBe(1);
      const [session] = (await stubSessions(request)).filter((s) => s.created.title.startsWith(`[${displayId}]`));
      // The skill's text is in the prompt (its resolver is wired in the server's main), and so is the Status section.
      expect(session.created.prompt).toContain('## Status');
      expect(session.created.prompt).toContain('## Design (status: design)');
    } finally {
      await api.deleteProject(request, testUser.token, testProject.key).catch(() => {});
    }
  });
});
