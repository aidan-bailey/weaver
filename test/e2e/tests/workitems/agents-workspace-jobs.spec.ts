import type { APIRequestContext, Page } from '@playwright/test';
import { test, expect, getAdminToken, type TestProject, type TestUser } from '../../lib/fixtures';
import * as api from '../../lib/api';
import {
  appendStubJobLog,
  loomSessionId,
  setStubDiff,
  setStubJobs,
  setUpAgentItem,
  startAgentAndWait,
  type StubJobIn,
} from '../../lib/loom';

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';

// Every stub agent's first turn reads the same.
const FIRST_TURN = 'I read the item and have a question before I start.';

const panelOf = (page: Page) => page.getByRole('region', { name: 'Agent panel', exact: true });
const replyOf = (page: Page) => page.getByRole('textbox', { name: 'Reply', exact: true });
const rowOf = (page: Page, displayId: string) =>
  page.getByTestId('agent-workspace-row').filter({ has: page.getByText(displayId, { exact: true }) });
const headerJobsButton = (page: Page) => page.getByRole('button', { name: /^Jobs/ });
const jobListOf = (page: Page) => panelOf(page).getByRole('list', { name: "The session's jobs", exact: true });
const jobRow = (page: Page, text: string | RegExp) => jobListOf(page).getByRole('button', { name: text });
// The facts line of the shown job (a <p>; the list's sub-lines are spans).
const factsOf = (page: Page, text: RegExp) => panelOf(page).locator('p').filter({ hasText: text });
const isSessionGet = (r: { method(): string; url(): string }, itemNumber: number) =>
  r.method() === 'GET' && new URL(r.url()).pathname.endsWith(`/items/${itemNumber}/agent-session`);
const isLogGet = (r: { method(): string; url(): string }) =>
  r.method() === 'GET' && /\/agent-session\/jobs\/\d+\/log$/.test(new URL(r.url()).pathname);

const ago = (ms: number) => new Date(Date.now() - ms).toISOString();
const running = (id: number, over: Partial<StubJobIn> = {}): StubJobIn => ({
  id,
  state: 'running',
  description: `job ${id} description`,
  command: `make target-${id}`,
  started: ago(60_000),
  ...over,
});
const done = (id: number, over: Partial<StubJobIn> = {}): StubJobIn => ({
  id,
  state: 'done',
  description: `job ${id} description`,
  command: `make target-${id}`,
  started: ago(120_000),
  ended: ago(90_000),
  exit: { code: 0 },
  ...over,
});
const JOB_9 = (over: Partial<StubJobIn> = {}) => running(9, { description: 'make test-web', ...over });
const JOB_5 = (over: Partial<StubJobIn> = {}) => done(5, { description: 'make lint', ...over });

/**
 * Waits for a further read of the session's view, after the page has settled. While the live stream is open the view
 * polls only every 30 s, so the read is made to come from a change the stream carries: `jobs`, set again with the running
 * job's description changed (its state and the focus kept, so nothing a test asserts on moves).
 */
async function rereadAfterAJobChange(
  page: Page,
  request: APIRequestContext,
  ids: { sessionId: number; itemNumber: number },
  hook: Parameters<typeof setStubJobs>[2],
): Promise<void> {
  const read = page.waitForResponse((r) => isSessionGet(r.request(), ids.itemNumber), { timeout: 15000 });
  await setStubJobs(request, ids.sessionId, hook);
  await read;
}

