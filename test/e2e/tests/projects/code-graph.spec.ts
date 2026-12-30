import { test, expect, getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';
import { randomUUID } from 'crypto';

type APIRequestContext = import('@playwright/test').APIRequestContext;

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
  // The longest wait of a test, at most: 30 s for the mirror, 60 s for a build, and in the last test 30 s for
  // the deletion and 60 s for the build after it, 180 s in all.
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

      // The worker deletes the graph at its next look (every 2 s here), and no answer says that it has while the
      // switch is off. So the switch goes on to see, and off again while the old graph is still answered.
      await expect
        .poll(
          async () => {
            await setGraph(true);
            const res = await api.codeGet(request, testUser.token, id, 'graph');
            if (res.status() === 200 && (await res.json()).data.built_at === first.built_at) {
              await setGraph(false);
              return 'still there';
            }
            return 'deleted';
          },
          { timeout: 30_000, intervals: [3000] },
        )
        .toBe('deleted');

      const second = await waitForGraph(request, testUser.token, id);
      expect(Date.parse(second.built_at)).toBeGreaterThan(Date.parse(first.built_at));
    });
  });
});
