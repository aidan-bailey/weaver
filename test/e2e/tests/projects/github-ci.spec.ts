import { test, expect, getAdminToken } from '../../lib/fixtures';
import type { APIRequestContext } from '@playwright/test';
import * as api from '../../lib/api';
import { randomUUID } from 'crypto';

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';

// The GitHub stub serves Actions fixtures for any weaver-e2e repository named ci-*: run 9000000001 (CI on main,
// failed: job test-api failed in its step "Run tests", test-web succeeded), 9000000002 (CI on feature/x, in
// progress), 9000000003 (Docs on main, succeeded) and 9000000004 (CI on main from a fork's pull request,
// succeeded: never the gate's); workflows CI and Docs active, a third disabled. A job's log
// needs a credential and sits behind a redirect whose target refuses an Authorization header. The worker syncs a
// new repository within seconds (CI_SYNC_POLL_INTERVAL in docker-compose.e2e.yml). Nothing but E2E runs the sync's
// and the read API's SQL against Postgres, or the log download against a redirect: this spec proves them through
// the API, and github-ci-page.spec.ts through the pages.
const RUN_FAILED = 9000000001;
const RUN_RUNNING = 9000000002;
const RUN_DOCS = 9000000003;
const RUN_FORK = 9000000004;

// Same sign-in as the testUser fixture: change the temporary password first.
async function signIn(request: APIRequestContext, email: string, password: string): Promise<string> {
  const temp = await api.login(request, email, password);
  await api.changePassword(request, temp.token, password, 'E2eTestPass123!');
  return (await api.login(request, email, 'E2eTestPass123!')).token;
}

