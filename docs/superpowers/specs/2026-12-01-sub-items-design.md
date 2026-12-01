# Sub-Items

## Intent & Why
When planning a large feature in Weaver, users start by capturing it as a single work item—often jotting down a checklist of steps in the description while the context is fresh—and then need to break it into smaller, independently trackable items that must be completed to finish the feature. Today, creating separate items and manually linking them breaks flow and loses context, while Weaver's two partial hierarchy mechanisms (`work_items.parent_id` and `parent_of`/`child_of` in `work_item_relations`) are disconnected, unvalidated, and lack ordering, inline creation, or completion guarantees.

Sub-items introduce a first-class, strict, acyclic hierarchy modeled after GitHub's sub-issues, with two Weaver-specific additions:
1. **Strict completion invariant:** an item cannot move to a `done` status while any of its sub-items remain incomplete.
2. **In-place checkbox promotion:** an unchecked markdown task-list item (`- [ ] ...`) in a description can be promoted directly into a sub-item and replaced in-place with a live reference, preserving its position in the spec.

## Goals, Non-Goals & Anti-Goals

### Goals
- Consolidate all parent-child hierarchy onto `work_items.parent_id` + `work_items.parent_position` as a strict acyclic tree (at most one parent, ordered direct children, spanning projects within the same namespace).
- Enforce the completion invariant in the API and surface it clearly in the UI: transitioning an item to a `done`-category status fails while any non-deleted descendant (in a non-deleted project) is in `todo` or `in_progress`.
- Provide dedicated `/sub-items` REST endpoints and MCP tools for listing, inline creation, linking existing items (with explicit reparenting), reordering, unlinking, and atomic checkbox-to-sub-item conversion.
- Record dual-sided audit timeline events on both parent and child for all link, unlink, and reparent operations.
- Render a collapsible Sub-items panel directly below the description on `WorkItemDetailPage`, a clickable parent breadcrumb above the title on child items, live inline chips for converted `- [ ] PROJ-42` lines in `DescriptionWithInlineComments`, and hover-triggered checkbox conversion on unchecked (`- [ ]`) items.
- Keep List and Board views flat while surfacing completion rollup pills (`2/5`) on parents, subtle parent chips (`↳ PROJ-12`) on children, and hierarchy filters (UI dropdown + `parent:`, `has:parent`, `-has:parent`, `has:sub-items`, `-has:sub-items` search qualifiers).
- Migrate existing `parent_of`/`child_of` rows from `work_item_relations` into `work_items.parent_id` and cleanly remove `parent_of`/`child_of` from `/relations` (explicitly approved breaking change).

### Non-Goals
- **State cascading:** completing all sub-items never auto-closes the parent; reopening a child or attaching an open child to an already-`done` parent never auto-reopens the parent; cancelling a parent never cascades to children.
- **Cross-namespace sub-items:** hierarchy is scoped to projects within the same namespace.
- **Expandable tree rows in List view:** List and Board views remain flat.
- **Promoting already-checked checkboxes (`- [x] ...`):** only unchecked (`- [ ]`) task-list items can be converted into sub-items.
- **Rewriting stored markdown checkboxes on status change:** a converted `- [ ] PROJ-42` line stays stable in raw markdown; its rendered checked/status state updates live from the sub-item.
- **Interactive toggling of unconverted description checkboxes:** plain GFM checkboxes remain non-toggleable in read view (users can convert them to sub-items or edit the description).
- **Portal/customer sub-item management:** customers do not create or modify sub-items.

### Anti-Goals
- Leaving `work_items.parent_id` and `work_item_relations` (`parent_of`/`child_of`) as two competing sources of truth.
- Silently reparenting an item that already has a parent during link actions.
- Leaking display IDs of unreadable cross-project parents in responses or conflict errors.
- Introducing N+1 database queries when rendering rollups, parent breadcrumbs, or live description chips.
- Cascade-deleting children when a parent is soft-deleted (every sub-item is a standalone item).
- Breaking existing `POST/PATCH /items` callers using `parent_id` or `GET /items?parent=`.

