import { randomUUID } from 'crypto';
import type { APIRequestContext, Page } from '@playwright/test';
import { test as base, expect, getAdminToken, type TestUser } from '../../lib/fixtures';
import * as api from '../../lib/api';
import { createAssistantAdmin, resetDock, setAssistantEnabled } from '../../lib/assistant';
import { addAgentBot, createLoggedInUser, createWorkspaceRepo, startAgentAndWait } from '../../lib/loom';

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';
// The model stub (test/e2e/stubs/model) stands in for the model provider; the API reaches it by this name,
// and so does the Playwright container, for its call log.
const MODEL_STUB_URL = process.env.MODEL_STUB_URL || 'http://model-stub:8080';

// An item chat waiting on the user (ADEVT-921): a chat whose turn ends on a question is judged by the model
// provider (the stub), and then shows under "Needs your answer" in the dock's list, in the Assistant button's
// count and on the Feed, where a Designer or Planner chat shows under its own name and opens that agent's chat;
// the same chats are rows on the project and global Agents pages and in the Agents workspace's rail, with loom
// on or off; a pending approval waits on the user with no model call. The count and the Feed
// read the chat list through a 30 s idle poll, so every wait for one to appear or leave reloads the page
// (it reads the list afresh) instead of waiting on a poll. The assistant is admin-only and keeps its chats
// per user, so the spec runs as an admin of its own (see createAssistantAdmin). playwright.config.ts runs it
// in its own project, because it switches the global assistant_enabled setting.
let admin: { id: string; email: string; token: string } | undefined;

const test = base.extend({
  storageState: async ({}, use) => {
    const state = {
      cookies: [],
      // Playwright's request fixture reads storageState too, before beforeAll has made the admin.
      origins: admin ? [{ origin: BASE_URL, localStorage: [{ name: 'weaver_token', value: admin.token }] }] : [],
    };
    await use(state as any);
  },
});

test.describe.configure({ mode: 'serial' });

function specAdmin() {
  if (!admin) throw new Error('the spec admin is created in beforeAll');
  return admin;
}

interface ModelCall {
  effort: string;
  last_message: string;
}

/** What the model stub was asked since its last reset. */
async function modelCalls(request: APIRequestContext): Promise<ModelCall[]> {
  const res = await request.get(`${MODEL_STUB_URL}/__stub/calls`);
  if (!res.ok()) throw new Error(`Model stub calls failed (${res.status()})`);
  return res.json();
}

async function resetModelStub(request: APIRequestContext): Promise<void> {
  const res = await request.post(`${MODEL_STUB_URL}/__stub/reset`);
  if (!res.ok()) throw new Error(`Model stub reset failed (${res.status()})`);
}

/** Starts the spec's admin on an empty conversation with no open item chats and the dock closed. */
async function freshChats(request: APIRequestContext): Promise<void> {
  const headers = { Authorization: `Bearer ${specAdmin().token}` };
  const reset = await request.delete(`${BASE_URL}/api/v1/assistant/conversation`, { headers });
  if (!reset.ok()) throw new Error(`New chat failed (${reset.status()}): ${await reset.text()}`);
  const list = await request.get(`${BASE_URL}/api/v1/assistant/conversations`, { headers });
  if (!list.ok()) throw new Error(`List conversations failed (${list.status()}): ${await list.text()}`);
  const tabs: { id: string; kind: string }[] = (await list.json()).data;
  for (const tab of tabs.filter((t) => t.kind === 'item')) {
    const res = await request.post(`${BASE_URL}/api/v1/assistant/conversations/${tab.id}/close`, { headers });
    if (!res.ok()) throw new Error(`Close conversation failed (${res.status()}): ${await res.text()}`);
  }
  await resetDock(request, specAdmin().token);
}

