import { randomUUID } from 'crypto';
import type { APIRequestContext, Locator, Page } from '@playwright/test';
import { test, expect, getAdminToken, type TestProject, type TestUser } from '../../lib/fixtures';
import * as api from '../../lib/api';
import {
  createLoggedInUser, deliverStubMessage, loomSessionId, pushStubTurn, sendAgentReply, setStubState, setUpAgentItem,
  startAgentAndWait, stubSessions,
} from '../../lib/loom';
import { reloadReadingPreferences } from '../../lib/preferences';

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';
const FIRST_TURN = 'I read the item and have a question before I start.';
const SEND_ROUTE = '**/agent-session/send';
/** A turn is running, and loom holds what is sent. */
const WORKING = { status: 'Running', group: 'working', ask: false, hold: true };

const dockOf = (page: Page) => page.getByRole('complementary', { name: 'Agents', exact: true });
const rowsOf = (dock: Locator) => dock.getByTestId('waiting-row');
const turnsOf = (dock: Locator) => dock.getByTestId('agent-turns');
const replyOf = (dock: Locator) => dock.getByLabel('Reply', { exact: true });
const stopOf = (dock: Locator) => dock.getByRole('button', { name: 'Stop', exact: true });
const optionsOf = (dock: Locator) => dock.getByRole('button', { name: 'Send options', exact: true });
/** The menu beside Send, which hangs off the page's body, not the dock. */
const menuOf = (page: Page) => page.getByRole('menu', { name: 'Send options', exact: true });

/** Opens the item's page and its Agents dock, which shows the item's agent chat; resolves once the chat has `turn`. */
async function openChat(page: Page, projectKey: string, itemNumber: number, turn = FIRST_TURN): Promise<void> {
  await page.goto(`/d/projects/${projectKey}/items/${itemNumber}`);
  // Saved before anything reloads the page, so the dock is open again then.
  const saved = page.waitForResponse((r) => r.request().method() === 'PUT' && r.url().includes('/user/preferences/dock_open'));
  await page.getByRole('button', { name: 'Agents panel', exact: true }).click();
  await saved;
  await expect(dockOf(page).getByText(turn)).toBeVisible({ timeout: 15000 });
}

/** Reloads the page, which comes back with the dock open on the chat. */
async function reloadChat(page: Page): Promise<void> {
  await reloadReadingPreferences(page);
  await expect(turnsOf(dockOf(page)).getByText(FIRST_TURN)).toBeVisible({ timeout: 15000 });
}

/** Starts an agent on a new item, hands the test its loom session, and deletes the item's repository afterwards. */
async function withAgent(
  request: APIRequestContext,
  testUser: TestUser,
  testProject: TestProject,
  run: (agent: { itemNumber: number; id: number }) => Promise<void>,
): Promise<void> {
  const { repo, item } = await setUpAgentItem(request, testUser, testProject);
  try {
    await startAgentAndWait(request, testUser, testProject.key, item.item_number);
    const id = await loomSessionId(request, testUser, testProject.key, item.item_number);
    await run({ itemNumber: item.item_number, id });
  } finally {
    await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
  }
}

/** Opens the chat with turns enough that the pane scrolls, at its end. */
async function openLongChat(page: Page, request: APIRequestContext, projectKey: string, itemNumber: number, id: number): Promise<void> {
  for (let i = 1; i <= 30; i++) await pushStubTurn(request, id, `filler ${i}`);
  await openChat(page, projectKey, itemNumber, 'Pushed: filler 30');
  expect(await turnsOf(dockOf(page)).evaluate((el) => el.scrollHeight > 2 * el.clientHeight)).toBe(true);
}

/** Keeps the app's sends from reaching the server until the returned function is called. */
async function holdSends(page: Page): Promise<() => void> {
  let release!: () => void;
  const released = new Promise<void>((resolve) => { release = resolve; });
  await page.route(SEND_ROUTE, async (route) => {
    await released;
    await route.continue();
  });
  return release;
}

