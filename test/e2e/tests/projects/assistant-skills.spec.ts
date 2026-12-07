import { randomUUID } from 'crypto';
import { test, expect } from '../../lib/fixtures';
import * as api from '../../lib/api';

// The skills manager in project settings. A project owner manages the
// project's assistant skills; the assistant itself is admin-only, so nothing
// here needs an admin.

function skillsPath(projectKey: string) {
  return `/default/projects/${projectKey}/assistant-skills`;
}

function settingsUrl(projectKey: string) {
  return `/d/projects/${projectKey}/settings?tab=assistantSkills`;
}

test.describe('Project assistant skills', () => {
  test('a project owner creates, edits and restores a skill', async ({ page, testUser, testProject }) => {
    const name = `e2e-sk-${randomUUID().slice(0, 8)}`;
    await page.goto(settingsUrl(testProject.key));

    // Create
    await page.getByRole('button', { name: 'New skill', exact: true }).click();
    const dialog = page.getByRole('dialog');
    await expect(dialog.getByRole('heading', { name: 'New skill', exact: true })).toBeVisible();
    await dialog.getByRole('textbox', { name: 'Name', exact: true }).fill(name);
    await dialog.getByRole('textbox', { name: 'Description', exact: true }).fill('First');
    await dialog.getByRole('textbox', { name: 'Instructions', exact: true }).fill('Line one');
    await dialog.getByRole('button', { name: 'Create', exact: true }).click();
    await expect(dialog).toBeHidden();

    const row = page.getByRole('listitem').filter({ hasText: name });
    await expect(row).toContainText('v1');

    // Edit the body
    await row.getByRole('button', { name: 'Edit', exact: true }).click();
    await expect(dialog.getByRole('heading', { name: 'Edit skill', exact: true })).toBeVisible();
    await dialog.getByRole('textbox', { name: 'Instructions', exact: true }).fill('Line two');
    await dialog.getByRole('button', { name: 'Save', exact: true }).click();
    await expect(dialog).toBeHidden();
    await expect(row).toContainText('v2');

    // History lists both versions with the editor's name
    await row.getByRole('button', { name: 'History', exact: true }).click();
    const versions = page.getByRole('list', { name: 'Versions' });
    await expect(versions.getByRole('listitem')).toHaveCount(2);
    for (const item of await versions.getByRole('listitem').all()) {
      await expect(item).toContainText(testUser.displayName);
    }

    // Compare v2 with v1
    const v2 = versions.getByRole('listitem').filter({ hasText: 'v2' });
    const v1 = versions.getByRole('listitem').filter({ hasText: 'v1' });
    await v2.getByRole('button', { name: 'Compare', exact: true }).click();
    const changes = page.getByRole('region', { name: 'Changes' });
    await expect(changes).toContainText('-Line one');
    await expect(changes).toContainText('+Line two');

    // Restore v1
    await v1.getByRole('button', { name: 'Restore', exact: true }).click();
    await expect(dialog.getByRole('heading', { name: 'Restore v1?', exact: true })).toBeVisible();
    await dialog.getByRole('button', { name: 'Restore', exact: true }).click();
    await expect(dialog).toBeHidden();
    await expect(versions.getByRole('listitem')).toHaveCount(3);
    await expect(versions.getByRole('listitem').first()).toContainText('restored from v1');

    // Back to the list: the restore is version 3
    await page.getByRole('button', { name: 'Back to skills', exact: true }).click();
    await expect(row).toContainText('v3');
  });

  test('a duplicate name is refused with a message', async ({ page, request, testUser, testProject }) => {
    const name = `e2e-dup-${randomUUID().slice(0, 8)}`;
    await api.createAssistantSkill(request, testUser.token, skillsPath(testProject.key), {
      name,
      description: 'Already here',
      body: 'Existing body',
    });
    await page.goto(settingsUrl(testProject.key));

    await page.getByRole('button', { name: 'New skill', exact: true }).click();
    const dialog = page.getByRole('dialog');
    await dialog.getByRole('textbox', { name: 'Name', exact: true }).fill(name);
    await dialog.getByRole('textbox', { name: 'Description', exact: true }).fill('Second');
    await dialog.getByRole('textbox', { name: 'Instructions', exact: true }).fill('Other body');
    await dialog.getByRole('button', { name: 'Create', exact: true }).click();

    await expect(dialog).toContainText('A skill with this name already exists in this scope.');
    await expect(dialog.getByRole('heading', { name: 'New skill', exact: true })).toBeVisible();
  });

  test('deleting a skill removes it from the list', async ({ page, request, testUser, testProject }) => {
    const name = `e2e-del-${randomUUID().slice(0, 8)}`;
    await api.createAssistantSkill(request, testUser.token, skillsPath(testProject.key), {
      name,
      description: 'To delete',
      body: 'Doomed',
    });
    await page.goto(settingsUrl(testProject.key));

    const row = page.getByRole('listitem').filter({ hasText: name });
    await expect(row).toBeVisible();
    await row.getByRole('button', { name: 'Delete', exact: true }).click();
    const dialog = page.getByRole('dialog');
    await expect(dialog.getByRole('heading', { name: 'Delete skill?', exact: true })).toBeVisible();
    await dialog.getByRole('button', { name: 'Delete', exact: true }).click();
    await expect(dialog).toBeHidden();
    await expect(row).toHaveCount(0);
  });

  test('a non-admin has no personal skills page', async ({ page }) => {
    await page.goto('/preferences/assistant-skills');
    await expect(page).toHaveURL(/\/preferences\/profile$/);
    // The profile page has loaded, so a missing entry is not a navigation that has not drawn yet.
    await expect(page.getByRole('link', { name: 'Authentication', exact: true }).filter({ visible: true }).first()).toBeVisible();
    await expect(page.getByRole('link', { name: 'Assistant skills', exact: true })).toHaveCount(0);
  });
});
