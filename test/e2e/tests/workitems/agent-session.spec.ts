import { randomUUID } from 'crypto';
import { test, expect, getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';
import { LOOM_LEGACY_WORKSPACE, LOOM_WORKSPACE, createLoggedInUser, setUpAgentItem as setUp, startAgentAndWait, stubSessions } from '../../lib/loom';

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';

test.describe('Agent sessions', () => {
  test('start an agent, answer its question, reply, and the agent can use its key', async ({ page, request, testUser, testProject }) => {
    const { repo, item, displayId } = await setUp(request, testUser, testProject);
    try {
      await page.goto(`/d/projects/${testProject.key}/items/${item.item_number}`);

      // Start from the header.
      await page.getByRole('button', { name: 'Start agent', exact: true }).first().click();
      const dialog = page.getByRole('dialog');
      await expect(dialog.getByRole('heading', { name: `Start an agent on ${displayId}`, exact: true })).toBeVisible();
      await expect(dialog.getByRole('combobox', { name: 'Repository', exact: true })).toHaveValue(repo.id);
      // Loom's accounts for the workspace, the default preselected, each with its usage (the stub's `work` sample is stale).
      const account = dialog.getByRole('combobox', { name: 'Account', exact: true });
      await expect(account).toHaveValue('default');
      await expect(account.locator('option')).toHaveText(['default (default) · 5h 42% · 7d 18%', 'work · 5h 91% · 7d 64% · stale']);
      await account.selectOption('work');
      // Loom's models and efforts, the workspace's settings preselected and marked; loom's `default` reads "Claude decides".
      const modelPicker = dialog.getByRole('combobox', { name: 'Model', exact: true });
      const effortPicker = dialog.getByRole('combobox', { name: 'Effort', exact: true });
      await expect(modelPicker).toHaveValue('sonnet');
      await expect(modelPicker.locator('option')).toHaveText(['Claude decides', 'sonnet (default)', 'opus', 'fable', 'haiku']);
      await expect(effortPicker).toHaveValue('high');
      await expect(effortPicker.locator('option')).toHaveText(['Claude decides', 'low', 'medium', 'high (default)', 'xhigh', 'max']);
      await modelPicker.selectOption('opus');
      await effortPicker.selectOption('max');
      await dialog.getByLabel('Extra instructions (optional)', { exact: true }).fill('Start with the API side only.');
      await dialog.getByRole('button', { name: 'Start agent', exact: true }).click();
      await expect(dialog).not.toBeVisible({ timeout: 15000 });

      // Start opens the Agents dock on the waiting session: the first turn and the question.
      await expect(page.getByText('I read the item and have a question before I start.')).toBeVisible({ timeout: 15000 });
      const needsYou = page.getByRole('region', { name: 'Needs you', exact: true });
      await expect(needsYou.getByText('Which approach should I take?')).toBeVisible();
      // The session's header shows the model and effort it was started with.
      await expect(page.getByText('Model: opus', { exact: true })).toBeVisible();
      await expect(page.getByText('Effort: max', { exact: true })).toBeVisible();

      // What Weaver sent loom.
      const sent = (await stubSessions(request)).find((s) => s.created.title.startsWith(`[${displayId}]`));
      expect(sent).toBeTruthy();
      expect(sent!.created.workspace).toBe(LOOM_WORKSPACE);
      expect(sent!.created.account).toBe('work');
      expect(sent!.created.model).toBe('opus');
      expect(sent!.created.effort).toBe('max');
      expect(sent!.created.prompt).toContain(`Prefix every commit message with [${displayId}].`);
      expect(sent!.created.prompt).toContain('Start with the API side only.');
      const env = sent!.created.mcp_servers?.weaver?.env ?? {};
      expect(env.WEAVER_URL).toBe('http://api:8080');
      expect(env.WEAVER_NAMESPACE).toBe('default');
      expect(env.WEAVER_API_KEY).toMatch(/^wvk_/);

      // The minted key reads the item as the bot.
      const asBot = await request.get(`${BASE_URL}/api/v1/default/projects/${testProject.key}/items/${item.item_number}`, {
        headers: { Authorization: `Bearer ${env.WEAVER_API_KEY}` },
      });
      expect(asBot.status()).toBe(200);

      // Answer the question.
      await needsYou.getByRole('radio', { name: 'Small fix' }).check();
      await needsYou.getByRole('button', { name: 'Answer', exact: true }).click();
      await expect(page.getByText('Got it: Small fix. Working on it now.')).toBeVisible({ timeout: 15000 });
      await expect(needsYou).not.toBeVisible();

      // Reply.
      await page.getByLabel('Reply', { exact: true }).fill('Please add a regression test.');
      await page.getByRole('button', { name: 'Send', exact: true }).click();
      await expect(page.getByText('Noted: Please add a regression test.')).toBeVisible({ timeout: 15000 });

      const after = (await stubSessions(request)).find((s) => s.id === sent!.id)!;
      expect(after.answers).toEqual([
        { ask: 'ask-1', body: { answers: { 'Which approach should I take?': { labels: ['Small fix'] } } } },
      ]);
      expect(after.replies).toEqual(['Please add a regression test.']);

      // A second start is refused while this one is active: the header shows the badge instead.
      await expect(page.getByRole('button', { name: 'Start agent', exact: true })).toHaveCount(0);
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });

  test('a loom that cannot list its launch options hides the pickers, and the start leaves them to loom', async ({ page, request, testUser, testProject }) => {
    const { repo, item, displayId } = await setUp(request, testUser, testProject, 'default', LOOM_LEGACY_WORKSPACE);
    try {
      await page.goto(`/d/projects/${testProject.key}/items/${item.item_number}`);
      // Wait for the dialog's read of loom's launch options, so the pickers' absence is its answer, not a load in flight.
      const options = page.waitForResponse((r) => r.url().includes('/agent-session/launch-options'));
      await page.getByRole('button', { name: 'Start agent', exact: true }).first().click();
      expect((await options).status()).toBe(503);
      const dialog = page.getByRole('dialog');
      await expect(dialog.getByRole('combobox', { name: 'Repository', exact: true })).toHaveValue(repo.id);
      await expect(dialog.getByRole('combobox', { name: 'Account', exact: true })).toHaveCount(0);
      await expect(dialog.getByRole('combobox', { name: 'Model', exact: true })).toHaveCount(0);
      await expect(dialog.getByRole('combobox', { name: 'Effort', exact: true })).toHaveCount(0);
      await dialog.getByRole('button', { name: 'Start agent', exact: true }).click();
      await expect(dialog).not.toBeVisible({ timeout: 15000 });

      const sent = (await stubSessions(request)).find((s) => s.created.title.startsWith(`[${displayId}]`));
      expect(sent?.created.workspace).toBe(LOOM_LEGACY_WORKSPACE);
      expect(sent?.created).not.toHaveProperty('account');
      expect(sent?.created).not.toHaveProperty('model');
      expect(sent?.created).not.toHaveProperty('effort');
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });

  test('Enter sends a reply, and Shift+Enter starts a new line', async ({ page, request, testUser, testProject }) => {
    const { repo, item, displayId } = await setUp(request, testUser, testProject);
    try {
      const started = await request.post(
        `${BASE_URL}/api/v1/default/projects/${testProject.key}/items/${item.item_number}/agent-session`,
        { headers: { Authorization: `Bearer ${testUser.token}` }, data: {} },
      );
      expect(started.status()).toBe(201);
      await page.goto(`/d/projects/${testProject.key}/items/${item.item_number}`);
      await page.getByRole('button', { name: 'Agents panel', exact: true }).click();

      const replyBox = page.getByLabel('Reply', { exact: true });
      await replyBox.fill('Also update');
      await replyBox.press('Shift+Enter');
      await replyBox.pressSequentially('the docs.');
      await expect(replyBox).toHaveValue('Also update\nthe docs.');
      // The box empties once the reply is accepted.
      await replyBox.press('Enter');
      await expect(replyBox).toHaveValue('', { timeout: 15000 });

      const session = (await stubSessions(request)).find((s) => s.created.title.startsWith(`[${displayId}]`));
      expect(session?.replies).toEqual(['Also update\nthe docs.']);
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });

  test('a multi-repo item is blocked, splits into one item per repo, and a part starts an agent', async ({ page, request, testUser, testProject }) => {
    const { repo, item: first } = await setUp(request, testUser, testProject);
    const adminToken = getAdminToken();
    const suffix = randomUUID().slice(0, 8);
    const web = await api.createNamespaceRepository(request, adminToken, 'default', {
      url: `https://git.example.test/e2e/agent-web-${suffix}`,
      name: `agent-web-${suffix}`,
    });
    try {
      await api.updateNamespaceRepository(request, adminToken, 'default', web.id, { loom_workspace: LOOM_WORKSPACE });
      await api.assignProjectRepository(request, testUser.token, testProject.key, web.id);
      const item = await api.createWorkItem(request, testUser.token, testProject.key, {
        title: 'Rework the login flow', type: 'task', repository_ids: [repo.id, web.id], assignee_id: testUser.id,
      });
      const displayId = `${testProject.key}-${item.item_number}`;
      expect(first.item_number).not.toBe(item.item_number);

      await page.goto(`/d/projects/${testProject.key}/items/${item.item_number}`);
      await page.getByRole('button', { name: 'Start agent', exact: true }).first().click();
      const dialog = page.getByRole('dialog');
      await expect(dialog.getByRole('heading', { name: `Start an agent on ${displayId}`, exact: true })).toBeVisible();

      // Blocked: the dialog explains why and lists both repositories instead of the picker.
      await expect(dialog.getByText('this item is linked to 2')).toBeVisible();
      await expect(dialog.getByText(repo.name, { exact: true })).toBeVisible();
      await expect(dialog.getByText(web.name, { exact: true })).toBeVisible();
      await expect(dialog.getByRole('combobox', { name: 'Repository', exact: true })).toHaveCount(0);

      // Split, renaming the first part.
      await dialog.getByRole('button', { name: 'Split into 2 items', exact: true }).click();
      await expect(dialog.getByRole('heading', { name: `Split ${displayId}`, exact: true })).toBeVisible();
      const firstTitle = dialog.getByLabel(`Title for ${repo.name}`, { exact: true });
      await expect(firstTitle).toHaveValue(`Rework the login flow (${repo.name})`);
      await firstTitle.fill('API part');
      await dialog.getByRole('button', { name: 'Split', exact: true }).click();
      await expect(dialog.getByText('Created 2 items:')).toBeVisible({ timeout: 15000 });
      const links = dialog.getByRole('link');
      await expect(links).toHaveCount(2);

      // The original keeps no repository and is blocked by both parts, each with one repository.
      expect(await api.listWorkItemRepositories(request, testUser.token, testProject.key, item.item_number)).toEqual([]);
      const relations = await api.listRelations(request, testUser.token, testProject.key, item.item_number);
      expect(relations).toHaveLength(2);
      const parts = relations.map((r) => {
        expect(r.relation_type).toBe('blocks');
        expect(r.target_display_id).toBe(displayId);
        return Number(r.source_display_id.slice(r.source_display_id.lastIndexOf('-') + 1));
      });
      for (const n of parts) {
        expect(await api.listWorkItemRepositories(request, testUser.token, testProject.key, n)).toHaveLength(1);
      }

      // Open the first part and start its agent.
      const partId = (await links.first().textContent())!.trim();
      await links.first().click();
      await expect(dialog).not.toBeVisible();
      await expect(page).toHaveURL(new RegExp(`/items/${partId.slice(partId.lastIndexOf('-') + 1)}$`));
      await expect(page.getByText('API part').first()).toBeVisible();
      await page.getByRole('button', { name: 'Start agent', exact: true }).first().click();
      const start = page.getByRole('dialog');
      await expect(start.getByRole('combobox', { name: 'Repository', exact: true })).toHaveValue(repo.id);
      await start.getByRole('button', { name: 'Start agent', exact: true }).click();
      await expect(start).not.toBeVisible({ timeout: 15000 });
      await expect.poll(async () => (await stubSessions(request)).some((s) => s.created.title.startsWith(`[${partId}]`)), { timeout: 15000 }).toBe(true);
    } finally {
      await api.deleteNamespaceRepository(request, adminToken, 'default', web.id);
      await api.deleteNamespaceRepository(request, adminToken, 'default', repo.id);
    }
  });

  test('the List and Board show the agent status of items with a session, and nothing on others', async ({ page, request, testUser, testProject }) => {
    const { repo, item } = await setUp(request, testUser, testProject);
    await api.createWorkItem(request, testUser.token, testProject.key, { title: 'No agent here', type: 'task' });
    try {
      const sessionUrl = `${BASE_URL}/api/v1/default/projects/${testProject.key}/items/${item.item_number}/agent-session`;
      const headers = { Authorization: `Bearer ${testUser.token}` };
      const started = await request.post(sessionUrl, { headers, data: {} });
      expect(started.status()).toBe(201);
      // Reading the item's session stores loom's state on the row, as the worker's sync would.
      await expect.poll(async () => {
        const res = await request.get(sessionUrl, { headers });
        return (await res.json()).data.session.session_group;
      }, { timeout: 15000 }).toBe('needs_you');

      const indicator = (scope: ReturnType<typeof page.locator>) => scope.getByTestId('agent-indicator').filter({ visible: true });

      await page.goto(`/d/projects/${testProject.key}/items`);
      const table = page.getByRole('table');
      const row = table.getByRole('row').filter({ hasText: 'Fix login redirect' });
      await expect(indicator(row)).toHaveText('Needs you', { timeout: 10000 });
      await expect(indicator(row)).toHaveAttribute('data-agent-status', 'needs_you');
      await expect(indicator(table.getByRole('row').filter({ hasText: 'No agent here' }))).toHaveCount(0);

      // The tooltip gives the status, what the agent waits on, and when it was last read.
      await indicator(row).hover();
      const tip = page.getByRole('tooltip');
      await expect(tip).toContainText('Agent: Needs you');
      await expect(tip).toContainText('Waiting: Claude asked a question');
      await expect(tip).toContainText('Updated');

      await page.goto(`/d/projects/${testProject.key}/items?view=board`);
      const card = page.locator('div[draggable]').filter({ hasText: 'Fix login redirect' });
      await expect(indicator(card)).toHaveText('Needs you', { timeout: 10000 });
      await expect(indicator(page.locator('div[draggable]').filter({ hasText: 'No agent here' }))).toHaveCount(0);
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });

  test('starting leaves the item\'s status alone, and only the assignee sees Start agent', async ({ page, request, testUser, testProject }) => {
    const { repo, item } = await setUp(request, testUser, testProject);
    try {
      const before = (await api.getWorkItem(request, testUser.token, testProject.key, item.item_number)).status;
      expect(before).not.toBe('in_progress');
      await page.goto(`/d/projects/${testProject.key}/items/${item.item_number}`);
      await page.getByRole('button', { name: 'Start agent', exact: true }).first().click();
      const dialog = page.getByRole('dialog');
      // The start opens the dock's agent view and saves that; wait for the save before leaving the page.
      const dockSaved = page.waitForResponse((r) => r.request().method() === 'PUT' && r.url().includes('/user/preferences/dock_open'));
      await dialog.getByRole('button', { name: 'Start agent', exact: true }).click();
      await expect(dialog).not.toBeVisible({ timeout: 15000 });
      await dockSaved;

      // Only the person moves statuses: the start, settled once the dialog closes, left the item where it was.
      expect((await api.getWorkItem(request, testUser.token, testProject.key, item.item_number)).status).toBe(before);
      const sidebar = page.getByRole('complementary', { name: 'Properties' });
      const statusSelect = sidebar.locator('div', { has: page.locator('> label', { hasText: /^Status$/ }) }).first().locator('select');
      await expect(statusSelect).toHaveValue(before);

      // An item nobody is assigned to offers a hint instead of Start agent.
      const other = await api.createWorkItem(request, testUser.token, testProject.key, {
        title: 'Nobody owns this', type: 'task', repository_ids: [repo.id],
      });
      await page.goto(`/d/projects/${testProject.key}/items/${other.item_number}`);
      // getByText also matches the hidden mobile header, so keep only what is shown.
      const hint = page.getByText('Assign this item to yourself to start an agent.').filter({ visible: true });
      // The Start above left the dock open on its agent view, and it shows this item too: the header's hint plus the pane's.
      await expect(hint).toHaveCount(2, { timeout: 10000 });
      await expect(page.getByRole('button', { name: 'Start agent', exact: true })).toHaveCount(0);
      const dock = page.getByRole('complementary', { name: 'Agents', exact: true });
      await expect(dock.getByText('No agent has worked on this item yet.')).toBeVisible({ timeout: 10000 });
      await expect(page.getByRole('button', { name: 'Start agent', exact: true })).toHaveCount(0);
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });

  test('a viewer sees no Start button', async ({ browser, request, testUser, testProject }) => {
    const { repo, item } = await setUp(request, testUser, testProject);
    const viewer = await createLoggedInUser(request, getAdminToken(), `e2e-viewer-${randomUUID().slice(0, 8)}@test.local`, 'E2E Viewer');
    await api.addMember(request, testUser.token, testProject.key, viewer.id, 'viewer');
    const context = await browser.newContext({
      storageState: { cookies: [], origins: [{ origin: BASE_URL, localStorage: [{ name: 'weaver_token', value: viewer.token }] }] },
    });
    try {
      const page = await context.newPage();
      await page.goto(`/d/projects/${testProject.key}/items/${item.item_number}`);
      await page.getByRole('button', { name: 'Agents panel', exact: true }).click();
      const dock = page.getByRole('complementary', { name: 'Agents', exact: true });
      await expect(dock.getByText('No agent has worked on this item yet.')).toBeVisible({ timeout: 10000 });
      await expect(page.getByRole('button', { name: 'Start agent', exact: true })).toHaveCount(0);
    } finally {
      await context.close();
      await api.deactivateUser(request, getAdminToken(), viewer.id).catch(() => {});
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });

  test('a viewer sees a waiting agent read-only: no asks to answer and no reply box', async ({ browser, request, testUser, testProject }) => {
    const { repo, item } = await setUp(request, testUser, testProject);
    await startAgentAndWait(request, testUser, testProject.key, item.item_number);
    const viewer = await createLoggedInUser(request, getAdminToken(), `e2e-viewer-${randomUUID().slice(0, 8)}@test.local`, 'E2E Viewer');
    await api.addMember(request, testUser.token, testProject.key, viewer.id, 'viewer');
    const context = await browser.newContext({
      storageState: { cookies: [], origins: [{ origin: BASE_URL, localStorage: [{ name: 'weaver_token', value: viewer.token }] }] },
    });
    try {
      const page = await context.newPage();
      await page.goto(`/d/projects/${testProject.key}/items/${item.item_number}?tab=agent`);
      const dock = page.getByRole('complementary', { name: 'Agents', exact: true });

      // The viewer reads the conversation and why the agent waits.
      await expect(dock.getByText('I read the item and have a question before I start.')).toBeVisible({ timeout: 15000 });
      const needsYou = dock.getByRole('region', { name: 'Needs you', exact: true });
      await expect(needsYou.getByText('Claude asked a question', { exact: true })).toBeVisible();

      // The read-only line shows once the viewer's role is known, in place of the asks' controls and the reply box.
      await expect(dock.getByText('You can view this session but not answer it.', { exact: true })).toBeVisible();
      await expect(needsYou.getByRole('radio', { name: 'Small fix' })).toHaveCount(0);
      await expect(dock.getByRole('button', { name: 'Answer', exact: true })).toHaveCount(0);
      await expect(dock.getByLabel('Reply', { exact: true })).toHaveCount(0);
      await expect(dock.getByRole('button', { name: 'Send', exact: true })).toHaveCount(0);
    } finally {
      await context.close();
      await api.deactivateUser(request, getAdminToken(), viewer.id).catch(() => {});
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });
});
