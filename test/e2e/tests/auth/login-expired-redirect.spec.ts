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
    const itemPath = `/d/projects/${testProject.key}/items/${item.item_number}`;
    const deepLink = `${itemPath}?tab=agent`;
    await page.goto(deepLink);
    await expect.poll(() => new URL(page.url()).pathname, { timeout: 10000 }).toBe('/login');
    expect(new URL(page.url()).searchParams.get('next')).toBe(deepLink);

    // Every URL the page is on from here. The item page clears ?tab=agent as soon as it has read
    // it (it opens the Agents dock), so the URL the page settles on cannot show the query arrived.
    const visited: string[] = [];
    page.on('framenavigated', (frame) => {
      if (frame !== page.mainFrame()) return;
      const url = new URL(frame.url());
      visited.push(url.pathname + url.search);
    });

    // Sign in again
    await page.getByLabel('Email').fill(testUser.email);
    await page.getByLabel('Password').fill(testUser.password);
    await page.getByRole('button', { name: 'Sign in', exact: true }).click();

    // The login page sends the browser to the link, query included, and the item page opens on it.
    await expect.poll(() => visited, { timeout: 10000 }).toContain(deepLink);
    await expect(page.getByRole('heading', { name: 'Deep link item', level: 1 })).toBeVisible();
    expect(new URL(page.url()).pathname).toBe(itemPath);
  });
});
