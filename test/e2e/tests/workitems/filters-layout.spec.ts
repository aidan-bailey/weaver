import { test, expect, getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';
import { randomUUID } from 'crypto';

test.describe('Work Item Filters Layout', () => {
  test('all 6 filter labels with active badges are unclipped and right-edge menus stay in viewport at 1024px and 1280px', async ({
    page,
    request,
    testUser,
    testProject,
  }) => {
    const suffix = randomUUID().slice(0, 8);
    const adminToken = getAdminToken();
    const milestone = await api.createMilestone(request, testUser.token, testProject.key, {
      name: 'v1.0 Release',
    });
    const repo = await api.createNamespaceRepository(request, adminToken, 'default', {
      url: `https://git.example.test/e2e/${suffix}`,
      name: `e2e-repo-${suffix}`,
    });

    try {
      await api.assignProjectRepository(request, testUser.token, testProject.key, repo.id);

      // Activate all 6 MultiSelect filters simultaneously so every trigger renders a count badge
      await page.goto(
        `/d/projects/${testProject.key}/items?type=task&priority=high&status=open,in_progress&assignee=me&milestone=${milestone.id}&repositories=${repo.id}`,
      );
      await page.waitForLoadState('networkidle');

      const filterBar = page.getByTestId('desktop-filter-bar');
      await expect(filterBar).toBeVisible();
      await expect(filterBar.getByRole('button', { name: /Milestone/i })).toBeVisible();
      await expect(filterBar.getByRole('button', { name: /Repository/i })).toBeVisible();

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

      // Open the rightmost filter dropdown on the first row at 1024px and verify the menu stays inside the viewport
      await page.setViewportSize({ width: 1024, height: 800 });
      const rightmostFilterIndex = await filterBar.evaluate((bar) => {
        const triggers = Array.from(bar.querySelectorAll('div.shrink-0 > div.relative > button'));
        let bestIdx = -1;
        let maxRight = -1;
        triggers.forEach((btn, idx) => {
          const rect = btn.getBoundingClientRect();
          if (rect.right > maxRight) {
            maxRight = rect.right;
            bestIdx = idx;
          }
        });
        return bestIdx;
      });
      expect(rightmostFilterIndex).toBeGreaterThanOrEqual(0);
      const rightmostTrigger = filterBar
        .locator('div.shrink-0 > div.relative > button')
        .nth(rightmostFilterIndex);
      await rightmostTrigger.click();

      const openMenu = rightmostTrigger.locator('xpath=following-sibling::div[1]');
      await expect(openMenu).toBeVisible();
      const menuBox = await openMenu.boundingBox();
      expect(menuBox).not.toBeNull();
      expect(menuBox!.x + menuBox!.width).toBeLessThanOrEqual(1024);
      expect(menuBox!.x).toBeGreaterThanOrEqual(0);
    } finally {
      await api.deleteNamespaceRepository(request, adminToken, 'default', repo.id);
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
