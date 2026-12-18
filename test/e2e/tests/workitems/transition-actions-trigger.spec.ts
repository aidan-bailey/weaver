import { randomUUID } from 'crypto';
import type { APIRequestContext, Locator, Page, Response } from '@playwright/test';
import { test, expect, getAdminToken, type TestProject, type TestUser } from '../../lib/fixtures';
import * as api from '../../lib/api';
import {
  addStubWorkspace, BASE_URL, createWorkspaceRepo, driveAgent, LOOM_WORKSPACE, loomSessionId, pauseStubSession, PULL_BRANCH, setStubBranch, setStubCreateFaults, setUpAgentItem,
  setUpPullRequestItem, startAgentAndWait, stubSessions,
} from '../../lib/loom';
import { openThroughApi } from '../../lib/pullRequests';

// A person's move across a workflow transition runs that transition's agentic
// actions (through the loom stub here) and reports the first failure as a
// warning while the move stands. Data is set up through the API; only the move,
// the banner and the Activity tab go through the page.

const STATUSES = [
  { name: 'open', display_name: 'Open', category: 'todo', position: 0 },
  { name: 'in_progress', display_name: 'In Progress', category: 'in_progress', position: 1 },
  { name: 'in_review', display_name: 'In Review', category: 'in_progress', position: 2 },
  { name: 'done', display_name: 'Done', category: 'done', position: 3 },
];

