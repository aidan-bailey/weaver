import { randomUUID } from 'crypto';
import type { APIRequestContext, Page } from '@playwright/test';
import { test, expect, getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';

/**
 * The remembered scope (ADEVT-134): opening `/` lands in the last
 * (namespace, project) the user was in, checked against their projects, and
 * signing out forgets it.
 *
 * The file name contains "namespace" so playwright.config.ts runs it in the
 * `namespace` project, which finishes before `namespace-toggle` switches
 * namespaces off.
 */

interface Made {
  slug: string;
  key: string;
}

const made: Made[] = [];
const namespaces: string[] = [];

function uid(): string {
  return randomUUID().slice(0, 6);
}

/** A namespace of the test's own, cleaned up in afterEach. */
async function makeNamespace(request: APIRequestContext, label: string): Promise<string> {
  const slug = `sc-${label}-${uid()}`;
  await api.createNamespace(request, getAdminToken(), slug, `Scope ${label} ${slug}`);
  namespaces.push(slug);
  return slug;
}

/** A project in `slug` with the test user as owner. */
async function makeProject(request: APIRequestContext, slug: string, key: string, userId: string): Promise<void> {
  const adminToken = getAdminToken();
  await api.createProject(request, adminToken, key, `Scope project ${key} ${slug}`, slug);
  made.push({ slug, key });
  await api.addMemberInNamespace(request, adminToken, key, userId, 'owner', slug);
}

function randomKey(): string {
  return `S${uid().replace(/[^a-z0-9]/gi, '').slice(0, 4).toUpperCase()}`;
}

/** Open a scoped page and wait until its scope is stored, so `/` can't race the write. */
async function visit(page: Page, path: string, namespaceSlug: string): Promise<void> {
  await page.goto(path);
  await expect(page.locator('nav.hidden.sm\\:block')).toBeVisible({ timeout: 15000 });
  await expect
    .poll(() => page.evaluate(() => localStorage.getItem('weaver_scope')))
    .toContain(`"namespace":"${namespaceSlug}"`);
}

async function openRoot(page: Page, expected: string): Promise<void> {
  await page.goto('/');
  await expect(page).toHaveURL(new RegExp(`${expected.replace(/[/]/g, '\\/')}$`), { timeout: 15000 });
}

test.describe('Remembered scope', () => {
  test.beforeEach(async ({ request }) => {
    await api.enableNamespaces(request, getAdminToken());
  });

  test.afterEach(async ({ request }) => {
    const adminToken = getAdminToken();
    // Projects first: a namespace with projects refuses deletion.
    for (const { slug, key } of made.splice(0)) {
      await api.deleteProject(request, adminToken, key, slug).catch(() => {});
    }
    for (const slug of namespaces.splice(0)) {
      await api.deleteNamespace(request, adminToken, slug).catch(() => {});
    }
  });

  test('opening / returns to the last project', async ({ page, testProject }) => {
    await visit(page, `/d/projects/${testProject.key}/items`, 'default');
    await openRoot(page, `/d/projects/${testProject.key}`);
  });

  test('opening / after a namespace page lands on its projects list', async ({ page, request, testUser }) => {
    const ns = await makeNamespace(request, 'n');
    await makeProject(request, ns, randomKey(), testUser.id);

    await visit(page, `/${ns}/items`, ns);
    await openRoot(page, `/${ns}/projects`);
  });

  test('reopens the remembered namespace when two share a key', async ({ page, request, testUser }) => {
    const a = await makeNamespace(request, 'a');
    const b = await makeNamespace(request, 'b');
    const key = randomKey();
    await makeProject(request, a, key, testUser.id);
    await makeProject(request, b, key, testUser.id);

    await visit(page, `/${b}/projects/${key}/items`, b);
    await openRoot(page, `/${b}/projects/${key}`);
  });

  test('falls back to the namespace when the remembered project is gone', async ({ page, request, testUser }) => {
    const ns = await makeNamespace(request, 'g');
    const key = randomKey();
    await makeProject(request, ns, key, testUser.id);
    // A second project keeps the namespace the user's: their namespace list
    // reaches a namespace through its projects, so losing the only one sends
    // `/` to Global instead (the next test).
    await makeProject(request, ns, randomKey(), testUser.id);

    await visit(page, `/${ns}/projects/${key}/items`, ns);
    await api.deleteProject(request, getAdminToken(), key, ns);
    await openRoot(page, `/${ns}/projects`);
  });

  test('falls back to Global when the remembered namespace is gone', async ({ page, request, testUser }) => {
    const ns = await makeNamespace(request, 'd');
    const key = randomKey();
    await makeProject(request, ns, key, testUser.id);

    await visit(page, `/${ns}/projects/${key}/items`, ns);
    const adminToken = getAdminToken();
    await api.deleteProject(request, adminToken, key, ns);
    await api.deleteNamespace(request, adminToken, ns);
    await openRoot(page, '/d/projects');
  });

  test('a mistyped one-segment URL is not reopened by /', async ({ page }) => {
    // `/<anything>` matches `/:namespace`, so it is recorded like a namespace.
    const typo = `sc-typo-${uid()}`;
    await page.goto(`/${typo}`);
    await expect
      .poll(() => page.evaluate(() => localStorage.getItem('weaver_scope')))
      .toContain(`"namespace":"${typo}"`);
    await openRoot(page, '/d/projects');
  });

  test('unscoped pages and reloads keep the scope', async ({ page, request, testUser }) => {
    const ns = await makeNamespace(request, 'u');
    const key = randomKey();
    await makeProject(request, ns, key, testUser.id);

    await visit(page, `/${ns}/projects/${key}/items`, ns);
    await page.goto('/user/inbox');
    await expect(page).toHaveURL(/\/user\/inbox/);
    await page.reload();
    await expect(page.locator('nav.hidden.sm\\:block')).toBeVisible({ timeout: 15000 });
    await openRoot(page, `/${ns}/projects/${key}`);
  });

  test('signing out forgets the scope', async ({ page, request, testUser }) => {
    const ns = await makeNamespace(request, 's');
    const key = randomKey();
    await makeProject(request, ns, key, testUser.id);

    await visit(page, `/${ns}/projects/${key}/items`, ns);
    // The user menu in the top bar (the first nav), not a filter chip that also names the user.
    await page.locator('nav').first().getByRole('button', { name: testUser.displayName }).click();
    await page.getByRole('button', { name: 'Sign out' }).click();
    await expect(page).toHaveURL(/\/login/, { timeout: 10000 });
    expect(await page.evaluate(() => localStorage.getItem('weaver_scope'))).toBeNull();
  });
});
