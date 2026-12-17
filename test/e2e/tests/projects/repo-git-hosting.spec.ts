import { execFileSync } from 'child_process';
import { mkdtempSync, rmSync, writeFileSync } from 'fs';
import { tmpdir } from 'os';
import { join } from 'path';
import { randomUUID } from 'crypto';
import type { APIRequestContext } from '@playwright/test';
import { test, expect, getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';
import { withCleanup } from '../../lib/cleanup';

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';

type Mirror = { status: string; last_attempt_at: string | null };
type Repo = { id: string; mirror: Mirror | null; clone_url: string | null };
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

// Runs git without a terminal prompt or any user or system configuration, and
// without the key in a failure message: execFileSync's own error would print the
// whole command line, which holds the clone URL.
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

// The clone URL carries the origin of the API's BASE_URL, which in the Docker
// stack is the web container the runner reaches too. Where the runner's origin
// differs (a dev server), point the URL at the runner's, which proxies /git.
function withRunnerOrigin(cloneUrl: string): URL {
  const url = new URL(cloneUrl);
  const runner = new URL(BASE_URL);
  url.protocol = runner.protocol;
  url.host = runner.host;
  return url;
}

function withKey(url: URL, key: string): string {
  const u = new URL(url.toString());
  u.username = 'weaver';
  u.password = key;
  return u.toString();
}

// The E2E worker's /etc/gitconfig rewrites https://github.com/ to the GitHub
// stub's one fixture repository (branches main and feature) for every
// weaver-e2e/<name>; a unique name keeps parallel runs apart.
test.describe('Git hosting of a repository copy', () => {
  test('clones from Weaver, pushes a branch, and a sync keeps it', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(180000);
    const name = `hosted-${randomUUID().slice(0, 8)}`;
    const repo = await api.createNamespaceRepository(request, getAdminToken(), 'default', {
      url: `weaver-e2e/${name}`,
      name,
    });
    const dir = mkdtempSync(join(tmpdir(), 'weaver-hosting-'));
    try {
      await api.assignProjectRepository(request, testUser.token, testProject.key, repo.id);
      await expect.poll(async () => (await repoOf(request, repo.id)).mirror?.status, { timeout: 60000 }).toBe('ok');
      const cloneUrl = (await repoOf(request, repo.id)).clone_url;
      expect(cloneUrl).toBeTruthy();
      const url = withRunnerOrigin(cloneUrl!);

      // A user key with no restriction: the project's owner may push.
      const keyRes = await request.post(`${BASE_URL}/api/v1/user/api-keys`, {
        headers: { Authorization: `Bearer ${testUser.token}` },
        data: { name: 'hosting e2e' },
      });
      expect(keyRes.status()).toBe(201);
      const key: string = (await keyRes.json()).data.key;

      const before = await branchesOf(request, repo.id);
      const defaultCommit = before.branches.find((b) => b.name === before.default_branch)!.commit;

      // Clone, commit on a new branch, push.
      const work = join(dir, 'work');
      git(['clone', withKey(url, key), work], dir, key);
      const branch = `e2e/hosted-${randomUUID().slice(0, 8)}`;
      git(['checkout', '-b', branch], work, key);
      writeFileSync(join(work, 'hosted.txt'), `pushed through Weaver ${branch}\n`);
      git(['add', 'hosted.txt'], work, key);
      git(['commit', '-m', 'Add hosted.txt'], work, key);
      const pushed = git(['rev-parse', 'HEAD'], work, key).trim();
      git(['push', 'origin', branch], work, key);

      const afterPush = await branchesOf(request, repo.id);
      expect(afterPush.branches.find((b) => b.name === branch)?.commit).toBe(pushed);

      // A sync fetches from the upstream, which lacks the branch; Weaver's copy keeps it.
      const attemptBefore = (await repoOf(request, repo.id)).mirror!.last_attempt_at;
      const syncRes = await request.post(`${BASE_URL}/api/v1/namespaces/default/repositories/${repo.id}/sync`, {
        headers: { Authorization: `Bearer ${getAdminToken()}` },
      });
      expect(syncRes.ok()).toBe(true);
      await expect
        .poll(
          async () => {
            const m = (await repoOf(request, repo.id)).mirror!;
            return m.status === 'ok' && m.last_attempt_at !== attemptBefore;
          },
          { timeout: 60000 },
        )
        .toBe(true);

      const afterSync = await branchesOf(request, repo.id);
      expect(afterSync.branches.find((b) => b.name === branch)?.commit).toBe(pushed);
      expect(afterSync.default_branch).toBe(before.default_branch);
      expect(afterSync.branches.find((b) => b.name === afterSync.default_branch)?.commit).toBe(defaultCommit);

      // The code viewer shows the pushed branch and the file committed to it.
      await page.goto(`/d/projects/${testProject.key}/repositories/${repo.id}?ref=${encodeURIComponent(branch)}`);
      const hostedFile = page.locator('a:not(nav a)').filter({ has: page.getByText('hosted.txt', { exact: true }) });
      await expect(hostedFile).toBeVisible({ timeout: 15000 });
      await hostedFile.click();
      await expect(page).toHaveURL(/\/blob\/hosted\.txt\?ref=/);
      await expect(page.getByText(`pushed through Weaver ${branch}`)).toBeVisible();

      // One wrong key: failed sign-ins are rate-limited per client address.
      // git's own 401 is what must come back, not any failure of the command.
      const wrongKey = `wvk_${'0'.repeat(40)}`;
      expect(() => git(['clone', withKey(url, wrongKey), join(dir, 'denied')], dir, wrongKey)).toThrow(
        /Authentication failed/,
      );

      // The Repositories tab shows the URL, in a read-only field.
      await page.goto(`/d/projects/${testProject.key}/settings?tab=repositories`);
      await expect(page.getByLabel('Clone URL', { exact: true })).toHaveValue(cloneUrl!, { timeout: 15000 });
    } finally {
      rmSync(dir, { recursive: true, force: true });
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });

  test('the clone URL announces a copy only when the copy worked, with one tick', async ({ page, request, testUser, testProject }) => {
    const name = `hosted-${randomUUID().slice(0, 8)}`;
    const repo = await api.createNamespaceRepository(request, getAdminToken(), 'default', {
      url: `weaver-e2e/${name}`,
      name,
    });
    await withCleanup(
      'clone URL copy',
      async () => {
        await api.assignProjectRepository(request, testUser.token, testProject.key, repo.id);
        await page.goto(`/d/projects/${testProject.key}/settings?tab=repositories`);
        const field = page.getByLabel('Clone URL', { exact: true });
        await expect(field).toBeVisible({ timeout: 15000 });
        const row = field.locator('..');
        const copy = row.getByRole('button', { name: 'Copy clone URL', exact: true });
        const status = row.getByRole('status');
        const tick = copy.locator('path[d="M3.5 8.5l3 3 6-7"]');
        await expect(status).toHaveText('');

        // A copy that works: the status says so for a screen reader, and the button's tick is the row's only mark.
        await copy.click();
        await expect(status).toHaveText('Clone URL copied');
        await expect(tick).toHaveCount(1);
        await expect(row.locator('svg')).toHaveCount(1);
        await expect(status.locator('svg')).toHaveCount(0);

        // A copy that fails: the clipboard refuses, and so does the fallback the button tries next.
        await page.addInitScript(() => {
          const w = window as unknown as { __copyFailures: string[] };
          w.__copyFailures = [];
          Object.defineProperty(navigator, 'clipboard', {
            configurable: true,
            value: {
              writeText: () => {
                w.__copyFailures.push('writeText');
                return Promise.reject(new DOMException('Write permission denied.', 'NotAllowedError'));
              },
            },
          });
          const run = document.execCommand.bind(document);
          document.execCommand = (command: string, showUI?: boolean, value?: string) => {
            if (command !== 'copy') return run(command, showUI, value);
            w.__copyFailures.push('copy');
            return false;
          };
        });
        await page.reload();
        await expect(field).toBeVisible({ timeout: 15000 });
        await expect(status).toHaveText('');
        await copy.click();
        await page.waitForFunction(() => (window as unknown as { __copyFailures: string[] }).__copyFailures.length === 2);
        // The click's handler has finished: a copied state set on the click, or after the failure, would show by now.
        // Read once, not with a retrying expect: an announcement clears itself after 2 s, which a retry would wait out.
        await page.waitForTimeout(500);
        expect(await status.textContent()).toBe('');
        expect(await tick.count()).toBe(0);
        expect(await page.evaluate(() => (window as unknown as { __copyFailures: string[] }).__copyFailures)).toEqual(['writeText', 'copy']);
      },
      () => api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id),
    );
  });
});
