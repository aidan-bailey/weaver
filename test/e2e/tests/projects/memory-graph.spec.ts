import { randomUUID } from 'crypto';
import type { APIRequestContext, Page } from '@playwright/test';
import { test as base, expect, getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';
const GRAPHITI_STUB_URL = process.env.GRAPHITI_STUB_URL;
// The same test playwright.config.ts uses for `isDocker`: BASE_URL names the stack's web
// container rather than localhost (the Vite dev server).
const IN_DOCKER_STACK = !!process.env.BASE_URL && !process.env.BASE_URL.includes('localhost');

// The Graph view of the memories page, against the Graphiti stub in the E2E stack
// (test/e2e/stubs/graphiti/server.mjs). The stub turns each line `- subject: text` into a STATES
// edge from entity `subject` to entity `text`, and a later file stating the same subject expires
// the older edge. The repository is assigned to the project but never mirrored, as in
// memory-facts.spec.ts.
const test = base.extend<{ repo: { id: string; name: string } }>({
  repo: async ({ request, testUser, testProject }, use) => {
    const name = `memgraph-${randomUUID().slice(0, 8)}`;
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

async function putMemory(request: APIRequestContext, token: string, repoId: string, path: string, content: string) {
  const res = await request.put(`${BASE_URL}/api/v1/repositories/${repoId}/memories/file?path=${encodeURIComponent(path)}`, {
    headers: { Authorization: `Bearer ${token}` },
    data: { content },
  });
  expect(res.ok(), `PUT ${path}: ${res.status()}`).toBe(true);
}

function sidebar(page: Page) {
  return page.getByRole('navigation', { name: 'Memory files' });
}

/** The graph's "N entities · M facts" line; the sidebar's backfill line is a status too. */
function summary(page: Page) {
  return page.getByRole('status').filter({ hasText: ' · ' });
}

/** The worker ingests on a one-second tick and the page polls slowly: reload until the summary reads `text`. */
async function reloadUntilSummary(page: Page, text: string) {
  await expect(async () => {
    await page.reload();
    await expect(summary(page)).toHaveText(text, { timeout: 3000 });
  }).toPass({ timeout: 60_000, intervals: [1000, 2000] });
}

/**
 * Clicks the node of the entity `name` on the canvas. Its position comes from the canvas itself:
 * the node's simulated position, through force-graph's `graph2ScreenCoords`, offset by the
 * element's place on the page. The layout may still be settling, so the caller retries.
 */
async function clickNode(page: Page, name: string) {
  const canvas = page.locator('falkordb-canvas');
  await canvas.scrollIntoViewIfNeeded();
  const point = await canvas.evaluate((el, entity) => {
    // The element's API, as @falkordb/canvas declares it; the spec doesn't import the package.
    const c = el as unknown as {
      getGraphData(): { nodes: { x?: number; y?: number; data: { name?: string } }[] };
      getGraph(): { graph2ScreenCoords(x: number, y: number): { x: number; y: number } } | undefined;
    };
    const node = c.getGraphData().nodes.find((n) => n.data.name === entity);
    const graph = c.getGraph();
    if (!node || node.x === undefined || node.y === undefined || !graph) return null;
    const p = graph.graph2ScreenCoords(node.x, node.y);
    const box = el.getBoundingClientRect();
    return { x: box.left + p.x, y: box.top + p.y };
  }, name);
  expect(point, `node ${name} has no position yet`).not.toBeNull();
  await page.mouse.click(point!.x, point!.y);
}

const FEEDBACK = 'feedback-tests.md';
const DB_SETUP = 'db-setup.md';
const DEV_DB = 'tests: use the dev DB';
const WORKTREE_DB = 'tests: run on a worktree DB';

test.describe('Memory graph', () => {
  // Only the Docker stack runs the stub. There a missing GRAPHITI_STUB_URL means the compose
  // environment lost it, so the tests below fail instead of the spec vanishing green.
  test.skip(!IN_DOCKER_STACK, 'needs the Graphiti stub, which only the Docker stack runs');

  test('the graph shows current facts, hides invalidated ones on request and filters by file', async ({ page, request, testUser, testProject, repo }) => {
    test.setTimeout(120_000);
    expect(GRAPHITI_STUB_URL, 'GRAPHITI_STUB_URL is unset in the Docker stack: check the playwright service in docker-compose.e2e.yml').toBeTruthy();
    await putMemory(request, testUser.token, repo.id, FEEDBACK, `---\nname: Tests\n---\n- ${DEV_DB}\n- commits: small\n`);
    await putMemory(request, testUser.token, repo.id, DB_SETUP, `---\nname: DB\n---\n- ${WORKTREE_DB}\n`);

    await page.goto(`/d/projects/${testProject.key}/repositories/${repo.id}/memories`);
    await sidebar(page).getByRole('link', { name: /^Graph/ }).click();
    await expect(page).toHaveURL(/graph=1/);
    await expect(sidebar(page).getByRole('link', { name: /^Graph/ })).toHaveAttribute('aria-current', 'page');

    // tests, use the dev DB, commits, small and run on a worktree DB; the dev-DB fact is invalid
    // (db-setup.md contradicts it) and drawn by default.
    await reloadUntilSummary(page, '5 entities · 3 facts');

    // The checkboxes follow the address, which React Router updates in a transition, so the state
    // flips just after the click: click, then assert, as repo-memories.spec.ts does for Show deleted.
    await page.getByLabel('Show invalidated', { exact: true }).click();
    await expect(page.getByLabel('Show invalidated', { exact: true })).not.toBeChecked();
    await expect(summary(page)).toHaveText('4 entities · 2 facts');
    await expect(page).toHaveURL(/invalid=0/);

    await page.getByRole('combobox', { name: 'File' }).selectOption(DB_SETUP);
    await expect(summary(page)).toHaveText('2 entities · 1 fact');
    await expect(page.getByLabel('Memory graph')).toBeVisible();

    // A canvas chunk that fails to load (a network blip, or an upgrade that removed the old hashed
    // chunk) shows the error and Retry in place of the canvas, not a blank app; Retry loads it again.
    const chunk = '**/assets/MemoryGraphCanvas-*.js';
    await page.route(chunk, (route) => route.abort());
    await page.reload();
    const failed = page.getByRole('alert').filter({ hasText: "Couldn't load the graph" });
    await expect(failed).toBeVisible();
    await expect(summary(page)).toHaveText('2 entities · 1 fact');
    await page.unroute(chunk);
    await failed.getByRole('button', { name: 'Retry', exact: true }).click();
    await expect(page.getByLabel('Memory graph')).toBeVisible();
    await expect(failed).toHaveCount(0);
  });

  test('older facts and the entity detail panel', async ({ page, request, testUser, testProject, repo }) => {
    test.setTimeout(120_000);
    expect(GRAPHITI_STUB_URL, 'GRAPHITI_STUB_URL is unset in the Docker stack: check the playwright service in docker-compose.e2e.yml').toBeTruthy();
    const stubUrl = GRAPHITI_STUB_URL as string;
    // No file is rewritten with a `tests` line: in the stub, restating a fact expires the other
    // `tests` edge as a side effect.
    await putMemory(request, testUser.token, repo.id, FEEDBACK, `---\nname: Tests\n---\n- ${DEV_DB}\n`);
    await putMemory(request, testUser.token, repo.id, DB_SETUP, `---\nname: DB\n---\n- ${WORKTREE_DB}\n`);
    await putMemory(request, testUser.token, repo.id, 'style.md', '---\nname: Style\n---\n- indent: tabs\n');
    await putMemory(request, testUser.token, repo.id, 'style.md', '---\nname: Style\n---\n- quotes: double\n');

    // Before style.md v2 is ingested the graph also counts 5 entities and 3 facts (with
    // `indent: tabs` current), so wait for all four versions to reach the stub first.
    const group = `repo_${repo.id.replaceAll('-', '')}`;
    await expect
      .poll(
        async () => {
          const res = await request.get(`${stubUrl}/__stub/ingests`, { params: { group } });
          expect(res.ok()).toBe(true);
          return ((await res.json()).version_ids as string[]).length;
        },
        { timeout: 60_000, intervals: [500] },
      )
      .toBe(4);

    await page.goto(`/d/projects/${testProject.key}/repositories/${repo.id}/memories?graph=1`);
    // use the dev DB (invalid), run on a worktree DB and quotes: double.
    await reloadUntilSummary(page, '5 entities · 3 facts');

    // indent: tabs, which only style.md v1 states.
    await page.getByLabel('Show older facts', { exact: true }).click();
    await expect(page.getByLabel('Show older facts', { exact: true })).toBeChecked();
    // The view polls the graph while extraction is catching up, which covers a mirror write still landing.
    await expect(summary(page)).toHaveText('7 entities · 4 facts', { timeout: 15_000 });
    await expect(page).toHaveURL(/older=1/);

    const details = page.getByRole('complementary', { name: 'Graph details' });
    await expect(async () => {
      await clickNode(page, 'tests');
      await expect(details.getByRole('heading', { name: 'tests', exact: true })).toBeVisible({ timeout: 1000 });
    }).toPass({ timeout: 20_000, intervals: [500, 1000] });

    const items = details.getByRole('listitem');
    await expect(items).toHaveCount(2);
    await expect(items.filter({ hasText: WORKTREE_DB })).not.toHaveCount(0);
    // `db-setup.md v1` is also the worktree fact's source link, so look inside the dev-DB fact only.
    const devDb = items.filter({ hasText: DEV_DB });
    await expect(devDb).toHaveCount(1);
    await expect(devDb).toContainText('Invalid since');
    await devDb.getByRole('link', { name: `${DB_SETUP} v1`, exact: true }).click();
    await expect(page).toHaveURL(/tab=history&v=/);
  });

  test('Show in graph opens the graph filtered to the file', async ({ page, request, testUser, testProject, repo }) => {
    test.setTimeout(120_000);
    expect(GRAPHITI_STUB_URL, 'GRAPHITI_STUB_URL is unset in the Docker stack: check the playwright service in docker-compose.e2e.yml').toBeTruthy();
    await putMemory(request, testUser.token, repo.id, FEEDBACK, `---\nname: Tests\n---\n- ${DEV_DB}\n- commits: small\n`);
    await putMemory(request, testUser.token, repo.id, DB_SETUP, `---\nname: DB\n---\n- ${WORKTREE_DB}\n`);

    await page.goto(`/d/projects/${testProject.key}/repositories/${repo.id}/memories/${FEEDBACK}`);

    // The page does not poll for extraction: reload until the panel shows the dev-DB fact as invalid,
    // which needs both files ingested.
    const facts = page.getByRole('complementary', { name: 'Facts' });
    const devDb = facts.getByRole('listitem').filter({ hasText: DEV_DB });
    await expect(async () => {
      await page.reload();
      await expect(devDb).toContainText('Invalid', { timeout: 3000 });
    }).toPass({ timeout: 60_000, intervals: [1000, 2000] });

    await facts.getByRole('link', { name: 'Show in graph' }).click();
    await expect(page).toHaveURL(/graph=1/);
    await expect(page).toHaveURL(/file=feedback-tests\.md/);
    await expect(page.getByRole('combobox', { name: 'File' })).toHaveValue(FEEDBACK);
    // The file's two facts, the invalid one included: tests, use the dev DB, commits and small.
    await expect(summary(page)).toHaveText('4 entities · 2 facts');
  });
});
