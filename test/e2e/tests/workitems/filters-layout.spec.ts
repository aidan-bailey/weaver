import { test, expect } from '../../lib/fixtures';
import * as api from '../../lib/api';

test.describe('Work Item Filters Layout', () => {
  test('filter labels are not clipped at 1024px and 1280px with active badges', async ({
    page,
    request,
    testUser,
    testProject,
  }) => {
    const milestone = await api.createMilestone(request, testUser.token, testProject.key, {
      name: 'v1.0 Release',
    });

    await page.goto(
      `/d/projects/${testProject.key}/items?status=open,in_progress&milestone=${milestone.id}`,
    );
    await page.waitForLoadState('networkidle');

    const filterBar = page.getByTestId('desktop-filter-bar');
    await expect(filterBar).toBeVisible();
    await expect(filterBar.getByRole('button', { name: /Milestone/i })).toBeVisible();

    for (const viewport of [
      { width: 1280, height: 800 },
      { width: 1024, height: 800 },
    ]) {
      await page.setViewportSize(viewport);
      await expect(filterBar).toBeVisible();

      const clippedLabels = await filterBar.evaluate((bar) => {
        const spans = Array.from(bar.querySelectorAll('button > span.truncate'));
        return spans
          .filter((el) => el.scrollWidth > el.clientWidth)
          .map((el) => ({
            text: el.textContent?.trim() ?? '',
            scrollWidth: el.scrollWidth,
            clientWidth: el.clientWidth,
          }));
      });
      expect(clippedLabels).toEqual([]);

      const noOverflow = await page.evaluate(
        () => document.documentElement.scrollWidth <= window.innerWidth,
      );
      expect(noOverflow).toBe(true);
    }
  });

  test('long saved search name truncates within max-w-[15rem] without overflow', async ({
    page,
    request,
    testUser,
    testProject,
  }) => {
    const longName =
      'Extremely Long Saved Search Name Designed To Exceed Fifteen Rem Width Limit';
    await api.createSavedSearch(request, testUser.token, testProject.key, {
      name: longName,
      filters: { status: ['open'] },
      view_mode: 'list',
      shared: false,
    });

    await page.setViewportSize({ width: 1280, height: 800 });
    await page.goto(`/d/projects/${testProject.key}/items`);
    await page.waitForLoadState('networkidle');

    const filterBar = page.getByTestId('desktop-filter-bar');
    await expect(filterBar).toBeVisible();

    await filterBar.getByRole('button', { name: /Saved search/i }).click();
    await page.getByRole('button', { name: longName, exact: true }).click();

    const activeSearchBtn = filterBar.getByRole('button', { name: longName });
    await expect(activeSearchBtn).toBeVisible();

    const box = await activeSearchBtn.boundingBox();
    expect(box).not.toBeNull();
    // 15rem at 17.6px normal root font size is 264px (bounded well under 280px)
    expect(box!.width).toBeLessThanOrEqual(280);

    const noOverflow = await page.evaluate(
      () => document.documentElement.scrollWidth <= window.innerWidth,
    );
    expect(noOverflow).toBe(true);
  });
});
