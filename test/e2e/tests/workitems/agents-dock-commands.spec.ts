import type { Locator, Page } from '@playwright/test';
import { test, expect } from '../../lib/fixtures';
import {
  createTagTarget, dockOf, IDLE, menuOf, openChat, pickTag, replyOf, rowsOf, stubSession, tagChipsOf, turnsOf, withAgent, WORKING,
} from '../../lib/agentChat';
import { setStubCommands, setStubState } from '../../lib/loom';

const RUNS_LATER = 'Runs when the agent is free';
/** A bounded wait for a request that must not go out. */
const NO_REQUEST_MS = 2000;

/** The `/` list, which hangs off the page's body, not the dock. */
const commandsOf = (page: Page) => page.getByRole('listbox', { name: 'Commands', exact: true });
const optionsOf = (page: Page) => commandsOf(page).getByTestId('assistant-skill-option');
const buttonIn = (scope: Locator, name: string) => scope.getByRole('button', { name, exact: true });

/** Expects the open list to have these rows highlighted, and the others not. */
async function expectChosen(page: Page, rows: boolean[]): Promise<void> {
  await expect
    .poll(() => optionsOf(page).evaluateAll((list) => list.map((el) => el.getAttribute('aria-selected') === 'true')))
    .toEqual(rows);
}

/** The bodies of the messages the page sends, from now on: the API drops a command's mode, so loom's record can't show one. */
function sentBodies(page: Page): unknown[] {
  const sent: unknown[] = [];
  page.on('request', (r) => {
    if (r.method() === 'POST' && new URL(r.url()).pathname.endsWith('/agent-session/send')) sent.push(r.postDataJSON());
  });
  return sent;
}

