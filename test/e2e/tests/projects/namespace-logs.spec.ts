import { randomBytes } from 'crypto';
import { test, expect, getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';

// Entries reach Postgres through NATS and the worker, so each test waits for what it needs through the API first.
const ENTRY_WAIT = { timeout: 15000 };

test.describe('Namespace Settings → Logs', () => {
  let slugA: string;
  let slugB: string;

  // testUser administers A and is a plain member of B; the global admin makes one marked request against each.
  test.beforeEach(async ({ request, testUser }) => {
    const adminToken = getAdminToken();
    await api.enableNamespaces(request, adminToken);
    const hex = randomBytes(4).toString('hex');
    slugA = `logs-a-${hex}`;
    slugB = `logs-b-${hex}`;
    await api.createNamespace(request, adminToken, slugA, `Logs A ${hex}`);
    await api.createNamespace(request, adminToken, slugB, `Logs B ${hex}`);
    await api.addNamespaceMember(request, adminToken, slugA, testUser.id, 'admin');
    await api.addNamespaceMember(request, adminToken, slugB, testUser.id, 'member');
    for (const slug of [slugA, slugB]) {
      const res = await request.get(`${BASE_URL}/api/v1/namespaces/${slug}/members`, {
        headers: { Authorization: `Bearer ${adminToken}` },
      });
      expect(res.status()).toBe(200);
    }
  });

  test.afterEach(async ({ request }) => {
    for (const slug of [slugA, slugB]) {
      await api.deleteNamespace(request, getAdminToken(), slug).catch(() => {});
    }
  });

  /** The marked request's entry in a namespace's log: its GET of the member list (the setup's POST is another method). */
  async function markedEntry(request: import('@playwright/test').APIRequestContext, slug: string) {
    const adminToken = getAdminToken();
    await expect
      .poll(async () => (await api.listNamespaceServerLogs(request, adminToken, slug, { method: 'GET', q: 'members' })).data.length, ENTRY_WAIT)
      .toBeGreaterThan(0);
    const page = await api.listNamespaceServerLogs(request, adminToken, slug, { method: 'GET', q: 'members' });
    return page.data[page.data.length - 1];
  }

  test('an admin sees only their namespace', async ({ page, request, testUser }) => {
    test.setTimeout(60000);
    const entryA = await markedEntry(request, slugA);
    const entryB = await markedEntry(request, slugB);
    expect(entryA.namespace_slug).toBe(slugA);
    expect(entryA.request_id).toBeTruthy();

    // The request ID picks A's marked entry out of the page's own traffic.
    await page.goto(`/${slugA}/settings?tab=logs&request=${entryA.request_id}`);
    await expect(page.getByRole('heading', { name: 'Server log', exact: true })).toBeVisible();
    // The same page, as an admin of the namespace, has the Logs tab that a plain member's lacks.
    await expect(page.getByRole('button', { name: 'Logs', exact: true })).toBeVisible();
    const rows = page.getByRole('row').filter({ hasText: 'GET' });
    await expect(rows).toHaveCount(1);
    await expect(rows.first()).toContainText('/members');
    await expect(rows.first()).toContainText('200');
    // A namespace's page has no Namespace filter: its scope is the URL's.
    await expect(page.getByRole('combobox', { name: 'Namespace', exact: true })).toHaveCount(0);

    // The API, as A's admin: every entry is A's, and B's entry is not there.
    const list = (await api.listNamespaceServerLogs(request, testUser.token, slugA)).data;
    expect(list.length).toBeGreaterThan(0);
    expect(list.filter((e) => e.namespace_slug !== slugA)).toEqual([]);
    expect(list.map((e) => e.id)).toContain(entryA.id);
    expect(list.map((e) => e.id)).not.toContain(entryB.id);
  });

  test("the log's filters stay on the Logs tab", async ({ page }) => {
    await page.goto(`/${slugA}/settings?tab=logs&outcome=error&method=GET&q=members`);
    await expect(page.getByRole('heading', { name: 'Server log', exact: true })).toBeVisible();
    const outcome = page.getByRole('combobox', { name: 'Outcome', exact: true });
    await expect(outcome).toHaveValue('error');

    await page.getByRole('button', { name: 'General', exact: true }).click();
    await expect(page.getByRole('textbox', { name: 'Display name', exact: true })).toBeVisible();
    // General is the page's default tab, so the address keeps no params at all.
    await expect(page).toHaveURL(new RegExp(`/${slugA}/settings$`));

    // Back on Logs the filters start empty.
    await page.getByRole('button', { name: 'Logs', exact: true }).click();
    await expect(outcome).toHaveValue('');
    await expect(page.getByRole('combobox', { name: 'Method', exact: true })).toHaveValue('');
    await expect(page.getByRole('textbox', { name: 'Search route, path or action…', exact: true })).toHaveValue('');
    expect(new URL(page.url()).searchParams.get('tab')).toBe('logs');
    expect(new URL(page.url()).searchParams.has('outcome')).toBe(false);
  });

  test('a plain member has no tab and no access', async ({ page, request, testUser }) => {
    // The role comes with the member list, so wait for it before asserting what its absence hides.
    const members = page.waitForResponse(
      (r) => new URL(r.url()).pathname === `/api/v1/namespaces/${slugB}/members` && r.request().method() === 'GET',
    );
    await page.goto(`/${slugB}/settings?tab=logs`);
    await members;
    await expect(page.getByRole('button', { name: 'General', exact: true })).toBeVisible();
    await expect(page.getByRole('button', { name: 'Logs', exact: true })).toHaveCount(0);
    await expect(page.getByRole('heading', { name: 'Server log', exact: true })).toHaveCount(0);
    await expect(page.getByRole('textbox', { name: 'Display name', exact: true })).toBeVisible();

    await expect(api.listNamespaceServerLogs(request, testUser.token, slugB)).rejects.toThrow(/\(403\)/);
  });

  test("another namespace's entry is a 404", async ({ request }) => {
    test.setTimeout(60000);
    const adminToken = getAdminToken();
    const entryA = await markedEntry(request, slugA);
    const headers = { Authorization: `Bearer ${adminToken}` };

    // The entry is there through A's route, and not through B's.
    expect((await request.get(`${BASE_URL}/api/v1/namespaces/${slugA}/logs/${entryA.id}`, { headers })).status()).toBe(200);
    expect((await request.get(`${BASE_URL}/api/v1/namespaces/${slugB}/logs/${entryA.id}`, { headers })).status()).toBe(404);
  });
});
