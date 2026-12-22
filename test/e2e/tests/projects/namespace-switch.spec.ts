import { randomUUID } from 'crypto';
import { test, expect, getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';
import { navRows, paletteInput } from '../../lib/palette';

// The projects page and the settings page stay on their route when the namespace changes: what one namespace
// showed must not show in the next, or act there (ADEVT-1808).

test.describe.configure({ mode: 'serial' });

test.beforeAll(async ({ request }) => {
  await api.enableNamespaces(request, getAdminToken());
});

test('what is typed in one namespace\'s settings does not show in the next one\'s', async ({ page, request, testUser }) => {
  const admin = getAdminToken();
  const id = randomUUID().slice(0, 8);
  const [first, second] = [`ns-first-${id}`, `ns-second-${id}`];
  try {
    for (const slug of [first, second]) {
      await api.createNamespace(request, admin, slug, `Team ${slug}`);
      await api.addNamespaceMember(request, admin, slug, testUser.id, 'admin');
    }
    await page.goto(`/${first}/settings`);
    const name = page.getByLabel('Display name', { exact: true });
    await expect(name).toHaveValue(`Team ${first}`, { timeout: 15000 });
    await name.fill('Typed for the first');
    await expect(page.getByRole('button', { name: 'Save', exact: true })).toBeEnabled();

    await page.getByTestId('namespace-switcher').click();
    await page.getByTestId('scope-namespace-list').getByRole('button', { name: new RegExp(second) }).first()
      .getByRole('button', { name: 'Namespace settings', exact: true }).click();
    await expect(page).toHaveURL(new RegExp(`/${second}/settings$`));
    await expect(name).toHaveValue(`Team ${second}`);
    await expect(page.getByRole('button', { name: 'Save', exact: true })).toBeDisabled();
  } finally {
    for (const slug of [first, second]) await api.deleteNamespace(request, admin, slug).catch(() => {});
  }
});

test('a customer with one project in each namespace switches from the projects page to the other one\'s', async ({ page, request, testUser }) => {
  const admin = getAdminToken();
  const id = randomUUID().slice(0, 8);
  const slug = `ns-switch-${id}`;
  const suffix = id.slice(0, 4).toUpperCase();
  const [here, there] = [`H${suffix}`, `T${suffix}`];
  await api.createNamespace(request, admin, slug, `Switch ${id}`);
  try {
    await api.createProject(request, admin, here, `Here ${id}`);
    await api.createProject(request, admin, there, `There ${id}`, slug);
    await api.addMember(request, admin, here, testUser.id, 'customer');
    await api.addMemberInNamespace(request, admin, there, testUser.id, 'customer', slug);

    // A slow computer, and a slow answer for the namespace it goes to: the page still has the list of the one it came from.
    await page.route(`**/api/v1/${slug}/projects`, async (route) => {
      await new Promise((resolve) => setTimeout(resolve, 700));
      await route.fallback();
    });
    await page.goto('/d/projects');
    // A pattern minds the case, where a string would find "There" too.
    await expect(page.getByRole('link').filter({ hasText: new RegExp(`Here ${id}`) })).toBeVisible({ timeout: 15000 });
    const visited: string[] = [];
    page.on('framenavigated', (frame) => visited.push(new URL(frame.url()).pathname));
    await page.getByRole('button', { name: 'Search', exact: true }).filter({ visible: true }).click();
    await paletteInput(page).fill(`Switch ${id}`);
    const row = navRows(page).filter({ hasText: `Switch to Switch ${id}` });
    await expect(row).toBeVisible();
    await (await page.context().newCDPSession(page)).send('Emulation.setCPUThrottlingRate', { rate: 6 });
    await row.click();
    await expect(page).toHaveURL(new RegExp(`/${slug}/projects/${there}/support$`), { timeout: 15000 });
    expect(visited).not.toContain(`/d/projects/${here}/support`);
  } finally {
    await api.deleteProject(request, admin, there, slug).catch(() => {});
    await api.deleteProject(request, admin, here).catch(() => {});
    await api.deleteNamespace(request, admin, slug).catch(() => {});
  }
});
