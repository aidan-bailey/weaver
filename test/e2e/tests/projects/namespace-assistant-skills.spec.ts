import { randomUUID } from 'crypto';
import { test as base, expect, getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';

// The skills tab of namespace settings. It needs namespaces on, a global
// setting, so the spec carries "namespace" in its name and runs in the
// `namespace` project, which turns them on itself.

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
    await use(state as any);
  },
});

test.describe('Namespace assistant skills', () => {
  const slugs: string[] = [];

  test.beforeEach(async ({ request }) => {
    await api.enableNamespaces(request, getAdminToken());
  });

  test.afterAll(async ({ request }) => {
    for (const slug of slugs.splice(0)) await api.deleteNamespace(request, getAdminToken(), slug).catch(() => {});
  });

  test('namespace settings lists the namespace’s skills', async ({ page, request }) => {
    const suffix = randomUUID().slice(0, 8);
    const slug = `e2e-sk-ns-${suffix}`;
    const name = `e2e-sk-${suffix}`;
    await api.createNamespace(request, getAdminToken(), slug, `Skills NS ${suffix}`);
    slugs.push(slug);
    await api.createAssistantSkill(request, getAdminToken(), `/namespaces/${slug}/assistant-skills`, {
      name,
      description: 'Namespace skill',
      body: 'NAMESPACE BODY',
    });

    await page.goto(`/${slug}/settings`);
    await page.getByRole('button', { name: 'Assistant skills', exact: true }).click();
    await expect(page.getByRole('listitem').filter({ hasText: name })).toBeVisible({ timeout: 10000 });
  });
});
