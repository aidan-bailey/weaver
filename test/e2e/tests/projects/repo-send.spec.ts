import { execFileSync } from 'child_process';
import { mkdtempSync, rmSync, writeFileSync } from 'fs';
import { tmpdir } from 'os';
import { join } from 'path';
import { randomUUID } from 'crypto';
import type { APIRequestContext } from '@playwright/test';
import { test, expect, getAdminToken, type TestProject, type TestUser } from '../../lib/fixtures';
import * as api from '../../lib/api';
import { loomSessionId, setStubDiff, setUpSendPullRequestItem, startAgentAndWait } from '../../lib/loom';

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';

// Send to GitHub: a namespace owner or admin presses the button, and the worker pushes that one branch to the
// upstream. The upstream is the GitHub stub (test/e2e/stubs/github/server.mjs), which takes a push to any repository
// of weaver-e2e whose name starts with `send-` and answers 403 to one starting with `send-denied-`. The stub's
// copy of the repository is read back through GET /__stub/git/weaver-e2e/<name>/refs. The worker task that pushes
// runs every 15 s, so a send takes up to that long to start.

const SENT_WITHIN_MS = 60_000;

test.use({ viewport: { width: 1440, height: 900 } });

type Repo = { id: string; mirror: { status: string } | null; clone_url: string | null };
type Branches = { default_branch: string; branches: { name: string; commit: string }[] };

async function repoOf(request: APIRequestContext, id: string): Promise<Repo> {
  const res = await request.get(`${BASE_URL}/api/v1/namespaces/default/repositories`, {
    headers: { Authorization: `Bearer ${getAdminToken()}` },
  });
  return (await res.json()).data.find((r: { id: string }) => r.id === id);
}

async function branchesOf(request: APIRequestContext, id: string): Promise<Branches> {
  const res = await request.get(`${BASE_URL}/api/v1/repositories/${id}/branches`, {
    headers: { Authorization: `Bearer ${getAdminToken()}` },
  });
  expect(res.status()).toBe(200);
  return (await res.json()).data;
}

async function waitForMirror(request: APIRequestContext, id: string) {
  await expect.poll(async () => (await repoOf(request, id)).mirror?.status, { timeout: 60_000 }).toBe('ok');
}

// Runs git without a terminal prompt or any user or system configuration, and without the key in a failure message.
function git(args: string[], cwd: string, secret: string): string {
  try {
    return execFileSync('git', args, {
      cwd,
      encoding: 'utf8',
      stdio: ['ignore', 'pipe', 'pipe'],
      timeout: 60000,
      env: {
        PATH: process.env.PATH,
        HOME: cwd,
        GIT_TERMINAL_PROMPT: '0',
        GIT_CONFIG_GLOBAL: '/dev/null',
        GIT_CONFIG_SYSTEM: '/dev/null',
        GIT_AUTHOR_NAME: 'E2E',
        GIT_AUTHOR_EMAIL: 'e2e@test.local',
        GIT_COMMITTER_NAME: 'E2E',
        GIT_COMMITTER_EMAIL: 'e2e@test.local',
      },
    });
  } catch (err) {
    const e = err as { status?: number; stderr?: string };
    const stderr = (e.stderr ?? '').split(secret).join('<key>');
    throw new Error(`git ${args[0]} failed (exit ${e.status}): ${stderr}`);
  }
}

// The clone URL carries the origin of the API's BASE_URL; point it at the runner's, with the key as the password.
function cloneUrlWithKey(cloneUrl: string, key: string): string {
  const url = new URL(cloneUrl);
  const runner = new URL(BASE_URL);
  url.protocol = runner.protocol;
  url.host = runner.host;
  url.username = 'weaver';
  url.password = key;
  return url.toString();
}

/** A checkout of the repository's copy in Weaver, cloned with the key; `commit` adds a file and a commit with `subject`. */
class Checkout {
  constructor(
    readonly dir: string,
    private readonly key: string,
  ) {}

  git(...args: string[]): string {
    return git(args, this.dir, this.key);
  }

  commit(subject: string): string {
    writeFileSync(join(this.dir, `${randomUUID().slice(0, 8)}.txt`), `${subject}\n`);
    this.git('add', '.');
    this.git('commit', '-m', subject);
    return this.git('rev-parse', 'HEAD').trim();
  }
}

type Sendable = { id: string; name: string; key: string; checkout: (dir: string) => Checkout };

/**
 * Connects weaver-e2e/<prefix>-<8 hex> with a repository token, assigns it to the project, waits for its mirror, and
 * makes testUser a namespace `role` of `default` (none when null) with an API key of their own. Runs `fn`, then
 * deletes the repository and the scratch directory.
 */
