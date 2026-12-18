import type { APIRequestContext, Page } from '@playwright/test';
import { test, expect, getAdminToken, type TestProject, type TestUser } from '../../lib/fixtures';
import * as api from '../../lib/api';
import { driveAgent, loomSessionId, setStubState, setUpAgentItem, startAgentAndWait } from '../../lib/loom';
import {
  hoverNode,
  layoutCount,
  nodeState,
  pointerOnNode,
  selectNode,
  viewportPoint,
  visibleNodeCount,
  waitReady,
} from '../../lib/workItemGraph';

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';

// Agent marks on the work item graph (ADEVT-588): each session state draws its mark inside the dot,
// a change restyles the node in place, and loom off or a failed session list draws none. Sessions
// come from the loom stub (test/e2e/stubs/loom/server.mjs), driven through the API.

type Item = { id: string; item_number: number; display_id: string };

/**
 * `count` items linked to one stub-mapped repository and assigned to testUser, so each may start an
 * agent; each relates to the one before, so every node draws without the unlinked toggle.
 */
async function agentItems(request: APIRequestContext, testUser: TestUser, project: TestProject, count: number) {
  const first = await setUpAgentItem(request, testUser, project);
  const items: Item[] = [{ ...first.item, display_id: first.displayId }];
  for (let i = 1; i < count; i++) {
    const item = await api.createWorkItem(request, testUser.token, project.key, {
      title: `Agent item ${i + 1}`, type: 'task', repository_ids: [first.repo.id], assignee_id: testUser.id,
    });
    await api.createRelation(request, testUser.token, project.key, item.item_number, {
      target_display_id: items[i - 1].display_id,
      relation_type: 'relates_to',
    });
    items.push(item);
  }
  return { repo: first.repo, items };
}

/**
 * Ends the item's agent's turn with nothing asked, as loom reports a session at rest (group `your_turn`, no
 * verdict), and reads the session as testUser until the row shows it.
 */
async function idleAgent(request: APIRequestContext, testUser: TestUser, projectKey: string, itemNumber: number) {
  await setStubState(request, await loomSessionId(request, testUser, projectKey, itemNumber), { ask: false, status: 'Ready', group: 'your_turn' });
  const url = `${BASE_URL}/api/v1/default/projects/${projectKey}/items/${itemNumber}/agent-session`;
  await expect
    .poll(async () => (await (await request.get(url, { headers: { Authorization: `Bearer ${testUser.token}` } })).json()).data.session.session_group, { timeout: 15000 })
    .toBe('your_turn');
}

const LEGEND_MARKS = ['Agent working', 'Agent waiting on you', 'Agent finished', 'Agent idle or stalled'];

function agentMark(page: Page, displayId: string) {
  return nodeState(page, displayId).then((n) => n?.agentMark);
}

/** Refetches the page's stale queries now (TanStack Query refetches on a visibility change), rather than at the next 30 s poll. */
function refetchNow(page: Page) {
  return page.evaluate(() => window.dispatchEvent(new Event('visibilitychange')));
}

