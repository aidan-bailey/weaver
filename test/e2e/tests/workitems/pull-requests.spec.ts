import type { APIRequestContext, Page } from '@playwright/test';
import { randomUUID } from 'crypto';
import { test, expect, getAdminToken, type TestProject, type TestUser } from '../../lib/fixtures';
import * as api from '../../lib/api';
import {
  BASE_URL,
  PULL_BRANCH,
  createLoggedInUser,
  killStubSession,
  loomSessionId,
  setStubWhereabouts,
  STUB_HEAD,
  setUpPullRequestItem,
  setUpSendPullRequestItem,
  startAgentAndWait,
} from '../../lib/loom';
import { openThroughApi, pullsUrl, readPull, waitForGitHub, withMergedStatusWorkflow } from '../../lib/pullRequests';
import { setStubPull, stubPulls } from '../../lib/githubStub';
import { withCleanup } from '../../lib/cleanup';

// A pull request over a session's branch, read from the git mirror. The repository mirrors pulls.git
// (test/e2e/fixtures/git/make-fixture.sh), whose branch e2e/pull-work is one commit ("pull work", adding
// src/pull.go) ahead of main; the loom stub gives the session that branch (setUpPullRequestItem). The pull
// request records the branch's tip when it is opened, so each test waits for the mirror to have the branch
// (head_commit set) before it looks at Commits or Files.
//
// Merge merges on GitHub, so the merge tests run on a `send-pulls-*` repository (setUpSendPullRequestItem), which has
// a token and whose GitHub is the stub (test/e2e/stubs/github/server.mjs): the worker's pull sync creates the GitHub
// pull request, and waitForGitHub waits for it before Merge is pressed. The other tests stay on a `pulls-*` repository,
// which has no credential, so Weaver alone holds its pull requests.

test.use({ viewport: { width: 1440, height: 900 } });

type Item = Awaited<ReturnType<typeof setUpPullRequestItem>>['item'];
type OpenedPull = { repoId: string; number: number; path: string };

const tabOf = (page: Page, name: string) => page.getByRole('button', { name, exact: false });

/**
 * The item with a started agent, its repository (`pulls-<suffix>`, or `send-pulls-<suffix>` with a token when `github`
 * is set), the repository's name and the pull request's reference `<name>!1`.
 */
async function setUpStartedItem(request: APIRequestContext, testUser: TestUser, testProject: TestProject, { github = false }: { github?: boolean } = {}) {
  const set = github ? await setUpSendPullRequestItem(request, testUser, testProject) : await setUpPullRequestItem(request, testUser, testProject);
  await startAgentAndWait(request, testUser, testProject.key, set.item.item_number);
  const name = `${github ? 'send-pulls' : 'pulls'}-${set.suffix}`;
  return { ...set, name, ref: `${name}!1` };
}

/** openThroughApi, then waits until the worker has made the GitHub pull request at the stored head, so Merge is on. */
async function openOnGitHub(request: APIRequestContext, testUser: TestUser, testProject: TestProject, item: Item, title: string): Promise<OpenedPull> {
  const pr = await openThroughApi(request, testUser, testProject, item, title);
  await waitForGitHub(request, testUser, testProject.key, pr.repoId, pr.number);
  return pr;
}

/** The head commit the pull request records, which a merge names. */
async function pullHead(request: APIRequestContext, testUser: TestUser, projectKey: string, repoId: string, number: number): Promise<string> {
  const pr = await readPull(request, testUser, projectKey, repoId, number);
  if (!pr?.head_commit) throw new Error(`Pull request ${repoId}/${number} has no head`);
  return pr.head_commit;
}

/** True for a `PUT .../pulls/<n>/merge` the stub received. */
const isStubMerge = (c: { method: string; path: string }) => c.method === 'PUT' && c.path.endsWith('/merge');

/**
 * Presses Merge on the pull request's page once it is on, and confirms. The dialog's tick for closing the session is
 * left as it starts (on), or with `closeSession: false` checked to be on and turned off.
 */
async function mergeThroughPage(page: Page, pr: OpenedPull, { closeSession = true }: { closeSession?: boolean } = {}) {
  await page.goto(pr.path);
  const merge = page.getByTestId('pull-request-merge');
  await expect(merge).toBeEnabled();
  await merge.click();
  const dialog = page.getByRole('dialog');
  if (!closeSession) {
    const tick = dialog.getByTestId('merge-close-session');
    await expect(tick).toBeChecked();
    await tick.uncheck();
  }
  await dialog.getByRole('button', { name: 'Merge', exact: true }).click();
  await expect(page.getByText('Merged', { exact: true })).toBeVisible();
}

/** True for the merge request of a pull request, and for the close request of an item's agent session. */
const isMergeOf = (repoId: string, number: number) => (r: { method(): string; url(): string }) =>
  r.method() === 'POST' && r.url().endsWith(`/pull-requests/${repoId}/${number}/merge`);
const isCloseOf = (key: string, n: number) => (r: { method(): string; url(): string }) =>
  r.method() === 'POST' && r.url().includes(`/projects/${key}/items/${n}/agent-session/close`);

