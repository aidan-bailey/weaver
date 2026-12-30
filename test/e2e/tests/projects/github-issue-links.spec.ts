import type { Locator, Page } from '@playwright/test';
import { randomUUID } from 'crypto';
import { test, expect, getAdminToken, type TestProject, type TestUser } from '../../lib/fixtures';
import * as api from '../../lib/api';
import { expectMirroredArrows } from '../../lib/board';
import { waitForPageReady, withSyncedIssues } from '../../lib/githubIssues';
import { createLoggedInUser } from '../../lib/loom';
import { createAssistantAdmin } from '../../lib/assistant';

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';
const TITLE = 'Login returns 500 on expired token';
// The title of the GitHub stub's `issues-hostile-*` issue.
const HOSTILE_TITLE = 'Hostile <img src="/api/v1/issue-title-probe" onerror="alert(1)"> [click](javascript:alert(1))';

const searchBox = (page: Page) => page.getByRole('combobox', { name: 'Link an issue: search by number or title', exact: true });
const linkedRows = (page: Page) => page.getByRole('list', { name: 'Linked issues', exact: true }).getByRole('listitem');

function createItem(request: Parameters<typeof api.createWorkItem>[0], user: TestUser, project: TestProject) {
  return api.createWorkItem(request, user.token, project.key, { title: 'Linker', type: 'task' });
}

const itemPicker = (page: Page) => page.getByRole('textbox', { name: "Link an item: search this project's items", exact: true });
const workItems = (page: Page) => page.getByRole('list', { name: 'Work items', exact: true }).getByRole('listitem');
const issuePage = (projectKey: string, repoId: string) => `/d/projects/${projectKey}/issues/${repoId}/1`;
const itemHref = (projectKey: string, itemNumber: number) => `/d/projects/${projectKey}/items/${itemNumber}`;

const issuesTab = (projectKey: string, itemNumber: number) => `/d/projects/${projectKey}/items/${itemNumber}?tab=issues`;

/** The API's answer to the item's linked issues, or to the project's members, which decide what the page offers. */
const answered = (page: Page, pathEnd: string) =>
  page.waitForResponse((r) => {
    const path = new URL(r.url()).pathname;
    return r.request().method() === 'GET' && path.startsWith('/api/') && path.endsWith(pathEnd);
  });

const boardPath = (projectKey: string, query = '') => `/d/projects/${projectKey}/issues?view=board${query}`;
const column = (page: Page, name: string) => page.getByRole('region', { name, exact: true });
const cards = (col: Locator) => col.getByRole('listitem');
// The count beside a column's name is the only text in a column that is a bare number.
const countOf = (col: Locator, count: number) => col.getByText(String(count), { exact: true });
const stateButtons = (page: Page) => page.getByRole('group', { name: 'State', exact: true });

/** The API's answer to one page of issues: a column's, or with `work` null the list's. `secondPage` picks the request with a cursor or without. */
const issuesAnswered = (page: Page, projectKey: string, work: string | null, secondPage = false) =>
  page.waitForResponse((r) => {
    const url = new URL(r.url());
    return (
      url.pathname.startsWith('/api/') &&
      url.pathname.endsWith(`/projects/${projectKey}/issues`) &&
      url.searchParams.get('work') === work &&
      url.searchParams.has('cursor') === secondPage
    );
  });

/** Runs `open` (a goto or a reload) and waits for every column's list. */
async function loadBoard(page: Page, projectKey: string, open: () => Promise<unknown>) {
  const answers = Promise.all(['none', 'todo', 'in_progress', 'done'].map((work) => issuesAnswered(page, projectKey, work)));
  await open();
  await answers;
  await waitForPageReady(page);
}

/**
 * Makes the second page of a column's issues (with `work` null, the list's) start with the first page's
 * first issue again, as it does when a sync updates the last loaded issue between the two requests.
 */