/** Counts the page's job log reads: every GET .../agent-session/jobs/<n>/log, as its path and query. */
function collectLogReads(page: Page): string[] {
  const reads: string[] = [];
  page.on('request', (r) => {
    if (isLogGet(r)) reads.push(new URL(r.url()).pathname.replace(/^.*\/jobs\//, '') + new URL(r.url()).search);
  });
  return reads;
}

/** Waits until the count has held still for a second: the shown job's drain has settled. */
async function settle(page: Page, reads: string[]): Promise<void> {
  for (let seen = -1; seen !== reads.length; ) {
    seen = reads.length;
    await page.waitForTimeout(1000);
  }
}

test.describe('Agents workspace jobs', () => {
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

  test('with no jobs there is no Jobs button, and the tab says so', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(90_000);
    await withAgent(request, testUser, testProject, async ({ path, itemNumber }) => {
      const read = page.waitForResponse((r) => isSessionGet(r.request(), itemNumber));
      await page.goto(path);
      await read;
      await expect(page.getByText(FIRST_TURN)).toBeVisible({ timeout: 15000 });
      const changes = page.getByRole('button', { name: 'Changes', exact: true });
      await expect(changes).toBeVisible({ timeout: 15000 });
      await expect(headerJobsButton(page)).toHaveCount(0);

      await changes.click();
      const panel = panelOf(page);
      await expect(panel).toBeVisible();
      await panel.getByRole('tab', { name: 'Jobs', exact: true }).click();
      await expect(panel.getByText('No jobs.', { exact: true })).toBeVisible();
      await expect(headerJobsButton(page)).toHaveCount(0);
    });
  });

  test('jobs alone leave the panel shut; the header button counts the live ones and opens the tab', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(90_000);
    await withAgent(request, testUser, testProject, async ({ path, sessionId, itemNumber }) => {
      await setStubJobs(request, sessionId, { jobs: [JOB_9(), JOB_5()], focus: 9, logs: { 9: '> vitest run\n', 5: 'ok\n' } });
      await page.goto(path);
      const button = page.getByRole('button', { name: 'Jobs 1 running or waiting', exact: true });
      await expect(button).toBeVisible({ timeout: 15000 });
      await expect(button).toContainText('Jobs 1');
      // After a further read the panel is still shut: jobs never open it.
      await rereadAfterAJobChange(page, request, { sessionId, itemNumber }, { jobs: [JOB_9({ description: 'make test-web --run' }), JOB_5()], focus: 9 });
      await expect(panelOf(page)).toHaveCount(0);

      await button.click();
      const panel = panelOf(page);
      await expect(panel).toBeVisible();
      await expect(panel.getByRole('tab', { name: /^Jobs/ })).toHaveAttribute('aria-selected', 'true');
      await expect(jobRow(page, /make test-web/)).toHaveAttribute('aria-current', 'true');
      await expect(jobRow(page, /make lint/)).toBeVisible();
      await expect(jobRow(page, /make lint/)).not.toHaveAttribute('aria-current');
      await expect(panel.locator('pre')).toContainText('> vitest run', { timeout: 15000 });
    });
  });

  test('a running job is followed, split characters are drawn once, and its end reads the last output', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(120_000);
    await withAgent(request, testUser, testProject, async ({ path, sessionId }) => {
      await setStubJobs(request, sessionId, { jobs: [JOB_9(), JOB_5()], focus: 9, logs: { 9: '> vitest run\n', 5: 'ok\n' } });
      const reads = collectLogReads(page);
      await page.goto(path);
      await headerJobsButton(page).click();
      const panel = panelOf(page);
      const log = panel.locator('pre');
      await expect(log).toContainText('> vitest run', { timeout: 15000 });

      await appendStubJobLog(request, sessionId, 9, '✓ agentPanel.test.ts\n');
      await expect(log).toContainText('✓ agentPanel.test.ts', { timeout: 5000 });

      // A character's bytes are read once: the second append continues at loom's byte end, not a string length.
      // The first read ends mid-line, and the next one carries on from its end.
      await appendStubJobLog(request, sessionId, 9, '✓ do');
      await expect(log).toContainText('✓ do', { timeout: 5000 });
      await appendStubJobLog(request, sessionId, 9, 'ne\n');
      await expect(log).toContainText('✓ done', { timeout: 5000 });
      const text = (await log.textContent()) ?? '';
      expect(text.split('✓ done').length - 1).toBe(1);
      expect(text).toBe('> vitest run\n✓ agentPanel.test.ts\n✓ done\n');

      // The job ends in the same tick as its last output.
      await Promise.all([
        appendStubJobLog(request, sessionId, 9, 'last line\n'),
        setStubJobs(request, sessionId, { jobs: [JOB_9({ state: 'done', ended: ago(0), exit: { code: 0 } }), JOB_5()], focus: 0 }),
      ]);
      await expect(factsOf(page, /job 9 · .*exit 0/)).toBeVisible({ timeout: 15000 });
      await expect(log).toContainText('last line', { timeout: 15000 });
      await settle(page, reads);
      const held = reads.length;
      await page.waitForTimeout(6000);
      expect(reads).toHaveLength(held);
    });
  });

  test('picking a finished job shows its log and stops reading the running one', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(120_000);
    await withAgent(request, testUser, testProject, async ({ path, sessionId }) => {
      await setStubJobs(request, sessionId, { jobs: [JOB_9(), JOB_5()], focus: 9, logs: { 9: '> vitest run\n', 5: 'ok\n' } });
      const reads = collectLogReads(page);
      await page.goto(path);
      await headerJobsButton(page).click();
      const panel = panelOf(page);
      await expect(panel.locator('pre')).toContainText('> vitest run', { timeout: 15000 });
      // Job 9 is polled while it shows, so the collector sees it read more than once.
      await expect.poll(() => reads.filter((r) => r.startsWith('9/')).length, { timeout: 10000 }).toBeGreaterThan(1);

      await jobRow(page, /make lint/).click();
      await expect(jobRow(page, /make lint/)).toHaveAttribute('aria-current', 'true');
      await expect(jobRow(page, /make test-web/)).not.toHaveAttribute('aria-current');
      await expect(panel.locator('pre')).toHaveText('ok\n');

      await settle(page, reads);
      reads.length = 0;
      await page.waitForTimeout(5000);
      expect(reads).toEqual([]);
    });
  });

  test('a log longer than a page says its beginning is left out', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(90_000);
    await withAgent(request, testUser, testProject, async ({ path, sessionId }) => {
      const marker = 'TAIL-MARKER';
      const log = 'x'.repeat(70_000 - marker.length) + marker;
      expect(Buffer.byteLength(log)).toBe(70_000);
      await setStubJobs(request, sessionId, { jobs: [JOB_5()], logs: { 5: log } });
      await page.goto(path);
      await headerJobsButton(page).click();
      const panel = panelOf(page);
      await expect(panel.getByText('Earlier output not shown.', { exact: true })).toBeVisible({ timeout: 15000 });
      await expect(panel.locator('pre')).toContainText(marker);
    });
  });

  test('a burst of many pages is caught up at once, jumping to the tail', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(120_000);
    await withAgent(request, testUser, testProject, async ({ path, sessionId }) => {
      await setStubJobs(request, sessionId, { jobs: [JOB_9()], focus: 9, logs: { 9: '> vitest run\n' } });
      const reads = collectLogReads(page);
      await page.goto(path);
      await headerJobsButton(page).click();
      const panel = panelOf(page);
      const log = panel.locator('pre');
      await expect(log).toContainText('> vitest run', { timeout: 15000 });
      await expect(panel.getByText('Earlier output not shown.', { exact: true })).toHaveCount(0);

      // About 600 KiB in one append: over 9 of loom's 64 KiB pages, so a read per 2 s poll would take 20 s.
      const lines = Array.from({ length: 30_000 }, (_, i) => `burst line ${String(i + 1).padStart(6, '0')} ..\n`).join('');
      const burst = lines + 'CATCHUP-TAIL\n';
      expect(Buffer.byteLength(burst)).toBeGreaterThan(9 * 65536);
      reads.length = 0;
      await appendStubJobLog(request, sessionId, 9, burst);

      // Within a few seconds: one wait for the poll, then the catch-up reads back to back.
      await expect(log).toContainText('CATCHUP-TAIL', { timeout: 8000 });
      await expect(panel.getByText('Earlier output not shown.', { exact: true })).toBeVisible();
      // The tail replaced the held log: the burst's first line is gone, and the tail read had no `after`.
      await expect(log).not.toContainText('burst line 000001 ');
      expect(reads.some((r) => r === '9/log')).toBe(true);
      // A bounded number of reads: 8 full pages, the tail, the read after it, and a poll or two around them.
      expect(reads.length).toBeLessThanOrEqual(12);
    });
  });

  test('a job loom refuses says its log is gone, with no error styling', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(90_000);
    await withAgent(request, testUser, testProject, async ({ path, sessionId }) => {
      await setStubJobs(request, sessionId, { jobs: [JOB_9(), JOB_5()], focus: 9, logs: { 9: '> vitest run\n' }, refuse: [5] });
      await page.goto(path);
      await headerJobsButton(page).click();
      const panel = panelOf(page);
      await expect(panel.locator('pre')).toContainText('> vitest run', { timeout: 15000 });

      await jobRow(page, /make lint/).click();
      await expect(panel.getByText("This job's log is no longer available.", { exact: true })).toBeVisible({ timeout: 15000 });
      await expect(panel.getByRole('alert')).toHaveCount(0);
    });
  });

  test("a loom that can't serve logs says so, and the session stays live", async ({ page, request, testUser, testProject }) => {
    test.setTimeout(90_000);
    await withAgent(request, testUser, testProject, async ({ path, sessionId, itemNumber }) => {
      await setStubJobs(request, sessionId, { jobs: [JOB_9()], focus: 9, logs: { 9: '> vitest run\n' }, missing: true });
      await page.goto(path);
      await headerJobsButton(page).click();
      const panel = panelOf(page);
      await expect(panel.getByText("Loom can't serve this session's job logs.", { exact: true })).toBeVisible({ timeout: 15000 });

      await rereadAfterAJobChange(page, request, { sessionId, itemNumber }, { jobs: [JOB_9({ description: 'make test-web --run' })], focus: 9, missing: true });
      await expect(page.getByText(FIRST_TURN)).toBeVisible();
      await expect(rowOf(page, `${testProject.key}-${itemNumber}`)).toBeVisible();
      // The row is not ended: the API still reads the loom session, and has no end for it (an ended row keeps its id).
      expect(await loomSessionId(request, testUser, testProject.key, itemNumber)).toBe(sessionId);
      const row = await request.get(`${BASE_URL}/api/v1/default/projects/${testProject.key}/items/${itemNumber}/agent-session`, {
        headers: { Authorization: `Bearer ${testUser.token}` },
      });
      expect(row.ok()).toBe(true);
      expect((await row.json()).data.session.ended_at).toBeNull();
    });
  });

  test('a job that starts leaves the Changes tab selected', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(90_000);
    await withAgent(request, testUser, testProject, async ({ path, sessionId, itemNumber }) => {
      await setStubDiff(request, sessionId, {
        files: [{ path: 'web/src/x.tsx', old_path: '', status: 'A', binary: false, added: 1, removed: 0, omitted: '', hunks: [{ header: '@@ -0,0 +1 @@', lines: ['+a'], cut: null }] }],
      });
      await page.goto(path);
      const panel = panelOf(page);
      await expect(panel).toBeVisible({ timeout: 15000 });
      const changesTab = panel.getByRole('tab', { name: /^Changes/ });
      await expect(changesTab).toHaveAttribute('aria-selected', 'true');
      await expect(panel.getByRole('tab', { name: 'Jobs', exact: true })).toBeVisible();

      await setStubJobs(request, sessionId, { jobs: [JOB_9()], focus: 9, logs: { 9: '> vitest run\n' } });
      await expect(panel.getByRole('tab', { name: 'Jobs 1 running or waiting', exact: true })).toBeVisible({ timeout: 20000 });
      await rereadAfterAJobChange(page, request, { sessionId, itemNumber }, { jobs: [JOB_9({ description: 'make test-web --run' })], focus: 9 });
      await expect(changesTab).toHaveAttribute('aria-selected', 'true');
      await expect(panel.getByRole('tab', { name: /^Jobs/ })).toHaveAttribute('aria-selected', 'false');
    });
  });

  test('a reply with a finished job showing sends no log read', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(90_000);
    await withAgent(request, testUser, testProject, async ({ path, sessionId, itemNumber }) => {
      await setStubJobs(request, sessionId, { jobs: [JOB_5()], logs: { 5: 'ok\n' } });
      const reads = collectLogReads(page);
      await page.goto(path);
      await headerJobsButton(page).click();
      await expect(panelOf(page).locator('pre')).toHaveText('ok\n', { timeout: 15000 });
      await settle(page, reads);
      expect(reads.length).toBeGreaterThan(0);
      reads.length = 0;

      const text = 'Go with the first layout';
      await replyOf(page).fill(text);
      const session = page.waitForResponse((r) => isSessionGet(r.request(), itemNumber), { timeout: 20000 });
      await page.getByRole('button', { name: 'Send', exact: true }).click();
      await expect(page.getByText(text, { exact: true })).toBeVisible({ timeout: 15000 });
      await session;
      // A short bounded settle: a read would have started by now.
      await page.waitForTimeout(2000);
      expect(reads).toEqual([]);
    });
  });

  test('a picked job stays picked across a trip to another agent', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(120_000);
    const { repo, item, displayId: idA } = await setUpAgentItem(request, testUser, testProject);
    try {
      const key = testProject.key;
      const b = await api.createWorkItem(request, testUser.token, key, {
        title: 'Second agent item', type: 'task', repository_ids: [repo.id], assignee_id: testUser.id,
      });
      await startAgentAndWait(request, testUser, key, item.item_number);
      await startAgentAndWait(request, testUser, key, b.item_number);
      const sessionId = await loomSessionId(request, testUser, key, item.item_number);
      await setStubJobs(request, sessionId, { jobs: [JOB_9(), JOB_5()], focus: 9, logs: { 9: '> vitest run\n', 5: 'ok\n' } });

      await page.goto(`/user/agents/d/${idA}`);
      await headerJobsButton(page).click();
      const panel = panelOf(page);
      await jobRow(page, /make lint/).click();
      await expect(jobRow(page, /make lint/)).toHaveAttribute('aria-current', 'true');
      await expect(panel.locator('pre')).toHaveText('ok\n', { timeout: 15000 });

      // Agent B has no jobs: its session's read decides the empty list, so the absence is checked after it.
      const readB = page.waitForResponse((r) => isSessionGet(r.request(), b.item_number), { timeout: 15000 });
      await rowOf(page, `${key}-${b.item_number}`).click();
      await expect(page).toHaveURL(new RegExp(`/user/agents/d/${key}-${b.item_number}$`));
      await readB;
      await expect(jobListOf(page)).toHaveCount(0);

      await rowOf(page, idA).click();
      await expect(page).toHaveURL(new RegExp(`/user/agents/d/${idA}$`));
      await expect(jobRow(page, /make lint/)).toHaveAttribute('aria-current', 'true', { timeout: 15000 });
      await expect(jobRow(page, /make test-web/)).not.toHaveAttribute('aria-current');
      await expect(panel.locator('pre')).toHaveText('ok\n', { timeout: 15000 });
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });

  test('twelve jobs and a long log: the list is capped, the log scrolls inside, the page does not', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(120_000);
    await withAgent(request, testUser, testProject, async ({ path, sessionId }) => {
      const jobs: StubJobIn[] = [JOB_9({ description: 'make test-web' })];
      for (let id = 1; id <= 11; id++) jobs.push(JOB_5({ id, description: `job number ${id} with a description` }));
      const lines = Array.from({ length: 400 }, (_, i) => `line ${i + 1} of the long log\n`).join('');
      await setStubJobs(request, sessionId, { jobs, focus: 9, logs: { 9: lines } });
      await page.goto(path);
      await headerJobsButton(page).click();
      const panel = panelOf(page);
      const log = panel.locator('pre');
      await expect(log).toContainText('line 400 of the long log', { timeout: 15000 });
      await expect(jobListOf(page).getByRole('button')).toHaveCount(12);

      const sizes = await page.evaluate(() => {
        const panelEl = document.querySelector('section[aria-label="Agent panel"]') as HTMLElement;
        const list = panelEl.querySelector('ul[aria-label]') as HTMLElement;
        const box = panelEl.querySelector('pre')!.parentElement as HTMLElement;
        const page = document.scrollingElement as HTMLElement;
        return {
          panel: panelEl.getBoundingClientRect().height,
          list: list.getBoundingClientRect().height,
          boxScroll: box.scrollHeight,
          boxClient: box.clientHeight,
          pageScroll: page.scrollHeight,
          inner: window.innerHeight,
        };
      });
      expect(sizes.list).toBeLessThanOrEqual(sizes.panel * 0.4);
      expect(sizes.boxScroll).toBeGreaterThan(sizes.boxClient);
      expect(sizes.pageScroll).toBeLessThanOrEqual(sizes.inner + 1);

      // The reader sits at the bottom, so a burst of output well over 40 px tall is followed to the new bottom.
      const gapBelow = () =>
        page.evaluate(() => {
          const box = document.querySelector('section[aria-label="Agent panel"] pre')!.parentElement as HTMLElement;
          return box.scrollHeight - box.scrollTop - box.clientHeight;
        });
      const scrollTop = () =>
        page.evaluate(() => (document.querySelector('section[aria-label="Agent panel"] pre')!.parentElement as HTMLElement).scrollTop);
      await expect.poll(gapBelow, { timeout: 5000 }).toBeLessThanOrEqual(40);
      const burst = (tag: string) => Array.from({ length: 8 }, (_, i) => `${tag} ${i + 1}\n`).join('');
      await appendStubJobLog(request, sessionId, 9, burst('followed'));
      await expect(log).toContainText('followed 8', { timeout: 10000 });
      await expect.poll(gapBelow, { timeout: 5000 }).toBeLessThanOrEqual(40);
      expect(await scrollTop()).toBeGreaterThan(0);

      // A reader who scrolled up more than 40 px is left where they are.
      await page.evaluate(() => {
        (document.querySelector('section[aria-label="Agent panel"] pre')!.parentElement as HTMLElement).scrollTop = 0;
      });
      await expect.poll(scrollTop).toBe(0);
      await page.waitForTimeout(200); // the scroll event, which ends the following, is async
      await appendStubJobLog(request, sessionId, 9, burst('left alone'));
      await expect(log).toContainText('left alone 8', { timeout: 10000 });
      expect(await scrollTop()).toBe(0);
      expect(await gapBelow()).toBeGreaterThan(40);
    });
  });
});