## Constraints
- **Approved breaking change on `/relations`:** the user explicitly approved removing `parent_of` and `child_of` from `/relations` (returning `400 VALIDATION_ERROR` pointing callers to `/sub-items`). Keep `parent_id` on `POST/PATCH /items` and `?parent=` on `GET /items` backward-compatible.
- **Namespace & project permissions:** every cross-project link or view must respect project membership and roles (`owner`, `admin`, `member` to edit; member/viewer/global admin to read).
- **Description revisions (`api/internal/service/inline_comment.go`):** converting a checkbox mutates the description and must call `recordDescriptionRevision` so inline comments anchored on other lines re-anchor cleanly.
- **MCP conventions (`mcp/CLAUDE.md`):** all item-scoped MCP tools accept `display_id` (not `project_key`/`item_number`), resolve namespace via `getClientForDisplayID`, and operate on display IDs rather than raw work-item UUIDs.
- **i18n (`web/src/i18n/`):** every new UI string and keyed API error message must be added to `en.json` and all sibling locale files (`ar`, `de`, `es`, `fr`, `ja`, `ko`, `pt`, `zh`).
- **Testing (`CLAUDE.md`):** test at the real client entry point (handler tests via `httptest`, MCP tool tests, Vitest unit tests for pure logic, and Playwright E2E tests for UI flows); hold modified Go packages to 80%+ coverage.
- **No new heavy DnD dependencies:** use native HTML5 drag-and-drop for sub-item reordering (matching `BoardView.tsx`).

## Approaches Considered

1. **Approach A — First-class `parent_id` + `parent_position` on `work_items` with dedicated `/sub-items` API (Picked):**
   Build on the existing `work_items.parent_id` column (which enforces at-most-one-parent structurally), add `parent_position`, migrate existing `parent_of`/`child_of` rows from `work_item_relations`, expose dedicated `/sub-items` endpoints and UI panel, and remove `parent_of`/`child_of` from `/relations`.
   - *Trade-off:* Larger new API surface than stretching `/relations`, plus a one-time data migration.
   - *Why picked:* Consolidates onto Weaver's existing `parent_id` column and `?parent=` filter, guarantees single-parent integrity in the schema, keeps rollup/filter queries simple and fast, and cleanly separates hierarchy from peer relations.

2. **Approach B — Separate `work_item_hierarchy` join table + dedicated `/sub-items` API:**
   Create a new `(parent_id, child_id UNIQUE, position, created_by, created_at)` table and deprecate `work_items.parent_id`.
   - *Trade-off:* Preserves link metadata on the edge table, but duplicates Weaver's existing `parent_id` column and index and adds extra joins to every filtered list query.

3. **Approach C — Keep hierarchy inside `work_item_relations` (`parent_of`/`child_of`):**
   Add `position` and a partial unique index to `work_item_relations` and keep hierarchy under `/relations`.
   - *Trade-off:* Avoids migrating relation rows, but leaves `work_items.parent_id` permanently forked, complicates tree/filter queries with polymorphic directional joins, and mixes strict tree semantics with loose peer relations.

## Decided Design

### 1. Data Model & Migration
Create a new SQL migration pair (`make migrate-new name=add_sub_item_ordering`):
- Add `parent_position INTEGER NOT NULL DEFAULT 0` to `work_items`.
- Replace `idx_work_items_parent` with a composite partial index:
  `CREATE INDEX idx_work_items_parent_pos ON work_items(parent_id, parent_position) WHERE deleted_at IS NULL;`
