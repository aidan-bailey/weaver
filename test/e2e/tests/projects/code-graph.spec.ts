import { test, expect, getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';
import { randomUUID } from 'crypto';
import type { APIRequestContext, Page, Route } from '@playwright/test';

const PAGE = 'web/src/pages/price list #1 (é).ts';

interface Meta {
  commit: string;
  built_at: string;
  head_commit: string;
  behind: boolean;
  files: number;
  files_read: number;
  last_error: { error_key: string; message: string } | null;
}
interface Outline extends Meta {
  counts: { files: number; functions: number; definitions: number; links: number; groups: number };
  groups: { id: string; name: string; place: string; size: number }[];
  most_linked: api.CodeGraphNode[];
  truncated: boolean;
}
interface Nodes extends Meta {
  nodes: api.CodeGraphNode[];
  links: { from: number; to: number; relation: string }[];
}
interface Paths extends Meta {
  nodes: api.CodeGraphNode[];
  from: number[];
  to: number[];
  routes: { nodes: number[]; links: { from: number; to: number; relation: string }[] }[];
}
interface NodeLinks extends Meta {
  node: api.CodeGraphNode;
  links: { node: api.CodeGraphNode; out: boolean }[];
  total: number;
}

interface GraphRepo {
  id: string;
  commit: string;
  /** Switches the repository's code graph on or off, as the system administrator. */
  setGraph: (on: boolean) => Promise<void>;
}

// A repository of the test's own, mirrored from the GitHub stub's graph.git (test/e2e/fixtures/git/make-fixture.sh:
// api/internal/codegraph/testdata/sample and four files more), with the switch still off. The graph is built by the
// worker's real graphify.
async function withCodeGraph(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  body: (repo: GraphRepo) => Promise<void>,
) {
  const name = `graph-${randomUUID().slice(0, 8)}`;
  const repo = await api.createNamespaceRepository(request, getAdminToken(), 'default', {
    url: `weaver-e2e/${name}`,
    name,
  });
  try {
    await api.assignProjectRepository(request, token, projectKey, repo.id);
    await expect.poll(() => api.mirrorStatus(request, getAdminToken(), repo.id), { timeout: 30_000 }).toBe('ok');
    const branches = await api.codeGet(request, token, repo.id, 'branches');
    expect(branches.status()).toBe(200);
    const commit = (await branches.json()).data.branches.find((b: { name: string }) => b.name === 'main').commit;
    await body({
      id: repo.id,
      commit,
      setGraph: async (on) => {
        await api.updateNamespaceRepository(request, getAdminToken(), 'default', repo.id, { code_graph: on });
      },
    });
  } finally {
    await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
  }
}

// What the graph route answers: its status, with the error key of a refusal, so that a poll that gives up says why.
async function answerOf(request: APIRequestContext, token: string, repoId: string): Promise<string> {
  const res = await api.codeGet(request, token, repoId, 'graph');
  if (res.status() === 200) return '200';
  return `${res.status()} ${(await res.json()).error?.error_key}`;
}

async function waitForGraph(request: APIRequestContext, token: string, repoId: string): Promise<Outline> {
  await expect.poll(() => answerOf(request, token, repoId), { timeout: 60_000, intervals: [1000] }).toBe('200');
  return api.codeGraphData<Outline>(request, token, repoId, 'graph');
}

const route = (path: string, query: Record<string, string>) => `${path}?${new URLSearchParams(query)}`;

test.describe('Code graph', () => {
  // The longest wait of a test, at most: 30 s for the mirror, 60 s for a build, and in the last test 60 s for the
  // build after it, 150 s in all.
  test.describe.configure({ timeout: 200_000 });

  test('the graph is off until an administrator turns it on', async ({ request, testUser, testProject }) => {
    await withCodeGraph(request, testUser.token, testProject.key, async ({ id, commit, setGraph }) => {
      expect(await answerOf(request, testUser.token, id)).toBe('409 code_graph_off');

      await setGraph(true);
      const graph = await waitForGraph(request, testUser.token, id);

      expect(graph).toMatchObject({ commit, head_commit: commit, behind: false, last_error: null, files: 10, files_read: 10 });
      expect(Date.parse(graph.built_at)).not.toBeNaN();
      const { files, functions, definitions, links, groups } = graph.counts;
      expect(files + functions + definitions, 'nodes').toBe(45);
      expect(links).toBe(70);
      expect(groups).toBe(7);
      expect(graph.groups).toHaveLength(7);
      expect(graph.groups[0]).toMatchObject({ name: 'OrderService', size: 13 });
      expect(graph.truncated).toBe(false);
    });
  });

  test('a question, a route and a group are answered', async ({ request, testUser, testProject }) => {
    await withCodeGraph(request, testUser.token, testProject.key, async ({ id, setGraph }) => {
      await setGraph(true);
      const outline = await waitForGraph(request, testUser.token, id);
      const get = <T>(path: string, query: Record<string, string>) =>
        api.codeGraphData<T>(request, testUser.token, id, route(path, query));
      const seen: api.CodeGraphNode[] = [...outline.most_linked];

      const search = await get<Nodes>('graph/search', { q: 'where is a discount applied?' });
      expect(search.nodes.slice(0, 2).map((n) => n.name)).toEqual(['OrderService.Place()', 'discount()']);
      seen.push(...search.nodes);

      const paths = await get<Paths>('graph/paths', { from: 'priceList', to: 'fetchOrders' });
      expect(paths.routes[0].nodes.map((place) => paths.nodes[place].name)).toEqual(['priceList()', 'fetchOrders()']);
      expect(paths.routes[0].links).toMatchObject([{ relation: 'calls' }]);
      seen.push(...paths.nodes);

      // The name with spaces, "#", brackets and "é" reaches the extractor, comes back as the node's path, is taken
      // as a name again, and reads the file from the mirror.
      const priceList = paths.nodes[paths.from[0]];
      const node = await get<NodeLinks>('graph/node', { id: priceList.id });
      expect(node.node).toMatchObject({ name: 'priceList()', path: PAGE, comment: 'Adds up what the shown orders cost.' });
      expect(node.total).toBeGreaterThan(0);
      seen.push(node.node, ...node.links.map((l) => l.node));
      const byPath = await get<Paths>('graph/paths', { from: `${PAGE}:priceList`, to: 'fetchOrders' });
      expect(byPath.from.map((place) => byPath.nodes[place].id)).toEqual([priceList.id]);
      const file = await api.codeGet(request, testUser.token, id, route('file', { path: priceList.path }));
      expect(file.status()).toBe(200);

      // The seven groups hold every node of the graph, so this sees each one.
      const members = new Set<string>();
      for (const group of outline.groups) {
        const answer = await get<Nodes>('graph/group', { name: group.id });
        expect(answer.nodes).toHaveLength(group.size);
        for (const n of answer.nodes) members.add(n.id);
        seen.push(...answer.nodes);
      }
      expect(members.size).toBe(45);
      expect(seen.map((n) => n.path).filter((p) => /^vendor\/|orders_test\.go|config\.yaml/.test(p))).toEqual([]);
    });
  });

  test('someone outside the project learns nothing', async ({ request, testUser, testProject }) => {
    const suffix = randomUUID().slice(0, 8);
    const email = `e2e-stranger-${suffix}@test.local`;
    const stranger = await api.createUser(request, getAdminToken(), email, `E2E Stranger ${suffix}`);
    try {
      // Same sign-in as the testUser fixture: change the temporary password first.
      const temp = await api.login(request, email, stranger.temporary_password);
      await api.changePassword(request, temp.token, stranger.temporary_password, 'E2eTestPass123!');
      const { token } = await api.login(request, email, 'E2eTestPass123!');

      await withCodeGraph(request, testUser.token, testProject.key, async ({ id, setGraph }) => {
        const paths = ['graph', 'graph/group?name=OrderService', 'graph/search?q=discount', 'graph/paths?from=main&to=Order', 'graph/node?id=x'];
        const bodies = async () => {
          const out: string[] = [];
          for (const path of paths) {
            const res = await api.codeGet(request, token, id, path);
            expect(res.status(), path).toBe(404);
            out.push(await res.text());
          }
          return out;
        };
        const before = await bodies();
        expect(JSON.parse(before[0]).error).toEqual({ code: 'NOT_FOUND', message: 'repository not found' });
        expect(new Set(before).size).toBe(1);

        await setGraph(true);
        await waitForGraph(request, testUser.token, id);
        expect(await bodies()).toEqual(before);
      });
    } finally {
      await api.deactivateUser(request, getAdminToken(), stranger.user.id).catch(() => {});
    }
  });

  test('turning it off deletes the graph', async ({ request, testUser, testProject }) => {
    await withCodeGraph(request, testUser.token, testProject.key, async ({ id, setGraph }) => {
      await setGraph(true);
      const first = await waitForGraph(request, testUser.token, id);

      await setGraph(false);
      expect(await answerOf(request, testUser.token, id)).toBe('409 code_graph_off');

      // While the switch is off no answer says whether the graph is there, so it goes on again to see.
      await setGraph(true);
      expect(await answerOf(request, testUser.token, id)).toBe('409 code_graph_not_ready');

      const second = await waitForGraph(request, testUser.token, id);
      expect(Date.parse(second.built_at)).toBeGreaterThan(Date.parse(first.built_at));
    });
  });
});

// --- The page ---

const ALL_GROUPS = 'Graph of all groups';
const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';
const SUMMARY = '45 functions, types and files in 7 groups, from 10 files, at ';

/**
 * The canvas's read-only test handle, `memoryGraph` on the element named after the drawing (`MemoryGraphTestHandle` in
 * web/src/components/repositories/memories/MemoryGraphCanvas.tsx; declared here because the spec doesn't import the
 * web app).
 */
interface GraphHandle {
  ready(): boolean;
  mountCount(): number;
  viewportPoint(name: string): { x: number; y: number } | null;
  cameraRatio(): number;
  focusedEntities(): string[];
}

const drawing = (page: Page, name: string) => page.getByRole('img', { name, exact: true });
const details = (page: Page) => page.getByRole('complementary', { name: 'Details', exact: true });
const find = (page: Page) => page.getByRole('combobox', { name: 'Find', exact: true });
const graphPage = (projectKey: string, repoId: string) => `/d/projects/${projectKey}/repositories/${repoId}/graph`;

/** What a method of the drawing's handle gives, once the drawing is laid out and its camera still. */
async function ask<K extends keyof GraphHandle>(page: Page, name: string, method: K, ...args: Parameters<GraphHandle[K]>) {
  const canvas = drawing(page, name);
  await expect
    .poll(() => canvas.evaluate((el) => (el as unknown as { memoryGraph?: GraphHandle }).memoryGraph?.ready() ?? false), { timeout: 20_000 })
    .toBe(true);
  return canvas.evaluate(
    (el, [m, a]) => {
      const handle = (el as unknown as { memoryGraph: Record<string, (...args: unknown[]) => unknown> }).memoryGraph;
      return handle[m as string](...(a as unknown[]));
    },
    [method, args] as const,
  ) as Promise<ReturnType<GraphHandle[K]>>;
}

/** Waits for a drawing that opened without a node: it fills its canvas, so the camera stands near 1. */
async function opened(page: Page, name: string) {
  await expect.poll(() => ask(page, name, 'cameraRatio'), `${name}: the camera`).toBeGreaterThanOrEqual(0.8);
  await expect.poll(() => ask(page, name, 'cameraRatio'), `${name}: the camera`).toBeLessThanOrEqual(1.1);
}

/** Waits until the camera has gone to a node. It can still be at rest before it sets off, so one look is not enough. */
async function closeUp(page: Page, name: string) {
  await expect.poll(() => ask(page, name, 'cameraRatio'), `${name}: the camera`).toBeLessThanOrEqual(0.3);
}

/** Clicks the dot called `dot`. */
async function clickDot(page: Page, name: string, dot: string) {
  await drawing(page, name).scrollIntoViewIfNeeded();
  const point = await ask(page, name, 'viewportPoint', dot);
  expect(point, `${dot} is not drawn`).not.toBeNull();
  const box = (await drawing(page, name).boundingBox())!;
  await page.mouse.click(box.x + point!.x, box.y + point!.y);
}

/** Whether a URL is one of the repository's graph routes ('' for the graph itself), and not the page, whose path ends the same. */
const isRoute = (url: URL, repoId: string, path: string) => url.pathname === `/api/v1/repositories/${repoId}/graph${path}`;

/** Answers one of the repository's graph routes in the API's place. */
async function answer(page: Page, repoId: string, path: '' | '/group' | '/node' | '/search', handler: (route: Route) => unknown) {
  await page.route((url) => isRoute(url, repoId, path), async (route) => {
    await handler(route);
  });
}
const data = (body: object) => (route: Route) => route.fulfill({ json: { data: body } });
const refusal = (key: string, message = 'said by the API') => (route: Route) =>
  route.fulfill({ status: 409, json: { error: { code: 'CONFLICT', error_key: key, message } } });

/** Counts the requests for one of the repository's graph routes. */
function requests(page: Page, repoId: string, path: string) {
  const seen: string[] = [];
  page.on('request', (req) => {
    const url = new URL(req.url());
    if (isRoute(url, repoId, path)) seen.push(url.search);
  });
  return seen;
}

const META: Meta = {
  commit: 'a'.repeat(40),
  built_at: '2026-12-30T10:12:00Z',
  head_commit: 'a'.repeat(40),
  behind: false,
  files: 3,
  files_read: 3,
  last_error: null,
};
const HEAD = 'b'.repeat(40);

/** An outline of `sizes.length` groups, group_0 on, each linked to the next. */
const outlineOf = (sizes: number[], more: object = {}) => ({
  ...META,
  counts: { files: 1, functions: sizes.reduce((a, b) => a + b, 0) - 1, definitions: 0, links: 9, guesses: 0, groups: sizes.length, relations: [] },
  groups: sizes.map((size, i) => ({ id: `group_${i}`, name: `group${i}()`, place: 'pkg', size, top: [] })),
  group_links: sizes.slice(1).map((_, i) => [i, i + 1, 2]),
  most_linked: [],
  truncated: false,
  ...more,
});
const nodeOf = (id: string, more: object = {}) => ({ id, name: `${id}()`, path: 'pkg/a.go', line: 3, kind: 'function', links: 1, ...more });

test.describe('Code graph page', () => {
  // As above: 30 s for the mirror and 60 s for a build, with room for the page.
  test.describe.configure({ timeout: 200_000 });

  test('the tab and the link show only when the switch is on', async ({ page, request, testUser, testProject }) => {
    await withCodeGraph(request, testUser.token, testProject.key, async ({ id, setGraph }) => {
      const base = `/d/projects/${testProject.key}/repositories`;
      const tabs = page.getByRole('navigation', { name: 'Repository sections' });
      const link = page.getByRole('main').getByRole('link', { name: 'Code graph', exact: true });

      await page.goto(base);
      await expect(page.getByRole('main').getByRole('link', { name: 'Memories', exact: true })).toBeVisible({ timeout: 15_000 });
      await expect(link).toHaveCount(0);
      await page.goto(`${base}/${id}/pull-requests`);
      await expect(tabs.getByRole('link', { name: 'Pull requests', exact: true })).toBeVisible();
      await expect(tabs.getByRole('link', { name: 'Code graph', exact: true })).toHaveCount(0);

      await setGraph(true);
      await page.goto(`${base}/${id}/pull-requests`);
      await expect(tabs.getByRole('link')).toHaveText(['Code', 'Memories', 'Pull requests', 'Code graph']);
      await page.goto(base);
      await link.click();
      await expect(page).toHaveURL(new RegExp(`/repositories/${id}/graph$`));
      await expect(tabs.getByRole('link', { name: 'Code graph', exact: true })).toHaveAttribute('aria-current', 'page');
    });
  });

  test('from the groups to the code', async ({ page, request, testUser, testProject }) => {
    await withCodeGraph(request, testUser.token, testProject.key, async ({ id, commit, setGraph }) => {
      await setGraph(true);
      await waitForGraph(request, testUser.token, id);
      await page.goto(graphPage(testProject.key, id));
      await expect(page.getByRole('status').filter({ hasText: SUMMARY })).toContainText(`at ${commit.slice(0, 7)} (`, { timeout: 15_000 });
      await expect(page.getByText('Tests, vendored code, build output and configuration files are left out.')).toBeVisible();
      await expect(details(page)).toHaveText('Click a group to see what is in it.');
      await opened(page, ALL_GROUPS);

      await clickDot(page, ALL_GROUPS, 'OrderService');
      await expect(details(page).getByRole('heading', { name: 'OrderService', exact: true })).toBeVisible();
      const members = details(page).getByRole('list', { name: '13 functions, types and files' });
      await expect(members.getByRole('listitem')).toHaveCount(13);
      // A place is a path and a line; a file has none.
      await expect(members.getByRole('link', { name: 'OrderService internal/service/orders.go:18', exact: true })).toBeVisible();
      await expect(members.getByRole('link', { name: 'main.go cmd/shop/main.go', exact: true })).toHaveCount(1);
      const linked = details(page).getByRole('list', { name: 'Linked groups' });
      await expect(linked.getByRole('listitem')).toHaveCount(3);
      await expect(linked.getByRole('listitem').first()).toHaveText('Orderinternal/service9');
      await expect.poll(() => ask(page, ALL_GROUPS, 'focusedEntities')).toContain('Order');

      await details(page).getByRole('link', { name: 'Show as graph', exact: true }).click();
      await expect(page).toHaveURL(/draw=1/);
      await opened(page, 'Graph of OrderService');
      await clickDot(page, 'Graph of OrderService', 'discount()');
      await expect(details(page)).toContainText('discount takes a tenth off a price in cents.');
      await expect(details(page).getByRole('list', { name: 'Linked from' }).getByRole('link', { name: 'OrderService.Place() calls · internal/service/orders.go:30' })).toBeVisible();
      await expect(details(page).getByRole('list', { name: 'Links to' })).toHaveCount(0);
      // A click in the drawing leaves the camera where it is.
      await opened(page, 'Graph of OrderService');

      await details(page).getByRole('link', { name: 'internal/service/orders.go:43', exact: true }).click();
      await expect(page).toHaveURL(/\/blob\/internal\/service\/orders\.go#L43$/);
      await expect(page.getByText('func discount(cents int) int {')).toBeInViewport();
      await page.goBack();
      await expect(details(page).getByRole('heading', { name: 'discount()', exact: true })).toBeVisible();
      await expect(drawing(page, 'Graph of OrderService')).toBeVisible();

      // Every click was an entry of its own: Back undoes the choice, then the drawing.
      await page.goBack();
      await expect(details(page).getByRole('heading', { name: 'OrderService', exact: true })).toBeVisible();
      await expect(details(page).getByRole('link', { name: 'All groups', exact: true })).toBeVisible();
      await page.goBack();
      await expect(drawing(page, ALL_GROUPS)).toBeVisible();
      await expect(details(page).getByRole('link', { name: 'Show as graph', exact: true })).toBeVisible();

      // From a function to one in another group: its row leads out of the drawing, into that group's.
      await page.goto(`${graphPage(testProject.key, id)}?group=service_orderservice&node=internal_service_orders_discount&draw=1`);
      await details(page).getByRole('link', { name: /^OrderService\.Place\(\)/ }).click();
      await expect(drawing(page, 'Graph of Order')).toBeVisible();
      await expect(details(page).getByRole('heading', { name: 'OrderService.Place()', exact: true })).toBeVisible();
      await details(page).getByRole('link', { name: 'All groups', exact: true }).click();
      await expect(page).toHaveURL(/\/graph\?group=service_order$/);
      await opened(page, ALL_GROUPS);
    });
  });

  test('Find opens a function in its group', async ({ page, request, testUser, testProject }) => {
    await withCodeGraph(request, testUser.token, testProject.key, async ({ id, setGraph }) => {
      await setGraph(true);
      await waitForGraph(request, testUser.token, id);
      const searches = requests(page, id, '/search');
      await page.goto(graphPage(testProject.key, id));
      await opened(page, ALL_GROUPS);

      await find(page).fill('price');
      const option = page.getByRole('option', { name: `priceList() ${PAGE}:4`, exact: true });
      await expect(page.getByRole('option').first()).toHaveAccessibleName(`price list #1 (é).ts ${PAGE}`);
      await option.click();
      const canvas = 'Graph of fetchOrders()';
      await closeUp(page, canvas);
      expect(await ask(page, canvas, 'focusedEntities')).toContain('priceList()');
      await expect(details(page).getByRole('heading', { name: 'priceList()', exact: true })).toBeVisible();
      await expect(details(page)).toContainText('Adds up what the shown orders cost.');

      // The name written into the field is no new question.
      await expect(find(page)).toHaveValue('priceList()');
      await page.waitForTimeout(600); // more than twice the field's pause
      expect(searches).toHaveLength(1);
      await expect(page.getByRole('option')).toHaveCount(0);

      // In the drawing already shown a click in the panel's list leaves the camera, and Find moves it.
      const mounts = await ask(page, canvas, 'mountCount');
      const before = await ask(page, canvas, 'viewportPoint', 'priceList()');
      await details(page).getByRole('list', { name: 'Links to' }).getByRole('link', { name: /^fetchOrders\(\)/ }).click();
      await expect(details(page).getByRole('heading', { name: 'fetchOrders()', exact: true })).toBeVisible();
      await expect.poll(() => ask(page, canvas, 'focusedEntities')).toContain('OrdersPage()');
      expect(await ask(page, canvas, 'viewportPoint', 'priceList()')).toEqual(before);
      await find(page).fill('OrderRow');
      await page.getByRole('option', { name: /^OrderRow\(\)/ }).click();
      await expect(details(page).getByRole('heading', { name: 'OrderRow()', exact: true })).toBeVisible();
      await expect
        .poll(async () => {
          const box = (await drawing(page, canvas).boundingBox())!;
          const at = (await ask(page, canvas, 'viewportPoint', 'OrderRow()'))!;
          return Math.hypot(at.x - box.width / 2, at.y - box.height / 2);
        })
        .toBeLessThan(5);
      expect(await ask(page, canvas, 'mountCount')).toBe(mounts);

      await page.goBack();
      await page.goBack();
      const code = details(page).getByRole('link', { name: `${PAGE}:4`, exact: true });
      await expect(code).toHaveAttribute('href', /\/blob\/web\/src\/pages\/price%20list%20%231%20\(%C3%A9\)\.ts#L4$/);
      await code.click();
      await expect(page.getByText('export async function priceList(): Promise<number> {')).toBeVisible({ timeout: 15_000 });
    });
  });

  test('Enter waits for the answer to what was typed', async ({ page, request, testUser, testProject }) => {
    await withCodeGraph(request, testUser.token, testProject.key, async ({ id, setGraph }) => {
      await setGraph(true);
      await waitForGraph(request, testUser.token, id);
      let release = () => {};
      const held = new Promise<void>((resolve) => (release = resolve));
      await answer(page, id, '/search', async (route) => {
        if (new URL(route.request().url()).searchParams.get('q') === 'price') await held;
        await route.continue();
      });
      await page.goto(graphPage(testProject.key, id));
      await find(page).fill('discount');
      await expect(page.getByRole('option')).toHaveCount(2);

      // At once, while the request has not even gone out, and again while its answer is on its way.
      const asked = page.waitForRequest((req) => new URL(req.url()).searchParams.get('q') === 'price');
      await find(page).fill('price');
      await find(page).press('Enter');
      await asked;
      await find(page).press('Enter');
      await expect(page.getByText('Nothing matches.')).toHaveCount(0);
      await expect(details(page)).toHaveText('Click a group to see what is in it.');
      expect(new URL(page.url()).search).toBe('');

      release();
      await expect(page.getByRole('option').first()).toHaveAccessibleName(`price list #1 (é).ts ${PAGE}`);
      await find(page).press('Enter');
      await expect(details(page).getByRole('heading', { name: 'price list #1 (é).ts', exact: true })).toBeVisible();

      await find(page).fill('zzzz');
      await expect(page.getByText('Nothing matches.')).toBeVisible();
      await find(page).fill('x'.repeat(501));
      await expect(page.getByText('Give a question or a name of at most 500 characters.')).toBeVisible();
    });
  });

  test('the wheel reaches the last result of Find', async ({ page, request, testUser, testProject }) => {
    await withCodeGraph(request, testUser.token, testProject.key, async ({ id }) => {
      const outline = outlineOf([10, 2]);
      const group = outline.groups[0];
      const nodes = Array.from({ length: 10 }, (_, i) => nodeOf(`f${i}`));
      await answer(page, id, '', data(outline));
      await answer(page, id, '/search', data({ ...META, nodes: nodes.map((n) => ({ ...n, group })) }));
      await answer(page, id, '/group', data({ ...META, group, nodes, links: [], linked_groups: [], truncated: false }));
      await answer(page, id, '/node', data({ ...META, node: { ...nodes[9], group }, links: [], total: 0 }));
      await page.goto(graphPage(testProject.key, id));
      await find(page).fill('f');
      await expect(page.getByRole('option')).toHaveCount(10);
      const list = page.getByRole('listbox', { name: 'Find', exact: true });
      const last = page.getByRole('option').last();
      expect(await list.evaluate((el) => el.scrollHeight - el.clientHeight), 'more than the list shows').toBeGreaterThan(100);
      await expect(last).not.toBeInViewport();

      // The row under the mouse is highlighted, and the list brings a highlighted row into view. Near the top of the
      // list that must not take back what the wheel did. The list is measured with the mouse on it: a highlight that
      // moves the window too would leave the mouse further down.
      await page.getByRole('option').first().hover();
      await page.waitForTimeout(300);
      const box = (await list.boundingBox())!;
      await page.mouse.move(box.x + box.width / 2, box.y + 30);
      const scrolled = () => page.evaluate(() => Math.round(window.scrollY));
      const before = await scrolled();
      const end = await page.evaluate(() => document.documentElement.scrollHeight - document.documentElement.clientHeight);
      for (let turn = 0; turn < 6; turn++) {
        await page.mouse.wheel(0, 100);
        await page.waitForTimeout(150); // the scroll, and the highlight it brings
      }
      expect(await list.evaluate((el) => el.scrollTop), 'how far the list has scrolled').toBeGreaterThan(100);
      await expect(last).toBeInViewport({ ratio: 0.99 });
      await page.waitForTimeout(500);
      await expect(last, 'while the mouse rests').toBeInViewport({ ratio: 0.99 });

      // The turns went past the end of the list, which keeps them: the page could have scrolled under it, and didn't.
      expect(end - before, 'how far the page could scroll').toBeGreaterThan(50);
      expect(await scrolled(), 'where the page is').toBe(before);

      await last.click();
      await expect(details(page).getByRole('heading', { name: 'f9()', exact: true })).toBeVisible();
    });
  });

  test('a shared address opens the same view', async ({ page, request, testUser, testProject }) => {
    await withCodeGraph(request, testUser.token, testProject.key, async ({ id, setGraph }) => {
      await setGraph(true);
      await waitForGraph(request, testUser.token, id);
      const root = graphPage(testProject.key, id);

      // Its group is not the node's own, as after a build that grouped the code otherwise.
      await page.goto(`${root}?group=service_order&node=internal_service_orders_discount&draw=1`);
      for (let visit = 0; visit < 2; visit++) {
        await expect(details(page).getByRole('heading', { name: 'discount()', exact: true })).toBeVisible({ timeout: 15_000 });
        await closeUp(page, 'Graph of OrderService');
        expect(await ask(page, 'Graph of OrderService', 'focusedEntities')).toContain('discount()');
        if (visit === 0) await page.reload();
      }

      const outlines = requests(page, id, '');
      const gone = page.getByRole('status').filter({ hasText: 'The newest graph no longer has what this link points at, so here are all its groups.' });
      for (const query of ['?group=nothing_here&draw=1', '?group=service_order&node=nothing_here&draw=1']) {
        outlines.length = 0;
        await page.goto(root + query);
        await expect(gone, query).toBeVisible({ timeout: 15_000 });
        await opened(page, ALL_GROUPS);
        await expect(details(page)).toHaveText('Click a group to see what is in it.');
        // "All its groups" are the newest graph's: the page asked for them once more, and once only.
        await page.waitForTimeout(1000);
        expect(outlines, query).toHaveLength(2);
      }
      await clickDot(page, ALL_GROUPS, 'EmailSender');
      await expect(details(page).getByRole('heading', { name: 'EmailSender', exact: true })).toBeVisible();
      await expect(gone).toHaveCount(0);
    });
  });

  test('a graph built while the page is open replaces the one it shows', async ({ page, request, testUser, testProject }) => {
    await withCodeGraph(request, testUser.token, testProject.key, async ({ id, setGraph }) => {
      await setGraph(true);
      await waitForGraph(request, testUser.token, id);
      let asked = 0;
      await answer(page, id, '', async (route) => {
        asked += 1;
        const response = await route.fetch();
        const json = await response.json();
        if (asked === 1) Object.assign(json.data, { built_at: '2020-01-01T00:00:00Z', files: 9, files_read: 9 });
        await route.fulfill({ response, json });
      });
      await page.goto(graphPage(testProject.key, id));
      await expect(page.getByText('45 functions, types and files in 7 groups, from 9 files')).toBeVisible({ timeout: 15_000 });
      const mounts = await ask(page, ALL_GROUPS, 'mountCount');
      await clickDot(page, ALL_GROUPS, 'OrderService');
      await expect(page.getByText(SUMMARY)).toBeVisible();
      await expect(details(page).getByRole('list', { name: '13 functions, types and files' })).toBeVisible();
      await page.waitForTimeout(1000);
      expect(asked).toBe(2);
      expect(await ask(page, ALL_GROUPS, 'mountCount')).toBe(mounts);
    });
  });

  // The address names group_0, where the node `a` was; the newest graph has it in group_1 and no group_0 any more.
  const NEW = '2026-12-31T08:00:00Z';
  const oldAddress = '?group=group_0&node=a&draw=1';
  const [oldGroup, newGroup] = outlineOf([2, 2]).groups;
  const groupAnswer = (group: object) =>
    data({ ...META, built_at: NEW, group, nodes: [nodeOf('a'), nodeOf('b')], links: [], linked_groups: [], truncated: false });
  const nodeAnswer = (group: object, builtAt: string) =>
    data({ ...META, built_at: builtAt, node: { ...nodeOf('a'), group }, links: [], total: 0 });
  const missing = refusal('code_graph_name_not_found');
  const named = (route: Route) => new URL(route.request().url()).searchParams.get('name');
  const theNode = (page: Page) => details(page).getByRole('heading', { name: 'a()', exact: true });

  /** With the group refused and the node on its way the page only waits; `release` lets the node come. */
  async function waitsForNode(page: Page, repoId: string, open: () => Promise<unknown>, release: () => void) {
    const refused = page.waitForResponse((res) => isRoute(new URL(res.url()), repoId, '/group') && res.status() === 409);
    await open();
    await refused;
    await page.waitForTimeout(1000); // time for a wrong answer to show
    const gone = page.getByText('The newest graph no longer has what this link points at');
    await expect(gone).toHaveCount(0);
    await expect(page.getByRole('main').getByRole('alert')).toHaveCount(0);
    release();
    await expect(drawing(page, 'Graph of group1()')).toBeVisible();
    await expect(theNode(page)).toBeVisible();
    await expect(details(page).getByRole('link', { name: 'group1() pkg' })).toBeVisible();
    await expect(gone).toHaveCount(0);
  }

  test('a new graph that has the node in another group shows it there', async ({ page, request, testUser, testProject }) => {
    await withCodeGraph(request, testUser.token, testProject.key, async ({ id }) => {
      let outlines = 0;
      await answer(page, id, '', (route) => data(outlineOf([2, 2], { built_at: outlines++ === 0 ? META.built_at : NEW }))(route));
      let release = () => {};
      const held = new Promise<void>((resolve) => (release = resolve));
      let nodes = 0;
      await answer(page, id, '/node', async (route) => {
        if (nodes++ === 0) return nodeAnswer(oldGroup, META.built_at)(route);
        await held;
        return nodeAnswer(newGroup, NEW)(route);
      });
      let seen = () => {};
      const nodeSeen = new Promise<void>((resolve) => (seen = resolve));
      let olds = 0;
      await answer(page, id, '/group', async (route) => {
        if (named(route) === newGroup.id) return groupAnswer(newGroup)(route);
        if (olds++ > 0) return missing(route);
        // The first sign of the new graph, once the old one's node is on the page.
        await nodeSeen;
        return groupAnswer(oldGroup)(route);
      });
      await waitsForNode(page, id, async () => {
        await page.goto(graphPage(testProject.key, id) + oldAddress);
        await expect(theNode(page)).toBeVisible({ timeout: 15_000 });
        seen();
      }, release);
    });
  });

  test('an address with a wrong group beside a right node opens the node', async ({ page, request, testUser, testProject }) => {
    await withCodeGraph(request, testUser.token, testProject.key, async ({ id }) => {
      await answer(page, id, '', data(outlineOf([2, 2], { built_at: NEW })));
      let release = () => {};
      const held = new Promise<void>((resolve) => (release = resolve));
      await answer(page, id, '/node', async (route) => {
        await held;
        return nodeAnswer(newGroup, NEW)(route);
      });
      await answer(page, id, '/group', (route) => (named(route) === newGroup.id ? groupAnswer(newGroup) : missing)(route));
      await waitsForNode(page, id, () => page.goto(graphPage(testProject.key, id) + oldAddress), release);
    });
  });

  test('a graph that cannot be reached offers Retry', async ({ page, request, testUser, testProject }) => {
    await withCodeGraph(request, testUser.token, testProject.key, async ({ id }) => {
      let next: (route: Route) => unknown = (route) => route.fulfill({ status: 500, body: 'not from the API' });
      const asked = requests(page, id, '');
      await answer(page, id, '', (route) => next(route));
      await page.goto(graphPage(testProject.key, id));
      const retry = page.getByRole('main').getByRole('button', { name: 'Retry', exact: true });
      await expect(retry).toBeVisible({ timeout: 15_000 });
      const failed = page.getByRole('main').getByText("Couldn't load the code graph", { exact: true });
      await expect(failed).toBeVisible();
      expect(asked).toHaveLength(2);
      next = data(outlineOf([3, 2]));
      await retry.click();
      await expect(drawing(page, ALL_GROUPS)).toBeVisible();
      await expect(failed).toHaveCount(0);
    });
  });

  test('a link in the panel takes the focus to the panel it opens', async ({ page, request, testUser, testProject }) => {
    await withCodeGraph(request, testUser.token, testProject.key, async ({ id }) => {
      const outline = outlineOf([30, 2]);
      const group = outline.groups[0];
      const names = Array.from({ length: 30 }, (_, i) => `f${i}`);
      await answer(page, id, '', data(outline));
      await answer(page, id, '/group', data({
        ...META, group, nodes: names.map((n) => nodeOf(n)), links: [{ from: 0, to: 1, relation: 'calls', guess: false }],
        linked_groups: [], truncated: false,
      }));
      let held = Promise.resolve();
      let release = () => {};
      const hold = () => (held = new Promise<void>((resolve) => (release = resolve)));
      await answer(page, id, '/node', async (route) => {
        await held;
        const asked = new URL(route.request().url()).searchParams.get('id')!;
        const others = names.filter((n) => n !== asked).slice(0, 20);
        await data({
          ...META, node: { ...nodeOf(asked), group }, total: others.length,
          links: others.map((n) => ({ node: { ...nodeOf(n), group }, relation: 'calls', guess: false, out: true })),
        })(route);
      });
      const heading = (name: string) => details(page).getByRole('heading', { name, exact: true });
      const row = (name: string) => details(page).getByRole('link', { name: new RegExp(`^${name}\\(\\)`) });

      // A first load moves no focus.
      await page.goto(`${graphPage(testProject.key, id)}?group=group_0&draw=1`);
      await expect(heading('group0()')).toBeVisible({ timeout: 15_000 });
      // A node chosen before the drawing is there would be where its camera opens, with the other dots out of sight.
      await opened(page, 'Graph of group0()');
      await expect(heading('group0()')).not.toBeFocused();

      // From the keyboard, with the answer still on its way when the row has gone.
      hold();
      await row('f3').press('Enter');
      await expect(row('f3')).toHaveCount(0);
      release();
      await expect(heading('f3()')).toBeFocused();
      await page.keyboard.press('Tab');
      await expect(details(page).getByRole('link', { name: 'pkg/a.go:3', exact: true })).toBeFocused();
      await row('f4').press('Enter');
      await expect(heading('f4()')).toBeFocused();

      // Back, and a click in the drawing, leave the focus alone.
      await page.goBack();
      await expect(heading('f3()')).toBeVisible();
      await expect(heading('f3()')).not.toBeFocused();
      await clickDot(page, 'Graph of group0()', 'f1()');
      await expect(heading('f1()')).toBeVisible();
      await expect(heading('f1()')).not.toBeFocused();

      // So does an answer that comes when the reader has gone on to Find.
      hold();
      await row('f7').press('Enter');
      await expect(row('f7')).toHaveCount(0);
      await find(page).focus();
      release();
      await expect(heading('f7()')).toBeVisible();
      await expect(find(page)).toBeFocused();
    });
  });

  test('on a phone the title row does not cover the heading that takes the focus', async ({ page, request, testUser, testProject }) => {
    await page.setViewportSize({ width: 390, height: 660 });
    await withCodeGraph(request, testUser.token, testProject.key, async ({ id }) => {
      const outline = outlineOf([30, 2]);
      const group = outline.groups[0];
      const names = Array.from({ length: 30 }, (_, i) => `f${i}`);
      await answer(page, id, '', data(outline));
      await answer(page, id, '/group', data({
        ...META, group, nodes: names.map((n) => nodeOf(n)), links: [], linked_groups: [], truncated: false,
      }));
      await answer(page, id, '/node', async (route) => {
        const asked = new URL(route.request().url()).searchParams.get('id')!;
        const others = names.filter((n) => n !== asked).slice(0, 20);
        await data({
          ...META, node: { ...nodeOf(asked), group }, total: others.length,
          links: others.map((n) => ({ node: { ...nodeOf(n), group }, relation: 'calls', guess: false, out: true })),
        })(route);
      });
      const heading = (name: string) => details(page).getByRole('heading', { name, exact: true });
      const row = (name: string) => details(page).getByRole('link', { name: new RegExp(`^${name}\\(\\)`) });
      const top = (name: string) => heading(name).evaluate((el) => el.getBoundingClientRect().top);
      const titleRowEnd = () => page.locator('.sticky-page-header').first().evaluate((el) => el.getBoundingClientRect().bottom);
      /** Follows a link of `from`'s panel from the keyboard, with the heading of that panel at `y` in the window. */
      const follow = async (from: string, to: string, y: number) => {
        await row(to).focus();
        await heading(`${from}()`).evaluate((el, at) => window.scrollBy(0, el.getBoundingClientRect().top - at), y);
        expect(await top(`${from}()`)).toBeCloseTo(y, 0);
        const scrolled = await page.evaluate(() => window.scrollY);
        await page.keyboard.press('Enter');
        await expect(heading(`${to}()`)).toBeFocused();
        return (await page.evaluate(() => window.scrollY)) - scrolled;
      };

      // Both nodes are answered once, so that from here on one panel takes the other's place at once and nothing but
      // the focus can move the page.
      await page.goto(`${graphPage(testProject.key, id)}?group=group_0&node=f1`);
      await expect(heading('f1()')).toBeVisible({ timeout: 15_000 });
      await row('f3').press('Enter');
      await expect(heading('f3()')).toBeFocused();
      await row('f1').press('Enter');
      await expect(heading('f1()')).toBeFocused();

      // Where the title row, pinned, lies over it.
      await follow('f1', 'f3', 120);
      const end = await titleRowEnd();
      expect(end, 'the title row reaches below where the heading was').toBeGreaterThan(150);
      expect(await top('f3()'), 'the heading lies below the title row').toBeGreaterThanOrEqual(end - 1);

      // In full view, which moves nothing.
      expect(await follow('f3', 'f1', end + 40), 'the page moved by').toBe(0);
      expect(await top('f1()')).toBeCloseTo(end + 40, 0);
    });
  });

  test('what the page says when there is no graph', async ({ page, request, testUser, testProject }) => {
    await withCodeGraph(request, testUser.token, testProject.key, async ({ id }) => {
      await page.goto(graphPage(testProject.key, id));
      await expect(page.getByRole('status').getByText('The code graph is off for this repository. A system administrator can turn it on.')).toBeVisible({ timeout: 15_000 });
      await expect(find(page)).toHaveCount(0);

      // The next answer of the graph's route; each visit asks for it anew.
      let next: (route: Route) => unknown = refusal('code_graph_timeout');
      await answer(page, id, '', (route) => next(route));
      await page.reload();
      await expect(page.getByText('Building the code graph took too long.')).toBeVisible();
      await expect(page.getByText('Weaver tries again by itself.')).toBeVisible();

      next = data({ ...outlineOf([]), counts: { files: 0, functions: 0, definitions: 0, links: 0, guesses: 0, groups: 0, relations: [] } });
      await page.reload();
      await expect(page.getByText('There is no code to map in this repository.')).toBeVisible();
      await expect(page.getByText('Tests, vendored code, build output and configuration files are left out.')).toBeVisible();
      await expect(page.getByRole('img', { name: ALL_GROUPS })).toHaveCount(0);

      const behind = { head_commit: HEAD, behind: true };
      next = data(outlineOf([3, 2], behind));
      await page.reload();
      await expect(page.getByText('The default branch is at bbbbbbb. A new graph is on its way.', { exact: true })).toBeVisible();
      await expect(drawing(page, ALL_GROUPS)).toBeVisible();

      const failed = 'The default branch is at bbbbbbb, and building a new graph failed.';
      next = data(outlineOf([3, 2], { ...behind, last_error: { error_key: 'code_graph_extract_failed', message: 'not this one' } }));
      await page.reload();
      await expect(page.getByText(`${failed} Weaver could not build the code graph. The worker's log has the reason.`, { exact: true })).toBeVisible();
      // A failure that this page has no text for, from a newer API.
      next = data(outlineOf([3, 2], { ...behind, last_error: { error_key: 'code_graph_unheard_of', message: 'Something newer failed.' } }));
      await page.reload();
      await expect(page.getByText(`${failed} Something newer failed.`, { exact: true })).toBeVisible();

      next = refusal('code_graph_not_ready');
      await page.reload();
      const building = page.getByRole('status').getByText('The code graph is being built.', { exact: true });
      await expect(building).toBeVisible();
      // The page asks again by itself, every 15 seconds, and a lost connection on the way doesn't stop it.
      let lost = 2; // a request and its one retry
      next = (route) => (lost-- > 0 ? route.abort() : data(outlineOf([3, 2]))(route));
      await expect(drawing(page, ALL_GROUPS)).toBeVisible({ timeout: 60_000 });
      await expect(page.getByText('5 functions, types and files in 2 groups, from 3 files')).toBeVisible();
      await expect(building).toHaveCount(0);
    });
  });

  test('the page says what it leaves out', async ({ page, request, testUser, testProject }) => {
    await withCodeGraph(request, testUser.token, testProject.key, async ({ id }) => {
      // 151 groups, one of them with fewer than ten members, all linked to the first.
      const sizes = [...Array.from({ length: 150 }, () => 10), 9];
      const outline = outlineOf(sizes, { files: 5, truncated: true });
      outline.counts.groups = 2100;
      outline.group_links = [...outline.group_links, [0, 5, 1], [0, 6, 1], [0, 7, 1], [0, 8, 1]];
      await answer(page, id, '', data(outline));
      const other = { ...META, group: { ...outline.groups[1], size: 1 }, nodes: [nodeOf('c')], links: [], linked_groups: [], truncated: true };
      await answer(page, id, '/group', (route) => (route.request().url().includes('group_1') ? data(other) : data({
        ...META,
        group: { ...outline.groups[0], size: 1200 },
        nodes: [nodeOf('a'), nodeOf('b')],
        links: [{ from: 0, to: 1, relation: 'dispatches_to', guess: true }],
        linked_groups: [],
        truncated: true,
      }))(route));
      await answer(page, id, '/node', data({
        ...META,
        node: { ...nodeOf('a'), group: outline.groups[0] },
        links: [
          { node: { ...nodeOf('b'), group: outline.groups[0] }, relation: 'dispatches_to', guess: true, out: true },
          { node: { ...nodeOf('c'), group: outline.groups[1] }, relation: 'calls', guess: false, out: true },
        ],
        total: 260,
      }));
      await page.goto(graphPage(testProject.key, id));
      await expect(
        page.getByText('Only the 151 largest groups are shown. 1 group of fewer than ten is not drawn. Each group shows its three strongest links.', { exact: true }),
      ).toBeVisible({ timeout: 15_000 });
      await expect(page.getByText('2 files are missing: over 1 MB, or nothing graphify reads.')).toBeVisible();
      expect(await ask(page, ALL_GROUPS, 'viewportPoint', 'group149()')).not.toBeNull();
      expect(await ask(page, ALL_GROUPS, 'viewportPoint', 'group150()')).toBeNull();

      await page.goto(`${graphPage(testProject.key, id)}?group=group_0`);
      await expect(details(page).getByRole('list', { name: '1,200 functions, types and files' })).toBeVisible();
      await expect(details(page).getByText('Only the 2 most linked are shown.')).toBeVisible();
      await expect(details(page).getByText('Not every link is shown.')).toHaveCount(0);
      await details(page).getByRole('link', { name: /^a\(\)/ }).click();
      await expect(details(page).getByText('258 more links are not listed.')).toBeVisible();
      const row = details(page).getByRole('listitem').filter({ has: page.getByRole('link', { name: 'b() dispatches to · pkg/a.go:3' }) });
      await row.getByText('guess', { exact: true }).hover();
      await expect(page.getByRole('tooltip')).toHaveText('graphify matched the names here, not a resolved reference.');
      await expect(details(page).getByText('guess', { exact: true })).toHaveCount(1);
      await expect(details(page).getByRole('heading', { name: 'Group', exact: true })).toBeVisible();

      // Every member is there, and only links were cut.
      await page.goto(`${graphPage(testProject.key, id)}?group=group_1`);
      await expect(details(page).getByRole('list', { name: '1 function, type or file' })).toBeVisible();
      await expect(details(page).getByText('Not every link is shown.')).toHaveCount(1);
      await expect(details(page).getByText('most linked')).toHaveCount(0);
    });
  });

  test('names and comments are plain text', async ({ page, request, testUser, testProject }) => {
    await withCodeGraph(request, testUser.token, testProject.key, async ({ id }) => {
      const image = '<img src=x onerror="window.ran = true">';
      const comment = `${image} and [a](javascript:window.ran=true) and **bold**`;
      const outline = outlineOf([2, 1]);
      const group = { ...outline.groups[0], id: 'constructor', name: `constructor${image}`, place: `pkg/${image}` };
      outline.groups[0] = group;
      const node = { ...nodeOf('constructor'), name: `__proto__ [name](javascript:window.ran=true)`, path: `pkg/${image}.ts`, group };
      await answer(page, id, '', data(outline));
      await answer(page, id, '/group', data({
        ...META, group, nodes: [node, nodeOf('discount')], links: [{ from: 0, to: 1, relation: 'calls', guess: false }],
        linked_groups: [{ ...outline.groups[1], name: image, links: 2 }], truncated: false,
      }));
      await answer(page, id, '/node', data({ ...META, node: { ...node, comment }, links: [{ node, relation: image, guess: true, out: true }], total: 1 }));
      await answer(page, id, '/search', data({ ...META, nodes: [{ ...node, comment }], links: [], matched: 1, unknown: [] }));

      await page.goto(graphPage(testProject.key, id));
      await find(page).fill('name');
      await page.getByRole('option').click();
      await expect(page).toHaveURL(/group=constructor&node=constructor&draw=1$/);
      await expect(details(page).getByText(comment, { exact: true })).toBeVisible();
      await expect(details(page).getByRole('heading', { name: node.name, exact: true })).toBeVisible();
      await expect(details(page).getByRole('link', { name: `pkg/${image}.ts:3`, exact: true })).toBeVisible();
      expect(await ask(page, `Graph of ${group.name}`, 'focusedEntities')).toEqual([node.name, 'discount()'].sort());
      await page.getByRole('link', { name: 'All groups', exact: true }).click();
      await expect(details(page).getByText(`pkg/${image}`, { exact: true })).toBeVisible();
      await expect(details(page).getByRole('list', { name: 'Linked groups' })).toContainText(image);

      await expect(page.getByRole('main').locator('img[src="x"], a[href^="javascript"], strong')).toHaveCount(0);
      expect(await page.evaluate(() => (window as unknown as { ran?: boolean }).ran)).toBeUndefined();
    });
  });

  test('a canvas that fails to load offers Retry', async ({ page, request, testUser, testProject }) => {
    // Only a build has the chunk under this name; the Vite dev server serves the module itself.
    test.skip(BASE_URL.includes('localhost'), 'needs a built web app');
    await withCodeGraph(request, testUser.token, testProject.key, async ({ id }) => {
      await answer(page, id, '', data(outlineOf([3, 2])));
      const chunk = '**/assets/MemoryGraphCanvas-*.js';
      await page.route(chunk, (route) => route.abort());
      await page.goto(graphPage(testProject.key, id));
      const failed = page.getByRole('alert').filter({ hasText: "Couldn't load the code graph" });
      await expect(failed).toBeVisible({ timeout: 15_000 });
      await expect(page.getByText('5 functions, types and files in 2 groups')).toBeVisible();
      await page.unroute(chunk);
      await failed.getByRole('button', { name: 'Retry', exact: true }).click();
      await expect(drawing(page, ALL_GROUPS)).toBeVisible();
      await expect(failed).toHaveCount(0);
    });
  });
});
