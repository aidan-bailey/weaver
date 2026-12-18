import { randomUUID } from 'crypto';
import type { APIRequestContext, Page } from '@playwright/test';
import { test as base, expect, getAdminToken, type TestUser } from '../../lib/fixtures';
import * as api from '../../lib/api';
import {
  ASSISTANT_STUB_URL, createAssistantAdmin, holdStubReply, releaseStubRuns, resetDock, resetStub, setAssistantEnabled, stubTurns,
} from '../../lib/assistant';
import { withCleanup } from '../../lib/cleanup';
import { killStubSession, loomSessionId, setUpAgentItem, startAgentAndWait } from '../../lib/loom';
import { goWithinApp } from '../../lib/navigation';
import { reloadReadingPreferences } from '../../lib/preferences';

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';
// The token the API sends the assistant stub (ASSISTANT_TOKEN in docker-compose.e2e.yml), for a call straight to it.
const ASSISTANT_TOKEN = process.env.ASSISTANT_TOKEN || 'e2e-assistant-token';

// The dock with two agents (ADEVT-916): an item's chats with different assistant agents are tabs in the
// dock's tab row, and + starts a chat with an agent that has none. An agent is global, so while a test holds a
// second one every admin's dock changes; playwright.config.ts runs this spec in its own project, apart from
// assistant.spec.ts, and its tests run one after another, each with an agent of its own. The assistant keeps
// its chats per user, so the spec runs as an admin of its own (see createAssistantAdmin).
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

function specAdmin() {
  if (!admin) throw new Error('the spec admin is created in beforeAll');
  return admin;
}

const READER = { name: 'Reader', description: 'Reads and explains', icon: 'search', marker: 'Marker 4b1f.' };

/** The key of a Reader agent for one test, so a leftover from a failed test never collides with it. */
function readerKey(): string {
  return `reader-${Date.now()}`;
}

/** Creates the Reader agent `key` through the admin API. */
async function makeReader(request: APIRequestContext, key: string) {
  await api.createAssistantAgent(request, getAdminToken(), {
    key,
    name: READER.name,
    description: READER.description,
    icon: READER.icon,
    instructions: `Answer from what you read. ${READER.marker}`,
    tool_set: 'reader',
  });
}

