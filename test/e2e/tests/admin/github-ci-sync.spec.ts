import { randomUUID } from 'crypto';
import type { APIRequestContext, Page } from '@playwright/test';
import { test as base, expect, getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';
import { createAssistantAdmin } from '../../lib/assistant';

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';
const SETTING_PATH = '/api/v1/admin/settings/github_ci_sync';

// The CI sync's switch and intervals are instance-wide, so this spec lives under admin/: the admin project runs
// before chromium-setup, so no spec that waits on a CI sync (github-ci*.spec.ts) runs while it has sync off.
// It drives the pages as an admin of its own, and restores the setting it read at the start.
let admin: { id: string; email: string; token: string } | undefined;

const test = base.extend({
  storageState: async ({}, use) => {
    const state = {
      cookies: [],
      // Playwright's request fixture reads storageState too, before beforeAll has made the admin.
      origins: admin ? [{ origin: BASE_URL, localStorage: [{ name: 'weaver_token', value: admin.token }] }] : [],
    };
    await use(state as any);
  },
});

test.describe.configure({ mode: 'serial' });

function specAdmin() {
  if (!admin) throw new Error('the spec admin is created in beforeAll');
  return admin;
}

// The card is a labelled section; its header switch is the only switch in it.
const card = (page: Page) => page.getByRole('region', { name: 'GitHub CI', exact: true });
const field = (page: Page, name: string) => card(page).getByRole('textbox', { name, exact: true });
const INTERVAL = 'Check every (seconds)';
const ACTIVE = 'While a run is active, check every (seconds)';
const ANON = 'Without a credential, check every (minutes)';

let start: api.CISyncSettings | undefined;

/** Back to the setting the spec found: the environment's defaults when they match it, else the saved value. */
async function restore(request: APIRequestContext) {
  if (!start) return;
  await api.deleteCISyncSettings(request, getAdminToken());
  const defaults = await api.getCISyncSettings(request, getAdminToken());
  if (JSON.stringify(defaults) !== JSON.stringify(start)) await api.setCISyncSettings(request, getAdminToken(), start);
}

test.describe('GitHub CI sync settings', () => {
  test.beforeAll(async ({ request }) => {
    const suffix = randomUUID().slice(0, 8);
    admin = await createAssistantAdmin(request, getAdminToken(), `e2e-ci-admin-${suffix}@test.local`, `E2E CI Admin ${suffix}`);
    start = await api.getCISyncSettings(request, getAdminToken());
  });

  test.afterEach(async ({ request }) => {
    await restore(request);
  });

  test('the card saves new intervals', async ({ page, request }) => {
    await api.deleteCISyncSettings(request, getAdminToken());
    const defaults = await api.getCISyncSettings(request, getAdminToken());
    await page.goto('/admin/integrations');
    await card(page).getByRole('heading', { name: 'GitHub CI', exact: true }).click();
    await expect(field(page, INTERVAL)).toHaveValue(String(defaults.interval_seconds));
    await expect(field(page, ACTIVE)).toHaveValue(String(defaults.active_interval_seconds));
    await expect(field(page, ANON)).toHaveValue(String(Math.round((defaults.anon_interval_seconds / 60) * 100) / 100));

    const saved = page.waitForResponse((r) => new URL(r.url()).pathname === SETTING_PATH && r.request().method() === 'PUT');
    await field(page, INTERVAL).fill('120');
    await field(page, ACTIVE).fill('20');
    await card(page).getByRole('button', { name: 'Save', exact: true }).click();
    expect((await saved).status()).toBe(200);
    await expect(card(page).getByText('CI sync settings saved.', { exact: true })).toBeVisible();
    expect(await api.getCISyncSettings(request, getAdminToken())).toEqual({
      ...defaults,
      interval_seconds: 120,
      active_interval_seconds: 20,
    });
    // The notice goes away by itself after about three seconds.
    await expect(card(page).getByText('CI sync settings saved.', { exact: true })).toBeHidden({ timeout: 8000 });

    await page.reload();
    await card(page).getByRole('heading', { name: 'GitHub CI', exact: true }).click();
    await expect(field(page, INTERVAL)).toHaveValue('120');
    await expect(field(page, ACTIVE)).toHaveValue('20');
  });

  test('switched off, the CI page says so; an active interval above the interval is refused; the defaults come back', async ({ page, request }) => {
    const token = specAdmin().token;
    await page.goto('/admin/integrations');
    const toggle = card(page).getByRole('switch');
    await expect(toggle).toBeEnabled();
    await expect(toggle).toHaveAttribute('aria-checked', 'true');
    await toggle.click();
    // Switching opens the card, so Save is in view.
    await expect(field(page, INTERVAL)).toBeVisible();
    await card(page).getByRole('button', { name: 'Save', exact: true }).click();
    await expect(card(page).getByText('CI sync settings saved.', { exact: true })).toBeVisible();
    expect((await api.getCISyncSettings(request, getAdminToken())).enabled).toBe(false);

    // The repository comes after the switch is off, so no worker poll can have claimed it before.
    const hex = randomUUID().slice(0, 8);
    // A name that sorts after "UI Table Project", which system-projects.spec.ts expects on the directory's first page.
    const project = await api.createProject(request, token, `Y${hex.slice(0, 4).toUpperCase()}`, `Zz CI Sync Off ${hex}`);
    const repoName = `ci-${hex}`;
    const repo = await api.createNamespaceRepository(request, token, 'default', { url: `weaver-e2e/${repoName}`, name: repoName });
    try {
      await api.assignProjectRepository(request, token, project.key, repo.id);

      const summaryLoaded = page.waitForResponse((r) => /\/api\/v1\/ci-runs\/summary/.test(r.url()));
      await page.goto(`/d/projects/${project.key}/ci`);
      expect((await (await summaryLoaded).json()).data.sync_enabled).toBe(false);
      await expect(page.getByText('CI sync is turned off.', { exact: true })).toBeVisible();
      await expect(page.getByRole('button', { name: 'Sync now', exact: true })).toBeDisabled();
      // Three worker polls in this stack: a running sync would have copied the repository by now.
      await page.waitForTimeout(6000);
      const off = await api.getCISummary(request, token, { project: `default/${project.key}` });
      expect(off.data.repositories.find((r) => r.repository.id === repo.id)?.sync.status).toBe('pending');

      // Registered before the first fill: a refused form sends nothing.
      const saves: string[] = [];
      page.on('request', (req) => {
        if (req.method() === 'PUT' && new URL(req.url()).pathname === SETTING_PATH) saves.push(req.url());
      });
      await page.goto('/admin/integrations');
      await card(page).getByRole('heading', { name: 'GitHub CI', exact: true }).click();
      await field(page, INTERVAL).fill('30');
      await field(page, ACTIVE).fill('60');
      await expect(card(page).getByText('The active interval must not be longer than the interval above.', { exact: true })).toBeVisible();
      await expect(card(page).getByRole('button', { name: 'Save', exact: true })).toBeDisabled();
      await field(page, ACTIVE).fill('3601');
      await expect(card(page).getByText('Enter a whole number of seconds from 5 to 3600.', { exact: true })).toBeVisible();
      await field(page, ACTIVE).fill('30');
      await expect(card(page).getByText('The active interval must not be longer than the interval above.', { exact: true })).toHaveCount(0);
      await page.waitForTimeout(1000);
      expect(saves).toEqual([]);

      // Edits that are not saved: the defaults wait for a confirmation, and Cancel keeps both the edits and the setting.
      const reset = card(page).getByRole('button', { name: 'Use the defaults', exact: true });
      const dialog = page.getByRole('dialog');
      await reset.click();
      await expect(dialog.getByRole('heading', { name: 'Discard your changes?', exact: true })).toBeVisible();
      await dialog.getByRole('button', { name: 'Cancel', exact: true }).click();
      await expect(dialog).toHaveCount(0);
      await expect(field(page, INTERVAL)).toHaveValue('30');
      await expect(card(page).getByText('The defaults apply again.', { exact: true })).toHaveCount(0);

      await reset.click();
      await dialog.getByRole('button', { name: 'Use the defaults', exact: true }).click();
      await expect(card(page).getByText('The defaults apply again.', { exact: true })).toBeVisible();
      const defaults = await api.getCISyncSettings(request, getAdminToken());
      expect(defaults.enabled).toBe(true);
      await expect(card(page).getByRole('switch')).toHaveAttribute('aria-checked', 'true');
      await expect(field(page, INTERVAL)).toHaveValue(String(defaults.interval_seconds));
      await expect(field(page, ACTIVE)).toHaveValue(String(defaults.active_interval_seconds));

      const reloaded = page.waitForResponse((r) => /\/api\/v1\/ci-runs\/summary/.test(r.url()));
      await page.goto(`/d/projects/${project.key}/ci`);
      expect((await (await reloaded).json()).data.sync_enabled).toBe(true);
      await expect(page.getByText('CI sync is turned off.', { exact: true })).toHaveCount(0);
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
      await api.deleteProject(request, token, project.key);
    }
  });

  test('with no unsaved edits, the defaults apply at once', async ({ page, request }) => {
    await api.setCISyncSettings(request, getAdminToken(), { ...(await api.getCISyncSettings(request, getAdminToken())), interval_seconds: 200 });
    await page.goto('/admin/integrations');
    await card(page).getByRole('heading', { name: 'GitHub CI', exact: true }).click();
    await expect(field(page, INTERVAL)).toHaveValue('200');
    await card(page).getByRole('button', { name: 'Use the defaults', exact: true }).click();
    await expect(card(page).getByText('The defaults apply again.', { exact: true })).toBeVisible();
    await expect(page.getByRole('dialog')).toHaveCount(0);
    await expect(field(page, INTERVAL)).not.toHaveValue('200');
  });
});
