import type { Locator, Page } from '@playwright/test';
import { test, expect, getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';
import { sendAgentReply, setUpAgentItem } from '../../lib/loom';

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';

/** Presses Tab until the focus is on the tooltip trigger that wraps `content` (its parent), as a keyboard user gets there. */
async function tabTo(page: Page, content: Locator, max = 150): Promise<void> {
  for (let i = 0; i < max; i++) {
    await page.keyboard.press('Tab');
    if (await content.evaluate((el) => el.parentElement !== null && el.parentElement === document.activeElement)) return;
  }
  throw new Error(`${max} presses of Tab never reached the trigger around ${content}`);
}

/**
 * Waits until the cost's details are drawn where their arrow points: wrapped at the 420 px cap, inside the window,
 * and centred on the cost's trigger (or held 4 px inside the window's left or right edge).
 */
async function expectDrawnOverCost(page: Page, tooltip: Locator, trigger: Locator): Promise<void> {
  const viewport = page.viewportSize()!;
  // The tooltip keeps clear of the scrollbar's gutter too, which the window's width counts.
  const right = await page.evaluate(() => document.documentElement.offsetWidth);
  await expect.poll(async () => {
    const box = await tooltip.boundingBox();
    const cell = await trigger.boundingBox();
    if (box === null || cell === null) return 'not shown';
    if (box.width > 420.5) return `${box.width} px wide, over the 420 px cap`;
    if (box.x < 0 || box.y < 0 || box.x + box.width > viewport.width || box.y + box.height > viewport.height) return 'outside the window';
    const offCentre = Math.abs(box.x + box.width / 2 - (cell.x + cell.width / 2));
    const clamped = Math.abs(box.x - 4) < 1 || Math.abs(box.x + box.width - (right - 4)) < 1;
    return offCentre <= 3 || clamped ? 'placed' : `centred ${offCentre.toFixed(1)} px from the cost`;
  }, { timeout: 5000 }).toBe('placed');
}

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

      // The keyboard reaches both hovers: Tab stops on an account's usage (its As-of) and on the row's cost (its
      // details), and Tab away hides the details again.
      const listPriceNote = page.getByRole('tooltip').filter({ hasText: 'at API list prices, not a bill' });
      const asOfNote = page.getByRole('tooltip').filter({ hasText: /^As of / });
      await tabTo(page, bar.getByText('default · 5h 42% · 7d 18%', { exact: true }));
      await expect(asOfNote).toBeVisible();
      await tabTo(page, rowCost);
      await expect(listPriceNote).toBeVisible();
      await expect(asOfNote).toHaveCount(0);
      // The details' first show is drawn over the cost too: a later show starts from the earlier placement, so it is
      // the first show that tests how the box is measured.
      const costTrigger = rowCost.locator('..');
      await expectDrawnOverCost(page, listPriceNote, costTrigger);
      // A screen reader on the focused cost reads the details too: the trigger names the shown tooltip.
      const noteId = await listPriceNote.getAttribute('id');
      expect(noteId).toBeTruthy();
      await expect(costTrigger).toHaveAttribute('aria-describedby', noteId!);
      await page.keyboard.press('Tab');
      await expect(listPriceNote).toHaveCount(0);
      await expect(costTrigger).not.toHaveAttribute('aria-describedby');

      // Hovering the cost opens the details.
      await rowCost.hover();
      const tooltip = listPriceNote;
      await expect(tooltip).toContainText('$1.25 at API list prices, not a bill');
      await expect(tooltip).toContainText('≈ <1% of the week (estimated)');
      await expect(tooltip).toContainText('Account: default');
      // The stub's one by_model entry, with its tokens beside its dollars.
      await expect(tooltip).toContainText('claude-opus-5-5: $1.25 · in 1.2K · out 800 · cache read 50K · cache written 4K · thinking ~600');
      // With the longer lines it is still drawn over the cost, inside the window.
      await expectDrawnOverCost(page, tooltip, costTrigger);
      await expect(costTrigger).toHaveAttribute('aria-describedby', (await tooltip.getAttribute('id'))!);
      await page.screenshot({ path: test.info().outputPath('cost-hover.png') });

      // A click on the cost arms the details twice, by the pointer and by the focus it takes; leaving before they show
      // must leave them hidden.
      await page.mouse.move(1, 1);
      await expect(listPriceNote).toHaveCount(0);
      await rowCost.click();
      await page.mouse.move(1, 1);
      // Past the show delay (300 ms): a timer the leave missed would have shown them by now.
      await page.waitForTimeout(1000);
      await expect(listPriceNote).toHaveCount(0);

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
