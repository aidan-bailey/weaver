import { test as base, expect, getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';
import type { Page } from '@playwright/test';

base.describe.configure({ mode: 'serial' });

// The namespace's owner is the admin, who may create projects in it and in the default one.
const test = base.extend({
  storageState: async ({}, use) => {
    await use({
      cookies: [],
      origins: [
        {
          origin: process.env.BASE_URL || 'http://localhost:5173',
          localStorage: [{ name: 'weaver_token', value: getAdminToken() }],
        },
      ],
    } as any);
  },
});

/** Creates a project through the New Project dialog, picking `namespaceName`; returns the path the request went to. */
async function createIn(page: Page, namespaceName: string, projectKey: string): Promise<string> {
  await page.getByRole('button', { name: 'New Project', exact: true }).click();
  const heading = (name: string) => page.getByRole('heading', { name, exact: true });
  const form = page.getByRole('dialog').filter({ has: heading('New Project') });
  await form.getByRole('textbox', { name: 'Name', exact: true }).fill(`Picked ${projectKey}`);
  await form.getByRole('textbox', { name: 'Key', exact: true }).fill(projectKey);

  // The picker's button carries the name of the namespace picked so far.
  await form.locator('label').filter({ hasText: /^Namespace$/ }).locator('..').getByRole('button').click();
  const picker = page.getByRole('dialog').filter({ has: heading('Select namespace') });
  await picker.getByRole('button').filter({ has: page.getByText(namespaceName, { exact: true }) }).click();
  await expect(picker).toHaveCount(0);
  await expect(form.getByRole('button', { name: namespaceName, exact: true })).toBeVisible();

  const [created] = await Promise.all([
    page.waitForResponse((r) => r.request().method() === 'POST' && new URL(r.url()).pathname.endsWith('/projects')),
    form.getByRole('button', { name: 'Create', exact: true }).click(),
  ]);
  expect(created.status()).toBe(201);
  return new URL(created.url()).pathname;
}

test('New Project creates the project in the namespace picked, not the one being browsed', async ({ page, request }) => {
  const adminToken = getAdminToken();
  await api.enableNamespaces(request, adminToken);
  const suffix = `${Date.now().toString(36)}${Math.random().toString(36).slice(2, 5)}`;
  const slug = `ns-new-${suffix}`;
  const nsName = `Picked NS ${suffix}`;
  const inNamespace = `N${suffix.slice(-4).toUpperCase()}`;
  const inDefault = `D${suffix.slice(-4).toUpperCase()}`;
  const defaultName = (await api.listNamespaces(request, adminToken)).find((ns) => ns.is_default)!.display_name;
  await api.createNamespace(request, adminToken, slug, nsName);
  try {
    // From the default namespace into the other one: the page follows the project there.
    await page.goto('/d/projects');
    expect(await createIn(page, nsName, inNamespace)).toBe(`/api/v1/${slug}/projects`);
    await expect(page).toHaveURL(new RegExp(`/${slug}/projects/${inNamespace}$`));

    // And from that namespace into the default one.
    await page.goto(`/${slug}/projects`);
    expect(await createIn(page, defaultName, inDefault)).toBe('/api/v1/default/projects');
    await expect(page).toHaveURL(new RegExp(`/d/projects/${inDefault}$`));
  } finally {
    for (const [key, namespace] of [[inNamespace, slug], [inDefault, 'default'], [inNamespace, 'default'], [inDefault, slug]]) {
      await api.deleteProject(request, adminToken, key, namespace).catch(() => {});
    }
    await api.deleteNamespace(request, adminToken, slug).catch(() => {});
  }
});
