import type { APIRequestContext, Page } from '@playwright/test';
import { test as base, expect, getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';
import { navRows, openPaletteAndType } from '../../lib/palette';

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';

// Admin › Agents (ADEVT-917; named Assistant agents until ADEVT-950): the list and the form an admin creates, edits, resets and deletes
// agents on. Agents are global and the spec edits the built-in Assistant, so playwright.config.ts runs it in
// its own project (admin-assistant-agents), after the assistant chain, one test at a time.
const test = base.extend({
  storageState: async ({}, use) => {
    const state = {
      cookies: [],
      origins: [{ origin: BASE_URL, localStorage: [{ name: 'weaver_token', value: getAdminToken() }] }],
    };
    await use(state as any);
  },
});

test.describe.configure({ mode: 'serial' });

const LIST = '/admin/assistant-agents';

// Every agent a test made, deleted after it whatever happened.
const made: string[] = [];

function uniq(): string {
  return `${Date.now()}`;
}

async function makeAgent(request: APIRequestContext, key: string, name: string) {
  await api.createAssistantAgent(request, getAdminToken(), {
    key,
    name,
    description: 'Made through the API',
    icon: 'compass',
    instructions: 'Answer from what you read.',
    tool_set: 'reader',
  });
  made.push(key);
}

function field(page: Page, label: string) {
  return page.getByLabel(label, { exact: true });
}

function radio(page: Page, group: string, name: string) {
  return page.getByRole('radiogroup', { name: group, exact: true }).getByRole('radio', { name, exact: true });
}

/** Clicks Save and waits for the PATCH it sends. */
async function save(page: Page) {
  const patched = page.waitForResponse(
    (r) => r.request().method() === 'PATCH' && new URL(r.url()).pathname.startsWith('/api/v1/admin/assistant-agents/'),
  );
  await page.getByRole('button', { name: 'Save', exact: true }).click();
  expect((await patched).status()).toBe(200);
}

test.afterEach(async ({ request }) => {
  for (const key of made.splice(0)) await api.deleteAssistantAgent(request, getAdminToken(), key);
  await api.resetAssistantAgentInstructions(request, getAdminToken(), 'assistant');
});

test.describe('Admin › Agents', () => {
  test('an admin creates an agent, edits it and deletes it from the page', async ({ page, request }) => {
    const n = uniq();
    const name = `Explainer ${n}`;
    const key = `explainer-${n}`;
    made.push(key); // deleted after the test even if the page never gets that far

    await page.goto(LIST);
    await expect(page.getByRole('heading', { name: 'Agents', exact: true })).toBeVisible();
    await page.getByRole('link', { name: 'New agent', exact: true }).click();
    await expect(page).toHaveURL(/\/admin\/assistant-agents\/new$/);

    await field(page, 'Name').fill(name);
    await expect(field(page, 'Key')).toHaveValue(key);
    await field(page, 'Description').fill('Answers questions about an item');
    await radio(page, 'Icon', 'search').click();
    await expect(radio(page, 'Icon', 'search')).toHaveAttribute('aria-checked', 'true');
    await field(page, 'Instructions').fill('Explain what you read. Marker 917a.');
    await expect(radio(page, 'Tool set', 'reader')).toBeChecked();
    await expect(radio(page, 'Unattended rule', "Can't run from a move")).toBeChecked();
    await page.getByRole('button', { name: 'Create agent', exact: true }).click();

    await expect(page).toHaveURL(/\/admin\/assistant-agents$/);
    const row = page.getByRole('list', { name: 'Agents', exact: true }).getByRole('link').filter({ hasText: name });
    await expect(row).toHaveCount(1);
    await expect(row).toContainText('reader');
    await expect(row).toContainText("Can't run from a move");

    await row.click();
    await expect(page).toHaveURL(new RegExp(`/admin/assistant-agents/${key}$`));
    await expect(page.getByRole('heading', { name, exact: true })).toBeVisible();
    await field(page, 'Instructions').fill('Explain, and say what you could not find. Marker 917b.');
    await radio(page, 'Tool set', 'assistant').check();
    await expect(page.getByText("Saving stops this agent's running chats.", { exact: false })).toBeVisible();
    await radio(page, 'Unattended rule', 'Runs, changes nothing').check();
    await save(page);
    await expect(page.getByRole('status', { name: 'Saved.', exact: true })).toBeVisible();
    await expect(page.getByRole('button', { name: 'Save', exact: true })).toBeDisabled();

    const stored = await api.getAssistantAgent(request, getAdminToken(), key);
    expect(stored).toMatchObject({
      instructions: 'Explain, and say what you could not find. Marker 917b.',
      tool_set: 'assistant',
      unattended_rule: 'read_only',
      icon: 'search',
    });

    await page.reload();
    await expect(field(page, 'Instructions')).toHaveValue('Explain, and say what you could not find. Marker 917b.');
    await expect(radio(page, 'Tool set', 'assistant')).toBeChecked();
    await expect(radio(page, 'Unattended rule', 'Runs, changes nothing')).toBeChecked();

    await page.getByRole('button', { name: 'Delete agent', exact: true }).click();
    const dialog = page.getByRole('dialog');
    await expect(dialog.getByRole('heading', { name: `Delete ${name}?`, exact: true })).toBeVisible();
    const relisted = page.waitForResponse(
      (r) => r.request().method() === 'GET' && new URL(r.url()).pathname === '/api/v1/admin/assistant-agents',
    );
    await dialog.getByRole('button', { name: 'Delete', exact: true }).click();
    await expect(page).toHaveURL(/\/admin\/assistant-agents$/);
    await relisted;
    await expect(row).toHaveCount(0);
    expect(await api.getAssistantAgent(request, getAdminToken(), key)).toBeNull();
  });

  test('the Designer is listed as a built-in', async ({ page }) => {
    await page.goto(LIST);
    const row = page
      .getByRole('list', { name: 'Agents', exact: true })
      .getByRole('link')
      .filter({ has: page.getByText('Designer', { exact: true }) });
    await expect(row).toHaveCount(1);
    await expect(row.getByText('Built in', { exact: true })).toBeVisible();
    await expect(row).toContainText('Turns a work item into an approved spec');
    await expect(row).toContainText('author · Writes only to its item');
    await expect(row).toContainText('opus · xhigh');
  });

  test('the Planner is listed as a built-in', async ({ page }) => {
    await page.goto(LIST);
    const row = page
      .getByRole('list', { name: 'Agents', exact: true })
      .getByRole('link')
      .filter({ has: page.getByText('Planner', { exact: true }) });
    await expect(row).toHaveCount(1);
    await expect(row.getByText('Built in', { exact: true })).toBeVisible();
    await expect(row).toContainText('Turns an approved spec into an implementation plan');
    await expect(row).toContainText('author · Writes only to its item');
    await expect(row).toContainText('opus · xhigh');
  });

  test('the icon picker is one Tab stop, and the arrow, Home and End keys move its selection', async ({ page }) => {
    await page.goto(`${LIST}/new`);
    const group = page.getByRole('radiogroup', { name: 'Icon', exact: true });
    const icons = group.getByRole('radio');
    await expect(icons.first()).toBeVisible();
    const count = await icons.count();
    expect(count).toBeGreaterThan(2);
    const tabStops = group.locator('[role="radio"][tabindex="0"]');
    const expectSelected = async (index: number) => {
      await expect(icons.nth(index)).toBeFocused();
      await expect(icons.nth(index)).toHaveAttribute('aria-checked', 'true');
      await expect(group.locator('[role="radio"][aria-checked="true"]')).toHaveCount(1);
      await expect(tabStops).toHaveCount(1);
      await expect(icons.nth(index)).toHaveAttribute('tabindex', '0');
    };

    // A new agent starts on the first icon, the group's one Tab stop: Tab goes in on it and the next Tab leaves.
    await expect(icons.first()).toHaveAttribute('aria-checked', 'true');
    await expect(tabStops).toHaveCount(1);
    await field(page, 'Description').focus();
    await page.keyboard.press('Tab');
    await expect(icons.first()).toBeFocused();
    await page.keyboard.press('Tab');
    await expect(field(page, 'Instructions')).toBeFocused();
    await page.keyboard.press('Shift+Tab');
    await expect(icons.first()).toBeFocused();

    await page.keyboard.press('ArrowRight');
    await expectSelected(1);
    await page.keyboard.press('End');
    await expectSelected(count - 1);
    await page.keyboard.press('Home');
    await expectSelected(0);
    await page.keyboard.press('End');
    await expectSelected(count - 1);
    // Past the last icon the arrow wraps to the first.
    await page.keyboard.press('ArrowRight');
    await expectSelected(0);
  });

  test('a taken key is refused and the draft kept', async ({ page, request }) => {
    const n = uniq();
    const key = `taken-${n}`;
    await makeAgent(request, key, `Taken ${n}`);

    await page.goto(`${LIST}/new`);
    await field(page, 'Name').fill(`Second ${n}`);
    await field(page, 'Key').fill(key);
    await field(page, 'Description').fill('Wants a key another agent has');
    await page.getByRole('button', { name: 'Create agent', exact: true }).click();

    await expect(page.getByRole('alert')).toHaveText('Another agent already uses this key.');
    await expect(page).toHaveURL(/\/admin\/assistant-agents\/new$/);
    await expect(field(page, 'Name')).toHaveValue(`Second ${n}`);
    await expect(field(page, 'Key')).toHaveValue(key);
  });

  test("the Assistant's edited instructions reset to the default", async ({ page, request }) => {
    await api.resetAssistantAgentInstructions(request, getAdminToken(), 'assistant');
    const before = await api.getAssistantAgent(request, getAdminToken(), 'assistant');
    expect(before?.instructions_default).toBe(true);
    const defaults = before!.default_instructions!;

    await page.goto(`${LIST}/assistant`);
    await expect(page.getByRole('heading', { name: before!.name, exact: true })).toBeVisible();
    await expect(field(page, 'Key')).toHaveValue('assistant');
    await expect(page.getByRole('radiogroup', { name: 'Tool set', exact: true })).toHaveCount(0);
    await expect(page.getByRole('radiogroup', { name: 'Unattended rule', exact: true })).toHaveCount(0);
    await expect(page.getByRole('button', { name: 'Delete agent', exact: true })).toHaveCount(0);
    await expect(page.getByRole('button', { name: 'Reset to default', exact: true })).toHaveCount(0);

    const instructions = field(page, 'Instructions');
    await expect(instructions).toHaveValue(defaults);
    await instructions.fill(`${defaults} Marker 917.`);
    await save(page);
    expect((await api.getAssistantAgent(request, getAdminToken(), 'assistant'))?.instructions_default).toBe(false);

    await page.getByRole('button', { name: 'Reset to default', exact: true }).click();
    const dialog = page.getByRole('dialog');
    await expect(dialog.getByRole('heading', { name: 'Reset the instructions?', exact: true })).toBeVisible();
    const reset = page.waitForResponse(
      (r) => r.request().method() === 'POST' && new URL(r.url()).pathname.endsWith('/assistant/reset-instructions'),
    );
    await dialog.getByRole('button', { name: 'Reset', exact: true }).click();
    expect((await reset).status()).toBe(200);

    await expect(instructions).toHaveValue(defaults);
    await expect(page.getByRole('button', { name: 'Reset to default', exact: true })).toHaveCount(0);
    await expect(page.getByRole('button', { name: 'Save', exact: true })).toBeDisabled();
    expect((await api.getAssistantAgent(request, getAdminToken(), 'assistant'))?.instructions_default).toBe(true);
  });

  test("the Assistant's instructions typed back to the default save as the default", async ({ page, request }) => {
    await api.resetAssistantAgentInstructions(request, getAdminToken(), 'assistant');
    try {
      const before = await api.getAssistantAgent(request, getAdminToken(), 'assistant');
      expect(before?.instructions_default).toBe(true);
      const defaults = before!.default_instructions!;

      await page.goto(`${LIST}/assistant`);
      await expect(page.getByRole('heading', { name: before!.name, exact: true })).toBeVisible();
      const instructions = field(page, 'Instructions');
      await expect(instructions).toHaveValue(defaults);
      await instructions.fill(`${defaults} Marker typed-back.`);
      await save(page);
      await expect(page.getByRole('button', { name: 'Reset to default', exact: true })).toBeVisible();
      expect((await api.getAssistantAgent(request, getAdminToken(), 'assistant'))?.instructions_default).toBe(false);

      // Saving the default's exact text is a reset: the stored edit goes, and so does the button.
      await instructions.fill(defaults);
      await save(page);
      await expect(page.getByRole('status', { name: 'Saved.', exact: true })).toBeVisible();
      await expect(page.getByRole('button', { name: 'Reset to default', exact: true })).toHaveCount(0);
      expect((await api.getAssistantAgent(request, getAdminToken(), 'assistant'))?.instructions_default).toBe(true);
    } finally {
      await api.resetAssistantAgentInstructions(request, getAdminToken(), 'assistant');
    }
  });

  test("the options route's address shows the page's not-found state, not a blank app", async ({ page }) => {
    // `options` is a server route beside the agents' keys, never an agent.
    await page.goto(`${LIST}/options`);
    const alert = page.getByRole('main').getByRole('alert');
    await expect(alert).toHaveText('That agent no longer exists.');
    // The app around the page still renders: the admin sidebar, and the page's own link back to the list.
    await expect(page.locator('nav[data-app-sidebar]').getByRole('link', { name: 'Agents', exact: true })).toBeVisible();
    const back = alert.locator('xpath=..').getByRole('link', { name: 'Agents', exact: true });
    await expect(back).toBeVisible();
    await back.click();
    await expect(page).toHaveURL(/\/admin\/assistant-agents$/);
    await expect(page.getByRole('heading', { name: 'Agents', exact: true })).toBeVisible();
  });

  test('leaving with unsaved edits asks first', async ({ page, request }) => {
    const n = uniq();
    const key = `draft-${n}`;
    const name = `Draft ${n}`;
    await makeAgent(request, key, name);

    await page.goto(`${LIST}/${key}`);
    await expect(page.getByRole('heading', { name, exact: true })).toBeVisible();
    await field(page, 'Name').fill(`${name} edited`);

    const back = page.getByRole('link', { name: 'Back to Agents', exact: true });
    await back.click();
    const dialog = page.getByRole('dialog');
    await expect(dialog.getByRole('heading', { name: 'Discard unsaved changes?', exact: true })).toBeVisible();
    await dialog.getByRole('button', { name: 'Keep editing', exact: true }).click();
    await expect(dialog).toHaveCount(0);
    await expect(page).toHaveURL(new RegExp(`/admin/assistant-agents/${key}$`));
    await expect(field(page, 'Name')).toHaveValue(`${name} edited`);

    await back.click();
    await page.getByRole('dialog').getByRole('button', { name: 'Discard changes', exact: true }).click();
    await expect(page).toHaveURL(/\/admin\/assistant-agents$/);
    expect((await api.getAssistantAgent(request, getAdminToken(), key))?.name).toBe(name);
  });

  test('a refetch that fails keeps the editor and its draft', async ({ page, request }) => {
    const n = uniq();
    const key = `refetch-${n}`;
    const name = `Refetch ${n}`;
    await makeAgent(request, key, name);

    await page.goto(`${LIST}/${key}`);
    await expect(page.getByRole('heading', { name, exact: true })).toBeVisible();
    const draft = 'A long draft the admin is still writing. Marker 917c.';
    await field(page, 'Instructions').fill(draft);

    // The API is away for a moment (a restart, a laptop waking): every read of the agent answers 503
    // while the window regains focus, which refetches it.
    let failed = 0;
    await page.route(
      (url) => url.pathname === `/api/v1/admin/assistant-agents/${key}`,
      async (route) => {
        if (route.request().method() !== 'GET') return route.fallback();
        failed++;
        await route.fulfill({ status: 503, contentType: 'application/json', body: '{"error":"unavailable"}' });
      },
    );
    await page.evaluate(() => document.dispatchEvent(new Event('visibilitychange', { bubbles: true })));
    // The refetch and its one retry both fail. Bounded: a view that replaced the editor would render just after.
    await expect.poll(() => failed, { timeout: 10000 }).toBe(2);
    await page.waitForTimeout(1000);

    await expect(page.getByRole('alert')).toHaveCount(0);
    await expect(field(page, 'Instructions')).toHaveValue(draft);
    await expect(page.getByRole('button', { name: 'Save', exact: true })).toBeEnabled();
  });

  test("the page is reachable from the palette, and a non-admin can't open it", async ({ page, browser, request, testUser }) => {
    await page.goto('/admin/general');
    // The shortcut listens only once the app has mounted, after /me: wait for the admin sidebar's entry.
    await expect(page.locator('nav[data-app-sidebar]').getByRole('link', { name: 'Agents', exact: true })).toBeVisible();
    await openPaletteAndType(page, 'Agents');
    // The scope's Agents page and the Agents workspace match too: take the System Settings group's row.
    const rowInPalette = navRows(page).and(
      page.locator('xpath=//div[div/span[normalize-space()="System Settings"]]/button[normalize-space()="Agents"]'),
    );
    await expect(rowInPalette).toHaveCount(1);
    await rowInPalette.click();
    await expect(page).toHaveURL(/\/admin\/assistant-agents$/);
    await expect(page.getByRole('heading', { name: 'Agents', exact: true })).toBeVisible();

    const context = await browser.newContext({
      storageState: { cookies: [], origins: [{ origin: BASE_URL, localStorage: [{ name: 'weaver_token', value: testUser.token }] }] },
    });
    try {
      const member = await context.newPage();
      await member.goto(LIST);
      await expect(member).toHaveURL(/\/projects/);
      await expect(member.getByRole('heading', { name: 'Agents', exact: true })).toHaveCount(0);
    } finally {
      await context.close();
    }
    const res = await request.get(`${BASE_URL}/api/v1/admin/assistant-agents`, {
      headers: { Authorization: `Bearer ${testUser.token}` },
    });
    expect(res.status()).toBe(403);
  });
});
