import { randomUUID } from 'crypto';
import type { APIRequestContext, Locator, Page } from '@playwright/test';
import { test as base, expect, getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';
import { createAssistantAdmin, resetDock, resetStub, setAssistantEnabled, setStubScreen, stubTurns } from '../../lib/assistant';

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';

// The screens an assistant agent shows beside its chat (ADEVT-875): an agent with the author tool set calls
// show_screen (the assistant stub plays it for a message containing "show screen"), and the page draws the
// screen in a sandboxed frame over the item page, from the app sidebar to the dock. An agent is global, so
// playwright.config.ts runs the spec in its own project after the assistant chain; the spec makes its agent in
// beforeAll and runs as an admin of its own, since the assistant keeps its chats and the dock's state per user.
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

const AGENT_KEY = 'screen-tester';
const AGENT_NAME = 'Showman';

// The probe is a page's own script: it reports what the frame lets it do. `no-cors` makes the fetch resolve unless
// the policy blocks it, so a rejection proves the policy and not CORS (the same probe as agents-workspace-mockup.spec.ts).
const PROBE_PATH = '/api/v1/user/agent-sessions?probe=1';
const PROBE = `<p id="probe"></p><script>(async () => {
  const out = []
  try { localStorage.getItem('x'); out.push('storage=READABLE') } catch { out.push('storage=blocked') }
  try { void parent.document.title; out.push('parent=READABLE') } catch { out.push('parent=blocked') }
  try { await fetch(PROBE_URL, { mode: 'no-cors' }); out.push('fetch=ALLOWED') } catch { out.push('fetch=blocked') }
  document.getElementById('probe').textContent = out.join(' ')
})()</script>`.replace('PROBE_URL', JSON.stringify(`${BASE_URL}${PROBE_PATH}`));
const fullPage = (heading: string) =>
  `<!DOCTYPE html><html><head><title>t</title></head><body><h2>${heading}</h2><p>"quoted" &amp; </p><!-- </iframe> -->${PROBE}</body></html>`;
const fragment = (heading: string) => `<h2>${heading}</h2>${PROBE}`;
const BLOCKED = 'storage=blocked parent=blocked fetch=blocked';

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
async function newItem(request: APIRequestContext, title: string) {
  const key = projectKey();
  await api.createProject(request, specAdmin().token, key, `Screens ${key}`);
  itemProjects.push(key);
  const item = await api.createWorkItem(request, specAdmin().token, key, { title, type: 'task' });
  return { key, title, number: item.item_number, url: `/d/projects/${key}/items/${item.item_number}` };
}

/** The next read of a chat's screen list (GET /assistant/conversations/:id/screens); arm it before what sends it. */
function screenListRead(page: Page) {
  return page.waitForResponse(
    (r) => r.request().method() === 'GET' && /\/assistant\/conversations\/[^/]+\/screens$/.test(new URL(r.url()).pathname) && r.ok(),
    { timeout: 15000 },
  );
}

/** An item opened with the dock open on the Showman's chat, started from the tab row's + button. */
async function openAgentChat(page: Page, request: APIRequestContext, title: string) {
  await freshChat(request);
  const item = await newItem(request, title);
  await resetStub(request);
  await page.goto(item.url);
  await page.getByTestId('assistant-toggle').click();
  const dock = page.getByTestId('dock');
  await expect(dock).toBeVisible();
  const tabs = dock.getByTestId('dock-tabs');
  await tabs.getByRole('button', { name: 'Chat with another agent', exact: true }).click();
  await page.getByRole('menu', { name: 'Agents to chat with', exact: true }).getByRole('menuitem', { name: new RegExp(`^${AGENT_NAME}`) }).click();
  await expect(tabs.getByRole('button', { name: AGENT_NAME, exact: true })).toHaveAttribute('aria-pressed', 'true');
  return { item, dock };
}

/** Sends `text` in the dock's chat and waits for the turn to end. */
async function send(dock: Locator, text: string): Promise<void> {
  const input = dock.getByTestId('assistant-input');
  await expect(input).toBeEnabled({ timeout: 15000 });
  if (text !== '') await input.fill(text);
  await dock.getByTestId('assistant-send').click();
  await expect(input).toBeEnabled({ timeout: 20000 });
}

const regionOf = (page: Page) => page.getByRole('complementary', { name: 'Screen', exact: true });
const frameOf = (page: Page) => page.frameLocator('iframe[data-testid="screen-frame"]');
const screenButton = (dock: Locator) => dock.getByTestId('screen-button');

/** True when the element at the centre of `target` is inside the element with the test ID `id`. */
function coveredBy(target: Locator, id: string): Promise<boolean> {
  return target.evaluate((el, testId) => {
    const r = el.getBoundingClientRect();
    const top = document.elementFromPoint(r.left + r.width / 2, r.top + r.height / 2);
    return top?.closest(`[data-testid="${testId}"]`) != null;
  }, id);
}

const edges = (l: Locator) =>
  l.evaluate((el) => {
    const r = el.getBoundingClientRect();
    return { left: Math.round(r.left), right: Math.round(r.right), top: Math.round(r.top), bottom: Math.round(r.bottom) };
  });

test.describe('AI assistant: screens an agent shows', () => {
  test.beforeAll(async ({ request }) => {
    const suffix = randomUUID().slice(0, 8);
    admin = await createAssistantAdmin(request, getAdminToken(), `e2e-asst-screens-${suffix}@test.local`, `Assistant Screens ${suffix}`);
    await setAssistantEnabled(request, getAdminToken(), true);
    await api.createAssistantAgent(request, getAdminToken(), {
      key: AGENT_KEY,
      name: AGENT_NAME,
      description: 'Shows screens',
      icon: 'search',
      instructions: 'Show a screen when a choice helps.',
      tool_set: 'author',
      unattended_rule: 'standard',
    });
  });

  test.afterEach(async ({ request }) => {
    for (const key of itemProjects.splice(0)) await api.deleteProject(request, specAdmin().token, key).catch(() => {});
  });

  test.afterAll(async ({ request }) => {
    await api.deleteAssistantAgent(request, getAdminToken(), AGENT_KEY).catch(() => {});
    await setAssistantEnabled(request, getAdminToken(), false);
  });

  test('a screen the agent shows opens beside the chat, over the page', async ({ page, request }) => {
    const { item, dock } = await openAgentChat(page, request, 'Under a screen');
    const title = page.getByText(item.title, { exact: true }).first();
    await expect(title).toBeVisible();
    expect(await coveredBy(title, 'screen-panel')).toBe(false);

    await send(dock, 'show screen');
    const region = regionOf(page);
    await expect(region).toBeVisible({ timeout: 15000 });
    await expect(region.getByTestId('screen-panel-header')).toHaveText('Screen 1 of 1 · Pick a layout');
    await expect(frameOf(page).getByText('A · Inside')).toBeVisible();
    // The chat stays beside it, and the page's title is under the panel.
    await expect(dock.getByTestId('assistant-input')).toBeVisible();
    await expect(dock.getByTestId('assistant-tool').filter({ hasText: 'Pick a layout' })).toBeVisible();
    expect(await coveredBy(title, 'screen-panel')).toBe(true);
    await expect(screenButton(dock)).toHaveText('Screen 1');
  });

  test('a screen is sandboxed and bound by the policy', async ({ page, request }) => {
    test.setTimeout(60_000);
    const { dock } = await openAgentChat(page, request, 'Sandboxed screens');
    const probed: string[] = [];
    page.on('request', (r) => {
      if (r.url().includes('probe=1')) probed.push(r.url());
    });

    // A full document, then a bare fragment: both are held to the same policy.
    await setStubScreen(request, { title: 'Full page', html: fullPage('A full page') });
    await send(dock, 'show screen');
    const frame = frameOf(page);
    await expect(frame.getByRole('heading', { name: 'A full page' })).toBeVisible({ timeout: 15000 });
    await expect(page.locator('iframe[data-testid="screen-frame"]')).toHaveAttribute('sandbox', 'allow-scripts');
    await expect(frame.locator('#probe')).toHaveText(BLOCKED, { timeout: 15000 });

    await setStubScreen(request, { title: 'A fragment', html: fragment('A fragment') });
    await send(dock, 'show screen');
    await expect(frame.getByRole('heading', { name: 'A fragment' })).toBeVisible({ timeout: 20000 });
    await expect(page.locator('iframe[data-testid="screen-frame"]')).toHaveAttribute('sandbox', 'allow-scripts');
    await expect(frame.locator('#probe')).toHaveText(BLOCKED, { timeout: 15000 });
    expect(probed).toEqual([]);
  });

  test('a pick rides with the next message, with no text, and stays on it in the transcript', async ({ page, request }) => {
    test.setTimeout(60_000);
    const { dock } = await openAgentChat(page, request, 'Picked from a screen');
    await send(dock, 'show screen');
    await expect(regionOf(page)).toBeVisible({ timeout: 15000 });

    await frameOf(page).getByText('B · Over').click();
    const chips = dock.getByTestId('assistant-pick-chip');
    await expect(chips).toHaveText(['Screen 1: B · Over']);
    await expect(dock.getByTestId('assistant-input')).toHaveValue('');
    await expect(dock.getByTestId('assistant-send')).toBeEnabled();

    // A send that fails keeps the pick held.
    await page.route('**/api/v1/assistant/conversations/*/messages', (route) =>
      route.request().method() === 'POST' ? route.fulfill({ status: 500, contentType: 'application/json', body: '{"error":"boom"}' }) : route.fallback(),
    );
    const turnsBefore = (await stubTurns(request)).length;
    await dock.getByTestId('assistant-send').click();
    await expect(dock.getByRole('alert')).toBeVisible();
    await expect(chips).toHaveText(['Screen 1: B · Over']);
    await page.unroute('**/api/v1/assistant/conversations/*/messages');
    expect((await stubTurns(request)).length).toBe(turnsBefore);

    await send(dock, '');
    const turns = (await stubTurns(request)).filter((t) => t.key_email === specAdmin().email && t.toolset === 'author');
    const last = turns[turns.length - 1];
    const block = last.text.slice(last.text.indexOf('[Weaver screen picks'), last.text.indexOf('[End screen picks]'));
    expect(block).toContain('- Screen 1 "Pick a layout": choice "b", text "B · Over"');
    await expect(chips).toHaveCount(0);
    await expect(dock.getByTestId('assistant-user-pick')).toHaveText(['Screen 1: B · Over']);
    // The pick stays on the message after a reload.
    await page.reload();
    await expect(dock.getByTestId('assistant-user-pick')).toHaveText(['Screen 1: B · Over']);
  });

  test('the pick a send carries, clicked again while the send is on its way, stays held for the next message', async ({ page, request }) => {
    test.setTimeout(60_000);
    const { dock } = await openAgentChat(page, request, 'Picked again during a send');
    await send(dock, 'show screen');
    await expect(regionOf(page)).toBeVisible({ timeout: 15000 });
    const pick = frameOf(page).getByText('B · Over');
    await pick.click();
    const chips = dock.getByTestId('assistant-pick-chip');
    await expect(chips).toHaveText(['Screen 1: B · Over']);

    // The send is held at the network until the same pick has been clicked again.
    let arrived!: () => void;
    const sendArrived = new Promise<void>((resolve) => (arrived = resolve));
    let release!: () => void;
    const released = new Promise<void>((resolve) => (release = resolve));
    const messages = '**/api/v1/assistant/conversations/*/messages';
    await page.route(messages, async (route) => {
      if (route.request().method() !== 'POST') return route.fallback();
      arrived();
      await released;
      await route.fallback();
    });
    try {
      const accepted = page.waitForResponse(
        (r) => r.request().method() === 'POST' && /\/assistant\/conversations\/[^/]+\/messages$/.test(new URL(r.url()).pathname),
      );
      await dock.getByTestId('assistant-send').click();
      await sendArrived;
      await pick.click();
      // The click is held beside the one on its way: it repeats a pick that is leaving, not one that stays.
      await expect(chips).toHaveText(['Screen 1: B · Over', 'Screen 1: B · Over']);
      release();
      expect((await accepted).status()).toBe(201);
    } finally {
      release();
      await page.unroute(messages);
    }

    // The accepted send took its pick; the second click waits for the next message.
    await expect(dock.getByTestId('assistant-user-pick')).toHaveText(['Screen 1: B · Over']);
    await expect(chips).toHaveText(['Screen 1: B · Over']);
    await expect(dock.getByTestId('assistant-input')).toBeEnabled({ timeout: 20000 });
  });

  test('show page, the Screen button, a second screen and a link', async ({ page, request }) => {
    test.setTimeout(60_000);
    const { item, dock } = await openAgentChat(page, request, 'Page and screens');
    await send(dock, 'show screen');
    const region = regionOf(page);
    await expect(region).toBeVisible({ timeout: 15000 });

    await region.getByRole('button', { name: 'Show page', exact: true }).click();
    await expect(region).toHaveCount(0);
    await expect(page.getByText(item.title, { exact: true }).first()).toBeVisible();

    await screenButton(dock).click();
    await expect(region).toBeVisible();
    await region.getByRole('button', { name: 'Show page', exact: true }).click();
    await expect(region).toHaveCount(0);

    // A second screen opens the panel again, at the newer one.
    await send(dock, 'show screen');
    await expect(region).toBeVisible({ timeout: 15000 });
    await expect(region.getByTestId('screen-panel-header')).toHaveText('Screen 2 of 2 · Pick a layout');
    await expect(screenButton(dock)).toHaveText('Screen 2');

    // A click on a link in the app's sidebar leaves the page, and the panel with it.
    await page.getByTestId('app-sidebar').getByRole('link', { name: 'Overview', exact: true }).click();
    await expect(region).toHaveCount(0);
    await expect(screenButton(dock)).toBeVisible();
  });

  test('new chat clears the screens and the picks', async ({ page, request }) => {
    test.setTimeout(60_000);
    const { dock } = await openAgentChat(page, request, 'A chat to clear');
    await send(dock, 'show screen');
    await expect(regionOf(page)).toBeVisible({ timeout: 15000 });
    await frameOf(page).getByText('A · Inside').click();
    await expect(dock.getByTestId('assistant-pick-chip')).toHaveCount(1);

    const listed = screenListRead(page);
    await dock.getByRole('button', { name: 'New chat', exact: true }).click();
    await listed;
    await expect(screenButton(dock)).toHaveCount(0);
    await expect(regionOf(page)).toHaveCount(0);
    await expect(dock.getByTestId('assistant-pick-chip')).toHaveCount(0);

    // The next screen after it opens the panel again, as screen 1.
    await send(dock, 'show screen');
    await expect(regionOf(page).getByTestId('screen-panel-header')).toHaveText('Screen 1 of 1 · Pick a layout', { timeout: 15000 });
  });

  test("the Assistant's chat on the same item has no Screen button and asks for no screens", async ({ page, request }) => {
    test.setTimeout(60_000);
    // The agent's chat on this item has shown a screen, so the item's dock has screens to ask for.
    const { item, dock } = await openAgentChat(page, request, 'Plain assistant');
    await send(dock, 'show screen');
    await expect(regionOf(page)).toBeVisible({ timeout: 15000 });

    // The item's Assistant chat, made through the API; a reload brings it into the dock's tab row.
    const made = await request.post(`${BASE_URL}/api/v1/assistant/conversations/items`, {
      headers: { Authorization: `Bearer ${specAdmin().token}` },
      data: { namespace: 'default', project_key: item.key, item_number: item.number },
    });
    expect(made.ok()).toBe(true);
    const assistantChat: string = (await made.json()).data.id;
    await page.reload();
    // The dock stays open over a reload.
    await expect(dock).toBeVisible();
    const tabs = dock.getByTestId('dock-tabs');
    await expect(tabs.getByRole('button', { name: AGENT_NAME, exact: true })).toBeVisible();
    // The agent's own chat still offers its screens.
    await tabs.getByRole('button', { name: AGENT_NAME, exact: true }).click();
    await expect(screenButton(dock)).toHaveText('Screen 1');

    const assistantScreenRequests: string[] = [];
    page.on('request', (r) => {
      const path = new URL(r.url()).pathname;
      if (path.includes(`/conversations/${assistantChat}/screens`)) assistantScreenRequests.push(path);
    });
    await tabs.getByRole('button', { name: 'Assistant', exact: true }).click();
    await expect(tabs.getByRole('button', { name: 'Assistant', exact: true })).toHaveAttribute('aria-pressed', 'true');
    await expect(dock.getByTestId('assistant-input')).toBeVisible();
    await expect(screenButton(dock)).toHaveCount(0);
    await expect(regionOf(page)).toHaveCount(0);
    await page.waitForTimeout(2000);
    expect(assistantScreenRequests).toEqual([]);
  });

  test('the panel fills the space between the sidebar and the dock, and a tall screen scrolls', async ({ page, request }) => {
    test.setTimeout(90_000);
    const { item, dock } = await openAgentChat(page, request, 'Layout');
    const tall = `<h2>Tall</h2>${'<p>A line of a tall screen.</p>'.repeat(120)}<p id="end">The end</p>`;
    await setStubScreen(request, { title: 'Tall', html: tall });
    await send(dock, 'show screen');
    const region = regionOf(page);
    await expect(region).toBeVisible({ timeout: 15000 });
    await expect(frameOf(page).locator('#end')).toBeAttached();

    const sidebar = page.getByTestId('app-sidebar');
    for (const size of [
      { width: 1440, height: 900 },
      { width: 1024, height: 768 },
    ]) {
      await page.setViewportSize(size);
      for (const collapsed of [false, true]) {
        // The sidebar's width follows the root font size, so the check is the panel's edges, never a pixel count.
        const toggle = page.getByRole('button', { name: collapsed ? 'Collapse sidebar' : 'Expand sidebar', exact: true });
        if (await toggle.isVisible()) await toggle.click();
        await expect(page.getByRole('button', { name: collapsed ? 'Expand sidebar' : 'Collapse sidebar', exact: true })).toBeVisible();
        // The sidebar animates its width, and the panel follows it.
        await expect
          .poll(async () => (await edges(region)).left - (await edges(sidebar)).right, { message: `panel left, ${size.width}px, collapsed ${collapsed}` })
          .toBe(0);
        const panel = await edges(region);
        expect(panel.right).toBe((await edges(dock)).left);
        expect(panel.top).toBeGreaterThanOrEqual((await edges(page.getByRole('navigation').first())).bottom - 1);
        expect(panel.bottom).toBe(size.height);
      }
    }

    // It is over the page's own panels (the item's properties) and, widened, over the dock too.
    await page.setViewportSize({ width: 1440, height: 900 });
    expect(await coveredBy(page.getByRole('complementary', { name: 'Properties', exact: true }), 'screen-panel')).toBe(true);
    expect(await coveredBy(dock.getByTestId('assistant-input'), 'screen-panel')).toBe(false);
    await region.getByRole('button', { name: 'Widen', exact: true }).click();
    expect(await coveredBy(dock.getByTestId('assistant-input'), 'screen-panel')).toBe(true);
    await region.getByRole('button', { name: 'Narrow', exact: true }).click();
    expect(await coveredBy(dock.getByTestId('assistant-input'), 'screen-panel')).toBe(false);

    // The frame's own column scrolls a tall screen.
    const scrolled = await frameOf(page).locator('div.main').evaluate((el) => {
      el.scrollTop = el.scrollHeight;
      return { scrollable: el.scrollHeight > el.clientHeight, top: el.scrollTop };
    });
    expect(scrolled.scrollable).toBe(true);
    expect(scrolled.top).toBeGreaterThan(0);

    // A page with a left nav of its own (the preferences' one stands in for the app sidebar) is met at that nav's edge.
    // The dock reopens by its saved state, and its list picks the item's chat without leaving the page.
    await expect.poll(() => api.getPreference(request, specAdmin().token, 'dock_open'), { timeout: 10000 }).toBe(true);
    await page.goto('/preferences');
    await expect(dock).toBeVisible({ timeout: 15000 });
    await dock.getByTestId('dock-top-line').click();
    await dock.getByTestId('dock-list').locator(`[data-row-key="default/${item.key}-1"]`).click();
    await dock.getByTestId('dock-tabs').getByRole('button', { name: AGENT_NAME, exact: true }).click();
    await screenButton(dock).click();
    await expect(region).toBeVisible();
    const prefsNav = page.locator('[data-app-sidebar]');
    await expect(prefsNav).toHaveCount(1);
    await expect
      .poll(async () => (await edges(region)).left - (await edges(prefsNav)).right, { message: 'panel left on the preferences page' })
      .toBe(0);
    expect((await edges(prefsNav)).right).toBeGreaterThan(0);
    expect((await edges(region)).right).toBe((await edges(dock)).left);
  });
});
