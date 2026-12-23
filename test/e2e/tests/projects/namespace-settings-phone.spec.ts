import { randomUUID } from 'crypto';
import { test, expect, getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';

test.describe('Namespace settings on a phone', () => {
  test.use({ viewport: { width: 360, height: 740 } });

  test('the invite field has room for an address, with the role and the button on the screen', async ({ page, request, testUser }) => {
    await api.enableNamespaces(request, getAdminToken());
    const slug = `ns-phone-${randomUUID().slice(0, 8)}`;
    await api.createNamespace(request, testUser.token, slug, 'Phone NS');
    try {
      await page.goto(`/${slug}/settings?tab=users`);
      const email = page.getByPlaceholder('user@example.com', { exact: true });
      await expect(email).toBeVisible({ timeout: 15000 });
      // The field shared its line with both and was left with a few pixels.
      expect((await email.boundingBox())!.width).toBeGreaterThan(200);
      await expect(page.getByRole('button', { name: 'Send invite', exact: true })).toBeInViewport({ ratio: 1 });
      expect(
        await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth),
      ).toBeLessThanOrEqual(0);
    } finally {
      await api.deleteNamespace(request, testUser.token, slug).catch(() => {});
    }
  });
});
