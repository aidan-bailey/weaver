import type { APIRequestContext, Page, Request, Response } from '@playwright/test';
import { test, expect, getAdminToken, type TestProject, type TestUser } from '../../lib/fixtures';
import * as api from '../../lib/api';
import {
  STUB_BASE,
  STUB_HEAD,
  clearStubDiff,
  clearStubMockup,
  loomSessionId,
  sendAgentReply,
  setStubDiff,
  setStubMockup,
  setStubWhereabouts,
  setUpAgentItem,
  startAgentAndWait,
} from '../../lib/loom';

// Every stub agent's first turn reads the same.
const FIRST_TURN = 'I read the item and have a question before I start.';
const SHORT_BASE = STUB_BASE.slice(0, 7);
const SHORT_HEAD = STUB_HEAD.slice(0, 7);
// The head a commit moves the branch to.
const NEXT_HEAD = '2222222222222222222222222222222222222222';
const TITLE_B = 'Second agent item';

const panelOf = (page: Page) => page.getByRole('region', { name: 'Agent panel', exact: true });
const replyOf = (page: Page) => page.getByRole('textbox', { name: 'Reply', exact: true });
const rowOf = (page: Page, displayId: string) =>
  page.getByTestId('agent-workspace-row').filter({ has: page.getByText(displayId, { exact: true }) });
const isDiffGet = (r: { method(): string; url(): string }) =>
  r.method() === 'GET' && new URL(r.url()).pathname.endsWith('/agent-session/diff');
const isSessionGet = (r: { method(): string; url(): string }, itemNumber: number) =>
  r.method() === 'GET' && new URL(r.url()).pathname.endsWith(`/items/${itemNumber}/agent-session`);
const isSendPost = (r: { method(): string; url(): string }) =>
  r.method() === 'POST' && new URL(r.url()).pathname.endsWith('/agent-session/send');

/**
 * Records, in the order the page sends and hears them, its sends' answers and its reads of the item's session with
 * their answers, from the call on. `answeredReadsAfterSend` counts the session reads the page started once the latest
 * send had answered, and that have answered too: the refetch a send starts, and not a poll already on its way.
 */
function sendTimeline(page: Page, itemNumber: number) {
  const events: { kind: 'send answered' | 'session' | 'session answered'; request: Request }[] = [];
  page.on('request', (request) => {
    if (isSessionGet(request, itemNumber)) events.push({ kind: 'session', request });
  });
  page.on('response', (response) => {
    const request = response.request();
    if (isSendPost(request)) events.push({ kind: 'send answered', request });
    else if (isSessionGet(request, itemNumber)) events.push({ kind: 'session answered', request });
  });
  return {
    answeredReadsAfterSend(): number {
      const answered = events.map((e) => e.kind).lastIndexOf('send answered');
      if (answered < 0) return 0;
      const after = events.slice(answered + 1);
      const started = new Set(after.filter((e) => e.kind === 'session').map((e) => e.request));
      return after.filter((e) => e.kind === 'session answered' && started.has(e.request)).length;
    },
  };
}

interface HunkIn {
  header: string;
  lines: string[];
  cut?: number[];
}
interface FileIn {
  old_path?: string;
  status?: string;
  binary?: boolean;
  added?: number;
  removed?: number;
  hunks?: HunkIn[] | null;
  omitted?: string;
}

/** One of loom's file objects; `added` and `removed` are counted from the `+` and `-` lines of the hunks given. */
function f(path: string, over: FileIn = {}) {
  const hunks = over.hunks === undefined ? [] : over.hunks;
  const lines = (hunks ?? []).flatMap((h) => h.lines);
  return {
    path,
    old_path: '',
    status: 'M',
    binary: false,
    added: lines.filter((l) => l.startsWith('+')).length,
    removed: lines.filter((l) => l.startsWith('-')).length,
    omitted: '',
    ...over,
    hunks: hunks === null ? null : hunks.map((h) => ({ header: h.header, lines: h.lines, cut: h.cut ?? null })),
  };
}