async function send(dock: Locator, text: string): Promise<void> {
  await replyOf(dock).fill(text);
  await dock.getByRole('button', { name: 'Send', exact: true }).click();
}

/** Sends `text` in the mode picked from the menu beside Send. */
async function sendAs(page: Page, text: string, mode: 'Next step' | 'Now' | 'When finished'): Promise<void> {
  const dock = dockOf(page);
  await replyOf(dock).fill(text);
  await optionsOf(dock).click();
  await menuOf(page).getByRole('menuitem', { name: mode, exact: true }).click();
}

/** Types `text` in the box and presses `key` there. */
async function sendByKey(dock: Locator, text: string, key: 'Enter' | 'Control+Enter'): Promise<void> {
  await replyOf(dock).fill(text);
  await replyOf(dock).press(key);
}

/** What the browser's storage holds of the messages it may draw as read mid-turn. */
function steeredRecords(page: Page): Promise<string> {
  return page.evaluate(() =>
    Object.entries(localStorage).filter(([key]) => key.startsWith('weaver_agent_steered:')).map(([, value]) => value).join(),
  );
}

/** The page's requests to stop a turn, from now on. */
function interruptRequests(page: Page): string[] {
  const sent: string[] = [];
  page.on('request', (r) => {
    if (r.method() === 'POST' && new URL(r.url()).pathname.endsWith('/agent-session/interrupt')) sent.push(r.url());
  });
  return sent;
}

/** What loom holds for the session and what it was sent. */
async function stubSession(request: APIRequestContext, id: number) {
  const session = (await stubSessions(request)).find((s) => s.id === id);
  if (!session) throw new Error(`the loom stub has no session ${id}`);
  return session;
}

/** The texts loom holds for the session, oldest first. */
async function heldTexts(request: APIRequestContext, id: number): Promise<string[]> {
  return (await stubSession(request, id)).undelivered.map((m) => m.text);
}

