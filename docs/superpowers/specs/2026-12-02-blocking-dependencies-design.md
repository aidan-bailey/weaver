---
status: draft
date: 2026-12-02
---

# Blocking dependencies in the UI and workflow

## Intent

Weaver already stores `blocks` / `blocked_by` links between work items, separate
from sub-items (ADEVT-8, ADEVT-13). As on GitHub, sub-items model **scope** (a
single-parent tree that rolls up progress), and dependencies model **execution
order** (a many-to-many directed graph that changes neither ownership nor
progress). Today the links are only stored and listed on the item page, so they
do no work. This change makes them visible and makes them part of the workflow,
so that at a glance you can see which items are blocked and which are ready to
start.

## Goals

1. **Blocked badge.** Lists, boards and item pages mark items that have any open
   blocker.
2. **Ready and blocked filters.** Filter the list by "blocked" or "ready to start",
   from the filter bar, saved searches and the search box.
3. **Warning on start.** Warn, without refusing, when a blocked item is moved to
   an in-progress status, in the web app and through the API for MCP clients.
4. **Auto-unblock.** An item stops being blocked as soon as its last open blocker
   is done or cancelled, and its assignee and watchers are notified.
5. **Cycle prevention.** Reject a link that would create a cycle (A blocks B
   blocks A, or a longer cycle).
6. **Epic rollup.** A parent shows how many of its sub-items are blocked, and its
   progress count does not change.

Acceptance criteria:
- At a glance you can see which items are blocked and which are ready.
- Dependencies work across epics, and across projects in the same namespace.
- Dependencies never change parent/child structure or progress rollups.

## Non-goals

- Hard-blocking a status change. The workflow warns and never refuses.
- Gating "done" on blockers, the way open sub-items gate it today.
- A dependency graph or Gantt view.
- Dependencies across namespaces.
- Changing how `relates_to`, `duplicates` and `caused_by` behave.

## Anti-goals

These would count as a failure even if every feature works:
- Any change to `sub_item_summary.total` or `sub_item_summary.completed`, or to
  the done-gate on open sub-items.
- A breaking change to the relations API. `blocked_by` stays accepted on create.
  Existing rows and responses keep their source, target and type exactly as
  stored.
- A blocked flag that drifts from the blockers' real status.
- Revealing an item (its title, display ID or details) in a project the caller
  cannot read, through a new link, the warning or the confirm dialog. A blocked
  *count* that includes such items is intended (see Badges).

## Definitions

- **Blocking edge.** Each `work_item_relations` row of type `blocks`
  (source → target) is the edge *source blocks target*. Each row of type
  `blocked_by` (source → target) is the edge *target blocks source*. The two
  spellings are one concept.
- **Open item.** The item's status category is not `done` or `cancelled`
  (an item whose status is missing from its workflow, with category `''`, counts
  as open), and it is not soft-deleted (`work_items.deleted_at IS NULL`, in a project whose
  `deleted_at IS NULL`). Categories are `todo`, `in_progress`, `done` and
  `cancelled` (`api/internal/model/workflow.go`).
- **Open blocker** of item X: an open item B with a blocking edge B blocks X.
- **Blocked:** an open item with at least one open blocker. A done or cancelled
  item is never shown as blocked.
- **Ready:** an item in the `todo` category with no open blocker.

## Approaches considered

All three work out blocked state from the blockers' current status. They differ
in how they treat the two spellings of a link.

| Approach | Trade-off |
|---|---|
| **A unifying view (chosen)** | A database view (for example `blocking_edges(blocker_id, blocked_id, relation_id)`) maps both spellings into one shape. The badge, filters, rollup, cycle check and reverse-duplicate check all read from it. Stored rows and the API stay unchanged, at the cost of one extra layer in each query. |
| Convert on save | Store every link as `blocks` and migrate existing rows. Queries are simpler, but creating `blocked_by` would return the link with source and target swapped, a breaking change for the MCP server and users' scripts. |
| Stored counter | Keep an open-blocker count on `work_items`, updated on every status, link, delete and workflow change. Filtering is fastest, but the count drifts whenever an update path is missed. Weaver's scale doesn't need it. |

The owner chose **the unifying view**.

For the start warning, the owner chose a **web confirm plus an API note** over a
web-only confirm, so that agents working through MCP are warned too.

## Design

### Data

- A new migration adds the view that maps both spellings to
  (blocker, blocked). It changes no existing table. The existing
  `idx_relations_source` and `idx_relations_target` indexes serve both arms of
  its `UNION ALL`.
- Blocked state is never stored. It is computed when items are read.

### Link creation rules (`WorkItemService.CreateRelation`)

These apply when `relation_type` is `blocks` or `blocked_by`, except the
target-access check, which applies to every type.

