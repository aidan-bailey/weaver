import { test, expect } from '../../lib/fixtures';

// The cache headers are nginx's; the dev server (localhost) sends its own.
const IN_DOCKER_STACK = !!process.env.BASE_URL && !process.env.BASE_URL.includes('localhost');

// The login page is public, so the page needs no signed-in user.
test.use({ storageState: { cookies: [], origins: [] } });

test('the page links the manifest and covers the screen', async ({ page }) => {
  await page.goto('/login');
  await expect(page.locator('link[rel="manifest"]')).toHaveAttribute('href', '/manifest.webmanifest');
  await expect(page.locator('link[rel="apple-touch-icon"]')).toHaveAttribute('href', '/icons/apple-touch-icon.png');
  await expect(page.locator('meta[name="viewport"]')).toHaveAttribute('content', /viewport-fit=cover/);
  await expect(page.locator('meta[name="apple-mobile-web-app-status-bar-style"]')).toHaveCount(0);
});

test('the manifest and every icon it names are served', async ({ request }) => {
  const res = await request.get('/manifest.webmanifest');
  expect(res.status()).toBe(200);
  const manifest = await res.json();
  expect(manifest.display).toBe('standalone');
  expect(manifest.icons.length).toBeGreaterThan(0);

  for (const icon of manifest.icons) {
    const iconRes = await request.get(icon.src);
    expect(iconRes.status(), icon.src).toBe(200);
    expect(iconRes.headers()['content-type'], icon.src).toContain('image/png');
  }
});

test('nginx serves the worker, manifest and icons with their own cache rules', async ({ request }) => {
  test.skip(!IN_DOCKER_STACK, "the cache headers are nginx's, which only the Docker stack runs");

  const worker = await request.get('/sw.js');
  expect(worker.status()).toBe(200);
  expect(worker.headers()['cache-control']).toBe('no-cache');
  expect(worker.headers()['x-content-type-options']).toBe('nosniff');
  expect(worker.headers()['content-type']).toMatch(/javascript/);

  const manifest = await request.get('/manifest.webmanifest');
  expect(manifest.headers()['cache-control']).toBe('no-cache');
  expect(manifest.headers()['content-type']).toMatch(/^application\/manifest\+json/);
  expect(manifest.headers()['x-content-type-options']).toBe('nosniff');

  const touchIcon = await request.get('/icons/apple-touch-icon.png');
  expect(touchIcon.headers()['cache-control']).toContain('max-age=86400');
  expect(touchIcon.headers()['x-content-type-options']).toBe('nosniff');

  const icon = await request.get('/icons/icon-192.png');
  expect(icon.headers()['cache-control']).not.toContain('immutable');
});
