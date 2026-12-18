import type { APIRequestContext, Page } from '@playwright/test';
import { mkdtempSync, rmSync } from 'fs';
import { tmpdir } from 'os';
import { join } from 'path';
import { test, expect, getAdminToken, type TestProject, type TestUser } from '../../lib/fixtures';
import * as api from '../../lib/api';
import { BASE_URL, PULL_BRANCH, SEND_REPOSITORY_TOKEN, setUpSendPullRequestItem, startAgentAndWait, stubSessions } from '../../lib/loom';
import { openThroughApi, pullsUrl, readPull, waitForGitHub, withMergedStatusWorkflow } from '../../lib/pullRequests';
import { isStubMerge, setStubPull, stubPulls } from '../../lib/githubStub';
import { pushCommitToWeaver } from '../../lib/weaverCheckout';

// A Weaver pull request on a GitHub repository has a GitHub pull request behind it. The repository is a
// `send-pulls-*` one (setUpSendPullRequestItem): it has a token, Weaver mirrors it from the GitHub stub
// (test/e2e/stubs/github/server.mjs), which also takes pushes to it and serves its pull requests. The worker's
// `repository.pulls` sync (every 15 s, or soon after a request, in the E2E stack) sends the branch, creates the GitHub
// pull request (number 101 on a fresh stub repository) and reads GitHub's state back; the send task pushes every 15 s.
// The stub's hooks (setStubPull) act "on GitHub". Each test makes its own repository, so the stub's pull requests are
// its own.

test.use({ viewport: { width: 1440, height: 900 } });

const AT_HEAD = 'GitHub has not received the latest commit yet.';

/** An item with a started agent on a fresh `send-pulls-*` repository, and the repository's name. */
async function setUp(request: APIRequestContext, testUser: TestUser, testProject: TestProject) {
  const set = await setUpSendPullRequestItem(request, testUser, testProject);
  await startAgentAndWait(request, testUser, testProject.key, set.item.item_number);
  return { ...set, name: `send-pulls-${set.suffix}` };
}

/** Runs body with a scratch directory for clones, removed afterwards. */
async function withScratch(body: (scratch: string) => Promise<void>) {
  const scratch = mkdtempSync(join(tmpdir(), 'weaver-pr-github-'));
  try {
    await body(scratch);
  } finally {
    rmSync(scratch, { recursive: true, force: true });
  }
}

/** The worker's pull sync interval in the E2E stack (PULL_SYNC_INTERVAL in docker-compose.e2e.yml). */
const SYNC_INTERVAL_MS = 15_000;

/**
 * Reads the item's session every 500 ms for `ms` and fails at the first read that finds it closing or ended: a
 * bounded window, since a close an action asked for may land after the read that first saw the item move.
 */
async function expectSessionLiveFor(request: APIRequestContext, testUser: TestUser, projectKey: string, itemNumber: number, ms: number) {
  const url = `${BASE_URL}/api/v1/default/projects/${projectKey}/items/${itemNumber}/agent-session`;
  const deadline = Date.now() + ms;
  for (;;) {
    const res = await request.get(url, { headers: { Authorization: `Bearer ${testUser.token}` } });
    expect(res.ok(), `GET agent-session: ${res.status()}`).toBe(true);
    const session = (await res.json()).data.session;
    expect(session, 'the item has no session').not.toBeNull();
    expect({ close_requested_at: session.close_requested_at, ended_at: session.ended_at }, 'an action closed the session').toEqual({ close_requested_at: null, ended_at: null });
    if (Date.now() >= deadline) return;
    await new Promise((resolve) => setTimeout(resolve, 500));
  }
}

/** Reloads the page until `shown` is visible: the page does not poll a pull request that waits for nothing. */
async function reloadUntil(page: Page, shown: () => ReturnType<Page['getByText']>, timeout = 90_000) {
  await expect(async () => {
    await page.reload();
    await expect(shown()).toBeVisible({ timeout: 2_000 });
  }).toPass({ timeout, intervals: [2_000] });
}

