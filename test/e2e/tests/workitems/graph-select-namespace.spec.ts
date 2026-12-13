import { randomUUID } from 'crypto';
import type { Request } from '@playwright/test';
import { test, expect, getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';
import { layoutCount, nodeState, selectNode, selectedNode, selectionCard, waitReady } from '../../lib/workItemGraph';

// The Graph page's selection card for an item of another namespace, at the All-namespaces page
// /d/graph: its reads (workflow, members, blockers, and Details' comments and milestones) and its
// writes (a status move) go to the item's own namespace, never to the page's. In a `namespace` file because it needs namespaces enabled.

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';

test.describe('Graph selection card — an item of another namespace', () => {
  test.beforeEach(async ({ request }) => {
    await api.enableNamespaces(request, getAdminToken());
  });

  test("the card's requests, a start-blocked question and a Mark done go to the item's namespace", async ({
    request,
    testUser,
    page,
  }) => {
    const adminToken = getAdminToken();
    const uid = randomUUID().slice(0, 6);
    const slug = `gsel-${uid}`;
    const key = `S${uid.slice(0, 4).toUpperCase()}`;
    await api.createNamespace(request, adminToken, slug, `Graph Select NS ${uid}`);
    try {
      await api.addNamespaceMember(request, adminToken, slug, testUser.id, 'member');
      await api.createProject(request, testUser.token, key, `Graph Select Project ${uid}`, slug);
      // The blocker is in review and the blocked item open: the blocker's Mark done is one step, the
      // blocked item's move to In Progress asks first, and both stay drawn once the blocker is done
      // (a done item stays under the open filter only as a stand-in, while an open item links to it).
      const blocker = await api.createWorkItem(request, testUser.token, key, { title: 'Blocker in namespace', type: 'task' }, slug);
      for (const status of ['open', 'in_progress', 'in_review']) {
        await api.updateWorkItem(request, testUser.token, key, blocker.item_number, { status }, slug);
      }
      const blocked = await api.createWorkItem(request, testUser.token, key, { title: 'Blocked in namespace', type: 'task' }, slug);
      await api.updateWorkItem(request, testUser.token, key, blocked.item_number, { status: 'open' }, slug);
      await api.createRelation(
        request,
        testUser.token,
        key,
        blocked.item_number,
        { target_display_id: blocker.display_id, relation_type: 'blocked_by' },
        slug,
      );
      // A comment and a milestone, so Details asks for both.
      await api.addComment(request, testUser.token, key, blocked.item_number, 'A comment in namespace', slug);
      const milestone = await api.createMilestone(request, testUser.token, key, { name: 'Milestone in namespace' }, slug);
      await api.updateWorkItem(request, testUser.token, key, blocked.item_number, { milestone_id: milestone.id }, slug);

      // Every request about this project, from the page's load on, with the path it went to.
      const projectPaths: string[] = [];
      const projectPrefix = `/projects/${key}/`;
      page.on('request', (r: Request) => {
        const path = new URL(r.url()).pathname;
        if (path.includes(projectPrefix)) projectPaths.push(`${r.method()} ${path}`);
      });
      const own = `/api/v1/${slug}/projects/${key}`;
      const pathOf = (r: Request) => new URL(r.url()).pathname;

      await page.goto('/d/graph');
      await waitReady(page);
      expect(await layoutCount(page)).toBe(1);

      // Selecting the blocked item loads its workflow and members from its own namespace.
      const workflow = page.waitForRequest((r) => r.method() === 'GET' && pathOf(r).startsWith(`${own}/workflows`));
      const members = page.waitForRequest((r) => r.method() === 'GET' && pathOf(r) === `${own}/members`);
      await selectNode(page, blocked.display_id);
      await workflow;
      await members;
      const card = selectionCard(page);
      await expect(card.getByTestId('work-item-graph-card-status')).toHaveText('Open');

      // Details reads the item's comments and its milestone from its own namespace.
      const comments = page.waitForRequest((r) => r.method() === 'GET' && pathOf(r) === `${own}/items/${blocked.item_number}/comments`);
      const milestones = page.waitForRequest((r) => r.method() === 'GET' && pathOf(r) === `${own}/milestones`);
      await card.getByRole('button', { name: 'Details', exact: true }).click();
      await comments;
      await milestones;
      await expect(card.getByTestId('work-item-graph-card-comment')).toContainText('A comment in namespace');
      await expect(card.getByTestId('work-item-graph-card-labels')).toContainText('Milestone in namespace');

      // Moving the blocked item to In Progress asks for its blockers in its own namespace.
      const blockers = page.waitForRequest((r) => r.method() === 'GET' && pathOf(r) === `${own}/items/${blocked.item_number}/blockers`);
      await card.getByRole('button', { name: 'Move to', exact: true }).click();
      await card.getByRole('menu').getByRole('menuitem', { name: 'In Progress', exact: true }).click();
      await blockers;
      const dialog = page.getByRole('dialog');
      await expect(dialog.getByRole('heading', { name: 'Start a blocked item?', exact: true })).toBeVisible();
      await expect(dialog).toContainText(blocker.display_id);
      await dialog.getByRole('button', { name: 'Cancel', exact: true }).click();
      await expect(dialog).toBeHidden();
      expect((await api.getWorkItem(request, testUser.token, key, blocked.item_number, slug)).status).toBe('open');

      // Mark done on the blocker sends the move to the item's namespace, and the graph redraws it.
      await selectNode(page, blocker.display_id);
      await expect(card.getByTestId('work-item-graph-card-status')).toHaveText('In Review');
      const fill = (await nodeState(page, blocker.display_id))!.fill;
      const patch = page.waitForRequest((r) => r.method() === 'PATCH' && pathOf(r) === `${own}/items/${blocker.item_number}`);
      await card.getByRole('button', { name: 'Mark done', exact: true }).click();
      await patch;
      await expect.poll(async () => (await api.getWorkItem(request, testUser.token, key, blocker.item_number, slug)).status).toBe('done');
      // The global graph query was invalidated: the node is restyled in the same layout.
      await expect.poll(async () => (await nodeState(page, blocker.display_id))!.fill).not.toBe(fill);
      await expect(card.getByTestId('work-item-graph-card-status')).toHaveText('Done', { timeout: 10000 });
      expect(await layoutCount(page)).toBe(1);
      expect(await selectedNode(page)).toBe(blocker.display_id);

      // Assign to me on the (unassigned) blocked item saves in the item's namespace.
      await selectNode(page, blocked.display_id);
      const assignPatch = page.waitForRequest((r) => r.method() === 'PATCH' && pathOf(r) === `${own}/items/${blocked.item_number}`);
      await card.getByRole('button', { name: 'Assign to me', exact: true }).click();
      await assignPatch;
      await expect
        .poll(async () => (await api.getWorkItem(request, testUser.token, key, blocked.item_number, slug)).assignee_id)
        .toBe(testUser.id);

      // Nothing about the project went to the default namespace.
      expect(projectPaths.length).toBeGreaterThan(0);
      expect(projectPaths.filter((p) => !p.split(' ')[1].startsWith(`${own}/`))).toEqual([]);
    } finally {
      await request
        .delete(`${BASE_URL}/api/v1/${slug}/projects/${key}`, { headers: { Authorization: `Bearer ${adminToken}` } })
        .catch(() => {});
      await api.deleteNamespace(request, adminToken, slug).catch(() => {});
    }
  });
});
