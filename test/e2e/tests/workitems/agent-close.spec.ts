import { test, expect, getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';
import { setUpAgentItem, stubSessions } from '../../lib/loom';

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';

test.describe('Closing an agent session', () => {
  test('close a session, then read its archived chats and download the zip', async ({ page, request, testUser, testProject }) => {
    // The worker's loom.close ticks every 30 s and runs a whole close against the stub in one tick.
    test.setTimeout(150000);
    const { repo, item, displayId } = await setUpAgentItem(request, testUser, testProject);
    try {
      const started = await request.post(
        `${BASE_URL}/api/v1/default/projects/${testProject.key}/items/${item.item_number}/agent-session`,
        { headers: { Authorization: `Bearer ${testUser.token}` }, data: {} },
      );
      expect(started.status()).toBe(201);
      await page.goto(`/d/projects/${testProject.key}/items/${item.item_number}`);
      await page.getByRole('button', { name: 'Agent', exact: true }).click();

      // Answer the question first, so the main conversation has two turns and the copy pages through both.
      const needsYou = page.getByRole('region', { name: 'Needs you', exact: true });
      await expect(needsYou.getByText('Which approach should I take?')).toBeVisible({ timeout: 15000 });
      await needsYou.getByRole('radio', { name: 'Small fix' }).check();
      await needsYou.getByRole('button', { name: 'Answer', exact: true }).click();
      await expect(page.getByText('Got it: Small fix. Working on it now.')).toBeVisible({ timeout: 15000 });

      // Close it.
      await page.getByRole('button', { name: 'Close session', exact: true }).click();
      const dialog = page.getByRole('dialog');
      await expect(dialog.getByRole('heading', { name: 'Close this agent session?', exact: true })).toBeVisible();
      await dialog.getByRole('button', { name: 'Close session', exact: true }).click();
      await expect(dialog).not.toBeVisible({ timeout: 15000 });
      // The badge renders in more than one place, some of them hidden: look only at what is visible.
      const closingOrArchived = page.getByText('Closing', { exact: true }).or(page.getByText('Archived chats', { exact: true }));
      await expect(closingOrArchived.filter({ visible: true }).first()).toBeVisible({ timeout: 15000 });

      // The worker pauses, copies the chats, archives the zip and deletes the loom session.
      const archives = page.getByRole('region', { name: 'Archived chats', exact: true });
      await expect(archives.getByRole('heading', { name: 'Archived chats', exact: true })).toBeVisible({ timeout: 90000 });
      await expect(page.getByRole('button', { name: 'Close session', exact: true })).toHaveCount(0);

      // The main conversation, both its pages: the earlier turn and the later one.
      await archives.getByRole('button', { name: /^Current/ }).click();
      await expect(archives.getByText('I read the item and have a question before I start.')).toBeVisible({ timeout: 15000 });
      await expect(archives.getByText('Got it: Small fix. Working on it now.')).toBeVisible();

      // The subagent's transcript.
      await archives.getByRole('button', { name: /^Subagent: Explore/ }).click();
      await expect(archives.getByText('Subagent looked around.')).toBeVisible({ timeout: 15000 });

      // The zip, and what the stub saw: paused, then killed.
      const downloadZip = archives.getByRole('button', { name: 'Download zip', exact: true });
      await expect(downloadZip).toBeVisible();
      const download = page.waitForEvent('download');
      await downloadZip.click();
      expect((await download).suggestedFilename()).toMatch(/-chats\.zip$/);
      const sent = (await stubSessions(request)).find((s) => s.created.title.startsWith(`[${displayId}]`));
      expect(sent).toBeTruthy();
      expect(sent!.paused).toBe(true);
      expect(sent!.killed).toBe(true);
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });
});
