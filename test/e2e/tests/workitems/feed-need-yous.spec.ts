import { randomUUID } from 'crypto';
import type { APIRequestContext } from '@playwright/test';
import { test, expect, getAdminToken, type TestProject, type TestUser } from '../../lib/fixtures';
import { stubSession } from '../../lib/agentChat';
import * as api from '../../lib/api';
import { createAssistantAdmin } from '../../lib/assistant';
import { holdUploads, pasteFiles } from '../../lib/files';
import { LOOM_WORKSPACE, answerAgentQuestion, closeWaitingOnQuestion, driveAgent, ensureLoomAgent, loomSessionId, setStubState, setUpAgentItem, startAgentAndWait, stubSessions } from '../../lib/loom';

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';

/** A repository mapped to the stub's workspace and assigned to the project, the bot a member, and two items linked to it: one assigned to the user, one unassigned. */
async function setUp(request: APIRequestContext, testUser: TestUser, testProject: TestProject) {
  const adminToken = getAdminToken();
  const botId = await ensureLoomAgent(request, adminToken);
  await api.addMember(request, testUser.token, testProject.key, botId, 'member');
  const suffix = randomUUID().slice(0, 8);
  const repo = await api.createNamespaceRepository(request, adminToken, 'default', {
    url: `https://git.example.test/e2e/feed-need-yous-${suffix}`,
    name: `feed-need-yous-${suffix}`,
  });
  await api.updateNamespaceRepository(request, adminToken, 'default', repo.id, { loom_workspace: LOOM_WORKSPACE });
  await api.assignProjectRepository(request, testUser.token, testProject.key, repo.id);
  const assigned = await api.createWorkItem(request, testUser.token, testProject.key, {
    title: 'Fix login redirect', type: 'task', repository_ids: [repo.id], assignee_id: testUser.id,
  });
  // Only the assignee may start an agent: the test assigns it to start the session, then clears it.
  const unassigned = await api.createWorkItem(request, testUser.token, testProject.key, {
    title: 'Unassigned work', type: 'task', repository_ids: [repo.id], assignee_id: testUser.id,
  });
  return { repo, assigned, unassigned };
}