test.describe('Slash commands in the agent chat', () => {
  test.use({ viewport: { width: 1440, height: 900 } });

  test("/ lists the session's commands, and the one picked goes without a send mode", async ({ page, request, testUser, testProject }) => {
    test.setTimeout(90_000);
    await withAgent(request, testUser, testProject, async ({ itemNumber, id }) => {
      await setStubState(request, id, IDLE);
      const bodies = sentBodies(page);
      await openChat(page, testProject.key, itemNumber);
      const dock = dockOf(page);
      const reply = replyOf(dock);

      // Not /help, which loom doesn't run.
      await reply.pressSequentially('/');
      await expect(optionsOf(page)).toHaveText([/^\/compact/, /^\/clear/, /^\/model.*needs an argument$/, /^\/review/], { timeout: 10000 });

      await reply.pressSequentially('rev');
      await expect(optionsOf(page)).toHaveText([/^\/review/]);
      await reply.press('Enter');
      await expect(reply).toHaveValue('/review ');
      await expect(commandsOf(page)).toHaveCount(0);
      expect(bodies).toEqual([]);
      await reply.press('Enter');
      await expect(dock.getByText('Noted: /review', { exact: true })).toBeVisible({ timeout: 15000 });
      await expect(rowsOf(dock)).toHaveCount(0);

      // With the mouse, and the box keeps the focus.
      await reply.pressSequentially('/');
      await optionsOf(page).filter({ hasText: '/compact' }).click();
      await expect(reply).toHaveValue('/compact ');
      await expect(reply).toBeFocused();
      await reply.pressSequentially('keep the plan');

      // The menu has no mode to offer, and the key of one sends none.
      await buttonIn(dock, 'Send options').click();
      await expect(menuOf(page).getByRole('menuitem')).toHaveText([RUNS_LATER]);
      await expect(menuOf(page).getByRole('menuitemradio')).toHaveCount(0);
      await page.keyboard.press('Escape');
      await expect(menuOf(page)).toHaveCount(0);
      await reply.press('Control+Enter');
      await expect(dock.getByText('Noted: /compact keep the plan', { exact: true })).toBeVisible({ timeout: 15000 });

      expect(bodies).toEqual([{ text: '/review' }, { text: '/compact keep the plan' }]);
      expect((await stubSession(request, id)).sends).toEqual([{ text: '/review' }, { text: '/compact keep the plan' }]);
    });
  });

  test('Enter never swaps a typed command for another', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(90_000);
    await withAgent(request, testUser, testProject, async ({ itemNumber, id }) => {
      await setStubState(request, id, IDLE);
      await setStubCommands(request, id, {
        commands: [
          { name: 'compact', description: 'Summarise the conversation to free up context', source: 'builtin' },
          { name: 'review-pr', description: 'Review a pull request' },
          { name: 'review', description: 'Review the branch' },
        ],
      });
      const bodies = sentBodies(page);
      await openChat(page, testProject.key, itemNumber);
      const dock = dockOf(page);
      const reply = replyOf(dock);

      // Only /compact's description matches: it is offered, but not to Enter.
      await reply.pressSequentially('/context');
      await expect(optionsOf(page)).toHaveText([/^\/compact/], { timeout: 10000 });
      await expect(optionsOf(page)).toHaveAttribute('aria-selected', 'false');
      await reply.press('Enter');
      await reply.press('Enter');
      await expect(rowsOf(dock)).toContainText("this session's Claude has no /context command", { timeout: 15000 });
      await expect(reply).toHaveValue('');
      expect(bodies).toEqual([{ text: '/context' }]);
      expect((await stubSession(request, id)).sends).toEqual([]);

      // An arrow key goes to it, and then Enter takes it.
      await reply.pressSequentially('/context');
      await expect(optionsOf(page)).toHaveCount(1);
      await reply.press('ArrowDown');
      await expect(optionsOf(page)).toHaveAttribute('aria-selected', 'true');
      await reply.press('Enter');
      await expect(reply).toHaveValue('/compact ');

      // The whole name comes before a longer one that loom lists first.
      await reply.fill('');
      await reply.pressSequentially('/review');
      await expect(optionsOf(page)).toHaveText([/^\/reviewReview the branch/, /^\/review-pr/]);
      await reply.press('Enter');
      await expect(reply).toHaveValue('/review ');
      expect(bodies).toHaveLength(1);
    });
  });

  test("a built-in loom doesn't run goes as typed, not as the command whose description has its name", async ({ page, request, testUser, testProject }) => {
    test.setTimeout(60_000);
    await withAgent(request, testUser, testProject, async ({ itemNumber, id }) => {
      await setStubState(request, id, IDLE);
      await setStubCommands(request, id, {
        commands: [
          { name: 'compact', description: 'Summarise the conversation to free up context', source: 'builtin' },
          { name: 'context', description: 'Show what fills the context', source: 'builtin' },
        ],
      });
      const bodies = sentBodies(page);
      await openChat(page, testProject.key, itemNumber);
      const dock = dockOf(page);
      const reply = replyOf(dock);

      await reply.pressSequentially('/context');
      await expect(commandsOf(page)).toHaveText('No matching commands', { timeout: 10000 });
      await reply.press('Enter');
      await reply.press('Enter');
      await expect(rowsOf(dock)).toContainText("/context is a built-in loom doesn't run from a reply", { timeout: 15000 });
      await expect(reply).toHaveValue('');
      expect(bodies).toEqual([{ text: '/context' }]);
      expect((await stubSession(request, id)).sends).toEqual([]);
    });
  });

  test('a move of the caret lets go of the row an arrow key chose', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(60_000);
    await withAgent(request, testUser, testProject, async ({ itemNumber, id }) => {
      await setStubState(request, id, IDLE);
      await setStubCommands(request, id, {
        commands: [
          { name: 'review', description: 'Review the branch' },
          { name: 'review-pr', description: 'Review a pull request' },
          { name: 'usage', description: 'Show how full the context is' },
          { name: 'memory', description: 'Show the files in the context' },
        ],
      });
      await openChat(page, testProject.key, itemNumber);
      const reply = replyOf(dockOf(page));

      await reply.pressSequentially('/rev');
      await expect(optionsOf(page)).toHaveCount(2, { timeout: 10000 });
      await reply.press('ArrowDown');
      await expectChosen(page, [false, true]);
      await reply.press('Home');
      await expect(commandsOf(page)).toHaveCount(0);
      await reply.press('ArrowRight');
      await expectChosen(page, [true, false, false, false]);

      // Where every row matches loosely, none is highlighted again.
      await reply.fill('');
      await reply.pressSequentially('/context');
      await expect(optionsOf(page)).toHaveCount(2);
      await expectChosen(page, [false, false]);
      await reply.press('ArrowDown');
      await expectChosen(page, [true, false]);
      await reply.press('ArrowLeft');
      await expectChosen(page, [false, false]);
    });
  });

  test("a command sent while the agent works waits in a row, until its turn or the agent's rest", async ({ page, request, testUser, testProject }) => {
    test.setTimeout(150_000);
    await withAgent(request, testUser, testProject, async ({ itemNumber, id }) => {
      await setStubState(request, id, WORKING);
      await openChat(page, testProject.key, itemNumber);
      const dock = dockOf(page);
      const reply = replyOf(dock);
      const stop = buttonIn(dock, 'Stop');
      await expect(stop).toBeVisible({ timeout: 15000 });

      // Escape is the open list's, not the turn's.
      await reply.pressSequentially('/');
      await expect(optionsOf(page)).toHaveCount(4, { timeout: 10000 });
      await reply.press('Escape');
      await expect(commandsOf(page)).toHaveCount(0);

      await reply.fill('/review the branch');
      await reply.press('Enter');
      await expect(rowsOf(dock)).toHaveCount(1);
      await expect(rowsOf(dock)).toContainText('/review the branch');
      await expect(rowsOf(dock)).toContainText(RUNS_LATER, { timeout: 15000 });
      await expect(rowsOf(dock).getByRole('button')).toHaveCount(0);
      expect(await stubSession(request, id)).toMatchObject({ sends: [{ text: '/review the branch' }], undelivered: [], interrupts: 0 });

      // Its own turn takes the row's place, though the agent works on.
      await setStubState(request, id, { run_commands: true });
      await expect(dock.getByText('Noted: /review the branch', { exact: true })).toBeVisible({ timeout: 15000 });
      await expect(rowsOf(dock)).toHaveCount(0, { timeout: 15000 });
      await expect(turnsOf(dock).getByText('/review the branch', { exact: true })).toHaveCount(1);
      await expect(stop).toBeVisible();

      // An agent at rest ends the row of a command that shows no turn.
      await reply.fill('/compact keep the plan');
      await reply.press('Enter');
      await expect(rowsOf(dock)).toContainText(RUNS_LATER, { timeout: 15000 });
      await setStubState(request, id, { status: 'Ready', group: 'your_turn' });
      await expect(rowsOf(dock)).toHaveCount(0, { timeout: 15000 });
      await expect(stop).toHaveCount(0);
      await expect(dock.getByText('Noted: /compact keep the plan')).toHaveCount(0);
    });
  });

  test('a refused command says why and offers itself again, in no other mode', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(120_000);
    await withAgent(request, testUser, testProject, async ({ itemNumber, id }) => {
      await setStubState(request, id, IDLE);
      const bodies = sentBodies(page);
      await openChat(page, testProject.key, itemNumber);
      const dock = dockOf(page);
      const reply = replyOf(dock);

      // The whole name of a command loom lists and doesn't run: nothing to pick, so Enter sends it.
      await reply.pressSequentially('/help');
      await expect(commandsOf(page)).toHaveText('No matching commands', { timeout: 10000 });
      await reply.press('Enter');
      await expect(rowsOf(dock)).toContainText("/help is a built-in loom doesn't run from a reply", { timeout: 15000 });
      await buttonIn(rowsOf(dock), 'Dismiss').click();
      await expect(rowsOf(dock)).toHaveCount(0);

      await reply.fill('/deploy now');
      await reply.press('Enter');
      await expect(rowsOf(dock)).toContainText('Not sent: Loom refused the request: ', { timeout: 15000 });
      await expect(rowsOf(dock)).toContainText("this session's Claude has no /deploy command");
      // No "Send when finished", which is what a refused message of another mode offers.
      await expect(rowsOf(dock).getByRole('button')).toHaveText(['Retry', 'Dismiss']);

      await setStubCommands(request, id, { commands: [{ name: 'deploy' }] });
      await buttonIn(rowsOf(dock), 'Retry').click();
      await expect(dock.getByText('Noted: /deploy now', { exact: true })).toBeVisible({ timeout: 15000 });
      await expect(rowsOf(dock)).toHaveCount(0);
      expect(bodies).toEqual([{ text: '/help' }, { text: '/deploy now' }, { text: '/deploy now' }]);
      expect((await stubSession(request, id)).sends).toEqual([{ text: '/deploy now' }]);
    });
  });

  test('a command beside a tag is held back, and the box says why', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(90_000);
    await withAgent(request, testUser, testProject, async ({ itemNumber, id }) => {
      await setStubState(request, id, IDLE);
      const target = await createTagTarget(request, testUser.token, testProject.key);
      const bodies = sentBodies(page);
      await openChat(page, testProject.key, itemNumber);
      const dock = dockOf(page);
      const reply = replyOf(dock);
      const line = dock.getByRole('alert').filter({ hasText: 'A command takes no tags and no files' });

      await pickTag(page, reply, target);
      await reply.press('Home');
      await reply.pressSequentially('/compact ');
      await expect(reply).toHaveValue(`/compact ${target.label} `);
      await expect(tagChipsOf(dock)).toContainText([target.label]);
      await expect(line).toBeVisible();
      await expect(buttonIn(dock, 'Send')).toBeDisabled();
      await reply.press('Enter');
      await reply.press('Control+Enter');
      await page.waitForTimeout(NO_REQUEST_MS);
      expect(bodies).toEqual([]);
      await expect(reply).toHaveValue(`/compact ${target.label} `);
      await expect(rowsOf(dock)).toHaveCount(0);

      // Without the tag it goes.
      await reply.fill('/compact keep the plan');
      await expect(line).toHaveCount(0);
      await expect(buttonIn(dock, 'Send')).toBeEnabled();
      await reply.press('Enter');
      await expect(dock.getByText('Noted: /compact keep the plan', { exact: true })).toBeVisible({ timeout: 15000 });
      expect(bodies).toEqual([{ text: '/compact keep the plan' }]);
      expect((await stubSession(request, id)).sends).toEqual([{ text: '/compact keep the plan' }]);
    });
  });

  test('a loom that lists no commands shows no picker, and a typed command still goes', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(90_000);
    await withAgent(request, testUser, testProject, async ({ itemNumber, id }) => {
      await setStubState(request, id, { ...IDLE, legacy: true });
      await openChat(page, testProject.key, itemNumber);
      const dock = dockOf(page);
      const reply = replyOf(dock);

      const listed = page.waitForResponse((r) => new URL(r.url()).pathname.endsWith('/agent-session/commands'));
      await reply.pressSequentially('/');
      expect((await listed).status()).toBe(409);
      await reply.pressSequentially('compact');
      await expect(commandsOf(page)).toHaveCount(0);
      // With a list open, this Enter would pick.
      await reply.press('Enter');
      await expect(dock.getByText('Noted: /compact', { exact: true })).toBeVisible({ timeout: 15000 });
      await expect(rowsOf(dock)).toHaveCount(0);
      expect((await stubSession(request, id)).sends).toEqual([{ text: '/compact' }]);
    });
  });
});
