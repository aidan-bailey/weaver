import { test, expect } from '../../lib/fixtures';
import type { Page } from '@playwright/test';

// The top bar and the desktop sidebar stay in view while a long page scrolls
// (ADEVT-101). The window is the page's scroller, so both are position: sticky.

const SIDEBAR = 'nav.hidden.sm\\:block';

async function waitForPageReady(page: Page) {
  await page.waitForLoadState('domcontentloaded');
  await expect(page.locator(SIDEBAR)).toBeVisible({ timeout: 15000 });
  const welcomeHeading = page.getByRole('heading', { name: 'Welcome' });
  if (await welcomeHeading.isVisible({ timeout: 1000 }).catch(() => false)) {
    await page.keyboard.press('Escape');
    await expect(welcomeHeading).not.toBeVisible({ timeout: 3000 });
  }
}

// Makes the page long the way long content does: a tall block at the end of
// the content column beside the sidebar, inside the same flex row.
async function makePageLong(page: Page) {
  await page.locator(SIDEBAR).locator('xpath=following-sibling::div[1]').evaluate((column) => {
    const filler = document.createElement('div');
    filler.style.height = '4000px';
    column.appendChild(filler);
  });
}

async function scrollDown(page: Page) {
  await page.evaluate(() => window.scrollTo(0, 2500));
  await expect.poll(() => page.evaluate(() => window.scrollY)).toBeGreaterThan(2000);
}

async function expectChromeInView(page: Page) {
  const topBar = page.locator('nav').first();
  const sidebar = page.locator(SIDEBAR);

  await expect(topBar).toBeInViewport();
  const barBox = await topBar.boundingBox();
  expect(barBox?.y).toBe(0);

  await expect(sidebar).toBeInViewport();
  const sidebarBox = await sidebar.boundingBox();
  // Below the top bar, not under it.
  expect(sidebarBox!.y).toBeGreaterThanOrEqual(barBox!.y + barBox!.height);
}

test.describe('Sticky top bar and sidebar', () => {
  test.use({ viewport: { width: 1280, height: 720 } });

  test('stay in view when a project page scrolls', async ({ page, testProject }) => {
    await page.goto(`/d/projects/${testProject.key}/items`);
    await waitForPageReady(page);
    await makePageLong(page);

    await scrollDown(page);
    await expectChromeInView(page);

    // The sidebar still works from the scrolled position.
    await page.locator(SIDEBAR).getByRole('link', { name: 'Overview', exact: true }).click();
    await expect(page).toHaveURL(new RegExp(`/projects/${testProject.key}/?$`));
  });

  test('stay in view when the preferences page scrolls', async ({ page }) => {
    await page.goto('/preferences');
    await waitForPageReady(page);
    await makePageLong(page);

    await scrollDown(page);
    await expectChromeInView(page);
  });
});

// The title row of a namespace-level page stays in view below the top bar while
// its content scrolls under it (ADEVT-107).
test.describe('Sticky page header on namespace-level pages', () => {
  test.use({ viewport: { width: 1280, height: 720 } });

  const pages = [
    { path: 'items', title: 'Items' },
    { path: 'milestones', title: 'Milestones' },
    { path: 'repositories', title: 'Repositories' },
    { path: 'agents', title: 'Agent sessions' },
  ];

  for (const { path, title } of pages) {
    test(`${path}: the title stays in view when the page scrolls`, async ({ page }) => {
      await page.goto(`/d/${path}`);
      await waitForPageReady(page);
      // The accessible name also holds the scope heading ("All namespaces").
      const heading = page.getByRole('heading', { level: 1, name: new RegExp(`^${title}`) });
      await expect(heading).toBeVisible();
      const before = await heading.boundingBox();

      // Long content lives inside the page's root, beside the title row: a
      // sticky element sticks only within its parent.
      await page.locator(SIDEBAR).locator('xpath=following-sibling::div[1]/*[1]').evaluate((root) => {
        const filler = document.createElement('div');
        filler.style.height = '4000px';
        root.appendChild(filler);
      });
      await scrollDown(page);

      await expect(heading).toBeInViewport();
      const box = await heading.boundingBox();
      // Where it sat before the scroll: below the top bar, with no jump.
      expect(box!.y).toBeCloseTo(before!.y, 0);

      // Nothing scrolled over it: the title is the topmost element at its centre.
      const onTop = await heading.evaluate((el) => {
        const r = el.getBoundingClientRect();
        const hit = document.elementFromPoint(r.left + 8, r.top + r.height / 2);
        return hit !== null && el.contains(hit);
      });
      expect(onTop).toBe(true);
    });
  }
});
