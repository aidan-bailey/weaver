# Agents workspace page Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Add an Agents workspace page at `/user/agents`: your agents in a rail on the left, and the selected agent's item header and full-height chat on the right. The selection is kept in the URL.

**Architecture:**
- **Pure rules** in a new client-free module, `web/src/utils/agentWorkspace.ts`: build and parse the page's URL, and decide which agent the page keeps showing when the URL selects none.
- **The page** composes the dock's existing parts:
  - `useMyAgentSessions` for the list;
  - `AgentSessionPane` for the chat.
  It adds a vertical `AgentRail` and an `AgentItemHeader` with a collapsible, read-only description.
- **Routing:** the route is declared in `web/src/App.tsx`, outside the `/user/*` splat, so it outranks `/:namespace/agents`. It renders `UserPage`'s layout, extracted.
- **The dock:** `AppShell` skips the dock on the page; the dock provider reads the page's URL as its route item; the dock's header gains an expand button.
- **Ways in:** a link in the Agents pages' headers and a palette entry.

**Tech Stack:** React 19 + TypeScript, react-router 7, TanStack Query v5, i18next (10 locale files), Tailwind, `react-markdown` + `remark-gfm`, Vitest (no DOM), Playwright with the loom stub.

**Spec:** `docs/superpowers/specs/2026-12-09-agents-workspace-design.md` (approved). Read it with this plan; the plan doesn't repeat its reasons.

## Global Constraints

- **The gate is `dockAvailable`** (loom on, signed in, not customer-only), read as `useAgentDock().available`. With it false: no link to the page anywhere (dock, Agents pages, palette), and a direct visit shows the loom-off box (`agents.loomOff`).
- **No API change.**
- **`web/CLAUDE.md` rules:**
  - every new string in `web/src/i18n/en.json` and the 9 other locale files, translated (the i18n suite rejects a value equal to English);
  - no native `title` tooltips, and the rail has no tooltips at all;
  - `overflow-x-clip`, never `overflow-hidden`/`overflow-x-hidden`/`overflow-auto`, on an ancestor of the top bar, a desktop sidebar or a page's title row;
  - every request, query key and invalidation for the shown item goes through `paneNamespace(item.namespace, activeNamespace?.slug)` (`web/src/utils/agentDock.ts`);
  - a component that observes a query stays mounted while it's in error;
  - unit tests only for pure modules, kept free of `@/api/client`.
- **The rail keeps the server's order** and never re-sorts.
- **Polling:**
  - the list at 30 s, through `useMyAgentSessions`;
  - the shown agent's session view at 5 s (`tabOpen: true`), as in the dock;
  - leaving the page unmounts both.
