import { test as base, expect } from '../../lib/fixtures';
import { getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';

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

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';
const KEY = 'sk-ant-e2e-0002';
// Nothing listens on port 9, so a check that reaches the model fails as unreachable.
const UNREACHABLE_BASE_URL = 'http://127.0.0.1:9';

/** The card on System Settings, Features, with the page settled. */
async function gotoFeatures(page: any) {
  await page.goto('/admin/features');
  await page.waitForLoadState('networkidle');
  await dismissWelcomeModal(page);
  const card = page.getByTestId('item-checks-card');
  await expect(card).toBeVisible();
  return card;
}

/** PUT /admin/settings/<key> without throwing on a refusal, so a test can read the status and body. */
async function putSetting(request: any, key: string, value: unknown) {
  return request.put(`${BASE_URL}/api/v1/admin/settings/${key}`, {
    headers: { Authorization: `Bearer ${getAdminToken()}` },
    data: { value },
  });
}

/**
 * The Ollama stub answers no /api/tags, so the server keeps `ollama_available` false and rewrites
 * it every 60 s, and semantic search refuses to turn on without it. Set the flag and turn the
 * switch on straight after; a probe that lands between the two makes the second call answer 400,
 * so the pair is tried up to three times.
 */
async function enableSemanticSearch(request: any) {
  let last = '';
  for (let attempt = 0; attempt < 3; attempt++) {
    await api.setSystemSetting(request, getAdminToken(), 'ollama_available', true);
    const res = await putSetting(request, 'feature_semantic_search', true);
    if (res.ok()) return;
    last = `${res.status()}: ${await res.text()}`;
    if (res.status() !== 400) break;
  }
  throw new Error(`Enable semantic search failed (${last})`);
}

// The switch, the model provider and semantic search are instance-wide settings, so the tests run
// serially and each builds on the state the one before it left. No test calls the model for real.
test.describe.configure({ mode: 'serial' });

test.describe('Item checks card', () => {
  let projectKey = '';

  test.beforeAll(async ({ request }) => {
    const adminToken = getAdminToken();
    await api.deleteModelProvider(request, adminToken);
    // The items exist before semantic search goes on: turning it on publishes the backfill, which
    // indexes them, whereas an item made just after is indexed only once the server's 60 s flag
    // cache has turned.
    projectKey = 'IC' + Date.now().toString(36).slice(-3).toUpperCase();
    await api.createProject(request, adminToken, projectKey, 'Item checks E2E');
    await api.createWorkItem(request, adminToken, projectKey, {
      title: 'Rotate the staging database credentials',
      type: 'task',
      description: 'The staging postgres credentials have not been rotated this quarter.',
    });
    await api.createWorkItem(request, adminToken, projectKey, {
      title: 'Rotate staging postgres passwords',
      type: 'task',
      description: 'Rotate the passwords of the staging database before the audit.',
    });
  });

  // Each step restores one global and is tried on its own, so a failure in one leaves the rest done.
  test.afterAll(async ({ request }) => {
    const adminToken = getAdminToken();
    const steps: Array<() => Promise<unknown>> = [
      () => api.setSystemSetting(request, adminToken, 'feature_item_checks', false),
      () => api.setSystemSetting(request, adminToken, 'feature_semantic_search', false),
      () => api.setSystemSetting(request, adminToken, 'ollama_available', false),
      () => api.deleteModelProvider(request, adminToken),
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

  test('blocked by semantic search', async ({ page, request }) => {
    const card = await gotoFeatures(page);

    await expect(card.getByTestId('item-checks-sends')).toBeVisible();
    await expect(card.getByRole('switch')).toBeDisabled();
    await expect(card.getByTestId('item-checks-blocker')).toHaveText('Turn on semantic search first.');

    const res = await putSetting(request, 'feature_item_checks', true);
    expect(res.status()).toBe(400);
    expect((await res.json()).error.error_key).toBe('item_checks_needs_semantic_search');
  });

  test('blocked by the model provider key', async ({ page, request }) => {
    await enableSemanticSearch(request);
    const card = await gotoFeatures(page);

    await expect(card.getByRole('switch')).toBeDisabled();
    await expect(card.getByTestId('item-checks-blocker')).toHaveText(
      'Save a model provider key on the Integrations page first.',
    );

    const res = await putSetting(request, 'feature_item_checks', true);
    expect(res.status()).toBe(400);
    expect((await res.json()).error.error_key).toBe('item_checks_needs_model_key');
  });

  test('turning it on says what is sent', async ({ page, request }) => {
    await api.setModelProvider(request, getAdminToken(), { api_key: KEY, base_url: UNREACHABLE_BASE_URL });
    const card = await gotoFeatures(page);

    const toggle = card.getByRole('switch');
    await expect(toggle).toBeEnabled();
    await expect(card.getByTestId('item-checks-blocker')).toHaveCount(0);
    await toggle.click();

    const dialog = page.getByRole('dialog');
    await expect(dialog.getByRole('heading', { name: 'Turn on item checks?' })).toBeVisible();
    await expect(dialog).toContainText(
      'Turning this on sends the title, description and comments, internal ones included, of every open item and its nearest items in every project to the model provider. Attachments are never sent.',
    );
    await dialog.getByTestId('item-checks-confirm').click();

    await expect(toggle).toHaveAttribute('aria-checked', 'true');
    expect((await api.getPublicSettings(request)).feature_item_checks).toBe(true);
    await expect(card.getByTestId('item-checks-waiting')).toBeVisible();
  });

  test('the key cannot be removed while item checks are on', async ({ page, request }) => {
    await page.goto('/admin/integrations');
    await page.waitForLoadState('networkidle');
    await dismissWelcomeModal(page);
    await expect(page.getByTestId('model-provider-card')).toBeVisible();

    await page.getByTestId('model-provider-remove').click();
    await page.getByTestId('model-provider-remove-confirm').click();

    await expect(page.getByTestId('model-provider-error')).toHaveText(
      'Turn item checks off before removing the model provider key.',
    );
    const saved = await api.getModelProvider(request, getAdminToken());
    expect(saved.api_key).not.toBe('');
  });

  test('pauses when the provider cannot be reached', async ({ page, request }) => {
    test.setTimeout(240_000);
    const adminToken = getAdminToken();

    // A check reaches the model only once both items are indexed and due. The embedding backfill
    // may not have reached an item when the switch went on, so ask for every item again between
    // reads: the ones it had not reached are tried again.
    await expect
      .poll(
        async () => {
          const status = await api.getItemChecksStatus(request, adminToken);
          if (status.paused?.reason !== 'unavailable') await api.recheckItemChecks(request, adminToken);
          return status.paused?.reason ?? null;
        },
        { timeout: 200_000, intervals: [3_000] },
      )
      .toBe('unavailable');

    const card = await gotoFeatures(page);
    await expect(card.getByTestId('item-checks-paused')).toContainText("can't be reached");
  });

  test('Check all again queues every open item', async ({ page }) => {
    const card = await gotoFeatures(page);

    await card.getByTestId('item-checks-recheck').click();
    await expect(card.getByTestId('item-checks-recheck-done')).toHaveText(
      'Every open item is queued to be checked again.',
    );
  });

  test('turning semantic search off turns item checks off', async ({ page, request }) => {
    await api.setSystemSetting(request, getAdminToken(), 'feature_semantic_search', false);
    const card = await gotoFeatures(page);

    const toggle = card.getByRole('switch');
    await expect(toggle).toHaveAttribute('aria-checked', 'false');
    await expect(toggle).toBeDisabled();
    await expect(card.getByTestId('item-checks-blocker')).toHaveText('Turn on semantic search first.');
    expect((await api.getPublicSettings(request)).feature_item_checks).toBe(false);
  });
});
