import { test, expect } from '../../lib/fixtures';

test.describe('Login', () => {
  // Login tests need a fresh browser with no stored auth
  test.use({ storageState: { cookies: [], origins: [] } });

  test('successful login with email and password', async ({ testUser, page }) => {
    await page.goto('/');

    await page.getByLabel('Email').fill(testUser.email);
    await page.getByLabel('Password').fill(testUser.password);
    await page.getByRole('button', { name: 'Sign in', exact: true }).click();
    await expect(page).not.toHaveURL(/login/, { timeout: 10000 });
  });

  test('shows error with invalid credentials', async ({ testUser, page }) => {
    await page.goto('/');

    await page.getByLabel('Email').fill(testUser.email);
    await page.getByLabel('Password').fill('wrongpassword');
    await page.getByRole('button', { name: 'Sign in', exact: true }).click();

    await expect(page.getByText('Invalid email or password.', { exact: true })).toBeVisible({ timeout: 5000 });
    await expect(page).toHaveURL(/login/);
  });

  test('says in the reader\'s language that the credentials are wrong', async ({ testUser, page }) => {
    await page.addInitScript(() => localStorage.setItem('weaver_language', 'de'));
    await page.goto('/');

    await page.getByLabel('E-Mail').fill(testUser.email);
    await page.getByLabel('Passwort').fill('wrongpassword');
    await page.getByRole('button', { name: 'Anmelden', exact: true }).click();

    await expect(page.getByText('Ungültige E-Mail-Adresse oder ungültiges Passwort.', { exact: true })).toBeVisible({ timeout: 5000 });
  });
});
