import { randomUUID } from 'crypto';
import type { APIRequestContext } from '@playwright/test';
import { test as base, expect, getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';
import { createLoggedInUser } from '../../lib/loom';
import { createAssistantAdmin, setAssistantEnabled, stubTurns, type StubTurn } from '../../lib/assistant';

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
 * Starts the spec's admin on an empty conversation with the panel closed, and
 * returns how many turns the stub has from them so far (a retry or repeat
 * reuses the admin).
 */
async function freshChat(request: APIRequestContext): Promise<number> {
  await setAssistantEnabled(request, getAdminToken(), true);
  const res = await request.delete(`${BASE_URL}/api/v1/assistant/conversation`, {
    headers: { Authorization: `Bearer ${specAdmin().token}` },
  });
  if (!res.ok()) throw new Error(`New chat failed (${res.status()}): ${await res.text()}`);
  await api.setPreference(request, specAdmin().token, 'assistant_open', false);
  await api.setPreference(request, specAdmin().token, 'assistant_width', 420);
  return (await adminTurns(request)).length;
}

/** The turns the stub received from the spec's admin, after the first `skip`. */
async function adminTurns(request: APIRequestContext, skip = 0): Promise<StubTurn[]> {
  return (await stubTurns(request)).filter((t) => t.key_email === specAdmin().email).slice(skip);
}

function projectKey(): string {
  return 'A' + randomUUID().replace(/[^a-f0-9]/g, '').slice(0, 4).toUpperCase();
}

test.describe('AI assistant (admin)', () => {
  test.beforeAll(async ({ request }) => {
    const suffix = randomUUID().slice(0, 8);
    admin = await createAssistantAdmin(request, getAdminToken(), `e2e-asst-admin-${suffix}@test.local`, `Assistant Admin ${suffix}`);
    await setAssistantEnabled(request, getAdminToken(), false);
  });

  test.afterAll(async ({ request }) => {
    await setAssistantEnabled(request, getAdminToken(), false);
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

  test('chat on a work item: the agent gets the page and acts as the admin after approval', async ({ page, request }) => {
    const token = specAdmin().token;
    const seen = await freshChat(request);
    const key = projectKey();
    await api.createProject(request, token, key, `Assistant ${key}`);
    const item = await api.createWorkItem(request, token, key, { title: 'Close me', type: 'task' });
    
    await page.goto(`/d/projects/${key}/items/${item.item_number}`);
    await page.getByTestId('assistant-toggle').click();
    const panel = page.getByTestId('assistant-panel');
    await expect(panel).toBeVisible();
    await expect(panel.getByTestId('assistant-context')).toContainText(`${key}-${item.item_number} · default`);

    await panel.getByTestId('assistant-input').fill('close this');
    await panel.getByRole('button', { name: 'Send', exact: true }).click();

    const approval = panel.getByTestId('assistant-approval');
    await expect(approval).toContainText('update_work_item: status → Done', { timeout: 15000 });
    await approval.getByRole('button', { name: 'Approve', exact: true }).click();
    await expect(panel.getByText('Done, closed it.', { exact: true })).toBeVisible({ timeout: 15000 });
    await expect(panel.getByTestId('assistant-user-message')).toHaveText('close this');

    const turns = await adminTurns(request, seen);
    expect(turns).toHaveLength(1);
    expect(turns[0].text.startsWith('[Weaver page context')).toBe(true);
    expect(turns[0].text).toContain(`${key}-${item.item_number}`);
    expect(turns[0].text.endsWith('close this')).toBe(true);
    expect(turns[0].namespace).toBe('default');
    expect(turns[0].key_email).toBe(specAdmin().email);
    expect(turns[0].system_prompt).not.toBe('');

    await page.reload();
    const reloaded = page.getByTestId('assistant-panel');
    await expect(reloaded).toBeVisible({ timeout: 10000 });
    await expect(reloaded.getByText('Done, closed it.', { exact: true })).toBeVisible({ timeout: 10000 });
    await expect(reloaded.getByTestId('assistant-user-message')).toHaveText('close this');
    await expect(reloaded.getByTestId('assistant-approval-resolved')).toContainText('Approved');
  });

  test('New chat clears the conversation', async ({ page, request }) => {
    const seen = await freshChat(request);
    await page.goto('/admin/integrations');
    await page.getByTestId('assistant-toggle').click();
    const panel = page.getByTestId('assistant-panel');
    await panel.getByTestId('assistant-input').fill('hello there');
    await panel.getByRole('button', { name: 'Send', exact: true }).click();
    await expect(panel.getByText('Stub reply.', { exact: true })).toBeVisible({ timeout: 15000 });
    await expect.poll(async () => (await adminTurns(request, seen))[0]?.resume_session_id ?? null).toBe('');

    await panel.getByRole('button', { name: 'New chat', exact: true }).click();
    await expect(panel.getByTestId('assistant-user-message')).toHaveCount(0, { timeout: 10000 });
    await expect(panel.getByText('Stub reply.', { exact: true })).toHaveCount(0);

    await panel.getByTestId('assistant-input').fill('second chat');
    await panel.getByRole('button', { name: 'Send', exact: true }).click();
    await expect(panel.getByText('Stub reply.', { exact: true })).toBeVisible({ timeout: 15000 });
    await expect(panel.getByTestId('assistant-user-message')).toHaveText('second chat');
    const turns = await adminTurns(request, seen);
    expect(turns).toHaveLength(2);
    expect(turns[1].resume_session_id).toBe('');
  });

  test('a long conversation loads its earlier messages', async ({ page, request }) => {
    await freshChat(request);
    const headers = { Authorization: `Bearer ${specAdmin().token}` };
    // Each stub turn stores three messages (yours, a tool card, the reply): 18 turns pass one page of 50.
    for (let i = 1; i <= 18; i++) {
      const res = await request.post(`${BASE_URL}/api/v1/assistant/conversation/messages`, { headers, data: { text: `message ${i}` } });
      expect(res.status()).toBe(201);
      await expect
        .poll(async () => (await (await request.get(`${BASE_URL}/api/v1/assistant/conversation`, { headers })).json()).data.turn_in_flight, { timeout: 10000 })
        .toBe(false);
    }

    await page.goto('/admin/integrations');
    await page.getByTestId('assistant-toggle').click();
    const panel = page.getByTestId('assistant-panel');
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
    const panel = page.getByTestId('assistant-panel');
    await expect(panel).toBeVisible();

    // A short page with the panel open is no taller than the screen: the footer and the input are in view.
    const footer = page.getByText('Powered by', { exact: false });
    await expect(footer).toBeInViewport({ ratio: 1 });
    await expect(panel.getByTestId('assistant-input')).toBeInViewport({ ratio: 1 });
    // The panel adds no height of its own to the page.
    expect(await extraHeight()).toBeLessThanOrEqual(Math.max(closedExtra, 0));

    await panel.getByTestId('assistant-input').fill('show me a table');
    await panel.getByRole('button', { name: 'Send', exact: true }).click();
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
    const panel = page.getByTestId('assistant-panel');
    const handle = page.getByRole('separator', { name: 'Resize the assistant panel', exact: true });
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
    await expect.poll(async () => api.getPreference(request, specAdmin().token, 'assistant_width')).toBe(768);
    await page.reload();
    await expect(panel).toBeVisible();
    await expect.poll(panelWidth).toBeCloseTo(768, 0);

    // The arrow keys resize it too, and a double-click puts it back.
    await handle.focus();
    await page.keyboard.press('ArrowRight');
    await expect.poll(panelWidth).toBeCloseTo(752, 0);
    await handle.dblclick();
    await expect.poll(panelWidth).toBeCloseTo(420, 0);
    await expect.poll(async () => api.getPreference(request, specAdmin().token, 'assistant_width')).toBe(420);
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
      const panel = page.getByTestId('assistant-panel');
      const path = `/d/projects/${key}/items/${item.item_number}`;
      await panel.getByTestId('assistant-input').fill(`link ${path}`);
      await panel.getByRole('button', { name: 'Send', exact: true }).click();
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
});
