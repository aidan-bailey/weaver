import type { APIRequestContext, Locator, Page } from '@playwright/test';
import { test, expect } from '../../lib/fixtures';
import {
  createTagTarget, dockOf, expectTagged, IDLE, openChat, openLongChat, pickAgent, pickTag, replyOf, rowsOf, scrollTurnsTo,
  SEND_ROUTE, startOtherAgent, stubSession, tagChipsOf, turnsOf, withAgent, withEarlierSession,
} from '../../lib/agentChat';
import * as api from '../../lib/api';
import { dropFiles, holdUploads, pasteFiles, PICTURE, type TestFile } from '../../lib/files';
import { pushStubTurn, setStubState } from '../../lib/loom';

/** A bounded wait for something that must not happen. */
const NOTHING_MS = 2000;
const FAILED = { status: 500, contentType: 'application/json', body: '{"error":{"code":"INTERNAL_ERROR","message":"x"}}' };

const text = (name: string, content = `in ${name}`): TestFile => ({ name, mimeType: 'text/plain', buffer: Buffer.from(content) });

const buttonIn = (scope: Locator, name: string) => scope.getByRole('button', { name, exact: true });
const alertIn = (dock: Locator, words: string) => dock.getByRole('alert').filter({ hasText: words });
/** The files of the messages in the chat, waiting or sent. */
const sentFilesOf = (scope: Locator) => scope.getByTestId('agent-message-file');

/** Expects the box to hold exactly these files, in this order. */
async function expectStaged(dock: Locator, names: string[]): Promise<void> {
  await expect(dock.getByTestId('file-chip')).toHaveText(names.map((name) => new RegExp(name)));
}

/** The uploads the page sends, from now on. */
function uploadsOf(page: Page): string[] {
  const sent: string[] = [];
  page.on('request', (r) => {
    if (r.method() === 'POST' && new URL(r.url()).pathname.endsWith('/attachments')) sent.push(r.url());
  });
  return sent;
}

/** Expects loom's one message to be `words` and the names and ids of the item's files, which are `names`, each once. */
async function expectSentWith(
  request: APIRequestContext,
  id: number,
  item: { token: string; projectKey: string; itemNumber: number },
  words: string,
  names: string[],
): Promise<void> {
  await expect.poll(async () => (await stubSession(request, id)).sends.length, { timeout: 15000 }).toBe(1);
  const files = await api.listAttachments(request, item.token, item.projectKey, item.itemNumber);
  expect(files.map((f) => f.filename).sort()).toEqual([...names].sort());
  const sent = (await stubSession(request, id)).sends[0].text;
  const block = sent.indexOf('[Weaver attachments: ');
  expect(sent.slice(0, block)).toBe(words === '' ? '' : `${words}\n\n`);
  const [opening, ...lines] = sent.slice(block).split('\n');
  expect(opening).toContain(`files on ${item.projectKey}-${item.itemNumber} sent with this message`);
  expect(lines.pop()).toBe('[End attachments]');
  expect(lines.map((line) => line.replace(/ \(.*\) /, ' '))).toEqual(
    names.map((name) => `- ${name} attachment_id ${files.find((f) => f.filename === name)!.id}`),
  );
}