async function createExampleWorkflow(request: APIRequestContext) {
  const adminToken = getAdminToken();
  const created = await api.createWorkflow(request, adminToken, {
    name: `E2E Trigger ${randomUUID().slice(0, 8)}`,
    statuses: STATUSES,
    transitions: [
      { from_status: 'open', to_status: 'in_progress', name: 'Start Work' },
      { from_status: 'open', to_status: 'done', name: 'Skip to Done' },
      { from_status: 'in_progress', to_status: 'open', name: 'Reopen' },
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

/** A status column of the board, named by its heading. */
const column = (page: Page, name: string) => page.getByRole('region', { name, exact: true });

/** The draggable card titled `title` on the board. */
const card = (page: Page, title: string) => page.locator('div[draggable]').filter({ hasText: title });

/** The amber transition warning box (the board's red request-error alert has other text). */
const warning = (page: Page) => page.getByRole('alert').filter({ hasText: 'Moved from' });

async function openBoard(page: Page, projectKey: string) {
  await page.goto(`/d/projects/${projectKey}/items?view=board`);
  await expect(column(page, 'Open')).toBeVisible({ timeout: 10000 });
}

/** Moves a card with its "…" menu, as a person does. */
async function moveCard(page: Page, title: string, toStatus: string) {
  const c = card(page, title);
  await c.getByRole('button', { name: '…', exact: true }).click();
  await c.getByRole('button', { name: toStatus, exact: true }).click();
}

/** Moves the card and returns the answer of the PATCH that runs the actions: leaving the page first would cancel it mid-run. */
async function moveAndAwaitPatch(page: Page, itemNumber: number, title: string, toStatus: string): Promise<Response> {
  const moved = page.waitForResponse((r) => r.request().method() === 'PATCH' && new URL(r.url()).pathname.endsWith(`/items/${itemNumber}`));
  await moveCard(page, title, toStatus);
  const res = await moved;
  expect(res.status()).toBe(200);
  return res;
}

/**
 * Checks that a move's PATCH answer reports no failed action, then that the board shows no failed-action banner.
 * The banner is drawn only from that answer's warnings, so reading the answer first keeps the absence check from
 * passing before the page has the answer.
 */
async function expectNoFailedAction(page: Page, moved: Response) {
  const warnings: { code: string }[] = (await moved.json()).data.warnings ?? [];
  expect(warnings.map((w) => w.code)).not.toContain('transition_action_failed');
  await expect(page.getByRole('alert').filter({ hasText: 'failed' })).toHaveCount(0);
}

const sessionsFor = async (request: APIRequestContext, displayId: string) =>
  (await stubSessions(request)).filter((s) => s.created.title.startsWith(`[${displayId}]`));

type MoveAction = { from: string; to: string; input: Partial<Omit<api.TransitionAction, 'id' | 'transition_id' | 'position' | 'created_by'>> };
/** What a set-up gives the test body: at least the item and its display ID. */
type AgentItemSetUp = { item: { item_number: number }; displayId: string };
type SetUp<T extends AgentItemSetUp> = (request: APIRequestContext, testUser: TestUser, testProject: TestProject) => Promise<T>;

/**
 * A system workflow with `actions` added, set as the project's Task and default workflow before `setUp` makes the item,
 * so the item starts in Open. The workflow is removed afterwards (the project may still hold it; then it stays).
 */
async function withWorkflowUsing<T extends AgentItemSetUp>(
  request: APIRequestContext,
  testUser: TestUser,
  testProject: TestProject,
  actions: MoveAction[],
  setUp: SetUp<T>,
  body: (setup: T) => Promise<void>,
) {
  const adminToken = getAdminToken();
  const wf = await createExampleWorkflow(request);
  try {
    for (const a of actions) {
      await api.createTransitionAction(request, adminToken, wf.id, tid(wf, a.from, a.to), a.input);
    }
    await api.setProjectTypeWorkflow(request, testUser.token, testProject.key, 'task', wf.id);
    // The board offers the moves of the project's default workflow; the API runs the item type's. Point both at this one.
    await api.setProjectDefaultWorkflow(request, testUser.token, testProject.key, wf.id);
    await body(await setUp(request, testUser, testProject));
  } finally {
    await api.deleteWorkflow(request, adminToken, wf.id).catch(() => {});
  }
}

/** withWorkflowUsing with the item setUpAgentItem makes. */
function withWorkflow(
  request: APIRequestContext,
  testUser: TestUser,
  testProject: TestProject,
  actions: MoveAction[],
  body: (setup: Awaited<ReturnType<typeof setUpAgentItem>>) => Promise<void>,
) {
  return withWorkflowUsing(request, testUser, testProject, actions, setUpAgentItem, body);
}

test.describe('Transition actions on a person\'s move', () => {
  test('a configured move starts the agent with the rendered prompt', async ({ page, request, testUser, testProject }) => {
    await withWorkflow(
      request, testUser, testProject,
      [{ from: 'open', to: 'in_progress', input: { action_type: 'start_session', session_policy: 'new', prompt: 'Plan the work on {{display_id}}.' } }],
      async ({ item, displayId }) => {
        await openBoard(page, testProject.key);
        await expect(card(page, 'Fix login redirect')).toBeVisible({ timeout: 10000 });

        const moved = await moveAndAwaitPatch(page, item.item_number, 'Fix login redirect', 'In Progress');
        await expect(column(page, 'In Progress').locator('div[draggable]').filter({ hasText: 'Fix login redirect' })).toBeVisible({ timeout: 10000 });

        await expect.poll(async () => (await sessionsFor(request, displayId)).length, { timeout: 15000 }).toBe(1);
        const [session] = await sessionsFor(request, displayId);
        expect(session.created.prompt).toContain(`Plan the work on ${displayId}.`);
        await expectNoFailedAction(page, moved);

        await page.goto(`/d/projects/${testProject.key}/items/${item.item_number}`);
        await page.getByRole('button', { name: 'Activity', exact: true }).click();
        await expect(page.getByText('ran action 1 (Start session) on Open → In Progress')).toBeVisible({ timeout: 10000 });
      },
    );
  });

  /**
   * The project's home repository, in a loom workspace of its own, and an item linked to none and one linked to two
   * repositories (the item setUpAgentItem made links one). The linked repositories stay on LOOM_WORKSPACE, so a
   * session's workspace tells which repository it runs in.
   */
  async function setUpHomeItems(
    request: APIRequestContext,
    testUser: TestUser,
    testProject: TestProject,
    first: { id: string; name: string },
  ) {
    const homeWorkspace = `e2e-home-${randomUUID().slice(0, 8)}`;
    await addStubWorkspace(request, homeWorkspace, 'other');
    const home = await createWorkspaceRepo(request, testUser, testProject, 'default', homeWorkspace);
    const second = await createWorkspaceRepo(request, testUser, testProject);
    expect((await api.setProjectHomeRepository(request, testUser.token, testProject.key, home.id)).status).toBe(200);
    const newItem = async (title: string, repository_ids: string[]) => {
      const item = await api.createWorkItem(request, testUser.token, testProject.key, { title, type: 'task', repository_ids, assignee_id: testUser.id });
      return { title, itemNumber: item.item_number, displayId: `${testProject.key}-${item.item_number}` };
    };
    const none = await newItem('No repository item', []);
    const two = await newItem('Two repositories item', [first.id, second.id]);
    return { home, homeWorkspace, second, none, two };
  }

  test('a start with the home-repository switch runs on items with none and two repositories', async ({ page, request, testUser, testProject }) => {
    await withWorkflow(
      request, testUser, testProject,
      [{ from: 'open', to: 'in_progress', input: { action_type: 'start_session', session_policy: 'new', prompt: 'Plan the work on {{display_id}}.', allow_home_repo: true } }],
      async ({ repo }) => {
        const { home, homeWorkspace, second, none, two } = await setUpHomeItems(request, testUser, testProject, repo);
        await openBoard(page, testProject.key);
        for (const item of [none, two]) {
          await expect(card(page, item.title)).toBeVisible({ timeout: 10000 });
          const moved = await moveAndAwaitPatch(page, item.itemNumber, item.title, 'In Progress');
          await expect(column(page, 'In Progress').locator('div[draggable]').filter({ hasText: item.title })).toBeVisible({ timeout: 10000 });
          await expect.poll(async () => (await sessionsFor(request, item.displayId)).length, { timeout: 15000 }).toBe(1);
          await expectNoFailedAction(page, moved);
        }

        const [sentNone] = await sessionsFor(request, none.displayId);
        const [sentTwo] = await sessionsFor(request, two.displayId);
        expect(homeWorkspace).not.toBe(LOOM_WORKSPACE);
        for (const sent of [sentNone, sentTwo]) {
          // The home repository's workspace, not the linked repositories' LOOM_WORKSPACE.
          expect(sent.created.workspace).toBe(homeWorkspace);
          expect(sent.created.prompt).toContain("the project's home repository");
          expect(sent.created.prompt).toContain(home.name);
        }
        expect(sentNone.created.prompt).toContain('linked to no repository');
        expect(sentTwo.created.prompt).toContain('linked to 2 repositories');
        expect(sentTwo.created.prompt).toContain(repo.name);
        expect(sentTwo.created.prompt).toContain(second.name);
      },
    );
  });

  test('a start without the switch is refused on both items', async ({ page, request, testUser, testProject }) => {
    await withWorkflow(
      request, testUser, testProject,
      [{ from: 'open', to: 'in_progress', input: { action_type: 'start_session', session_policy: 'new', prompt: 'Plan the work on {{display_id}}.' } }],
      async ({ repo }) => {
        // The project has a home repository, so only the missing switch can refuse the starts.
        const { none, two } = await setUpHomeItems(request, testUser, testProject, repo);
        await openBoard(page, testProject.key);
        for (const item of [none, two]) {
          await expect(card(page, item.title)).toBeVisible({ timeout: 10000 });
          await moveCard(page, item.title, 'In Progress');
          await expect(warning(page)).toContainText('Moved from Open to In Progress, but action 1 of 1 (Start session) failed', { timeout: 15000 });
          await expect(column(page, 'In Progress').locator('div[draggable]').filter({ hasText: item.title })).toBeVisible({ timeout: 10000 });
          expect(await sessionsFor(request, item.displayId)).toHaveLength(0);
          await page.reload();
          await expect(column(page, 'Open')).toBeVisible({ timeout: 10000 });
        }
      },
    );
  });

  test('a move that ends the session and starts a new one starts it once the close is done', async ({ page, request, testUser, testProject }) => {
    // The old session closes on the worker's 30 s ticks (final prompt, wrap-up, then pause, copy, archive, kill),
    // and the queued start runs on a 15 s tick after that.
    test.setTimeout(240000);
    await withWorkflow(
      request, testUser, testProject,
      [
        { from: 'open', to: 'in_progress', input: { action_type: 'end_session', session_policy: 'end', prompt: 'Push your branch and say where it is.' } },
        { from: 'open', to: 'in_progress', input: { action_type: 'start_session', session_policy: 'new', prompt: 'Plan the next stage of {{display_id}}.' } },
      ],
      async ({ item, displayId }) => {
        // The old session is Ready, so it takes the final prompt and the wrap-up. Starting it by hand moved the
        // item to In Progress; put it back to Open so the board's move is Open -> In Progress (Reopen has no actions).
        await startAgentAndWait(request, testUser, testProject.key, item.item_number);
        await driveAgent(request, testUser, testProject.key, item.item_number, 'finished');
        await api.updateWorkItem(request, testUser.token, testProject.key, item.item_number, { status: 'open' });

        await openBoard(page, testProject.key);
        await expect(card(page, 'Fix login redirect')).toBeVisible({ timeout: 10000 });
        const moved = await moveAndAwaitPatch(page, item.item_number, 'Fix login redirect', 'In Progress');
        await expect(column(page, 'In Progress').locator('div[draggable]').filter({ hasText: 'Fix login redirect' })).toBeVisible({ timeout: 10000 });
        await expectNoFailedAction(page, moved);

        await page.goto(`/d/projects/${testProject.key}/items/${item.item_number}`);
        await page.getByRole('button', { name: 'Agents panel', exact: true }).click();
        await expect(page.getByText('A new session starts once this one has closed.')).toBeVisible({ timeout: 15000 });

        await expect.poll(async () => (await sessionsFor(request, displayId)).length, { timeout: 210000 }).toBe(2);
        // The stub lists sessions in no fixed order: tell them apart by what each was started with.
        const sessions = await sessionsFor(request, displayId);
        const second = sessions.find((s) => s.created.prompt.includes('Plan the next stage of'))!;
        const first = sessions.find((s) => s !== second)!;
        // The final prompt goes out as its own turn (with a reply hint after it), then the wrap-up.
        const finalPrompt = first.replies.findIndex((r) => r.startsWith('Push your branch and say where it is.'));
        expect(finalPrompt).toBeGreaterThanOrEqual(0);
        expect(first.replies.findIndex((r, i) => i > finalPrompt && r.includes('Minors'))).toBeGreaterThan(finalPrompt);
        expect(first.paused).toBe(true);
        expect(first.killed).toBe(true);
        expect(second.created.prompt).toContain(`Plan the next stage of ${displayId}.`);

        await page.getByRole('button', { name: 'Activity', exact: true }).click();
        await expect(page.getByText('queued action 2 (Start session) on Open → In Progress; it starts once the current session has closed')).toBeVisible({ timeout: 10000 });
        await expect(page.getByText('ran action 2 (Start session) on Open → In Progress')).toBeVisible({ timeout: 10000 });
      },
    );
  });

  test('a start that continues the branch sends it and takes over the pull request', async ({ page, request, testUser, testProject }) => {
    // The pull request waits up to 60 s for its head, the old session closes on the worker's 30 s ticks, and the
    // queued start runs on a 15 s tick after that. The waits add up to 325 s (15 s for the first session, 60 s for
    // the head, 10 s for the board, 210 s for the second session, 30 s for the hand-over), so the test gets 360 s.
    test.setTimeout(360000);
    await withWorkflowUsing(
      request, testUser, testProject,
      [
        { from: 'open', to: 'in_progress', input: { action_type: 'end_session', session_policy: 'end', prompt: 'Commit and push your branch.' } },
        { from: 'open', to: 'in_progress', input: { action_type: 'start_session', session_policy: 'new', continue_branch: true, prompt: 'Continue {{display_id}}.' } },
      ],
      setUpPullRequestItem,
      async ({ item, displayId }) => {
        await startAgentAndWait(request, testUser, testProject.key, item.item_number);

        // Open a pull request over the first session's branch, as the page does.
        const pr = await openThroughApi(request, testUser, testProject, item, 'Add the pull helper');
        const headers = { Authorization: `Bearer ${testUser.token}` };
        const itemUrl = `${BASE_URL}/api/v1/default/projects/${testProject.key}/items/${item.item_number}`;

        const agentSession = async () => (await (await request.get(`${itemUrl}/agent-session`, { headers })).json()).data;
        const firstRowId: string = (await agentSession()).session.id;
        // The first session's row holds its branch now. Clear the stub's branch for the item's titles, so only the
        // `branch` the continuing start sends can make the second session report PULL_BRANCH (else it is `agent/<id>`).
        await setStubBranch(request, `[${displayId}]`, '');

        // Finish the agent and put the item back to Open, so the board's move is Open -> In Progress.
        await driveAgent(request, testUser, testProject.key, item.item_number, 'finished');
        await api.updateWorkItem(request, testUser.token, testProject.key, item.item_number, { status: 'open' });

        await openBoard(page, testProject.key);
        await expect(card(page, 'Fix login redirect')).toBeVisible({ timeout: 10000 });
        await moveAndAwaitPatch(page, item.item_number, 'Fix login redirect', 'In Progress');

        await expect.poll(async () => (await sessionsFor(request, displayId)).length, { timeout: 210000 }).toBe(2);
        const sessions = await sessionsFor(request, displayId);
        const second = sessions.find((s) => s.created.prompt.includes(`Continue ${displayId}.`))!;
        const first = sessions.find((s) => s !== second)!;
        expect(second.created.branch).toBe(PULL_BRANCH);
        expect(second.branch).toBe(PULL_BRANCH);
        expect(first.branch).toBe(PULL_BRANCH);
        expect(first.created.branch).toBeUndefined();
        expect(second.created.prompt).toContain(PULL_BRANCH);

        // The pull request now belongs to the new session.
        await expect.poll(async () => {
          const data = await agentSession();
          return data.session.id !== firstRowId && data.pull_request?.number === pr.number;
        }, { timeout: 30000 }).toBe(true);
      },
    );
  });

  const START_ON_MOVE: MoveAction[] = [
    { from: 'open', to: 'in_progress', input: { action_type: 'start_session', session_policy: 'new', prompt: 'Plan the work on {{display_id}}.' } },
  ];
  const FIRST_TURN = 'I read the item and have a question before I start.';

  // The stub's fault is global to the stub, so it names the item's title: another spec's start can't spend it.
  // The worker's loom.queued_starts task runs every 15 s and retries back off at 15 s, 30 s, then 1 min.

  test('a start loom answered with a dropped connection is adopted, not started twice', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(150000);
    await withWorkflow(request, testUser, testProject, START_ON_MOVE, async ({ item, displayId }) => {
      await setStubCreateFaults(request, { drop_after: 1, title_prefix: `[${displayId}]` });
      try {
        await openBoard(page, testProject.key);
        await expect(card(page, 'Fix login redirect')).toBeVisible({ timeout: 10000 });
        await moveAndAwaitPatch(page, item.item_number, 'Fix login redirect', 'In Progress');
        await expect(warning(page)).toContainText("Loom couldn't be reached. Weaver keeps trying until", { timeout: 15000 });

        // Loom made the session before it dropped the answer: the retry finds it by its title and adopts it.
        await page.goto(`/d/projects/${testProject.key}/items/${item.item_number}`);
        await page.getByRole('button', { name: 'Agents panel', exact: true }).click();
        await expect(page.getByText(FIRST_TURN)).toBeVisible({ timeout: 90000 });
        expect(await sessionsFor(request, displayId)).toHaveLength(1);
      } finally {
        await setStubCreateFaults(request, { title_prefix: `[${displayId}]` });
      }
    });
  });

  test('a start is retried once loom is back', async ({ page, request, testUser, testProject }) => {
    // Two dropped creates: the move's try, then the first retry (about 15 s on), then the next one 30 s after.
    test.setTimeout(240000);
    await withWorkflow(request, testUser, testProject, START_ON_MOVE, async ({ item, displayId }) => {
      await setStubCreateFaults(request, { drop_before: 2, title_prefix: `[${displayId}]` });
      try {
        await openBoard(page, testProject.key);
        await expect(card(page, 'Fix login redirect')).toBeVisible({ timeout: 10000 });
        await moveAndAwaitPatch(page, item.item_number, 'Fix login redirect', 'In Progress');
        await expect(warning(page)).toContainText("Loom couldn't be reached. Weaver keeps trying until", { timeout: 15000 });

        await page.goto(`/d/projects/${testProject.key}/items/${item.item_number}`);
        await page.getByRole('button', { name: 'Agents panel', exact: true }).click();
        // A connection the stub closes after Weaver sent the request is "no clear answer" (the client can't know the
        // create wasn't read), so the tab says Weaver is checking whether it started; only a connection that was never
        // made reads "tries again at". Both retry.
        await expect(page.getByText(/Weaver is checking whether it started, until/)).toBeVisible({ timeout: 15000 });
        expect(await sessionsFor(request, displayId)).toHaveLength(0);

        // No further move: the worker's retries start it.
        await expect(page.getByText(FIRST_TURN)).toBeVisible({ timeout: 180000 });
        expect(await sessionsFor(request, displayId)).toHaveLength(1);
      } finally {
        await setStubCreateFaults(request, { title_prefix: `[${displayId}]` });
      }
    });
  });

  test('a reuse-or-new start on a paused session resumes it and sends the prompt once', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(150000);
    await withWorkflow(
      request, testUser, testProject,
      [{ from: 'open', to: 'in_progress', input: { action_type: 'start_session', session_policy: 'reuse_or_new', prompt: 'Carry on with {{display_id}}.' } }],
      async ({ item, displayId }) => {
        // Starting by hand moved the item to In Progress: put it back so the board's move is Open -> In Progress.
        await startAgentAndWait(request, testUser, testProject.key, item.item_number);
        await pauseStubSession(request, await loomSessionId(request, testUser, testProject.key, item.item_number));
        await api.updateWorkItem(request, testUser.token, testProject.key, item.item_number, { status: 'open' });

        await openBoard(page, testProject.key);
        await expect(card(page, 'Fix login redirect')).toBeVisible({ timeout: 10000 });
        await expectNoFailedAction(page, await moveAndAwaitPatch(page, item.item_number, 'Fix login redirect', 'In Progress'));

        await page.goto(`/d/projects/${testProject.key}/items/${item.item_number}`);
        await page.getByRole('button', { name: 'Agents panel', exact: true }).click();
        await expect(page.getByText("The move's prompt is sent once this session is ready.")).toBeVisible({ timeout: 15000 });

        // The worker resumes the session, then sends the prompt, once.
        const prompted = async () => {
          const [session] = await sessionsFor(request, displayId);
          return session.replies.filter((r) => r.includes(`Carry on with ${displayId}.`)).length;
        };
        await expect.poll(prompted, { timeout: 90000 }).toBe(1);
        const sessions = await sessionsFor(request, displayId);
        expect(sessions).toHaveLength(1);
        expect(sessions[0].resumes).toBe(1);
        expect(sessions[0].paused).toBe(false);
        // The queued row is gone: the prompt reached the session exactly once, not once at the first poll.
        await expect(page.getByText("The move's prompt is sent once this session is ready.")).toHaveCount(0, { timeout: 15000 });
        expect(await prompted()).toBe(1);
      },
    );
  });

  test('a failing action shows the banner and the move stands', async ({ page, request, testUser, testProject }) => {
    await withWorkflow(
      request, testUser, testProject,
      [{ from: 'open', to: 'in_progress', input: { action_type: 'prompt_session', session_policy: 'reuse', prompt: 'Review it.' } }],
      async ({ item }) => {
        await openBoard(page, testProject.key);
        await expect(card(page, 'Fix login redirect')).toBeVisible({ timeout: 10000 });

        await moveCard(page, 'Fix login redirect', 'In Progress');

        await expect(warning(page)).toContainText(
          'Moved from Open to In Progress, but action 1 of 1 (Prompt session) failed: This item has no active agent session to prompt.',
        );
        expect((await api.getWorkItem(request, testUser.token, testProject.key, item.item_number)).status).toBe('in_progress');

        await page.reload();
        await expect(column(page, 'In Progress').locator('div[draggable]').filter({ hasText: 'Fix login redirect' })).toBeVisible({ timeout: 10000 });
      },
    );
  });

  test('a mover who is not the assignee runs nothing', async ({ page, request, testUser, testProject }) => {
    await withWorkflow(
      request, testUser, testProject,
      [{ from: 'open', to: 'in_progress', input: { action_type: 'start_session', session_policy: 'new', prompt: 'Plan the work on {{display_id}}.' } }],
      async ({ item, displayId }) => {
        await api.updateWorkItem(request, testUser.token, testProject.key, item.item_number, { assignee_id: null });

        await openBoard(page, testProject.key);
        await expect(card(page, 'Fix login redirect')).toBeVisible({ timeout: 10000 });

        await moveCard(page, 'Fix login redirect', 'In Progress');

        await expect(warning(page)).toContainText('Assign the item to yourself to run its transition actions.');
        expect(await sessionsFor(request, displayId)).toHaveLength(0);
      },
    );
  });

  test('a skipped transition runs only its own actions', async ({ page, request, testUser, testProject }) => {
    await withWorkflow(
      request, testUser, testProject,
      [
        { from: 'open', to: 'in_progress', input: { action_type: 'start_session', session_policy: 'new', prompt: 'Begin {{display_id}}.' } },
        { from: 'open', to: 'done', input: { action_type: 'start_session', session_policy: 'new', prompt: 'Wrap up {{display_id}}.' } },
      ],
      async ({ displayId }) => {
        await openBoard(page, testProject.key);
        await expect(card(page, 'Fix login redirect')).toBeVisible({ timeout: 10000 });

        await moveCard(page, 'Fix login redirect', 'Done');
        await expect(column(page, 'Done').locator('div[draggable]').filter({ hasText: 'Fix login redirect' })).toBeVisible({ timeout: 10000 });

        await expect.poll(async () => (await sessionsFor(request, displayId)).length, { timeout: 15000 }).toBe(1);
        const [session] = await sessionsFor(request, displayId);
        expect(session.created.prompt).toContain('Wrap up');
        expect(session.created.prompt).not.toContain('Begin');
      },
    );
  });

  test('a bulk status change reports each item\'s failure', async ({ page, request, testUser, testProject }) => {
    await withWorkflow(
      request, testUser, testProject,
      [{ from: 'open', to: 'in_progress', input: { action_type: 'prompt_session', session_policy: 'reuse', prompt: 'Review it.' } }],
      async ({ repo, displayId }) => {
        const second = await api.createWorkItem(request, testUser.token, testProject.key, {
          title: 'Fix logout redirect', type: 'task', repository_ids: [repo.id], assignee_id: testUser.id,
        });
        const secondId = `${testProject.key}-${second.item_number}`;

        await page.goto(`/d/projects/${testProject.key}/items`);
        for (const id of [displayId, secondId]) {
          const row = page.getByRole('row').filter({ hasText: id });
          await expect(row).toBeVisible({ timeout: 10000 });
          await row.getByRole('checkbox').check();
        }
        await expect(page.getByText('2 selected')).toBeVisible();

        const statusSelect = page.locator('select').filter({ has: page.locator('option', { hasText: 'Change status' }) });
        await statusSelect.selectOption({ label: 'In Progress' });

        const alert = warning(page);
        await expect(alert.locator('p')).toHaveCount(2);
        await expect(alert.locator('p', { hasText: `${displayId}: Moved from Open to In Progress` })).toHaveCount(1);
        await expect(alert.locator('p', { hasText: `${secondId}: Moved from Open to In Progress` })).toHaveCount(1);
      },
    );
  });
});