- **One-time data migration from `work_item_relations`:**
  - Read existing rows where `relation_type IN ('parent_of', 'child_of')` ordered by `created_at ASC`.
  - Normalize `(parent_id, child_id)`: for `parent_of`, `(source_id, target_id)`; for `child_of`, `(target_id, source_id)`.
  - Skip rows where either item or its project is soft-deleted, `parent_id = child_id`, the two items belong to projects in different namespaces, the child already has a `parent_id` set (first link wins), or setting `parent_id` would create a cycle.
  - Assign sequential `parent_position` (`0, 1, 2, ...`) per parent ordered by relation `created_at`.
  - Delete all `parent_of` and `child_of` rows from `work_item_relations`, and update the `work_item_relations.relation_type` `CHECK` constraint to allow only `('blocks', 'blocked_by', 'relates_to', 'duplicates', 'caused_by')` (reversible in `.down.sql`).

### 2. Tree Invariants, Permissions & Lifecycle Rules
- **Single parent & acyclicity:** An item has at most one `parent_id`. Before linking or reparenting child `C` under parent `P`:
  - Reject self-parenting (`C.ID == P.ID`, `400 VALIDATION_ERROR`, key `sub_item_self_parent`).
  - Reject if `C`, `P`, or either item's project is soft-deleted (`404 NOT_FOUND`).
  - Reject if `P.Project.NamespaceID != C.Project.NamespaceID` (`400 VALIDATION_ERROR`, key `sub_item_cross_namespace`).
  - Walk ancestors upward from `P` via recursive CTE; if `C.ID` appears, reject (`400 VALIDATION_ERROR`, key `sub_item_cycle`).
  - **Max nesting depth *(designer's call)*:** cap tree depth at **8 levels** (`ancestor_depth(P) + max_descendant_depth(C) + 1 <= 8`, matching GitHub's limit; `400 VALIDATION_ERROR`, key `sub_item_max_depth`).
