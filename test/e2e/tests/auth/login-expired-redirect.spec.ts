import { test, expect } from '../../lib/fixtures';
import * as api from '../../lib/api';

test.describe('Login after an expired sign-in', () => {
  // Need fresh browser with no stored auth for login tests
  test.use({ storageState: { cookies: [], origins: [] } });

  test('an expired sign-in on a deep link ends on that link after signing in', async ({ request, testUser, testProject, page }) => {
    // A signed-out page: the login page is reachable without a token, and it
    // lets us store one the API will not accept.
    await page.goto('/login');
    await page.evaluate(() => localStorage.setItem('weaver_token', 'expired.token.value'));

    // The link is the one a push notification opens, query included. The item page's first API call
    // answers 401, and the client sends the browser to the login page carrying the page it was on.
    const item = await api.createWorkItem(request, testUser.token, testProject.key, { title: 'Deep link item', type: 'task' });
    const deepLink = `/d/projects/${testProject.key}/items/${item.item_number}?tab=agent`;
    await page.goto(deepLink);
    await expect
      .poll(() => {
        const url = new URL(page.url());
        return url.pathname === '/login' ? url.searchParams.get('next') : url.pathname + url.search;
      }, { timeout: 10000 })
      .toBe(deepLink);

    // Sign in again
    await page.getByLabel('Email').fill(testUser.email);
    await page.getByLabel('Password').fill(testUser.password);
    await page.getByRole('button', { name: 'Sign in', exact: true }).click();

    // The query survives the round trip: it is what opens the Agents dock on the item.
    await expect.poll(() => { const url = new URL(page.url()); return url.pathname + url.search; }, { timeout: 10000 }).toBe(deepLink);
  });
});
