import { randomUUID } from 'crypto';
import type { APIRequestContext, Locator, Page } from '@playwright/test';
import { test as base, expect, getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';
import {
  crashStubProcess,
  createAssistantAdmin,
  holdStubReply,
  loseStubAnswer,
  releaseStubRuns,
  resetDock,
  resetStub,
  setAssistantEnabled,
  setStubSteer,
  stubLines,
  stubTurns,
  untilIdle,
  type StubLine,
} from '../../lib/assistant';
import { reloadReadingPreferences } from '../../lib/preferences';

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';

// Sending while the assistant replies, stopping it, and what a chat shows of the turn that runs (ADEVT-614). The
// assistant stub holds a turn where a test needs it, until releaseStubRuns: "hold tool" in a message has it say
// "Looking" and then holds its get_items call, and holdStubReply holds the reply once "Looking" of it has streamed. The
// spec turns the assistant on, holds turns and makes the stub an older runner, which every chat of the instance would
// meet, so playwright.config.ts runs it in its own project, one test after another. The assistant keeps its chats, the
// dock's state and the default send mode per user, so the spec runs as an admin of its own.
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

const SEND_MODE = 'chat_send_mode';
type ModeName = 'Next step' | 'Now' | 'When finished';

const AGENT_KEY = 'steer-screens';
const AGENT_NAME = 'Stagehand';

/** Starts the spec's admin on an empty General chat with no open item chats, the dock closed and no default send mode. */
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
  await api.deletePreference(request, specAdmin().token, SEND_MODE);
}

// Projects the tests made, deleted after each test (the admin directory lists projects by name, 20 to a page).
const projectKeys: string[] = [];

/** An item in a project of its own; resolves to its page's URL. */
async function newItemUrl(request: APIRequestContext, title: string): Promise<string> {
  const key = 'S' + randomUUID().replace(/[^a-f0-9]/g, '').slice(0, 4).toUpperCase();
  await api.createProject(request, specAdmin().token, key, `Steer ${key}`);
  projectKeys.push(key);
  const item = await api.createWorkItem(request, specAdmin().token, key, { title, type: 'task' });
  return `/d/projects/${key}/items/${item.item_number}`;
}

/** Opens the dock on the page the test is on, and waits until it is saved as open, so a reload or a second page opens it too. */
async function openDock(page: Page): Promise<Locator> {
  const saved = page.waitForResponse((r) => r.request().method() === 'PUT' && r.url().endsWith('/user/preferences/dock_open'));
  await page.getByTestId('assistant-toggle').click();
  expect((await saved).ok()).toBe(true);
  const dock = page.getByTestId('dock');
  await expect(dock).toBeVisible();
  return dock;
}

/** The dock on the General chat, on a page that is no item's. */
async function openGeneral(page: Page): Promise<Locator> {
  await page.goto('/admin/integrations');
  return openDock(page);
}

/** Opens the temp chat from the dock and returns its content. */
async function openTempChat(page: Page, dock: Locator): Promise<Locator> {
  await dock.getByRole('button', { name: 'Temp chat', exact: true }).click();
  const temp = page.getByTestId('assistant-temp-chat');
  await expect(temp).toBeVisible();
  return temp;
}

const inputOf = (chat: Locator) => chat.getByTestId('assistant-input');
const rowsOf = (chat: Locator) => chat.getByTestId('waiting-row');
const stopOf = (chat: Locator) => chat.getByRole('button', { name: 'Stop', exact: true });
const runningTool = (chat: Locator) => chat.getByTestId('assistant-running-tool');
const stoppedOf = (chat: Locator) => chat.getByTestId('assistant-stopped');
const skillPicker = (page: Page) => page.getByRole('listbox', { name: 'Skills', exact: true });
const tagPicker = (page: Page) => page.getByRole('listbox', { name: 'Tags', exact: true });
const sendMenu = (page: Page) => page.getByRole('menu', { name: 'Send options', exact: true });

/** What the chat's transcript says, the person's messages and the assistant's replies in their order. */
const transcript = (chat: Locator) => chat.locator('[data-testid="assistant-user-message"], [data-testid="assistant-reply"]');

/** All the chat's transcript shows of its turns, in order: `transcript`, the finished tools and each "Stopped". */
const wholeTranscript = (chat: Locator) =>
  chat.locator('[data-testid="assistant-user-message"], [data-testid="assistant-reply"], [data-testid="assistant-tool"], [data-testid="assistant-stopped"]');

