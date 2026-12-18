import type { APIRequestContext } from '@playwright/test';

// The GitHub stub's pull requests (test/e2e/stubs/github/server.mjs): what Weaver's worker created, merged or closed
// there, and the hooks that act "on GitHub". Both apply to a `send-pulls-*` repository of weaver-e2e.

const GITHUB_STUB_URL = process.env.GITHUB_STUB_URL || 'http://localhost:8090';

/** A pull request as the stub holds it; its `head.sha` is the commit of the head branch in the stub's copy now. */
export interface StubPull {
  number: number;
  state: string;
  merged: boolean;
  title: string;
  body: string;
  head: { ref: string; sha: string };
  base: { ref: string };
  merge_commit_sha: string | null;
}

/** The repository's pull requests, and the requests its pull routes received, oldest first (`path` has no query). */
export async function stubPulls(
  request: APIRequestContext,
  name: string,
): Promise<{ pulls: StubPull[]; calls: { method: string; path: string; body: unknown }[] }> {
  const res = await request.get(`${GITHUB_STUB_URL}/__stub/pulls/${name}`);
  if (!res.ok()) throw new Error(`GitHub stub pulls of ${name} failed (${res.status()}): ${await res.text()}`);
  return res.json();
}

/**
 * Changes a pull request on GitHub's side, each change moving its `updated_at`: `state` closes or reopens it, `merge`
 * merges it as the merge route does (GitHub's default title, base branch moved to a real merge commit),
 * `mergeable_state` makes a single read of it answer `dirty` or `blocked` (null: clean), and `refuse_merge` makes the
 * merge route answer 405 with that message (null: stop refusing).
 */
export async function setStubPull(
  request: APIRequestContext,
  name: string,
  number: number,
  body: { state?: 'open' | 'closed'; merge?: true; mergeable_state?: 'dirty' | 'blocked' | null; refuse_merge?: string | null },
): Promise<void> {
  const res = await request.put(`${GITHUB_STUB_URL}/__stub/pulls/${name}/${number}`, { data: body });
  if (!res.ok()) throw new Error(`GitHub stub pull ${name}#${number} failed (${res.status()}): ${await res.text()}`);
}

/** True for a `PUT .../pulls/<n>/merge` the stub received (an entry of stubPulls' `calls`). */
export const isStubMerge = (c: { method: string; path: string }) => c.method === 'PUT' && c.path.endsWith('/merge');
