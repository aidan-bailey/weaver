import { test, expect, getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';
import { loomSessionId, setStubDiff, setUpAgentItem, startAgentAndWait, stubLandCalls } from '../../lib/loom';

// This spec turns the global namespaces_enabled setting on, so it runs in the namespace project
// (serial), ahead of namespace-toggle, to avoid racing with other namespace tests.
test.describe('Agents workspace across namespaces', () => {
  test.use({ viewport: { width: 1440, height: 900 } });

  test('an agent in another namespace: the rail marks its namespace, and its reads and replies go there', async ({ page, request, testUser, testProject }) => {
    const adminToken = getAdminToken();
    const slug = `ns-ws-${Date.now().toString(36)}`;
    const key = `XW${Date.now().toString(36).slice(-3).toUpperCase()}`;
    const description = 'Description from the other namespace.';

    await api.enableNamespaces(request, adminToken);
    await api.createNamespace(request, adminToken, slug, 'Agents Workspace NS');
    await api.addNamespaceMember(request, adminToken, slug, testUser.id, 'member');
    await api.createProject(request, testUser.token, key, 'Agents Workspace Project', slug);
    const { repo, item, displayId } = await setUpAgentItem(request, testUser, { key }, slug);
    const n = item.item_number;
    let localRepoId: string | undefined;
    try {
      // One agent in the default namespace too, so the rail spans two namespaces.
      const local = await setUpAgentItem(request, testUser, testProject);
      localRepoId = local.repo.id;
      await api.updateWorkItem(request, testUser.token, key, n, { description }, slug);
      // The default namespace's agent first, so the bare page opens on it rather than on the one under test.
      await startAgentAndWait(request, testUser, testProject.key, local.item.item_number);
      await startAgentAndWait(request, testUser, key, n, slug);

      await page.goto('/user/agents');
      const rail = page.getByRole('navigation', { name: 'Your agents', exact: true });
      const rows = rail.getByTestId('agent-workspace-row');
      await expect(rows).toHaveCount(2, { timeout: 15000 });
      const row = rows.filter({ has: page.getByText(displayId, { exact: true }) });
      await expect(row).toContainText('Agents Workspace NS');

      // The item and its agent session are read from the agent's own namespace, not the page's.
      const itemPath = `/api/v1/${slug}/projects/${key}/items/${n}`;
      const readFrom = (path: string) =>
        page.waitForRequest((r) => r.method() === 'GET' && new URL(r.url()).pathname === path);
      const itemRead = readFrom(itemPath);
      const sessionRead = readFrom(`${itemPath}/agent-session`);
      await row.click();
      await Promise.all([itemRead, sessionRead]);

      await page.getByRole('button', { name: 'Description', exact: true }).click();
      await expect(page.getByText(description)).toBeVisible();

      // So does a reply.
      const sent = page.waitForRequest((r) => r.method() === 'POST' && new URL(r.url()).pathname === `${itemPath}/agent-session/send`);
      await page.getByRole('textbox', { name: 'Reply', exact: true }).fill('Reply from the workspace.');
      await page.getByRole('button', { name: 'Send', exact: true }).click();
      await sent;

      // And so does a land: the button reads the diff from the agent's namespace and posts the land there.
      const sessionId = await loomSessionId(request, testUser, key, n, slug);
      await setStubDiff(request, sessionId, {
        files: [{ path: 'api/x.go', old_path: '', status: 'M', binary: false, added: 1, removed: 0, omitted: '', hunks: [{ header: '@@ -1 +1,2 @@', lines: [' a', '+b'], cut: null }] }],
      });
      const panel = page.getByRole('region', { name: 'Agent panel', exact: true });
      await expect(panel.getByText('1 file')).toBeVisible({ timeout: 20000 });
      // The reply above ended the turn; Land is disabled until the page reads that.
      await expect(panel.getByRole('button', { name: 'Land', exact: true })).toBeEnabled({ timeout: 20000 });
      await panel.getByRole('button', { name: 'Land', exact: true }).click();
      const landed = page.waitForRequest((r) => r.method() === 'POST' && new URL(r.url()).pathname === `${itemPath}/agent-session/land`);
      await page.getByRole('dialog').getByRole('button', { name: 'Land', exact: true }).click();
      await landed;
      await expect(page.getByRole('status').filter({ hasText: /^Landed on main at / })).toBeVisible({ timeout: 15000 });
      expect(await stubLandCalls(request, sessionId)).toEqual([{ head: null }]);
    } finally {
      await api.deleteProject(request, adminToken, key, slug).catch(() => {});
      await api.deleteNamespaceRepository(request, adminToken, slug, repo.id).catch(() => {});
      if (localRepoId) await api.deleteNamespaceRepository(request, adminToken, 'default', localRepoId).catch(() => {});
      await api.deleteNamespace(request, adminToken, slug).catch(() => {});
    }
  });
});
