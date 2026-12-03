import { test, expect, getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';
import { randomUUID } from 'crypto';

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';

type APIRequestContext = import('@playwright/test').APIRequestContext;

async function mirrorStatus(request: APIRequestContext, id: string): Promise<string> {
  const res = await request.get(`${BASE_URL}/api/v1/namespaces/default/repositories`, {
    headers: { Authorization: `Bearer ${getAdminToken()}` },
  });
  const body = await res.json();
  return body.data.find((r: { id: string }) => r.id === id).mirror.status;
}

function codeGet(request: APIRequestContext, token: string, repoId: string, route: string) {
  return request.get(`${BASE_URL}/api/v1/repositories/${repoId}/${route}`, {
    headers: { Authorization: `Bearer ${token}` },
  });
}

// The E2E worker's /etc/gitconfig rewrites weaver-e2e/<name> to the GitHub
// stub's git fixture (branches main and feature, tag v1; README.md ("mirrored
// by Weaver"), src/hello.go and docs/guide.md only on main). The API reads the
// worker's mirror volume read-only.
test.describe('Repository code', () => {
  test('a project member reads the mirrored repository through the API', async ({ request, testUser, testProject }) => {
    const name = `code-${randomUUID().slice(0, 8)}`;
    const repo = await api.createNamespaceRepository(request, getAdminToken(), 'default', {
      url: `weaver-e2e/${name}`,
      name,
    });
    try {
      await api.assignProjectRepository(request, testUser.token, testProject.key, repo.id);
      await expect.poll(() => mirrorStatus(request, repo.id), { timeout: 30000 }).toBe('ok');

      // testUser only owns a project in the default namespace; project
      // creation does not make them a namespace member, so this exercises the
      // project-membership arm of the visibility check. Pin that premise: the
      // catalog listing needs namespace membership and answers a non-member 404.
      const catalog = await request.get(`${BASE_URL}/api/v1/namespaces/default/repositories`, {
        headers: { Authorization: `Bearer ${testUser.token}` },
      });
      expect(catalog.status()).toBe(404);

      const branches = await codeGet(request, testUser.token, repo.id, 'branches');
      expect(branches.status()).toBe(200);
      const branchesBody = (await branches.json()).data;
      expect(branchesBody.default_branch).toBe('main');
      expect(branchesBody.branches.map((b: { name: string }) => b.name).sort()).toEqual(['feature', 'main']);
      expect(branchesBody.tags.map((t: { name: string }) => t.name)).toEqual(['v1']);
      expect(branchesBody.synced_at).toEqual(expect.any(String));

      const file = await codeGet(request, testUser.token, repo.id, 'file?path=README.md');
      expect(file.status()).toBe(200);
      const fileBody = (await file.json()).data;
      expect(fileBody.content).toBe('mirrored by Weaver\n\nSee [the source](src).\n');
      expect(fileBody.ref).toBe('main');

      const search = await codeGet(request, testUser.token, repo.id, 'search?q=mirrored');
      expect(search.status()).toBe(200);
      const matches = (await search.json()).data.matches;
      expect(matches).toHaveLength(1);
      expect(matches[0]).toMatchObject({ path: 'README.md', line: 1 });

      // README.md exists only on main.
      const onFeature = await codeGet(request, testUser.token, repo.id, 'file?path=README.md&ref=feature');
      expect(onFeature.status()).toBe(404);
      expect((await onFeature.json()).error.error_key).toBe('path_not_found');
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });

  test('a customer and a stranger cannot see the repository', async ({ request, testUser, testProject }) => {
    const name = `code-${randomUUID().slice(0, 8)}`;
    const repo = await api.createNamespaceRepository(request, getAdminToken(), 'default', {
      url: `weaver-e2e/${name}`,
      name,
    });
    const suffix = randomUUID().slice(0, 8);
    const customer = await api.createUser(request, getAdminToken(), `e2e-cust-${suffix}@test.local`, `E2E Customer ${suffix}`);
    const stranger = await api.createUser(request, getAdminToken(), `e2e-stranger-${suffix}@test.local`, `E2E Stranger ${suffix}`);
    try {
      await api.assignProjectRepository(request, testUser.token, testProject.key, repo.id);
      await expect.poll(() => mirrorStatus(request, repo.id), { timeout: 30000 }).toBe('ok');
      await api.addMember(request, testUser.token, testProject.key, customer.user.id, 'customer');

      for (const [label, email, password] of [
        ['customer', customer.user.email, customer.temporary_password],
        ['stranger', stranger.user.email, stranger.temporary_password],
      ]) {
        // Same sign-in as the testUser fixture: change the temporary password first.
        const temp = await api.login(request, email, password);
        await api.changePassword(request, temp.token, password, 'E2eTestPass123!');
        const { token } = await api.login(request, email, 'E2eTestPass123!');
        const res = await codeGet(request, token, repo.id, 'file?path=README.md');
        expect(res.status(), label).toBe(404);
      }
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
      await api.deactivateUser(request, getAdminToken(), customer.user.id).catch(() => {});
      await api.deactivateUser(request, getAdminToken(), stranger.user.id).catch(() => {});
    }
  });
});
