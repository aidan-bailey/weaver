import { test, expect } from '../../lib/fixtures';
import type { Locator, Page } from '@playwright/test';

// Installed on an iPhone's Home Screen the page covers the whole screen, so the Dynamic Island sits over
// the top bar and the home indicator over the footer (ADEVT-1568). Every inset is read through the four
// --safe-* variables on :root. A headless browser has no insets, so the tests set the variables the way
// the device's env() would.

const PHONE = { width: 390, height: 844 };
const TOP = 59; // the Dynamic Island's inset
const BOTTOM = 34; // the home indicator's inset

test.use({ viewport: PHONE });

/** Sets the insets as the device would, after the page has loaded. */
const insets = (page: Page, css: string) => page.addStyleTag({ content: `:root{${css}}` });

async function open(page: Page, path: string) {
  await page.goto(path);
  const welcome = page.getByRole('heading', { name: 'Welcome' });
  if (await welcome.isVisible({ timeout: 1000 }).catch(() => false)) {
    await page.keyboard.press('Escape');
    await expect(welcome).not.toBeVisible({ timeout: 3000 });
  }
}

/** The root font size: a signed-in user's text-size preference scales every rem, so the sizes below are in rem. */
const remOf = (page: Page) => page.evaluate(() => parseFloat(getComputedStyle(document.documentElement).fontSize));

const topBar = (page: Page) => page.locator('nav').first();
const footerText = (page: Page) => page.locator('footer').filter({ hasText: 'Powered by' }).locator('p');

/** The boxes of the bar's controls that are drawn. */
const controlBoxes = (bar: Locator) =>
  bar.locator('button, a').evaluateAll((els) =>
    els
      .map((el) => el.getBoundingClientRect())
      .filter((r) => r.width > 0 && r.height > 0)
      .map((r) => ({ x: r.x, y: r.y, right: r.right })),
  );

/** A tall block at the end of the page's root, so that the window scrolls and the pinned header sticks. */
const makePageLong = (page: Page) =>
  page.locator('.sticky-page-header').first().evaluate((header) => {
    const filler = document.createElement('div');
    filler.style.height = '4000px';
    header.parentElement!.appendChild(filler);
  });

const scrollToEnd = (page: Page) => page.evaluate(() => window.scrollTo(0, document.documentElement.scrollHeight));

test('in a browser tab nothing moves', async ({ page, testProject }) => {
  await open(page, '/d/projects');
  await expect(page.locator('.sticky-page-header').first()).toBeVisible({ timeout: 15000 });

  // The bar is 3.5rem and its 1px border, from the top of the window; the footer is 2.5rem.
  const rem = await remOf(page);
  const bar = (await topBar(page).boundingBox())!;
  expect(bar.y).toBe(0);
  expect(bar.height).toBeCloseTo(3.5 * rem + 1, 1);
  const footer = (await page.locator('footer').filter({ hasText: 'Powered by' }).boundingBox())!;
  expect(footer.height).toBeCloseTo(2.5 * rem, 1);
  expect((await controlBoxes(topBar(page))).every((c) => c.y >= 0 && c.y < bar.height)).toBe(true);

  // The container's padding is the 1rem a phone always had.
  const edge = await page.locator('nav > div').first().evaluate((el) => {
    const style = getComputedStyle(el);
    return [parseFloat(style.paddingLeft), parseFloat(style.paddingRight)];
  });
  expect(edge[0]).toBeCloseTo(rem, 1);
  expect(edge[1]).toBeCloseTo(rem, 1);
  expect(testProject.key).toBeTruthy();
});

test('the top bar clears the island and the footer clears the home indicator', async ({ page, testProject }) => {
  await open(page, '/d/projects');
  await expect(page.locator('.sticky-page-header').first()).toBeVisible({ timeout: 15000 });
  await makePageLong(page);
  const plain = (await topBar(page).boundingBox())!.height;
  await insets(page, `--safe-top:${TOP}px;--safe-bottom:${BOTTOM}px`);

  await expect.poll(async () => Math.abs((await topBar(page).boundingBox())!.height - (plain + TOP))).toBeLessThan(1);
  const bar = (await topBar(page).boundingBox())!;
  expect(bar.y).toBe(0);
  const controls = await controlBoxes(topBar(page));
  expect(controls.length).toBeGreaterThan(0);
  for (const control of controls) expect(control.y).toBeGreaterThanOrEqual(TOP);

  // At the end of the page the footer's text is above the home indicator.
  await scrollToEnd(page);
  const text = (await footerText(page).boundingBox())!;
  expect(text.y + text.height).toBeLessThanOrEqual(PHONE.height - BOTTOM);

  // A pinned page header sticks below the taller bar, not under it.
  await page.evaluate(() => window.scrollTo(0, 1500));
  await expect.poll(() => page.evaluate(() => window.scrollY)).toBeGreaterThan(1000);
  const header = (await page.locator('.sticky-page-header').first().boundingBox())!;
  expect(header.y).toBeGreaterThanOrEqual(plain + TOP - 1);
  expect(testProject.key).toBeTruthy();
});

test('the phone menu opens below the bar and stops above the home indicator', async ({ page, testProject }) => {
  await open(page, `/d/projects/${testProject.key}/items`);
  await expect(topBar(page)).toBeVisible({ timeout: 15000 });
  const plain = (await topBar(page).boundingBox())!.height;
  await insets(page, `--safe-top:${TOP}px;--safe-bottom:${BOTTOM}px`);
  await page.getByRole('button', { name: 'Menu', exact: true }).click();

  const panel = page.locator('div.fixed.inset-0 > nav');
  await expect(panel).toBeVisible();
  const box = (await panel.boundingBox())!;
  expect(box.y).toBeGreaterThanOrEqual(plain + TOP - 1);
  expect(box.y + box.height).toBeLessThanOrEqual(PHONE.height - BOTTOM);
});

test('landscape keeps controls clear of the island at the side', async ({ page }) => {
  await open(page, '/d/projects');
  await expect(page.locator('.sticky-page-header').first()).toBeVisible({ timeout: 15000 });
  await insets(page, '--safe-left:59px;--safe-right:59px');

  const controls = await controlBoxes(topBar(page));
  expect(controls.length).toBeGreaterThan(1);
  expect(Math.min(...controls.map((c) => c.x))).toBeGreaterThanOrEqual(59);
  expect(Math.max(...controls.map((c) => c.right))).toBeLessThanOrEqual(PHONE.width - 59);
});

test('a modal clears the bottom inset', async ({ page, testProject }) => {
  await open(page, `/d/projects/${testProject.key}/items`);
  await insets(page, `--safe-bottom:${BOTTOM}px`);
  await page.getByRole('button', { name: 'New', exact: true }).click();

  const dialog = page.getByRole('dialog');
  await expect(dialog).toBeVisible();
  // The dialog is as tall as the room its container leaves it, as a long form's is: its edge is the
  // container's padding, so it ends above the home indicator rather than under it.
  await dialog.evaluate((el) => { el.style.height = '100%'; el.style.maxHeight = 'none'; });
  const box = (await dialog.boundingBox())!;
  expect(box.height).toBeGreaterThan(300);
  expect(box.y + box.height).toBeLessThanOrEqual(PHONE.height - BOTTOM);
});
