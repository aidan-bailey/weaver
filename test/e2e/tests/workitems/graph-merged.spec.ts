import { test, expect, getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';
import { driveAgent, killStubSession, loomSessionId, MERGED_BRANCH, setUpAgentItem, setUpMergedAgentItem, startAgentAndWait } from '../../lib/loom';
import { hoverNode, nodeState, selectNode, selectionCard, waitReady, zoomCard, zoomIntoCards } from '../../lib/workItemGraph';

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';

// A session whose branch the worker finds merged into the mirror's default branch (ADEVT-590) and whose agent
// finished makes its item ready to close: the halo on the node and the words "Ready to close: branch merged, agent
// finished". The repository mirrors merged.git (test/e2e/fixtures/git/make-fixture.sh), whose main holds a merge
// of branch e2e/merged-work; the loom stub gives the session that branch (setStubBranch), and the worker's
// loom.merges task (LOOM_MERGE_INTERVAL in docker-compose.e2e.yml) writes merged_at.

type SessionRow = { work_item_id: string; branch: string | null; merged_at: string | null };

test.describe('Work item graph: merged sessions', () => {
  test("a merged, finished session's item draws the halo, and its tooltip and cards say Merged", async ({ page, request, testUser, testProject }) => {
    // Agent set-up, the mirror's first sync and the merge scan's interval outrun Playwright's 30 s default.
    test.setTimeout(120_000);
    const { repo, item, displayId } = await setUpMergedAgentItem(request, testUser, testProject);
    try {
      // A second item relating to the first gives the graph a line, so no node hides as unlinked.
      const other = await api.createWorkItem(request, testUser.token, testProject.key, {
        title: 'Related item', type: 'task', repository_ids: [repo.id], assignee_id: testUser.id,
      });
      await api.createRelation(request, testUser.token, testProject.key, other.item_number, {
        target_display_id: displayId,
        relation_type: 'relates_to',
      });
      await startAgentAndWait(request, testUser, testProject.key, item.item_number);
      await driveAgent(request, testUser, testProject.key, item.item_number, 'finished');

      // The scan runs every 2 s on the worker; the project's session list carries what it wrote.
      await expect
        .poll(
          async () => {
            const res = await request.get(`${BASE_URL}/api/v1/default/projects/${testProject.key}/agent-sessions`, {
              headers: { Authorization: `Bearer ${testUser.token}` },
            });
            const rows: SessionRow[] = res.ok() ? (await res.json()).data : [];
            const row = rows.find((r) => r.work_item_id === item.id);
            return row ? { branch: row.branch, merged: row.merged_at !== null } : null;
          },
          { timeout: 60_000 },
        )
        .toEqual({ branch: MERGED_BRANCH, merged: true });

      await page.goto(`/d/projects/${testProject.key}/graph`);
      await waitReady(page);
      await expect
        .poll(() => nodeState(page, displayId), { timeout: 15_000 })
        .toMatchObject({ readyToClose: true, readyRule: 'merged', agentMark: 'finished' });

      await hoverNode(page, displayId);
      await expect(page.getByTestId('work-item-graph-tooltip-ready')).toHaveText('Ready to close: branch merged, agent finished');
      const tooltipBranch = page.getByTestId('work-item-graph-tooltip-branch');
      await expect(tooltipBranch).toContainText(MERGED_BRANCH);
      await expect(tooltipBranch).toContainText('Merged');

      await selectNode(page, displayId);
      await expect(page.getByTestId('work-item-graph-card-branch')).toContainText('Merged');
      await expect(page.getByTestId('work-item-graph-card-ready')).toBeVisible();

      // A selected item's zoom card gives way to its selection card, so clear the selection first.
      await page.keyboard.press('Escape');
      await expect(selectionCard(page)).toBeHidden();
      await zoomIntoCards(page, displayId);
      const card = zoomCard(page, displayId);
      await expect(card).toHaveAttribute('data-ready', 'true');
      await expect(card).toHaveAttribute('data-ready-rule', 'merged');
      await expect(card.getByTestId('work-item-graph-zoom-card-branch')).toContainText('Merged');

      // Loom reports the session gone, and the item's session view (the read that sees loom's 404) ends the row.
      await killStubSession(request, await loomSessionId(request, testUser, testProject.key, item.item_number));
      await expect
        .poll(
          async () => {
            const res = await request.get(
              `${BASE_URL}/api/v1/default/projects/${testProject.key}/items/${item.item_number}/agent-session`,
              { headers: { Authorization: `Bearer ${testUser.token}` } },
            );
            return res.ok() ? (await res.json()).data.session.ended_at !== null : false;
          },
          { timeout: 30_000 },
        )
        .toBe(true);

      // The All level reads the global list with the ended sessions (each item's latest, in the largest pages), so the
      // ended session still gives the node its halo, on the Graph page and in the Items page's Graph view.
      const asked = page.waitForRequest((r) => {
        const url = new URL(r.url());
        return url.pathname === '/api/v1/agent-sessions' && url.search.includes('include_ended=true') && url.search.includes('limit=100');
      });
      await page.goto('/d/graph');
      await asked;
      await waitReady(page);
      await expect.poll(() => nodeState(page, displayId), { timeout: 15_000 }).toMatchObject({ readyRule: 'merged' });

      const askedFromItems = page.waitForRequest((r) => {
        const url = new URL(r.url());
        return url.pathname === '/api/v1/agent-sessions' && url.search.includes('include_ended=true');
      });
      await page.goto('/d/items?view=graph');
      await askedFromItems;
      await waitReady(page);
      await expect.poll(() => nodeState(page, displayId), { timeout: 15_000 }).toMatchObject({ readyRule: 'merged' });
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });

  test('an unmerged session\'s branch reads Not merged yet, with no halo', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(120_000);
    const { repo, item, displayId } = await setUpAgentItem(request, testUser, testProject);
    try {
      const other = await api.createWorkItem(request, testUser.token, testProject.key, {
        title: 'Related item', type: 'task', repository_ids: [repo.id], assignee_id: testUser.id,
      });
      await api.createRelation(request, testUser.token, testProject.key, other.item_number, {
        target_display_id: displayId,
        relation_type: 'relates_to',
      });
      await startAgentAndWait(request, testUser, testProject.key, item.item_number);
      await driveAgent(request, testUser, testProject.key, item.item_number, 'finished');

      const listed = page.waitForResponse((r) => new URL(r.url()).pathname.endsWith(`/projects/${testProject.key}/agent-sessions`));
      await page.goto(`/d/projects/${testProject.key}/graph`);
      await listed;
      await waitReady(page);
      await expect
        .poll(() => nodeState(page, displayId), { timeout: 15_000 })
        .toMatchObject({ agentMark: 'finished', readyToClose: false, readyRule: null });

      await hoverNode(page, displayId);
      await expect(page.getByTestId('work-item-graph-tooltip-branch')).toContainText('Not merged yet');
      await expect(page.getByTestId('work-item-graph-tooltip-ready')).toHaveCount(0);
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });
});
