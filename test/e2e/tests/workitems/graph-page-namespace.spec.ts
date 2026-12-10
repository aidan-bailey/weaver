import { randomUUID } from 'crypto';
import type { Request } from '@playwright/test';
import { test, expect, getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';
import { nodeState, waitReady } from '../../lib/workItemGraph';

// The All-level Graph page across a namespace switch. In a `namespace` file because it needs
// namespaces enabled (the `namespace` project runs these after enabling them, never in `chromium`).

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';

/** A request for a graph's items (the Items pages' lists never ask for relations). */
function isGraphLoad(r: Request) {
  const url = new URL(r.url());
  return r.method() === 'GET' && url.pathname.endsWith('/items') && url.searchParams.get('include') === 'relations';
}

test.describe('Graph page — namespace switch', () => {
  test.beforeEach(async ({ request }) => {
    await api.enableNamespaces(request, getAdminToken());
  });

  test('switching namespace on the All-level Graph page starts on open categories, with no unfiltered load', async ({
    request,
    testUser,
    page,
  }) => {
    const adminToken = getAdminToken();
    const uid = randomUUID().slice(0, 6);
    const nsSlug = `graph-${uid}`;
    const projectKey = `G${uid.slice(0, 4).toUpperCase()}`;
    await api.createNamespace(request, adminToken, nsSlug, `Graph NS ${uid}`);
    try {
      await api.createProject(request, adminToken, projectKey, `Graph NS Project ${uid}`, nsSlug);
      await api.addMemberInNamespace(request, adminToken, projectKey, testUser.id, 'owner', nsSlug);
      // A linked pair: the graph hides unlinked items, and draws nothing for one alone.
      const blocker = await api.createWorkItem(request, testUser.token, projectKey, { title: 'Blocker in namespace', type: 'task' }, nsSlug);
      const blocked = await api.createWorkItem(request, testUser.token, projectKey, { title: 'Blocked in namespace', type: 'task' }, nsSlug);
      await api.createRelation(
        request,
        testUser.token,
        projectKey,
        blocked.item_number,
        { target_display_id: blocker.display_id, relation_type: 'blocked_by' },
        nsSlug,
      );

      await page.goto('/d/graph');
      await expect(page).toHaveURL(/[?&]status_category=todo(%2C|,)in_progress/);

      // Every graph load from the switch on: none may go out without the default status.
      const loads: string[] = [];
      page.on('request', (r) => {
        if (isGraphLoad(r)) loads.push(r.url());
      });
      await page.getByTestId('namespace-switcher').click();
      await page.getByTestId('scope-namespace-list').getByRole('button', { name: new RegExp(nsSlug) }).first().click();

      await expect(page).toHaveURL(new RegExp(`/${nsSlug}/graph\\?status_category=todo(%2C|,)in_progress`));
      await waitReady(page);
      expect(await nodeState(page, blocked.display_id)).toMatchObject({ standIn: false, visible: true });
      expect(loads.length).toBeGreaterThan(0);
      for (const url of loads) expect(new URL(url).searchParams.get('status_category')).toBe('todo,in_progress');
    } finally {
      await request
        .delete(`${BASE_URL}/api/v1/${nsSlug}/projects/${projectKey}`, { headers: { Authorization: `Bearer ${adminToken}` } })
        .catch(() => {});
      await api.deleteNamespace(request, adminToken, nsSlug).catch(() => {});
    }
  });
});
