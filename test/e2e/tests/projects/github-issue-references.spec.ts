import type { APIRequestContext, Locator, Page } from '@playwright/test';
import { randomUUID } from 'crypto';
import { test, expect, getAdminToken, type TestProject, type TestUser } from '../../lib/fixtures';
import * as api from '../../lib/api';
import { waitForPageReady, withSyncedIssues } from '../../lib/githubIssues';
import { createLoggedInUser } from '../../lib/loom';
import { entityRows, openPaletteAndType, paletteInput } from '../../lib/palette';

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';
const TITLE = 'Login returns 500 on expired token';
// The title of the GitHub stub's `issues-hostile-*` issue.
const HOSTILE_TITLE = 'Hostile <img src="/api/v1/issue-title-probe" onerror="alert(1)"> [click](javascript:alert(1))';

const issuePath = (projectKey: string, repoId: string, number = 1) => `/d/projects/${projectKey}/issues/${repoId}/${number}`;

const mentionInput = (page: Page) => page.getByPlaceholder(/search to insert link/i);
/** A row of the `@` dialog; only its rows carry `data-selected`. */
const mentionRow = (page: Page, reference: string) =>
  page.locator('button[data-selected]').filter({ has: page.getByText(reference, { exact: true }) });
const paletteRow = (page: Page, reference: string) =>
  entityRows(page).filter({ has: page.getByText(reference, { exact: true }) });

/** Types `@` into an empty field and searches the dialog it opens. */
async function mention(page: Page, field: Locator, query: string) {
  await field.click();
  await field.press('@');
  await expect(mentionInput(page)).toBeFocused();
  await mentionInput(page).fill(query);
}

const commentBox = (page: Page) => page.getByPlaceholder(/add a comment/i);

function createItem(request: APIRequestContext, user: TestUser, project: TestProject) {
  return api.createWorkItem(request, user.token, project.key, { title: 'Writer', type: 'task' });
}

async function openItem(page: Page, projectKey: string, itemNumber: number) {
  await page.goto(`/d/projects/${projectKey}/items/${itemNumber}`);
  await waitForPageReady(page);
}

