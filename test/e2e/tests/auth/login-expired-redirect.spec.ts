import { test, expect } from '../../lib/fixtures';

test.describe('Login after an expired sign-in', () => {
  // Need fresh browser with no stored auth for login tests
  test.use({ storageState: { cookies: [], origins: [] } });

  test('an expired sign-in on a deep link ends on that link after signing in', async ({ testUser, page }) => {
    // A signed-out page: the login page is reachable without a token, and it
    // lets us store one the API will not accept.
    await page.goto('/login');
    await page.evaluate(() => localStorage.setItem('weaver_token', 'expired.token.value'));

    // The feed's first API call answers 401, and the client sends the browser
    // to the login page carrying the page it was on.
    await page.goto('/user/feed');
    await expect(page).toHaveURL(/\/login\?next=%2Fuser%2Ffeed$/, { timeout: 10000 });

    // Sign in again
    await page.getByLabel('Email').fill(testUser.email);
    await page.getByLabel('Password').fill(testUser.password);
    await page.getByRole('button', { name: 'Sign in', exact: true }).click();

    await expect(page).toHaveURL(/\/user\/feed$/, { timeout: 10000 });
  });
});
