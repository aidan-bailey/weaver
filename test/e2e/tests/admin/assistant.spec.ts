import { randomUUID } from 'crypto';
import type { APIRequestContext, Page, Route } from '@playwright/test';
import { test as base, expect, getAdminToken, type TestUser } from '../../lib/fixtures';
import { createTagTarget, expectTagged, tagChipsOf, tagPickerOf } from '../../lib/agentChat';
import * as api from '../../lib/api';
import { dropFiles, pasteFiles } from '../../lib/files';
import {
  answerAgentQuestion,
  createLoggedInUser,
  driveAgent,
  sendAgentReply,
  setUpAgentItem,
  setUpPullRequestItem,
  startAgentAndWait,
  stubSessions,
} from '../../lib/loom';
import { createAssistantAdmin, resetDock, setAssistantEnabled, stubLive, stubTurns, untilIdle, type StubTurn } from '../../lib/assistant';
import { reloadReadingPreferences } from '../../lib/preferences';
import { clickNode, selectNode, selectedNode, waitReady } from '../../lib/workItemGraph';

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';

// The assistant is admin-only and keeps one conversation per user, so the spec
// runs as an admin of its own (see createAssistantAdmin) and its tests in order.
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

/**
 * Starts the spec's admin on an empty conversation with the dock closed, and
 * returns how many turns the stub has from them so far (a retry or repeat
 * reuses the admin).
 */
async function freshChat(request: APIRequestContext): Promise<number> {
  await setAssistantEnabled(request, getAdminToken(), true);
  const res = await request.delete(`${BASE_URL}/api/v1/assistant/conversation`, {
    headers: { Authorization: `Bearer ${specAdmin().token}` },
  });
  if (!res.ok()) throw new Error(`New chat failed (${res.status()}): ${await res.text()}`);
  await closeItemChats(request);
  await resetDock(request, specAdmin().token);
  return (await adminTurns(request)).length;
}

/** Closes the spec admin's open item chats, so a test starts with General alone in the tab strip. */
async function closeItemChats(request: APIRequestContext): Promise<void> {
  const headers = { Authorization: `Bearer ${specAdmin().token}` };
  const list = await request.get(`${BASE_URL}/api/v1/assistant/conversations`, { headers });
  if (!list.ok()) throw new Error(`List conversations failed (${list.status()}): ${await list.text()}`);
  const tabs: { id: string; kind: string }[] = (await list.json()).data;
  for (const tab of tabs.filter((t) => t.kind === 'item')) {
    const res = await request.post(`${BASE_URL}/api/v1/assistant/conversations/${tab.id}/close`, { headers });
    if (!res.ok()) throw new Error(`Close conversation failed (${res.status()}): ${await res.text()}`);
  }
}

/** The turns the stub received from the spec's admin, after the first `skip`. */
async function adminTurns(request: APIRequestContext, skip = 0): Promise<StubTurn[]> {
  return (await stubTurns(request)).filter((t) => t.key_email === specAdmin().email).slice(skip);
}

/** Deletes the assistant_model and assistant_effort settings, so new chats use the stub runner's defaults. */
async function clearModelSettings(request: APIRequestContext): Promise<void> {
  await api.deleteSystemSetting(request, getAdminToken(), 'assistant_model');
  await api.deleteSystemSetting(request, getAdminToken(), 'assistant_effort');
}

/** Deletes the assistant_auth setting, so chats run on the subscription. */
async function clearAuthSetting(request: APIRequestContext): Promise<void> {
  await api.deleteSystemSetting(request, getAdminToken(), 'assistant_auth');
}

/** Deletes the assistant_context7 setting, so chats start without Context7's lookups. */
async function clearContext7Setting(request: APIRequestContext): Promise<void> {
  await api.deleteSystemSetting(request, getAdminToken(), 'assistant_context7');
}

/** Deletes the assistant_temp_model and assistant_temp_effort settings, so temp chats start on sonnet at high. */
async function clearTempModelSettings(request: APIRequestContext): Promise<void> {
  await api.deleteSystemSetting(request, getAdminToken(), 'assistant_temp_model');
  await api.deleteSystemSetting(request, getAdminToken(), 'assistant_temp_effort');
}

function projectKey(): string {
  return 'A' + randomUUID().replace(/[^a-f0-9]/g, '').slice(0, 4).toUpperCase();
}

type Panel = ReturnType<Page['getByTestId']>;

/** Sends `text` in the panel's active chat and waits for the stub's `nth` plain reply in that transcript, and for the turn to end. */
async function say(panel: Panel, text: string, nth: number): Promise<void> {
  const input = panel.getByTestId('assistant-input');
  await expect(input).toBeEnabled({ timeout: 15000 });
  await input.fill(text);
  await panel.getByTestId('assistant-send').click();
  await expect(panel.getByText('Stub reply.', { exact: true })).toHaveCount(nth, { timeout: 15000 });
  await untilIdle(panel);
}

/** Opens the panel on the page the test is on. */
async function openPanel(page: Page): Promise<Panel> {
  await page.getByTestId('assistant-toggle').click();
  const panel = page.getByTestId('dock');
  await expect(panel).toBeVisible();
  return panel;
}

/** Opens the temp chat from the panel's header and returns its modal. */
async function openTempChat(page: Page, panel: Panel): Promise<Panel> {
  await panel.getByRole('button', { name: 'Temp chat', exact: true }).click();
  const temp = page.getByTestId('assistant-temp-chat');
  await expect(temp).toBeVisible();
  return temp;
}

/** The panel's top line: what it shows (an item's ID and title, or General), and the button that opens its list. */
function topLine(panel: Panel) {
  return panel.getByTestId('dock-top-line');
}

/** Opens the panel's list of chats and agents from its top line, unless it is open, and returns it. */
async function openList(panel: Panel): Promise<Panel> {
  const list = panel.getByTestId('dock-list');
  if (!(await list.isVisible())) await topLine(panel).click();
  await expect(list).toBeVisible();
  return list;
}

/** A row of the list: 'general', or a default-namespace item by its display ID. */
function row(list: Panel, displayId: string) {
  return list.locator(`[data-row-key="${displayId === 'general' ? 'general' : `default/${displayId}`}"]`);
}

/** A row's whole entry: its pick button and the close control beside it. */
function entry(list: Panel, displayId: string) {
  return row(list, displayId).locator('xpath=..');
}

/** Picks a row of the list (opening it first), which switches the panel without navigating. */
async function pick(panel: Panel, displayId: string): Promise<void> {
  await row(await openList(panel), displayId).click();
  await expect(panel.getByTestId('dock-list')).toBeHidden();
}

/** A row's close control, which closes its item's chat. */
function closeChatButton(list: Panel, displayId: string) {
  return list.getByRole('button', { name: `Close the ${displayId} chat`, exact: true });
}

/** The close dialog's confirm button: its X is named Close too, and has no text. */
function closeConfirm(dialog: Panel) {
  return dialog.getByRole('button', { name: 'Close', exact: true }).filter({ hasText: 'Close' });
}

/** The question the loom stub's agent asks on its first turn (test/e2e/stubs/loom). */
const AGENT_QUESTION = 'Which approach should I take?';

/** The switch's two sides, under an item's top line. */
function switchOf(panel: Panel) {
  const group = panel.getByTestId('dock-tabs');
  return {
    assistant: group.getByRole('button', { name: 'Assistant', exact: true }),
    agent: group.getByRole('button', { name: 'Agent', exact: true }),
  };
}

/** The agent view's Needs you region showing the stub agent's question. */
function agentQuestion(panel: Panel) {
  return panel.getByRole('region', { name: 'Needs you', exact: true }).getByText(AGENT_QUESTION);
}

/** The pin at the top of the assistant view: the item's agent's waiting question. */
function pinOf(panel: Panel) {
  return panel.getByTestId('dock-pin');
}

/** A reply box to the agent: the pin's, or the agent view's. */
function replyBox(scope: Panel) {
  return scope.getByRole('textbox', { name: 'Reply', exact: true });
}

/**
 * A project of the spec admin's (deleted after the test) with an item whose agent is theirs and waits
 * on its question.
 */
async function adminAgentItem(request: APIRequestContext) {
  const key = projectKey();
  await api.createProject(request, specAdmin().token, key, `Dock ${key}`);
  itemProjects.push(key);
  const me = { ...specAdmin(), displayName: 'Assistant Admin', password: '' } as TestUser;
  const { repo, item, displayId } = await setUpAgentItem(request, me, { key });
  await startAgentAndWait(request, me, key, item.item_number);
  return { key, repo, displayId, url: `/d/projects/${key}/items/${item.item_number}` };
}

// Projects the item tests made, deleted after each test: the admin directory lists
// projects by name, 20 to a page, and system-projects.spec expects a project named
// "UI Table Project" on the first page, so a name that sorts ahead of it must not pile up.
const itemProjects: string[] = [];

/** Creates a skill through the UI form of the page the test is on (the global and personal skills pages share it). */
async function createSkillInForm(page: Page, name: string, description: string, body: string): Promise<void> {
  await page.getByRole('button', { name: 'New skill', exact: true }).click();
  const dialog = page.getByRole('dialog');
  await expect(dialog.getByRole('heading', { name: 'New skill', exact: true })).toBeVisible();
  await dialog.getByRole('textbox', { name: 'Name', exact: true }).fill(name);
  await dialog.getByRole('textbox', { name: 'Description', exact: true }).fill(description);
  await dialog.getByRole('textbox', { name: 'Instructions', exact: true }).fill(body);
  await dialog.getByRole('button', { name: 'Create', exact: true }).click();
  await expect(dialog).toBeHidden();
  await expect(page.getByRole('listitem').filter({ hasText: name })).toContainText('v1');
}

/** Deletes the skills named `name` in one scope, so a failed test leaves none behind to show in other pickers. */
async function deleteSkillsNamed(request: APIRequestContext, path: string, name: string): Promise<void> {
  const token = specAdmin().token;
  for (const skill of (await api.listAssistantSkills(request, token, path)).filter((s) => s.name === name)) {
    await api.deleteAssistantSkill(request, token, skill.id);
  }
}

/** An item and its project, created for one test. */
async function itemIn(request: APIRequestContext, title: string, project?: string) {
  const key = project ?? projectKey();
  if (!project) {
    await api.createProject(request, specAdmin().token, key, `Assistant ${key}`);
    itemProjects.push(key);
  }
  const item = await api.createWorkItem(request, specAdmin().token, key, { title, type: 'task' });
  return { key, number: item.item_number, displayId: `${key}-${item.item_number}`, url: `/d/projects/${key}/items/${item.item_number}` };
}

/** Opens the item's chat through the API (POST /assistant/conversations/items), as a first message from its page would. */
async function openItemChat(request: APIRequestContext, key: string, number: number): Promise<void> {
  const res = await request.post(`${BASE_URL}/api/v1/assistant/conversations/items`, {
    headers: { Authorization: `Bearer ${specAdmin().token}` },
    data: { namespace: 'default', project_key: key, item_number: number },
  });
  if (!res.ok()) throw new Error(`Open item chat failed (${res.status()}): ${await res.text()}`);
}

/** Polls the item's agent session until `done` holds for it; each read stores loom's state on the row, as the worker's sync would. */
async function waitForAgent(
  request: APIRequestContext,
  key: string,
  number: number,
  done: (s: { session_group: string | null; verdict: string | null }) => boolean,
): Promise<void> {
  const url = `${BASE_URL}/api/v1/default/projects/${key}/items/${number}/agent-session`;
  await expect
    .poll(async () => {
      const res = await request.get(url, { headers: { Authorization: `Bearer ${specAdmin().token}` } });
      return res.ok() && done((await res.json()).data.session);
    }, { timeout: 15000 })
    .toBe(true);
}

/** Leaves an item page for the project's board without reloading, so the panel keeps its tab state. */
async function toBoard(page: Page): Promise<void> {
  await page.getByRole('button', { name: /Back to items/ }).click();
  await page.getByRole('button', { name: 'Board', exact: true }).filter({ visible: true }).first().click();
  await expect(page).toHaveURL(/view=board/);
}

/** Every send's POST, whichever chat it goes to. */
const SENDS = '**/api/v1/assistant/conversations/*/messages';

/**
 * Holds requests to `url` with `method` at the network until released (any other method falls through):
 * `reached` resolves when the first arrives. A released request goes on to the server, or gets `answer`.
 */
async function hold(page: Page, url: string, method: string, answer?: { status: number; body: string }) {
  let reach = () => {};
  const reached = new Promise<void>((resolve) => (reach = resolve));
  let release = () => {};
  const released = new Promise<void>((resolve) => (release = resolve));
  await page.route(url, async (route) => {
    if (route.request().method() !== method) return route.fallback();
    reach();
    await released;
    if (answer) await route.fulfill({ status: answer.status, contentType: 'application/json', body: answer.body });
    else await route.continue();
  });
  return { reached, release };
}

/** The next transcript load (GET /assistant/conversations/<id>); arm it before what sends it. */
function transcriptLoad(page: Page) {
  return page.waitForResponse(
    (r) => r.request().method() === 'GET' && /^\/api\/v1\/assistant\/conversations\/[^/]+$/.test(new URL(r.url()).pathname),
  );
}

/** Sends `n` messages to General through the API, each after the last turn ended; each turn stores three messages. */
async function seedTurns(request: APIRequestContext, n: number): Promise<void> {
  const headers = { Authorization: `Bearer ${specAdmin().token}` };
  for (let i = 1; i <= n; i++) {
    const res = await request.post(`${BASE_URL}/api/v1/assistant/conversation/messages`, { headers, data: { text: `message ${i}` } });
    expect(res.status()).toBe(201);
    await expect
      .poll(async () => (await (await request.get(`${BASE_URL}/api/v1/assistant/conversation`, { headers })).json()).data.turn_in_flight, { timeout: 10000 })
      .toBe(false);
  }
}