- **The page never writes `agent_dock_open`.** The one-dock rule in `AgentDockProvider` stays as it is.
- **User-facing names:**
  - the page: "Agent workspace" (visually hidden `h1`, the Agents pages' link, the palette entry);
  - the rail's heading and landmark: "Your agents" (`agentDock.yourAgents`);
  - the dock's expand button: "Open in the agent workspace";
  - the item link: "Open item";
  - the narrow-screen back link: "Back to your agents";
  - the empty description: "No description."
- **Commits:**
  - prefix every message with `[ADEVT-472]`;
  - stage by path (`git add <paths>`, `git commit -- <paths>`), never `-a`, `-A` or `.`;
  - never add a `Co-Authored-By` trailer (`.githooks/commit-msg` rejects it).
- **Toolchain:** mise isn't installed here; run npm, Go and make through `nix develop -c …`.
- **Builds and tests go through loom's queue, in the foreground:** `loom job run -d "<what>" -- nix develop -c sh -c '<cmd>'`. The worktree has no `web/node_modules` yet, so the first web job starts with `cd web && npm ci --no-audit --no-fund`.
- **Web checks:** `cd web && npx vitest run <files> && npm run lint && npm run typecheck`.
- **E2E, one spec:** follow `docs/claude/e2e-one-spec-docker.md` with the compose project `weaver-e2e-adevt472`, through `loom job run --mem 4`.
- **E2E, the full suite:** `loom job submit --lock weaver-e2e --mem 4 -- nix develop -c make test-e2e`.
- **Never run `npm ci` or `make test` while an E2E image builds.** The build copies `web/node_modules`.
- **If an existing test elsewhere breaks because of a task's change,** update its assertions, keeping what it checks, and say which in the report.

## Review Focus

1. **Two of your agents with the same key and number in different namespaces** (`ACME-1` in `default` and in `acme`). Their URLs differ (`/user/agents/d/ACME-1` vs `/user/agents/acme/ACME-1`), only the right row is current, and each chat reads its own namespace. Test: the round-trip case in Task 1, and `agents-workspace-namespace.spec.ts` (Task 5).
2. **A URL that names an item not in your rail**: an item with no agent, someone else's agent, or your agent just after it ended. The page shows that item's header and pane, and marks no row. Test: the "an item with no agent" step in Task 5's switching test.
3. **A new agent starts waiting on you while no agent is selected.** It moves to the top of the rail, but the chat you're reading stays. Test: the `keptWorkspaceItem` reorder case (Task 1).
4. **The list fails to load.** The rail shows "Couldn't load your agents.", and a selected agent's header and chat still load. Test: the stubbed 500 test in Task 5.
5. **A malformed or partial URL** (`/user/agents/d`, `/user/agents/d/nonsense`) counts as no selection, never a blank page or a crash. Test: the malformed cases in Task 1.

## Decisions this plan adds (for the user to check)

1. **Icons:** the dock's expand button and the Agents pages' link both use lucide `Maximize2`. The palette entry uses `Bot`.
2. **While the public settings load,** the page shows a spinner, not the loom-off box. A cold load never flashes "Agents aren't enabled".
3. **The strip's dot colour map moves** to `web/src/components/agent/styles.ts` (`AGENT_DOT`), shared by the strip and the rail.
4. **A failing list is E2E-tested** by stubbing `GET /api/v1/user/agent-sessions` to 500 with Playwright's `page.route`.
5. **The E2E helper `updateWorkItem` gains an optional `namespace`** (default `'default'`), so the namespace spec can give its item a description.

---

### Task 1: The workspace's rules, pure: `web/src/utils/agentWorkspace.ts`

**Files:**
- Create: `web/src/utils/agentWorkspace.ts`
- Test: `web/src/utils/agentWorkspace.test.ts`

**Interfaces:**
- Consumes:
  - from `web/src/utils/agentDock.ts`: `DockItem`, `dockItemFromPath(pathname)` and `dockItemOfRow(row)`;
  - from `web/src/utils/namespaceUrl.ts`: `toUrlSegment(slug)` and `fromUrlSegment(segment)`.
  - `agentDock.ts` must not import this module: one direction only, so there's no import cycle.
- Produces:
  - `AGENT_WORKSPACE_PATH = '/user/agents'`
  - `workspacePath(item: DockItem | null): string`
  - `workspaceItemFromPath(pathname: string): DockItem | null`
  - `isWorkspacePath(pathname: string): boolean`
  - `dockRouteItem(pathname: string): DockItem | null`: an item page's item, else the workspace's selection, else null.
  - `keptWorkspaceItem(selection: DockItem | null, kept: DockItem | null, rows: MyAgentSession[] | undefined): DockItem | null`

- [ ] **Step 1: Write the failing tests**

```ts
import { describe, expect, it } from 'vitest'
import type { MyAgentSession } from '@/api/agentSessions'
import { dockRouteItem, isWorkspacePath, keptWorkspaceItem, workspaceItemFromPath, workspacePath } from './agentWorkspace'

const ours = { namespace: 'default', projectKey: 'ADEVT', itemNumber: 405 }
const acme = { namespace: 'acme', projectKey: 'ADEVT', itemNumber: 405 }
const p1 = { namespace: 'default', projectKey: 'PROJ', itemNumber: 1 }
const row = (n: number) =>
  ({ id: `s${n}`, namespace_slug: 'default', project_key: 'PROJ', item_number: n }) as unknown as MyAgentSession

describe('workspacePath', () => {
  it('is the bare page with no item', () => expect(workspacePath(null)).toBe('/user/agents'))
  it('writes the default namespace as d, then the display ID', () => expect(workspacePath(ours)).toBe('/user/agents/d/ADEVT-405'))
  it('writes another namespace by its slug', () => expect(workspacePath(acme)).toBe('/user/agents/acme/ADEVT-405'))
})

describe('workspaceItemFromPath', () => {
  it('reads back what workspacePath writes, keeping the namespace apart', () => {
    expect(workspaceItemFromPath(workspacePath(ours))).toEqual(ours)
    expect(workspaceItemFromPath(workspacePath(acme))).toEqual(acme)
  })
  it('upper-cases the project key', () => expect(workspaceItemFromPath('/user/agents/d/adevt-405')).toEqual(ours))
  it('accepts a trailing slash', () => expect(workspaceItemFromPath('/user/agents/d/ADEVT-405/')).toEqual(ours))
  it('is null for the bare page', () => {
    for (const p of ['/user/agents', '/user/agents/']) expect(workspaceItemFromPath(p)).toBeNull()
  })
  it('is null for a partial or malformed selection', () => {
    for (const p of ['/user/agents/d', '/user/agents/d/ADEVT', '/user/agents/d/ADEVT-', '/user/agents/d/ADEVT-0',
      '/user/agents/d/ADEVT-4x', '/user/agents/d/A-405', '/user/agents/d/ADEVTXX-405', '/user/agents/d/ADEVT-405/extra'])
      expect(workspaceItemFromPath(p)).toBeNull()
  })
  it('is null off the workspace', () => {
    for (const p of ['/d/agents', '/user/inbox', '/user/agentsx/d/ADEVT-405', '/d/projects/ADEVT/items/405'])
      expect(workspaceItemFromPath(p)).toBeNull()
  })
})

describe('isWorkspacePath', () => {
  it('is true for the page with or without a selection', () => {
    for (const p of ['/user/agents', '/user/agents/', '/user/agents/d/ADEVT-405', '/user/agents/d/nonsense'])
      expect(isWorkspacePath(p)).toBe(true)
  })
  it('is false elsewhere', () => {
    for (const p of ['/user/agentsx', '/d/agents', '/user/inbox', '/']) expect(isWorkspacePath(p)).toBe(false)
  })
})

describe('dockRouteItem', () => {
  it('reads an item page', () => expect(dockRouteItem('/d/projects/ADEVT/items/405')).toEqual(ours))
  it('reads a workspace selection', () => expect(dockRouteItem('/user/agents/acme/ADEVT-405')).toEqual(acme))
  it('is null elsewhere', () => {
    for (const p of ['/d/projects', '/user/agents', '/user/inbox']) expect(dockRouteItem(p)).toBeNull()
  })
})

describe('keptWorkspaceItem', () => {
  it('keeps the first row when nothing is selected or kept', () => expect(keptWorkspaceItem(null, null, [row(1), row(2)])).toEqual(p1))
  it('keeps what it kept after a new agent moves to the top', () => expect(keptWorkspaceItem(null, p1, [row(2), row(1)])).toEqual(p1))
  it('keeps what it kept after that agent leaves the list', () => expect(keptWorkspaceItem(null, p1, [row(2)])).toEqual(p1))
  it('keeps nothing new while the URL selects an agent', () => expect(keptWorkspaceItem(ours, null, [row(1)])).toBeNull())
  it('keeps nothing until the list has rows', () => {
    expect(keptWorkspaceItem(null, null, undefined)).toBeNull()
    expect(keptWorkspaceItem(null, null, [])).toBeNull()
  })
})
```

- [ ] **Step 2: Run the tests and see them fail**

Run: `loom job run -d "ADEVT-472 vitest agentWorkspace" -- nix develop -c sh -c 'cd web && npm ci --no-audit --no-fund && npx vitest run src/utils/agentWorkspace.test.ts'`
Expected: FAIL, `Failed to resolve import "./agentWorkspace"`.

- [ ] **Step 3: Implement the module**

- **`workspaceItemFromPath`:** match `^/user/agents/([^/]+)/([A-Za-z][A-Za-z0-9]{1,4})-(\d+)/?$`. Project keys are `^[A-Z][A-Z0-9]{1,4}$` (`api/internal/service/project.go`), so the hyphen splits the display ID unambiguously. Return null unless the number is a safe integer above 0. The namespace is `fromUrlSegment(segment)`, the key upper-cased.
- **`isWorkspacePath`:** the path equals `AGENT_WORKSPACE_PATH` or starts with `AGENT_WORKSPACE_PATH + '/'`.
- **`dockRouteItem`:** `dockItemFromPath(pathname) ?? workspaceItemFromPath(pathname)`.
- **`keptWorkspaceItem`:** `kept`, else (with no selection) the first row's item through `dockItemOfRow`, else null.
- **Module header comment:** pure, so Vitest runs it without a DOM; type-only imports from `@/api/*`; `agentDock.ts` must never import it.

- [ ] **Step 4: Run the tests and see them pass**

Run: `loom job run -d "ADEVT-472 vitest agentWorkspace" -- nix develop -c sh -c 'cd web && npx vitest run src/utils/agentWorkspace.test.ts src/utils/agentDock.test.ts && npm run lint'`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add web/src/utils/agentWorkspace.ts web/src/utils/agentWorkspace.test.ts
git commit -m "[ADEVT-472] Agents workspace: its URL and which agent it shows, pure" -- web/src/utils/agentWorkspace.ts web/src/utils/agentWorkspace.test.ts
```

---

### Task 2: The page: `/user/agents`, its rail, its item header and the chat

**Files:**
- Create: `web/src/components/UserLayout.tsx`
- Modify: `web/src/pages/InboxPage.tsx:1083-1100` (`UserPage` renders through `UserLayout`; drop the imports that become unused)
- Create: `web/src/hooks/useRefreshStaleAgentRows.ts`
- Modify: `web/src/components/agent/AgentDock.tsx:30-44` (the effect moves into the hook)
- Modify: `web/src/components/agent/styles.ts`, `web/src/components/agent/AgentSessionList.tsx:15-23` (`DOT` becomes `AGENT_DOT` in `styles.ts`)
- Create: `web/src/components/agent/AgentRail.tsx`, `web/src/components/agent/AgentItemHeader.tsx`, `web/src/pages/AgentWorkspacePage.tsx`
- Modify: `web/src/App.tsx:110` (the route, above `/user/*`)
- Modify: all ten `web/src/i18n/*.json`

**Interfaces:**
- Consumes:
  - Task 1's `AGENT_WORKSPACE_PATH`, `workspacePath`, `workspaceItemFromPath` and `keptWorkspaceItem`;
  - from `web/src/utils/agentDock.ts`: `resolveDockItem`, `dockItemOfRow`, `sameDockItem`, `spansNamespaces` and `paneNamespace`;
  - `useMyAgentSessions(enabled)`, `MY_AGENTS_KEY`, `NEEDS_YOU_KEY` and `useAgentSession` (`web/src/hooks/useAgentSession.ts`);
  - `useWorkItem(projectKey, itemNumber, namespace?)` (`web/src/hooks/useWorkItems.ts`);
  - `useAgentDock().available`, `AgentSessionPane`, `markdownComponents` (`web/src/components/ui/markdownComponents.tsx`) and `itemPath` (`web/src/utils/globalView.ts`).
- Produces:
  - `UserLayout({ children }: { children: ReactNode })`;
  - `useRefreshStaleAgentRows(item: DockItem | null, rows: MyAgentSession[] | undefined): void`;
  - `AGENT_DOT`;
  - `AgentRail({ rows, error, current, className }: { rows: MyAgentSession[] | undefined; error: unknown; current: DockItem | null; className?: string })`;
  - `AgentItemHeader({ item, rowTitle, descriptionOpen, onToggleDescription }: { item: DockItem; rowTitle?: string; descriptionOpen: boolean; onToggleDescription: () => void })`;
  - `AgentWorkspacePage()`;
  - the test ID `agent-workspace-row` on each rail row's link.

- [ ] **Step 1: Add the strings**

| key | en | de | fr | es | pt | ja | ko | zh | ar |
|---|---|---|---|---|---|---|---|---|---|
| `agentWorkspace.title` | Agent workspace | Agenten-Arbeitsbereich | Espace des agents | Espacio de agentes | Espaço de agentes | エージェントワークスペース | 에이전트 작업 공간 | 代理工作区 | مساحة عمل الوكلاء |
| `agentWorkspace.openItem` | Open item | Element öffnen | Ouvrir l'élément | Abrir el elemento | Abrir o item | アイテムを開く | 항목 열기 | 打开工作项 | فتح العنصر |
| `agentWorkspace.backToList` | Back to your agents | Zurück zu Ihren Agenten | Retour à vos agents | Volver a tus agentes | Voltar aos seus agentes | エージェント一覧に戻る | 내 에이전트로 돌아가기 | 返回你的代理 | العودة إلى وكلائك |
| `agentWorkspace.noDescription` | No description. | Keine Beschreibung. | Aucune description. | Sin descripción. | Sem descrição. | 説明はありません。 | 설명이 없습니다. | 没有描述。 | لا يوجد وصف. |
| `agentWorkspace.itemLoadFailed` | Couldn't load the item. | Das Element konnte nicht geladen werden. | Impossible de charger l'élément. | No se pudo cargar el elemento. | Não foi possível carregar o item. | アイテムを読み込めませんでした。 | 항목을 불러오지 못했습니다. | 无法加载工作项。 | تعذّر تحميل العنصر. |

Place them beside the `agentDock.*` keys in each file. Reused, no new key: `agentDock.yourAgents`, `agentDock.empty`, `agentDock.loadFailed`, `agents.loomOff`, `agent.status.*` and `workitems.detail.description` ("Description").

- [ ] **Step 2: Extract `UserLayout`**

`UserLayout` holds `UserPage`'s two wrapping `div`s and `<AppSidebar />`, with `children` in the content column. `UserPage` becomes `<UserLayout><Routes>…</Routes></UserLayout>`. Nothing it renders changes.

- [ ] **Step 3: Move the dock's stale-row refresh into `useRefreshStaleAgentRows`**

Move the code in `AgentDock.tsx` from the comment above `useAgentSession` through the `useEffect` into the new hook, unchanged. It's keyed by the shown item and the rows, not by the dock. `AgentDock` calls `useRefreshStaleAgentRows(item, mine)`. Remove the imports `AgentDock` no longer uses. The dock's behaviour doesn't change.

- [ ] **Step 4: Share the dot colours**

Move `DOT` from `AgentSessionList.tsx` to `styles.ts` as `export const AGENT_DOT`, with its doc comment, and import it back. The strip renders as before.

- [ ] **Step 5: Write `AgentRail`**

- **Landmark:** a `<nav aria-label={t('agentDock.yourAgents')}>` holding an `h2` with the same text, then the body:
  - `rows` undefined and an `error`: a `role="alert"` paragraph with `getLocalizedError(error, t, 'agentDock.loadFailed')`;
  - `rows` undefined otherwise: a `Spinner`;
  - `rows` empty: `agentDock.empty`, muted;
  - otherwise a `ul` that scrolls inside itself (`min-h-0 flex-1 overflow-y-auto`).
- **Rows:** one `<li>` per row, in the given order. Each holds a react-router `<Link to={workspacePath(dockItemOfRow(row))}>` with `data-testid="agent-workspace-row"` and `aria-current="true"` when `sameDockItem(dockItemOfRow(row), current)`, highlighted like the strip's current chip. The link holds:
  - **line 1:** the dot (`AGENT_DOT[AGENT_BADGE_COLOR[agentBadge(row)]]`, `aria-hidden`), the display ID `${project_key}-${item_number}` in its own element (mono), and the status label `t(\`agent.status.${agentBadge(row)}\`)`;
  - **the title**, clamped to two lines;
  - **the wait reason**, muted, clamped to two lines, when `row.wait_reason` is set;
  - **the namespace,** when `spansNamespaces(rows)`. Use `NamespaceBadge` with the icon and colour of `useNamespaceContext().namespaces.find((ns) => ns.slug === row.namespace_slug)`, else the plain `namespace_name`.
- **No tooltips** and no `title` attribute anywhere in the rail.
- **Width:** `className` comes from the page (the page sets the width and the narrow-screen visibility).

- [ ] **Step 6: Write `AgentItemHeader`**

- **The item:** `ns = paneNamespace(item.namespace, activeNamespace?.slug)`, then `const { data, error, isLoading } = useWorkItem(item.projectKey, item.itemNumber, ns)`. That's the pane's own call, so the two share one cache entry.
- **Top row:**
  - the display ID: `data?.display_id ?? \`${projectKey}-${itemNumber}\``, mono and muted;
  - an `h2` with `data?.title ?? rowTitle`, omitted while both are undefined;
  - a react-router `Link` to `itemPath(item.namespace, item.projectKey, item.itemNumber)`, reading `agentWorkspace.openItem` with a lucide `ArrowUpRight` (`aria-hidden`), pushed to the right.
- **The description disclosure:**
  - a `button` with `aria-expanded={descriptionOpen}` and `aria-controls={regionId}` (`useId`), a `ChevronRight` rotated 90° when open, and the label `t('workitems.detail.description')`;
  - the region is always rendered, `id={regionId}`, `hidden={!descriptionOpen}`, capped at `max-h-[33dvh]` and scrolling inside.
- **The region's content:**
  - `isLoading`: a `Spinner`;
  - `error`: `getLocalizedError(error, t, 'agentWorkspace.itemLoadFailed')`;
  - an empty or null description: `agentWorkspace.noDescription`, muted;
  - otherwise `<div className="prose prose-sm dark:prose-invert max-w-none text-gray-700 dark:text-gray-300 break-words"><Markdown remarkPlugins={[remarkGfm]} components={markdownComponents}>{data.description}</Markdown></div>`.
- **Stays mounted while the read errors:** the error renders inside it.

- [ ] **Step 7: Write `AgentWorkspacePage`**

```tsx
const { pathname } = useLocation()
const { available } = useAgentDock()
const { isPending: settingsPending } = usePublicSettings()
const { data: rows, error } = useMyAgentSessions(available)
const selection = useMemo(() => workspaceItemFromPath(pathname), [pathname])
const [kept, setKept] = useState<DockItem | null>(null)
const nextKept = keptWorkspaceItem(selection, kept, rows)
useEffect(() => {
  if (nextKept && !kept) setKept(nextKept)
}, [nextKept, kept])
const shown = resolveDockItem(selection, nextKept, rows)
useRefreshStaleAgentRows(shown, rows)
const [descriptionOpen, setDescriptionOpen] = useState(false)
```

- **The `h1`:** `<h1 className="sr-only">{t('agentWorkspace.title')}</h1>`, always first.
- **`settingsPending`:** a centred `Spinner`.
- **`!available`:** the loom-off box `GlobalAgentsPage` uses (dashed border, `agents.loomOff`).
- **Otherwise:**
  - **The root** is `flex h-[calc(100dvh-var(--app-header-h)-3rem)] min-h-0 gap-4`. The `3rem` is `UserLayout`'s `py-6`. No `overflow-hidden` on it.
  - **There is a chat column** when `shown` is set, or while the list loads with no selection (`!selection && rows === undefined && !error`). In the second case it holds only a centred `Spinner`. So a failed list with no selection, or an empty list with no selection, has no chat column.
  - **`<AgentRail rows={rows} error={error} current={shown} className=… />`**, where `className` is:
    - with a selection: `hidden lg:flex lg:w-72 lg:shrink-0`;
    - with a chat column and no selection: `flex w-full lg:w-72 lg:shrink-0`;
    - with no chat column: `flex w-full`.
    Add a border-right from `lg` up while there's a chat column.
  - **The chat column:** a plain `div`, `min-w-0 flex-1 flex-col`, hidden below `lg` without a selection (`selection ? 'flex' : 'hidden lg:flex'`). When `shown` is set it holds, in order:
    1. a `lg:hidden` react-router `Link` to `AGENT_WORKSPACE_PATH`, reading `agentWorkspace.backToList` with an `ArrowLeft` (`aria-hidden`);
    2. `<AgentItemHeader item={shown} rowTitle={rows?.find((r) => sameDockItem(dockItemOfRow(r), shown))?.item_title} descriptionOpen={descriptionOpen} onToggleDescription={() => setDescriptionOpen((o) => !o)} />`;
    3. `<div className="flex min-h-0 flex-1 flex-col"><AgentSessionPane key={\`${shown.namespace}/${shown.projectKey}-${shown.itemNumber}\`} namespace={shown.namespace} projectKey={shown.projectKey} itemNumber={shown.itemNumber} /></div>`.
- **Room for a third column:** the root is a plain flex row, so a later column goes after the chat column.

- [ ] **Step 8: Add the route**

In `web/src/App.tsx`, directly above `<Route path="/user/*" …>`:

```tsx
{/* Declared here, not in /user/*, so /user/agents outranks /:namespace/agents */}
<Route path="/user/agents/*" element={<UserLayout><AgentWorkspacePage /></UserLayout>} />
```

- [ ] **Step 9: Run the web checks**

Run: `loom job run -d "ADEVT-472 web checks" -- nix develop -c sh -c 'cd web && npx vitest run && npm run lint && npm run typecheck'`
Expected: PASS, the `i18n completeness` suite included.

- [ ] **Step 10: Commit**

```bash
git add web/src/components/UserLayout.tsx web/src/pages/InboxPage.tsx web/src/hooks/useRefreshStaleAgentRows.ts web/src/components/agent/AgentDock.tsx web/src/components/agent/styles.ts web/src/components/agent/AgentSessionList.tsx web/src/components/agent/AgentRail.tsx web/src/components/agent/AgentItemHeader.tsx web/src/pages/AgentWorkspacePage.tsx web/src/App.tsx web/src/i18n/*.json
git commit -m "[ADEVT-472] Agents workspace page: the rail, the item header and the chat" -- web/src/components/UserLayout.tsx web/src/pages/InboxPage.tsx web/src/hooks/useRefreshStaleAgentRows.ts web/src/components/agent/AgentDock.tsx web/src/components/agent/styles.ts web/src/components/agent/AgentSessionList.tsx web/src/components/agent/AgentRail.tsx web/src/components/agent/AgentItemHeader.tsx web/src/pages/AgentWorkspacePage.tsx web/src/App.tsx web/src/i18n/*.json
```

---

### Task 3: The dock on the page, and the dock's expand button

**Files:**
- Modify: `web/src/components/AppShell.tsx:341`
- Modify: `web/src/contexts/AgentDockContext.tsx:11,64`
- Modify: `web/src/components/agent/AgentDock.tsx` (the header)
- Modify: all ten `web/src/i18n/*.json`

**Interfaces:**
- Consumes: Task 1's `isWorkspacePath`, `dockRouteItem` and `workspacePath`; `useNavigationGuard().guardedNavigate`.
- Produces: the expand button, with accessible name "Open in the agent workspace" and `data-testid="agent-dock-expand"`.

- [ ] **Step 1: Skip the dock on the page**

In `AppShellContent`, read `useLocation().pathname`, then:

```tsx
{agentDock.open ? !isWorkspacePath(pathname) && <AgentDock /> : assistantAvailable && assistantOpen && <AssistantPanel />}
```

The top-bar button, its badge and `Ctrl+;` don't change.

- [ ] **Step 2: Let the dock follow the page's selection**

In `AgentDockProvider`, `route` becomes `useMemo(() => dockRouteItem(location.pathname), [location.pathname])`, imported from `@/utils/agentWorkspace`. Drop the `dockItemFromPath` import.

- [ ] **Step 3: Add the expand button**

In `AgentDock`'s header, before the close button: a `button` styled like the close button, with a lucide `Maximize2`. It has `aria-label={t('agentDock.expand')}` and `data-testid="agent-dock-expand"`, and `onClick={() => guardedNavigate(workspacePath(item))}`. No `title` attribute.

- [ ] **Step 4: Add the string**

| key | en | de | fr | es | pt | ja | ko | zh | ar |
|---|---|---|---|---|---|---|---|---|---|
| `agentDock.expand` | Open in the agent workspace | Im Agenten-Arbeitsbereich öffnen | Ouvrir dans l'espace des agents | Abrir en el espacio de agentes | Abrir no espaço de agentes | エージェントワークスペースで開く | 에이전트 작업 공간에서 열기 | 在代理工作区中打开 | فتح في مساحة عمل الوكلاء |

- [ ] **Step 5: Run the web checks**

Run: `loom job run -d "ADEVT-472 web checks" -- nix develop -c sh -c 'cd web && npx vitest run && npm run lint && npm run typecheck'`
Expected: PASS.

- [ ] **Step 6: Commit**

```bash
git add web/src/components/AppShell.tsx web/src/contexts/AgentDockContext.tsx web/src/components/agent/AgentDock.tsx web/src/i18n/*.json
git commit -m "[ADEVT-472] Agents dock: an expand button to the workspace; no dock on the workspace" -- web/src/components/AppShell.tsx web/src/contexts/AgentDockContext.tsx web/src/components/agent/AgentDock.tsx web/src/i18n/*.json
```

---

### Task 4: Ways in: the Agents pages' link and the palette

**Files:**
- Create: `web/src/components/agent/AgentWorkspaceLink.tsx`
- Modify: `web/src/pages/GlobalAgentsPage.tsx:27-34`, `web/src/pages/ProjectAgentsPage.tsx:22-25`
- Modify: `web/src/utils/navigationCatalog.ts:124-128`
- Test: `web/src/utils/navigationCatalog.test.ts` (the "user pages" describe)

**Interfaces:**
- Consumes: Task 1's `AGENT_WORKSPACE_PATH`; `useAgentDock().available`; the catalog's existing `agentsEnabled` input.
- Produces:
  - `AgentWorkspaceLink()`: null unless `available`;
  - the palette entry `{ id: 'user:/user/agents', label: t('agentWorkspace.title'), icon: Bot, group: 'user', target: { kind: 'route', to: '/user/agents' } }`.

- [ ] **Step 1: Write the failing catalog tests**

In `describe('buildNavigationCatalog — user pages')`:

```ts
it('adds Agent workspace after Feed while agents are enabled', () => {
  const user = inGroup(build({ agentsEnabled: true }), 'user')
  expect(labels(user).slice(-2)).toEqual(['user.sidebar.feed', 'agentWorkspace.title'])
  expect(user.at(-1)!.target).toEqual({ kind: 'route', to: '/user/agents' })
})

it('leaves Agent workspace out while agents are disabled', () => {
  expect(labels(inGroup(build({ agentsEnabled: false }), 'user'))).not.toContain('agentWorkspace.title')
})

it('hides Agent workspace from a user who is a customer in every project', () => {
  const customerOnly: NavUser = { global_role: 'member', total_project_count: 1, portal_projects: [{ project_key: 'TF' }] }
  expect(labels(inGroup(build({ user: customerOnly, agentsEnabled: true }), 'user'))).toEqual(['sidebar.projects'])
})
```

- [ ] **Step 2: Run them and see the first fail**

Run: `loom job run -d "ADEVT-472 vitest catalog" -- nix develop -c sh -c 'cd web && npx vitest run src/utils/navigationCatalog.test.ts'`
Expected: FAIL in "adds Agent workspace after Feed while agents are enabled".

- [ ] **Step 3: Add the entry**

Inside the existing `if (!isCustomerOnly(user))` block, after the `userNavItems` push, push the entry above when `agentsEnabled`. Add a comment that the page has no sidebar entry, so the palette needs a hand-written one (`docs/claude/adding-a-page.md`, step 2).

- [ ] **Step 4: Run the catalog tests and see them pass**

Same command. Expected: PASS, with "lists every destination those builders produce" still passing.

- [ ] **Step 5: Add the link to the Agents pages**

- **`AgentWorkspaceLink`:** a react-router `Link` to `AGENT_WORKSPACE_PATH` with a lucide `Maximize2` (`aria-hidden`) and the text `t('agentWorkspace.title')`, styled as a small secondary button. It returns null unless `useAgentDock().available`.
- **`GlobalAgentsPage`:** pass it as `GlobalPageHeader`'s children, so it sits at the header's right, after the namespace filter.
- **`ProjectAgentsPage`:** keep the `sticky-page-header` row as the page root's first child. Inside it, put the `h2` and its description on the left and the link on the right in a flex row.

- [ ] **Step 6: Run the web checks**

Run: `loom job run -d "ADEVT-472 web checks" -- nix develop -c sh -c 'cd web && npx vitest run && npm run lint && npm run typecheck'`
Expected: PASS.

- [ ] **Step 7: Commit**

```bash
git add web/src/components/agent/AgentWorkspaceLink.tsx web/src/pages/GlobalAgentsPage.tsx web/src/pages/ProjectAgentsPage.tsx web/src/utils/navigationCatalog.ts web/src/utils/navigationCatalog.test.ts
git commit -m "[ADEVT-472] Ways into the Agents workspace: the Agents pages' header and the palette" -- web/src/components/agent/AgentWorkspaceLink.tsx web/src/pages/GlobalAgentsPage.tsx web/src/pages/ProjectAgentsPage.tsx web/src/utils/navigationCatalog.ts web/src/utils/navigationCatalog.test.ts
```

---

### Task 5: E2E

**Locators used throughout:**
- the rail: `page.getByRole('navigation', { name: 'Your agents', exact: true })`;
- a row: `rail.getByTestId('agent-workspace-row').filter({ has: page.getByText(displayId, { exact: true }) })`;
- the item header's title: `page.getByRole('heading', { level: 2, name: title, exact: true })`. Items from `setUpAgentItem` are titled `'Fix login redirect'`; the second item in a test is `'Second agent item'`;
- the reply box: `page.getByRole('textbox', { name: 'Reply', exact: true })`;
- the dock: `page.getByRole('complementary', { name: 'Agents', exact: true })`; its expand button: `dock.getByRole('button', { name: 'Open in the agent workspace', exact: true })`;
- the description toggle: `page.getByRole('button', { name: 'Description', exact: true })`;
- the back link: `page.getByRole('link', { name: 'Back to your agents', exact: true })`;
- the Agents pages' link: `page.getByRole('link', { name: 'Agent workspace', exact: true })`.

Every stub agent's first turn reads the same (`'I read the item and have a question before I start.'`). Check which agent shows by its row's `aria-current` and the header's title, never by the turn. Start agents with `startAgentAndWait` (`test/e2e/lib/loom.ts`), and delete each test's repositories in `finally`, as `agents-dock.spec.ts` does.

**Files:**
- Modify: `test/e2e/lib/api.ts:193-206` (`updateWorkItem(request, token, projectKey, itemNumber, data, namespace = 'default')`, used in the URL; existing callers unchanged)
- Create: `test/e2e/tests/workitems/agents-workspace.spec.ts`
- Create: `test/e2e/tests/workitems/agents-workspace-namespace.spec.ts` (its name holds `namespace`, so it runs in the serial `namespace` project, before `namespace-toggle`)
- Modify: `test/e2e/tests/navigation/sticky-chrome.spec.ts` ("Sticky top bar and sidebar")

- [ ] **Step 1: Give `updateWorkItem` its namespace**

- [ ] **Step 2: Write `agents-workspace.spec.ts`**

At 1440×900 unless stated otherwise:
1. **"the Agents pages link to the workspace, which opens on your first agent"**:
   1. Make agents A and B (A started first).
   2. `goto('/d/agents')` and click the link. Expect `toHaveURL(/\/user\/agents$/)`, two rows, A's row `aria-current="true"`, and A's title heading.
   3. Do the same from `/d/projects/<key>/agents`.
2. **"picking an agent switches the chat in place; Back, Forward and a reload keep the selection"**:
   1. A and B; `goto('/user/agents')`.
   2. Click B's row. Expect `toHaveURL(new RegExp(\`/user/agents/d/${key}-${b}$\`))`, B's row current, A's not, and B's title heading.
   3. `goBack()`: `/user/agents`, A's title (the kept agent). `goForward()`: B's again.
   4. `reload()`: B's row current and B's title.
   5. An item with no agent (a third `createWorkItem`, unassigned): `goto(\`/user/agents/d/${key}-${c}\`)`. Expect its title heading, the pane's `'No agent has worked on this item yet.'`, and no row with `aria-current`.
3. **"a typed reply survives switching agents and the trip to the dock"**:
   1. A and B. `api.setPreference(…, 'agent_dock_open', true)` before the first `goto`.
   2. `goto(\`/user/agents/d/${key}-${a}\`)`, wait for the first turn, and fill the reply with `'draft for A'`.
   3. Click B's row. Wait for B's row current, then expect the reply `''`.
   4. Click A's row. Wait for A's row current, then expect `'draft for A'`.
   5. Click `'Open item'`. Expect A's item URL, the dock visible, and the dock's reply box `toHaveValue('draft for A')`.
4. **"the dock's expand button opens the workspace on its agent; the dock hides there and comes back after"**:
   1. A and B, `agent_dock_open` set true.
   2. `goto` B's item page. The dock shows B's chip current.
   3. Click the expand button. Expect B's workspace URL, B's title, B's row current, and the dock `toHaveCount(0)`. The preferences were read before, since the dock had shown. `'Agents panel'` still has `aria-pressed="true"`.
   4. Click the sidebar's `'Inbox'` link (`page.locator('nav.hidden.sm\\:block').getByRole('link', { name: 'Inbox', exact: true })`). Expect the dock visible, with B's chip `aria-current="true"`: it follows the page's last selection.
5. **"the description opens and closes"**:
   1. A with `api.updateWorkItem(…, { description: 'Workspace check: the description shows on demand.' })`, then start it.
   2. `goto('/user/agents')`. The toggle has `aria-expanded="false"` and the text isn't visible.
   3. Click: `aria-expanded="true"` and the text is visible. Click again: hidden.
6. **"when your agents can't be listed, the rail says so and the chat still works"**:
   1. A. `page.route('**/api/v1/user/agent-sessions', (r) => r.fulfill({ status: 500, contentType: 'application/json', body: '{"error":"boom"}' }))`.
   2. `goto(\`/user/agents/d/${key}-${a}\`)`. Expect the rail's `'Couldn\'t load your agents.'` (15 s timeout: the query retries once), A's title, and the first turn.
7. **"with no agents, the rail says so; a customer-only user gets the loom-off text"**:
   1. Arm `page.waitForResponse` for `GET …/user/agent-sessions`, `goto('/user/agents')`, and await it. Expect `'No agents are running for you. Start one from an item assigned to you.'`.
   2. A customer: `createLoggedInUser(request, getAdminToken(), …)`, then `api.addMember(request, testUser.token, testProject.key, customer.id, 'customer')`.
   3. In a `browser.newContext` with the customer's `weaver_token` (as `agent-session.spec.ts`'s viewer test does), `goto('/user/agents')`. Expect `'Agents aren\'t enabled on this Weaver instance.'` and no `'Your agents'` navigation.
8. **"on a phone the rail and the chat take turns"** (390×844):
   1. A and B; `goto('/user/agents')`.
   2. The rail is visible and at least 350 px wide; the reply box isn't visible.
   3. Tap B's row. Expect B's URL, the rail hidden, B's title, and the reply box visible.
   4. Tap `'Back to your agents'`. Expect `/user/agents` and the rail visible.

- [ ] **Step 3: Write `agents-workspace-namespace.spec.ts`**

**"an agent in another namespace: the rail marks its namespace, and its reads and replies go there"**. Set up as `agents-dock-namespace.spec.ts` does, and clean up the same way:
1. `enableNamespaces`; `createNamespace(admin, slug, 'Agents Workspace NS')`; `addNamespaceMember(admin, slug, testUser.id, 'member')`; `createProject(…, key, …, slug)`.
2. `setUpAgentItem(request, testUser, { key }, slug)`, and `updateWorkItem(…, { description: 'Description from the other namespace.' }, slug)`.
3. One agent in the default namespace too: `setUpAgentItem(request, testUser, testProject)`.
4. Start both, the default one first.
5. `goto('/user/agents')`. Two rows; the other namespace's row contains `'Agents Workspace NS'`.
6. Arm two waits:
   - `waitForRequest((r) => r.method() === 'GET' && new URL(r.url()).pathname === \`/api/v1/${slug}/projects/${key}/items/${n}\`)`;
   - the same for `…/items/${n}/agent-session`.
   Click its row and await both.
7. Click `'Description'`: the text is visible.
8. Arm a wait for `POST …/api/v1/${slug}/projects/${key}/items/${n}/agent-session/send`, fill the reply, click `'Send'`, and await it.

- [ ] **Step 4: Add the sticky-chrome case**

In "Sticky top bar and sidebar":

```ts
test('stay in view when the agent workspace scrolls', async ({ page }) => {
  await page.goto('/user/agents');
  await waitForPageReady(page);
  await makePageLong(page);
  await scrollDown(page);
  await expectChromeInView(page);
});
```

- [ ] **Step 5: Run the specs in Docker and see them pass**

Follow `docs/claude/e2e-one-spec-docker.md` with `C="docker compose -f docker-compose.e2e.yml -p weaver-e2e-adevt472"`, each command through `loom job run --mem 4 -d "ADEVT-472 e2e …" -- …`:
- `--project=chromium --no-deps tests/workitems/agents-workspace.spec.ts tests/workitems/agents-dock.spec.ts tests/workitems/agents-page.spec.ts tests/navigation/sticky-chrome.spec.ts`;
- `--project=namespace --no-deps tests/workitems/agents-workspace-namespace.spec.ts tests/workitems/agents-dock-namespace.spec.ts`.

Expected: all pass. Tear the stack down afterwards (`$C down -v --rmi local --remove-orphans`).

- [ ] **Step 6: Commit**

```bash
git add test/e2e/lib/api.ts test/e2e/tests/workitems/agents-workspace.spec.ts test/e2e/tests/workitems/agents-workspace-namespace.spec.ts test/e2e/tests/navigation/sticky-chrome.spec.ts
git commit -m "[ADEVT-472] E2E: the Agents workspace (ways in, switching, drafts, expand, description, errors, phone, namespaces)" -- test/e2e/lib/api.ts test/e2e/tests/workitems/agents-workspace.spec.ts test/e2e/tests/workitems/agents-workspace-namespace.spec.ts test/e2e/tests/navigation/sticky-chrome.spec.ts
```

---

### Task 6: Docs, then the full gates

**Files:**
- Modify: `docs/ARCHITECTURE.md` (the Loom section: the opening near line 306, the `GET /user/agent-sessions` bullet near line 363, the polling line near line 421)
- Modify: `docs/claude/adding-a-page.md:22`

- [ ] **Step 1: Update ARCHITECTURE**

- **The opening:** "…and the Agents dock (`web/src/components/agent/AgentDock.tsx`) shows it beside any page" gains "; the Agents workspace (`web/src/pages/AgentWorkspacePage.tsx`, `/user/agents`) shows your agents in a rail beside the chosen one's chat".
- **The `GET /user/agent-sessions` bullet:** "The dock polls it every 30 s while open" becomes "The dock (while open) and the workspace poll it every 30 s", and "the shown session" covers both.
- **The polling line:** "5 s for the session the Agents dock or the workspace shows".

- [ ] **Step 2: Name the workspace in the route-ranking trap**

In `docs/claude/adding-a-page.md`'s `/:namespace/<segment>` trap, add a sentence: the Agents workspace is declared as `/user/agents/*` in `web/src/App.tsx`, outside `UserPage`'s `/user/*`, because `/:namespace/agents` outranks `/user/*`.

- [ ] **Step 3: Run `make test`**

Run: `loom job run -d "ADEVT-472 make test" -- nix develop -c make test`
Expected: PASS: `test-api`, `test-mcp`, `test-web`, `lint-docs` and `lint-ci`. `lint-docs` resolves the new paths.

- [ ] **Step 4: Run the full E2E suite, never beside Step 3**

Run: `loom job submit -d "ADEVT-472 e2e" --lock weaver-e2e --mem 4 -- nix develop -c make test-e2e`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add docs/ARCHITECTURE.md docs/claude/adding-a-page.md
git commit -m "[ADEVT-472] Docs: the Agents workspace" -- docs/ARCHITECTURE.md docs/claude/adding-a-page.md
```

- [ ] **Step 6: Record what a future session needs**

Per the root `CLAUDE.md` ("Updating docs/claude/"): if the work taught a lesson no rule holds, write or extend a guide in `docs/claude/`, list it in `docs/claude/INDEX.md`, and commit it with `[ADEVT-472]`.
