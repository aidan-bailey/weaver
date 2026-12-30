import { expect, type Locator, type Page } from '@playwright/test';

/** What the arrows at either end of a board are called in Arabic. */
const PREVIOUS = 'التمرير إلى عمود الحالة السابق';
const NEXT = 'التمرير إلى عمود الحالة التالي';

const COLUMN_WIDTH = 304;

/**
 * Walks an Arabic board, too narrow for its columns, one column on and back with its arrows. The next column is
 * on the left there, so that is where its arrow stands and points, and the board's `scrollLeft` is negative.
 */
export async function expectMirroredArrows(page: Page) {
  const next = page.getByRole('button', { name: NEXT, exact: true });
  const previous = page.getByRole('button', { name: PREVIOUS, exact: true });
  const middle = page.viewportSize()!.width / 2;
  const centreX = async (arrow: Locator) => {
    const { x, width } = (await arrow.boundingBox())!;
    return x + width / 2;
  };
  /** How far the board has scrolled: the scrolling box follows the arrows, in the same parent. */
  const scrolled = () =>
    next.or(previous).first().evaluate((arrow) => {
      const scroller = [...arrow.parentElement!.parentElement!.children].find((el) => getComputedStyle(el).overflowX === 'auto');
      if (!scroller) throw new Error('no box that scrolls beside the arrow');
      return Math.round(scroller.scrollLeft);
    });
  /** The way the arrow is drawn to point: its icon is turned round on a right-to-left page. */
  const turned = (arrow: Locator) =>
    arrow.locator('svg').evaluate((icon) => !['none', '0deg'].includes(getComputedStyle(icon).rotate));

  await expect(next).toBeVisible({ timeout: 15000 });
  await expect(previous).toHaveCount(0);
  expect(await centreX(next)).toBeLessThan(middle);
  expect(await turned(next)).toBe(true);

  await next.click();
  await expect.poll(scrolled).toBe(-COLUMN_WIDTH);
  await expect(previous).toBeVisible();
  expect(await centreX(previous)).toBeGreaterThan(middle);
  expect(await turned(previous)).toBe(true);

  await previous.click();
  await expect.poll(scrolled).toBe(0);
  await expect(previous).toHaveCount(0);
}