/** The answer to the chat's next `POST` to a path that ends as `path` says; arm it before what sends it. */
function posted(page: Page, path: RegExp) {
  return page.waitForResponse((r) => r.request().method() === 'POST' && path.test(new URL(r.url()).pathname));
}
const MESSAGES = /\/assistant\/conversations\/[^/]+\/messages$/;
const INTERRUPT = /\/assistant\/conversations\/[^/]+\/interrupt$/;
const CANCEL = /\/assistant\/conversations\/[^/]+\/waiting\/[^/]+\/cancel$/;
const RETRY = /\/assistant\/conversations\/[^/]+\/waiting\/[^/]+\/retry$/;
const NOW = /\/assistant\/conversations\/[^/]+\/waiting\/[^/]+\/now$/;

/**
 * Writes `text` in the chat and sends it by `act` (Enter unless given); resolves once the send is answered, with its
 * status: 201 for a message that opened a turn, 202 for one that waits. Until then the box sends nothing more, so a
 * test that sends twice must not go on before it.
 */
async function send(page: Page, chat: Locator, text: string, act = () => inputOf(chat).press('Enter')): Promise<number> {
  await inputOf(chat).fill(text);
  await expect(chat.getByTestId('assistant-send')).toBeEnabled();
  const answered = posted(page, MESSAGES);
  await act();
  return (await answered).status();
}

/** Sends in a mode picked from the Send menu. */
async function pickMode(page: Page, chat: Locator, mode: ModeName): Promise<void> {
  await chat.getByRole('button', { name: 'Send options', exact: true }).click();
  await sendMenu(page).getByRole('menuitem', { name: mode, exact: true }).click();
}

/** Sends `text`, which holds "hold tool", in an idle chat, and waits until its turn shows the tool that is held. */
async function startHeld(page: Page, chat: Locator, text: string): Promise<void> {
  expect(await send(page, chat, text)).toBe(201);
  await expect(runningTool(chat)).toHaveText('get_items', { timeout: 15000 });
  await expect(stopOf(chat)).toBeEnabled();
}

/** Lets the held turn go on, once the stub has reached its hold. */
async function release(request: APIRequestContext): Promise<void> {
  await expect.poll(() => releaseStubRuns(request), { timeout: 10000 }).toBeGreaterThan(0);
}

/** The lines the stub was given for a chat, by the person's own words: the last line of each, after the page context. */
async function given(request: APIRequestContext, chat = specAdmin().id): Promise<[string, StubLine['state']][]> {
  return (await stubLines(request, chat)).map((l) => [l.text.split('\n').pop() ?? '', l.state]);
}

/** The interrupts the page asks for from now on. */
function interruptsOf(page: Page): string[] {
  const asked: string[] = [];
  page.on('request', (r) => {
    if (r.method() === 'POST' && INTERRUPT.test(new URL(r.url()).pathname)) asked.push(r.url());
  });
  return asked;
}

/** How long a test waits for a request that must not come. */
const NO_REQUEST_MS = 2000;

