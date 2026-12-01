import { test, expect } from '../../lib/fixtures';
import * as api from '../../lib/api';

async function attach(page: any, testInfo: any, name: string) {
  const screenshot = await page.screenshot();
  await testInfo.attach(name, { body: screenshot, contentType: 'image/png' });
}

async function dismissWelcomeModal(page: any) {
  const heading = page.getByRole('heading', { name: 'Welcome' });
  if (await heading.isVisible({ timeout: 1000 }).catch(() => false)) {
    const checkbox = page.getByRole('checkbox', { name: "Don't show this again" });
    if (await checkbox.isVisible({ timeout: 500 }).catch(() => false)) {
      await checkbox.check();
    }
    await page.keyboard.press('Escape');
    await heading.waitFor({ state: 'hidden', timeout: 2000 }).catch(() => {});
  }
}

test.describe('Layout Preferences', () => {
  test('switch between expanded and centered layout modes', async ({ page, testProject }, testInfo) => {
    await page.goto('/');
    await dismissWelcomeModal(page);

    // --- Default: Expanded layout ---
    await page.goto('/preferences/appearance');
    await page.waitForLoadState('networkidle');

    // Both layout buttons should be visible, with Expanded active by default
    const centeredBtn = page.getByRole('button', { name: /Centered/i });
    const expandedBtn = page.getByRole('button', { name: /Expanded/i });
    await expect(centeredBtn).toBeVisible();
    await expect(expandedBtn).toBeVisible();
    await attach(page, testInfo, '01-appearance-expanded-default');

    // Nav bar should NOT have max-w-7xl when expanded
    const navContent = page.locator('nav > div').first();
    const navClassDefault = await navContent.getAttribute('class');
    expect(navClassDefault).not.toContain('max-w-7xl');

    // Check items page in default expanded mode
    await page.goto(`/d/projects/${testProject.key}/items`);
    await page.waitForLoadState('networkidle');
    await attach(page, testInfo, '02-items-expanded');

    const projectContainer = page.locator('main > div').first();
    const projectClassExpanded = await projectContainer.getAttribute('class');
    expect(projectClassExpanded).not.toContain('max-w-7xl');

    // Check inbox page in default expanded mode
    await page.goto('/user/inbox');
    await page.waitForLoadState('networkidle');
    await attach(page, testInfo, '03-inbox-expanded');

    const inboxContainer = page.locator('main > div').first();
    const inboxClassExpanded = await inboxContainer.getAttribute('class');
    expect(inboxClassExpanded).not.toContain('max-w-7xl');

    // --- Switch to Centered ---
    await page.goto('/preferences/appearance');
    await page.waitForLoadState('networkidle');
    await centeredBtn.click();
    await attach(page, testInfo, '04-appearance-centered-selected');

    // Nav bar should have max-w-7xl when centered
    const navClassCentered = await navContent.getAttribute('class');
    expect(navClassCentered).toContain('max-w-7xl');

    // Items page should be centered
    await page.goto(`/d/projects/${testProject.key}/items`);
    await page.waitForLoadState('networkidle');
    const projectClassCentered = await projectContainer.getAttribute('class');
    expect(projectClassCentered).toContain('max-w-7xl');
    await attach(page, testInfo, '05-items-centered');

    // --- Switch back to Expanded ---
    await page.goto('/preferences/appearance');
    await page.waitForLoadState('networkidle');
    await expandedBtn.click();
    await attach(page, testInfo, '06-appearance-expanded-again');

    const navClassBack = await navContent.getAttribute('class');
    expect(navClassBack).not.toContain('max-w-7xl');

    await page.goto(`/d/projects/${testProject.key}/items`);
    await page.waitForLoadState('networkidle');
    const projectClassBack = await projectContainer.getAttribute('class');
    expect(projectClassBack).not.toContain('max-w-7xl');
  });

  test('centered layout preference persists across navigation and fresh localStorage via API', async ({ page, request, testUser, testProject }, testInfo) => {
    await page.goto('/');
    await dismissWelcomeModal(page);

    // Set centered layout and wait for the backend preference PUT to complete
    await page.goto('/preferences/appearance');
    await page.waitForLoadState('networkidle');
    const savePromise = page.waitForResponse(
      (res) => res.url().includes('/api/v1/user/preferences/layout') && res.request().method() === 'PUT' && res.ok(),
    );
    await page.getByRole('button', { name: /Centered/i }).click();
    await savePromise;

    // Navigate to items page and clear localStorage key to prove backend preference still restores 'centered'
    await page.goto(`/d/projects/${testProject.key}/items`);
    await page.waitForLoadState('networkidle');
    await page.evaluate(() => localStorage.removeItem('weaver_layout'));
    await page.reload();
    await page.waitForLoadState('networkidle');

    // Should still be centered (synced from API)
    const projectContainer = page.locator('main > div').first();
    await expect(projectContainer).toHaveClass(/max-w-7xl/);
    await attach(page, testInfo, '01-centered-persists');

    // Reset back to expanded for other tests
    await api.setPreference(request, testUser.token, 'layout', 'expanded');
  });

  test('narrow pages are centered inside content pane while TeamDetailPage stays flush-left', async ({ page, request, testUser, testProject }, testInfo) => {
    const team = await api.createTeam(request, testUser.token, testProject.key, {
      name: 'Platform Oncall',
    });

    await page.setViewportSize({ width: 1680, height: 900 });
    await page.goto('/');
    await dismissWelcomeModal(page);

    for (const { name, path } of [
      { name: 'workflows', path: `/d/projects/${testProject.key}/workflows` },
      { name: 'appearance', path: '/preferences/appearance' },
    ]) {
      await page.goto(path);
      await page.waitForLoadState('networkidle');

      const pane = page.locator('main > div > div > div.flex-1').first();
      const inner = pane.locator('> div.max-w-3xl').first();
      await expect(inner).toBeVisible();

      const paneBox = await pane.boundingBox();
      const innerBox = await inner.boundingBox();
      expect(paneBox).not.toBeNull();
      expect(innerBox).not.toBeNull();

      const leftGap = innerBox!.x - paneBox!.x;
      const rightGap = (paneBox!.x + paneBox!.width) - (innerBox!.x + innerBox!.width);
      expect(leftGap).toBeGreaterThan(40);
      expect(Math.abs(leftGap - rightGap)).toBeLessThan(4);

      const noOverflow = await page.evaluate(
        () => document.documentElement.scrollWidth <= window.innerWidth,
      );
      expect(noOverflow).toBe(true);
      await attach(page, testInfo, `01-${name}-centered-in-expanded`);
    }

    // TeamDetailPage stays flush-left so its header, full-width tab bar, and On-Call calendar align
    await page.goto(`/d/projects/${testProject.key}/teams/${team.id}`);
    await page.waitForLoadState('networkidle');
    const teamPane = page.locator('main > div > div > div.flex-1').first();
    const teamHeader = teamPane.locator('div.max-w-3xl').first();
    await expect(teamHeader).toBeVisible();
    const teamPaneBox = await teamPane.boundingBox();
    const teamHeaderBox = await teamHeader.boundingBox();
    expect(teamPaneBox).not.toBeNull();
    expect(teamHeaderBox).not.toBeNull();
    expect(Math.abs(teamHeaderBox!.x - teamPaneBox!.x)).toBeLessThan(4);

    // Narrow desktop width (1024px) fits centered narrow pages cleanly with no horizontal overflow
    await page.setViewportSize({ width: 1024, height: 800 });
    await page.goto(`/d/projects/${testProject.key}/workflows`);
    await page.waitForLoadState('networkidle');
    const noOverflowNarrow = await page.evaluate(
      () => document.documentElement.scrollWidth <= window.innerWidth,
    );
    expect(noOverflowNarrow).toBe(true);
  });
});
