import { test, expect } from '../../lib/fixtures';
import * as api from '../../lib/api';
import type { Locator, Page } from '@playwright/test';

// The parts many pages share, tested where a page uses them: the tooltip, the row that scrolls sideways,
// the time zone picker and rendered Markdown (ADEVT-1808).

const box = async (target: Locator) => (await target.boundingBox())!;
const centreX = async (target: Locator) => {
  const { x, width } = await box(target);
  return x + width / 2;
};

/** Longer than a tooltip waits before it shows (300 ms), so one that would open has. */
const TOOLTIP_WAIT = 600;

const LAST_OWNER = 'A project must have at least one owner.';

const speak = (page: Page, language: string) =>
  page.addInitScript((l) => localStorage.setItem('weaver_language', l), language);

/** Drags a finger up from a control, as a scroll that starts on it does: Playwright's touchscreen only taps. */
async function swipeUpFrom(page: Page, target: Locator) {
  const { x, y, width, height } = await box(target);
  const at = (up: number) => [{ x: x + width / 2, y: y + height / 2 - up }];
  const cdp = await page.context().newCDPSession(page);
  await cdp.send('Input.dispatchTouchEvent', { type: 'touchStart', touchPoints: at(0) });
  for (let up = 12; up <= 60; up += 12) await cdp.send('Input.dispatchTouchEvent', { type: 'touchMove', touchPoints: at(up) });
  await cdp.send('Input.dispatchTouchEvent', { type: 'touchEnd', touchPoints: [] });
  await cdp.detach();
}

test.describe('The tooltip on a phone', () => {
  test.use({ viewport: { width: 390, height: 844 }, hasTouch: true, isMobile: true });

  test('a tap on a button that opens a dialog leaves no tooltip over it', async ({ page, testProject }) => {
    await page.goto(`/d/projects/${testProject.key}/workflows`);
    const view = page.getByRole('main').getByRole('button', { name: 'View', exact: true }).filter({ visible: true }).first();
    await expect(view).toBeVisible({ timeout: 15000 });
    await view.tap();
    await expect(page.getByRole('dialog')).toBeVisible();
    await page.waitForTimeout(TOOLTIP_WAIT);
    await expect(page.getByRole('tooltip')).toHaveCount(0);
  });

  test('a tap on a button that is off says why, until the next tap or a scroll', async ({ page, testUser, testProject }) => {
    await page.goto(`/d/projects/${testProject.key}/settings?tab=users`);
    const remove = page.getByRole('button', { name: 'Remove Member', exact: true });
    await expect(remove).toBeDisabled({ timeout: 15000 });
    // A disabled button is not tapped: its wrapper, the tooltip's trigger, is.
    const trigger = remove.locator('..');
    const reason = page.getByRole('tooltip').filter({ hasText: LAST_OWNER });

    await trigger.tap();
    await expect(reason).toBeVisible();
    await trigger.tap();
    await expect(reason).toHaveCount(0);

    await trigger.tap();
    await expect(reason).toBeVisible();
    await page.getByRole('main').getByText(testUser.email, { exact: true }).filter({ visible: true }).first().tap();
    await expect(reason).toHaveCount(0);

    await trigger.tap();
    await expect(reason).toBeVisible();
    await swipeUpFrom(page, trigger);
    await expect(reason).toHaveCount(0);
  });

  test('a tooltip longer than a small screen is wide wraps inside it', async ({ page, testProject }) => {
    await speak(page, 'de');
    await page.setViewportSize({ width: 320, height: 568 });
    await page.goto(`/d/projects/${testProject.key}/settings?tab=users`);
    const remove = page.getByRole('button', { name: 'Mitglied entfernen', exact: true });
    await expect(remove).toBeDisabled({ timeout: 15000 });
    await remove.locator('..').tap();
    const tooltip = page.getByRole('tooltip');
    await expect(tooltip).toBeVisible();
    const { x, width } = await box(tooltip);
    expect(x).toBeGreaterThanOrEqual(0);
    expect(x + width).toBeLessThanOrEqual(320);
  });
});