test.describe('A message sent from the agent chat', () => {
  test.use({ viewport: { width: 1440, height: 900 } });

  test('a sent message is on screen and the box is empty before the server answers', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(60_000);
    await withAgent(request, testUser, testProject, async ({ itemNumber }) => {
      await openChat(page, testProject.key, itemNumber);
      const dock = dockOf(page);
      const release = await holdSends(page);

      await send(dock, 'first note');
      await expect(rowsOf(dock)).toContainText('first note');
      await expect(rowsOf(dock)).toContainText('Sending…');
      await expect(dock.getByLabel('Reply', { exact: true })).toHaveValue('');

      release();
      await expect(dock.getByText('Noted: first note')).toBeVisible({ timeout: 15000 });
      await expect(rowsOf(dock)).toHaveCount(0);
      await expect(dock.getByText('first note', { exact: true })).toHaveCount(1);
    });
  });

  test('a message sent while the agent works waits, then its turn takes its place, once', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(60_000);
    await withAgent(request, testUser, testProject, async ({ itemNumber, id }) => {
      await setStubState(request, id, { status: 'Running', group: 'working', hold: true });
      await openChat(page, testProject.key, itemNumber);
      const dock = dockOf(page);

      await send(dock, 'mid turn');
      await expect(rowsOf(dock)).toHaveCount(1);
      await expect(rowsOf(dock)).toContainText('mid turn');
      await expect(rowsOf(dock)).toContainText('Next step');

      await expect.poll(async () => (await stubSession(request, id)).undelivered.length).toBe(1);
      const [message] = (await stubSession(request, id)).undelivered;
      await deliverStubMessage(request, id, message.id, 'turn');

      await expect(dock.getByText('Noted: mid turn')).toBeVisible({ timeout: 15000 });
      await expect(rowsOf(dock)).toHaveCount(0);
      await expect(turnsOf(dock).getByText('mid turn', { exact: true })).toHaveCount(1);
    });
  });

  test('a failed send stays with its error and a Retry', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(90_000);
    await withAgent(request, testUser, testProject, async ({ itemNumber, id }) => {
      await openLongChat(page, request, testProject.key, itemNumber, id);
      const dock = dockOf(page);
      await page.route(SEND_ROUTE, (route) => route.fulfill({
        status: 502, contentType: 'application/json', body: '{"error":{"code":"loom_unreachable","message":"x"}}',
      }), { times: 1 });

      await send(dock, 'will fail');
      await expect(rowsOf(dock)).toContainText('Not sent');
      await expect(dock.getByLabel('Reply', { exact: true })).toHaveValue('');
      // The row grows as it fails; in a full pane its buttons must not end up below the fold.
      const retry = rowsOf(dock).getByRole('button', { name: 'Retry', exact: true });
      await expect(retry).toBeInViewport({ ratio: 1 });
      await expect(rowsOf(dock).getByRole('button', { name: 'Dismiss', exact: true })).toBeInViewport({ ratio: 1 });

      await retry.click();
      await expect(dock.getByText('Noted: will fail')).toBeVisible({ timeout: 15000 });
      await expect(rowsOf(dock)).toHaveCount(0);
    });
  });

  test('sending while scrolled up brings the message into view', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(90_000);
    await withAgent(request, testUser, testProject, async ({ itemNumber, id }) => {
      await openLongChat(page, request, testProject.key, itemNumber, id);
      const dock = dockOf(page);
      const turns = turnsOf(dock);
      await turns.evaluate((el) => { el.scrollTop = 0; });
      await expect(dock.getByText('Pushed: filler 30')).not.toBeInViewport();
      const release = await holdSends(page);

      await send(dock, 'from the top');
      await expect(rowsOf(dock)).toContainText('from the top');
      await expect(rowsOf(dock)).toBeInViewport();

      release();
      await expect(dock.getByText('Noted: from the top')).toBeVisible({ timeout: 15000 });
      await expect(dock.getByText('Noted: from the top')).toBeInViewport();
    });
  });

  test('against a loom without the list a sent message still shows at once', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(60_000);
    await withAgent(request, testUser, testProject, async ({ itemNumber, id }) => {
      // It would hold the message too, had it the list: without one the message is a turn at once.
      await setStubState(request, id, { legacy: true, hold: true });
      await openChat(page, testProject.key, itemNumber);
      const dock = dockOf(page);
      const release = await holdSends(page);

      await send(dock, 'old loom');
      await expect(rowsOf(dock)).toContainText('old loom');
      await expect(dock.getByLabel('Reply', { exact: true })).toHaveValue('');

      release();
      await expect(dock.getByText('Noted: old loom')).toBeVisible({ timeout: 15000 });
      await expect(rowsOf(dock)).toHaveCount(0);
      expect((await stubSession(request, id)).sends).toEqual([{ text: 'old loom' }]);
    });
  });

  test('each mode reaches loom with that mode', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(60_000);
    await withAgent(request, testUser, testProject, async ({ itemNumber, id }) => {
      await setStubState(request, id, WORKING);
      await openChat(page, testProject.key, itemNumber);
      const dock = dockOf(page);

      await sendByKey(dock, 'one', 'Enter');
      await expect.poll(() => heldTexts(request, id)).toEqual(['one']);
      await sendAs(page, 'two', 'When finished');
      await expect.poll(() => heldTexts(request, id)).toEqual(['one', 'two']);
      await expect(rowsOf(dock)).toHaveCount(2);

      // Now: held, then the turn is cut, and everything that waited goes in.
      await sendByKey(dock, 'three', 'Control+Enter');
      await expect.poll(async () => (await stubSession(request, id)).interrupts).toBe(1);
      const session = await stubSession(request, id);
      expect(session.sends).toEqual([
        { text: 'one', mode: 'next_step' },
        { text: 'two', mode: 'when_finished' },
        { text: 'three', mode: 'when_finished' },
      ]);
      expect(session.undelivered).toEqual([]);
      await expect(dock.getByText('Noted: three')).toBeVisible({ timeout: 15000 });
      await expect(rowsOf(dock)).toHaveCount(0, { timeout: 15000 });
    });
  });

  test('Stop ends the turn, the chat says so, and the next message works', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(90_000);
    await withAgent(request, testUser, testProject, async ({ itemNumber, id }) => {
      await setStubState(request, id, WORKING);
      await openChat(page, testProject.key, itemNumber);
      const dock = dockOf(page);
      await pushStubTurn(request, id, 'before stop');
      await expect(dock.getByText('Pushed: before stop')).toBeVisible({ timeout: 15000 });
      await sendAs(page, 'waits for the stop', 'When finished');
      await expect.poll(() => heldTexts(request, id)).toEqual(['waits for the stop']);
      const stopped = turnsOf(dock).getByTestId('turn-stopped');
      await expect(stopped).toHaveCount(0);

      await stopOf(dock).click();
      await expect(stopped).toBeVisible({ timeout: 15000 });
      await expect(stopOf(dock)).toHaveCount(0);
      await expect(dock.getByText('Noted: waits for the stop')).toBeVisible({ timeout: 15000 });
      const session = await stubSession(request, id);
      expect(session.interrupts).toBe(1);
      expect(session.interrupted_at).not.toBe('');
      // The line follows the turn that was cut, the last to begin by loom's time for the stop, not the one that waited.
      const cut = turnsOf(dock).locator('article').filter({ has: page.getByTestId('turn-stopped') });
      await expect(cut).toContainText('Pushed: before stop');

      await setStubState(request, id, { hold: false });
      await send(dock, 'after stop');
      await expect(dock.getByText('Noted: after stop')).toBeVisible({ timeout: 15000 });
      await expect(stopped).toHaveCount(1);
      await expect(cut).toContainText('Pushed: before stop');
    });
  });

  test('Escape in the box stops the turn, and in the open menu only closes the menu', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(60_000);
    await withAgent(request, testUser, testProject, async ({ itemNumber, id }) => {
      await setStubState(request, id, WORKING);
      await openChat(page, testProject.key, itemNumber);
      const dock = dockOf(page);
      const stops = interruptRequests(page);
      await expect(stopOf(dock)).toBeVisible();

      await replyOf(dock).fill('not yet');
      await optionsOf(dock).click();
      await expect(menuOf(page).getByRole('menuitem', { name: 'Next step', exact: true })).toBeFocused();
      await page.keyboard.press('Escape');
      await expect(menuOf(page)).toHaveCount(0);
      // A bounded wait: a stop would have gone out with the key.
      await page.waitForTimeout(2000);
      expect(stops).toEqual([]);

      await replyOf(dock).press('Escape');
      await expect.poll(async () => (await stubSession(request, id)).interrupts).toBe(1);
      expect(stops).toHaveLength(1);
      await expect(turnsOf(dock).getByTestId('turn-stopped')).toBeVisible({ timeout: 15000 });
      await expect(replyOf(dock)).toHaveValue('not yet');
    });
  });

  test('a held message can be cancelled, and another sent now', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(60_000);
    await withAgent(request, testUser, testProject, async ({ itemNumber, id }) => {
      await setStubState(request, id, WORKING);
      await openChat(page, testProject.key, itemNumber);
      const dock = dockOf(page);
      // Each send is answered before its row is acted on: loom lists a message before the browser hears of it.
      for (const text of ['drop me', 'hurry me']) {
        const answered = page.waitForResponse(SEND_ROUTE);
        await sendAs(page, text, 'When finished');
        await (await answered).finished();
      }
      await expect.poll(() => heldTexts(request, id)).toEqual(['drop me', 'hurry me']);
      const dropped = rowsOf(dock).filter({ hasText: 'drop me' });
      const hurried = rowsOf(dock).filter({ hasText: 'hurry me' });

      await dropped.getByRole('button', { name: 'Cancel', exact: true }).click();
      await expect(dropped).toHaveCount(0);
      await expect.poll(() => heldTexts(request, id)).toEqual(['hurry me']);

      await hurried.getByRole('button', { name: 'Send now', exact: true }).click();
      await expect(dock.getByText('Noted: hurry me')).toBeVisible({ timeout: 15000 });
      await expect(rowsOf(dock)).toHaveCount(0, { timeout: 15000 });
      expect((await stubSession(request, id)).interrupts).toBe(1);
      await expect(dock.getByText('drop me')).toHaveCount(0);
    });
  });

  test('a held message still shows after a reload', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(60_000);
    await withAgent(request, testUser, testProject, async ({ itemNumber, id }) => {
      await setStubState(request, id, WORKING);
      await openChat(page, testProject.key, itemNumber);
      const dock = dockOf(page);
      await sendAs(page, 'outlasts the page', 'When finished');
      await expect.poll(() => heldTexts(request, id)).toEqual(['outlasts the page']);

      await reloadChat(page);
      await expect(rowsOf(dock)).toContainText('outlasts the page', { timeout: 15000 });
      await expect(rowsOf(dock)).toContainText('When finished');
      await expect(rowsOf(dock)).toHaveCount(1);
    });
  });

  test('a message read mid-turn stays in the transcript across a reload', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(90_000);
    await withAgent(request, testUser, testProject, async ({ itemNumber, id }) => {
      await setStubState(request, id, WORKING);
      await openChat(page, testProject.key, itemNumber);
      const dock = dockOf(page);
      await sendByKey(dock, 'steer me', 'Enter');
      await expect.poll(() => heldTexts(request, id)).toEqual(['steer me']);
      const [message] = (await stubSession(request, id)).undelivered;
      // The browser keeps its record once the send is answered, which is after loom lists it: a reload before that
      // would lose the message.
      await expect.poll(() => steeredRecords(page)).toContain(message.id);

      // Loom still lists it, and this browser still follows it.
      await reloadChat(page);
      await expect(rowsOf(dock)).toContainText('steer me', { timeout: 15000 });

      // No turn will ever show it: only the browser's record can.
      await deliverStubMessage(request, id, message.id, 'step');
      const steered = turnsOf(dock).getByTestId('steered-message');
      await expect(steered).toContainText('steer me', { timeout: 15000 });
      await expect(rowsOf(dock)).toHaveCount(0);

      await reloadChat(page);
      await expect(steered).toContainText('steer me', { timeout: 15000 });
      await expect(rowsOf(dock)).toHaveCount(0);
    });
  });

  test('the default mode changes what Enter does', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(60_000);
    await withAgent(request, testUser, testProject, async ({ itemNumber, id }) => {
      await setStubState(request, id, WORKING);
      await openChat(page, testProject.key, itemNumber);
      const dock = dockOf(page);
      const choice = (name: string) => menuOf(page).getByRole('menuitemradio', { name, exact: true });

      await optionsOf(dock).click();
      const saved = page.waitForResponse((r) => r.request().method() === 'PUT' && r.url().endsWith('/user/preferences/chat_send_mode'));
      await choice('When finished').click();
      await saved;
      await page.keyboard.press('Escape');
      await sendByKey(dock, 'held by default', 'Enter');
      await expect.poll(async () => (await stubSession(request, id)).sends).toEqual([{ text: 'held by default', mode: 'when_finished' }]);

      await reloadChat(page);
      await optionsOf(dock).click();
      await expect(choice('When finished')).toHaveAttribute('aria-checked', 'true');
      await expect(choice('Next step')).toHaveAttribute('aria-checked', 'false');
    });
  });

  test('a refused stop says why', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(60_000);
    await withAgent(request, testUser, testProject, async ({ itemNumber, id }) => {
      await setStubState(request, id, { ...WORKING, interrupt_refuse: 'an ask is open' });
      await openChat(page, testProject.key, itemNumber);
      const dock = dockOf(page);

      await stopOf(dock).click();
      await expect(dock.getByText('an ask is open')).toBeVisible({ timeout: 15000 });
      await expect(stopOf(dock)).toBeEnabled();
      await expect(turnsOf(dock).getByTestId('turn-stopped')).toHaveCount(0);
      expect((await stubSession(request, id)).interrupts).toBe(0);
    });
  });

  test('a refused now leaves the message waiting and says why', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(60_000);
    await withAgent(request, testUser, testProject, async ({ itemNumber, id }) => {
      await setStubState(request, id, { ...WORKING, interrupt_refuse: 'an ask is open' });
      await openChat(page, testProject.key, itemNumber);
      const dock = dockOf(page);

      const answered = page.waitForResponse(SEND_ROUTE);
      await sendByKey(dock, 'cut in', 'Control+Enter');
      await (await answered).finished();
      // Loom took the message and holds it; only the cut was refused.
      await expect(dock.getByRole('status').filter({ hasText: 'The message waits' })).toContainText('an ask is open', { timeout: 15000 });
      await expect(rowsOf(dock)).toHaveCount(1);
      await expect(rowsOf(dock)).toContainText('cut in');
      await expect(rowsOf(dock).getByRole('button', { name: 'Send now', exact: true })).toBeVisible();
      expect(await heldTexts(request, id)).toEqual(['cut in']);
      expect((await stubSession(request, id)).interrupts).toBe(0);
    });
  });

  test('an older loom has no menu and no Stop', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(60_000);
    await withAgent(request, testUser, testProject, async ({ itemNumber, id }) => {
      await setStubState(request, id, { status: 'Running', group: 'working', ask: false, legacy: true });
      await openChat(page, testProject.key, itemNumber);
      const dock = dockOf(page);
      // The box is drawn from the session, so what it lacks is settled once it shows.
      await expect(replyOf(dock)).toBeVisible();
      await expect(optionsOf(dock)).toHaveCount(0);
      await expect(stopOf(dock)).toHaveCount(0);

      await send(dock, 'plain note');
      await expect(dock.getByText('Noted: plain note')).toBeVisible({ timeout: 15000 });
      expect((await stubSession(request, id)).sends).toEqual([{ text: 'plain note' }]);
    });
  });

  test('a viewer sees a waiting message without its buttons', async ({ browser, request, testUser, testProject }) => {
    test.setTimeout(90_000);
    await withAgent(request, testUser, testProject, async ({ itemNumber, id }) => {
      const viewer = await createLoggedInUser(request, getAdminToken(), `e2e-viewer-${randomUUID().slice(0, 8)}@test.local`, 'E2E Viewer');
      const context = await browser.newContext({
        viewport: { width: 1440, height: 900 },
        storageState: { cookies: [], origins: [{ origin: BASE_URL, localStorage: [{ name: 'weaver_token', value: viewer.token }] }] },
      });
      try {
        await api.addMember(request, testUser.token, testProject.key, viewer.id, 'viewer');
        await setStubState(request, id, WORKING);
        await sendAgentReply(request, testUser.token, testProject.key, itemNumber, 'for a viewer to read');
        const viewerPage = await context.newPage();
        await openChat(viewerPage, testProject.key, itemNumber);
        const dock = dockOf(viewerPage);

        // Said once the role is known; until then the box is drawn, disabled.
        await expect(dock.getByText('You can view this session but not answer it.')).toBeVisible({ timeout: 15000 });
        await expect(rowsOf(dock)).toContainText('for a viewer to read');
        await expect(rowsOf(dock)).toContainText('When finished');
        await expect(rowsOf(dock).getByRole('button')).toHaveCount(0);
        await expect(replyOf(dock)).toHaveCount(0);
      } finally {
        await context.close();
        await api.deactivateUser(request, getAdminToken(), viewer.id).catch(() => {});
      }
    });
  });
});
