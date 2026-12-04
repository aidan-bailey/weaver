import { test, expect, getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';
import { randomUUID } from 'crypto';
import { openProjectSwitcher } from '../../lib/palette';

// These tests share the namespaces_enabled setting, so run serially.
test.describe.configure({ mode: 'serial' });

/**
 * A customer-only user's Project dropdown (ADEVT-138): it names the project the
 * page is in, lists their portal projects in every namespace and no "All
 * projects", and reaches the other namespace's project without a Namespace
 * dropdown.
 */
test.describe('Scope switcher — customer-only user across namespaces', () => {
  let nsSlug: string;
  let defaultKey: string;
  let defaultName: string;
  let nsKey: string;
  let nsName: string;

  test.beforeAll(async ({ request }) => {
    const adminToken = getAdminToken();
    await api.enableNamespaces(request, adminToken);

    const suffix = randomUUID().slice(0, 4);
    nsSlug = `ns-cust-${suffix}`;
    await api.createNamespace(request, adminToken, nsSlug, `Customer NS ${suffix}`);

    defaultKey = `D${suffix.toUpperCase()}`;
    defaultName = `Support Default ${suffix}`;
    await api.createProject(request, adminToken, defaultKey, defaultName);

    nsKey = `N${suffix.toUpperCase()}`;
    nsName = `Support Acme ${suffix}`;
    await api.createProject(request, adminToken, nsKey, nsName, nsSlug);
  });

  test.afterAll(async ({ request }) => {
    await api.deleteNamespace(request, getAdminToken(), nsSlug).catch(() => {});
  });

  test('the list holds both namespaces\' portal projects, names the current one, and has no All', async ({
    page,
    request,
    testUser,
  }) => {
    const adminToken = getAdminToken();
    await api.addMember(request, adminToken, defaultKey, testUser.id, 'customer');
    await api.addMemberInNamespace(request, adminToken, nsKey, testUser.id, 'customer', nsSlug);

    await page.goto(`/d/projects/${defaultKey}/support`);
    await expect(page.getByTestId('app-sidebar')).toBeVisible({ timeout: 10000 });

    // A customer-only user has no Namespace dropdown.
    await expect(page.getByTestId('namespace-switcher')).toHaveCount(0);

    // The trigger names the project; it is not the bare key, and not "All projects".
    const trigger = page.getByTestId('project-switcher-badge');
    await expect(trigger).toContainText(defaultName, { timeout: 5000 });
    await expect(trigger).not.toContainText('All projects');

    const list = await openProjectSwitcher(page);
    await expect(list.getByRole('button', { name: new RegExp(defaultKey) })).toBeVisible({ timeout: 5000 });
    await expect(list.getByRole('button', { name: new RegExp(nsKey) })).toBeVisible({ timeout: 5000 });
    // The default project is listed once, under no stray "d" heading.
    await expect(list.getByRole('button', { name: new RegExp(defaultKey) })).toHaveCount(1);
    await expect(list.getByText('d', { exact: true })).toHaveCount(0);
    await expect(list.getByRole('button', { name: 'All projects' })).toHaveCount(0);

    // The other namespace's project is one pick away.
    await list.getByRole('button', { name: new RegExp(nsKey) }).click();
    await expect(page).toHaveURL(new RegExp(`/${nsSlug}/projects/${nsKey}/support$`), { timeout: 10000 });
    await expect(trigger).toContainText(nsName, { timeout: 5000 });
  });
});
