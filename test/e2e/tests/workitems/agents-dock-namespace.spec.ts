import { test, expect, getAdminToken } from '../../lib/fixtures';
import {
  createTagTarget, dockOf, expectTagged, IDLE, pickTag, replyOf, rowsOf, SEND_ROUTE, stubSession as stubSessionOf, turnsOf,
} from '../../lib/agentChat';
import * as api from '../../lib/api';
import { pasteFiles, PICTURE } from '../../lib/files';
import { loomSessionId, pushStubTurn, setStubState, setUpAgentItem, startAgentAndWait, stubSessions } from '../../lib/loom';

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';

// This spec turns the global namespaces_enabled setting on, so it runs in the namespace project
// (serial), ahead of namespace-toggle, to avoid racing with other namespace tests.
test.describe('Agents dock across namespaces', () => {
  test('an agent in another namespace, shown from a page in the default namespace, reads and writes in its own namespace', async ({ page, request, testUser }) => {
    const adminToken = getAdminToken();
    const slug = `ns-dock-${Date.now().toString(36)}`;
    const key = `XG${Date.now().toString(36).slice(-3).toUpperCase()}`;

    await api.enableNamespaces(request, adminToken);
    await api.createNamespace(request, adminToken, slug, 'Agents Dock NS');
    await api.addNamespaceMember(request, adminToken, slug, testUser.id, 'member');
    await api.createProject(request, testUser.token, key, 'Agents Dock Project', slug);
    const { repo, item, displayId } = await setUpAgentItem(request, testUser, { key }, slug);
    try {
      await startAgentAndWait(request, testUser, key, item.item_number, slug);

      // A page in the default namespace, with no item in the route and none shown before: the first agent shows.
      await page.goto('/d/projects');
      await page.getByRole('button', { name: 'Agents panel', exact: true }).click();
      const dock = page.getByRole('complementary', { name: 'Agents', exact: true });
      await expect(dock.getByTestId('dock-top-line')).toHaveText(new RegExp(`^${displayId}( |$)`), { timeout: 15000 });
      await expect(dock.getByText('I read the item and have a question before I start.')).toBeVisible({ timeout: 15000 });

      // The reply goes to the agent's own namespace, not the page's.
      const agentSession = `/api/v1/${slug}/projects/${key}/items/${item.item_number}/agent-session`;
      const sent = page.waitForRequest((r) => r.method() === 'POST' && r.url().includes(`${agentSession}/send`));
      await dock.getByRole('textbox', { name: 'Reply', exact: true }).fill('Reply across namespaces.');
      await dock.getByRole('button', { name: 'Send', exact: true }).click();
      await sent;

      // So does closing it.
      const closed = page.waitForRequest((r) => r.method() === 'POST' && r.url().includes(`${agentSession}/close`));
      await dock.getByRole('button', { name: 'Close session', exact: true }).click();
      const confirm = page.getByRole('dialog');
      await expect(confirm.getByRole('heading', { name: 'Close this agent session?', exact: true })).toBeVisible();
      await confirm.getByRole('button', { name: 'Close session', exact: true }).click();
      await closed;
    } finally {
      await api.deleteProject(request, adminToken, key, slug).catch(() => {});
      await api.deleteNamespaceRepository(request, adminToken, slug, repo.id).catch(() => {});
      await api.deleteNamespace(request, adminToken, slug).catch(() => {});
    }
  });

  test('closing an agent of another namespace from the dock\'s list sends the close to its namespace', async ({ page, request, testUser }) => {
    const adminToken = getAdminToken();
    const slug = `ns-row-${Date.now().toString(36)}`;
    const key = `XR${Date.now().toString(36).slice(-3).toUpperCase()}`;

    await api.enableNamespaces(request, adminToken);
    await api.createNamespace(request, adminToken, slug, 'Agents Row Close NS');
    await api.addNamespaceMember(request, adminToken, slug, testUser.id, 'member');
    await api.createProject(request, testUser.token, key, 'Agents Row Close Project', slug);
    const { repo, item, displayId } = await setUpAgentItem(request, testUser, { key }, slug);
    try {
      await startAgentAndWait(request, testUser, key, item.item_number, slug);

      await page.goto('/d/projects');
      await page.getByRole('button', { name: 'Agents panel', exact: true }).click();
      const dock = page.getByRole('complementary', { name: 'Agents', exact: true });
      await dock.getByTestId('dock-top-line').click();
      const list = dock.getByTestId('dock-list');
      const row = list.locator(`[data-row-key="${slug}/${displayId}"]`);
      await expect(row).toBeVisible({ timeout: 15000 });

      const closed = page.waitForRequest((r) => r.method() === 'POST' && r.url().includes('/agent-session/close'));
      await list.locator('li').filter({ has: page.locator(`[data-row-key="${slug}/${displayId}"]`) }).hover();
      await list.getByRole('button', { name: `Close the agent session for ${displayId}`, exact: true }).click();
      const confirm = page.getByRole('dialog');
      await expect(confirm.getByRole('heading', { name: 'Close this agent session?', exact: true })).toBeVisible();
      await confirm.getByRole('button', { name: 'Close session', exact: true }).click();
      expect(new URL((await closed).url()).pathname).toBe(`/api/v1/${slug}/projects/${key}/items/${item.item_number}/agent-session/close`);
      await expect(row.getByTestId('dock-row-status')).toHaveText('Closing', { timeout: 15000 });
    } finally {
      await api.deleteProject(request, adminToken, key, slug).catch(() => {});
      await api.deleteNamespaceRepository(request, adminToken, slug, repo.id).catch(() => {});
      await api.deleteNamespace(request, adminToken, slug).catch(() => {});
    }
  });

  test('a pane of another namespace\'s item streams that item', async ({ page, request, testUser }) => {
    test.setTimeout(60_000);
    const adminToken = getAdminToken();
    const slug = `ns-live-${Date.now().toString(36)}`;
    const key = `XL${Date.now().toString(36).slice(-3).toUpperCase()}`;

    await api.enableNamespaces(request, adminToken);
    await api.createNamespace(request, adminToken, slug, 'Agents Dock Live NS');
    await api.addNamespaceMember(request, adminToken, slug, testUser.id, 'member');
    await api.createProject(request, testUser.token, key, 'Agents Dock Live Project', slug);
    const { repo, item, displayId } = await setUpAgentItem(request, testUser, { key }, slug);
    try {
      await startAgentAndWait(request, testUser, key, item.item_number, slug);
      const id = await loomSessionId(request, testUser, key, item.item_number, slug);

      // From a page in the default namespace, the dock shows this agent and listens to its item in its own namespace.
      const streamPath = `/api/v1/${slug}/projects/${key}/items/${item.item_number}/agent-session/stream`;
      const streamed = page.waitForRequest((r) => new URL(r.url()).pathname === streamPath);
      await page.goto('/d/projects');
      await page.getByRole('button', { name: 'Agents panel', exact: true }).click();
      const dock = page.getByRole('complementary', { name: 'Agents', exact: true });
      await expect(dock.getByTestId('dock-top-line')).toHaveText(new RegExp(`^${displayId}( |$)`), { timeout: 15000 });
      await expect(dock.getByText('I read the item and have a question before I start.')).toBeVisible({ timeout: 15000 });
      await streamed;

      await pushStubTurn(request, id, 'other namespace');
      await expect(dock.getByText('Pushed: other namespace')).toBeVisible({ timeout: 3000 });
    } finally {
      await api.deleteProject(request, adminToken, key, slug).catch(() => {});
      await api.deleteNamespaceRepository(request, adminToken, slug, repo.id).catch(() => {});
      await api.deleteNamespace(request, adminToken, slug).catch(() => {});
    }
  });

  test('a pane of another namespace\'s item sends in every mode and stops in its namespace', async ({ page, request, testUser }) => {
    test.setTimeout(90_000);
    const adminToken = getAdminToken();
    const slug = `ns-mode-${Date.now().toString(36)}`;
    const key = `XM${Date.now().toString(36).slice(-3).toUpperCase()}`;

    await api.enableNamespaces(request, adminToken);
    await api.createNamespace(request, adminToken, slug, 'Agents Dock Modes NS');
    await api.addNamespaceMember(request, adminToken, slug, testUser.id, 'member');
    await api.createProject(request, testUser.token, key, 'Agents Dock Modes Project', slug);
    const { repo, item, displayId } = await setUpAgentItem(request, testUser, { key }, slug);
    try {
      await startAgentAndWait(request, testUser, key, item.item_number, slug);
      const id = await loomSessionId(request, testUser, key, item.item_number, slug);
      const working = { status: 'Running', group: 'working', ask: false, hold: true };
      await setStubState(request, id, working);
      const stubSession = async () => (await stubSessions(request)).find((s) => s.id === id);

      // Every request about the project, from the first: none may go to the page's own namespace.
      const paths: string[] = [];
      const posts: string[] = [];
      page.on('request', (r) => {
        const { pathname } = new URL(r.url());
        if (!pathname.includes(`/projects/${key}/`)) return;
        paths.push(pathname);
        if (r.method() === 'POST') posts.push(pathname);
      });

      await page.goto('/d/projects');
      await page.getByRole('button', { name: 'Agents panel', exact: true }).click();
      const dock = page.getByRole('complementary', { name: 'Agents', exact: true });
      await expect(dock.getByTestId('dock-top-line')).toHaveText(new RegExp(`^${displayId}( |$)`), { timeout: 15000 });
      await expect(dock.getByText('I read the item and have a question before I start.')).toBeVisible({ timeout: 15000 });
      const reply = dock.getByRole('textbox', { name: 'Reply', exact: true });

      await reply.fill('next step across');
      await reply.press('Enter');
      await expect.poll(async () => (await stubSession())?.sends.length).toBe(1);
      await reply.fill('finished across');
      await dock.getByRole('button', { name: 'Send options', exact: true }).click();
      await page.getByRole('menu', { name: 'Send options', exact: true })
        .getByRole('menuitem', { name: 'When finished', exact: true }).click();
      await expect.poll(async () => (await stubSession())?.sends.length).toBe(2);
      // Now cuts the turn by itself, so the agent is set working again for Stop.
      await reply.fill('now across');
      await reply.press('Control+Enter');
      await expect.poll(async () => (await stubSession())?.interrupts).toBe(1);
      await setStubState(request, id, working);
      const agentSession = `/api/v1/${slug}/projects/${key}/items/${item.item_number}/agent-session`;
      // The pane reads the session again once the stop is answered: that read's namespace is checked too. The wait is
      // set before the click, or a fast read is missed, and takes no read answered before the stop is.
      let answered = false;
      const reread = page.waitForResponse((r) => {
        const { pathname } = new URL(r.url());
        if (pathname === `${agentSession}/interrupt`) answered = true;
        return answered && r.request().method() === 'GET' && pathname === agentSession;
      });
      await dock.getByRole('button', { name: 'Stop', exact: true }).click();
      await reread;
      await expect.poll(async () => (await stubSession())?.interrupts).toBe(2);

      expect((await stubSession())?.sends).toEqual([
        { text: 'next step across', mode: 'next_step' },
        { text: 'finished across', mode: 'when_finished' },
        { text: 'now across', mode: 'when_finished' },
      ]);
      expect(posts).toEqual([`${agentSession}/send`, `${agentSession}/send`, `${agentSession}/send`, `${agentSession}/interrupt`]);
      expect(paths.filter((path) => !path.startsWith(`/api/v1/${slug}/`))).toEqual([]);
    } finally {
      await api.deleteProject(request, adminToken, key, slug).catch(() => {});
      await api.deleteNamespaceRepository(request, adminToken, slug, repo.id).catch(() => {});
      await api.deleteNamespace(request, adminToken, slug).catch(() => {});
    }
  });

  test('a pane of another namespace\'s item lists commands, finds tags and moves files in its namespace', async ({ page, request, testUser }) => {
    test.setTimeout(150_000);
    const adminToken = getAdminToken();
    const slug = `ns-file-${Date.now().toString(36)}`;
    const key = `XF${Date.now().toString(36).slice(-3).toUpperCase()}`;

    await api.enableNamespaces(request, adminToken);
    await api.createNamespace(request, adminToken, slug, 'Agents Dock Files NS');
    await api.addNamespaceMember(request, adminToken, slug, testUser.id, 'member');
    await api.createProject(request, testUser.token, key, 'Agents Dock Files Project', slug);
    const { repo, item, displayId } = await setUpAgentItem(request, testUser, { key }, slug);
    try {
      await startAgentAndWait(request, testUser, key, item.item_number, slug);
      const id = await loomSessionId(request, testUser, key, item.item_number, slug);
      await setStubState(request, id, IDLE);
      const target = await createTagTarget(request, testUser.token, key, slug);

      const calls: string[] = [];
      page.on('request', (r) => {
        const { pathname } = new URL(r.url());
        if (pathname.includes(`/projects/${key}/`)) calls.push(`${r.method()} ${pathname}`);
      });
      await page.goto('/d/projects');
      await page.getByRole('button', { name: 'Agents panel', exact: true }).click();
      const dock = dockOf(page);
      await expect(dock.getByTestId('dock-top-line')).toHaveText(new RegExp(`^${displayId}( |$)`), { timeout: 15000 });
      await expect(dock.getByText('I read the item and have a question before I start.')).toBeVisible({ timeout: 15000 });
      const reply = replyOf(dock);

      await reply.pressSequentially('/comp');
      await expect(page.getByRole('listbox', { name: 'Commands', exact: true })).toContainText('/compact', { timeout: 10000 });
      await reply.fill('');
      await reply.pressSequentially('see ');
      await pickTag(page, reply, target);

      // Refused once, so that a file it uploaded can be taken off again.
      await page.route(SEND_ROUTE, (route) => route.fulfill({
        status: 400, contentType: 'application/json',
        body: JSON.stringify({ error: { code: 'VALIDATION_ERROR', message: 'x', error_key: 'agent_attachment_unavailable' } }),
      }), { times: 1 });
      await pasteFiles(reply, [PICTURE, { name: 'notes.txt', mimeType: 'text/plain', buffer: Buffer.from('notes') }]);
      await reply.press('Enter');
      await rowsOf(dock).getByRole('button', { name: 'Edit', exact: true }).click({ timeout: 15000 });
      const itemPath = `/api/v1/${slug}/projects/${key}/items/${item.item_number}`;
      const deleted = page.waitForResponse((r) => r.request().method() === 'DELETE');
      await dock.getByRole('button', { name: 'Remove notes.txt', exact: true }).click();
      expect((await deleted).ok()).toBe(true);
      await reply.press('Enter');

      const words = `see ${target.label}`;
      const turn = turnsOf(dock).locator('article').filter({ hasText: `Noted: ${words}` });
      await expect(turn).toBeVisible({ timeout: 15000 });
      await expect(turn.getByAltText('pasted-1.png', { exact: true })).toHaveJSProperty('naturalWidth', 1, { timeout: 15000 });
      await expect(turn.getByTestId('agent-message-tag')).toHaveAttribute('href', target.path);

      const { sends } = await stubSessionOf(request, id);
      expect(sends).toHaveLength(1);
      const [head] = sends[0].text.split('\n\n[Weaver tagged context');
      const file = /\n- pasted-1\.png .* attachment_id (\S+)\n\[End attachments\]$/.exec(head)?.[1];
      expectTagged(sends[0].text, head, target);
      expect(calls).toEqual(expect.arrayContaining([
        `GET ${itemPath}/agent-session/commands`, `GET ${itemPath}/agent-session/tags`, `POST ${itemPath}/attachments`,
        `GET ${itemPath}/attachments/${file}`,
      ]));
      expect(calls.filter((call) => !call.includes(` /api/v1/${slug}/`))).toEqual([]);
    } finally {
      await api.deleteProject(request, adminToken, key, slug).catch(() => {});
      await api.deleteNamespaceRepository(request, adminToken, slug, repo.id).catch(() => {});
      await api.deleteNamespace(request, adminToken, slug).catch(() => {});
    }
  });
});