async function repeatFirstIssueOnSecondPage(page: Page, projectKey: string, work: string | null) {
  let first: unknown;
  await page.route(
    (url) => url.pathname.startsWith('/api/') && url.pathname.endsWith(`/projects/${projectKey}/issues`) && url.searchParams.get('work') === work,
    async (route) => {
      const response = await route.fetch();
      const body = await response.json();
      if (new URL(route.request().url()).searchParams.has('cursor')) body.data.unshift(first);
      else first = body.data[0];
      await route.fulfill({ response, json: body });
    },
  );
}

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
      await expect(searchBox(page)).toBeFocused();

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

      // The keyboard picks it too. The link is held in flight: the input stays usable, and a second pick does nothing.
      const posts: unknown[] = [];
      let release = () => {};
      const held = new Promise<void>((resolve) => { release = resolve; });
      await page.route(
        (url) => url.pathname.endsWith(`/items/${item.item_number}/issues`),
        async (route) => {
          if (route.request().method() === 'POST') {
            posts.push(route.request().postDataJSON());
            await held;
          }
          await route.continue();
        },
      );
      await searchBox(page).press('ArrowDown');
      await expect(option).toHaveAttribute('aria-selected', 'true');
      await searchBox(page).press('Enter');
      await expect.poll(() => posts.length).toBe(1);
      await expect(searchBox(page)).toBeEnabled();
      await expect(searchBox(page)).toBeFocused();

      await searchBox(page).fill('1');
      await expect(page.getByRole('option', { name: `${repo.name}#1` })).toBeVisible();
      await searchBox(page).press('ArrowDown');
      await searchBox(page).press('Enter');
      await expect(page.getByRole('option', { name: `${repo.name}#1` })).toHaveCount(0);
      release();

      await expect(linkedRows(page)).toHaveCount(1);
      expect(posts).toHaveLength(1);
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

  test('an issue page links and unlinks a work item, and the item shows the issue', async ({ page, request, testUser, testProject }) => {
    // A second project with an item of the same title: the picker searches this project alone.
    const other = await api.createProject(request, testUser.token, `${testProject.key.slice(0, 4)}X`, `Other ${testProject.key}`);
    try {
      await createItem(request, testUser, other);
      await withSyncedIssues(request, testUser.token, testProject.key, async (repo) => {
        const item = await createItem(request, testUser, testProject);
        const displayId = `${testProject.key}-${item.item_number}`;
        await page.goto(issuePage(testProject.key, repo.id));
        await waitForPageReady(page);
        await expect(page.getByRole('heading', { level: 2, name: 'Work items', exact: true })).toBeVisible();
        await expect(page.getByText('No work items are linked to this issue.')).toBeVisible();

        await itemPicker(page).fill('Linker');
        await expect(page.getByRole('option').filter({ hasText: 'Linker' })).toHaveCount(1);
        await page.getByRole('option', { name: displayId }).click();
        const rows = workItems(page);
        await expect(rows).toHaveCount(1);
        await expect(rows.getByRole('link', { name: displayId, exact: true })).toHaveAttribute('href', itemHref(testProject.key, item.item_number));
        await expect(rows.getByText('Linker', { exact: true })).toBeVisible();
        await expect(rows.getByText('Backlog', { exact: true })).toBeVisible();
        await expect(itemPicker(page)).toHaveValue('');
        await expect(itemPicker(page)).toBeFocused();

        await page.goto(issuesTab(testProject.key, item.item_number));
        await waitForPageReady(page);
        await expect(linkedRows(page)).toHaveCount(1);
        await expect(linkedRows(page)).toContainText(`${repo.name}#1`);

        await page.goto(issuePage(testProject.key, repo.id));
        await waitForPageReady(page);
        await page.getByRole('button', { name: `Unlink ${displayId}`, exact: true }).click();
        await expect(page.getByText('No work items are linked to this issue.')).toBeVisible();
        await expect(rows).toHaveCount(0);
        expect(await api.listItemIssues(request, testUser.token, testProject.key, item.item_number)).toEqual([]);
      });
    } finally {
      await api.deleteProject(request, testUser.token, other.key);
    }
  });

  test('a system admin who is no member links an item from the issue page', async ({ browser, request, testUser, testProject }) => {
    await withSyncedIssues(request, testUser.token, testProject.key, async (repo) => {
      const item = await createItem(request, testUser, testProject);
      const displayId = `${testProject.key}-${item.item_number}`;
      // Newer, and it mentions the first item's ID: the list alone would put it first.
      await api.createWorkItem(request, testUser.token, testProject.key, { title: `Follow-up to ${displayId}`, type: 'task' });
      // An admin of this test's own: the setup admin's open dock and the like stay out of it.
      const admin = await createAssistantAdmin(request, getAdminToken(), `e2e-admin-${randomUUID().slice(0, 8)}@test.local`, 'E2E Admin');
      const context = await browser.newContext({
        storageState: { cookies: [], origins: [{ origin: BASE_URL, localStorage: [{ name: 'weaver_token', value: admin.token }] }] },
      });
      try {
        const page = await context.newPage();
        await page.goto(issuePage(testProject.key, repo.id));
        await waitForPageReady(page);
        const options = page.getByRole('listbox').getByRole('option');

        await itemPicker(page).fill('Linker');
        await expect(options).toHaveCount(1);
        await expect(options).toContainText(displayId);

        await itemPicker(page).fill(displayId);
        await expect(options).toContainText(['Linker', 'Follow-up to']);
        await expect(options).toHaveCount(2);
        await options.first().click();
        await expect(workItems(page)).toHaveCount(1);
        await expect(workItems(page).getByRole('link', { name: displayId, exact: true })).toBeVisible();
        expect(await api.listItemIssues(request, testUser.token, testProject.key, item.item_number)).toHaveLength(1);
      } finally {
        await context.close();
        await api.deactivateUser(request, getAdminToken(), admin.id).catch(() => {});
      }
    });
  });

  test('the list shows linked items and filters by work', async ({ page, request, testUser, testProject }) => {
    await withSyncedIssues(request, testUser.token, testProject.key, async (repo) => {
      const a = await createItem(request, testUser, testProject);
      const b = await createItem(request, testUser, testProject);
      await api.linkItemIssue(request, testUser.token, testProject.key, a.item_number, repo.id, 1);
      await api.linkItemIssue(request, testUser.token, testProject.key, b.item_number, repo.id, 2);
      for (const status of ['in_progress', 'in_review', 'done']) {
        await api.updateWorkItem(request, testUser.token, testProject.key, b.item_number, { status });
      }
      const row = (title: string) => page.getByRole('row').filter({ hasText: title });
      const rowOne = row(TITLE);
      const rowTwo = row('Dark mode toggle');
      const itemLink = (itemNumber: number) => page.getByRole('link', { name: `${testProject.key}-${itemNumber}`, exact: true });

      await page.goto(`/d/projects/${testProject.key}/issues?state=all`);
      await waitForPageReady(page);
      await expect(rowOne.getByRole('link', { name: `${testProject.key}-${a.item_number}`, exact: true })).toHaveAttribute('href', itemHref(testProject.key, a.item_number));
      await expect(rowTwo.getByRole('link', { name: `${testProject.key}-${b.item_number}`, exact: true })).toHaveAttribute('href', itemHref(testProject.key, b.item_number));

      const work = page.getByRole('combobox', { name: 'Work', exact: true });
      const filterBy = async (value: string) => {
        const listed = page.waitForResponse((r) => {
          const url = new URL(r.url());
          return url.pathname.startsWith('/api/') && url.pathname.endsWith(`/projects/${testProject.key}/issues`) && url.searchParams.get('work') === value;
        });
        await work.selectOption({ label: { none: 'No item', todo: 'To do', done: 'Done' }[value]! });
        await listed;
        await expect(page).toHaveURL(new RegExp(`work=${value}`));
      };

      await filterBy('todo');
      await expect(rowOne).toBeVisible();
      await expect(rowTwo).toHaveCount(0);
      await filterBy('done');
      await expect(rowTwo).toBeVisible();
      await expect(rowOne).toHaveCount(0);
      await filterBy('none');
      await expect(page.getByText('No issues match these filters.')).toBeVisible();
      await expect(rowOne).toHaveCount(0);
      await expect(rowTwo).toHaveCount(0);

      await filterBy('done');
      await page.reload();
      await waitForPageReady(page);
      await expect(work).toHaveValue('done');
      await expect(rowTwo).toBeVisible();
      await expect(rowOne).toHaveCount(0);

      // A row names three items and counts the rest; a click on one opens the item, not the issue.
      for (let i = 0; i < 3; i++) {
        const more = await createItem(request, testUser, testProject);
        await api.linkItemIssue(request, testUser.token, testProject.key, more.item_number, repo.id, 1);
      }
      await page.goto(`/d/projects/${testProject.key}/issues`);
      await waitForPageReady(page);
      await expect(rowOne.getByRole('link', { name: new RegExp(`^${testProject.key}-\\d+$`) })).toHaveCount(3);
      await expect(rowOne.getByText('+1', { exact: true })).toBeVisible();
      await itemLink(a.item_number).click();
      await expect(page).toHaveURL(new RegExp(`${itemHref(testProject.key, a.item_number)}$`));
    });
  });

  test('at 1280px a linked issue shows its item and a whole title', async ({ page, request, testUser, testProject }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    await withSyncedIssues(request, testUser.token, testProject.key, async (repo) => {
      const item = await createItem(request, testUser, testProject);
      await api.linkItemIssue(request, testUser.token, testProject.key, item.item_number, repo.id, 1);
      await page.goto(`/d/projects/${testProject.key}/issues`);
      await waitForPageReady(page);
      const title = page.getByRole('link', { name: TITLE, exact: true });
      const itemLink = page.getByRole('link', { name: `${testProject.key}-${item.item_number}`, exact: true });
      const comments = page.getByRole('columnheader', { name: 'Comments', exact: true });
      // Neither is cut: each link ends inside its cell, and the title has no hidden overflow of its own.
      const whole = async () => {
        for (const link of [title, itemLink]) {
          await expect(link).toBeInViewport({ ratio: 1 });
          const l = (await link.boundingBox())!;
          const c = (await page.getByRole('cell').filter({ has: link }).boundingBox())!;
          expect(l.x + l.width).toBeLessThanOrEqual(c.x + c.width);
        }
        expect(await title.evaluate((el) => el.scrollWidth <= el.clientWidth + 1)).toBe(true);
      };
      await whole();
      // A four-digit ID stays on one line in its column, and a longer one wraps: neither is cut.
      const fitted = await itemLink.evaluate((link) => {
        const own = link.textContent;
        const fit = ['ADEVT-1808', 'WWWWW-8888'].map((id) => {
          link.textContent = id;
          const box = link.getBoundingClientRect();
          return {
            lines: Math.round(box.height / parseFloat(getComputedStyle(link).lineHeight)),
            inside: box.right <= link.closest('td')!.getBoundingClientRect().right + 0.5 && link.scrollWidth <= link.clientWidth + 1,
          };
        });
        link.textContent = own;
        return fit;
      });
      expect(fitted).toEqual([{ lines: 1, inside: true }, { lines: 2, inside: true }]);
      await expect(page.getByRole('columnheader', { name: 'Work items', exact: true })).toBeVisible();
      await expect(comments).toBeHidden();

      await page.setViewportSize({ width: 1600, height: 900 });
      await expect(comments).toBeVisible();
      await whole();
    });
  });

  test('a viewer reads the Work items section and cannot change it', async ({ browser, request, testUser, testProject }) => {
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
        await page.goto(issuePage(testProject.key, repo.id));
        await members;
        await waitForPageReady(page);

        await expect(workItems(page).getByRole('link', { name: `${testProject.key}-${item.item_number}`, exact: true })).toBeVisible();
        await expect(workItems(page)).toContainText('Linker');
        await expect(itemPicker(page)).toHaveCount(0);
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

  test('the board puts an issue in the column of its linked item, and follows the item', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(60000);
    await withSyncedIssues(request, testUser.token, testProject.key, async (repo) => {
      const item = await createItem(request, testUser, testProject);
      const displayId = `${testProject.key}-${item.item_number}`;
      await api.linkItemIssue(request, testUser.token, testProject.key, item.item_number, repo.id, 1);

      const names = ['No item', 'To do', 'In progress', 'Done'];
      const expectIn = async (name: string) => {
        for (const other of names) {
          await expect(countOf(column(page, other), other === name ? 1 : 0)).toBeVisible();
          await expect(cards(column(page, other))).toHaveCount(other === name ? 1 : 0);
        }
        await expect(cards(column(page, name))).toContainText(TITLE);
      };
      const move = async (status: string) => {
        await api.updateWorkItem(request, testUser.token, testProject.key, item.item_number, { status });
      };
      const reload = () => loadBoard(page, testProject.key, () => page.reload());

      await loadBoard(page, testProject.key, () => page.goto(boardPath(testProject.key)));
      await expectIn('To do');
      const card = cards(column(page, 'To do'));
      await expect(card).toContainText(`${repo.name}#1`);
      await expect(card.getByText('bug', { exact: true })).toBeVisible();
      await expect(card).toContainText(`→ ${displayId}`);
      await expect(card.getByRole('link', { name: displayId, exact: true })).toHaveAttribute('href', itemHref(testProject.key, item.item_number));
      // An open issue has no state badge.
      await expect(card.getByText('Open', { exact: true })).toHaveCount(0);

      await move('in_progress');
      await reload();
      await expectIn('In progress');

      await move('in_review');
      await move('done');
      await reload();
      await expectIn('Done');

      const unlinked = await request.delete(
        `${BASE_URL}/api/v1/default/projects/${testProject.key}/items/${item.item_number}/issues/${repo.id}/1`,
        { headers: { Authorization: `Bearer ${testUser.token}` } },
      );
      expect(unlinked.ok()).toBe(true);
      await reload();
      await expectIn('No item');

      // The state buttons keep the board, and the counts follow the state.
      await stateButtons(page).getByRole('button', { name: 'All', exact: true }).click();
      const none = column(page, 'No item');
      await expect(countOf(none, 2)).toBeVisible();
      await expect(cards(none).filter({ hasText: 'Dark mode toggle' }).getByText('Closed', { exact: true })).toBeVisible();
      await expect(page).toHaveURL(/view=board/);
      await expect(page).toHaveURL(/state=all/);

      await page.getByRole('link', { name: TITLE, exact: true }).click();
      await expect(page).toHaveURL(new RegExp(`${issuePage(testProject.key, repo.id)}$`));
      await page.getByRole('link', { name: 'Back to issues' }).click();
      await expect(countOf(column(page, 'No item'), 2)).toBeVisible();
      await expect(page).toHaveURL(/view=board/);
      await expect(page).toHaveURL(/state=all/);
    });
  });

  test('in Arabic the board has its next column, and the arrow that shows it, on the left', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(60000);
    await withSyncedIssues(request, testUser.token, testProject.key, async () => {
      await page.setViewportSize({ width: 800, height: 600 });
      await page.addInitScript(() => localStorage.setItem('weaver_language', 'ar'));
      await loadBoard(page, testProject.key, () => page.goto(boardPath(testProject.key)));
      await expect(page.locator('html')).toHaveAttribute('dir', 'rtl');
      await expectMirroredArrows(page);
    });
  });

  test('a long column pages on its own, and a refetch keeps its cards', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(90000);
    await page.setViewportSize({ width: 1280, height: 800 });
    await withSyncedIssues(
      request,
      testUser.token,
      testProject.key,
      async () => {
        await page.clock.install();
        await loadBoard(page, testProject.key, () => page.goto(boardPath(testProject.key)));
        const none = column(page, 'No item');
        await expect(countOf(none, 60)).toBeVisible();
        await expect(cards(none)).toHaveCount(50);
        for (const name of ['To do', 'In progress', 'Done']) {
          await expect(countOf(column(page, name), 0)).toBeVisible();
          await expect(cards(column(page, name))).toHaveCount(0);
        }

        // A failed next page shows above the loaded cards, which stay, as does the button to try again.
        const nextPage = (url: URL) => url.pathname.endsWith(`/projects/${testProject.key}/issues`) && url.searchParams.has('cursor');
        await page.route(nextPage, (route) => route.fulfill({ status: 500 }));
        const more = none.getByRole('button', { name: 'Load more', exact: true });
        await more.click();
        await expect(none.getByRole('alert')).toHaveText('Could not load the issues.');
        await expect(cards(none)).toHaveCount(50);
        await page.unroute(nextPage);
        await more.click();
        await expect(cards(none)).toHaveCount(60);
        await expect(more).toHaveCount(0);
        await expect(none.getByRole('alert')).toHaveCount(0);

        const last = cards(none).last();
        await last.scrollIntoViewIfNeeded();
        await expect(last).toBeInViewport({ ratio: 1 });
        const lastText = await last.innerText();

        // The minute's refetch reads both loaded pages again.
        const refetched = Promise.all([false, true].map((second) => issuesAnswered(page, testProject.key, 'none', second)));
        await page.clock.fastForward('01:01');
        await refetched;
        await page.waitForTimeout(500); // the render of the answer
        await expect(cards(none)).toHaveCount(60);
        await expect(last).toBeInViewport({ ratio: 1 });
        expect(await last.innerText()).toBe(lastText);
      },
      { many: true },
    );
  });

  test('one column failing leaves the others', async ({ page, request, testUser, testProject }) => {
    await withSyncedIssues(request, testUser.token, testProject.key, async () => {
      await page.route(
        (url) => url.pathname.endsWith(`/projects/${testProject.key}/issues`) && url.searchParams.get('work') === 'todo',
        (route) => route.fulfill({ status: 500 }),
      );
      await page.goto(boardPath(testProject.key));
      await waitForPageReady(page);
      const todo = column(page, 'To do');
      await expect(todo.getByRole('alert')).toHaveText('Could not load the issues.');
      await expect(cards(todo)).toHaveCount(0);
      await expect(cards(column(page, 'No item'))).toContainText(TITLE);
      await expect(page.getByRole('alert')).toHaveCount(1);
    });
  });

  test('the Work filter is not on the board, and List brings it back', async ({ page, request, testUser, testProject }) => {
    await withSyncedIssues(request, testUser.token, testProject.key, async () => {
      const work = page.getByRole('combobox', { name: 'Work', exact: true });
      const toggle = page.getByRole('group', { name: 'View', exact: true });
      const list = toggle.getByRole('button', { name: 'List', exact: true });
      const board = toggle.getByRole('button', { name: 'Board', exact: true });

      await page.goto(`/d/projects/${testProject.key}/issues?work=done`);
      await waitForPageReady(page);
      await expect(work).toHaveValue('done');
      await expect(page.getByText('No issues match these filters.')).toBeVisible();
      await expect(list).toHaveAttribute('aria-pressed', 'true');

      await loadBoard(page, testProject.key, () => board.click());
      await expect(board).toHaveAttribute('aria-pressed', 'true');
      await expect(work).toHaveCount(0);
      // The hidden filter narrows neither the columns nor the state counts.
      await expect(cards(column(page, 'No item'))).toContainText(TITLE);
      await expect(stateButtons(page).getByRole('button', { name: /^Open/ })).toContainText('1');

      // The search box writes its param beside the view.
      await page.getByRole('textbox', { name: 'Search issues' }).fill('Login');
      await expect(page).toHaveURL(/q=Login/);
      await expect(page).toHaveURL(/view=board/);
      await expect(cards(column(page, 'No item'))).toContainText(TITLE);

      await list.click();
      await expect(work).toHaveValue('done');
      await expect(page).not.toHaveURL(/view=/);

      // A repository that is not the project's is dropped from the address, and the view stays.
      await page.goto(boardPath(testProject.key, `&repository=${randomUUID()}`));
      await waitForPageReady(page);
      await expect(page).not.toHaveURL(/repository=/);
      await expect(page).toHaveURL(/view=board/);
      await expect(cards(column(page, 'No item'))).toContainText(TITLE);
    });
  });

  test('a hostile issue title is only text on a card', async ({ page, request, testUser, testProject }) => {
    await withSyncedIssues(
      request,
      testUser.token,
      testProject.key,
      async () => {
        const fired: string[] = [];
        page.on('request', (r) => {
          if (new URL(r.url()).pathname.includes('issue-title-probe')) fired.push(r.url());
        });
        page.on('dialog', (d) => {
          fired.push(`dialog: ${d.message()}`);
          void d.dismiss();
        });
        await page.goto(boardPath(testProject.key));
        await waitForPageReady(page);

        const card = cards(column(page, 'No item'));
        await expect(card.getByRole('link', { name: HOSTILE_TITLE, exact: true })).toBeVisible();
        await expect(card.getByText('<b>label</b>', { exact: true })).toBeVisible();

        await page.waitForTimeout(2000); // a stray fetch starts just after the title shows
        expect(fired).toEqual([]);
        await expect(page.locator('img[src*="issue-title-probe"]')).toHaveCount(0);
        await expect(page.locator('a[href^="javascript:"]')).toHaveCount(0);
        await expect(card.locator('b')).toHaveCount(0);
      },
      { hostile: true },
    );
  });

  test('a card the next page repeats shows once, after a refetch too', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(90000);
    await withSyncedIssues(
      request,
      testUser.token,
      testProject.key,
      async () => {
        await page.clock.install();
        await repeatFirstIssueOnSecondPage(page, testProject.key, 'none');
        await loadBoard(page, testProject.key, () => page.goto(boardPath(testProject.key)));
        const none = column(page, 'No item');
        await expect(cards(none)).toHaveCount(50);
        await none.getByRole('button', { name: 'Load more', exact: true }).click();
        await expect(cards(none)).toHaveCount(60);

        const refetched = Promise.all([false, true].map((second) => issuesAnswered(page, testProject.key, 'none', second)));
        await page.clock.fastForward('01:01');
        await refetched;
        await page.waitForTimeout(500); // the render of the answer
        await expect(cards(none)).toHaveCount(60);
        expect(new Set(await cards(none).allInnerTexts()).size).toBe(60);
      },
      { many: true },
    );
  });

  test('a row the next page repeats shows once, after a refetch too', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(90000);
    await withSyncedIssues(
      request,
      testUser.token,
      testProject.key,
      async () => {
        await repeatFirstIssueOnSecondPage(page, testProject.key, null);
        await page.goto(`/d/projects/${testProject.key}/issues`);
        await waitForPageReady(page);
        const titles = page.getByRole('link', { name: /^Bulk issue / });
        await expect(titles).toHaveCount(50);
        await page.getByRole('button', { name: 'Load more', exact: true }).click();
        await expect(titles).toHaveCount(60);

        // The list has no poll: coming back to the tab rereads both pages.
        const refetched = Promise.all([false, true].map((second) => issuesAnswered(page, testProject.key, null, second)));
        await page.evaluate(() => window.dispatchEvent(new Event('visibilitychange')));
        await refetched;
        await page.waitForTimeout(500); // the render of the answer
        await expect(titles).toHaveCount(60);
        expect(new Set(await titles.allInnerTexts()).size).toBe(60);
      },
      { many: true },
    );
  });
});
