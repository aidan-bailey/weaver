import { test as base, expect, getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';

base.describe.configure({ mode: 'serial' });

// The namespace's owner is the admin, who manages its variables and its project's.
const test = base.extend({
  storageState: async ({}, use) => {
    await use({
      cookies: [],
      origins: [
        {
          origin: process.env.BASE_URL || 'http://localhost:5173',
          localStorage: [{ name: 'weaver_token', value: getAdminToken() }],
        },
      ],
    } as any);
  },
});

function uniqueSuffix() {
  return `${Date.now().toString(36)}${Math.random().toString(36).slice(2, 5)}`;
}

/** Fills and saves the Add variable dialog. */
async function addVariable(page: import('@playwright/test').Page, name: string, value: string, secret: boolean) {
  await page.getByRole('button', { name: 'Add variable', exact: true }).click();
  const dialog = page.getByRole('dialog');
  await expect(dialog.getByRole('heading', { name: 'Add variable', exact: true })).toBeVisible();
  await dialog.getByRole('textbox', { name: 'Name', exact: true }).fill(name);
  // Secret is on by default.
  const toggle = dialog.getByRole('switch', { name: 'Secret', exact: true });
  await expect(toggle).toBeChecked();
  if (!secret) await toggle.click();
  await dialog.getByLabel('Value', { exact: true }).fill(value);
  return dialog;
}

test.describe('Agent environment in settings', () => {
  test.beforeEach(async ({ request }) => {
    await api.enableNamespaces(request, getAdminToken());
  });

  test("a namespace's variables: a secret and a plain one, masked after reload, edited and deleted", async ({ page, request }) => {
    const adminToken = getAdminToken();
    const suffix = uniqueSuffix();
    const slug = `ns-env-${suffix}`;
    const secretValue = `s3cret-${suffix}`;
    await api.createNamespace(request, adminToken, slug, 'Env NS');
    try {
      await page.goto(`/${slug}/settings?tab=agentEnv`);
      await expect(page.getByRole('heading', { name: 'Variables of Env NS', exact: true })).toBeVisible({ timeout: 10000 });

      // A secret: the create response does not carry its value.
      const secretDialog = await addVariable(page, 'NS_SECRET', secretValue, true);
      const [created] = await Promise.all([
        page.waitForResponse((r) => r.url().endsWith(`/namespaces/${slug}/agent-env`) && r.request().method() === 'POST'),
        secretDialog.getByRole('button', { name: 'Save', exact: true }).click(),
      ]);
      expect(created.ok()).toBe(true);
      expect(await created.text()).not.toContain(secretValue);
      await expect(secretDialog).not.toBeVisible({ timeout: 10000 });

      // A plain one.
      const plainDialog = await addVariable(page, 'NS_URL', 'https://example.test/a?b=1', false);
      await plainDialog.getByRole('button', { name: 'Save', exact: true }).click();
      await expect(plainDialog).not.toBeVisible({ timeout: 10000 });

      // After a reload the list never carries the secret; its row is masked and the plain value shows.
      const listed = page.waitForResponse((r) => r.url().endsWith(`/namespaces/${slug}/agent-env`) && r.request().method() === 'GET');
      await page.reload();
      expect(await (await listed).text()).not.toContain(secretValue);
      const secretRow = page.getByRole('listitem').filter({ hasText: 'NS_SECRET' });
      const urlRow = page.getByRole('listitem').filter({ hasText: 'NS_URL' });
      await expect(secretRow).toContainText('••••••••');
      await expect(secretRow).not.toContainText(secretValue);
      await expect(urlRow).toContainText('https://example.test/a?b=1');

      // Edit the plain variable's value.
      await urlRow.getByRole('button', { name: 'Edit', exact: true }).click();
      const editDialog = page.getByRole('dialog');
      await expect(editDialog.getByRole('heading', { name: 'Edit NS_URL', exact: true })).toBeVisible();
      await editDialog.getByLabel('Value', { exact: true }).fill('https://example.test/b');
      await editDialog.getByRole('button', { name: 'Save', exact: true }).click();
      await expect(editDialog).not.toBeVisible({ timeout: 10000 });
      await expect(urlRow).toContainText('https://example.test/b');

      // Delete the secret through the confirmation.
      await secretRow.getByRole('button', { name: 'Delete', exact: true }).click();
      const deleteDialog = page.getByRole('dialog');
      await expect(deleteDialog.getByRole('heading', { name: 'Delete NS_SECRET?', exact: true })).toBeVisible();
      const [deleted] = await Promise.all([
        page.waitForResponse((r) => r.url().includes(`/namespaces/${slug}/agent-env/NS_SECRET`) && r.request().method() === 'DELETE'),
        deleteDialog.getByRole('button', { name: 'Delete', exact: true }).click(),
      ]);
      expect(deleted.ok()).toBe(true);
      await expect(page.getByRole('listitem').filter({ hasText: 'NS_SECRET' })).toHaveCount(0);
    } finally {
      await api.deleteNamespace(request, adminToken, slug).catch(() => {});
    }
  });

  test('turning a secret plain asks for a new value and sends nothing without one', async ({ page, request }) => {
    const adminToken = getAdminToken();
    const suffix = uniqueSuffix();
    const slug = `ns-env-${suffix}`;
    await api.createNamespace(request, adminToken, slug, 'Reveal NS');
    try {
      await api.createAgentEnvVar(request, adminToken, `/namespaces/${slug}/agent-env`, {
        name: 'KEPT_SECRET',
        value: `s3cret-${suffix}`,
        secret: true,
      });
      await page.goto(`/${slug}/settings?tab=agentEnv`);
      const row = page.getByRole('listitem').filter({ hasText: 'KEPT_SECRET' });
      await row.getByRole('button', { name: 'Edit', exact: true }).click();
      const dialog = page.getByRole('dialog');
      await expect(dialog.getByText('Leave empty to keep the current value', { exact: true })).toBeVisible();

      // The value is masked while Secret is on, until Show value.
      const valueInput = dialog.getByLabel('Value', { exact: true });
      await expect(valueInput).toHaveAttribute('type', 'password');
      await dialog.getByRole('button', { name: 'Show value', exact: true }).click();
      await expect(valueInput).toHaveAttribute('type', 'text');

      const patches: string[] = [];
      page.on('request', (r) => {
        if (r.method() === 'PATCH') patches.push(r.url());
      });
      await dialog.getByRole('switch', { name: 'Secret', exact: true }).click();
      await dialog.getByRole('button', { name: 'Save', exact: true }).click();
      await expect(dialog.getByRole('alert')).toContainText('Enter a new value to make this variable visible');
      await page.waitForTimeout(2000);
      expect(patches).toEqual([]);

      // The collector does see a PATCH: with a new value the same save is sent.
      await dialog.getByLabel('Value', { exact: true }).fill('now-plain');
      await dialog.getByRole('button', { name: 'Save', exact: true }).click();
      await expect(dialog).not.toBeVisible({ timeout: 10000 });
      expect(patches).toHaveLength(1);
      await expect(row).toContainText('now-plain');
    } finally {
      await api.deleteNamespace(request, adminToken, slug).catch(() => {});
    }
  });

  test('discarding an edited form is confirmed inside the dialog', async ({ page, request }) => {
    const adminToken = getAdminToken();
    const slug = `ns-env-${uniqueSuffix()}`;
    await api.createNamespace(request, adminToken, slug, 'Discard NS');
    try {
      await page.goto(`/${slug}/settings?tab=agentEnv`);
      const dialog = await addVariable(page, 'DRAFT', 'x', true);
      await dialog.getByRole('button', { name: 'Cancel', exact: true }).click();
      // The one dialog now asks; no second dialog is open.
      await expect(page.getByRole('dialog')).toHaveCount(1);
      await expect(dialog.getByRole('heading', { name: 'Discard changes?', exact: true })).toBeVisible();
      await dialog.getByRole('button', { name: 'Keep editing', exact: true }).click();
      await expect(dialog.getByRole('textbox', { name: 'Name', exact: true })).toHaveValue('DRAFT');
      await page.keyboard.press('Escape');
      await expect(dialog.getByRole('heading', { name: 'Discard changes?', exact: true })).toBeVisible();
      await dialog.getByRole('button', { name: 'Discard changes', exact: true }).click();
      await expect(dialog).not.toBeVisible();
      await expect(page.getByText('No variables yet.')).toBeVisible();
    } finally {
      await api.deleteNamespace(request, adminToken, slug).catch(() => {});
    }
  });

  test("a repository's own variables and its defaults", async ({ page, request }) => {
    const adminToken = getAdminToken();
    const suffix = uniqueSuffix();
    const slug = `ns-env-${suffix}`;
    await api.createNamespace(request, adminToken, slug, 'Repo Env NS');
    try {
      const repo = await api.createNamespaceRepository(request, adminToken, slug, {
        url: `https://git.example.test/env/${suffix}`,
        name: `repo-${suffix}`,
      });
      await api.createAgentEnvVar(request, adminToken, `/namespaces/${slug}/agent-env`, {
        name: 'NS_URL',
        value: 'https://example.test/a',
        secret: false,
      });

      await page.goto(`/${slug}/settings?tab=agentEnv`);
      await page.getByRole('button', { name: repo.name, exact: true }).click();
      await expect(page.getByRole('heading', { name: `Variables of ${repo.name}`, exact: true })).toBeVisible();

      const dialog = await addVariable(page, 'REPO_ONLY', 'only-here', false);
      await dialog.getByRole('button', { name: 'Save', exact: true }).click();
      await expect(dialog).not.toBeVisible({ timeout: 10000 });
      await expect(page.getByRole('listitem').filter({ hasText: 'REPO_ONLY' })).toBeVisible();

      // The namespace's variable is offered as a default; tick it and save.
      const defaults = page.getByRole('region', { name: `Also given by default to agents on ${repo.name}` });
      const box = defaults.getByRole('checkbox', { name: 'NS_URL', exact: true });
      await expect(box).not.toBeChecked();
      await box.check();
      const [put] = await Promise.all([
        page.waitForResponse((r) => r.url().endsWith('/agent-env-defaults') && r.request().method() === 'PUT'),
        defaults.getByRole('button', { name: 'Save', exact: true }).click(),
      ]);
      expect(put.ok()).toBe(true);

      await page.reload();
      await page.getByRole('button', { name: repo.name, exact: true }).click();
      await expect(
        page.getByRole('region', { name: `Also given by default to agents on ${repo.name}` }).getByRole('checkbox', { name: 'NS_URL', exact: true }),
      ).toBeChecked();
    } finally {
      await api.deleteNamespace(request, adminToken, slug).catch(() => {});
    }
  });

  test('leaving the tab with an unsaved defaults checklist asks first', async ({ page, request }) => {
    const adminToken = getAdminToken();
    const suffix = uniqueSuffix();
    const slug = `ns-env-${suffix}`;
    await api.createNamespace(request, adminToken, slug, 'Guard Env NS');
    try {
      const repo = await api.createNamespaceRepository(request, adminToken, slug, {
        url: `https://git.example.test/env/${suffix}`,
        name: `repo-${suffix}`,
      });
      await api.createAgentEnvVar(request, adminToken, `/namespaces/${slug}/agent-env`, {
        name: 'NS_URL',
        value: 'https://example.test/a',
        secret: false,
      });

      await page.goto(`/${slug}/settings?tab=agentEnv`);
      await page.getByRole('button', { name: repo.name, exact: true }).click();
      const defaults = page.getByRole('region', { name: `Also given by default to agents on ${repo.name}` });
      await defaults.getByRole('checkbox', { name: 'NS_URL', exact: true }).check();

      // Clicking the tab already shown leaves nothing: no prompt, and the draft stays.
      await page.getByRole('button', { name: 'Agent environment', exact: true }).click();
      await expect(page.getByRole('dialog')).toHaveCount(0);
      await expect(defaults.getByRole('checkbox', { name: 'NS_URL', exact: true })).toBeChecked();

      // Keep editing stays on the tab with the tick in place.
      await page.getByRole('button', { name: 'General', exact: true }).click();
      const prompt = page.getByRole('dialog');
      await expect(prompt.getByRole('heading', { name: 'Discard unsaved changes?', exact: true })).toBeVisible();
      await prompt.getByRole('button', { name: 'Keep editing', exact: true }).click();
      await expect(prompt).not.toBeVisible();
      await expect(defaults.getByRole('checkbox', { name: 'NS_URL', exact: true })).toBeChecked();
      expect(new URL(page.url()).searchParams.get('tab')).toBe('agentEnv');

      // Discard leaves the tab.
      await page.getByRole('button', { name: 'General', exact: true }).click();
      await prompt.getByRole('button', { name: 'Discard changes', exact: true }).click();
      await expect(page.getByRole('textbox', { name: 'Display name', exact: true })).toBeVisible();
      expect(new URL(page.url()).searchParams.get('tab')).toBeNull();
    } finally {
      await api.deleteNamespace(request, adminToken, slug).catch(() => {});
    }
  });

  test("a project's variables", async ({ page, request }) => {
    const adminToken = getAdminToken();
    const suffix = uniqueSuffix();
    const slug = `ns-env-${suffix}`;
    const projectKey = `E${suffix.slice(-4).toUpperCase()}`;
    await api.createNamespace(request, adminToken, slug, 'Project Env NS');
    try {
      await api.createProject(request, adminToken, projectKey, 'Env Project', slug);
      await page.goto(`/${slug}/projects/${projectKey}/settings?tab=agentEnv`);
      await expect(page.getByRole('heading', { name: `Variables of ${projectKey}`, exact: true })).toBeVisible({ timeout: 10000 });
      const dialog = await addVariable(page, 'P_VAR', 'p-value', false);
      await dialog.getByRole('button', { name: 'Save', exact: true }).click();
      await expect(dialog).not.toBeVisible({ timeout: 10000 });

      await page.reload();
      await expect(page.getByRole('listitem').filter({ hasText: 'P_VAR' })).toContainText('p-value');
    } finally {
      await api.deleteProject(request, adminToken, projectKey, slug).catch(() => {});
      await api.deleteNamespace(request, adminToken, slug).catch(() => {});
    }
  });
});