1. **Same namespace, readable target.** The target's project must be in the
   source project's namespace (`projectsInSameNamespace`) and readable by the
   caller (`hasReadAccess`). Both helpers are in `api/internal/service/sub_item.go`,
   which sub-item linking already uses. A target in another namespace, or one
   the caller can't read, returns the same 400 "target not found" as a missing
   target, so its existence isn't revealed.
   Today `ProjectRepository.GetByKey` already scopes lookups to the request's
   namespace. The explicit check makes that rule visible and keeps it from
   depending on the context.
   This check applies to **every** relation type, not only blocking ones. It
   tightens authorization and doesn't change the request or response shape. A
   caller who could link to an unreadable item before now gets 400.
2. **Reverse duplicate.** If the same blocking edge already exists in the other
   spelling, reject with a keyed 409 (`ErrConflict`). An exact duplicate already
   fails the DB `UNIQUE` constraint; map that failure to the same keyed 409
   instead of the 500 it surfaces as today.
3. **Cycle.** If the new edge (blocker → blocked) would close a cycle, reject
   with a keyed 400 (`ErrValidation`, key `relation_cycle`). The check is a
   recursive walk over the view from `blocked` looking for `blocker`.
   It walks **every** edge whatever the items' status, because reopening a done
   item would otherwise bring a live cycle back.
   It has a depth cap like `CountIncompleteDescendants`'s. If the walk hits the
   cap, the link is **rejected** with a keyed 400 of its own (for example
   `relation_chain_too_deep`).
   The error names the item path if that is cheap; otherwise just the fact.
   Cycles in data that already exists are not repaired. The badge and filters
   still behave correctly on them, since they look only one edge deep.
4. A blocking link between an item and its own ancestor or descendant is
   allowed. Scope and order are independent.

### Blocked state on read

- Work item responses gain an additive field `blocker_summary`
  (`{ "open": <int> }`), filled in batches for list, board and single-item
  reads. It follows the pattern of `sub_item_summary`: `GetSubItemSummaries` in
  `api/internal/repository/sub_item.go` and `enrichWorkItemsWithHierarchy` in
  `api/internal/service/sub_item.go`. `open` counts open blockers. It is 0 for
  an item that is itself done or cancelled.
