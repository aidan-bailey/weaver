import { randomUUID } from 'crypto';
import { test as base, expect, getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';
import type { Locator, Page } from '@playwright/test';

// The admin pages where a phone, or a laptop's narrow column beside the sidebar, squeezed names to a letter or two,
// drew controls over each other or slid the page sideways, and controls that had no name (ADEVT-1808). The tests look
// at the pages as the setup admin and save nothing there.
const test = base.extend({
  storageState: async ({}, use) => {
    const state = {
      cookies: [],
      origins: [
        {
          origin: process.env.BASE_URL || 'http://localhost:5173',
          localStorage: [{ name: 'weaver_token', value: getAdminToken() }],
        },
      ],
    };
    await use(state as never);
  },
});

/** How far the window can pan sideways. */
const sidewaysRange = (page: Page) =>
  page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);

/** Whether an element that cuts its text with an ellipsis shows all of it. */
const showsWhole = (target: Locator) => target.evaluate((el) => el.scrollWidth <= el.clientWidth + 1);

const width = async (target: Locator) => (await target.boundingBox())!.width;

/** Searches the directory for one person and returns their name in the only row left. */
async function findUser(page: Page, name: string, searchLabel = 'Search users...') {
  await page.goto('/admin/directory');
  await page.getByPlaceholder(searchLabel, { exact: true }).fill(name);
  const shown = page.getByText(name, { exact: true }).filter({ visible: true });
  await expect(shown).toBeVisible({ timeout: 15000 });
  // The search waits for a pause in typing, so the name shows among everybody else's first. Each row shows one email.
  await expect(page.getByRole('main').getByText('@').filter({ visible: true })).toHaveCount(1);
  return shown;
}

test.describe('Admin pages on a phone', () => {
  test.use({ viewport: { width: 360, height: 740 } });

  test('the strip of sections offers Labels and Agents, and shows the one that is open', async ({ page }) => {
    for (const [path, name] of [['labels', 'Labels'], ['assistant-agents', 'Agents']]) {
      await page.goto(`/admin/${path}`);
      const link = page.getByRole('main').getByRole('navigation').getByRole('link', { name, exact: true });
      await expect(link).toHaveAttribute('aria-current', 'page', { timeout: 15000 });
      await expect(link).toBeInViewport({ ratio: 1 });
    }
  });

  test('Integrations, Features and System API Keys keep their buttons on the screen', async ({ page }) => {
    await page.goto('/admin/integrations');
    const app = page.getByRole('region', { name: 'GitHub App', exact: true });
    await expect(app.getByRole('link', { name: 'Install on GitHub', exact: true })).toBeVisible({ timeout: 15000 });
    expect(await sidewaysRange(page), 'Integrations slides sideways').toBeLessThanOrEqual(0);
    expect(await width(app.getByText(/^Let namespaces sync private repositories/))).toBeGreaterThan(200);

    await page.goto('/admin/features');
    await expect(page.getByTestId('assistant-model-input')).toBeVisible({ timeout: 15000 });
    expect(await sidewaysRange(page), 'Features slides sideways').toBeLessThanOrEqual(0);

    await page.goto('/admin/api-keys');
    const access = page.getByTestId('resource-items').getByRole('button', { name: 'Read & Write', exact: true });
    await expect(access).toBeVisible({ timeout: 15000 });
    expect(await sidewaysRange(page), 'System API Keys slides sideways').toBeLessThanOrEqual(0);
    // One line of text, not three.
    expect((await access.boundingBox())!.height).toBeLessThan(40);
  });

  test("a user's panel shows whole project names and room to pick another project", async ({ page, request }) => {
    const adminToken = getAdminToken();
    const id = randomUUID().slice(0, 4).toUpperCase();
    const person = `Panel Person ${id}`;
    const { user } = await api.createUser(request, adminToken, `panel-${id.toLowerCase()}@test.local`, person);
    const joined = { key: `J${id}`, name: `Customer Web Application Platform ${id}` };
    const other = { key: `K${id}`, name: `Billing and Invoices ${id}` };
    try {
      await api.createProject(request, adminToken, joined.key, joined.name);
      await api.addMember(request, adminToken, joined.key, user.id, 'member');
      await api.createProject(request, adminToken, other.key, other.name);

      await (await findUser(page, person)).click();
      const project = page.getByText(joined.name, { exact: true });
      await expect(project).toBeVisible();
      expect(await showsWhole(project), 'the project name is cut').toBe(true);

      const selects = page.getByRole('main').locator('select').filter({ visible: true });
      const pick = selects.filter({ has: page.locator('option', { hasText: 'Select a project...' }) });
      await expect(pick).toBeVisible();
      expect(await selects.evaluateAll((all) => all.filter((el) => (el as HTMLSelectElement).options.length === 0).length)).toBe(0);

      await pick.selectOption({ label: `${other.key} — ${other.name}` });
      // The project's roles join the form, and the project stays readable beside them.
      await expect(selects.filter({ has: page.locator('option', { hasText: 'Viewer' }) })).toHaveCount(2);
      expect(await width(pick)).toBeGreaterThan(150);
      expect(await sidewaysRange(page)).toBeLessThanOrEqual(0);
    } finally {
      await api.deleteProject(request, adminToken, joined.key).catch(() => {});
      await api.deleteProject(request, adminToken, other.key).catch(() => {});
      await api.deactivateUser(request, adminToken, user.id).catch(() => {});
    }
  });
});

