import { test, expect, getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';
import { sendAgentReply, setUpAgentItem } from '../../lib/loom';

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';

test.describe('Agent session cost', () => {
  test("shows a running session's cost and plan usage, its details on hover, and the update after a reply", async ({ page, request, testUser, testProject }) => {
    // The page polls every 30 s and the worker's sync ticks as often: one reply's figure takes up to a sync plus a poll.
    test.setTimeout(300000);
    const { repo, item } = await setUpAgentItem(request, testUser, testProject);
    try {
      const sessionUrl = `${BASE_URL}/api/v1/default/projects/${testProject.key}/items/${item.item_number}/agent-session`;
      const headers = { Authorization: `Bearer ${testUser.token}` };
      const started = await request.post(sessionUrl, { headers, data: {} });
      expect(started.status()).toBe(201);
      // Each read stores loom's state on the row, usage included.
      await expect.poll(async () => {
        const res = await request.get(sessionUrl, { headers });
        return (await res.json()).data.session.usage ?? null;
      }, { timeout: 15000 }).not.toBeNull();

      // The size the screenshots are taken at.
      await page.setViewportSize({ width: 1280, height: 800 });

      // The project's Agents page: the row's cost, and the accounts' plan usage above the table.
      await page.goto(`/d/projects/${testProject.key}/agents`);
      const rowCost = page.getByTestId('agent-row').getByTestId('agent-cost');
      await expect(rowCost).toHaveText('$1.25 · ~3% 5h', { timeout: 45000 });
      const bar = page.getByRole('region', { name: 'Plan usage', exact: true });
      await expect(bar).toContainText('default · 5h 42% · 7d 18%');
      await expect(bar).toContainText('work · 5h 91% · 7d 64% · stale');

      // Hovering the cost opens the details.
      await rowCost.hover();
      const tooltip = page.getByRole('tooltip');
      await expect(tooltip).toContainText('$1.25 at API list prices, not a bill');
      await expect(tooltip).toContainText('≈ <1% of the week (estimated)');
      await expect(tooltip).toContainText('Account: default');
      await expect(tooltip).toContainText('claude-opus-5-5: $1.25');
      await page.screenshot({ path: test.info().outputPath('cost-hover.png') });

      // A reply grows the stub's usage; the worker's sync stores it and the page's poll shows it.
      await sendAgentReply(request, testUser.token, testProject.key, item.item_number, 'go on');
      await expect(rowCost).toHaveText('$1.75 · ~4% 5h', { timeout: 75000 });

      // The global Agents page shows the same row.
      await page.goto('/d/agents');
      await expect(page.getByRole('region', { name: 'Plan usage', exact: true })).toContainText('default · 5h 42% · 7d 18%');
      await expect(page.getByTestId('agent-row').getByTestId('agent-cost')).toHaveText('$1.75 · ~4% 5h', { timeout: 45000 });
      await page.screenshot({ path: test.info().outputPath('agents-bar.png') });

      // The item's agent pane shows it in its badge row.
      await page.goto(`/d/projects/${testProject.key}/items/${item.item_number}?tab=agent`);
      await expect(page.getByTestId('agent-cost').filter({ visible: true }).first()).toHaveText('$1.75 · ~4% 5h', { timeout: 45000 });
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });
});
