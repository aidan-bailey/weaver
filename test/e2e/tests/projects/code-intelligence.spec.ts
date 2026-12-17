import { test, expect, getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';
import { clearSerenaRepo, setSerenaRepo } from '../../lib/serena';
import { randomUUID } from 'crypto';

type APIRequestContext = import('@playwright/test').APIRequestContext;

// A repository of the test's own (the chromium project runs fully parallel, and the stub's settings are per
// repository id), mirrored from the GitHub stub's git fixture as in repo-code.spec.ts, with the switch on and the
// stub's Serena ready at main's commit.
async function withSymbolRepo(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  body: (repo: { id: string; commit: string }) => Promise<void>,
) {
  const name = `symbols-${randomUUID().slice(0, 8)}`;
  const repo = await api.createNamespaceRepository(request, getAdminToken(), 'default', {
    url: `weaver-e2e/${name}`,
    name,
  });
  try {
    await api.assignProjectRepository(request, token, projectKey, repo.id);
    await expect.poll(() => api.mirrorStatus(request, getAdminToken(), repo.id), { timeout: 30000 }).toBe('ok');
    await api.updateNamespaceRepository(request, getAdminToken(), 'default', repo.id, { code_intelligence: true });
    const branches = await api.codeGet(request, token, repo.id, 'branches');
    expect(branches.status()).toBe(200);
    const commit = (await branches.json()).data.branches.find((b: { name: string }) => b.name === 'main').commit;
    await setSerenaRepo(request, repo.id, { state: 'ready', commit });
    await body({ id: repo.id, commit });
  } finally {
    await clearSerenaRepo(request, repo.id).catch(() => {});
    await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
  }
}

// The API reads Serena through the stub (test/e2e/stubs/serena/server.mjs), whose answers are recordings of Serena
// 2.1.0 for a Go repository; the mirror (the GitHub stub's git fixture: src/hello.go on main) decides which paths exist.
test.describe('Code intelligence', () => {
  test('a project member reads symbols through the API', async ({ request, testUser, testProject }) => {
    await withSymbolRepo(request, testUser.token, testProject.key, async ({ id, commit }) => {
      const overview = await api.codeGet(request, testUser.token, id, 'symbols?path=src/hello.go');
      expect(overview.status()).toBe(200);
      const overviewBody = (await overview.json()).data;
      expect(overviewBody.commit).toBe(commit);
      expect(overviewBody.ref).toBe('main');
      expect(overviewBody.path).toBe('src/hello.go');
      expect(overviewBody.symbols[0]).toMatchObject({ name: 'Shape', start_line: 7 });

      const find = await api.codeGet(request, testUser.token, id, 'symbols/find?name=Total&body=true');
      expect(find.status()).toBe(200);
      const findBody = (await find.json()).data;
      expect(findBody.commit).toBe(commit);
      expect(findBody.symbols[0].body).toContain('func Total');

      const refs = await api.codeGet(request, testUser.token, id, 'symbols/references?name=Circle&path=src/hello.go');
      expect(refs.status()).toBe(200);
      const refsBody = (await refs.json()).data;
      expect(refsBody.commit).toBe(commit);
      expect(refsBody.references).toHaveLength(3);
    });
  });

  test('refusals carry their keys', async ({ request, testUser, testProject }) => {
    const suffix = randomUUID().slice(0, 8);
    // Made inside the try, so a failure making the second still deactivates the first.
    let customer: Awaited<ReturnType<typeof api.createUser>> | undefined;
    let stranger: Awaited<ReturnType<typeof api.createUser>> | undefined;
    try {
      customer = await api.createUser(request, getAdminToken(), `e2e-cust-${suffix}@test.local`, `E2E Customer ${suffix}`);
      stranger = await api.createUser(request, getAdminToken(), `e2e-stranger-${suffix}@test.local`, `E2E Stranger ${suffix}`);
      await withSymbolRepo(request, testUser.token, testProject.key, async ({ id, commit }) => {
        const refused = async (route: string, status: number, key: string) => {
          const res = await api.codeGet(request, testUser.token, id, route);
          expect(res.status(), route).toBe(status);
          const err = (await res.json()).error;
          expect(err.error_key, route).toBe(key);
          return { res, err };
        };

        // The switch off.
        await api.updateNamespaceRepository(request, getAdminToken(), 'default', id, { code_intelligence: false });
        await refused('symbols?path=src/hello.go', 409, 'code_intelligence_off');
        await api.updateNamespaceRepository(request, getAdminToken(), 'default', id, { code_intelligence: true });

        // Not ready, with its state and when to come back.
        await setSerenaRepo(request, id, { state: 'starting', commit });
        const starting = await refused('symbols?path=src/hello.go', 409, 'code_intelligence_not_ready');
        expect(starting.err.params.state).toBe('starting');
        expect(starting.res.headers()['retry-after']).toBe('30');

        // The supervisor does not list it.
        await clearSerenaRepo(request, id);
        const unlisted = await refused('symbols?path=src/hello.go', 409, 'code_intelligence_not_ready');
        expect(unlisted.err.params.state).toBe('not_listed');

        await setSerenaRepo(request, id, { state: 'unsupported', commit });
        await refused('symbols?path=src/hello.go', 409, 'code_intelligence_unsupported');

        // Ready again: what Serena says about a name, and what the mirror says about a path.
        await setSerenaRepo(request, id, { state: 'ready', commit });
        await refused('symbols/references?name=Nope&path=src/hello.go', 404, 'symbol_not_found');
        await refused('symbols?path=src', 400, 'path_not_a_file');

        // A customer and a stranger cannot see the repository at all: the answer is the bare not-found a missing
        // repository gets, with no key that would tell the two apart, for URLs that answer the member.
        const routes = ['symbols?path=src/hello.go', 'symbols/find?name=Total', 'symbols/references?name=Circle&path=src/hello.go'];
        for (const route of routes) {
          expect((await api.codeGet(request, testUser.token, id, route)).status(), `member ${route}`).toBe(200);
        }
        await api.addMember(request, testUser.token, testProject.key, customer.user.id, 'customer');
        for (const [label, email, password] of [
          ['customer', customer.user.email, customer.temporary_password],
          ['stranger', stranger.user.email, stranger.temporary_password],
        ]) {
          // Same sign-in as the testUser fixture: change the temporary password first.
          const temp = await api.login(request, email, password);
          await api.changePassword(request, temp.token, password, 'E2eTestPass123!');
          const { token } = await api.login(request, email, 'E2eTestPass123!');
          for (const route of routes) {
            const res = await api.codeGet(request, token, id, route);
            expect(res.status(), `${label} ${route}`).toBe(404);
            const err = (await res.json()).error;
            expect(err.message, `${label} ${route}`).toBe('repository not found');
            expect(err.error_key, `${label} ${route}`).toBeUndefined();
          }
        }
      });
    } finally {
      for (const made of [customer, stranger]) {
        if (made) await api.deactivateUser(request, getAdminToken(), made.user.id).catch(() => {});
      }
    }
  });

  test('a slow query holds the repository', async ({ request, testUser, testProject }) => {
    // The first call is held 15 s by the stub, past the API's 10 s deadline, and the repository stays held until
    // it ends. Worst case: 30 s mirror wait + ~10 s first call + 30 s final poll, so 90 s.
    test.setTimeout(90_000);
    await withSymbolRepo(request, testUser.token, testProject.key, async ({ id, commit }) => {
      await setSerenaRepo(request, id, { state: 'ready', commit, delay_ms: 15_000 });
      const route = 'symbols/find?name=Total';

      const first = await api.codeGet(request, testUser.token, id, route);
      expect(first.status(), 'first').toBe(503);
      expect((await first.json()).error.error_key, 'first').toBe('code_intelligence_warming');

      // A second call that ran fresh would be held by the stub too and end 503 warming at its own 10 s deadline, so
      // the key proves nothing: only the time does. The held repository answers at once.
      const started = Date.now();
      const second = await api.codeGet(request, testUser.token, id, route);
      const took = Date.now() - started;
      expect(second.status(), 'second').toBe(503);
      expect((await second.json()).error.error_key, 'second').toBe('code_intelligence_warming');
      expect(took, 'the held repository answers at once, not after the 10 s deadline').toBeLessThan(3_000);

      // delay_ms holds every tool call, so a later call would be held too.
      await setSerenaRepo(request, id, { state: 'ready', commit, delay_ms: 0 });
      await expect
        .poll(async () => (await api.codeGet(request, testUser.token, id, route)).status(), { timeout: 30_000 })
        .toBe(200);
    });
  });
});
