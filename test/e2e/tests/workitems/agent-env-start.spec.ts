import { randomUUID } from 'crypto';
import { test, expect, getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';
import { LOOM_LEGACY_WORKSPACE, setUpAgentItem as setUp, stubSessions } from '../../lib/loom';

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';

test.describe('Agent environment at start', () => {
  test('the Start dialog ticks the defaults, sends the picks, and the session key reads exactly them', async ({ page, request, testUser, testProject }) => {
    const { repo, item, displayId } = await setUp(request, testUser, testProject);
    const adminToken = getAdminToken();
    const s = randomUUID().slice(0, 8);
    const [repoUrl, projKey, projExtra] = [`REPO_URL_${s}`, `PROJ_KEY_${s}`, `PROJ_EXTRA_${s}`];
    try {
      // The repository's own plain variable and a default that names the project's secret.
      await api.createAgentEnvVar(request, adminToken, `/namespaces/default/repositories/${repo.id}/agent-env`, {
        name: repoUrl, value: `https://r.example/${s}`, secret: false,
      });
      await api.setAgentEnvDefaults(request, adminToken, 'default', repo.id, [projKey]);
      const projectPath = `/default/projects/${testProject.key}/agent-env`;
      await api.createAgentEnvVar(request, testUser.token, projectPath, { name: projKey, value: `pk-${s}`, secret: true });
      await api.createAgentEnvVar(request, testUser.token, projectPath, { name: projExtra, value: `extra-${s}`, secret: false });

      await page.goto(`/d/projects/${testProject.key}/items/${item.item_number}`);
      await page.getByRole('button', { name: 'Start agent', exact: true }).first().click();
      const dialog = page.getByRole('dialog');
      const group = dialog.getByRole('group', { name: 'Environment', exact: true });
      await expect(group).toBeVisible();
      const box = (name: string) => group.getByRole('checkbox', { name, exact: true });
      await expect(box(repoUrl)).toBeChecked();
      await expect(box(projKey)).toBeChecked();
      await expect(box(projExtra)).not.toBeChecked();
      // Each row names its owner, and a secret says so.
      await expect(group.getByText('Secret', { exact: true })).toHaveCount(1);
      await expect(group.getByText('Repository', { exact: true })).toHaveCount(1);
      await expect(group.getByText(`Project ${testProject.key}`, { exact: true })).toHaveCount(2);

      await box(projKey).uncheck();
      await box(projExtra).check();
      const [startRequest] = await Promise.all([
        page.waitForRequest((r) => r.method() === 'POST' && new URL(r.url()).pathname.endsWith('/agent-session')),
        dialog.getByRole('button', { name: 'Start agent', exact: true }).click(),
      ]);
      expect([...(startRequest.postDataJSON().env as string[])].sort()).toEqual([projExtra, repoUrl].sort());
      await expect(dialog).not.toBeVisible({ timeout: 15000 });

      const sent = (await stubSessions(request)).find((x) => x.created.title.startsWith(`[${displayId}]`));
      expect(sent).toBeTruthy();
      const env = sent!.created.mcp_servers?.weaver?.env ?? {};
      expect(env.WEAVER_ENV_FILE).toBe('.env');
      const prompt = sent!.created.prompt;
      expect(prompt).toContain(projExtra);
      expect(prompt).toContain(repoUrl);
      expect(prompt).not.toContain(projKey);
      for (const value of [`pk-${s}`, `extra-${s}`, `https://r.example/${s}`]) expect(prompt).not.toContain(value);

      // The session's key reads exactly the picks; no one else's token can.
      const asBot = await request.get(`${BASE_URL}/api/v1/user/agent-env`, { headers: { Authorization: `Bearer ${env.WEAVER_API_KEY}` } });
      expect(asBot.status()).toBe(200);
      const body = (await asBot.json()).data;
      expect(body.variables).toEqual([
        { name: projExtra, value: `extra-${s}` },
        { name: repoUrl, value: `https://r.example/${s}` },
      ]);
      expect(body.missing).toEqual([]);
      const asUser = await request.get(`${BASE_URL}/api/v1/user/agent-env`, { headers: { Authorization: `Bearer ${testUser.token}` } });
      expect(asUser.status()).toBe(404);
    } finally {
      await api.deleteNamespaceRepository(request, adminToken, 'default', repo.id);
    }
  });

  test('a loom without launch options sends no env, and the session gets the repository\'s defaults', async ({ page, request, testUser, testProject }) => {
    const { repo, item, displayId } = await setUp(request, testUser, testProject, 'default', LOOM_LEGACY_WORKSPACE);
    const adminToken = getAdminToken();
    const name = `R_DEF_${randomUUID().slice(0, 8)}`;
    try {
      await api.createAgentEnvVar(request, adminToken, `/namespaces/default/repositories/${repo.id}/agent-env`, {
        name, value: 'legacy-value', secret: false,
      });
      await api.setAgentEnvDefaults(request, adminToken, 'default', repo.id, [name]);

      await page.goto(`/d/projects/${testProject.key}/items/${item.item_number}`);
      // Wait for the launch options' answer, so the section's absence is that answer and not a load in flight.
      const options = page.waitForResponse((r) => r.url().includes('/agent-session/launch-options'));
      await page.getByRole('button', { name: 'Start agent', exact: true }).first().click();
      expect((await options).status()).toBe(503);
      const dialog = page.getByRole('dialog');
      await expect(dialog.getByRole('combobox', { name: 'Repository', exact: true })).toHaveValue(repo.id);
      await expect(dialog.getByRole('group', { name: 'Environment', exact: true })).toHaveCount(0);
      const [startRequest] = await Promise.all([
        page.waitForRequest((r) => r.method() === 'POST' && new URL(r.url()).pathname.endsWith('/agent-session')),
        dialog.getByRole('button', { name: 'Start agent', exact: true }).click(),
      ]);
      expect(startRequest.postDataJSON()).not.toHaveProperty('env');
      await expect(dialog).not.toBeVisible({ timeout: 15000 });

      const sent = (await stubSessions(request)).find((x) => x.created.title.startsWith(`[${displayId}]`));
      const key = sent?.created.mcp_servers?.weaver?.env?.WEAVER_API_KEY;
      expect(key).toMatch(/^wvk_/);
      const asBot = await request.get(`${BASE_URL}/api/v1/user/agent-env`, { headers: { Authorization: `Bearer ${key}` } });
      expect(asBot.status()).toBe(200);
      expect((await asBot.json()).data.variables).toEqual([{ name, value: 'legacy-value' }]);
    } finally {
      await api.deleteNamespaceRepository(request, adminToken, 'default', repo.id);
    }
  });
});
