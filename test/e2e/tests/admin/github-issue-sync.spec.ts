import { test as base, expect, getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';
import { randomUUID } from 'crypto';

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';
const SETTING_PATH = '/api/v1/admin/settings/github_issue_sync';
const RANGE = 'Enter the minutes from 1 to 1440, with up to two decimals (for example 1.5).';

// The sync's on/off switch and intervals are instance-wide, so this spec lives under admin/.
const test = base.extend({
  storageState: async ({}, use) => {
    const state = {
      cookies: [],
      origins: [{ origin: BASE_URL, localStorage: [{ name: 'weaver_token', value: getAdminToken() }] }],
    };
    await use(state as any);
  },
});

test.describe.configure({ mode: 'serial' });

test.describe('GitHub issue sync settings', () => {
  // Back to the environment's values (sync on, 5 and 30 minutes), even after a failure, so the suites after this one see sync on.
  test.afterEach(async ({ request }) => {
    await api.deleteIssueSyncSettings(request, getAdminToken());
  });

  // The card is a labelled section; its header toggle is the only switch in it.
  const card = (page: import('@playwright/test').Page) => page.getByRole('region', { name: 'GitHub issues', exact: true });

  test('the card shows the values in effect and saves new ones', async ({ page, request }) => {
    await page.goto('/admin/integrations');
    await card(page).getByRole('heading', { name: 'GitHub issues', exact: true }).click();
    const interval = card(page).getByRole('textbox', { name: 'Sync every (minutes)', exact: true });
    await expect(interval).toHaveValue('5');
    await expect(card(page).getByRole('textbox', { name: 'Sync every (minutes), without a credential', exact: true })).toHaveValue('30');

    await interval.fill('10');
    await card(page).getByRole('button', { name: 'Save', exact: true }).click();
    await expect(card(page).getByText('Issue sync settings saved.', { exact: true })).toBeVisible();
    expect(await api.getIssueSyncSettings(request, getAdminToken())).toEqual({
      enabled: true,
      interval_seconds: 600,
      anon_interval_seconds: 1800,
    });
    // The notice goes away by itself after about three seconds.
    await expect(card(page).getByText('Issue sync settings saved.', { exact: true })).toBeHidden({ timeout: 8000 });

    await page.reload();
    await card(page).getByRole('heading', { name: 'GitHub issues', exact: true }).click();
    await expect(card(page).getByRole('textbox', { name: 'Sync every (minutes)', exact: true })).toHaveValue('10');
  });

  test('the switch turns sync off after Save', async ({ page, request }) => {
    await page.goto('/admin/integrations');
    const toggle = card(page).getByRole('switch');
    await expect(toggle).toBeEnabled();
    await toggle.click();
    // Switching opens the card, so Save is in view.
    await expect(card(page).getByRole('textbox', { name: 'Sync every (minutes)', exact: true })).toBeVisible();
    await card(page).getByRole('button', { name: 'Save', exact: true }).click();
    await expect(card(page).getByText('Issue sync settings saved.', { exact: true })).toBeVisible();
    expect(await api.getIssueSyncSettings(request, getAdminToken())).toEqual({
      enabled: false,
      interval_seconds: 300,
      anon_interval_seconds: 1800,
    });

    await toggle.click();
    await card(page).getByRole('button', { name: 'Cancel', exact: true }).click();
    await expect(toggle).toHaveAttribute('aria-checked', 'false');
    expect((await api.getIssueSyncSettings(request, getAdminToken())).enabled).toBe(false);
  });

  test("an interval outside 1 to 1440 can't be saved", async ({ page }) => {
    // Registered before the first fill: a stray save request must not slip past.
    const saves: string[] = [];
    page.on('request', (req) => {
      if (req.method() === 'PUT' && new URL(req.url()).pathname === SETTING_PATH) saves.push(req.url());
    });
    await page.goto('/admin/integrations');
    await card(page).getByRole('heading', { name: 'GitHub issues', exact: true }).click();
    const interval = card(page).getByRole('textbox', { name: 'Sync every (minutes)', exact: true });
    const save = card(page).getByRole('button', { name: 'Save', exact: true });
    await expect(interval).toHaveValue('5');

    for (const bad of ['0', '0.99', '1441', '2.555', '']) {
      await interval.fill(bad);
      await expect(card(page).getByText(RANGE, { exact: true })).toBeVisible();
      await expect(save).toBeDisabled();
      // The server's own value clears the message, so the next case shows its own.
      await interval.fill('5');
      await expect(card(page).getByText(RANGE, { exact: true })).toHaveCount(0);
      await expect(save).toBeDisabled();
    }
    await page.waitForTimeout(2000);
    expect(saves).toEqual([]);
  });

  test('a stored interval that is not whole minutes shows as decimal minutes and survives saving another field', async ({ page, request }) => {
    await api.setIssueSyncSettings(request, getAdminToken(), { enabled: true, interval_seconds: 90, anon_interval_seconds: 1800 });
    await page.goto('/admin/integrations');
    await card(page).getByRole('heading', { name: 'GitHub issues', exact: true }).click();
    const interval = card(page).getByRole('textbox', { name: 'Sync every (minutes)', exact: true });
    const anon = card(page).getByRole('textbox', { name: 'Sync every (minutes), without a credential', exact: true });
    await expect(interval).toHaveValue('1.5');

    await anon.fill('45');
    await card(page).getByRole('button', { name: 'Save', exact: true }).click();
    await expect(card(page).getByText('Issue sync settings saved.', { exact: true })).toBeVisible();
    expect(await api.getIssueSyncSettings(request, getAdminToken())).toEqual({
      enabled: true,
      interval_seconds: 90,
      anon_interval_seconds: 2700,
    });

    await interval.fill('2');
    await card(page).getByRole('button', { name: 'Save', exact: true }).click();
    await expect(card(page).getByText('Issue sync settings saved.', { exact: true })).toBeVisible();
    expect((await api.getIssueSyncSettings(request, getAdminToken())).interval_seconds).toBe(120);
  });

  test('turning sync off stops the worker and the Issues page says so; turning it on resumes', async ({ page, request }) => {
    const token = getAdminToken();
    const off = { enabled: false, interval_seconds: 300, anon_interval_seconds: 1800 };
    await api.setIssueSyncSettings(request, token, off);

    const hex = randomUUID().slice(0, 8);
    const project = await api.createProject(request, token, `Y${hex.slice(0, 4).toUpperCase()}`, `Sync Off Project ${hex}`);
    const repoName = `issues-${hex}`;
    const repo = await api.createNamespaceRepository(request, token, 'default', { url: `weaver-e2e/${repoName}`, name: repoName });
    try {
      await api.assignProjectRepository(request, token, project.key, repo.id);
      const summaryUrl = `${BASE_URL}/api/v1/default/projects/${project.key}/issues/summary`;
      const readSummary = async () => {
        const res = await request.get(summaryUrl, { headers: { Authorization: `Bearer ${token}` } });
        expect(res.ok()).toBe(true);
        return (await res.json()).data as {
          sync_enabled: boolean;
          repositories: { id: string; sync: { status: string; caught_up: boolean } }[];
        };
      };
      // The API's own summary response, not the SPA document whose address ends the same way.
      const isSummary = (r: import('@playwright/test').Response) => /\/api\/v1\/[^/]+\/projects\/[^/]+\/issues\/summary/.test(r.url());

      const summaryLoaded = page.waitForResponse(isSummary);
      await page.goto(`/d/projects/${project.key}/issues`);
      await summaryLoaded;
      await expect(page.getByText('Issue sync is turned off.', { exact: true })).toBeVisible();
      await expect(page.getByRole('button', { name: 'Sync now', exact: true })).toBeDisabled();
      await expect(page.getByText('Syncing…', { exact: true })).toHaveCount(0);

      // Three worker polls in this stack: a running sync would have copied the repository by now.
      await page.waitForTimeout(6000);
      const stillOff = await readSummary();
      expect(stillOff.sync_enabled).toBe(false);
      expect(stillOff.repositories.find((r) => r.id === repo.id)?.sync.status).toBe('pending');

      await api.setIssueSyncSettings(request, token, { ...off, enabled: true });
      await expect
        .poll(
          async () => {
            const r = (await readSummary()).repositories.find((x) => x.id === repo.id);
            return r && r.sync.caught_up ? r.sync.status : 'waiting';
          },
          { timeout: 30000 },
        )
        .toBe('ok');

      const reloaded = page.waitForResponse(isSummary);
      await page.reload();
      await reloaded;
      await expect(page.getByText(/^Synced /)).toBeVisible();
      await expect(page.getByText('Issue sync is turned off.', { exact: true })).toHaveCount(0);
    } finally {
      await api.deleteNamespaceRepository(request, token, 'default', repo.id);
      await api.deleteProject(request, token, project.key);
    }
  });
});