test.describe('AI assistant (admin)', () => {
  test.beforeAll(async ({ request }) => {
    const suffix = randomUUID().slice(0, 8);
    admin = await createAssistantAdmin(request, getAdminToken(), `e2e-asst-admin-${suffix}@test.local`, `Assistant Admin ${suffix}`);
    await setAssistantEnabled(request, getAdminToken(), false);
  });

  test.afterEach(async ({ request }) => {
    for (const key of itemProjects.splice(0)) await api.deleteProject(request, specAdmin().token, key);
  });

  test.afterAll(async ({ request }) => {
    await setAssistantEnabled(request, getAdminToken(), false);
    await clearModelSettings(request);
    await clearTempModelSettings(request);
    await clearAuthSetting(request);
  });

  test('the admin turns the assistant on under Features and sees Claude Code signed in', async ({ page, request }) => {
    await setAssistantEnabled(request, getAdminToken(), false);
    await page.goto('/admin/integrations');
    await expect(page.getByTestId('assistant-card')).toHaveCount(0);
    await page.goto('/admin/features');
    const card = page.getByTestId('assistant-card');
    const toggle = card.getByRole('switch', { name: 'Show the assistant panel', exact: true });
    await expect(toggle).toHaveAttribute('aria-checked', 'false', { timeout: 10000 });
    await toggle.click();
    await expect(toggle).toHaveAttribute('aria-checked', 'true');
    await expect(card.getByText('Runner reachable', { exact: true })).toBeVisible({ timeout: 10000 });
    await expect(card.getByText('Claude Code signed in', { exact: true })).toBeVisible();
    await expect(card.getByText('Claude Code stub', { exact: true })).toBeVisible();
    await expect(card.getByTestId('assistant-model')).toHaveText('Model: opus · effort medium');
    await expect(page.getByTestId('assistant-toggle')).toBeVisible({ timeout: 10000 });
  });

  test('the admin sets the effort and model on the Features card and a new chat starts with them', async ({ page, request }) => {
    await clearModelSettings(request);
    const seen = await freshChat(request);
    await page.goto('/admin/features');
    const card = page.getByTestId('assistant-card');
    const line = card.getByTestId('assistant-model');
    await expect(line).toHaveText('Model: opus · effort medium', { timeout: 10000 });
    await expect(card.getByTestId('assistant-effort').locator('option').first()).toHaveText('Default (medium)');

    await card.getByTestId('assistant-effort').selectOption('high');
    await expect(line).toHaveText('Model: opus · effort high');
    await card.getByTestId('assistant-model-input').fill('  sonnet ');
    await card.getByRole('button', { name: 'Save', exact: true }).click();
    await expect(line).toHaveText('Model: sonnet · effort high');
    await expect(card.getByTestId('assistant-model-input')).toHaveValue('sonnet');

    const panel = await openPanel(page);
    await say(panel, 'hello', 1);
    const turns = await adminTurns(request, seen);
    expect(turns).toHaveLength(1);
    expect(turns[0].effort).toBe('high');
    expect(turns[0].model).toBe('sonnet');
    await page.getByTestId('assistant-toggle').click();
    await expect(panel).toBeHidden();

    // Back to the runner's defaults through the card: Default deletes the effort, an empty model deletes the model.
    await card.getByTestId('assistant-effort').selectOption('');
    await expect(line).toHaveText('Model: sonnet · effort medium');
    await card.getByTestId('assistant-model-input').fill('');
    await card.getByRole('button', { name: 'Save', exact: true }).click();
    await expect(line).toHaveText('Model: opus · effort medium');
    await page.reload();
    await expect(line).toHaveText('Model: opus · effort medium', { timeout: 10000 });
    await expect(card.getByTestId('assistant-effort')).toHaveValue('');
    await expect(card.getByTestId('assistant-model-input')).toHaveValue('');
  });

  test('choosing Default after another admin already reset the effort shows no error', async ({ page, request }) => {
    await clearModelSettings(request);
    await setAssistantEnabled(request, getAdminToken(), true);
    await api.setSystemSetting(request, getAdminToken(), 'assistant_effort', 'high');
    await page.goto('/admin/features');
    const card = page.getByTestId('assistant-card');
    const line = card.getByTestId('assistant-model');
    await expect(line).toHaveText('Model: opus · effort high', { timeout: 10000 });
    await clearModelSettings(request); // another admin, in another tab
    await card.getByTestId('assistant-effort').selectOption('');
    await expect(line).toHaveText('Model: opus · effort medium');
    await expect(card.getByTestId('assistant-setting-error')).toHaveCount(0);
  });

  test('the admin switches chats to the API key and back; each switch starts a fresh process on the new credential', async ({ page, request }) => {
    await clearAuthSetting(request);
    const seen = await freshChat(request);
    await page.goto('/admin/features');
    const card = page.getByTestId('assistant-card');
    await expect(card.getByText('API key set', { exact: true })).toBeVisible({ timeout: 10000 });
    const useKey = card.getByRole('switch', { name: 'Use the API key', exact: true });
    await expect(useKey).toHaveAttribute('aria-checked', 'false');
    await useKey.click();
    await expect(useKey).toHaveAttribute('aria-checked', 'true');

    let panel = await openPanel(page);
    await say(panel, 'on the key', 1);
    let turns = await adminTurns(request, seen);
    expect(turns[0]).toMatchObject({ auth: 'api_key', started: true });
    await page.getByTestId('assistant-toggle').click();
    await expect(panel).toBeHidden();

    // Switching back stops the running chat, off the request: wait for the stub to see it go.
    await useKey.click();
    await expect(useKey).toHaveAttribute('aria-checked', 'false');
    await expect.poll(() => stubLive(request), { timeout: 10000 }).not.toContain(turns[0].conversation_id);

    panel = await openPanel(page);
    await say(panel, 'on the subscription', 2);
    turns = await adminTurns(request, seen);
    expect(turns[1]).toMatchObject({ auth: 'subscription', started: true });
  });

  test('the admin switches library docs on and off; each switch starts a fresh process with it', async ({ page, request }) => {
    await clearContext7Setting(request);
    const seen = await freshChat(request);
    await page.goto('/admin/features');
    const card = page.getByTestId('assistant-card');
    await expect(card.getByText('Context7 key set', { exact: true })).toBeVisible({ timeout: 10000 });
    const docs = card.getByRole('switch', { name: 'Look up library docs (Context7)', exact: true });
    await expect(docs).toHaveAttribute('aria-checked', 'false');
    await docs.click();
    await expect(docs).toHaveAttribute('aria-checked', 'true');

    let panel = await openPanel(page);
    await say(panel, 'with docs', 1);
    let turns = await adminTurns(request, seen);
    expect(turns[0]).toMatchObject({ context7: true, started: true });
    await page.getByTestId('assistant-toggle').click();
    await expect(panel).toBeHidden();

    // Switching off stops the running chat, off the request: wait for the stub to see it go.
    await docs.click();
    await expect(docs).toHaveAttribute('aria-checked', 'false');
    await expect.poll(() => stubLive(request), { timeout: 10000 }).not.toContain(turns[0].conversation_id);

    panel = await openPanel(page);
    await say(panel, 'without docs', 2);
    turns = await adminTurns(request, seen);
    expect(turns[1]).toMatchObject({ context7: false, started: true });
  });

  test('the admin changes the live chat limit on the Features card and the next send follows it', async ({ page, request }) => {
    await freshChat(request);
    const headers = { Authorization: `Bearer ${specAdmin().token}` };
    const a = await itemIn(request, 'Limit A');
    const b = await itemIn(request, 'Limit B', a.key);
    await openItemChat(request, a.key, a.number);
    await openItemChat(request, b.key, b.number);
    const tabs: { id: string; item?: { project_key: string; number: number } }[] = (
      await (await request.get(`${BASE_URL}/api/v1/assistant/conversations`, { headers })).json()
    ).data;
    const chatOf = (n: number) => {
      const id = tabs.find((t) => t.item?.project_key === a.key && t.item.number === n)?.id;
      if (!id) throw new Error(`no chat for ${a.key}-${n}`);
      return id;
    };
    const [chatA, chatB] = [chatOf(a.number), chatOf(b.number)];
    const sendTurn = async (chat: string) => {
      const res = await request.post(`${BASE_URL}/api/v1/assistant/conversations/${chat}/messages`, { headers, data: { text: 'hello' } });
      expect(res.status(), await res.text()).toBe(201);
      await expect
        .poll(async () => (await (await request.get(`${BASE_URL}/api/v1/assistant/conversations/${chat}`, { headers })).json()).data.turn_in_flight, { timeout: 10000 })
        .toBe(false);
    };
    try {
      await page.goto('/admin/features');
      const card = page.getByTestId('assistant-card');
      const line = card.getByTestId('assistant-limits');
      await expect(line).toContainText('Live chats per user: 4', { timeout: 10000 });
      const field = card.getByTestId('assistant-max-chats');
      const save = card.getByRole('button', { name: 'Save live chats per user', exact: true });
      await expect(field).toHaveAttribute('placeholder', '4');

      // Out of range: the field says so and Save stays off.
      await field.fill('17');
      await expect(card.getByText('Enter a whole number from 1 to 16.', { exact: true })).toBeVisible();
      await expect(save).toBeDisabled();

      // At 1, B's process takes the only place: A's idle one is stopped, with no restart.
      await field.fill('1');
      await save.click();
      await expect(line).toContainText('Live chats per user: 1');
      await sendTurn(chatA);
      await sendTurn(chatB);
      let live = await stubLive(request);
      expect(live).toContain(chatB);
      expect(live).not.toContain(chatA);

      // Cleared: back to the default of 4, and A's next message starts a process beside B's.
      await field.fill('');
      await save.click();
      await expect(line).toContainText('Live chats per user: 4');
      await sendTurn(chatA);
      live = await stubLive(request);
      expect(live).toEqual(expect.arrayContaining([chatA, chatB]));
      await page.reload();
      await expect(line).toContainText('Live chats per user: 4', { timeout: 10000 });
      await expect(field).toHaveValue('');
    } finally {
      await api.deleteSystemSetting(request, getAdminToken(), 'assistant_max_chats');
    }
  });

  test('chat on a work item: the agent gets the page and acts as the admin after approval', async ({ page, request }) => {
    const token = specAdmin().token;
    const seen = await freshChat(request);
    const key = projectKey();
    await api.createProject(request, token, key, `Assistant ${key}`);
    const item = await api.createWorkItem(request, token, key, { title: 'Close me', type: 'task' });
    
    await page.goto(`/d/projects/${key}/items/${item.item_number}`);
    await page.getByTestId('assistant-toggle').click();
    const panel = page.getByTestId('dock');
    await expect(panel).toBeVisible();
    await expect(panel.getByTestId('assistant-context')).toContainText(`Chat about ${key}-${item.item_number}`);

    await panel.getByTestId('assistant-input').fill('close this');
    await panel.getByTestId('assistant-send').click();

    const approval = panel.getByTestId('assistant-approval');
    await expect(approval).toContainText(`update_items default/${key}-${item.item_number}: status → Done`, { timeout: 15000 });
    // The card lists the call's input, one row per update: the item and what it sets.
    const row = approval.getByTestId('assistant-batch-row');
    await expect(row).toHaveCount(1);
    await expect(row).toContainText(`${key}-${item.item_number}`);
    await expect(row).toContainText('status: Done');
    await approval.getByRole('button', { name: 'Approve', exact: true }).click();
    await expect(panel.getByText('Done, closed it.', { exact: true })).toBeVisible({ timeout: 15000 });
    await expect(panel.getByTestId('assistant-user-message')).toHaveText('close this');

    const turns = await adminTurns(request, seen);
    expect(turns).toHaveLength(1);
    expect(turns[0].text.startsWith('[Weaver page context')).toBe(true);
    expect(turns[0].text).toContain(`${key}-${item.item_number}`);
    expect(turns[0].text.endsWith('close this')).toBe(true);
    // The namespace reaches the assistant inside each reference: its MCP server has no home namespace.
    expect(turns[0].text).toContain(`default/${key}-${item.item_number}`);
    expect(turns[0].key_email).toBe(specAdmin().email);
    expect(turns[0].system_prompt).not.toBe('');
    expect(turns[0].system_prompt).toContain(`This conversation is about work item default/${key}-${item.item_number}`);

    await page.reload();
    const reloaded = page.getByTestId('dock');
    await expect(reloaded).toBeVisible({ timeout: 10000 });
    await expect(reloaded.getByText('Done, closed it.', { exact: true })).toBeVisible({ timeout: 10000 });
    await expect(reloaded.getByTestId('assistant-user-message')).toHaveText('close this');
    await expect(reloaded.getByTestId('assistant-approval-resolved')).toContainText('Approved');
  });

  test('label changes show their card first: save_labels lists each label, a label delete names it', async ({ page, request }) => {
    await freshChat(request);
    const a = await itemIn(request, 'Label set');
    await page.goto(a.url);
    const panel = await openPanel(page);
    const input = panel.getByTestId('assistant-input');

    await input.fill('label set');
    await panel.getByTestId('assistant-send').click();
    const approval = panel.getByTestId('assistant-approval');
    await expect(approval).toContainText('save_labels: 2 labels, color, description, name', { timeout: 15000 });
    // One row per entry: a new label, then an edit, each named by its scope.
    const rows = approval.getByTestId('assistant-batch-row');
    await expect(rows).toHaveCount(2);
    await expect(rows.nth(0)).toContainText('New');
    await expect(rows.nth(0)).toContainText('global · size/XS');
    await expect(rows.nth(0)).toContainText('color: #22c55e');
    await expect(rows.nth(1)).toContainText('Edit');
    await expect(rows.nth(1)).toContainText('global · size/S');
    await expect(rows.nth(1)).toContainText('color: #84cc16');
    await approval.getByRole('button', { name: 'Approve', exact: true }).click();
    await expect(panel.getByText('Saved them.', { exact: true })).toBeVisible({ timeout: 15000 });

    await untilIdle(panel);
    await input.fill('drop label');
    await panel.getByTestId('assistant-send').click();
    await expect(approval).toContainText('delete label: label → size/XL', { timeout: 15000 });
    await expect(rows).toHaveCount(1);
    await expect(rows.nth(0)).toContainText('Delete');
    await expect(rows.nth(0)).toContainText('global · size/XL');
    await approval.getByRole('button', { name: 'Deny', exact: true }).click();
    await expect(panel.getByText('Left it.', { exact: true })).toBeVisible({ timeout: 15000 });
  });

  test('visiting an item shows a draft, named by the item, that goes if nothing is sent', async ({ page, request }) => {
    await freshChat(request);
    const a = await itemIn(request, 'Draft A');
    await page.goto(a.url);
    const panel = await openPanel(page);
    // The top line names the draft's item by its ID and title, read from the page's own item.
    await expect(topLine(panel)).toHaveText(`${a.displayId} Draft A`);
    await expect(panel.getByTestId('assistant-context')).toContainText(`Chat about ${a.displayId}`);
    // A draft with no agent is not a row of the list until its first message.
    const list = await openList(panel);
    await expect(row(list, 'general')).not.toHaveAttribute('aria-current', 'true');
    await expect(row(list, a.displayId)).toHaveCount(0);
    await list.getByRole('textbox', { name: 'Filter chats and agents', exact: true }).press('Escape');
    await expect(list).toBeHidden();

    await toBoard(page);
    await expect(topLine(panel)).toHaveText('General');
    await openList(panel);
    await expect(list.getByTestId('dock-row')).toHaveCount(1);
    await expect(row(list, 'general')).toHaveAttribute('aria-current', 'true');
  });

  test('the dock follows the selection, keeps its view, and creates no chat', async ({ page, request }) => {
    await freshChat(request);
    const one = await itemIn(request, 'Graph one');
    const two = await itemIn(request, 'Graph two', one.key);
    const three = await itemIn(request, 'Graph three', one.key);
    // Lines, so the graph draws all three.
    for (const other of [two, three]) {
      await api.createRelation(request, specAdmin().token, one.key, other.number, { target_display_id: one.displayId, relation_type: 'relates_to' });
    }
    // Item two had a chat, now closed: a selection must not reopen it.
    await openItemChat(request, two.key, two.number);
    await closeItemChats(request);
    const headers = { Authorization: `Bearer ${specAdmin().token}` };
    const itemChats = async () => {
      const res = await request.get(`${BASE_URL}/api/v1/assistant/conversations`, { headers });
      expect(res.ok()).toBe(true);
      return ((await res.json()).data as { id: string; kind: string }[]).filter((c) => c.kind === 'item').map((c) => c.id);
    };
    expect(await itemChats()).toEqual([]);

    const chatRequests: string[] = [];
    page.on('request', (r) => {
      const path = new URL(r.url()).pathname;
      if (path.startsWith('/api/v1/assistant/conversations/items')) chatRequests.push(`${r.method()} ${path}`);
    });
    await page.goto(`/d/projects/${one.key}/graph`);
    await waitReady(page);
    const panel = page.getByTestId('dock');
    await expect(panel).toBeHidden();

    // A closed dock opens on its kept view, the Assistant's, with the item as a draft.
    await selectNode(page, one.displayId);
    await expect(panel).toBeVisible();
    await expect(topLine(panel)).toHaveText(`${one.displayId} Graph one`);
    await expect(switchOf(panel).assistant).toHaveAttribute('aria-pressed', 'true');
    await expect(panel.getByTestId('assistant-context')).toContainText(`Chat about ${one.displayId}`);

    await selectNode(page, two.displayId);
    await expect(topLine(panel)).toHaveText(`${two.displayId} Graph two`);
    // A selection made with the list open closes it, so the item shows. The card's Close clears the
    // selection first, so no card covers the next node and no Escape reaches the list.
    await page.getByTestId('work-item-graph-card').getByRole('button', { name: 'Close', exact: true }).click();
    await expect(page.getByTestId('work-item-graph-card')).toBeHidden();
    await expect(topLine(panel)).toHaveText(`${two.displayId} Graph two`);
    await openList(panel);
    await clickNode(page, three.displayId);
    await expect.poll(() => selectedNode(page)).toBe(three.displayId);
    await expect(panel.getByTestId('dock-list')).toBeHidden();
    await expect(topLine(panel)).toHaveText(`${three.displayId} Graph three`);

    // The view the user chose stays.
    await switchOf(panel).agent.click();
    await expect(switchOf(panel).agent).toHaveAttribute('aria-pressed', 'true');
    await selectNode(page, one.displayId);
    await expect(topLine(panel)).toHaveText(`${one.displayId} Graph one`);
    await expect(switchOf(panel).agent).toHaveAttribute('aria-pressed', 'true');

    // Clearing the selection leaves the dock on its item.
    await page.keyboard.press('Escape');
    await expect.poll(() => selectedNode(page)).toBeNull();
    await expect(topLine(panel)).toHaveText(`${one.displayId} Graph one`);

    await page.waitForTimeout(2000);
    expect(chatRequests).toEqual([]);
    expect(await itemChats()).toEqual([]);
  });

  test('an item chat keeps its own history and context while the user works elsewhere', async ({ page, request }) => {
    const seen = await freshChat(request);
    const a = await itemIn(request, 'Stays bound');
    await page.goto(a.url);
    const panel = await openPanel(page);
    await say(panel, 'first', 1);
    await expect(topLine(panel)).toHaveText(`${a.displayId} Stays bound`);

    await toBoard(page);
    await expect(topLine(panel)).toHaveText(`${a.displayId} Stays bound`);
    await expect(panel.getByTestId('assistant-context')).toContainText(`Chat about ${a.displayId}`);
    await expect(panel.getByTestId('assistant-user-message')).toHaveText('first');
    await say(panel, 'second', 2);

    let turns = await adminTurns(request, seen);
    expect(turns).toHaveLength(2);
    expect(turns[1].text).toContain(`Page: work item default/${a.displayId}`);
    expect(turns[1].text).not.toContain('board');
    expect(turns[1].conversation_id).toBe(turns[0].conversation_id);

    await pick(panel, 'general');
    await expect(panel.getByTestId('assistant-user-message')).toHaveCount(0);
    await expect(panel.getByTestId('assistant-context')).toContainText(`${a.key} board`);
    await say(panel, 'general', 1);
    turns = await adminTurns(request, seen);
    expect(turns).toHaveLength(3);
    expect(turns[2].text).toContain('Page: board');
    expect(turns[2].conversation_id).not.toBe(turns[0].conversation_id);
  });

  test('closing a chat from its row keeps its history for the next visit', async ({ page, request }) => {
    await freshChat(request);
    const a = await itemIn(request, 'Closed then revisited');
    const other = await itemIn(request, 'Elsewhere');
    await page.goto(a.url);
    const panel = await openPanel(page);
    await say(panel, 'first', 1);

    // Closing right after the reply asks nothing: the finished chat is not busy, though the polled chat list may not know yet.
    const list = await openList(panel);
    await closeChatButton(list, a.displayId).click();
    await expect(row(list, a.displayId)).toHaveCount(0);
    await expect(page.getByRole('dialog')).toHaveCount(0);
    // Closing the shown chat falls back to General; a message there refetches the chat list.
    await expect(topLine(panel)).toHaveText('General');
    await pick(panel, 'general');
    await say(panel, 'general', 1);
    await expect(row(await openList(panel), a.displayId)).toHaveCount(0);

    await page.goto(other.url);
    await expect(topLine(panel)).toHaveText(`${other.displayId} Elsewhere`);
    await page.goto(a.url);
    await expect(topLine(panel)).toHaveText(`${a.displayId} Closed then revisited`, { timeout: 15000 });
    await expect(panel.getByTestId('assistant-user-message')).toHaveText('first');
  });

  test('two item chats are separate conversations', async ({ page, request }) => {
    const seen = await freshChat(request);
    const a = await itemIn(request, 'First item');
    const b = await itemIn(request, 'Second item', a.key);
    await page.goto(a.url);
    const panel = await openPanel(page);
    await say(panel, 'about a', 1);
    await page.goto(b.url);
    await expect(topLine(panel)).toHaveText(`${b.displayId} Second item`);
    await say(panel, 'about b', 1);
    const list = await openList(panel);
    await expect(list.getByTestId('dock-row')).toHaveCount(3);
    await expect(row(list, b.displayId)).toHaveAttribute('aria-current', 'true');
    await pick(panel, 'general');
    await say(panel, 'general', 1);

    const turns = await adminTurns(request, seen);
    expect(turns).toHaveLength(3);
    const [turnA, turnB, turnGeneral] = turns;
    expect(turnA.text).toContain(`work item default/${a.displayId}`);
    expect(turnB.text).toContain(`work item default/${b.displayId}`);
    expect(turnA.system_prompt).toContain(`This conversation is about work item default/${a.displayId}`);
    expect(turnB.system_prompt).toContain(`This conversation is about work item default/${b.displayId}`);
    expect(turnA.conversation_id).not.toBe(turnB.conversation_id);
    expect(turnA.conversation_id).not.toBe(specAdmin().id);
    expect(turnB.conversation_id).not.toBe(specAdmin().id);
    expect(turnGeneral.conversation_id).toBe(specAdmin().id);
  });

  test('closing a busy chat asks first', async ({ page, request }) => {
    await freshChat(request);
    const a = await itemIn(request, 'Busy close');
    await page.goto(a.url);
    const panel = await openPanel(page);
    await panel.getByTestId('assistant-input').fill('close this');
    await panel.getByTestId('assistant-send').click();
    await expect(panel.getByTestId('assistant-approval')).toBeVisible({ timeout: 15000 });
    const list = await openList(panel);
    await expect(row(list, a.displayId).getByTestId('dock-row-wait')).toContainText('Waiting for your approval', { timeout: 15000 });

    await closeChatButton(list, a.displayId).click();
    const dialog = page.getByRole('dialog');
    await expect(dialog.getByRole('heading', { name: 'Stop and close?', exact: true })).toBeVisible();
    // One busy chat: the text names the agent working in it.
    await expect(
      dialog.getByText('Assistant is still working in this chat. Closing it stops the reply; the history is kept.', { exact: true }),
    ).toBeVisible();
    await dialog.getByRole('button', { name: 'Stop and close', exact: true }).click();
    await expect(dialog).toHaveCount(0);
    await expect(row(list, a.displayId)).toHaveCount(0);

    await page.goto(a.url);
    await expect(topLine(panel)).toHaveText(`${a.displayId} Busy close`, { timeout: 15000 });
    // Closing stopped the chat, which ended the pending approval: its card shows the outcome, with no buttons.
    await expect(panel.getByTestId('assistant-approval-resolved')).toContainText(`update_items default/${a.displayId}: status → Done· Cancelled`, { timeout: 15000 });
    await expect(panel.getByTestId('assistant-approval')).toHaveCount(0);
    await expect(panel.getByRole('button', { name: 'Approve', exact: true })).toHaveCount(0);
  });

  test('the list names every chat and agent, puts what waits on you first, and a pick never navigates', async ({ page, request }) => {
    await freshChat(request);
    const token = specAdmin().token;
    const key = projectKey();
    await api.createProject(request, token, key, `Assistant ${key}`);
    itemProjects.push(key);
    // The spec's admin owns the project and is assigned the agents' items, so their agents are theirs.
    const me = { ...specAdmin(), displayName: 'Assistant Admin', password: '' } as TestUser;
    const { repo, item: needsItem } = await setUpAgentItem(request, me, { key });
    try {
      const create = async (title: string, withRepo: boolean) => {
        const item = await api.createWorkItem(request, token, key, {
          title, type: 'task', assignee_id: me.id, ...(withRepo ? { repository_ids: [repo.id] } : {}),
        });
        return { number: item.item_number, displayId: `${key}-${item.item_number}`, url: `/d/projects/${key}/items/${item.item_number}` };
      };
      const needs = { number: needsItem.item_number, displayId: `${key}-${needsItem.item_number}` };
      const done = await create('Ship the export', true);
      const longTitle = `Working through ${'a very long title that never fits on one line '.repeat(4)}`.trim();
      const busy = await create(longTitle, true);
      const chatOne = await create('First chat', false);
      const chatTwo = await create('Second chat', false);

      await startAgentAndWait(request, me, key, needs.number);
      await startAgentAndWait(request, me, key, done.number);
      await sendAgentReply(request, token, key, done.number, '[e2e] finish');
      await waitForAgent(request, key, done.number, (s) => s.session_group === 'your_turn' && s.verdict === 'done');
      await startAgentAndWait(request, me, key, busy.number);
      await sendAgentReply(request, token, key, busy.number, '[e2e] busy');
      await waitForAgent(request, key, busy.number, (s) => s.session_group === 'working');
      // Chats in the order they were opened: the done agent's, then the two with no agent.
      await openItemChat(request, key, done.number);
      await openItemChat(request, key, chatOne.number);
      await openItemChat(request, key, chatTwo.number);

      await page.goto(chatOne.url);
      const panel = await openPanel(page);
      await expect(topLine(panel)).toHaveText(`${chatOne.displayId} First chat`);
      const list = await openList(panel);
      const group = (name: string) => list.getByRole('group', { name, exact: true });

      // General first, then Needs your answer, Finished to review, Other agents and Chats, each with its count.
      await expect(list.getByTestId('dock-row').first()).toHaveAttribute('data-row-key', 'general');
      await expect(list.getByRole('group')).toHaveCount(4, { timeout: 15000 });
      for (const [i, name] of ['Needs your answer', 'Finished, to review', 'Other agents', 'Chats'].entries()) {
        await expect(list.getByRole('group').nth(i)).toHaveAccessibleName(name);
      }
      await expect(group('Needs your answer').getByTestId('dock-row')).toHaveText([new RegExp(`^${needs.displayId} Fix login redirect`)]);
      await expect(group('Needs your answer').getByTestId('dock-group-count')).toHaveText('1');
      await expect(group('Finished, to review').getByTestId('dock-row')).toHaveText([new RegExp(`^${done.displayId} Ship the export`)]);
      await expect(group('Finished, to review').getByTestId('dock-group-count')).toHaveText('1');
      await expect(group('Other agents').getByTestId('dock-row')).toHaveText([new RegExp(`^${busy.displayId} Working through`)]);
      await expect(group('Chats').getByTestId('dock-row')).toHaveText([
        new RegExp(`^${chatOne.displayId} First chat`),
        new RegExp(`^${chatTwo.displayId} Second chat`),
      ]);
      await expect(group('Chats').getByTestId('dock-group-count')).toHaveText('2');
      // Every title shows without a hover, and the shown chat is marked.
      await expect(row(list, needs.displayId).getByText('Fix login redirect', { exact: true })).toBeVisible();
      await expect(row(list, chatOne.displayId)).toHaveAttribute('aria-current', 'true');
      // Only a row with a chat can close it: the waiting agent has none yet. A row with a chat and an agent the
      // user may close draws one control for both.
      await expect(entry(list, done.displayId).getByTestId('close-item')).toHaveCount(1);
      await expect(entry(list, done.displayId).getByTestId('close-agent')).toHaveCount(0);
      await expect(closeChatButton(list, done.displayId)).toHaveCount(0);
      await expect(closeChatButton(list, chatOne.displayId)).toHaveCount(1);
      await expect(closeChatButton(list, needs.displayId)).toHaveCount(0);
      // A title too long for the row is cut, and the list never scrolls sideways.
      const nav = list.getByRole('navigation', { name: 'Chats and agents', exact: true });
      expect(await nav.evaluate((el) => el.scrollWidth - el.clientWidth)).toBeLessThanOrEqual(0);

      // Picking an agent with no chat shows its item's draft and leaves the page alone.
      const pageUrl = page.url();
      const lookedUp = page.waitForResponse((r) => r.url().includes('/assistant/conversations/items/open'));
      await pick(panel, needs.displayId);
      await lookedUp;
      await expect(topLine(panel)).toHaveText(`${needs.displayId} Fix login redirect`);
      await expect(panel.getByTestId('assistant-context')).toContainText(`Chat about ${needs.displayId}`);
      await expect(panel.getByTestId('assistant-input')).toBeEnabled();
      expect(page.url()).toBe(pageUrl);
      // A pick's draft stays when the user leaves item pages.
      await toBoard(page);
      await expect(topLine(panel)).toHaveText(`${needs.displayId} Fix login redirect`);

      // Ctrl+/ opens the list on its filter, which matches titles; Enter picks the first match.
      await page.keyboard.press('Control+/');
      const filter = list.getByRole('textbox', { name: 'Filter chats and agents', exact: true });
      await expect(filter).toBeFocused();
      await filter.fill('nothing like it');
      await expect(list.getByText('Nothing matches the filter.', { exact: true })).toBeVisible();
      await filter.fill('ship THE');
      await expect(list.getByTestId('dock-row')).toHaveCount(1);
      await filter.press('Enter');
      await expect(list).toBeHidden();
      await expect(topLine(panel)).toHaveText(`${done.displayId} Ship the export`);
      await say(panel, 'about the export', 1);

      // The arrow keys walk the rows from the filter, Enter picks, and Escape closes the list.
      await page.keyboard.press('Control+/');
      await expect(filter).toBeFocused();
      await filter.press('ArrowDown');
      await expect(row(list, 'general')).toBeFocused();
      await page.keyboard.press('ArrowDown');
      await page.keyboard.press('ArrowDown');
      await page.keyboard.press('ArrowUp');
      await expect(row(list, needs.displayId)).toBeFocused();
      await page.keyboard.press('Enter');
      await expect(list).toBeHidden();
      await expect(topLine(panel)).toHaveText(`${needs.displayId} Fix login redirect`);
      await page.keyboard.press('Control+/');
      await expect(filter).toBeFocused();
      await page.keyboard.press('Escape');
      await expect(list).toBeHidden();
      await expect(topLine(panel)).toBeFocused();

      // ↗ opens the shown item's page.
      await panel.getByRole('link', { name: `Open ${needs.displayId}`, exact: true }).click();
      await expect(page).toHaveURL(new RegExp(`/items/${needs.number}$`));
      // Over an unsaved comment it asks first, and Keep editing stays.
      await page.getByPlaceholder(/^Add a comment/).fill('half-written comment');
      await pick(panel, chatOne.displayId);
      await expect(topLine(panel)).toHaveText(`${chatOne.displayId} First chat`);
      await expect(page).toHaveURL(new RegExp(`/items/${needs.number}$`));
      await panel.getByRole('link', { name: `Open ${chatOne.displayId}`, exact: true }).click();
      const dialog = page.getByRole('dialog');
      await expect(dialog.getByRole('heading', { name: 'Unsaved comment', exact: true })).toBeVisible();
      await dialog.getByRole('button', { name: 'Keep editing', exact: true }).click();
      await expect(dialog).toBeHidden();
      await expect(page).toHaveURL(new RegExp(`/items/${needs.number}$`));

      // Closing an agent's chat keeps its row, without the chat; picking it reopens the chat with its history.
      // The agent's tick is turned off, so the dialog closes the chat alone.
      const reopenedList = await openList(panel);
      await entry(reopenedList, done.displayId).getByTestId('close-item').click();
      const closeItem = page.getByRole('dialog');
      await closeItem.getByRole('checkbox', { name: 'Its agent session', exact: true }).uncheck();
      await closeConfirm(closeItem).click();
      await expect(closeItem).toHaveCount(0);
      await expect(entry(reopenedList, done.displayId).getByTestId('close-item')).toHaveCount(0);
      await expect(row(reopenedList, done.displayId)).toBeVisible();
      await pick(panel, done.displayId);
      await expect(topLine(panel)).toHaveText(`${done.displayId} Ship the export`);
      await expect(panel.getByTestId('assistant-user-message')).toHaveText('about the export', { timeout: 15000 });
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });

  /** An item with an open chat and a started agent that `driveAgent` moves to `to`; the dock's list is open on it. */
  async function itemWithChatAndAgent(page: Page, request: APIRequestContext, to: 'working' | 'finished') {
    await freshChat(request);
    const item = await adminAgentItem(request);
    const number = Number(item.displayId.split('-').pop());
    const me = { ...specAdmin(), displayName: 'Assistant Admin', password: '' } as TestUser;
    await driveAgent(request, me, item.key, number, to);
    await openItemChat(request, item.key, number);
    await page.goto(item.url);
    const list = await openList(await openPanel(page));
    const itemRow = entry(list, item.displayId);
    await expect(row(list, item.displayId)).toBeVisible();
    return { ...item, number, list, itemRow };
  }

  const isChatClose = (r: { method(): string; url(): string }) =>
    r.method() === 'POST' && /\/assistant\/conversations\/[^/]+\/close$/.test(r.url());
  const isAgentClose = (key: string, n: number) => (r: { method(): string; url(): string }) =>
    r.method() === 'POST' && r.url().includes(`/projects/${key}/items/${n}/agent-session/close`);

  test("one dialog closes an item's chat and its finished agent", async ({ page, request }) => {
    test.setTimeout(120000);
    const { key, repo, number, displayId, itemRow } = await itemWithChatAndAgent(page, request, 'finished');
    try {
      // One control on the row, for both: not a chat ✕ beside an agent ✕.
      await expect(itemRow.getByTestId('close-item')).toHaveCount(1);
      await expect(itemRow.getByTestId('close-agent')).toHaveCount(0);
      await expect(itemRow.getByRole('button', { name: `Close the ${displayId} chat`, exact: true })).toHaveCount(0);
      await itemRow.getByTestId('close-item').click();

      const dialog = page.getByRole('dialog');
      await expect(dialog.getByRole('heading', { name: `Close ${displayId}?`, exact: true })).toBeVisible();
      const chatTick = dialog.getByRole('checkbox', { name: 'Its chat', exact: true });
      const agentTick = dialog.getByRole('checkbox', { name: 'Its agent session', exact: true });
      await expect(chatTick).toBeChecked();
      await expect(agentTick).toBeChecked();

      const chatClosed = page.waitForRequest(isChatClose);
      const agentClosed = page.waitForRequest(isAgentClose(key, number));
      await closeConfirm(dialog).click();
      await Promise.all([chatClosed, agentClosed]);
      await expect(dialog).toHaveCount(0, { timeout: 15000 });
      await expect(itemRow.getByTestId('close-item')).toHaveCount(0);
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });

  test('for a working agent only the chats are ticked', async ({ page, request }) => {
    test.setTimeout(120000);
    const { key, repo, number, displayId, itemRow } = await itemWithChatAndAgent(page, request, 'working');
    try {
      await itemRow.getByTestId('close-item').click();
      const dialog = page.getByRole('dialog');
      await expect(dialog.getByRole('heading', { name: `Close ${displayId}?`, exact: true })).toBeVisible();
      await expect(dialog.getByRole('checkbox', { name: 'Its chat', exact: true })).toBeChecked();
      await expect(dialog.getByRole('checkbox', { name: 'Its agent session', exact: true })).not.toBeChecked();
      // The wrap-up option belongs to the agent: it waits for the agent's tick.
      await expect(dialog.getByTestId('skip-wrap-up')).toBeDisabled();

      let agentCloses = 0;
      page.on('request', (r) => {
        if (isAgentClose(key, number)(r)) agentCloses++;
      });
      const chatClosed = page.waitForRequest(isChatClose);
      await closeConfirm(dialog).click();
      await chatClosed;
      await expect(dialog).toHaveCount(0, { timeout: 15000 });
      expect(agentCloses).toBe(0);
      // The agent's own control is what is left on the row.
      await expect(itemRow.getByTestId('close-agent')).toBeVisible();
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });

  test('a refused part stays in the dialog and the other is closed', async ({ page, request }) => {
    test.setTimeout(120000);
    const { key, repo, number, displayId, itemRow } = await itemWithChatAndAgent(page, request, 'finished');
    try {
      const refuse = (route: Route) => route.fulfill({ status: 500, json: { error: 'boom' } });
      await page.route(`**/projects/${key}/items/${number}/agent-session/close`, refuse);
      await itemRow.getByTestId('close-item').click();
      const dialog = page.getByRole('dialog');
      await expect(dialog.getByRole('heading', { name: `Close ${displayId}?`, exact: true })).toBeVisible();

      const chatClosed = page.waitForRequest(isChatClose);
      await closeConfirm(dialog).click();
      await chatClosed;
      // The chat is closed and leaves the dialog; the agent's part stays, ticked, with its error under it.
      await expect(dialog.getByText("Couldn't close the session.", { exact: true })).toBeVisible();
      await expect(dialog.getByRole('checkbox', { name: 'Its chat', exact: true })).toHaveCount(0);
      await expect(dialog.getByRole('checkbox', { name: 'Its agent session', exact: true })).toBeChecked();

      await page.unroute(`**/projects/${key}/items/${number}/agent-session/close`, refuse);
      const agentClosed = page.waitForRequest(isAgentClose(key, number));
      await closeConfirm(dialog).click();
      await agentClosed;
      await expect(dialog).toHaveCount(0, { timeout: 15000 });
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });

  test("closing both parts of the shown item's row leaves the dock off the ended session", async ({ page, request }) => {
    // The worker's close task ticks every 30 s, and the row ends on a tick after the loom session is deleted.
    test.setTimeout(240000);
    const { key, repo, number, displayId, itemRow } = await itemWithChatAndAgent(page, request, 'finished');
    try {
      const panel = page.getByTestId('dock');
      // The dock shows this item's chat, on the assistant view.
      await pick(panel, displayId);
      await switchOf(panel).assistant.click();
      await expect(switchOf(panel).assistant).toHaveAttribute('aria-pressed', 'true');
      await expect(topLine(panel)).toHaveText(new RegExp(`^${displayId}( |$)`));

      const list = await openList(panel);
      await itemRow.getByTestId('close-item').click();
      const dialog = page.getByRole('dialog');
      await expect(dialog.getByRole('checkbox', { name: 'Its chat', exact: true })).toBeChecked();
      await expect(dialog.getByRole('checkbox', { name: 'Its agent session', exact: true })).toBeChecked();
      // Skip the wrap-up so the worker's next ticks end the session.
      await dialog.getByTestId('skip-wrap-up').check();
      const chatClosed = page.waitForRequest(isChatClose);
      const agentClosed = page.waitForRequest(isAgentClose(key, number));
      await closeConfirm(dialog).click();
      await Promise.all([chatClosed, agentClosed]);
      await expect(dialog).toHaveCount(0, { timeout: 15000 });

      // Once the session has ended the dock is not left on it: with nothing else waiting and both halves on, it is
      // on the assistant view. Waiting for that view is what fails when the dock was left on the ended session.
      const url = `/api/v1/default/projects/${key}/items/${number}/agent-session`;
      await expect
        .poll(
          async () =>
            (await (await page.request.get(url, { headers: { Authorization: `Bearer ${specAdmin().token}` } })).json()).data.session
              ?.ended_at ?? null,
          { timeout: 150000, intervals: [2000] },
        )
        .toEqual(expect.any(String));
      await expect(switchOf(panel).assistant).toHaveAttribute('aria-pressed', 'true', { timeout: 60000 });
      await expect(panel.getByText('This agent session has ended.')).toHaveCount(0);
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });

  test('New chat clears the conversation', async ({ page, request }) => {
    const seen = await freshChat(request);
    await page.goto('/admin/integrations');
    await page.getByTestId('assistant-toggle').click();
    const panel = page.getByTestId('dock');
    await panel.getByTestId('assistant-input').fill('hello there');
    await panel.getByTestId('assistant-send').click();
    await expect(panel.getByText('Stub reply.', { exact: true })).toBeVisible({ timeout: 15000 });
    await expect.poll(async () => (await adminTurns(request, seen))[0]?.resume_session_id ?? null).toBe('');

    await panel.getByRole('button', { name: 'New chat', exact: true }).click();
    await expect(panel.getByTestId('assistant-user-message')).toHaveCount(0, { timeout: 10000 });
    await expect(panel.getByText('Stub reply.', { exact: true })).toHaveCount(0);

    await panel.getByTestId('assistant-input').fill('second chat');
    await panel.getByTestId('assistant-send').click();
    await expect(panel.getByText('Stub reply.', { exact: true })).toBeVisible({ timeout: 15000 });
    await expect(panel.getByTestId('assistant-user-message')).toHaveText('second chat');
    const turns = await adminTurns(request, seen);
    expect(turns).toHaveLength(2);
    expect(turns[1].resume_session_id).toBe('');
  });

  test('a long conversation loads its earlier messages', async ({ page, request }) => {
    await freshChat(request);
    // Each stub turn stores three messages (yours, a tool card, the reply): 18 turns pass one page of 50.
    await seedTurns(request, 18);

    await page.goto('/admin/integrations');
    await page.getByTestId('assistant-toggle').click();
    const panel = page.getByTestId('dock');
    await expect(panel.getByTestId('assistant-user-message').last()).toHaveText('message 18', { timeout: 10000 });
    await expect(panel.getByTestId('assistant-user-message').filter({ hasText: /^message 1$/ })).toHaveCount(0);

    await panel.getByRole('button', { name: 'Load earlier messages', exact: true }).click();
    await expect(panel.getByTestId('assistant-user-message').first()).toHaveText('message 1', { timeout: 10000 });
    await expect(panel.getByTestId('assistant-user-message')).toHaveCount(18);
    await expect(panel.getByRole('button', { name: 'Load earlier messages', exact: true })).toHaveCount(0);
  });

  test('the docked panel fits the screen and never scrolls sideways', async ({ page, request }) => {
    await freshChat(request);
    const key = projectKey();
    await api.createProject(request, specAdmin().token, key, `Layout ${key}`);
    // Tall enough for the sidebar with namespaces on, which system-projects.spec turns on while this runs.
    await page.setViewportSize({ width: 1280, height: 1000 });
    await page.goto(`/d/projects/${key}/items`);
    await expect(page.getByText('Powered by', { exact: false })).toBeVisible();
    const extraHeight = () => page.evaluate(() => document.documentElement.scrollHeight - window.innerHeight);
    const closedExtra = await extraHeight();
    await page.getByTestId('assistant-toggle').click();
    const panel = page.getByTestId('dock');
    await expect(panel).toBeVisible();

    // A short page with the panel open is no taller than the screen: the footer and the input are in view.
    const footer = page.getByText('Powered by', { exact: false });
    await expect(footer).toBeInViewport({ ratio: 1 });
    await expect(panel.getByTestId('assistant-input')).toBeInViewport({ ratio: 1 });
    // The panel adds no height of its own to the page.
    expect(await extraHeight()).toBeLessThanOrEqual(Math.max(closedExtra, 0));

    await panel.getByTestId('assistant-input').fill('show me a table');
    await panel.getByTestId('assistant-send').click();
    await expect(panel.getByText('Wide reply.', { exact: true })).toBeVisible({ timeout: 15000 });
    const overflow = await panel.getByTestId('assistant-messages').evaluate((el) => el.scrollWidth - el.clientWidth);
    expect(overflow).toBeLessThanOrEqual(0);
    expect(await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth)).toBeLessThanOrEqual(0);
  });

  test('the admin drags the panel wider, keeps the width after a reload, and resets it with a double-click', async ({ page, request }) => {
    await freshChat(request);
    await page.setViewportSize({ width: 1280, height: 720 });
    await page.goto('/admin/integrations');
    await page.getByTestId('assistant-toggle').click();
    const panel = page.getByTestId('dock');
    const handle = page.getByRole('separator', { name: 'Resize the assistant and agents panel', exact: true });
    const panelWidth = async () => (await panel.boundingBox())!.width;
    await expect(handle).toBeVisible();
    expect(await panelWidth()).toBeCloseTo(420, 0);

    // Dragging the left edge 200px to the left widens the panel by 200px.
    const box = (await handle.boundingBox())!;
    const y = box.y + box.height / 2;
    await page.mouse.move(box.x + box.width / 2, y);
    await page.mouse.down();
    await page.mouse.move(box.x + box.width / 2 - 100, y, { steps: 5 });
    await page.mouse.move(box.x + box.width / 2 - 200, y, { steps: 5 });
    await page.mouse.up();
    expect(await panelWidth()).toBeCloseTo(620, 0);
    // Dragging far past the limit stops at 60% of the window.
    const wide = (await handle.boundingBox())!;
    await page.mouse.move(wide.x + wide.width / 2, y);
    await page.mouse.down();
    await page.mouse.move(10, y, { steps: 5 });
    await page.mouse.up();
    expect(await panelWidth()).toBeCloseTo(768, 0);
    // The page beside it never scrolls sideways.
    expect(await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth)).toBeLessThanOrEqual(0);

    // The width is the admin's preference, so it survives a reload.
    await expect.poll(async () => api.getPreference(request, specAdmin().token, 'dock_width')).toBe(768);
    await page.reload();
    await expect(panel).toBeVisible();
    await expect.poll(panelWidth).toBeCloseTo(768, 0);

    // The arrow keys resize it too, and a double-click puts it back.
    await handle.focus();
    await page.keyboard.press('ArrowRight');
    await expect.poll(panelWidth).toBeCloseTo(752, 0);
    await handle.dblclick();
    await expect.poll(panelWidth).toBeCloseTo(420, 0);
    await expect.poll(async () => api.getPreference(request, specAdmin().token, 'dock_width')).toBe(420);
  });

  test('the dock keeps its view and open state across a reload', async ({ page, request }) => {
    await freshChat(request);
    const token = specAdmin().token;
    const dock = page.getByTestId('dock');
    const assistantToggle = page.getByTestId('assistant-toggle');
    const agentToggle = page.getByTestId('agent-dock-toggle');
    // A click saves its preference in the background; wait for it, so a reload cannot outrun it.
    const saved = (key: string, value: unknown) =>
      expect.poll(() => api.getPreference(request, token, key), { timeout: 10000 }).toBe(value);

    await page.goto('/user/inbox');
    await assistantToggle.click();
    await expect(dock).toBeVisible();
    await expect(dock.getByTestId('assistant-view')).toBeVisible();
    await expect(assistantToggle).toHaveAttribute('aria-pressed', 'true');
    await expect(agentToggle).toHaveAttribute('aria-pressed', 'false');

    // The agent button switches the open dock to its agent view; it never opens a second dock.
    await agentToggle.click();
    await expect(dock.getByTestId('agent-view')).toBeVisible();
    await expect(dock.getByTestId('assistant-view')).toBeHidden();
    // With both halves the one dock is named for both.
    await expect(page.getByRole('complementary', { name: 'Assistant and agents', exact: true })).toBeVisible();
    await expect(agentToggle).toHaveAttribute('aria-pressed', 'true');
    await expect(assistantToggle).toHaveAttribute('aria-pressed', 'false');
    await saved('dock_open', true);
    await saved('dock_view', 'agent');

    // A reload comes back open, on the agent view.
    await reloadReadingPreferences(page);
    await expect(dock.getByTestId('agent-view')).toBeVisible({ timeout: 15000 });
    await expect(agentToggle).toHaveAttribute('aria-pressed', 'true');

    // The agent button again closes it, and closed it stays.
    await agentToggle.click();
    await expect(dock).toBeHidden();
    await saved('dock_open', false);
    const prefs = await reloadReadingPreferences(page);
    expect(prefs.find((p) => p.key === 'dock_open')?.value).toBe(false);
    await expect(assistantToggle).toBeVisible();
    await expect(dock).toBeHidden();
    await expect(agentToggle).toHaveAttribute('aria-pressed', 'false');
  });

  test("the switch shows an item's agent beside its chat; the view is kept across items, and a Chats row or General shows the assistant without changing it", async ({ page, request }) => {
    await freshChat(request);
    const token = specAdmin().token;
    const { key, repo, displayId: agentId, url } = await adminAgentItem(request);
    try {
      const chat = await api.createWorkItem(request, token, key, { title: 'Chat only', type: 'task' });
      const chatId = `${key}-${chat.item_number}`;
      await openItemChat(request, key, chat.item_number);
      const keptView = (view: string) => expect.poll(() => api.getPreference(request, token, 'dock_view'), { timeout: 10000 }).toBe(view);

      await page.goto(url);
      const panel = await openPanel(page);
      const sides = switchOf(panel);
      await expect(sides.assistant).toHaveAttribute('aria-pressed', 'true');
      await expect(panel.getByTestId('assistant-input')).toBeVisible();

      // Agent shows the item's agent, waiting on its question, in place of the chat.
      await sides.agent.click();
      await expect(sides.agent).toHaveAttribute('aria-pressed', 'true');
      await expect(agentQuestion(panel)).toBeVisible({ timeout: 15000 });
      await expect(panel.getByTestId('assistant-view')).toBeHidden();
      await keptView('agent');

      // A Chats row shows its chat on the assistant side, and General shows no switch, since it is no item.
      await pick(panel, chatId);
      await expect(topLine(panel)).toHaveText(`${chatId} Chat only`);
      await expect(sides.assistant).toHaveAttribute('aria-pressed', 'true');
      await expect(panel.getByTestId('assistant-input')).toBeVisible();
      await pick(panel, 'general');
      await expect(topLine(panel)).toHaveText('General');
      await expect(panel.getByTestId('dock-tabs')).toHaveCount(0);
      // Neither changed the kept view.
      await keptView('agent');

      // The Waiting row is an agent's, so it shows in the kept view, and a reload keeps it.
      await pick(panel, agentId);
      await expect(sides.agent).toHaveAttribute('aria-pressed', 'true');
      await expect(agentQuestion(panel)).toBeVisible({ timeout: 15000 });
      await reloadReadingPreferences(page);
      await expect(sides.agent).toHaveAttribute('aria-pressed', 'true', { timeout: 15000 });
      await expect(agentQuestion(panel)).toBeVisible({ timeout: 15000 });
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });

  test("another item's chat in the dock says so and returns in one click, on the view the dock was on, sending nothing", async ({ page, request }) => {
    await freshChat(request);
    const token = specAdmin().token;
    const { key, repo, displayId: idA, url } = await adminAgentItem(request);
    try {
      const chat = await itemIn(request, 'Chat only', key);
      await openItemChat(request, key, Number(url.split('/').pop()));
      await openItemChat(request, key, chat.number);
      const keptView = (view: string) => expect.poll(() => api.getPreference(request, token, 'dock_view'), { timeout: 10000 }).toBe(view);

      await page.goto(url);
      const panel = await openPanel(page);
      const sides = switchOf(panel);
      await sides.agent.click();
      await keptView('agent');
      await expect(topLine(panel)).toHaveText(new RegExp(`^${idA}( |$)`));
      await expect(panel.getByTestId('dock-mismatch')).toHaveCount(0);

      // A Chats row shows its chat on the assistant side, whatever the kept view; the page stays on the agent item.
      await pick(panel, chat.displayId);
      const line = panel.getByTestId('dock-mismatch');
      await expect(line).toContainText(`Showing ${chat.displayId}. This page is ${idA}.`);
      await expect(sides.assistant).toHaveAttribute('aria-pressed', 'true');

      // One click returns to the page's item on the view the dock was on (the chat side), and asks the server for nothing:
      // the item's chat is open already.
      const chatRequests: string[] = [];
      page.on('request', (r) => {
        const path = new URL(r.url()).pathname;
        if (r.method() === 'POST' && path.startsWith('/api/v1/assistant/')) chatRequests.push(`${r.method()} ${path}`);
      });
      await line.getByTestId('dock-mismatch-back').click();
      await expect(topLine(panel)).toHaveText(new RegExp(`^${idA}( |$)`));
      await expect(line).toHaveCount(0);
      await expect(sides.assistant).toHaveAttribute('aria-pressed', 'true');
      await expect(panel.getByTestId('assistant-input')).toBeVisible();
      await page.waitForTimeout(1000);
      expect(chatRequests).toEqual([]);
      // The kept view is the user's, and the return left it alone.
      await keptView('agent');

      // General is no item: no line, whatever the page.
      await pick(panel, 'general');
      await expect(topLine(panel)).toHaveText('General');
      await expect(panel.getByTestId('dock-mismatch')).toHaveCount(0);
      await expect(panel.getByTestId('dock-elsewhere')).toHaveCount(0);
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });

  test("on the Agents workspace the selected item is the page's: another chat in the dock says so and returns", async ({ page, request }) => {
    await freshChat(request);
    const { key, repo, displayId: idA, url } = await adminAgentItem(request);
    try {
      const chat = await itemIn(request, 'Chat only', key);
      await openItemChat(request, key, Number(url.split('/').pop()));
      await openItemChat(request, key, chat.number);

      await page.goto(`/user/agents/d/${idA}`);
      const panel = await openPanel(page);
      await expect(topLine(panel)).toHaveText(new RegExp(`^${idA}( |$)`), { timeout: 15000 });
      await expect(panel.getByTestId('dock-mismatch')).toHaveCount(0);
      await expect(panel.getByTestId('dock-elsewhere')).toHaveCount(0);

      // Another item's chat picked from the list: the selection is the page's item, so the dock says it shows another.
      await pick(panel, chat.displayId);
      const line = panel.getByTestId('dock-mismatch');
      await expect(line).toContainText(`Showing ${chat.displayId}. This page is ${idA}.`);
      await expect(panel.getByTestId('dock-elsewhere')).toHaveCount(0);

      // The way back shows the selected item's chat, as a visit to the workspace URL does.
      await line.getByTestId('dock-mismatch-back').click();
      await expect(topLine(panel)).toHaveText(new RegExp(`^${idA}( |$)`));
      await expect(line).toHaveCount(0);
      await expect(panel.getByTestId('assistant-input')).toBeVisible();
      await expect(page).toHaveURL(new RegExp(`/user/agents/d/${idA}$`));
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });

  test("an item's pull request page is the item's page: the dock keeps the item while it loads, unmarked, and asks for its chat once", async ({ page, request }) => {
    // Agent set-up and the mirror's first sync outrun Playwright's 30 s default.
    test.setTimeout(150_000);
    // Wide enough that the item page's pull request link keeps its width beside the open dock.
    await page.setViewportSize({ width: 1440, height: 900 });
    await freshChat(request);
    const key = projectKey();
    await api.createProject(request, specAdmin().token, key, `Dock ${key}`);
    itemProjects.push(key);
    const me = { ...specAdmin(), displayName: 'Assistant Admin', password: '' } as TestUser;
    const { repo, item, displayId } = await setUpPullRequestItem(request, me, { key });
    try {
      await startAgentAndWait(request, me, key, item.item_number);
      const title = 'Pull request of the item';
      const headers = { Authorization: `Bearer ${specAdmin().token}` };
      const sessions = await request.get(`${BASE_URL}/api/v1/default/projects/${key}/items/${item.item_number}/pull-requests/sessions`, { headers });
      if (!sessions.ok()) throw new Error(`List sessions failed (${sessions.status()}): ${await sessions.text()}`);
      const opened = await request.post(`${BASE_URL}/api/v1/default/projects/${key}/pull-requests`, {
        headers,
        data: { session_id: (await sessions.json()).data[0].id, title, description: 'Opened by the spec.' },
      });
      if (opened.status() !== 201) throw new Error(`Open pull request failed (${opened.status()}): ${await opened.text()}`);
      const number: number = (await opened.json()).data.number;
      const namesItem = new RegExp(`^${displayId}(?! · PR)( |$)`);
      const namesPull = new RegExp(`^${displayId} · PR #${number}( |$)`);

      // Every lookup of an item's chat, from the first visit on.
      const lookups: string[] = [];
      page.on('request', (r) => {
        if (r.method() === 'POST' && new URL(r.url()).pathname === '/api/v1/assistant/conversations/items/open') lookups.push(r.url());
      });
      // The pull request's detail answers late, so the page knows its item well after the path changed.
      await page.route(new RegExp(`/api/v1/.*/pull-requests/${repo.id}/${number}$`), async (route) => {
        await new Promise((resolve) => setTimeout(resolve, 3000));
        await route.fallback();
      });

      // The item's page, on the assistant view, with no chat for the item: the visit asks once and shows a draft.
      await page.goto(`/d/projects/${key}/items/${item.item_number}?tab=pull-requests`);
      const panel = await openPanel(page);
      const sides = switchOf(panel);
      await expect(topLine(panel)).toHaveText(namesItem, { timeout: 15000 });
      await expect(sides.assistant).toHaveAttribute('aria-pressed', 'true');
      await expect.poll(() => lookups.length, { timeout: 10000 }).toBe(1);

      // Records every disagreement mark or line ever put on the page, however briefly.
      await page.evaluate(() => {
        const seen: string[] = [];
        (window as unknown as { __seenMarks: string[] }).__seenMarks = seen;
        const note = (el: Element) => {
          for (const hit of [el, ...Array.from(el.querySelectorAll('[data-testid]'))]) {
            const id = hit.getAttribute('data-testid');
            if (id === 'dock-elsewhere' || id === 'dock-mismatch') seen.push(id);
          }
        };
        new MutationObserver((records) => {
          for (const r of records) r.addedNodes.forEach((n) => n instanceof Element && note(n));
        }).observe(document.body, { childList: true, subtree: true });
      });
      const seenMarks = () => page.evaluate(() => (window as unknown as { __seenMarks: string[] }).__seenMarks.splice(0));

      // To the pull request's page from the item's: while it loads the dock keeps the item, then names its pull request.
      const itemLink = page.getByRole('link', { name: title, exact: true });
      await itemLink.click();
      await expect(page).toHaveURL(new RegExp(`/pull-requests/${repo.id}/${number}$`));
      // The router has rendered the new page (the URL changes first), and the pull request has not answered yet.
      await expect(itemLink).toHaveCount(0);
      await expect(page.getByRole('heading', { name: title })).toHaveCount(0);
      await expect(topLine(panel)).toHaveText(namesItem);
      await expect(page.getByRole('heading', { name: title })).toBeVisible({ timeout: 15000 });
      await expect(topLine(panel)).toHaveText(namesPull);
      await expect(sides.assistant).toHaveAttribute('aria-pressed', 'true');
      await page.waitForTimeout(1000);
      expect(await seenMarks()).toEqual([]);
      expect(lookups).toHaveLength(1);

      // The same on the agent view, with the pull request's detail already loaded once: back to the item's page and
      // in again never marks the page as not the dock's.
      await sides.agent.click();
      await expect(panel.getByTestId('agent-view')).toBeVisible();
      await page.goBack();
      await expect(page).toHaveURL(new RegExp(`/items/${item.item_number}$`));
      await expect(topLine(panel)).toHaveText(namesItem);
      // The page drops ?tab from its URL, so the way back opens on Comments.
      await page.getByRole('button', { name: 'Pull requests', exact: true }).click();
      await page.getByRole('link', { name: title, exact: true }).click();
      await expect(page.getByRole('heading', { name: title })).toBeVisible({ timeout: 15000 });
      await expect(topLine(panel)).toHaveText(namesPull);
      await expect(panel.getByTestId('agent-view')).toBeVisible();
      await page.waitForTimeout(1000);
      expect(await seenMarks()).toEqual([]);
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });

  test('switching to the agent and back keeps the chat where the user was reading, earlier messages included', async ({ page, request }) => {
    test.setTimeout(180000);
    await freshChat(request);
    const headers = { Authorization: `Bearer ${specAdmin().token}` };
    const { key, repo, url } = await adminAgentItem(request);
    try {
      const number = Number(url.split('/').pop());
      await openItemChat(request, key, number);
      const tabs: { id: string; item?: { project_key: string; number: number } }[] = (
        await (await request.get(`${BASE_URL}/api/v1/assistant/conversations`, { headers })).json()
      ).data;
      const chatId = tabs.find((t) => t.item?.project_key === key && t.item.number === number)?.id;
      if (!chatId) throw new Error(`no chat for ${key}-${number}`);
      const sendTurn = async (text: string) => {
        const res = await request.post(`${BASE_URL}/api/v1/assistant/conversations/${chatId}/messages`, { headers, data: { text } });
        expect(res.status()).toBe(201);
        await expect
          .poll(async () => (await (await request.get(`${BASE_URL}/api/v1/assistant/conversations/${chatId}`, { headers })).json()).data.turn_in_flight, { timeout: 10000 })
          .toBe(false);
      };
      // Each stub turn stores three messages (yours, a tool card, the reply): 18 turns pass one page of 50.
      for (let i = 1; i <= 18; i++) await sendTurn(`message ${i}`);

      await page.goto(url);
      const panel = await openPanel(page);
      const sides = switchOf(panel);
      await expect(sides.assistant).toHaveAttribute('aria-pressed', 'true');
      const messages = panel.getByTestId('assistant-user-message');
      await expect(messages.last()).toHaveText('message 18', { timeout: 10000 });
      await panel.getByRole('button', { name: 'Load earlier messages', exact: true }).click();
      await expect(messages).toHaveCount(18, { timeout: 10000 });

      // Scroll up to read message 3 at the top of the transcript, and wait for the scroll to land.
      const scroller = panel.getByTestId('assistant-messages');
      const third = messages.filter({ hasText: /^message 3$/ });
      const offset = () => third.evaluate((m) => Math.round(m.getBoundingClientRect().top - m.closest('[data-testid="assistant-messages"]')!.getBoundingClientRect().top));
      await scroller.evaluate(
        (el) =>
          new Promise<void>((resolve) => {
            const m = [...el.querySelectorAll('[data-testid="assistant-user-message"]')].find((n) => n.textContent === 'message 3')!;
            el.addEventListener('scroll', () => resolve(), { once: true });
            el.scrollTop += m.getBoundingClientRect().top - el.getBoundingClientRect().top;
          }),
      );
      const before = await offset();

      await sides.agent.click();
      await expect(agentQuestion(panel)).toBeVisible({ timeout: 15000 });
      // A turn while the chat is hidden, so its reload on the way back shows: message 19 marks it done.
      await sendTurn('message 19');
      await sides.assistant.click();
      await expect(messages.last()).toHaveText('message 19', { timeout: 15000 });

      // The earlier messages are still there, and message 3 is where the user left it.
      await expect(messages).toHaveCount(19);
      expect(await offset()).toBe(before);
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });

  test("the agent's waiting question is pinned above the item's chat: answered there, folded across a reload, one draft with the agent view", async ({ page, request }) => {
    test.setTimeout(180000);
    await freshChat(request);
    const token = specAdmin().token;
    const { key, repo, displayId: agentId, url } = await adminAgentItem(request);
    const agentNumber = Number(agentId.split('-').pop());
    // The session Weaver started for the item is titled "[<display ID>] <item title>".
    const stubSession = async () => (await stubSessions(request)).find((s) => s.title.startsWith(`[${agentId}]`));
    try {
      const other = await api.createWorkItem(request, token, key, { title: 'Another chat', type: 'task' });
      const otherId = `${key}-${other.item_number}`;
      await openItemChat(request, key, other.item_number);

      await page.goto(url);
      const panel = await openPanel(page);
      const sides = switchOf(panel);
      const pin = pinOf(panel);
      const agentView = panel.getByTestId('agent-view');
      await expect(sides.assistant).toHaveAttribute('aria-pressed', 'true');

      // The agent's question is pinned at the top of the assistant view, with the chat still usable under it.
      await expect(pin.getByText(AGENT_QUESTION)).toBeVisible({ timeout: 15000 });
      await expect(pin).toContainText('Needs you');
      await expect(panel.getByTestId('assistant-input')).toBeVisible();

      // Answering the ask from the pin reaches the agent, and the pin goes once the agent stops waiting on you.
      await pin.getByText('Small fix').click();
      await pin.getByRole('button', { name: 'Answer', exact: true }).click();
      await expect(pin).toHaveCount(0, { timeout: 20000 });
      expect((await stubSession())?.answers.length).toBe(1);
      await expect(panel.getByTestId('assistant-input')).toBeVisible();

      // A finished agent waits for review: the pin comes back with the reason, Approve and a reply box.
      await sendAgentReply(request, token, key, agentNumber, '[e2e] finish');
      await expect(pin.getByText('Finished: PR is up')).toBeVisible({ timeout: 30000 });
      await expect(pin).toContainText('Done');

      // Approve sends "Approve"; the stub stays done, so the pin stays.
      await pin.getByRole('button', { name: 'Approve', exact: true }).click();
      await expect.poll(async () => (await stubSession())?.replies.includes('Approve') ?? false, { timeout: 15000 }).toBe(true);
      await expect(pin).toBeVisible();

      // The point of the pin: ask the assistant while the question stays on screen.
      await say(panel, 'what did the agent change?', 1);
      await expect(pin.getByRole('button', { name: 'Approve', exact: true })).toBeVisible();

      // One draft: half a reply typed in the pin is in the agent view's box, and what is added there is back in the pin.
      await replyBox(pin).fill('half a reply');
      await sides.agent.click();
      await expect(replyBox(agentView)).toHaveValue('half a reply', { timeout: 15000 });
      await replyBox(agentView).fill('half a reply and more');
      await sides.assistant.click();
      await expect(replyBox(pin)).toHaveValue('half a reply and more');
      // Another item has no agent, so no pin; coming back finds the draft.
      await pick(panel, otherId);
      await expect(topLine(panel)).toHaveText(`${otherId} Another chat`);
      await expect(pin).toHaveCount(0);
      await pick(panel, agentId);
      await expect(replyBox(pin)).toHaveValue('half a reply and more', { timeout: 15000 });

      // Sending from the pin clears the draft for the agent view as well.
      await pin.getByRole('button', { name: 'Send', exact: true }).click();
      await expect.poll(async () => (await stubSession())?.replies.includes('half a reply and more') ?? false, { timeout: 15000 }).toBe(true);
      await expect(replyBox(pin)).toHaveValue('');
      await sides.agent.click();
      await expect(replyBox(agentView)).toHaveValue('', { timeout: 15000 });

      // The fold: one line naming the state and the question, kept after a reload.
      await sides.assistant.click();
      const foldSaved = page.waitForResponse(
        (r) => r.url().endsWith('/user/preferences/dock_pin_folded') && r.request().method() === 'PUT',
      );
      await pin.getByRole('button', { name: 'Fold', exact: true }).click();
      await foldSaved;
      // The switch back to Assistant saved dock_view too, and the reload must read it.
      await expect.poll(() => api.getPreference(request, token, 'dock_view'), { timeout: 10000 }).toBe('assistant');
      await expect(pin).toContainText('Agent finished:');
      await expect(replyBox(pin)).toHaveCount(0);
      await reloadReadingPreferences(page);
      await expect(pin.getByRole('button', { name: 'Show', exact: true })).toBeVisible({ timeout: 15000 });
      await expect(pin).toContainText('Agent finished:');
      await expect(replyBox(pin)).toHaveCount(0);
      await pin.getByRole('button', { name: 'Show', exact: true }).click();
      await expect(replyBox(pin)).toBeVisible();
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });

  test('a finished agent is closed from the pin', async ({ page, request }) => {
    test.setTimeout(120000);
    await freshChat(request);
    const { key, repo, displayId, url } = await adminAgentItem(request);
    const agentNumber = Number(displayId.split('-').pop());
    try {
      // The agent finishes, its question answered: the pin shows it for review, with Close session beside Approve.
      await answerAgentQuestion(request, specAdmin().token, key, agentNumber);
      await sendAgentReply(request, specAdmin().token, key, agentNumber, '[e2e] finish');
      await page.goto(url);
      const panel = await openPanel(page);
      const pin = pinOf(panel);
      await expect(switchOf(panel).assistant).toHaveAttribute('aria-pressed', 'true');
      await expect(pin.getByText('Finished: PR is up')).toBeVisible({ timeout: 30000 });
      await expect(pin.getByRole('button', { name: 'Approve', exact: true })).toBeVisible();
      const close = pin.getByRole('button', { name: 'Close session', exact: true });
      await expect(close).toBeVisible();

      const closed = page.waitForRequest(
        (r) => r.method() === 'POST' && r.url().includes(`/projects/${key}/items/${agentNumber}/agent-session/close`),
      );
      await close.click();
      const dialog = page.getByRole('dialog');
      await expect(dialog.getByRole('heading', { name: 'Close this agent session?', exact: true })).toBeVisible();
      await dialog.getByRole('button', { name: 'Close session', exact: true }).click();
      await closed;

      // A closing agent waits on no one: the pin goes, and the chat is still there.
      await expect(pin).toHaveCount(0, { timeout: 20000 });
      await expect(page.getByRole('dialog')).toHaveCount(0, { timeout: 15000 });
      await expect(panel.getByTestId('assistant-input')).toBeVisible();
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });

  test("the pin's reply box offers the send modes, clear of the pin's scroll box", async ({ page, request }) => {
    test.setTimeout(120000);
    await freshChat(request);
    const { key, repo, displayId, url } = await adminAgentItem(request);
    const agentNumber = Number(displayId.split('-').pop());
    const stubSession = async () => (await stubSessions(request)).find((s) => s.title.startsWith(`[${displayId}]`));
    try {
      // A finished agent waits for review, so the pin holds its reply box.
      await answerAgentQuestion(request, specAdmin().token, key, agentNumber);
      await sendAgentReply(request, specAdmin().token, key, agentNumber, '[e2e] finish');
      await page.goto(url);
      const panel = await openPanel(page);
      const pin = pinOf(panel);
      await expect(replyBox(pin)).toBeVisible({ timeout: 30000 });
      await replyBox(pin).fill('from the pin');

      // The pin scrolls its own content, which must not clip the menu.
      await pin.getByRole('button', { name: 'Send options', exact: true }).click();
      const menu = page.getByRole('menu', { name: 'Send options', exact: true });
      for (const role of ['menuitem', 'menuitemradio'] as const) {
        for (const name of ['Next step', 'Now', 'When finished']) {
          const choice = menu.getByRole(role, { name, exact: true });
          await expect(choice).toBeInViewport({ ratio: 1 });
          await choice.click({ trial: true });
        }
      }
      await menu.getByRole('menuitem', { name: 'When finished', exact: true }).click();
      await expect.poll(async () => (await stubSession())?.sends.at(-1)).toEqual({ text: 'from the pin', mode: 'when_finished' });
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });

  test("the pin's reply box shows its whole tag picker, and the agent view has the pick", async ({ page, request }) => {
    test.setTimeout(120000);
    await freshChat(request);
    const { key, repo, displayId, url } = await adminAgentItem(request);
    const agentNumber = Number(displayId.split('-').pop());
    const stubSession = async () => (await stubSessions(request)).find((s) => s.title.startsWith(`[${displayId}]`));
    try {
      const target = await createTagTarget(request, specAdmin().token, key);
      // A finished agent waits for review, so the pin holds its reply box.
      await answerAgentQuestion(request, specAdmin().token, key, agentNumber);
      await sendAgentReply(request, specAdmin().token, key, agentNumber, '[e2e] finish');
      await page.goto(url);
      const panel = await openPanel(page);
      const pin = pinOf(panel);
      await expect(replyBox(pin)).toBeVisible({ timeout: 30000 });

      // The pin scrolls its own content, which must not clip the list.
      await replyBox(pin).pressSequentially(`@${target.word}`);
      const picker = tagPickerOf(page);
      await expect(picker.getByTestId('assistant-tag-option')).toHaveCount(1, { timeout: 10000 });
      await expect(picker).toHaveAttribute('aria-busy', 'false');
      await expect(picker).toBeInViewport({ ratio: 1 });
      await picker.getByTestId('assistant-tag-option').click();
      await expect(tagChipsOf(pin)).toContainText(target.label);

      const sides = switchOf(panel);
      const agentView = panel.getByTestId('agent-view');
      await sides.agent.click();
      await expect(replyBox(agentView)).toHaveValue(`${target.label} `, { timeout: 15000 });
      await expect(tagChipsOf(agentView)).toContainText(target.label);
      await replyBox(agentView).fill(`${target.label} from both`);
      await sides.assistant.click();
      await expect(tagChipsOf(pin)).toContainText(target.label);
      await pin.getByRole('button', { name: 'Send', exact: true }).click();
      await expect.poll(async () => (await stubSession())?.sends.length, { timeout: 15000 }).toBe(2);
      expectTagged((await stubSession())!.sends[1].text, `${target.label} from both`, target);
      await expect(replyBox(pin)).toHaveValue('');
      await expect(tagChipsOf(pin)).toHaveCount(0);
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });

  test('✦ and the agent button open their own view; a shortcut whose view shows closes the dock, the other switches', async ({ page, request }) => {
    await freshChat(request);
    const { repo, displayId: agentId, url } = await adminAgentItem(request);
    try {
      const dock = page.getByTestId('dock');
      const assistantToggle = page.getByTestId('assistant-toggle');
      const agentToggle = page.getByTestId('agent-dock-toggle');
      const pressed = async (assistant: boolean, agent: boolean) => {
        await expect(assistantToggle).toHaveAttribute('aria-pressed', String(assistant));
        await expect(agentToggle).toHaveAttribute('aria-pressed', String(agent));
      };
      await page.goto(url);
      await pressed(false, false);

      await assistantToggle.click();
      await expect(dock.getByTestId('assistant-view')).toBeVisible();
      await pressed(true, false);
      await agentToggle.click();
      await expect(dock.getByTestId('agent-view')).toBeVisible();
      await expect(dock.getByTestId('assistant-view')).toBeHidden();
      await pressed(false, true);
      await dock.getByRole('button', { name: 'Hide the assistant and agents panel', exact: true }).click();
      await expect(dock).toBeHidden();
      await pressed(false, false);

      // Ctrl+; opens the agent view, Ctrl+. switches to the assistant's, and Ctrl+. again closes.
      await page.keyboard.press('Control+;');
      await expect(dock.getByTestId('agent-view')).toBeVisible();
      await expect(agentQuestion(dock)).toBeVisible({ timeout: 15000 });
      await page.keyboard.press('Control+.');
      await expect(dock.getByTestId('assistant-view')).toBeVisible();
      await expect(dock.getByTestId('agent-view')).toHaveCount(0);
      await pressed(true, false);
      await page.keyboard.press('Control+.');
      await expect(dock).toBeHidden();

      // From General, the agent button shows the last item shown that has an agent.
      await assistantToggle.click();
      await pick(dock, 'general');
      await expect(topLine(dock)).toHaveText('General');
      await agentToggle.click();
      await expect(topLine(dock)).toHaveText(`${agentId} Fix login redirect`, { timeout: 15000 });
      await expect(agentQuestion(dock)).toBeVisible({ timeout: 15000 });
      await pressed(false, true);
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });

  test("with loom off, an admin's dock has no loom agent tab", async ({ page, request }) => {
    await freshChat(request);
    // An agent of the admin's, which a dock with agents would list.
    const { key, repo } = await adminAgentItem(request);
    try {
      const chat = await itemIn(request, 'Loom off chat', key);
      await openItemChat(request, key, chat.number);
      // The API runs with loom on; the page learns of it from the public settings, rewritten here as off.
      await page.route('**/api/v1/settings/public', async (route) => {
        const response = await route.fetch();
        const body = await response.json();
        await route.fulfill({ response, json: { ...body, data: { ...body.data, loom_enabled: false } } });
      });
      const settingsRead = page.waitForResponse((r) => new URL(r.url()).pathname.endsWith('/api/v1/settings/public'));
      await page.goto(chat.url);
      await settingsRead;

      const panel = await openPanel(page);
      await expect(page.getByRole('complementary', { name: 'Assistant', exact: true })).toBeVisible();
      await expect(page.getByTestId('agent-dock-toggle')).toHaveCount(0);
      await expect(topLine(panel)).toHaveText(`${chat.displayId} Loom off chat`);
      // The tab row is there for the built-in Designer's +: the Assistant's tab and no Agent tab, as loom is off.
      const tabRow = panel.getByTestId('dock-tabs');
      await expect(tabRow.getByRole('button', { name: 'Assistant', exact: true })).toBeVisible();
      await expect(tabRow.getByRole('button', { name: 'Agent', exact: true })).toHaveCount(0);
      // The list holds General and the chat; the agent is not in it.
      const list = await openList(panel);
      await expect(list.getByTestId('dock-row')).toHaveCount(2);
      await expect(row(list, 'general')).toBeVisible();
      await expect(row(list, chat.displayId)).toBeVisible();
      await expect(list.getByRole('group', { name: 'Needs your answer', exact: true })).toHaveCount(0);
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });

  test("the old docks' keys carry over", async ({ page, request }) => {
    // freshChat deletes the dock's own keys and saves the old docks' closed.
    await freshChat(request);
    const token = specAdmin().token;
    await page.setViewportSize({ width: 1440, height: 900 });
    const dock = page.getByTestId('dock');
    const width = async () => (await dock.boundingBox())!.width;

    // The assistant was open at 600: the dock opens on the assistant view, 600 wide.
    await api.setPreference(request, token, 'assistant_open', true);
    await api.setPreference(request, token, 'assistant_width', 600);
    await page.goto('/user/inbox');
    await expect(dock.getByTestId('assistant-view')).toBeVisible({ timeout: 15000 });
    await expect.poll(width).toBeCloseTo(600, 0);

    // Both were open: the agent view wins, as the Agents dock did, at its width.
    await api.setPreference(request, token, 'agent_dock_open', true);
    await api.setPreference(request, token, 'agent_dock_width', 500);
    await page.reload();
    await expect(dock.getByTestId('agent-view')).toBeVisible({ timeout: 15000 });
    await expect.poll(width).toBeCloseTo(500, 0);
  });

  test("a send's error stays with its chat: picking another chat clears it", async ({ page, request }) => {
    await freshChat(request);
    const a = await itemIn(request, 'Send fails here');
    const b = await itemIn(request, 'Sends fine', a.key);
    await openItemChat(request, a.key, a.number);
    await openItemChat(request, b.key, b.number);
    await page.goto(a.url);
    const panel = await openPanel(page);
    await expect(topLine(panel)).toHaveText(`${a.displayId} Send fails here`);

    await page.route('**/api/v1/assistant/conversations/*/messages', (r) =>
      r.request().method() === 'POST'
        ? r.fulfill({ status: 500, contentType: 'application/json', body: '{"error":{"code":"INTERNAL_ERROR","message":"The send broke."}}' })
        : r.fallback());
    const input = panel.getByTestId('assistant-input');
    await expect(input).toBeEnabled({ timeout: 15000 });
    await input.fill('this one fails');
    await panel.getByTestId('assistant-send').click();
    const failed = panel.getByText('The send broke.', { exact: true });
    await expect(failed).toBeVisible();

    // B's chat shows none of A's error.
    await pick(panel, b.displayId);
    await expect(topLine(panel)).toHaveText(`${b.displayId} Sends fine`);
    await expect(failed).toHaveCount(0);
  });

  test('a sent message shows and the box empties before the send returns; a switch away and back keeps it once', async ({ page, request }) => {
    await freshChat(request);
    const b = await itemIn(request, 'Switch target');
    await openItemChat(request, b.key, b.number);
    await page.goto('/admin/integrations');
    const panel = await openPanel(page);
    await expect(topLine(panel)).toHaveText('General');
    const input = panel.getByTestId('assistant-input');
    await expect(input).toBeEnabled({ timeout: 15000 });

    const send = await hold(page, SENDS, 'POST');
    await input.fill('held message');
    await panel.getByTestId('assistant-send').click();
    await send.reached;
    const mine = panel.getByTestId('assistant-user-message').filter({ hasText: 'held message' });
    await expect(mine).toHaveCount(1);
    await expect(input).toHaveValue('');

    // Another chat shows none of it; back on General, its reload keeps it, once.
    let loaded = transcriptLoad(page);
    await pick(panel, b.displayId);
    await loaded;
    await expect(topLine(panel)).toHaveText(`${b.displayId} Switch target`);
    await expect(mine).toHaveCount(0);
    loaded = transcriptLoad(page);
    await pick(panel, 'general');
    await loaded;
    await expect(mine).toHaveCount(1);

    send.release();
    const replies = panel.getByText('Stub reply.', { exact: true });
    await expect(replies).toHaveCount(1, { timeout: 15000 });
    await expect(mine).toHaveCount(1);
    // Stored now: another switch away and back reads it from the server, still once.
    loaded = transcriptLoad(page);
    await pick(panel, b.displayId);
    await loaded;
    loaded = transcriptLoad(page);
    await pick(panel, 'general');
    await loaded;
    await expect(replies).toHaveCount(1);
    await expect(mine).toHaveCount(1);
    await page.unroute(SENDS);
  });

  test('a failed send takes its message off and puts the text, its tag and the error back', async ({ page, request }) => {
    const seen = await freshChat(request);
    const key = projectKey();
    const word = 'tagf' + randomUUID().replace(/[^a-f]/g, '').slice(0, 6);
    await api.createProject(request, specAdmin().token, key, `Assistant ${key}`);
    itemProjects.push(key);
    const item = await api.createWorkItem(request, specAdmin().token, key, { title: `${word} beta`, type: 'task' });
    await page.goto(`/d/projects/${key}/items`);
    const panel = await openPanel(page);
    const input = panel.getByTestId('assistant-input');
    await expect(input).toBeEnabled({ timeout: 15000 });
    await input.pressSequentially(`@${word}`);
    await expect(panel.getByTestId('assistant-tag-option')).toHaveCount(1, { timeout: 10000 });
    await expect(panel.getByRole('listbox', { name: 'Tags', exact: true })).toHaveAttribute('aria-busy', 'false');
    await input.press('Enter');
    const label = `@${key}-${item.item_number}`;
    await expect(input).toHaveValue(`${label} `);
    await input.pressSequentially('check this');
    const text = `${label} check this`;
    await expect(input).toHaveValue(text);

    const send = await hold(page, SENDS, 'POST', { status: 500, body: '{"error":{"code":"INTERNAL_ERROR","message":"The send broke."}}' });
    await panel.getByTestId('assistant-send').click();
    await send.reached;
    const mine = panel.getByTestId('assistant-user-message');
    await expect(mine).toHaveText([text]);
    await expect(input).toHaveValue('');
    await expect(panel.getByTestId('assistant-tag-chip')).toHaveCount(0);

    send.release();
    await expect(panel.getByTestId('assistant-input-error')).toContainText('The send broke.');
    await expect(input).toHaveValue(text);
    await expect(panel.getByTestId('assistant-tag-chip')).toContainText(label);
    await expect(mine).toHaveCount(0);

    // The tag came back as picked: sent again, its item reaches the assistant.
    await page.unroute(SENDS);
    await untilIdle(panel);
    await panel.getByTestId('assistant-send').click();
    await expect(panel.getByText('Stub reply.', { exact: true })).toHaveCount(1, { timeout: 15000 });
    const turns = await adminTurns(request, seen);
    expect(turns).toHaveLength(1);
    expect(turns[0].text).toContain(`### Work item default/${key}-${item.item_number}: ${word} beta`);
  });

  test("an item chat's first message never gives way to a spinner", async ({ page, request }) => {
    await freshChat(request);
    const item = await itemIn(request, 'First words target');
    await page.goto(item.url);
    const panel = await openPanel(page);
    await expect(topLine(panel)).toHaveText(`${item.displayId} First words target`);
    const input = panel.getByTestId('assistant-input');
    await expect(input).toBeEnabled({ timeout: 15000 });

    const send = await hold(page, SENDS, 'POST');
    const created = page.waitForResponse((r) => r.request().method() === 'POST' && r.url().endsWith('/api/v1/assistant/conversations/items'));
    await input.fill('first words');
    await panel.getByTestId('assistant-send').click();
    const id = ((await (await created).json()).data as { id: string }).id;
    await send.reached;
    const mine = panel.getByTestId('assistant-user-message').filter({ hasText: 'first words' });
    await expect(mine).toHaveCount(1);
    await expect(input).toHaveValue('');

    // The new chat takes over once the send returns: hold its first load to see what shows meanwhile.
    const chat = `**/api/v1/assistant/conversations/${id}`;
    const load = await hold(page, chat, 'GET');
    send.release();
    await load.reached;
    await expect(mine).toHaveCount(1);
    await expect(panel.getByTestId('assistant-loading')).toHaveCount(0);
    await expect(topLine(panel)).toHaveText(`${item.displayId} First words target`);
    load.release();
    await expect(panel.getByText('Stub reply.', { exact: true })).toHaveCount(1, { timeout: 15000 });
    await expect(mine).toHaveCount(1);
    await page.unroute(SENDS);
    await page.unroute(chat);
  });

  test('a message sent while scrolled up comes into view', async ({ page, request }) => {
    await freshChat(request);
    await seedTurns(request, 10);
    await page.goto('/admin/integrations');
    const panel = await openPanel(page);
    await expect(panel.getByTestId('assistant-user-message').last()).toHaveText('message 10', { timeout: 10000 });
    const list = panel.getByTestId('assistant-messages');
    await expect.poll(() => list.evaluate((el) => el.scrollHeight > el.clientHeight + 200)).toBe(true);
    await list.evaluate((el) => el.scrollTo(0, 0));
    await expect.poll(() => list.evaluate((el) => el.scrollTop)).toBe(0);
    await expect(panel.getByTestId('assistant-user-message').first()).toBeInViewport();

    const send = await hold(page, SENDS, 'POST');
    const input = panel.getByTestId('assistant-input');
    await input.fill('look here');
    await panel.getByTestId('assistant-send').click();
    await send.reached;
    await expect(panel.getByTestId('assistant-user-message').filter({ hasText: 'look here' })).toBeInViewport();
    send.release();
    const replies = panel.getByText('Stub reply.', { exact: true });
    await expect(replies).toHaveCount(11, { timeout: 15000 });
    await expect(replies.last()).toBeInViewport();
    await page.unroute(SENDS);
  });

  test("the temp chat's first message shows at once and no spinner replaces it", async ({ page, request }) => {
    await freshChat(request);
    await page.goto('/admin/integrations');
    const panel = await openPanel(page);
    const temp = await openTempChat(page, panel);
    const input = temp.getByTestId('assistant-input');
    await expect(input).toBeEnabled({ timeout: 15000 });

    const send = await hold(page, SENDS, 'POST');
    const created = page.waitForResponse((r) => r.request().method() === 'POST' && r.url().endsWith('/api/v1/assistant/conversations/temp'));
    await input.fill('temp words');
    await temp.getByRole('button', { name: 'Send', exact: true }).click();
    const id = ((await (await created).json()).data as { id: string }).id;
    await send.reached;
    const mine = temp.getByTestId('assistant-user-message').filter({ hasText: 'temp words' });
    await expect(mine).toHaveCount(1);
    await expect(input).toHaveValue('');

    const chat = `**/api/v1/assistant/conversations/${id}`;
    const load = await hold(page, chat, 'GET');
    send.release();
    await load.reached;
    await expect(mine).toHaveCount(1);
    await expect(temp.getByTestId('assistant-loading')).toHaveCount(0);
    load.release();
    await expect(temp.getByText('Stub reply.', { exact: true })).toHaveCount(1, { timeout: 15000 });
    await expect(mine).toHaveCount(1);
    await page.unroute(SENDS);
    await page.unroute(chat);
    await temp.getByRole('button', { name: 'Close temp chat', exact: true }).click();
    await expect(temp).toBeHidden();
  });

  test("a link on Weaver's configured URL opens in the app on the origin in use", async ({ browser, request }) => {
    await freshChat(request);
    const key = projectKey();
    await api.createProject(request, specAdmin().token, key, `Links ${key}`);
    const item = await api.createWorkItem(request, specAdmin().token, key, { title: 'Linked', type: 'task' });
    // The app on a second origin: the agent's links are built on BASE_URL (http://web:80), as in dev,
    // where the app runs on Vite's port and BASE_URL names another.
    const alt = BASE_URL.replace('//web', '//web-alt');
    const context = await browser.newContext({
      baseURL: alt,
      storageState: { cookies: [], origins: [{ origin: alt, localStorage: [{ name: 'weaver_token', value: specAdmin().token }] }] },
    });
    try {
      const page = await context.newPage();
      await page.goto(`${alt}/admin/integrations`);
      await page.getByTestId('assistant-toggle').click();
      const panel = page.getByTestId('dock');
      const path = `/d/projects/${key}/items/${item.item_number}`;
      await panel.getByTestId('assistant-input').fill(`link ${path}`);
      await panel.getByTestId('assistant-send').click();
      await panel.getByRole('link', { name: 'the item', exact: true }).click();
      await expect(page).toHaveURL(`${alt}${path}`);
      expect(context.pages()).toHaveLength(1);
    } finally {
      await context.close();
    }
  });

  test('a non-admin never sees the assistant', async ({ browser, request }) => {
    await setAssistantEnabled(request, getAdminToken(), true);
    const suffix = randomUUID().slice(0, 8);
    const user = await createLoggedInUser(request, getAdminToken(), `e2e-asst-${suffix}@test.local`, `Assistant ${suffix}`);
    const context = await browser.newContext({
      storageState: { cookies: [], origins: [{ origin: BASE_URL, localStorage: [{ name: 'weaver_token', value: user.token }] }] },
    });
    try {
      const page = await context.newPage();
      await page.goto('/');
      await expect(page.getByRole('button', { name: 'Search', exact: true }).first()).toBeVisible({ timeout: 10000 });
      await expect(page.getByTestId('assistant-toggle')).toHaveCount(0);
    } finally {
      await context.close();
    }
    const res = await request.get(`${BASE_URL}/api/v1/assistant/status`, {
      headers: { Authorization: `Bearer ${user.token}` },
    });
    expect(res.status()).toBe(403);
  });

  test('a skill’s instructions reach the runner, project over global, personal apart', async ({ page, request }) => {
    const token = specAdmin().token;
    const seen = await freshChat(request);
    const n = `e2e-sk-${randomUUID().slice(0, 8)}`;
    const item = await itemIn(request, 'Skill target');
    const projectPath = `/default/projects/${item.key}/assistant-skills`;
    try {
      // A global skill through the admin page, a personal one through the preferences page, a project one through the API.
      await page.goto('/admin/assistant-skills');
      await createSkillInForm(page, n, 'Global skill', 'GLOBAL BODY');
      await page.goto('/preferences/assistant-skills');
      await createSkillInForm(page, n, 'Personal skill', 'PERSONAL BODY');
      await api.createAssistantSkill(request, token, projectPath, { name: n, description: 'Project skill', body: 'PROJECT BODY' });

      await page.goto(item.url);
      const panel = await openPanel(page);
      const input = panel.getByTestId('assistant-input');
      await expect(input).toBeEnabled({ timeout: 15000 });
      await input.pressSequentially('/');
      const listbox = page.getByRole('listbox', { name: 'Skills', exact: true });
      await expect(listbox).toBeVisible();
      // The project skill shadows the global one of the same name: one shared row, badged Project.
      const shared = listbox.getByRole('group', { name: 'Shared skills', exact: true }).getByTestId('assistant-skill-option').filter({ hasText: `/${n}` });
      await expect(shared).toHaveCount(1, { timeout: 10000 });
      await expect(shared).toContainText('Project');
      await expect(shared).not.toContainText('Global');
      const personal = listbox.getByRole('group', { name: 'Your skills', exact: true }).getByTestId('assistant-skill-option').filter({ hasText: `/me:${n}` });
      await expect(personal).toHaveCount(1);

      // The whole name narrows the picker to the shared row first, and Enter picks it.
      await input.pressSequentially(n);
      await expect(shared).toBeVisible();
      await input.press('Enter');
      await expect(input).toHaveValue(`/${n} `);
      await input.pressSequentially('do X');
      await panel.getByTestId('assistant-send').click();
      await expect(panel.getByText('Stub reply.', { exact: true })).toHaveCount(1, { timeout: 15000 });
      await untilIdle(panel);
      await expect(panel.getByTestId('assistant-user-skill')).toBeVisible();

      let turns = await adminTurns(request, seen);
      expect(turns).toHaveLength(1);
      expect(turns[0].text).toContain(`<skill name="${n}" scope="project"`);
      expect(turns[0].text).toContain('PROJECT BODY');
      expect(turns[0].text).not.toContain('GLOBAL BODY');
      expect(turns[0].text).not.toContain('PERSONAL BODY');
      expect(turns[0].text.endsWith('do X')).toBe(true);

      await say(panel, `/me:${n} hi`, 2);
      turns = await adminTurns(request, seen);
      expect(turns).toHaveLength(2);
      expect(turns[1].text).toContain(`<skill name="${n}" scope="user"`);
      expect(turns[1].text).toContain('PERSONAL BODY');
      expect(turns[1].text).not.toContain('PROJECT BODY');
      expect(turns[1].text.endsWith('hi')).toBe(true);
    } finally {
      await deleteSkillsNamed(request, projectPath, n);
      await deleteSkillsNamed(request, '/user/assistant-skills', n);
      await deleteSkillsNamed(request, '/admin/assistant-skills', n);
    }
  });

  test('Escape closes the picker and Enter then sends', async ({ page, request }) => {
    const seen = await freshChat(request);
    await page.goto('/admin/integrations');
    const panel = await openPanel(page);
    const input = panel.getByTestId('assistant-input');
    const listbox = page.getByRole('listbox', { name: 'Skills', exact: true });
    await expect(input).toBeEnabled({ timeout: 15000 });
    await input.pressSequentially('/');
    await expect(listbox).toBeVisible();
    await input.press('Escape');
    await expect(listbox).toBeHidden();
    // Typing again reopens the picker; with no match, Enter sends and the server names the unknown skill.
    await input.pressSequentially('zq-none');
    await input.press('Enter');
    await expect(panel.getByTestId('assistant-input-error')).toContainText('/zq-none', { timeout: 10000 });
    expect(await adminTurns(request, seen)).toHaveLength(0);
  });

  test('a click outside the picker closes it and keeps the text', async ({ page, request }) => {
    await freshChat(request);
    await page.goto('/admin/integrations');
    const panel = await openPanel(page);
    const input = panel.getByTestId('assistant-input');
    const listbox = page.getByRole('listbox', { name: 'Skills', exact: true });
    await expect(input).toBeEnabled({ timeout: 15000 });
    await input.pressSequentially('/');
    await expect(listbox).toBeVisible();
    await panel.getByTestId('assistant-messages').click();
    await expect(listbox).toBeHidden();
    await expect(input).toHaveValue('/');
  });

  test('an unknown skill shows an error, keeps the text and sends nothing', async ({ page, request }) => {
    const seen = await freshChat(request);
    const suffix = randomUUID().slice(0, 8);
    const item = await itemIn(request, 'Unknown skill target');
    await page.goto(item.url);
    const panel = await openPanel(page);
    // The item has no chat yet: the panel sends from its draft.
    await expect(topLine(panel)).toHaveText(`${item.displayId} Unknown skill target`);
    const input = panel.getByTestId('assistant-input');
    const text = `/no-such-${suffix} hi`;
    await input.fill(text);
    await panel.getByTestId('assistant-send').click();
    await expect(panel.getByTestId('assistant-input-error')).toContainText(`/no-such-${suffix}`, { timeout: 10000 });
    await expect(input).toHaveValue(text);
    await expect(panel.getByTestId('assistant-user-message')).toHaveCount(0);
    expect(await adminTurns(request, seen)).toHaveLength(0);
  });

  test('@ tags: the popup narrows as you type, a picked item reaches the assistant, and the message links it', async ({ page, request }) => {
    const seen = await freshChat(request);
    const key = projectKey();
    const word = 'tagz' + randomUUID().replace(/[^a-f]/g, '').slice(0, 6);
    await api.createProject(request, specAdmin().token, key, `Assistant ${key}`);
    itemProjects.push(key);
    await api.createWorkItem(request, specAdmin().token, key, { title: `${word} alpha`, type: 'task' });
    const beta = await api.createWorkItem(request, specAdmin().token, key, { title: `${word}zz beta`, type: 'task' });
    await page.goto(`/d/projects/${key}/items`);
    const panel = await openPanel(page);
    const input = panel.getByTestId('assistant-input');
    const listbox = panel.getByRole('listbox', { name: 'Tags', exact: true });
    await expect(input).toBeEnabled({ timeout: 15000 });
    await input.pressSequentially(`@${word}`);
    await expect(panel.getByTestId('assistant-tag-option')).toHaveCount(2, { timeout: 10000 });
    await input.pressSequentially('zz');
    await expect(panel.getByTestId('assistant-tag-option')).toHaveCount(1);
    // Enter is held while the rows are for an earlier query, so wait until they are current for the typed text.
    await expect(listbox).toHaveAttribute('aria-busy', 'false');
    await input.press('Enter');
    const label = `@${key}-${beta.item_number}`;
    await expect(input).toHaveValue(`${label} `);
    await expect(panel.getByTestId('assistant-tag-chip')).toContainText(label);
    await input.pressSequentially('summarise this');
    await panel.getByTestId('assistant-send').click();
    await expect(panel.getByText('Stub reply.', { exact: true })).toHaveCount(1, { timeout: 15000 });
    const turns = await adminTurns(request, seen);
    expect(turns).toHaveLength(1);
    expect(turns[0].text).toContain('[Weaver tagged context');
    expect(turns[0].text).toContain(`### Work item default/${key}-${beta.item_number}: ${word}zz beta`);
    expect(turns[0].text.indexOf('[End tagged context]')).toBeLessThan(turns[0].text.indexOf('summarise this'));
    expect(turns[0].text.endsWith(`${label} summarise this`)).toBe(true);
    const link = panel.getByTestId('assistant-user-tag');
    await expect(link).toHaveText(label);
    await expect(link).toHaveAttribute('href', `/d/projects/${key}/items/${beta.item_number}`);
  });

  test('@ tags: a word after a slash is found, and a typed label finds what it names', async ({ page, request }) => {
    await freshChat(request);
    const key = projectKey();
    const word = 'tagz' + randomUUID().replace(/[^a-f]/g, '').slice(0, 6);
    await api.createProject(request, specAdmin().token, key, `Assistant ${key}`);
    itemProjects.push(key);
    const item = await api.createWorkItem(request, specAdmin().token, key, { title: `Fix login/${word} (urgent)`, type: 'task' });
    await api.createMilestone(request, specAdmin().token, key, { name: `Sprint ${word}` });
    await page.goto(`/d/projects/${key}/items`);
    const panel = await openPanel(page);
    const input = panel.getByTestId('assistant-input');
    const listbox = panel.getByRole('listbox', { name: 'Tags', exact: true });
    const options = panel.getByTestId('assistant-tag-option');
    await expect(input).toBeEnabled({ timeout: 15000 });

    // A title word starts after "/" as it does after a space.
    await input.pressSequentially(`@${word}`);
    await expect(options.filter({ hasText: `${key}-${item.item_number}` })).toHaveCount(1, { timeout: 10000 });
    await expect(listbox).toHaveAttribute('aria-busy', 'false');

    // A milestone's label, as the chip and the transcript show it, finds the milestone from its prefix.
    await input.fill('');
    await input.pressSequentially(`@${key}:Spr`);
    await expect(options.filter({ hasText: `Sprint ${word}` })).toHaveCount(1, { timeout: 10000 });
    await expect(listbox).toHaveAttribute('aria-busy', 'false');

    // A namespace slug before "/" narrows the search to that namespace.
    await input.fill('');
    await input.pressSequentially(`@default/${key}`);
    await expect(options.filter({ hasText: `Assistant ${key}` })).toHaveCount(1, { timeout: 10000 });
  });

  test('@ tags: a project tag sends its in-progress items and recent activity', async ({ page, request }) => {
    const seen = await freshChat(request);
    const key = projectKey();
    await api.createProject(request, specAdmin().token, key, `Assistant ${key}`);
    itemProjects.push(key);
    const item = await api.createWorkItem(request, specAdmin().token, key, { title: 'Ship it', type: 'task' });
    // The default workflow's path to In progress, as test/e2e/tests/workitems/done-effect.spec.ts walks it.
    await api.updateWorkItem(request, specAdmin().token, key, item.item_number, { status: 'open' });
    await api.updateWorkItem(request, specAdmin().token, key, item.item_number, { status: 'in_progress' });
    await page.goto(`/d/projects/${key}/items`);
    const panel = await openPanel(page);
    const input = panel.getByTestId('assistant-input');
    const listbox = panel.getByRole('listbox', { name: 'Tags', exact: true });
    await expect(input).toBeEnabled({ timeout: 15000 });
    await input.pressSequentially(`@${key}`);
    const options = panel.getByTestId('assistant-tag-option');
    await expect(options.filter({ hasText: `Assistant ${key}` })).toHaveCount(1, { timeout: 10000 });
    // Enter is held while the rows are for an earlier query, so wait until they are current for the typed text.
    await expect(listbox).toHaveAttribute('aria-busy', 'false');
    // The project's own items match `@KEY` by display ID, but the project's label is exactly what was
    // typed, so its row leads the popup and Enter picks it.
    await expect(options.filter({ hasText: 'Ship it' })).toHaveCount(1);
    await expect(options.first()).toContainText(`Assistant ${key}`);
    await input.press('Enter');
    await expect(input).toHaveValue(new RegExp(`^@(\\S+/)?${key} $`));
    await expect(panel.getByTestId('assistant-tag-chip')).toHaveCount(1);
    await input.pressSequentially('what is happening');
    await panel.getByTestId('assistant-send').click();
    await expect(panel.getByText('Stub reply.', { exact: true })).toHaveCount(1, { timeout: 15000 });
    const turns = await adminTurns(request, seen);
    expect(turns).toHaveLength(1);
    expect(turns[0].text).toContain(`### Project default/${key}: Assistant ${key}`);
    expect(turns[0].text).toContain('Items by status category:');
    expect(turns[0].text).toContain('In progress:');
    expect(turns[0].text).toContain(`- default/${key}-${item.item_number} Ship it`);
    expect(turns[0].text).toContain('Recent activity (last 14 days, newest first):');
    await expect(panel.getByTestId('assistant-user-tag')).toHaveAttribute('href', `/d/projects/${key}`);
  });

  test('a temp chat runs on sonnet at high effort and leaves the main chat alone', async ({ page, request }) => {
    await api.setSystemSetting(request, getAdminToken(), 'assistant_model', 'opus');
    await api.setSystemSetting(request, getAdminToken(), 'assistant_effort', 'low');
    await clearTempModelSettings(request);
    const seen = await freshChat(request);
    await page.goto('/admin/integrations');
    const panel = await openPanel(page);
    await say(panel, 'main question', 1);
    let temp = await openTempChat(page, panel);
    await say(temp, 'temp question', 1);

    const turns = await adminTurns(request, seen);
    expect(turns).toHaveLength(2);
    expect([turns[0].model, turns[0].effort]).toEqual(['opus', 'low']);
    expect([turns[1].model, turns[1].effort]).toEqual(['sonnet', 'high']);
    // No page context: the runner gets the text as typed.
    expect(turns[1].text).toBe('temp question');
    expect(turns[1].conversation_id).not.toBe(specAdmin().id);
    expect(turns[1].resume_session_id).toBe('');
    const headers = { Authorization: `Bearer ${specAdmin().token}` };
    const list = await request.get(`${BASE_URL}/api/v1/assistant/conversations`, { headers });
    expect(((await list.json()).data as { kind: string }[]).map((t) => t.kind)).toEqual(['general']);

    // Closing ends the temp chat: it is deleted, and the main chat is as it was.
    await temp.getByRole('button', { name: 'Close temp chat', exact: true }).click();
    await expect(temp).toBeHidden();
    await expect(panel.getByTestId('assistant-user-message')).toHaveText(['main question']);
    await expect(panel.getByText('Stub reply.', { exact: true })).toHaveCount(1);
    await expect
      .poll(async () => (await request.get(`${BASE_URL}/api/v1/assistant/conversations/${turns[1].conversation_id}`, { headers })).status())
      .toBe(404);

    // Reopening starts a fresh one.
    temp = await openTempChat(page, panel);
    await expect(temp.getByTestId('assistant-user-message')).toHaveCount(0);
    await say(temp, 'again', 1);
    const more = await adminTurns(request, seen + 2);
    expect(more).toHaveLength(1);
    expect(more[0].conversation_id).not.toBe(turns[1].conversation_id);
    await temp.getByRole('button', { name: 'Close temp chat', exact: true }).click();
    await expect(temp).toBeHidden();
    await clearModelSettings(request);
  });

  test('the Features card sets the temp chat model and effort', async ({ page, request }) => {
    await clearModelSettings(request);
    await clearTempModelSettings(request);
    const seen = await freshChat(request);
    await page.goto('/admin/features');
    const card = page.getByTestId('assistant-card');
    const line = card.getByTestId('assistant-temp-model');
    await expect(line).toHaveText('Temp chat: sonnet · effort high', { timeout: 10000 });
    await expect(card.getByTestId('assistant-temp-effort').locator('option').first()).toHaveText('Default (high)');

    await card.getByTestId('assistant-temp-effort').selectOption('max');
    await expect(line).toHaveText('Temp chat: sonnet · effort max');
    await card.getByTestId('assistant-temp-model-input').fill('haiku');
    await card.getByRole('button', { name: 'Save temp chat model', exact: true }).click();
    await expect(line).toHaveText('Temp chat: haiku · effort max');
    // The main chats' pair is untouched.
    await expect(card.getByTestId('assistant-model')).toHaveText('Model: opus · effort medium');

    const panel = await openPanel(page);
    const temp = await openTempChat(page, panel);
    await say(temp, 'temp hello', 1);
    const turns = await adminTurns(request, seen);
    expect(turns).toHaveLength(1);
    expect([turns[0].model, turns[0].effort]).toEqual(['haiku', 'max']);
    await temp.getByRole('button', { name: 'Close temp chat', exact: true }).click();
    await expect(temp).toBeHidden();
    await page.getByTestId('assistant-toggle').click();
    await expect(panel).toBeHidden();

    // Back to sonnet at high: Default deletes the effort, an empty model deletes the model.
    await card.getByTestId('assistant-temp-effort').selectOption('');
    await expect(line).toHaveText('Temp chat: haiku · effort high');
    await card.getByTestId('assistant-temp-model-input').fill('');
    await card.getByRole('button', { name: 'Save temp chat model', exact: true }).click();
    await expect(line).toHaveText('Temp chat: sonnet · effort high');
    await page.reload();
    await expect(line).toHaveText('Temp chat: sonnet · effort high', { timeout: 10000 });
    await expect(card.getByTestId('assistant-temp-effort')).toHaveValue('');
    await expect(card.getByTestId('assistant-temp-model-input')).toHaveValue('');
  });

  test('Escape closes the skill picker but not the temp chat; the backdrop never closes it', async ({ page, request }) => {
    await freshChat(request);
    await page.goto('/admin/integrations');
    const panel = await openPanel(page);
    const temp = await openTempChat(page, panel);
    const input = temp.getByTestId('assistant-input');
    const listbox = page.getByRole('listbox', { name: 'Skills', exact: true });
    await expect(input).toBeEnabled({ timeout: 15000 });
    await input.pressSequentially('/');
    await expect(listbox).toBeVisible();
    await input.press('Escape');
    await expect(listbox).toBeHidden();
    await expect(temp).toBeVisible();
    await page.mouse.click(5, 5);
    await expect(temp).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(temp).toBeHidden();
  });

  test('in the temp chat a skill is picked with the mouse, and Escape closes only the list', async ({ page, request }) => {
    test.setTimeout(60_000);
    const token = specAdmin().token;
    const seen = await freshChat(request);
    const n = `e2e-sk-${randomUUID().slice(0, 8)}`;
    try {
      await api.createAssistantSkill(request, token, '/user/assistant-skills', { name: n, description: 'Temp skill', body: 'TEMP BODY' });
      await page.goto('/admin/integrations');
      const panel = await openPanel(page);
      const temp = await openTempChat(page, panel);
      const input = temp.getByTestId('assistant-input');
      const listbox = page.getByRole('listbox', { name: 'Skills', exact: true });
      await expect(input).toBeEnabled({ timeout: 15000 });

      await input.pressSequentially('/');
      // The click fails if the dialog covers the row.
      await listbox.getByTestId('assistant-skill-option').filter({ hasText: `/me:${n}` }).click();
      await expect(input).toHaveValue(`/me:${n} `);
      await expect(input).toBeFocused();
      await expect(listbox).toBeHidden();
      await input.pressSequentially('do Y');
      await input.press('Enter');
      await expect(temp.getByText('Stub reply.', { exact: true })).toHaveCount(1, { timeout: 15000 });
      await untilIdle(temp);
      const turns = await adminTurns(request, seen);
      expect(turns).toHaveLength(1);
      expect(turns[0].text).toContain('TEMP BODY');
      expect(turns[0].text.endsWith('do Y')).toBe(true);

      await input.pressSequentially('/');
      await expect(listbox).toBeVisible();
      await input.press('Escape');
      await expect(listbox).toBeHidden();
      await expect(temp).toBeVisible();
      await expect(input).toHaveValue('/');
      await temp.getByRole('button', { name: 'Close temp chat', exact: true }).click();
      await expect(temp).toBeHidden();
    } finally {
      await deleteSkillsNamed(request, '/user/assistant-skills', n);
    }
  });

  test("the assistant's box takes no files: a paste and a drop stay the browser's", async ({ page, request }) => {
    await freshChat(request);
    await page.goto('/admin/integrations');
    const panel = await openPanel(page);
    const input = panel.getByTestId('assistant-input');
    await expect(input).toBeEnabled({ timeout: 15000 });
    const file = { name: 'notes.txt', mimeType: 'text/plain', buffer: Buffer.from('notes') };
    expect(await pasteFiles(input, [file])).toBe(false);
    expect(await dropFiles(input, [file])).toBe(false);
    await expect(panel.getByTestId('file-chip')).toHaveCount(0);
    await expect(panel.getByRole('button', { name: 'Attach files', exact: true })).toHaveCount(0);
  });

  test('closing the temp chat while its first message is still sending deletes it', async ({ page, request }) => {
    await freshChat(request);
    await page.goto('/admin/integrations');
    const panel = await openPanel(page);
    const temp = await openTempChat(page, panel);
    // Hold the first message's send at the network, so the modal closes after the
    // chat exists but before the send has answered.
    const messages = '**/api/v1/assistant/conversations/*/messages';
    let reached = () => {};
    const atSend = new Promise<void>((resolve) => (reached = resolve));
    let release = () => {};
    const held = new Promise<void>((resolve) => (release = resolve));
    await page.route(messages, async (route) => {
      reached();
      await held;
      await route.continue();
    });
    const created = page.waitForResponse((r) => r.request().method() === 'POST' && r.url().endsWith('/api/v1/assistant/conversations/temp'));
    const input = temp.getByTestId('assistant-input');
    await expect(input).toBeEnabled({ timeout: 15000 });
    await input.fill('quick one');
    await temp.getByRole('button', { name: 'Send', exact: true }).click();
    const id = ((await (await created).json()).data as { id: string }).id;
    await atSend;

    await temp.getByRole('button', { name: 'Close temp chat', exact: true }).click();
    await expect(temp).toBeHidden();
    const headers = { Authorization: `Bearer ${specAdmin().token}` };
    await expect
      .poll(async () => (await request.get(`${BASE_URL}/api/v1/assistant/conversations/${id}`, { headers })).status())
      .toBe(404);

    // The held send then reaches a deleted chat and starts nothing.
    const sent = page.waitForResponse((r) => r.url().endsWith(`/api/v1/assistant/conversations/${id}/messages`));
    release();
    expect((await sent).status()).toBe(404);
    await page.unroute(messages);
    expect((await stubTurns(request)).filter((t) => t.conversation_id === id)).toHaveLength(0);
  });

  test('a temp chat deleted on the server says so, and the next message starts a new one', async ({ page, request }) => {
    const seen = await freshChat(request);
    await page.goto('/admin/integrations');
    const panel = await openPanel(page);
    const temp = await openTempChat(page, panel);
    await say(temp, 'one', 1);
    const [first] = await adminTurns(request, seen);
    // Closed from elsewhere (another tab), as the sweep would delete it.
    const res = await request.post(`${BASE_URL}/api/v1/assistant/conversations/${first.conversation_id}/close`, {
      headers: { Authorization: `Bearer ${specAdmin().token}` },
    });
    expect(res.status()).toBe(204);
    await expect(temp.getByTestId('assistant-temp-ended')).toBeVisible({ timeout: 15000 });

    await say(temp, 'two', 1);
    const turns = await adminTurns(request, seen);
    expect(turns).toHaveLength(2);
    expect(turns[1].conversation_id).not.toBe(first.conversation_id);
    await expect(temp.getByTestId('assistant-temp-ended')).toBeHidden();
    await temp.getByRole('button', { name: 'Close temp chat', exact: true }).click();
    await expect(temp).toBeHidden();
  });
});
