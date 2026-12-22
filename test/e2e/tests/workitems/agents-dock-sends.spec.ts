import type { APIRequestContext, Locator, Page } from '@playwright/test';
import { test, expect, getAdminToken, type TestProject, type TestUser } from '../../lib/fixtures';
import * as api from '../../lib/api';
import {
  deliverStubMessage, loomSessionId, pushStubTurn, setStubState, setUpAgentItem, startAgentAndWait, stubSessions,
} from '../../lib/loom';

const FIRST_TURN = 'I read the item and have a question before I start.';
const SEND_ROUTE = '**/agent-session/send';

const dockOf = (page: Page) => page.getByRole('complementary', { name: 'Agents', exact: true });
const rowsOf = (dock: Locator) => dock.getByTestId('waiting-row');
const turnsOf = (dock: Locator) => dock.getByTestId('agent-turns');

/** Opens the item's page and its Agents dock, which shows the item's agent chat; resolves once the chat has `turn`. */
async function openChat(page: Page, projectKey: string, itemNumber: number, turn = FIRST_TURN): Promise<void> {
  await page.goto(`/d/projects/${projectKey}/items/${itemNumber}`);
  await page.getByRole('button', { name: 'Agents panel', exact: true }).click();
  await expect(dockOf(page).getByText(turn)).toBeVisible({ timeout: 15000 });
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
  await dock.getByLabel('Reply', { exact: true }).fill(text);
  await dock.getByRole('button', { name: 'Send', exact: true }).click();
}

/** What loom holds for the session and what it was sent. */
async function stubSession(request: APIRequestContext, id: number) {
  const session = (await stubSessions(request)).find((s) => s.id === id);
  if (!session) throw new Error(`the loom stub has no session ${id}`);
  return session;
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
      await expect(rowsOf(dock)).toContainText('When finished');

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
      await setStubState(request, id, { legacy: true });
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
});
