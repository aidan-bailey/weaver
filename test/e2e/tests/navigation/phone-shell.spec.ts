import { test, expect } from '../../lib/fixtures';
import * as api from '../../lib/api';
import { entityRows, openPalette } from '../../lib/palette';
import type { APIRequestContext, Locator, Page } from '@playwright/test';

// The app's frame: the top bar and its account menu, the welcome guide, the search palette, the
// shortcuts list and the browser tab's title (ADEVT-1808).

const topBar = (page: Page) => page.locator('nav').first();
/** The avatar button, the bar's last one while its menu is closed. */
const accountButton = (page: Page) => topBar(page).getByRole('button').filter({ visible: true }).last();
const box = async (target: Locator) => (await target.boundingBox())!;

/** How far the window can pan sideways. */
const sidewaysRange = (page: Page) =>
  page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);

/** Shows the signed-in user under a name and an email long enough to crowd the top bar. */
async function withLongAccount(page: Page, email: string) {
  await page.route('**/api/v1/auth/me', async (route) => {
    const response = await route.fetch();
    const body = await response.json();
    body.data.display_name = 'Aleksandra Konstantinopoulou-Weber';
    body.data.email = email;
    await route.fulfill({ response, json: body });
  });
}

/** A project whose key is made of wide letters, so it takes about the most room a key can. */
async function createWideKeyProject(request: APIRequestContext, token: string) {
  const letter = () => 'NQOG'[Math.floor(Math.random() * 4)];
  for (let attempt = 0; ; attempt++) {
    const key = `WM${letter()}${letter()}${letter()}`;
    try {
      return await api.createProject(request, token, key, 'Customer Web Application Platform');
    } catch (err) {
      if (attempt === 9) throw err;
    }
  }
}

