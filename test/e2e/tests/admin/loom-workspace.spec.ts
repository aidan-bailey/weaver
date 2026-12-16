import { randomUUID } from 'crypto';
import type { APIRequestContext, Locator, Page } from '@playwright/test';
import { test as base, expect, getAdminToken, type TestUser } from '../../lib/fixtures';
import * as api from '../../lib/api';
import { addAgentBot, addStubWorkspace, scriptStubSetup, stubWeaver, stubWorkspaceCalls } from '../../lib/loom';

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';

// The default namespace's catalog is an admin page, so this spec runs as the system admin.
const test = base.extend({
  storageState: async ({}, use) => {
    const state = {
      cookies: [],
      origins: [{ origin: BASE_URL, localStorage: [{ name: 'weaver_token', value: getAdminToken() }] }],
    };
    await use(state as any);
  },
});

// A repository `weaver-e2e/<name>` is mirrored from the GitHub stub (as in tests/projects/repo-git-hosting.spec.ts), so
// its hosted copy syncs, which the worker's loom.workspaces task and the move onto Weaver both wait for. Every test makes
// its own, with a name no other test shares. The worker asks loom every 30 s (a clone it started again after another
// 30 s), so the waits on a clone are minutes, not seconds.
const CLONE_WAIT_MS = 180000;

async function createHostedRepo(request: APIRequestContext) {
  const name = `loomws-${randomUUID().slice(0, 8)}`;
  return api.createNamespaceRepository(request, getAdminToken(), 'default', { url: `weaver-e2e/${name}`, name });
}

/**
 * Makes the Loom Agent a member of the project and assigns the repository to it: the worker may then ask loom for a clone.
 * It first waits until Weaver has given the stub its connection (PUT /api/v1/weaver), which the API retries every 30 s
 * until the Loom Agent's user exists: loom answers a clone request before that with `loom has no Weaver connection`,
 * which the worker records as a failure to retry in ten minutes.
 */
async function useInProject(request: APIRequestContext, testUser: TestUser, project: { key: string }, repoId: string) {
  await addAgentBot(request, testUser, project);
  await expect.poll(async () => (await stubWeaver(request)).api_key, { timeout: 90000, intervals: [1000] }).toMatch(/^wvk_/);
  await api.assignProjectRepository(request, testUser.token, project.key, repoId);
}

/**
 * Removes the project a test made. The admin Directory lists every project of the instance by name, 20 to a page, and
 * specs that run after this one look for their own project in it: leaving seven projects behind pushed one off its first page.
 */
async function removeProject(request: APIRequestContext, projectKey: string) {
  await api.deleteProject(request, getAdminToken(), projectKey).catch(() => undefined);
}

async function workspaceOf(request: APIRequestContext, repoId: string): Promise<string | null> {
  const repos = await api.listNamespaceRepositories(request, getAdminToken(), 'default');
  return repos.find((r) => r.id === repoId)?.loom_workspace ?? null;
}

async function waitForMirror(request: APIRequestContext, repoId: string) {
  await expect
    .poll(
      async () => {
        const res = await request.get(`${BASE_URL}/api/v1/namespaces/default/repositories`, {
          headers: { Authorization: `Bearer ${getAdminToken()}` },
        });
        const repo = (await res.json()).data.find((r: { id: string }) => r.id === repoId);
        return repo?.mirror?.status;
      },
      { timeout: 60000 },
    )
    .toBe('ok');
}

/** Opens the catalog's edit dialog of the repository. */
async function openEditDialog(page: Page, name: string): Promise<{ dialog: Locator; panel: Locator; select: Locator }> {
  const row = page.getByRole('listitem').filter({ hasText: name });
  await row.getByRole('button', { name: 'Edit', exact: true }).click();
  const dialog = page.getByRole('dialog');
  return {
    dialog,
    panel: dialog.getByTestId('repo-loom-state'),
    select: dialog.getByLabel('Loom workspace', { exact: true }),
  };
}

const save = async (dialog: Locator) => {
  await dialog.getByRole('button', { name: 'Save', exact: true }).click();
  await expect(dialog).not.toBeVisible({ timeout: 10000 });
};