async function withSendRepo(
  request: APIRequestContext,
  testUser: TestUser,
  testProject: TestProject,
  opts: { prefix: 'send' | 'send-denied'; role: 'owner' | 'admin' | null },
  fn: (repo: Sendable, scratch: string) => Promise<void>,
) {
  const adminToken = getAdminToken();
  const name = `${opts.prefix}-${randomUUID().slice(0, 8)}`;
  const repo = await api.createNamespaceRepository(request, adminToken, 'default', {
    url: `weaver-e2e/${name}`,
    name,
    token: 'ghp_e2e_send_repository_token',
  });
  const scratch = mkdtempSync(join(tmpdir(), 'weaver-send-'));
  try {
    await api.assignProjectRepository(request, testUser.token, testProject.key, repo.id);
    if (opts.role) await api.addNamespaceMember(request, adminToken, 'default', testUser.id, opts.role);
    await waitForMirror(request, repo.id);
    const key = await api.createUserAPIKey(request, testUser.token, 'send e2e');
    const cloneUrl = (await repoOf(request, repo.id)).clone_url;
    expect(cloneUrl).toBeTruthy();
    const checkout = (dir: string) => {
      git(['clone', cloneUrlWithKey(cloneUrl!, key), dir], scratch, key);
      return new Checkout(dir, key);
    };
    await fn({ id: repo.id, name, key, checkout }, scratch);
  } finally {
    rmSync(scratch, { recursive: true, force: true });
    await api.deleteNamespaceRepository(request, adminToken, 'default', repo.id);
  }
}

const codePage = (project: TestProject, repoId: string, ref?: string) =>
  `/d/projects/${project.key}/repositories/${repoId}${ref ? `?ref=${encodeURIComponent(ref)}` : ''}`;

