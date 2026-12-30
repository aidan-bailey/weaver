// The loom agent's chat in the Agents dock, as the agents-dock specs drive it.
import { randomUUID } from 'crypto';
import { expect, type APIRequestContext, type Locator, type Page } from '@playwright/test';
import * as api from './api';
import { getAdminToken, type TestProject, type TestUser } from './fixtures';
import { loomSessionId, setUpAgentItem, startAgentAndWait, stubSessions, type StubSession } from './loom';

export const FIRST_TURN = 'I read the item and have a question before I start.';
export const SEND_ROUTE = '**/agent-session/send';
/** For `setStubState`: a turn is running, and loom holds what is sent. */
export const WORKING = { status: 'Running', group: 'working', ask: false, hold: true };
/** For `setStubState`: the agent is free, so a command runs at once. A new session has its question open, and one waits. */
export const IDLE = { status: 'Ready', group: 'your_turn', ask: false };

export const dockOf = (page: Page) => page.getByRole('complementary', { name: 'Agents', exact: true });
export const rowsOf = (dock: Locator) => dock.getByTestId('waiting-row');
export const turnsOf = (dock: Locator) => dock.getByTestId('agent-turns');
export const replyOf = (dock: Locator) => dock.getByLabel('Reply', { exact: true });
/** The menu beside Send, which hangs off the page's body, not the dock. */
export const menuOf = (page: Page) => page.getByRole('menu', { name: 'Send options', exact: true });

/** Opens the item's page and its Agents dock, which shows the item's agent chat; resolves once the chat has `turn`. */
export async function openChat(page: Page, projectKey: string, itemNumber: number, turn = FIRST_TURN): Promise<void> {
  await page.goto(`/d/projects/${projectKey}/items/${itemNumber}`);
  // Saved before anything reloads the page, so the dock is open again then.
  const saved = page.waitForResponse((r) => r.request().method() === 'PUT' && r.url().includes('/user/preferences/dock_open'));
  await page.getByRole('button', { name: 'Agents panel', exact: true }).click();
  await saved;
  await expect(dockOf(page).getByText(turn)).toBeVisible({ timeout: 15000 });
}

/** Starts an agent on a new item, hands the test its loom session, and deletes the item's repository afterwards. */
export async function withAgent(
  request: APIRequestContext,
  testUser: TestUser,
  testProject: TestProject,
  run: (agent: { itemNumber: number; id: number; repoId: string }) => Promise<void>,
): Promise<void> {
  const { repo, item } = await setUpAgentItem(request, testUser, testProject);
  try {
    await startAgentAndWait(request, testUser, testProject.key, item.item_number);
    const id = await loomSessionId(request, testUser, testProject.key, item.item_number);
    await run({ itemNumber: item.item_number, id, repoId: repo.id });
  } finally {
    await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
  }
}

/** Starts an agent on a second item in the repository `withAgent` made, and gives that item's display ID. */
export async function startOtherAgent(request: APIRequestContext, testUser: TestUser, projectKey: string, repoId: string): Promise<string> {
  const { item_number: number } = await api.createWorkItem(request, testUser.token, projectKey, {
    title: 'Second agent item', type: 'task', repository_ids: [repoId], assignee_id: testUser.id,
  });
  await startAgentAndWait(request, testUser, projectKey, number);
  return `${projectKey}-${number}`;
}

/** Shows another agent in the dock from its list; a pick never navigates. */
export async function pickAgent(dock: Locator, displayId: string): Promise<void> {
  const line = dock.getByTestId('dock-top-line');
  const list = dock.getByTestId('dock-list');
  await line.click();
  await list.locator(`[data-row-key="default/${displayId}"]`).click();
  await expect(list).toBeHidden();
  await expect(line).toHaveText(new RegExp(`^${displayId}( |$)`));
}

/** What loom holds for the session and what it was sent. */
export async function stubSession(request: APIRequestContext, id: number): Promise<StubSession> {
  const session = (await stubSessions(request)).find((s) => s.id === id);
  if (!session) throw new Error(`the loom stub has no session ${id}`);
  return session;
}

/** Sends `text` in the mode picked from the menu beside Send. */
export async function sendAs(page: Page, text: string, mode: 'Next step' | 'Now' | 'When finished'): Promise<void> {
  const dock = dockOf(page);
  await replyOf(dock).fill(text);
  await sendTypedAs(page, mode);
}

/** Sends what is in the box in the mode picked from the menu beside Send. */
export async function sendTypedAs(page: Page, mode: 'Next step' | 'Now' | 'When finished'): Promise<void> {
  await dockOf(page).getByRole('button', { name: 'Send options', exact: true }).click();
  await menuOf(page).getByRole('menuitem', { name: mode, exact: true }).click();
}

/** The `@` picker, which hangs off the page's body, not the dock. */
export const tagPickerOf = (page: Page) => page.getByRole('listbox', { name: 'Tags', exact: true });
export const tagChipsOf = (scope: Locator) => scope.getByTestId('assistant-tag-chip');

/** An item to tag, whose title begins with a word that nothing else has. */
export interface TagTarget {
  word: string;
  title: string;
  label: string;
  path: string;
  /** The line that names it in the details the agent gets. */
  heading: string;
}

export async function createTagTarget(request: APIRequestContext, token: string, projectKey: string): Promise<TagTarget> {
  const word = 'tagz' + randomUUID().replace(/[^a-f]/g, '').slice(0, 6);
  const title = `${word} beta`;
  const { item_number: number } = await api.createWorkItem(request, token, projectKey, { title, type: 'task' });
  return {
    word,
    title,
    label: `@${projectKey}-${number}`,
    path: `/d/projects/${projectKey}/items/${number}`,
    heading: `### Work item default/${projectKey}-${number}: ${title}`,
  };
}

/** Types `@` and the target's word at the end of the box, and picks the one row found with Enter. */
export async function pickTag(page: Page, box: Locator, target: TagTarget): Promise<void> {
  await box.pressSequentially(`@${target.word}`);
  const picker = tagPickerOf(page);
  await expect(picker.getByTestId('assistant-tag-option')).toHaveCount(1, { timeout: 10000 });
  // Enter does nothing while the rows are an earlier query's.
  await expect(picker).toHaveAttribute('aria-busy', 'false');
  await box.press('Enter');
  await expect(box).toHaveValue(new RegExp(`${target.label} $`));
}

/** Expects `text`, as loom got it, to be `words` and behind them the details of `target` alone. */
export function expectTagged(text: string, words: string, target: TagTarget): void {
  expect(text.slice(0, words.length + 2)).toBe(`${words}\n\n`);
  const [opening, tags, heading] = text.slice(words.length + 2).split('\n');
  expect(opening).toBe('[Weaver tagged context: entities the user tagged in this message]');
  expect(JSON.parse(tags.replace(/^Tags: /, ''))).toMatchObject([{ kind: 'work_item', label: target.label, path: target.path }]);
  expect(heading).toBe(target.heading);
  expect(text.endsWith('\n[End tagged context]')).toBe(true);
}
