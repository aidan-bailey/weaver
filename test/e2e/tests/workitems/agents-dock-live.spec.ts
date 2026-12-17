import type { Page } from '@playwright/test';
import { test, expect, getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';
import {
  loomSessionId, pushStubTurn, sendAgentReply, setStubState, setUpAgentItem, startAgentAndWait,
} from '../../lib/loom';

const FIRST_TURN = 'I read the item and have a question before I start.';
const QUESTION = 'Which approach should I take?';
const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';

const dockOf = (page: Page) => page.getByRole('complementary', { name: 'Agents', exact: true });

/** Arm before the `goto` that opens the item's page: the stream opens once the dock shows the agent's chat. */
const streamOpened = (page: Page) => page.waitForResponse((r) => r.url().includes('/agent-session/stream'));

/** Opens the item's page and its Agents dock, which shows the item's agent chat; resolves once the chat has its first turn. */
async function openChat(page: Page, projectKey: string, itemNumber: number): Promise<void> {
  await page.goto(`/d/projects/${projectKey}/items/${itemNumber}`);
  await page.getByRole('button', { name: 'Agents panel', exact: true }).click();
  await expect(dockOf(page).getByText(FIRST_TURN)).toBeVisible({ timeout: 15000 });
}

// What the chat shows while its agent runs and its question stays open is the stream's doing: the stub's session never
// reaches Running in these tests but the busy one, and a waiting session is not polled for turns.
test.describe('The open agent chat follows its session live', () => {
  test.use({ viewport: { width: 1440, height: 900 } });

  test('a pushed turn shows in the open chat without a poll', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(60_000);
    const { repo, item } = await setUpAgentItem(request, testUser, testProject);
    try {
      await startAgentAndWait(request, testUser, testProject.key, item.item_number);
      const id = await loomSessionId(request, testUser, testProject.key, item.item_number);

      const opened = streamOpened(page);
      await openChat(page, testProject.key, item.item_number);
      await opened;

      await pushStubTurn(request, id, 'from the stream');
      await expect(dockOf(page).getByText('Pushed: from the stream')).toBeVisible({ timeout: 3000 });
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });

  test('a status change reaches the chat and the dock list', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(60_000);
    const { repo, item, displayId } = await setUpAgentItem(request, testUser, testProject);
    try {
      await startAgentAndWait(request, testUser, testProject.key, item.item_number);
      await sendAgentReply(request, testUser.token, testProject.key, item.item_number, 'hello');
      const id = await loomSessionId(request, testUser, testProject.key, item.item_number);
      const res = await request.get(`${BASE_URL}/api/v1/default/projects/${testProject.key}/items/${item.item_number}/agent-session`, {
        headers: { Authorization: `Bearer ${testUser.token}` },
      });
      const title: string = (await res.json()).data.session.title;

      const opened = streamOpened(page);
      await openChat(page, testProject.key, item.item_number);
      await opened;
      const dock = dockOf(page);
      // The pane shows this session: its title, and its status badge beside it.
      await expect(dock.getByText(title, { exact: true })).toBeVisible();
      const paneBadge = dock.getByTestId('agent-pane-status');
      await expect(paneBadge).toHaveText('Your turn');

      // your_turn -> working keeps the user waiting-on flag, so only the stream refreshes the list inside its 30 s poll.
      await setStubState(request, id, { status: 'Running', group: 'working' });
      await expect(paneBadge).toHaveText('Working', { timeout: 3000 });
      await dock.getByTestId('dock-top-line').click();
      await expect(dock.getByTestId('dock-list').locator(`[data-row-key="default/${displayId}"]`)).toContainText('Agent: Working', { timeout: 3000 });
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });

  test('an opened ask shows in the needs-you box', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(60_000);
    const { repo, item } = await setUpAgentItem(request, testUser, testProject);
    try {
      await startAgentAndWait(request, testUser, testProject.key, item.item_number);
      const id = await loomSessionId(request, testUser, testProject.key, item.item_number);
      const opened = streamOpened(page);
      await openChat(page, testProject.key, item.item_number);
      await opened;
      const dock = dockOf(page);
      await expect(dock.getByText(QUESTION)).toBeVisible({ timeout: 15000 });

      // A reply never clears the stub's open ask, so clear it directly: the chat then drops the question.
      await setStubState(request, id, { ask: false, status: 'Ready', group: 'your_turn', verdict: 'waiting' });
      await expect(dock.getByText(QUESTION)).toBeHidden({ timeout: 10000 });

      await setStubState(request, id, { ask: true, status: 'Prompting', group: 'needs_you', verdict: 'needs_you' });
      await expect(dock.getByText(QUESTION)).toBeVisible({ timeout: 3000 });
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });

  for (const [name, fulfil] of [
    ['the relay down', { status: 503, contentType: 'application/json', body: '{"error":{"code":"unavailable","message":"x"}}' }],
    ['loom without a stream', { status: 200, contentType: 'text/event-stream', body: 'event: ready\ndata: {"live":false}\n\n' }],
  ] as const) {
    test(`with ${name}, the chat polls and says nothing`, async ({ page, request, testUser, testProject }) => {
      test.setTimeout(60_000);
      const { repo, item } = await setUpAgentItem(request, testUser, testProject);
      try {
        await startAgentAndWait(request, testUser, testProject.key, item.item_number);
        await sendAgentReply(request, testUser.token, testProject.key, item.item_number, '[e2e] busy');
        const id = await loomSessionId(request, testUser, testProject.key, item.item_number);

        await page.route('**/agent-session/stream', (route) => route.fulfill(fulfil));
        const opened = streamOpened(page);
        await openChat(page, testProject.key, item.item_number);
        await opened;

        // The session is Running, so the chat polls its turns every 5 s.
        await pushStubTurn(request, id, 'by the poll');
        const dock = dockOf(page);
        await expect(dock.getByText('Pushed: by the poll')).toBeVisible({ timeout: 12000 });
        await expect(dock.getByRole('alert')).toHaveCount(0);
        await expect(dock.getByText('Couldn\'t read the conversation.')).toHaveCount(0);
      } finally {
        await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
      }
    });
  }
});