test.describe('Work item graph: agent marks', () => {
  test('each agent state draws its mark, at project and All level', async ({ page, request, testUser, testProject }) => {
    // Agent set-up and the 30 s session poll a test may wait on outrun Playwright's 30 s default.
    test.setTimeout(120_000);
    const { repo, items } = await agentItems(request, testUser, testProject, 6);
    const [working, waiting, finished, stalled, idle, none] = items;
    try {
      for (const item of [working, waiting, finished, stalled, idle]) {
        await startAgentAndWait(request, testUser, testProject.key, item.item_number);
      }
      await driveAgent(request, testUser, testProject.key, working.item_number, 'working');
      await driveAgent(request, testUser, testProject.key, finished.item_number, 'finished');
      await driveAgent(request, testUser, testProject.key, stalled.item_number, 'paused');
      await idleAgent(request, testUser, testProject.key, idle.item_number);

      await page.goto(`/d/projects/${testProject.key}/graph`);
      await waitReady(page);
      await expect.poll(() => agentMark(page, working.display_id), { timeout: 15000 }).toBe('working');
      await expect.poll(() => agentMark(page, waiting.display_id)).toBe('waiting');
      await expect.poll(() => agentMark(page, finished.display_id)).toBe('finished');
      await expect.poll(() => agentMark(page, stalled.display_id)).toBe('stalled');
      // An agent whose turn ended with nothing asked is idle, not waiting on you: it draws the stalled mark.
      await expect.poll(() => agentMark(page, idle.display_id)).toBe('stalled');
      expect(await agentMark(page, none.display_id)).toBeNull();

      // A marked node still takes the pointer (the mark's layer leaves Sigma's picking pass whole), and
      // its tooltip says the state in words, as the List's agent indicator does.
      const tooltip = page.getByRole('tooltip');
      const tooltipAgent = page.getByTestId('work-item-graph-tooltip-agent');
      await hoverNode(page, waiting.display_id);
      await expect.poll(() => pointerOnNode(page)).toBe(true);
      await expect(tooltipAgent).toContainText('Agent: Needs you');
      await expect(tooltipAgent).toContainText('Waiting: Claude asked a question');
      await hoverNode(page, working.display_id);
      await expect(tooltip).toContainText(working.display_id);
      await expect(tooltipAgent).toContainText('Agent: Working');
      await expect(tooltipAgent).not.toContainText('Waiting:');
      await hoverNode(page, idle.display_id);
      await expect(tooltipAgent).toContainText('Agent: Idle');

      // A click selects it, and the card says the same.
      await selectNode(page, waiting.display_id);
      const cardAgent = page.getByTestId('work-item-graph-card-agent');
      await expect(cardAgent).toContainText('Agent: Needs you');
      await expect(cardAgent).toContainText('Waiting: Claude asked a question');

      const legend = page.getByTestId('work-item-graph-legend');
      for (const words of LEGEND_MARKS) await expect(legend).toContainText(words);

      // The Items page's Graph view draws the same marks.
      await page.goto(`/d/projects/${testProject.key}/items?view=graph`);
      await waitReady(page);
      await expect.poll(() => agentMark(page, waiting.display_id), { timeout: 15000 }).toBe('waiting');

      // The All level reads the global session list, paged to the end.
      await page.goto('/d/graph');
      await waitReady(page);
      await expect.poll(() => agentMark(page, waiting.display_id), { timeout: 15000 }).toBe('waiting');
      await expect.poll(() => agentMark(page, working.display_id)).toBe('working');
      await expect.poll(() => agentMark(page, idle.display_id)).toBe('stalled');
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });

  test("a selection in the graph is the page's: the dock shows no mark for it, and a pick of another item brings the mark back", async ({ page, request, testUser, testProject }) => {
    test.setTimeout(120_000);
    const { repo, items } = await agentItems(request, testUser, testProject, 2);
    const [first, second] = items;
    try {
      for (const item of items) await startAgentAndWait(request, testUser, testProject.key, item.item_number);
      await page.goto(`/d/projects/${testProject.key}/graph`);
      await waitReady(page);
      await selectNode(page, first.display_id);
      const dock = page.getByTestId('dock');
      await expect(dock).toBeVisible({ timeout: 15000 });
      await expect(dock.getByTestId('dock-top-line')).toHaveText(new RegExp(`^${first.display_id}( |$)`), { timeout: 15000 });
      // The graph has no item of its own, but the user just picked this one on it.
      await expect(dock.getByTestId('dock-mismatch')).toHaveCount(0);
      await expect(dock.getByTestId('dock-elsewhere')).toHaveCount(0);

      // Another item picked from the dock's list is not what the page selected.
      await dock.getByTestId('dock-top-line').click();
      await dock.getByTestId('dock-list').locator(`[data-row-key="default/${second.display_id}"]`).click();
      await expect(dock.getByTestId('dock-top-line')).toHaveText(new RegExp(`^${second.display_id}( |$)`));
      await expect(dock.getByTestId('dock-elsewhere')).toBeVisible();

      // Selecting a node again takes the mark off.
      await selectNode(page, first.display_id);
      await expect(dock.getByTestId('dock-top-line')).toHaveText(new RegExp(`^${first.display_id}( |$)`));
      await expect(dock.getByTestId('dock-elsewhere')).toHaveCount(0);
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });

  test("a session's change restyles its node without a new layout", async ({ page, request, testUser, testProject }) => {
    test.setTimeout(120_000);
    const { repo, items } = await agentItems(request, testUser, testProject, 2);
    const [agent] = items;
    try {
      await startAgentAndWait(request, testUser, testProject.key, agent.item_number);
      await page.goto(`/d/projects/${testProject.key}/graph`);
      await waitReady(page);
      await expect.poll(() => agentMark(page, agent.display_id), { timeout: 15000 }).toBe('waiting');
      expect(await layoutCount(page)).toBe(1);
      const at = await viewportPoint(page, agent.display_id);
      expect(at).not.toBeNull();
      const stays = async () => {
        expect(await layoutCount(page)).toBe(1);
        const now = await viewportPoint(page, agent.display_id);
        expect(now!.x).toBeCloseTo(at!.x, 0);
        expect(now!.y).toBeCloseTo(at!.y, 0);
      };

      await driveAgent(request, testUser, testProject.key, agent.item_number, 'finished');
      await refetchNow(page);
      await expect.poll(() => agentMark(page, agent.display_id), { timeout: 45000 }).toBe('finished');
      await stays();

      // A refetch that adds an item which already has a session draws it with its mark, whichever of the
      // items and sessions queries lands first.
      const added = await api.createWorkItem(request, testUser.token, testProject.key, {
        title: 'Added with an agent', type: 'task', repository_ids: [repo.id], assignee_id: testUser.id,
      });
      await api.createRelation(request, testUser.token, testProject.key, added.item_number, {
        target_display_id: agent.display_id,
        relation_type: 'relates_to',
      });
      await startAgentAndWait(request, testUser, testProject.key, added.item_number);
      await refetchNow(page);
      await expect.poll(() => agentMark(page, added.display_id), { timeout: 45000 }).toBe('waiting');
      await stays();
      await expect(page.getByText("Couldn't load the graph view")).toHaveCount(0);
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });

  test('with loom off the graph draws no marks and asks for no sessions', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(120_000);
    const { repo, items } = await agentItems(request, testUser, testProject, 2);
    const [agent] = items;
    try {
      await startAgentAndWait(request, testUser, testProject.key, agent.item_number);
      // The API runs with loom on; the page learns of it from the public settings, rewritten here as off.
      await page.route('**/api/v1/settings/public', async (route) => {
        const response = await route.fetch();
        const body = await response.json();
        await route.fulfill({ response, json: { ...body, data: { ...body.data, loom_enabled: false } } });
      });
      const sessionLists: string[] = [];
      page.on('request', (req) => {
        const path = new URL(req.url()).pathname;
        if (path === '/api/v1/agent-sessions' || path.endsWith(`/projects/${testProject.key}/agent-sessions`)) sessionLists.push(path);
      });

      const settingsRead = page.waitForResponse((r) => new URL(r.url()).pathname.endsWith('/api/v1/settings/public'));
      await page.goto(`/d/projects/${testProject.key}/graph`);
      await settingsRead;
      await waitReady(page);
      expect(await agentMark(page, agent.display_id)).toBeNull();
      const legend = page.getByTestId('work-item-graph-legend');
      await expect(legend).toBeVisible();
      for (const words of LEGEND_MARKS) await expect(legend).not.toContainText(words);
      await selectNode(page, agent.display_id);
      await expect(page.getByTestId('work-item-graph-card-agent')).toHaveCount(0);
      await page.waitForTimeout(2000);
      expect(sessionLists).toEqual([]);

      await page.goto('/d/graph');
      await waitReady(page);
      expect(await agentMark(page, agent.display_id)).toBeNull();
      await page.waitForTimeout(2000);
      expect(sessionLists).toEqual([]);
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });

  test('a failed session list draws the graph without marks', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(120_000);
    const { repo, items } = await agentItems(request, testUser, testProject, 2);
    const [agent] = items;
    try {
      await startAgentAndWait(request, testUser, testProject.key, agent.item_number);
      const listPath = `/projects/${testProject.key}/agent-sessions`;
      await page.route(`**${listPath}`, (route) => route.fulfill({ status: 500, json: { error: 'boom' } }));
      let failures = 0;
      page.on('response', (r) => {
        if (new URL(r.url()).pathname.endsWith(listPath) && r.status() === 500) failures += 1;
      });

      await page.goto(`/d/projects/${testProject.key}/graph`);
      await waitReady(page);
      // The query retries once; both attempts fail before the absence below means anything.
      await expect.poll(() => failures, { timeout: 15000 }).toBeGreaterThanOrEqual(2);
      expect(await agentMark(page, agent.display_id)).toBeNull();
      expect(await visibleNodeCount(page)).toBe(2);
      await expect(page.getByRole('alert').filter({ hasText: "Couldn't load the graph" })).toHaveCount(0);
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });

  test('a later session page that fails is asked for once, with its retry, until the next poll', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(120_000);
    const { repo, items } = await agentItems(request, testUser, testProject, 2);
    const [agent] = items;
    try {
      await startAgentAndWait(request, testUser, testProject.key, agent.item_number);
      // The first page of the global list claims another; asking for that one fails.
      let laterPages = 0;
      await page.route((url) => url.pathname === '/api/v1/agent-sessions', async (route) => {
        if (new URL(route.request().url()).searchParams.has('cursor')) {
          laterPages++;
          await route.fulfill({ status: 500, json: { error: { code: 'INTERNAL_ERROR', message: 'e2e' } } });
          return;
        }
        const response = await route.fetch();
        const body = await response.json();
        await route.fulfill({ response, json: { ...body, meta: { ...body.meta, has_more: true, cursor: 'e2e-next' } } });
      });

      await page.goto('/d/graph');
      await waitReady(page);
      await expect.poll(() => agentMark(page, agent.display_id), { timeout: 15000 }).toBe('waiting');
      await expect.poll(() => laterPages, { timeout: 10000 }).toBe(2);
      await page.waitForTimeout(5000);
      expect(laterPages).toBe(2);
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });

});