/** A project of the spec admin's (deleted after the spec) with one item. */
const projectKeys: string[] = [];
async function newItem(request: APIRequestContext, title: string) {
  const key = 'W' + randomUUID().replace(/[^a-f0-9]/g, '').slice(0, 4).toUpperCase();
  await api.createProject(request, specAdmin().token, key, `Waiting ${key}`);
  projectKeys.push(key);
  const item = await api.createWorkItem(request, specAdmin().token, key, { title, type: 'task' });
  return { key, title, displayId: `${key}-${item.item_number}`, url: `/d/projects/${key}/items/${item.item_number}` };
}

type Panel = ReturnType<Page['getByTestId']>;

/** The dock, opened (the Assistant button opens it unless it is already open, as it is after a reload that kept it). */
async function openPanel(page: Page): Promise<Panel> {
  const panel = page.getByTestId('dock');
  if (!(await panel.isVisible())) await page.getByTestId('assistant-toggle').click();
  await expect(panel).toBeVisible();
  return panel;
}

/** The dock's list of chats, opened from its top line unless it is open. */
async function openList(panel: Panel): Promise<Panel> {
  const list = panel.getByTestId('dock-list');
  if (!(await list.isVisible())) await panel.getByTestId('dock-top-line').click();
  await expect(list).toBeVisible();
  return list;
}

/** Sends `text` in the dock's active chat. */
async function send(panel: Panel, text: string): Promise<void> {
  const input = panel.getByTestId('assistant-input');
  await expect(input).toBeEnabled({ timeout: 15000 });
  await input.fill(text);
  await panel.getByTestId('assistant-send').click();
}

/** The Assistant button's count of chats waiting on the user. */
function waitingCount(page: Page) {
  return page.getByTestId('assistant-waiting-count');
}

/** The Feed's entries for chats that need an answer (its "Needs your answer" section). */
function waitingEntries(page: Page) {
  return page.getByTestId('feed-answer').getByTestId('waiting-chat-entry');
}

/** The Feed's entries for chats judged done (its "Finished, to review" section). */
function finishedEntries(page: Page) {
  return page.getByTestId('feed-review').getByTestId('waiting-chat-entry');
}

/**
 * Reloads `page` until `check` passes. The count and the Feed read the chat list through a 30 s idle poll,
 * so a bare expect would pass or fail on the poll's luck; a reload reads the list afresh. `check` runs after
 * the list's response, so an absence it asserts is the list's answer, not a page still loading.
 */
async function reloadUntil(page: Page, check: () => Promise<void>): Promise<void> {
  await expect(async () => {
    const listed = page.waitForResponse(
      (r) => r.request().method() === 'GET' && new URL(r.url()).pathname === '/api/v1/assistant/conversations' && r.ok(),
      { timeout: 15000 },
    );
    await page.reload();
    await listed;
    await check();
  }).toPass({ timeout: 60000, intervals: [1000, 2000, 3000] });
}

/** A dock tab of the agent named `name` (the tab row beside the + button). */
function agentTab(page: Page, name: string) {
  return page.getByTestId('dock').getByTestId('dock-tabs').getByRole('button', { name, exact: true });
}

/** Starts a Designer chat on the item the dock shows, from the tab row's + button, and waits for its tab. */
async function startDesigner(page: Page, panel: Panel): Promise<void> {
  await panel.getByTestId('dock-tabs').getByRole('button', { name: 'Chat with another agent', exact: true }).click();
  await page.getByRole('menu', { name: 'Agents to chat with', exact: true }).getByRole('menuitem', { name: /^Designer/ }).click();
  await expect(agentTab(page, 'Designer')).toHaveAttribute('aria-pressed', 'true');
}

/**
 * An item with a Designer chat whose last turn ends on a question the model stub's judge calls needs_you,
 * started from the tab row's + button. Returns once the judge has answered, so the chat waits on the user.
 */
async function designerAsks(page: Page, request: APIRequestContext, title: string) {
  const item = await newItem(request, title);
  const before = (await modelCalls(request)).length;
  await page.goto(item.url);
  const panel = await openPanel(page);
  await startDesigner(page, panel);
  await send(panel, 'ask me');
  await expect(panel.getByText('Which do you want, A or B?', { exact: true })).toBeVisible({ timeout: 15000 });
  await expect(panel.getByTestId('assistant-input')).toBeEnabled({ timeout: 15000 });
  // The judge runs after the turn ends; its verdict is stored once the stub has answered.
  await expect.poll(async () => (await modelCalls(request)).length, { timeout: 30000 }).toBe(before + 1);
  return item;
}