test.describe('AI assistant: send while it replies, and stop it', () => {
  // Most tests play several held turns, each behind waits of their own.
  test.describe.configure({ timeout: 60_000 });

  test.beforeAll(async ({ request }) => {
    const suffix = randomUUID().slice(0, 8);
    admin = await createAssistantAdmin(request, getAdminToken(), `e2e-asst-steer-${suffix}@test.local`, `Assistant Steer ${suffix}`);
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

  test.beforeEach(async ({ request }) => {
    // The chats first: a message the API still had for the last test's chat must not count as this one's.
    await freshChats(request);
    await resetStub(request);
  });

  test.afterEach(async ({ request }) => {
    await resetStub(request);
    await releaseStubRuns(request);
    for (const key of projectKeys.splice(0)) await api.deleteProject(request, specAdmin().token, key).catch(() => {});
  });

  test.afterAll(async ({ request }) => {
    await api.deleteAssistantAgent(request, getAdminToken(), AGENT_KEY).catch(() => {});
    await setAssistantEnabled(request, getAdminToken(), false);
  });

  test('a message sent while a tool runs waits as a row and is read at the next step', async ({ page, request }) => {
    const dock = await openGeneral(page);
    await startHeld(page, dock, 'hold tool one');

    expect(await send(page, dock, 'also this')).toBe(202);
    const row = rowsOf(dock);
    await expect(row).toHaveCount(1);
    await expect(row).toContainText('also this');
    await expect(row.getByText('Next step', { exact: true })).toBeVisible();
    // The assistant has it already, so it can't be taken back, only hurried.
    await expect(row.getByRole('button', { name: 'Send now', exact: true })).toBeVisible();
    await expect(row.getByRole('button', { name: 'Cancel', exact: true })).toHaveCount(0);
    await expect(dock.getByTestId('assistant-user-message')).toHaveText(['hold tool one']);
    await expect.poll(() => given(request)).toEqual([['hold tool one', 'started'], ['also this', 'queued']]);

    await release(request);
    await expect(row).toHaveCount(0, { timeout: 15000 });
    // Read in the turn that ran, whose one reply answers both.
    await expect(transcript(dock)).toHaveText(['hold tool one', 'Looking', 'also this', 'Stub reply.'], { timeout: 15000 });
    await untilIdle(dock);
    await expect(runningTool(dock)).toHaveCount(0);
    await expect(stopOf(dock)).toHaveCount(0);
    expect(await given(request)).toEqual([['hold tool one', 'ended'], ['also this', 'ended']]);

    await reloadReadingPreferences(page);
    await expect(transcript(dock)).toHaveText(['hold tool one', 'Looking', 'also this', 'Stub reply.'], { timeout: 15000 });
    await expect(row).toHaveCount(0);
  });

  test('a row says it is being sent until the send is answered, and Enter waits for that', async ({ page, request }) => {
    const dock = await openGeneral(page);
    await startHeld(page, dock, 'hold tool one');

    // The send is held at the network.
    let letGo!: () => void;
    const released = new Promise<void>((resolve) => (letGo = resolve));
    const messages = '**/api/v1/assistant/conversations/*/messages';
    await page.route(messages, async (route) => {
      await released;
      await route.fallback();
    });
    const row = rowsOf(dock);
    try {
      const answered = posted(page, MESSAGES);
      await inputOf(dock).fill('first');
      await inputOf(dock).press('Enter');
      await expect(row).toHaveCount(1);
      await expect(row.getByText('Sending…', { exact: true })).toBeVisible();
      await expect(row.getByRole('button')).toHaveCount(0);

      await inputOf(dock).fill('second');
      await inputOf(dock).press('Enter');
      await expect(inputOf(dock)).toHaveValue('second');
      await expect(dock.getByTestId('assistant-send')).toBeDisabled();
      await expect(row).toHaveCount(1);
      // The box says why nothing went.
      await expect(dock.getByRole('status').filter({ hasText: 'Sending…' })).toHaveCount(1);

      letGo();
      expect((await answered).status()).toBe(202);
    } finally {
      letGo();
      await page.unroute(messages);
    }
    await expect(row.getByText('Next step', { exact: true })).toBeVisible();
    // The box kept the second one, which goes now.
    expect(await send(page, dock, 'second')).toBe(202);
    await expect(row).toHaveCount(2);

    await release(request);
    await expect(row).toHaveCount(0, { timeout: 15000 });
    await untilIdle(dock);
    await expect(dock.getByTestId('assistant-user-message')).toHaveText(['hold tool one', 'first', 'second']);
  });

  test('a message for when it is finished is held, can be cancelled, and goes at the end of the turn', async ({ page, request }) => {
    const dock = await openGeneral(page);
    await startHeld(page, dock, 'hold tool one');

    const whenFinished = () => pickMode(page, dock, 'When finished');
    expect(await send(page, dock, 'drop me', whenFinished)).toBe(202);
    const row = rowsOf(dock);
    await expect(row).toContainText('drop me');
    await expect(row.getByText('When finished', { exact: true })).toBeVisible();

    await reloadReadingPreferences(page);
    await expect(row).toHaveCount(1, { timeout: 15000 });
    await expect(row).toContainText('drop me');
    await expect(row.getByText('When finished', { exact: true })).toBeVisible();

    const cancelled = posted(page, CANCEL);
    await row.getByRole('button', { name: 'Cancel', exact: true }).click();
    expect((await cancelled).status()).toBe(204);
    await expect(row).toHaveCount(0);

    expect(await send(page, dock, 'keep me', whenFinished)).toBe(202);
    await expect(row).toContainText('keep me');
    expect(await given(request)).toEqual([['hold tool one', 'started']]);

    await release(request);
    // It gets a turn of its own, after the reply it waited for.
    await expect(transcript(dock)).toHaveText(['hold tool one', 'Looking', 'Stub reply.', 'keep me', 'Stub reply.'], { timeout: 15000 });
    await expect(row).toHaveCount(0);
    await untilIdle(dock);
    expect(await given(request)).toEqual([['hold tool one', 'ended'], ['keep me', 'ended']]);
  });

  test('a message too late for the turn gets the next one, and the chat never reads idle in between', async ({ page, request }) => {
    const dock = await openGeneral(page);
    await holdStubReply(request);
    expect(await send(page, dock, 'take your time')).toBe(201);
    // The tool is over and the reply is being written: the turn has no step left.
    await expect(dock.getByTestId('assistant-tool')).toHaveCount(1, { timeout: 15000 });
    await expect(stopOf(dock)).toBeEnabled();
    expect(await send(page, dock, 'one more thing')).toBe(202);
    await expect.poll(() => given(request)).toEqual([['take your time', 'started'], ['one more thing', 'queued']]);

    // A moment of idle is too short to poll for: note each change.
    await dock.getByTestId('assistant-messages').evaluate((el) => {
      const changes: (string | null)[] = [];
      (window as any).busyChanges = changes;
      new MutationObserver(() => changes.push(el.getAttribute('aria-busy'))).observe(el, { attributes: true, attributeFilter: ['aria-busy'] });
    });
    await release(request);
    await expect(transcript(dock)).toHaveText(['take your time', 'Stub reply.', 'one more thing', 'Stub reply.'], { timeout: 15000 });
    await expect(rowsOf(dock)).toHaveCount(0);
    await untilIdle(dock);
    expect(await page.evaluate(() => (window as any).busyChanges)).toEqual(['false']);
  });

  test('Ctrl+Enter stops the turn and the message is answered', async ({ page, request }) => {
    const dock = await openGeneral(page);
    await startHeld(page, dock, 'hold tool one');

    expect(await send(page, dock, 'do this instead', () => inputOf(dock).press('Control+Enter'))).toBe(202);
    // The text before the tool was over: the stop has none of its own, only its mark.
    await expect(wholeTranscript(dock)).toHaveText(
      ['hold tool one', 'Looking', /get_items/, 'Stopped', 'do this instead', /get_items/, 'Stub reply.'],
      { timeout: 15000 },
    );
    await expect(rowsOf(dock)).toHaveCount(0);
    await untilIdle(dock);
    expect(await given(request)).toEqual([['hold tool one', 'ended'], ['do this instead', 'ended']]);
  });

  test('Send now on a row stops the turn, and that message goes ahead of the others', async ({ page, request }) => {
    const dock = await openGeneral(page);
    await startHeld(page, dock, 'hold tool one');
    expect(await send(page, dock, 'sent first')).toBe(202);
    expect(await send(page, dock, 'sent second', () => pickMode(page, dock, 'When finished'))).toBe(202);
    const rows = rowsOf(dock);
    await expect(rows).toHaveCount(2);
    // The runner has the first already, so it has to be taken back.
    await expect.poll(() => given(request)).toEqual([['hold tool one', 'started'], ['sent first', 'queued']]);

    const hurried = posted(page, NOW);
    await rows.filter({ hasText: 'sent second' }).getByRole('button', { name: 'Send now', exact: true }).click();
    expect((await hurried).status()).toBe(200);

    // Only the turn that ran was cut, and each message is answered.
    await expect(wholeTranscript(dock)).toHaveText(
      ['hold tool one', 'Looking', /get_items/, 'Stopped', 'sent second', /get_items/, 'Stub reply.', 'sent first', /get_items/, 'Stub reply.'],
      { timeout: 15000 },
    );
    await expect(rows).toHaveCount(0);
    await untilIdle(dock);
    // The first was dropped unread, and given again after the second.
    expect(await given(request)).toEqual([
      ['hold tool one', 'ended'],
      ['sent first', 'cancelled'],
      ['sent second', 'ended'],
      ['sent first', 'ended'],
    ]);
    await expect(dock.getByTestId('assistant-error')).toHaveCount(0);
  });

  test('messages the assistant stopped before reading fail: Retry sends one once and leaves the other, which Dismiss drops', async ({ page, request }) => {
    const dock = await openGeneral(page);
    await startHeld(page, dock, 'hold tool one');
    // The first was handed to the process, the second still held.
    expect(await send(page, dock, 'also this')).toBe(202);
    expect(await send(page, dock, 'and this', () => pickMode(page, dock, 'When finished'))).toBe(202);
    await expect.poll(() => given(request)).toEqual([['hold tool one', 'started'], ['also this', 'queued']]);

    await crashStubProcess(request, specAdmin().id);
    const rows = rowsOf(dock);
    const failed = rows.getByText('Not delivered: the assistant stopped before reading it', { exact: true });
    await expect(failed).toHaveCount(2, { timeout: 15000 });
    await untilIdle(dock);
    await expect(dock.getByTestId('assistant-error')).toHaveCount(1);
    await reloadReadingPreferences(page);
    await expect(failed).toHaveCount(2, { timeout: 15000 });
    await expect(dock.getByTestId('assistant-user-message')).toHaveText(['hold tool one']);

    const retried = posted(page, RETRY);
    await rows.filter({ hasText: 'also this' }).getByRole('button', { name: 'Retry', exact: true }).click();
    expect((await retried).status()).toBe(201);
    await expect(dock.getByText('Stub reply.', { exact: true })).toHaveCount(1, { timeout: 15000 });
    await untilIdle(dock);
    // The Retry left the other as it was: failed, and given to nobody.
    await expect(rows).toHaveCount(1);
    await expect(rows).toContainText('and this');
    await expect(failed).toHaveCount(1);
    // The process that ended had been given the first, and never read it.
    const lines = [['hold tool one', 'ended'], ['also this', 'forgotten'], ['also this', 'ended']];
    expect(await given(request)).toEqual(lines);

    const dismissed = posted(page, CANCEL);
    await rows.getByRole('button', { name: 'Dismiss', exact: true }).click();
    expect((await dismissed).status()).toBe(204);
    await expect(rows).toHaveCount(0);
    await reloadReadingPreferences(page);
    await expect(dock.getByTestId('assistant-user-message')).toHaveText(['hold tool one', 'also this'], { timeout: 15000 });
    await expect(rows).toHaveCount(0);
    expect(await given(request)).toEqual(lines);
  });

  test('a Retry whose answer is lost still sends the message once, with no second click', async ({ page, request }) => {
    const dock = await openGeneral(page);
    await startHeld(page, dock, 'hold tool one');
    expect(await send(page, dock, 'also this', () => pickMode(page, dock, 'When finished'))).toBe(202);
    await crashStubProcess(request, specAdmin().id);
    const row = rowsOf(dock);
    const retry = row.getByRole('button', { name: 'Retry', exact: true });
    await expect(retry).toBeVisible({ timeout: 15000 });
    await untilIdle(dock);

    await loseStubAnswer(request);
    const retried = posted(page, RETRY);
    await retry.click();
    expect((await retried).ok()).toBe(false);
    const unreachable = dock.getByRole('status').filter({ hasText: "The assistant can't be reached right now." });
    await expect(unreachable).toBeVisible();
    // The API asks the runner what became of it a few seconds later.
    await expect(dock.getByTestId('assistant-user-message')).toHaveText(['hold tool one', 'also this'], { timeout: 20000 });
    await expect(row).toHaveCount(0);
    await expect(unreachable).toHaveCount(0);
    await expect(dock.getByText('Stub reply.', { exact: true })).toHaveCount(1, { timeout: 15000 });
    await untilIdle(dock);
    expect(await given(request)).toEqual([['hold tool one', 'ended'], ['also this', 'ended']]);

    await reloadReadingPreferences(page);
    await expect(dock.getByTestId('assistant-user-message')).toHaveText(['hold tool one', 'also this'], { timeout: 15000 });
    await expect(dock.getByText('Stub reply.', { exact: true })).toHaveCount(1);
    await expect(row).toHaveCount(0);
  });

  test('Stop and Escape end the reply, which stays with "Stopped" under it', async ({ page, request }) => {
    const dock = await openGeneral(page);
    // Stop, while the reply is being written.
    await holdStubReply(request);
    expect(await send(page, dock, 'take your time')).toBe(201);
    await expect(transcript(dock)).toHaveText(['take your time', 'Looking'], { timeout: 15000 });
    const stopped = posted(page, INTERRUPT);
    await stopOf(dock).click();
    expect((await stopped).status()).toBe(200);
    await expect(stoppedOf(dock)).toHaveText(['Stopped'], { timeout: 15000 });
    await untilIdle(dock);
    const cutInText = ['take your time', /get_items/, 'Looking', 'Stopped'];
    await expect(wholeTranscript(dock)).toHaveText(cutInText);
    await expect(stopOf(dock)).toHaveCount(0);
    // The button that had the focus is gone: the field has it.
    await expect(inputOf(dock)).toBeFocused();

    // Escape in the box, while a tool runs: the text before the tool was over, so "Stopped" stands alone, after the tool.
    await startHeld(page, dock, 'hold tool two');
    await inputOf(dock).press('Escape');
    await expect(stoppedOf(dock)).toHaveText(['Stopped', 'Stopped'], { timeout: 15000 });
    await untilIdle(dock);
    await expect(runningTool(dock)).toHaveCount(0);
    const cutInTool = ['hold tool two', 'Looking', /get_items/, 'Stopped'];
    await expect(wholeTranscript(dock)).toHaveText([...cutInText, ...cutInTool]);

    await reloadReadingPreferences(page);
    await expect(wholeTranscript(dock)).toHaveText([...cutInText, ...cutInTool], { timeout: 15000 });

    // The chat goes on.
    expect(await send(page, dock, 'and now')).toBe(201);
    await expect(dock.getByText('Stub reply.', { exact: true })).toHaveCount(1, { timeout: 15000 });
    await untilIdle(dock);
  });

  test('Escape with the skill picker open closes only the picker', async ({ page }) => {
    const dock = await openGeneral(page);
    const interrupts = interruptsOf(page);
    await startHeld(page, dock, 'hold tool one');
    await inputOf(dock).pressSequentially('/');
    await expect(skillPicker(page)).toBeVisible();
    await inputOf(dock).press('Escape');
    await expect(skillPicker(page)).toHaveCount(0);
    await page.waitForTimeout(NO_REQUEST_MS);
    expect(interrupts).toEqual([]);
    await expect(runningTool(dock)).toHaveText('get_items');

    // The next Escape is the reply's.
    await inputOf(dock).press('Escape');
    await expect(stoppedOf(dock)).toHaveText(['Stopped'], { timeout: 15000 });
    expect(interrupts).toHaveLength(1);
  });

  test('Stop stays off until the turn it stopped has ended, so it never cuts the next one', async ({ page, request }) => {
    const dock = await openGeneral(page);
    await startHeld(page, dock, 'hold tool one');
    expect(await send(page, dock, 'hold tool two', () => pickMode(page, dock, 'When finished'))).toBe(202);

    // The stop is answered while the turn goes on, as when its end is still on its way to the page.
    const interrupt = '**/api/v1/assistant/conversations/*/interrupt';
    await page.route(interrupt, (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: '{"data":{"interrupted":true}}' }),
    );
    const answered = posted(page, INTERRUPT);
    await stopOf(dock).click();
    await answered;
    await page.waitForTimeout(1000);
    await expect(stopOf(dock)).toBeDisabled();
    await page.unroute(interrupt);

    await release(request);
    await expect(dock.getByTestId('assistant-user-message')).toHaveText(['hold tool one', 'hold tool two'], { timeout: 15000 });
    await expect(runningTool(dock)).toHaveText('get_items');
    await expect(stopOf(dock)).toBeEnabled();
    await release(request);
    await untilIdle(dock);
    await expect(transcript(dock)).toHaveText(['hold tool one', 'Looking', 'Stub reply.', 'hold tool two', 'Looking', 'Stub reply.']);
  });

  test('the default mode chosen in the Send menu is saved and is the one Enter uses', async ({ page, request }) => {
    const dock = await openGeneral(page);
    const options = dock.getByRole('button', { name: 'Send options', exact: true });
    const choice = (mode: ModeName) => sendMenu(page).getByRole('menuitemradio', { name: mode, exact: true });
    await options.click();
    await expect(choice('Next step')).toBeChecked();
    const saved = page.waitForResponse((r) => r.request().method() === 'PUT' && r.url().endsWith(`/user/preferences/${SEND_MODE}`));
    await choice('When finished').click();
    expect((await saved).ok()).toBe(true);
    await expect(choice('When finished')).toBeChecked();
    await expect(choice('Next step')).not.toBeChecked();
    await page.keyboard.press('Escape');
    await expect(sendMenu(page)).toHaveCount(0);
    expect(await api.getPreference(request, specAdmin().token, SEND_MODE)).toBe('when_finished');

    await startHeld(page, dock, 'hold tool one');
    expect(await send(page, dock, 'before the reload')).toBe(202);
    const rows = rowsOf(dock);
    await expect(rows.getByText('When finished', { exact: true })).toHaveCount(1);

    await reloadReadingPreferences(page);
    await expect(rows).toHaveCount(1, { timeout: 15000 });
    expect(await send(page, dock, 'after the reload')).toBe(202);
    await expect(rows.getByText('When finished', { exact: true })).toHaveCount(2);
    await options.click();
    await expect(choice('When finished')).toBeChecked();
    await page.keyboard.press('Escape');
  });

  test('two pages on one chat show the same turn, waiting message and end', async ({ page, context, request }) => {
    const dock = await openGeneral(page);
    const other = await context.newPage();
    await other.goto('/admin/integrations');
    // The dock was saved open, so this page opens it by itself.
    const otherDock = other.getByTestId('dock');
    await expect(inputOf(otherDock)).toBeEnabled({ timeout: 15000 });

    await startHeld(page, dock, 'hold tool one');
    await expect(transcript(otherDock).first()).toHaveText('hold tool one', { timeout: 15000 });
    await expect(runningTool(otherDock)).toHaveText('get_items');
    await expect(stopOf(otherDock)).toBeEnabled();

    expect(await send(other, otherDock, 'from the other page')).toBe(202);
    for (const chat of [dock, otherDock]) {
      await expect(rowsOf(chat)).toHaveCount(1, { timeout: 15000 });
      await expect(rowsOf(chat)).toContainText('from the other page');
      await expect(rowsOf(chat).getByText('Next step', { exact: true })).toBeVisible();
    }

    await release(request);
    for (const chat of [dock, otherDock]) {
      await expect(transcript(chat)).toHaveText(['hold tool one', 'Looking', 'from the other page', 'Stub reply.'], { timeout: 15000 });
      await expect(rowsOf(chat)).toHaveCount(0);
      await untilIdle(chat);
      await expect(stopOf(chat)).toHaveCount(0);
    }
    await other.close();
  });

  test('a page loaded while a tool runs shows its line', async ({ page, request }) => {
    const dock = await openGeneral(page);
    await startHeld(page, dock, 'hold tool one');
    await reloadReadingPreferences(page);
    await expect(runningTool(dock)).toHaveText('get_items', { timeout: 15000 });
    await expect(stopOf(dock)).toBeEnabled();
    await release(request);
    await expect(transcript(dock)).toHaveText(['hold tool one', 'Looking', 'Stub reply.'], { timeout: 15000 });
    await untilIdle(dock);
    await expect(runningTool(dock)).toHaveCount(0);
  });

  test('an approval that waits is the only thing said to run, and a next step waits for it', async ({ page, request }) => {
    const dock = await openGeneral(page);
    const waits = dock.getByTestId('assistant-waits-approval');
    expect(await send(page, dock, 'close this')).toBe(201);
    await expect(waits).toBeVisible({ timeout: 15000 });
    await expect(runningTool(dock)).toHaveCount(0);
    await reloadReadingPreferences(page);
    await expect(waits).toBeVisible({ timeout: 15000 });
    await expect(runningTool(dock)).toHaveCount(0);

    expect(await send(page, dock, 'and this')).toBe(202);
    const row = rowsOf(dock);
    const held = async () => {
      await expect(row.getByText('Waits for the approval', { exact: true })).toBeVisible();
      await expect(row.getByRole('button', { name: 'Cancel', exact: true })).toBeVisible();
      expect(await given(request)).toEqual([['close this', 'started']]);
    };
    await held();
    // The API hands messages over in the background: one that went early would have gone by now.
    await page.waitForTimeout(NO_REQUEST_MS);
    await held();

    await dock.getByTestId('assistant-approval').getByRole('button', { name: 'Approve', exact: true }).click();
    await expect(dock.getByTestId('assistant-user-message')).toHaveText(['close this', 'and this'], { timeout: 15000 });
    await expect(row).toHaveCount(0);
    await untilIdle(dock);
    await expect(waits).toHaveCount(0);
    await expect(dock.getByText('Done, closed it.', { exact: true })).toHaveCount(1);
    // Whether it joined that turn or got the next one is the runner's to say; it went once.
    expect(await given(request)).toEqual([['close this', 'ended'], ['and this', 'ended']]);
  });

  test('the first message of an item chat leaves the focus in the field', async ({ page, request }) => {
    await page.goto(await newItemUrl(request, 'Typed on'));
    const dock = await openDock(page);
    await expect(inputOf(dock)).toBeEnabled({ timeout: 15000 });
    expect(await send(page, dock, 'first words')).toBe(201);
    await expect(dock.getByText('Stub reply.', { exact: true })).toHaveCount(1, { timeout: 15000 });
    await untilIdle(dock);
    // The box was locked while the chat was made, and has its focus back.
    await expect(inputOf(dock)).toBeFocused();
    await page.keyboard.type('more');
    await expect(inputOf(dock)).toHaveValue('more');
  });

  test('the first message of the temp chat leaves the focus in the field', async ({ page }) => {
    const temp = await openTempChat(page, await openGeneral(page));
    await expect(inputOf(temp)).toBeEnabled({ timeout: 15000 });
    expect(await send(page, temp, 'first words')).toBe(201);
    await expect(temp.getByText('Stub reply.', { exact: true })).toHaveCount(1, { timeout: 15000 });
    await untilIdle(temp);
    // The box was locked while the chat was made, and has its focus back.
    await expect(inputOf(temp)).toBeFocused();
  });

  test('the temp chat takes a message while it replies, and Stop', async ({ page, request }) => {
    const temp = await openTempChat(page, await openGeneral(page));
    await expect(inputOf(temp)).toBeEnabled({ timeout: 15000 });
    await startHeld(page, temp, 'hold tool one');
    expect(await send(page, temp, 'also this')).toBe(202);
    await expect(rowsOf(temp).getByText('Next step', { exact: true })).toBeVisible();
    await release(request);
    await expect(transcript(temp)).toHaveText(['hold tool one', 'Looking', 'also this', 'Stub reply.'], { timeout: 15000 });
    await expect(rowsOf(temp)).toHaveCount(0);
    await untilIdle(temp);

    await startHeld(page, temp, 'hold tool two');
    await stopOf(temp).click();
    await expect(stoppedOf(temp)).toHaveText(['Stopped'], { timeout: 15000 });
    await untilIdle(temp);
    await expect(temp).toBeVisible();
  });

  test('Escape in the temp chat stops the reply first, and closes the chat only with none', async ({ page }) => {
    test.setTimeout(90_000);
    const temp = await openTempChat(page, await openGeneral(page));
    await expect(inputOf(temp)).toBeEnabled({ timeout: 15000 });
    const interrupts = interruptsOf(page);

    // In the box.
    await startHeld(page, temp, 'hold tool one');
    await inputOf(temp).press('Escape');
    await expect(stoppedOf(temp)).toHaveCount(1, { timeout: 15000 });
    await untilIdle(temp);
    await expect(temp).toBeVisible();

    // With the focus outside the box, and the key held past the end of the reply it stopped.
    await startHeld(page, temp, 'hold tool two');
    await temp.getByRole('heading', { name: 'Temp chat', exact: true }).click();
    await expect(inputOf(temp)).not.toBeFocused();
    await page.keyboard.down('Escape');
    await expect(stoppedOf(temp)).toHaveCount(2, { timeout: 15000 });
    await untilIdle(temp);
    // Playwright marks a key that is down already as a repeat.
    await page.keyboard.down('Escape');
    await page.keyboard.down('Escape');
    await page.keyboard.up('Escape');
    await expect(temp).toBeVisible();
    expect(interrupts).toHaveLength(2);

    // With a picker open, Escape is the picker's.
    await startHeld(page, temp, 'hold tool three');
    for (const [key, picker] of [['/', skillPicker(page)], ['@', tagPicker(page)]] as const) {
      await inputOf(temp).fill('');
      await inputOf(temp).pressSequentially(key);
      await expect(picker).toBeVisible();
      await inputOf(temp).press('Escape');
      await expect(picker).toHaveCount(0);
    }
    await page.waitForTimeout(NO_REQUEST_MS);
    expect(interrupts).toHaveLength(2);
    await expect(runningTool(temp)).toHaveText('get_items');
    await inputOf(temp).press('Escape');
    await expect(stoppedOf(temp)).toHaveCount(3, { timeout: 15000 });
    await untilIdle(temp);
    await expect(temp).toBeVisible();

    // Nothing runs any more.
    await page.keyboard.press('Escape');
    await expect(temp).toBeHidden();
    expect(interrupts).toHaveLength(3);
  });

  test('with an older runner the box is locked while it replies, with no send modes and no Stop', async ({ page, request }) => {
    await setStubSteer(request, false);
    const dock = await openGeneral(page);
    const options = dock.getByRole('button', { name: 'Send options', exact: true });
    await expect(inputOf(dock)).toBeEnabled({ timeout: 15000 });
    await expect(options).toHaveCount(0);

    expect(await send(page, dock, 'hold tool one')).toBe(201);
    await expect(runningTool(dock)).toHaveText('get_items', { timeout: 15000 });
    const locked = async () => {
      await expect(inputOf(dock)).toBeDisabled();
      await expect(options).toHaveCount(0);
      await expect(stopOf(dock)).toHaveCount(0);
    };
    await locked();
    await reloadReadingPreferences(page);
    await expect(runningTool(dock)).toHaveText('get_items', { timeout: 15000 });
    await locked();

    await release(request);
    await expect(transcript(dock)).toHaveText(['hold tool one', 'Looking', 'Stub reply.'], { timeout: 15000 });
    await expect(inputOf(dock)).toBeEnabled();
    expect(await send(page, dock, 'another')).toBe(201);
    await expect(transcript(dock)).toHaveText(['hold tool one', 'Looking', 'Stub reply.', 'another', 'Stub reply.'], { timeout: 15000 });
    await untilIdle(dock);
  });

  test('a pick on a screen goes with a message sent while the agent replies', async ({ page, request }) => {
    await page.goto(await newItemUrl(request, 'Picked mid-turn'));
    const dock = await openDock(page);
    const tabs = dock.getByTestId('dock-tabs');
    await tabs.getByRole('button', { name: 'Chat with another agent', exact: true }).click();
    await page
      .getByRole('menu', { name: 'Agents to chat with', exact: true })
      .getByRole('menuitem', { name: new RegExp(`^${AGENT_NAME}`) })
      .click();
    await expect(tabs.getByRole('button', { name: AGENT_NAME, exact: true })).toHaveAttribute('aria-pressed', 'true');
    await expect(inputOf(dock)).toBeEnabled({ timeout: 15000 });
    expect(await send(page, dock, 'show screen')).toBe(201);
    await expect(dock.getByText('Showed it.', { exact: true })).toHaveCount(1, { timeout: 15000 });
    await untilIdle(dock);

    await startHeld(page, dock, 'hold tool one');
    await page.frameLocator('iframe[data-testid="screen-frame"]').getByText('B · Over').click();
    const held = dock.getByTestId('assistant-pick-chip');
    await expect(held).toHaveText(['Screen 1: B · Over']);
    expect(await send(page, dock, 'with that one')).toBe(202);
    await expect(held).toHaveCount(0);
    const row = rowsOf(dock);
    await expect(row).toContainText('with that one');
    await expect(row.getByTestId('waiting-row-pick')).toHaveText(['Screen 1: B · Over']);

    await release(request);
    await expect(row).toHaveCount(0, { timeout: 15000 });
    await expect(dock.getByTestId('assistant-user-pick')).toHaveText(['Screen 1: B · Over']);
    await untilIdle(dock);
    const line = (await stubTurns(request)).find((t) => t.text.endsWith('with that one'));
    expect(line?.text).toContain('[Weaver screen picks');
    expect(line?.text).toContain('- Screen 1 "Pick a layout": choice "b", text "B · Over"');
  });
});
