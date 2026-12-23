import { test, expect, getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';
import { randomUUID } from 'crypto';

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';

// The GitHub stub serves three issues for any weaver-e2e repository named
// issues-*: #1 open with label bug and two comments (First, Second), #2
// closed with one comment (Late) that only its own thread lists, so only the
// thread reconcile copies it, and #3 a pull request, which the sync must not
// copy. The worker syncs a new repository within a couple of seconds
// (ISSUE_SYNC_POLL_INTERVAL in docker-compose.e2e.yml). Go tests run some of the
// issue SQL against Postgres (`make test-db`), but only E2E runs the sync's
// writes, the label, assignee and text filters, the filter options and the read
// of one issue and its thread: this spec proves them through the API, and
// github-issues-page.spec.ts through the pages.
test.describe('GitHub issues', () => {
  test('a project member reads the synced issues through the API', async ({ request, testUser, testProject }) => {
    const name = `issues-${randomUUID().slice(0, 8)}`;
    const repo = await api.createNamespaceRepository(request, getAdminToken(), 'default', {
      url: `weaver-e2e/${name}`,
      name,
    });
    try {
      await api.assignProjectRepository(request, testUser.token, testProject.key, repo.id);
      const path = `${BASE_URL}/api/v1/default/projects/${testProject.key}/issues`;
      const get = (route: string) =>
        request.get(`${path}${route}`, { headers: { Authorization: `Bearer ${testUser.token}` } });

      await expect
        .poll(
          async () => {
            const body = await (await get('/summary')).json();
            const r = body.data.repositories.find((x: { id: string }) => x.id === repo.id);
            return r && r.sync.caught_up ? r.sync.status : 'waiting';
          },
          { timeout: 30000 },
        )
        .toBe('ok');

      const open = await (await get('')).json();
      expect(open.data.map((i: { number: number }) => i.number)).toEqual([1]);
      expect(open.data[0].repository.name).toBe(name);
      expect(open.data[0].labels[0].name).toBe('bug');

      const all = await (await get('?state=all')).json();
      expect(all.data.map((i: { number: number }) => i.number)).toEqual([2, 1]); // newest first, no pull request

      const summary = await (await get('/summary')).json();
      expect(summary.data.counts).toEqual({ open: 1, closed: 1 });

      const one = await (await get(`/${repo.id}/1`)).json();
      expect(one.data.comments.map((c: { body: string }) => c.body)).toEqual(['First', 'Second']);

      // The repository-wide comment poll never lists #2's comment; the thread
      // reconcile fetches #2's thread because its count (1) differs from the copy (0).
      await expect
        .poll(
          async () => {
            const two = await (await get(`/${repo.id}/2`)).json();
            return two.data.comments.map((c: { body: string }) => c.body);
          },
          { timeout: 30000 },
        )
        .toEqual(['Late']);

      const numbers = async (route: string) => {
        const body = await (await get(route)).json();
        return { numbers: body.data.map((i: { number: number }) => i.number), meta: body.meta };
      };
      expect((await numbers('?label=bug')).numbers).toEqual([1]);

      const filters = await (await get('/filters')).json();
      expect(filters.data.labels).toEqual([{ name: 'bug', color: 'd73a4a' }]);
      expect(filters.data.assignees.map((a: { login: string }) => a.login)).toEqual(['octo']);
      expect((await numbers('?assignee=octo')).numbers).toEqual([1]);
      expect((await numbers('?state=all&q=%231')).numbers).toEqual([1]);

      const first = await numbers('?state=all&limit=1');
      expect(first.numbers).toEqual([2]);
      expect(first.meta.has_more).toBe(true);
      const second = await numbers(`?state=all&limit=1&cursor=${first.meta.cursor}`);
      expect(second.numbers).toEqual([1]);
      expect(second.meta.has_more).toBe(false);
      expect(second.meta.cursor).toBe('');

      const sync = await request.post(`${path}/sync`, { headers: { Authorization: `Bearer ${testUser.token}` } });
      expect(sync.status()).toBe(202);
      expect(typeof (await sync.json()).data.requested).toBe('number');

      expect((await get(`/${repo.id}/3`)).status()).toBe(404); // the pull request was not copied
      expect((await get('?q=%23' + '9'.repeat(20))).status()).toBe(200); // an issue number past int32 is a search, not an error

      expect((await request.get(path)).status()).toBe(401); // no Authorization header
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });
});