/** The issue results of a search, as the API answers `token`. */
async function searchIssues(request: APIRequestContext, token: string, query: string) {
  const res = await request.get(`${BASE_URL}/api/v1/search?q=${encodeURIComponent(query)}&entity_type=github_issue`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  expect(res.ok()).toBe(true);
  const body = await res.json();
  return body.data.fts.results as { repository_id: string; repository_full_name?: string }[];
}

test.describe('GitHub issue references', () => {
  test('Cmd/Ctrl+K finds an issue by a word and by its number, and opens it', async ({ page, request, testUser, testProject }) => {
    await withSyncedIssues(request, testUser.token, testProject.key, async (repo) => {
      await page.goto(`/d/projects/${testProject.key}/items`);
      await waitForPageReady(page);

      await openPaletteAndType(page, 'expired');
      const one = paletteRow(page, `${repo.name}#1`);
      await expect(one).toContainText(TITLE);
      await expect(one.getByText('Open', { exact: true })).toBeVisible();
      await expect(page.getByRole('dialog').getByText('GitHub issues', { exact: true })).toBeVisible();

      await paletteInput(page).fill(`${repo.name}#2`);
      const two = paletteRow(page, `${repo.name}#2`);
      await expect(two).toContainText('Dark mode toggle');
      await expect(two.getByText('Closed', { exact: true })).toBeVisible();
      await two.click();
      await expect(page).toHaveURL(new RegExp(`${issuePath(testProject.key, repo.id, 2)}$`));
      await expect(page.getByRole('heading', { name: /Dark mode toggle/ })).toBeVisible();
    });
  });

  test('@ in a comment inserts a reference that opens the issue', async ({ page, request, testUser, testProject }) => {
    await withSyncedIssues(request, testUser.token, testProject.key, async (repo) => {
      const item = await createItem(request, testUser, testProject);
      await openItem(page, testProject.key, item.item_number);

      await mention(page, commentBox(page), 'expired');
      const row = mentionRow(page, `${repo.name}#1`);
      await expect(row).toContainText(TITLE);
      await expect(row.getByText('Open', { exact: true })).toBeVisible();
      await row.click();
      await expect(mentionInput(page)).toHaveCount(0);
      await expect(commentBox(page)).toHaveValue(`[${repo.name}#1](${issuePath(testProject.key, repo.id)})`);

      await page.getByRole('button', { name: 'Add Comment', exact: true }).click();
      await page.getByRole('link', { name: `${repo.name}#1`, exact: true }).click();
      await expect(page).toHaveURL(new RegExp(`${issuePath(testProject.key, repo.id)}$`));
      await expect(page.getByRole('heading', { name: new RegExp(TITLE) })).toBeVisible();

      // A reference is only text: the item has no link to the issue.
      await page.goto(`/d/projects/${testProject.key}/items/${item.item_number}?tab=issues`);
      await expect(page.getByText('No linked issues.')).toBeVisible();
      expect(await api.listItemIssues(request, testUser.token, testProject.key, item.item_number)).toEqual([]);
    });
  });

  test('@ in a description inserts the same reference', async ({ page, request, testUser, testProject }) => {
    await withSyncedIssues(request, testUser.token, testProject.key, async (repo) => {
      const item = await createItem(request, testUser, testProject);
      await openItem(page, testProject.key, item.item_number);

      await page.getByRole('heading', { name: 'Description', exact: true }).dblclick();
      const field = page.locator('textarea:focus');
      await field.press('@');
      // The dialog empties its box as it opens, and takes the focus after that.
      await expect(mentionInput(page)).toBeFocused();
      await mentionInput(page).fill('expired');
      await mentionRow(page, `${repo.name}#1`).click();
      await expect(field).toHaveValue(`[${repo.name}#1](${issuePath(testProject.key, repo.id)})`);

      await page.getByRole('button', { name: 'Save', exact: true }).click();
      await expect(page.getByRole('link', { name: `${repo.name}#1`, exact: true })).toHaveAttribute('href', issuePath(testProject.key, repo.id));
    });
  });

  test('@ keeps to the current project when two projects use the repository', async ({ page, request, testUser, testProject }) => {
    // Search answers a repository of two projects for the first by key: `first`, not the one written in.
    const first = await api.createProject(request, testUser.token, `A${testProject.key.slice(1)}`, `First ${testProject.key}`);
    try {
      await withSyncedIssues(request, testUser.token, testProject.key, async (repo) => {
        await api.assignProjectRepository(request, testUser.token, first.key, repo.id);
        const reference = `${repo.name}#1`;
        const here = `[${reference}](${issuePath(testProject.key, repo.id)})`;

        // The settings page loads no repositories itself, so the dialog's own request is the one held here.
        let release = () => {};
        let held = new Promise<void>((resolve) => { release = resolve; });
        let fail = false;
        let asked = 0;
        await page.route(
          (url) => url.pathname.endsWith(`/projects/${testProject.key}/repositories`),
          async (route) => {
            asked++;
            if (fail) return route.fulfill({ status: 500, json: { error: { code: 'INTERNAL_ERROR', message: 'held' } } });
            await held;
            await route.continue();
          },
        );
        await page.goto(`/d/projects/${testProject.key}/settings`);
        await waitForPageReady(page);
        const settings = page.locator('#description');
        await expect(settings).toBeEditable();

        // Picked before the current project's repositories have loaded: the pick waits for them.
        await mention(page, settings, 'expired');
        await mentionRow(page, reference).click();
        await expect.poll(() => asked).toBe(1);
        await expect(settings).toHaveValue('@');
        release();
        await expect(settings).toHaveValue(here);

        // Closed while the pick waits: nothing is inserted.
        held = new Promise<void>((resolve) => { release = resolve; });
        await page.reload();
        await waitForPageReady(page);
        await mention(page, settings, 'expired');
        await mentionRow(page, reference).click();
        await expect.poll(() => asked).toBe(2);
        await page.keyboard.press('Escape');
        await expect(mentionInput(page)).toHaveCount(0);
        const loaded = page.waitForResponse((r) => new URL(r.url()).pathname.endsWith(`/projects/${testProject.key}/repositories`));
        release();
        await loaded;
        await page.waitForTimeout(500);
        await expect(settings).toHaveValue('@');

        // The repositories can't be loaded: the result's own project.
        fail = true;
        await page.reload();
        await waitForPageReady(page);
        await mention(page, settings, 'expired');
        await mentionRow(page, reference).click();
        await expect(settings).toHaveValue(`[${reference}](${issuePath(first.key, repo.id)})`);
        fail = false;

        // A new item's description, in the create dialog.
        await page.goto(`/d/projects/${testProject.key}/items`);
        await waitForPageReady(page);
        await page.getByRole('button', { name: 'New Item', exact: true }).click();
        const description = page.getByPlaceholder('Context, acceptance criteria, links...');
        await mention(page, description, 'expired');
        await mentionRow(page, reference).click();
        await expect(description).toHaveValue(here);
      });
    } finally {
      await api.deleteProject(request, testUser.token, first.key).catch(() => {});
    }
  });

  test("two repositories of one name are told apart by GitHub's full name", async ({ page, request, testUser, testProject }) => {
    // Both are `twin-<id>` in the catalog; the stub answers metadata, so a full name, for `issues-twin-*`.
    const id = randomUUID().slice(0, 8);
    const repos: { id: string; fullName: string }[] = [];
    try {
      for (const side of ['a', 'b']) {
        const fullName = `weaver-e2e/issues-twin-${id}-${side}`;
        const repo = await api.createNamespaceRepository(request, getAdminToken(), 'default', { url: fullName, name: `twin-${id}` });
        repos.push({ id: repo.id, fullName });
        await api.assignProjectRepository(request, testUser.token, testProject.key, repo.id);
      }
      await expect
        .poll(async () => (await searchIssues(request, testUser.token, 'expired')).map((r) => r.repository_full_name).sort(), { timeout: 30000 })
        .toEqual(repos.map((r) => r.fullName));

      const item = await createItem(request, testUser, testProject);
      await openItem(page, testProject.key, item.item_number);
      await openPaletteAndType(page, 'expired');
      for (const repo of repos) await expect(paletteRow(page, `${repo.fullName}#1`)).toContainText(TITLE);
      await page.keyboard.press('Escape');

      await mention(page, commentBox(page), 'expired');
      await expect(mentionRow(page, `${repos[0].fullName}#1`)).toBeVisible();
      await mentionRow(page, `${repos[1].fullName}#1`).click();
      await expect(commentBox(page)).toHaveValue(`[${repos[1].fullName}#1](${issuePath(testProject.key, repos[1].id)})`);
    } finally {
      for (const repo of repos) await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });

  test('a customer never gets an issue in search', async ({ request, testUser, testProject }) => {
    await withSyncedIssues(request, testUser.token, testProject.key, async (repo) => {
      const customer = await createLoggedInUser(request, getAdminToken(), `e2e-customer-${randomUUID().slice(0, 8)}@test.local`, 'E2E Customer');
      try {
        await api.addMember(request, testUser.token, testProject.key, customer.id, 'customer');
        expect((await searchIssues(request, testUser.token, 'expired')).map((r) => r.repository_id)).toEqual([repo.id]);
        expect(await searchIssues(request, customer.token, 'expired')).toEqual([]);
        expect(await searchIssues(request, customer.token, `${repo.name}#1`)).toEqual([]);
      } finally {
        await api.deactivateUser(request, getAdminToken(), customer.id).catch(() => {});
      }
    });
  });

  test('a hostile issue title is only text in both searches', async ({ page, request, testUser, testProject }) => {
    await withSyncedIssues(
      request,
      testUser.token,
      testProject.key,
      async (repo) => {
        const item = await createItem(request, testUser, testProject);
        const fired: string[] = [];
        page.on('request', (r) => {
          if (new URL(r.url()).pathname.includes('issue-title-probe')) fired.push(r.url());
        });
        page.on('dialog', (d) => {
          fired.push(`dialog: ${d.message()}`);
          void d.dismiss();
        });
        const onlyText = async (row: Locator) => {
          await expect(row.getByText(HOSTILE_TITLE, { exact: true })).toBeVisible();
          await page.waitForTimeout(2000); // a stray fetch starts just after the title shows
          expect(fired).toEqual([]);
          await expect(page.locator('img[src*="issue-title-probe"]')).toHaveCount(0);
          await expect(page.locator('a[href^="javascript:"]')).toHaveCount(0);
        };
        await openItem(page, testProject.key, item.item_number);

        await openPaletteAndType(page, 'Hostile');
        await onlyText(paletteRow(page, `${repo.name}#1`));
        await page.keyboard.press('Escape');
        await expect(paletteInput(page)).toHaveCount(0);

        await mention(page, commentBox(page), 'Hostile');
        await onlyText(mentionRow(page, `${repo.name}#1`));
        await mentionRow(page, `${repo.name}#1`).click();
        await expect(commentBox(page)).toHaveValue(`[${repo.name}#1](${issuePath(testProject.key, repo.id)})`);
      },
      { hostile: true },
    );
  });
});
