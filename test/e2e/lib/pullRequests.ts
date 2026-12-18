import { randomUUID } from 'crypto';
import { expect, type APIRequestContext } from '@playwright/test';
import * as api from './api';
import { getAdminToken, type TestProject, type TestUser } from './fixtures';
import { BASE_URL } from './loom';

// Pull requests set up through the API, by the paths the page uses.

/** The project's pull requests endpoint. */
export const pullsUrl = (projectKey: string) => `${BASE_URL}/api/v1/default/projects/${projectKey}/pull-requests`;

/** Waits until the pull request has recorded the branch's tip: the mirror had fetched it, or the worker's heads task has since. */
export async function waitForHead(request: APIRequestContext, testUser: { token: string }, projectKey: string, repoId: string, number: number) {
  await expect
    .poll(
      async () => {
        const res = await request.get(`${pullsUrl(projectKey)}/${repoId}/${number}`, {
          headers: { Authorization: `Bearer ${testUser.token}` },
        });
        // A failed read is no head: undefined would pass `.not.toBeNull()` and end the wait at once.
        return res.ok() ? (await res.json()).data.head_commit : null;
      },
      { timeout: 60_000, message: 'the mirror never gave the pull request its head' },
    )
    .not.toBeNull();
}

/**
 * Opens the item's first listed session as a pull request through the API, and waits for its head (up to 60 s).
 * `path` is the pull request's page.
 */
export async function openThroughApi(
  request: APIRequestContext,
  testUser: { token: string },
  project: { key: string },
  item: { item_number: number },
  title: string,
) {
  const headers = { Authorization: `Bearer ${testUser.token}` };
  const sessions = await request.get(`${BASE_URL}/api/v1/default/projects/${project.key}/items/${item.item_number}/pull-requests/sessions`, { headers });
  if (!sessions.ok()) throw new Error(`List sessions failed (${sessions.status()}): ${await sessions.text()}`);
  const sessionId: string = (await sessions.json()).data[0].id;
  const res = await request.post(pullsUrl(project.key), { headers, data: { session_id: sessionId, title, description: 'Opened by the spec.' } });
  if (res.status() !== 201) throw new Error(`Open pull request failed (${res.status()}): ${await res.text()}`);
  const pr = (await res.json()).data;
  await waitForHead(request, testUser, project.key, pr.repository.id, pr.number);
  return { repoId: pr.repository.id as string, number: pr.number as number, path: `/d/projects/${project.key}/pull-requests/${pr.repository.id}/${pr.number}` };
}

/** The `github` block of a pull request as the API answers it: null for a repository that is not GitHub's. */
export interface PullGitHub {
  number: number | null;
  url: string | null;
  head: string | null;
  mergeable: boolean | null;
  mergeable_state: string | null;
  error: string | null;
  detail: string | null;
  synced_at: string | null;
}

/** The fields of a pull request the specs read. */
export interface PullRead {
  state: 'open' | 'closed' | 'merged';
  head_commit: string | null;
  landed_commit: string | null;
  github: PullGitHub | null;
}

/** The pull request as the API answers it to `user`; null when the read fails. */
export async function readPull(request: APIRequestContext, user: { token: string }, projectKey: string, repoId: string, number: number): Promise<PullRead | null> {
  const res = await request.get(`${pullsUrl(projectKey)}/${repoId}/${number}`, { headers: { Authorization: `Bearer ${user.token}` } });
  return res.ok() ? (await res.json()).data : null;
}

/**
 * Waits until the pull request has a GitHub number and GitHub's head is its stored head: the worker's pull sync has
 * sent the branch and created the GitHub pull request, and Merge is on. Up to 120 s (the send task and the sync each
 * run every 15 s in the E2E stack).
 */
export async function waitForGitHub(
  request: APIRequestContext,
  user: { token: string },
  projectKey: string,
  repoId: string,
  number: number,
): Promise<{ number: number; url: string }> {
  let found: { number: number; url: string } | null = null;
  await expect
    .poll(
      async () => {
        const pr = await readPull(request, user, projectKey, repoId, number);
        const gh = pr?.github;
        if (pr && gh && gh.number !== null && gh.url !== null && pr.head_commit !== null && gh.head === pr.head_commit) {
          found = { number: gh.number, url: gh.url };
          return 'on GitHub at the stored head';
        }
        // The last state read is what a failure prints.
        return JSON.stringify({ head_commit: pr?.head_commit, github: gh });
      },
      { timeout: 120_000, intervals: [1_000], message: 'the pull request never reached GitHub at its stored head' },
    )
    .toBe('on GitHub at the stored head');
  return found!;
}

/**
 * A system workflow whose merged status is Done, set as the project's Task and default workflow, with a Merge move
 * (Review -> Done) that ends the session, and none from Open to Done. Afterwards the project gets its own Task and
 * default workflows back and the workflow is removed. A failed clean-up fails the test, unless the body failed first:
 * then it is logged, and the body's error is the one reported.
 */
export async function withMergedStatusWorkflow(request: APIRequestContext, testUser: TestUser, testProject: TestProject, body: () => Promise<void>) {
  const adminToken = getAdminToken();
  const taskWorkflow = (await api.listProjectTypeWorkflows(request, testUser.token, testProject.key)).find((m) => m.work_item_type === 'task')?.workflow_id;
  const defaultWorkflow = await api.getProjectDefaultWorkflow(request, testUser.token, testProject.key);
  const created = await api.createWorkflow(request, adminToken, {
    name: `E2E Merge Moves ${randomUUID().slice(0, 8)}`,
    statuses: [
      { name: 'open', display_name: 'Open', category: 'todo', position: 0 },
      { name: 'review', display_name: 'Review', category: 'in_progress', position: 1 },
      { name: 'done', display_name: 'Done', category: 'done', position: 2 },
    ],
    transitions: [
      { from_status: 'open', to_status: 'review', name: 'Submit' },
      { from_status: 'review', to_status: 'done', name: 'Merge' },
    ],
    merged_status: 'done',
  });
  let bodyFailed = false;
  try {
    const wf = await api.getWorkflow(request, adminToken, created.id);
    expect(wf.merged_status).toBe('done');
    const merge = wf.transitions.find((t) => t.from_status === 'review' && t.to_status === 'done')!;
    await api.createTransitionAction(request, adminToken, wf.id, merge.id, { action_type: 'end_session' });
    await api.setProjectTypeWorkflow(request, testUser.token, testProject.key, 'task', wf.id);
    await api.setProjectDefaultWorkflow(request, testUser.token, testProject.key, wf.id);
    await body();
  } catch (err) {
    bodyFailed = true;
    throw err;
  } finally {
    try {
      // The API refuses to delete a workflow any project still maps a type to or has as its default, and a
      // deleted project keeps its type mappings: map the project back first.
      if (taskWorkflow) await api.setProjectTypeWorkflow(request, testUser.token, testProject.key, 'task', taskWorkflow);
      if (defaultWorkflow) await api.setProjectDefaultWorkflow(request, testUser.token, testProject.key, defaultWorkflow);
      await api.deleteWorkflow(request, adminToken, created.id);
    } catch (cleanupErr) {
      if (!bodyFailed) throw cleanupErr;
      console.error(`withMergedStatusWorkflow: clean-up failed after the test had failed: ${cleanupErr}`);
    }
  }
}