test.describe('Pull requests on GitHub', () => {
  test('opening a pull request creates the GitHub one and shows its link', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(300_000);
    const { item, name } = await setUp(request, testUser, testProject);
    const pr = await openThroughApi(request, testUser, testProject, item, 'Fix the GitHub link');
    const gh = await waitForGitHub(request, testUser, testProject.key, pr.repoId, pr.number);
    expect(gh).toEqual({ number: 101, url: `https://github.com/weaver-e2e/${name}/pull/101` });

    // GitHub has one pull request, with Weaver's title and description, from the session's branch into main.
    const { pulls, calls } = await stubPulls(request, name);
    expect(pulls).toHaveLength(1);
    expect(pulls[0]).toMatchObject({ number: 101, state: 'open', title: 'Fix the GitHub link', body: 'Opened by the spec.', head: { ref: PULL_BRANCH }, base: { ref: 'main' } });
    expect(calls.filter((c) => c.method === 'POST')).toHaveLength(1);

    await page.goto(pr.path);
    const link = page.getByTestId('pull-request-github-link');
    await expect(link).toHaveText('GitHub #101');
    await expect(link).toHaveAttribute('href', gh.url);
    await expect(link).toHaveAttribute('rel', 'noopener noreferrer');
    await expect(page.getByTestId('pull-request-event').filter({ hasText: 'opened GitHub pull request #101' })).toHaveCount(1);
    await expect(page.getByTestId('pull-request-merge')).toBeEnabled();
  });

  test("an agent's open_pull_request route does the same", async ({ request, testUser, testProject }) => {
    test.setTimeout(300_000);
    const { displayId, repo, name } = await setUp(request, testUser, testProject);
    const sent = (await stubSessions(request)).find((s) => s.created.title.startsWith(`[${displayId}]`));
    const key = sent?.created.mcp_servers?.weaver?.env?.WEAVER_API_KEY;
    expect(key).toMatch(/^wvk_/);
    const route = `${BASE_URL}/api/v1/user/agent-pull-request`;
    const headers = { Authorization: `Bearer ${key}` };

    const opened = await request.post(route, { headers, data: { title: 'Opened by the agent', description: 'The agent says what it did.' } });
    expect(opened.status()).toBe(201);
    const number: number = (await opened.json()).data.number;
    // The session's owner reads it in the project, open.
    expect((await readPull(request, testUser, testProject.key, repo.id, number))?.state).toBe('open');
    const gh = await waitForGitHub(request, testUser, testProject.key, repo.id, number);

    const { pulls } = await stubPulls(request, name);
    expect(pulls).toHaveLength(1);
    expect(pulls[0]).toMatchObject({ number: gh.number, title: 'Opened by the agent', body: 'The agent says what it did.', head: { ref: PULL_BRANCH } });

    // Asked again, the route answers the open one, with GitHub's link for the agent to give.
    const again = await request.post(route, { headers, data: { title: 'Opened by the agent', description: '' } });
    expect(again.status()).toBe(200);
    expect((await again.json()).data).toMatchObject({ number, already_open: true, github_url: gh.url });
    expect((await stubPulls(request, name)).pulls).toHaveLength(1);
  });

  test('a new commit reaches the GitHub pull request', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(720_000);
    const { item, repo, name } = await setUp(request, testUser, testProject);
    const pr = await openThroughApi(request, testUser, testProject, item, 'Follow the head');
    await waitForGitHub(request, testUser, testProject.key, pr.repoId, pr.number);

    // Before the push, GitHub's pull request is at the head Weaver stored.
    const before = (await readPull(request, testUser, testProject.key, pr.repoId, pr.number))?.head_commit;
    expect((await stubPulls(request, name)).pulls[0].head.sha).toBe(before);

    await withScratch(async (scratch) => {
      // A commit pushed to Weaver's copy of the branch, as a session or a developer would.
      const commit = await pushCommitToWeaver(request, testUser, repo.id, scratch, PULL_BRANCH, 'More pull work');
      expect(commit).not.toBe(before);

      // The worker sends it with no press, and GitHub's pull request is at it.
      await expect
        .poll(async () => (await stubPulls(request, name)).pulls[0].head.sha, { timeout: 150_000, intervals: [2_000], message: 'the new commit never reached GitHub' })
        .toBe(commit);
      expect((await api.getGitHubStubRefs(request, name))[`refs/heads/${PULL_BRANCH}`]).toBe(commit);
      await waitForGitHub(request, testUser, testProject.key, pr.repoId, pr.number);
      expect((await readPull(request, testUser, testProject.key, pr.repoId, pr.number))?.head_commit).toBe(commit);
    });

    await page.goto(pr.path);
    await expect(page.getByTestId('pull-request-merge')).toBeEnabled();
    await expect(page.getByTestId('pull-request-github-notice-head_pending')).toHaveCount(0);
  });

  test('a head GitHub lacks cannot be merged', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(660_000);
    const adminToken = getAdminToken();
    const { item, repo } = await setUp(request, testUser, testProject);
    const pr = await openThroughApi(request, testUser, testProject, item, 'Not at the head yet');
    await waitForGitHub(request, testUser, testProject.key, pr.repoId, pr.number);

    // Without its token the repository sends nothing, so a new commit stays off GitHub as long as the test needs.
    await api.updateNamespaceRepository(request, adminToken, 'default', repo.id, { token: '' });
    let commit = '';
    await withScratch(async (scratch) => {
      commit = await pushCommitToWeaver(request, testUser, repo.id, scratch, PULL_BRANCH, 'Unsent pull work');
    });
    await expect
      .poll(async () => (await readPull(request, testUser, testProject.key, pr.repoId, pr.number))?.head_commit, { timeout: 60_000, message: 'the new commit never became the head' })
      .toBe(commit);

    const read = page.waitForResponse((r) => r.request().method() === 'GET' && r.url().endsWith(`/pull-requests/${pr.repoId}/${pr.number}`));
    await page.goto(pr.path);
    await read;
    const merge = page.getByTestId('pull-request-merge');
    await expect(merge).toBeDisabled();
    await expect(merge).toHaveAccessibleDescription(AT_HEAD);
    await expect(page.getByTestId('pull-request-github-notice-head_pending')).toHaveText(AT_HEAD);

    // With the token back the worker sends the commit, and the page, which polls while it waits, turns Merge on.
    await api.updateNamespaceRepository(request, adminToken, 'default', repo.id, { token: SEND_REPOSITORY_TOKEN });
    await expect(merge).toBeEnabled({ timeout: 150_000 });
    await expect(page.getByTestId('pull-request-github-notice-head_pending')).toHaveCount(0);
    expect((await readPull(request, testUser, testProject.key, pr.repoId, pr.number))?.github?.head).toBe(commit);
  });

  test("a conflict shows GitHub's state", async ({ page, request, testUser, testProject }) => {
    test.setTimeout(660_000);
    const { item, repo, name } = await setUp(request, testUser, testProject);
    const pr = await openThroughApi(request, testUser, testProject, item, 'Conflicts on GitHub');
    await waitForGitHub(request, testUser, testProject.key, pr.repoId, pr.number);

    // GitHub now reports conflicts. Weaver reads mergeability only while its stored one is stale, and it may already
    // hold GitHub's first answer (clean): a new head makes it stale, so a commit is pushed after the state is set.
    await setStubPull(request, name, 101, { mergeable_state: 'dirty' });
    let commit = '';
    await withScratch(async (scratch) => {
      commit = await pushCommitToWeaver(request, testUser, repo.id, scratch, PULL_BRANCH, 'Pull work that conflicts');
    });
    await expect
      .poll(async () => (await readPull(request, testUser, testProject.key, pr.repoId, pr.number))?.head_commit, { timeout: 60_000, message: 'the new commit never became the head' })
      .toBe(commit);

    // The page polls while GitHub lacks the head or has not said whether it merges, so the notice comes by itself.
    await page.goto(pr.path);
    const notice = page.getByTestId('pull-request-github-notice-conflicts');
    await expect(notice).toHaveText('GitHub reports conflicts with main. A session must merge main into this branch.', { timeout: 180_000 });
    const after = await readPull(request, testUser, testProject.key, pr.repoId, pr.number);
    expect(after?.github).toMatchObject({ head: commit, mergeable: false, mergeable_state: 'dirty' });
    // The copy may be stale, and GitHub's answer to a press is the truth: Merge stays on.
    await expect(page.getByTestId('pull-request-merge')).toBeEnabled();
  });

  test('a merge made on GitHub shows in Weaver and moves the item', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(420_000);
    await withMergedStatusWorkflow(request, testUser, testProject, async () => {
      const { item, name } = await setUp(request, testUser, testProject);
      const pr = await openThroughApi(request, testUser, testProject, item, 'Merged on GitHub');
      await waitForGitHub(request, testUser, testProject.key, pr.repoId, pr.number);
      // The item waits in Review, whose move to Done would end the session if its actions ran.
      await api.updateWorkItem(request, testUser.token, testProject.key, item.item_number, { status: 'review' });

      await setStubPull(request, name, 101, { merge: true });
      const onGitHub = (await stubPulls(request, name)).pulls[0];
      expect(onGitHub).toMatchObject({ state: 'closed', merged: true });
      const mergeCommit = onGitHub.merge_commit_sha!;

      await page.goto(pr.path);
      await reloadUntil(page, () => page.getByText('Merged', { exact: true }));
      await expect(page.getByTestId('pull-request-event').filter({ hasText: `merged on GitHub as ${mergeCommit.slice(0, 7)}` })).toHaveCount(1);
      await expect(page.getByTestId('pull-request-merge')).toHaveCount(0);
      expect(await readPull(request, testUser, testProject.key, pr.repoId, pr.number)).toMatchObject({ state: 'merged', landed_commit: mergeCommit });
      // Weaver pressed nothing on GitHub.
      expect((await stubPulls(request, name)).calls.filter(isStubMerge)).toEqual([]);

      // The item moved to the merged status, and no transition action ran: the session stays live for a whole sync
      // interval after the move. A Weaver merge that runs the Review -> Done action asks for the close within its own
      // request (pull-requests.spec.ts, `merge moves the item to the workflow's merged status and ends its session`).
      await expect.poll(async () => (await api.getWorkItem(request, testUser.token, testProject.key, item.item_number)).status, { timeout: 30_000 }).toBe('done');
      await expectSessionLiveFor(request, testUser, testProject.key, item.item_number, SYNC_INTERVAL_MS);
    });
  });

  test('a close made on GitHub shows in Weaver', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(360_000);
    const { item, name } = await setUp(request, testUser, testProject);
    const pr = await openThroughApi(request, testUser, testProject, item, 'Closed on GitHub');
    await waitForGitHub(request, testUser, testProject.key, pr.repoId, pr.number);

    await setStubPull(request, name, 101, { state: 'closed' });
    await page.goto(pr.path);
    await reloadUntil(page, () => page.getByRole('button', { name: 'Reopen', exact: true }));
    await expect(page.getByText('Closed', { exact: true }).first()).toBeVisible();
    await expect(page.getByTestId('pull-request-event').filter({ hasText: 'This pull request was closed on GitHub' })).toHaveCount(1);
    await expect(page.getByTestId('pull-request-merge')).toHaveCount(0);
    expect((await readPull(request, testUser, testProject.key, pr.repoId, pr.number))?.state).toBe('closed');
  });

  test('closing in Weaver closes it on GitHub', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(300_000);
    const { item, name } = await setUp(request, testUser, testProject);
    const pr = await openThroughApi(request, testUser, testProject, item, 'Closed in Weaver');
    await waitForGitHub(request, testUser, testProject.key, pr.repoId, pr.number);

    await page.goto(pr.path);
    await page.getByRole('button', { name: 'Close', exact: true }).click();
    await expect(page.getByRole('button', { name: 'Reopen', exact: true })).toBeVisible();
    await expect(page.getByText('Closed', { exact: true }).first()).toBeVisible();
    // The close was GitHub's first: Weaver records it only once GitHub has closed it.
    const { pulls, calls } = await stubPulls(request, name);
    expect(pulls[0]).toMatchObject({ state: 'closed', merged: false });
    expect(calls.filter((c) => c.method === 'PATCH').map((c) => c.body)).toEqual([expect.objectContaining({ state: 'closed' })]);
  });

  test('an API key cannot merge', async ({ request, testUser, testProject }) => {
    test.setTimeout(300_000);
    const { item, name } = await setUp(request, testUser, testProject);
    const pr = await openThroughApi(request, testUser, testProject, item, 'Not by a key');
    await waitForGitHub(request, testUser, testProject.key, pr.repoId, pr.number);
    const head = (await readPull(request, testUser, testProject.key, pr.repoId, pr.number))!.head_commit;

    // The owner's own key, with a well-formed body naming the right head.
    const key = await api.createUserAPIKey(request, testUser.token, 'merge e2e');
    const res = await request.post(`${pullsUrl(testProject.key)}/${pr.repoId}/${pr.number}/merge`, {
      headers: { Authorization: `Bearer ${key}` },
      data: { head },
    });
    expect(res.status()).toBe(403);
    expect((await res.json()).error.error_key).toBe('pull_request_merge_requires_sign_in');
    expect((await stubPulls(request, name)).calls.filter(isStubMerge)).toEqual([]);
    expect((await readPull(request, testUser, testProject.key, pr.repoId, pr.number))?.state).toBe('open');
  });

  test("GitHub's words cannot run script", async ({ page, request, testUser, testProject }) => {
    test.setTimeout(300_000);
    const { item, name } = await setUp(request, testUser, testProject);
    const pr = await openThroughApi(request, testUser, testProject, item, 'Hostile refusal');
    await waitForGitHub(request, testUser, testProject.key, pr.repoId, pr.number);
    const words = '<img src=x onerror="window.__ghpwned=1"><b>bold</b>';
    await setStubPull(request, name, 101, { refuse_merge: words });

    await page.goto(pr.path);
    await expect(page.getByTestId('pull-request-merge')).toBeEnabled();
    await page.getByTestId('pull-request-merge').click();
    const answered = page.waitForResponse((r) => r.request().method() === 'POST' && r.url().endsWith(`/pull-requests/${pr.repoId}/${pr.number}/merge`));
    await page.getByRole('dialog').getByRole('button', { name: 'Merge', exact: true }).click();
    expect((await answered).status()).toBe(409);

    // The refusal is drawn as text: the tags show as written, and none became an element.
    const alert = page.getByRole('alert').filter({ hasText: 'GitHub cannot merge' });
    await expect(alert).toHaveText(`GitHub cannot merge this pull request: ${words}`);
    await expect(alert).toContainText('<b>bold</b>');
    await expect(alert.locator('img, b')).toHaveCount(0);
    expect(await page.evaluate(() => (window as unknown as { __ghpwned?: number }).__ghpwned)).toBeUndefined();
  });
});
