import { expect, getAdminToken } from '../../lib/fixtures';
import { adminTest as test, dismissWelcomeModal } from '../../lib/admin';
import * as api from '../../lib/api';

async function attach(page: any, testInfo: any, name: string) {
  const screenshot = await page.screenshot();
  await testInfo.attach(name, { body: screenshot, contentType: 'image/png' });
}

/** Navigate to integrations page and wait for SMTP config to load */
// The Integrations page holds other cards with switches (the AI assistant's), so
// find the SMTP card's own.
function smtpToggle(page: any) {
  return page
    .locator('div.rounded-lg')
    .filter({ hasText: 'Configure outbound email delivery and optional IMAP integration.' })
    .getByRole('switch');
}

// The page holds other cards with a Save button (the model provider's), so save
// through the SMTP card's own.
function smtpCard(page: any) {
  return page.getByRole('region', { name: 'Email (SMTP)', exact: true });
}

async function gotoIntegrations(page: any) {
  await page.goto('/admin/integrations');
  await page.waitForLoadState('networkidle');
  await dismissWelcomeModal(page);
  // Expand the SMTP card so fields are visible
  await page.getByRole('heading', { name: 'SMTP' }).click();
}

// SMTP config is a shared global resource — tests must run serially
test.describe.configure({ mode: 'serial' });

