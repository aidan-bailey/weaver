import { randomUUID } from 'crypto';
import type { APIRequestContext, Page, Request } from '@playwright/test';
import { test as base, expect, getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';

// The log's retention is instance-wide, so this spec lives under admin/ and runs as the setup admin.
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

// Entries reach Postgres through NATS and the worker, so each test waits for what it needs through the API first.
const ENTRY_WAIT = { timeout: 15000 };

/**
 * Makes a request that 404s, whose path holds a marker no other entry has, and waits until the log lists it.
 * Its entry's `time` is the server's clock, which a `from` filter compares with.
 */
async function markerEntry(request: APIRequestContext, token: string) {
  const marker = randomUUID();
  const res = await request.get(`${BASE_URL}/api/v1/default/projects/NOPE-${marker}`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  expect(res.status()).toBe(404);
  await expect
    .poll(async () => (await api.listServerLogs(request, token, { q: marker })).data.length, ENTRY_WAIT)
    .toBe(1);
  const entry = (await api.listServerLogs(request, token, { q: marker })).data[0];
  return { marker, entry };
}

test.describe('Server log (System Settings → Logs)', () => {
  // Back to the defaults (30 days, 1024 MB), even after a failure.
  test.afterEach(async ({ request }) => {
    await api.deleteServerLogRetention(request, getAdminToken());
  });

  const retention = (page: Page) => page.getByRole('region', { name: 'Retention', exact: true });

  test('lists, filters and shows detail', async ({ page, request }) => {
    test.setTimeout(60000);
    const token = getAdminToken();
    // A request that 404s is still logged.
    const { marker, entry } = await markerEntry(request, token);
    expect(entry.request_id).toBeTruthy();

    await page.goto(`/admin/logs?q=${marker}`);
    // The table's own page traffic never matches the marker, so the one row is the request above.
    const rows = page.getByRole('row').filter({ hasText: 'GET' });
    await expect(rows).toHaveCount(1);
    await expect(rows.first()).toContainText('404');

    await rows.first().click();
    const panel = page.getByRole('complementary', { name: 'Log entry', exact: true });
    await expect(panel).toContainText(`/api/v1/default/projects/NOPE-${marker}`);
    await expect(panel).toContainText(entry.request_id);

    await panel.getByRole('button', { name: entry.request_id, exact: true }).click();
    await expect(page).toHaveURL(new RegExp(`[?&]request=${entry.request_id}`));
  });

  test('filters live in the URL', async ({ page, request }) => {
    test.setTimeout(60000);
    const token = getAdminToken();
    // Two requests on one marked path that differ only in their method.
    const marker = randomUUID();
    const path = `${BASE_URL}/api/v1/default/projects/NOPE-${marker}`;
    const headers = { Authorization: `Bearer ${token}` };
    expect((await request.get(path, { headers })).status()).toBeGreaterThanOrEqual(400);
    expect((await request.delete(path, { headers })).status()).toBeGreaterThanOrEqual(400);
    await expect
      .poll(async () => (await api.listServerLogs(request, token, { q: marker })).data.map((e) => e.method).sort(), ENTRY_WAIT)
      .toEqual(['DELETE', 'GET']);

    await page.goto(`/admin/logs?q=${marker}`);
    const rows = page.getByRole('row').filter({ hasText: /GET|DELETE/ });
    await expect(rows).toHaveCount(2);
    const method = page.getByRole('combobox', { name: 'Method', exact: true });
    await expect(method).toHaveValue('');
    await method.selectOption({ label: 'DELETE' });
    await expect(page).toHaveURL(/[?&]method=DELETE/);
    await expect(rows).toHaveCount(1);
    await expect(rows.first()).toContainText('DELETE');

    await page.reload();
    await expect(page.getByRole('combobox', { name: 'Method', exact: true })).toHaveValue('DELETE');
    await expect(page).toHaveURL(/[?&]method=DELETE/);
    await expect(rows).toHaveCount(1);
    await expect(rows.first()).toContainText('DELETE');
  });

  test('a custom range with To before From keeps both and sends neither, and a time the API refuses in the address is left out', async ({ page }) => {
    const isListRead = (r: Request) => new URL(r.url()).pathname === '/api/v1/admin/logs' && r.method() === 'GET';
    const listed = page.waitForResponse((r) => isListRead(r.request()));
    await page.goto('/admin/logs');
    await listed;
    const time = page.getByRole('combobox', { name: 'Time range', exact: true });
    await time.selectOption({ label: 'Custom range' });
    const from = page.getByLabel('From', { exact: true });
    const to = page.getByLabel('To', { exact: true });

    const fromSent = page.waitForRequest((r) => isListRead(r) && new URL(r.url()).searchParams.has('from'));
    await from.fill('2026-12-17T10:00');
    await fromSent;
    // The next read is the one for the reversed pair.
    const reversedRead = page.waitForRequest(isListRead);
    await to.fill('2026-12-17T09:00');
    const reversed = await reversedRead;
    const sent = new URL(reversed.url()).searchParams;
    expect(sent.has('from'), 'the read sends from').toBe(false);
    expect(sent.has('to'), 'the read sends to').toBe(false);
    expect((await reversed.response())?.status()).toBe(200);
    // The editor keeps what was typed, and the address keeps both bounds.
    await expect(time).toHaveValue('custom');
    await expect(from).toHaveValue('2026-12-17T10:00');
    await expect(to).toHaveValue('2026-12-17T09:00');
    const address = new URL(page.url()).searchParams;
    expect(address.get('from')).toBeTruthy();
    expect(address.get('to')).toBeTruthy();

    // A date that does not exist, and a lower-case t and z, are not sent: the read answers without a 400.
    for (const bad of ['2026-02-30T10:00:00Z', '2026-12-17t10:00:00z']) {
      const read = page.waitForResponse((r) => isListRead(r.request()));
      await page.goto(`/admin/logs?from=${bad}`);
      const answer = await read;
      expect(new URL(answer.url()).searchParams.has('from'), bad).toBe(false);
      expect(answer.status(), bad).toBe(200);
      await expect(time).toHaveValue('');
      await expect(from).toHaveCount(0);
    }
  });

  test("a user filter's chip names the user once a row of theirs is loaded, and keeps the ID for a user with none", async ({ page, request }) => {
    test.setTimeout(60000);
    const token = getAdminToken();
    const me = await api.getMe(request, token);
    const { marker } = await markerEntry(request, token);

    await page.goto(`/admin/logs?q=${marker}&user=${me.id}`);
    await expect(page.getByRole('row').filter({ hasText: 'GET' })).toHaveCount(1);
    await expect(page.getByRole('button', { name: `Remove filter User: ${me.email}`, exact: true })).toBeVisible();

    const nobody = randomUUID();
    const listed = page.waitForResponse((r) => new URL(r.url()).pathname === '/api/v1/admin/logs' && r.request().method() === 'GET');
    await page.goto(`/admin/logs?q=${marker}&user=${nobody}`);
    await listed;
    await expect(page.getByText('No log entries match these filters.', { exact: true })).toBeVisible();
    await expect(page.getByRole('button', { name: `Remove filter User: ${nobody}`, exact: true })).toBeVisible();
  });

  test('a changed filter keeps the old rows up, busy and with no spinner, until the new list lands', async ({ page, request }) => {
    test.setTimeout(60000);
    const { marker } = await markerEntry(request, getAdminToken());
    await page.goto(`/admin/logs?q=${marker}`);
    const rows = page.getByRole('row').filter({ hasText: 'GET' });
    await expect(rows).toHaveCount(1);
    // While a list loads, the table's box is the page's one busy element; a settled list has none.
    const box = page.locator('[aria-busy="true"]');
    await expect(box).toHaveCount(0);

    // The next list read waits until the test lets it go.
    let release = () => {};
    const held = new Promise<void>((resolve) => {
      release = resolve;
    });
    await page.route(
      (url) => url.pathname === '/api/v1/admin/logs',
      async (route) => {
        await held;
        await route.continue();
      },
    );
    await page.getByRole('combobox', { name: 'Method', exact: true }).selectOption({ label: 'DELETE' });
    await expect(box).toHaveCount(1);
    // The old rows stay up, out of reach of the keyboard as well as the mouse.
    await expect(box).toHaveAttribute('inert', '');
    await expect(rows).toHaveCount(1);
    await expect(box.locator('svg.animate-spin')).toHaveCount(0);

    release();
    await expect(box).toHaveCount(0);
    await expect(page.getByText('No log entries match these filters.', { exact: true })).toBeVisible();
    await expect(rows).toHaveCount(0);
  });

  test('does not record its own reads', async ({ page, request }) => {
    test.setTimeout(60000);
    const token = getAdminToken();
    // The server's clock, not the runner's: the marker's entry is stamped before the page's first read.
    const since = (await markerEntry(request, token)).entry.time as string;
    const listRead = page.waitForResponse((r) => new URL(r.url()).pathname === '/api/v1/admin/logs' && r.request().method() === 'GET');
    await page.goto('/admin/logs');
    await expect(page.getByRole('heading', { name: 'Server log', exact: true })).toBeVisible();
    expect((await listRead).status()).toBe(200);
    // The list, the stats and the retention card's reads have all answered once the page's traffic stops.
    await page.waitForLoadState('networkidle');

    // The retention card's read is recorded, so the page's traffic does reach the log.
    await expect
      .poll(async () => (await api.listServerLogs(request, token, { q: 'server_log_retention', from: since })).data.length, ENTRY_WAIT)
      .toBeGreaterThan(0);
    // Entries land in batches, and a read of the page's could still be in a later one: a marker made after the
    // page's last read is listed only once the batches before it have landed.
    await markerEntry(request, token);

    // `expect.poll` would stop at the first empty answer: read several times, a second apart, and each must be empty.
    for (let i = 0; i < 3; i++) {
      if (i > 0) await page.waitForTimeout(1000);
      const own = (await api.listServerLogs(request, token, { q: 'admin/logs', from: since })).data;
      expect(own.filter((e) => String(e.name).startsWith('/api/v1/admin/logs')), `read ${i + 1}`).toEqual([]);
    }
  });

  test('retention saves and resets', async ({ page, request }) => {
    const token = getAdminToken();
    // Start from saved values, so Reset visibly changes them.
    await api.setServerLogRetention(request, token, { max_age_days: 90, max_size_mb: 2048 });

    await page.goto('/admin/logs');
    const card = retention(page);
    const days = card.getByLabel('Keep entries for (days)', { exact: true });
    const save = card.getByRole('button', { name: 'Save', exact: true });
    await expect(days).toHaveValue('90');
    await expect(card.getByLabel('Keep at most (MB)', { exact: true })).toHaveValue('2048');

    await days.fill('7');
    await save.click();
    await expect(card.getByText('Saved', { exact: true })).toBeVisible();
    expect(await api.getServerLogRetention(request, token)).toEqual({ max_age_days: 7, max_size_mb: 2048 });

    await days.fill('0');
    await expect(card.getByText('Enter a whole number of days from 1 to 3650.', { exact: true })).toBeVisible();
    await expect(save).toBeDisabled();

    await card.getByRole('button', { name: 'Reset to defaults', exact: true }).click();
    await expect(days).toHaveValue('30');
    await expect(card.getByLabel('Keep at most (MB)', { exact: true })).toHaveValue('1024');
    await expect(card.getByText('Enter a whole number of days from 1 to 3650.', { exact: true })).toHaveCount(0);
    expect(await api.getServerLogRetention(request, token)).toEqual({ max_age_days: 30, max_size_mb: 1024 });
  });

  test('a non-admin cannot open it', async ({ browser, request, testUser }) => {
    const context = await browser.newContext({
      storageState: { cookies: [], origins: [{ origin: BASE_URL, localStorage: [{ name: 'weaver_token', value: testUser.token }] }] },
    });
    try {
      const page = await context.newPage();
      await page.goto('/admin/logs');
      await expect(page).toHaveURL(/\/projects/);
      await expect(page).not.toHaveURL(/\/admin\/logs/);
      // The admin route sends a non-admin to the project list.
      await expect(page.getByRole('heading', { level: 1, name: 'Projects', exact: true })).toBeVisible();
    } finally {
      await context.close();
    }
    const res = await request.get(`${BASE_URL}/api/v1/admin/logs`, { headers: { Authorization: `Bearer ${testUser.token}` } });
    expect(res.status()).toBe(403);
  });
});