/**
 * Every path through which the web app asks the API about loom (web/src/api/agentSessions.ts and global.ts): the
 * global, the user's and a project's session lists, the accounts, one item's session and everything under it
 * (launch options, stream, turns, documents, diff, land and the rest), a namespace's loom workspaces and the admin
 * loom status.
 */
const LOOM_PATHS = [
  /^\/api\/v1\/agent-sessions(\/accounts)?$/,
  /^\/api\/v1\/user\/agent-sessions(\/needs-you)?$/,
  /^\/api\/v1\/[^/]+\/projects\/[^/]+\/agent-sessions(\/active)?$/,
  /^\/api\/v1\/[^/]+\/projects\/[^/]+\/items\/\d+\/agent-session(\/.*)?$/,
  /^\/api\/v1\/namespaces\/[^/]+\/loom\/workspaces$/,
  /^\/api\/v1\/admin\/loom$/,
];

test.describe('AI assistant: a chat waiting on you', () => {
  test.beforeAll(async ({ request }) => {
    const suffix = randomUUID().slice(0, 8);
    admin = await createAssistantAdmin(request, getAdminToken(), `e2e-asst-wait-${suffix}@test.local`, `Assistant Waiting ${suffix}`);
    await setAssistantEnabled(request, getAdminToken(), true);
    await api.setModelProvider(request, getAdminToken(), {
      provider: 'anthropic',
      model: 'claude-haiku-5-5',
      base_url: 'http://model-stub:8080',
      api_key: 'sk-ant-e2e-dummy',
    });
    await api.setSystemSetting(request, getAdminToken(), 'feature_assistant_waiting', true);
    await resetModelStub(request);
  });

  test.afterAll(async ({ request }) => {
    // A failed restore is logged, not swallowed: it leaves the switch on or the provider set for the
    // projects that run after this one. It does not throw, so the restores below still run.
    const logged = (what: string) => (err: unknown) => console.warn(`assistant-waiting cleanup: ${what} failed: ${err}`);
    await api.setSystemSetting(request, getAdminToken(), 'feature_assistant_waiting', false).catch(logged('turning feature_assistant_waiting off'));
    await api.deleteModelProvider(request, getAdminToken()).catch(logged('deleting the model provider'));
    await setAssistantEnabled(request, getAdminToken(), false);
    for (const key of projectKeys) await api.deleteProject(request, specAdmin().token, key).catch(() => {});
  });

  test('a chat that asks shows under Needs your answer, in the count and on the Feed, and leaves once answered', async ({ page, request }) => {
    test.setTimeout(240_000);
    await freshChats(request);
    await resetModelStub(request);
    const item = await newItem(request, 'Ask me something');

    await page.goto(item.url);
    const panel = await openPanel(page);
    await send(panel, 'ask me');
    await expect(panel.getByText('Which do you want, A or B?', { exact: true })).toBeVisible({ timeout: 15000 });
    await expect(panel.getByTestId('assistant-input')).toBeEnabled({ timeout: 15000 });
    // The judge runs after the turn ends; its verdict is stored once the stub has answered.
    await expect.poll(async () => (await modelCalls(request)).length, { timeout: 30000 }).toBe(1);

    // The count reads the list afresh after a reload; the dock list groups the chat under Needs your answer.
    await reloadUntil(page, async () => {
      await expect(waitingCount(page)).toHaveText('1', { timeout: 5000 });
    });
    const reloaded = await openPanel(page);
    const list = await openList(reloaded);
    const group = list.getByRole('group', { name: 'Needs your answer', exact: true });
    await expect(group).toBeVisible();
    await expect(group.locator(`[data-row-key="default/${item.displayId}"]`)).toHaveCount(1);

    // The Feed shows the chat with the judge's gist and a way back into it.
    await page.goto('/user/feed');
    await expect(waitingEntries(page)).toHaveCount(1, { timeout: 15000 });
    await expect(page.getByTestId('feed-answer').getByRole('heading', { name: 'Needs your answer', exact: true })).toBeVisible();
    await expect(page.getByTestId('feed-review')).toHaveCount(0);
    const entry = waitingEntries(page).first();
    await expect(entry).toContainText("answer the stub's question");
    await expect(entry).toContainText(`${item.displayId} ${item.title}`);
    await entry.getByRole('link', { name: 'Open chat', exact: true }).click();
    // The page clears the ?tab=assistant it was opened with; the open chat below shows that it was read.
    await expect(page).toHaveURL(new RegExp(`/items/${item.displayId.split('-')[1]}(\\?|$)`));
    const opened = page.getByTestId('dock');
    await expect(opened).toBeVisible({ timeout: 15000 });
    await expect(opened.getByTestId('dock-top-line')).toHaveText(`${item.displayId} ${item.title}`, { timeout: 15000 });
    await expect(opened.getByText('Which do you want, A or B?', { exact: true })).toBeVisible({ timeout: 15000 });

    // Answering ends the wait: the next turn's reply is no question, so the judge says done.
    await send(opened, 'A');
    await expect(opened.getByText('Stub reply.', { exact: true })).toHaveCount(1, { timeout: 15000 });
    await expect(opened.getByTestId('assistant-input')).toBeEnabled({ timeout: 15000 });
    await expect.poll(async () => (await modelCalls(request)).length, { timeout: 30000 }).toBe(2);
    await reloadUntil(page, async () => {
      await expect(waitingCount(page)).toHaveCount(0, { timeout: 5000 });
    });
    await page.goto('/user/feed');
    await reloadUntil(page, async () => {
      await expect(waitingEntries(page)).toHaveCount(0, { timeout: 5000 });
    });
    // The chat judged done is not gone: it lists under "Finished, to review", with the time it finished.
    const review = page.getByTestId('feed-review');
    await expect(review.getByRole('heading', { name: 'Finished, to review', exact: true })).toBeVisible({ timeout: 15000 });
    await expect(finishedEntries(page)).toHaveCount(1);
    await expect(finishedEntries(page).first()).toContainText(`${item.displayId} ${item.title}`);
    await expect(finishedEntries(page).first()).toContainText(/Finished (< 1m|\d+m) ago/);
    await expect(page.getByTestId('feed-answer')).toHaveCount(0);
    // And it does not count as waiting on an answer.
    await expect(waitingCount(page)).toHaveCount(0);

    const calls = await modelCalls(request);
    expect(calls.map((c) => c.effort)).toEqual(['low', 'low']);
    expect(calls[0].last_message).toContain('Which do you want, A or B?');
    expect(calls[1].last_message).toContain('Stub reply.');
  });

  test('a Designer chat that asks shows on the Feed under its name and opens that chat', async ({ page, request }) => {
    test.setTimeout(240_000);
    await freshChats(request);
    await resetModelStub(request);
    const item = await designerAsks(page, request, 'Design me');

    // An Assistant chat on the same item, more recent and chosen, so only ?agent= can pick the Designer's.
    await agentTab(page, 'Assistant').click();
    const dock = page.getByTestId('dock');
    await send(dock, 'hello');
    await expect(dock.getByText('Stub reply.', { exact: true })).toBeVisible({ timeout: 15000 });
    await expect.poll(async () => (await modelCalls(request)).length, { timeout: 30000 }).toBe(2);

    await page.goto('/user/feed');
    await reloadUntil(page, async () => {
      await expect(waitingEntries(page)).toHaveCount(1, { timeout: 5000 });
    });
    const entry = waitingEntries(page).first();
    await expect(entry.getByText('Designer', { exact: true })).toBeVisible();
    await expect(entry).not.toContainText('Assistant');
    await entry.getByRole('link', { name: 'Open chat', exact: true }).click();
    await expect(agentTab(page, 'Designer')).toHaveAttribute('aria-pressed', 'true', { timeout: 15000 });
    await expect(page.getByTestId('dock').getByText('Which do you want, A or B?', { exact: true })).toBeVisible();

    // The dock's list files the item under Needs your answer and marks only the Designer's chat: the
    // Assistant's chat on the item has replied and waits on nothing.
    const list = await openList(page.getByTestId('dock'));
    const group = list.getByRole('group', { name: 'Needs your answer', exact: true });
    const row = group.locator(`[data-row-key="default/${item.displayId}"]`);
    await expect(row).toHaveCount(1);
    // The chat's marker says the word the Agents pages print for a chat that asks, "Needs you".
    await expect(row.getByText('Needs you', { exact: true })).toHaveCount(1);

    // A page load that names the Designer, with no remembered choice, picks its chat over the Assistant's,
    // which is more recent.
    await page.evaluate(() => sessionStorage.clear());
    await page.goto(`${item.url}?tab=assistant&agent=designer`);
    await expect(agentTab(page, 'Designer')).toHaveAttribute('aria-pressed', 'true', { timeout: 15000 });
    await expect(page.getByTestId('dock').getByText('Which do you want, A or B?', { exact: true })).toBeVisible();

    // An agent with no chat on the item opens the item's usual chat, and no draft: the one the dock would
    // show without the link, which is the Designer's while the browser session remembers that choice,
    // and the most recently active (the Assistant's) once it doesn't.
    await page.goto(`${item.url}?tab=assistant&agent=planner`);
    await expect(agentTab(page, 'Designer')).toHaveAttribute('aria-pressed', 'true', { timeout: 15000 });
    await expect(agentTab(page, 'Planner')).toHaveCount(0);
    await page.evaluate(() => sessionStorage.clear());
    await page.goto(`${item.url}?tab=assistant&agent=planner`);
    await expect(agentTab(page, 'Assistant')).toHaveAttribute('aria-pressed', 'true', { timeout: 15000 });
    await expect(agentTab(page, 'Planner')).toHaveCount(0);
  });

  test('a held approval waits on you without a model call', async ({ page, request }) => {
    test.setTimeout(240_000);
    // This leaves the judge off: every later test that needs a verdict turns it back on first.
    await api.setSystemSetting(request, getAdminToken(), 'feature_assistant_waiting', false);
    await freshChats(request);
    await resetModelStub(request);
    const item = await newItem(request, 'Close me');

    await page.goto(item.url);
    const panel = await openPanel(page);
    await send(panel, 'close this');
    const approval = panel.getByTestId('assistant-approval');
    await expect(approval).toBeVisible({ timeout: 15000 });

    // The pending approval counts and shows on the Feed, whatever the switch says.
    await page.goto('/user/feed');
    await reloadUntil(page, async () => {
      await expect(waitingCount(page)).toHaveText('1', { timeout: 5000 });
    });
    await expect(waitingEntries(page)).toHaveCount(1, { timeout: 15000 });
    const entry = waitingEntries(page).first();
    await expect(entry).toContainText('Waiting for your approval');
    await expect(entry).toContainText(`${item.displayId} ${item.title}`);

    // Denying it ends the turn: the chat no longer waits.
    await entry.getByRole('link', { name: 'Open chat', exact: true }).click();
    const opened = page.getByTestId('dock');
    await expect(opened.getByTestId('assistant-approval')).toBeVisible({ timeout: 15000 });
    await opened.getByTestId('assistant-approval').getByRole('button', { name: 'Deny', exact: true }).click();
    await expect(opened.getByText('OK, left it.', { exact: true })).toBeVisible({ timeout: 15000 });
    await page.goto('/user/feed');
    await reloadUntil(page, async () => {
      await expect(waitingEntries(page)).toHaveCount(0, { timeout: 5000 });
    });
    // An absence check at the default timeout is safe only here, after the reloadUntil above has
    // settled this page: without it, the count could be absent because the list hasn't loaded yet.
    await expect(waitingCount(page)).toHaveCount(0);

    expect(await modelCalls(request)).toEqual([]);
  });

  test("a Designer chat held at an approval reads \"Waiting for your approval\" on the Agents page and in the workspace's rail", async ({ page, request }) => {
    test.setTimeout(240_000);
    // An approval waits on you whatever the judge says; the judge is left off, as in the test above.
    await api.setSystemSetting(request, getAdminToken(), 'feature_assistant_waiting', false);
    await freshChats(request);
    await resetModelStub(request);
    const item = await newItem(request, 'Hold the Designer');

    await page.goto(item.url);
    const panel = await openPanel(page);
    await startDesigner(page, panel);
    await send(panel, 'close this');
    await expect(panel.getByTestId('assistant-approval')).toBeVisible({ timeout: 15000 });

    // The Agents page names the chat's state as the dock does: an approval, not "Needs you".
    await page.goto(`/d/projects/${item.key}/agents`);
    const row = page.getByTestId('agent-chat-row');
    await reloadUntil(page, async () => {
      await expect(row).toContainText('Waiting for your approval', { timeout: 5000 });
    });
    await expect(row).toHaveCount(1);
    await expect(row).toContainText(item.displayId);
    await expect(row).not.toContainText('Needs you');

    await api.setPreference(request, specAdmin().token, 'dock_view', 'agent');
    await page.goto('/user/agents');
    const railRow = page.getByTestId('agent-workspace-chat-row').filter({ hasText: item.displayId });
    await reloadUntil(page, async () => {
      await expect(railRow).toContainText('Waiting for your approval', { timeout: 5000 });
    });
    expect(await modelCalls(request)).toEqual([]);
  });

  test('a Designer chat shows on the project and global Agents pages and opens from there', async ({ page, request }) => {
    test.setTimeout(240_000);
    // The test before this one switches the judge off.
    await api.setSystemSetting(request, getAdminToken(), 'feature_assistant_waiting', true);
    await freshChats(request);
    await resetModelStub(request);
    const item = await designerAsks(page, request, 'Agent pages');

    await page.goto(`/d/projects/${item.key}/agents`);
    await reloadUntil(page, async () => {
      await expect(page.getByTestId('agent-chat-row')).toContainText('Needs you', { timeout: 5000 });
    });
    const row = page.getByTestId('agent-chat-row');
    await expect(row).toHaveCount(1);
    await expect(row).toContainText(item.displayId);
    await expect(row.getByText('Designer', { exact: true })).toBeVisible();
    await expect(row).toContainText("answer the stub's question");
    await expect(row.getByRole('cell').nth(1)).toHaveText('—');
    await expect(row.getByRole('cell').nth(4)).toHaveText('—');
    // The main link opens the workspace on the item and shows the Designer's chat in the dock; Open item leads to the item.
    const number = item.displayId.split('-')[1];
    const main = row.locator('a:not([data-testid="agent-row-open-item"])');
    const openItem = row.getByTestId('agent-row-open-item');
    await expect(main).toHaveAttribute('href', new RegExp(`/user/agents/d/${item.displayId}$`));
    await expect(openItem).toHaveAccessibleName(`Open ${item.displayId}`);
    await expect(openItem).toHaveAttribute('href', new RegExp(`/d/projects/${item.key}/items/${number}$`));
    await main.click();
    await expect(page).toHaveURL(new RegExp(`/user/agents/d/${item.displayId}$`));
    await expect(agentTab(page, 'Designer')).toHaveAttribute('aria-pressed', 'true', { timeout: 15000 });
    await expect(page.getByTestId('dock-who').getByTestId('dock-who-name')).toHaveText('Designer');
    await page.goBack();
    await expect(row).toHaveCount(1);
    await openItem.click();
    await expect(page).toHaveURL(new RegExp(`/d/projects/${item.key}/items/${number}$`));
    await expect(page.getByRole('heading', { level: 1, name: 'Agent pages' })).toBeVisible({ timeout: 15000 });

    await page.goto('/d/agents');
    await expect(page.getByTestId('agent-chat-row').filter({ hasText: item.displayId })).toHaveCount(1, { timeout: 15000 });
    const globalRow = page.getByTestId('agent-chat-row').filter({ hasText: item.displayId });
    await expect(globalRow.locator('a:not([data-testid="agent-row-open-item"])')).toHaveAttribute('href', new RegExp(`/user/agents/d/${item.displayId}$`));
    await expect(globalRow.getByTestId('agent-row-open-item')).toHaveAttribute('href', new RegExp(`/d/projects/${item.key}/items/${number}$`));

    // A failing loom list leaves the chat rows, with the error above them.
    await page.route('**/projects/*/agent-sessions/active', (r) => r.fulfill({ status: 500, contentType: 'application/json', body: '{"error":"boom"}' }));
    await page.goto(`/d/projects/${item.key}/agents`);
    await expect(page.getByText("Couldn't load the agents.")).toBeVisible({ timeout: 15000 }); // the query retries once
    await expect(page.getByTestId('agent-chat-row')).toHaveCount(1);

    // The same on the global page: the error shows above the chat row, which stays.
    // Only the global list (web/src/api/global.ts), not the user's or a project's lists.
    await page.route((url) => url.pathname === '/api/v1/agent-sessions', (r) => r.fulfill({ status: 500, contentType: 'application/json', body: '{"error":"boom"}' }));
    await page.goto('/d/agents');
    await expect(page.getByText("Couldn't load the agents.")).toBeVisible({ timeout: 15000 });
    await expect(page.getByTestId('agent-chat-row').filter({ hasText: item.displayId })).toHaveCount(1);
  });

  test("an item with another user's agent and a chat of my own shows the agent in the workspace", async ({ page, request }) => {
    test.setTimeout(240_000);
    await api.setSystemSetting(request, getAdminToken(), 'feature_assistant_waiting', true);
    await freshChats(request);
    await resetModelStub(request);
    const item = await designerAsks(page, request, 'Shared item');
    const number = Number(item.displayId.split('-')[1]);

    // Another member of the project owns the item's agent: the spec admin's own agent list has no row for it.
    const email = `e2e-agent-owner-${randomUUID().slice(0, 8)}@test.local`;
    const created = await createLoggedInUser(request, getAdminToken(), email, 'E2E Agent Owner');
    const owner: TestUser = { id: created.id, token: created.token, email, displayName: 'E2E Agent Owner', password: 'TestPass123!' };
    try {
      await api.addMember(request, specAdmin().token, item.key, owner.id, 'admin');
      await addAgentBot(request, owner, { key: item.key });
      const repo = await createWorkspaceRepo(request, owner, { key: item.key });
      try {
        await api.updateWorkItem(request, owner.token, item.key, number, { assignee_id: owner.id });
        await api.linkItemRepository(request, owner.token, item.key, number, repo.id);
        await startAgentAndWait(request, owner, item.key, number);

        // The workspace on that item shows the other user's agent, not the item's header alone, though a chat of mine is on it.
        await page.goto(`/user/agents/d/${item.displayId}`);
        await expect(page.getByText('I read the item and have a question before I start.')).toBeVisible({ timeout: 30000 });
        await expect(page.getByText('No agent has worked on this item yet.')).toHaveCount(0);
        await expect(page.getByRole('button', { name: 'Close session', exact: true })).toBeVisible();
      } finally {
        await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id).catch(() => {});
      }
    } finally {
      await api.deactivateUser(request, getAdminToken(), owner.id).catch(() => {});
    }
  });

  test('the workspace lists a Designer chat in its rail and opens it in the dock', async ({ page, request }) => {
    test.setTimeout(240_000);
    await api.setSystemSetting(request, getAdminToken(), 'feature_assistant_waiting', true);
    await freshChats(request);
    await resetModelStub(request);
    const item = await designerAsks(page, request, 'Workspace chat');
    await api.setPreference(request, specAdmin().token, 'dock_view', 'agent'); // a kept agent view must not hide the chat

    await page.goto('/user/agents');
    const row = page.getByTestId('agent-workspace-chat-row').filter({ hasText: item.displayId });
    await reloadUntil(page, async () => {
      await expect(row).toContainText('Needs you', { timeout: 5000 });
    });
    await expect(row.getByText('Designer', { exact: true })).toBeVisible();
    await row.click();
    await expect(page).toHaveURL(new RegExp(`/user/agents/d/${item.displayId}$`));
    await expect(agentTab(page, 'Designer')).toHaveAttribute('aria-pressed', 'true', { timeout: 15000 });
    await expect(page.getByTestId('dock').getByText('Which do you want, A or B?', { exact: true })).toBeVisible();
    await expect(page.getByRole('heading', { name: 'Workspace chat', exact: true })).toBeVisible();
    const description = page.getByRole('button', { name: 'Description', exact: true });
    await expect(description).toHaveAttribute('aria-expanded', 'true');
    await expect(row).toHaveAttribute('aria-current', 'true');

    // A second chat-only item: collapsing the first's description holds for the first only, and picking the
    // second and then the first again finds each open. The dock is open now, and openPanel's toggle would close
    // a dock that has not drawn yet on the next page, so it starts closed.
    await resetDock(request, specAdmin().token);
    const second = await designerAsks(page, request, 'Workspace second chat');
    await page.goto(`/user/agents/d/${item.displayId}`);
    const secondRow = page.getByTestId('agent-workspace-chat-row').filter({ hasText: second.displayId });
    await reloadUntil(page, async () => {
      await expect(secondRow).toContainText('Needs you', { timeout: 5000 });
    });
    await expect(page.getByRole('heading', { name: 'Workspace chat', exact: true })).toBeVisible();
    await expect(description).toHaveAttribute('aria-expanded', 'true');
    await description.click();
    await expect(description).toHaveAttribute('aria-expanded', 'false');

    await secondRow.click();
    await expect(page).toHaveURL(new RegExp(`/user/agents/d/${second.displayId}$`));
    await expect(page.getByRole('heading', { name: 'Workspace second chat', exact: true })).toBeVisible();
    await expect(description).toHaveAttribute('aria-expanded', 'true');

    await row.click();
    await expect(page).toHaveURL(new RegExp(`/user/agents/d/${item.displayId}$`));
    await expect(page.getByRole('heading', { name: 'Workspace chat', exact: true })).toBeVisible();
    await expect(description).toHaveAttribute('aria-expanded', 'true');
  });

  test('with loom off, the Agents pages show agent chats and ask loom nothing', async ({ page, request }) => {
    test.setTimeout(240_000);
    await api.setSystemSetting(request, getAdminToken(), 'feature_assistant_waiting', true);
    await freshChats(request);
    await resetModelStub(request);
    const item = await designerAsks(page, request, 'Loom off chat');

    await page.route('**/api/v1/settings/public', async (route) => {
      const response = await route.fetch();
      const body = await response.json();
      await route.fulfill({ response, json: { ...body, data: { ...body.data, loom_enabled: false } } });
    });
    const loomCalls: string[] = [];
    page.on('request', (r) => {
      const path = new URL(r.url()).pathname;
      if (LOOM_PATHS.some((p) => p.test(path))) loomCalls.push(r.url());
    });

    await page.goto(`/d/projects/${item.key}`);
    await page.locator(`a[href$="/projects/${item.key}/agents"]`).filter({ visible: true }).first().click();
    await expect(page.getByTestId('agent-chat-row')).toHaveCount(1, { timeout: 15000 });
    await expect(page.getByText("Agents aren't enabled on this Weaver instance.")).toHaveCount(0);

    // Not the sidebar's entry for the workspace, which has the same name while nothing needs an answer.
    await page.getByRole('link', { name: 'Agent workspace', exact: true }).and(page.locator(':not([data-app-sidebar] *)')).click();
    await expect(page.getByTestId('agent-workspace-chat-row').filter({ hasText: item.displayId })).toBeVisible({ timeout: 15000 });
    await expect(page.getByText("Agents aren't enabled on this Weaver instance.")).toHaveCount(0);

    await page.waitForTimeout(2000);
    expect(loomCalls).toEqual([]);
  });
});