test.describe('The tooltip with a mouse', () => {
  test.use({ viewport: { width: 1280, height: 800 } });

  test('a copy button\'s "Copied!" stays over the button, and the keyboard opens the tooltip too', async ({ page, request, testUser, testProject }) => {
    const item = await api.createWorkItem(request, testUser.token, testProject.key, {
      title: 'Copied item', type: 'task', description: 'Some text.',
    });
    // The clipboard is refused on a plain http address, where the button tries another way.
    await page.addInitScript(() => {
      Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText: async () => {} } });
    });
    await page.goto(`/d/projects/${testProject.key}/items/${item.item_number}`);
    const copy = page.locator('.group\\/desc').getByRole('button', { name: 'Copy to clipboard', exact: true });
    const tooltip = page.getByRole('tooltip');
    const offCentre = async () => Math.abs((await centreX(tooltip)) - (await centreX(copy)));

    await expect(page.getByText('Some text.', { exact: true })).toBeVisible({ timeout: 15000 });
    await copy.hover();
    await expect(tooltip).toHaveText('Copy to clipboard');
    expect(await offCentre()).toBeLessThanOrEqual(2);
    await copy.click();
    await expect(tooltip).toHaveText('Copied!');
    expect(await offCentre()).toBeLessThanOrEqual(2);

    await page.mouse.move(2, 2);
    await expect(tooltip).toHaveCount(0);
    // A key first, so the browser takes the focus for a keyboard's (:focus-visible).
    await page.keyboard.press('Tab');
    await copy.focus();
    await expect(tooltip).toBeVisible();
  });

  test('a tooltip at the right edge ends before the scrollbar\'s gutter, where nothing is drawn', async ({ page, testProject }) => {
    await page.goto(`/d/projects/${testProject.key}/settings?tab=users`);
    const remove = page.getByRole('button', { name: 'Remove Member', exact: true });
    await expect(remove).toBeDisabled({ timeout: 15000 });
    await remove.locator('..').hover();
    const tooltip = page.getByRole('tooltip').filter({ hasText: LAST_OWNER });
    await expect(tooltip).toBeVisible();
    const { x, width } = await box(tooltip);
    // The page's own width leaves the gutter out.
    expect(x + width).toBeLessThanOrEqual(await page.evaluate(() => document.documentElement.offsetWidth));
  });
});

/** An item page's row of tabs, whatever the language: the one strip of buttons with a current one. */
const tabStrip = (page: Page) =>
  page.getByRole('main').getByRole('navigation').filter({ has: page.locator('button[aria-current="page"]') });