test.describe('Admin pages beside the sidebar on a tablet', () => {
  test.use({ viewport: { width: 768, height: 900 } });

  test("a user's row in the directory shows the name and keeps its controls apart", async ({ page, testUser }) => {
    const name = await findUser(page, testUser.displayName);
    expect(await showsWhole(name), 'the name is cut').toBe(true);
    await expect(name).toBeInViewport({ ratio: 1 });

    // The innermost div holding both the name and the Active button is the row.
    const row = page
      .locator('div')
      .filter({ has: name })
      .filter({ has: page.getByRole('button', { name: 'Active', exact: true }) })
      .last();
    const overlapping = await row.locator('input, select, button').filter({ visible: true }).evaluateAll((controls) => {
      const boxes = controls.map((el) => el.getBoundingClientRect());
      return boxes.flatMap((a, i) =>
        boxes.slice(i + 1).filter(
          (b) =>
            Math.min(a.right, b.right) - Math.max(a.left, b.left) > 1 &&
            Math.min(a.bottom, b.bottom) - Math.max(a.top, b.top) > 1,
        ),
      ).length;
    });
    expect(overlapping, 'controls drawn over each other').toBe(0);
  });

  test("an agent's name is whole in the list of agents", async ({ page }) => {
    await page.goto('/admin/assistant-agents');
    const name = page.getByRole('list', { name: 'Agents', exact: true }).getByText('Assistant', { exact: true });
    await expect(name).toBeVisible({ timeout: 15000 });
    expect(await showsWhole(name)).toBe(true);
  });
});

test.describe('Names and languages on the admin pages', () => {
  test('the sign-in switches and the buttons of a user row say what they are', async ({ page, testUser }) => {
    await page.goto('/admin/authentication');
    for (const name of ['Email/Password Login', 'Email Registration', 'OAuth Sign-up']) {
      await expect(page.getByRole('switch', { name, exact: true })).toBeVisible({ timeout: 15000 });
    }

    await findUser(page, testUser.displayName);
    await expect(page.getByRole('button', { name: 'Reset Password', exact: true })).toBeVisible();
    const open = page.getByRole('button', { name: testUser.displayName, exact: true });
    await expect(open).toHaveAttribute('aria-expanded', 'false');
    await open.press('Enter');
    await expect(open).toHaveAttribute('aria-expanded', 'true');
    await expect(page.getByRole('combobox', { name: 'Add to project', exact: true })).toBeVisible();
  });

  test('the last sign-in follows the language', async ({ page, testUser }) => {
    await page.addInitScript(() => localStorage.setItem('weaver_language', 'de'));
    await findUser(page, testUser.displayName, 'Benutzer suchen...');
    // The user signed in for this test.
    await expect(page.getByText('heute', { exact: true }).filter({ visible: true })).toBeVisible();
    await expect(page.getByText('Today', { exact: true })).toHaveCount(0);
  });
});
