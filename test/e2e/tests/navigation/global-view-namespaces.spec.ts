import { randomUUID } from 'crypto';
import type { APIRequestContext, Page } from '@playwright/test';
import { test, expect, getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';
import { createAssistantAdmin } from '../../lib/assistant';

/**
 * The global cross-namespace view (`/d/items`, `/<ns>/items`). The new SQL (the
 * project scope and the cross-project item list) only runs against a real
 * database here, so this carries the security-relevant cases: removing a member,
 * the same project key in two namespaces, a customer's projects staying out,
 * and an admin's `hide_non_member_projects` preference.
 *
 * Every test builds two namespaces of its own, each holding a project with the
 * SAME key, so the badges, links and picker are told apart by namespace and a
 * query that joined on the key alone would show the wrong rows.
 *
 * The file name contains "namespace" on purpose: playwright.config.ts runs such
 * specs in the `namespace` project, which finishes before `namespace-toggle`
 * switches namespaces off. Under `chromium` this spec could race with it.
 */

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';

interface Side {
  slug: string;
  name: string;
  projectName: string;
  itemTitle: string;
}

interface World {
  key: string;
  a: Side;
  b: Side;
}

async function createWorld(request: APIRequestContext, adminToken: string): Promise<World> {
  const uid = randomUUID().slice(0, 6);
  const key = `G${uid.slice(0, 4).toUpperCase()}`;
  const side = (letter: 'A' | 'B'): Side => ({
    slug: `gv-${letter.toLowerCase()}-${uid}`,
    name: `Global ${letter} ${uid}`,
    projectName: `Global project ${letter} ${uid}`,
    itemTitle: `Global item ${letter} ${uid}`,
  });
  const world: World = { key, a: side('A'), b: side('B') };
  for (const s of [world.a, world.b]) {
    await api.createNamespace(request, adminToken, s.slug, s.name);
    await api.createProject(request, adminToken, key, s.projectName, s.slug);
  }
  return world;
}

async function addItem(request: APIRequestContext, adminToken: string, world: World, side: Side) {
  return api.createWorkItem(request, adminToken, world.key, { title: side.itemTitle, type: 'task' }, side.slug);
}

async function destroyWorld(request: APIRequestContext, adminToken: string, world: World) {
  // Projects go first: a namespace with projects refuses deletion.
  for (const s of [world.a, world.b]) {
    await request
      .delete(`${BASE_URL}/api/v1/${s.slug}/projects/${world.key}`, { headers: { Authorization: `Bearer ${adminToken}` } })
      .catch(() => {});
    await api.deleteNamespace(request, adminToken, s.slug).catch(() => {});
  }
}

/** The list row for an item title, so a badge is read from the row it belongs to. */
function row(page: Page, title: string) {
  return page.getByRole('row').filter({ hasText: title });
}

test.describe('Global view', () => {
  let world: World;

  test.beforeEach(async ({ request }) => {
    const adminToken = getAdminToken();
    await api.enableNamespaces(request, adminToken);
    world = await createWorld(request, adminToken);
  });

  test.afterEach(async ({ request }) => {
    await destroyWorld(request, getAdminToken(), world);
  });

  test('the sidebar stays on every global page reached from it', async ({ page }) => {
    await page.goto('/d/projects');
    const sidebar = page.locator('nav.hidden.sm\\:block');
    await expect(sidebar).toBeVisible();

    for (const segment of ['items', 'milestones', 'repositories', 'agents']) {
      await sidebar.locator(`a[href="/d/${segment}"]`).click();
      await expect(page).toHaveURL(new RegExp(`/d/${segment}$`));
      // Wait for the page itself, so the check can't pass on the outgoing page.
      await expect(page.getByRole('heading', { level: 1 })).toBeVisible();
      await expect(sidebar).toBeVisible();
    }
  });

  test('lists items from every namespace with badges and real links', async ({ page, request, testUser }) => {
    const adminToken = getAdminToken();
    await api.addMemberInNamespace(request, adminToken, world.key, testUser.id, 'owner', world.a.slug);
    await api.addMemberInNamespace(request, adminToken, world.key, testUser.id, 'owner', world.b.slug);
    await addItem(request, adminToken, world, world.a);
    await addItem(request, adminToken, world, world.b);

    await page.goto('/d/items');

    const rowA = row(page, world.a.itemTitle);
    const rowB = row(page, world.b.itemTitle);
    await expect(rowA).toBeVisible();
    await expect(rowB).toBeVisible();
    // Same key and number in both namespaces: the badge is what tells them apart.
    await expect(rowA).toContainText(world.a.name);
    await expect(rowA).toContainText(`${world.key}-1`);
    await expect(rowB).toContainText(world.b.name);
    await expect(rowB).toContainText(`${world.key}-1`);

    // A real link, so a middle click or "open in new tab" works.
    await expect(rowB.getByRole('link', { name: world.b.itemTitle })).toHaveAttribute(
      'href',
      `/${world.b.slug}/projects/${world.key}/items/1`,
    );

    await rowB.getByRole('link', { name: world.b.itemTitle }).click();
    await expect(page).toHaveURL(new RegExp(`/${world.b.slug}/projects/${world.key}/items/1$`));
    await expect(page.getByText(world.b.itemTitle).first()).toBeVisible();
  });

  test('namespace filter and namespace page narrow the list', async ({ page, request, testUser }) => {
    const adminToken = getAdminToken();
    await api.addMemberInNamespace(request, adminToken, world.key, testUser.id, 'owner', world.a.slug);
    await api.addMemberInNamespace(request, adminToken, world.key, testUser.id, 'owner', world.b.slug);
    await addItem(request, adminToken, world, world.a);
    await addItem(request, adminToken, world, world.b);

    await page.goto('/d/items');
    await expect(row(page, world.a.itemTitle)).toBeVisible();
    await expect(row(page, world.b.itemTitle)).toBeVisible();

    await page.getByRole('button', { name: 'Namespace', exact: true }).click();
    // The checkbox is controlled by the URL, so click it and read the result rather than `check()`.
    await page.getByRole('checkbox', { name: world.a.name, exact: true }).click();
    await expect(page).toHaveURL(new RegExp(`namespace=${world.a.slug}`));
    await expect(page.getByRole('checkbox', { name: world.a.name, exact: true })).toBeChecked();
    await expect(row(page, world.a.itemTitle)).toBeVisible();
    await expect(row(page, world.b.itemTitle)).toHaveCount(0);

    // The namespace's own page: A only, and no namespace filter to pick another.
    await page.goto(`/${world.a.slug}/items`);
    await expect(row(page, world.a.itemTitle)).toBeVisible();
    await expect(row(page, world.b.itemTitle)).toHaveCount(0);
    await expect(page.getByRole('heading', { name: /Items/ })).toContainText(world.a.name);
    await expect(page.getByRole('button', { name: 'Namespace', exact: true })).toHaveCount(0);
  });

  test('board view groups by status category', async ({ page, request, testUser }) => {
    const adminToken = getAdminToken();
    await api.addMemberInNamespace(request, adminToken, world.key, testUser.id, 'owner', world.a.slug);
    await api.addMemberInNamespace(request, adminToken, world.key, testUser.id, 'owner', world.b.slug);
    await addItem(request, adminToken, world, world.a);
    await addItem(request, adminToken, world, world.b);

    await page.goto('/d/items?view=board');

    for (const name of ['To do', 'In progress', 'Done', 'Cancelled']) {
      await expect(page.getByRole('heading', { level: 3, name, exact: true })).toBeVisible();
    }
    const todo = page.getByRole('region', { name: 'To do', exact: true });
    // A card is a listitem whose title is a real link to the item in its own namespace.
    for (const side of [world.a, world.b]) {
      const card = todo.getByRole('listitem').filter({ hasText: side.itemTitle });
      await expect(card).toHaveCount(1);
      // Each card carries its namespace, since the key alone does not say where it lives.
      await expect(card).toContainText(side.name);
      await expect(card.getByRole('link', { name: side.itemTitle })).toHaveAttribute(
        'href',
        `/${side.slug}/projects/${world.key}/items/1`,
      );
    }
    await expect(page.getByRole('region', { name: 'Done', exact: true }).getByRole('listitem')).toHaveCount(0);
  });

  test('board cards show the status badge', async ({ page, request, testUser }) => {
    const adminToken = getAdminToken();
    await api.addMemberInNamespace(request, adminToken, world.key, testUser.id, 'owner', world.b.slug);
    await addItem(request, adminToken, world, world.b);

    // The badge's text is the status's English display name; read the item's status
    // from the API so a changed workflow default fails here, not as a vague text miss.
    const res = await request.get(`${BASE_URL}/api/v1/items?namespace=${world.b.slug}`, {
      headers: { Authorization: `Bearer ${testUser.token}` },
    });
    const created = ((await res.json()).data as Array<{ title: string; status: string }>).find((i) => i.title === world.b.itemTitle);
    expect(created?.status).toBe('backlog');

    await page.goto('/d/items?view=board');
    const card = page
      .getByRole('region', { name: 'To do', exact: true })
      .getByRole('listitem')
      .filter({ hasText: world.b.itemTitle });
    await expect(card).toBeVisible();
    await expect(card).toContainText('Backlog');
  });

  test('list shows the shared columns and badges', async ({ page, request, testUser }) => {
    const adminToken = getAdminToken();
    await api.addMemberInNamespace(request, adminToken, world.key, testUser.id, 'owner', world.a.slug);
    await addItem(request, adminToken, world, world.a);

    await page.setViewportSize({ width: 1440, height: 900 });
    await page.goto('/d/items');

    await expect(page.getByRole('columnheader', { name: 'Type' })).toBeVisible();
    await expect(page.getByRole('columnheader', { name: 'SLA' })).toBeVisible();
    // The task's type badge, in the row it belongs to.
    await expect(row(page, world.a.itemTitle)).toContainText('Task');
  });

  test('list carries SLA for a project with targets', async ({ page, request, testUser }) => {
    const adminToken = getAdminToken();
    await api.addMemberInNamespace(request, adminToken, world.key, testUser.id, 'owner', world.a.slug);
    await api.addMemberInNamespace(request, adminToken, world.key, testUser.id, 'owner', world.b.slug);

    // A target for tasks in A's initial status at the default priority, so the item
    // created next carries an SLA. B has none.
    const workflows = await api.listProjectWorkflows(request, adminToken, world.key, world.a.slug);
    const wf = workflows.find((w) => w.name === 'Task Workflow') ?? workflows.find((w) => w.is_default) ?? workflows[0];
    const detail = await api.getWorkflow(request, adminToken, wf.id);
    const initialStatus = [...detail.statuses].sort((x: any, y: any) => x.position - y.position)[0].name;
    const targetSeconds = 7200;
    await api.setSLATargets(
      request, adminToken, world.key, 'task', wf.id,
      [{ status_name: initialStatus, priority: 'medium', target_seconds: targetSeconds, calendar_mode: '24x7' }],
      world.a.slug,
    );
    await addItem(request, adminToken, world, world.a);
    await addItem(request, adminToken, world, world.b);

    // The API: A's row carries the target, B's row has no SLA at all. The batched
    // SLA query swallows its errors, so a missing field is the only symptom.
    const res = await request.get(`${BASE_URL}/api/v1/items?namespace=${world.a.slug},${world.b.slug}`, {
      headers: { Authorization: `Bearer ${testUser.token}` },
    });
    expect(res.ok()).toBe(true);
    const rows = (await res.json()).data as Array<{ title: string; sla?: { target_seconds: number } | null }>;
    expect(rows.find((i) => i.title === world.a.itemTitle)?.sla?.target_seconds).toBe(targetSeconds);
    expect(rows.find((i) => i.title === world.b.itemTitle)?.sla ?? null).toBeNull();

    // The page: A's row shows the indicator ("2h left"), B's does not.
    await page.setViewportSize({ width: 1440, height: 900 });
    await page.goto(`/d/items?namespace=${world.a.slug},${world.b.slug}`);
    await expect(row(page, world.a.itemTitle)).toContainText(/left/);
    await expect(row(page, world.b.itemTitle)).toBeVisible();
    await expect(row(page, world.b.itemTitle)).not.toContainText(/left|overdue/);
  });

  test('watch toggles the item in its own namespace', async ({ page, request, testUser }) => {
    const adminToken = getAdminToken();
    await api.addMemberInNamespace(request, adminToken, world.key, testUser.id, 'owner', world.a.slug);
    await api.addMemberInNamespace(request, adminToken, world.key, testUser.id, 'owner', world.b.slug);
    const itemA = await addItem(request, adminToken, world, world.a);
    const itemB = await addItem(request, adminToken, world, world.b);
    // Same key, same number: only the namespace tells them apart.
    expect(itemA.display_id).toBe(itemB.display_id);

    await page.setViewportSize({ width: 1440, height: 900 });
    // The active namespace is `default`, neither A nor B, so the watch request has
    // to name B's namespace itself: the wrong one 404s, a key-only one hits A.
    await page.goto('/d/items');
    const rowB = row(page, world.b.itemTitle);
    await expect(rowB).toBeVisible();
    await expect(row(page, world.a.itemTitle)).toBeVisible();
    await rowB.hover();
    const watchRequest = page.waitForResponse((r) => r.request().method() === 'POST' && /\/items\/\d+\/watch$/.test(r.url()));
    await rowB.getByRole('button', { name: 'Watch', exact: true }).click();
    const watchResponse = await watchRequest;
    expect(watchResponse.ok()).toBe(true);
    expect(watchResponse.url()).toContain(`/api/v1/${world.b.slug}/projects/${world.key}/items/1/watch`);
    await expect(rowB.getByRole('button', { name: 'Unwatch', exact: true })).toBeVisible();

    // No project filter: the key alone is ambiguous across the two namespaces, and
    // the test user watches nothing else.
    await expect
      .poll(async () => {
        const watched = await api.listWatchedItems(request, testUser.token);
        return watched.data.map((i) => i.id).sort();
      })
      .toContain(itemB.id);
    const watched = await api.listWatchedItems(request, testUser.token);
    expect(watched.data.map((i) => i.id)).not.toContain(itemA.id);
  });

  test('Enter opens the highlighted row in its own namespace', async ({ page, request, testUser }) => {
    const adminToken = getAdminToken();
    await api.addMemberInNamespace(request, adminToken, world.key, testUser.id, 'owner', world.a.slug);
    await api.addMemberInNamespace(request, adminToken, world.key, testUser.id, 'owner', world.b.slug);
    await addItem(request, adminToken, world, world.a);
    await addItem(request, adminToken, world, world.b);

    await page.setViewportSize({ width: 1440, height: 900 });
    await page.goto('/d/items');
    await expect(row(page, world.a.itemTitle)).toBeVisible();

    // Filter to B alone, then leave the search box (Escape blurs it) so `j` is a shortcut.
    await page.getByPlaceholder('Search items... ( / )').filter({ visible: true }).fill(world.b.itemTitle);
    await expect(row(page, world.a.itemTitle)).toHaveCount(0);
    await expect(row(page, world.b.itemTitle)).toBeVisible();
    await page.keyboard.press('Escape');

    await page.keyboard.press('j');
    await expect(row(page, world.b.itemTitle)).toHaveAttribute('data-active', 'true');
    await page.keyboard.press('Enter');
    await expect(page).toHaveURL(new RegExp(`/${world.b.slug}/projects/${world.key}/items/1$`));
  });

  test('a child item links to its parent in its own namespace', async ({ page, request, testUser }) => {
    const adminToken = getAdminToken();
    await api.addMemberInNamespace(request, adminToken, world.key, testUser.id, 'owner', world.a.slug);
    await api.addMemberInNamespace(request, adminToken, world.key, testUser.id, 'owner', world.b.slug);
    await addItem(request, adminToken, world, world.a);
    const parentB = await addItem(request, adminToken, world, world.b);
    const childTitle = `Child of B ${world.b.itemTitle}`;
    await api.createSubItem(request, adminToken, world.key, parentB.item_number, { title: childTitle, type: 'task' }, world.b.slug);

    await page.setViewportSize({ width: 1440, height: 900 });
    await page.goto('/d/items');

    // The active namespace is `default`, so a chip built from it would point at
    // /d/projects/<key>/items/<n>: a 404, or another item under the same key.
    const chip = row(page, childTitle).getByTestId('parent-chip');
    await expect(chip).toBeVisible();
    await expect(chip).toHaveAttribute('href', `/${world.b.slug}/projects/${world.key}/items/${parentB.item_number}`);
  });

  test('mobile shows item cards', async ({ page, request, testUser }) => {
    const adminToken = getAdminToken();
    await api.addMemberInNamespace(request, adminToken, world.key, testUser.id, 'owner', world.b.slug);
    await addItem(request, adminToken, world, world.b);

    await page.setViewportSize({ width: 390, height: 844 });
    await page.goto('/d/items');

    const card = page.getByRole('button').filter({ hasText: world.b.itemTitle });
    await expect(card).toBeVisible();
    // The key alone does not say which namespace the card is from.
    await expect(card).toContainText(world.b.name);
    await expect(page.getByRole('table')).toHaveCount(0);
  });

  test('removal hides a project on the next load', async ({ page, request, testUser }) => {
    const adminToken = getAdminToken();
    await api.addMemberInNamespace(request, adminToken, world.key, testUser.id, 'member', world.a.slug);
    await api.addMemberInNamespace(request, adminToken, world.key, testUser.id, 'member', world.b.slug);
    await addItem(request, adminToken, world, world.a);
    await addItem(request, adminToken, world, world.b);

    await page.goto('/d/items');
    await expect(row(page, world.a.itemTitle)).toBeVisible();
    await expect(row(page, world.b.itemTitle)).toBeVisible();

    await api.removeMemberInNamespace(request, adminToken, world.key, testUser.id, world.b.slug);

    await page.reload();
    await expect(row(page, world.a.itemTitle)).toBeVisible();
    await expect(row(page, world.b.itemTitle)).toHaveCount(0);

    // The same holds for the API the page reads, not just what the page hides.
    const res = await request.get(`${BASE_URL}/api/v1/items`, {
      headers: { Authorization: `Bearer ${testUser.token}` },
    });
    expect(res.ok()).toBe(true);
    const titles = ((await res.json()).data as Array<{ title: string }>).map((i) => i.title);
    expect(titles).toContain(world.a.itemTitle);
    expect(titles).not.toContain(world.b.itemTitle);
  });

  test('customer-role project stays out of the global list', async ({ page, request, testUser }) => {
    const adminToken = getAdminToken();
    await api.addMemberInNamespace(request, adminToken, world.key, testUser.id, 'member', world.a.slug);
    await api.addMemberInNamespace(request, adminToken, world.key, testUser.id, 'customer', world.b.slug);
    await addItem(request, adminToken, world, world.a);
    await addItem(request, adminToken, world, world.b);

    await page.goto('/d/items');
    await expect(row(page, world.a.itemTitle)).toBeVisible();
    await expect(row(page, world.b.itemTitle)).toHaveCount(0);

    await page.goto('/d/items?view=board');
    await expect(page.getByRole('link', { name: new RegExp(world.a.itemTitle) })).toBeVisible();
    await expect(page.getByRole('link', { name: new RegExp(world.b.itemTitle) })).toHaveCount(0);

    // The namespace's own page is no way around it either. The list request is
    // the barrier: asserting "no row" on a table that is still loading would pass
    // whatever the endpoint returned, so wait for the page's own request and read
    // what it got.
    const nsListResponse = page.waitForResponse(
      (r) => r.request().method() === 'GET' && /\/api\/v1\/items\?/.test(r.url()) && r.url().includes(`namespace=${world.b.slug}`),
    );
    await page.goto(`/${world.b.slug}/items`);
    const nsList = await nsListResponse;
    expect(nsList.ok()).toBe(true);
    expect(((await nsList.json()).data as Array<{ title: string }>).map((i) => i.title)).not.toContain(world.b.itemTitle);
    await expect(page.getByRole('heading', { name: /Items/ })).toBeVisible();
    await expect(row(page, world.b.itemTitle)).toHaveCount(0);

    // The same request made directly, scoped to each namespace: B is empty of
    // the customer's item, and A (where they are a member) still returns theirs,
    // so an empty B is not just an empty endpoint.
    const inB = await request.get(`${BASE_URL}/api/v1/items?namespace=${world.b.slug}`, {
      headers: { Authorization: `Bearer ${testUser.token}` },
    });
    expect(inB.ok()).toBe(true);
    expect(((await inB.json()).data as Array<{ title: string }>).map((i) => i.title)).not.toContain(world.b.itemTitle);
    const inA = await request.get(`${BASE_URL}/api/v1/items?namespace=${world.a.slug}`, {
      headers: { Authorization: `Bearer ${testUser.token}` },
    });
    expect(inA.ok()).toBe(true);
    expect(((await inA.json()).data as Array<{ title: string }>).map((i) => i.title)).toContain(world.a.itemTitle);

    const res = await request.get(`${BASE_URL}/api/v1/items`, {
      headers: { Authorization: `Bearer ${testUser.token}` },
    });
    expect(res.ok()).toBe(true);
    const titles = ((await res.json()).data as Array<{ title: string }>).map((i) => i.title);
    expect(titles).toContain(world.a.itemTitle);
    expect(titles).not.toContain(world.b.itemTitle);
  });

  test('an admin sees projects they are not a member of unless hide_non_member_projects is on', async ({ page, request }) => {
    const adminToken = getAdminToken();
    await addItem(request, adminToken, world, world.a);
    await addItem(request, adminToken, world, world.b);

    // The preference is per user, so this runs as an admin of its own rather
    // than the setup admin the other admin specs drive in parallel. The world's
    // projects belong to the setup admin: this admin is a member of neither.
    const suffix = randomUUID().slice(0, 8);
    const admin = await createAssistantAdmin(request, adminToken, `e2e-gv-admin-${suffix}@test.local`, `Global Admin ${suffix}`);
    try {
      await page.addInitScript((token) => localStorage.setItem('weaver_token', token), admin.token);

      // The list request is the barrier: asserting "no row" on a table that is
      // still loading would pass whatever the endpoint returned.
      const itemsResponse = () =>
        page.waitForResponse((r) => r.request().method() === 'GET' && /\/api\/v1\/items(\?|$)/.test(r.url()));
      const titlesOf = async (res: Awaited<ReturnType<typeof itemsResponse>>) => {
        expect(res.ok()).toBe(true);
        return ((await res.json()).data as Array<{ title: string }>).map((i) => i.title);
      };

      // Preference off (the default): every project is in the global view.
      // Narrowed to this world's namespaces, so other specs' items never crowd a page.
      let pending = itemsResponse();
      await page.goto(`/d/items?namespace=${world.a.slug},${world.b.slug}`);
      expect(await titlesOf(await pending)).toEqual(expect.arrayContaining([world.a.itemTitle, world.b.itemTitle]));
      await expect(row(page, world.a.itemTitle)).toBeVisible();
      await expect(row(page, world.b.itemTitle)).toBeVisible();

      // Preference on: only the projects they are a member of, so neither.
      await api.setPreference(request, admin.token, 'hide_non_member_projects', true);
      pending = itemsResponse();
      await page.reload();
      const titles = await titlesOf(await pending);
      expect(titles).not.toContain(world.a.itemTitle);
      expect(titles).not.toContain(world.b.itemTitle);
      await expect(page.getByRole('heading', { name: /Items/ })).toBeVisible();
      await expect(row(page, world.a.itemTitle)).toHaveCount(0);
      await expect(row(page, world.b.itemTitle)).toHaveCount(0);

      // Turning it off again brings them back.
      await api.setPreference(request, admin.token, 'hide_non_member_projects', false);
      pending = itemsResponse();
      await page.reload();
      expect(await titlesOf(await pending)).toContain(world.a.itemTitle);
      await expect(row(page, world.a.itemTitle)).toBeVisible();
    } finally {
      await api.deactivateUser(request, adminToken, admin.id).catch(() => {});
    }
  });

  test('new item from the global view asks for a project and creates in its namespace', async ({ page, request, testUser }) => {
    const adminToken = getAdminToken();
    await api.addMemberInNamespace(request, adminToken, world.key, testUser.id, 'owner', world.a.slug);
    await api.addMemberInNamespace(request, adminToken, world.key, testUser.id, 'owner', world.b.slug);
    const created = 'Created from the global view';

    await page.setViewportSize({ width: 1440, height: 900 });
    await page.goto('/d/items');
    await page.getByRole('button', { name: 'New Item', exact: true }).click();

    const dialog = page.getByRole('dialog').first();
    await expect(dialog).toBeVisible();
    await dialog.getByRole('button', { name: /Select project/ }).click();

    // Both projects share a key, so the options sit under their namespace's name.
    await expect(page.locator('li[role="presentation"]').filter({ hasText: world.a.name })).toBeVisible();
    await expect(page.locator('li[role="presentation"]').filter({ hasText: world.b.name })).toBeVisible();
    const optionA = page.getByRole('button', { name: `${world.a.name} / ${world.key} — ${world.a.projectName}`, exact: true });
    const optionB = page.getByRole('button', { name: `${world.b.name} / ${world.key} — ${world.b.projectName}`, exact: true });
    await expect(optionA).toBeVisible();
    await optionB.click();

    await dialog.locator('select#type').selectOption('task');
    await dialog.locator('input#title').fill(created);
    await dialog.getByRole('button', { name: 'Create', exact: true }).click();
    await expect(dialog).not.toBeVisible();

    // Created in B, not in the project with the same key in A.
    const inB = await request.get(`${BASE_URL}/api/v1/${world.b.slug}/projects/${world.key}/items`, {
      headers: { Authorization: `Bearer ${testUser.token}` },
    });
    expect(((await inB.json()).data as Array<{ title: string }>).map((i) => i.title)).toContain(created);
    const inA = await request.get(`${BASE_URL}/api/v1/${world.a.slug}/projects/${world.key}/items`, {
      headers: { Authorization: `Bearer ${testUser.token}` },
    });
    expect(((await inA.json()).data as Array<{ title: string }>).map((i) => i.title)).not.toContain(created);

    // And the list shows it under B.
    await page.reload();
    await expect(row(page, created)).toContainText(world.b.name);
  });
});