- **Permissions & cross-project visibility:**
  - Listing sub-items on `P`: requires read membership on `P`'s project (or global admin). Returns only children in projects where the caller has read membership (or global admin).
  - **Rollup visibility *(designer's call)*:** `workItemResponse.sub_item_summary` and `GET /sub-items`'s `meta` (`{ total, completed }`) count **all** non-deleted direct children in non-deleted projects regardless of caller membership on sibling projects. This matches GitHub's model, avoids per-request membership filters in batched list/board rollups, and keeps `DetailSidebar`/`BoardView` completion gates consistent with the server invariant. When `meta.total > items.length`, `SubItemList` displays a subtle "+N in other projects" notice without revealing any details of hidden items.
  - Creating a sub-item under `P`: requires edit role (`owner`, `admin`, `member`, or global admin) on `P`'s project and on the target child's project (when creating in a sibling project).
  - Linking existing `C` under `P`: requires edit role on `P`'s project and `C`'s project. If `C` already has a parent `P_old != P`:
    - If `replace_parent` is false (default on `POST /sub-items`):
      - If caller has read access to `P_old`'s project, reject with `409 Conflict` (`KeyedError` key `sub_item_already_has_parent`, `params: { "parent": "<P_old.DisplayID>" }`).
      - *(Designer's call)* If caller lacks read access to `P_old`'s project, redact `P_old`'s display ID and reject with `409 Conflict` (`KeyedError` key `sub_item_already_has_hidden_parent`, no `parent` param).
    - If `replace_parent` is true, require edit role on `P_old`'s project as well (returning `403 FORBIDDEN` if lacking edit access), then move `C` from `P_old` to `P` atomically.
  - Reordering sub-items on `P`: requires edit role on `P`'s project.
  - Unlinking `C` from `P`: requires edit role on `P`'s project (or `C`'s project when clearing `parent_id` via `PATCH /items/{c}`).
- **Completion invariant:**
  - In `WorkItemService.Update` (which also backs bulk status updates), whenever an item transitions into a status whose workflow category is `done` (`model.CategoryDone`):
    - Run a recursive CTE over all non-deleted descendants (joining `projects p ON p.id = wi.project_id AND p.deleted_at IS NULL`), joining each descendant's resolved workflow status (`project_type_workflows` fallback to `projects.default_workflow_id`).
    - Count descendants whose status category is neither `done` nor `cancelled` (i.e. `todo` or `in_progress`).
    - The check evaluates **all** non-deleted descendants regardless of caller's cross-project visibility, so an incomplete hidden sub-item cannot be silently bypassed.
    - If count > 0, reject with `409 Conflict` (`CodeConflict`, `KeyedError` key `sub_items_incomplete`, `params: { "count": "<n>" }`).
  - Transitioning a parent to `cancelled` (`model.CategoryCancelled`) is **always allowed** regardless of open sub-items.
  - Reopening a child or linking/creating an open child under an already-`done` parent is **allowed** and does not alter the parent's status.
- **Lifecycle — work item soft deletion (`WorkItemService.Delete`):**
  - Deleting a **child** clears its `parent_id` and `parent_position` and records `sub_item_removed` on the parent (so the parent's rollup and completion gate immediately reflect the removal).
  - Deleting a **parent** does **not** delete its children; it detaches all direct non-deleted children (`parent_id = NULL, parent_position = 0`) and records `parent_removed` on each detached child.
- **Lifecycle — project soft deletion & namespace migration *(designer's call)*:**
  - **`ProjectService.Delete`:** detach cross-project sub-item links involving the soft-deleted project (any child in the deleted project whose parent is in another project gets `parent_id = NULL, parent_position = 0` with `sub_item_removed` on the surviving parent; any child in another project whose parent is in the deleted project gets `parent_id = NULL, parent_position = 0` with `parent_removed` on the surviving child). Additionally, all hierarchy, rollup, filter (`has_parent`/`has_sub_items`), and completion CTE queries filter `projects.deleted_at IS NULL` as defense-in-depth.
  - **`NamespaceService.MigrateProject`:** automatically detach cross-project sub-item links involving the migrated project (same bidirectional cleanup + `sub_item_removed` / `parent_removed` audit events on both sides) so the same-namespace tree invariant holds unconditionally without blocking namespace administration.
- **Dual-sided timeline audit events (`work_item_events`):**
  - Linking/creating child `C` under `P`:
    - On `P`: `sub_item_added` with metadata `{ child_id, child_display_id, child_title }`.
    - On `C`: `parent_set` with metadata `{ parent_id, parent_display_id, parent_title }`.
  - Reparenting `C` from `P_old` to `P_new`:
    - On `P_old`: `sub_item_removed` with metadata `{ child_id, child_display_id, child_title }`.
    - On `P_new`: `sub_item_added` with metadata `{ child_id, child_display_id, child_title }`.
    - On `C`: `parent_changed` with metadata `{ old_parent_id, old_parent_display_id, old_parent_title, new_parent_id, new_parent_display_id, new_parent_title }`.
  - Unlinking `C` from `P`:
    - On `P`: `sub_item_removed` with metadata `{ child_id, child_display_id, child_title }`.
    - On `C`: `parent_removed` with metadata `{ parent_id, parent_display_id, parent_title }`.

### 3. API Surface & Compatibility

#### Enriched `workItemResponse`
Add three optional fields to `workItemResponse` (populated via batched repository queries in `List`, `Get`, and `ListWatchedItems`—never per-item N+1 queries):
- `parent_id?: uuid` (already on `model.WorkItem`, now serialized in API responses; omitted if parent is in a project the caller cannot read).
- `parent?: ParentSummary` — `{ id, project_key, item_number, display_id, title, status, status_category }`, omitted if no parent or caller cannot read the parent's project.
- `sub_item_summary?: SubItemSummary` — `{ total, completed }`, omitted when `total == 0`. `completed` counts non-deleted direct children (in non-deleted projects) whose status category is `done` or `cancelled`. *(Designer's call: direct children only in the rollup badge, matching GitHub's sub-issues rollup.)*

#### Dedicated Sub-Item Endpoints
Mounted under `/api/v1/{namespace}/projects/{projectKey}/items/{itemNumber}/sub-items` (and default-namespace alias matching existing item routes):
- `GET /sub-items` — returns ordered list of caller-visible direct sub-items (`SubItemDetail`: `id, project_key, item_number, display_id, type, title, status, status_category, priority, assignee_id, assignee_display_name, position, sub_item_summary`), ordered by `parent_position ASC, created_at ASC`, plus `{ meta: { total, completed } }` covering all non-deleted direct children.
- `POST /sub-items` — creates a new sub-item **or** links an existing item:
  - **Create mode** (when `title` is provided and `child_display_id` is omitted): `{ title, type?, project_key?, priority?, description?, assignee_id? }`. Defaults: `project_key` = parent's project, `type` = `"task"`, `priority` = parent's priority, initial status of target workflow. Appends with `parent_position = max + 1`. Returns `201 Created` with `SubItemDetail`.
  - **Link mode** (when `child_display_id` is provided): `{ child_display_id, replace_parent?: bool }`. Validates invariants, appends at `max + 1`, returns `200 OK` with `SubItemDetail` (or `409` with `sub_item_already_has_parent` / `sub_item_already_has_hidden_parent` if already parented and `replace_parent` is false).
  - Providing both `title` and `child_display_id` (or neither) returns `400 VALIDATION_ERROR`.
- `POST /sub-items/from-checkbox` — atomically promotes an **unchecked** markdown checkbox line in the parent's description into a new sub-item:
  - Request: `{ line_number: int, expected_line: string, type?: string, project_key?: string }`.
  - Validates `line_number` (1-based) against the current parent description's normalized lines (`\n`-split) and verifies exact match with `expected_line` (returns `409 Conflict`, key `description_changed`, if stale).
  - Validates the line matches an **unchecked** GFM task list item (`^(\s*[-*+]\s+\[ \]\s+)(.+)$`)—already-checked `- [x]` / `- [X]` lines are rejected with `400 VALIDATION_ERROR` (key `checkbox_already_checked`), and lines whose text is already a single display-ID reference (`^[A-Z][A-Z0-9_]*-\d+$`) are rejected with `400 VALIDATION_ERROR`.
  - Extracts the trimmed text as the new sub-item's `title` (leaving any indented lines below untouched in the description).
  - In one atomic service flow: creates the sub-item (defaults: parent's project, `type = "task"`, parent's priority, initial status), attaches at `parent_position = max + 1`, rewrites only that line to `<prefix><DISPLAY_ID>` (e.g., `- [ ] PROJ-42`), updates the parent's description, calls `recordDescriptionRevision` to preserve inline comments on other lines, records description change + dual-sided sub-item audit events.
  - Returns `201 Created` with `{ sub_item: SubItemDetail, description: string }`.
- `PATCH /sub-items/reorder` — `{ ordered_ids: uuid[] }` rewrites `parent_position` sequentially `0..N-1` for the provided children in one transaction (preserving relative positions of any hidden cross-project children not in `ordered_ids`). Returns `200 OK`.
- `DELETE /sub-items/{childId}` — unlinks `childId` from this parent (`parent_id = NULL, parent_position = 0`), does not delete the work item. Returns `204 No Content`.

#### Filtering & Search Qualifiers on `GET /projects/{projectKey}/items`
- Structured query params:
  - `parent`: existing param (`none` or UUID) — extend to also accept a display ID (e.g. `PROJ-12`) resolved within the caller's namespace.
  - `has_parent`: `true` | `false` (`parent_id IS NOT NULL` / `parent_id IS NULL`, filtering against non-deleted parents in non-deleted projects).
  - `has_sub_items`: `true` | `false` (`EXISTS` / `NOT EXISTS` non-deleted child in a non-deleted project with `parent_id = wi.id`).
- Search-bar qualifier parsing on `q` (parsed in backend before FTS):
  - `parent:<DISPLAY_ID>` -> sets `ParentID` filter (resolved in namespace; unknown display ID yields empty result rather than erroring while typing).
  - `has:parent` / `-has:parent` -> sets `has_parent=true` / `false`.
  - `has:sub-items` / `-has:sub-items` -> sets `has_sub_items=true` / `false`.
  - Remaining tokens in `q` continue through full-text search as today.
- Persist new hierarchy filter state in URL params and `SavedSearch.filters`.

#### Existing Endpoints
- `POST /items` and `PATCH /items/{num}` with `parent_id`: keep working and route through the same hierarchy validation, position assignment, and dual-sided audit event logic (reparenting via `PATCH parent_id` succeeds directly for existing callers, still requiring edit permission on the old parent's project if different).
- `POST /relations`: remove `parent_of` and `child_of` from allowed relation types; requests passing `parent_of` or `child_of` return `400 VALIDATION_ERROR` with a clear message directing callers to `/sub-items`.
- `GET /relations`: returns only peer relations (`blocks`, `blocked_by`, `relates_to`, `duplicates`, `caused_by`).

### 4. Frontend UI & Interactions

#### Work Item Detail Page (`web/src/pages/WorkItemDetailPage.tsx`)
- **Parent Breadcrumb:** When `item.parent` is present, display a clickable breadcrumb directly above the display ID / title header (`↳ PROJ-12 · Parent feature title` with status badge), plus a subtle hover unlink button for editors. Clicking navigates to the parent (supporting middle-click).
- **Header rollup:** Replace the old `relations`-derived children progress bar with `item.sub_item_summary` (clicking it scrolls smoothly to the Sub-items panel).
- **Collapsible Sub-items Panel (`SubItemList.tsx`):** Positioned directly below the Description block and above the Tabs bar:
  - Expanded by default when `sub_item_summary.total > 0`; when empty and `!readOnly`, render a compact single-line header (`Sub-items` + `+ Create` and `Link existing` buttons) so it takes minimal vertical space until used; hidden when empty and `readOnly`.
  - Header shows collapse toggle, title, `completed / total` badge, progress bar, and `+ Create` / `Link existing` actions.
  - Each row shows: drag handle (native HTML5 drag-and-drop), status badge/icon, clickable `PROJ-42` badge, priority badge, clickable title (strikethrough if `done`/`cancelled`), nested rollup badge if that child itself has sub-items, assignee avatar/name, and hover unlink button (`X` / unlink icon).
  - If `meta.total > items.length`, show a subtle footer note ("+N sub-item(s) in other projects you don't have access to").
  - **Inline Create bar:** text input for title (Enter submits and clears/refocuses for rapid breakdown), compact type selector (default `task`), and project selector when the namespace has multiple editable projects (default current project).
  - **Link Existing picker:** searches work items across editable projects in the same namespace. If the API returns `409` with `sub_item_already_has_parent`, opens a confirmation dialog ("`PROJ-42` is already a sub-item of `PROJ-10`. Move it under `PROJ-1`?") that retries with `replace_parent: true`. If `409` returns `sub_item_already_has_hidden_parent`, shows an error toast explaining the item already belongs to a parent in another project you don't have access to.
- **Completion guard feedback:**
  - In `DetailSidebar.tsx` (status selector) and `BoardView.tsx` (drag-and-drop & card status menu): when `item.sub_item_summary` has open children (`completed < total`), disable `done`-category transitions in the status dropdown with an explanatory tooltip ("Complete N remaining sub-items first") and surface the localized `sub_items_incomplete` error message if triggered via board drag-and-drop or bulk update.
- **Relations tab (`RelationList.tsx`):** Remove `parent_of` and `child_of` from `RELATION_TYPES` and remove the legacy Children section/progress bar.
- **Activity timeline (`ActivityTimeline.tsx`):** Render `sub_item_added`, `sub_item_removed`, `parent_set`, `parent_changed`, and `parent_removed` events with clickable display-ID links.

#### Description Checkbox Promotion & Live Chips (`DescriptionWithInlineComments.tsx`)
- Extend `rehypeSourcePos` (in `web/src/lib/inlineAnchor.ts`) to also stamp `data-src-line` on `li` elements with class `task-list-item`.
- Custom `li` override in `DescriptionWithInlineComments`:
  1. **Converted sub-item reference:** If a `task-list-item`'s trimmed text matches `<KEY>-<NUM>` (e.g., `- [ ] PROJ-42`):
     - Look up `PROJ-42` in the parent's loaded sub-items list (no extra requests!).
     - If found: render an inline live chip replacing the disabled checkbox + plain text—live completion icon (`done` check / `cancelled` slash / open circle), clickable `PROJ-42` badge, live title (strikethrough when completed), status badge, and priority badge.
     - If not found in sub-items (e.g., later unlinked or deleted): render a clean clickable link to `/projects/<KEY>/items/<NUM>`.
  2. **Unconverted unchecked checkbox (`- [ ] ...`):** If `!readOnly`, render the normal task-list item with a hover-reveal icon button ("Convert to sub-item") on the right. Clicking calls `POST /sub-items/from-checkbox` with `data-src-line` and the exact source line from `description`, then invalidates the item and sub-items queries so the line immediately turns into a live chip and appears in the Sub-items panel.
  3. **Already-checked checkbox (`- [x] ...`):** Render normally with no convert button.

#### List & Board Views (`WorkItemListPage.tsx`, `BoardView.tsx`, `WorkItemFilters.tsx`)
- **Rollup & parent indicators:**
  - List rows, mobile cards, and board cards show a compact rollup pill (`2/5`) when `item.sub_item_summary?.total > 0` and a subtle clickable parent chip (`↳ PROJ-12`) when `item.parent` is present.
- **Hierarchy filter:**
  - Add a **Hierarchy** filter dropdown to `WorkItemFilters` with options: `Top-level only` (`has_parent=false`), `Sub-items only` (`has_parent=true`), `Has sub-items` (`has_sub_items=true`).
  - Support `parent:PROJ-12`, `has:parent`, `-has:parent`, `has:sub-items`, `-has:sub-items` directly in the search bar (parsed server-side).
  - Sync to URL params and Saved Searches.

### 5. MCP Server (`mcp/`)
Follow `mcp/CLAUDE.md` conventions (`display_id` + `getClientForDisplayID`):
- Add tools:
  - `list_sub_items(display_id)` — returns formatted list of sub-items (including display IDs, status, priority, assignee, and rollup meta).
  - `create_sub_item(display_id, title, type?, project_key?, priority?, description?, assignee_id?)`
  - `link_sub_item(display_id, child_display_id, replace_parent?)`
  - `unlink_sub_item(display_id, child_display_id)` — resolves `child_display_id` to its UUID via `list_sub_items` (or item lookup) before calling `DELETE /sub-items/{childId}`.
  - `reorder_sub_items(display_id, ordered_display_ids)` — resolves display IDs to UUIDs before calling `PATCH /sub-items/reorder`.
- Extend `list_work_items` with `parent` (display ID or `"none"`), `has_parent`, and `has_sub_items` parameters.
- Update `add_relation` / `remove_relation` tool schemas and descriptions to remove `parent_of`/`child_of` and direct callers to the sub-item tools.

## Left to the Builder
- Exact i18n key names, English copy, and translations across all locale files (`web/src/i18n/*.json`).
- Exact Lucide icon choices and Tailwind spacing/color tweaks matching Weaver's existing components.
- Exact implementation of the namespace-scoped item picker query (reusing `/search` filtered to current namespace vs adding a lightweight picker endpoint—pick whichever is cleanest and respects project permissions).
- Comprehensive test suite: Go repository/service/handler tests (cycle detection, 8-level depth limit, cross-namespace rejection, completion gate with nested grandchildren and hidden children, checkbox line concurrency conflict and `- [x]` rejection, `parent_of`/`child_of` migration & 400 rejection, item/project soft-delete and `MigrateProject` detach), MCP `httptest` tests, Vitest unit tests (qualifier parser, checkbox line matcher/rewriter), and Playwright E2E specs covering inline creation, checkbox promotion, live chip rendering, reparent confirmation, drag-and-drop reorder, completion blocking, and hierarchy filtering.
