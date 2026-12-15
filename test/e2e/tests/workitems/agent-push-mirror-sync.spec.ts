import { test, expect, getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';
import { killStubSession, loomSessionId, setStubWhereabouts, setUpMergedAgentItem, startAgentAndWait } from '../../lib/loom';

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';

type MirrorState = { status: string; last_attempt_at: string | null };

async function mirrorOf(request: import('@playwright/test').APIRequestContext, id: string): Promise<MirrorState> {
  const res = await request.get(`${BASE_URL}/api/v1/namespaces/default/repositories`, {
    headers: { Authorization: `Bearer ${getAdminToken()}` },
  });
  const body = await res.json();
  return body.data.find((r: { id: string }) => r.id === id).mirror;
}

// When loom reports a new pushed head on a session (its push block, ADEVT-1168), Weaver requests a sync of the
// session's repository mirror, so the pushed commit reaches the mirror within a read plus MIRROR_POLL_INTERVAL (2 s
// here) instead of MIRROR_SYNC_INTERVAL (15 min, the default the E2E stack keeps).
test.describe('Agent session: pushed head', () => {
  test('a new pushed head has the mirror fetched again', async ({ request, testUser, testProject }) => {
    // Agent set-up, the mirror's first sync and the worker's 30 s loom.sync outrun Playwright's 30 s default.
    test.setTimeout(120_000);
    const { repo, item } = await setUpMergedAgentItem(request, testUser, testProject);
    try {
      const before = (await mirrorOf(request, repo.id)).last_attempt_at!;
      await startAgentAndWait(request, testUser, testProject.key, item.item_number);
      const id = await loomSessionId(request, testUser, testProject.key, item.item_number);

      await setStubWhereabouts(request, id, {
        push: { auto: true, head: 'abcdef0123456789abcdef0123456789abcdef01', at: new Date().toISOString() },
      });

      // From here the spec reads no agent session and opens no page, so when it runs alone only the worker's
      // loom.sync can see the push: this is the one check that the worker's mirror request is wired. Beside other
      // specs, the API's live feed may see it first, which is a request too.
      await expect
        .poll(async () => {
          const m = await mirrorOf(request, repo.id);
          return m.status === 'ok' && Date.parse(m.last_attempt_at!) > Date.parse(before);
        }, { timeout: 60_000 })
        .toBe(true);

      await killStubSession(request, id);
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });
});