/** The item's session as its page reads it: null when it has none. */
async function sessionOf(request: APIRequestContext, testUser: TestUser, key: string, n: number) {
  const res = await request.get(`${BASE_URL}/api/v1/default/projects/${key}/items/${n}/agent-session`, {
    headers: { Authorization: `Bearer ${testUser.token}` },
  });
  if (!res.ok()) throw new Error(`Get agent session failed (${res.status()}): ${await res.text()}`);
  return (await res.json()).data.session as { close_requested_at: string | null; ended_at: string | null; head: string | null } | null;
}

/** What the stub answers a merge with while `refuse_merge` is set: GitHub's words for a required check. */
const REFUSAL = 'Required status check "ci" is expected.';

test.describe('Pull requests', () => {
  test('open one from the item, over the session branch', async ({ page, request, testUser, testProject }) => {
    // Agent set-up, the mirror's first sync and the worker's heads task outrun Playwright's 30 s default.
    test.setTimeout(120_000);
    const { item, repo, ref } = await setUpStartedItem(request, testUser, testProject);

    await page.goto(`/d/projects/${testProject.key}/items/${item.item_number}`);
    await page.getByRole('button', { name: 'Pull requests', exact: true }).click();
    await expect(page.getByText('No pull requests are linked to this item.')).toBeVisible();
    await page.getByRole('button', { name: 'Open pull request', exact: true }).click();

    const dialog = page.getByRole('dialog');
    await expect(dialog.getByRole('heading', { name: 'Open pull request', exact: true })).toBeVisible();
    // The session is preselected, and the title starts as the item's.
    await expect(dialog.getByRole('combobox', { name: 'Session', exact: true }).locator('option:checked')).toContainText(PULL_BRANCH);
    const title = dialog.getByRole('textbox', { name: 'Title', exact: true });
    await expect(title).toHaveValue('Fix login redirect');

    // While the open is in flight the dialog stays: Cancel is off and Escape does nothing, so a dismissed dialog
    // never navigates afterwards. The open request is held until the checks are done.
    let release!: () => void;
    const held = new Promise<void>((resolve) => (release = resolve));
    await page.route(`**/api/v1/default/projects/${testProject.key}/pull-requests`, async (route) => {
      if (route.request().method() === 'POST') await held;
      await route.continue();
    });
    await dialog.getByRole('button', { name: 'Open pull request', exact: true }).click();
    await expect(dialog.getByRole('button', { name: 'Cancel', exact: true })).toBeDisabled();
    await page.keyboard.press('Escape');
    await expect(dialog.getByRole('heading', { name: 'Open pull request', exact: true })).toBeVisible();
    release();

    await expect(page).toHaveURL(new RegExp(`/pull-requests/${repo.id}/1$`));
    const header = page.getByRole('heading', { level: 1 });
    await expect(header).toContainText(ref);
    await expect(header).toContainText('Fix login redirect');
    await expect(page.getByText('Open', { exact: true }).first()).toBeVisible();
    await expect(page.getByRole('button', { name: 'Close', exact: true })).toBeVisible();
    await expect(page.getByText(`wants to land ${PULL_BRANCH} into main`)).toBeVisible();
  });

  test('commits and files come from the mirror', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(120_000);
    const { item } = await setUpStartedItem(request, testUser, testProject);
    const { path } = await openThroughApi(request, testUser, testProject, item, 'Add the pull helper');

    await page.goto(`${path}?tab=commits`);
    await expect(page.getByText('pull work', { exact: true })).toBeVisible({ timeout: 15_000 });
    // The mirror had the branch, so no notice says otherwise.
    await expect(page.getByText(/has not reached the mirror yet/)).toHaveCount(0);

    await tabOf(page, 'Files changed').click();
    await expect(page).toHaveURL(/tab=files/);
    // The one file opens by itself: its path, then its added line.
    const file = page.getByRole('button', { name: /pull\.go/ });
    await expect(file).toBeVisible();
    await expect(file).toHaveAttribute('aria-expanded', 'true');
    await expect(page.getByText('func pull() {}')).toBeVisible();
    await file.click();
    await expect(page.getByText('func pull() {}')).toHaveCount(0);
    await file.click();
    await expect(page.getByText('func pull() {}')).toBeVisible();
  });

  test('comment, delete it, close, reopen and edit', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(120_000);
    const { item } = await setUpStartedItem(request, testUser, testProject);
    const { path } = await openThroughApi(request, testUser, testProject, item, 'Add the pull helper');
    const isCompare = (url: string) => /\/pull-requests\/[^/]+\/\d+\/compare$/.test(new URL(url).pathname);
    const compared = page.waitForResponse((res) => isCompare(res.url()));
    await page.goto(path);
    await compared;
    await expect(page.getByRole('heading', { level: 1 })).toContainText('Add the pull helper');

    // A comment appears in the conversation, and the box empties. It reads the mirror's compare again never.
    const compares: string[] = [];
    page.on('request', (req) => {
      if (isCompare(req.url())) compares.push(req.url());
    });
    const box = page.getByLabel('Add a comment', { exact: true });
    await box.fill('Looks fine to me.');
    await page.getByRole('button', { name: 'Comment', exact: true }).click();
    const comment = page.getByTestId('pull-request-comment').filter({ hasText: 'Looks fine to me.' });
    await expect(comment).toBeVisible();
    await expect(box).toHaveValue('');
    await page.waitForTimeout(2000);
    expect(compares, 'posting a comment re-read the compare').toEqual([]);

    // Deleting asks first: Cancel keeps it, Delete in the dialog removes it.
    await comment.getByRole('button', { name: 'Delete', exact: true }).click();
    const confirm = page.getByRole('dialog');
    await expect(confirm.getByRole('heading', { name: 'Delete comment', exact: true })).toBeVisible();
    await confirm.getByRole('button', { name: 'Cancel', exact: true }).click();
    await expect(confirm).toHaveCount(0);
    await expect(comment).toBeVisible();
    await comment.getByRole('button', { name: 'Delete', exact: true }).click();
    await page.getByRole('dialog').getByRole('button', { name: 'Delete', exact: true }).click();
    await expect(page.getByRole('dialog')).toHaveCount(0);
    await expect(comment).toHaveCount(0);
    // The deletion is the server's, not only the page's.
    const recompared = page.waitForResponse((res) => isCompare(res.url()));
    await page.reload();
    await recompared;
    await expect(page.getByRole('heading', { level: 1 })).toContainText('Add the pull helper');
    await expect(page.getByTestId('pull-request-event').first()).toBeVisible();
    await expect(page.getByTestId('pull-request-comment')).toHaveCount(0);

    // Close shows Closed and a timeline line, and reads the compare once, since a closed pull request compares
    // differently; Reopen undoes both and reads it once more.
    const events = page.getByTestId('pull-request-event');
    compares.length = 0;
    let comparedAgain = page.waitForResponse((res) => isCompare(res.url()));
    await page.getByRole('button', { name: 'Close', exact: true }).click();
    await expect(page.getByText('Closed', { exact: true }).first()).toBeVisible();
    await expect(events.filter({ hasText: 'closed this pull request' })).toHaveCount(1);
    await expect(page.getByRole('button', { name: 'Reopen', exact: true })).toBeVisible();
    await comparedAgain;
    await page.waitForTimeout(2000);
    expect(compares, 'a close reads the compare once').toHaveLength(1);
    compares.length = 0;
    comparedAgain = page.waitForResponse((res) => isCompare(res.url()));
    await page.getByRole('button', { name: 'Reopen', exact: true }).click();
    await expect(page.getByText('Open', { exact: true }).first()).toBeVisible();
    await expect(events.filter({ hasText: 'reopened this pull request' })).toHaveCount(1);
    await expect(page.getByRole('button', { name: 'Close', exact: true })).toBeVisible();
    await comparedAgain;
    await page.waitForTimeout(2000);
    expect(compares, 'a reopen reads the compare once').toHaveLength(1);

    // Edit changes the title, and the timeline's refetch shows it; the compare reads no title, so it is not read.
    compares.length = 0;
    await page.getByRole('button', { name: 'Edit', exact: true }).click();
    const dialog = page.getByRole('dialog');
    await expect(dialog.getByRole('heading', { name: 'Edit pull request', exact: true })).toBeVisible();
    await dialog.getByRole('textbox', { name: 'Title', exact: true }).fill('Add the pull helper, edited');
    await dialog.getByRole('button', { name: 'Save', exact: true }).click();
    await expect(page.getByTestId('pull-request-title')).toHaveText('Add the pull helper, edited');
    await expect(events.filter({ hasText: 'edited the title or description' })).toHaveCount(1);
    await page.waitForTimeout(2000);
    expect(compares, 'a title edit re-read the compare').toEqual([]);
  });

  test('editing a second comment asks before dropping an unsaved edit', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(120_000);
    const { item } = await setUpStartedItem(request, testUser, testProject);
    const { path, repoId, number } = await openThroughApi(request, testUser, testProject, item, 'Two comments');
    for (const body of ['First comment.', 'Second comment.']) {
      const res = await request.post(`${pullsUrl(testProject.key)}/${repoId}/${number}/comments`, {
        headers: { Authorization: `Bearer ${testUser.token}` },
        data: { body },
      });
      if (res.status() !== 201) throw new Error(`Create comment failed (${res.status()}): ${await res.text()}`);
    }
    await page.goto(path);
    const comments = page.getByTestId('pull-request-comment');
    await expect(comments).toHaveCount(2);
    const editBox = page.getByLabel('Edit comment', { exact: true });

    await comments.nth(0).getByRole('button', { name: 'Edit', exact: true }).click();
    await editBox.fill('First comment, edited.');
    // Edit on the other comment asks first; Keep editing keeps the unsaved text.
    await comments.nth(1).getByRole('button', { name: 'Edit', exact: true }).click();
    const prompt = page.getByRole('dialog');
    await expect(prompt.getByRole('heading', { name: 'Discard unsaved changes?', exact: true })).toBeVisible();
    await prompt.getByRole('button', { name: 'Keep editing', exact: true }).click();
    await expect(prompt).toHaveCount(0);
    await expect(editBox).toHaveValue('First comment, edited.');

    // Discard changes switches to the other comment, and the first keeps its saved text.
    await comments.nth(1).getByRole('button', { name: 'Edit', exact: true }).click();
    await page.getByRole('dialog').getByRole('button', { name: 'Discard changes', exact: true }).click();
    await expect(editBox).toHaveValue('Second comment.');
    await expect(comments.nth(0)).toContainText('First comment.');

    // With nothing unsaved, switching asks nothing.
    await comments.nth(0).getByRole('button', { name: 'Edit', exact: true }).click();
    await expect(editBox).toHaveValue('First comment.');
    await expect(page.getByRole('dialog')).toHaveCount(0);
  });

  test('the lists and the item activity show it', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(120_000);
    const { item, repo, ref } = await setUpStartedItem(request, testUser, testProject);
    const { path } = await openThroughApi(request, testUser, testProject, item, 'Listed pull request');
    const row = (p: Page) => p.getByRole('link', { name: 'Listed pull request', exact: true });

    await page.goto(`/d/projects/${testProject.key}/pull-requests`);
    await expect(row(page)).toBeVisible();
    await expect(page.getByText(ref, { exact: true })).toBeVisible();

    // A stale ?repository= on a project with one repository lists nothing, but the filter shows so it can be cleared.
    await page.goto(`/d/projects/${testProject.key}/pull-requests?repository=${randomUUID()}`);
    await expect(page.getByText('No pull requests match these filters.', { exact: true })).toBeVisible();
    const repoFilter = page.getByRole('combobox', { name: 'Repository', exact: true });
    await expect(repoFilter.locator('option:checked')).toHaveText('A repository not in this project');
    await repoFilter.selectOption({ label: 'All repositories' });
    await expect(page).toHaveURL(new RegExp(`/projects/${testProject.key}/pull-requests$`));
    await expect(row(page)).toBeVisible();

    // The repository's page has the tab, and its list holds the same pull request.
    await page.goto(`/d/projects/${testProject.key}/repositories/${repo.id}`);
    await page.getByRole('navigation', { name: 'Repository sections' }).getByRole('link', { name: 'Pull requests', exact: true }).click();
    await expect(page).toHaveURL(new RegExp(`/repositories/${repo.id}/pull-requests$`));
    await expect(row(page)).toBeVisible();

    // The item's tab lists it, and its Activity says the pull request was linked.
    await page.goto(`/d/projects/${testProject.key}/items/${item.item_number}?tab=pull-requests`);
    await expect(row(page)).toBeVisible();
    await row(page).click();
    await expect(page).toHaveURL(new RegExp(`${path}$`));
    await page.goto(`/d/projects/${testProject.key}/items/${item.item_number}?tab=activity`);
    await expect(page.getByText('linked pull request').first()).toBeVisible();
  });

  test('a list opened on one repository keeps it selected while the repositories load', async ({ page, request, testUser, testProject }) => {
    const adminToken = getAdminToken();
    const name = `pulls-${randomUUID().slice(0, 8)}`;
    const repo = await api.createNamespaceRepository(request, adminToken, 'default', { url: `weaver-e2e/${name}`, name });
    // The project's repositories are held until the checks below are done.
    const isRepos = (url: URL) => url.pathname.endsWith(`/projects/${testProject.key}/repositories`);
    let release = () => {};
    const held = new Promise<void>((resolve) => (release = resolve));
    await withCleanup(
      'repository filter',
      async () => {
        await api.assignProjectRepository(request, testUser.token, testProject.key, repo.id);
        await page.route(isRepos, async (route) => {
          await held;
          await route.continue();
        });
        const asked = page.waitForRequest((req) => isRepos(new URL(req.url())));
        await page.goto(`/d/projects/${testProject.key}/pull-requests?repository=${repo.id}`);
        await asked;

        // The repository the address names stays the select's value, not "All repositories", while its name is not known.
        const repoFilter = page.getByRole('combobox', { name: 'Repository', exact: true });
        await expect(repoFilter).toHaveValue(repo.id);
        await expect(repoFilter.locator('option', { hasText: name })).toHaveCount(0);

        release();
        await expect(repoFilter.locator('option:checked')).toHaveText(name);
        await expect(repoFilter).toHaveValue(repo.id);
      },
      async () => {
        release();
        await page.unrouteAll({ behavior: 'wait' });
        await api.deleteNamespaceRepository(request, adminToken, 'default', repo.id);
      },
    );
  });

  test('commits and files outlast the session, and Merge stays on', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(240_000);
    const { item } = await setUpStartedItem(request, testUser, testProject, { github: true });
    const { path } = await openOnGitHub(request, testUser, testProject, item, 'Outlives the session');

    // Loom reports the session gone, and the item's session view (the read that sees loom's 404) ends the row.
    await killStubSession(request, await loomSessionId(request, testUser, testProject.key, item.item_number));
    await expect.poll(async () => (await sessionOf(request, testUser, testProject.key, item.item_number))?.ended_at ?? null, { timeout: 30_000 }).not.toBeNull();

    // GitHub merges the head whether or not the session lives, so Merge is on with no tooltip.
    await page.goto(`${path}?tab=commits`);
    await expect(page.getByTestId('pull-request-merge')).toBeEnabled();
    await expect(page.getByTestId('pull-request-merge')).not.toHaveAttribute('aria-describedby');
    await expect(page.getByText('pull work', { exact: true })).toBeVisible({ timeout: 15_000 });
    await page.goto(`${path}?tab=files`);
    await expect(page.getByRole('button', { name: /pull\.go/ })).toBeVisible();
    await expect(page.getByText('func pull() {}')).toBeVisible();
  });

  test("merge: GitHub's refusal in its words, then the page's head merges", async ({ page, request, testUser, testProject }) => {
    test.setTimeout(240_000);
    const { item, ref, repo, name } = await setUpStartedItem(request, testUser, testProject, { github: true });
    const { repoId, number, path } = await openOnGitHub(request, testUser, testProject, item, 'Merge me');
    const head = await pullHead(request, testUser, testProject.key, repoId, number);
    await setStubPull(request, name, 101, { refuse_merge: REFUSAL });
    await page.goto(path);
    const merge = page.getByTestId('pull-request-merge');
    const dialog = page.getByRole('dialog');

    await expect(merge).toBeEnabled();
    await merge.click();
    await expect(dialog.getByRole('heading', { name: `Merge ${ref}?`, exact: true })).toBeVisible();
    await expect(dialog).toContainText(`Merges ${head.slice(0, 7)}, the commit this page shows, into main on GitHub as a merge commit.`);
    await dialog.getByRole('button', { name: 'Merge', exact: true }).click();
    await expect(page.getByRole('alert').filter({ hasText: 'GitHub cannot merge' })).toHaveText(`GitHub cannot merge this pull request: ${REFUSAL}`);
    await expect(dialog).toHaveCount(0);
    await expect(page.getByText('Open', { exact: true }).first()).toBeVisible();
    // GitHub was asked once, at the head the page showed.
    const refused = (await stubPulls(request, name)).calls.filter(isStubMerge);
    expect(refused).toHaveLength(1);
    expect(refused[0].body).toMatchObject({ sha: head, merge_method: 'merge' });

    // The dialog can be dismissed while the merge runs; the merge carries on and the page shows its outcome.
    await setStubPull(request, name, 101, { refuse_merge: null });
    let release!: () => void;
    const held = new Promise<void>((resolve) => (release = resolve));
    await page.route(`**/pull-requests/${repoId}/${number}/merge`, async (route) => {
      await held;
      await route.continue();
    });
    await merge.click();
    await dialog.getByRole('button', { name: 'Merge', exact: true }).click();
    await expect(dialog.getByRole('button', { name: 'Merge', exact: true })).toBeDisabled();
    await expect(dialog).toContainText('This can take up to a minute.');
    await page.keyboard.press('Escape');
    await expect(dialog).toHaveCount(0);
    release();

    await expect(page.getByText('Merged', { exact: true })).toBeVisible();
    await expect(merge).toHaveCount(0);
    const merged = await readPull(request, testUser, testProject.key, repoId, number);
    expect(merged?.state).toBe('merged');
    const landed = merged!.landed_commit!;
    expect(landed).toMatch(/^[0-9a-f]{40}$/);
    expect(landed).not.toBe(head);
    await expect(page.getByText(`merged ${landed.slice(0, 7)} into main`, { exact: true })).toBeVisible();

    // GitHub merged it with a merge commit, the one Weaver recorded, and moved its main there.
    const onGitHub = await stubPulls(request, name);
    expect(onGitHub.pulls).toHaveLength(1);
    expect(onGitHub.pulls[0]).toMatchObject({ state: 'closed', merged: true, merge_commit_sha: landed });
    expect(onGitHub.calls.filter(isStubMerge)).toHaveLength(2);
    expect((await api.getGitHubStubRefs(request, name))['refs/heads/main']).toBe(landed);
    // Weaver's main follows GitHub's once the mirror has synced.
    await expect
      .poll(
        async () => {
          const res = await request.get(`${BASE_URL}/api/v1/repositories/${repo.id}/branches`, { headers: { Authorization: `Bearer ${getAdminToken()}` } });
          return res.ok() ? (await res.json()).data.branches.find((b: { name: string }) => b.name === 'main')?.commit : null;
        },
        { timeout: 60_000, message: "Weaver's main never reached GitHub's merge commit" },
      )
      .toBe(landed);
  });

  test('cancel in the Merge dialog sends no merge and leaves the pull request open', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(240_000);
    const { item, ref, name } = await setUpStartedItem(request, testUser, testProject, { github: true });
    const { repoId, number, path } = await openOnGitHub(request, testUser, testProject, item, 'Not this time');
    const merges: string[] = [];
    page.on('request', (req) => {
      if (req.method() === 'POST' && new URL(req.url()).pathname.endsWith(`/pull-requests/${repoId}/${number}/merge`)) merges.push(req.url());
    });
    await page.goto(path);
    const merge = page.getByTestId('pull-request-merge');
    const dialog = page.getByRole('dialog');

    await expect(merge).toBeEnabled();
    await merge.click();
    await expect(dialog.getByRole('heading', { name: `Merge ${ref}?`, exact: true })).toBeVisible();
    await dialog.getByRole('button', { name: 'Cancel', exact: true }).click();
    await expect(dialog).toHaveCount(0);
    await expect(merge).toBeEnabled();
    // A merge the page sent anyway would start just after the dialog closes.
    await page.waitForTimeout(2000);

    expect(merges).toEqual([]);
    expect((await stubPulls(request, name)).calls.filter(isStubMerge)).toEqual([]);
    expect((await readPull(request, testUser, testProject.key, repoId, number))?.state).toBe('open');
    await expect(page.getByText('Merged', { exact: true })).toHaveCount(0);
  });

  test('merge moves the item to the workflow\'s merged status and ends its session', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(240_000);
    await withMergedStatusWorkflow(request, testUser, testProject, async () => {
      const { item } = await setUpStartedItem(request, testUser, testProject, { github: true });
      const pr = await openOnGitHub(request, testUser, testProject, item, 'Merge moves the item');
      // The item is assigned to testUser, who presses Merge: the move runs the Review -> Done action as a person.
      await api.updateWorkItem(request, testUser.token, testProject.key, item.item_number, { status: 'review' });
      expect((await api.getWorkItem(request, testUser.token, testProject.key, item.item_number)).status).toBe('review');

      // The dialog's tick for closing the session is on, so the page also asks for a close: the move's own end_session
      // action got there first, so loom's answer is that the session is closing (or gone), and the page says nothing
      // of it as an error.
      const closeAsked = page.waitForResponse((r) => isCloseOf(testProject.key, item.item_number)(r.request()));
      await mergeThroughPage(page, pr);
      await closeAsked;
      await expect(page.getByText("Couldn't close the agent session", { exact: false })).toHaveCount(0);
      // Nothing is left to say about a move that worked.
      await expect(page.getByTestId('pull-request-item-move-notices')).toHaveCount(0);

      expect((await api.getWorkItem(request, testUser.token, testProject.key, item.item_number)).status).toBe('done');
      // The end_session action closed the item's session: closing now, ended once the worker has finished the close.
      await expect
        .poll(
          async () => {
            const session = await sessionOf(request, testUser, testProject.key, item.item_number);
            return session !== null && (session.close_requested_at !== null || session.ended_at !== null);
          },
          { timeout: 30_000, message: "the merge's move did not end the session" },
        )
        .toBe(true);
    });
  });

  test('merge by someone other than the assignee moves the item and runs none of its actions', async ({ page, browser, request, testUser, testProject }) => {
    test.setTimeout(240_000);
    await withMergedStatusWorkflow(request, testUser, testProject, async () => {
      const { item, displayId } = await setUpStartedItem(request, testUser, testProject, { github: true });
      const pr = await openOnGitHub(request, testUser, testProject, item, 'Merged by a teammate');
      await api.updateWorkItem(request, testUser.token, testProject.key, item.item_number, { status: 'review' });
      expect((await api.getWorkItem(request, testUser.token, testProject.key, item.item_number)).status).toBe('review');

      // The item is assigned to testUser; a member who is not its assignee presses Merge.
      const teammate = await createLoggedInUser(request, getAdminToken(), `e2e-merger-${randomUUID().slice(0, 8)}@test.local`, 'E2E Merger');
      let teammateFlowFailed = false;
      try {
        await api.addMember(request, testUser.token, testProject.key, teammate.id, 'member');
        const context = await browser.newContext({
          viewport: { width: 1440, height: 900 },
          storageState: { cookies: [], origins: [{ origin: BASE_URL, localStorage: [{ name: 'weaver_token', value: teammate.token }] }] },
        });
        try {
          const teammatePage = await context.newPage();
          // A member may close the session, so the teammate's dialog offers the tick, on. It goes off here: the page's
          // own close after the merge would end the session too, and the live session below would no longer show that
          // the refused End session action did not run.
          const closes: string[] = [];
          teammatePage.on('request', (r) => isCloseOf(testProject.key, item.item_number)(r) && closes.push(r.url()));
          await mergeThroughPage(teammatePage, pr, { closeSession: false });
          // The move is made, and its Review -> Done action is refused for want of the assignee.
          await expect(teammatePage.getByTestId('pull-request-item-move-notices')).toContainText(
            `${displayId}: Moved from Review to Done, but action 1 of 1 (End session) failed: Assign the item to yourself to run its transition actions.`,
          );
          // The page asks for its close as soon as the merge answers, before this notice shows; 2 s more lets a close
          // already started reach the record.
          await teammatePage.waitForTimeout(2000);
          expect(closes).toEqual([]);
        } finally {
          await context.close();
        }
      } catch (err) {
        teammateFlowFailed = true;
        throw err;
      } finally {
        try {
          await api.deactivateUser(request, getAdminToken(), teammate.id);
        } catch (cleanupErr) {
          if (!teammateFlowFailed) throw cleanupErr;
          console.error(`deactivating the merging teammate failed after the test had failed: ${cleanupErr}`);
        }
      }

      expect((await api.getWorkItem(request, testUser.token, testProject.key, item.item_number)).status).toBe('done');
      // The end_session action would have asked for the close within the merge's request; the session is still live.
      const session = await sessionOf(request, testUser, testProject.key, item.item_number);
      expect(session).not.toBeNull();
      expect({ close_requested_at: session!.close_requested_at, ended_at: session!.ended_at }).toEqual({ close_requested_at: null, ended_at: null });
    });
  });

  test('merge succeeds and says so when the workflow has no move to the merged status', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(240_000);
    await withMergedStatusWorkflow(request, testUser, testProject, async () => {
      const { item, displayId } = await setUpStartedItem(request, testUser, testProject, { github: true });
      const pr = await openOnGitHub(request, testUser, testProject, item, 'Merge cannot move the item');
      // The item sits in Open, which has no move to Done.
      expect((await api.getWorkItem(request, testUser.token, testProject.key, item.item_number)).status).toBe('open');

      await mergeThroughPage(page, pr);
      await expect(page.getByTestId('pull-request-item-move-notices')).toContainText(
        `${displayId} was not moved to Done: its workflow has no move there from its current status.`,
      );
      expect((await api.getWorkItem(request, testUser.token, testProject.key, item.item_number)).status).toBe('open');
    });
  });

  test('merge closes the agent session when asked', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(240_000);
    const { item } = await setUpStartedItem(request, testUser, testProject, { github: true });
    const pr = await openOnGitHub(request, testUser, testProject, item, 'Merge and close');
    await page.goto(pr.path);
    await expect(page.getByTestId('pull-request-merge')).toBeEnabled();
    await page.getByTestId('pull-request-merge').click();
    const dialog = page.getByRole('dialog');
    await expect(dialog.getByTestId('merge-close-session')).toBeChecked();
    await expect(dialog.getByText('Close the agent session after merging', { exact: true })).toBeVisible();
    await expect(dialog.getByText(/The session has newer commits/)).toHaveCount(0);

    // The close is asked only after the merge has answered.
    const seen: string[] = [];
    page.on('response', (r) => isMergeOf(pr.repoId, pr.number)(r.request()) && seen.push('merge answered'));
    page.on('request', (r) => isCloseOf(testProject.key, item.item_number)(r) && seen.push('close sent'));
    const closeSent = page.waitForRequest(isCloseOf(testProject.key, item.item_number));
    await dialog.getByRole('button', { name: 'Merge', exact: true }).click();
    await closeSent;
    expect(seen).toEqual(['merge answered', 'close sent']);

    await expect(page.getByText('The agent session is closing.', { exact: true })).toBeVisible();
    await expect(page.getByText('Merged', { exact: true })).toBeVisible();
    expect((await sessionOf(request, testUser, testProject.key, item.item_number))?.close_requested_at).not.toBeNull();
  });

  test('merge with the tick off leaves the session', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(240_000);
    const { item } = await setUpStartedItem(request, testUser, testProject, { github: true });
    const pr = await openOnGitHub(request, testUser, testProject, item, 'Merge and keep');
    const closes: string[] = [];
    page.on('request', (r) => isCloseOf(testProject.key, item.item_number)(r) && closes.push(r.url()));
    await page.goto(pr.path);
    await expect(page.getByTestId('pull-request-merge')).toBeEnabled();
    await page.getByTestId('pull-request-merge').click();
    const dialog = page.getByRole('dialog');
    await dialog.getByTestId('merge-close-session').uncheck();

    const merged = page.waitForResponse((r) => isMergeOf(pr.repoId, pr.number)(r.request()));
    await dialog.getByRole('button', { name: 'Merge', exact: true }).click();
    expect((await merged).ok()).toBe(true);
    // The pull request refetches after the merge; once it reads Merged the page has finished with the merge.
    await expect(page.getByText('Merged', { exact: true })).toBeVisible();
    await expect(page.getByText('The agent session is closing.')).toHaveCount(0);
    expect(closes).toEqual([]);
    const session = await sessionOf(request, testUser, testProject.key, item.item_number);
    expect(session?.close_requested_at).toBeNull();
    expect(session?.ended_at).toBeNull();
  });

  test('no tick once the session has ended', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(240_000);
    const { item } = await setUpStartedItem(request, testUser, testProject, { github: true });
    const pr = await openOnGitHub(request, testUser, testProject, item, 'Merge after the session ended');
    await page.goto(pr.path);
    await expect(page.getByTestId('pull-request-merge')).toBeEnabled();
    await page.getByTestId('pull-request-merge').click();
    const dialog = page.getByRole('dialog');
    await expect(dialog.getByTestId('merge-close-session')).toBeChecked();

    // The session ends while the dialog is open.
    await killStubSession(request, await loomSessionId(request, testUser, testProject.key, item.item_number));
    await expect.poll(async () => (await sessionOf(request, testUser, testProject.key, item.item_number))?.ended_at ?? null, { timeout: 30_000 }).not.toBeNull();
    // A focus refetches the pull request, which now carries the ended session: the tick goes, and Merge stays on,
    // since GitHub merges without a session.
    const refetched = page.waitForResponse(
      (r) => r.request().method() === 'GET' && r.url().endsWith(`/pull-requests/${pr.repoId}/${pr.number}`),
    );
    await page.evaluate(() => document.dispatchEvent(new Event('visibilitychange', { bubbles: true })));
    await refetched;
    await expect(dialog.getByTestId('merge-close-session')).toHaveCount(0);
    await expect(page.getByTestId('pull-request-merge')).toBeEnabled();

    // Opened afresh for the ended session, the dialog offers no tick either.
    const read = page.waitForResponse((r) => r.request().method() === 'GET' && r.url().endsWith(`/pull-requests/${pr.repoId}/${pr.number}`));
    await page.goto(pr.path);
    await read;
    await expect(page.getByTestId('pull-request-merge')).toBeEnabled();
    await page.getByTestId('pull-request-merge').click();
    await expect(dialog.getByRole('button', { name: 'Merge', exact: true })).toBeVisible();
    await expect(dialog.getByTestId('merge-close-session')).toHaveCount(0);
  });

  test('the tick turns off when the session turns out to be ahead while the dialog is open', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(240_000);
    const { item } = await setUpStartedItem(request, testUser, testProject, { github: true });
    const pr = await openOnGitHub(request, testUser, testProject, item, 'Merge, then ahead');
    const loomId = await loomSessionId(request, testUser, testProject.key, item.item_number);
    await page.goto(pr.path);
    await expect(page.getByTestId('pull-request-merge')).toBeEnabled();
    await page.getByTestId('pull-request-merge').click();
    const dialog = page.getByRole('dialog');
    // Loom reports no head for the session yet, so the tick starts on and nothing is said about newer commits.
    await expect(dialog.getByTestId('merge-close-session')).toBeChecked();
    await expect(dialog.getByText(/The session has newer commits/)).toHaveCount(0);

    // The session moves past the commit the merge lands; a focus refetches the pull request, which now says so.
    await setStubWhereabouts(request, loomId, { head: STUB_HEAD });
    // A read of the item's session stores loom's state on the row, which the pull request then reports.
    await expect.poll(async () => (await sessionOf(request, testUser, testProject.key, item.item_number))?.head ?? null, { timeout: 30_000 }).toBe(STUB_HEAD);
    const refetched = page.waitForResponse(
      (r) => r.request().method() === 'GET' && r.url().endsWith(`/pull-requests/${pr.repoId}/${pr.number}`),
    );
    await page.evaluate(() => document.dispatchEvent(new Event('visibilitychange', { bubbles: true })));
    await refetched;
    await expect(dialog.getByText(/The session has newer commits/)).toBeVisible();
    await expect(dialog.getByTestId('merge-close-session')).not.toBeChecked();
  });

  test('a merge that fails closes nothing', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(240_000);
    const { item, name } = await setUpStartedItem(request, testUser, testProject, { github: true });
    const pr = await openOnGitHub(request, testUser, testProject, item, 'Merge refused');
    await setStubPull(request, name, 101, { refuse_merge: REFUSAL });
    const closes: string[] = [];
    page.on('request', (r) => isCloseOf(testProject.key, item.item_number)(r) && closes.push(r.url()));
    await page.goto(pr.path);
    await expect(page.getByTestId('pull-request-merge')).toBeEnabled();
    await page.getByTestId('pull-request-merge').click();
    const dialog = page.getByRole('dialog');
    await expect(dialog.getByTestId('merge-close-session')).toBeChecked();
    const answered = page.waitForResponse((r) => isMergeOf(pr.repoId, pr.number)(r.request()));
    await dialog.getByRole('button', { name: 'Merge', exact: true }).click();
    expect((await answered).status()).toBe(409);
    await expect(page.getByRole('alert').filter({ hasText: 'GitHub cannot merge' })).toHaveText(`GitHub cannot merge this pull request: ${REFUSAL}`);
    await expect(dialog).toHaveCount(0);
    // The page would ask for its close as soon as the merge answered; 2 s more lets one already started show.
    await page.waitForTimeout(2000);
    expect(closes).toEqual([]);
    await expect(page.getByText('The agent session is closing.')).toHaveCount(0);
    expect((await sessionOf(request, testUser, testProject.key, item.item_number))?.close_requested_at).toBeNull();
    expect((await stubPulls(request, name)).pulls[0]).toMatchObject({ state: 'open', merged: false });
  });

  test('a viewer reads the page and changes nothing', async ({ page, browser, request, testUser, testProject }) => {
    test.setTimeout(240_000);
    const { item } = await setUpStartedItem(request, testUser, testProject, { github: true });
    const { path } = await openOnGitHub(request, testUser, testProject, item, 'Read only');
    const viewer = await createLoggedInUser(request, getAdminToken(), `e2e-viewer-${randomUUID().slice(0, 8)}@test.local`, 'E2E Viewer');
    try {
      await api.addMember(request, testUser.token, testProject.key, viewer.id, 'viewer');
      const context = await browser.newContext({
        viewport: { width: 1440, height: 900 },
        storageState: { cookies: [], origins: [{ origin: BASE_URL, localStorage: [{ name: 'weaver_token', value: viewer.token }] }] },
      });
      try {
        const viewerPage = await context.newPage();
        // The buttons wait for the members, so their absence holds only once the members have been read.
        const membersRead = viewerPage.waitForResponse((r) => r.request().method() === 'GET' && new URL(r.url()).pathname.endsWith(`/projects/${testProject.key}/members`));
        await viewerPage.goto(path);
        await membersRead;
        await expect(viewerPage.getByRole('heading', { level: 1 })).toContainText('Read only');
        await expect(viewerPage.getByText('Open', { exact: true }).first()).toBeVisible();
        await expect(viewerPage.getByRole('button', { name: 'Edit', exact: true })).toHaveCount(0);
        await expect(viewerPage.getByRole('button', { name: 'Close', exact: true })).toHaveCount(0);
        await expect(viewerPage.getByTestId('pull-request-merge')).toHaveCount(0);
        await expect(viewerPage.getByLabel('Add a comment', { exact: true })).toHaveCount(0);
      } finally {
        await context.close();
      }
    } finally {
      await api.deactivateUser(request, getAdminToken(), viewer.id).catch(() => {});
    }
    // Control: the owner's page of the same pull request offers them, Merge on once the pull request is on GitHub.
    await page.goto(path);
    await expect(page.getByRole('button', { name: 'Close', exact: true })).toBeVisible();
    await expect(page.getByTestId('pull-request-merge')).toBeEnabled();
    await expect(page.getByLabel('Add a comment', { exact: true })).toBeVisible();
  });
});
