import { randomUUID } from 'crypto';
import type { APIRequestContext, Browser, Page } from '@playwright/test';
import { test as base, expect, getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';
import { createLoggedInUser } from '../../lib/loom';

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';

// The Memories page of a repository, driven in a browser. The API's own rules are
// proven in memories.spec.ts; this spec proves the page: browsing, history and
// diffs, restore, and the edit/create/delete flows with their guards. Each test
// gets a repository that is assigned to its project but never mirrored (the
// Memories page does not read the mirror), and the fixture deletes it afterwards.
const test = base.extend<{ repo: { id: string; name: string } }>({
  repo: async ({ request, testUser, testProject }, use) => {
    const suffix = randomUUID().slice(0, 8);
    const name = `memui-${suffix}`;
    const repo = await api.createNamespaceRepository(request, getAdminToken(), 'default', {
      url: `https://git.example.test/e2e/${name}`,
      name,
    });
    try {
      await api.assignProjectRepository(request, testUser.token, testProject.key, repo.id);
      await use({ id: repo.id, name });
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  },
});

const SAVED = 'Saved. Claude reads it from the next session Loom launches.';

function auth(token: string) {
  return { Authorization: `Bearer ${token}` };
}

function fileUrl(repoId: string, path: string) {
  return `${BASE_URL}/api/v1/repositories/${repoId}/memories/file?path=${encodeURIComponent(path)}`;
}

async function putMemory(request: APIRequestContext, token: string, repoId: string, path: string, content: string) {
  const res = await request.put(fileUrl(repoId, path), { headers: auth(token), data: { content } });
  expect(res.ok(), `PUT ${path}: ${res.status()}`).toBe(true);
}

async function deleteMemory(request: APIRequestContext, token: string, repoId: string, path: string) {
  const res = await request.delete(fileUrl(repoId, path), { headers: auth(token) });
  expect(res.status()).toBe(204);
}

async function getMemory(request: APIRequestContext, token: string, repoId: string, path: string) {
  const res = await request.get(fileUrl(repoId, path), { headers: auth(token) });
  return { status: res.status(), content: res.ok() ? (await res.json()).data.content : null };
}

function memoriesUrl(projectKey: string, repoId: string, path = '', query = '') {
  return `/d/projects/${projectKey}/repositories/${repoId}/memories${path ? `/${path}` : ''}${query}`;
}

/** A page in a second browser context logged in as `token`. */
async function pageFor(browser: Browser, token: string): Promise<Page> {
  const context = await browser.newContext({
    storageState: { cookies: [], origins: [{ origin: BASE_URL, localStorage: [{ name: 'weaver_token', value: token }] }] },
  });
  return context.newPage();
}

/** A user added to the project with `role`, with their own token. */
async function addProjectUser(request: APIRequestContext, owner: string, projectKey: string, role: string) {
  const user = await createLoggedInUser(request, getAdminToken(), `e2e-mem-${randomUUID().slice(0, 8)}@test.local`, 'Memory Reader');
  await api.addMember(request, owner, projectKey, user.id, role);
  return user;
}

function sidebar(page: Page) {
  return page.getByRole('navigation', { name: 'Memory files' });
}

function versionRows(page: Page) {
  return page.getByRole('list', { name: 'File versions' }).getByRole('listitem');
}

function versionRow(page: Page, version: number) {
  return page.getByRole('list', { name: 'File versions' }).getByRole('link', { name: new RegExp(`^v${version}\\b`) });
}

function selectedVersion(page: Page, version: number) {
  return page.getByRole('region', { name: `Selected version v${version}` });
}

function textbox(page: Page) {
  return page.getByLabel('File content', { exact: true });
}

test.describe('Repository memories page', () => {
  test('browses files and the generated index on an unsynced repository', async ({ page, request, testUser, testProject, repo }) => {
    await putMemory(request, testUser.token, repo.id, 'user.md', '---\nname: User role\ndescription: Who the user is\n---\nA data scientist.\n');
    await putMemory(request, testUser.token, repo.id, 'feedback/tests.md', 'Run the tests first.\n');

    await page.goto(`/d/projects/${testProject.key}/repositories`);
    await page.getByRole('link', { name: 'Memories', exact: true }).click();

    await expect(page).toHaveURL(/\/memories$/);
    await expect(page.locator('pre')).toContainText('- [User role](user.md) — Who the user is');
    await expect(sidebar(page).getByText('feedback', { exact: true })).toBeVisible();
    await expect(sidebar(page).getByRole('link', { name: 'tests.md' })).toBeVisible();

    await sidebar(page).getByRole('link', { name: /^user\.md/ }).click();
    await expect(page).toHaveURL(/\/memories\/user\.md$/);
    await expect(page.locator('dt', { hasText: 'name' })).toBeVisible();
    await expect(page.locator('dd', { hasText: 'User role' })).toBeVisible();
    await expect(page.getByText('A data scientist.')).toBeVisible();

    await page.getByRole('button', { name: 'Raw', exact: true }).click();
    await expect(page.locator('pre')).toContainText('---\nname: User role');
  });

  test('shows an empty state for a repository with no memories', async ({ page, testProject, repo }) => {
    await page.goto(memoriesUrl(testProject.key, repo.id));

    await expect(page.getByText("Claude hasn't written any memories for this repository yet.")).toBeVisible();
    await expect(page.getByText('Loom saves them here as Claude works.')).toBeVisible();
    await expect(page.getByText('The index is empty.')).toBeVisible();
  });

  test('editing saves a new human version that history attributes and diffs', async ({ page, request, testUser, testProject, repo }) => {
    await putMemory(request, testUser.token, repo.id, 'a.md', 'first line\nline two\nlast line\n');

    await page.goto(memoriesUrl(testProject.key, repo.id, 'a.md'));
    await page.getByRole('button', { name: 'Edit', exact: true }).click();
    await expect(textbox(page)).toHaveValue('first line\nline two\nlast line\n');
    await textbox(page).fill('first line\nline TWO\nlast line\n');
    await page.getByRole('button', { name: 'Save', exact: true }).click();

    await expect(page.getByText(SAVED)).toBeVisible();
    await expect(page.getByText('v2', { exact: true })).toBeVisible();
    await expect(page.getByText('line TWO')).toBeVisible();

    await page.getByRole('link', { name: 'History', exact: true }).click();
    await expect(versionRows(page)).toHaveCount(2);
    const top = versionRows(page).first();
    await expect(top).toContainText('v2');
    await expect(top).toContainText('Person');
    await expect(top).toContainText(testUser.displayName);

    await top.getByRole('link').click();
    const detail = selectedVersion(page, 2);
    await detail.getByRole('link', { name: 'Changes vs previous', exact: true }).click();
    await expect(detail.getByText('+1', { exact: true })).toBeVisible();
    await expect(detail.getByText('−1', { exact: true })).toBeVisible();
    await expect(detail.getByText('line two', { exact: true })).toBeVisible();
    await expect(detail.getByText('line TWO', { exact: true })).toBeVisible();
  });

  test('restoring an older version writes it back as a new version', async ({ page, request, testUser, testProject, repo }) => {
    await putMemory(request, testUser.token, repo.id, 'a.md', 'one');
    await putMemory(request, testUser.token, repo.id, 'a.md', 'two');

    await page.goto(memoriesUrl(testProject.key, repo.id, 'a.md', '?tab=history'));
    await versionRow(page, 1).click();
    await expect(selectedVersion(page, 1)).toBeVisible();
    await selectedVersion(page, 1).getByRole('button', { name: 'Restore', exact: true }).click();

    const dialog = page.getByRole('dialog');
    await expect(dialog.getByRole('heading', { name: 'Restore v1?', exact: true })).toBeVisible();
    await dialog.getByRole('button', { name: 'Restore', exact: true }).click();

    await expect(versionRows(page)).toHaveCount(3);
    await expect(versionRows(page).first()).toContainText('v3');
    await expect(selectedVersion(page, 3)).toBeVisible();
    await expect(selectedVersion(page, 3).getByText('one', { exact: true })).toBeVisible();

    // v1's content is now current: restoring it again makes no version.
    await versionRow(page, 1).click();
    await selectedVersion(page, 1).getByRole('button', { name: 'Restore', exact: true }).click();
    await page.getByRole('dialog').getByRole('button', { name: 'Restore', exact: true }).click();
    await expect(page.getByText("This version's content is already current; no new version was made.")).toBeVisible();
    await expect(versionRows(page)).toHaveCount(3);
    await expect(versionRows(page).first()).toContainText('v3');
  });

  test('creates and deletes files, and deleted files keep their history', async ({ page, testUser, testProject, repo }) => {
    await page.goto(memoriesUrl(testProject.key, repo.id));
    await page.getByRole('link', { name: 'New file', exact: true }).first().click();
    await expect(page.getByRole('heading', { name: 'New memory file', exact: true })).toBeVisible();

    const path = page.getByLabel('Path', { exact: true });
    await path.fill('MEMORY.md');
    await expect(page.getByText('MEMORY.md is generated by Weaver and cannot be stored')).toBeVisible();
    await expect(page.getByRole('button', { name: 'Create', exact: true })).toBeDisabled();

    await path.fill('notes/new.md');
    await textbox(page).fill('hello notes\n');
    await page.getByRole('button', { name: 'Create', exact: true }).click();

    await expect(page).toHaveURL(/\/memories\/notes\/new\.md$/);
    await expect(page.getByText(SAVED)).toBeVisible();
    await expect(sidebar(page).getByRole('link', { name: 'new.md' })).toBeVisible();
    await expect(page.getByText('hello notes')).toBeVisible();

    await page.getByRole('button', { name: 'Delete', exact: true }).click();
    const dialog = page.getByRole('dialog');
    await expect(dialog.getByRole('heading', { name: 'Delete notes/new.md?', exact: true })).toBeVisible();
    await dialog.getByRole('button', { name: 'Delete file', exact: true }).click();

    await expect(page).toHaveURL(/\/memories$/);
    await expect(sidebar(page).getByRole('link', { name: 'new.md' })).toHaveCount(0);

    // A controlled checkbox that follows the address: click it and wait, rather than check() (which
    // reads the state back at once).
    await page.getByLabel('Show deleted', { exact: true }).click();
    await expect(page.getByLabel('Show deleted', { exact: true })).toBeChecked();
    await expect(page).toHaveURL(/deleted=1/);
    const deletedRow = sidebar(page).getByRole('link', { name: /new\.md/ });
    await expect(deletedRow).toBeVisible();
    await expect(deletedRow.getByText('new.md', { exact: true })).toHaveClass(/line-through/);
    await deletedRow.click();

    await expect(page.getByText(`Deleted by ${testUser.displayName}`)).toBeVisible();
    await expect(page.getByText('hello notes')).toBeVisible();

    await page.getByRole('link', { name: 'History', exact: true }).click();
    await expect(versionRows(page)).toHaveCount(2);
    await expect(versionRows(page).nth(0)).toContainText('Deleted');
    await expect(versionRows(page).nth(1)).toContainText('v1');

    await page.getByRole('link', { name: 'Content', exact: true }).click();
    await page.getByRole('button', { name: 'Restore this file', exact: true }).click();
    await expect(page.getByRole('button', { name: 'Edit', exact: true })).toBeVisible();
    await expect(page.getByText(/^Deleted by /)).toHaveCount(0);
    await expect(page.getByText('hello notes')).toBeVisible();
  });

  test('a path that only has a deleted file can be created again, above its Deleted row', async ({ page, request, testUser, testProject, repo }) => {
    await putMemory(request, testUser.token, repo.id, 'x.md', 'first life\n');
    await deleteMemory(request, testUser.token, repo.id, 'x.md');

    await page.goto(memoriesUrl(testProject.key, repo.id));
    await page.getByRole('link', { name: 'New file', exact: true }).first().click();
    await page.getByLabel('Path', { exact: true }).fill('x.md');
    await textbox(page).fill('second life\n');

    await expect(page.getByText(/already exists/)).toHaveCount(0);
    await expect(page.getByRole('button', { name: 'Create', exact: true })).toBeEnabled();
    await page.getByRole('button', { name: 'Create', exact: true }).click();

    await expect(page).toHaveURL(/\/memories\/x\.md$/);
    await expect(page.getByText(SAVED)).toBeVisible();
    await expect(page.getByText('second life')).toBeVisible();

    await page.getByRole('link', { name: 'History', exact: true }).click();
    await expect(versionRows(page)).toHaveCount(3);
    await expect(versionRows(page).nth(0)).toContainText('v3');
    await expect(versionRows(page).nth(1)).toContainText('Deleted');
    await expect(versionRows(page).nth(2)).toContainText('v1');
  });

  test('asks before a sidebar link discards an unsaved edit', async ({ page, request, testUser, testProject, repo }) => {
    await putMemory(request, testUser.token, repo.id, 'a.md', 'one');
    await putMemory(request, testUser.token, repo.id, 'b.md', 'other file');

    await page.goto(memoriesUrl(testProject.key, repo.id, 'a.md'));
    await page.getByRole('button', { name: 'Edit', exact: true }).click();
    await textbox(page).fill('my draft');
    const editUrl = page.url();
    expect(editUrl).toMatch(/\/memories\/a\.md\?edit=1$/);

    await sidebar(page).getByRole('link', { name: /^b\.md/ }).click();
    const dialog = page.getByRole('dialog');
    await expect(dialog.getByRole('heading', { name: 'Discard unsaved changes?', exact: true })).toBeVisible();
    await dialog.getByRole('button', { name: 'Keep editing', exact: true }).click();

    await expect(dialog).toHaveCount(0);
    await expect(textbox(page)).toHaveValue('my draft');
    expect(page.url()).toBe(editUrl);

    await sidebar(page).getByRole('link', { name: /^b\.md/ }).click();
    await expect(page.getByRole('dialog').getByRole('heading', { name: 'Discard unsaved changes?', exact: true })).toBeVisible();
    await page.getByRole('dialog').getByRole('button', { name: 'Discard changes', exact: true }).click();

    await expect(page).toHaveURL(/\/memories\/b\.md$/);
    await expect(page.getByText('other file')).toBeVisible();
    expect((await getMemory(request, testUser.token, repo.id, 'a.md')).content).toBe('one');
  });

  test('warns before overwriting a change made while editing', async ({ page, request, testUser, testProject, repo }) => {
    await putMemory(request, testUser.token, repo.id, 'a.md', 'one');

    await page.goto(memoriesUrl(testProject.key, repo.id, 'a.md'));
    await page.getByRole('button', { name: 'Edit', exact: true }).click();
    await textbox(page).fill('my draft');
    await putMemory(request, testUser.token, repo.id, 'a.md', 'theirs');

    await page.getByRole('button', { name: 'Save', exact: true }).click();
    const dialog = page.getByRole('dialog');
    await expect(dialog.getByRole('heading', { name: 'This file changed in the meantime', exact: true })).toBeVisible();
    await dialog.getByRole('button', { name: 'Overwrite', exact: true }).click();

    await expect(page.getByText(SAVED)).toBeVisible();
    await expect(page.getByText('my draft')).toBeVisible();
    await page.getByRole('link', { name: 'History', exact: true }).click();
    await expect(versionRows(page)).toHaveCount(3);
    expect((await getMemory(request, testUser.token, repo.id, 'a.md')).content).toBe('my draft');
  });

  test('keeps the draft when the file is deleted while editing', async ({ page, request, testUser, testProject, repo }) => {
    await putMemory(request, testUser.token, repo.id, 'a.md', 'one');

    await page.goto(memoriesUrl(testProject.key, repo.id, 'a.md'));
    await page.getByRole('button', { name: 'Edit', exact: true }).click();
    await textbox(page).fill('my draft');

    await deleteMemory(request, testUser.token, repo.id, 'a.md');
    // React Query refetches on window focus and on the page becoming visible.
    await page.evaluate(() => {
      window.dispatchEvent(new Event('visibilitychange'));
      window.dispatchEvent(new Event('focus'));
    });

    await expect(page.getByText('This file was deleted while you were editing. Saving creates it again.')).toBeVisible();
    await expect(textbox(page)).toHaveValue('my draft');

    await page.getByRole('button', { name: 'Save', exact: true }).click();
    const dialog = page.getByRole('dialog');
    await expect(dialog.getByRole('heading', { name: 'This file changed in the meantime', exact: true })).toBeVisible();
    await dialog.getByRole('button', { name: 'Save anyway (re-creates the file)', exact: true }).click();

    await expect(page.getByText(SAVED)).toBeVisible();
    await expect(page.getByRole('button', { name: 'Edit', exact: true })).toBeVisible();
    await expect(page.getByText('my draft')).toBeVisible();
    expect((await getMemory(request, testUser.token, repo.id, 'a.md')).content).toBe('my draft');
  });

  test('shows the permission error and keeps the draft when write access is lost', async ({ browser, request, testUser, testProject, repo }) => {
    await putMemory(request, testUser.token, repo.id, 'a.md', 'one');
    const member = await addProjectUser(request, testUser.token, testProject.key, 'member');
    const page = await pageFor(browser, member.token);
    try {
      await page.goto(memoriesUrl(testProject.key, repo.id, 'a.md'));
      await page.getByRole('button', { name: 'Edit', exact: true }).click();
      await textbox(page).fill('my draft');

      await api.updateMemberRole(request, testUser.token, testProject.key, member.id, 'viewer');

      await page.getByRole('button', { name: 'Save', exact: true }).click();
      await expect(page.getByRole('alert').filter({ hasText: 'Project viewers cannot change repository memories' })).toBeVisible();
      await expect(textbox(page)).toHaveValue('my draft');
      await expect(page.getByRole('button', { name: 'Save', exact: true })).toBeDisabled();
      expect((await getMemory(request, testUser.token, repo.id, 'a.md')).content).toBe('one');
    } finally {
      await page.context().close();
    }
  });

  test('a project viewer reads but cannot change memories, and an outsider gets not found', async ({ browser, request, testUser, testProject, repo }) => {
    await putMemory(request, testUser.token, repo.id, 'user.md', '---\nname: User role\ndescription: Who the user is\n---\nA data scientist.\n');
    await putMemory(request, testUser.token, repo.id, 'a.md', 'one');
    await putMemory(request, testUser.token, repo.id, 'a.md', 'two');

    const viewer = await addProjectUser(request, testUser.token, testProject.key, 'viewer');
    const viewerPage = await pageFor(browser, viewer.token);
    try {
      await viewerPage.goto(memoriesUrl(testProject.key, repo.id));
      await expect(viewerPage.locator('pre')).toContainText('- [User role](user.md) — Who the user is');
      await expect(viewerPage.getByRole('link', { name: 'New file', exact: true })).toHaveCount(0);

      await sidebar(viewerPage).getByRole('link', { name: 'a.md', exact: true }).click();
      await expect(viewerPage.getByText('two', { exact: true })).toBeVisible();
      await expect(viewerPage.getByText('Read only: you can view memories but not change them')).toBeVisible();
      await expect(viewerPage.getByRole('button', { name: 'Edit', exact: true })).toHaveCount(0);
      await expect(viewerPage.getByRole('button', { name: 'Delete', exact: true })).toHaveCount(0);

      await viewerPage.getByRole('link', { name: 'History', exact: true }).click();
      await expect(versionRows(viewerPage)).toHaveCount(2);
      await versionRow(viewerPage, 1).click();
      await expect(selectedVersion(viewerPage, 1)).toBeVisible();
      await expect(selectedVersion(viewerPage, 1).getByText('one', { exact: true })).toBeVisible();
      await expect(viewerPage.getByRole('button', { name: 'Restore', exact: true })).toHaveCount(0);
    } finally {
      await viewerPage.context().close();
    }

    // A deleted file stays readable for a viewer, with its history, but cannot be brought back.
    await putMemory(request, testUser.token, repo.id, 'gone.md', 'was here\n');
    await deleteMemory(request, testUser.token, repo.id, 'gone.md');
    const viewerDeletedPage = await pageFor(browser, viewer.token);
    try {
      await viewerDeletedPage.goto(memoriesUrl(testProject.key, repo.id, 'gone.md', '?deleted=1'));
      await expect(viewerDeletedPage.getByText(`Deleted by ${testUser.displayName}`)).toBeVisible();
      await expect(viewerDeletedPage.getByRole('button', { name: 'Restore this file', exact: true })).toHaveCount(0);

      await viewerDeletedPage.getByRole('link', { name: 'History', exact: true }).click();
      await expect(versionRows(viewerDeletedPage)).toHaveCount(2);
      await expect(versionRows(viewerDeletedPage).nth(0)).toContainText('Deleted');
      await expect(viewerDeletedPage.getByRole('button', { name: 'Restore', exact: true })).toHaveCount(0);
    } finally {
      await viewerDeletedPage.context().close();
    }

    // Someone with no access to the project learns nothing about its memories: the project's own
    // layout answers "not found" before the page mounts.
    const outsider = await createLoggedInUser(request, getAdminToken(), `e2e-out-${randomUUID().slice(0, 8)}@test.local`, 'Outsider');
    const outsiderPage = await pageFor(browser, outsider.token);
    try {
      await outsiderPage.goto(memoriesUrl(testProject.key, repo.id, 'user.md'));
      await expect(outsiderPage.getByText('Project not found.')).toBeVisible();
      await expect(outsiderPage.getByText('user.md')).toHaveCount(0);
      await expect(outsiderPage.getByText('A data scientist.')).toHaveCount(0);
      await expect(outsiderPage.getByText('Who the user is')).toHaveCount(0);
    } finally {
      await outsiderPage.context().close();
    }
  });
});