test.describe('GitHub CI', () => {
  test('copies runs, jobs and the failed log', async ({ request, testUser, testProject }) => {
    await api.withSyncedCI(request, getAdminToken(), testUser.token, testProject.key, async (repo) => {
      const scope = { project: `default/${testProject.key}` };
      const list = await api.listCIRuns(request, testUser.token, scope);
      expect(list.status).toBe(200);
      expect(list.data.map((r) => r.run_id)).toEqual([RUN_DOCS, RUN_FORK, RUN_RUNNING, RUN_FAILED]); // newest first
      const failed = list.data.find((r) => r.run_id === RUN_FAILED)!;
      expect(failed.state).toBe('failed');
      expect(failed.failed_jobs).toEqual(['test-api']);
      expect(failed.name).toBe('CI');
      expect(failed.title).toBe('Merge <b>bold</b> <script>window.__ci_xss=1</script>');
      expect(failed.repository.name).toBe(repo.name);
      expect(failed.repository.default_branch).toBe('main');
      expect(list.data.find((r) => r.run_id === RUN_RUNNING)!.state).toBe('running');

      const one = await api.getCIRun(request, testUser.token, repo.id, RUN_FAILED);
      expect(one.status).toBe(200);
      expect(one.data.jobs.map((j) => j.name).sort()).toEqual(['test-api', 'test-web']);
      const testApi = one.data.jobs.find((j) => j.name === 'test-api')!;
      expect(testApi.state).toBe('failed');
      expect(testApi.steps.map((s) => [s.name, s.state])).toEqual([
        ['Set up job', 'succeeded'],
        ['Run tests', 'failed'],
        ['Post', 'other'],
      ]);
      // Stored, so the download reached the log: the stub's storage host refuses a request with Authorization,
      // and its API route refuses one without, so the credential went to GitHub and not past the redirect.
      expect(testApi.log.state).toBe('stored');
      const excerpt = testApi.log.excerpt ?? '';
      expect(excerpt).toContain('--- FAIL: TestGate');
      expect(excerpt).toContain('go test ./...'); // ANSI escapes stripped
      expect(excerpt).not.toContain('\u001b');
      expect(excerpt).not.toContain('Set up job'); // only the failed step's window
      expect(excerpt).not.toContain('Post job cleanup');
      expect(excerpt).not.toMatch(/^\d{4}-\d{2}-\d{2}T/m); // timestamps stripped
      expect(one.data.jobs.find((j) => j.name === 'test-web')!.log.state).toBe('none');

      // Finished and successful when first copied: its jobs are never read.
      const docs = await api.getCIRun(request, testUser.token, repo.id, RUN_DOCS);
      expect(docs.status).toBe(200);
      expect(docs.data.jobs_read).toBe(false);
      expect(docs.data.jobs).toEqual([]);

      const running = await api.getCIRun(request, testUser.token, repo.id, RUN_RUNNING);
      expect(running.data.jobs_read).toBe(true);
      expect(running.data.jobs.map((j) => j.state)).toEqual(['running']);

      const sync = await request.post(`${BASE_URL}/api/v1/ci-runs/sync?project=default/${testProject.key}`, {
        headers: { Authorization: `Bearer ${testUser.token}` },
      });
      expect(sync.status()).toBe(202);
      expect(typeof (await sync.json()).data.queued).toBe('number');

      expect((await api.getCIRun(request, testUser.token, repo.id, 9000000999)).status).toBe(404);
      expect((await api.getCIRun(request, testUser.token, repo.id, 0)).status).toBe(400);
      expect((await request.get(`${BASE_URL}/api/v1/ci-runs`)).status()).toBe(401); // no Authorization header
    });
  });

  test('the gate lists active workflows on the default branch', async ({ request, testUser, testProject }) => {
    await api.withSyncedCI(request, getAdminToken(), testUser.token, testProject.key, async (repo) => {
      const { status, data } = await api.getCISummary(request, testUser.token, { project: `default/${testProject.key}` });
      expect(status).toBe(200);
      expect(data.sync_enabled).toBe(true);
      const r = data.repositories.find((x) => x.repository.id === repo.id)!;
      expect(r.sync.anonymous).toBe(false);
      expect(r.sync.error).toBeNull();
      // Workflow name order; run 2 is on feature/x, so not in the gate, and the fork's newer CI run on a branch
      // named main is left out, so CI stays failed.
      expect(r.gate.map((run) => [run.name, run.run_id])).toEqual([
        ['CI', RUN_FAILED],
        ['Docs', RUN_DOCS],
      ]);
      expect(r.gate[0].failed_jobs).toEqual(['test-api']);
      expect(r.gate[1].state).toBe('succeeded');
      // The fork's run stays in the list.
      const list = await api.listCIRuns(request, testUser.token, { project: `default/${testProject.key}` });
      expect(list.data).toHaveLength(4);
      const fork = list.data.find((run) => run.run_id === RUN_FORK)!;
      expect([fork.head_branch, fork.state, fork.event]).toEqual(['main', 'succeeded', 'pull_request']);
    });
  });

  test('filters', async ({ request, testUser, testProject }) => {
    await api.withSyncedCI(request, getAdminToken(), testUser.token, testProject.key, async (repo) => {
      const ids = async (params: api.CIParams) => {
        const res = await api.listCIRuns(request, testUser.token, { project: `default/${testProject.key}`, ...params });
        expect(res.status, JSON.stringify(params)).toBe(200);
        return res.data.map((r) => r.run_id);
      };
      expect(await ids({ state: 'running' })).toEqual([RUN_RUNNING]);
      expect(await ids({ state: 'failed' })).toEqual([RUN_FAILED]);
      expect(await ids({ branch: 'main' })).toEqual([RUN_DOCS, RUN_FORK, RUN_FAILED]);
      expect(await ids({ run_id: String(RUN_RUNNING) })).toEqual([RUN_RUNNING]);
      expect(await ids({ run_id: `${RUN_FAILED},${RUN_DOCS}` })).toEqual([RUN_DOCS, RUN_FAILED]);
      expect(await ids({ repository: repo.id, branch: 'feature/x' })).toEqual([RUN_RUNNING]);

      const page1 = await api.listCIRuns(request, testUser.token, { project: `default/${testProject.key}`, limit: '2' });
      expect(page1.data.map((r) => r.run_id)).toEqual([RUN_DOCS, RUN_FORK]);
      expect(page1.meta.has_more).toBe(true);
      const page2 = await api.listCIRuns(request, testUser.token, {
        project: `default/${testProject.key}`,
        limit: '2',
        cursor: page1.meta.cursor,
      });
      expect(page2.data.map((r) => r.run_id)).toEqual([RUN_RUNNING, RUN_FAILED]);
      expect(page2.meta.has_more).toBe(false);

      expect((await api.listCIRuns(request, testUser.token, { state: 'nope' })).status).toBe(400);
      expect((await api.listCIRuns(request, testUser.token, { repository: 'not-a-uuid' })).status).toBe(400);
    });
  });

  test('a customer and a stranger read nothing', async ({ request, testUser, testProject }) => {
    const suffix = randomUUID().slice(0, 8);
    const customer = await api.createUser(request, getAdminToken(), `e2e-ci-cust-${suffix}@test.local`, `E2E CI Customer ${suffix}`);
    const stranger = await api.createUser(request, getAdminToken(), `e2e-ci-stranger-${suffix}@test.local`, `E2E CI Stranger ${suffix}`);
    try {
      await api.addMember(request, testUser.token, testProject.key, customer.user.id, 'customer');
      await api.withSyncedCI(request, getAdminToken(), testUser.token, testProject.key, async (repo) => {
        for (const [label, email, password] of [
          ['customer', customer.user.email, customer.temporary_password],
          ['stranger', stranger.user.email, stranger.temporary_password],
        ]) {
          const token = await signIn(request, email, password);
          for (const params of [{}, { project: `default/${testProject.key}` }] as api.CIParams[]) {
            const list = await api.listCIRuns(request, token, params);
            expect(list.status, `${label} list ${JSON.stringify(params)}`).toBe(200);
            expect(list.data, `${label} list ${JSON.stringify(params)}`).toEqual([]);
            const summary = await api.getCISummary(request, token, params);
            expect(summary.status, `${label} summary ${JSON.stringify(params)}`).toBe(200);
            expect(summary.data.repositories, `${label} summary ${JSON.stringify(params)}`).toEqual([]);
          }
          expect((await api.getCIRun(request, token, repo.id, RUN_FAILED)).status, `${label} run`).toBe(404);
        }
      });
    } finally {
      await api.deactivateUser(request, getAdminToken(), customer.user.id).catch(() => {});
      await api.deactivateUser(request, getAdminToken(), stranger.user.id).catch(() => {});
    }
  });

  test('scope', async ({ request, testUser, testProject }) => {
    const other = await api.createProject(request, testUser.token, `C${randomUUID().slice(0, 4).toUpperCase()}`, `E2E CI Other ${randomUUID().slice(0, 4)}`);
    try {
      await api.withSyncedCI(request, getAdminToken(), testUser.token, testProject.key, async (repo) => {
        const mine = await api.listCIRuns(request, testUser.token, { project: `default/${testProject.key}` });
        expect(mine.data.map((r) => r.run_id)).toEqual([RUN_DOCS, RUN_FORK, RUN_RUNNING, RUN_FAILED]);
        const bare = await api.listCIRuns(request, testUser.token, { project: testProject.key });
        expect(bare.data.map((r) => r.run_id)).toEqual([RUN_DOCS, RUN_FORK, RUN_RUNNING, RUN_FAILED]);

        const theirs = await api.listCIRuns(request, testUser.token, { project: `default/${other.key}` });
        expect(theirs.status).toBe(200);
        expect(theirs.data).toEqual([]);
        const theirSummary = await api.getCISummary(request, testUser.token, { project: `default/${other.key}` });
        expect(theirSummary.data.repositories).toEqual([]);
        // A repository that is not in the scope: an empty list, and a 404 for the summary.
        expect((await api.listCIRuns(request, testUser.token, { project: `default/${other.key}`, repository: repo.id })).data).toEqual([]);
        expect((await api.getCISummary(request, testUser.token, { project: `default/${other.key}`, repository: repo.id })).status).toBe(404);

        // The whole scope of a user in both projects holds the repository once.
        const everywhere = await api.listCIRuns(request, testUser.token, {});
        expect(everywhere.data.filter((r) => r.repository.id === repo.id).map((r) => r.run_id)).toEqual([RUN_DOCS, RUN_FORK, RUN_RUNNING, RUN_FAILED]);
      });
    } finally {
      await api.deleteProject(request, testUser.token, other.key).catch(() => {});
    }
  });
});
