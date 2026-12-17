import { expect, type APIRequestContext } from '@playwright/test';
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