test.describe('Send to GitHub', () => {
  test('an owner sends a branch that is ahead, and GitHub has it', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(240_000);
    await withSendRepo(request, testUser, testProject, { prefix: 'send', role: 'admin' }, async (repo, scratch) => {
      const dialog = page.getByTestId('send-dialog');

      // Weaver and GitHub hold the same main: the dialog says so and offers nothing to send.
      await page.goto(codePage(testProject, repo.id));
      await page.getByTestId('send-to-github').click();
      await expect(dialog.getByText("GitHub already has everything on main.")).toBeVisible();
      await expect(page.getByTestId('send-dialog-confirm')).toHaveCount(0);
      await page.keyboard.press('Escape');

      // A commit pushed to Weaver's main puts it ahead of GitHub's.
      const work = repo.checkout(join(scratch, 'work'));
      const subject = `Send me ${randomUUID().slice(0, 8)}`;
      const commit = work.commit(subject);
      work.git('push', 'origin', 'main');
      expect((await branchesOf(request, repo.id)).branches.find((b) => b.name === 'main')?.commit).toBe(commit);
      expect((await api.getGitHubStubRefs(request, repo.name))['refs/heads/main']).not.toBe(commit);

      await page.goto(codePage(testProject, repo.id));
      await page.getByTestId('send-to-github').click();
      await expect(page.getByRole('heading', { name: 'Send main to GitHub', exact: true })).toBeVisible();
      await expect(dialog).toContainText("1 commit GitHub's main doesn't have");
      await expect(page.getByTestId('send-dialog-commits')).toContainText(subject);
      await page.getByTestId('send-dialog-confirm').click();

      await expect(page.getByTestId('send-dialog-status')).toHaveText(new RegExp(`^Sent ${commit.slice(0, 7)} to GitHub .*, by ${testUser.displayName}\\.$`), {
        timeout: SENT_WITHIN_MS,
      });
      expect((await api.getGitHubStubRefs(request, repo.name))['refs/heads/main']).toBe(commit);

      // Opened again, the dialog shows the send that landed (the line replaces "already has everything") and offers nothing.
      await page.goto(codePage(testProject, repo.id));
      await page.getByTestId('send-to-github').click();
      await expect(page.getByTestId('send-dialog-status')).toContainText(`Sent ${commit.slice(0, 7)} to GitHub`);
      await expect(page.getByTestId('send-dialog-confirm')).toHaveCount(0);
      await expect(page.getByTestId('send-dialog-commits')).toHaveCount(0);
    });
  });

  test('a branch GitHub lacks is created', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(240_000);
    await withSendRepo(request, testUser, testProject, { prefix: 'send', role: 'admin' }, async (repo, scratch) => {
      const branch = 'e2e/topic';
      const work = repo.checkout(join(scratch, 'work'));
      work.git('checkout', '-b', branch);
      const subject = `Topic work ${randomUUID().slice(0, 8)}`;
      const commit = work.commit(subject);
      work.git('push', 'origin', branch);
      expect((await branchesOf(request, repo.id)).branches.find((b) => b.name === branch)?.commit).toBe(commit);
      expect((await api.getGitHubStubRefs(request, repo.name))[`refs/heads/${branch}`]).toBeUndefined();

      await page.goto(codePage(testProject, repo.id, branch));
      await page.getByTestId('send-to-github').click();
      await expect(page.getByTestId('send-dialog')).toContainText(`GitHub has no branch ${branch}. Sending creates it.`);
      await expect(page.getByTestId('send-dialog-commits')).toContainText(subject);
      await page.getByTestId('send-dialog-confirm').click();

      await expect(page.getByTestId('send-dialog-status')).toContainText(`Sent ${commit.slice(0, 7)} to GitHub`, { timeout: SENT_WITHIN_MS });
      const refs = await api.getGitHubStubRefs(request, repo.name);
      expect(refs[`refs/heads/${branch}`]).toBe(commit);
      // Only that branch moved: GitHub's main is the one Weaver mirrored.
      expect(refs['refs/heads/main']).toBe((await branchesOf(request, repo.id)).branches.find((b) => b.name === 'main')?.commit);
    });
  });

  test('a push GitHub refuses says why', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(240_000);
    await withSendRepo(request, testUser, testProject, { prefix: 'send-denied', role: 'admin' }, async (repo, scratch) => {
      const work = repo.checkout(join(scratch, 'work'));
      const commit = work.commit(`Denied ${randomUUID().slice(0, 8)}`);
      work.git('push', 'origin', 'main');

      await page.goto(codePage(testProject, repo.id));
      await page.getByTestId('send-to-github').click();
      await page.getByTestId('send-dialog-confirm').click();

      const status = page.getByTestId('send-dialog-status');
      await expect(status).toContainText("GitHub refused the push: the credential can't write to this repository.", { timeout: SENT_WITHIN_MS });
      await expect(status).toContainText('needs read and write access to Contents.');
      // The push never reached the stub's copy.
      expect((await api.getGitHubStubRefs(request, repo.name))['refs/heads/main']).not.toBe(commit);
    });
  });

  test('a project member who is not a namespace admin sees no button', async ({ page, request, testUser, testProject }) => {
    await withSendRepo(request, testUser, testProject, { prefix: 'send', role: null }, async (repo) => {
      // The state is read for any reader of the repository, and says the caller may not send.
      const stateRead = page.waitForResponse(
        (res) => res.request().method() === 'GET' && new URL(res.url()).pathname === `/api/v1/repositories/${repo.id}/send`,
      );
      await page.goto(codePage(testProject, repo.id));
      const state = await stateRead;
      expect(state.status()).toBe(200);
      expect((await state.json()).data.may_send).toBe(false);
      await expect(page.getByRole('heading', { name: repo.name })).toBeVisible();
      await expect(page.getByTestId('send-to-github')).toHaveCount(0);
    });
  });

  test("an owner's API key cannot send", async ({ request, testUser, testProject }) => {
    await withSendRepo(request, testUser, testProject, { prefix: 'send', role: 'owner' }, async (repo) => {
      const commit = (await branchesOf(request, repo.id)).branches.find((b) => b.name === 'main')!.commit;
      const refsBefore = await api.getGitHubStubRefs(request, repo.name);
      const res = await request.post(`${BASE_URL}/api/v1/repositories/${repo.id}/send`, {
        headers: { Authorization: `Bearer ${repo.key}` },
        data: { branch: 'main', commit, upstream_commit: commit },
      });
      expect(res.status()).toBe(403);
      expect((await res.json()).error.error_key).toBe('send_requires_sign_in');

      // The state, read with the key, says it may not send.
      const state = await request.get(`${BASE_URL}/api/v1/repositories/${repo.id}/send?branch=main`, {
        headers: { Authorization: `Bearer ${repo.key}` },
      });
      expect(state.status()).toBe(200);
      expect((await state.json()).data.may_send).toBe(false);

      // The key cannot turn itself into a session, which may send: refreshing is for a session token only.
      const refresh = await request.post(`${BASE_URL}/api/v1/auth/refresh`, {
        headers: { Authorization: `Bearer ${repo.key}` },
      });
      expect(refresh.status()).toBe(403);
      expect(await refresh.text()).not.toContain('"token"');

      // Nor can it set a password, which answers with a session token.
      const change = await request.post(`${BASE_URL}/api/v1/auth/change-password`, {
        headers: { Authorization: `Bearer ${repo.key}` },
        data: { old_password: '', new_password: 'a-password-the-key-chose' },
      });
      expect(change.status()).toBe(403);
      expect(await change.text()).not.toContain('"token"');

      // Nothing reached GitHub.
      expect(await api.getGitHubStubRefs(request, repo.name)).toEqual(refsBefore);
    });
  });

  test('a merged pull request offers to send its base', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(300_000);
    const adminToken = getAdminToken();
    await api.addNamespaceMember(request, adminToken, 'default', testUser.id, 'admin');
    const { repo, item, suffix } = await setUpSendPullRequestItem(request, testUser, testProject);
    const name = `send-pulls-${suffix}`;
    const scratch = mkdtempSync(join(tmpdir(), 'weaver-send-pr-'));
    try {
      await startAgentAndWait(request, testUser, testProject.key, item.item_number);

      // Open the pull request over the session's branch, as the page would, and wait for its head.
      const headers = { Authorization: `Bearer ${testUser.token}` };
      const pullsUrl = `${BASE_URL}/api/v1/default/projects/${testProject.key}/pull-requests`;
      const sessions = await request.get(`${BASE_URL}/api/v1/default/projects/${testProject.key}/items/${item.item_number}/pull-requests/sessions`, { headers });
      expect(sessions.ok()).toBe(true);
      const opened = await request.post(pullsUrl, {
        headers,
        data: { session_id: (await sessions.json()).data[0].id, title: 'Send the merge', description: 'Opened by the spec.' },
      });
      expect(opened.status()).toBe(201);
      const pr = (await opened.json()).data;
      const prUrl = `${pullsUrl}/${repo.id}/${pr.number}`;
      await expect
        .poll(async () => (await (await request.get(prUrl, { headers })).json()).data.head_commit, { timeout: 60_000, message: 'the pull request never got its head' })
        .not.toBeNull();
      const head: string = (await (await request.get(prUrl, { headers })).json()).data.head_commit;

      // Merge it in the page: loom lands the head in its own main, which is not Weaver's copy.
      await setStubDiff(request, await loomSessionId(request, testUser, testProject.key, item.item_number), { head });
      const path = `/d/projects/${testProject.key}/pull-requests/${repo.id}/${pr.number}`;
      await page.goto(path);
      await page.getByTestId('pull-request-merge').click();
      await page.getByRole('dialog').getByRole('button', { name: 'Merge', exact: true }).click();
      await expect(page.getByText('Merged', { exact: true })).toBeVisible();

      // Until the landed commit is on Weaver's main, the page's compare says it has not landed, and there is nothing to offer.
      const notice = page.getByTestId('pull-request-send-notice');
      const isCompare = (url: string) => /\/pull-requests\/[^/]+\/\d+\/compare$/.test(new URL(url).pathname);
      const compareRead = page.waitForResponse((res) => res.request().method() === 'GET' && isCompare(res.url()));
      await page.goto(path);
      expect((await (await compareRead).json()).data.landed_in_base).toBe(false);
      await expect(page.getByText('Merged', { exact: true })).toBeVisible();
      await expect(notice).toHaveCount(0);

      // Push it there, as a developer would after pulling loom's main.
      const key = await api.createUserAPIKey(request, testUser.token, 'send e2e');
      const cloneUrl = (await repoOf(request, repo.id)).clone_url;
      git(['clone', cloneUrlWithKey(cloneUrl!, key), join(scratch, 'work')], scratch, key);
      const work = new Checkout(join(scratch, 'work'), key);
      work.git('merge', '--ff-only', head);
      work.git('push', 'origin', 'main');

      await page.goto(path);
      await expect(notice).toContainText("main has 1 commit GitHub doesn't have.");
      await page.getByTestId('pull-request-send-notice-button').click();
      const dialog = page.getByTestId('send-dialog');
      await expect(page.getByRole('heading', { name: 'Send main to GitHub', exact: true })).toBeVisible();
      await expect(page.getByTestId('send-dialog-commits')).toContainText('pull work');
      await page.getByTestId('send-dialog-confirm').click();
      await expect(page.getByTestId('send-dialog-status')).toContainText(`Sent ${head.slice(0, 7)} to GitHub`, { timeout: SENT_WITHIN_MS });
      expect((await api.getGitHubStubRefs(request, name))['refs/heads/main']).toBe(head);
      await expect(dialog).toBeVisible();
    } finally {
      rmSync(scratch, { recursive: true, force: true });
      await api.deleteNamespaceRepository(request, adminToken, 'default', repo.id);
    }
  });
});