test.describe('Files in the agent chat', () => {
  test.use({ viewport: { width: 1440, height: 900 } });

  test('a pasted picture and a picked file land on the item, loom gets their ids, and the message shows them', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(120_000);
    await withAgent(request, testUser, testProject, async ({ itemNumber, id }) => {
      await setStubState(request, id, IDLE);
      const uploads = uploadsOf(page);
      await openChat(page, testProject.key, itemNumber);
      const dock = dockOf(page);
      const reply = replyOf(dock);

      // The same picture twice is two files, each with its own name.
      expect(await pasteFiles(reply, [PICTURE])).toBe(true);
      expect(await pasteFiles(reply, [PICTURE])).toBe(true);
      const chooser = page.waitForEvent('filechooser');
      await buttonIn(dock, 'Attach files').click();
      await (await chooser).setFiles([text('notes.txt', 'the notes themselves')]);
      await expectStaged(dock, ['pasted-1.png', 'pasted-2.png', 'notes.txt']);
      await expect(reply).toBeFocused();
      expect(uploads).toEqual([]);

      await reply.pressSequentially('look at these');
      await reply.press('Enter');
      await expect(dock.getByText('Noted: look at these', { exact: true })).toBeVisible({ timeout: 15000 });
      await expectStaged(dock, []);
      await expect(reply).toHaveValue('');
      await expect(reply).toBeFocused();
      await expect(rowsOf(dock)).toHaveCount(0);
      await expectSentWith(
        request, id, { token: testUser.token, projectKey: testProject.key, itemNumber }, 'look at these',
        ['pasted-1.png', 'pasted-2.png', 'notes.txt'],
      );

      // They are read back from the server.
      const sent = sentFilesOf(turnsOf(dock));
      await expect(sent).toHaveCount(3);
      for (const name of ['pasted-1.png', 'pasted-2.png']) {
        await expect(sent.getByAltText(name, { exact: true })).toHaveJSProperty('naturalWidth', 1, { timeout: 15000 });
      }
      await sent.getByRole('button', { name: /^notes\.txt/ }).click();
      await expect(page.getByRole('dialog')).toContainText('the notes themselves', { timeout: 15000 });
      await expect(turnsOf(dock)).not.toContainText('[Weaver attachments');
    });
  });

  test('a file dropped on the box can go without words, and shows once', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(90_000);
    await withAgent(request, testUser, testProject, async ({ itemNumber, id }) => {
      await setStubState(request, id, IDLE);
      const held = await holdUploads(page);
      await openChat(page, testProject.key, itemNumber);
      const dock = dockOf(page);
      const sending = dock.getByRole('status').filter({ hasText: 'Sending…' });

      await expect(buttonIn(dock, 'Send')).toBeDisabled();
      expect(await dropFiles(replyOf(dock), [text('one.txt'), text('two.txt')])).toBe(true);
      await expectStaged(dock, ['one.txt', 'two.txt']);
      await buttonIn(dock, 'Remove one.txt').click();
      await expectStaged(dock, ['two.txt']);

      await buttonIn(dock, 'Send').click();
      await expect.poll(() => held.length).toBe(1);
      await expect(sending).toBeVisible();
      await held[0].continue();
      await expect(dock.getByText('Noted: no words', { exact: true })).toBeVisible({ timeout: 15000 });
      await expect(sending).toHaveCount(0);
      await expect(rowsOf(dock)).toHaveCount(0);
      await expect(sentFilesOf(dock)).toHaveCount(1);
      await expectSentWith(request, id, { token: testUser.token, projectKey: testProject.key, itemNumber }, '', ['two.txt']);
    });
  });

  test('a paste is its text or its files, and a file over the limit is refused by name', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(60_000);
    await withAgent(request, testUser, testProject, async ({ itemNumber }) => {
      await page.route('**/api/v1/settings/public', async (route) => {
        const response = await route.fetch();
        const body = await response.json();
        await route.fulfill({ response, json: { ...body, data: { ...body.data, max_upload_size: 1000 } } });
      });
      await openChat(page, testProject.key, itemNumber);
      const dock = dockOf(page);
      const reply = replyOf(dock);

      // Copied cells bring a picture of themselves: the paste is left to the browser, which puts the text in.
      expect(await pasteFiles(reply, [PICTURE], 'a cell')).toBe(false);
      await expectStaged(dock, []);
      // Beside a copied file the text is only its name.
      expect(await pasteFiles(reply, [text('notes.txt')], 'notes.txt')).toBe(true);
      await expectStaged(dock, ['notes.txt']);
      await expect(reply).toHaveValue('');

      expect(await pasteFiles(reply, [text('large.txt', 'x'.repeat(1001)), text('small.txt')])).toBe(true);
      await expect(alertIn(dock, 'Too large to attach (limit 1000 B): large.txt')).toBeVisible();
      await expectStaged(dock, ['notes.txt', 'small.txt']);
    });
  });

  test('files stay through a look at another agent, also while they upload, and their message goes once', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(120_000);
    await withAgent(request, testUser, testProject, async ({ itemNumber, id, repoId }) => {
      await setStubState(request, id, IDLE);
      const other = await startOtherAgent(request, testUser, testProject.key, repoId);
      const own = `${testProject.key}-${itemNumber}`;
      const target = await createTagTarget(request, testUser.token, testProject.key);
      const held = await holdUploads(page);
      await openChat(page, testProject.key, itemNumber);
      const dock = dockOf(page);
      const reply = replyOf(dock);

      // Not sent yet: both are still there.
      await pasteFiles(reply, [text('first.txt')]);
      await reply.pressSequentially('words one');
      await pickAgent(dock, other);
      await expect(reply).toHaveValue('');
      await expectStaged(dock, []);
      await pickAgent(dock, own);
      await expect(reply).toHaveValue('words one');
      await expectStaged(dock, ['first.txt']);

      // Back before the upload ends: the box waits, with what it sends.
      await reply.press('Enter');
      await expect.poll(() => held.length).toBe(1);
      await pickAgent(dock, other);
      await expect(reply).toHaveValue('');
      await expect(reply).toBeEnabled();
      await expectStaged(dock, []);
      await pickAgent(dock, own);
      await expect(reply).toHaveValue('words one');
      await expect(reply).toBeDisabled();
      await expect(dock.getByRole('progressbar', { name: 'first.txt', exact: true })).toBeVisible();
      await expect(buttonIn(dock, 'Send')).toBeDisabled();
      await held[0].continue();
      await expect(dock.getByText('Noted: words one', { exact: true })).toBeVisible({ timeout: 15000 });
      await expect(reply).toHaveValue('');
      await expect(reply).toBeEnabled();
      await expectStaged(dock, []);
      await expectSentWith(request, id, { token: testUser.token, projectKey: testProject.key, itemNumber }, 'words one', ['first.txt']);

      // Back after it: the message has gone meanwhile, with its tag too, though its box was gone.
      await pasteFiles(reply, [text('second.txt')]);
      await reply.pressSequentially('words two ');
      await pickTag(page, reply, target);
      await reply.press('Enter');
      await expect.poll(() => held.length).toBe(2);
      await pickAgent(dock, other);
      await held[1].continue();
      await expect.poll(async () => (await stubSession(request, id)).sends.length, { timeout: 15000 }).toBe(2);
      await expect(reply).toHaveValue('');
      await pickAgent(dock, own);
      const words = `words two ${target.label}`;
      const turn = turnsOf(dock).locator('article').filter({ hasText: `Noted: ${words}` });
      await expect(turn).toBeVisible({ timeout: 15000 });
      await expect(turn.getByTestId('agent-message-tag')).toHaveText([target.label]);
      await expect(sentFilesOf(turn)).toHaveText([/second\.txt/]);
      const sent = (await stubSession(request, id)).sends[1].text;
      const [head] = sent.split('\n\n[Weaver tagged context');
      expect(head).toMatch(new RegExp(`^${words}\n\n\\[Weaver attachments: .*\n- second\\.txt .*\n\\[End attachments\\]$`));
      expectTagged(sent, head, target);
      await expect(reply).toHaveValue('');
      await expect(tagChipsOf(dock)).toHaveCount(0);
      await expectStaged(dock, []);
      await expect(rowsOf(dock)).toHaveCount(0);
      expect((await stubSession(request, id)).sends).toHaveLength(2);
      expect(held).toHaveLength(2);
    });
  });

  test('an upload that fails during a look at another agent leaves the words and the files, and only it goes again', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(120_000);
    await withAgent(request, testUser, testProject, async ({ itemNumber, id, repoId }) => {
      await setStubState(request, id, IDLE);
      const other = await startOtherAgent(request, testUser, testProject.key, repoId);
      const held = await holdUploads(page);
      await openChat(page, testProject.key, itemNumber);
      const dock = dockOf(page);
      const reply = replyOf(dock);

      await pasteFiles(reply, [text('one.txt'), text('two.txt')]);
      await reply.pressSequentially('keep me');
      await reply.press('Enter');
      await expect.poll(() => held.length).toBe(1);
      await held[0].continue();
      await expect.poll(() => held.length, { timeout: 15000 }).toBe(2);
      await pickAgent(dock, other);
      const failed = page.waitForResponse((r) => r.request().method() === 'POST' && r.url().endsWith('/attachments'));
      await held[1].fulfill(FAILED);
      await failed;
      await pickAgent(dock, `${testProject.key}-${itemNumber}`);

      await expect(reply).toHaveValue('keep me');
      await expect(reply).toBeEnabled();
      await expectStaged(dock, ['one.txt', 'two.txt']);
      await expect(alertIn(dock, "Nothing was sent: two.txt didn't upload.")).toBeVisible();
      expect((await stubSession(request, id)).sends).toEqual([]);

      await buttonIn(dock, 'Send').click();
      await expect.poll(() => held.length).toBe(3);
      await held[2].continue();
      await expect(dock.getByText('Noted: keep me', { exact: true })).toBeVisible({ timeout: 15000 });
      await expectStaged(dock, []);
      expect(held).toHaveLength(3);
      await expectSentWith(request, id, { token: testUser.token, projectKey: testProject.key, itemNumber }, 'keep me', ['one.txt', 'two.txt']);
    });
  });

  test('when the second of three uploads fails nothing is sent, and the next Send uploads the other two', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(120_000);
    await withAgent(request, testUser, testProject, async ({ itemNumber, id }) => {
      await setStubState(request, id, IDLE);
      const held = await holdUploads(page);
      await openChat(page, testProject.key, itemNumber);
      const dock = dockOf(page);
      const reply = replyOf(dock);

      await pasteFiles(reply, [text('one.txt'), text('two.txt'), text('three.txt')]);
      await reply.pressSequentially('all three');
      await reply.press('Enter');
      await expect.poll(() => held.length).toBe(1);
      await held[0].continue();
      await expect.poll(() => held.length, { timeout: 15000 }).toBe(2);
      await held[1].fulfill(FAILED);
      await expect(alertIn(dock, "Nothing was sent: two.txt didn't upload.")).toBeVisible();
      await expect(reply).toHaveValue('all three');
      await expect(reply).toBeFocused();
      await expectStaged(dock, ['one.txt', 'two.txt', 'three.txt']);
      expect(held).toHaveLength(2);
      expect((await stubSession(request, id)).sends).toEqual([]);

      await reply.press('Enter');
      await expect.poll(() => held.length).toBe(3);
      await held[2].continue();
      await expect.poll(() => held.length, { timeout: 15000 }).toBe(4);
      await held[3].continue();
      await expect(dock.getByText('Noted: all three', { exact: true })).toBeVisible({ timeout: 15000 });
      await expect(dock.getByRole('alert')).toHaveCount(0);
      await expectStaged(dock, []);
      expect(held).toHaveLength(4);
      await expectSentWith(
        request, id, { token: testUser.token, projectKey: testProject.key, itemNumber }, 'all three', ['one.txt', 'two.txt', 'three.txt'],
      );
    });
  });

  test('Send pressed twice while a file uploads sends one message', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(90_000);
    await withAgent(request, testUser, testProject, async ({ itemNumber, id }) => {
      await setStubState(request, id, IDLE);
      const held = await holdUploads(page);
      await openChat(page, testProject.key, itemNumber);
      const dock = dockOf(page);
      const reply = replyOf(dock);

      await pasteFiles(reply, [text('one.txt')]);
      await reply.pressSequentially('only once');
      // Twice in one task, before the page has turned the button off.
      await buttonIn(dock, 'Send').evaluate((el: HTMLButtonElement) => { el.click(); el.click(); });
      await expect.poll(() => held.length).toBe(1);
      await expect(reply).toBeDisabled();
      await expect(buttonIn(dock, 'Send')).toBeDisabled();
      await held[0].continue();
      await expect(dock.getByText('Noted: only once', { exact: true })).toBeVisible({ timeout: 15000 });
      await page.waitForTimeout(NOTHING_MS);
      expect(held).toHaveLength(1);
      await expect(turnsOf(dock).getByText('only once', { exact: true })).toHaveCount(1);
      await expectSentWith(request, id, { token: testUser.token, projectKey: testProject.key, itemNumber }, 'only once', ['one.txt']);
    });
  });

  test('a command takes no files, whichever comes first', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(90_000);
    await withAgent(request, testUser, testProject, async ({ itemNumber, id }) => {
      await setStubState(request, id, IDLE);
      const uploads = uploadsOf(page);
      await openChat(page, testProject.key, itemNumber);
      const dock = dockOf(page);
      const reply = replyOf(dock);
      const line = alertIn(dock, 'A command takes no tags and no files');

      await pasteFiles(reply, [text('one.txt')]);
      await expectStaged(dock, ['one.txt']);
      await reply.fill('/compact keep the plan');
      await expect(line).toBeVisible();
      await expect(buttonIn(dock, 'Send')).toBeDisabled();
      await expect(buttonIn(dock, 'Attach files')).toBeDisabled();
      await reply.press('Enter');
      await reply.press('Control+Enter');
      await page.waitForTimeout(NOTHING_MS);
      expect(uploads).toEqual([]);
      expect((await stubSession(request, id)).sends).toEqual([]);
      await expectStaged(dock, ['one.txt']);

      await buttonIn(dock, 'Remove one.txt').click();
      await expect(line).toHaveCount(0);
      // Taken from the browser, and refused.
      expect(await pasteFiles(reply, [text('two.txt')])).toBe(true);
      await expect(line).toBeVisible();
      await expectStaged(dock, []);
      await reply.press('End');
      await reply.pressSequentially('s');
      await expect(line).toHaveCount(0);
      await reply.press('Enter');
      await expect(dock.getByText('Noted: /compact keep the plans', { exact: true })).toBeVisible({ timeout: 15000 });
      expect(uploads).toEqual([]);
    });
  });

  test('a message refused for a file goes back to the box with Edit, and a file removed there leaves the item', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(90_000);
    await withAgent(request, testUser, testProject, async ({ itemNumber, id }) => {
      await setStubState(request, id, IDLE);
      const uploads = uploadsOf(page);
      await openChat(page, testProject.key, itemNumber);
      const dock = dockOf(page);
      const reply = replyOf(dock);
      const onItem = async () => (await api.listAttachments(request, testUser.token, testProject.key, itemNumber)).map((f) => f.filename).sort();
      await page.route(SEND_ROUTE, (route) => route.fulfill({
        status: 400, contentType: 'application/json',
        body: JSON.stringify({ error: { code: 'VALIDATION_ERROR', message: 'x', error_key: 'agent_attachment_unavailable' } }),
      }), { times: 1 });

      await pasteFiles(reply, [text('one.txt'), text('two.txt')]);
      await reply.pressSequentially('see these');
      await reply.press('Enter');
      await expect(rowsOf(dock)).toContainText("Not sent: A file of this message can't be sent", { timeout: 15000 });
      await expect(sentFilesOf(rowsOf(dock))).toHaveCount(2);
      expect(await onItem()).toEqual(['one.txt', 'two.txt']);

      await buttonIn(rowsOf(dock), 'Edit').click();
      await expect(reply).toHaveValue('see these');
      await expect(rowsOf(dock)).toHaveCount(0);
      await expectStaged(dock, ['one.txt', 'two.txt']);
      await buttonIn(dock, 'Remove one.txt').click();
      await expectStaged(dock, ['two.txt']);
      await expect.poll(onItem, { timeout: 10000 }).toEqual(['two.txt']);

      await reply.press('Enter');
      await expect(dock.getByText('Noted: see these', { exact: true })).toBeVisible({ timeout: 15000 });
      expect(uploads).toHaveLength(2);
      await expectSentWith(request, id, { token: testUser.token, projectKey: testProject.key, itemNumber }, 'see these', ['two.txt']);
    });
  });

  test('a box that grows leaves a reader at the end there, and one who scrolled up where they were', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(120_000);
    await withAgent(request, testUser, testProject, async ({ itemNumber, id }) => {
      await setStubState(request, id, IDLE);
      await openLongChat(page, request, testProject.key, itemNumber, id);
      const dock = dockOf(page);
      const reply = replyOf(dock);
      const turns = turnsOf(dock);
      const last = turns.getByText('Pushed: filler 30', { exact: true });
      const many = ['one', 'two', 'three', 'four', 'five', 'six'].map((name) => text(`a-longer-name-${name}.txt`));

      await expect(last).toBeInViewport({ ratio: 1 });
      await pasteFiles(reply, many);
      await expect(dock.getByTestId('file-chip')).toHaveCount(6);
      await expect(last).toBeInViewport({ ratio: 1 });

      // A click there is no scroll: the reader still follows. On the pane, as a click on a line scrolls it into view first.
      await turns.click({ position: { x: 5, y: 5 } });
      await scrollTurnsTo(turns, 'nowhere');
      await pushStubTurn(request, id, 'after a click');
      await expect(turns.getByText('Pushed: after a click', { exact: true })).toBeInViewport({ ratio: 1, timeout: 15000 });

      expect(await scrollTurnsTo(turns, 'top')).toBe(0);
      await pasteFiles(reply, [text('empty.txt', '')]);
      await expect(alertIn(dock, 'Empty, so not attached: empty.txt')).toBeVisible();
      await scrollTurnsTo(turns, 'nowhere');
      await pushStubTurn(request, id, 'far below');
      await expect(turns.getByText('Pushed: far below', { exact: true })).toBeAttached({ timeout: 15000 });
      expect(await scrollTurnsTo(turns, 'nowhere')).toBe(0);
    });
  });

  test('a message whose upload ends behind the earlier sessions is in view on the way back', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(90_000);
    await withAgent(request, testUser, testProject, async ({ itemNumber, id }) => {
      await setStubState(request, id, IDLE);
      await withEarlierSession(page);
      const held = await holdUploads(page);
      await openLongChat(page, request, testProject.key, itemNumber, id);
      const dock = dockOf(page);
      const turns = turnsOf(dock);

      await pasteFiles(replyOf(dock), [text('one.txt')]);
      await replyOf(dock).pressSequentially('from the top');
      await scrollTurnsTo(turns, 'top');
      await replyOf(dock).press('Enter');
      await expect.poll(() => held.length).toBe(1);
      await buttonIn(dock, 'Earlier sessions (1)').click();
      await expect(turns).toBeHidden();
      await held[0].continue();
      await expect(turns.getByText('Noted: from the top', { exact: true })).toBeAttached({ timeout: 15000 });
      await buttonIn(dock, 'Back to the chat').click();
      await expect(turns.getByText('Noted: from the top', { exact: true })).toBeInViewport({ ratio: 1 });
    });
  });

  test("on a customer's ticket the box says that they see the files", async ({ page, request, testUser, testProject }) => {
    test.setTimeout(90_000);
    await withAgent(request, testUser, testProject, async ({ itemNumber }) => {
      await openChat(page, testProject.key, itemNumber);
      const dock = dockOf(page);
      const line = dock.getByRole('status').filter({ hasText: 'The customer who opened this ticket can see the files you attach.' });

      // An internal item, which the page beside the chat has loaded.
      await pasteFiles(replyOf(dock), [text('one.txt')]);
      await expectStaged(dock, ['one.txt']);
      await page.waitForTimeout(NOTHING_MS);
      await expect(line).toHaveCount(0);

      await api.updateWorkItem(request, testUser.token, testProject.key, itemNumber, { visibility: 'portal' });
      await page.goto('/d/projects');
      await page.goto(`/d/projects/${testProject.key}/items/${itemNumber}`);
      await expect(replyOf(dock)).toBeEnabled({ timeout: 15000 });
      await expect(line).toHaveCount(0);
      await pasteFiles(replyOf(dock), [text('one.txt')]);
      await expect(line).toBeVisible({ timeout: 10000 });
      await buttonIn(dock, 'Remove one.txt').click();
      await expect(line).toHaveCount(0);
    });
  });
});