test.describe('On a phone', () => {
  // isMobile: without it the desktop scrollbar takes 15px of the bar, which no phone loses.
  test.use({ viewport: { width: 390, height: 844 }, hasTouch: true, isMobile: true });

  test('the top bar draws its icons beside the project key, not over it', async ({ page, request, testUser }) => {
    await withLongAccount(page, testUser.email);
    const project = await createWideKeyProject(request, testUser.token);
    const key = topBar(page).getByText(project.key, { exact: true }).filter({ visible: true });
    const search = topBar(page).getByRole('button', { name: 'Search', exact: true });

    await page.setViewportSize({ width: 320, height: 568 });
    await page.goto(`/d/projects/${project.key}/items`);
    await expect(key).toBeVisible({ timeout: 15000 });
    let keyBox = await box(key);
    expect(keyBox.x + keyBox.width).toBeLessThanOrEqual((await box(search)).x);
    // Whole, not cut to an ellipsis.
    expect(await key.evaluate((el) => el.scrollWidth <= el.clientWidth + 1)).toBe(true);

    // On a small tablet the user's own name must not push the icons over the key either.
    await page.setViewportSize({ width: 640, height: 800 });
    await expect(page.getByTestId('scope-project-label')).toBeVisible();
    keyBox = await box(key);
    expect(keyBox.x + keyBox.width).toBeLessThanOrEqual((await box(search)).x);
  });

  test('the account menu holds a long email and closes on Escape', async ({ page, testProject }) => {
    // No hyphen or slash, so the browser finds no place of its own to break it.
    const email = 'aleksandrakonstantinopoulouweber@longcompanyname.example';
    await withLongAccount(page, email);
    await page.goto(`/d/projects/${testProject.key}/items`);
    const account = accountButton(page);
    await expect(account).toBeVisible({ timeout: 15000 });
    await account.click();

    const line = topBar(page).getByText(email, { exact: true });
    await expect(line).toBeVisible();
    expect(await line.evaluate((el) => el.scrollWidth - el.clientWidth)).toBeLessThanOrEqual(0);
    expect(await sidewaysRange(page)).toBeLessThanOrEqual(0);

    await page.keyboard.press('Escape');
    await expect(page.getByRole('button', { name: 'Sign out' })).toHaveCount(0);
    await expect(accountButton(page)).toBeFocused();
  });

  test('in Arabic the account menu opens inside the screen', async ({ page, testUser, testProject }) => {
    await page.addInitScript(() => localStorage.setItem('weaver_language', 'ar'));
    await withLongAccount(page, testUser.email);
    await page.goto(`/d/projects/${testProject.key}/items`);
    await expect(accountButton(page)).toBeVisible({ timeout: 15000 });
    await expect(page.locator('html')).toHaveAttribute('dir', 'rtl');
    for (const width of [390, 320]) {
      await page.setViewportSize({ width, height: 844 });
      await accountButton(page).tap();
      const email = topBar(page).getByText(testUser.email, { exact: true });
      await expect(email, `${width}`).toBeInViewport({ ratio: 0.99 });
      expect(await sidewaysRange(page), `${width}`).toBeLessThanOrEqual(0);
      await page.keyboard.press('Escape');
      await expect(email).toHaveCount(0);
    }
  });

  test('the menu opens with the row of the current page in view', async ({ page, testProject }) => {
    // Too short for every row, and Settings is the last.
    await page.setViewportSize({ width: 390, height: 560 });
    await page.goto(`/d/projects/${testProject.key}/settings`);
    const menu = page.getByRole('button', { name: 'Menu', exact: true });
    await expect(menu).toBeVisible({ timeout: 15000 });
    await menu.tap();
    const current = page.getByRole('link', { name: 'Settings', exact: true }).filter({ visible: true });
    await expect(current).toHaveAttribute('aria-current', 'page');
    await expect(current).toBeInViewport({ ratio: 0.95 });
  });

  test('the page a command line tool signs in through keeps a long email inside its card', async ({ page }) => {
    const email = 'aleksandrakonstantinopoulouweber@longcompanyname.example';
    await withLongAccount(page, email);
    await page.setViewportSize({ width: 320, height: 568 });
    await page.goto('/auth/cli/authorize?callback_port=4000&client_name=weaver');
    const line = page.getByText(email, { exact: false });
    await expect(line).toBeVisible({ timeout: 15000 });
    expect(await line.evaluate((el) => el.scrollWidth - el.clientWidth)).toBeLessThanOrEqual(1);
  });

  test('the search palette says nothing was found only once it has searched, and gives a title its own line', async ({ page, testProject }) => {
    // The first search is held back until the test has looked at what shows meanwhile.
    let answer!: () => void;
    const held = new Promise<void>((resolve) => { answer = resolve; });
    let results: object[] = [];
    await page.route(/\/api\/v1\/search\?/, async (route) => {
      await held;
      await route.fulfill({
        json: { data: { query: '', fts: { results, total: results.length }, semantic: { results: [], total: 0, available: false, status: 'complete' } } },
      });
    });
    await page.goto(`/d/projects/${testProject.key}/items`);
    await expect(accountButton(page)).toBeVisible({ timeout: 15000 });
    const input = await openPalette(page);
    // It draws no title, so it has to name itself.
    const dialog = page.getByRole('dialog', { name: 'Search', exact: true });
    await expect(dialog).toBeVisible();
    const nothing = dialog.getByText('No results found');

    // One character that names no page: too short to search, so nothing was looked for.
    await input.fill('7');
    await expect(dialog.getByText('Type at least 2 characters to search')).toBeVisible();
    await expect(nothing).toHaveCount(0);

    // Notes the message whenever it shows, however briefly, from the first keystroke to the answer.
    await dialog.evaluate((el) => {
      new MutationObserver(() => {
        if (el.textContent?.includes('No results found')) el.setAttribute('data-said-nothing', '');
      }).observe(el, { childList: true, subtree: true });
    });
    const searched = page.waitForRequest(/\/api\/v1\/search\?/);
    await input.fill('77 qq');
    await searched;
    await expect(dialog).not.toHaveAttribute('data-said-nothing');
    answer();
    await expect(nothing).toBeVisible();

    results = [{
      entity_type: 'work_item', entity_id: 'a', project_id: testProject.id, score: 0, project_key: testProject.key, item_number: 1024,
      snippet: '[feedback] The sign-in page drops the query string when the session expires', status: 'open', status_category: 'todo',
    }];
    await input.fill('sign-in page');
    const row = entityRows(page).first();
    await expect(row).toBeVisible();
    const id = await box(row.getByText(`${testProject.key}-1024`, { exact: true }));
    const title = await box(row.getByText('The sign-in page drops', { exact: false }));
    expect(title.y).toBeGreaterThanOrEqual(id.y + id.height);
    expect(title.width).toBeGreaterThan(220);
  });
});

