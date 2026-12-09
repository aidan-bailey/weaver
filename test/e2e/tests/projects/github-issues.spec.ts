import { test, expect, getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';
import { randomUUID } from 'crypto';

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';

// The GitHub stub serves three issues for any weaver-e2e repository named
// issues-*: #1 open with label bug and two comments (First, Second), #2
// closed, and #3 a pull request, which the sync must not copy. The worker
// syncs a new repository within a couple of seconds (ISSUE_SYNC_POLL_INTERVAL
// in docker-compose.e2e.yml). Nothing else runs the sync's SQL against
// Postgres, so this spec is its proof.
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

      expect((await get(`/${repo.id}/3`)).status()).toBe(404); // the pull request was not copied
      expect((await get('?q=%23' + '9'.repeat(20))).status()).toBe(200); // an issue number past int32 is a search, not an error

      expect((await request.get(path)).status()).toBe(401); // no Authorization header
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });
});
