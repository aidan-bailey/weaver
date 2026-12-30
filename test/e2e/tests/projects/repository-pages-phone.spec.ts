import { randomUUID } from 'crypto';
import type { Locator, Page } from '@playwright/test';
import { test as base, expect, getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';

// The repository, memory and CI pages on a phone and a tablet: pages that slid sideways behind tooltips nobody saw,
// columns with no width left, and an open tab that was off the screen (ADEVT-1808).

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';

const box = async (target: Locator) => (await target.boundingBox())!;

/** How far the window can pan sideways. */
const sidewaysRange = (page: Page) =>
  page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);

/** Whether an element that cuts its text with an ellipsis shows all of it. */
const showsWhole = (target: Locator) => target.evaluate((el) => el.scrollWidth <= el.clientWidth + 1);

// Each test gets a repository assigned to its project and mirrored from the GitHub stub's git fixture (README.md,
// src/hello.go, docs/guide.md), with one memory file. It is deleted afterwards.
const test = base.extend<{ repo: { id: string; name: string } }>({
  repo: async ({ request, testUser, testProject }, use) => {
    const name = `phone-repo-${randomUUID().slice(0, 8)}`;
    const repo = await api.createNamespaceRepository(request, getAdminToken(), 'default', { url: `weaver-e2e/${name}`, name });
    try {
      await api.assignProjectRepository(request, testUser.token, testProject.key, repo.id);
      await expect.poll(() => api.mirrorStatus(request, getAdminToken(), repo.id), { timeout: 30_000 }).toBe('ok');
      const memory = await request.put(`${BASE_URL}/api/v1/repositories/${repo.id}/memories/file?path=notes.md`, {
        headers: { Authorization: `Bearer ${testUser.token}` },
        data: { content: '---\nname: Notes\ndescription: What to remember\n---\nRun the tests first.\n' },
      });
      expect(memory.ok(), `PUT notes.md: ${memory.status()}`).toBe(true);
      await use({ id: repo.id, name });
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  },
});

// The wait for the mirror, or for the CI copy, comes out of the test's own time.
test.describe.configure({ timeout: 90_000 });

test.describe('On a phone', () => {
  // hasTouch gives headless Chromium a phone's media features: no hover, a coarse pointer.
  test.use({ viewport: { width: 390, height: 844 }, hasTouch: true });

  test('no repository page slides sideways', async ({ page, testProject, repo }) => {
    const root = `/d/projects/${testProject.key}/repositories/${repo.id}`;
    const pages: [string, Locator][] = [
      [root, page.getByRole('heading', { name: repo.name, exact: true })],
      [`${root}/pull-requests`, page.getByRole('button', { name: 'Merged', exact: true })],
      [`${root}/memories`, page.getByRole('button', { name: 'Show files', exact: true })],
      [`${root}/memories/notes.md`, page.getByText('Run the tests first.')],
      [`${root}/memories/notes.md?tab=history`, page.getByRole('list', { name: 'File versions' })],
    ];
    for (const [path, landmark] of pages) {
      await page.goto(path);
      await expect(landmark, path).toBeVisible({ timeout: 15000 });
      expect(await sidewaysRange(page), `${path} pans sideways`).toBeLessThanOrEqual(0);
    }

    // The fixture has no code graph, so the page gets its answers here: a group with a long name and a long path,
    // drawn, with one of its functions selected.
    const long = 'AssistantConversationTranscriptRepository.CreateTemporaryConversationWithScreens()';
    const file = `web/src/components/${'deeply-nested-directory/'.repeat(5)}AssistantConversationTranscriptRepository.ts`;
    const group = { id: 'long', name: long, place: file, size: 2 };
    const node = { id: 'long', name: long, path: file, line: 1234, kind: 'function', links: 1 };
    const other = { ...node, id: 'other', name: `${long.replace('Create', 'Delete')}` };
    const sha = 'a'.repeat(40);
    const meta = { commit: sha, built_at: '2026-12-30T10:12:00Z', head_commit: sha, behind: false, files: 1, files_read: 1, last_error: null };
    const answers: Record<string, object> = {
      '': { ...meta, counts: { files: 0, functions: 2, definitions: 0, links: 1, guesses: 1, groups: 1, relations: [] }, groups: [{ ...group, top: [] }], group_links: [], most_linked: [], truncated: false },
      '/group': { ...meta, group, nodes: [node, other], links: [{ from: 0, to: 1, relation: 'dispatches_to', guess: true }], linked_groups: [], truncated: false },
      '/node': { ...meta, node: { ...node, comment: `Reads ${file}.`, group }, links: [{ node: { ...other, group }, relation: 'dispatches_to', guess: true, out: true }], total: 1 },
    };
    for (const [route, body] of Object.entries(answers)) {
      await page.route((url) => url.pathname === `/api/v1/repositories/${repo.id}/graph${route}`, (r) => r.fulfill({ json: { data: body } }));
    }
    await page.goto(`${root}/graph?group=long&node=long&draw=1`);
    const details = page.getByRole('complementary', { name: 'Details', exact: true });
    await expect(details.getByRole('link', { name: `${file}:1234`, exact: true })).toBeVisible({ timeout: 15000 });
    await expect(details.getByText('guess', { exact: true })).toBeVisible();
    const canvas = page.getByRole('img', { name: `Graph of ${long}`, exact: true });
    await expect(canvas).toBeVisible();
    expect(await sidewaysRange(page), 'the code graph page pans sideways').toBeLessThanOrEqual(0);
    // The panel stands under the drawing, as wide as it.
    expect((await box(details)).y).toBeGreaterThanOrEqual((await box(canvas)).y + (await box(canvas)).height);
    expect(Math.abs((await box(details)).width - (await box(canvas)).width)).toBeLessThanOrEqual(2);
    // On a tablet the app's sidebar stands beside the page, which has no room for a panel beside the drawing either.
    await page.setViewportSize({ width: 768, height: 1024 });
    await expect.poll(async () => (await box(canvas)).width, 'the drawing on a tablet').toBeGreaterThan(400);
    expect(await sidewaysRange(page), 'the code graph page pans sideways on a tablet').toBeLessThanOrEqual(0);
  });

  test('a repository row shows its whole name and most of its clone address, and settings show the open tab', async ({ page, testProject, repo }) => {
    for (const path of ['repositories', 'settings?tab=repositories']) {
      await page.goto(`/d/projects/${testProject.key}/${path}`);
      const row = page.getByRole('listitem').filter({ hasText: repo.name });
      const field = row.getByLabel('Clone URL', { exact: true });
      await expect(field).toBeVisible({ timeout: 15000 });
      expect(await showsWhole(row.getByRole('link', { name: repo.name, exact: true })), `the name is cut on ${path}`).toBe(true);
      expect((await box(field)).width, `the clone field on ${path}`).toBeGreaterThan(0.6 * (await box(row)).width);
    }
    const tab = page.getByRole('button', { name: 'Repositories', exact: true });
    await expect(tab).toHaveAttribute('aria-current', 'page');
    // Not 1: the strip trims a pixel off the tab's underline.
    await expect(tab).toBeInViewport({ ratio: 0.95 });
  });
});

test('between a phone and a desktop, the file and the memory editor keep the page to themselves', async ({ page, testProject, repo }) => {
  const root = `/d/projects/${testProject.key}/repositories/${repo.id}`;
  // The app's own sidebar shows from 640 up, so at 768 a list of files beside the file left it a strip.
  await page.setViewportSize({ width: 768, height: 1024 });
  await page.goto(`${root}/blob/docs/guide.md`);
  const heading = page.getByRole('heading', { level: 1, name: 'Guide' });
  await expect(heading).toBeVisible({ timeout: 15000 });
  const tree = page.getByRole('navigation', { name: 'Files' });
  await expect(tree).not.toBeVisible();
  await page.getByRole('button', { name: 'Show files', exact: true }).click();
  await expect(tree).toBeVisible();
  // Opened, the list sits above the file, not beside it.
  expect((await box(tree)).y + (await box(tree)).height).toBeLessThanOrEqual((await box(heading)).y);

  // 1024 shows the list of memory files beside the editor; the file's facts go below it.
  for (const width of [768, 1024]) {
    await page.setViewportSize({ width, height: 1024 });
    await page.goto(`${root}/memories/notes.md?edit=1`);
    const editor = page.getByLabel('File content', { exact: true });
    await expect(editor).toBeVisible({ timeout: 15000 });
    expect((await box(editor)).width, `the editor at ${width}`).toBeGreaterThan(300);
  }

  await page.setViewportSize({ width: 1024, height: 1024 });
  await page.goto(`${root}/blob/docs/guide.md`);
  await expect(heading).toBeVisible({ timeout: 15000 });
  await expect(tree).toBeVisible();
});

test('a CI run says which repository and branch it is for at every width', async ({ page, request, testUser, testProject }) => {
  await api.withSyncedCI(request, getAdminToken(), testUser.token, testProject.key, async (repo) => {
    const row = page.getByRole('row').filter({ has: page.getByRole('link', { name: 'CI #813', exact: true }) });
    for (const width of [390, 768, 1280]) {
      await page.setViewportSize({ width, height: 844 });
      await page.goto(`/d/projects/${testProject.key}/ci`);
      await expect(row.getByRole('link', { name: 'CI #813', exact: true }), `no run at ${width}`).toBeVisible({ timeout: 15000 });
      // One copy shows: in the run's own cell below 1280, in columns from there up.
      await expect(row.getByText(repo.name, { exact: true }).filter({ visible: true }), `the repository at ${width}`).toHaveCount(1);
      await expect(row.getByText('feature/x', { exact: true }).filter({ visible: true }), `the branch at ${width}`).toHaveCount(1);
      expect((await box(row.getByRole('cell').nth(1))).width, `the run's cell at ${width}`).toBeGreaterThan(150);
    }
    // A branch name is typed as it is, not capitalised by the phone.
    await expect(page.getByRole('textbox', { name: 'Branch', exact: true })).toHaveAttribute('autocapitalize', 'none');
  });
});

test("a memory file's history gives the version room for its Content and Changes switch", async ({ page, testProject, repo }) => {
  for (const width of [1024, 1280]) {
    await page.setViewportSize({ width, height: 900 });
    await page.goto(`/d/projects/${testProject.key}/repositories/${repo.id}/memories/notes.md?tab=history`);
    const versions = page.getByRole('list', { name: 'File versions' });
    await versions.getByRole('link').first().click();
    const last = page.getByText('Changes vs current', { exact: true });
    await expect(last).toBeVisible({ timeout: 15000 });
    await expect(last, `the switch at ${width}`).toBeInViewport({ ratio: 0.95 });
    expect(await sidewaysRange(page), `the page pans at ${width}`).toBeLessThanOrEqual(0);
  }
});

test('the default branches show their runs beside the sidebar on a tablet', async ({ page, request, testUser, testProject }) => {
  await api.withSyncedCI(request, getAdminToken(), testUser.token, testProject.key, async (repo) => {
    const strip = page.getByRole('region', { name: 'Default branches', exact: true });
    for (const width of [640, 768]) {
      await page.setViewportSize({ width, height: 900 });
      await page.goto(`/d/projects/${testProject.key}/ci`);
      await expect(strip.getByText(repo.name, { exact: true })).toBeVisible({ timeout: 15000 });
      // A run's link holds its workflow's name and its age. Squeezed, it was as wide as its mark.
      const run = strip.getByRole('link').first();
      expect((await box(run)).width, `a run at ${width}`).toBeGreaterThan(60);
      expect(await sidewaysRange(page), `the page pans at ${width}`).toBeLessThanOrEqual(0);
    }
  });
});

test.describe('In German, with entries months old', () => {
  // "vor 11 Monaten" is the longest age a list shows. Nothing made in a test is that old, so the row is put in the answer.
  const old = new Date(Date.now() - 340 * 24 * 60 * 60 * 1000).toISOString();
  const age = /^vor \d+ Monaten$/;

  async function answerWith(page: Page, list: RegExp, row: object) {
    await page.route(list, async (route) => {
      const answer = await route.fetch();
      await route.fulfill({ response: answer, json: { ...(await answer.json()), data: [row] } });
    });
  }

  /** Whether all of an element's text is inside its table cell, which cuts what is wider than it. */
  const insideCell = (target: Locator) =>
    target.evaluate((el) => {
      const text = document.createRange();
      text.selectNodeContents(el);
      const cell = el.closest('td')!.getBoundingClientRect();
      const { left, right } = text.getBoundingClientRect();
      return left >= cell.left - 1 && right <= cell.right + 1;
    });

  test("an issue's age is whole in its column, and a pull request's age and comments on a phone", async ({ page, testUser, testProject, repo }) => {
    await page.addInitScript(() => localStorage.setItem('weaver_language', 'de'));
    const author = { id: testUser.id, display_name: 'Aleksandra Konstantinopoulou-Weber', avatar_url: null };
    const repository = { id: repo.id, name: repo.name, full_name: `weaver-e2e/${repo.name}` };

    await answerWith(page, /\/api\/v1\/[^/]+\/projects\/[^/]+\/issues(\?|$)/, {
      id: randomUUID(), repository, number: 1, title: 'Login returns 500 on expired token', state: 'open', state_reason: null,
      author: { login: 'octo', avatar_url: null }, labels: [], assignees: [], milestone: null, comment_count: 2,
      html_url: 'https://github.com/', created_at: old, updated_at: old, closed_at: null, work: 'none', items: [],
    });
    await page.setViewportSize({ width: 1280, height: 900 });
    await page.goto(`/d/projects/${testProject.key}/issues`);
    const updated = page.getByRole('row').getByText(age);
    await expect(updated).toBeVisible({ timeout: 15000 });
    expect(await insideCell(updated), "the issue's age is cut").toBe(true);

    await answerWith(page, /\/api\/v1\/[^/]+\/projects\/[^/]+\/pull-requests(\?|$)/, {
      id: randomUUID(), repository, number: 1, state: 'open', title: 'Keep the query string when the session expires', author,
      head_branch: 'feature/x', base_branch: 'main', opened_commit: null, head_commit: null, merge_base: null, landed_commit: null,
      branch_deleted_at: null, closed_at: null, closed_by: null, merged_at: null, created_at: old, updated_at: old, comment_count: 12,
      github: { number: 218, url: null, head: null, mergeable: null, mergeable_state: null, error: null, detail: null, synced_at: null },
    });
    await page.setViewportSize({ width: 320, height: 740 });
    await page.goto(`/d/projects/${testProject.key}/pull-requests`);
    const row = page.getByRole('row').filter({ hasText: 'Keep the query string' });
    const opened = row.getByText(age).filter({ visible: true });
    await expect(opened).toBeVisible({ timeout: 15000 });
    expect(await insideCell(opened), "the pull request's age is cut").toBe(true);
    const comments = row.getByText(/^Kommentare\s*12$/).filter({ visible: true });
    expect(await insideCell(comments), 'the number of comments is cut').toBe(true);
  });
});
