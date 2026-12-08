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

/** Waits until the list says the repository's fact backfill has caught up, so the page's list stops polling. */
async function waitCaughtUp(request: APIRequestContext, token: string, repoId: string) {
  await expect
    .poll(
      async () => {
        const res = await request.get(`${BASE_URL}/api/v1/repositories/${repoId}/memories`, {
          headers: { Authorization: `Bearer ${token}` },
        });
        expect(res.ok()).toBe(true);
        return (await res.json()).data.facts?.caught_up;
      },
      { timeout: 60_000, intervals: [1000] },
    )
    .toBe(true);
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
 * The canvas's read-only test handle, `memoryGraph` on the element labelled "Memory graph"
 * (`MemoryGraphTestHandle` in web/src/components/repositories/memories/MemoryGraphCanvas.tsx;
 * declared here because the spec doesn't import the web app). Points are `{ x, y }`.
 */
interface GraphHandle {
  /** The first layout has been applied and the camera is not animating. */
  ready(): boolean;
  /** Canvases mounted in the page since it loaded. */
  mountCount(): number;
  /** Layouts applied since mount. */
  layoutCount(): number;
  /** The node's position in pixels from the container's top-left, or null if unknown or hidden. */
  viewportPoint(entityName: string): { x: number; y: number } | null;
  /** The node's position in graph space, or null if unknown. */
  graphPosition(entityName: string): { x: number; y: number } | null;
  /** Names of the focused entities, sorted. */
  focusedEntities(): string[];
  /** The camera's ratio: 1 at the first layout's extent, smaller zoomed in. */
  cameraRatio(): number;
  /** The colour the node is drawn in, or null if unknown or hidden. */
  nodeColor(entityName: string): string | null;
  /** Whether the node's name is forced on, left to the density rule or off, or null if unknown. */
  nodeLabelVisibility(entityName: string): LabelVisibility | null;
  /** The same for the relation label of the first drawn link from the source to the target. */
  relationLabelVisibility(sourceName: string, targetName: string): LabelVisibility | null;
}

type LabelVisibility = 'auto' | 'visible' | 'hidden';

function graphPosition(page: Page, name: string) {
  return page
    .getByLabel('Memory graph')
    .evaluate((el, entity) => (el as unknown as { memoryGraph: GraphHandle }).memoryGraph.graphPosition(entity), name);
}

function viewportPoint(page: Page, name: string) {
  return page
    .getByLabel('Memory graph')
    .evaluate((el, entity) => (el as unknown as { memoryGraph: GraphHandle }).memoryGraph.viewportPoint(entity), name);
}

function layoutCount(page: Page) {
  return page.getByLabel('Memory graph').evaluate((el) => (el as unknown as { memoryGraph: GraphHandle }).memoryGraph.layoutCount());
}

function mountCount(page: Page) {
  return page.getByLabel('Memory graph').evaluate((el) => (el as unknown as { memoryGraph: GraphHandle }).memoryGraph.mountCount());
}

function focusedEntities(page: Page) {
  return page.getByLabel('Memory graph').evaluate((el) => (el as unknown as { memoryGraph: GraphHandle }).memoryGraph.focusedEntities());
}

function cameraRatio(page: Page) {
  return page.getByLabel('Memory graph').evaluate((el) => (el as unknown as { memoryGraph: GraphHandle }).memoryGraph.cameraRatio());
}

function nodeColor(page: Page, name: string) {
  return page
    .getByLabel('Memory graph')
    .evaluate((el, entity) => (el as unknown as { memoryGraph: GraphHandle }).memoryGraph.nodeColor(entity), name);
}

function nodeLabelVisibility(page: Page, name: string) {
  return page
    .getByLabel('Memory graph')
    .evaluate((el, entity) => (el as unknown as { memoryGraph: GraphHandle }).memoryGraph.nodeLabelVisibility(entity), name);
}

function relationLabelVisibility(page: Page, source: string, target: string) {
  return page
    .getByLabel('Memory graph')
    .evaluate(
      (el, [from, to]) => (el as unknown as { memoryGraph: GraphHandle }).memoryGraph.relationLabelVisibility(from, to),
      [source, target],
    );
}

/** The faded colour of each theme, from graphColors in web/src/utils/memoryGraph.ts. */
const FADED = { light: '#e5e7eb', dark: '#374151' };

/** Waits until the first layout is drawn and the camera is still; a canvas still loading has no handle yet. */
async function waitReady(page: Page) {
  await expect
    .poll(
      () =>
        page
          .getByLabel('Memory graph')
          .evaluate((el) => (el as unknown as { memoryGraph?: GraphHandle }).memoryGraph?.ready() ?? false),
      { timeout: 20_000 },
    )
    .toBe(true);
}

/** The page point of the node of the entity `name`, from the viewport point the canvas's handle reports. */
async function nodePagePoint(page: Page, name: string) {
  const canvas = page.getByLabel('Memory graph');
  await canvas.scrollIntoViewIfNeeded();
  await waitReady(page);
  const point = await viewportPoint(page, name);
  expect(point, `node ${name} has no position`).not.toBeNull();
  const box = await canvas.boundingBox();
  expect(box, 'the graph has no box').not.toBeNull();
  return { x: box!.x + point!.x, y: box!.y + point!.y };
}

/** Clicks the node of the entity `name`. */
async function clickNode(page: Page, name: string) {
  const { x, y } = await nodePagePoint(page, name);
  await page.mouse.click(x, y);
}

/** Moves the mouse over the node of the entity `name`; the selection is unchanged. */
async function hoverNode(page: Page, name: string) {
  const { x, y } = await nodePagePoint(page, name);
  await page.mouse.move(x, y);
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
    await waitReady(page);
    // Filters and the theme hide and restyle in place: the canvas stays mounted, a node keeps its position, and nothing is laid out again.
    const mounts = await mountCount(page);
    const before = await graphPosition(page, 'tests');
    expect(before, 'tests has no position').not.toBeNull();

    // The checkboxes follow the address, which React Router updates in a transition, so the state
    // flips just after the click: click, then assert, as repo-memories.spec.ts does for Show deleted.
    await page.getByLabel('Show invalidated', { exact: true }).click();
    await expect(page.getByLabel('Show invalidated', { exact: true })).not.toBeChecked();
    await expect(summary(page)).toHaveText('4 entities · 2 facts');
    await expect(page).toHaveURL(/invalid=0/);
    expect(await graphPosition(page, 'tests')).toEqual(before);

    await page.getByRole('combobox', { name: 'File' }).selectOption(DB_SETUP);
    await expect(summary(page)).toHaveText('2 entities · 1 fact');
    expect(await graphPosition(page, 'tests')).toEqual(before);
    expect(await mountCount(page)).toBe(mounts);
    const canvas = page.getByLabel('Memory graph');
    const background = () => canvas.evaluate((el) => getComputedStyle(el).backgroundColor);
    const lightBackground = await background();
    await page.evaluate(() => document.documentElement.classList.toggle('dark'));
    // The theme reaches the canvas through its colours: wait for the repaint before asserting.
    await expect.poll(background).not.toBe(lightBackground);
    expect(await graphPosition(page, 'tests')).toEqual(before);
    expect(await layoutCount(page)).toBe(1);
    expect(await mountCount(page)).toBe(mounts);
    await expect(page.getByLabel('Memory graph')).toBeVisible();
    await expect(page.getByRole('complementary', { name: 'Graph details' })).toHaveText('Click a fact or an entity to see its details.');

    // Find entity: choosing a match selects it, fills the detail panel and centres the camera on it.
    const details = page.getByRole('complementary', { name: 'Graph details' });
    const find = page.getByRole('combobox', { name: 'Find entity' });
    await find.fill('zzz');
    await expect(page.getByText('No matching entities')).toBeVisible();
    await find.fill('work');
    await page.getByRole('option', { name: 'run on a worktree DB', exact: true }).click();
    await expect(details.getByRole('heading', { name: 'run on a worktree DB', exact: true })).toBeVisible();
    await expect.poll(() => focusedEntities(page)).toEqual(['run on a worktree DB', 'tests']);
    await waitReady(page);
    const canvasBox = await page.getByLabel('Memory graph').boundingBox();
    const centred = await viewportPoint(page, 'run on a worktree DB');
    expect(canvasBox, 'the graph has no box').not.toBeNull();
    expect(centred, 'the found entity has no position').not.toBeNull();
    expect(Math.abs(centred!.x - canvasBox!.width / 2)).toBeLessThan(3);
    expect(Math.abs(centred!.y - canvasBox!.height / 2)).toBeLessThan(3);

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

  test('names are backed and forced on only for the focus, relation labels show when focused or zoomed in', async ({ page, request, testUser, testProject, repo }) => {
    test.setTimeout(120_000);
    expect(GRAPHITI_STUB_URL, 'GRAPHITI_STUB_URL is unset in the Docker stack: check the playwright service in docker-compose.e2e.yml').toBeTruthy();
    // Edges: tests -> use the dev DB (invalid), commits -> small, tests -> run on a worktree DB.
    await putMemory(request, testUser.token, repo.id, FEEDBACK, `---\nname: Tests\n---\n- ${DEV_DB}\n- commits: small\n`);
    await putMemory(request, testUser.token, repo.id, DB_SETUP, `---\nname: DB\n---\n- ${WORKTREE_DB}\n`);
    await page.goto(`/d/projects/${testProject.key}/repositories/${repo.id}/memories?graph=1`);
    await reloadUntilSummary(page, '5 entities · 3 facts');
    await waitReady(page);
    await page.mouse.move(0, 0); // off the canvas
    const layouts = await layoutCount(page);

    // The overview: no relation label shows.
    expect(await cameraRatio(page)).toBeGreaterThanOrEqual(0.5);
    expect(await relationLabelVisibility(page, 'commits', 'small')).toBe('hidden');
    expect(await nodeLabelVisibility(page, 'tests')).toBe('auto');

    // Hovering tests: its name is forced on, a neighbour's follows the density rule, a node outside
    // the focus is faded with its name hidden, and the focused links name their relations.
    await hoverNode(page, 'tests');
    await expect.poll(() => nodeLabelVisibility(page, 'tests')).toBe('visible');
    expect(await nodeLabelVisibility(page, 'run on a worktree DB')).toBe('auto');
    expect(await nodeLabelVisibility(page, 'commits')).toBe('hidden');
    expect(await nodeColor(page, 'commits')).toBe(FADED.light);
    expect(await relationLabelVisibility(page, 'tests', 'run on a worktree DB')).toBe('visible');
    expect(await relationLabelVisibility(page, 'commits', 'small')).toBe('hidden');
    await page.mouse.move(0, 0);
    await expect.poll(() => relationLabelVisibility(page, 'tests', 'run on a worktree DB')).toBe('hidden');
    expect(await nodeLabelVisibility(page, 'tests')).toBe('auto');

    // Zoomed in past 2x, with no focus, the relation labels follow the density rule.
    // Over tests, which the wheel zooms about, so it stays in view for the hover below.
    const { x, y } = await nodePagePoint(page, 'tests');
    await page.mouse.move(x, y);
    await expect
      .poll(
        async () => {
          await page.mouse.wheel(0, -100);
          return cameraRatio(page);
        },
        { timeout: 15_000, intervals: [200] },
      )
      .toBeLessThan(0.5);
    await page.mouse.move(0, 0);
    await expect.poll(() => focusedEntities(page)).toEqual([]);
    await waitReady(page);
    await expect.poll(() => relationLabelVisibility(page, 'commits', 'small')).toBe('auto');
    await hoverNode(page, 'tests');
    await expect.poll(() => relationLabelVisibility(page, 'tests', 'run on a worktree DB')).toBe('visible');
    await page.mouse.move(0, 0);
    await expect.poll(() => relationLabelVisibility(page, 'tests', 'run on a worktree DB')).toBe('auto');

    // The dark theme recolours the nodes, faded ones in its own faded colour, without a new layout.
    const light = await nodeColor(page, 'commits');
    await page.evaluate(() => document.documentElement.classList.toggle('dark'));
    await expect.poll(() => nodeColor(page, 'commits')).not.toBe(light);
    await hoverNode(page, 'tests');
    await expect.poll(() => nodeColor(page, 'commits')).toBe(FADED.dark);
    expect(await layoutCount(page)).toBe(layouts);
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

    await expect.poll(() => focusedEntities(page)).toEqual(['run on a worktree DB', 'tests', 'use the dev DB']);
    await hoverNode(page, 'quotes');
    await expect.poll(() => focusedEntities(page)).toEqual(['double', 'quotes']);
    await page.mouse.move(0, 0); // off the canvas
    await expect.poll(() => focusedEntities(page)).toEqual(['run on a worktree DB', 'tests', 'use the dev DB']);
    expect(await layoutCount(page)).toBe(1);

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

  test('a version written after the repository caught up shows in the open graph without a reload', async ({ page, request, testUser, testProject, repo }) => {
    test.setTimeout(120_000);
    expect(GRAPHITI_STUB_URL, 'GRAPHITI_STUB_URL is unset in the Docker stack: check the playwright service in docker-compose.e2e.yml').toBeTruthy();
    const facts = `---\nname: Tests\n---\n- ${DEV_DB}\n- commits: small\n`;
    await putMemory(request, testUser.token, repo.id, FEEDBACK, facts);
    // Once caught up the list never polls again (caught_up stays true until a rebuild), so only the
    // graph's own `extracting` can keep the graph polling.
    await waitCaughtUp(request, testUser.token, repo.id);

    // The worker extracts a version within about a second, too soon to open the graph while it is
    // pending; so the graph answers `extracting: true` until the new version is written, standing in
    // for a graph opened while extraction runs. The API's side of `extracting` is covered in Go.
    const graphUrl = `**/api/v1/repositories/${repo.id}/memories/graph`;
    await page.route(graphUrl, async (route) => {
      const response = await route.fetch();
      const json = await response.json();
      json.data.extracting = true;
      return route.fulfill({ response, json });
    });

    await page.goto(`/d/projects/${testProject.key}/repositories/${repo.id}/memories?graph=1`);
    await expect(summary(page)).toHaveText('4 entities · 2 facts');
    await waitReady(page);
    const anchor = await viewportPoint(page, 'commits');
    expect(anchor, 'commits has no viewport point').not.toBeNull();
    const colour = await nodeColor(page, 'commits');
    expect(colour, 'commits has no colour').not.toBeNull();
    const extracting = page.getByRole('status').filter({ hasText: 'Extracting facts' });
    await expect(extracting).toBeVisible();

    // A new subject, so no edge of the old version expires (the stub expires a subject's other edges).
    await putMemory(request, testUser.token, repo.id, FEEDBACK, `${facts}- deploys: on Fridays\n`);
    await page.unroute(graphUrl);
    // No reload: the next poll (FACTS_POLL_MS) brings the new fact, once the worker has extracted it.
    await expect(summary(page)).toHaveText('6 entities · 3 facts', { timeout: 40_000 });
    // The new fact is merged into the drawn graph, not laid out again, and what was drawn stays put on screen.
    expect(await layoutCount(page)).toBe(1);
    const after = await viewportPoint(page, 'commits');
    expect(after, 'commits has no viewport point').not.toBeNull();
    expect(Math.abs(after!.x - anchor!.x), `commits moved from ${JSON.stringify(anchor)} to ${JSON.stringify(after)}`).toBeLessThanOrEqual(1);
    expect(Math.abs(after!.y - anchor!.y), `commits moved from ${JSON.stringify(anchor)} to ${JSON.stringify(after)}`).toBeLessThanOrEqual(1);
    // A merged node doesn't recolour the nodes already drawn (the clusters are the first layout's).
    expect(await nodeColor(page, 'commits')).toBe(colour);
    // The real response says false once the new version is extracted.
    await expect(extracting).toHaveCount(0);
  });

  test('an empty graph shows no detail panel', async ({ page, request, testUser, testProject, repo }) => {
    test.setTimeout(120_000);
    expect(GRAPHITI_STUB_URL, 'GRAPHITI_STUB_URL is unset in the Docker stack: check the playwright service in docker-compose.e2e.yml').toBeTruthy();
    await putMemory(request, testUser.token, repo.id, 'notes.md', '---\nname: Notes\n---\nNo fact lines here.\n');
    await waitCaughtUp(request, testUser.token, repo.id);

    await page.goto(`/d/projects/${testProject.key}/repositories/${repo.id}/memories?graph=1`);
    await expect(page.getByText('No facts have been extracted yet.')).toBeVisible();
    // Nothing is drawn, so there is nothing to click: no panel and no "Click a fact…" hint.
    await expect(page.getByRole('complementary', { name: 'Graph details' })).toHaveCount(0);
    await expect(page.getByText('Click a fact or an entity to see its details.')).toHaveCount(0);
  });

  test('Show in graph opens the graph filtered to the file', async ({ page, request, testUser, testProject, repo }) => {
    test.setTimeout(120_000);
    expect(GRAPHITI_STUB_URL, 'GRAPHITI_STUB_URL is unset in the Docker stack: check the playwright service in docker-compose.e2e.yml').toBeTruthy();
    await putMemory(request, testUser.token, repo.id, FEEDBACK, `---\nname: Tests\n---\n- ${DEV_DB}\n- commits: small\n`);
    await putMemory(request, testUser.token, repo.id, DB_SETUP, `---\nname: DB\n---\n- ${WORKTREE_DB}\n`);

    const pageErrors: Error[] = [];
    page.on('pageerror', (err) => pageErrors.push(err));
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
    // Leave the view at once, while the canvas is still loading or laying out, and come back: a layout
    // result that lands after the canvas unmounted must do nothing.
    await sidebar(page).getByRole('link', { name: /^MEMORY\.md/ }).click();
    await expect(page).not.toHaveURL(/graph=1/);
    await page.goBack();
    await expect(page).toHaveURL(/graph=1/);
    await expect(page).toHaveURL(/file=feedback-tests\.md/);
    await expect(page.getByRole('combobox', { name: 'File' })).toHaveValue(FEEDBACK);
    // The file's two facts, the invalid one included: tests, use the dev DB, commits and small.
    await expect(summary(page)).toHaveText('4 entities · 2 facts');
    await waitReady(page);
    expect(pageErrors).toEqual([]);
  });
});