test.describe('Feed Need yous', () => {
  test('lists the user\'s waiting sessions, answers one, and approves a finished one', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(180000);
    const { repo, assigned, unassigned } = await setUp(request, testUser, testProject);
    const displayId = `${testProject.key}-${assigned.item_number}`;
    const headers = { Authorization: `Bearer ${testUser.token}` };
    const sessionUrl = (itemNumber: number) =>
      `${BASE_URL}/api/v1/default/projects/${testProject.key}/items/${itemNumber}/agent-session`;
    const namespaces = await api.listNamespaces(request, getAdminToken());
    const namespace = namespaces.find((n) => n.slug === 'default')?.display_name ?? 'Default';
    try {
      // Start both sessions and wait until loom shows each one waiting on a question.
      for (const item of [assigned, unassigned]) {
        const started = await request.post(sessionUrl(item.item_number), { headers, data: {} });
        expect(started.status()).toBe(201);
      }
      await api.updateWorkItem(request, testUser.token, testProject.key, unassigned.item_number, { assignee_id: null });
      for (const item of [assigned, unassigned]) {
        await expect.poll(async () => {
          const res = await request.get(sessionUrl(item.item_number), { headers });
          return (await res.json()).data.session.session_group;
        }, { timeout: 15000 }).toBe('needs_you');
      }

      // Only the session on the user's own item is listed.
      await page.goto('/user/feed');
      const entries = page.getByTestId('needs-you-entry');
      await expect(entries).toHaveCount(1, { timeout: 45000 });
      const entry = entries.first();
      await expect(entry).toContainText(namespace);
      await expect(entry).toContainText(testProject.key);
      await expect(entry).toContainText(displayId);
      await expect(entry).toContainText('Fix login redirect');
      await expect(entry).toContainText(repo.name);
      await expect(entry).toContainText('Needs you');
      await expect(entry).toContainText('Which approach should I take?');
      await expect(entry).not.toContainText('Unassigned work');

      // The Feed nav item carries the count.
      const feedLink = page.getByRole('link', { name: /Feed/ }).filter({ visible: true }).first();
      await expect(feedLink).toContainText('1');

      // Answering clears the entry and the badge.
      await entry.getByText('Small fix').click();
      await entry.getByRole('button', { name: 'Answer' }).click();
      await expect(entries).toHaveCount(0, { timeout: 20000 });
      // Short of the 30 s list poll, so it proves the list refreshes when the entry hides.
      await expect(feedLink).not.toContainText('1', { timeout: 10000 });

      // A session that finishes waits for approval, as Done.
      const finished = await request.post(`${sessionUrl(assigned.item_number)}/send`, { headers, data: { text: '[e2e] finish' } });
      expect(finished.ok()).toBeTruthy();
      await expect.poll(async () => {
        const res = await request.get(sessionUrl(assigned.item_number), { headers });
        return (await res.json()).data.loom?.verdict;
      }, { timeout: 15000 }).toBe('done');
      await page.reload();
      await expect(entries).toHaveCount(1, { timeout: 60000 });
      await expect(entry).toContainText('Done');
      await expect(entry).toContainText('Finished: PR is up');

      // Approve sends "Approve" to the session; the stub stays done, so the entry stays.
      await entry.getByRole('button', { name: 'Approve' }).click();
      await expect.poll(async () => {
        // The session Weaver started for this item is titled "[<display ID>] <item title>".
        const session = (await stubSessions(request)).find((s) => s.title.startsWith(`[${displayId}]`));
        return session?.replies.includes('Approve') ?? false;
      }, { timeout: 15000 }).toBe(true);
      await expect(entries).toHaveCount(1);

      // The item link opens the Agents dock: ?tab=agent opens it, and the page clears the parameter.
      const itemLink = entry.getByRole('link', { name: new RegExp(displayId) });
      await expect(itemLink).toHaveAttribute('href', new RegExp(`/items/${assigned.item_number}\\?tab=agent$`));
      await itemLink.click();
      await expect(page).toHaveURL(new RegExp(`/items/${assigned.item_number}$`));
      const dock = page.getByRole('complementary', { name: 'Agents', exact: true });
      await expect(dock).toBeVisible({ timeout: 15000 });
      await expect(dock.getByText('I read the item and have a question before I start.')).toBeVisible({ timeout: 15000 });
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id).catch(() => {});
    }
  });

  test('the Feed lists agents that need an answer apart from finished ones', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(120000);
    const { repo, item: asking, displayId: idAsking } = await setUpAgentItem(request, testUser, testProject);
    try {
      const finished = await api.createWorkItem(request, testUser.token, testProject.key, {
        title: 'Finished agent item', type: 'task', repository_ids: [repo.id], assignee_id: testUser.id,
      });
      const idFinished = `${testProject.key}-${finished.item_number}`;
      await startAgentAndWait(request, testUser, testProject.key, asking.item_number);
      await startAgentAndWait(request, testUser, testProject.key, finished.item_number);
      await driveAgent(request, testUser, testProject.key, finished.item_number, 'finished');

      await page.goto('/user/feed');
      const answer = page.getByTestId('feed-answer');
      const review = page.getByTestId('feed-review');
      await expect(answer.getByRole('heading', { name: 'Needs your answer', exact: true })).toBeVisible({ timeout: 45000 });
      await expect(answer.getByTestId('feed-count')).toHaveText('1');
      await expect(answer.getByTestId('needs-you-entry')).toHaveCount(1);
      await expect(answer.getByTestId('needs-you-entry')).toContainText(idAsking);
      await expect(answer.getByTestId('needs-you-entry')).toContainText(/Waiting (< 1m|\d+m)/);
      await expect(review.getByRole('heading', { name: 'Finished, to review', exact: true })).toBeVisible();
      await expect(review.getByTestId('feed-count')).toHaveText('1');
      await expect(review.getByTestId('needs-you-entry')).toHaveCount(1);
      await expect(review.getByTestId('needs-you-entry')).toContainText(idFinished);
      await expect(review.getByTestId('needs-you-entry')).toContainText(/Finished (< 1m|\d+m) ago/);
      await expect(page.getByRole('heading', { name: 'Need yous' })).toHaveCount(0);
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id).catch(() => {});
    }
  });

  test('a finished agent is closed from its Feed entry', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(120000);
    const { repo, item, displayId } = await setUpAgentItem(request, testUser, testProject);
    try {
      await startAgentAndWait(request, testUser, testProject.key, item.item_number);
      // A finished agent with its question still open shows the question, not Approve: answer it first.
      await answerAgentQuestion(request, testUser.token, testProject.key, item.item_number);
      await driveAgent(request, testUser, testProject.key, item.item_number, 'finished');

      await page.goto('/user/feed');
      const entry = page.getByTestId('feed-review').getByTestId('needs-you-entry');
      await expect(entry).toContainText(displayId, { timeout: 45000 });
      const close = entry.getByRole('button', { name: 'Close session', exact: true });
      await expect(entry.getByRole('button', { name: 'Approve', exact: true })).toBeVisible();
      await expect(close).toBeVisible();
      const url = page.url();

      const closed = page.waitForRequest(
        (r) => r.method() === 'POST' && r.url().includes(`/projects/${testProject.key}/items/${item.item_number}/agent-session/close`),
      );
      await close.click();
      const dialog = page.getByRole('dialog');
      await expect(dialog.getByRole('heading', { name: 'Close this agent session?', exact: true })).toBeVisible();
      await dialog.getByRole('button', { name: 'Close session', exact: true }).click();
      await closed;

      // A closing agent waits on no one: its entry leaves the Feed, and the page never moved.
      await expect(page.getByTestId('needs-you-entry')).toHaveCount(0, { timeout: 20000 });
      await expect(page.getByRole('dialog')).toHaveCount(0, { timeout: 15000 });
      expect(page.url()).toBe(url);
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id).catch(() => {});
    }
  });

  test('a reply whose upload fails once a question has taken the box is back in it, with its file', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(150_000);
    const { repo, item, displayId } = await setUpAgentItem(request, testUser, testProject);
    try {
      await startAgentAndWait(request, testUser, testProject.key, item.item_number);
      const id = await loomSessionId(request, testUser, testProject.key, item.item_number);
      // It waits on its user with no question open, so its entry has the reply box.
      await setStubState(request, id, { status: 'Ready', group: 'needs_you', ask: false });
      const held = await holdUploads(page);

      await page.goto('/user/feed');
      const entry = page.getByTestId('needs-you-entry');
      await expect(entry).toContainText(displayId, { timeout: 45000 });
      const reply = entry.getByLabel('Reply', { exact: true });
      await expect(reply).toBeVisible({ timeout: 15000 });
      await pasteFiles(reply, [{ name: 'one.txt', mimeType: 'text/plain', buffer: Buffer.from('in one') }]);
      await reply.pressSequentially('from the inbox');
      await reply.press('Enter');
      await expect.poll(() => held.length).toBe(1);

      await setStubState(request, id, { status: 'Prompting', ask: true });
      await expect(entry.getByRole('button', { name: 'Answer', exact: true })).toBeVisible({ timeout: 15000 });
      await expect(reply).toHaveCount(0);
      const failed = page.waitForResponse((r) => r.request().method() === 'POST' && r.url().endsWith('/attachments'));
      await held[0].fulfill({ status: 500, contentType: 'application/json', body: '{"error":{"code":"INTERNAL_ERROR","message":"x"}}' });
      await failed;

      await setStubState(request, id, { status: 'Ready', ask: false });
      await expect(reply).toHaveValue('from the inbox', { timeout: 15000 });
      await expect(entry.getByTestId('file-chip')).toHaveText([/one\.txt/]);
      await expect(entry.getByRole('alert').filter({ hasText: "Nothing was sent: one.txt didn't upload." })).toBeVisible();
      expect((await stubSession(request, id)).sends).toEqual([]);

      await entry.getByRole('button', { name: 'Send', exact: true }).click();
      await expect.poll(() => held.length).toBe(2);
      await held[1].continue();
      await expect.poll(async () => (await stubSession(request, id)).sends.length, { timeout: 15000 }).toBe(1);
      expect((await stubSession(request, id)).sends[0].text).toMatch(/^from the inbox\n\n\[Weaver attachments: .*\n- one\.txt /);
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id).catch(() => {});
    }
  });

  test('an agent that asks a question offers no close in the Feed', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(120000);
    const { repo, item, displayId } = await setUpAgentItem(request, testUser, testProject);
    try {
      await startAgentAndWait(request, testUser, testProject.key, item.item_number);
      const read = page.waitForResponse(
        (r) => r.request().method() === 'GET' && new URL(r.url()).pathname.endsWith(`/projects/${testProject.key}/items/${item.item_number}/agent-session`) && r.ok(),
        { timeout: 45000 },
      );
      await page.goto('/user/feed');
      const entry = page.getByTestId('feed-answer').getByTestId('needs-you-entry');
      await expect(entry).toContainText(displayId, { timeout: 45000 });
      await read;
      // The entry has its asks, so its view has loaded: still no control.
      await expect(entry.getByRole('button', { name: 'Answer', exact: true })).toBeVisible({ timeout: 15000 });
      await expect(entry.getByTestId('close-agent')).toHaveCount(0);
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id).catch(() => {});
    }
  });

  test('a failed close shows in the entry, with a retry', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(120000);
    const { repo, item, displayId } = await setUpAgentItem(request, testUser, testProject);
    try {
      await startAgentAndWait(request, testUser, testProject.key, item.item_number);
      // A finished agent with its question still open shows the question, not Approve: answer it first.
      await answerAgentQuestion(request, testUser.token, testProject.key, item.item_number);
      await driveAgent(request, testUser, testProject.key, item.item_number, 'finished');

      // Only this item's session read is changed: it answers as though the last close failed.
      await page.route(new RegExp(`/projects/${testProject.key}/items/${item.item_number}/agent-session(\\?.*)?$`), async (route) => {
        if (route.request().method() !== 'GET') return route.fallback();
        const response = await route.fetch();
        const body = await response.json();
        body.data.session = { ...body.data.session, close_step: 'failed', close_error: 'loom_unreachable', close_requested_at: null };
        return route.fulfill({ response, json: body });
      });

      await page.goto('/user/feed');
      const entry = page.getByTestId('feed-review').getByTestId('needs-you-entry');
      await expect(entry).toContainText(displayId, { timeout: 45000 });
      await expect(entry).toContainText("Closing failed: Loom can't be reached right now.", { timeout: 15000 });
      await expect(entry.getByRole('button', { name: 'Close session', exact: true })).toHaveCount(0);
      const retry = entry.getByRole('button', { name: 'Retry close', exact: true });
      await expect(retry).toBeVisible();

      const closed = page.waitForRequest(
        (r) => r.method() === 'POST' && r.url().includes(`/projects/${testProject.key}/items/${item.item_number}/agent-session/close`),
      );
      await retry.click();
      const dialog = page.getByRole('dialog');
      await expect(dialog.getByRole('heading', { name: 'Close this agent session?', exact: true })).toBeVisible();
      await dialog.getByRole('button', { name: 'Close session', exact: true }).click();
      await closed;
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id).catch(() => {});
    }
  });

  test('a close waiting on a question shows on the Feed with Skip wrap-up and no reply box', async ({ page, request, testUser, testProject }) => {
    // The worker's loom.close ticks every 30 s: one tick sends the wrap-up, which the test then holds on a question.
    test.setTimeout(150000);
    const { repo, item, displayId } = await setUpAgentItem(request, testUser, testProject);
    try {
      await startAgentAndWait(request, testUser, testProject.key, item.item_number);
      await closeWaitingOnQuestion(request, testUser, testProject.key, item.item_number);

      await page.goto('/user/feed');
      const entry = page.getByTestId('feed-answer').getByTestId('needs-you-entry');
      await expect(entry).toHaveCount(1, { timeout: 45000 });
      await expect(entry).toContainText(displayId);
      await expect(entry).toContainText('The agent is waiting on a question or permission. Answer it in loom, or skip the wrap-up.');
      // A closing session takes no reply or answer: only Skip wrap-up, and the link to the session.
      const skip = entry.getByRole('button', { name: 'Skip wrap-up', exact: true });
      await expect(skip).toBeVisible();
      await expect(entry.getByRole('textbox')).toHaveCount(0);
      await expect(entry.getByRole('button', { name: 'Approve', exact: true })).toHaveCount(0);
      await expect(entry.getByRole('button', { name: 'Answer', exact: true })).toHaveCount(0);
      await expect(entry.getByRole('link', { name: 'Open session' })).toBeVisible();

      // Skipping loses what the agent has not recorded, so the button asks first, and nothing is sent until Confirm.
      let posted = 0;
      page.on('request', (r) => {
        if (r.method() === 'POST' && r.url().includes(`/projects/${testProject.key}/items/${item.item_number}/agent-session/close/skip-wrap-up`)) posted++;
      });
      await skip.click();
      await expect(entry.getByText("Close without waiting? Anything the agent hasn't recorded yet stays only in the archived chat.")).toBeVisible();
      expect(posted).toBe(0);
      await entry.getByRole('button', { name: 'Cancel', exact: true }).click();
      await expect(skip).toBeVisible();
      await expect(entry.getByRole('button', { name: 'Confirm', exact: true })).toHaveCount(0);
      expect(posted).toBe(0);

      const skipped = page.waitForRequest(
        (r) => r.method() === 'POST' && r.url().includes(`/projects/${testProject.key}/items/${item.item_number}/agent-session/close/skip-wrap-up`),
      );
      await skip.click();
      await entry.getByRole('button', { name: 'Confirm', exact: true }).click();
      await skipped;
      expect(posted).toBe(1);
      // The wrap-up is skipped, so the close waits on no one: the entry leaves the Feed.
      await expect(page.getByTestId('needs-you-entry')).toHaveCount(0, { timeout: 20000 });
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id).catch(() => {});
    }
  });

  test('the sidebar and the top bar count only agents that need an answer', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(120000);
    const { repo, item: first } = await setUpAgentItem(request, testUser, testProject);
    try {
      const second = await api.createWorkItem(request, testUser.token, testProject.key, {
        title: 'Second agent item', type: 'task', repository_ids: [repo.id], assignee_id: testUser.id,
      });
      await startAgentAndWait(request, testUser, testProject.key, first.item_number);
      await driveAgent(request, testUser, testProject.key, first.item_number, 'finished');

      const needsYouListed = () =>
        page.waitForResponse((r) => new URL(r.url()).pathname === '/api/v1/user/agent-sessions/needs-you' && r.ok(), { timeout: 45000 });
      const feedLink = page.getByRole('link', { name: /Feed/ }).filter({ visible: true }).first();
      const topBar = page.getByTestId('agent-dock-toggle');

      // One finished agent and none asking: no count, in either place, once the list has answered.
      const listed = needsYouListed();
      await page.goto('/user/feed');
      await listed;
      await expect(page.getByTestId('feed-review')).toBeVisible({ timeout: 15000 });
      await expect(feedLink).not.toContainText(/\d/);
      await expect(topBar).toBeVisible();
      await expect(topBar).not.toContainText(/\d/);

      // A second agent that asks (the stub's sessions start on a question) is the one the counts show.
      await startAgentAndWait(request, testUser, testProject.key, second.item_number);
      const relisted = needsYouListed();
      await page.reload();
      await relisted;
      await expect(feedLink).toContainText('1', { timeout: 15000 });
      await expect(topBar).toHaveText('1');
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id).catch(() => {});
    }
  });

  test('a system admin who only views the project answers from the Inbox, as the API lets them', async ({ browser, request, testUser, testProject }) => {
    // Its own admin: the Inbox is per user, and other specs drive the setup admin in parallel.
    const suffix = randomUUID().slice(0, 8);
    const admin = await createAssistantAdmin(request, getAdminToken(), `e2e-inbox-viewer-admin-${suffix}@test.local`, `Viewer Admin ${suffix}`);
    const asAdmin: TestUser = { id: admin.id, email: admin.email, displayName: `Viewer Admin ${suffix}`, password: '', token: admin.token };
    // A viewer can't be assigned an item: assign it as a member, start the agent, then make them a viewer.
    await api.addMember(request, testUser.token, testProject.key, admin.id, 'member');
    const { repo, item } = await setUpAgentItem(request, asAdmin, testProject);
    const context = await browser.newContext({
      storageState: { cookies: [], origins: [{ origin: BASE_URL, localStorage: [{ name: 'weaver_token', value: admin.token }] }] },
    });
    try {
      await startAgentAndWait(request, asAdmin, testProject.key, item.item_number);
      await api.updateMemberRole(request, testUser.token, testProject.key, admin.id, 'viewer');

      const page = await context.newPage();
      await page.goto('/user/feed');
      const entries = page.getByTestId('needs-you-entry');
      await expect(entries).toHaveCount(1, { timeout: 45000 });
      const entry = entries.first();

      // The asks show with their controls, not the read-only line a viewer who isn't a system admin gets.
      await expect(entry).toContainText('Which approach should I take?', { timeout: 15000 });
      await expect(entry.getByRole('button', { name: 'Answer', exact: true })).toBeVisible();
      await expect(entry).not.toContainText('You can view this session but not answer it.');

      // And the API takes the answer.
      await entry.getByText('Small fix').click();
      await entry.getByRole('button', { name: 'Answer', exact: true }).click();
      await expect(entries).toHaveCount(0, { timeout: 20000 });
    } finally {
      await context.close();
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id).catch(() => {});
      await api.deactivateUser(request, getAdminToken(), admin.id).catch(() => {});
    }
  });
});
