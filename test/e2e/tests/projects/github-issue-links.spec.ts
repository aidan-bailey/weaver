import type { Page } from '@playwright/test';
import { randomUUID } from 'crypto';
import { test, expect, getAdminToken, type TestProject, type TestUser } from '../../lib/fixtures';
import * as api from '../../lib/api';
import { waitForPageReady, withSyncedIssues } from '../../lib/githubIssues';
import { createLoggedInUser } from '../../lib/loom';

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';
const TITLE = 'Login returns 500 on expired token';
// The title of the GitHub stub's `issues-hostile-*` issue.
const HOSTILE_TITLE = 'Hostile <img src="/api/v1/issue-title-probe" onerror="alert(1)"> [click](javascript:alert(1))';

const searchBox = (page: Page) => page.getByRole('combobox', { name: 'Link an issue: search by number or title', exact: true });
const linkedRows = (page: Page) => page.getByRole('list', { name: 'Linked issues', exact: true }).getByRole('listitem');

function createItem(request: Parameters<typeof api.createWorkItem>[0], user: TestUser, project: TestProject) {
  return api.createWorkItem(request, user.token, project.key, { title: 'Linker', type: 'task' });
}

const issuesTab = (projectKey: string, itemNumber: number) => `/d/projects/${projectKey}/items/${itemNumber}?tab=issues`;

/** The API's answer to the item's linked issues, or to the project's members, which decide what the page offers. */
const answered = (page: Page, pathEnd: string) =>
  page.waitForResponse((r) => {
    const path = new URL(r.url()).pathname;
    return r.request().method() === 'GET' && path.startsWith('/api/') && path.endsWith(pathEnd);
  });