test.describe('On a phone held sideways', () => {
  test.use({ viewport: { width: 844, height: 390 }, hasTouch: true });

  test('the welcome guide keeps its Next button on the screen', async ({ page, request, testUser, testProject }) => {
    await api.deletePreference(request, testUser.token, 'welcome_dismissed');
    await page.goto(`/d/projects/${testProject.key}/items`);
    const dialog = page.getByRole('dialog');
    await expect(dialog.getByRole('heading', { name: 'Welcome', exact: true })).toBeVisible({ timeout: 15000 });

    const next = dialog.getByRole('button', { name: 'Next', exact: true });
    await expect(next).toBeInViewport({ ratio: 0.99 });
    await next.click();
    await expect(dialog.getByText(/^2 \/ \d+$/)).toBeVisible();
    await expect(next).toBeInViewport({ ratio: 0.99 });
  });
});

test('the shortcuts list joins keys held together with a plus, and only a sequence with "then"', async ({ page, testProject }) => {
  await page.goto(`/d/projects/${testProject.key}/items`);
  await expect(accountButton(page)).toBeVisible({ timeout: 15000 });
  const dialog = page.getByRole('dialog');
  // The page listens for keys a moment after it shows.
  await expect(async () => {
    await page.keyboard.press('?');
    await expect(dialog.getByRole('heading', { name: 'Keyboard Shortcuts', exact: true })).toBeVisible({ timeout: 1000 });
  }).toPass({ timeout: 15000 });

  const row = (label: string) => dialog.locator('div').filter({ hasText: new RegExp(`^${label}`) });
  await expect(row('Show or close the assistant')).toHaveText('Show or close the assistantCtrl+.');
  await expect(row('Show or close your agents')).toHaveText('Show or close your agentsCtrl+;');
  await expect(row('Save multi-line field')).toHaveText('Save multi-line fieldCtrl+\u21B5');
  await expect(row('Remove from inbox')).toHaveText('Remove from inboxShift+#');
  await expect(row('Go to inbox')).toHaveText('Go to inboxgtheni');
});

test('the browser tab names the page, and an item\'s title does not outlive its page', async ({ page, request, testUser, testProject }) => {
  const item = await api.createWorkItem(request, testUser.token, testProject.key, { title: 'Titled item', type: 'task' });

  await page.goto('/user/inbox');
  await expect(page).toHaveTitle(/^Inbox - /, { timeout: 15000 });
  await page.goto('/preferences/profile');
  await expect(page).toHaveTitle(/^Profile · User Preferences - /);
  await page.goto(`/d/projects/${testProject.key}/settings`);
  await expect(page).toHaveTitle(new RegExp(`^Settings · ${testProject.key} - `));

  // Into the item and back out by clicks, so one document's title changes hands both ways.
  const items = page.getByTestId('app-sidebar').getByRole('link', { name: 'Items', exact: true });
  await items.click();
  await expect(page).toHaveTitle(new RegExp(`^Items · ${testProject.key} - `));
  await page.getByRole('table').getByText('Titled item').click();
  await expect(page).toHaveTitle(new RegExp(`^${item.display_id} Titled item - `));
  await items.click();
  await expect(page).toHaveTitle(new RegExp(`^Items · ${testProject.key} - `));

  // The sign-in page sets no title of its own.
  await page.goBack();
  await expect(page).toHaveTitle(new RegExp(`^${item.display_id} Titled item - `));
  await accountButton(page).click();
  await page.getByRole('button', { name: 'Sign out' }).click();
  await expect(page).toHaveURL(/\/login/);
  await expect(page).not.toHaveTitle(/Titled item/);
});