/** Starts the spec's admin on an empty General chat with no open item chats and the dock closed. */
async function freshChat(request: APIRequestContext): Promise<void> {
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

function projectKey(): string {
  return 'A' + randomUUID().replace(/[^a-f0-9]/g, '').slice(0, 4).toUpperCase();
}

// Projects the tests made, deleted after each test (the admin directory lists projects by name, 20 to a page).
const itemProjects: string[] = [];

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

type Panel = ReturnType<Page['getByTestId']>;

/** Opens the dock on the page the test is on. */
async function openPanel(page: Page): Promise<Panel> {
  await page.getByTestId('assistant-toggle').click();
  const panel = page.getByTestId('dock');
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

/** A row of the list for a default-namespace item. */
function row(list: Panel, displayId: string) {
  return list.locator(`[data-row-key="default/${displayId}"]`);
}

/** Picks an item's row of the list (opening it first), which switches the dock without navigating. */
async function pick(panel: Panel, displayId: string): Promise<void> {
  await row(await openList(panel), displayId).click();
  await expect(panel.getByTestId('dock-list')).toBeHidden();
}

/** The tab row's tabs and its + button. */
function tabsOf(panel: Panel) {
  const group = panel.getByTestId('dock-tabs');
  return {
    group,
    assistant: group.getByRole('button', { name: 'Assistant', exact: true }),
    reader: group.getByRole('button', { name: READER.name, exact: true }),
    agent: group.getByRole('button', { name: 'Agent', exact: true }),
    plus: group.getByRole('button', { name: 'Chat with another agent', exact: true }),
    closeReader: group.getByRole('button', { name: 'Close the Reader chat', exact: true }),
  };
}

/** Opens the + menu, expects the agents named in `present` on offer and those in `absent` not, and closes it with Escape. */
async function expectPlusOffers(panel: Panel, offers: { present: string[]; absent?: string[] }): Promise<void> {
  const page = panel.page();
  await tabsOf(panel).plus.click();
  const menu = page.getByRole('menu', { name: 'Agents to chat with', exact: true });
  const item = (name: string) => menu.getByRole('menuitem', { name: new RegExp(`^${name}`) });
  for (const name of offers.present) await expect(item(name)).toBeVisible();
  for (const name of offers.absent ?? []) await expect(item(name)).toHaveCount(0);
  await page.keyboard.press('Escape');
  await expect(menu).toHaveCount(0);
}

/** Starts a chat with the Reader from the + menu: its tab is chosen and shows an empty draft. */
async function startReader(page: Page, panel: Panel): Promise<void> {
  const tabs = tabsOf(panel);
  await tabs.plus.click();
  await page.getByRole('menu', { name: 'Agents to chat with', exact: true }).getByRole('menuitem', { name: /^Reader/ }).click();
  await expect(tabs.reader).toHaveAttribute('aria-pressed', 'true');
}

/** Sends `text` in the dock's shown chat and waits for the stub's `nth` plain reply in its transcript and for the turn to end. */
async function say(panel: Panel, text: string, nth = 1): Promise<void> {
  const input = panel.getByTestId('assistant-input');
  await expect(input).toBeEnabled({ timeout: 15000 });
  await input.fill(text);
  await panel.getByTestId('assistant-send').click();
  await expect(panel.getByText('Stub reply.', { exact: true })).toHaveCount(nth, { timeout: 15000 });
  await expect(input).toBeEnabled({ timeout: 15000 });
}

/** The next read of the chat list (GET /assistant/conversations); arm it before what sends it. */
function chatListRead(page: Page) {
  return page.waitForResponse(
    (r) => r.request().method() === 'GET' && new URL(r.url()).pathname === '/api/v1/assistant/conversations' && r.ok(),
    { timeout: 15000 },
  );
}

/** The next read of the agent list (GET /assistant/agents); arm it before what sends it. */
function agentListRead(page: Page) {
  return page.waitForResponse(
    (r) => r.request().method() === 'GET' && new URL(r.url()).pathname === '/api/v1/assistant/agents' && r.ok(),
    { timeout: 15000 },
  );
}

/** The spec's admin as the loom helpers take a user: they read its id and token. */
function agentUser(): TestUser {
  return { ...specAdmin(), displayName: 'Assistant Dock', password: '' };
}

/** Every send's POST, whichever chat it goes to. */
const SENDS = '**/api/v1/assistant/conversations/*/messages';

/**
 * Holds the next send's POST at the network until `release`: the open chat shows its turn in flight
 * from the moment the message is drawn, so the chat reads as replying until then.
 */
async function holdSend(page: Page) {
  let reach = () => {};
  const reached = new Promise<void>((resolve) => (reach = resolve));
  let release = () => {};
  const released = new Promise<void>((resolve) => (release = resolve));
  await page.route(SENDS, async (route) => {
    if (route.request().method() !== 'POST') return route.fallback();
    reach();
    await released;
    await route.continue();
  });
  return { reached, release };
}

/** The measures of a who line, from the browser: whether it is one row, and whether its parts fit. */
async function whoRow(panel: Panel) {
  const who = panel.getByTestId('dock-who');
  const row = await who.evaluate((el) => {
    const style = getComputedStyle(el);
    return {
      scrollHeight: el.scrollHeight,
      clientHeight: el.clientHeight,
      height: el.getBoundingClientRect().height,
      // One line of text with the row's own padding; the line's height comes from its style.
      oneLine: parseFloat(style.lineHeight) + parseFloat(style.paddingTop) + parseFloat(style.paddingBottom),
    };
  });
  const name = await panel.getByTestId('dock-who-name').evaluate((el) => el.scrollWidth > el.clientWidth);
  const wordFits = await panel.getByTestId('dock-who-word').evaluate((el) => el.scrollWidth <= el.clientWidth);
  return { ...row, nameTruncated: name, wordFits };
}

test.describe('AI assistant: the dock with two agents', () => {
  test.beforeAll(async ({ request }) => {
    const suffix = randomUUID().slice(0, 8);
    admin = await createAssistantAdmin(request, getAdminToken(), `e2e-asst-dock-${suffix}@test.local`, `Assistant Dock ${suffix}`);
    await setAssistantEnabled(request, getAdminToken(), true);
  });

  test.afterEach(async ({ request }) => {
    // A test that failed or timed out early leaves neither the reply hold armed nor a held reply for the next one:
    // after a timeout the test's own finally may never run, and this hook still does.
    // Each step runs whether or not the one before it failed, and a stub failure is thrown once the projects are gone.
    const failures: unknown[] = [];
    await resetStub(request).catch((e: unknown) => {
      failures.push(e);
    });
    await releaseStubRuns(request).catch((e: unknown) => {
      failures.push(e);
    });
    for (const key of itemProjects.splice(0)) await api.deleteProject(request, specAdmin().token, key).catch(() => {});
    if (failures.length > 0) throw failures[0];
  });

  test.afterAll(async ({ request }) => {
    await setAssistantEnabled(request, getAdminToken(), false);
  });

  test('+ starts a chat with the second agent, and its turn carries the agent\'s tool set and instructions', async ({ page, request }) => {
    await freshChat(request);
    const a = await itemIn(request, 'Read by an agent');
    const key = readerKey();
    await makeReader(request, key);
    try {
      await resetStub(request);
      await page.goto(a.url);
      const panel = await openPanel(page);
      const tabs = tabsOf(panel);
      await expect(tabs.assistant).toHaveAttribute('aria-pressed', 'true');

      await tabs.plus.click();
      const menu = page.getByRole('menu', { name: 'Agents to chat with', exact: true });
      const reader = menu.getByRole('menuitem', { name: /^Reader/ });
      await expect(reader).toContainText('Reads and explains');
      await reader.click();

      await expect(tabs.reader).toHaveAttribute('aria-pressed', 'true');
      await expect(tabs.assistant).toHaveAttribute('aria-pressed', 'false');
      await expect(panel.getByTestId('assistant-input')).toHaveAttribute('placeholder', 'Message Reader…');
      await expect(panel.getByText('Start a chat with Reader.', { exact: true })).toBeVisible();
      // A draft has no chat yet, so no close control, and the Reader is no longer on offer once it has one.
      await expect(tabs.closeReader).toHaveCount(0);

      await say(panel, 'hello reader');
      const readerTurns = async () =>
        (await stubTurns(request)).filter((t) => t.key_email === specAdmin().email && t.toolset === 'reader');
      await expect.poll(async () => (await readerTurns()).length, { timeout: 10000 }).toBe(1);
      const [turn] = await readerTurns();
      expect(turn.system_prompt).toContain(READER.marker);
      expect(turn.system_prompt).toContain('You are Reader,');
      expect(turn.started).toBe(true);

      await expect(tabs.closeReader).toBeVisible();
      // The Reader is off the + menu now it has a chat; the built-in Designer stays on offer (ADEVT-877).
      await expectPlusOffers(panel, { present: ['Designer'], absent: [READER.name] });
    } finally {
      await api.deleteAssistantAgent(request, getAdminToken(), key);
    }
  });

  test('a + pick with the keyboard leaves focus on the chat it starts', async ({ page, request }) => {
    await freshChat(request);
    const a = await itemIn(request, 'Keyboard pick');
    const key = readerKey();
    await makeReader(request, key);
    try {
      await page.goto(a.url);
      const panel = await openPanel(page);
      const tabs = tabsOf(panel);
      await expect(tabs.assistant).toHaveAttribute('aria-pressed', 'true');

      await tabs.plus.focus();
      await page.keyboard.press('Enter');
      // The menu goes by name and opens on its first item, the built-in Designer; the arrow key moves on to the built-in Planner, then the Reader.
      const menu = page.getByRole('menu', { name: 'Agents to chat with', exact: true });
      await expect(menu.getByRole('menuitem', { name: /^Designer/ })).toBeFocused();
      await page.keyboard.press('ArrowDown');
      await expect(menu.getByRole('menuitem', { name: /^Planner/ })).toBeFocused();
      await page.keyboard.press('ArrowDown');
      await expect(menu.getByRole('menuitem', { name: /^Reader/ })).toBeFocused();
      await page.keyboard.press('Enter');

      // The pick takes the Reader off the + menu, which still offers the built-in Designer; focus lands on the tab the pick chose.
      await expect(tabs.reader).toHaveAttribute('aria-pressed', 'true');
      await expect(tabs.reader).toBeFocused();
      await expectPlusOffers(panel, { present: ['Designer'], absent: [READER.name] });
    } finally {
      await api.deleteAssistantAgent(request, getAdminToken(), key);
    }
  });

  test("an item's two chats are two tabs with their own transcripts and markers", async ({ page, request }) => {
    test.setTimeout(120_000);
    await freshChat(request);
    const a = await itemIn(request, 'Two chats');
    const key = readerKey();
    await makeReader(request, key);
    try {
      await page.goto(a.url);
      const panel = await openPanel(page);
      const tabs = tabsOf(panel);
      const userMessages = panel.getByTestId('assistant-user-message');

      await say(panel, 'about a');
      await startReader(page, panel);
      await say(panel, 'about b');
      await expect(userMessages).toHaveText(['about b']);
      await tabs.assistant.click();
      await expect(tabs.assistant).toHaveAttribute('aria-pressed', 'true');
      await expect(userMessages).toHaveText(['about a']);
      await expect(panel.getByTestId('assistant-input')).toHaveAttribute('placeholder', 'Ask about Weaver, or ask for a change…');
      await tabs.reader.click();
      await expect(userMessages).toHaveText(['about b']);
      await expect(panel.getByTestId('assistant-input')).toHaveAttribute('placeholder', 'Message Reader…');

      // A marker reaches a tab that doesn't show: the Assistant's chat asks for approval, and the Reader's
      // is shown. The list of chats is polled every 5 s while a chat is busy, so the marker can take that long.
      await tabs.assistant.click();
      const input = panel.getByTestId('assistant-input');
      await input.fill('close this');
      await panel.getByTestId('assistant-send').click();
      await expect(panel.getByTestId('assistant-approval')).toBeVisible({ timeout: 15000 });
      await tabs.reader.click();
      await expect(tabs.reader).toHaveAttribute('aria-pressed', 'true');
      await expect(userMessages).toHaveText(['about b']);
      await expect(tabs.assistant).toHaveAccessibleDescription('Waiting for your approval', { timeout: 15000 });
      await expect(tabs.reader).not.toHaveAccessibleDescription('Waiting for your approval');

      // Back on the Assistant's tab, the approval is still there to answer.
      await tabs.assistant.click();
      const approval = panel.getByTestId('assistant-approval');
      await expect(approval).toBeVisible();
      await approval.getByRole('button', { name: 'Deny', exact: true }).click();
      await expect(panel.getByText('OK, left it.', { exact: true })).toBeVisible({ timeout: 15000 });
    } finally {
      await api.deleteAssistantAgent(request, getAdminToken(), key);
    }
  });

  test('a reply that ends behind another tab marks its tab New reply, until the tab is chosen', async ({ page, request }) => {
    test.setTimeout(120_000);
    await freshChat(request);
    const a = await itemIn(request, 'Replies behind a tab');
    const key = readerKey();
    await makeReader(request, key);
    try {
      await page.goto(a.url);
      const panel = await openPanel(page);
      const tabs = tabsOf(panel);
      await say(panel, 'about a');
      await startReader(page, panel);
      await say(panel, 'read it');

      // The stub holds the Assistant's next reply, so its turn is still under way once the Reader's tab is chosen.
      await tabs.assistant.click();
      await expect(tabs.assistant).toHaveAttribute('aria-pressed', 'true');
      await holdStubReply(request);
      await panel.getByTestId('assistant-input').fill('a slow one');
      await panel.getByTestId('assistant-send').click();
      await expect(panel.getByTestId('assistant-user-message')).toHaveText(['about a', 'a slow one']);
      await tabs.reader.click();
      await expect(tabs.reader).toHaveAttribute('aria-pressed', 'true');
      // The chat list is polled every 5 s while a chat is busy: it shows the turn under way, then its reply as new.
      await expect(tabs.assistant).toHaveAccessibleDescription('Replying', { timeout: 15000 });
      // The chat reads as busy once the API has the turn, which can be before the stub has reached the hold.
      await expect.poll(() => releaseStubRuns(request), { timeout: 15000 }).toBe(1);
      await expect(tabs.assistant).toHaveAccessibleDescription('New reply', { timeout: 15000 });
      await expect(tabs.reader).not.toHaveAccessibleDescription('New reply');

      // Choosing the tab shows the reply and clears its marker.
      await tabs.assistant.click();
      await expect(tabs.assistant).toHaveAttribute('aria-pressed', 'true');
      await expect(panel.getByText('Stub reply.', { exact: true })).toHaveCount(2, { timeout: 15000 });
      await expect(tabs.assistant).not.toHaveAccessibleDescription('New reply');
    } finally {
      await api.deleteAssistantAgent(request, getAdminToken(), key);
    }
  });

  test('an item left before the chat list answers is never asked for its chat', async ({ page, request }) => {
    test.setTimeout(60_000);
    await freshChat(request);
    const a = await itemIn(request, 'Left at once');
    // The page's first chat list read is held, then fails: a visit with no list asks the server for the item's
    // chat, which reopens a closed one, so the ask must not outlive the visit.
    const isList = (url: URL) => url.pathname === '/api/v1/assistant/conversations';
    let arrived!: () => void;
    const listArrived = new Promise<void>((resolve) => (arrived = resolve));
    let release!: () => void;
    const released = new Promise<void>((resolve) => (release = resolve));
    await page.route(isList, async (route) => {
      if (route.request().method() !== 'GET') return route.fallback();
      arrived();
      await released;
      await route.fulfill({ status: 500, contentType: 'application/json', body: '{"error":{"code":"internal","message":"x"}}' });
    });
    const asked: string[] = [];
    page.on('request', (r) => {
      if (r.method() === 'POST' && new URL(r.url()).pathname === '/api/v1/assistant/conversations/items/open') asked.push(r.url());
    });
    try {
      await page.goto(a.url);
      await listArrived;
      // Leave inside the app, so the page that made the visit is still the one that hears the list's answer.
      await page.getByRole('link', { name: 'Inbox', exact: true }).click();
      await expect(page).toHaveURL(/\/user\/inbox$/);
      const failed = page.waitForResponse((r) => isList(new URL(r.url())) && r.status() === 500);
      release();
      await failed;
      await page.waitForTimeout(2000);
      expect(asked).toEqual([]);
    } finally {
      release();
      await page.unroute(isList);
    }
  });

  test('the item keeps the chat last chosen on it', async ({ page, request }) => {
    test.setTimeout(120_000);
    await freshChat(request);
    const a = await itemIn(request, 'Keeps its chat');
    const b = await itemIn(request, 'Another item', a.key);
    const fresh = await itemIn(request, 'A fresh item', a.key);
    const key = readerKey();
    await makeReader(request, key);
    try {
      // Another item with a chat of its own, so the dock's list offers it.
      await page.goto(b.url);
      const panel = await openPanel(page);
      const tabs = tabsOf(panel);
      await say(panel, 'about b');

      // The open dock is saved in the background; wait for it, so the next page load comes back open.
      await expect.poll(() => api.getPreference(request, specAdmin().token, 'dock_open'), { timeout: 10000 }).toBe(true);
      await page.goto(a.url);
      await expect(panel).toBeVisible({ timeout: 15000 });
      await expect(panel.getByTestId('dock-top-line')).toHaveText(`${a.displayId} Keeps its chat`);
      await say(panel, 'about a');
      await startReader(page, panel);
      await say(panel, 'read it');
      await expect(tabs.reader).toHaveAttribute('aria-pressed', 'true');

      // Another item and back: the Reader is still the chosen chat.
      await pick(panel, b.displayId);
      await expect(panel.getByTestId('dock-top-line')).toHaveText(`${b.displayId} Another item`);
      await expect(tabs.assistant).toHaveAttribute('aria-pressed', 'true');
      await pick(panel, a.displayId);
      await expect(tabs.reader).toHaveAttribute('aria-pressed', 'true');
      await expect(tabs.assistant).toHaveAttribute('aria-pressed', 'false');

      // An item with no chat shows the Assistant's tab, as today.
      const freshListed = chatListRead(page);
      await page.goto(fresh.url);
      await freshListed;
      await expect(panel.getByTestId('dock-top-line')).toHaveText(`${fresh.displayId} A fresh item`, { timeout: 15000 });
      await expect(tabs.assistant).toHaveAttribute('aria-pressed', 'true');
      await expect(tabs.reader).toHaveCount(0);
    } finally {
      await api.deleteAssistantAgent(request, getAdminToken(), key);
    }
  });

  test('the item keeps the chat last chosen on it across a reload', async ({ page, request }) => {
    test.setTimeout(120_000);
    await freshChat(request);
    const a = await itemIn(request, 'Keeps its chat');
    const key = readerKey();
    await makeReader(request, key);
    try {
      await page.goto(a.url);
      const panel = await openPanel(page);
      const tabs = tabsOf(panel);
      await say(panel, 'about a');
      await startReader(page, panel);
      await say(panel, 'read it');
      await expect(tabs.reader).toHaveAttribute('aria-pressed', 'true');

      // The reload comes back with the dock open: the save is stored before the reload, and the new page reads it.
      await expect.poll(() => api.getPreference(request, specAdmin().token, 'dock_open'), { timeout: 10000 }).toBe(true);
      const prefs = await reloadReadingPreferences(page);
      expect(prefs.find((p) => p.key === 'dock_open')?.value).toBe(true);
      await expect(panel).toBeVisible({ timeout: 15000 });
      await expect(tabs.reader).toHaveAttribute('aria-pressed', 'true', { timeout: 15000 });
      await expect(tabs.assistant).toHaveAttribute('aria-pressed', 'false');
    } finally {
      await api.deleteAssistantAgent(request, getAdminToken(), key);
    }
  });

  test("a reload of an item whose only open chat is the Reader's shows it, and leaves the Assistant's closed", async ({ page, request }) => {
    test.setTimeout(120_000);
    await freshChat(request);
    const a = await itemIn(request, 'Only the Reader');
    const key = readerKey();
    await makeReader(request, key);
    try {
      await page.goto(a.url);
      const panel = await openPanel(page);
      const tabs = tabsOf(panel);
      await say(panel, 'about a');
      await startReader(page, panel);
      await say(panel, 'read it');
      await tabs.assistant.click();
      await expect(tabs.assistant).toHaveAttribute('aria-pressed', 'true');
      await expect(panel.getByTestId('assistant-user-message')).toHaveText(['about a']);
      await panel.getByRole('button', { name: 'Close the Assistant chat', exact: true }).click();
      await expect(tabs.reader).toHaveAttribute('aria-pressed', 'true');

      await expect.poll(() => api.getPreference(request, specAdmin().token, 'dock_open'), { timeout: 10000 }).toBe(true);
      const prefs = await reloadReadingPreferences(page);
      expect(prefs.find((p) => p.key === 'dock_open')?.value).toBe(true);
      await expect(panel).toBeVisible({ timeout: 15000 });
      await expect(tabs.reader).toHaveAttribute('aria-pressed', 'true', { timeout: 15000 });
      await expect(tabs.assistant).toHaveAttribute('aria-pressed', 'false');
      await expect(panel.getByTestId('assistant-user-message')).toHaveText(['read it']);

      // The reload did not reopen the Assistant's chat behind the Reader's.
      const res = await request.get(`${BASE_URL}/api/v1/assistant/conversations`, { headers: { Authorization: `Bearer ${specAdmin().token}` } });
      expect(res.ok(), await res.text()).toBe(true);
      const onItem = ((await res.json()).data as { kind: string; item?: { display_id: string }; agent: { key: string } }[]).filter(
        (t) => t.kind === 'item' && t.item?.display_id === a.displayId,
      );
      expect(onItem.map((t) => t.agent.key)).toEqual([key]);
    } finally {
      await api.deleteAssistantAgent(request, getAdminToken(), key);
    }
  });

  test('closing a tab leaves the other chat, and the list row closes both', async ({ page, request }) => {
    await freshChat(request);
    const a = await itemIn(request, 'Closes a tab');
    const key = readerKey();
    await makeReader(request, key);
    try {
      await page.goto(a.url);
      const panel = await openPanel(page);
      const tabs = tabsOf(panel);
      await say(panel, 'about a');
      await startReader(page, panel);
      await say(panel, 'about b');

      // The Reader tab's close control closes its chat alone.
      await tabs.closeReader.click();
      await expect(tabs.reader).toHaveCount(0);
      await expect(tabs.assistant).toHaveAttribute('aria-pressed', 'true');
      await expect(panel.getByTestId('assistant-user-message')).toHaveText(['about a']);
      await expectPlusOffers(panel, { present: [READER.name] });

      // The Reader again: + reopens its chat with its history, and the item's row in the list shows a mark
      // per chat and closes both.
      await startReader(page, panel);
      // The first message reopens the Reader's closed chat, so its history shows with the new reply.
      await say(panel, 'about b again', 2);
      await expect(panel.getByTestId('assistant-user-message')).toHaveText(['about b', 'about b again']);
      const list = await openList(panel);
      const itemRow = row(list, a.displayId);
      await expect(itemRow.getByTestId('dock-chat-mark')).toHaveCount(2);
      await expect(itemRow.getByText('Reader', { exact: true })).toBeAttached();
      await list.getByRole('button', { name: `Close the ${a.displayId} chats`, exact: true }).click();
      await expect(row(list, a.displayId)).toHaveCount(0);
      // The dock has no chat to show now: it falls back to General, which has no tab row.
      await expect(panel.getByTestId('dock-top-line')).toHaveText('General');
      await expect(tabs.group).toHaveCount(0);
      // The item's page offers the Assistant again, and the Reader's chat stays closed.
      await expect.poll(() => api.getPreference(request, specAdmin().token, 'dock_open'), { timeout: 10000 }).toBe(true);
      const listed = chatListRead(page);
      await page.goto(a.url);
      await listed;
      await expect(tabs.assistant).toHaveAttribute('aria-pressed', 'true', { timeout: 15000 });
      await expect(tabs.reader).toHaveCount(0);
      await expect(tabs.closeReader).toHaveCount(0);
      // The visit may open the Assistant's chat; the Reader's stays closed.
      const res = await request.get(`${BASE_URL}/api/v1/assistant/conversations`, { headers: { Authorization: `Bearer ${specAdmin().token}` } });
      expect(res.ok(), await res.text()).toBe(true);
      const onItem = ((await res.json()).data as { kind: string; item?: { display_id: string }; agent: { key: string } }[]).filter(
        (t) => t.kind === 'item' && t.item?.display_id === a.displayId,
      );
      expect(onItem.map((t) => t.agent.key)).not.toContain(key);
    } finally {
      await api.deleteAssistantAgent(request, getAdminToken(), key);
    }
  });

  test("closing a custom agent's busy chat from its tab names that agent in the dialog", async ({ page, request }) => {
    await freshChat(request);
    const a = await itemIn(request, 'Busy Reader');
    const key = readerKey();
    await makeReader(request, key);
    await withCleanup(
      'busy Reader close',
      async () => {
        await page.goto(a.url);
        const panel = await openPanel(page);
        const tabs = tabsOf(panel);
        await startReader(page, panel);
        await say(panel, 'hello reader');

        // The stub holds the Reader's next reply, so its chat is busy when its tab's close control is pressed.
        await holdStubReply(request);
        await panel.getByTestId('assistant-input').fill('a slow one');
        await panel.getByTestId('assistant-send').click();
        await expect(panel.getByTestId('assistant-user-message')).toHaveText(['hello reader', 'a slow one']);
        await tabs.closeReader.click();

        const dialog = page.getByRole('dialog');
        await expect(dialog.getByRole('heading', { name: 'Stop and close?', exact: true })).toBeVisible();
        // The agent's own name, not the Assistant's: the text interpolates the busy chat's agent.
        await expect(
          dialog.getByText(`${READER.name} is still working in this chat. Closing it stops the reply; the history is kept.`, { exact: true }),
        ).toBeVisible();
        await dialog.getByRole('button', { name: 'Stop and close', exact: true }).click();
        await expect(dialog).toHaveCount(0);
        await expect(tabs.reader).toHaveCount(0);
      },
      async () => {
        await releaseStubRuns(request);
        await api.deleteAssistantAgent(request, getAdminToken(), key);
      },
    );
  });

  test('deleting the agent removes its tab and the dock falls back', async ({ page, request }) => {
    await freshChat(request);
    const a = await itemIn(request, 'Loses its agent');
    const key = readerKey();
    await makeReader(request, key);
    try {
      await page.goto(a.url);
      const panel = await openPanel(page);
      const tabs = tabsOf(panel);
      await say(panel, 'about a');
      await startReader(page, panel);
      await say(panel, 'about b');
      await expect(tabs.reader).toHaveAttribute('aria-pressed', 'true');

      await api.deleteAssistantAgent(request, getAdminToken(), key);

      // Picking the item's row reads the chats again: the deleted agent's chat is gone with it.
      const list = await openList(panel);
      const listed = chatListRead(page);
      await row(list, a.displayId).click();
      await listed;
      await expect(tabs.reader).toHaveCount(0);
      await expect(tabs.assistant).toHaveAttribute('aria-pressed', 'true');
      await expect(panel.getByTestId('assistant-user-message')).toHaveText(['about a']);
      await expect(panel.getByTestId('assistant-error')).toHaveCount(0);
      await expect(panel.getByRole('alert')).toHaveCount(0);
    } finally {
      await api.deleteAssistantAgent(request, getAdminToken(), key);
    }
  });

  test("an admin's dock offers the Designer and the Planner beside the Assistant", async ({ page, request }) => {
    await freshChat(request);
    const a = await itemIn(request, 'Assistant only');

    // The tab row and the + are decided by the agent list and the chat list: wait for both answers first.
    const chatsRead = chatListRead(page);
    await page.goto(a.url);
    const agentsRead = agentListRead(page);
    const panel = await openPanel(page);
    await agentsRead;
    await chatsRead;
    const tabs = tabsOf(panel);
    await expect(tabs.assistant).toHaveAttribute('aria-pressed', 'true');
    await expect(tabs.agent).toBeVisible();
    // The built-in Designer and Planner are always on offer, so the row has the + beside the Assistant and loom's Agent tab.
    await expect(tabs.group.getByRole('button')).toHaveCount(3);
    await expectPlusOffers(panel, { present: ['Designer', 'Planner'] });
    await expect(panel.getByTestId('assistant-input')).toHaveAttribute('placeholder', 'Ask about Weaver, or ask for a change…');
  });

  test('a chat that appears for another agent adds its tab and leaves the dock where it is', async ({ page, request }) => {
    await freshChat(request);
    const a = await itemIn(request, 'A run makes a chat');
    const key = readerKey();
    await makeReader(request, key);
    try {
      await page.goto(a.url);
      const panel = await openPanel(page);
      const tabs = tabsOf(panel);
      await say(panel, 'about a');
      await expect(tabs.assistant).toHaveAttribute('aria-pressed', 'true');
      await expect(tabs.reader).toHaveCount(0);

      // A chat made for the Reader behind the dock's back, as a run's will be.
      const opened = await request.post(`${BASE_URL}/api/v1/assistant/conversations/items`, {
        headers: { Authorization: `Bearer ${specAdmin().token}` },
        data: { namespace: 'default', project_key: a.key, item_number: a.number, agent: key },
      });
      expect(opened.ok(), await opened.text()).toBe(true);

      // A send in the Assistant's chat reads the chat list again.
      await say(panel, 'more about a');
      await expect(tabs.reader).toBeVisible({ timeout: 15000 });
      await expect(tabs.assistant).toHaveAttribute('aria-pressed', 'true');
      await expect(tabs.reader).toHaveAttribute('aria-pressed', 'false');
      await expect(panel.getByTestId('assistant-user-message')).toHaveText(['about a', 'more about a']);
    } finally {
      await api.deleteAssistantAgent(request, getAdminToken(), key);
    }
  });

  test("the top of the dock names the open chat's agent and follows the tab", async ({ page, request }) => {
    test.setTimeout(120_000);
    await freshChat(request);
    const project = await itemIn(request, 'Who is it with');
    const { item } = await setUpAgentItem(request, agentUser(), { key: project.key });
    await startAgentAndWait(request, agentUser(), project.key, item.item_number);
    const loom = await loomSessionId(request, agentUser(), project.key, item.item_number);
    try {
      await page.goto(`/d/projects/${project.key}/items/${item.item_number}`);
      const panel = await openPanel(page);
      const tabs = tabsOf(panel);
      const who = panel.getByTestId('dock-who');
      const name = panel.getByTestId('dock-who-name');
      const word = panel.getByTestId('dock-who-word');
      const dot = who.locator('[data-agent-meaning]');

      // An Assistant chat at rest: the name alone, no word and no dot.
      await say(panel, 'about it');
      await expect(who).toHaveText('Assistant');
      await expect(dot).toHaveCount(0);

      // A chat with the Designer: the tab chooses it, and the line follows.
      await tabs.plus.click();
      await page.getByRole('menu', { name: 'Agents to chat with', exact: true }).getByRole('menuitem', { name: /^Designer/ }).click();
      const designer = tabs.group.getByRole('button', { name: 'Designer', exact: true });
      await expect(designer).toHaveAttribute('aria-pressed', 'true');
      await expect(who).toHaveText('Designer');
      await say(panel, 'design it');

      await tabs.assistant.click();
      await expect(who).toHaveText('Assistant');
      await designer.click();
      await expect(who).toHaveText('Designer');

      // The loom tab: the session is not an agent of its own, so "Agent", and its word for a session that needs the user.
      await tabs.agent.click();
      await expect(name).toHaveText('Agent');
      await expect(word).toHaveText('Needs you');
      await expect(dot).toHaveAttribute('data-agent-meaning', 'answer');

      // While the Designer replies it reads "Replying", and at rest again once the turn ends.
      await designer.click();
      await expect(who).toHaveText('Designer');
      const send = await holdSend(page);
      await panel.getByTestId('assistant-input').fill('more');
      await panel.getByTestId('assistant-send').click();
      await send.reached;
      await expect(name).toHaveText('Designer');
      await expect(word).toHaveText('Replying');
      await expect(dot).toHaveAttribute('data-agent-meaning', 'working');
      send.release();
      await expect(panel.getByText('Stub reply.', { exact: true })).toHaveCount(2, { timeout: 15000 });
      await expect(who).toHaveText('Designer', { timeout: 15000 });
      await expect(dot).toHaveCount(0);
    } finally {
      await killStubSession(request, loom).catch(() => {});
    }
  });

  test('from a chat the expand button opens the workspace on that item, with the chat still open', async ({ page, request }) => {
    test.setTimeout(120_000);
    await freshChat(request);
    const a = await itemIn(request, 'Where the user is');
    const b = await itemIn(request, 'Where the chat is', a.key);
    // A Designer chat on b, made from b's page.
    await page.goto(b.url);
    const panel = await openPanel(page);
    await tabsOf(panel).plus.click();
    await page.getByRole('menu', { name: 'Agents to chat with', exact: true }).getByRole('menuitem', { name: /^Designer/ }).click();
    await expect(tabsOf(panel).group.getByRole('button', { name: 'Designer', exact: true })).toHaveAttribute('aria-pressed', 'true');
    await say(panel, 'design it');
    await expect.poll(() => api.getPreference(request, specAdmin().token, 'dock_open'), { timeout: 10000 }).toBe(true);

    // The saved view is the agent's; picking b's chat from the list on a's page is a one-off override of it.
    await api.setPreference(request, specAdmin().token, 'dock_view', 'agent');
    await page.goto(a.url);
    await expect(panel).toBeVisible({ timeout: 15000 });
    await pick(panel, b.displayId);
    await expect(panel.getByTestId('dock-who')).toHaveText('Designer', { timeout: 15000 });
    expect(await api.getPreference(request, specAdmin().token, 'dock_view')).toBe('agent');

    // The button is on the chat's view; the click keeps that view, and the workspace shows b with the dock still open on its chat.
    await panel.getByTestId('agent-dock-expand').click();
    await expect(page).toHaveURL(new RegExp(`/user/agents/d/${b.displayId}$`));
    await expect(panel).toBeVisible({ timeout: 15000 });
    await expect(panel.getByTestId('dock-who')).toHaveText('Designer', { timeout: 15000 });
    await expect(panel.getByText('Stub reply.', { exact: true })).toHaveCount(1);
    await expect(panel.getByTestId('agent-dock-expand')).toHaveCount(0);
    await expect.poll(() => api.getPreference(request, specAdmin().token, 'dock_view'), { timeout: 10000 }).toBe('assistant');
  });

  test('from General it opens the bare workspace and General stays', async ({ page, request }) => {
    await freshChat(request);
    const a = await itemIn(request, 'Beside General');
    await page.goto(a.url);
    const panel = await openPanel(page);
    await (await openList(panel)).locator('[data-row-key="general"]').click();
    await expect(panel.getByTestId('dock-top-line')).toHaveText('General');

    await panel.getByTestId('agent-dock-expand').click();
    await expect(page).toHaveURL(/\/user\/agents$/);
    await expect(panel).toBeVisible({ timeout: 15000 });
    await expect(panel.getByTestId('dock-top-line')).toHaveText('General');
    await expect(panel.getByTestId('agent-dock-expand')).toHaveCount(0);
  });

  test('General can be kept', async ({ page, request }) => {
    await freshChat(request);
    const a = await itemIn(request, 'Beside kept General');
    const b = await itemIn(request, 'Opened while General is kept', a.key);
    await page.goto(a.url);
    const panel = await openPanel(page);
    await (await openList(panel)).locator('[data-row-key="general"]').click();
    await expect(panel.getByTestId('dock-top-line')).toHaveText('General');
    const keep = panel.getByTestId('dock-keep');
    await keep.click();
    await expect(keep).toHaveAttribute('aria-pressed', 'true');

    // An item's page: General stays, and with no item kept there is nothing to compare, so no line.
    await goWithinApp(page, b.url);
    await expect(page).toHaveURL(new RegExp(`/items/${b.number}$`));
    await expect(page.getByText('Opened while General is kept', { exact: true }).first()).toBeVisible({ timeout: 15000 });
    await expect(panel.getByTestId('dock-top-line')).toHaveText('General');
    await expect(panel.getByTestId('dock-mismatch')).toHaveCount(0);
    await expect(panel.getByTestId('dock-elsewhere')).toHaveCount(0);
    await expect(keep).toHaveAttribute('aria-pressed', 'true');

    // Pressing it again turns it off and shows the page's item.
    await keep.click();
    await expect(keep).toHaveAttribute('aria-pressed', 'false');
    await expect(panel.getByTestId('dock-top-line')).toHaveText(new RegExp(`^${b.displayId}( |$)`), { timeout: 15000 });
  });

  test('a pin on a dock with nothing to show can still be turned off, and the dock follows the page again', async ({ page, request }) => {
    await freshChat(request);
    const a = await itemIn(request, 'Where the pin was set');
    const b = await itemIn(request, 'Opened while the pin is on', a.key);
    await page.goto(a.url);
    const panel = await openPanel(page);
    await (await openList(panel)).locator('[data-row-key="general"]').click();
    const keep = panel.getByTestId('dock-keep');
    await keep.click();
    await expect(keep).toHaveAttribute('aria-pressed', 'true');

    // The agent view with General kept and no agent to show: the dock shows the agents' text, and the pin stays drawn.
    await page.getByTestId('agent-dock-toggle').click();
    await expect(panel.getByTestId('dock-top-line')).toHaveText('Agents');
    await expect(keep).toBeVisible();
    await expect(keep).toHaveAttribute('aria-pressed', 'true');

    // The page is not followed.
    await goWithinApp(page, b.url);
    await expect(page.getByText('Opened while the pin is on', { exact: true }).first()).toBeVisible({ timeout: 15000 });
    await expect(panel.getByTestId('dock-top-line')).toHaveText('Agents');
    await expect(keep).toHaveAttribute('aria-pressed', 'true');

    // Pressing it turns it off, and the dock shows the page's item.
    await keep.click();
    await expect(keep).toHaveAttribute('aria-pressed', 'false');
    await expect(panel.getByTestId('dock-top-line')).toHaveText(new RegExp(`^${b.displayId}( |$)`), { timeout: 15000 });
  });

  test('at its narrowest the who line stays one row: a long name truncates and the word stays whole', async ({ page, request }) => {
    test.setTimeout(120_000);
    await freshChat(request);
    const a = await itemIn(request, 'Narrow who line');
    const key = readerKey();
    await api.createAssistantAgent(request, getAdminToken(), {
      key,
      name: 'Wonderfully Wide-Ranging Weather Watcher',
      description: 'A long name',
      icon: 'search',
      instructions: `Answer from what you read. ${READER.marker}`,
      tool_set: 'reader',
    });
    try {
      await page.goto(a.url);
      const panel = await openPanel(page);
      await tabsOf(panel).plus.click();
      await page.getByRole('menu', { name: 'Agents to chat with', exact: true }).getByRole('menuitem', { name: /^Wonderfully/ }).click();
      const who = panel.getByTestId('dock-who');
      await expect(who).toContainText('Wonderfully Wide-Ranging');

      // The chat exists once it has a message; a held send then makes it reply, so the line has a word as well as a name.
      await say(panel, 'hello');
      const send = await holdSend(page);
      await panel.getByTestId('assistant-input').fill('hello again');
      await panel.getByTestId('assistant-send').click();
      await send.reached;
      await expect(panel.getByTestId('dock-who-word')).toHaveText('Replying');

      const oneRow = async () => {
        const row = await whoRow(panel);
        expect(row.scrollHeight).toBe(row.clientHeight);
        expect(row.height).toBeLessThanOrEqual(row.oneLine);
        expect(row.wordFits).toBe(true);
        expect(row.nameTruncated).toBe(true);
        await expect(panel.getByTestId('dock-who-word')).toBeInViewport({ ratio: 1 });
      };

      // Drag the dock's left edge far to the right: it stops at its minimum width.
      const handle = page.getByRole('separator', { name: 'Resize the assistant and agents panel', exact: true });
      const box = (await handle.boundingBox())!;
      const y = box.y + box.height / 2;
      await page.mouse.move(box.x + box.width / 2, y);
      await page.mouse.down();
      await page.mouse.move(box.x + box.width / 2 + 600, y, { steps: 10 });
      await page.mouse.up();
      await expect.poll(async () => (await panel.boundingBox())!.width).toBeCloseTo(320, 0);
      await oneRow();

      // A phone's narrowest screen.
      await page.setViewportSize({ width: 320, height: 700 });
      await expect.poll(async () => (await panel.boundingBox())!.width).toBeLessThanOrEqual(320);
      await oneRow();
      send.release();
      await expect(panel.getByText('Stub reply.', { exact: true })).toHaveCount(2, { timeout: 15000 });
    } finally {
      await api.deleteAssistantAgent(request, getAdminToken(), key);
    }
  });

  test('an agent on the author set starts its process on author, with the approval rules', async ({ request }) => {
    await freshChat(request);
    const a = await itemIn(request, 'Written by an agent');
    const token = specAdmin().token;
    const headers = { Authorization: `Bearer ${token}` };
    const key = `author-${Date.now()}`;

    await api.createAssistantAgent(request, token, {
      key,
      name: 'Author',
      description: 'Writes specs and plans',
      icon: 'search',
      instructions: 'Write what you are asked. Marker 7c2e.',
      tool_set: 'author',
    });
    try {
      const res = await request.post(`${BASE_URL}/api/v1/assistant/conversations/items`, {
        headers,
        data: { namespace: 'default', project_key: a.key, item_number: a.number, agent: key },
      });
      expect(res.ok(), await res.text()).toBe(true);
      const chat = (await res.json()).data as { id: string };

      await resetStub(request);
      const sent = await request.post(`${BASE_URL}/api/v1/assistant/conversations/${chat.id}/messages`, { headers, data: { text: 'hello' } });
      expect(sent.status()).toBe(201);
      await expect.poll(async () => (await stubTurns(request)).filter((t) => t.conversation_id === chat.id).length, { timeout: 10000 }).toBe(1);
      const [turn] = (await stubTurns(request)).filter((t) => t.conversation_id === chat.id);
      expect(turn.toolset).toBe('author');
      expect(turn.started).toBe(true);
      expect(turn.system_prompt).toContain('You are Author,');
      expect(turn.system_prompt).toContain('Marker 7c2e.');
      // It asks before an upload or a comment, and has no delete tool.
      expect(turn.system_prompt).toContain('approval card');
      expect(turn.system_prompt).not.toContain('The `delete` tool asks every time');
    } finally {
      await api.deleteAssistantAgent(request, token, key);
    }
  });

  test('an agent made through the admin API gets its own chat on an item, and its process starts with its tool set and instructions', async ({ request }) => {
    await freshChat(request);
    const a = await itemIn(request, 'Read by an agent');
    const token = specAdmin().token;
    const headers = { Authorization: `Bearer ${token}` };
    const key = `reader-${Date.now()}`;
    const open = async (agent?: string) => {
      const res = await request.post(`${BASE_URL}/api/v1/assistant/conversations/items`, {
        headers,
        data: { namespace: 'default', project_key: a.key, item_number: a.number, ...(agent ? { agent } : {}) },
      });
      expect(res.ok(), await res.text()).toBe(true);
      return (await res.json()).data as { id: string; agent: { key: string; name: string; icon: string } };
    };

    await api.createAssistantAgent(request, token, {
      key,
      name: 'Reader',
      description: 'Reads and explains',
      icon: 'search',
      instructions: 'Answer from what you read. Marker 4b1f.',
      tool_set: 'reader',
    });
    try {
      const assistantChat = await open();
      const readerChat = await open(key);
      expect(readerChat.id).not.toBe(assistantChat.id);
      expect(readerChat.agent).toEqual({ key, name: 'Reader', icon: 'search' });

      await resetStub(request);
      const sent = await request.post(`${BASE_URL}/api/v1/assistant/conversations/${readerChat.id}/messages`, { headers, data: { text: 'hello' } });
      expect(sent.status()).toBe(201);
      await expect.poll(async () => (await stubTurns(request)).filter((t) => t.conversation_id === readerChat.id).length, { timeout: 10000 }).toBe(1);
      const [turn] = (await stubTurns(request)).filter((t) => t.conversation_id === readerChat.id);
      expect(turn.toolset).toBe('reader');
      expect(turn.started).toBe(true);
      expect(turn.system_prompt).toContain('You are Reader,');
      expect(turn.system_prompt).toContain('Marker 4b1f.');
      expect(turn.system_prompt).not.toContain('approval card');

      // The item's Assistant chat keeps the Assistant's own set and prompt beside the Reader's.
      await resetStub(request);
      const sentAssistant = await request.post(`${BASE_URL}/api/v1/assistant/conversations/${assistantChat.id}/messages`, {
        headers,
        data: { text: 'hello' },
      });
      expect(sentAssistant.status()).toBe(201);
      await expect
        .poll(async () => (await stubTurns(request)).filter((t) => t.conversation_id === assistantChat.id).length, { timeout: 10000 })
        .toBe(1);
      const [assistantTurn] = (await stubTurns(request)).filter((t) => t.conversation_id === assistantChat.id);
      expect(assistantTurn.toolset).toBe('assistant');
      expect(assistantTurn.system_prompt).toContain('You are Assistant,');
      expect(assistantTurn.system_prompt).toContain('The `delete` tool asks every time');
      expect(assistantTurn.system_prompt).not.toContain('Marker 4b1f.');

      const tabs = async () => {
        const res = await request.get(`${BASE_URL}/api/v1/assistant/conversations`, { headers });
        expect(res.ok(), await res.text()).toBe(true);
        return ((await res.json()).data as { kind: string; item?: { display_id: string }; agent: { key: string } }[]).filter(
          (t) => t.kind === 'item' && t.item?.display_id === a.displayId,
        );
      };
      expect((await tabs()).map((t) => t.agent.key).sort()).toEqual(['assistant', key].sort());

      await api.deleteAssistantAgent(request, token, key);
      expect((await tabs()).map((t) => t.agent.key)).toEqual(['assistant']);
    } finally {
      await api.deleteAssistantAgent(request, token, key);
    }
  });

  test('the stub refuses a turn on a tool set the runner does not run, before it checks for a key', async ({ request }) => {
    const conversation = randomUUID();
    const turnOn = (toolset: string) =>
      request.post(`${ASSISTANT_STUB_URL}/v1/conversations/${conversation}/turns`, {
        headers: { Authorization: `Bearer ${ASSISTANT_TOKEN}` },
        data: { text: 'hello', toolset },
      });
    const unknown = await turnOn('full');
    expect(unknown.status()).toBe(400);
    expect(await unknown.json()).toEqual({ error: 'unknown_toolset' });
    // A set the runner runs gets past that check, to the missing key, and so does none (it reads as assistant).
    for (const toolset of ['reader', '']) {
      const known = await turnOn(toolset);
      expect(known.status(), toolset).toBe(409);
      expect(await known.json(), toolset).toEqual({ error: 'key_required' });
    }
    expect((await stubTurns(request)).filter((t) => t.conversation_id === conversation)).toEqual([]);
  });
});
