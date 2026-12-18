import { execFileSync } from 'child_process';
import { writeFileSync } from 'fs';
import { join } from 'path';
import { randomUUID } from 'crypto';
import type { APIRequestContext } from '@playwright/test';
import { getAdminToken } from './fixtures';
import * as api from './api';
import { BASE_URL } from './loom';

// A clone of a repository's copy in Weaver (its hosted git routes), made with a user's API key, so a spec can push to
// Weaver as a developer would. The specs that use it: repo-send.spec.ts and pull-requests-github.spec.ts.

/** Runs git without a terminal prompt or any user or system configuration, and without `secret` in a failure message. */
export function git(args: string[], cwd: string, secret: string): string {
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

/** The clone URL carries the origin of the API's BASE_URL; point it at the runner's, with the key as the password. */
export function cloneUrlWithKey(cloneUrl: string, key: string): string {
  const url = new URL(cloneUrl);
  const runner = new URL(BASE_URL);
  url.protocol = runner.protocol;
  url.host = runner.host;
  url.username = 'weaver';
  url.password = key;
  return url.toString();
}

/** A checkout of the repository's copy in Weaver, cloned with the key; `commit` adds a file and a commit with `subject`. */
export class Checkout {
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

/** The repository's clone URL in Weaver, read from the namespace's list as the setup admin. */
export async function weaverCloneUrl(request: APIRequestContext, repoId: string): Promise<string> {
  const res = await request.get(`${BASE_URL}/api/v1/namespaces/default/repositories`, {
    headers: { Authorization: `Bearer ${getAdminToken()}` },
  });
  if (!res.ok()) throw new Error(`List repositories failed (${res.status()}): ${await res.text()}`);
  const url: string | null | undefined = (await res.json()).data.find((r: { id: string }) => r.id === repoId)?.clone_url;
  if (!url) throw new Error(`Repository ${repoId} has no clone URL`);
  return url;
}

/**
 * Clones the repository's copy in Weaver into `scratch`/work with a new API key of the user's, and pushes one commit
 * with `subject` onto `branch` there. Answers the commit.
 */
export async function pushCommitToWeaver(
  request: APIRequestContext,
  user: { token: string },
  repoId: string,
  scratch: string,
  branch: string,
  subject: string,
): Promise<string> {
  const key = await api.createUserAPIKey(request, user.token, `push e2e ${randomUUID().slice(0, 8)}`);
  const dir = join(scratch, `work-${randomUUID().slice(0, 8)}`);
  git(['clone', cloneUrlWithKey(await weaverCloneUrl(request, repoId), key), dir], scratch, key);
  const work = new Checkout(dir, key);
  work.git('checkout', branch);
  const commit = work.commit(subject);
  work.git('push', 'origin', branch);
  return commit;
}