- The count, the badge and the blocked and ready filters include blockers in
  projects the caller cannot read (**owner's decision**). An item whose only
  open blockers are unreadable still shows Blocked. The blocker is never named:
  the warning and the confirm dialog list only readable blockers, and say how
  many others there are if any. The relation list on the item page is unchanged
  (see "Left out" below).

### Filters

- The API list endpoint gains one query param, an enum with values `blocked` and
  `ready` (the builder picks the name; see "Left to the builder"). It is parsed
  into `model.WorkItemFilter`, and `buildWorkItemListFilter` turns it into an
  `EXISTS` / `NOT EXISTS` over the view. Ready also requires the `todo` category.
- It follows every step of `docs/claude/adding-a-work-item-filter.md`: the
  handler, the repository, `model.SavedSearchFilters`, web `WorkItemFilter` and
  `listWorkItems`, `savedSearches.ts`, `WorkItemListPage`'s `FILTER_PARAMS` /
  `pickSavedFilter` / `handleSelectSearch`, `WorkItemFilters` (desktop bar and
  mobile modal, plus `activeFilterCount`), locales, and the MCP list tool.
- Search qualifiers `is:blocked` and `is:ready` go in `ParseSearchQualifiers`.
  An explicit structured param wins over a qualifier, as with `has:sub-items`.
- In the web filter bar it is a single-select "Dependencies" control: All,
  Blocked, Ready.

### Badges

- A "Blocked" pill, with the open-blocker count in its tooltip, appears on:
  - list rows (`WorkItemListPage`)
  - mobile cards (`WorkItemMobileCard`)
  - board cards (`BoardView`)
  - the item page header (`WorkItemDetailPage`)
- On the item page, `RelationList` shows open blockers first under a "Blocked
  by" heading. Blocking links that are done or cancelled keep today's dimmed,
  struck-through style.
- The `WorkItemPicker` for new links switches to the namespace-wide,
  read-permission-aware search that the sub-item link form already uses
  (`unifiedSearch` in `SubItemList.tsx`). This makes cross-project links
  reachable from the UI.

### Warning on start

- **Web.** When a user moves a blocked item (`blocker_summary.open > 0`) into an
  `in_progress`-category status, a confirm dialog lists its open blockers and
  offers Continue and Cancel. It applies to:
  - board drag-and-drop (`BoardView` `handleColumnDrop`)
  - the board card's "..." menu
  - the item page status select (`DetailSidebar.handleStatusChange`)
  - bulk status change on the list page: one confirm stating how many of the
    selected items are blocked.

  Moving between two `in_progress` statuses does not warn.
- **API.** `PATCH` on a work item never refuses because of blockers. When the
  update moves the item from a non-`in_progress` category into `in_progress`
  (whatever other fields the PATCH also changes) and the item has open blockers,
  the response object (the item inside the existing `data` envelope) gains an
  additive `warnings` field (`omitempty`). It holds one entry with code
  `blocked_item_started`, the readable open blockers' display IDs, and a count
  of unreadable ones.
  The builder picks how the service returns it, for example a result struct
  from a new method or a post-update helper the handler calls. The other
  callers of `WorkItemService.Update` must not need to change.
  The bulk update endpoint returns no warnings: the web app confirms before it
  sends.
- **MCP.** The update-work-item tool prints that warning after its normal
  output.

### Auto-unblock and notification

- Unblocking needs no write. It falls out of computing blocked state on read.
- When a user's status change moves item B from an open category into `done`
  or `cancelled`, the service publishes one new event per item X where:
  - B blocks X,
  - X is open, and
  - X now has no other open blocker.

  This is `WorkItemService.Update`. The web app's bulk update sends one PATCH per
  item, so it goes through `Update` too. Status changes the
  system makes (workflow edits that remap statuses, restoring a deleted item)
  publish nothing.
  The event goes next to `publishStatusChange`, following
  `docs/claude/adding-an-event.md`: a model struct, a
  `workers/notification_*.go` task, `dispatcher.Register` in
  `api/cmd/worker/main.go`, and a test that pins the shared name.
- The service works out the recipients when it publishes: X's assignee and X's
  watchers, once each, without the actor or anyone who isn't a member of X's
  project. It puts their user IDs in the event. The worker checks each
  recipient's preference for X's project and sends the email.
- The notification is gated by a new per-project toggle in
  `NotificationPreferences`, for example `blockers_resolved`. It is **on for
  every user, existing ones included, until they turn it off** (owner's
  decision).
  The workers already decode saved preferences on top of
  `model.DefaultNotificationPreferences()`, so a key missing from a user's saved
  JSON keeps its default. A plain `bool` set to `true` in that function is enough.
  The new worker also treats a user with no saved row as enabled, unlike the
  opt-in workers. The web settings page's `defaultPreferences` gains the key as
  `true`.
  It needs no migration, and it appears in the notification settings UI next to
  the other toggles.
- No notification fires when a blocker is deleted or a link is removed. Those
  unblock silently.

### Epic rollup

- `model.SubItemSummary` gains an additive `blocked` count: direct children that
  are blocked under the definition above. `total` and `completed` are untouched.
  It is computed in the same batched query path as the summary.
- `SubItemRollup` (`SubItemBadges.tsx`) shows "N blocked" next to progress when
  N > 0, wherever it renders today. That covers every parent with sub-items, not
  only epics.

### Tests (at the entry point the client hits)

- Handler tests:
  - create rejects a cycle (direct and three-long) and a reverse duplicate
  - create rejects an unreadable cross-project target
  - create accepts a cross-project target in the same namespace
  - list filters `blocked` and `ready` across both spellings
  - `blocker_summary` and `sub_item_summary.blocked` values
  - a PATCH into `in_progress` returns `warnings`, and a PATCH between two
    in-progress statuses does not
  - `sub_item_summary.total` and `completed` are unchanged by links
- A worker test covers recipients, actor skip, the preference gate, and "last
  blocker only".
- MCP tests cover the list filter and the update warning output.
- E2E covers:
  - a badge on the list, board and item page
  - the filter
  - the start confirm (Continue and Cancel)
  - closing the last blocker removes the badge

## Owner's decisions

- Blocked state comes from a unifying view (not convert-on-save, not a stored
  counter).
- The start warning is a web confirm plus an API note.
- The unblocked notification goes to the assignee and watchers of the blocked
  item, and is on for every user until they turn it off.
- A cross-project target needs read access.
- Hidden blockers count toward Blocked but are never named.

## Calls made in this design (not raised with the owner)

- The read-access and same-namespace check on link creation applies to every
  relation type.
- The cycle check walks every edge whatever its status. Hitting the depth cap
  rejects the link.
- `warnings` lives on the PATCH response's item object. Bulk update returns
  none.
- Only status changes a user makes (single or bulk) publish the unblocked
  event, never system remaps or restores.

- "Ready" means `todo` category and unblocked. An in-progress item is neither
  ready nor, if it has no blockers, blocked.
- A done or cancelled item never shows as blocked.
- No notification on blocker deletion or link removal.
- The blocked rollup shows on every parent, not only epics.
- Bulk status change gets one aggregate confirm.
- An unreadable link target returns the same error as a missing one.

## Left out

- `ListRelations` still returns details of items in projects the caller cannot
  read. This leak exists today, and closing it changes an API response. Track it
  separately.
- Repairing cycles that already exist in stored data.

## Left to the builder

- Names for the view, the filter query param, the event and the preference key
  (suggestions above). They must stay consistent across the API, web, saved
  searches and MCP.
- Whether the confirm dialog fetches blocker titles lazily or reuses the item's
  relations query.
- The cycle check's depth cap value.
