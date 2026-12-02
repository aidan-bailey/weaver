import { randomUUID } from 'crypto';
import type { APIRequestContext } from '@playwright/test';
import { test, expect, getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';

// Proves the blocking queries against the real API and Postgres: no Go test
// reaches the SQL behind blocker_summary, the dependency filter, the cycle
// check or the sub-item rollup.

type Item = { id: string; item_number: number; display_id: string };
type Category = 'todo' | 'in_progress' | 'done' | 'cancelled';

interface Workflow {
  categoryOf: Map<string, string>;
  next: Map<string, string[]>;
}

/** Loads the Task Workflow, which task items use, as a status graph. */
async function loadTaskWorkflow(request: APIRequestContext, token: string, projectKey: string): Promise<Workflow> {
  const workflows = await api.listProjectWorkflows(request, token, projectKey);
  const wf = workflows.find((w) => w.name === 'Task Workflow') ?? workflows.find((w) => w.is_default) ?? workflows[0];
  const detail = await api.getWorkflow(request, getAdminToken(), wf.id);
  const categoryOf = new Map(detail.statuses.map((s) => [s.name, s.category]));
  const next = new Map<string, string[]>();
  for (const t of detail.transitions) {
    next.set(t.from_status, [...(next.get(t.from_status) ?? []), t.to_status]);
  }
  return { categoryOf, next };
}

/** The shortest chain of allowed transitions from `from` to a status in `category`. */
function pathTo(wf: Workflow, from: string, category: Category): string[] {
  const prev = new Map<string, string | null>([[from, null]]);
  const queue = [from];
  while (queue.length > 0) {
    const cur = queue.shift()!;
    if (cur !== from && wf.categoryOf.get(cur) === category) {
      const path: string[] = [];
      for (let s: string | null = cur; s !== null && s !== from; s = prev.get(s) ?? null) path.unshift(s);
      return path;
    }
    for (const n of wf.next.get(cur) ?? []) {
      if (!prev.has(n)) {
        prev.set(n, cur);
        queue.push(n);
      }
    }
  }
  throw new Error(`no transition path from ${from} to a ${category} status`);
}

class Graph {
  private wf?: Workflow;

  constructor(
    private request: APIRequestContext,
    private token: string,
    readonly projectKey: string,
  ) {}

  async item(title: string, projectKey = this.projectKey): Promise<Item & { projectKey: string }> {
    const it = await api.createWorkItem(this.request, this.token, projectKey, { title, type: 'task' });
    return { ...it, projectKey };
  }

  async link(source: Item & { projectKey?: string }, type: 'blocks' | 'blocked_by', target: Item) {
    await api.createRelation(this.request, this.token, source.projectKey ?? this.projectKey, source.item_number, {
      target_display_id: target.display_id,
      relation_type: type,
    });
  }

  tryLink(source: Item, type: 'blocks' | 'blocked_by', target: Item) {
    return api.tryCreateRelation(this.request, this.token, this.projectKey, source.item_number, {
      target_display_id: target.display_id,
      relation_type: type,
    });
  }

  /** Walks `item` through allowed transitions to a status in `category`. */
  async moveTo(item: Item, category: Category) {
    this.wf ??= await loadTaskWorkflow(this.request, this.token, this.projectKey);
    const current = await this.get(item);
    for (const status of pathTo(this.wf, current.status, category)) {
      await api.updateWorkItem(this.request, this.token, this.projectKey, item.item_number, { status });
    }
  }

  get(item: Item & { projectKey?: string }) {
    return api.getWorkItem(this.request, this.token, item.projectKey ?? this.projectKey, item.item_number);
  }

  async openBlockers(item: Item & { projectKey?: string }): Promise<number> {
    return (await this.get(item)).blocker_summary.open;
  }

  async filtered(dependency: 'blocked' | 'ready'): Promise<string[]> {
    const res = await api.listWorkItems(this.request, this.token, this.projectKey, { dependency, limit: '100' });
    return res.data.map((i) => i.display_id).sort();
  }
}

const ids = (...items: Item[]) => items.map((i) => i.display_id).sort();

test.describe('Blocking dependencies against the real API', () => {
  test('blocked_by counts the same as blocks', async ({ request, testUser, testProject }) => {
    const g = new Graph(request, testUser.token, testProject.key);
    const [a, b, c, d] = [await g.item('A'), await g.item('B'), await g.item('C'), await g.item('D')];
    await g.link(a, 'blocks', b);
    await g.link(c, 'blocked_by', d);

    expect(await g.openBlockers(b)).toBe(1);
    expect(await g.openBlockers(c)).toBe(1);
    expect(await g.openBlockers(a)).toBe(0);
    expect(await g.openBlockers(d)).toBe(0);
    expect(await g.filtered('blocked')).toEqual(ids(b, c));
  });

  test('ready means todo and unblocked', async ({ request, testUser, testProject }) => {
    const g = new Graph(request, testUser.token, testProject.key);
    const [a, b, c, d, e] = [await g.item('A'), await g.item('B'), await g.item('C'), await g.item('D'), await g.item('E')];
    await g.link(a, 'blocks', b);
    await g.link(c, 'blocked_by', d);
    await g.moveTo(e, 'in_progress');

    expect(await g.filtered('ready')).toEqual(ids(a, d));
  });

  test('closing a blocker unblocks; reopening re-blocks', async ({ request, testUser, testProject }) => {
    const g = new Graph(request, testUser.token, testProject.key);
    const [a, b] = [await g.item('A'), await g.item('B')];
    await g.link(a, 'blocks', b);

    await g.moveTo(a, 'done');
    expect(await g.openBlockers(b)).toBe(0);
    expect(await g.filtered('ready')).toContain(b.display_id);

    await g.moveTo(a, 'todo');
    expect(await g.openBlockers(b)).toBe(1);
    expect(await g.filtered('ready')).not.toContain(b.display_id);
    expect(await g.filtered('blocked')).toEqual(ids(b));
  });

  test('a done item is never blocked', async ({ request, testUser, testProject }) => {
    const g = new Graph(request, testUser.token, testProject.key);
    const [a, b] = [await g.item('A'), await g.item('B')];
    await g.link(a, 'blocks', b);

    await g.moveTo(b, 'done');
    expect(await g.openBlockers(b)).toBe(0);
    expect(await g.filtered('blocked')).toEqual([]);
  });

  test('cancelled blocker unblocks', async ({ request, testUser, testProject }) => {
    const g = new Graph(request, testUser.token, testProject.key);
    const [a, b] = [await g.item('A'), await g.item('B')];
    await g.link(a, 'blocks', b);

    await g.moveTo(a, 'cancelled');
    expect(await g.openBlockers(b)).toBe(0);
    expect(await g.filtered('ready')).toContain(b.display_id);
  });

  test('deleted blocker unblocks', async ({ request, testUser, testProject }) => {
    const g = new Graph(request, testUser.token, testProject.key);
    const [a, b] = [await g.item('A'), await g.item('B')];
    await g.link(a, 'blocks', b);

    await api.deleteWorkItem(request, testUser.token, testProject.key, a.item_number);
    expect(await g.openBlockers(b)).toBe(0);
    expect(await g.filtered('ready')).toContain(b.display_id);
    expect(await g.filtered('blocked')).toEqual([]);
  });

  test('deleted blockers leave the relation list', async ({ request, testUser, testProject }) => {
    const g = new Graph(request, testUser.token, testProject.key);
    const otherKey = `G${randomUUID().slice(0, 4).toUpperCase()}`;
    await api.createProject(request, testUser.token, otherKey, `E2E Doomed ${otherKey}`);
    const [a, b, keep] = [await g.item('A'), await g.item('B'), await g.item('Keep')];
    const elsewhere = await g.item('In a deleted project', otherKey);
    await g.link(a, 'blocks', b);
    await g.link(b, 'blocked_by', elsewhere);
    await g.link(keep, 'blocks', b);

    await api.deleteWorkItem(request, testUser.token, testProject.key, a.item_number);
    await api.deleteProject(request, testUser.token, otherKey);

    const rels = await api.listRelations(request, testUser.token, testProject.key, b.item_number);
    const others = rels.map((r) => (r.source_display_id === b.display_id ? r.target_display_id : r.source_display_id));
    expect(others).toEqual([keep.display_id]);
  });

  test('cycle across spellings is rejected', async ({ request, testUser, testProject }) => {
    const g = new Graph(request, testUser.token, testProject.key);
    const [a, b, f] = [await g.item('A'), await g.item('B'), await g.item('F')];
    await g.link(a, 'blocks', b);

    // The same edge spelled the other way is a duplicate.
    const dup = await g.tryLink(b, 'blocked_by', a);
    expect(dup.status).toBe(409);
    expect(dup.body.error.error_key).toBe('relation_already_exists');

    // A blocked by B closes a two-item loop.
    const twoLoop = await g.tryLink(a, 'blocked_by', b);
    expect(twoLoop.status).toBe(400);
    expect(twoLoop.body.error.error_key).toBe('relation_cycle');

    await g.link(b, 'blocks', f);
    const loop = await g.tryLink(f, 'blocks', a);
    expect(loop.status).toBe(400);
    expect(loop.body.error.error_key).toBe('relation_cycle');
  });

  test('cycle through a done item is still rejected', async ({ request, testUser, testProject }) => {
    const g = new Graph(request, testUser.token, testProject.key);
    const [a, b, f] = [await g.item('A'), await g.item('B'), await g.item('F')];
    await g.link(a, 'blocks', b);
    await g.link(b, 'blocks', f);
    await g.moveTo(f, 'done');

    const loop = await g.tryLink(f, 'blocks', a);
    expect(loop.status).toBe(400);
    expect(loop.body.error.error_key).toBe('relation_cycle');
  });

  test('epic rollup counts blocked children only', async ({ request, testUser, testProject }) => {
    const g = new Graph(request, testUser.token, testProject.key);
    const [p, a, b, gChild] = [await g.item('P'), await g.item('A'), await g.item('B'), await g.item('G')];
    await api.linkSubItem(request, testUser.token, testProject.key, p.item_number, { child_display_id: b.display_id });
    await api.linkSubItem(request, testUser.token, testProject.key, p.item_number, { child_display_id: gChild.display_id });
    await g.link(a, 'blocks', b);

    expect((await g.get(p)).sub_item_summary).toEqual({ total: 2, completed: 0, blocked: 1 });

    await g.moveTo(a, 'done');
    expect((await g.get(p)).sub_item_summary).toEqual({ total: 2, completed: 0, blocked: 0 });
  });

  test('start warning', async ({ request, testUser, testProject }) => {
    const g = new Graph(request, testUser.token, testProject.key);
    const [a, b] = [await g.item('A'), await g.item('B')];
    await g.link(a, 'blocks', b);

    const wf = await loadTaskWorkflow(request, testUser.token, testProject.key);
    const start = pathTo(wf, (await g.get(b)).status, 'in_progress');
    expect(start).toHaveLength(1);

    const res = await api.patchWorkItem(request, testUser.token, testProject.key, b.item_number, { status: start[0] });
    expect(res.status).toBe(200);
    expect(res.body.data.warnings[0].code).toBe('blocked_item_started');
    expect(res.body.data.warnings[0].blockers).toContain(a.display_id);
  });

  test('last of two blockers', async ({ request, testUser, testProject }) => {
    const g = new Graph(request, testUser.token, testProject.key);
    const [x, y1, y2] = [await g.item('X'), await g.item('Y1'), await g.item('Y2')];
    await g.link(y1, 'blocks', x);
    await g.link(x, 'blocked_by', y2);
    expect(await g.openBlockers(x)).toBe(2);

    await g.moveTo(y1, 'done');
    expect(await g.openBlockers(x)).toBe(1);
    expect(await g.filtered('blocked')).toEqual(ids(x));

    await g.moveTo(y2, 'done');
    expect(await g.openBlockers(x)).toBe(0);
    expect(await g.filtered('blocked')).toEqual([]);
  });

  test('cross-project in the same namespace', async ({ request, testUser, testProject }) => {
    const g = new Graph(request, testUser.token, testProject.key);
    const otherKey = `F${randomUUID().slice(0, 4).toUpperCase()}`;
    await api.createProject(request, testUser.token, otherKey, `E2E Other ${otherKey}`);

    const blocker = await g.item('Elsewhere', otherKey);
    const blocked = await g.item('Here');
    await g.link(blocked, 'blocked_by', blocker);

    expect(await g.openBlockers(blocked)).toBe(1);
    expect(await g.filtered('blocked')).toEqual(ids(blocked));
  });
});