const GO_FILE = 'api/internal/handler/agent_session.go';
const goFile = (lines: string[]) => f(GO_FILE, { hunks: [{ header: '@@ -401,6 +401,8 @@ func Turns', lines }] });
const tsxFile = () => f('web/src/x.tsx', { status: 'A', hunks: [{ header: '@@ -0,0 +1 @@', lines: ['+a'] }] });
const NOTES_FILE = 'docs/notes.md';
const notesFile = () => f(NOTES_FILE, { hunks: [{ header: '@@ -1 +1,2 @@', lines: [' a', '+not yet committed'] }] });
// A file's row: the fold button whose file-name line is exactly the path's last part. The button's accessible name
// also holds the status word, the directory and the counts, so a pattern over it matches a longer name too.
const rowFor = (page: Page, path: string) =>
  panelOf(page).getByRole('button').filter({ has: page.getByText(path.split('/').pop()!, { exact: true }) });

test.describe('Agents workspace changes', () => {
  test.use({ viewport: { width: 1440, height: 900 } });

  /** An item with a started agent, its loom session and the page's URL; `fn` runs, then the repository goes. */
  async function withAgent(
    request: APIRequestContext,
    testUser: TestUser,
    testProject: TestProject,
    fn: (a: { path: string; sessionId: number; itemNumber: number }) => Promise<void>,
  ) {
    const { repo, item } = await setUpAgentItem(request, testUser, testProject);
    try {
      await startAgentAndWait(request, testUser, testProject.key, item.item_number);
      const sessionId = await loomSessionId(request, testUser, testProject.key, item.item_number);
      await fn({ path: `/user/agents/d/${testProject.key}-${item.item_number}`, sessionId, itemNumber: item.item_number });
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  }

  test('with no changes the panel stays shut, and the header opens it', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(90_000);
    await withAgent(request, testUser, testProject, async ({ path, itemNumber }) => {
      const read = page.waitForResponse((r) => isSessionGet(r.request(), itemNumber));
      await page.goto(path);
      await read;
      await expect(page.getByText(FIRST_TURN)).toBeVisible({ timeout: 15000 });
      const button = page.getByRole('button', { name: 'Changes', exact: true });
      await expect(button).toBeVisible({ timeout: 15000 });
      await expect(panelOf(page)).toHaveCount(0);

      await button.click();
      const panel = panelOf(page);
      await expect(panel).toBeVisible();
      await expect(panel.getByText(`No changes since ${SHORT_BASE}.`)).toBeVisible({ timeout: 15000 });
      await expect(page.getByText(FIRST_TURN)).toBeVisible();
    });
  });

  test('changes open the panel by themselves, and diff text is only text', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(90_000);
    await withAgent(request, testUser, testProject, async ({ path, sessionId }) => {
      await setStubDiff(request, sessionId, { files: [goFile([' }', '+func Diff() {}', '+<b>bold</b>', '-// old']), tsxFile()] });
      await page.goto(path);
      const panel = panelOf(page);
      await expect(panel).toBeVisible({ timeout: 15000 });
      await expect(panel.getByRole('tab', { name: 'Changes +3 −1', exact: true })).toHaveAttribute('aria-selected', 'true');
      await expect(panel.getByText('2 files')).toBeVisible({ timeout: 15000 });
      await expect(panel.getByText(`since ${SHORT_BASE}`)).toBeVisible();
      await expect(page.getByText(FIRST_TURN)).toBeVisible();

      const row = rowFor(page, GO_FILE);
      await expect(row).toHaveAttribute('aria-expanded', 'false');
      await row.click();
      await expect(row).toHaveAttribute('aria-expanded', 'true');
      await expect(panel.getByText('+<b>bold</b>', { exact: true })).toBeVisible();
      await expect(panel.locator('b')).toHaveCount(0);
    });
  });

  test('left-out hunks say why', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(90_000);
    await withAgent(request, testUser, testProject, async ({ path, sessionId }) => {
      await setStubDiff(request, sessionId, {
        files: [
          f('web/package-lock.json', { omitted: 'lines', added: 9104, hunks: null }),
          f('test/e2e/fixtures.json', { omitted: 'budget', added: 12, hunks: null }),
          f('web/public/logo.png', { binary: true, hunks: null }),
          f('long.txt', { hunks: [{ header: '@@ -0,0 +1 @@', lines: ['+' + 'x'.repeat(1999)], cut: [0] }] }),
        ],
      });
      await page.goto(path);
      const panel = panelOf(page);
      await expect(panel).toBeVisible({ timeout: 15000 });
      await expect(panel.getByText('4 files')).toBeVisible({ timeout: 15000 });

      await rowFor(page, 'web/package-lock.json').click();
      await expect(panel.getByText('Too long to show here (9104 changed lines).')).toBeVisible();
      await rowFor(page, 'test/e2e/fixtures.json').click();
      await expect(panel.getByText('Not shown: the whole diff is over 1 MiB.')).toBeVisible();
      await rowFor(page, 'web/public/logo.png').click();
      await expect(panel.getByText('Binary file.')).toBeVisible();
      await rowFor(page, 'long.txt').click();
      await expect(panel.getByText(/^\+x{1999}…$/)).toBeVisible();

      expect(await page.evaluate(() => document.documentElement.scrollWidth <= document.documentElement.clientWidth)).toBe(true);
    });
  });

  test('new counts re-read without a reload, and the open file stays open', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(90_000);
    await withAgent(request, testUser, testProject, async ({ path, sessionId }) => {
      await setStubDiff(request, sessionId, { files: [goFile(['+first']), tsxFile()] });
      await page.goto(path);
      const panel = panelOf(page);
      await expect(panel).toBeVisible({ timeout: 15000 });
      const row = rowFor(page, GO_FILE);
      await row.click();
      await expect(row).toHaveAttribute('aria-expanded', 'true');
      await expect(panel.getByText('+first', { exact: true })).toBeVisible();

      // The patch is read again when the session's counts change, which the 5 s session poll brings.
      const reread = page.waitForRequest(isDiffGet, { timeout: 20000 });
      await setStubDiff(request, sessionId, { files: [goFile(['+first', '+second']), tsxFile()] });
      await reread;
      await expect(panel.getByText('+second', { exact: true })).toBeVisible({ timeout: 15000 });
      await expect(row).toHaveAttribute('aria-expanded', 'true');

      const reload = page.waitForRequest(isDiffGet, { timeout: 10000 });
      await panel.getByRole('button', { name: 'Reload the changes', exact: true }).click();
      await reload;
    });
  });

  test('a patch that goes away reads as no changes again', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(90_000);
    await withAgent(request, testUser, testProject, async ({ path, sessionId }) => {
      await setStubDiff(request, sessionId, { files: [goFile(['+only'])] });
      await page.goto(path);
      const panel = panelOf(page);
      await expect(panel).toBeVisible({ timeout: 15000 });
      await expect(rowFor(page, GO_FILE)).toBeVisible({ timeout: 15000 });

      // Opened from the header, the panel stays open at zero counts; opened by the changes alone, it would shut with them.
      await panel.getByRole('button', { name: 'Hide the panel', exact: true }).click();
      await expect(panel).toHaveCount(0);
      const mounted = page.waitForResponse((r) => isDiffGet(r.request()), { timeout: 15000 });
      await page.getByRole('button', { name: /^Changes/ }).click();
      await mounted;
      await expect(rowFor(page, GO_FILE)).toBeVisible();

      // Clearing the patch zeroes the session's counts; the next session read brings them, and the tab reads the diff again.
      const reread = page.waitForResponse((r) => isDiffGet(r.request()), { timeout: 20000 });
      await clearStubDiff(request, sessionId);
      await reread;
      await expect(panel.getByText(`No changes since ${SHORT_BASE}.`, { exact: true })).toBeVisible({ timeout: 15000 });
      await expect(rowFor(page, GO_FILE)).toHaveCount(0);
    });
  });

  test("the tab lists only what isn't committed, on the head it sits on", async ({ page, request, testUser, testProject }) => {
    test.setTimeout(90_000);
    await withAgent(request, testUser, testProject, async ({ path, sessionId }) => {
      // A loom with the uncommitted-only mode: `files` is the branch against its base, `uncommitted` the worktree against its head.
      await setStubDiff(request, sessionId, { head: STUB_HEAD, files: [goFile(['+committed']), tsxFile()], uncommitted: [notesFile()] });
      const read = page.waitForResponse((r) => isDiffGet(r.request()));
      await page.goto(path);
      const response = await read;
      expect(new URL(response.url()).searchParams.get('against')).toBe('head');

      const panel = panelOf(page);
      await expect(panel).toBeVisible({ timeout: 15000 });
      await expect(rowFor(page, NOTES_FILE)).toBeVisible({ timeout: 15000 });
      await expect(rowFor(page, GO_FILE)).toHaveCount(0);
      await expect(rowFor(page, 'web/src/x.tsx')).toHaveCount(0);
      await expect(panel.getByText('1 file', { exact: true })).toBeVisible();
      await expect(panel.getByText(`uncommitted on ${SHORT_HEAD}`, { exact: true })).toBeVisible();
    });
  });

  test('nothing uncommitted says so, on the head', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(90_000);
    await withAgent(request, testUser, testProject, async ({ path, sessionId }) => {
      await setStubDiff(request, sessionId, { head: STUB_HEAD, files: [goFile(['+committed'])], uncommitted: [] });
      await page.goto(path);
      const panel = panelOf(page);
      await expect(panel).toBeVisible({ timeout: 15000 });
      await expect(panel.getByText(`Nothing uncommitted on ${SHORT_HEAD}.`, { exact: true })).toBeVisible({ timeout: 15000 });
      await expect(rowFor(page, GO_FILE)).toHaveCount(0);
    });
  });

  test('a commit re-reads the tab without a reload', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(90_000);
    await withAgent(request, testUser, testProject, async ({ path, sessionId }) => {
      await setStubWhereabouts(request, sessionId, { head: STUB_HEAD, ahead: 1 });
      await setStubDiff(request, sessionId, { head: STUB_HEAD, files: [goFile(['+first'])], uncommitted: [notesFile()] });
      await page.goto(path);
      const panel = panelOf(page);
      await expect(rowFor(page, NOTES_FILE)).toBeVisible({ timeout: 15000 });

      // The agent commits its notes: the branch's counts stay, its head moves, and the worktree is clean. Only the head
      // the next session read brings says the patch changed.
      const reread = page.waitForRequest(isDiffGet, { timeout: 20000 });
      await setStubDiff(request, sessionId, { head: NEXT_HEAD, files: [goFile(['+first'])], uncommitted: [] });
      await setStubWhereabouts(request, sessionId, { head: NEXT_HEAD, ahead: 2 });
      await reread;
      await expect(panel.getByText(`Nothing uncommitted on ${NEXT_HEAD.slice(0, 7)}.`, { exact: true })).toBeVisible({ timeout: 15000 });
      await expect(rowFor(page, NOTES_FILE)).toHaveCount(0);
    });
  });

  test('hide holds across agents', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(120_000);
    const { repo, item, displayId: idA } = await setUpAgentItem(request, testUser, testProject);
    try {
      const key = testProject.key;
      const b = await api.createWorkItem(request, testUser.token, key, {
        title: TITLE_B, type: 'task', repository_ids: [repo.id], assignee_id: testUser.id,
      });
      await startAgentAndWait(request, testUser, key, item.item_number);
      await startAgentAndWait(request, testUser, key, b.item_number);
      await setStubDiff(request, await loomSessionId(request, testUser, key, item.item_number), { files: [goFile(['+a1'])] });
      await setStubDiff(request, await loomSessionId(request, testUser, key, b.item_number), { files: [tsxFile(), goFile(['+b1', '+b2'])] });

      await page.goto(`/user/agents/d/${idA}`);
      const panel = panelOf(page);
      const changesButton = page.getByRole('button', { name: /^Changes/ });
      await expect(panel).toBeVisible({ timeout: 15000 });
      await panel.getByRole('button', { name: 'Hide the panel', exact: true }).click();
      await expect(panel).toHaveCount(0);
      await expect(changesButton).toBeVisible();

      await rowOf(page, `${key}-${b.item_number}`).click();
      await expect(panel).toBeVisible({ timeout: 15000 });
      await expect(panel.getByText('2 files')).toBeVisible({ timeout: 15000 });

      await rowOf(page, idA).click();
      await expect(page).toHaveURL(new RegExp(`/user/agents/d/${idA}$`));
      await expect(changesButton).toBeVisible({ timeout: 15000 });
      await expect(panel).toHaveCount(0);
      await changesButton.click();
      await expect(panel).toBeVisible();
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });

  test('back from an agent with no changes, the open files start afresh', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(120_000);
    const { repo, item, displayId: idA } = await setUpAgentItem(request, testUser, testProject);
    try {
      const key = testProject.key;
      const b = await api.createWorkItem(request, testUser.token, key, {
        title: TITLE_B, type: 'task', repository_ids: [repo.id], assignee_id: testUser.id,
      });
      await startAgentAndWait(request, testUser, key, item.item_number);
      await startAgentAndWait(request, testUser, key, b.item_number);
      // One file, so its fold starts open. B's session has no diff, so its panel stays shut and no Changes body mounts.
      await setStubDiff(request, await loomSessionId(request, testUser, key, item.item_number), { files: [goFile(['+a1'])] });

      await page.goto(`/user/agents/d/${idA}`);
      const panel = panelOf(page);
      await expect(panel).toBeVisible({ timeout: 15000 });
      const row = rowFor(page, GO_FILE);
      await expect(row).toHaveAttribute('aria-expanded', 'true', { timeout: 15000 });
      await row.click();
      await expect(row).toHaveAttribute('aria-expanded', 'false');

      const readB = page.waitForResponse((r) => isSessionGet(r.request(), b.item_number));
      await rowOf(page, `${key}-${b.item_number}`).click();
      await expect(page).toHaveURL(new RegExp(`/user/agents/d/${key}-${b.item_number}$`));
      await readB;
      await expect(page.getByRole('button', { name: /^Changes/ })).toBeVisible({ timeout: 15000 });
      await expect(panel).toHaveCount(0);

      await rowOf(page, idA).click();
      await expect(page).toHaveURL(new RegExp(`/user/agents/d/${idA}$`));
      await expect(panel).toBeVisible({ timeout: 15000 });
      await expect(row).toHaveAttribute('aria-expanded', 'true', { timeout: 15000 });
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });

  test('a mockup takes the tab, and a pick holds', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(120_000);
    await withAgent(request, testUser, testProject, async ({ path, sessionId }) => {
      await setStubDiff(request, sessionId, { files: [goFile(['+only'])] });
      await page.goto(path);
      const panel = panelOf(page);
      await expect(panel).toBeVisible({ timeout: 15000 });
      await expect(panel.getByText(`since ${SHORT_BASE}`)).toBeVisible({ timeout: 15000 });

      // A mockup that appears opens a hidden panel again, on its tab.
      await panel.getByRole('button', { name: 'Hide the panel', exact: true }).click();
      await expect(panel).toHaveCount(0);
      await setStubMockup(request, sessionId, { screen: 'layout.html', html: '<h2>Which layout?</h2>' });
      await expect(panel).toBeVisible({ timeout: 20000 });
      const mockupTab = panel.getByRole('tab', { name: /^Mockup/ });
      const changesTab = panel.getByRole('tab', { name: /^Changes/ });
      await expect(mockupTab).toHaveAttribute('aria-selected', 'true');
      await expect(changesTab).toBeVisible();

      await changesTab.click();
      await expect(changesTab).toHaveAttribute('aria-selected', 'true');
      await expect(panel.getByText(`since ${SHORT_BASE}`)).toBeVisible({ timeout: 15000 });

      // A new screen does not take the tab back from the user's pick.
      await setStubMockup(request, sessionId, { screen: 'layout-v2.html', html: '<h2>Now which colours?</h2>' });
      await expect(panel.getByRole('tab', { name: 'Mockup new', exact: true })).toBeVisible({ timeout: 20000 });
      await expect(changesTab).toHaveAttribute('aria-selected', 'true');

      await clearStubMockup(request, sessionId);
      await expect(panel.getByRole('tab', { name: /^Mockup/ })).toHaveCount(0, { timeout: 20000 });
      await expect(changesTab).toHaveAttribute('aria-selected', 'true');
      await expect(panel.getByText(`since ${SHORT_BASE}`)).toBeVisible();
    });
  });

  test('widening keeps the draft and the open files', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(120_000);
    await withAgent(request, testUser, testProject, async ({ path, sessionId }) => {
      // Two files, so nothing starts open.
      await setStubDiff(request, sessionId, { files: [goFile(['+only']), tsxFile()] });
      await page.goto(path);
      const panel = panelOf(page);
      await expect(panel).toBeVisible({ timeout: 15000 });
      await expect(panel.getByText('2 files')).toBeVisible({ timeout: 15000 });
      await expect(page.getByText(FIRST_TURN)).toBeVisible();
      await replyOf(page).fill('half a thought');
      const row = rowFor(page, GO_FILE);
      await expect(row).toHaveAttribute('aria-expanded', 'false');
      await row.click();
      await expect(row).toHaveAttribute('aria-expanded', 'true');

      await panel.getByRole('button', { name: 'Widen the panel', exact: true }).click();
      await expect(page.getByText(FIRST_TURN)).toBeHidden();
      await expect(panel.getByRole('tabpanel')).toBeVisible();
      await expect(replyOf(page)).toHaveValue('half a thought');
      await expect(row).toHaveAttribute('aria-expanded', 'true');

      await panel.getByRole('button', { name: 'Show chat', exact: true }).click();
      await expect(page.getByText(FIRST_TURN)).toBeVisible();
      await expect(replyOf(page)).toHaveValue('half a thought');
      await expect(row).toHaveAttribute('aria-expanded', 'true');

      // A trip to the Mockup tab and back keeps the open file too.
      await setStubMockup(request, sessionId, { screen: 'layout.html', html: '<h2>Which layout?</h2>' });
      const mockupTab = panel.getByRole('tab', { name: /^Mockup/ });
      await expect(mockupTab).toHaveAttribute('aria-selected', 'true', { timeout: 20000 });
      await panel.getByRole('tab', { name: /^Changes/ }).click();
      await expect(panel.getByText('2 files')).toBeVisible({ timeout: 15000 });
      await expect(row).toHaveAttribute('aria-expanded', 'true');
      await expect(rowFor(page, 'web/src/x.tsx')).toHaveAttribute('aria-expanded', 'false');
    });
  });

  test('below xl a button opens the panel', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(90_000);
    await withAgent(request, testUser, testProject, async ({ path, sessionId }) => {
      await setStubDiff(request, sessionId, { files: [goFile(['+only'])] });
      await page.setViewportSize({ width: 1024, height: 768 });
      await page.goto(path);
      const button = page.getByRole('button', { name: /^Changes/ });
      await expect(button).toBeVisible({ timeout: 15000 });
      await expect(page.getByText(FIRST_TURN)).toBeVisible();
      await expect(panelOf(page)).toHaveCount(0);

      await button.click();
      await expect(panelOf(page)).toBeVisible();
      await expect(page.getByText(FIRST_TURN)).toBeHidden();
    });
  });

  test('a refused read says why', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(90_000);
    await withAgent(request, testUser, testProject, async ({ path, sessionId }) => {
      await setStubDiff(request, sessionId, { refuse: 'the worktree is gone', files: [goFile(['+only'])] });
      await page.goto(path);
      const panel = panelOf(page);
      await expect(panel).toBeVisible({ timeout: 15000 });
      await expect(panel.getByText(/the worktree is gone/)).toBeVisible({ timeout: 15000 });
      await expect(panel.getByRole('button', { name: 'Reload the changes', exact: true })).toBeVisible();
    });
  });

  test('a reply that leaves the session Ready reads no diff', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(90_000);
    await withAgent(request, testUser, testProject, async ({ path, sessionId, itemNumber }) => {
      await setStubDiff(request, sessionId, { files: [goFile(['+first']), tsxFile()] });
      const reads: string[] = [];
      page.on('request', (r) => {
        if (isDiffGet(r)) reads.push(r.url());
      });
      await page.goto(path);
      await expect(panelOf(page).getByText('2 files')).toBeVisible({ timeout: 15000 });
      const before = reads.length;
      expect(before).toBeGreaterThan(0);

      const text = 'Go with the first layout';
      await replyOf(page).fill(text);
      const timeline = sendTimeline(page, itemNumber);
      await page.getByRole('button', { name: 'Send', exact: true }).click();
      await expect(page.getByText(text, { exact: true })).toBeVisible({ timeout: 15000 });
      // The send's own refetch has answered: a session read the page started after the send answered.
      await expect.poll(() => timeline.answeredReadsAfterSend(), { timeout: 20000 }).toBeGreaterThan(0);
      // A short bounded settle: a read would have started by now.
      await page.waitForTimeout(2000);
      expect(reads).toHaveLength(before);
    });
  });

  test('a busy turn reads once, when it ends', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(120_000);
    await withAgent(request, testUser, testProject, async ({ path, sessionId, itemNumber }) => {
      await setStubDiff(request, sessionId, { files: [goFile(['+first']), tsxFile()] });
      const reads: string[] = [];
      page.on('request', (r) => {
        if (isDiffGet(r)) reads.push(r.url());
      });
      await page.goto(path);
      await expect(panelOf(page).getByText('2 files')).toBeVisible({ timeout: 15000 });
      const before = reads.length;
      expect(before).toBeGreaterThan(0);

      const statusIs = (status: string) => async (r: Response) =>
        isSessionGet(r.request(), itemNumber) &&
        ((await r.json().catch(() => null)) as { data?: { loom?: { status?: string } } } | null)?.data?.loom?.status === status;

      const running = page.waitForResponse(statusIs('Running'), { timeout: 30000 });
      await sendAgentReply(request, testUser.token, testProject.key, itemNumber, '[e2e] busy');
      await running;
      // A short bounded settle: a read would have started by now.
      await page.waitForTimeout(2000);
      expect(reads).toHaveLength(before);

      const ready = page.waitForResponse(statusIs('Ready'), { timeout: 30000 });
      await sendAgentReply(request, testUser.token, testProject.key, itemNumber, 'done');
      await ready;
      await expect.poll(() => reads.length, { timeout: 15000 }).toBe(before + 1);
      await page.waitForTimeout(2000);
      expect(reads).toHaveLength(before + 1);
    });
  });
});