test.describe('Loom workspaces cloned from Weaver (admin)', () => {
  test('a new repository gets its loom workspace by itself', async ({ request, testUser, testProject }) => {
    test.setTimeout(300000);
    const repo = await createHostedRepo(request);
    try {
      await useInProject(request, testUser, testProject, repo.id);
      const expected = `e2e-${repo.id.slice(0, 8)}`;
      await expect.poll(() => workspaceOf(request, repo.id), { timeout: CLONE_WAIT_MS }).toBe(expected);

      const calls = (await stubWorkspaceCalls(request)).filter((c) => c.route === 'workspace' && c.repository_id === repo.id);
      expect(calls.length).toBeGreaterThan(0);
      expect(calls.some((c) => c.body?.retry === false)).toBe(true);

      const state = await api.getRepositoryLoomState(request, getAdminToken(), 'default', repo.id);
      expect(state.workspace).toBe(expected);
      expect(state.origin).toBe('weaver');
      expect(state.setup.state).toBeNull();
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
      await removeProject(request, testProject.key);
    }
  });

  test('the edit dialog keeps a workspace that arrived while it was open', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(330000);
    const repo = await createHostedRepo(request);
    try {
      await useInProject(request, testUser, testProject, repo.id);
      await page.goto('/admin/repositories');
      const { dialog, panel, select } = await openEditDialog(page, repo.name);
      await expect(panel.getByText(/Loom clones it once Weaver's copy has synced\.|Cloning from Weaver…/)).toBeVisible({
        timeout: 30000,
      });

      // The dialog polls while the set-up is under way: the workspace arrives without a reload.
      await expect(panel.getByText('Pushes to', { exact: true })).toBeVisible({ timeout: CLONE_WAIT_MS });
      await expect(panel.getByText('Weaver', { exact: true })).toBeVisible();
      const expected = `e2e-${repo.id.slice(0, 8)}`;
      await expect(select).toHaveValue(expected);

      await save(dialog);
      expect(await workspaceOf(request, repo.id)).toBe(expected);
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
      await removeProject(request, testProject.key);
    }
  });

  test('a workspace is moved onto Weaver and back', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(240000);
    const workspace = `moved-${randomUUID().slice(0, 8)}`;
    await addStubWorkspace(request, workspace, 'other');
    const repo = await createHostedRepo(request);
    try {
      await api.updateNamespaceRepository(request, getAdminToken(), 'default', repo.id, { loom_workspace: workspace });
      await useInProject(request, testUser, testProject, repo.id);
      await waitForMirror(request, repo.id);

      await page.goto('/admin/repositories');
      const { panel } = await openEditDialog(page, repo.name);
      await expect(panel.getByText('Pushes to', { exact: true })).toBeVisible({ timeout: 15000 });
      await expect(panel.getByText('GitHub', { exact: true })).toBeVisible();

      await panel.getByRole('button', { name: 'Move onto Weaver', exact: true }).click();
      await expect(panel.getByText(/Sessions will push to Weaver's copy, and so will a git push you run in that checkout\./)).toBeVisible();
      await panel.getByRole('button', { name: 'Move', exact: true }).click();
      await expect(panel.getByText('Weaver', { exact: true })).toBeVisible({ timeout: 15000 });
      await expect(panel.getByText('GitHub is kept in the checkout as the remote "github".')).toBeVisible();

      await panel.getByRole('button', { name: 'Move back to GitHub', exact: true }).click();
      await expect(panel.getByText('Sessions will push to GitHub again, each from its next commit.')).toBeVisible();
      await panel.getByRole('button', { name: 'Move', exact: true }).click();
      await expect(panel.getByText('GitHub', { exact: true })).toBeVisible({ timeout: 15000 });
      await expect(panel.getByText('Weaver', { exact: true })).toHaveCount(0);

      const moves = (await stubWorkspaceCalls(request)).filter((c) => c.route === 'origin' && c.repository_id === repo.id);
      expect(moves.map((c) => c.body)).toEqual([
        { workspace, target: 'weaver' },
        { workspace, target: 'github' },
      ]);
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
      await removeProject(request, testProject.key);
    }
  });

  test("a refused move shows loom's reason", async ({ page, request, testUser, testProject }) => {
    test.setTimeout(240000);
    const workspace = `refused-${randomUUID().slice(0, 8)}`;
    const reason = 'the dry-run push to Weaver was refused';
    await addStubWorkspace(request, workspace, 'other');
    const repo = await createHostedRepo(request);
    try {
      await scriptStubSetup(request, repo.id, { moveRefuse: reason });
      await api.updateNamespaceRepository(request, getAdminToken(), 'default', repo.id, { loom_workspace: workspace });
      await useInProject(request, testUser, testProject, repo.id);
      await waitForMirror(request, repo.id);

      await page.goto('/admin/repositories');
      const { panel } = await openEditDialog(page, repo.name);
      await expect(panel.getByText('GitHub', { exact: true })).toBeVisible({ timeout: 15000 });
      await panel.getByRole('button', { name: 'Move onto Weaver', exact: true }).click();
      await panel.getByRole('button', { name: 'Move', exact: true }).click();

      await expect(panel.getByText(reason)).toBeVisible({ timeout: 15000 });
      await expect(panel.getByText('GitHub', { exact: true })).toBeVisible();
      await expect(panel.getByText('Weaver', { exact: true })).toHaveCount(0);
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
      await removeProject(request, testProject.key);
    }
  });

  test('a move loom did not confirm shows the state it left', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(240000);
    const workspace = `unconfirmed-${randomUUID().slice(0, 8)}`;
    await addStubWorkspace(request, workspace, 'other');
    const repo = await createHostedRepo(request);
    try {
      // The stub makes the move, then answers 503 as loom does when the call runs out of time.
      await scriptStubSetup(request, repo.id, { moveUnconfirmed: true });
      await api.updateNamespaceRepository(request, getAdminToken(), 'default', repo.id, { loom_workspace: workspace });
      await useInProject(request, testUser, testProject, repo.id);
      await waitForMirror(request, repo.id);

      await page.goto('/admin/repositories');
      const { panel } = await openEditDialog(page, repo.name);
      await expect(panel.getByText('GitHub', { exact: true })).toBeVisible({ timeout: 15000 });
      await panel.getByRole('button', { name: 'Move onto Weaver', exact: true }).click();
      await panel.getByRole('button', { name: 'Move', exact: true }).click();

      // The panel reads the state again without the dialog being reopened: it shows the move that did happen.
      await expect(panel.getByText("Loom didn't confirm the move. It may still be running; check again in a minute.")).toBeVisible({
        timeout: 15000,
      });
      await expect(panel.getByText('Weaver', { exact: true })).toBeVisible({ timeout: 15000 });
      await expect(panel.getByRole('button', { name: 'Move back to GitHub', exact: true })).toBeVisible();
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
      await removeProject(request, testProject.key);
    }
  });

  test('a failed clone shows its reason and Try again retries it', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(480000);
    const repo = await createHostedRepo(request);
    try {
      await scriptStubSetup(request, repo.id, { fail: 'the clone timed out' });
      // The worker asks loom only once the copy has synced, and only for a repository a project uses.
      await useInProject(request, testUser, testProject, repo.id);

      await page.goto('/admin/repositories');
      const { panel } = await openEditDialog(page, repo.name);
      await expect(panel.getByText('Loom could not set it up: the clone timed out')).toBeVisible({ timeout: CLONE_WAIT_MS });

      await panel.getByRole('button', { name: 'Try again', exact: true }).click();
      // Try again asks at once, and the clone it starts takes one more pass.
      await expect
        .poll(async () => (await stubWorkspaceCalls(request)).some((c) => c.route === 'workspace' && c.repository_id === repo.id && c.body?.retry === true), {
          timeout: 90000,
        })
        .toBe(true);
      await expect.poll(() => workspaceOf(request, repo.id), { timeout: 90000 }).toBe(`e2e-${repo.id.slice(0, 8)}`);
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
      await removeProject(request, testProject.key);
    }
  });

  test('a workspace picked by hand survives reopening the dialog', async ({ page, request }) => {
    test.setTimeout(180000);
    const first = `picked-a-${randomUUID().slice(0, 8)}`;
    const second = `picked-b-${randomUUID().slice(0, 8)}`;
    await addStubWorkspace(request, first, 'other');
    await addStubWorkspace(request, second, 'other');
    const name = `loomws-${randomUUID().slice(0, 8)}`;
    // Not hosted and in no project: nothing sets this one up, so only the hand-picked workspace is in play.
    const repo = await api.createNamespaceRepository(request, getAdminToken(), 'default', {
      url: `https://git.example.test/e2e/${name}`,
      name,
    });
    try {
      await api.updateNamespaceRepository(request, getAdminToken(), 'default', repo.id, { loom_workspace: first });
      await page.goto('/admin/repositories');

      // Pick the second workspace and save.
      let opened = await openEditDialog(page, name);
      await expect(opened.panel.getByText('Pushes to', { exact: true })).toBeVisible({ timeout: 15000 });
      await expect(opened.select).toHaveValue(first);
      await opened.select.selectOption(second);
      await save(opened.dialog);
      expect(await workspaceOf(request, repo.id)).toBe(second);

      // Reopen: the panel shows only once its read answers, and the select holds the pick, not the first workspace.
      opened = await openEditDialog(page, name);
      await expect(opened.panel.getByText('Pushes to', { exact: true })).toBeVisible({ timeout: 15000 });
      await expect(opened.select).toHaveValue(second);
      await save(opened.dialog);
      expect(await workspaceOf(request, repo.id)).toBe(second);

      // Reopen with the dialog's one read of the loom state failing: an error line, the select keeps the pick, and saving
      // keeps it too.
      const message = 'the loom state could not be read';
      const route = '**/api/v1/namespaces/*/repositories/*/loom';
      await page.route(route, (r) => r.fulfill({ status: 500, contentType: 'application/json', body: JSON.stringify({ error: { code: 'internal_error', message } }) }), { times: 1 });
      opened = await openEditDialog(page, name);
      await expect(opened.dialog.getByText(message)).toBeVisible({ timeout: 15000 });
      await expect(opened.panel).toHaveCount(0);
      await expect(opened.select).toHaveValue(second);
      await save(opened.dialog);
      expect(await workspaceOf(request, repo.id)).toBe(second);
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });
});
