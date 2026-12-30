import { randomUUID } from 'crypto';
import type { Locator, Page } from '@playwright/test';
import { test, expect, getAdminToken } from '../../lib/fixtures';
import {
  createTagTarget, dockOf, expectTagged, openChat, pickTag, replyOf, rowsOf, SEND_ROUTE, sendTypedAs, stubSession,
  tagChipsOf, tagPickerOf, turnsOf, withAgent, WORKING,
} from '../../lib/agentChat';
import * as api from '../../lib/api';
import { createLoggedInUser, deliverStubMessage, setStubState, startAgentAndWait } from '../../lib/loom';

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';
const UNANSWERED = { status: 502, contentType: 'application/json', body: '{"error":{"code":"loom_unreachable","message":"x"}}' };

const linksIn = (scope: Locator) => scope.getByTestId('agent-message-tag');
const detailsIn = (scope: Locator) => scope.getByTestId('agent-message-details');
const buttonIn = (row: Locator, name: string) => row.getByRole('button', { name, exact: true });

/** The searches the `@` picker sends, from now on. */
function tagSearches(page: Page): string[] {
  const sent: string[] = [];
  page.on('request', (r) => {
    if (new URL(r.url()).pathname.endsWith('/agent-session/tags')) sent.push(r.url());
  });
  return sent;
}

/** Shows another agent in the dock from its list; a pick never navigates. */
async function pickAgent(dock: Locator, displayId: string): Promise<void> {
  const line = dock.getByTestId('dock-top-line');
  const list = dock.getByTestId('dock-list');
  await line.click();
  await list.locator(`[data-row-key="default/${displayId}"]`).click();
  await expect(list).toBeHidden();
  await expect(line).toHaveText(new RegExp(`^${displayId}( |$)`));
}

