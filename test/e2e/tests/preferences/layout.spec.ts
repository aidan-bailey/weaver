import { test, expect } from '../../lib/fixtures';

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

  test('centered layout preference persists across page navigation', async ({ page, testProject }, testInfo) => {
    await page.goto('/');
    await dismissWelcomeModal(page);

    // Set centered layout
    await page.goto('/preferences/appearance');
    await page.waitForLoadState('networkidle');
    await page.getByRole('button', { name: /Centered/i }).click();

    // Navigate to items page and reload
    await page.goto(`/d/projects/${testProject.key}/items`);
    await page.waitForLoadState('networkidle');
    await page.reload();
    await page.waitForLoadState('networkidle');

    // Should still be centered
    const projectContainer = page.locator('main > div').first();
    const cls = await projectContainer.getAttribute('class');
    expect(cls).toContain('max-w-7xl');
    await attach(page, testInfo, '01-centered-persists');

    // Reset back to expanded for other tests
    await page.goto('/preferences/appearance');
    await page.waitForLoadState('networkidle');
    await page.getByRole('button', { name: /Expanded/i }).click();
  });
});
