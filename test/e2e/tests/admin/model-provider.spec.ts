import { expect, getAdminToken } from '../../lib/fixtures';
import { adminTest as test, dismissWelcomeModal } from '../../lib/admin';
import * as api from '../../lib/api';

async function gotoIntegrations(page: any) {
  await page.goto('/admin/integrations');
  await page.waitForLoadState('networkidle');
  await dismissWelcomeModal(page);
  await expect(page.getByTestId('model-provider-card')).toBeVisible();
}

const MASK = '••••••••';
const KEY = 'sk-ant-e2e-0001';

// The model provider is one global setting, so the tests run serially and each
// builds on the state the one before it left. No test calls the model.
test.describe.configure({ mode: 'serial' });

test.describe('Model provider card', () => {
  test.beforeAll(async ({ request }) => {
    await api.deleteModelProvider(request, getAdminToken());
  });

  test.afterAll(async ({ request }) => {
    await api.deleteModelProvider(request, getAdminToken());
  });

  test('empty state shows the default model and no key', async ({ page }) => {
    await gotoIntegrations(page);

    await expect(page.getByTestId('model-provider-model')).toHaveValue('claude-haiku-5-5');
    await expect(page.getByTestId('model-provider-key')).toHaveValue('');
    await expect(page.getByTestId('model-provider-key-status')).toHaveText('No key saved.');
    await expect(page.getByTestId('model-provider-save')).toBeDisabled();
    await expect(page.getByTestId('model-provider-remove')).toHaveCount(0);
  });

  test('saving a key stores it and shows the mask after a reload', async ({ page, request }) => {
    await gotoIntegrations(page);

    await page.getByTestId('model-provider-key').fill(KEY);
    await expect(page.getByTestId('model-provider-save')).toBeEnabled();
    await page.getByTestId('model-provider-save').click();
    await expect(page.getByText('Model provider saved.')).toBeVisible();

    await page.reload();
    await page.waitForLoadState('networkidle');
    await expect(page.getByTestId('model-provider-key')).toHaveValue(MASK);
    await expect(page.getByTestId('model-provider-key-status')).toHaveText('A key is saved.');

    const saved = await api.getModelProvider(request, getAdminToken());
    expect(saved.api_key).toBe(MASK);
  });

  test('the key never comes back from the API', async ({ request }) => {
    const adminToken = getAdminToken();

    const raw = await api.getSystemSettingRaw(request, adminToken, 'model_provider');
    // An unset setting has no value: say so, instead of a TypeError on the next line.
    expect(raw.value, 'the model_provider setting is stored').toBeDefined();
    expect(raw.value.api_key).toBe(MASK);
    expect(raw.text).not.toContain(KEY);

    const dedicated = await api.getModelProvider(request, adminToken);
    expect(JSON.stringify(dedicated)).not.toContain(KEY);
  });

  test('changing the model keeps the saved key', async ({ page }) => {
    await gotoIntegrations(page);

    await page.getByTestId('model-provider-model').fill('claude-sonnet-5-5');
    await page.getByTestId('model-provider-save').click();
    await expect(page.getByText('Model provider saved.')).toBeVisible();

    await page.reload();
    await page.waitForLoadState('networkidle');
    await expect(page.getByTestId('model-provider-model')).toHaveValue('claude-sonnet-5-5');
    await expect(page.getByTestId('model-provider-key')).toHaveValue(MASK);
  });

  test("a stored key's field left blank shows the mask again", async ({ page }) => {
    await gotoIntegrations(page);
    const key = page.getByTestId('model-provider-key');
    await expect(key).toHaveValue(MASK);

    // A focus empties the field for a new key; leaving it blank keeps the stored one.
    await key.focus();
    await expect(key).toHaveValue('');
    await page.keyboard.press('Tab');

    await expect(key).toHaveValue(MASK);
    await expect(page.getByTestId('model-provider-save')).toBeDisabled();
  });

  test('a bad base URL is refused with its message', async ({ page, request }) => {
    await gotoIntegrations(page);

    await page.getByTestId('model-provider-base-url').fill('ftp://gateway');
    await page.getByTestId('model-provider-save').click();
    await expect(page.getByTestId('model-provider-error')).toHaveText(
      'The base URL must be an http or https address with no sign-in, query or fragment.',
    );

    const saved = await api.getModelProvider(request, getAdminToken());
    expect(saved.base_url).toBe('');
  });

  test('removing the key empties the card', async ({ page, request }) => {
    await gotoIntegrations(page);

    await page.getByTestId('model-provider-remove').click();
    await page.getByTestId('model-provider-remove-confirm').click();

    await expect(page.getByTestId('model-provider-key-status')).toHaveText('No key saved.');
    await expect(page.getByTestId('model-provider-key')).toHaveValue('');

    const saved = await api.getModelProvider(request, getAdminToken());
    expect(saved.api_key).toBe('');
  });
});
