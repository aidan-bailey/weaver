import { randomUUID } from 'crypto';
import type { APIRequestContext, Page } from '@playwright/test';
import { test, expect, getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';

// Add user in a project's settings: someone outside the project's namespace is invited by email. Someone in it, as a
// member or through another of its projects, is added at once, and nobody is outside the default namespace (ADEVT-1935).

const NOTE = 'Not in this namespace — invite by email';

test.beforeAll(async ({ request }) => {
  await api.enableNamespaces(request, getAdminToken());
});

/** Creates a person who shares `seedKey` with the searcher: the search lists only people who share a project. */
async function createPerson(request: APIRequestContext, ownerToken: string, seedKey: string, name: string, namespace = 'default') {
  const { user } = await api.createUser(request, getAdminToken(), `${name.toLowerCase().replaceAll(' ', '-')}@e2e.local`, name);
  await api.addMemberInNamespace(request, ownerToken, seedKey, user.id, 'member', namespace);
  return user;
}

/** Types a name in the search field and returns the person's row in the results. */
async function find(page: Page, name: string) {
  await page.getByPlaceholder('Search by name or email...').fill(name);
  const row = page.getByRole('button').filter({ hasText: name });
  await expect(row).toBeVisible({ timeout: 15000 });
  return row;
}

/** Presses Add for the people staged and waits for the answer: until it comes, a staged person's chip shows their email too. */
async function pressAdd(page: Page, projectKey: string) {
  const added = page.waitForResponse((r) => r.request().method() === 'POST' && r.url().endsWith(`/projects/${projectKey}/members`));
  await page.getByRole('button', { name: 'Add', exact: true }).click();
  expect((await added).status()).toBe(201);
  await expect(page.getByRole('button', { name: 'Remove', exact: true })).toHaveCount(0);
}

test.describe('Add user in a namespace of its own', () => {
  for (const width of [360, 1280]) {
    test(`at ${width} px someone from outside gets an invite by email, and people in the namespace are added`, async ({ page, request, testUser }) => {
      await page.setViewportSize({ width, height: 800 });
      const admin = getAdminToken();
      const id = randomUUID().slice(0, 6);
      const slug = `ns-invite-${id}`;
      const key = `I${id.slice(0, 4).toUpperCase()}`;
      const siblingKey = `B${id.slice(0, 4).toUpperCase()}`;
      const seedKey = `S${id.slice(0, 4).toUpperCase()}`;
      await api.createNamespace(request, admin, slug, `Invite ${id}`);
      try {
        await api.addNamespaceMember(request, admin, slug, testUser.id, 'admin');
        await api.createProject(request, testUser.token, key, `Inviting ${id}`, slug);
        await api.createProject(request, testUser.token, siblingKey, `Sibling ${id}`, slug);
        await api.createProject(request, testUser.token, seedKey, `Shared ${id}`);
        const outsider = await createPerson(request, testUser.token, seedKey, `Olive Outsider ${id}`);
        const insider = await createPerson(request, testUser.token, seedKey, `Ivan Insider ${id}`);
        await api.addNamespaceMember(request, admin, slug, insider.id, 'member');
        const colleague = await createPerson(request, testUser.token, siblingKey, `Cora Colleague ${id}`, slug);

        await page.goto(`/${slug}/projects/${key}/settings?tab=users`);

        // The note must not take the name's room.
        let row = await find(page, outsider.display_name);
        await expect(row.getByText(NOTE, { exact: true })).toBeVisible();
        const name = row.getByText(outsider.display_name, { exact: true });
        expect(await name.evaluate((el) => el.scrollWidth <= el.clientWidth + 1)).toBe(true);
        await row.click();

        const dialog = page.getByRole('dialog');
        await expect(dialog.getByRole('heading', { name: 'Send Email Invite', exact: true })).toBeVisible();
        await expect(dialog.getByText(outsider.email)).toBeVisible();
        await expect(dialog.getByText('They join once they accept it.')).toBeVisible();
        const sent = page.waitForResponse((r) => r.request().method() === 'POST' && r.url().includes(`/projects/${key}/invites`));
        await dialog.getByRole('button', { name: 'Send Invite', exact: true }).click();
        const answer = await sent;
        expect(answer.status()).toBe(201);
        const { code } = (await answer.json()).data;
        await expect(page.getByText(outsider.email)).toBeVisible();
        await expect(page.getByText('Invited', { exact: true })).toBeVisible();
        expect((await api.waitForMailpitMessage(request, outsider.email, { timeoutMs: 15000 })).HTML).toContain(code);

        // A member of the namespace, then someone who only works on another of its projects.
        for (const person of [insider, colleague]) {
          row = await find(page, person.display_name);
          await expect(row.getByText(NOTE, { exact: true })).toHaveCount(0);
          await row.click();
          await pressAdd(page, key);
          await expect(page.getByText(person.email).filter({ visible: true })).toBeVisible();
        }

        const members = await api.listMembers(request, testUser.token, key, slug);
        expect(members.map((m) => m.email).sort()).toEqual([insider.email, colleague.email, testUser.email].sort());
      } finally {
        for (const k of [key, siblingKey]) await api.deleteProject(request, admin, k, slug).catch(() => {});
        await api.deleteProject(request, admin, seedKey).catch(() => {});
        await api.deleteNamespace(request, admin, slug).catch(() => {});
      }
    });
  }

  test('with the role Owner chosen the page says an invite cannot make an owner', async ({ page, request, testUser }) => {
    const admin = getAdminToken();
    const id = randomUUID().slice(0, 6);
    const slug = `ns-owner-${id}`;
    const key = `O${id.slice(0, 4).toUpperCase()}`;
    await api.createNamespace(request, admin, slug, `Owner ${id}`);
    try {
      await api.addNamespaceMember(request, admin, slug, testUser.id, 'admin');
      await api.createProject(request, testUser.token, key, `Owning ${id}`, slug);
      await page.goto(`/${slug}/projects/${key}/settings?tab=users`);
      await page.getByRole('button', { name: 'Member', exact: true }).click();
      await page.getByRole('button', { name: /^Owner\s*Full control/ }).click();

      const email = `new-owner-${id}@e2e.local`;
      await page.getByPlaceholder('Search by name or email...').fill(email);
      await page.getByRole('button', { name: `Invite "${email}" by email`, exact: true }).click();
      const refusal = page.getByText(/^An invite can't make someone an owner\./);
      await expect(refusal).toBeVisible();
      await expect(page.getByRole('dialog')).toHaveCount(0);

      // The message goes with the role it is about.
      await page.getByRole('button', { name: 'Owner', exact: true, disabled: false }).click();
      await page.getByRole('button', { name: /^Viewer\s*Read-only/ }).click();
      await expect(refusal).toHaveCount(0);
    } finally {
      await api.deleteProject(request, admin, key, slug).catch(() => {});
      await api.deleteNamespace(request, admin, slug).catch(() => {});
    }
  });
});

test('in the default namespace someone who is only in another one is added, not invited', async ({ page, request, testUser, testProject }) => {
  const admin = getAdminToken();
  const id = randomUUID().slice(0, 6);
  const slug = `ns-only-${id}`;
  const seedKey = `D${id.slice(0, 4).toUpperCase()}`;
  await api.createNamespace(request, admin, slug, `Only ${id}`);
  try {
    await api.addNamespaceMember(request, admin, slug, testUser.id, 'admin');
    await api.createProject(request, testUser.token, seedKey, `Shared ${id}`, slug);
    const person = await createPerson(request, testUser.token, seedKey, `Nora Elsewhere ${id}`, slug);
    expect((await api.searchUsers(request, testUser.token, person.email)).find((u) => u.id === person.id)?.namespace_slugs).toEqual([slug]);

    await page.goto(`/d/projects/${testProject.key}/settings?tab=users`);
    const row = await find(page, person.display_name);
    await expect(row.getByText(NOTE, { exact: true })).toHaveCount(0);
    await row.click();
    await pressAdd(page, testProject.key);
    await expect(page.getByText(person.email).filter({ visible: true })).toBeVisible();
    expect((await api.listMembers(request, testUser.token, testProject.key)).map((m) => m.email)).toContain(person.email);
  } finally {
    await api.deleteProject(request, admin, seedKey, slug).catch(() => {});
    await api.deleteNamespace(request, admin, slug).catch(() => {});
  }
});