test.describe('SMTP Configuration', () => {
  // Reset SMTP config before each test to start fresh
  test.beforeEach(async ({ request }) => {
    const adminToken = getAdminToken();
    await api.resetSMTPConfig(request, adminToken);
  });

  test('displays SMTP configuration page with disabled state', async ({ page }, testInfo) => {
    await gotoIntegrations(page);

    // Heading is visible
    await expect(page.getByRole('heading', { name: 'SMTP' })).toBeVisible();

    // Toggle is off (config was reset to disabled)
    const toggle = smtpToggle(page);
    await expect(toggle).toHaveAttribute('aria-checked', 'false');

    // Fields should be visible
    await expect(page.getByLabel('SMTP Host')).toBeVisible();
    await expect(page.getByLabel('SMTP Port')).toBeVisible();
    await expect(page.getByLabel('Username')).toBeVisible();
    await expect(page.getByLabel('Password')).toBeVisible();

    await attach(page, testInfo, '01-default-state');
  });

  test('enables SMTP and saves configuration', async ({ page }, testInfo) => {
    await gotoIntegrations(page);

    // Enable SMTP
    await smtpToggle(page).click();

    // Fill in SMTP fields
    await page.getByLabel('SMTP Host').fill('smtp.example.com');
    await page.getByLabel('SMTP Port').fill('587');
    await page.getByLabel('Username').fill('testuser@example.com');
    await page.getByLabel('Password').fill('secret-password');
    await page.getByLabel('From Address').fill('noreply@example.com');
    await page.getByLabel('From Name').fill('Weaver Test');

    // Scoped by name: the page also renders the GitHub App card's grant select.
    await page.getByRole('combobox', { name: 'Encryption', exact: true }).selectOption('tls');

    // Fill IMAP fields
    await page.getByLabel('IMAP Host').fill('imap.example.com');
    await page.getByLabel('IMAP Port').fill('993');

    await attach(page, testInfo, '02-filled-form');

    // Save
    await smtpCard(page).getByRole('button', { name: 'Save', exact: true }).click();

    // Wait for success message
    await expect(page.getByText('SMTP settings saved.')).toBeVisible();
    await attach(page, testInfo, '03-saved');
  });

  test('masks password and loads fields after save', async ({ request, page }, testInfo) => {
    // Save config via API first
    const adminToken = getAdminToken();
    await api.setSMTPConfig(request, adminToken, {
      enabled: true,
      smtp_host: 'smtp.example.com',
      smtp_port: 587,
      imap_host: '',
      imap_port: 993,
      username: 'user@example.com',
      password: 'my-secret-pass',
      encryption: 'starttls',
      from_address: 'noreply@example.com',
      from_name: 'Weaver',
    });

    await gotoIntegrations(page);

    // Password should be masked
    await expect(page.getByLabel('Password')).toHaveValue('••••••••');

    // Verify other fields loaded correctly
    await expect(page.getByLabel('SMTP Host')).toHaveValue('smtp.example.com');
    await expect(page.getByLabel('Username')).toHaveValue('user@example.com');
    await expect(page.getByLabel('From Address')).toHaveValue('noreply@example.com');
    await expect(page.getByLabel('From Name')).toHaveValue('Weaver');

    // Toggle should be on
    await expect(smtpToggle(page)).toHaveAttribute('aria-checked', 'true');
    await attach(page, testInfo, '01-loaded-config');
  });

  test('preserves password when saving without changing it', async ({ request, page }, testInfo) => {
    // Save config via API
    const adminToken = getAdminToken();
    await api.setSMTPConfig(request, adminToken, {
      enabled: true,
      smtp_host: 'smtp.example.com',
      smtp_port: 587,
      imap_host: '',
      imap_port: 993,
      username: 'user@example.com',
      password: 'original-password',
      encryption: 'starttls',
      from_address: 'noreply@example.com',
      from_name: '',
    });

    await gotoIntegrations(page);

    // Change the from name without touching password
    await page.getByLabel('From Name').fill('Updated Name');
    await smtpCard(page).getByRole('button', { name: 'Save', exact: true }).click();
    await expect(page.getByText('SMTP settings saved.')).toBeVisible();

    // Reload and wait for data to load
    await page.reload();
    await page.waitForLoadState('networkidle');
    await page.getByRole('heading', { name: 'SMTP' }).click();

    // Verify password is still masked and from name persisted
    await expect(page.getByLabel('Password')).toHaveValue('••••••••');
    await expect(page.getByLabel('From Name')).toHaveValue('Updated Name');
    await attach(page, testInfo, '01-password-preserved');
  });

  test('clears password field on focus for new input', async ({ request, page }, testInfo) => {
    // Save config via API
    const adminToken = getAdminToken();
    await api.setSMTPConfig(request, adminToken, {
      enabled: true,
      smtp_host: 'smtp.example.com',
      smtp_port: 587,
      imap_host: '',
      imap_port: 993,
      username: 'user@example.com',
      password: 'old-password',
      encryption: 'starttls',
      from_address: 'noreply@example.com',
      from_name: '',
    });

    await gotoIntegrations(page);

    // Focus the password field — should clear the mask
    const passwordInput = page.getByLabel('Password');
    await expect(passwordInput).toHaveValue('••••••••');
    await passwordInput.focus();
    await expect(passwordInput).toHaveValue('');
    await attach(page, testInfo, '01-password-cleared-on-focus');
  });

  test('a password field left blank shows the mask again and leaves the form as saved', async ({ request, page }) => {
    await api.setSMTPConfig(request, getAdminToken(), {
      enabled: true,
      smtp_host: 'smtp.example.com',
      smtp_port: 587,
      imap_host: '',
      imap_port: 993,
      username: 'user@example.com',
      password: 'kept-password',
      encryption: 'starttls',
      from_address: 'noreply@example.com',
      from_name: '',
    });

    await gotoIntegrations(page);

    const passwordInput = page.getByLabel('Password', { exact: true });
    await expect(passwordInput).toHaveValue('••••••••');
    await passwordInput.focus();
    await expect(passwordInput).toHaveValue('');
    await page.keyboard.press('Tab');

    // The form is the saved one again: nothing to save or cancel, and the stored settings can be tested.
    await expect(passwordInput).toHaveValue('••••••••');
    const card = smtpCard(page);
    await expect(card.getByRole('button', { name: 'Save', exact: true })).toBeDisabled();
    await expect(card.getByRole('button', { name: 'Cancel', exact: true })).toHaveCount(0);
    await expect(card.getByRole('button', { name: 'Send test e-mail', exact: true })).toBeEnabled();
  });

  test('toggles form field interactivity', async ({ page }, testInfo) => {
    await gotoIntegrations(page);

    // SMTP is off by default — verify fields are not interactive
    const toggle = smtpToggle(page);
    await expect(toggle).toHaveAttribute('aria-checked', 'false');

    // Enable SMTP
    await toggle.click();
    await expect(toggle).toHaveAttribute('aria-checked', 'true');

    // Fields should be interactive when enabled
    await page.getByLabel('SMTP Host').fill('test-host');
    await expect(page.getByLabel('SMTP Host')).toHaveValue('test-host');

    // Disable SMTP
    await toggle.click();
    await expect(toggle).toHaveAttribute('aria-checked', 'false');

    await attach(page, testInfo, '01-toggle-interactivity');
  });

  test('persists encryption selection', async ({ page }, testInfo) => {
    await gotoIntegrations(page);

    // Enable SMTP and fill required fields
    await smtpToggle(page).click();
    await page.getByLabel('SMTP Host').fill('smtp.example.com');
    await page.getByLabel('SMTP Port').fill('465');
    await page.getByLabel('Username').fill('user@example.com');
    await page.getByLabel('Password').fill('pass');
    await page.getByLabel('From Address').fill('noreply@example.com');

    // Select TLS encryption
    await page.getByRole('combobox', { name: 'Encryption', exact: true }).selectOption('tls');

    // Save
    await smtpCard(page).getByRole('button', { name: 'Save', exact: true }).click();
    await expect(page.getByText('SMTP settings saved.')).toBeVisible();

    // Reload and verify encryption persisted
    await page.reload();
    await page.waitForLoadState('networkidle');
    await page.getByRole('heading', { name: 'SMTP' }).click();
    await expect(page.getByRole('combobox', { name: 'Encryption', exact: true })).toHaveValue('tls');
    await attach(page, testInfo, '01-encryption-persisted');
  });

  test('non-admin user cannot access integrations page', async ({ page, testUser }, testInfo) => {
    await page.goto('/');
    await dismissWelcomeModal(page);

    // Inject regular user token
    await page.evaluate((token: string) => {
      localStorage.setItem('weaver_token', token);
    }, testUser.token);

    // Try to access admin page
    await page.goto('/admin/integrations');
    await page.waitForLoadState('networkidle');

    // Should not see the SMTP heading
    await expect(page.getByRole('heading', { name: 'SMTP' })).not.toBeVisible();
    await attach(page, testInfo, '01-non-admin-blocked');
  });
});
