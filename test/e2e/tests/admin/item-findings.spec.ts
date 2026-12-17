import { test as base, expect } from '../../lib/fixtures';
import { getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';
import { withCleanup } from '../../lib/cleanup';

// Override storageState to inject the admin token instead of the regular test user
const test = base.extend({
  storageState: async ({}, use) => {
    const adminToken = getAdminToken();
    const state = {
      cookies: [],
      origins: [
        {
          origin: process.env.BASE_URL || 'http://localhost:5173',
          localStorage: [{ name: 'weaver_token', value: adminToken }],
        },
      ],
    };
    await use(state as any);
  },
});

async function dismissWelcomeModal(page: any) {
  const heading = page.getByRole('heading', { name: 'Welcome' });
  if (await heading.isVisible({ timeout: 1000 }).catch(() => false)) {
    const checkbox = page.getByRole('checkbox', { name: "Don't show this again" });
    if (await checkbox.isVisible({ timeout: 500 }).catch(() => false)) {
      await checkbox.check();
    }
    await page.keyboard.press('Escape');
    await heading.waitFor({ state: 'hidden', timeout: 2000 }).catch(() => {});
  }
}

const TITLE_A = 'Ship the importer on Friday';
const TITLE_B = 'Move the importer launch';
const TITLE_D = 'Unrelated cleanup';

/** A GET of an items list (project or global) that sends `has_problems=true`, or leaves it out. */
function itemsListResponse(page: any, withProblems: boolean) {
  return page.waitForResponse((res: any) => {
    const url = new URL(res.url());
    return (
      res.request().method() === 'GET' &&
      url.pathname.endsWith('/items') &&
      url.searchParams.has('has_problems') === withProblems
    );
  });
}

/** A GET of one item's findings, which the item page sends after every change to them. */
function findingsResponse(page: any) {
  return page.waitForResponse(
    (res: any) => res.request().method() === 'GET' && new URL(res.url()).pathname.endsWith('/findings'),
  );
}

// The model provider and the item checks, semantic search and Ollama switches are instance-wide
// settings, and item-checks.spec.ts switches the same ones (its project runs first), so the tests
// run serially, each building on the findings the one before it left.
test.describe.configure({ mode: 'serial' });

test.describe('Item check findings', () => {
  let projectKey = '';
  let itemA: { item_number: number; display_id: string };
  let itemB: { item_number: number; display_id: string };

  test.beforeAll(async ({ request }) => {
    // The first check of an item without an embedding is deferred, and every later mark (the
    // embedding written, the switch turned on, the backfill finished) brings it forward: allow for
    // the backfill and the worker's tick.
    test.setTimeout(240_000);
    const adminToken = getAdminToken();
    // item-checks.spec.ts leaves the paused state it ended in stored (ADEVT-1008).
    await api.deleteSystemSetting(request, adminToken, 'item_checks_status');
    await api.deleteModelProvider(request, adminToken);

    // The items exist before semantic search goes on: turning it on publishes the backfill, which
    // indexes them, whereas an item made just after is indexed only once the server's 60 s flag
    // cache has turned.
    projectKey = 'IF' + Date.now().toString(36).slice(-3).toUpperCase();
    await api.createProject(request, adminToken, projectKey, 'Item findings E2E');
    itemA = await api.createWorkItem(request, adminToken, projectKey, {
      title: TITLE_A,
      type: 'task',
      description: 'The importer ships to customers on Friday.',
    });
    itemB = await api.createWorkItem(request, adminToken, projectKey, {
      title: TITLE_B,
      type: 'task',
      // The model stub answers a check from these lines (test/e2e/stubs/model/server.mjs).
      description: [
        'The importer launch moves to the following week.',
        `stub-finding: conflict ${itemA.display_id} high`,
        `stub-finding: stale ${itemA.display_id} medium`,
      ].join('\n'),
    });
    await api.createWorkItem(request, adminToken, projectKey, {
      title: TITLE_D,
      type: 'task',
      description: 'Tidy the old build scripts.',
    });

    await api.setModelProvider(request, adminToken, { api_key: 'sk-ant-e2e-0003', base_url: 'http://model-stub:8080' });
    await api.enableSemanticSearch(request, adminToken);
    await api.setSystemSetting(request, adminToken, 'feature_item_checks', true);

    await expect
      .poll(async () => (await api.listFindings(request, adminToken, projectKey, itemB.item_number)).length, {
        timeout: 180_000,
        intervals: [3_000],
      })
      .toBe(2);
  });

  // Each step restores one global and is tried on its own, so a failure in one leaves the rest done.
  test.afterAll(async ({ request }) => {
    const adminToken = getAdminToken();
    const steps: Array<() => Promise<unknown>> = [
      () => api.setSystemSetting(request, adminToken, 'feature_item_checks', false),
      () => api.setSystemSetting(request, adminToken, 'feature_semantic_search', false),
      () => api.setSystemSetting(request, adminToken, 'ollama_available', false),
      () => api.deleteModelProvider(request, adminToken),
      () => api.deleteSystemSetting(request, adminToken, 'item_checks_status'),
      // The admin directory lists projects by name, 20 to a page: this one is not left behind.
      () => (projectKey ? api.deleteProject(request, adminToken, projectKey) : Promise.resolve()),
    ];
    const failures: unknown[] = [];
    for (const step of steps) {
      try {
        await step();
      } catch (err) {
        failures.push(err);
      }
    }
    if (failures.length > 0) throw failures[0];
  });

  async function gotoItem(page: any, itemNumber: number) {
    const findings = findingsResponse(page);
    await page.goto(`/d/projects/${projectKey}/items/${itemNumber}`);
    await findings;
    await dismissWelcomeModal(page);
  }

  test('a finding shows on both items it names', async ({ page }) => {
    await gotoItem(page, itemB.item_number);

    const section = page.getByTestId('item-problems');
    await expect(section.getByRole('heading', { name: 'Possible problems (2)' })).toBeVisible();

    const conflict = section.locator('[data-testid="item-problem"][data-kind="conflict"]');
    await expect(conflict).toHaveCount(1);
    await expect(conflict).toContainText(itemA.display_id);
    await expect(conflict).toContainText(TITLE_A);
    await expect(conflict).toContainText(TITLE_B);
    await expect(conflict).toContainText(`stub conflict: ${itemB.display_id} and ${itemA.display_id}`);
    await expect(conflict).not.toContainText('Less certain');

    const stale = section.locator('[data-testid="item-problem"][data-kind="stale"]');
    await expect(stale).toHaveCount(1);
    await expect(stale).toContainText('Less certain');

    // A conflict reads the same from both items; a stale mark belongs to its subject alone.
    await gotoItem(page, itemA.item_number);
    const mirror = page.getByTestId('item-problems');
    await expect(mirror.getByRole('heading', { name: 'Possible problems (1)' })).toBeVisible();
    const mirrored = mirror.locator('[data-testid="item-problem"][data-kind="conflict"]');
    await expect(mirrored).toHaveCount(1);
    await expect(mirrored).toContainText(itemB.display_id);
    await expect(mirrored).toContainText(TITLE_B);
    await expect(mirror.locator('[data-testid="item-problem"][data-kind="stale"]')).toHaveCount(0);
  });

  test('dismissing and restoring a finding', async ({ page }) => {
    await gotoItem(page, itemA.item_number);
    const section = page.getByTestId('item-problems');
    await expect(section.getByTestId('item-problem')).toHaveCount(1);

    const dismissed = findingsResponse(page);
    await section.getByTestId('item-problem-dismiss').click();
    await dismissed;
    await expect(section.getByTestId('item-problems-dismissed-toggle')).toContainText('1 dismissed');
    await expect(section.getByTestId('item-problem')).toHaveCount(0);
    // With only a dismissed finding left, the heading says none is open, and the toggle stays.
    await expect(section.getByRole('heading', { name: 'No open problems', exact: true })).toBeVisible();

    // The finding is one record: its other item stops showing it too.
    await gotoItem(page, itemB.item_number);
    const other = page.getByTestId('item-problems');
    await expect(other.getByRole('heading', { name: 'Possible problems (1)' })).toBeVisible();
    await expect(other.locator('[data-testid="item-problem"][data-kind="conflict"]')).toHaveCount(0);
    await expect(other.locator('[data-testid="item-problem"][data-kind="stale"]')).toHaveCount(1);

    await gotoItem(page, itemA.item_number);
    const back = page.getByTestId('item-problems');
    await expect(back.getByRole('heading', { name: 'No open problems', exact: true })).toBeVisible();
    await back.getByTestId('item-problems-dismissed-toggle').click();
    const restored = findingsResponse(page);
    await back.getByTestId('item-problem-restore').click();
    await restored;
    await expect(back.locator('[data-testid="item-problem"][data-kind="conflict"]')).toHaveCount(1);
    await expect(back.getByTestId('item-problems-dismissed-toggle')).toHaveCount(0);
  });

  test("a failed dismiss shows its error in its finding's row, and the dismissed toggle clears it", async ({ page, request }) => {
    const adminToken = getAdminToken();
    await gotoItem(page, itemB.item_number);
    const section = page.getByTestId('item-problems');
    const conflict = section.locator('[data-testid="item-problem"][data-kind="conflict"]');
    const stale = section.locator('[data-testid="item-problem"][data-kind="stale"]');
    await expect(conflict).toHaveCount(1);
    await expect(stale).toHaveCount(1);
    await withCleanup(
      'failed dismiss',
      async () => {
        // One finding dismissed for real, so the section has its toggle.
        const dismissed = findingsResponse(page);
        await stale.getByTestId('item-problem-dismiss').click();
        await dismissed;
        const toggle = section.getByTestId('item-problems-dismissed-toggle');
        await expect(toggle).toContainText('1 dismissed');

        await page.route(
          (url) => url.pathname.endsWith('/dismiss'),
          (route) =>
            route.request().method() === 'POST'
              ? route.fulfill({ status: 500, contentType: 'application/json', body: '{}' })
              : route.fallback(),
        );
        const failed = page.waitForResponse((r) => r.request().method() === 'POST' && new URL(r.url()).pathname.endsWith('/dismiss'));
        await conflict.getByTestId('item-problem-dismiss').click();
        expect((await failed).status()).toBe(500);
        await expect(conflict.getByRole('alert')).toHaveText("Couldn't change the finding.");
        await expect(section.getByRole('alert')).toHaveCount(1);

        await toggle.click();
        await expect(toggle).toHaveAttribute('aria-expanded', 'true');
        await expect(section.getByRole('alert')).toHaveCount(0);
        await expect(conflict).toHaveCount(1);
      },
      async () => {
        // The next tests expect both of this item's findings open. Each restore runs whether or not another fails; the
        // first failure, the listing's included, is thrown once they have all run.
        const failures: unknown[] = [];
        try {
          const all = await api.listFindings(request, adminToken, projectKey, itemB.item_number, { includeDismissed: true });
          for (const f of all.filter((x) => x.dismissed_at)) {
            await api.restoreFinding(request, adminToken, projectKey, itemB.item_number, f.id).catch((e: unknown) => {
              failures.push(e);
            });
          }
        } catch (e) {
          failures.push(e);
        }
        if (failures.length > 0) throw failures[0];
      },
    );
  });

  test('the list filter keeps only items with problems', async ({ page }) => {
    const table = page.getByRole('table');
    const rowOf = (title: string) => table.getByRole('row').filter({ hasText: title });

    await page.goto(`/d/projects/${projectKey}/items`);
    await dismissWelcomeModal(page);
    await expect(rowOf(TITLE_A)).toBeVisible();
    await expect(rowOf(TITLE_B)).toBeVisible();
    await expect(rowOf(TITLE_D)).toBeVisible();

    const filtered = itemsListResponse(page, true);
    await page.getByLabel('Possible problems', { exact: true }).selectOption({ label: 'With possible problems' });
    await filtered;
    await expect(rowOf(TITLE_A).getByTestId('problems-badge')).toBeVisible();
    await expect(rowOf(TITLE_B).getByTestId('problems-badge')).toBeVisible();
    await expect(rowOf(TITLE_D)).toHaveCount(0);

    // The URL holds the filter, so a reload keeps it.
    await expect(page).toHaveURL(/has_problems=true/);
    const reloaded = itemsListResponse(page, true);
    await page.reload();
    await reloaded;
    await expect(page.getByLabel('Possible problems', { exact: true })).toHaveValue('true');
    await expect(rowOf(TITLE_A)).toBeVisible();
    await expect(rowOf(TITLE_D)).toHaveCount(0);

    // A saved search keeps it too.
    await page.locator('button[aria-label="Save current filters"]').first().click();
    const saveDialog = page.getByRole('dialog');
    await expect(saveDialog.getByRole('heading', { name: 'Save Search', exact: true })).toBeVisible();
    await saveDialog.getByPlaceholder('e.g. My open bugs').fill('With problems');
    await saveDialog.getByRole('button', { name: 'Save Search', exact: true }).click();
    await expect(saveDialog).not.toBeVisible();

    const cleared = itemsListResponse(page, false);
    await page.locator('button[aria-label="Clear all filters"]').first().click();
    await cleared;
    await expect(rowOf(TITLE_D)).toBeVisible();
    await expect(page).not.toHaveURL(/has_problems/);

    const selectorBtn = page
      .getByRole('group', { name: 'Saved Searches', exact: true })
      .getByRole('button', { expanded: false });
    await selectorBtn.click();
    const applied = itemsListResponse(page, true);
    await page.getByRole('button', { name: 'With problems' }).click();
    await applied;
    await expect(rowOf(TITLE_A)).toBeVisible();
    await expect(rowOf(TITLE_D)).toHaveCount(0);
    await expect(page).toHaveURL(/has_problems=true/);
  });

  test('the global items page filters the same way', async ({ page }) => {
    const table = page.getByRole('table');
    const rowOf = (title: string) => table.getByRole('row').filter({ hasText: title });

    await page.goto('/d/items');
    await dismissWelcomeModal(page);
    await expect(rowOf(TITLE_D)).toBeVisible();

    const filtered = itemsListResponse(page, true);
    await page.getByLabel('Possible problems', { exact: true }).selectOption({ label: 'With possible problems' });
    await filtered;
    await expect(rowOf(TITLE_A).getByTestId('problems-badge')).toBeVisible();
    await expect(rowOf(TITLE_B).getByTestId('problems-badge')).toBeVisible();
    await expect(rowOf(TITLE_D)).toHaveCount(0);
  });
});
