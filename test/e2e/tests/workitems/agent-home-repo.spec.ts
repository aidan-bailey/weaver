import { randomUUID } from 'crypto';
import { test, expect, getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';
import { addAgentBot, createWorkspaceRepo, stubSessions } from '../../lib/loom';

test.describe('Agent home repository', () => {
  test('the home repository is set, cleared, and cleared by an unassign', async ({ page, request, testUser, testProject }) => {
    const adminToken = getAdminToken();
    const repo = await createWorkspaceRepo(request, testUser, testProject);
    // A second assigned repository keeps the select on the page once the first is unassigned.
    const other = await createWorkspaceRepo(request, testUser, testProject);
    // A catalog repository the project never gets: the API refuses it as a home.
    const suffix = randomUUID().slice(0, 8);
    const unassigned = await api.createNamespaceRepository(request, adminToken, 'default', {
      url: `https://git.example.test/e2e/unassigned-${suffix}`,
      name: `unassigned-repo-${suffix}`,
    });
    try {
      await page.goto(`/d/projects/${testProject.key}/settings?tab=repositories`);
      const home = page.getByLabel('Home repository', { exact: true });
      await expect(home).toBeVisible({ timeout: 10000 });
      await expect(home).toHaveValue('');

      // Pick the repository: the choice is saved, and it is still selected after a reload.
      const saved = page.waitForResponse((r) => r.url().endsWith(`/projects/${testProject.key}/home-repository`) && r.request().method() === 'PUT');
      await home.selectOption({ label: repo.name });
      expect((await saved).status()).toBe(200);
      await expect(home).toHaveValue(repo.id);
      await page.reload();
      await expect(page.getByLabel('Home repository', { exact: true })).toHaveValue(repo.id, { timeout: 10000 });

      // None clears it.
      const cleared = page.waitForResponse((r) => r.url().endsWith(`/projects/${testProject.key}/home-repository`) && r.request().method() === 'PUT');
      await page.getByLabel('Home repository', { exact: true }).selectOption({ label: 'None' });
      expect((await cleared).status()).toBe(200);
      await page.reload();
      await expect(page.getByLabel('Home repository', { exact: true })).toHaveValue('', { timeout: 10000 });

      // Set it again, then unassign the repository: the select shows None without a reload.
      const again = page.waitForResponse((r) => r.url().endsWith(`/projects/${testProject.key}/home-repository`) && r.request().method() === 'PUT');
      await page.getByLabel('Home repository', { exact: true }).selectOption({ label: repo.name });
      expect((await again).status()).toBe(200);
      await expect(page.getByLabel('Home repository', { exact: true })).toHaveValue(repo.id);
      const row = page.getByRole('listitem').filter({ hasText: repo.name });
      await row.getByRole('button', { name: 'Unassign', exact: true }).click();
      await expect(row).toHaveCount(0, { timeout: 10000 });
      await expect(page.getByLabel('Home repository', { exact: true })).toHaveValue('', { timeout: 10000 });
      await expect(page.getByLabel('Home repository', { exact: true }).locator('option')).toHaveText(['None', other.name]);

      // A repository the project does not have can't be its home.
      const refused = await api.setProjectHomeRepository(request, testUser.token, testProject.key, unassigned.id);
      expect(refused).toEqual({ status: 422, errorKey: 'project_home_repo_not_assigned' });
    } finally {
      await api.deleteNamespaceRepository(request, adminToken, 'default', unassigned.id);
      await api.deleteNamespaceRepository(request, adminToken, 'default', repo.id);
      await api.deleteNamespaceRepository(request, adminToken, 'default', other.id);
    }
  });

  // An item with no repository, one with two, the repositories they link, and the project's home repository.
  async function setUpHomeItems(
    request: Parameters<typeof createWorkspaceRepo>[0],
    testUser: Parameters<typeof createWorkspaceRepo>[1],
    project: { key: string },
  ) {
    await addAgentBot(request, testUser, project);
    const home = await createWorkspaceRepo(request, testUser, project);
    const first = await createWorkspaceRepo(request, testUser, project);
    const second = await createWorkspaceRepo(request, testUser, project);
    const newItem = async (title: string, repository_ids: string[]) => {
      const item = await api.createWorkItem(request, testUser.token, project.key, { title, type: 'task', repository_ids, assignee_id: testUser.id });
      return { item, displayId: `${project.key}-${item.item_number}` };
    };
    const none = await newItem('No repository', []);
    const two = await newItem('Two repositories', [first.id, second.id]);
    return { home, first, second, none, two };
  }

  test('a hand start runs in the home repository on items with no repository and with two', async ({ page, request, testUser, testProject }) => {
    const { home, first, second, none, two } = await setUpHomeItems(request, testUser, testProject);
    const adminToken = getAdminToken();
    try {
      expect((await api.setProjectHomeRepository(request, testUser.token, testProject.key, home.id)).status).toBe(200);
      const runsIn = `Runs in ${home.name}, the project's home repository.`;

      // No repository: the dialog names the home repository, offers no split, and the start runs there.
      await page.goto(`/d/projects/${testProject.key}/items/${none.item.item_number}`);
      await page.getByRole('button', { name: 'Start agent', exact: true }).first().click();
      let dialog = page.getByRole('dialog');
      await expect(dialog.getByText(runsIn, { exact: true })).toBeVisible();
      await expect(dialog.getByRole('combobox', { name: 'Repository', exact: true })).toHaveCount(0);
      await expect(dialog.getByRole('button', { name: /^Split into/ })).toHaveCount(0);
      const [started] = await Promise.all([
        page.waitForRequest((r) => r.method() === 'POST' && new URL(r.url()).pathname.endsWith('/agent-session')),
        dialog.getByRole('button', { name: 'Start agent', exact: true }).click(),
      ]);
      // The start names the repository the dialog showed.
      expect(started.postDataJSON().source_repository_id).toBe(home.id);
      await expect(dialog).not.toBeVisible({ timeout: 15000 });

      // Two repositories: the dialog lists both, offers the split, and the start runs in the home repository.
      await page.goto(`/d/projects/${testProject.key}/items/${two.item.item_number}`);
      await page.getByRole('button', { name: 'Start agent', exact: true }).first().click();
      dialog = page.getByRole('dialog');
      await expect(dialog.getByText(runsIn, { exact: true })).toBeVisible();
      await expect(dialog.getByText('This item is linked to 2 repositories:', { exact: true })).toBeVisible();
      await expect(dialog.getByRole('listitem').filter({ hasText: first.name })).toHaveCount(1);
      await expect(dialog.getByRole('listitem').filter({ hasText: second.name })).toHaveCount(1);
      await expect(dialog.getByRole('button', { name: 'Split into 2 items', exact: true })).toBeVisible();
      await dialog.getByRole('button', { name: 'Start agent', exact: true }).click();
      await expect(dialog).not.toBeVisible({ timeout: 15000 });

      const sessions = await stubSessions(request);
      const sentNone = sessions.find((x) => x.created.title.startsWith(`[${none.displayId}]`));
      const sentTwo = sessions.find((x) => x.created.title.startsWith(`[${two.displayId}]`));
      expect(sentNone).toBeTruthy();
      expect(sentTwo).toBeTruthy();
      for (const sent of [sentNone!, sentTwo!]) {
        expect(sent.created.prompt).toContain("the project's home repository");
        expect(sent.created.prompt).toContain(home.name);
      }
      expect(sentNone!.created.prompt).toContain('linked to no repository');
      expect(sentTwo!.created.prompt).toContain('linked to 2 repositories');
      expect(sentTwo!.created.prompt).toContain(first.name);
      expect(sentTwo!.created.prompt).toContain(second.name);
    } finally {
      for (const r of [home, first, second]) await api.deleteNamespaceRepository(request, adminToken, 'default', r.id);
    }
  });

  test('with no home repository both items are refused as today', async ({ page, request, testUser, testProject }) => {
    const { home, first, second, none, two } = await setUpHomeItems(request, testUser, testProject);
    const adminToken = getAdminToken();
    try {
      await page.goto(`/d/projects/${testProject.key}/items/${none.item.item_number}`);
      await page.getByRole('button', { name: 'Start agent', exact: true }).first().click();
      let dialog = page.getByRole('dialog');
      await expect(dialog.getByText('Link a repository that has a loom workspace to this item first.', { exact: true })).toBeVisible();
      await expect(dialog.getByRole('button', { name: 'Start agent', exact: true })).toBeDisabled();
      await dialog.getByRole('button', { name: 'Cancel', exact: true }).click();

      await page.goto(`/d/projects/${testProject.key}/items/${two.item.item_number}`);
      await page.getByRole('button', { name: 'Start agent', exact: true }).first().click();
      dialog = page.getByRole('dialog');
      await expect(dialog.getByText('An agent works in one repository, and this item is linked to 2:', { exact: true })).toBeVisible();
      await expect(dialog.getByRole('button', { name: 'Split into 2 items', exact: true })).toBeVisible();
      await expect(dialog.getByRole('button', { name: 'Start agent', exact: true })).toHaveCount(0);
    } finally {
      for (const r of [home, first, second]) await api.deleteNamespaceRepository(request, adminToken, 'default', r.id);
    }
  });

  test('a home repository changed while the dialog is open refuses the start', async ({ page, request, testUser, testProject }) => {
    const { home, first, second, none } = await setUpHomeItems(request, testUser, testProject);
    const adminToken = getAdminToken();
    try {
      expect((await api.setProjectHomeRepository(request, testUser.token, testProject.key, home.id)).status).toBe(200);
      await page.goto(`/d/projects/${testProject.key}/items/${none.item.item_number}`);
      await page.getByRole('button', { name: 'Start agent', exact: true }).first().click();
      const dialog = page.getByRole('dialog');
      await expect(dialog.getByText(`Runs in ${home.name}, the project's home repository.`, { exact: true })).toBeVisible();

      // The home repository moves under the open dialog: the start is refused, not run somewhere the dialog didn't show.
      expect((await api.setProjectHomeRepository(request, testUser.token, testProject.key, first.id)).status).toBe(200);
      await dialog.getByRole('button', { name: 'Start agent', exact: true }).click();
      await expect(dialog.getByText("The repository this session would run in has changed. Close this dialog and start again.", { exact: true })).toBeVisible();
      expect((await stubSessions(request)).some((x) => x.created.title.startsWith(`[${none.displayId}]`))).toBe(false);
    } finally {
      for (const r of [home, first, second]) await api.deleteNamespaceRepository(request, adminToken, 'default', r.id);
    }
  });
});