test.describe('GitHub issue links on a work item', () => {
  test('an item links and unlinks an issue from its Issues tab, and the activity log records both', async ({ page, request, testUser, testProject }) => {
    await withSyncedIssues(request, testUser.token, testProject.key, async (repo) => {
      const item = await createItem(request, testUser, testProject);
      const issueHref = `/d/projects/${testProject.key}/issues/${repo.id}/1`;
      await page.goto(issuesTab(testProject.key, item.item_number));
      await waitForPageReady(page);
      await expect(page.getByText('No linked issues.')).toBeVisible();

      await searchBox(page).fill('Login');
      await page.getByRole('option', { name: `${repo.name}#1` }).click();
      const rows = linkedRows(page);
      await expect(rows).toHaveCount(1);
      await expect(rows.getByText(`${repo.name}#1`, { exact: true })).toBeVisible();
      await expect(rows.getByText(TITLE, { exact: true })).toBeVisible();
      await expect(rows.getByText('Open', { exact: true })).toBeVisible();
      await expect(rows.getByText('bug', { exact: true })).toBeVisible();
      await expect(rows.getByRole('link')).toHaveAttribute('href', issueHref);
      await expect(searchBox(page)).toHaveValue('');

      // A linked issue is not offered again, here by its number.
      const searched = page.waitForResponse((r) => {
        const url = new URL(r.url());
        return url.pathname.endsWith(`/projects/${testProject.key}/issues`) && url.searchParams.get('q') === '1';
      });
      await searchBox(page).fill('1');
      await searched;
      await expect(page.getByText('No issues match.')).toBeVisible();
      await expect(page.getByRole('option', { name: `${repo.name}#1` })).toHaveCount(0);
      await searchBox(page).press('Escape');

      await page.getByRole('button', { name: `Unlink ${repo.name}#1`, exact: true }).click();
      await expect(page.getByText('No linked issues.')).toBeVisible();
      await expect(rows).toHaveCount(0);

      await page.getByRole('button', { name: 'Activity', exact: true }).click();
      for (const label of ['linked GitHub issue', 'unlinked GitHub issue']) {
        const event = page.getByTestId('activity-event').filter({ has: page.getByText(label, { exact: true }) });
        await expect(event).toHaveCount(1);
        await expect(event.getByRole('link', { name: `${repo.name}#1`, exact: true })).toHaveAttribute('href', issueHref);
      }
      await expect(page.getByText(TITLE)).toHaveCount(0);
    });
  });

  test('searching by number finds a closed issue', async ({ page, request, testUser, testProject }) => {
    await withSyncedIssues(request, testUser.token, testProject.key, async (repo) => {
      const item = await createItem(request, testUser, testProject);
      await page.goto(issuesTab(testProject.key, item.item_number));
      await waitForPageReady(page);

      await searchBox(page).fill('2');
      const option = page.getByRole('option', { name: `${repo.name}#2` });
      await expect(option).toContainText('Dark mode toggle');
      await expect(option).toContainText('Closed');

      // The keyboard picks it too.
      await searchBox(page).press('ArrowDown');
      await expect(option).toHaveAttribute('aria-selected', 'true');
      await searchBox(page).press('Enter');
      await expect(linkedRows(page)).toHaveCount(1);
      await expect(linkedRows(page)).toContainText('Dark mode toggle');
      await expect(linkedRows(page).getByText('Closed', { exact: true })).toBeVisible();
    });
  });

  test('an issue of a repository that left the project shows only its number, and can be unlinked', async ({ page, request, testUser, testProject }) => {
    await withSyncedIssues(request, testUser.token, testProject.key, async (repo) => {
      const item = await createItem(request, testUser, testProject);
      await api.linkItemIssue(request, testUser.token, testProject.key, item.item_number, repo.id, 1);
      await api.unassignProjectRepository(request, testUser.token, testProject.key, repo.id);

      const listed = answered(page, `/items/${item.item_number}/issues`);
      await page.goto(issuesTab(testProject.key, item.item_number));
      await waitForPageReady(page);
      const body = await (await listed).text();
      expect(body).toContain(repo.id);
      expect(body).not.toContain(TITLE);

      const rows = linkedRows(page);
      await expect(rows).toHaveCount(1);
      await expect(rows).toContainText(`${repo.name}#1`);
      await expect(rows.getByText('Not assigned to this project', { exact: true })).toBeVisible();
      await expect(rows.getByRole('link')).toHaveCount(0);
      await expect(rows.getByText('Open', { exact: true })).toHaveCount(0);
      await expect(page.getByText(TITLE)).toHaveCount(0);
      await expect(page.getByText('This project has no GitHub repository, so there are no issues to link.')).toBeVisible();

      await page.getByRole('button', { name: `Unlink ${repo.name}#1`, exact: true }).click();
      await expect(page.getByText('No linked issues.')).toBeVisible();
      expect(await api.listItemIssues(request, testUser.token, testProject.key, item.item_number)).toEqual([]);
    });
  });

  test('a viewer sees the linked issues and nothing to change them with', async ({ browser, request, testUser, testProject }) => {
    await withSyncedIssues(request, testUser.token, testProject.key, async (repo) => {
      const item = await createItem(request, testUser, testProject);
      await api.linkItemIssue(request, testUser.token, testProject.key, item.item_number, repo.id, 1);
      const viewer = await createLoggedInUser(request, getAdminToken(), `e2e-viewer-${randomUUID().slice(0, 8)}@test.local`, 'E2E Viewer');
      const context = await browser.newContext({
        storageState: { cookies: [], origins: [{ origin: BASE_URL, localStorage: [{ name: 'weaver_token', value: viewer.token }] }] },
      });
      try {
        await api.addMember(request, testUser.token, testProject.key, viewer.id, 'viewer');
        const page = await context.newPage();
        const members = answered(page, `/projects/${testProject.key}/members`);
        const listed = answered(page, `/items/${item.item_number}/issues`);
        await page.goto(issuesTab(testProject.key, item.item_number));
        await Promise.all([members, listed]);
        await waitForPageReady(page);

        await expect(linkedRows(page)).toContainText(TITLE);
        await expect(searchBox(page)).toHaveCount(0);
        await expect(page.getByRole('button', { name: /^Unlink / })).toHaveCount(0);
      } finally {
        await context.close();
        await api.deactivateUser(request, getAdminToken(), viewer.id).catch(() => {});
      }
    });
  });

  test('a hostile issue title is only text on the item page', async ({ page, request, testUser, testProject }) => {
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
        await page.goto(issuesTab(testProject.key, item.item_number));
        await waitForPageReady(page);

        await searchBox(page).fill('Hostile');
        const option = page.getByRole('option', { name: `${repo.name}#1` });
        await expect(option).toContainText(HOSTILE_TITLE);
        await option.click();
        await expect(linkedRows(page).getByText(HOSTILE_TITLE, { exact: true })).toBeVisible();
        await expect(linkedRows(page).getByText('<b>label</b>', { exact: true })).toBeVisible();

        await page.waitForTimeout(2000); // a stray fetch starts just after the title shows
        expect(fired).toEqual([]);
        await expect(page.locator('img[src*="issue-title-probe"]')).toHaveCount(0);
        await expect(page.locator('a[href^="javascript:"]')).toHaveCount(0);
        await expect(linkedRows(page).locator('b')).toHaveCount(0);
      },
      { hostile: true },
    );
  });
});