test.describe('Tags in the agent chat', () => {
  test.use({ viewport: { width: 1440, height: 900 } });

  test('a member with no assistant tags an item: loom gets its details, and the chat shows a link', async ({ browser, request, testUser, testProject }) => {
    test.setTimeout(90_000);
    await withAgent(request, testUser, testProject, async ({ itemNumber, id }) => {
      const target = await createTagTarget(request, testUser.token, testProject.key);
      const member = await createLoggedInUser(request, getAdminToken(), `e2e-tagger-${randomUUID().slice(0, 8)}@test.local`, 'E2E Tagger');
      const context = await browser.newContext({
        viewport: { width: 1440, height: 900 },
        storageState: { cookies: [], origins: [{ origin: BASE_URL, localStorage: [{ name: 'weaver_token', value: member.token }] }] },
      });
      try {
        await api.addMember(request, testUser.token, testProject.key, member.id, 'member');
        // The assistant's own search is closed to them, so what the picker finds came from the session's.
        const assistants = await request.get(`${BASE_URL}/api/v1/assistant/tags`, {
          params: { q: target.word }, headers: { Authorization: `Bearer ${member.token}` },
        });
        expect(assistants.status()).toBe(403);

        const page = await context.newPage();
        await openChat(page, testProject.key, itemNumber);
        const dock = dockOf(page);
        const reply = replyOf(dock);
        await pickTag(page, reply, target);
        await expect(tagChipsOf(dock)).toHaveText([`${target.label}${target.title}`]);
        await reply.pressSequentially('is the cause');
        const words = `${target.label} is the cause`;
        await reply.press('Enter');

        const turn = turnsOf(dock).locator('article').filter({ hasText: `Noted: ${words}` });
        await expect(turn).toHaveCount(1, { timeout: 15000 });
        await expect(reply).toHaveValue('');
        await expect(tagChipsOf(dock)).toHaveCount(0);
        const { sends } = await stubSession(request, id);
        expect(sends).toHaveLength(1);
        expectTagged(sends[0].text, words, target);

        await expect(linksIn(turn)).toHaveText([target.label]);
        await expect(linksIn(turn)).toHaveAttribute('href', target.path);
        await expect(turn).not.toContainText('[Weaver tagged context');
        const told = detailsIn(turn).getByText(target.heading);
        await expect(told).toBeHidden();
        await detailsIn(turn).getByText('Details sent with this message (1 tag)', { exact: true }).click();
        await expect(told).toBeVisible();
        await expect(rowsOf(dock)).toHaveCount(0);
      } finally {
        await context.close();
        await api.deactivateUser(request, getAdminToken(), member.id).catch(() => {});
      }
    });
  });

  test('a tagged message that waits shows its words and its link, and then its turn does, once', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(60_000);
    await withAgent(request, testUser, testProject, async ({ itemNumber, id }) => {
      const target = await createTagTarget(request, testUser.token, testProject.key);
      await setStubState(request, id, WORKING);
      await openChat(page, testProject.key, itemNumber);
      const dock = dockOf(page);
      await pickTag(page, replyOf(dock), target);
      await replyOf(dock).pressSequentially('can wait');
      await replyOf(dock).press('Enter');

      // Only loom's text of a message has details, so with them the row is drawn from it.
      await expect(detailsIn(rowsOf(dock))).toHaveCount(1, { timeout: 15000 });
      await expect(rowsOf(dock)).toHaveCount(1);
      await expect(rowsOf(dock)).toContainText(`${target.label} can wait`);
      await expect(linksIn(rowsOf(dock))).toHaveAttribute('href', target.path);
      await expect(rowsOf(dock)).not.toContainText('[Weaver tagged context');

      const [message] = (await stubSession(request, id)).undelivered;
      await deliverStubMessage(request, id, message.id, 'turn');
      await expect(dock.getByText(`Noted: ${target.label} can wait`)).toBeVisible({ timeout: 15000 });
      await expect(rowsOf(dock)).toHaveCount(0);
      await expect(linksIn(turnsOf(dock))).toHaveText([target.label]);
    });
  });

  test("a tagged message whose answer is lost is loom's one row, and Cancel gives the box the focus", async ({ page, request, testUser, testProject }) => {
    test.setTimeout(90_000);
    await withAgent(request, testUser, testProject, async ({ itemNumber, id }) => {
      const target = await createTagTarget(request, testUser.token, testProject.key);
      await setStubState(request, id, WORKING);
      await openChat(page, testProject.key, itemNumber);
      const dock = dockOf(page);
      await page.route(SEND_ROUTE, async (route) => {
        await route.fetch();
        await route.fulfill(UNANSWERED);
      }, { times: 1 });
      await pickTag(page, replyOf(dock), target);
      await replyOf(dock).pressSequentially('got through');
      const answered = page.waitForResponse(SEND_ROUTE);
      await sendTypedAs(page, 'When finished');
      await (await answered).finished();

      // Until the chat finds the message in loom's list, its row says that it was not sent.
      await expect(detailsIn(rowsOf(dock))).toHaveCount(1, { timeout: 15000 });
      await expect(rowsOf(dock)).toHaveCount(1, { timeout: 15000 });
      await expect(rowsOf(dock)).toContainText('When finished');
      await expect(rowsOf(dock)).not.toContainText('Not sent');
      await expect(buttonIn(rowsOf(dock), 'Retry')).toHaveCount(0);

      await buttonIn(rowsOf(dock), 'Cancel').click();
      await expect(rowsOf(dock)).toHaveCount(0, { timeout: 15000 });
      await expect(replyOf(dock)).toBeFocused();
      const session = await stubSession(request, id);
      expect(session.undelivered).toEqual([]);
      expect(session.sends).toHaveLength(1);
    });
  });

  test('a pick is still there after a look at another agent', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(90_000);
    await withAgent(request, testUser, testProject, async ({ itemNumber, id, repoId }) => {
      const target = await createTagTarget(request, testUser.token, testProject.key);
      const other = await api.createWorkItem(request, testUser.token, testProject.key, {
        title: 'Second agent item', type: 'task', repository_ids: [repoId], assignee_id: testUser.id,
      });
      await startAgentAndWait(request, testUser, testProject.key, other.item_number);
      await openChat(page, testProject.key, itemNumber);
      const dock = dockOf(page);
      await pickTag(page, replyOf(dock), target);
      await replyOf(dock).pressSequentially('stays');

      await pickAgent(dock, `${testProject.key}-${other.item_number}`);
      await expect(replyOf(dock)).toHaveValue('');
      await expect(tagChipsOf(dock)).toHaveCount(0);
      await pickAgent(dock, `${testProject.key}-${itemNumber}`);
      await expect(replyOf(dock)).toHaveValue(`${target.label} stays`);
      await expect(tagChipsOf(dock)).toContainText(target.label);

      await replyOf(dock).press('Enter');
      await expect(dock.getByText(`Noted: ${target.label} stays`)).toBeVisible({ timeout: 15000 });
      expectTagged((await stubSession(request, id)).sends[0].text, `${target.label} stays`, target);
    });
  });

  test('a message refused for its tag goes back to the box with Edit, once the box is empty', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(60_000);
    await withAgent(request, testUser, testProject, async ({ itemNumber, id }) => {
      const target = await createTagTarget(request, testUser.token, testProject.key);
      await openChat(page, testProject.key, itemNumber);
      const dock = dockOf(page);
      const reply = replyOf(dock);
      await page.route(SEND_ROUTE, (route) => route.fulfill({
        status: 400, contentType: 'application/json',
        body: JSON.stringify({ error: { code: 'VALIDATION_ERROR', message: 'x', error_key: 'assistant_tag_unavailable', params: { tag: target.label } } }),
      }), { times: 1 });
      await reply.pressSequentially('look at ');
      await pickTag(page, reply, target);
      await reply.press('Enter');

      const words = `look at ${target.label}`;
      await expect(rowsOf(dock)).toContainText(`Not sent: ${target.label} can't be found, or you can't see it.`);
      await expect(rowsOf(dock)).toContainText(words);
      await expect(buttonIn(rowsOf(dock), 'Retry')).toHaveCount(0);

      const edit = buttonIn(rowsOf(dock), 'Edit');
      await reply.fill('half a thought');
      await expect(edit).toHaveAttribute('aria-disabled', 'true');
      await expect(edit).toHaveAccessibleDescription(/Empty the box first$/);
      await edit.click({ force: true });
      await expect(reply).toHaveValue('half a thought');
      await expect(rowsOf(dock)).toHaveCount(1);

      await reply.fill('');
      const searches = tagSearches(page);
      await edit.click();
      await expect(reply).toHaveValue(words);
      await expect(tagChipsOf(dock)).toHaveText([target.label]);
      await expect(reply).toBeFocused();
      await expect(rowsOf(dock)).toHaveCount(0);
      // The message ends in a tag, which is no search. A bounded wait, longer than the picker's delay.
      await page.waitForTimeout(2000);
      expect(searches).toEqual([]);
      await expect(tagPickerOf(page)).toHaveCount(0);

      await reply.press('Enter');
      await expect(dock.getByText(`Noted: ${words}`)).toBeVisible({ timeout: 15000 });
      const { sends } = await stubSession(request, id);
      expect(sends).toHaveLength(1);
      expectTagged(sends[0].text, words, target);
    });
  });

  test('Retry sends the tags again, and Retry and Dismiss give the box the focus', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(60_000);
    await withAgent(request, testUser, testProject, async ({ itemNumber, id }) => {
      const target = await createTagTarget(request, testUser.token, testProject.key);
      await openChat(page, testProject.key, itemNumber);
      const dock = dockOf(page);
      const failNext = () => page.route(SEND_ROUTE, (route) => route.fulfill(UNANSWERED), { times: 1 });

      await failNext();
      await pickTag(page, replyOf(dock), target);
      await replyOf(dock).pressSequentially('again');
      await replyOf(dock).press('Enter');
      await expect(rowsOf(dock)).toContainText('Not sent');
      await expect(linksIn(rowsOf(dock))).toHaveText([target.label]);
      await buttonIn(rowsOf(dock), 'Retry').click();
      await expect(replyOf(dock)).toBeFocused();
      await expect(dock.getByText(`Noted: ${target.label} again`)).toBeVisible({ timeout: 15000 });
      await expect(rowsOf(dock)).toHaveCount(0);
      expectTagged((await stubSession(request, id)).sends[0].text, `${target.label} again`, target);

      await failNext();
      await replyOf(dock).fill('never mind');
      await replyOf(dock).press('Enter');
      await expect(rowsOf(dock)).toContainText('Not sent');
      await buttonIn(rowsOf(dock), 'Dismiss').click();
      await expect(rowsOf(dock)).toHaveCount(0);
      await expect(replyOf(dock)).toBeFocused();
      expect((await stubSession(request, id)).sends).toHaveLength(1);
    });
  });

  test('Escape closes the picker and stops no turn, and a command opens none', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(60_000);
    await withAgent(request, testUser, testProject, async ({ itemNumber, id }) => {
      const target = await createTagTarget(request, testUser.token, testProject.key);
      await setStubState(request, id, WORKING);
      await openChat(page, testProject.key, itemNumber);
      const dock = dockOf(page);
      const reply = replyOf(dock);
      const options = tagPickerOf(page).getByTestId('assistant-tag-option');
      await expect(dock.getByRole('button', { name: 'Stop', exact: true })).toBeVisible();

      await reply.pressSequentially(`@${target.word}`);
      await expect(options).toHaveCount(1, { timeout: 10000 });
      await reply.press('Escape');
      await expect(tagPickerOf(page)).toHaveCount(0);

      await reply.fill('');
      const searches = tagSearches(page);
      // Not the word searched above: its answer is kept, so a picker would ask for nothing.
      await reply.pressSequentially(`/compact @${testProject.key}`);
      // A bounded wait, longer than the picker's delay; a stop would have gone out with the key too.
      await page.waitForTimeout(2000);
      expect(searches).toEqual([]);
      await expect(tagPickerOf(page)).toHaveCount(0);
      expect((await stubSession(request, id)).interrupts).toBe(0);

      // A path is no command.
      await reply.fill('');
      await reply.pressSequentially(`/usr/bin @${target.word}`);
      await expect(options).toHaveCount(1, { timeout: 10000 });
    });
  });
});