test.describe('A row that scrolls sideways', () => {
  test.describe('on a phone', () => {
    test.use({ viewport: { width: 390, height: 844 }, hasTouch: true, isMobile: true });

    test('its arrow points to where the row goes on, in Arabic too', async ({ page, request, testUser, testProject }) => {
      const item = await api.createWorkItem(request, testUser.token, testProject.key, { title: 'Arabic tabs', type: 'task' });
      await speak(page, 'ar');
      await page.goto(`/d/projects/${testProject.key}/items/${item.item_number}`);
      const strip = tabStrip(page);
      const left = strip.locator('svg.lucide-chevron-left');
      const right = strip.locator('svg.lucide-chevron-right');
      await expect(strip).toBeVisible({ timeout: 15000 });
      await expect(page.locator('html')).toHaveAttribute('dir', 'rtl');

      // The row starts at its right end, so there is more of it on the left only.
      await expect(left).toBeVisible();
      await expect(right).toHaveCount(0);

      await strip.locator('button[aria-current="page"]').evaluate((tab) => {
        let row: Element | null = tab;
        while (row && getComputedStyle(row).overflowX !== 'auto') row = row.parentElement;
        if (!row) throw new Error('the tabs are not in a row that scrolls');
        row.scrollLeft = -row.scrollWidth;
      });
      await expect(right).toBeVisible();
      await expect(left).toHaveCount(0);
    });

    test('its arrow comes when what the row holds outgrows it after the page has drawn', async ({ page, request, testUser, testProject }) => {
      const name = 'Aleksandra Konstantinopoulou-Weber of Customer Support';
      const item = await api.createWorkItem(request, testUser.token, testProject.key, {
        title: 'Late name', type: 'task', assignee_id: testUser.id,
      });
      // The members, and so the assignee's name, are held back until the row is drawn without them.
      let answer!: () => void;
      const held = new Promise<void>((resolve) => { answer = resolve; });
      await page.route(/\/api\/v1\/.*\/members(\?|$)/, async (route) => {
        const response = await route.fetch();
        const body = await response.json();
        for (const member of body.data) member.display_name = name;
        await held;
        await route.fulfill({ response, json: body });
      });
      await page.goto(`/d/projects/${testProject.key}/items/${item.item_number}`);
      await expect(page.getByRole('heading', { level: 1, name: 'Late name' })).toBeVisible({ timeout: 15000 });
      const shown = page.getByText(name, { exact: true }).filter({ visible: true }).first();
      await expect(shown).toHaveCount(0);

      answer();
      await expect(shown).toBeVisible();
      const row = shown.locator('xpath=ancestor::div[contains(@class, "isolate")][1]');
      await expect(row.locator('svg.lucide-chevron-right')).toBeVisible();
    });
  });

  test('a double click on a tab in view opens that tab, not the one beside it', async ({ page, request, testUser, testProject }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    const item = await api.createWorkItem(request, testUser.token, testProject.key, { title: 'Clicked tabs', type: 'task' });
    await page.goto(`/d/projects/${testProject.key}/items/${item.item_number}`);
    const strip = tabStrip(page);
    await expect(strip).toBeVisible({ timeout: 15000 });
    // The row must be too narrow for its tabs, or nothing could slide under the second click.
    await expect(strip.locator('svg.lucide-chevron-right')).toBeVisible();

    const row = await box(strip);
    const inView: string[] = [];
    for (const tab of await strip.getByRole('button').all()) {
      const { x, width } = await box(tab);
      // A tab under the fade at the row's end (20 px, and a little room) still slides into view.
      if (x >= row.x - 1 && x + width <= row.x + row.width - 30) inView.push((await tab.textContent())!);
    }
    expect(inView.length).toBeGreaterThanOrEqual(4);
    for (const name of inView) {
      const tab = strip.getByRole('button', { name, exact: true });
      // Where the tab stands is what a second click lands on. The row moves in an effect, so give it two frames.
      const before = (await box(tab)).x;
      await tab.click();
      await expect(tab, name).toHaveAttribute('aria-current', 'page');
      await page.evaluate(() => new Promise((done) => requestAnimationFrame(() => requestAnimationFrame(done))));
      expect((await box(tab)).x, `${name} stays where it was clicked`).toBeCloseTo(before, 0);

      await tab.dblclick();
      await expect(tab, name).toHaveAttribute('aria-current', 'page');
    }
  });
});

test('the time zone picker tells a screen reader what the zone is for', async ({ page, testProject }) => {
  await page.goto(`/d/projects/${testProject.key}/workflows`);
  const escalation = page.getByRole('main').getByRole('button', { name: 'Escalation', exact: true });
  await expect(escalation).toBeVisible({ timeout: 15000 });
  await escalation.click();
  await expect(page.getByRole('button', { name: /^Timezone: \S/ })).toBeVisible();
});

test('inline code in a description and a comment is drawn without its backticks', async ({ page, request, testUser, testProject }) => {
  const item = await api.createWorkItem(request, testUser.token, testProject.key, {
    title: 'Code item', type: 'task', description: 'Run `make described` first.',
  });
  await api.addComment(request, testUser.token, testProject.key, item.item_number, 'Then `make commented`.');
  await page.goto(`/d/projects/${testProject.key}/items/${item.item_number}`);
  for (const text of ['make described', 'make commented']) {
    const code = page.locator('code').filter({ hasText: text }).filter({ visible: true }).first();
    await expect(code).toBeVisible({ timeout: 15000 });
    // The typography plugin draws them as generated content, which the page's text doesn't hold.
    const drawn = await code.evaluate((el) => [getComputedStyle(el, '::before').content, getComputedStyle(el, '::after').content]);
    expect(drawn, text).toEqual(['none', 'none']);
  }
});
